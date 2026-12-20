package learn

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// An acquisition task is a request to investigate a gap. It is not a
// permission, a candidate binding, or evidence that a command is safe.
const AcquisitionPlanPath = "docs/ACQUISITION-PLAN.json"
const (
	needRule        = "rule"
	needMeasurement = "probe"
	needObserver    = "observation"
	deniedEffect    = "permission"
	needPrimitive   = "primitive"
)

type AcquisitionCaller struct {
	Refused     []synthesis.HostUse `json:"excluded_prompts,omitempty"`
	Delegation  *extensionir.Site   `json:"delegation,omitempty"`
	Display     []extensionir.Site  `json:"output_sites,omitempty"`
	ID          string              `json:"operation"`
	Action      string              `json:"action"`
	At          synthesis.Location  `json:"declaration"`
	Calls       []synthesis.HostUse `json:"direct_calls,omitempty"`
	Reuse       []SharedActionCall  `json:"verified_examples,omitempty"`
	Review      string              `json:"observation,omitempty"`
	ReviewAt    int                 `json:"observation_line,omitempty"`
	Constraints int                 `json:"conditions"`
}

func (c AcquisitionCaller) projected() []extensionir.Site {
	if c.Delegation == nil {
		return c.Display
	}
	return []extensionir.Site{*c.Delegation}
}

type AcquisitionGap struct {
	ID        string              `json:"id"`
	Evidence  string              `json:"evidence_sha256"`
	Missing   string              `json:"missing"`
	Operation string              `json:"operation"`
	Signature string              `json:"signature,omitempty"`
	Next      string              `json:"prerequisite"`
	Callers   []AcquisitionCaller `json:"callers"`
}

type AcquisitionPlan struct {
	Chains       []DependencyChain   `json:"dependency_chains,omitempty"`
	Replays      []*DecisionReplay   `json:"decision_replays,omitempty"`
	Blockers     []ProjectionBlocker `json:"projection_blockers,omitempty"`
	Primitives   []*PrimitiveTask    `json:"primitives,omitempty"`
	Version      int                 `json:"version"`
	Pin          string              `json:"oracle_digest"`
	Blocked      int                 `json:"blocked"`
	Counts       map[string]int      `json:"callers_by_prerequisite"`
	Gaps         []AcquisitionGap    `json:"tasks"`
	Investigated int                 `json:"investigations,omitempty"`
	Proposals    []ExtensionProgress `json:"proposals,omitempty"`
	Next         string              `json:"next,omitempty"`
}

func (p *AcquisitionPlan) Summary() string {
	if p == nil || len(p.Gaps) == 0 {
		return ""
	}
	g := p.Gaps[0]
	if len(p.Proposals) > 0 {
		reuse, callers := 0, 0
		for _, e := range p.Proposals {
			callers += len(e.Callers)
			if e.Distinct > 1 {
				reuse++
			}
		}
		return fmt.Sprintf("%d blocked callers · %d investigations · %d candidate rules (%d matching multiple declarations) · %d matched callers · next %s", p.Blocked, p.Investigated, len(p.Proposals), reuse, callers, p.Next)
	}
	next := p.Next
	if next == "" || next == g.Next {
		next = fmt.Sprintf("%s (%d callers)", g.Next, len(g.Callers))
	}
	return fmt.Sprintf("%d blocked callers · %d tasks · rules %d · probes %d · observations %d · grants %d · primitives %d · next %s", p.Blocked, len(p.Gaps), p.Counts[needRule], p.Counts[needMeasurement], p.Counts[needObserver], p.Counts[deniedEffect], p.Counts[needPrimitive], next)
}

// The existing project permission list is a planning input. At execution
// the checker independently resolves every selected operation and type.
func actionGrants(m *manifest.Manifest) (map[string]bool, error) {
	path := m.Path("compiler/commandir/action-access.json")
	grants := map[string]bool{}
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil, fmt.Errorf("unreadable action permission list")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var names []string
	if err := synthesis.StrictJSON(raw, &names); err != nil {
		return nil, err
	}
	for _, name := range names {
		if name == "" || strings.TrimSpace(name) != name || grants[name] {
			return nil, fmt.Errorf("invalid or duplicate action permission %q", name)
		}
		grants[name] = true
	}
	return grants, nil
}

// Unfiltered work considers every blocked caller, including those without
// a runtime profile. A focus restricts new work to the leaves resolved by
// selectOperations. Keep the full catalog as evidence of verified uses.
func (s *SynthesisState) acquisitionTargets() []string {
	if s.Focus == "" {
		return nil
	}
	if s.Scope == nil {
		return []string{}
	}
	return s.Scope
}

func buildAcquisitionPlan(cat *synthesis.Catalog, verified, grants map[string]bool, scope []string) *AcquisitionPlan {
	p := &AcquisitionPlan{Version: 1, Pin: cat.Digest, Counts: map[string]int{}}
	observations := map[string]synthesis.ActionObservation{}
	explicit := map[string]string{}
	if d := cat.Analysis(); d != nil {
		observations = d.Observations
		for _, g := range d.Gaps {
			if g.API != "" && g.Effect == "driver.review" {
				for _, id := range g.Scope {
					explicit[id] = g.API
				}
			}
		}
	}
	hints := map[string]ActionCandidate{}
	for _, a := range actionCandidates(cat, verified, observations) {
		hints[a.Command] = a
	}
	index := map[string]int{}
	for _, r := range cat.Routes {
		if scope != nil && !slices.Contains(scope, r.ID) {
			continue
		}
		if r.Group || !strings.HasPrefix(r.ID, "cli:") || verified[r.ID] || r.Profile != "" && !(r.Runtime != nil && r.Runtime.ValidationOnly) && len(r.Missing) == 0 {
			continue
		}
		h := hints[r.ID]
		if o, ok := observations[r.ID]; ok {
			h.Observation = &o
		}
		caller := AcquisitionCaller{ID: r.ID, Action: r.Action, Reuse: h.Shared, Constraints: h.complexity()}
		if r.Declaration != nil {
			caller.At = *r.Declaration
		}
		caller.Review, caller.ReviewAt = h.review()
		for _, u := range cat.HostUses[r.ID] {
			if u.Via == r.Action && !u.Supporting && !u.Cleanup() && u.API != "" {
				s := extensionir.Site{Line: u.Line, Name: u.Call, API: u.API, Type: u.Signature}
				if !grants[u.API] && u.Callback == "" && cat.Assessments[r.ID].RefusesPrompt(r.Action, u.Source, s) {
					caller.Refused = append(caller.Refused, u)
					continue
				}
				caller.Calls = append(caller.Calls, u)
			}
		}
		slices.SortStableFunc(caller.Calls, func(a, b synthesis.HostUse) int {
			return cmp.Or(cmp.Compare(a.Source, b.Source), cmp.Compare(a.Line, b.Line))
		})
		if len(caller.Calls) == 0 {
			a := cat.Assessments[r.ID]
			if site, ok := a.DelegatedSite(r.Action); ok {
				caller.Delegation = &site
			} else if a.Proof != nil && len(a.Proof.Procedures) > 0 && a.Proof.Procedures[0] == r.Action && a.Proof.LocalOutput() {
				for _, site := range a.Outputs {
					if a.OutputSite(site) {
						caller.Display = append(caller.Display, site)
					}
				}
			}
		}
		g := firstPrerequisite(r, caller, grants, explicit[r.ID])
		// The same prerequisite keeps the same ID as additional callers
		// appear. A permission review and a rule are separate tasks.
		g.ID = "acquire/" + g.Missing + "/" + synthesisHash(g.Operation, g.Signature)[:24]
		key := g.ID
		if _, ok := index[key]; !ok {
			index[key] = len(p.Gaps)
			p.Gaps = append(p.Gaps, g)
		}
		row := &p.Gaps[index[key]]
		row.Callers = append(row.Callers, caller)
		p.Blocked++
		p.Counts[g.Missing]++
	}
	for i := range p.Gaps {
		g := &p.Gaps[i]
		slices.SortFunc(g.Callers, func(a, b AcquisitionCaller) int {
			return cmp.Or(cmp.Compare(a.Constraints, b.Constraints), strings.Compare(a.ID, b.ID))
		})
		g.Evidence = synthesisHash("acquisition-v1", cat.Digest, g.Missing, g.Operation, g.Signature, g.Callers, grants[g.Operation])
	}
	rank := map[string]int{needRule: 0, needMeasurement: 1, needObserver: 2, deniedEffect: 3, needPrimitive: 4}
	slices.SortFunc(p.Gaps, func(a, b AcquisitionGap) int {
		return cmp.Or(cmp.Compare(rank[a.Missing], rank[b.Missing]), cmp.Compare(len(b.Callers), len(a.Callers)), cmp.Compare(a.Callers[0].Constraints, b.Callers[0].Constraints), strings.Compare(a.ID, b.ID))
	})
	return p
}

func firstPrerequisite(r synthesis.Route, c AcquisitionCaller, grants map[string]bool, permission string) AcquisitionGap {
	for _, reason := range r.Missing {
		if api, ok := strings.CutPrefix(reason, "Missing action permission for "); ok {
			permission = api
			break
		}
	}
	gap := func(kind, op, sig, request string) AcquisitionGap {
		return AcquisitionGap{Missing: kind, Operation: op, Signature: sig, Next: request}
	}
	if permission != "" {
		return gap(deniedEffect, permission, "", "review grant for "+permission)
	}
	if r.Declaration == nil || r.Action == "" {
		return gap(needMeasurement, r.ID, "", "resolve the pinned declaration for "+r.ID)
	}
	if len(r.Missing) > 0 {
		for _, reason := range r.Missing {
			if strings.Contains(strings.ToLower(reason), "probe") {
				return gap(needMeasurement, r.Action, "", reason)
			}
		}
	}
	var first *synthesis.HostUse
	for _, u := range c.Calls {
		if first == nil {
			first = &u
		}
		if !grants[u.API] {
			if u.Capability != "" || slices.ContainsFunc(c.Reuse, func(s SharedActionCall) bool { return s.API == u.API }) {
				return gap(deniedEffect, u.API, u.Signature, "review grant for "+u.API)
			}
			return gap(needPrimitive, u.API, u.Signature, "supply a typed primitive for "+u.API)
		}
		if u.Signature == "" {
			return gap(needMeasurement, u.API, "", "measure the typed call to "+u.API)
		}
	}
	if s := c.Delegation; first == nil && s != nil {
		return gap(needRule, s.API, s.Type, "derive a source rule for the delegated read via "+s.API)
	}
	if first == nil && len(c.Display) > 0 {
		s := c.Display[0]
		return gap(needRule, s.API, s.Type, "derive a terminal-only source rule for "+s.API)
	}
	if first == nil {
		for _, shared := range c.Reuse {
			if grants[shared.API] {
				first = &synthesis.HostUse{API: shared.API, CallSite: shared.CallSite, Via: shared.Via, Signature: shared.Signature}
				break
			}
		}
	}
	if first == nil {
		return gap(needPrimitive, r.Action, "", "identify the first typed operation in "+r.Action)
	}
	if c.Review != "" {
		return gap(needObserver, first.API, first.Signature, c.Review+" for "+first.API)
	}
	for _, u := range c.Calls {
		if !slices.ContainsFunc(c.Reuse, func(s SharedActionCall) bool { return s.Via == r.Action && s.API == u.API }) {
			return gap(needObserver, u.API, u.Signature, "verify a request and cleanup observer for "+u.API)
		}
	}
	return gap(needRule, first.API, first.Signature, "derive a source rule for "+first.API)
}

// Queue one task per missing dependency. Keep advisory gaps outside
// acceptance totals, and do not rewrite the plan on unchanged polls.
func (q *synthesisQueue) queueAcquisition(ctx context.Context, program *synthesis.Catalog, current bool) error {
	if q.st.Phase != "all" || q.catalog.Surface != "cli" || q.m.GoShell() == nil || !current || q.parent != nil || q.opts.DisableAcquisition {
		q.st.Acquisition = nil
		return nil
	}
	grants, err := actionGrants(q.m)
	if err != nil {
		return err
	}
	if grants == nil {
		return nil
	}
	verified := map[string]bool{}
	for _, id := range actionIDs(program) {
		verified[id] = true
	}
	plan := buildAcquisitionPlan(q.catalog, verified, grants, q.st.acquisitionTargets())
	plan.Blockers = q.projectionBlockers(plan)
	q.extensions = nil
	prior := q.st.Acquisition
	q.st.Acquisition = plan
	defer func() {
		for id, old := range q.st.Tasks {
			if old.Acquisition && !q.seen[id] {
				delete(q.st.Tasks, id)
			}
		}
	}()
	if err := q.queueDecisionReplays(plan); err != nil {
		return err
	}
	if err := q.queuePrimitives(plan, grants); err != nil {
		return err
	}
	plan.Chains = plan.chains(q.catalog)
	ordered, err := q.acquisitionOrder(plan, grants)
	if err != nil {
		return err
	}
	for _, g := range ordered {
		if err := ctx.Err(); err != nil {
			return err
		}
		t := SynthesisTask{Stage: "discovery", Name: g.ID, Acquisition: true, Needs: []string{g.Operation}, Evidence: g.Evidence, Inputs: g.Evidence, Budget: 2, Reason: g.Next}
		for _, caller := range g.Callers {
			t.Operations = append(t.Operations, caller.ID)
		}
		if !investigable(g, grants) {
			q.add(t, false, nil)
			continue
		}
		rec, err := q.sourceFacts(g, program, grants)
		if err != nil {
			return err
		}
		if rec.Choice.Caller == "" {
			if len(rec.Missing) > 0 {
				t.Reason = rec.Missing[0]
			} else {
				t.Reason = "resolve the transitive call to " + g.Operation
			}
			q.add(t, false, nil)
			continue
		}
		t.Shared, t.Reason = true, ""
		t.Inputs = synthesisHash(rec.Version, rec.Evidence, rec.Candidates, rec.Planner, rec.Review)
		done := rec.replay(q.m, g.Operation)
		q.add(t, done, func(ctx context.Context) error { return q.investigate(ctx, g, rec) })
		if done {
			plan.Investigated++
			if err := q.queueInduction(g, rec); err != nil {
				return err
			}
		}
	}
	if err := q.queueExtensions(); err != nil {
		return err
	}
	for _, id := range q.st.Order {
		if t := q.st.Tasks[id]; t != nil && t.Acquisition && (t.Status == "ready" || t.Status == "retry") {
			plan.Next = t.Name
			if len(t.Operations) > 0 {
				plan.Next += " for " + strings.Join(t.Operations, ", ")
			}
			break
		}
	}
	if plan.Next == "" && len(plan.Blockers) > 0 && plan.Blockers[0].Distinct > 1 {
		b := plan.Blockers[0]
		plan.Next = b.summary()
		for _, replay := range plan.Replays {
			if replay.Status == "matched" && slices.Contains(replay.Operations, b.API) {
				plan.Next += fmt.Sprintf(" · %s matched %d fixtures · %s", replay.Binding, replay.Fixtures, replay.Next)
				break
			}
		}
	}
	if plan.Next == "" {
		for _, row := range plan.Proposals {
			if row.Needs != "" {
				plan.Next = row.Needs
				break
			}
		}
	}
	if plan.Next == "" && len(plan.Gaps) > 0 {
		plan.Next = plan.Gaps[0].Next
	}
	// The state records the focused queue. Preserve the project-wide
	// backlog on disk for the next unfiltered run.
	if q.st.Focus == "" {
		path := q.m.Path(AcquisitionPlanPath)
		if data, err := os.ReadFile(path); err != nil || !sameAcquisition(data, plan) {
			if err := synthesisJSON(q.m, AcquisitionPlanPath, plan); err != nil {
				return err
			}
		}
	}
	if prior == nil || synthesisHash(prior) != synthesisHash(plan) {
		q.reportChains(prior, plan)
		if msg := plan.Summary(); msg != "" {
			q.opts.report("acquisition", "%s", msg)
		}
	}
	return nil
}

func sameAcquisition(raw []byte, p *AcquisitionPlan) bool {
	var old AcquisitionPlan
	return json.Unmarshal(raw, &old) == nil && synthesisHash(old) == synthesisHash(p)
}

func investigable(g AcquisitionGap, grants map[string]bool) bool {
	if (g.Missing != needRule && g.Missing != needObserver) || g.Signature == "" || len(g.Callers) == 0 {
		return false
	}
	if grants[g.Operation] {
		return true
	}
	for _, c := range g.Callers {
		if len(c.Calls) > 0 || !slices.ContainsFunc(c.projected(), func(s extensionir.Site) bool { return s.API == g.Operation && s.Type == g.Signature }) {
			return false
		}
	}
	return true
}

func (q *synthesisQueue) acquisitionOrder(plan *AcquisitionPlan, grants map[string]bool) ([]AcquisitionGap, error) {
	if !synthesisModel(q.opts.forAcquisition()) {
		return plan.Gaps, nil
	}
	var idx []plannerEntry
	var evidence []string
	for _, g := range plan.Gaps {
		if !investigable(g, grants) {
			continue
		}
		row := plannerEntry{ID: g.ID, Missing: g.Missing, API: g.Operation, Signature: g.Signature}
		for _, c := range g.Callers {
			if len(row.Callers) == 8 {
				break
			}
			if !q.reviewable(c.ID) {
				continue
			}
			row.Callers = append(row.Callers, c.ID)
			row.Conditions = append(row.Conditions, c.Constraints)
		}
		if len(row.Callers) == 0 {
			continue
		}
		idx = append(idx, row)
		evidence = append(evidence, g.Evidence)
		if len(idx) == 24 {
			break
		}
	}
	if len(idx) < 2 {
		return plan.Gaps, nil
	}
	p := acquisitionPriority{Version: 1, Evidence: synthesisHash("capability-planner/1", idx, evidence)}
	var prior acquisitionPriority
	ok := readAcquisition(q.m, p.path(), &prior) && prior.Version == p.Version && prior.Evidence == p.Evidence && p.choose(prior.First, idx) == nil
	t := SynthesisTask{Stage: "discovery", Name: "acquire/priority", Acquisition: true, Shared: true, Evidence: p.Evidence, Inputs: p.Evidence, Budget: 2}
	q.add(t, ok, func(ctx context.Context) error { return q.rankAcquisition(ctx, p, idx) })
	if !ok {
		return plan.Gaps, nil
	}
	order := slices.Clone(plan.Gaps)
	slices.SortStableFunc(order, func(a, b AcquisitionGap) int {
		if a.ID == b.ID {
			return 0
		}
		if a.ID == p.First {
			return -1
		}
		if b.ID == p.First {
			return 1
		}
		return 0
	})
	return order, nil
}
