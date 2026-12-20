package synthesis

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// Plan contains proposals only. No amount of review advances the verified
// counters. Those come from the adapter, package and acceptance receipts.
type Plan struct {
	Version       int         `json:"version"`
	Digest        string      `json:"oracle_digest"`
	InventoryHash string      `json:"inventory_sha256"`
	Targets       []string    `json:"targets"`
	Milestones    []Milestone `json:"milestones"`
	Blockers      []string    `json:"blockers,omitempty"`
}

type Milestone struct {
	Location
	ID           string              `json:"id"`
	Measurement  string              `json:"measurement"`
	Dependencies []string            `json:"dependencies"`
	Acceptance   string              `json:"acceptance"`
	InputTypes   []string            `json:"input_types,omitempty"`
	Rows         [][]json.RawMessage `json:"argument_rows,omitempty"`
	ProposedBy   string              `json:"proposed_by"`
}

// Reviewed identifies validated planning proposals, independent of the
// reader that selected the operation. It gives no executable credit.
func (m Milestone) Reviewed() bool {
	return m.ProposedBy == "react+predict" || m.ProposedBy == "rlm+predict"
}

func focusWords(focus string) []string {
	return strings.FieldsFunc(strings.ToLower(focus), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	})
}

func Matches(o Operation, focus string) bool {
	text := " " + strings.Join(focusWords(focus), " ") + " "
	for _, k := range append([]string{o.Name}, o.Aliases...) {
		if prefix := strings.LastIndex(o.Name, " "); prefix >= 0 && !strings.Contains(k, " ") {
			k = o.Name[:prefix+1] + k
		}
		if k != "" && strings.Contains(text, " "+strings.ToLower(k)+" ") {
			return true
		}
	}
	return false
}

// NewPlan assigns a stable identity and an independently checkable outcome to
// every operation. Human guidance changes priority without renaming the work.
func NewPlan(inv *Inventory, targets []string, focus string) *Plan {
	p := &Plan{Version: 1, Digest: inv.Digest, Targets: targets, Blockers: slices.Clone(inv.Blockers)}
	score := map[string]int{}
	for _, o := range inv.Operations {
		var args []string
		for _, field := range o.Inputs {
			args = append(args, strings.TrimSpace(field.Name+" "+field.Type))
		}
		deps := []string{o.Language + ".call"}
		inputs := strings.Join(args, ", ")
		if inputs == "" {
			inputs = "the registered input signature"
		}
		if o.Surface == "cli" || o.Surface == "application" {
			deps = []string{"process.run", "terminal.capture"}
		}
		if o.Surface == "http" {
			deps = []string{"http.server"}
		}
		if o.Surface == "protocol" {
			deps = []string{"protocol.peer"}
		}
		if o.Surface == "terminal" {
			deps = []string{"terminal.virtual"}
		}
		for _, name := range o.Effects {
			if name != "process" && name != "terminal" && name != "http" {
				deps = append(deps, name)
			}
		}
		m := Milestone{Location: o.Location, ID: o.ID, ProposedBy: "analyzer",
			Measurement:  fmt.Sprintf("Exercise %s with valid and invalid inputs for %s.", o.Name, inputs),
			Dependencies: deps, Acceptance: "Replay independent cases and compare " + strings.Join(o.Observations, ", ") + " with the pinned oracle."}
		if o.Surface == "application" {
			m.Measurement = "Inspect application registration and compare empty argv, help, version, unknown commands and invalid flags in isolated working directories."
			m.Acceptance = "Require identical stdout and stderr bytes and exit status on the installed binary and the pinned executable. Count command implementations separately."
			if o.Uncertain == "" {
				score[o.ID] += 32
			} else {
				m.Measurement = o.Uncertain + " before running process comparisons."
			}
		}
		p.Milestones = append(p.Milestones, m)
		if Matches(o, focus) {
			score[o.ID] += 100
		}
		if o.Surface == "cli" && o.Action != "" {
			score[o.ID] += 12
		}
		if o.Surface == "library" && len(o.Inputs) > 0 && len(o.Inputs) <= 4 && o.Returns != "" {
			score[o.ID] += 8
		}
		if o.Uncertain != "" {
			score[o.ID] -= 12
		}
		score[o.ID] += len(o.Evidence)
	}
	slices.SortStableFunc(p.Milestones, func(a, b Milestone) int {
		if d := cmp.Compare(score[b.ID], score[a.ID]); d != 0 {
			return d
		}
		return strings.Compare(a.ID, b.ID)
	})
	return p
}

func (p *Plan) Markdown() string {
	var out strings.Builder
	fmt.Fprintf(&out, "# Interface measurement plan\n\nThe pinned oracle `%s` has %d proposed operations. Targets are %s. These proposals still need measurement and acceptance.\n", p.Digest, len(p.Milestones), strings.Join(p.Targets, ", "))
	clean := func(text string) string { return strings.Join(strings.Fields(text), " ") }
	for _, b := range p.Blockers {
		fmt.Fprintf(&out, "\n- Blocked — %s\n", clean(b))
	}
	for i, m := range p.Milestones {
		fmt.Fprintf(&out, "\n## %d. `%s`\n\n%s\n\n- Evidence at `%s:%d`\n- Requires %s\n- %s\n", i+1, clean(m.ID), clean(m.Measurement), clean(m.Source), m.Line, clean(strings.Join(m.Dependencies, ", ")), clean(m.Acceptance))
		if len(m.Rows) > 0 {
			data, _ := json.Marshal(m.Rows)
			fmt.Fprintf(&out, "- Proposed inputs `%s`\n", data)
		}
	}
	return out.String()
}
