package driverir

import (
	"fmt"
	"slices"
	"strings"
)

// CheckProjection applies the same finite size limits before a driver is
// offered and when the harness lowers the measured row to IR. These bound
// a pure expression. They do not change request, byte or traversal limits.
func CheckProjection(inputs, steps, results int) error {
	const maxInputs, maxSteps, maxResults = 48, 160, 24
	if inputs < 1 || inputs > maxInputs || steps < 1 || steps > maxSteps || results < 1 || results > maxResults {
		return fmt.Errorf("invalid row projection budget (%d/%d inputs, %d/%d steps, %d/%d results)", inputs, maxInputs, steps, maxSteps, results, maxResults)
	}
	return nil
}

// Expansion retains an earlier failed inspection even after a new strategy
// becomes possible. All capabilities describe pure compiler transformations.
// Only the enclosing Contract can authorize an effect.
type Expansion struct {
	Stage      string      `json:"stage"`
	Diagnostic string      `json:"diagnostic"`
	Passed     []string    `json:"passed"`
	Missing    []string    `json:"missing"`
	Inputs     []string    `json:"inputs,omitempty"`
	Targets    []string    `json:"targets,omitempty"`
	Operators  []Transform `json:"operators,omitempty"`
}

// Transform is a production of a backend's finite grammar. Every input
// must have been produced by an earlier step or the inspected declaration.
type Transform struct {
	Name     string   `json:"name"`
	Requires []string `json:"requires"`
	Produces string   `json:"produces"`
}

// Select retains only productions that could contribute to these targets.
// Unrelated vocabulary changes must not invalidate a pending checkpoint.
// Preserve declaration order so the backend's preferences remain stable.
func (e *Expansion) Select(grammar []Transform, enabled []string) {
	e.Operators = nil
	needed := map[string]bool{}
	pending := slices.Clone(e.Targets)
	for len(pending) > 0 {
		goal := pending[0]
		pending = pending[1:]
		if needed[goal] || slices.Contains(e.Inputs, goal) {
			continue
		}
		needed[goal] = true
		for _, op := range grammar {
			if op.Produces == goal && slices.Contains(enabled, op.Name) {
				pending = append(pending, op.Requires...)
			}
		}
	}
	for _, op := range grammar {
		if needed[op.Produces] && slices.Contains(enabled, op.Name) {
			op.Requires = slices.Clone(op.Requires)
			e.Operators = append(e.Operators, op)
		}
	}
}

// Compose resolves prerequisite goals recursively. Select the first
// complete derivation in backend preference order. Share common subplans,
// backtrack on unavailable inputs and never use a cycle as evidence.
func (e *Expansion) Compose() ([]string, error) {
	if e == nil {
		return nil, nil
	}
	if e.Stage == "" || e.Diagnostic == "" || len(e.Missing) == 0 || len(e.Passed) == 0 ||
		len(e.Targets) == 0 || len(e.Targets) > 32 || len(e.Operators) > 64 || len(e.Inputs) == 0 || len(e.Inputs) > 32 {
		return nil, fmt.Errorf("incomplete or oversized expansion")
	}
	valid := func(key string) bool { return len(key) <= 80 && ident.MatchString(key) }
	checkKeys := func(keys []string) bool {
		for i, key := range keys {
			if !valid(key) || slices.Contains(keys[:i], key) {
				return false
			}
		}
		return true
	}
	if !checkKeys(e.Inputs) || !checkKeys(e.Targets) {
		return nil, fmt.Errorf("invalid or duplicate expansion inputs or targets")
	}
	byResult := map[string][]Transform{}
	names := map[string]bool{}
	for _, op := range e.Operators {
		if !valid(op.Name) || names[op.Name] || !valid(op.Produces) || len(op.Requires) == 0 || len(op.Requires) > 16 || !checkKeys(op.Requires) {
			return nil, fmt.Errorf("invalid compiler primitive %q", op.Name)
		}
		names[op.Name] = true
		byResult[op.Produces] = append(byResult[op.Produces], op)
	}
	var steps []string
	available := slices.Clone(e.Inputs)
	visiting := map[string]bool{}
	budget := 4096
	var solve func(string) error
	solve = func(goal string) error {
		budget--
		if budget < 0 {
			return fmt.Errorf("expansion search budget exhausted")
		}
		if !valid(goal) || visiting[goal] {
			return fmt.Errorf("invalid or cyclic prerequisite %q", goal)
		}
		if slices.Contains(available, goal) {
			return nil
		}
		visiting[goal] = true
		defer delete(visiting, goal)
		var failure error
		for _, op := range byResult[goal] {
			n, m := len(available), len(steps)
			for _, in := range op.Requires {
				if failure = solve(in); failure != nil {
					break
				}
			}
			if failure == nil {
				available = append(available, goal)
				steps = append(steps, op.Name)
				return nil
			}
			available, steps = available[:n], steps[:m]
		}
		if failure != nil {
			return fmt.Errorf("%s requires %w", goal, failure)
		}
		return fmt.Errorf("missing compiler primitive for %s", goal)
	}
	for _, target := range e.Targets {
		if err := solve(target); err != nil {
			return nil, err
		}
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("no compiler transformation for %s", strings.Join(e.Targets, ", "))
	}
	return steps, nil
}
