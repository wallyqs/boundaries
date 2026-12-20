package learn

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Status joins advisory requirements to the actual accepted program.
// A saved proposal, task status or stale executable cannot confer credit.
type CapabilityStatus struct {
	ID       string            `json:"id"`
	Roles    []string          `json:"roles,omitempty"`
	Status   string            `json:"status"`
	Commands []string          `json:"commands"`
	Verified []string          `json:"verified_commands,omitempty"`
	Checks   int               `json:"verified_scenarios,omitempty"`
	Needs    []string          `json:"requires,omitempty"`
	Review   *capabilityReview `json:"review,omitempty"`
	Reason   string            `json:"reason,omitempty"`
}

func (s CapabilityStatus) matches(focus string) bool {
	return s.ID == focus || strings.HasPrefix(focus, "--") && strings.HasSuffix(s.ID, ":"+focus)
}

func (s CapabilityStatus) lines(detail bool) []string {
	lines := []string{fmt.Sprintf("Capability · %s · %s · %d/%d commands verified · %d checks", s.ID, s.Status, len(s.Verified), len(s.Commands), s.Checks)}
	if detail {
		if len(s.Roles) > 0 {
			lines = append(lines, "  Roles · "+strings.Join(s.Roles, ", "))
		}
		lines = append(lines, "  Requires · "+strings.Join(s.Needs, ", "))
		if s.Review != nil {
			lines = append(lines, "  Proposed measurement · "+s.Review.Measurement, "  Proposed acceptance · "+s.Review.Acceptance)
		}
		if s.Reason != "" {
			lines = append(lines, "  "+s.Reason)
		}
		var pending []string
		for _, op := range s.Commands {
			if !slices.Contains(s.Verified, op) {
				pending = append(pending, op)
			}
		}
		if len(pending) > 0 {
			lines = append(lines, "  Pending · "+strings.Join(pending, ", "))
		}
	}
	return lines
}

func (p *InterfaceProgress) selectCapabilityOrCommand(focus string) map[string]bool {
	if !capabilityFocus(focus) {
		return p.index.Select(focus)
	}
	ids := map[string]bool{}
	for _, s := range p.Shared {
		if s.matches(focus) {
			for _, id := range s.Commands {
				ids[id] = true
			}
		}
	}
	return ids
}

func (p *InterfaceProgress) readSharedCapabilities(m *manifest.Manifest, cat, program *synthesis.Catalog, auditErr error) {
	q := p.Queue
	// Recompute membership from the saved executable inventory even
	// before the first review. Only advisory annotations come from the
	// editable plan. Never read counts or verified IDs from it.
	accepted := map[string]bool{}
	inv := &synthesis.Inventory{Digest: cat.Digest}
	for _, op := range p.Operations {
		r := cat.Lookup(op.ID)
		if r == nil {
			continue
		}
		inv.Operations = append(inv.Operations, synthesis.Operation{ID: op.ID, Surface: "cli", Action: r.Action, Declaration: r.Declaration, Helpers: op.Helpers})
		accepted[op.ID] = p.Current && auditErr == nil && len(op.Accepted) > 0
	}
	plan := sharedCapabilities(cat, inv)
	var saved capabilityPlan
	if raw, err := os.ReadFile(m.Path(capabilityPlanPath)); err == nil && synthesis.StrictJSON(raw, &saved) == nil {
		plan.resume(saved, inv)
	}
	for i := range plan.Milestones {
		row := &plan.Milestones[i]
		s := CapabilityStatus{ID: row.ID, Roles: row.Roles, Commands: row.Commands, Needs: row.Needs, Status: "awaiting review"}
		if row.Review != nil {
			s.Review = row.Review
			s.Status = "proposed"
		}
		if q != nil {
			for _, stage := range []string{"acceptance", "shell", "ir", "adapters", "discovery"} {
				key := stage + "/" + s.ID
				t := q.Tasks[key]
				if t == nil || !t.Shared || !slices.Equal(s.Commands, t.Operations) || !slices.Contains(q.Order, key) {
					continue
				}
				switch t.Status {
				case "running":
					if q.Status == "running" && q.Active == key {
						s.Status = "running"
					}
				case "rejected", "retry", "blocked":
					s.Status, s.Reason = t.Status, t.Reason
				case "ready":
					if t.Stage != "discovery" {
						s.Status = "ready"
					}
				}
				break
			}
			if q.Status == "running" && q.Active != "" && slices.Contains(s.Needs, q.Active) {
				s.Status = "running"
			}
		}
		bound := 0
		for _, id := range row.Commands {
			r := program.Lookup(id)
			if r == nil {
				continue
			}
			checks := 0
			if h := row.Helper; h != nil && s.ID == helperCapabilityID(*h) && verifiedHelperUse(cat, row, r) {
				checks = len(r.Scenarios)
			}
			for _, b := range r.Extensions {
				if b.Source == s.ID && synthesisHash(r) == synthesisHash(cat.Lookup(id)) {
					checks = len(b.Checks)
				}
			}
			if checks == 0 {
				continue
			}
			bound++
			if accepted[id] {
				s.Verified = append(s.Verified, id)
				s.Checks += checks
			}
		}
		if len(s.Verified) >= 2 && len(s.Verified) == len(s.Commands) {
			s.Status, s.Reason = "verified", ""
		} else if bound == len(s.Commands) && (s.Status == "proposed" || s.Status == "awaiting review" || s.Status == "ready") {
			s.Status, s.Reason = "recheck", "Recheck the installed bindings against the current executable"
			if auditErr != nil {
				s.Reason = auditErr.Error()
			}
		}
		p.Shared = append(p.Shared, s)
	}
	if q != nil {
		q.Capabilities = sharedTotals(p.Shared, q)
		if q.Capabilities != nil {
			q.Capabilities.Dependencies = p.Dependencies
		}
	}
}

// The project totals include every shared milestone even when the last
// standalone check had a single flag selected.
func (p *InterfaceProgress) SharedProgress() *CapabilityProgress {
	totals := sharedTotals(p.Shared, nil)
	if totals == nil && p.Dependencies != nil {
		totals = &CapabilityProgress{}
	}
	if totals != nil {
		if p.Queue != nil && p.Queue.Tasks[p.Queue.Next] != nil {
			totals.Next = p.Queue.Next
		}
		totals.Dependencies = p.Dependencies
	}
	return totals
}

// Reconcile a possibly interrupted or out-of-date queue with current
// action receipts. Linked helper work can also be active in the normal
// executable queue before the dedicated capability pass has started.
func sharedTotals(rows []CapabilityStatus, q *SynthesisState) *CapabilityProgress {
	var c CapabilityProgress
	for _, s := range rows {
		if q != nil && q.Focus != "" && !strings.EqualFold(q.Focus, "focus on executable commands") {
			if capabilityFocus(q.Focus) {
				if !s.matches(q.Focus) {
					continue
				}
			} else if !slices.ContainsFunc(s.Commands, func(id string) bool { return slices.Contains(q.Scope, id) }) {
				continue
			}
		}
		c.Total++
		c.Bindings += len(s.Verified)
		c.Scenarios += s.Checks
		if s.Review != nil && s.Status != "verified" {
			c.Proposed++
		}
		switch s.Status {
		case "verified":
			c.Verified++
		case "running":
			c.Active = s.ID
		case "awaiting review":
			c.Unreviewed++
		case "ready", "recheck":
			c.Ready++
		case "rejected", "retry", "blocked":
			c.Blocked++
			if c.Blocker == "" || s.Status == "rejected" {
				c.Blocker = fmt.Sprintf("%s (%d commands) · %s", s.ID, len(s.Commands), s.Reason)
			}
		}
	}
	if c.Total == 0 {
		return nil
	}
	if q != nil && q.Tasks[q.Next] != nil && q.Tasks[q.Next].Shared {
		c.Next = q.Next
	}
	return &c
}

// SharedLines describes a focused capability, before listing its actions.
func (p *InterfaceProgress) SharedLines(focus string) []string {
	if !capabilityFocus(focus) {
		return nil
	}
	var lines []string
	for _, s := range p.Shared {
		if s.matches(focus) {
			lines = append(lines, s.lines(true)...)
		}
	}
	return lines
}
