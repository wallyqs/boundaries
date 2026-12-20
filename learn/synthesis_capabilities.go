package learn

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// A candidate groups source evidence for a reusable operation. It is not
// an implementation or a new permission. Only a trusted driver can expose
// a capability with resource limits, cleanup and an acceptance environment.
type HostCandidate struct {
	synthesis.HostUse
	Direct   int      `json:"direct_commands"`
	Commands []string `json:"commands"`
}

func (g HostCandidate) priority() int {
	if g.Cleanup() {
		return -1
	}
	return g.Direct
}

type CapabilityReport struct {
	OptionNeeds    map[string][]string      `json:"option_requirements,omitempty"`
	Paths          []ActionCandidate        `json:"action_candidates,omitempty"`
	Digest         string                   `json:"oracle_digest"`
	Focus          string                   `json:"focus,omitempty"`
	Blocked        int                      `json:"unfinished_actions"`
	WithCandidates int                      `json:"with_candidates"`
	Candidates     []HostCandidate          `json:"host_candidates"`
	Flags          []synthesis.FlagFollowUp `json:"flag_follow_ups,omitempty"`
	Milestones     []CapabilityStatus       `json:"milestones,omitempty"`
	Inspect        []string                 `json:"inspect_source"`
	Compose        []string                 `json:"ready_to_compose"`
}

// Compute from current inventory rows, never from an edited plan. Aliases,
// repeated calls and shared setup must not inflate the number of actions.
func (p *InterfaceProgress) Capabilities(focus string) CapabilityReport {
	report := CapabilityReport{Digest: p.Digest, Focus: focus,
		Candidates: []HostCandidate{}, Inspect: []string{}, Compose: []string{}}
	if p.CLIOptions != nil {
		report.OptionNeeds = map[string][]string{}
		for _, op := range p.optionRows(focus, true) {
			if op.State == "blocked" && len(op.Missing) > 0 {
				need := op.Missing[0]
				report.OptionNeeds[need] = append(report.OptionNeeds[need], op.Name)
				report.Blocked++
			}
		}
		return report
	}
	grouped := map[string]*HostCandidate{}
	flags := map[string][]synthesis.FlagRef{}
	var selected map[string]bool
	if focus != "" {
		selected = p.selectCapabilityOrCommand(focus)
	}
	for _, s := range p.Shared {
		if focus == "" || s.matches(focus) || !capabilityFocus(focus) && slices.ContainsFunc(s.Commands, func(id string) bool { return selected[id] }) {
			report.Milestones = append(report.Milestones, s)
		}
	}
	if capabilityFocus(focus) {
		return report
	}
	if d := p.Dependencies; d != nil {
		for _, path := range d.ActionCandidates {
			if len(path.Shared) > 0 && (focus == "" || selected[path.Command]) {
				report.Paths = append(report.Paths, path)
			}
		}
	}
	for _, row := range p.Operations {
		if focus != "" && !selected[row.ID] {
			continue
		}
		// A scoped success can still leave shared parser options outside
		// the binding. Count these separately from blocked actions.
		if len(row.UnboundFlags) > 0 {
			flags[row.ID] = row.UnboundFlags
		}
		if row.State == "ready_to_compose" || row.State == "ready_for_driver" {
			report.Compose = append(report.Compose, row.ID)
			continue
		}
		if row.ID == synthesis.ApplicationID || row.State != "blocked" && !row.ValidationOnly {
			continue
		}
		report.Blocked++
		calls := synthesis.HostCandidates(row.Action, row.HostUses)
		if len(calls) == 0 {
			report.Inspect = append(report.Inspect, row.ID)
			continue
		}
		report.WithCandidates++
		for _, u := range calls {
			group := grouped[u.API]
			if group == nil {
				group = &HostCandidate{HostUse: u}
				grouped[u.API] = group
			}
			if u.Via == row.Action {
				if group.Direct == 0 {
					group.HostUse = u
				}
				group.Direct++
			}
			group.Commands = append(group.Commands, row.ID)
		}
	}
	for _, g := range grouped {
		slices.Sort(g.Commands)
		report.Candidates = append(report.Candidates, *g)
	}
	slices.SortFunc(report.Candidates, func(a, b HostCandidate) int {
		return cmp.Or(cmp.Compare(len(b.Commands), len(a.Commands)), cmp.Compare(b.priority(), a.priority()), strings.Compare(a.API, b.API))
	})
	slices.Sort(report.Compose)
	slices.Sort(report.Inspect)
	report.Flags = synthesis.FlagFollowUps(flags)
	return report
}

func (c CapabilityReport) Summary() string {
	if c.OptionNeeds != nil {
		return fmt.Sprintf("Blocked CLI options · %d · Distinct requirements · %d", c.Blocked, len(c.OptionNeeds))
	}
	if capabilityFocus(c.Focus) {
		if len(c.Milestones) == 0 {
			return fmt.Sprintf("No shared capability matching %q", c.Focus)
		}
		return fmt.Sprintf("Shared capability milestones · %d selected", len(c.Milestones))
	}
	text := fmt.Sprintf("Blocked or validation only · %d total · %d with unmapped host calls · %d for source inspection\nAvailable for synthesis · %d", c.Blocked, c.WithCandidates, len(c.Inspect), len(c.Compose))
	if shared := sharedTotals(c.Milestones, nil); shared != nil {
		text += "\n" + shared.Summary()
		if shared.Blocker != "" {
			text += "\nShared blocker · " + shared.Blocker
		}
	}
	return text
}

func (c CapabilityReport) Render() string {
	var out strings.Builder
	out.WriteString(c.Summary() + "\n")
	if c.OptionNeeds != nil {
		var needs []string
		for name := range c.OptionNeeds {
			needs = append(needs, name)
		}
		slices.SortFunc(needs, func(a, b string) int {
			return cmp.Or(cmp.Compare(len(c.OptionNeeds[b]), len(c.OptionNeeds[a])), strings.Compare(a, b))
		})
		for _, need := range needs {
			flags := c.OptionNeeds[need]
			fmt.Fprintf(&out, "%d · %s\n  %s\n", len(flags), need, strings.Join(flags, ", "))
		}
		return out.String()
	}
	if len(c.Paths) > 0 {
		fmt.Fprintf(&out, "Blocked commands sharing calls with verified actions · %d\n", len(c.Paths))
		n := len(c.Paths)
		if c.Focus == "" {
			n = min(n, 6)
		}
		for _, path := range c.Paths[:n] {
			fmt.Fprintf(&out, "  Review %s\n", path.Summary())
			if c.Focus != "" {
				for _, site := range path.Shared {
					fmt.Fprintf(&out, "    %s · %s (%s:%d) · %s\n", site.API, site.Via, site.Source, site.Line, site.Example)
				}
			}
		}
		if n < len(c.Paths) {
			fmt.Fprintln(&out, "  Use --focus '<command>' to see matching source locations or --json for the full list.")
		}
	}
	for _, m := range c.Milestones {
		if c.Focus == "" && m.Status != "verified" && m.Status != "running" && m.Status != "ready" && m.Status != "recheck" && len(m.Verified) == 0 {
			continue
		}
		for _, line := range m.lines(c.Focus != "") {
			fmt.Fprintln(&out, line)
		}
	}
	if len(c.Compose) > 0 {
		fmt.Fprintln(&out, "Work can compose · "+strings.Join(c.Compose, ", "))
	}
	if len(c.Flags) > 0 {
		fmt.Fprintln(&out, "Registered flags outside action inputs. Inspect shared setup before extending a capability.")
		for _, f := range c.Flags {
			fmt.Fprintf(&out, "  %s · --%s · %d command(s)\n", f.Owner, f.Name, len(f.Commands))
		}
	}
	if len(c.Candidates) > 0 {
		fmt.Fprintln(&out, "Candidate host operations from actions and their receiver methods. Review the branch before enabling an effect.")
	}
	for _, g := range c.Candidates {
		fmt.Fprintf(&out, "\n%s · %d command(s) · %d direct\n", g.API, len(g.Commands), g.Direct)
		if g.Signature != "" {
			fmt.Fprintln(&out, "  "+g.Signature)
		}
		fmt.Fprintf(&out, "  %s (%s:%d)\n", g.Via, g.Source, g.Line)
		fmt.Fprintln(&out, "  "+strings.Join(g.Commands, ", "))
	}
	if len(c.Inspect) > 0 {
		fmt.Fprintln(&out, "\nInspect the action, wrappers and decisions · "+strings.Join(c.Inspect, ", "))
	}
	return out.String()
}
