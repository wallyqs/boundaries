package learn

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// CommandReviewProgress is planning progress, independent of the executable
// receipt. The saved measurement plan, not these counters, determines what
// still needs review after a restart.
type CommandReviewProgress struct {
	Total    int    `json:"total"`
	Proposed int    `json:"proposed"`
	Tried    int    `json:"tried,omitempty"`
	Active   string `json:"active,omitempty"`
}

func (p CommandReviewProgress) Summary() string {
	text := fmt.Sprintf("Command plans  %d/%d proposed", p.Proposed, p.Total)
	if p.Tried > 0 {
		text += fmt.Sprintf(" · %d deferred this pass", p.Tried)
	}
	if p.Active != "" {
		text += " · " + p.Active
	}
	return text
}

// Pick one unfinished action after ready adapters, IR and shell tasks have
// run. Only consider operations in the live pinned inventory. A handoff or
// preference wins over the default ordering, but cannot enable a host call.
func (w *synthesisWatch) nextReview() *CommandReviewProgress {
	q := w.queue
	if !w.enabled || q == nil || q.catalog == nil || q.inv == nil || q.plan == nil || q.catalog.Surface != "cli" ||
		q.st.Phase != "all" || q.steer.Paused || q.steer.Mode == WorkDiscover ||
		q.m.Goal == nil || !q.m.Goal.ReviewWhenBlocked || !synthesisModel(q.opts) {
		return nil
	}
	var p CommandReviewProgress
	best := -1
	for _, entry := range q.plan.Milestones {
		r := q.catalog.Lookup(entry.ID)
		if r == nil || r.Group || q.st.Focus != "" && !slices.Contains(q.st.Scope, entry.ID) {
			continue
		}
		if _, offered := q.catalog.Offers[entry.ID]; offered {
			continue
		}
		if r.Profile != "" && len(r.Missing) == 0 && (r.Runtime == nil || !r.Runtime.ValidationOnly) {
			continue
		}
		o := q.inv.Lookup(entry.ID)
		if o == nil || o.Surface != "cli" || o.Location != entry.Location || o.Action == "" || o.Declaration == nil {
			continue
		}
		p.Total++
		if entry.Reviewed() {
			p.Proposed++
			continue
		}
		if w.attempted[entry.ID] || q.deferredOperation(entry.ID) {
			p.Tried++
			continue
		}
		priority := 0
		if slices.Contains(q.opts.roadmapCommands, entry.ID) {
			priority = 1
		}
		if slices.Contains(q.steer.Prefer, entry.ID) || slices.Contains(q.steer.Prefer, o.Action) ||
			slices.ContainsFunc(q.handoffs, func(h CommandHandoff) bool { return h.Operation == entry.ID }) {
			priority = 2
		}
		if priority > best {
			best, p.Active = priority, entry.ID
		}
	}
	if p.Total == 0 {
		return nil
	}
	return &p
}

// One review per checkpoint. Validation restricts the result to proposed
// observations and argument rows. The harness never executes proposed argv.
func (w *synthesisWatch) reviewCommand(ctx context.Context, goal *GoalState) (bool, error) {
	p := w.nextReview()
	goal.CommandReview = p
	if p == nil || p.Active == "" {
		return false, nil
	}
	q, id := w.queue, p.Active
	if err := checkOraclePin(q.m, q.pin); err != nil {
		p.Active = ""
		return false, err
	}
	goal.Status, goal.Detail, goal.NextRetry = "running", "Planning measurements for "+id, nil
	if err := saveGoal(q.m, goal); err != nil {
		return false, err
	}
	q.opts.reportStep("review", id, 0, 0, "Inspecting blocked command %s. %d/%d measurement plans proposed", id, p.Proposed, p.Total)
	err := q.review(ctx, id)
	p.Active = ""
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err != nil {
		if pinErr := checkOraclePin(q.m, q.pin); pinErr != nil {
			return false, pinErr
		}
		if w.attempted == nil {
			w.attempted = make(map[string]bool)
		}
		w.attempted[id] = true
		p.Tried++
		goal.Detail = fmt.Sprintf("Could not plan %s. %s", id, clipTraceText(redactTraceText(err.Error()), 540))
		q.opts.report("defer", "%s", goal.Detail)
		// Do not exhaust the whole queue on an outage or missing credentials.
		return !transientModelError(err) && !modelConfigurationError(err), saveGoal(q.m, goal)
	}
	p.Proposed++
	entry := q.entry(id)
	goal.Detail = fmt.Sprintf("Saved %d proposed inputs for %s in %s. %s", len(entry.Rows), id, synthesis.PlanPath, p.Summary())
	q.opts.report("review", "%s", goal.Detail)
	return true, saveGoal(q.m, goal)
}

func (w *synthesisWatch) incomplete() bool {
	if w.failure != "" {
		return true
	}
	if c := w.commands; c != nil && c.total() > c.Verified {
		return true
	}
	// A verified action may still lack its inherited options. Do not
	// exit the worker merely because every leaf has some coverage.
	q := w.queue
	if q == nil || q.st == nil || q.st.Phase != "all" || q.m.Goal == nil || !q.m.Goal.ReviewWhenBlocked || !synthesisModel(q.opts) {
		return false
	}
	c := q.st.Capabilities
	return c != nil && c.Verified < c.Total
}

func (w *synthesisWatch) retryMessage(detail string, delay time.Duration) string {
	if w.failure != "" {
		return fmt.Sprintf("%s · Retrying in %s or sooner on changes.", w.waiting(detail), delay)
	}
	// Report the executable denominator first, even when the last attempted
	// item was a shared capability. Its counts can span many of the same
	// commands and are already shown separately in the checkpoint.
	if c := w.commands; c != nil && c.total() > 0 {
		msg := fmt.Sprintf("Idle · %d/%d verified action scopes · %d validation only · %d blocked commands · %d pending", c.Verified, c.total(), c.ValidationOnly, c.Blocked, c.pending())
		if q := w.queue; q != nil && q.st != nil {
			if q.opts.NoModel {
				msg += ". Local mode, DSPi reviews disabled"
			}
			for _, id := range q.st.Order {
				t := q.st.Tasks[id]
				if t != nil && strings.HasPrefix(t.Name, "driver/") && (t.Status == "blocked" || t.Status == "rejected") {
					msg += ". Driver " + t.Status + " for " + strings.Join(t.Operations, ", ") + " · " + clipTraceText(t.Reason, 240)
					break
				}
				if t != nil && !t.Shared && t.Status == "rejected" {
					msg += ". Rejected for current inputs · " + id
					break
				}
			}
			if p := q.st.Capabilities; p != nil {
				if d := p.Dependencies; d != nil && len(d.ReadCandidates) > 0 {
					msg += fmt.Sprintf(". %d blocked commands use verified SDK reads", len(d.ReadCandidates))
				}
				if ac := q.st.Acquisition; ac != nil && len(ac.Gaps) > 0 {
					msg += ". " + ac.Summary()
				} else if d := p.Dependencies; d != nil && len(d.ActionCandidates) > 0 {
					msg += fmt.Sprintf(". %d blocked commands share verified calls. Review %s", len(d.ActionCandidates), d.ActionCandidates[0].Summary())
				} else if d := p.Dependencies; d != nil && len(d.Gaps) > 0 {
					g := d.Gaps[0]
					msg += ". Driver review · " + g.API
					if len(g.Scope) > 0 {
						msg += " (" + strings.TrimPrefix(g.Scope[0], "cli:") + ")"
					}
				} else if p.Blocker != "" {
					msg += ". Shared blocker · " + p.Blocker
				}
			}
		}
		return fmt.Sprintf("%s. Rechecking in %s or sooner on changes.", msg, delay)
	}
	if w.queue != nil && w.queue.st != nil {
		if p := w.queue.st.Capabilities; p != nil && p.Blocker != "" {
			return fmt.Sprintf("%s. %s. Rechecking for new compiler or probe support in %s.", p.Summary(), p.Blocker, delay)
		}
	}
	return strings.TrimSuffix(detail, " Work will resume automatically when probes or steering change.") + " Rechecking in " + delay.String() + "."
}
