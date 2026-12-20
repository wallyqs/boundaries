package learn

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/provenance"
)

// IsLatestStandalone distinguishes a focused pass from a synthesis check
// within a running roadmap worker, including after either one exits.
func (s *SynthesisState) IsLatestStandalone(m *manifest.Manifest) bool {
	return s != nil && s.Standalone && s.newerThanGoal(m)
}

// InterfaceProgress is an offline snapshot. Reading it may hash local files
// but never executes the oracle, compiler, model or verification commands.
type InterfaceProgress struct {
	Dependencies *DependencyProgress `json:"dependencies,omitempty"`
	index        synthesis.Catalog
	Digest       string              `json:"oracle_digest,omitempty"`
	Surface      string              `json:"surface,omitempty"`
	Target       string              `json:"target,omitempty"`
	Leaves       int                 `json:"canonical_leaves"`
	Groups       int                 `json:"groups"`
	Aliases      int                 `json:"aliases"`
	Reviewed     int                 `json:"reviewed"`
	ReviewTotal  int                 `json:"review_total"`
	ReviewUnit   string              `json:"review_unit,omitempty"`
	Verified     int                 `json:"verified_decisions"`
	Decisions    int                 `json:"required_decisions"`
	Bound        int                 `json:"bound"`
	Accepted     int                 `json:"accepted"`
	Scenarios    int                 `json:"passing_scenarios"`
	HeldOut      int                 `json:"held_out_scenarios"`
	Current      bool                `json:"current_artifact"`
	Artifact     string              `json:"artifact,omitempty"`
	SHA          string              `json:"artifact_sha256,omitempty"`
	Checked      time.Time           `json:"accepted_at,omitzero"`
	Unknown      string              `json:"unknown,omitempty"`
	Scope        []string            `json:"selected,omitempty"`
	Filter       *CoverageFilter     `json:"filter,omitempty"`
	Queue        *SynthesisState     `json:"queue,omitempty"`
	Shared       []CapabilityStatus  `json:"shared_capabilities,omitempty"`
	Handoffs     []CommandHandoff    `json:"handoffs,omitempty"`
	Application  *OperationProgress  `json:"application,omitempty"`
	Commands     *CommandProgress    `json:"command_plan,omitempty"`
	CLIOptions   *OptionCounts       `json:"cli_options,omitempty"`
	Operations   []OperationProgress `json:"operations,omitempty"`
}

// CommandProgress partitions canonical actions only. Bound commands can
// require a fresh run when the binary or the project inputs change.
type CommandProgress struct {
	Resolve        int `json:"ready_to_resolve,omitempty"`
	Verified       int `json:"verified"`
	ValidationOnly int `json:"validation_only"`
	Recheck        int `json:"recheck"`
	Ready          int `json:"ready"`
	Compose        int `json:"ready_to_compose"`
	// Drivers counts the subset of Compose that first needs a checked driver.
	Drivers int `json:"via_driver_synthesis,omitempty"`
	Measure int `json:"needs_measurement"`
	Blocked int `json:"blocked"`
}

// These leaves have a candidate path, but the scheduler may have deferred
// or rejected the current inputs. They are distinct from missing support.
func (c CommandProgress) pending() int {
	return c.Resolve + c.Ready + c.Compose + c.Measure + c.Recheck
}

func (c CommandProgress) total() int {
	return c.Verified + c.ValidationOnly + c.Blocked + c.pending()
}

func (c CommandProgress) Summary() string {
	extra := ""
	if c.Resolve > 0 {
		extra = fmt.Sprintf(" · %d ready for offer review", c.Resolve)
	}
	if c.Drivers > 0 {
		extra += fmt.Sprintf(" · %d via driver synthesis", c.Drivers)
	}
	return fmt.Sprintf("Command milestones · %d verified action scopes · %d validation only · %d ready to bind · %d available for synthesis · %d need measurements · %d to recheck · %d blocked", c.Verified, c.ValidationOnly, c.Ready, c.Compose, c.Measure, c.Recheck, c.Blocked) + extra
}

func (c *CommandProgress) record(r synthesis.Route, op *OperationProgress) {
	op.ValidationOnly = r.Runtime != nil && r.Runtime.ValidationOnly
	switch {
	case len(op.Accepted) > 0 && op.ValidationOnly:
		op.State = "validation_only"
		c.ValidationOnly++
	case len(op.Accepted) > 0:
		op.State = "verified"
		c.Verified++
	case op.Bound:
		op.State = "recheck"
		c.Recheck++
	case op.Driver != "":
		op.State = "ready_for_driver"
		c.Compose++
		c.Drivers++
	case op.Inspection != nil && op.Inspection.State == "ready":
		op.State = "ready_to_resolve"
		c.Resolve++
	case op.Compose != nil:
		op.State = "ready_to_compose"
		c.Compose++
	case r.Profile == "" || len(r.Missing) > 0:
		op.State = "blocked"
		c.Blocked++
	case len(op.Verified) < len(op.Required) || len(op.Observed) < len(r.Observations):
		op.State = "needs_measurement"
		c.Measure++
	default:
		op.State = "ready"
		c.Ready++
	}
	if r.Runtime != nil {
		op.Adapter = r.Runtime.Goal
		op.Effects = slices.Clone(r.Effects)
	}
}

// CoverageFilter reports the focused denominator separately from both the
// worker's selected queue and the project totals. --missing hides rows only.
type CoverageFilter struct {
	Focus       string `json:"focus"`
	CLIOptions  bool   `json:"cli_options,omitempty"`
	Application bool   `json:"application,omitempty"`
	Leaves      int    `json:"canonical_leaves"`
	Bound       int    `json:"bound"`
	Accepted    int    `json:"accepted"`
	Scenarios   int    `json:"passing_scenarios"`
	Current     bool   `json:"current_artifact"`
}

func (p *InterfaceProgress) Focused(focus string) *CoverageFilter {
	if focus == "" {
		return nil
	}
	f := &CoverageFilter{Focus: focus, Current: p.Current, CLIOptions: p.CLIOptions != nil}
	for _, op := range p.Rows(focus, false) {
		if op.ID == synthesis.ApplicationID {
			f.Application = true
			continue
		}
		f.Leaves++
		if op.Bound {
			f.Bound++
		}
		if len(op.Accepted) > 0 {
			f.Accepted++
			f.Scenarios += len(op.Accepted)
		}
	}
	return f
}

func (f *CoverageFilter) String() string {
	if f.CLIOptions {
		if f.Leaves == 0 {
			return fmt.Sprintf("No CLI option matching %q.", f.Focus)
		}
		return fmt.Sprintf("Focus %q · %d/%d verified option scopes", f.Focus, f.Accepted, f.Leaves)
	}
	if f.Application && f.Leaves == 0 {
		return fmt.Sprintf("Focus %q · application entry point", f.Focus)
	}
	if f.Leaves == 0 {
		return "No matching operation in this inventory."
	}
	accepted := "unknown"
	if f.Current {
		accepted = coverageFraction(f.Accepted, f.Leaves)
	}
	return fmt.Sprintf("Focus %q · bound %s · accepted subsets %s", f.Focus, coverageFraction(f.Bound, f.Leaves), accepted)
}

type OperationProgress struct {
	OptionGroup    string                   `json:"option_group,omitempty"`
	Finding        *driverir.Task           `json:"driver_finding,omitempty"`
	Inspection     *synthesis.Inspection    `json:"inspection,omitempty"`
	Action         string                   `json:"action,omitempty"`
	Declaration    *synthesis.Location      `json:"declaration,omitempty"`
	Helpers        []synthesis.ActionHelper `json:"helpers,omitempty"`
	HostUses       []synthesis.HostUse      `json:"host_uses,omitempty"`
	UnboundFlags   []synthesis.FlagRef      `json:"unbound_flags,omitempty"`
	Compose        *synthesis.ActionHelper  `json:"compose,omitempty"`
	Driver         string                   `json:"driver_to_synthesize,omitempty"`
	ValidationOnly bool                     `json:"validation_only,omitempty"`
	ID             string                   `json:"id"`
	State          string                   `json:"state,omitempty"`
	Adapter        string                   `json:"adapter,omitempty"`
	Effects        []string                 `json:"effects,omitempty"`
	Checks         int                      `json:"required_scenarios,omitempty"`
	HeldOut        int                      `json:"held_out_scenarios,omitempty"`
	Name           string                   `json:"name"`
	Aliases        []string                 `json:"aliases,omitempty"`
	Scope          string                   `json:"scope,omitempty"`
	Existing       string                   `json:"existing,omitempty"`
	Required       []string                 `json:"required_decisions,omitempty"`
	Verified       []string                 `json:"verified_decisions,omitempty"`
	Observed       []string                 `json:"observations,omitempty"`
	Bound          bool                     `json:"bound"`
	Accepted       []string                 `json:"passed_scenarios,omitempty"`
	Missing        []string                 `json:"missing,omitempty"`
	FollowUp       []string                 `json:"follow_up,omitempty"`
}

// Only count actual public bindings with measured fixtures. An observation
// used for planning never contributes to the runtime decision denominator.
type decisionProof struct {
	measured   map[string]measuredBinding
	bindings   map[string]string
	pathInputs map[string]string
	fixtures   int
}

// The contract alone does not prove a decision. A Go command may reuse
// only a public target binding backed by measurements of that declaration.
func decisionEvidence(m *manifest.Manifest, cat *synthesis.Catalog) (*decisionProof, error) {
	proof := &decisionProof{bindings: map[string]string{}}
	if m.Oracle.Inventory == nil {
		return proof, nil
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if os.IsNotExist(err) {
		return proof, nil
	}
	if err != nil {
		return nil, err
	}
	if c.Oracle.Digest != cat.Digest {
		return nil, fmt.Errorf("contract belongs to a different oracle pin")
	}
	b, _, err := gate.LoadIR(m, true)
	if err != nil {
		return nil, err
	}
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return nil, err
	}
	problems, counts := conformance.Validate(cases, b)
	if len(problems) > 0 {
		return nil, fmt.Errorf("cannot count invalid fixtures: %s", problems[0])
	}
	// Positions in the combined IR module can move whenever another
	// decision is learned. The formatted declaration is location-free.
	proof.pathInputs = map[string]string{}
	projected := map[string]bool{}
	for _, r := range cat.Routes {
		if r.Projected() {
			for _, d := range r.AllDecisions() {
				projected[strings.TrimPrefix(d.Function, "@")] = true
			}
		}
	}
	// Keep fixture rows only for the handful of public decisions that
	// may cover a typed blocker. Never retain the full IR or its corpus.
	potential := measuredCandidates(cat, c)
	data := make(map[string][]*conformance.Case, len(projected)+len(potential))
	if len(projected)+len(potential) > 0 {
		for _, row := range cases {
			if projected[row.Function] || potential[row.Function] != "" {
				data[row.Function] = append(data[row.Function], row)
			}
		}
	}
	for _, s := range c.Symbols {
		claim := s.Targets[cat.Target]
		if claim == nil || claim.Status != contract.Implemented {
			continue
		}
		name := strings.TrimPrefix(claim.Binding, "@")
		f := b.Funcs[name]
		if f != nil && f.Public() && counts[name] > 0 && (f.Targets() == nil || slices.Contains(f.Targets(), cat.Target)) {
			if cat.Surface == "cli" && cat.Target == "go" && (s.Source == "" || s.Line < 1 || f.Oracle() != s.Source+":"+s.ID) {
				continue
			}
			if potential[name] == s.ID && s.ID != "" {
				if proof.measured == nil {
					proof.measured = map[string]measuredBinding{}
				}
				proof.measured[s.ID] = measuredFunction(s, b, f, data[name])
			}
			if rows := data[name]; projected[name] {
				decl := ir.FormatModule(&ir.Module{Decls: []ir.Decl{f}})
				proof.pathInputs[claim.Binding] = synthesisHash(s, decl, rows)
			}
			proof.bindings[claim.Binding] = s.ID
			proof.fixtures += counts[name]
		}
	}
	return proof, nil
}

// A failed model join is different from missing driver support. Apply the
// outcome to the display copy only, and only for that exact inspected branch.
// An unrelated rejection must never mask newly available evidence.
func displayReview(i *synthesis.Inspection, id string, q *SynthesisState) {
	if q == nil || i == nil || i.State != "ready" || i.Evidence == "" {
		return
	}
	t := q.Tasks["discovery/resolve/"+id]
	if t == nil || t.Evidence != i.Evidence || t.Reason == "" {
		return
	}
	switch t.Status {
	case "rejected":
		i.Reject("proposal", t.Reason, "review the rejected references or submit a new handoff for "+id)
	case "blocked":
		i.State = "deferred"
		i.Reasons = append(i.Reasons, synthesis.Issue{Kind: "deferred", Location: i.Action.Location, Detail: t.Reason, Next: "check model configuration and steering"})
	}
}

// An older workspace may have a valid catalog without a command plan.
// Supplement display rows only when the pin and declaration agree. A
// plan is never consulted to decide what to measure, build or credit.
func commandHints(m *manifest.Manifest, cat *synthesis.Catalog) map[string][]synthesis.ActionHelper {
	raw, err := os.ReadFile(m.Path(synthesis.CommandPlanPath))
	var plan synthesis.CommandPlan
	if err != nil || json.Unmarshal(raw, &plan) != nil || plan.Version != 1 || plan.Digest != cat.Digest {
		return nil
	}
	// Display-only. Neither Fragments nor the validated offer cache can
	// be populated from the persisted command plan.
	cat.Inspections = map[string]*synthesis.Inspection{}
	for id, a := range plan.Inspections {
		if r := cat.Lookup(id); r != nil && a != nil && r.Declaration != nil && r.Action == a.Action.Symbol && *r.Declaration == a.Action.Location {
			cat.Inspections[id] = a
		}
	}
	if plan.Analysis != nil && plan.Analysis.Version == synthesis.DependencySchema {
		cat.Hints = plan.Analysis
	}
	hints := map[string][]synthesis.ActionHelper{}
	for _, entry := range plan.Milestones {
		if len(entry.Helpers) == 0 || entry.Declaration == nil {
			continue
		}
		r := cat.Lookup(entry.ID)
		if r != nil && r.Action == entry.Action && r.Declaration != nil && *entry.Declaration == *r.Declaration {
			hints[r.ID] = entry.Helpers
		}
	}
	return hints
}

func ReadInterfaceProgress(m *manifest.Manifest) (*InterfaceProgress, error) {
	p := &InterfaceProgress{}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin == nil {
		p.Unknown = "No oracle pin yet"
		return p, nil
	}
	p.Digest = pin.Digest
	if p.Handoffs, err = readHandoffs(m, pin.Digest); err != nil {
		return nil, err
	}
	if q, err := ReadSynthesisState(m); err == nil && q.Digest == pin.Digest {
		p.Queue = q
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var proposed []synthesis.Milestone
	if review, err := ReadExploration(m); err == nil && review != nil {
		progress := review.Progress()
		p.Reviewed, p.ReviewTotal, p.ReviewUnit = progress.Reviewed, progress.Anchors, "locations"
	} else if raw, err := os.ReadFile(m.Path(synthesis.PlanPath)); err == nil {
		var plan synthesis.Plan
		if json.Unmarshal(raw, &plan) == nil && plan.Digest == pin.Digest {
			proposed = plan.Milestones
			p.ReviewUnit, p.ReviewTotal = "interfaces", len(plan.Milestones)
			for _, m := range plan.Milestones {
				if m.Reviewed() {
					p.Reviewed++
				}
			}
		}
	}
	cat, err := synthesis.ReadCatalog(m.Path(synthesis.CatalogPath))
	if os.IsNotExist(err) {
		if CanQueueExecutable(m) {
			if err := p.loadOptionProgress(m); err != nil {
				return nil, err
			}
			if p.CLIOptions != nil {
				return p, nil
			}
		}
		p.Unknown = "Run work --phase discovery to inventory public interfaces"
		if len(proposed) > 0 {
			p.Unknown = "Showing the discovery plan. No executable inventory yet."
			for _, entry := range proposed {
				row := OperationProgress{ID: entry.ID, Name: entry.ID, Scope: entry.Measurement, Declaration: &entry.Location}
				if entry.Reviewed() {
					row.State = "needs_measurement"
				}
				p.Operations = append(p.Operations, row)
			}
		}
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if err := cat.Validate(pin.Digest); err != nil {
		return nil, err
	}
	p.Surface, p.Target = cat.Surface, cat.Target
	p.index.Surface = cat.Surface
	proof, err := decisionEvidence(m, cat)
	if err != nil {
		return nil, err
	}
	bindings := proof.bindings
	program, err := boundRoutes(m, cat)
	if err != nil {
		return nil, err
	}
	passed := map[string][]string{}
	var currentReceipt *synthesis.Receipt
	var applicationHeldOut int
	var auditErr error
	if receipt, err := synthesis.Current(m, program); err != nil {
		p.Unknown = err.Error()
		if os.IsNotExist(err) {
			p.Unknown = "No current executable and acceptance receipt"
		}
	} else {
		currentReceipt = receipt
		p.Current, p.Artifact, p.SHA, p.Checked = true, receipt.Artifact, receipt.SHA, receipt.At
		if m.GoShell() != nil {
			auditErr = provenance.CheckShellReport(m, program, receipt)
		}
		for _, c := range receipt.Cases {
			passed[c.Operation] = append(passed[c.Operation], c.ID)
			if c.Group == "held-out" && c.Operation == synthesis.ApplicationID {
				applicationHeldOut++
			} else if c.Group == "held-out" {
				p.HeldOut++
			}
		}
	}
	if cat.Surface == "cli" || m.Synthesis != nil && m.Synthesis.Binary != nil {
		row := &OperationProgress{ID: synthesis.ApplicationID, Name: "Application entry point"}
		p.Application = row
		p.index.Application = &synthesis.Route{ID: row.ID}
		if m.Synthesis != nil && m.Synthesis.Binary != nil {
			row.Checks = len(synthesis.BinaryCases(m.Synthesis.Binary))
		}
		if a := cat.Application; a != nil {
			row.Name += " · " + a.Name
			row.Scope = a.Scope
			row.Bound = program.Application != nil && synthesisHash(program.Application) == synthesisHash(a)
		}
		if m.Synthesis == nil || m.Synthesis.Binary == nil {
			row.Missing = []string{missingBinaryProfile}
		} else if !row.Bound {
			row.Missing = []string{"Run work --phase shell --focus application"}
		} else if !p.Current {
			row.Missing = []string{"Recheck the application on the current artifact"}
		} else {
			row.Accepted, row.HeldOut = passed[row.ID], applicationHeldOut
		}
	}
	required, verified := map[string]bool{}, map[string]bool{}
	flags := cat.UnboundFlags()
	var hints map[string][]synthesis.ActionHelper
	if cat.Surface == "cli" {
		p.Commands = &CommandProgress{}
		hints = commandHints(m, cat)
		for id, i := range cat.Inspections {
			displayReview(i, id, p.Queue)
		}
	}
	for _, r := range cat.Routes {
		p.index.Routes = append(p.index.Routes, synthesis.Route{Name: r.Name, ID: r.ID, Aliases: r.Aliases, Group: r.Group})
		p.Aliases += len(r.Aliases)
		if r.Group {
			p.Groups++
			continue
		}
		p.Leaves++
		row := OperationProgress{ID: r.ID, Name: r.Name, Aliases: r.Aliases, Scope: r.Scope, Existing: r.Existing, Missing: slices.Clone(r.Missing), FollowUp: r.FollowUp}
		if p.Queue != nil && slices.Contains(p.Queue.Scope, r.ID) {
			p.Scope = append(p.Scope, r.ID)
		}
		for _, d := range r.AllDecisions() {
			row.Required = append(row.Required, d.Function)
			required[d.Function] = true
			if bindings[d.Function] == d.Symbol {
				row.Verified = append(row.Verified, d.Function)
				verified[d.Function] = true
			} else {
				row.Missing = append(row.Missing, "Measure and verify "+d.Function+" for "+d.Symbol)
			}
		}
		for _, obs := range r.Observations {
			if bindings[obs] != "" {
				row.Observed = append(row.Observed, obs)
			} else {
				row.Missing = append(row.Missing, "Measure "+obs)
			}
		}
		if b := program.Lookup(r.ID); b != nil && synthesisHash(b) == synthesisHash(r) && r.Profile != "" && len(row.Missing) == 0 {
			row.Bound = true
			p.Bound++
			if len(passed[r.ID]) > 0 {
				row.Accepted = passed[r.ID]
				p.Accepted++
				p.Scenarios += len(row.Accepted)
			} else {
				row.Missing = append(row.Missing, "Recheck acceptance on the current artifact")
			}
		} else if len(row.Missing) == 0 {
			row.Missing = append(row.Missing, "Generate the executable binding")
		}
		if p.Commands != nil {
			row.Action, row.Declaration, row.Helpers = r.Action, r.Declaration, hints[r.ID]
			row.HostUses = cat.HostUses[r.ID]
			row.Inspection = cat.Inspections[r.ID]
			if next := row.Inspection.Next(); next != "" && !row.Bound {
				row.Missing = append([]string{next}, row.Missing...)
			}
			row.UnboundFlags = flags[r.ID]
			if o, ok := cat.Offers[r.ID]; ok && r.Runtime == nil && r.Profile == "" {
				row.Compose = &o.Helper
			} else if t := cat.Hints.DriverFinding(cat.Digest, r.ID); t != nil && r.Runtime == nil && r.Profile == "" {
				row.Finding = t
				if t.State == driverir.Ready {
					row.Driver = t.API
				}
				row.Missing = t.Blockers()
				if task := p.Queue.driverBlocker(t); task != nil {
					row.Driver = ""
					row.Missing = []string{task.Reason}
				}
			}
			p.Commands.record(r, &row)
		}
		p.Operations = append(p.Operations, row)
	}
	p.Decisions, p.Verified = len(required), len(verified)
	if cat.Surface == "cli" {
		if auditErr != nil {
			currentReceipt = nil
		}
		p.Dependencies = dependencyProgress(cat, program, currentReceipt, proof, p.Queue)
		p.readSharedCapabilities(m, cat, program, auditErr)
	}
	if len(p.Scope) == 0 && (p.Queue == nil || !slices.Contains(p.Queue.Scope, synthesis.ApplicationID)) {
		for _, r := range cat.Routes {
			if !r.Group && r.Profile != "" {
				p.Scope = append(p.Scope, r.ID)
			}
		}
	}
	return p, nil
}

func coverageFraction(n, total int) string {
	if total == 0 {
		return "unknown"
	}
	percent := fmt.Sprintf("%d%%", 100*n/total)
	if n > 0 && 100*n < total {
		percent = "<1%"
	}
	return fmt.Sprintf("%d/%d (%s)", n, total, percent)
}

func (p *InterfaceProgress) Acceptance() string {
	if !p.Current {
		return "unknown"
	}
	return coverageFraction(p.Accepted, p.Leaves)
}

// ActionCoverage excludes checks that only recognize an invalid invocation.
// A verified subset is evidence for its declared scope, not every option.
func (p *InterfaceProgress) ActionCoverage() string {
	if !p.Current || p.Commands == nil {
		return "unknown"
	}
	return coverageFraction(p.Commands.Verified, p.Leaves)
}

func (p *InterfaceProgress) Pending() string {
	if op := p.Application; op != nil && len(op.Missing) != 0 {
		return op.Name + " · " + op.Missing[0]
	}
	for _, op := range p.Rows("", false) {
		if op.State == "ready_for_driver" {
			return op.Label()
		}
		if op.State == "ready_to_resolve" {
			return op.Name + " · resolve a guarded offer"
		}
		if op.State == "ready_to_compose" && op.Compose != nil {
			return op.Name + " · available for synthesis via " + op.Compose.Symbol
		}
		if len(op.Missing) > 0 && (slices.Contains(p.Scope, op.ID) || op.Scope != "") {
			return op.Name + " · " + op.Missing[0]
		}
	}
	return ""
}

func (p *InterfaceProgress) Summary() []string {
	return p.SummaryFor(nil)
}

// SummaryFor leaves the application in the detail rows when the user
// selected it explicitly. Otherwise it appears alongside the project totals.
func (p *InterfaceProgress) SummaryFor(rows []OperationProgress) []string {
	var lines []string
	if p.CLIOptions != nil {
		return []string{p.CLIOptions.Summary(), fmt.Sprintf("%d executable option groups · %d short aliases", p.Groups, p.Aliases)}
	}
	if p.ReviewUnit != "" {
		lines = append(lines, fmt.Sprintf("Oracle review · %s %s", coverageFraction(p.Reviewed, p.ReviewTotal), p.ReviewUnit))
	}
	if a := p.Application; a != nil {
		if !slices.ContainsFunc(rows, func(row OperationProgress) bool { return row.ID == a.ID }) {
			lines = append(lines, a.Label())
			if len(a.Missing) > 0 {
				lines = append(lines, a.Missing[0])
			}
		}
		if p.Leaves == 0 {
			return lines
		}
	}
	if p.Leaves == 0 {
		return append(lines, "Executable coverage unknown. "+p.Unknown)
	}
	surface := "library functions"
	if p.Surface == "cli" {
		surface = "command leaves"
	}
	lines = append(lines, fmt.Sprintf("Scope · %d %s · %d groups · %d aliases", p.Leaves, surface, p.Groups, p.Aliases),
		"Required runtime IR · "+coverageFraction(p.Verified, p.Decisions),
		"Bound interfaces · "+coverageFraction(p.Bound, p.Leaves),
		"Accepted subsets · "+p.Acceptance())
	if p.Current {
		lines = append(lines, fmt.Sprintf("%d scenarios passed · %d held out · %.12s", p.Scenarios, p.HeldOut, p.SHA))
	} else {
		lines = append(lines, p.Unknown)
	}
	if c := p.Commands; c != nil {
		lines = append(lines, "Verified action scopes · "+p.ActionCoverage(), c.Summary())
	}
	return lines
}

func (p *InterfaceProgress) handoffState(h CommandHandoff) string {
	for _, op := range p.Operations {
		if op.ID == h.Operation && len(op.Accepted) > 0 && p.Current {
			return op.State
		}
	}
	q := p.Queue
	if q == nil || q.Updated.Before(h.Requested) || !slices.Contains(q.Scope, h.Operation) {
		return "queued"
	}
	if active := q.Tasks[q.Active]; active != nil && slices.Contains(active.Operations, h.Operation) {
		return "running " + active.Stage
	}
	for _, id := range q.Order {
		t := q.Tasks[id]
		if t != nil && t.Status != "verified" && slices.Contains(t.Operations, h.Operation) {
			return t.Status + " " + t.Stage
		}
	}
	return "awaiting current evidence"
}

func (p *InterfaceProgress) QueueLines() []string {
	var lines []string
	for _, h := range p.Handoffs {
		lines = append(lines, fmt.Sprintf("Handoff · %s · %s", h.Operation, p.handoffState(h)))
	}
	q := p.Queue
	if project := p.SharedProgress(); project != nil && (q == nil || q.Capabilities == nil || q.Capabilities.Total < project.Total) {
		if project.Total > 0 {
			lines = append(lines, project.Summary())
		}
		if q == nil || q.Capabilities == nil {
			lines = append(lines, project.Lines()...)
		}
	}
	if q == nil {
		return lines
	}
	if q.Capabilities != nil {
		c := p.queueCapabilities()
		if q.Focus != "" && c.Total < len(p.Shared) {
			lines = append(lines, fmt.Sprintf("Shared selection · %s · %d/%d verified · %d bindings · %d checks", q.Focus, c.Verified, c.Total, c.Bindings, c.Scenarios))
		} else {
			lines = append(lines, c.Summary())
		}
		lines = append(lines, c.Lines()...)
	}
	if len(q.Scope) > 0 {
		scope := strings.Join(q.Scope[:min(5, len(q.Scope))], ", ")
		if len(q.Scope) > 5 {
			scope += fmt.Sprintf(" and %d more", len(q.Scope)-5)
		}
		lines = append(lines, "Selected · "+scope)
	}
	if q.Active != "" {
		lines = append(lines, "Active · "+q.Active)
	} else {
		lines = append(lines, fmt.Sprintf("Queue · %s (%s)", q.Status, q.Phase))
	}
	if q.LastVerified != "" {
		lines = append(lines, "Last verified · "+q.LastVerified)
	}
	if q.Next != "" {
		next := "Next · " + q.Next
		if t := q.Tasks[q.Next]; t != nil && !t.NextRetry.IsZero() {
			next += " at " + t.NextRetry.Local().Format(time.TimeOnly)
		}
		lines = append(lines, next)
	}
	for _, id := range q.Order {
		t := q.Tasks[id]
		if t.Shared && q.Capabilities != nil && q.Capabilities.Blocker != "" {
			continue
		}
		if t.Status == "rejected" || t.Status == "blocked" || t.Status == "retry" {
			lines = append(lines, "Blocked · "+id+" · "+t.Reason)
		}
	}
	return lines
}

func (r OperationProgress) Label() string {
	name := r.Name
	if r.ID == synthesis.ApplicationID && len(r.Accepted) > 0 {
		return fmt.Sprintf("%s · %s binary checks · %d held out", name, coverageFraction(len(r.Accepted), r.Checks), r.HeldOut)
	}
	if len(r.Aliases) > 0 {
		name += " (" + strings.Join(r.Aliases, ", ") + ")"
	}
	if r.OptionGroup != "" {
		return name + " · " + r.State + " · " + r.OptionGroup
	}
	if r.ValidationOnly {
		name += " · validation only"
	}
	switch {
	case len(r.Accepted) > 0:
		return fmt.Sprintf("%s · %d scenarios passed", name, len(r.Accepted))
	case r.Bound:
		return name + " · bound, acceptance pending"
	case r.Existing != "":
		return name + " · partial, handwritten"
	case r.State == "ready":
		return name + " · ready to bind"
	case r.State == "ready_to_resolve":
		return name + " · ready for offer review"
	case r.State == "ready_for_driver":
		return name + " · synthesize driver for " + r.Driver
	case r.Compose != nil:
		return name + " · available for synthesis via " + r.Compose.Symbol
	case r.State == "needs_measurement":
		return name + " · needs measurements"
	default:
		return name + " · pending"
	}
}

func (p *InterfaceProgress) Rows(focus string, missing bool) []OperationProgress {
	if p.CLIOptions != nil {
		return p.optionRows(focus, missing)
	}
	var rows []OperationProgress
	var selected map[string]bool
	if focus != "" {
		selected = p.selectCapabilityOrCommand(focus)
	}
	if a := p.Application; a != nil && (selected[a.ID] || focus == "" && missing) && (!missing || len(a.Missing) > 0) {
		rows = append(rows, *a)
	}
	for _, r := range p.Operations {
		if focus != "" {
			if !selected[r.ID] {
				continue
			}
		} else if !missing && !slices.Contains(p.Scope, r.ID) && r.Scope == "" && r.Existing == "" && !r.Bound && r.Compose == nil && r.Driver == "" && r.Finding == nil {
			continue
		}
		if !missing || len(r.Missing) > 0 || len(r.FollowUp) > 0 || len(r.UnboundFlags) > 0 {
			rows = append(rows, r)
		}
	}
	slices.SortStableFunc(rows, func(a, b OperationProgress) int {
		rank := func(x OperationProgress) int {
			// The last worker scope often contains only passing actions.
			// In a backlog, offer executable work first, followed by
			// missing actions and finally other modes of passing actions.
			if missing {
				switch x.State {
				case "blocked":
					return 4
				case "validation_only":
					return 5
				case "verified":
					return 6
				}
			}
			switch {
			case slices.Contains(p.Scope, x.ID) || x.Compose != nil || x.Driver != "":
				return 0
			case x.Scope != "":
				return 1
			case x.Existing != "":
				return 2
			default:
				return 3
			}
		}
		return rank(a) - rank(b)
	})
	return rows
}

// SourceLines are shared by focused coverage in the CLI and code sidebar.
func (r OperationProgress) SourceLines() []string {
	var lines []string
	if r.OptionGroup != "" && r.Declaration != nil {
		return []string{fmt.Sprintf("Option table · %s:%d", r.Declaration.Source, r.Declaration.Line)}
	}
	if r.Declaration != nil {
		lines = append(lines, fmt.Sprintf("Action · %s (%s:%d)", r.Action, r.Declaration.Source, r.Declaration.Line))
	}
	if f := r.Finding; f != nil && f.Expansion != nil {
		e := f.Expansion
		lines = append(lines, e.Stage+" · "+e.Diagnostic, "Passed · "+strings.Join(e.Passed, ", "))
		if steps, err := e.Compose(); f.State == driverir.Ready && err == nil {
			lines = append(lines, "Plan · "+strings.Join(steps, " → "))
		}
		for _, site := range f.Sites {
			lines = append(lines, fmt.Sprintf("%s · %s:%d", site.Call, site.Source, site.Line))
		}
	} else if i := r.Inspection; i != nil {
		lines = append(lines, fmt.Sprintf("Offer %s · %s · %d conditional writes", i.State, i.Branch, len(i.Writes)))
		for _, why := range i.Reasons {
			lines = append(lines, fmt.Sprintf("%s · %s (%s:%d) · %s", why.Kind, why.Detail, why.Source, why.Line, why.Next))
		}
	}
	for i := 0; i < len(r.UnboundFlags); {
		owner := r.UnboundFlags[i].Owner
		var names []string
		for i < len(r.UnboundFlags) && r.UnboundFlags[i].Owner == owner {
			names = append(names, "--"+r.UnboundFlags[i].Name)
			i++
		}
		lines = append(lines, "Outside action inputs · "+owner+" · "+strings.Join(names, ", "))
	}
	if len(r.Helpers) > 0 {
		lines = append(lines, "Inspect · "+helperLocations(r.Helpers))
	}
	// The source inventory includes excluded branches, for instance
	// archive loading in a verified live read. Label gaps only when
	// the action still needs a binding, using the capability report's
	// own definition of a candidate.
	candidates := map[string]bool{}
	var uses []synthesis.HostUse
	if r.State == "blocked" || r.ValidationOnly {
		uses = synthesis.HostCandidates(r.Action, r.HostUses)
		for _, u := range uses {
			candidates[u.API] = true
		}
	} else if len(r.UnboundFlags) > 0 {
		uses = synthesis.SupportingCalls(r.HostUses)
	}
	uses = append(uses, r.HostUses...)
	seen := map[string]bool{}
	for _, u := range uses {
		if seen[u.API] {
			continue
		}
		seen[u.API] = true
		role := "Oracle call"
		if u.Capability != "" {
			role = u.Capability
		} else if candidates[u.API] {
			role = "Unmapped"
		}
		lines = append(lines, fmt.Sprintf("%s · %s via %s (%s:%d)", role, u.API, u.Via, u.Source, u.Line))
		if len(seen) == 4 {
			break
		}
	}
	return lines
}

func (p *InterfaceProgress) Render(focus string, missing bool) string {
	rows := p.Rows(focus, missing)
	lines := p.SummaryFor(rows)
	if focus == "" {
		if site, ok := p.UnresolvedCall(""); ok {
			lines = append(lines, unresolvedLine(site))
		}
	}
	lines = append(lines, p.QueueLines()...)
	lines = append(lines, p.SharedLines(focus)...)
	filter := p.Focused(focus)
	if filter != nil {
		lines = append(lines, filter.String())
	}
	for _, op := range rows {
		lines = append(lines, op.Label())
		if focus != "" {
			for _, line := range p.CommandSourceLines(op) {
				lines = append(lines, "  "+line)
			}
		}
		if op.Adapter != "" {
			lines = append(lines, "  Adapter · "+op.Adapter+" · "+strings.Join(op.Effects, " → "))
		}
		if op.Scope != "" {
			lines = append(lines, "  Scope · "+op.Scope)
		}
		if !missing {
			if len(op.Verified) > 0 {
				lines = append(lines, "  Runtime IR · "+strings.Join(op.Verified, ", "))
			}
			if len(op.Observed) > 0 {
				lines = append(lines, "  Observations · "+strings.Join(op.Observed, ", "))
			}
			if len(op.Accepted) > 0 {
				lines = append(lines, "  Passed · "+strings.Join(op.Accepted, ", "))
			}
		}
		if len(op.FollowUp) > 0 {
			lines = append(lines, "  Follow-up · "+strings.Join(op.FollowUp, ", "))
		}
		for _, gap := range op.Missing {
			lines = append(lines, "  Needs · "+gap)
		}
	}
	if missing && len(rows) == 0 && (filter == nil || filter.Leaves > 0 || filter.Application) && (p.Leaves > 0 || p.Application != nil) {
		lines = append(lines, "No missing capabilities recorded for this selection.")
	}
	return strings.Join(lines, "\n") + "\n"
}

// ReadWorkGoal supplies the terminal with the worker that most recently
// owned the project lock. A standalone pass has no roadmap goal file.
func ReadWorkGoal(m *manifest.Manifest) (*GoalState, error) {
	var q *SynthesisState
	if m.Synthesis != nil {
		var err error
		q, err = ReadSynthesisState(m)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if q.IsLatestStandalone(m) {
			pin, err := oracle.ReadPin(m)
			if err != nil {
				return nil, err
			}
			if pin != nil && pin.Digest == q.Digest {
				s := synthesisAnchor(q.Digest)
				s.Status, s.RunID, s.Focus, s.SteeringRevision = q.Status, q.RunID, q.Focus, q.Revision
				if q.Local || q.Model != "" {
					s.Run = &WorkRun{Local: q.Local, Model: q.Model, Effort: q.Effort}
				}
				s.ActiveTask = q.activeTask(s)
				s.Capabilities = q.Capabilities
				s.Detail = fmt.Sprintf("Synthesis · %s · %d selected", q.Phase, len(q.Scope))
				if q.Detail != "" {
					s.Detail = q.Detail
				} else if q.Active != "" {
					s.Detail = q.Active
				} else if q.Next != "" {
					s.Detail += " · next " + q.Next
				}
				if task := q.Tasks[q.Next]; task != nil && !task.NextRetry.IsZero() {
					s.NextRetry = &task.NextRetry
				}
				return s, nil
			}
		}
	}
	s, err := ReadGoal(m)
	if err == nil {
		s.ActiveTask = q.activeTask(s)
		if q != nil && q.RunID == s.RunID && q.Digest == s.OracleDigest {
			s.Capabilities = q.Capabilities
		}
	}
	return s, err
}

// The coverage report is slower than the goal poll. Pair the live task
// with that poll so the previous report cannot keep a finished task lit.
func (q *SynthesisState) activeTask(s *GoalState) *SynthesisTask {
	if q == nil || q.Active == "" || q.Status != "running" || s.Status != "running" ||
		q.RunID != s.RunID || q.Digest != s.OracleDigest {
		return nil
	}
	return q.Tasks[q.Active]
}

func (s *GoalState) IsSynthesis() bool { return s != nil && s.Requirements == "synthesis-v1" }
