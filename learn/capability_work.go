package learn

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/provenance"
)

// Capability progress is separate from command coverage. Adding a global
// flag to nineteen actions should never report nineteen new actions.
type CapabilityProgress struct {
	Dependencies *DependencyProgress `json:"dependencies,omitempty"`
	Total        int                 `json:"total"`
	Proposed     int                 `json:"proposed"`
	Unreviewed   int                 `json:"unreviewed"`
	Ready        int                 `json:"ready"`
	Blocked      int                 `json:"blocked"`
	Verified     int                 `json:"verified"`
	Bindings     int                 `json:"verified_bindings"`
	Scenarios    int                 `json:"verified_scenarios"`
	Active       string              `json:"active,omitempty"`
	Next         string              `json:"next,omitempty"`
	Blocker      string              `json:"blocker,omitempty"`

	// Runtime scheduling hints. Rebuild from trusted inputs on resume.
	nextSupported bool
	retryAt       time.Time
}

func (p CapabilityProgress) Summary() string {
	text := fmt.Sprintf("Shared capabilities  %d/%d verified · %d bindings · %d checks · %d awaiting review · %d proposed · %d ready to implement · %d blocked", p.Verified, p.Total, p.Bindings, p.Scenarios, p.Unreviewed, p.Proposed, p.Ready, p.Blocked)
	if p.Active != "" {
		text += " · " + p.Active
	}
	return text
}

func capabilityFocus(focus string) bool {
	return strings.HasPrefix(focus, "--") || strings.HasPrefix(focus, "flag:") || strings.HasPrefix(focus, "host:") || strings.HasPrefix(focus, "helper:")
}

func (q *synthesisQueue) matchesCapability(m *capabilityMilestone) bool {
	f := q.st.Focus
	if f == "" || strings.EqualFold(f, "focus on executable commands") {
		return true
	}
	if capabilityFocus(f) {
		matches := func(id string) bool { return f == id || strings.HasPrefix(f, "--") && strings.HasSuffix(id, ":"+f) }
		return matches(m.ID) || m.Projection != nil && matches(m.Projection.Source)
	}
	return slices.ContainsFunc(m.Commands, func(id string) bool { return slices.Contains(q.st.Scope, id) })
}

func (q *synthesisQueue) capabilityPriority(m *capabilityMilestone, supported bool) int {
	priority := 0
	if supported {
		// A standing handoff can match every root flag. It must not
		// outrank a measurement that can actually run.
		priority += 8
	}
	if supported && (m.Helper == nil || m.Projection != nil) {
		priority += 2
	}
	if m.Review != nil {
		priority++
	}
	if slices.Contains(q.steer.Prefer, m.ID) || slices.ContainsFunc(m.Commands, func(id string) bool {
		return slices.Contains(q.steer.Prefer, id) || slices.Contains(q.steer.Prefer, q.inv.Lookup(id).Action) ||
			slices.ContainsFunc(q.handoffs, func(h CommandHandoff) bool { return h.Operation == id })
	}) {
		priority += 4
	}
	return priority
}

func (q *synthesisQueue) requireCapabilitySupport() bool {
	return !q.st.Standalone && q.m.Goal != nil && q.m.Goal.RequireCapabilitySupport
}

// One rule has one destination. Only offer ports that every affected
// branch can use. An unrelated effect with the same input type is not
// an alternative implementation of the selected capability.
type extensionScope struct {
	source               synthesis.FlagSource
	ports                []synthesis.FlagPort
	ids                  []string
	legacy, legacyChecks int
}

func (q *synthesisQueue) capabilityTargets(m *capabilityMilestone, program *synthesis.Catalog) (scope extensionScope, installed, checks int) {
	for _, f := range q.catalog.FlagSources {
		if f.ID() == m.ID {
			scope.source = f
			break
		}
	}
	uses := map[string]int{}
	for _, id := range m.Commands {
		r := program.Lookup(id)
		if r == nil {
			continue
		}
		if m.Helper != nil {
			if verifiedHelperUse(q.catalog, m, r) {
				installed++
				checks += len(r.Scenarios)
			}
			continue
		}
		if scope.source.Name == "" {
			continue
		}
		current := q.catalog.Lookup(id)
		if current == nil {
			continue
		}
		var existing string
		for _, b := range r.Extensions {
			if b.Source == m.ID && synthesisHash(r) == synthesisHash(current) {
				installed++
				checks += len(b.Checks)
				if b.Projection == nil {
					scope.legacy++
					scope.legacyChecks += len(b.Checks)
				}
				existing = b.Port
			}
		}
		base := baseForExtension(*r, m.ID)
		if synthesisHash(base) != synthesisHash(baseForExtension(*current, m.ID)) {
			continue
		}
		eligible := false
		for _, port := range q.catalog.FlagPorts {
			if existing != "" && port.ID() != existing {
				continue
			}
			if q.catalog.CanExtend(base, scope.source, port) {
				uses[port.ID()]++
				eligible = true
			}
		}
		if eligible {
			scope.ids = append(scope.ids, id)
		}
	}
	for _, port := range q.catalog.FlagPorts {
		if len(scope.ids) > 0 && uses[port.ID()] == len(scope.ids) {
			scope.ports = append(scope.ports, port)
		}
	}
	return
}

func (q *synthesisQueue) capabilityReview(ctx context.Context, plan *capabilityPlan, m *capabilityMilestone) error {
	src, err := indexSource(q.m.Path(q.m.Oracle.Path), true)
	if err != nil {
		return err
	}
	selected := map[string]bool{}
	if q.st.Focus != "" && !capabilityFocus(q.st.Focus) {
		for _, id := range q.st.Scope {
			selected[id] = true
		}
	}
	if err := q.proposeCapability(ctx, src, []*capabilityMilestone{m}, selected); err != nil {
		return err
	}
	return q.saveCapabilities(ctx, plan)
}

// Keep the executable queue intact. Only rebuild the capability portion,
// carrying forward the same rejection and retry keys as normal tasks.
func (q *synthesisQueue) capabilityGraph(ctx context.Context) (*CapabilityProgress, error) {
	plan, err := q.loadCapabilityPlan()
	if err != nil {
		return nil, err
	}
	program, err := boundRoutes(q.m, q.catalog)
	if err != nil {
		return nil, err
	}
	receipt, _ := synthesis.Current(q.m, program)
	audit := receipt != nil && q.m.GoShell() != nil && provenance.CheckShellReport(q.m, program, receipt) != nil
	symbols, err := q.helperSymbols()
	if err != nil {
		return nil, err
	}
	requireSupport := q.requireCapabilitySupport()
	var unavailable map[string]string
	if requireSupport {
		unavailable, err = q.preflightHelpers(ctx, plan, symbols)
		if err != nil {
			return nil, err
		}
	}
	version := adapterVersion(q.m, false)
	inputs, err := synthesis.Fingerprint(q.m)
	if err != nil {
		return nil, err
	}
	if q.seen == nil {
		q.resetGraph()
	}
	q.st.Order = slices.DeleteFunc(q.st.Order, func(id string) bool {
		if !q.st.Tasks[id].Shared {
			return false
		}
		delete(q.seen, id)
		delete(q.jobs, id)
		return true
	})
	progress := &CapabilityProgress{}
	if q.catalog.Dependencies != nil {
		if audit {
			receipt = nil
		}
		if err := q.refreshProof(inputs); err != nil {
			return nil, err
		}
		progress.Dependencies = dependencyProgress(q.catalog, program, receipt, q.proof, q.st)
	}
	now := time.Now()
	var retry string
	if capabilityFocus(q.st.Focus) {
		q.st.Scope = nil
	}
	best := -1
	for i := range plan.Milestones {
		m := &plan.Milestones[i]
		if !q.matchesCapability(m) {
			continue
		}
		if p := m.Projection; p != nil && capabilityFocus(q.st.Focus) && m.ID != q.st.Focus && q.projectionReady(p, symbols) {
			// The flag's measured prerequisite is complete. It is not an
			// additional request to implement every user of the mixed helper.
			continue
		}
		progress.Total++
		if capabilityFocus(q.st.Focus) {
			for _, op := range m.Commands {
				if !slices.Contains(q.st.Scope, op) {
					q.st.Scope = append(q.st.Scope, op)
				}
			}
		}
		scope, installed, checks := q.capabilityTargets(m, program)
		projection := q.catalog.Projection(m.ID)
		projectionReady := projection != nil && q.projectionReady(projection, symbols)
		if projectionReady && scope.legacy > 0 {
			// Keep the installed rule usable until the new projection has
			// passed replay. Upgrade every compatible branch in one trial.
			installed -= scope.legacy
			checks -= scope.legacyChecks
			if m.Implementation != nil && m.Implementation.Binding.Projection == nil {
				m.Implementation = nil
			}
		}
		if receipt != nil && !audit {
			progress.Bindings += installed
			progress.Scenarios += checks
		}
		verified := receipt != nil && !audit && installed == len(m.Commands)
		supported := len(scope.ids) >= 2 && len(scope.ids) > installed && len(scope.ports) > 0
		t := q.reviewTask(m)
		job := func(ctx context.Context) error { return q.capabilityReview(ctx, plan, m) }
		if verified {
			t.Stage, t.Artifact = "acceptance", receipt.SHA
			progress.Verified++
		} else if installed == len(m.Commands) {
			// A clone may contain the checked rule but no local executable
			// or audit. Recheck the single shared artifact without a model.
			t.Stage = "acceptance"
			t.Inputs = synthesisHash(inputs, m.Evidence, audit)
			if !q.st.Standalone {
				t.Reason = "Waiting for acceptance/" + synthesis.ApplicationID + " on the current artifact"
			}
			job = func(ctx context.Context) error {
				if audit {
					return auditInstalledShell(ctx, q.m, q.pin, q.opts, program, receipt)
				}
				return synthesizeApplication(ctx, q.m, q.pin, q.opts, q.catalog)
			}
		} else if m.Helper != nil && (m.Review != nil || requireSupport) {
			candidate := t
			candidate.Stage = "shell"
			implement := q.helperJob(&candidate, m, symbols[m.Helper.Symbol], version)
			if installed > 0 && receipt != nil {
				candidate.Reason = fmt.Sprintf("%d/%d actions verified. Remaining actions need trusted bindings", installed, len(m.Commands))
			}
			if reason := unavailable[m.Helper.Symbol]; reason != "" && candidate.Reason == "" {
				candidate.Reason = reason
			}
			supported = candidate.Reason == "" && implement != nil
			if m.Review == nil {
				t.Reason = candidate.Reason
			} else {
				progress.Proposed++
				t, job = candidate, implement
			}
		} else if m.Review != nil || requireSupport {
			if m.Review != nil {
				progress.Proposed++
				t.Stage = "shell"
				t.Inputs = synthesisHash(inputs, m.Evidence, m.Review, scope.source, scope.ports, scope.ids, projection, projectionReady, proposeExtension)
				job = func(ctx context.Context) error { return q.composeCapability(ctx, plan, m, scope) }
			}
			switch {
			case projection != nil && !projectionReady:
				t.Reason = "Waiting for the measured " + projection.Field + " decision in " + projection.Caller.Symbol
				supported = false
			case len(scope.ids) >= 2 && len(scope.ports) == 0:
				t.Reason = "No single trusted runtime port covers all affected actions"
			case !supported && installed > 0:
				t.Reason = fmt.Sprintf("%d/%d actions bound. Remaining actions need compatible runtime bindings", installed, len(m.Commands))
			case !supported && scope.source.Name != "" && len(scope.ports) > 0:
				t.Reason = "Needs at least two compatible action bindings for the shared input"
			case !supported:
				t.Reason = "Needs " + strings.Join(m.Needs, ", ")
			case q.steer.PauseBeforeRepair:
				t.Reason = "Shared compiler changes paused by steering"
			case q.st.Focus != "" && !capabilityFocus(q.st.Focus) && slices.ContainsFunc(scope.ids, func(id string) bool { return !slices.Contains(q.st.Scope, id) }):
				t.Reason = "Shared change would exceed the selected command scope"
			}
			if supported && m.Implementation != nil && !slices.ContainsFunc(scope.ports, func(p synthesis.FlagPort) bool { return p.ID() == m.Implementation.Binding.Port }) {
				m.Implementation = nil
			}
		}
		if !synthesisModel(q.opts) && t.Reason == "" && t.Stage != "acceptance" && m.Implementation == nil {
			t.Reason = "Configure a DSPi model for capability synthesis"
		}
		id := q.add(t, verified, job)
		state := q.st.Tasks[id]
		if verified {
			continue
		}
		if state.Status == "blocked" || state.Status == "rejected" || state.NextRetry.After(now) {
			if state.NextRetry.After(now) && (retry == "" || state.NextRetry.Before(q.st.Tasks[retry].NextRetry)) {
				retry = id
			}
			progress.Blocked++
			if progress.Blocker == "" || state.Status == "rejected" {
				progress.Blocker = fmt.Sprintf("%s (%d commands) · %s", m.ID, len(m.Commands), state.Reason)
			}
			continue
		}
		if t.Stage == "discovery" {
			progress.Unreviewed++
		} else {
			progress.Ready++
		}
		// The plan is already ordered by decreasing distinct command count.
		if priority := q.capabilityPriority(m, supported); priority > best {
			best, progress.Next, progress.nextSupported = priority, id, supported
		}
	}
	if progress.Next == "" && retry != "" {
		progress.Next, progress.retryAt = retry, q.st.Tasks[retry].NextRetry
	}
	if err := q.saveCapabilities(ctx, plan); err != nil {
		return nil, err
	}
	q.st.Capabilities = progress
	return progress, nil
}

func (q *synthesisQueue) capabilityStep(ctx context.Context, goal *GoalState, run, supportedOnly bool) (bool, error) {
	if q.steer.Paused || q.steer.Mode == WorkDiscover || q.st.Phase != "all" {
		return false, nil
	}
	p, err := q.capabilityGraph(ctx)
	if err != nil {
		return false, err
	}
	if goal != nil {
		goal.Capabilities = p
	}
	q.st.Next = p.Next
	if supportedOnly && !p.nextSupported {
		q.st.Next, q.st.Status = "", "pending"
		return false, q.st.save(q.m)
	}
	if p.Next == "" || !run || !p.retryAt.IsZero() {
		return false, q.st.save(q.m)
	}
	id := p.Next
	t := q.st.Tasks[id]
	p.Active, p.Next = t.Name, ""
	if goal != nil {
		goal.Status, goal.NextRetry = "running", nil
		goal.Detail = fmt.Sprintf("Shared capability %s across %d commands", t.Name, len(t.Operations))
		if err := saveGoal(q.m, goal); err != nil {
			return false, err
		}
	}
	q.opts.reportStep("capabilities", t.Name, 0, 0, "%s on %d actions · %s", t.Name, len(t.Operations), p.Summary())
	err = q.attempt(ctx, id)
	p.Active = ""
	if err != nil {
		return false, errors.Join(err, q.st.save(q.m))
	}
	if goal != nil || t.Status == "rejected" {
		// The worker may go back to the roadmap for a long time. Never
		// leave its just-finished task marked active in either journal.
		progress, err := q.capabilityGraph(ctx)
		if err != nil {
			return false, err
		}
		q.st.Next = progress.Next
		if goal != nil {
			goal.Capabilities = progress
			q.rechecked = t.Status == "verified"
		}
		switch {
		case t.Status == "retry":
			q.st.Status = "waiting"
		case progress.Next != "":
			q.st.Status = "pending"
		case progress.Blocked > 0:
			q.st.Status = "blocked"
		default:
			q.st.Status = "complete"
		}
		if err := q.st.save(q.m); err != nil {
			return false, err
		}
	}
	if t.Status == "rejected" && goal == nil {
		return false, errors.New(t.Reason)
	}
	return goal == nil || t.Status != "retry", nil
}

// A bounded focus uses the same scheduler and verification as unattended
// work. Preserve --phase capabilities as a strictly advisory review.
func (q *synthesisQueue) runCapability(ctx context.Context, limit int) error {
	defer dspi.ClearGlobalHistory()
	q.resetGraph()
	if strings.HasPrefix(q.st.Focus, "helper:") {
		if handled, err := q.selectHelperActions(ctx, limit); err != nil || handled {
			return err
		}
	}
	for n := 0; ; {
		dspi.ClearGlobalHistory()
		run := limit == 0 || n < limit
		advanced, err := q.capabilityStep(ctx, nil, run, false)
		if err != nil {
			return err
		}
		if advanced {
			n++
			continue
		}
		p := q.st.Capabilities
		if p == nil || p.Total == 0 {
			return fmt.Errorf("no shared capability matching %q", q.st.Focus)
		}
		if run && !p.retryAt.IsZero() {
			q.st.Status = "waiting"
			if err := q.st.save(q.m); err != nil {
				return err
			}
			if err := waitForWorkRetry(ctx, time.Until(p.retryAt), q.changed); err != nil {
				return err
			}
			continue
		}
		q.opts.report("capabilities", "%s", p.Summary())
		q.st.Status = "complete"
		if p.Next != "" {
			q.st.Status = "pending"
		} else if p.Blocked > 0 {
			q.st.Status = "blocked"
		}
		if err := q.st.save(q.m); err != nil {
			return err
		}
		if q.st.Status == "blocked" {
			return fmt.Errorf("%s", p.Blocker)
		}
		return nil
	}
}

// Prefer an implementable shared extension over drafting more command
// proposals. Once those are exhausted, review the remaining shared gaps.
// On a provider failure yield to the outer retry loop immediately.
func (w *synthesisWatch) advanceReview(ctx context.Context, goal *GoalState) (bool, error) {
	p := w.nextReview()
	commands := p != nil && p.Active != ""
	if commands {
		p.Active = ""
	}
	goal.CommandReview = p
	if commands && (w.checkedExtensions || len(w.queue.catalog.FlagPorts) == 0 && !w.queue.requireCapabilitySupport()) {
		return w.reviewCommand(ctx, goal)
	}
	advanced, err := w.advanceCapability(ctx, goal, commands)
	if commands && err == nil && !advanced && w.queue.st.Status != "waiting" {
		w.checkedExtensions = true
		return w.reviewCommand(ctx, goal)
	}
	return advanced, err
}

// A deferred probe should not starve an independent, executable task.
// Keep advisory planning out of the retry path.
func (w *synthesisWatch) advanceCapability(ctx context.Context, goal *GoalState, supportedOnly bool) (bool, error) {
	q := w.queue
	if !w.enabled || q == nil || q.inv == nil || q.catalog == nil || q.catalog.Surface != "cli" ||
		q.m.Goal == nil || !q.m.Goal.ReviewWhenBlocked || !synthesisModel(q.opts) {
		return false, nil
	}
	q.rechecked = false
	advanced, err := q.capabilityStep(ctx, goal, true, supportedOnly)
	if err != nil || goal.Capabilities == nil {
		return false, err
	}
	if advanced {
		// A published rule changes the project fingerprint. Rebuild now,
		// even when the normal idle file polling interval has not elapsed.
		if q.rechecked {
			w.seen = ""
		}
		goal.Detail = goal.Capabilities.Summary()
		if err := saveGoal(q.m, goal); err != nil {
			return false, err
		}
	}
	return advanced, nil
}
