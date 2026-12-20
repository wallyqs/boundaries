package extensionir

import (
	"errors"
	"fmt"
	"slices"
)

// Observer is a trusted instrument offered by a project. A name refers
// only to a built-in instrument, never a command, source file or expected
// value. Effects can (and usually do) require several instruments.
type Observer struct {
	Name     string   `json:"name"`
	Requires []string `json:"requires,omitempty"`
	Effects  []string `json:"effects,omitempty"`
}

// ObservationPlan computes the dependency closure in the project's
// declared order. The worker proposes a plan from the typed effects.
// The judge repeats this on the pin independently of the saved proposal.
func ObservationPlan(uses []Use, kit []Observer) ([]string, error) {
	if len(kit) == 0 || len(kit) > 128 || len(uses) > 32768 {
		return nil, errors.New("missing or oversized observation catalog")
	}
	byName := map[string]Observer{}
	for _, step := range kit {
		if step.Name == "" || byName[step.Name].Name != "" || len(step.Requires) > 128 || len(step.Effects) > 128 {
			return nil, errors.New("invalid or duplicate observation primitive")
		}
		byName[step.Name] = step
	}
	pending := map[string]bool{}
	for _, u := range uses {
		if u.Effect == "" {
			continue
		}
		covered := false
		for _, step := range kit {
			if slices.Contains(step.Effects, u.Effect) {
				pending[step.Name] = true
				covered = true
			}
		}
		if !covered {
			return nil, fmt.Errorf("missing observation for %s at %s:%d", u.Effect, u.File, u.Line)
		}
	}
	if len(pending) == 0 {
		return nil, errors.New("no observable effects")
	}
	// Expand dependencies first so even a prerequisite shared by
	// multiple unrelated ports is selected only once.
	for changed := true; changed; {
		changed = false
		for _, step := range kit {
			if !pending[step.Name] {
				continue
			}
			for _, req := range step.Requires {
				if _, ok := byName[req]; !ok {
					return nil, fmt.Errorf("missing observation %s required by %s", req, step.Name)
				}
				if !pending[req] {
					pending[req] = true
					changed = true
				}
			}
		}
	}
	var plan []string
	for len(pending) > 0 {
		before := len(pending)
		for _, s := range kit {
			if pending[s.Name] && !slices.ContainsFunc(s.Requires, func(name string) bool { return pending[name] }) {
				plan = append(plan, s.Name)
				delete(pending, s.Name)
			}
		}
		if len(pending) == before {
			return nil, errors.New("cycle in required observation instruments")
		}
	}
	return plan, nil
}

// CheckObservations runs before staging any probe, compiling the target
// or starting any server. An extension cannot opt out of a required check.
func (a Assessment) CheckObservations(ordered []string) error {
	if a.Proof == nil {
		return errors.New("no typed effect evidence")
	}
	want, err := ObservationPlan(a.Proof.Uses, a.Instruments)
	if err != nil {
		return err
	}
	if !slices.Equal(want, ordered) {
		return fmt.Errorf("effect trace requires %v, proposed %v", want, ordered)
	}
	return nil
}
