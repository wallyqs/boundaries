package learn

import (
	"fmt"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// The adapter can expose a different call shape from the source function.
// Use only the live goal, contract, pin and measurements to choose work.
// A saved inventory is never authority to create or change a binding.
func measuredRoadmap(m *manifest.Manifest, opts Options, c *contract.Contract, source *sourceIndex, bindings map[string]string, oracles map[string]bool) ([]milestoneCandidate, error) {
	if opts.discovery != nil || opts.discoveryPlan == nil || !opts.discoveryPlan.Declared || len(opts.goalSymbols) == 0 {
		return nil, nil
	}
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return nil, err
	}
	byName := map[string][]*conformance.Case{}
	for _, row := range cases {
		byName[row.Function] = append(byName[row.Function], row)
	}
	var result []milestoneCandidate
	for _, id := range opts.goalSymbols {
		name := FuncNameFor(id)
		rows := byName[name]
		if len(rows) == 0 || opts.discoverySkip[id] {
			continue
		}
		i := slices.IndexFunc(c.Symbols, func(s *contract.Symbol) bool { return s.ID == id })
		if i < 0 {
			continue
		}
		s := c.Symbols[i]
		if s.Kind != "func" && s.Kind != "method" || !plannedOnAllTargets(s, m.TargetNames()) {
			continue
		}
		if _, ok := bindings[name]; ok || oracles[s.Source+":"+s.ID] {
			continue
		}
		d, err := (declaredFunction{Symbol: s, milestone: "roadmap"}).resolve(source)
		if err != nil {
			return nil, err
		}
		result = append(result, milestoneCandidate{
			Symbol: id, Source: s.Source, Line: d.Line, declaration: d, Measured: len(rows),
			Reason: fmt.Sprintf("The pinned adapter already measured %d cases. The fixture call shape is @%s(%s) -> %s%s.", len(rows), name, inferParams(rows), inferReturn(rows), throwsText(anyError(rows))),
		})
	}
	return result, nil
}

func (opts Options) useMeasured(focus string, choices []milestoneCandidate) bool {
	if opts.workRun == nil || len(choices) == 0 || len(choices) != len(opts.goalSymbols) {
		return false
	}
	return len(choices) == 1 || strings.TrimSpace(focus) == "" && strings.TrimSpace(opts.steeringGuidance) == ""
}
