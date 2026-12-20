package learn

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// DriverProgress is a compact status view. Full declarations and
// permissions stay in the dependency plan, outside progress snapshots.
type DriverProgress struct {
	ID        string              `json:"id,omitempty"`
	Evidence  string              `json:"evidence_sha256,omitempty"`
	Expansion *driverir.Expansion `json:"expansion,omitempty"`
	Protocol  string              `json:"protocol"`
	API       string              `json:"api"`
	State     string              `json:"state"`
	Commands  []string            `json:"commands"`
	Reason    string              `json:"reason,omitempty"`
	Next      string              `json:"next,omitempty"`
}

func (p DriverProgress) Summary() string {
	parts := []string{p.Protocol, p.State, p.API, strings.Join(p.Commands, ", ")}
	if p.Reason != "" {
		parts = append(parts, p.Reason)
	}
	if e := p.Expansion; e != nil && p.State != driverir.Accepted {
		parts = append(parts, e.Stage+" · "+e.Diagnostic, "Passed "+strings.Join(e.Passed, ", "))
	}
	if p.Next != "" {
		parts = append(parts, "Next, "+p.Next)
	}
	return strings.Join(parts, " · ")
}

// CurrentCapabilities keeps live scheduling counters while showing the
// dependencies of the current pin, including grants withdrawn since the
// last worker checkpoint. Reading status never mutates the saved queue.
func (p *InterfaceProgress) CurrentCapabilities() *CapabilityProgress {
	c := p.SharedProgress()
	if p.Queue != nil && p.Queue.Capabilities != nil && (c == nil || p.Queue.Capabilities.Total >= c.Total) {
		c = p.queueCapabilities()
	}
	return c
}

func (p *InterfaceProgress) queueCapabilities() *CapabilityProgress {
	c := *p.Queue.Capabilities
	if p.Dependencies != nil {
		c.Dependencies = p.Dependencies
	}
	return &c
}

// DriverRows is shared by command explanations, work reports and the
// terminal. A missing primitive can precede any executable driver task.
// Keep these requests advisory, even if they have the same API as a
// permission granted to a different caller.
func (d *DependencyProgress) DriverRows() []DriverProgress {
	if d == nil {
		return nil
	}
	rows := slices.Clone(d.DriverTasks)
	for _, g := range d.Gaps {
		why := g.Limits
		if why == "" {
			why = "missing " + g.Effect
		}
		rows = append(rows, DriverProgress{Protocol: g.Effect, API: g.API, Commands: g.Scope, State: "blocked", Reason: why, Next: g.Cleanup})
	}
	return rows
}

// UnresolvedCall reports the first unresolved typed call at the last
// checkpoint. An empty id selects the highest-ranked outstanding call.
// Sites and caller IDs have independent orderings. A shared helper may
// also serve multiple entry declarations. Never guess from a short name.
func (p *InterfaceProgress) UnresolvedCall(id string) (extensionir.UnresolvedCall, bool) {
	q := p.Queue
	if p.Digest == "" || q == nil || q.Digest != p.Digest || q.Acquisition == nil || q.Acquisition.Pin != p.Digest {
		return extensionir.UnresolvedCall{}, false
	}
	for _, b := range q.Acquisition.Blockers {
		if b.API == "" || b.Signature == "" || id != "" && !slices.Contains(b.Callers, id) {
			continue
		}
		for _, site := range b.Sites {
			if site.API != b.API || site.Signature != b.Signature || site.Procedure == "" || site.File == "" || site.Line < 1 || site.Column < 1 {
				continue
			}
			for _, op := range p.Operations {
				if id != "" && op.ID != id || !slices.Contains(b.Callers, op.ID) {
					continue
				}
				if q.Acquisition.matchesCall(op, site, len(b.Sites) == 1) {
					return site, true
				}
			}
		}
	}
	return extensionir.UnresolvedCall{}, false
}

func (a *AcquisitionPlan) matchesCall(op OperationProgress, site extensionir.UnresolvedCall, unique bool) bool {
	if op.Bound || op.State != "blocked" || op.Action == "" || op.Declaration == nil {
		return false
	}
	if op.Action == site.Procedure {
		return op.Declaration.Source == site.File && (site.Declaration == 0 || op.Declaration.Line == site.Declaration)
	}
	// If every caller stops at the same helper, check the entry
	// declaration too. Multiple helper sites are ambiguous.
	if unique {
		for _, gap := range a.Gaps {
			for _, caller := range gap.Callers {
				if caller.ID == op.ID && caller.Action == op.Action && caller.At == *op.Declaration {
					return true
				}
			}
		}
	}
	return false
}

func unresolvedLine(u extensionir.UnresolvedCall) string {
	return fmt.Sprintf("Unresolved call · %s via %s (%s:%d:%d) · %s", u.API, u.Procedure, u.File, u.Line, u.Column, u.Signature)
}

// CommandSourceLines keeps the observed blocker ahead of the broader
// inventory, which can also contain calls on unreachable branches.
func (p *InterfaceProgress) CommandSourceLines(op OperationProgress) []string {
	lines := op.SourceLines()
	if op.State != "blocked" || op.ID == "" {
		return lines
	}
	if site, ok := p.UnresolvedCall(op.ID); ok {
		lines = append([]string{unresolvedLine(site)}, lines...)
	}
	return lines
}

// ExplainPendingCommand uses exact names and sibling aliases only. Never
// manufacture an executable declaration to describe a blocked operation.
func (p *InterfaceProgress) ExplainPendingCommand(name string) (string, bool) {
	name = strings.TrimSpace(name)
	for _, op := range p.Operations {
		if name == "" || op.Bound {
			continue
		}
		parent := op.Name[:strings.LastIndexByte(op.Name, ' ')+1]
		if name != op.ID && name != op.Name && !slices.ContainsFunc(op.Aliases, func(alias string) bool { return parent+alias == name }) {
			continue
		}
		lines := []string{op.Label()}
		for _, d := range p.Dependencies.DriverRows() {
			if d.State != driverir.Accepted && slices.Contains(d.Commands, op.ID) {
				lines = append(lines, "Driver · "+d.Summary())
			}
		}
		lines = append(lines, p.CommandSourceLines(op)...)
		for _, gap := range op.Missing {
			lines = append(lines, "Pending · "+gap)
		}
		return strings.Join(lines, "\n") + "\n", true
	}
	return "", false
}

func (s *SynthesisState) driverBlocker(t *driverir.Task) *SynthesisTask {
	if s == nil || t.Installed != "" || t.State != driverir.Ready || t.Evidence == "" || t.Pin != s.Digest {
		return nil
	}
	job := s.Tasks["adapters/driver/"+t.ID]
	if job != nil && job.Evidence == t.Evidence && (job.Status == "blocked" || job.Status == "rejected") {
		return job
	}
	return nil
}

// Source evidence and measured decisions can exist without a shell.
// Only the current receipt earns command comparisons and actions. A second use
// of a decision or an alias does not increase either coverage count.
type DependencyProgress struct {
	ActionCandidates  []ActionCandidate         `json:"action_candidates,omitempty"`
	DriverTasks       []DriverProgress          `json:"driver_tasks,omitempty"`
	ReadCandidates    []synthesis.ReadCandidate `json:"read_candidates,omitempty"`
	DerivedDrivers    []string                  `json:"derived_drivers,omitempty"`
	Unmeasured        []string                  `json:"unmeasured_decisions,omitempty"`
	Resolve           []string                  `json:"ready_to_resolve,omitempty"`
	Rejected          []string                  `json:"rejected_offers,omitempty"`
	DriverReviews     int                       `json:"driver_reviews,omitempty"`
	NextEvidence      string                    `json:"next_evidence,omitempty"`
	NewDecisions      int                       `json:"measured_action_projections,omitempty"`
	Classified        int                       `json:"classified_uses"`
	Unknown           int                       `json:"unresolved_uses"`
	MeasuredDecisions int                       `json:"measured_decisions"`
	Fixtures          int                       `json:"measured_fixtures"`
	Measurements      int                       `json:"command_measurements"`
	VerifiedIR        int                       `json:"verified_ir"`
	Actions           int                       `json:"accepted_actions"`
	Gaps              []synthesis.PrimitiveGap  `json:"missing_primitives,omitempty"`
}

func dependencyProgress(cat, program *synthesis.Catalog, receipt *synthesis.Receipt, proof *decisionProof, queue *SynthesisState) *DependencyProgress {
	a := cat.Analysis()
	if a == nil {
		return nil
	}
	d := &DependencyProgress{Classified: a.Classified, Unknown: a.Unknown, Gaps: a.Gaps}
	for _, task := range a.Drivers {
		row := DriverProgress{ID: task.ID, Evidence: task.Evidence, Expansion: task.Expansion, API: task.API, Protocol: task.Protocol, State: task.State, Reason: task.Reason, Next: task.Next}
		for _, consumer := range task.Consumers {
			row.Commands = append(row.Commands, consumer.Command)
		}
		if task.Installed != "" {
			row.State, row.Reason, row.Next = "installed", "", "verify all dependent bindings"
		} else if failed := queue.driverBlocker(&task); failed != nil {
			row.State, row.Reason, row.Next = failed.Status, failed.Reason, "retry on changed inputs, compatible driver or steering"
		}
		d.DriverTasks = append(d.DriverTasks, row)
	}
	for _, r := range cat.Routes {
		i := cat.Inspections[r.ID]
		if i == nil {
			continue
		}
		if x := i.Driver; x != nil && x.Endpoint != "" && !slices.Contains(d.DerivedDrivers, x.Site.Call) {
			d.DerivedDrivers = append(d.DerivedDrivers, x.Site.Call)
		}
		if i.State == "ready" {
			d.Resolve = append(d.Resolve, r.ID)
		}
		if i.State == "rejected" {
			d.Rejected = append(d.Rejected, r.ID)
		}
		if h := i.Decision; h != nil && (i.State == "ready" || i.State == "offered") && (proof == nil || proof.bindings["@"+FuncNameFor(h.Symbol)] != h.Symbol) && !slices.Contains(d.Unmeasured, h.Symbol) {
			d.Unmeasured = append(d.Unmeasured, h.Symbol)
		}
		if proof != nil && len(i.Writes) > 0 && proof.bindings["@"+FuncNameFor(i.Action.Symbol)] == i.Action.Symbol {
			d.NewDecisions++
		}
	}
	slices.Sort(d.DerivedDrivers)
	d.DriverReviews = len(d.Gaps)
	// Lead with an actual driver request. A different command's source
	// ambiguity must not obscure the method or its required safeguards.
	for _, g := range d.Gaps {
		for _, id := range g.Scope {
			i := cat.Inspections[id]
			if i == nil {
				continue
			}
			for _, issue := range i.Reasons {
				if !slices.ContainsFunc(g.Sites, func(site synthesis.CallSite) bool { return site.Location == issue.Location }) || !slices.Contains([]string{"unauthorized", "observation", "comparison"}, issue.Kind) {
					continue
				}
				d.NextEvidence = strings.TrimPrefix(id, "cli:") + " · " + issue.Detail + ". Next, " + issue.Next
				break
			}
			if d.NextEvidence != "" {
				break
			}
		}
		if d.NextEvidence != "" {
			break
		}
	}
	if d.NextEvidence == "" {
		for _, r := range cat.Routes {
			i := cat.Inspections[r.ID]
			if i == nil || len(i.Reasons) == 0 {
				continue
			}
			if d.NextEvidence == "" || len(i.Writes) > 0 {
				d.NextEvidence = r.Name + " · " + i.Next()
			}
			if len(i.Writes) > 0 {
				break
			}
		}
	}
	if proof != nil {
		d.MeasuredDecisions = len(proof.bindings)
		d.Fixtures = proof.fixtures
	}
	if receipt == nil || program == nil || receipt.Digest != cat.Digest {
		return d
	}
	decisions, accepted := map[string]bool{}, map[string]bool{}
	for _, c := range receipt.Cases {
		if c.Operation == synthesis.ApplicationID {
			continue
		}
		accepted[c.Operation] = true
		d.Measurements++
	}
	verified := map[string]bool{}
	for _, r := range program.Routes {
		if r.Group || !accepted[r.ID] || synthesisHash(r) != synthesisHash(cat.Lookup(r.ID)) {
			continue
		}
		if r.Runtime == nil || !r.Runtime.ValidationOnly {
			d.Actions++
			verified[r.ID] = true
		}
		for _, decision := range r.AllDecisions() {
			decisions[decision.Function] = true
		}
	}
	d.ActionCandidates = actionCandidates(cat, verified, a.Observations)
	for i := range d.DriverTasks {
		x := &d.DriverTasks[i]
		if x.State == "installed" && len(x.Commands) > 0 && !slices.ContainsFunc(x.Commands, func(id string) bool { return !verified[id] }) {
			x.State, x.Next = driverir.Accepted, ""
		}
	}
	for _, match := range a.ReadCandidates {
		if a.PendingDriver(cat.Digest, match.Command) != nil {
			continue
		}
		target := cat.Lookup(match.Command)
		if verified[match.Example] && !accepted[match.Command] && target != nil && !target.Group && target.Runtime == nil && target.Profile == "" {
			d.ReadCandidates = append(d.ReadCandidates, match)
		}
	}
	d.VerifiedIR = len(decisions)
	return d
}

// Group by distinct commands, not call count. These are investigation
// hints only. A shared call does not make any command executable.
func (d *DependencyProgress) SharedAfterReads() []string {
	if len(d.ReadCandidates) < 2 {
		return nil
	}
	calls := map[string]bool{}
	for i, r := range d.ReadCandidates {
		if i == 0 {
			for _, x := range r.Unresolved {
				calls[x] = true
			}
			continue
		}
		maps.DeleteFunc(calls, func(k string, _ bool) bool { return !slices.Contains(r.Unresolved, k) })
	}
	return slices.Sorted(maps.Keys(calls))
}

func (s *CapabilityProgress) Lines() []string {
	if s == nil {
		return nil
	}
	var lines []string
	if d := s.Dependencies; d != nil {
		lines = append(lines, fmt.Sprintf("Dependencies · %d classified uses · %d unresolved · %d measured decisions (%d fixtures) · %d command comparisons · %d distinct IR decisions · %d accepted actions", d.Classified, d.Unknown, d.MeasuredDecisions, d.Fixtures, d.Measurements, d.VerifiedIR, d.Actions))
		for _, p := range d.DriverRows() {
			lines = append(lines, "Driver · "+p.Summary())
		}
		if len(d.DerivedDrivers) > 0 {
			lines = append(lines, fmt.Sprintf("Derived %d SDK read adapters · %s", len(d.DerivedDrivers), strings.Join(d.DerivedDrivers, ", ")))
		}
		if rows := d.ActionCandidates; len(rows) > 0 {
			lines = append(lines, fmt.Sprintf("Blocked commands sharing calls with verified actions · %d", len(rows)))
			for _, candidate := range rows[:min(3, len(rows))] {
				site := candidate.Shared[0]
				lines = append(lines, fmt.Sprintf("Review %s · %s:%d", candidate.Summary(), site.Source, site.Line))
			}
		}
		if rows := d.ReadCandidates; len(rows) > 0 {
			var commands []string
			for _, row := range rows[:min(len(rows), 6)] {
				commands = append(commands, strings.TrimPrefix(row.Command, "cli:")+" ("+row.Site.Call+")")
			}
			lines = append(lines, fmt.Sprintf("Blocked commands using verified SDK reads · %d · %s", len(rows), strings.Join(commands, ", ")))
			if calls := d.SharedAfterReads(); len(calls) > 0 {
				lines = append(lines, "Common unresolved calls after those reads · "+strings.Join(calls[:min(len(calls), 5)], ", "))
			}
		}
		if len(d.Resolve)+len(d.Unmeasured)+len(d.Rejected)+d.DriverReviews+d.NewDecisions > 0 {
			lines = append(lines, fmt.Sprintf("Offer review · %d ready · %d rejected · %d measured action projections · driver reviews pending %d", len(d.Resolve), len(d.Rejected), d.NewDecisions, d.DriverReviews))
			if len(d.Resolve) > 0 {
				lines = append(lines, "Ready for review · "+strings.Join(d.Resolve, ", "))
			}
			if len(d.Unmeasured) > 0 {
				lines = append(lines, "Missing decision measurements · "+strings.Join(d.Unmeasured, ", "))
			}
			if d.NextEvidence != "" {
				lines = append(lines, "Evidence needed · "+d.NextEvidence)
			}
		}
		for _, g := range d.Gaps[:min(3, len(d.Gaps))] {
			lines = append(lines, fmt.Sprintf("Blocked host effect · %s · %s · needs %s %s", strings.Join(g.Scope, ", "), g.API, g.Effect, g.Signature))
		}
	}
	if s.Next != "" {
		lines = append(lines, "Next · "+s.Next)
	}
	if s.Blocker != "" {
		lines = append(lines, "Shared blocker · "+s.Blocker)
	}
	return lines
}
