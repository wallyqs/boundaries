package learn

import (
	"fmt"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/ircompat"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
)

// proposalScope is the public, read-only part of one unresolved decision.
// It is a projection of the actual verifier vocabulary, never another
// language or a way for the model to define a new operation. References
// and choices stay in the surrounding project-specific input.
type proposalScope struct {
	Version     string             `json:"ir_version"`
	At          synthesis.Location `json:"source_span"`
	Operations  []string           `json:"operations"`
	Obligations []string           `json:"obligations"`
}

func proposalFor(phase ir.Phase, at synthesis.Location, ops, obligations []string) (proposalScope, error) {
	scope := proposalScope{Version: ir.Version, At: at, Obligations: obligations}
	for _, name := range ops {
		spec, err := ir.ResolveOperation(ir.Pos{File: at.Source, Line: at.Line, Col: 1}, name, ir.Version, phase, ir.Directive)
		if err != nil {
			return proposalScope{}, err
		}
		scope.Operations = append(scope.Operations, fmt.Sprintf("%s(%s) -> %s", spec.Name, spec.Operands, spec.Result))
	}
	return scope, nil
}

// proposalFailure is constructed solely from the public typed contract.
// Never serialize an arbitrary verifier exception, model output, private
// source or a comparison failure into a retry. A counterexample names
// the failing public input or site and never its measured result.
type proposalFailure struct {
	Operation  string             `json:"operation"`
	At         synthesis.Location `json:"source_span"`
	Diagnostic string             `json:"diagnostic"`
	Input      string             `json:"development_input,omitempty"`
}

func (f *proposalFailure) Error() string {
	return fmt.Sprintf("%s:%d %s · %s", f.At.Source, f.At.Line, f.Operation, f.Diagnostic)
}

func driverLocation(t driverir.Task) synthesis.Location {
	if len(t.Sites) == 0 {
		return synthesis.Location{}
	}
	return synthesis.Location{Source: t.Sites[0].Source, Line: t.Sites[0].Line}
}

func driverScope(t driverir.Task) (proposalScope, error) {
	c := t.Contract
	ops := []string{"driver.field", "driver.variations", "oracle.observe"}
	for _, step := range append(c.Sequence(), c.Grant.Release) {
		ops = append(ops, ircompat.DriverOperation(step))
	}
	// Show the legal vocabulary separately from an accepted ordering.
	slices.Sort(ops)
	return proposalFor(ir.DriverPhase, driverLocation(t), ops, driverir.Observations())
}

// Accept old, unqualified proposals which use the contract's fixed
// cleanup. A typed edit has to discharge the cleanup obligation explicitly.
// Both encodings go through the same structural and backend checks.
func driverSteps(t driverir.Task, text string) ([]string, *proposalFailure) {
	steps := csvNames(text)
	c := t.Contract
	sequence := c.Sequence()
	typed := strings.Contains(text, ".")
	fail := func(op, diagnostic, input string) ([]string, *proposalFailure) {
		return nil, &proposalFailure{op, driverLocation(t), diagnostic, input}
	}
	for i, step := range sequence {
		op := ircompat.DriverOperation(step)
		want := step
		if typed {
			want = op
		}
		if i >= len(steps) || steps[i] != want {
			return fail(op, fmt.Sprintf("step %d does not satisfy the authorized effect order", i+1), fmt.Sprintf("effect site %d", i+1))
		}
	}
	release := ircompat.DriverOperation(c.Grant.Release)
	if typed && (len(steps) != len(sequence)+1 || steps[len(sequence)] != release) ||
		!typed && len(steps) != len(sequence) {
		return fail(release, "expected one matching finally action on success and every failure after acquisition", "failed read after "+c.Grant.Ownership)
	}
	return sequence, nil
}

func driverAuthority(t driverir.Task, pin string) error {
	if t.State != driverir.Ready {
		return fmt.Errorf("host.read %s · %s · %s · next, %s", t.API, t.State, t.Reason, t.Next)
	}
	if t.Pin != pin || t.ID != t.Key() || t.Evidence != t.Basis(pin) {
		return fmt.Errorf("oracle.driver %s · stale permissions or source evidence", t.API)
	}
	if err := t.Check(); err != nil {
		return fmt.Errorf("driver.contract %s · %w", t.API, err)
	}
	return nil
}

func (x extensionCandidate) captureSlots() []int {
	var ids []int
	for _, c := range x.app.Match.Captures {
		ids = append(ids, c.Slot)
	}
	return ids
}

// Only same-type alternatives leave a destination ambiguous at this
// stage. Source position and retained operands still decide the verdict.
func (x extensionCandidate) ambiguousFields() map[string]bool {
	first := map[string]string{}
	ambiguous := map[string]bool{}
	for _, b := range x.plan.Bindings {
		if prior, ok := first[b.Type]; ok && prior != b.Field {
			ambiguous[b.Type] = true
		}
		first[b.Type] = b.Field
	}
	return ambiguous
}

func (x extensionCandidate) bindingScope() (proposalScope, error) {
	ops := []string{"command.argument", "host.effect", "oracle.require"}
	if len(x.app.Match.Captures) > 0 {
		ops = append(ops, "extension.capture")
	}
	return proposalFor(ir.BindingPhase, synthesis.Location{Source: x.app.File, Line: x.app.Line}, ops, x.plan.Observations)
}

func (x extensionCandidate) mismatch(op string, pos int, diagnostic string) *proposalFailure {
	f := &proposalFailure{Operation: op, At: synthesis.Location{Source: x.app.File, Line: x.app.Line}, Diagnostic: diagnostic, Input: fmt.Sprintf("position %d", pos)}
	switch op {
	case "extension.capture":
		if pos <= len(x.app.Match.Captures) {
			c := x.app.Match.Captures[pos-1]
			f.Input = fmt.Sprintf("source step %d argument %d", c.Step, c.Argument)
			for i, site := range x.source.Rule.Calls {
				if site.Step == c.Step && i < len(x.app.caller.Sites) {
					f.At.Line = x.app.caller.Sites[i].Line
					break
				}
			}
		}
	case "command.argument":
		if pos <= len(x.plan.Bindings) {
			v := x.plan.Bindings[pos-1]
			f.Input = v.Name + " (" + v.Type + ")"
			if v.Line > 0 {
				f.At.Line = v.Line
			}
		}
	case "host.effect":
		calls := x.derive().Calls
		if pos <= len(calls) {
			v := x.sites()[calls[pos-1]-1]
			f.Input = v.API
			f.At.Line = v.Line
		}
	}
	return f
}
