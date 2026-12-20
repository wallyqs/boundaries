package synthesis

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
)

const CommandPlanPath = "docs/COMMAND-PLAN.json"

// CommandPlan is a pinned list of requirements, never an acceptance claim.
// The status command joins it with live evidence. Work rebuilds the list
// from the driver so an edited plan cannot authorize an action.
type CommandPlan struct {
	Inspections map[string]*Inspection `json:"inspections,omitempty"`
	Version     int                    `json:"version"`
	Digest      string                 `json:"oracle_digest"`
	Analysis    *DependencyIndex       `json:"dependency_analysis,omitempty"`
	Shared      []SharedHelper         `json:"shared_helpers,omitempty"`
	Hosts       []HostDependency       `json:"host_dependencies,omitempty"`
	Flags       []FlagFollowUp         `json:"flag_follow_ups,omitempty"`
	Milestones  []CommandMilestone     `json:"milestones"`
}

type ActionHelper struct {
	Location
	Symbol string `json:"symbol"`
}

type SharedHelper struct {
	ActionHelper
	Commands int `json:"commands"`
}

// HostDependency ranks potential additions to the compiler's host API.
// Each command occurs once. Existing capabilities and new candidates stay
// distinct even when the same action uses both.
type HostDependency struct {
	API        string   `json:"api"`
	Capability string   `json:"capability,omitempty"`
	ActionUses int      `json:"action_receivers,omitempty"`
	Commands   []string `json:"commands"`
	Example    *HostUse `json:"example,omitempty"`
}

func (u HostUse) onReceiver(action string) bool {
	receiver, _, method := strings.Cut(action, ".")
	return action != "" && (u.Via == action || method && strings.HasPrefix(u.Via, receiver+"."))
}

// A deferred Close often occurs before the call that performs the read.
// Keep its evidence available without obscuring the operation to inspect.
func (u HostUse) Cleanup() bool {
	return u.Call == "Close" && u.Signature == "func() error"
}

// The action, then its own methods, are stronger evidence than a path
// through a shared initializer. An SDK call can still be conditional.
// These suggestions never satisfy the capability or source checks.
func HostCandidates(action string, uses []HostUse) []HostUse {
	var found, cleanup []HostUse
	seen := map[string]bool{}
	for _, direct := range []bool{true, false} {
		for _, u := range uses {
			if u.API == "" || u.Capability != "" || u.Supporting || seen[u.API] || !u.onReceiver(action) || (u.Via == action) != direct {
				continue
			}
			seen[u.API] = true
			if u.Cleanup() {
				cleanup = append(cleanup, u)
				continue
			}
			found = append(found, u)
		}
	}
	return append(found, cleanup...)
}

func (p *CommandPlan) HostSummary(limit int) string {
	var parts []string
	for _, h := range p.Hosts {
		if len(parts) >= limit {
			break
		}
		if h.Capability == "" && h.Example != nil && !h.Example.Supporting {
			n := h.ActionUses
			if h.Example.Via == "" {
				n = len(h.Commands)
			}
			if n > 1 {
				parts = append(parts, fmt.Sprintf("%s (%d)", h.API, n))
			}
		}
	}
	return strings.Join(parts, ", ")
}

type CommandMilestone struct {
	ID             string          `json:"id"`
	Title          string          `json:"title"`
	Source         string          `json:"source,omitempty"`
	Action         string          `json:"action,omitempty"`
	Declaration    *Location       `json:"declaration,omitempty"`
	Wrappers       []ActionWrapper `json:"wrappers,omitempty"`
	Helpers        []ActionHelper  `json:"helpers,omitempty"`
	Compose        *ActionHelper   `json:"compose,omitempty"`
	Driver         string          `json:"driver_to_synthesize,omitempty"`
	HostCandidates []string        `json:"host_candidates,omitempty"`
	UnboundFlags   []FlagRef       `json:"unbound_flags,omitempty"`
	Adapter        string          `json:"adapter,omitempty"`
	Scope          string          `json:"scope,omitempty"`
	Effects        []string        `json:"effects,omitempty"`
	ValidationOnly bool            `json:"validation_only,omitempty"`
	Decisions      []string        `json:"decisions,omitempty"`
	Probes         []string        `json:"observations,omitempty"`
	Scenarios      []string        `json:"scenarios,omitempty"`
	FollowUp       []string        `json:"follow_up,omitempty"`
	Blockers       []string        `json:"blockers,omitempty"`
}

// LinkHelpers points from unfinished actions to directly called project
// declarations. Count unique command leaves, never aliases or repeated
// calls. These inspection hints do not grant a capability or schedule work.
func (p *CommandPlan) LinkHelpers(inv *Inventory) {
	p.Shared = nil
	counts := map[ActionHelper]int{}
	for i := range p.Milestones {
		m := &p.Milestones[i]
		m.Helpers = nil
		if inv == nil || inv.Digest != p.Digest || m.Declaration == nil || len(m.Blockers) == 0 && !m.ValidationOnly {
			continue
		}
		op := inv.Lookup(m.ID)
		if op == nil || op.Action != m.Action || op.Declaration == nil || *op.Declaration != *m.Declaration {
			continue
		}
		for _, h := range op.Helpers {
			if !slices.Contains(m.Helpers, h) {
				m.Helpers = append(m.Helpers, h)
				counts[h]++
			}
		}
	}
	for h, n := range counts {
		if n > 1 {
			p.Shared = append(p.Shared, SharedHelper{h, n})
		}
	}
	slices.SortFunc(p.Shared, func(a, b SharedHelper) int {
		return cmp.Or(cmp.Compare(b.Commands, a.Commands), strings.Compare(a.Symbol, b.Symbol), strings.Compare(a.Source, b.Source), cmp.Compare(a.Line, b.Line))
	})
}

func (p *CommandPlan) SharedSummary(limit int) string {
	var parts []string
	for _, h := range p.Shared[:min(len(p.Shared), max(0, limit))] {
		parts = append(parts, fmt.Sprintf("%s (%d)", h.Symbol, h.Commands))
	}
	return strings.Join(parts, ", ")
}

func (c *Catalog) CommandPlan() *CommandPlan {
	p := &CommandPlan{Version: 1, Digest: c.Digest, Analysis: c.Analysis(), Inspections: c.Inspections}
	flags := c.UnboundFlags()
	p.Flags = FlagFollowUps(flags)
	hosts := map[string]*HostDependency{}
	for _, r := range c.Routes {
		if r.Group {
			continue
		}
		row := CommandMilestone{ID: r.ID, Title: r.Name, Decisions: r.Functions(), Probes: r.Observations, Scenarios: r.RequiredScenarios()}
		for _, input := range r.Extensions {
			if input.Projection != nil {
				row.Decisions = append(row.Decisions, input.Projection.Function)
			}
		}
		row.Action, row.Declaration, row.Wrappers = r.Action, r.Declaration, r.Wrappers
		row.Scope, row.Effects, row.FollowUp = r.Scope, r.Effects, r.FollowUp
		row.UnboundFlags = flags[r.ID]
		row.ValidationOnly = r.Runtime != nil && r.Runtime.ValidationOnly
		if r.Source != "" && r.Line > 0 {
			row.Source = fmt.Sprintf("%s:%d", r.Source, r.Line)
		}
		if len(r.Missing) != 0 {
			row.Blockers = r.Missing
		} else if r.Profile == "" {
			row.Blockers = []string{"Missing trusted runtime profile for " + r.Name}
		} else {
			row.Adapter = r.Profile
		}
		if site := c.Inspections[r.ID]; site != nil && len(row.Blockers) != 0 {
			if len(site.Reasons) > 0 {
				row.Blockers = nil
				for _, reason := range site.Reasons {
					row.Blockers = append(row.Blockers, reason.Kind+" · "+reason.Detail+". Next, "+reason.Next)
				}
			} else if site.State == "ready" {
				row.Blockers = []string{site.Next()}
			}
		}
		uses := c.HostUses[r.ID]
		if len(row.Blockers) > 0 || row.ValidationOnly {
			if offer, ok := c.Offers[r.ID]; ok && r.Runtime == nil && r.Profile == "" {
				row.Compose = &offer.Helper
			} else if t := p.Analysis.DriverFinding(c.Digest, r.ID); t != nil && r.Runtime == nil && r.Profile == "" {
				if t.State == driverir.Ready {
					row.Driver = t.API
				}
				row.Blockers = t.Blockers()
			} else {
				for _, u := range HostCandidates(r.Action, c.HostUses[r.ID]) {
					row.HostCandidates = append(row.HostCandidates, u.API)
				}
			}
		} else if len(row.UnboundFlags) > 0 {
			uses = SupportingCalls(uses)
		} else {
			uses = nil
		}
		for _, u := range uses {
			h := hosts[u.API]
			if h == nil {
				h = &HostDependency{API: u.API, Capability: u.Capability, Example: &u}
				hosts[u.API] = h
			}
			if !slices.Contains(h.Commands, r.ID) {
				h.Commands = append(h.Commands, r.ID)
				if u.onReceiver(r.Action) {
					if h.ActionUses == 0 {
						h.Example = &u
					}
					h.ActionUses++
				}
			}
		}
		p.Milestones = append(p.Milestones, row)
	}
	for _, h := range hosts {
		p.Hosts = append(p.Hosts, *h)
	}
	slices.SortFunc(p.Hosts, func(a, b HostDependency) int {
		// Prefer actual actions and their own helpers over connection
		// setup and logging utilities shared by almost every command.
		return cmp.Or(cmp.Compare(b.ActionUses, a.ActionUses), cmp.Compare(len(b.Commands), len(a.Commands)), strings.Compare(a.API, b.API))
	})
	// Preserve action registration order within the two partitions.
	slices.SortStableFunc(p.Milestones, func(a, b CommandMilestone) int {
		switch {
		case len(a.Blockers) == 0 && len(b.Blockers) > 0:
			return -1
		case len(b.Blockers) == 0 && len(a.Blockers) > 0:
			return 1
		default:
			return 0
		}
	})
	return p
}

func (p *CommandPlan) Eligible() []string {
	var ids []string
	for _, row := range p.Milestones {
		if row.Adapter != "" && len(row.Blockers) == 0 {
			ids = append(ids, row.ID)
		}
	}
	return ids
}

func (p *CommandPlan) Summary() string {
	ready := len(p.Eligible())
	guards, compose, resolve, drivers := 0, 0, 0, 0
	for _, r := range p.Milestones {
		switch i := p.Inspections[r.ID]; {
		case r.Driver != "":
			drivers++
			compose++
		case r.Compose != nil:
			compose++
		case i != nil && i.State == "ready":
			resolve++
		}
		if r.ValidationOnly && r.Adapter != "" {
			guards++
		}
	}
	extra := ""
	if resolve > 0 {
		extra = fmt.Sprintf(" · %d ready for offer review", resolve)
	}
	if drivers > 0 {
		extra += fmt.Sprintf(" · %d via driver synthesis", drivers)
	}
	return fmt.Sprintf("%d command milestones · %d candidate action scopes · %d validation only · %d available for synthesis · %d need capabilities or source evidence", len(p.Milestones), ready-guards, guards, compose, len(p.Milestones)-ready-compose-resolve) + extra
}

func (c *Catalog) PendingCapabilities(limit int) string {
	// Group shared gaps instead of flooding a work trace with hundreds of
	// nearly identical unresolved commands.
	counts := map[string]int{}
	for _, r := range c.Routes {
		if r.Group || r.Profile != "" && len(r.Missing) == 0 {
			continue
		}
		if fields := strings.Fields(r.Name); len(fields) > 0 {
			counts[fields[0]]++
		}
	}
	type section struct {
		name  string
		count int
	}
	var groups []section
	for name, count := range counts {
		groups = append(groups, section{name, count})
	}
	slices.SortFunc(groups, func(a, b section) int {
		if a.count != b.count {
			return cmp.Compare(b.count, a.count)
		}
		return strings.Compare(a.name, b.name)
	})
	var parts []string
	for _, g := range groups[:min(len(groups), max(0, limit))] {
		parts = append(parts, fmt.Sprintf("%s (%d)", g.name, g.count))
	}
	return strings.Join(parts, ", ")
}

// PathBlockers shows concrete proof failures before the ordinary host
// backlog. Only show the first problem per action. The full inventory
// retains every cause, including blocked sibling calls.
func (c *Catalog) PathBlockers(limit int) string {
	if limit <= 0 {
		return ""
	}
	var items []string
	n := 0
	for _, r := range c.Routes {
		if r.Group || !r.Projected() || len(r.Missing) == 0 {
			continue
		}
		n++
		if len(items) < limit {
			reason := strings.TrimPrefix(r.Missing[0], r.ID+" ")
			items = append(items, fmt.Sprintf("%s — %.220s", r.Name, strings.Join(strings.Fields(reason), " ")))
		}
	}
	if n > len(items) {
		items = append(items, fmt.Sprintf("%d more in %s", n-len(items), CatalogPath))
	}
	return strings.Join(items, " · ")
}
