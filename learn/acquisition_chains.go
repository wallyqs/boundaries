package learn

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// The ordered calls come from counterfactual projection. A prefix ends at
// the first missing receipt even if another caller already measured later
// steps. A fully measured prefix can still have an unsupported successor.
type DependencyChain struct {
	Callers  []string         `json:"callers"`
	Steps    []DependencyStep `json:"steps"`
	Measured int              `json:"measured_prefix"`
	Next     string           `json:"next"`
}

// A measurement is separate from an accepted command. Only the publisher
// can link its rule to an installed action. Order is local to one run, and
// absent if the publisher reused evidence or did not observe the check.
type DependencyStep struct {
	API      string `json:"api"`
	Evidence string `json:"evidence_sha256"`
	Rule     string `json:"primitive_sha256,omitempty"`
	Order    int    `json:"measurement_in_run,omitempty"`
}

func (t *PrimitiveTask) step() DependencyStep {
	return DependencyStep{API: t.Operation.API, Evidence: t.Evidence, Rule: t.Rule}
}

// Use the same declaration representatives as the priority queue. An
// alias, a repeated use and a second route through a common helper do not
// create extra measurements.
func (p *AcquisitionPlan) chains(cat *synthesis.Catalog) []DependencyChain {
	tasks := map[string]*PrimitiveTask{}
	ids := map[string]bool{}
	for _, t := range p.Primitives {
		tasks[t.key()] = t
		for _, id := range t.Callers {
			ids[id] = true
		}
	}
	var out []DependencyChain
	byPath := map[string]int{}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		a := cat.Assessments[id]
		if len(a.Requested) < 2 {
			continue
		}
		c := DependencyChain{}
		for _, need := range a.Requested {
			t := tasks[primitiveKey(need.Operation, need.Sites)]
			if t == nil || !slices.Contains(t.Callers, id) {
				break
			}
			if len(c.Steps) == c.Measured {
				if t.Status == "measured" && t.Rule != "" {
					c.Measured++
				} else {
					c.Next = need.Operation.API + " · " + t.Status
				}
			}
			c.Steps = append(c.Steps, t.step())
		}
		if len(c.Steps) != len(a.Requested) {
			continue
		}
		if c.Next == "" {
			c.Next = cmp.Or(a.Needs, "check the projected command against the oracle")
		}
		key := synthesisHash(c.Steps, c.Next)
		i, ok := byPath[key]
		if !ok {
			i = len(out)
			byPath[key] = i
			out = append(out, c)
		}
		out[i].Callers = append(out[i].Callers, id)
	}
	slices.SortFunc(out, func(a, b DependencyChain) int {
		return cmp.Or(cmp.Compare(b.Measured, a.Measured), cmp.Compare(len(b.Callers), len(a.Callers)), strings.Compare(a.Callers[0], b.Callers[0]))
	})
	return out
}

func dependencyPath(steps []DependencyStep) string {
	var names []string
	for _, s := range steps {
		names = append(names, s.API[strings.LastIndexByte(s.API, '/')+1:])
	}
	return strings.Join(names, " → ")
}

func (q *synthesisQueue) reportChains(previous, current *AcquisitionPlan) {
	seen := map[string]bool{}
	if previous != nil {
		for _, v := range previous.Chains {
			seen[synthesisHash(v)] = true
		}
	}
	for _, c := range current.Chains {
		if c.Measured == 0 || seen[synthesisHash(c)] {
			continue
		}
		callers := c.Callers[0]
		if len(c.Callers) > 1 {
			callers += fmt.Sprintf(" and %d more", len(c.Callers)-1)
		}
		q.opts.reportStage(WorkEvent{Phase: "dependencies", Symbols: c.Callers}, "%s · measured %d/%d · %s · next %s", callers, c.Measured, len(c.Steps), dependencyPath(c.Steps), c.Next)
	}
}

// Keep only steps consumed by the final linked program. A longer path
// found in an earlier plan may have been discarded during repair.
func (p *AcquisitionPlan) linkedSteps(caller string, rules []extensionir.PrimitiveRule) []DependencyStep {
	if p == nil || len(rules) == 0 {
		return nil
	}
	var out []DependencyStep
	for _, r := range rules {
		i := slices.IndexFunc(p.Primitives, func(t *PrimitiveTask) bool {
			return t.Operation == r.Operation && t.Status == "measured" && t.Rule == r.ID() && (slices.Contains(t.Callers, caller) || t.Aliases[caller] != "")
		})
		if i < 0 {
			return nil
		}
		out = append(out, p.Primitives[i].step())
	}
	return out
}

// Measurements are associated with this process only. Never import their
// ordering from a persisted plan, staged child, or previous invocation.
func (w *workMeter) measured(s DependencyStep) {
	if s.API == "" || !validFingerprint(s.Rule) || !validFingerprint(s.Evidence) {
		return
	}
	s.Order = 0
	if w.measurements == nil {
		w.measurements = map[DependencyStep]int{}
	}
	if _, ok := w.measurements[s]; !ok {
		w.measurements[s] = len(w.measurements) + 1
	}
}

func (w *workMeter) linkedRules(rules []PublishedRule) []PublishedRule {
	out := slices.Clone(rules)
	for i, r := range rules {
		out[i].Dependencies = maps.Clone(r.Dependencies)
		for caller, steps := range r.Dependencies {
			v := slices.Clone(steps)
			for j, s := range v {
				s.Order = 0
				v[j].Order = w.measurements[s]
			}
			out[i].Dependencies[caller] = v
		}
	}
	return out
}
