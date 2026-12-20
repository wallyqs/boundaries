// Package conformance loads the measured fixtures, validates them against
// the IR's signatures, reports which public functions no fixture exercises,
// and runs each target's conformance runner.
package conformance

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/internal/proc"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Case is one fixture: a call to a public function and what the oracle did.
type Case struct {
	Name          string            `json:"name"`
	Function      string            `json:"function"`
	Args          []json.RawMessage `json:"args"`
	Expected      json.RawMessage   `json:"expected,omitempty"`
	ExpectedError *string           `json:"expected_error,omitempty"`

	File  string `json:"-"`
	Index int    `json:"-"`
}

// Label identifies a case in reports.
func (c *Case) Label() string {
	return fmt.Sprintf("%s#%d %s (%s)", filepath.Base(c.File), c.Index, c.Name, c.Function)
}

// LoadDir reads every .json file under dir.
func LoadDir(dir string) ([]*Case, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".json") {
			files = append(files, path)
		}
		return nil
	})
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []*Case
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var cases []*Case
		if err := json.Unmarshal(data, &cases); err != nil {
			return nil, fmt.Errorf("%s: not a JSON array of cases: %v", file, err)
		}
		for i, c := range cases {
			c.File, c.Index = file, i
			out = append(out, c)
		}
	}
	return out, nil
}

// Validate type-checks every case against the IR. It returns the problems
// found and the number of cases per public function.
func Validate(cases []*Case, b *ir.Bundle) (problems []string, coverage map[string]int) {
	coverage = map[string]int{}
	for _, f := range b.PublicFuncs() {
		coverage[f.Name] = 0
	}
	for _, c := range cases {
		f := b.Funcs[c.Function]
		switch {
		case c.Function == "":
			problems = append(problems, c.Label()+": no function")
			continue
		case f == nil:
			problems = append(problems, fmt.Sprintf("%s: the IR has no function @%s", c.Label(), c.Function))
			continue
		case !f.Public():
			problems = append(problems, fmt.Sprintf("%s: @%s is private; fixtures exercise the public surface", c.Label(), c.Function))
			continue
		}
		coverage[f.Name]++
		if len(c.Args) != len(f.Params) {
			problems = append(problems, fmt.Sprintf("%s: @%s takes %d argument(s), the fixture has %d", c.Label(), f.Name, len(f.Params), len(c.Args)))
			continue
		}
		for i, p := range f.Params {
			if err := checkValue(c.Args[i], p.Type, b); err != nil {
				problems = append(problems, fmt.Sprintf("%s: argument %d (%%%s): %v", c.Label(), i, p.Name, err))
			}
		}
		switch {
		case c.ExpectedError != nil && c.Expected != nil:
			problems = append(problems, c.Label()+": has both expected and expected_error")
		case c.ExpectedError != nil && !f.Throws:
			problems = append(problems, fmt.Sprintf("%s: expects an error but @%s does not declare throws", c.Label(), f.Name))
		case c.ExpectedError == nil && c.Expected == nil:
			problems = append(problems, c.Label()+": has neither expected nor expected_error")
		case c.Expected != nil:
			if err := checkValue(c.Expected, f.Ret, b); err != nil {
				problems = append(problems, fmt.Sprintf("%s: expected: %v", c.Label(), err))
			}
		}
	}
	return problems, coverage
}

// checkValue verifies that a JSON value is a valid wire encoding of t.
func checkValue(raw json.RawMessage, t *ir.Type, b *ir.Bundle) error {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return err
	}
	return checkAny(v, t, b)
}

func checkAny(v any, t *ir.Type, b *ir.Bundle) error {
	if t.Kind == ir.KindOptional {
		if v == nil {
			return nil
		}
		return checkAny(v, t.Elem, b)
	}
	if v == nil {
		return fmt.Errorf("expected %s, got null", t)
	}
	switch t.Kind {
	case ir.KindBool:
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("expected bool, got %s", describe(v))
		}
	case ir.KindI64:
		n, ok := v.(json.Number)
		if !ok {
			return fmt.Errorf("expected i64, got %s", describe(v))
		}
		if _, err := strconv.ParseInt(n.String(), 10, 64); err != nil {
			return fmt.Errorf("expected i64, got %s", n.String())
		}
	case ir.KindF64:
		switch n := v.(type) {
		case json.Number:
			if _, err := strconv.ParseFloat(n.String(), 64); err != nil {
				return fmt.Errorf("expected f64, got %s", n.String())
			}
		case string:
			if n != "NaN" && n != "Infinity" && n != "-Infinity" {
				return fmt.Errorf("expected f64 (a number, \"NaN\", \"Infinity\" or \"-Infinity\"), got %q", n)
			}
		default:
			return fmt.Errorf("expected f64, got %s", describe(v))
		}
	case ir.KindString:
		if _, ok := v.(string); !ok {
			return fmt.Errorf("expected string, got %s", describe(v))
		}
	case ir.KindBytes:
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("expected bytes as {\"bytes_base64\": ...}, got %s", describe(v))
		}
		s, ok := m["bytes_base64"].(string)
		if !ok || len(m) != 1 {
			return fmt.Errorf("expected bytes as {\"bytes_base64\": ...}")
		}
		if _, err := base64.StdEncoding.DecodeString(s); err != nil {
			return fmt.Errorf("bytes_base64 is not base64: %v", err)
		}
	case ir.KindList:
		items, ok := v.([]any)
		if !ok {
			return fmt.Errorf("expected %s, got %s", t, describe(v))
		}
		for i, item := range items {
			if err := checkAny(item, t.Elem, b); err != nil {
				return fmt.Errorf("[%d]: %v", i, err)
			}
		}
	case ir.KindRecord:
		r := b.Records[t.Name]
		m, ok := v.(map[string]any)
		if !ok {
			return fmt.Errorf("expected @%s as an object, got %s", t.Name, describe(v))
		}
		for _, f := range r.Fields {
			fv, present := m[f.Name]
			if !present {
				if f.Type.Kind == ir.KindOptional {
					continue
				}
				return fmt.Errorf("@%s is missing field %q", t.Name, f.Name)
			}
			if err := checkAny(fv, f.Type, b); err != nil {
				return fmt.Errorf("@%s.%s: %v", t.Name, f.Name, err)
			}
		}
		for k := range m {
			found := false
			for _, f := range r.Fields {
				if f.Name == k {
					found = true
				}
			}
			if !found {
				return fmt.Errorf("@%s has no field %q", t.Name, k)
			}
		}
	}
	return nil
}

func describe(v any) string {
	switch v := v.(type) {
	case json.Number:
		return "number " + v.String()
	case string:
		return fmt.Sprintf("string %q", v)
	case bool:
		return "boolean"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return fmt.Sprintf("%T", v)
}

// Result is the summary line a runner prints.
type Result struct {
	Target  string `json:"target"`
	Passed  int    `json:"passed"`
	Failed  int    `json:"failed"`
	Skipped int    `json:"skipped"`
	Errors  int    `json:"errors"`
}

// OK reports a clean run.
func (r *Result) OK() bool { return r.Failed == 0 && r.Errors == 0 }

// Run executes one target's conformance runner against the fixtures.
func Run(m *manifest.Manifest, target string) (*Result, string, error) {
	return RunContext(context.Background(), m, target)
}

// RunContext replays the fixtures with the supplied cancellation context.
func RunContext(ctx context.Context, m *manifest.Manifest, target string) (*Result, string, error) {
	be := backend.Backends[target]
	if be == nil {
		return nil, "", fmt.Errorf("no backend for target %s", target)
	}
	if _, err := exec.LookPath(be.Toolchain()); err != nil {
		return nil, "", fmt.Errorf("toolchain %s is not installed", be.Toolchain())
	}
	t := m.Targets[target]
	opts := backend.Options{Project: m.Name, Version: m.PackageVersion, Target: backend.Target{Name: target, Package: t.Package, Module: t.Module, Ident: t.Ident}}
	fixtures := m.Path(m.IR.Conformance)
	argv := be.ConformanceCommand(opts, fixtures)
	cmd := proc.Command(ctx, argv[0], argv[1:]...)
	cmd.Dir = m.Path(t.Package)
	cmd.Env = append(os.Environ(), "BOUNDARIES_FIXTURES="+fixtures)
	out, runErr := cmd.CombinedOutput()
	output := string(out)
	if err := ctx.Err(); err != nil {
		return nil, output, err
	}
	var res *Result
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "BOUNDARIES_RESULT ") {
			res = &Result{}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "BOUNDARIES_RESULT ")), res); err != nil {
				return nil, output, fmt.Errorf("unreadable result line: %v", err)
			}
		}
	}
	if res == nil {
		if runErr != nil {
			return nil, output, fmt.Errorf("runner failed before reporting: %v", runErr)
		}
		return nil, output, fmt.Errorf("runner printed no BOUNDARIES_RESULT line")
	}
	return res, output, nil
}

// FailureLines keeps each runner diagnostic with its fixture label. All
// backends print differing values on the two lines after that label. The
// learner selects failures by function, so separate lines lose the evidence.
func FailureLines(output string, limit int) []string {
	var out []string
	lines := strings.Split(output, "\n")
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trimmed, "FAIL ") || strings.HasPrefix(trimmed, "ERROR ") || strings.Contains(trimmed, "_test.go:") {
			if strings.HasSuffix(trimmed, ":") && i+2 < len(lines) {
				want, expected := strings.CutPrefix(strings.TrimSpace(lines[i+1]), "expected ")
				got, actual := strings.CutPrefix(strings.TrimSpace(lines[i+2]), "got ")
				if expected && actual {
					trimmed += mismatchDetail(strings.TrimSpace(want), strings.TrimSpace(got))
					i += 2
				}
			}
			out = append(out, trimmed)
			if len(out) == limit {
				break
			}
		}
	}
	return out
}

// Keep large lists or records from filling the repair prompt. Show the
// first differing value even when both encodings share a long prefix.
func mismatchDetail(want, got string) string {
	const window = 512
	common := 0
	for common < min(len(want), len(got)) && want[common] == got[common] {
		common++
	}
	start := max(0, common-window/2)
	for start > 0 && !utf8.RuneStart(want[start]) {
		start--
	}
	show := func(value string) string {
		if len(value) <= window {
			return value
		}
		end := min(len(value), start+window)
		for end > start && end < len(value) && !utf8.RuneStart(value[end]) {
			end--
		}
		part := value[start:end]
		if start > 0 {
			part = "…" + part
		}
		if end < len(value) {
			part += "…"
		}
		return part
	}
	return " expected " + show(want) + ", got " + show(got)
}

// Fraction formats coverage as a percentage.
func Fraction(n, of int) string {
	if of == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.0f%%", math.Round(100*float64(n)/float64(of)))
}
