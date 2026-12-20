package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

const discoveryFile = "DISCOVERY-PLAN.json"

// DiscoveryPlan is a source-backed proposal separate from the reviewed
// roadmap. It contains no executable probe inputs or model output.
type DiscoveryPlan struct {
	Version            int                  `json:"version"`
	OracleDigest       string               `json:"oracle_digest"`
	Scope              []string             `json:"scope"`
	Requirements       string               `json:"requirements"`
	SourceRequirements string               `json:"source_requirements,omitempty"`
	Declared           bool                 `json:"declared,omitempty"`
	InventoryDigest    string               `json:"inventory_digest,omitempty"`
	Milestones         []DiscoveryMilestone `json:"milestones"`
	Proposals          []DiscoveryMilestone `json:"proposals,omitempty"`
}

type DiscoveryMilestone struct {
	ID        string              `json:"id"`
	Kind      string              `json:"kind,omitempty"`
	Source    string              `json:"source"`
	Behaviors []DiscoveryBehavior `json:"behaviors"`
}

type DiscoveryBehavior struct {
	Symbol        string `json:"symbol"`
	Alias         string `json:"alias,omitempty"`
	Unlisted      bool   `json:"unlisted,omitempty"`
	Line          int    `json:"line"`
	Status        string `json:"status"`
	Reason        string `json:"reason,omitempty"`
	Verified      bool   `json:"verified,omitempty"`
	RequiredCases int    `json:"required_cases,omitempty"`
	Fixtures      int    `json:"fixtures,omitempty"`
	DraftFailed   int    `json:"-"` // live overlay only, never accepted evidence
}

type DiscoveryCounts struct {
	Ready, Repair, Adapter, Deferred, Verified, Total int
	Bound, Measured                                   int // bound pending the gate, and measured subset of Ready
	Rechecks                                          int // subset of Ready with new inputs for an existing binding
}

func (p *DiscoveryPlan) Counts() (c DiscoveryCounts) {
	for _, group := range p.Milestones {
		for _, b := range group.Behaviors {
			c.Total++
			switch {
			case b.Verified:
				c.Verified++
			case b.Status == "bound":
				c.Bound++
			case b.Status == "ready":
				c.Ready++
				if b.Fixtures > 0 {
					c.Measured++
				}
				if b.RequiredCases > 0 {
					c.Rechecks++
				}
			case b.Status == "repair":
				c.Repair++
			case b.Status == "adapter":
				c.Adapter++
			case b.Status == "deferred":
				c.Deferred++
			}
		}
	}
	return c
}

func (p *DiscoveryPlan) Summary() string {
	c := p.Counts()
	if p.Declared {
		summary := fmt.Sprintf("%d roadmap functions: %d verified, %d bound pending verification, %d measured and ready to learn, %d need probe support, %d deferred", c.Total, c.Verified, c.Bound, c.Measured, c.Adapter, c.Deferred)
		if proposed := p.ProposalSummary(); proposed != "" {
			summary += ". " + proposed
		}
		if o := p.OptionCounts(); o.Total > 0 {
			summary += ". " + o.Summary()
		}
		return summary
	}
	ready := fmt.Sprintf("%d ready", c.Ready)
	if c.Rechecks > 0 {
		ready = fmt.Sprintf("%d ready for new bindings, %d to recheck", c.Ready-c.Rechecks, c.Rechecks)
	}
	return fmt.Sprintf("%d proposed milestones, %d behaviors: %d verified, %s, %d eligible for repair, %d need adapter support, %d deferred",
		len(p.Milestones), c.Total, c.Verified, ready, c.Repair, c.Adapter, c.Deferred)
}

// Describe the executable work separately from the end of a source review.
// The next action depends on whether discovery was requested or work ran
// out of eligible probes on its own.
func (p *DiscoveryPlan) reviewComplete(automatic bool) string {
	c := p.Counts()
	var remaining []string
	for _, item := range []struct {
		n     int
		label string
	}{{c.Measured, "ready to learn"}, {c.Bound, "bound pending verification"}, {c.Ready - c.Rechecks - c.Measured, "ready to measure"}, {c.Rechecks, "to recheck"}, {c.Repair, "eligible for repair"}, {c.Adapter, "awaiting adapter support"}, {c.Deferred, "deferred"}} {
		if item.n > 0 {
			remaining = append(remaining, fmt.Sprintf("%d %s", item.n, item.label))
		}
	}
	detail := "All indexed locations reviewed. "
	if p.Declared {
		detail = "Reviewed the selected roadmap functions. "
	}
	if o := p.OptionCounts(); o.Pending() > 0 {
		remaining = append(remaining, fmt.Sprintf("%d pending CLI options", o.Pending()))
	}
	if len(remaining) == 0 {
		detail += "No pending behaviors in this plan. "
	} else {
		detail += "IR plan — " + strings.Join(remaining, ", ") + ". "
	}
	if automatic {
		return detail + "Work will resume automatically when probes or steering change."
	}
	next := "Watching for probe or steering changes."
	if c.Ready+c.Repair > 0 || p.OptionCounts().Ready > 0 {
		next = "Use /implement or work steer 'implement plan' to start implementation."
	}
	return "Discovery only. " + detail + next
}

// Render reports current verified counts against the saved inventory.
func (p *DiscoveryPlan) Render() string {
	var out strings.Builder
	fmt.Fprintf(&out, "Saved discovery plan — %s\n", p.Summary())
	for _, group := range p.Milestones {
		done, total := group.Progress()
		fmt.Fprintf(&out, "  %s  %d/%d verified  (%s)\n", group.ID, done, total, group.Source)
		if p.Declared {
			for _, b := range group.Behaviors {
				fmt.Fprintf(&out, "    %s:%d %s — %s\n", group.Source, b.Line, b.Symbol, b.Status+" · "+b.Reason)
			}
		}
	}
	if len(p.Proposals) > 0 {
		fmt.Fprintln(&out, "  See docs/DISCOVERY-PLAN.md for proposed groups and their source locations.")
	}
	return out.String()
}

func (g DiscoveryMilestone) Progress() (done, total int) {
	for _, b := range g.Behaviors {
		if b.Verified {
			done++
		}
	}
	return done, len(g.Behaviors)
}

func plannerBindings(bundle *ir.Bundle) (map[string]string, map[string]bool) {
	bindings, oracles := map[string]string{}, map[string]bool{}
	for _, f := range bundle.FuncList() {
		bindings[f.Name], oracles[f.Oracle()] = f.Oracle(), true
	}
	return bindings, oracles
}

func discoveryPaths(source *sourceIndex, d *gate.MilestoneDiscovery) []string {
	var paths []string
	for _, file := range source.paths {
		if len(d.Paths) == 0 || slices.Contains(d.Paths, file) || fallbackSource(d, file) {
			paths = append(paths, file)
		}
	}
	return paths
}

// next narrows only a fresh, eligible shortlist. Saved proposals can order
// work, never expand its scope or skip a current capability check.
func (p *DiscoveryPlan) next(choices []discoveryChoice) (string, []discoveryChoice) {
	if p == nil {
		return "", nil
	}
	for _, group := range p.Milestones {
		var picked []discoveryChoice
		for _, c := range choices {
			if c.Source == group.Source && slices.ContainsFunc(group.Behaviors, func(b DiscoveryBehavior) bool {
				return b.Symbol == c.Symbol && b.Line == c.Line
			}) {
				picked = append(picked, c)
			}
		}
		if len(picked) > 0 {
			return group.ID, picked
		}
	}
	return "", nil
}

// Executable-only checks have no input to IR discovery. Track a second
// digest so changing those checks cannot erase an existing inventory.
// Keep the full digest for steering, design failures and probe extensions.
func sourceRequirements(rows []gate.MilestoneStatus, targets []string) (string, error) {
	scope := slices.DeleteFunc(slices.Clone(rows), commandMilestone)
	return requirementsDigest(scope, targets)
}

// ReadDiscoveryPlan overlays verified extraction checkpoints on the last
// inventory. A stale pin or changed discovery scope invalidates the plan.
func ReadDiscoveryPlan(m *manifest.Manifest, rows []gate.MilestoneStatus) (*DiscoveryPlan, error) {
	data, err := os.ReadFile(m.Path("docs/" + discoveryFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p DiscoveryPlan
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("read discovery plan: %w", err)
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin == nil {
		return nil, fmt.Errorf("missing oracle pin at %s, cannot validate the discovery plan", m.Oracle.Pin)
	}
	if p.Version != 1 || p.OracleDigest != pin.Digest || len(p.Scope) == 0 {
		return nil, fmt.Errorf("discovery plan version or oracle pin changed, rerun work --discover-only")
	}
	if rows == nil {
		report, err := gate.Milestones(m, false)
		if err != nil {
			return nil, err
		}
		rows = report.Milestones
	}
	var scope []gate.MilestoneStatus
	done := map[string]int{}
	for _, id := range p.Scope {
		for _, row := range rows {
			if id != row.ID {
				continue
			}
			scope = append(scope, row)
			for _, b := range row.Discovered {
				done[b.ID] = max(b.ExtendedTo, done[b.ID])
			}
			break
		}
	}
	digest, err := requirementsDigest(scope, m.TargetNames())
	if err != nil {
		return nil, err
	}
	if len(scope) != len(p.Scope) {
		return nil, fmt.Errorf("discovery scope changed, rerun work --discover-only")
	}
	if digest != p.Requirements {
		source, err := sourceRequirements(scope, m.TargetNames())
		if err != nil {
			return nil, err
		}
		if source != p.SourceRequirements {
			return nil, fmt.Errorf("discovery scope changed, rerun work --discover-only")
		}
		p.Requirements = digest
	}
	if p.Declared {
		if err := p.refreshFunctions(m, scope); err != nil {
			return nil, err
		}
		p.overlayDrafts(m)
		if err := p.refreshOptions(m, scope); err != nil {
			return nil, err
		}
		return &p, nil
	}
	failures := p.designFailures(m)
	for _, group := range p.Milestones {
		for i, b := range group.Behaviors {
			count, verified := done[b.Symbol]
			group.Behaviors[i].Verified = verified && count >= b.RequiredCases
			if !verified && b.Status == "repair" && failures[b.Symbol].Design {
				group.Behaviors[i].Status = "adapter"
				group.Behaviors[i].Reason = "probe design attempts exhausted"
			}
		}
	}
	return &p, nil
}

// A bounded run may finish immediately after the last rejection. Readers
// and offline scans must not advertise an automatic retry that work will
// skip on restart. New steering or compiler support lifts the block.
func (p *DiscoveryPlan) designFailures(m *manifest.Manifest) map[string]discoveryFailure {
	if m.Goal == nil || m.Goal.AdapterRepair == nil || m.Goal.AdapterRepair.Design == nil {
		return nil
	}
	goal, err := ReadGoal(m)
	if err != nil || goal.OracleDigest != p.OracleDigest || goal.Requirements != p.Requirements || len(goal.DiscoveryFailures) == 0 {
		return nil
	}
	steering, err := readWorkSteering(m, goal)
	if err != nil || steering.Revision != goal.SteeringRevision {
		return nil
	}
	version := adapterVersion(m, false)
	for name, failure := range goal.DiscoveryFailures {
		if !failure.Design || failure.SupportVersion != version || oracle.IsGoCacheFailure(failure.Reason) {
			delete(goal.DiscoveryFailures, name)
		}
	}
	return goal.DiscoveryFailures
}

func (x *probeExtension) proposal(status string) DiscoveryBehavior {
	return DiscoveryBehavior{
		Symbol: x.symbol.ID, Line: x.symbol.Line, Status: status, RequiredCases: len(x.rows),
		Reason: fmt.Sprintf("check %d additional inputs on the existing binding", x.added()),
	}
}

// The original inventory can predate registration. When the inspector
// first offers extra cases, keep that behavior pending until a checkpoint
// verifies the larger batch. Only update entries in the same saved scope.
func (p *DiscoveryPlan) noteRechecks(m *manifest.Manifest, scope string, checks map[string]*probeExtension) error {
	if p == nil || !slices.Contains(p.Scope, scope) {
		return nil
	}
	current, err := ReadDiscoveryPlan(m, nil)
	if err != nil || current == nil || current.OracleDigest != p.OracleDigest || current.Requirements != p.Requirements {
		return err
	}
	changed := false
	for _, group := range current.Milestones {
		for i, b := range group.Behaviors {
			x := checks[b.Symbol]
			if x == nil || x.symbol.Source != group.Source || x.symbol.Line != b.Line || b.RequiredCases >= len(x.rows) {
				continue
			}
			group.Behaviors[i] = x.proposal("ready")
			changed = true
		}
	}
	if changed {
		return current.save(m)
	}
	return nil
}

// discoverOnly runs under the same project lock as work. It does not write
// a goal, contend with a live candidate, or call the transcription model.
func discoverOnly(ctx context.Context, m *manifest.Manifest, opts Options, ids []string) error {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return err
	}
	if err := checkOraclePin(m, pin); err != nil {
		return err
	}
	var rows []gate.MilestoneStatus
	if len(ids) == 0 {
		report, err := gate.Milestones(m, false)
		if err != nil {
			return err
		}
		rows = report.Milestones
	} else {
		rows, _, err = goalMilestones(m, ids, false)
		if err != nil {
			return err
		}
	}
	fmt.Fprintln(opts.Out, "Inspecting pinned oracle behaviors and probe capabilities")
	plan, err := buildDiscoveryPlan(ctx, m, opts, rows, pin.Digest)
	if err != nil {
		return err
	}
	fmt.Fprint(opts.Out, plan.Render())
	fmt.Fprintln(opts.Out, "Saved docs/DISCOVERY-PLAN.md and docs/DISCOVERY-PLAN.json.")
	c, options := plan.Counts(), plan.OptionCounts()
	if c.Ready+c.Repair > 0 {
		fmt.Fprintln(opts.Out, "Run boundaries work to implement eligible behaviors.")
	} else if options.Ready > 0 {
		fmt.Fprintln(opts.Out, "Open boundaries code to verify the library and review the pending executable probes.")
	} else if options.Pending() > 0 {
		fmt.Fprintln(opts.Out, "See the option groups in the plan for missing probes and host capabilities.")
	} else if c.Bound > 0 {
		fmt.Fprintln(opts.Out, "Run boundaries status --milestones --verify to check the bound functions.")
	} else if c.Total > c.Verified {
		fmt.Fprintln(opts.Out, "No proposed behavior is eligible yet. Review the missing capabilities in the plan.")
	}
	return nil
}

// ReadDiscoveryPlan has already rechecked the pin, targets, requirements
// and extraction checkpoints for the original rows. Adding executable
// checks changes the goal digest but does not change the set of symbols
// or source paths under review. Never inherit an unrelated proposal.
func (p *DiscoveryPlan) sameDiscoveryScope(rows []gate.MilestoneStatus) bool {
	i := 0
	for _, row := range rows {
		if i < len(p.Scope) && row.ID == p.Scope[i] {
			i++
			continue
		}
		if len(row.Checks) == 0 || row.Discovery != nil || len(row.Symbols) != 0 || len(row.Discovered) != 0 {
			return false
		}
	}
	return i > 0 && i == len(p.Scope)
}

func buildDiscoveryPlan(ctx context.Context, m *manifest.Manifest, opts Options, rows []gate.MilestoneStatus, digest string) (*DiscoveryPlan, error) {
	if m.Oracle.Inventory == nil {
		return nil, fmt.Errorf("discovery requires an oracle contract")
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil {
		return nil, err
	}
	if c.Oracle.Digest != digest {
		return nil, fmt.Errorf("oracle contract uses a different digest, run boundaries contract sync")
	}
	bundle, _, err := gate.LoadIR(m, false)
	if err != nil {
		return nil, err
	}
	bindings, oracles := plannerBindings(bundle)
	source, err := indexOracleSource(m.Path(m.Oracle.Path))
	if err != nil {
		return nil, err
	}
	requirements, err := requirementsDigest(rows, m.TargetNames())
	if err != nil {
		return nil, err
	}
	p := &DiscoveryPlan{Version: 1, OracleDigest: digest, Requirements: requirements, Milestones: []DiscoveryMilestone{}}
	p.SourceRequirements, err = sourceRequirements(rows, m.TargetNames())
	if err != nil {
		return nil, err
	}
	if opts.workRunID == "" {
		opts.designFailures = p.designFailures(m)
	}
	var paths []string
	known := map[string]bool{}
	for _, row := range rows {
		p.Scope = append(p.Scope, row.ID)
		for _, b := range row.Symbols {
			known[b.ID] = true
		}
		if row.Discovery != nil {
			paths = append(paths, discoveryPaths(source, row.Discovery)...)
		}
	}
	if symbolScope(rows) {
		if err := p.inventoryFunctions(source, rows, c, opts.discoverySkip); err != nil {
			return nil, err
		}
		if err := p.refreshOptions(m, rows); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return p, p.save(m)
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no oracle discovery paths in the selected milestones")
	}
	if err := discoverStatements(ctx, m, source, paths); err != nil {
		return nil, fmt.Errorf("discover oracle statements: %w", err)
	}
	if opts.probePreflight == nil {
		opts.probePreflight = &probePreflightCache{}
	}
	groups := map[string][]DiscoveryBehavior{}
	// Only a new verified checkpoint can satisfy a larger prepared set.
	for _, row := range rows {
		extra, err := probeExtensions(ctx, m, opts, row, c)
		if err != nil {
			return nil, err
		}
		for _, x := range extra {
			s := x.symbol
			if known[s.ID] || !slices.Contains(paths, s.Source) {
				continue
			}
			known[s.ID] = true
			status := "ready"
			if opts.discoverySkip[s.ID] {
				status = "deferred"
			}
			groups[s.Source] = append(groups[s.Source], x.proposal(status))
		}
	}
	// Keep the verified part of this proposal across later scans of the
	// same scope. Existing discoveries outside the proposal stay separate.
	if previous, err := ReadDiscoveryPlan(m, rows); err == nil && previous != nil && previous.OracleDigest == digest && previous.sameDiscoveryScope(rows) {
		for _, group := range previous.Milestones {
			for _, b := range group.Behaviors {
				if b.Verified && !known[b.Symbol] {
					known[b.Symbol] = true
					groups[group.Source] = append(groups[group.Source], b)
				}
			}
		}
	}
	// Multiple milestones can share a path. Assess an ongoing scope first
	// so a narrower roadmap check cannot hide its available design offers.
	scopes := slices.Clone(rows)
	ongoing := func(row gate.MilestoneStatus) bool { return row.Discovery != nil && row.Discovery.AfterAcceptance }
	sort.SliceStable(scopes, func(i, j int) bool { return ongoing(scopes[i]) && !ongoing(scopes[j]) })
	for _, row := range scopes {
		if row.Discovery == nil {
			continue
		}
		opts.discovery = row.Discovery
		choices := discoveryChoices(source, c, opts, m.TargetNames(), bindings, oracles)
		if choices == nil {
			return nil, fmt.Errorf("%s needs indexed Go sources for discovery", row.ID)
		}
		var results map[string]probeReadiness
		if m.Goal != nil && m.Goal.AdapterRepair != nil && m.Goal.AdapterRepair.Preflight != nil {
			results, err = probeResults(ctx, m, opts, digest, choices)
			if err != nil {
				return nil, fmt.Errorf("inspect probes for %s: %w", row.ID, err)
			}
		}
		for _, choice := range choices {
			if known[choice.Symbol] {
				continue
			}
			status, reason := opts.assessDiscoveryProbe(m, &choice, results[choice.ID])
			if status == "" {
				continue
			}
			known[choice.Symbol] = true
			groups[choice.Source] = append(groups[choice.Source], DiscoveryBehavior{Symbol: choice.Symbol, Line: choice.Line, Status: status, Reason: reason})
		}
	}
	for _, file := range source.paths {
		items := groups[file]
		if len(items) == 0 {
			continue
		}
		id := "ir-" + strings.NewReplacer("/", "-", "_", "-").Replace(strings.TrimSuffix(file, path.Ext(file)))
		p.Milestones = append(p.Milestones, DiscoveryMilestone{ID: id, Source: file, Behaviors: items})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := p.save(m); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *DiscoveryPlan) save(m *manifest.Manifest) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	var doc strings.Builder
	fmt.Fprintf(&doc, "# Proposed IR milestones\n\n%s.\n\nOracle pin `%s`\n\n", p.Summary(), p.OracleDigest)
	if p.Declared {
		doc.WriteString("This plan covers the selected roadmap functions in the pinned source. A measured function can enter IR learning. A binding still needs the full project gate. Interface claims such as command options are tracked separately.\n")
	} else {
		doc.WriteString("This snapshot covers unbound Go declarations and supported statements within the selected discovery paths. Fallback paths include only prepared probes. A ready behavior still needs measurement and verification. Additional inputs check existing bindings and may require IR repairs.\n")
	}
	for _, group := range p.Milestones {
		fmt.Fprintf(&doc, "\n## %s\n\n", group.ID)
		for _, b := range group.Behaviors {
			if b.Verified {
				fmt.Fprintf(&doc, "- [x] `%s` at `%s:%d` — verified\n", b.Symbol, group.Source, b.Line)
				continue
			}
			fmt.Fprintf(&doc, "- [ ] `%s` at `%s:%d` — %s", b.Symbol, group.Source, b.Line, b.Status)
			if b.Reason != "" {
				fmt.Fprintf(&doc, " — %s", singleLine(b.Reason))
			}
			fmt.Fprintln(&doc)
		}
	}
	if len(p.Proposals) > 0 {
		doc.WriteString("\n## Source review and executable milestones\n\nC helpers are source review proposals. Each command option appears under its first category. Executable comparisons on all targets verify only the scope shown. Source review alone earns no implementation credit.\n")
		for _, group := range p.Proposals {
			fmt.Fprintf(&doc, "\n### %s (%d)\n\n", group.ID, len(group.Behaviors))
			for _, b := range group.Behaviors {
				if group.Kind == "option" {
					mark := " "
					if b.Verified {
						mark = "x"
					}
					fmt.Fprintf(&doc, "- [%s] `%s` at `%s:%d` — %s · %s\n", mark, b.Spelling(), group.Source, b.Line, b.Status, singleLine(b.Reason))
					continue
				}
				fmt.Fprintf(&doc, "- `%s` at `%s:%d` — %s\n", b.Symbol, group.Source, b.Line, singleLine(b.Reason))
			}
		}
	}
	if err := writePlanFile(m.Path("docs"), "DISCOVERY-PLAN.md", []byte(doc.String())); err != nil {
		return err
	}
	return writePlanFile(m.Path("docs"), discoveryFile, append(data, '\n'))
}
