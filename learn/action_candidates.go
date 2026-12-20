package learn

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// ActionCandidate is a source navigation hint, never an executable plan.
// A shared typed call can be on a conditional or interactive branch.
// Even a complete match requires control-flow and observer checks.
type ActionCandidate struct {
	Observation *synthesis.ActionObservation `json:"observation,omitempty"`
	Command     string                       `json:"command"`
	Action      string                       `json:"action"`
	Shared      []SharedActionCall           `json:"shared"`
	Unmapped    []string                     `json:"unmapped_direct_calls,omitempty"`
	Permission  string                       `json:"permission_review,omitempty"`
}

type SharedActionCall struct {
	synthesis.CallSite
	API       string `json:"api"`
	Via       string `json:"via"`
	Example   string `json:"verified_command"`
	Signature string `json:"signature,omitempty"`
}

func (a ActionCandidate) direct() int {
	n := 0
	for _, s := range a.Shared {
		if s.Via == a.Action {
			n++
		}
	}
	return n
}

// Prefer actions without known observation obstacles. A shared call
// alone cannot supply a stream termination rule, simulated terminal or
// isolated filesystem. Do not infer any of these from the command name.
func (a ActionCandidate) review() (string, int) {
	if o := a.Observation; o != nil {
		switch {
		case o.Process > 0:
			return "isolate the child process and check exit", o.Process
		case o.Signals > 0:
			return "check signal handling and shutdown", o.Signals
		case o.Files > 0:
			return "isolate file effects and compare final state", o.Files
		case o.Receive > 0:
			return "check the receive deadline and cleanup", o.Receive
		case o.Loop > 0:
			return "inspect loop termination and output bounds", o.Loop
		}
	}
	return "", 0
}

func (a ActionCandidate) complexity() int {
	if a.Observation != nil && a.Observation.Conditions >= 0 {
		return a.Observation.Conditions
	}
	return 0
}

func (a ActionCandidate) Summary() string {
	if len(a.Shared) == 0 {
		return ""
	}
	first := a.Shared[0]
	label := fmt.Sprintf("%s · %s also used by %s", strings.TrimPrefix(a.Command, "cli:"), first.Call, strings.TrimPrefix(first.Example, "cli:"))
	task, line := a.review()
	if line > 0 {
		label += fmt.Sprintf(" · %s (%s:%d)", task, a.Observation.Action.Source, line)
	}
	switch {
	case a.Permission != "":
		return label + " · " + a.Permission
	case len(a.Unmapped) > 0:
		return fmt.Sprintf("%s · inspect %s (%d unmapped direct calls)", label, a.Unmapped[0], len(a.Unmapped))
	case line > 0:
		return label
	default:
		return label + " · check branches and observable effects"
	}
}

// Match package, receiver type, method and signature. Reuse through a
// helper additionally requires the very same declaration and call site.
// No name-only inference from an unselected, stale or validation route.
func actionCandidates(cat *synthesis.Catalog, verified map[string]bool, observations map[string]synthesis.ActionObservation) []ActionCandidate {
	type method struct{ api, call, signature string }
	type use struct {
		key  method
		via  string
		site synthesis.CallSite
	}
	direct := map[method]string{}
	indirect := map[use]string{}
	for _, r := range cat.Routes {
		if !verified[r.ID] || !r.Projected() || len(r.Missing) > 0 {
			continue
		}
		for _, site := range r.Runtime.Path.Access {
			for _, u := range cat.HostUses[r.ID] {
				if u.CallSite != site.CallSite || u.API != site.API || u.Via != site.Via || u.Supporting || u.Signature == "" || u.API == "" || u.Call == "" {
					continue
				}
				key := method{u.API, u.Call, u.Signature}
				if prev := direct[key]; prev == "" || r.ID < prev {
					direct[key] = r.ID
				}
				slot := use{key, u.Via, u.CallSite}
				if prev := indirect[slot]; prev == "" || r.ID < prev {
					indirect[slot] = r.ID
				}
			}
		}
	}
	if len(direct) == 0 {
		return nil
	}
	var found []ActionCandidate
	for _, r := range cat.Routes {
		if r.Group || r.Action == "" || r.Declaration == nil || verified[r.ID] || r.Runtime != nil && !r.Runtime.ValidationOnly || r.Profile != "" && r.Runtime == nil {
			continue
		}
		if _, ok := cat.Offers[r.ID]; ok {
			continue
		}
		if s := cat.Inspections[r.ID]; s != nil && s.State == "ready" {
			continue
		}
		c := ActionCandidate{Command: r.ID, Action: r.Action}
		for _, reason := range r.Missing {
			if strings.HasPrefix(reason, "Missing action permission for ") {
				c.Permission = reason
				break
			}
		}
		seen := map[method]bool{}
		// Prefer the action's own call over a duplicate reached through a helper.
		for _, own := range []bool{true, false} {
			for _, u := range cat.HostUses[r.ID] {
				if u.Supporting || u.Cleanup() || u.Call == "" || u.API == "" || u.Via == "" || u.Source == "" || u.Line < 1 || own != (u.Via == r.Action) {
					continue
				}
				if own && (u.Source != r.Declaration.Source || u.Line < r.Declaration.Line) {
					continue
				}
				key := method{u.API, u.Call, u.Signature}
				if seen[key] {
					continue
				}
				sample := direct[key]
				if !own {
					sample = indirect[use{key, u.Via, u.CallSite}]
				}
				if sample != "" {
					c.Shared = append(c.Shared, SharedActionCall{CallSite: u.CallSite, API: u.API, Via: u.Via, Example: sample, Signature: u.Signature})
				} else if own && u.Capability == "" {
					c.Unmapped = append(c.Unmapped, u.API)
				}
				seen[key] = true
			}
		}
		if len(c.Shared) > 0 {
			if o, ok := observations[r.ID]; ok && o.Action.Symbol == r.Action && o.Action.Location == *r.Declaration {
				c.Observation = &o
			}
			found = append(found, c)
		}
	}
	// A review of an explicit permission gap remains actionable even
	// when the effect needs a more involved observer.
	priority := func(v ActionCandidate) int {
		if v.Permission != "" {
			return 0
		}
		if _, line := v.review(); line > 0 {
			return 2
		}
		return 1
	}
	slices.SortFunc(found, func(a, b ActionCandidate) int {
		return cmp.Or(cmp.Compare(priority(a), priority(b)),
			cmp.Compare(min(b.direct(), 1), min(a.direct(), 1)),
			cmp.Compare(len(a.Unmapped), len(b.Unmapped)),
			cmp.Compare(a.complexity(), b.complexity()),
			cmp.Compare(b.direct(), a.direct()),
			cmp.Compare(len(b.Shared), len(a.Shared)), strings.Compare(a.Command, b.Command))
	})
	return found
}
