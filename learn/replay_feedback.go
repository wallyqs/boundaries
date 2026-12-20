package learn

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
)

// A frontend often has many variants of the same rejection in sequence.
// Keep the beginning, examples of different declared errors and cases
// across the entire file. The replay still runs every measurement.
func representativeCases(cases []*conformance.Case, limit int) []*conformance.Case {
	if len(cases) <= limit {
		return cases
	}
	selected := make(map[int]bool)
	for i := range min(4, limit) {
		selected[i] = true
	}
	seen := map[string]bool{}
	for i, c := range cases {
		if len(selected) >= limit/2 {
			break
		}
		if c.ExpectedError != nil && !seen[*c.ExpectedError] {
			seen[*c.ExpectedError] = true
			selected[i] = true
		}
	}
	need, remaining := limit-len(selected), len(cases)-len(selected)
	out := make([]*conformance.Case, 0, limit)
	j := 0
	for i, c := range cases {
		if selected[i] {
			out = append(out, c)
			continue
		}
		j++
		if j*need/remaining != (j-1)*need/remaining {
			out = append(out, c)
		}
	}
	return out
}

// Report the concrete input instead of repeating the first few labels on
// every backend. Only cases already assigned to this model task may appear.
type replayEvidence struct {
	rows     map[string]*conformance.Case
	failures map[string]*replayFailure
	order    []string
}

type replayFailure struct {
	row     *conformance.Case
	targets []string
	detail  string
}

func newReplayEvidence(t *Task) *replayEvidence {
	e := &replayEvidence{rows: map[string]*conformance.Case{}, failures: map[string]*replayFailure{}}
	for _, row := range t.Cases {
		e.rows[row.Label()] = row
	}
	return e
}

func (e *replayEvidence) add(target string, lines []string) int {
	found := 0
	for _, line := range lines {
		// Remove only the standard runner prefix. An expected or received
		// string containing another fixture's label cannot select its input.
		_, detail, ok := strings.Cut(line, "_test.go:")
		if ok && !strings.HasPrefix(line, "FAIL ") && !strings.HasPrefix(line, "ERROR ") {
			_, line, _ = strings.Cut(detail, ": ")
		} else if trimmed, ok := strings.CutPrefix(line, "FAIL "); ok {
			line = trimmed
		} else if trimmed, ok := strings.CutPrefix(line, "ERROR "); ok {
			line = trimmed
		} else {
			continue
		}
		label, msg, ok := strings.Cut(line, "): ")
		label += ")"
		row := e.rows[label]
		if !ok || row == nil {
			continue
		}
		f := e.failures[label]
		if f == nil {
			f = &replayFailure{row: row, detail: msg}
			e.failures[label] = f
			e.order = append(e.order, label)
		}
		if !slices.Contains(f.targets, target) {
			found++
			f.targets = append(f.targets, target)
		}
		if strings.HasPrefix(msg, "panic:") {
			f.detail = msg
		}
	}
	return found
}

// Diagnostics for large records often differ in only one field. Keep the
// exact encodings for changed fields, even if a string contains ", got ".
// Truncated or non-object output retains the runner's original diagnostic.
func recordChanges(msg string) (want, got map[string]json.RawMessage) {
	text, ok := strings.CutPrefix(msg, "expected ")
	if !ok || !strings.HasPrefix(text, "{") {
		return nil, nil
	}
	dec := json.NewDecoder(strings.NewReader(text))
	if dec.Decode(&want) != nil {
		return nil, nil
	}
	tail, ok := strings.CutPrefix(text[dec.InputOffset():], ", got ")
	if !ok || json.Unmarshal([]byte(tail), &got) != nil || got == nil || len(want) != len(got) {
		return nil, nil
	}
	for k, v := range want {
		other, ok := got[k]
		if !ok {
			return nil, nil
		}
		if string(v) == string(other) {
			delete(got, k)
			delete(want, k)
		}
	}
	return want, got
}

func recordMismatch(msg string) (fields, detail string) {
	want, got := recordChanges(msg)
	if len(want) == 0 {
		return "", msg
	}
	a, _ := json.Marshal(want)
	b, _ := json.Marshal(got)
	return strings.Join(slices.Sorted(maps.Keys(want)), ","), fmt.Sprintf("differing fields only, expected %s, got %s", a, b)
}

func (f *replayFailure) describe() (string, string) {
	detail := f.detail
	if fields, diff := recordMismatch(detail); fields != "" {
		return "fields " + fields, diff
	}
	if !strings.HasPrefix(detail, "expected ") {
		if f.row.ExpectedError != nil {
			detail += fmt.Sprintf(", expected error %q", *f.row.ExpectedError)
		} else if len(f.row.Expected) > 0 {
			detail += ", expected " + singleLine(string(f.row.Expected))
		}
	}
	if f.row.ExpectedError != nil && strings.HasPrefix(detail, "expected error ") {
		return "error " + *f.row.ExpectedError, detail
	}
	return f.detail, detail
}

func (e *replayEvidence) render() string {
	if e == nil || len(e.order) == 0 {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%d distinct failing fixture(s) for @%s. Each row shows the failing targets and one diagnostic.\n", len(e.order), e.failures[e.order[0]].row.Function)
	// Show traps first and one example of each distinct mismatch before
	// spending the remaining slots on similar inputs from across the file.
	var priority, distinct, repeated []*conformance.Case
	counts := map[string]int{}
	for _, label := range e.order {
		f := e.failures[label]
		key, _ := f.describe()
		counts[key]++
		switch {
		case counts[key] > 1:
			repeated = append(repeated, f.row)
		case strings.HasPrefix(f.detail, "panic:"):
			priority = append(priority, f.row)
		default:
			distinct = append(distinct, f.row)
		}
	}
	rows := representativeCases(priority, 4)
	rows = append(rows, representativeCases(distinct, 12-len(rows))...)
	rows = append(rows, representativeCases(repeated, 12-len(rows))...)
	for _, row := range rows {
		f := e.failures[row.Label()]
		key, detail := f.describe()
		args, _ := json.Marshal(rawList(row.Args))
		fmt.Fprintf(&out, "%s [%s] args=%s\n  %s", row.Label(), strings.Join(f.targets, ","), clipTraceText(string(args), 512), clipTraceText(detail, 1152))
		if counts[key] > 1 {
			fmt.Fprintf(&out, " (%d cases in this group)", counts[key])
			delete(counts, key)
		}
		out.WriteByte('\n')
	}
	return out.String()
}
