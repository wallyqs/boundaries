package learn

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// A missing decision used by several trusted offers already has a path
// to execution. Link the review ahead of the ordinary shared adapter/IR
// jobs instead of creating another probe per command or waiting for idle.
func (q *synthesisQueue) linkSharedHelpers(ctx context.Context, symbols map[string]*contract.Symbol) error {
	q.sharedHelpers = nil
	if q.st.Phase != "all" || q.catalog.Surface != "cli" || q.inv == nil || q.steer.Paused || q.steer.PauseBeforeRepair ||
		q.steer.Mode == WorkDiscover || !synthesisModel(q.opts) || !compositionProject(q.m) ||
		(q.st.Standalone && !capabilityFocus(q.st.Focus)) || !q.m.Goal.ReviewWhenBlocked {
		return nil
	}
	uses := map[synthesis.ActionHelper]int{}
	for _, op := range q.st.Scope {
		o, ok := q.catalog.Offers[op]
		// A row or conditional action has already passed the driver’s
		// source checks. Its probe needs the scoped composition preflight.
		// A helper-only preflight must reject that same probe by design.
		if ok && symbols[o.Helper.Symbol] == nil && !q.deferredOperation(op) && !q.actionProjection(op, o) {
			uses[o.Helper]++
		}
	}
	for h, n := range uses {
		if n < 2 {
			delete(uses, h)
		}
	}
	if len(uses) == 0 {
		return nil
	}
	plan, err := q.loadCapabilityPlan()
	if err != nil {
		return err
	}
	var unavailable map[string]string
	if q.requireCapabilitySupport() {
		unavailable, err = q.preflightHelpers(ctx, plan, symbols)
		if err != nil {
			return err
		}
	}
	q.sharedHelpers = map[string]string{}
	for i := range plan.Milestones {
		m := &plan.Milestones[i]
		if m.Helper == nil || uses[*m.Helper] < 2 {
			continue
		}
		t := q.reviewTask(m)
		t.Reason = unavailable[m.Helper.Symbol]
		if q.steer.Deferred[m.Helper.Symbol] {
			t.Reason = "Deferred by steering"
		}
		q.sharedHelpers[m.Helper.Symbol] = q.add(t, m.Review != nil && t.Reason == "", func(ctx context.Context) error {
			return q.capabilityReview(ctx, plan, m)
		})
	}
	return q.saveCapabilities(ctx, plan)
}

func (q *synthesisQueue) reviewTask(m *capabilityMilestone) SynthesisTask {
	return SynthesisTask{Shared: true, Stage: "discovery", Name: m.ID, Operations: m.Commands, Needs: m.Needs,
		Inputs: synthesisHash(m.Evidence, q.opts.ReviewPlanner, capabilityInstructions)}
}

func (q *synthesisQueue) projectionReady(p *synthesis.ConsumerProjection, symbols map[string]*contract.Symbol) bool {
	return p.Implemented(symbols[p.Caller.Symbol], q.catalog.Target) && q.proof != nil && q.proof.bindings[p.Decision.Function] == p.Caller.Symbol
}

func (q *synthesisQueue) helperSymbols() (map[string]*contract.Symbol, error) {
	symbols := map[string]*contract.Symbol{}
	if !compositionProject(q.m) {
		return symbols, nil
	}
	c, err := contract.Load(q.m.Path(q.m.Oracle.Inventory.Contract))
	if os.IsNotExist(err) {
		return symbols, nil
	}
	if err != nil {
		return nil, err
	}
	if c.Oracle.Digest != q.pin.Digest {
		return nil, fmt.Errorf("stale contract for shared capability work")
	}
	for _, s := range c.Symbols {
		symbols[s.ID] = s
	}
	return symbols, nil
}

// Check missing declarations in a single read-only query before spending
// a review on them. Reuse discovery's cache, which expires on a change to
// the oracle, probe compiler or registry. Installation rechecks the offer.
func (q *synthesisQueue) preflightHelpers(ctx context.Context, plan *capabilityPlan, symbols map[string]*contract.Symbol) (map[string]string, error) {
	if !compositionProject(q.m) {
		return nil, nil
	}
	var choices []discoveryChoice
	for i := range plan.Milestones {
		m := &plan.Milestones[i]
		h := m.Helper
		if h == nil || !m.directProbe() || symbols[h.Symbol] != nil || !q.matchesCapability(m) || q.steer.Deferred[h.Symbol] {
			continue
		}
		choices = append(choices, discoveryChoice{ID: fmt.Sprintf("%s:%d", h.Source, h.Line), Source: h.Source, Line: h.Line, Symbol: h.Symbol})
	}
	if len(choices) == 0 {
		return nil, nil
	}
	if q.opts.probePreflight == nil {
		q.opts.probePreflight = &probePreflightCache{}
	}
	report, err := probeResults(ctx, q.m, q.opts, q.pin.Digest, choices)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	blocked := map[string]string{}
	for _, c := range choices {
		offer, ok := report[c.ID]
		switch {
		case !ok && err != nil:
			blocked[c.Symbol] = "Probe preflight failed: " + clipTraceText(redactTraceText(err.Error()), 240)
		case preparedProbe(q.m, offer), composableProbe(offer) && q.m.Goal.AdapterRepair.Design != nil:
			continue
		case offer.Diagnostic != "":
			blocked[c.Symbol] = clipTraceText(offer.Diagnostic, 240)
		case offer.Capability != "":
			blocked[c.Symbol] = "Needs probe support for " + offer.Capability
		default:
			blocked[c.Symbol] = "No prepared inputs or composable probe for " + c.Symbol
		}
	}
	return blocked, nil
}

// Helpers that have no complete action offer can still be measured by
// the project's trusted probe compiler. Acquiring a helper never grants
// permission for an SDK operation. Propose only the exact pinned symbol.
func (q *synthesisQueue) helperJob(t *SynthesisTask, m *capabilityMilestone, s *contract.Symbol, version string) func(context.Context) error {
	h := m.Helper
	name := h.Symbol
	t.Inputs = synthesisHash(m.Evidence, m.Roles, m.Review, s, version)
	if !m.directProbe() {
		t.Reason = strings.Join(m.Roles, "/") + " · " + strings.Join(m.Needs, ", ")
		return nil
	}
	if !compositionProject(q.m) {
		t.Reason = "Needs trusted oracle probe support for " + name
		return nil
	}
	if q.steer.Deferred[name] || q.steer.PauseBeforeRepair {
		t.Reason = "Shared helper changes paused by steering"
		return nil
	}
	// An action with a checked offer is already waiting on the exact same
	// probe in the standard graph. A failed attempt there is authoritative.
	for _, stage := range []string{"adapters", "ir"} {
		id := stage + "/" + name
		if prior := q.st.Tasks[id]; q.seen[id] && prior != nil && prior.Status != "verified" {
			t.Reason = "Waiting for " + id + ". " + prior.Reason
			return nil
		}
	}
	if s == nil {
		t.Stage = "adapters"
		return func(ctx context.Context) error { return composeSymbol(ctx, q.m, q.opts, q.pin, name) }
	}
	if s.Source != h.Source || s.Line != h.Line || m.Projection != nil && s.Signature != m.Projection.Signature {
		t.Reason = "Probe registration differs from the pinned declaration for " + name
		return nil
	}
	if claim := s.Targets[q.catalog.Target]; claim != nil && claim.Status == contract.Implemented {
		t.Reason = claim.Binding + " is registered. Needs a verified action binding for dependent commands"
		return nil
	}
	if !plannedOnAllTargets(s, q.m.TargetNames()) {
		t.Reason = "Review target claims for " + name
		return nil
	}
	t.Stage = "ir"
	return func(ctx context.Context) error { return learnRegistered(ctx, q.m, q.opts, q.pin, s) }
}

// An explicitly selected helper with trusted offers uses the exact same
// stage rotation, rejection keys and independent action checks as work.
func (q *synthesisQueue) selectHelperActions(ctx context.Context, limit int) (bool, error) {
	plan, err := q.loadCapabilityPlan()
	if err != nil {
		return false, err
	}
	for i := range plan.Milestones {
		m := &plan.Milestones[i]
		if m.ID != q.st.Focus || m.Helper == nil {
			continue
		}
		var ids []string
		for _, id := range m.Commands {
			if o, ok := q.catalog.Offers[id]; ok && o.Helper == *m.Helper && !q.deferredOperation(id) {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		q.st.Scope = append([]string{synthesis.ApplicationID}, ids...)
		if err := q.run(ctx, limit, q.graph); err != nil {
			return true, err
		}
		if q.st.Status == "complete" {
			if _, err := q.capabilityGraph(ctx); err != nil {
				return true, err
			}
			return true, q.st.save(q.m)
		}
		return true, nil
	}
	return false, nil
}

func verifiedHelperUse(c *synthesis.Catalog, m *capabilityMilestone, r *synthesis.Route) bool {
	if m.Projection != nil {
		return synthesisHash(r) == synthesisHash(c.Lookup(r.ID)) && slices.ContainsFunc(r.Extensions, func(b synthesis.FlagBinding) bool {
			return b.Projection != nil && b.Source == m.Projection.Source && b.Port == m.Projection.Port && synthesisHash(b.Projection) == synthesisHash(m.Projection.Decision)
		})
	}
	o, ok := c.Offers[r.ID]
	return ok && o.Helper == *m.Helper && r.Runtime != nil && r.Runtime.Rule != nil && synthesisHash(r) == synthesisHash(c.Lookup(r.ID)) &&
		slices.ContainsFunc(r.Decisions, func(d synthesis.Decision) bool {
			return d.Symbol == m.Helper.Symbol && d.Function == "@"+FuncNameFor(d.Symbol)
		})
}

// Older inventories may lack classifications. Preserve their existing
// preflight, but never synthesize an accessor or handle as a public value.
func (m capabilityMilestone) directProbe() bool {
	return len(m.Roles) == 0 || slices.Contains(m.Roles, synthesis.DecisionUse)
}
func (m capabilityMilestone) helperNeeds() []string {
	name := m.Helper.Symbol
	if p := m.Projection; p != nil {
		return []string{"observe " + p.Origin + "." + p.Field + " via " + p.API, "adapters/" + name, "ir/" + name, "shell/" + p.Source, "differential acceptance"}
	}
	if m.directProbe() {
		return []string{"adapters/" + name, "ir/" + name}
	}
	var needs []string
	for _, role := range m.Roles {
		switch role {
		case synthesis.ConfigurationUse:
			needs = append(needs, "observe effective fields at consumers of "+name)
		case synthesis.ResourceUse:
			needs = append(needs, "checked acquisition, reuse and cleanup for "+name)
		case synthesis.EffectUse:
			needs = append(needs, "authorized host operation and independent observation for "+name)
		default:
			needs = append(needs, "resolve the pinned call path for "+name)
		}
	}
	return needs
}
