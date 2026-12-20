package learn

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

func namesSymbol(focus, symbol string) bool {
	for _, name := range strings.FieldsFunc(focus, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.')
	}) {
		if strings.EqualFold(strings.TrimSuffix(name, "."), symbol) {
			return true
		}
	}
	return false
}

// A guarded action projection is measured from a checked executable offer.
// General discovery cannot approve it, including when several commands
// happen to share the projected decision.
func (q *synthesisQueue) actionProjection(id string, o synthesis.Offer) bool {
	if o.Rows != nil {
		return true
	}
	a := q.catalog.Inspections[id]
	return o.Live != nil && o.Live.Projection != nil && a != nil && a.Parts != nil
}

// pathProjection only enables measurements when the scoped inventory
// has already checked the parser ports, effects and typed source evidence.
// A shared helper must describe exactly the same decision at every use.
func (q *synthesisQueue) pathProjection(symbol string) *synthesis.RowProgram {
	if q == nil || q.catalog == nil || q.st == nil {
		return nil
	}
	var found *synthesis.RowProgram
	owners := q.st.Scope
	if q.symbolOwners != nil {
		owners = q.symbolOwners[symbol]
	}
	for _, id := range owners {
		r := q.catalog.Lookup(id)
		if r == nil || !r.Projected() || r.Profile == "" || len(r.Missing) != 0 || q.deferredOperation(id) {
			continue
		}
		if p, ok := r.Runtime.Path.Projections[symbol]; ok {
			if found != nil && !reflect.DeepEqual(*found, p) {
				return nil
			}
			found = &p
		}
	}
	return found
}

// An existing configured project can opt in to just the composition queue.
// Only the live, trusted preflight may offer a composition.
func compositionChoices(ctx context.Context, m *manifest.Manifest, opts Options, pin *oracle.Pin, c *contract.Contract, focus string) ([]milestoneCandidate, error) {
	indexed := focus
	parent, suffix, branch := strings.Cut(focus, ".condition.branch")
	branch = branch && opts.synthesisQueue.pathProjection(focus) != nil
	if branch {
		indexed = parent
	} // A void callback can own a checked predicate.
	index, err := indexSourceForProbe(m.Path(m.Oracle.Path), false, indexed)
	if err != nil {
		return nil, err
	}
	// A command's decision can be a statement projection, e.g. the
	// error branch after a message receive. Resolve only that owner's
	// files and run the same location checks as ordinary discovery.
	if branch {
		// A worker-acquired branch is scoped to the verified executable
		// inventory. Index it in isolation, even if an ordinary statement
		// observation already uses the containing if statement.
		var line int
		if prefix, part, ok := strings.Cut(suffix, "_"); ok {
			var ordinal int
			if _, err := fmt.Sscanf(part, "%d", &ordinal); err != nil || ordinal < 2 || ordinal > 8 || fmt.Sprint(ordinal) != part {
				return nil, fmt.Errorf("invalid measured operand %q", focus)
			}
			suffix = prefix
		}
		if _, err := fmt.Sscanf(suffix, "%d", &line); err != nil || line < 1 || fmt.Sprint(line) != suffix {
			return nil, fmt.Errorf("invalid measured branch %q", focus)
		}
		for _, file := range index.paths {
			if !slices.ContainsFunc(index.goDecls[file], func(d sourceDeclaration) bool { return d.Symbol == parent }) {
				continue
			}
			loc := branchLocation(file, index.files[file], line, focus)
			if loc.parent != parent || loc.condition == "" {
				continue
			}
			loc.end = loc.conditionEnd
			index.goDecls[file] = append(index.goDecls[file], sourceDeclaration{Symbol: focus, Line: line, Arity: -1, statement: loc})
		}
	} else if strings.Count(focus, ".") >= 2 {
		var scope []string
		for _, path := range index.paths {
			if slices.ContainsFunc(index.goDecls[path], func(d sourceDeclaration) bool {
				return strings.HasPrefix(focus, d.Symbol+".")
			}) {
				scope = append(scope, path)
			}
		}
		if len(scope) > 0 {
			if err := discoverStatements(ctx, m, index, scope); err != nil {
				return nil, err
			}
		}
	}
	known := map[string]bool{}
	for _, s := range c.Symbols {
		known[s.ID] = true
	}
	var choices []discoveryChoice
	var focused []discoveryChoice
	for _, file := range index.paths {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		for _, d := range index.goDecls[file] {
			match := namesSymbol(focus, d.Symbol)
			if !d.Method && !match || known[d.Symbol] {
				continue
			}
			row := discoveryChoice{ID: fmt.Sprintf("%s:%d", file, d.Line), Symbol: d.Symbol, Source: file, Line: d.Line}
			if q := opts.synthesisQueue; match && q != nil && q.catalog != nil {
				row.ActionProjection = q.pathProjection(d.Symbol) != nil
				for id, o := range q.catalog.Offers {
					if o.Helper.Symbol == d.Symbol && o.Helper.Source == file && o.Helper.Line == d.Line &&
						q.actionProjection(id, o) {
						row.ActionProjection = true
						break
					}
				}
			}
			choices = append(choices, row)
			if match {
				focused = append(focused, row)
			}
		}
	}
	if focus != "" {
		choices = focused
	}
	if len(choices) == 0 {
		return nil, nil
	}
	// A whole action is measured only after its guarded offer passed
	// validation. Never share its positive readiness with symbol discovery.
	if slices.ContainsFunc(choices, func(c discoveryChoice) bool { return c.ActionProjection }) {
		opts.probePreflight = nil
	}
	report, err := probeResults(ctx, m, opts, pin.Digest, choices)
	if err != nil {
		return nil, err
	}
	var eligible []milestoneCandidate
	for _, choice := range choices {
		offer := report[choice.ID]
		if len(focused) > 0 && preparedProbe(m, offer) {
			eligible = append(eligible, milestoneCandidate{Symbol: choice.Symbol, Source: choice.Source, Line: choice.Line, synthesisProbe: true})
			continue
		}
		if !composableProbe(offer) {
			if len(focused) > 0 {
				return nil, &adapterCapabilityError{Capability: offer.Capability, Diagnostic: choice.Symbol + " " + offer.Diagnostic}
			}
			continue
		}
		eligible = append(eligible, milestoneCandidate{Symbol: choice.Symbol, Source: choice.Source, Line: choice.Line, design: &offer})
	}
	return eligible, nil
}

func preparedProbe(m *manifest.Manifest, offer probeReadiness) bool {
	return offer.Ready && offer.PreparedInputs && m.Goal.AdapterRepair.Prepare != nil
}

func composableProbe(offer probeReadiness) bool {
	return !offer.Ready && offer.Composition != nil && len(offer.Design) > 0 && len(offer.Design) <= 8192 && offer.Capability != ""
}

func composeSymbol(ctx context.Context, m *manifest.Manifest, opts Options, pin *oracle.Pin, symbol string) error {
	c, err := refreshedContractContext(ctx, m, pin)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(c.Symbols, func(s *contract.Symbol) bool { return s.ID == symbol }) {
		candidates, err := compositionChoices(ctx, m, opts, pin, c, symbol)
		if err != nil {
			return err
		}
		if len(candidates) != 1 || candidates[0].Symbol != symbol {
			return fmt.Errorf("%s needs a unique declaration and compatible probe capability", symbol)
		}
		candidate := &candidates[0]
		if candidate.design != nil && (!synthesisModel(opts) || m.Goal.AdapterRepair.Design == nil) {
			return fmt.Errorf("configure a DSPi model and adapter design compiler for %s", symbol)
		}
		opts.report("adapters", "Composing a probe for %s", symbol)
		if err := opts.synthesisQueue.prepareActionProbes(ctx, m, opts, pin, c, candidate); err != nil {
			return err
		}
		c, err = refreshedContractContext(ctx, m, pin)
		if err != nil {
			return err
		}
	}
	if !slices.ContainsFunc(c.Symbols, func(s *contract.Symbol) bool { return s.ID == symbol }) {
		return fmt.Errorf("missing registration for %s", symbol)
	}
	if err := synthesisJSON(m, m.Oracle.Inventory.Contract, c); err != nil {
		return err
	}
	opts.report("verified", "Registered %s after independent checks, existing probe replay and project verification", symbol)
	return nil
}

func verifySynthesis(ctx context.Context, m *manifest.Manifest) error {
	report, err := gate.VerifyContext(ctx, m, gate.VerifyOptions{RequireToolchains: true})
	if err != nil {
		return err
	}
	for _, step := range report.Steps {
		if step.Failed() {
			return fmt.Errorf("%s failed: %s", step.Name, clipTraceText(strings.Join(step.Lines, "\n"), 2048))
		}
	}
	return nil
}

func independentCompositionChecks(ctx context.Context, stage *manifest.Manifest, s *contract.Symbol, rows [][]json.RawMessage, projected bool) error {
	choice := discoveryChoice{ID: fmt.Sprintf("%s:%d", s.Source, s.Line), Source: s.Source, Line: s.Line, Signature: s.Signature, Symbol: s.ID}
	var report map[string]probeReadiness
	if err := runProbeQuery(ctx, stage, stage.Goal.AdapterRepair.Preflight, []discoveryChoice{choice}, &report); err != nil {
		return err
	}
	var independent [][]json.RawMessage
	for _, extra := range report[choice.ID].AdditionalCases {
		if !slices.ContainsFunc(rows, func(row []json.RawMessage) bool {
			return sameDesignRows([][]json.RawMessage{row}, [][]json.RawMessage{extra})
		}) {
			independent = append(independent, extra)
		}
	}
	if len(independent) == 0 {
		// A closed boolean product can be exhaustively measured. Every
		// assignment must have executed twice. Never manufacture an
		// independent case by changing whitespace or adding extra fields.
		if exhaustiveBooleanRecord(s.Signature, rows) {
			return nil
		}
		return fmt.Errorf("no independent edge cases supplied for %s", s.ID)
	}
	input, err := json.Marshal(independent)
	if err != nil {
		return err
	}
	probe := oracle.Probe
	if projected && stage.Oracle.ProjectionRows > 0 {
		// Avoid installing an adapter whose combined fixture set cannot
		// later be replayed by the registered probe.
		all, err := json.Marshal(slices.Concat(rows, independent))
		if err != nil {
			return err
		}
		if err := oracle.ValidateProjectionInput(stage, all); err != nil {
			return fmt.Errorf("combined projection for %s: %w", s.ID, err)
		}
		probe = oracle.ProjectionProbe
	}
	left, err := probe(ctx, stage, s.ID, FuncNameFor(s.ID), input)
	if err != nil {
		return err
	}
	right, err := probe(ctx, stage, s.ID, FuncNameFor(s.ID), input)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(left, right) {
		return fmt.Errorf("%s changed on repeated independent cases", s.ID)
	}
	return nil
}

func verifyComposition(ctx context.Context, m, stage *manifest.Manifest, pin *oracle.Pin, inventory []*contract.Symbol, q *synthesisQueue) error {
	// The installer stages only the probe sources. Overlay the checked edits
	// on a full project so existing executable bindings can be rebuilt too.
	full, err := stageSynthesis(ctx, m, pin)
	if err != nil {
		return err
	}
	defer full.close()
	if err := full.applyPreview(q); err != nil {
		return err
	}
	view := full.project
	for _, name := range stage.Goal.AdapterRepair.Edit {
		file, err := readAdapterFile(stage.Path(name))
		if err != nil {
			return err
		}
		if err := writeAdapterFile(view.Path(name), file.data, file.mode); err != nil {
			return err
		}
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil {
		return err
	}
	c.Sync(inventory, m.TargetNames(), contract.OracleRef{Name: m.Oracle.Name, Digest: pin.Digest})
	if err := c.Save(view.Path(view.Oracle.Inventory.Contract)); err != nil {
		return err
	}
	return verifySynthesis(ctx, view)
}
