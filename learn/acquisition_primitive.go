package learn

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
)

// A work item groups callers with the same implementation and replay
// requirements. Aliases of a shared wrapper count as one declaration.
type PrimitiveTask struct {
	Operation extensionir.Primitive       `json:"operation"`
	Evidence  string                      `json:"evidence_sha256"`
	Examples  []string                    `json:"verified_examples,omitempty"`
	Primary   []string                    `json:"initial_callers,omitempty"`
	Aliases   map[string]string           `json:"aliases,omitempty"`
	After     map[string][]string         `json:"requires_by_caller,omitempty"`
	Callers   []string                    `json:"callers"`
	Distinct  int                         `json:"distinct_declarations"`
	Sites     []extensionir.PrimitiveSite `json:"sites"`
	Next      map[string]string           `json:"next_by_caller"`
	Status    string                      `json:"status"`
	Rule      string                      `json:"primitive_sha256,omitempty"`
	Record    string                      `json:"measurement,omitempty"`
	replay    *DecisionReplay
	reference []extensionir.PrimitiveSample
	arguments [][]json.RawMessage
	waiting   string
}

type primitiveEvidence struct {
	Key      string                            `json:"evidence_sha256"`
	Rule     extensionir.PrimitiveRule         `json:"program"`
	Observed extensionir.PrimitiveMeasurements `json:"observations"`
	Replay   extensionir.PrimitiveMeasurements `json:"replay"`
}

// A new use can need extra probes even when the induced program is
// identical. Keep its failures and retry budget separate from callers
// which only use the previously verified form.
func primitiveKey(op extensionir.Primitive, sites []extensionir.PrimitiveSite) string {
	switch op.Kind {
	case extensionir.ConditionalDiagnostic:
		if arities := extensionir.DiagnosticArities(sites); len(arities) != 0 {
			return synthesisHash("diagnostic-fields/1", op.ID(), arities)
		}
	case extensionir.Lookup:
		if slices.ContainsFunc(sites, func(s extensionir.PrimitiveSite) bool { return s.Failure == "return-pair" }) {
			return synthesisHash("forwarded-pair/1", op.ID())
		}
	}
	return op.ID()
}

func (t *PrimitiveTask) key() string { return primitiveKey(t.Operation, t.Sites) }

func groupPrimitives(cat *synthesis.Catalog, eligible map[string]bool, pin, engine string) []*PrimitiveTask {
	byID := map[string]*PrimitiveTask{}
	reaches := map[string]map[string]string{}
	definitions := map[string]map[string]bool{}
	for _, caller := range slices.Sorted(maps.Keys(cat.Assessments)) {
		a := cat.Assessments[caller]
		if !eligible[caller] {
			continue
		}
		var parents []string
		for _, need := range a.Requested {
			op := need.Operation
			id := primitiveKey(op, need.Sites)
			if _, err := op.Expected(); err != nil || len(need.Sites) == 0 {
				continue
			}
			task := byID[id]
			if task == nil {
				key := synthesisHash("primitive/2", pin, engine, op)
				if id != op.ID() {
					key = synthesisHash(key, id)
				}
				task = &PrimitiveTask{Operation: op, Evidence: key, Next: map[string]string{}, Aliases: map[string]string{}, After: map[string][]string{}, Status: "proposed", Record: filepath.Join(".boundaries", "acquisition", "primitives", key+".json")}
				byID[id] = task
				reaches[id] = map[string]string{}
				definitions[id] = map[string]bool{}
			}
			owner := caller
			if route := cat.Lookup(caller); route != nil && route.Action != "" {
				owner = route.Action
			}
			if prev := reaches[id][owner]; prev != "" {
				task.Aliases[caller] = prev
			} else {
				reaches[id][owner] = caller
				task.Callers = append(task.Callers, caller)
				if len(parents) == 0 {
					task.Primary = append(task.Primary, caller)
				} else {
					task.After[caller] = slices.Clone(parents)
				}
				task.Next[caller] = cmp.Or(need.Next, a.Needs, "measure the decisions and check the executable path")
			}
			parents = append(parents, id)
			for _, site := range need.Sites {
				if site.Digest != "" && !slices.ContainsFunc(task.Sites, func(s extensionir.PrimitiveSite) bool { return s.Digest == site.Digest }) {
					task.Sites = append(task.Sites, site)
					definitions[id][site.File+"#"+site.Via] = true
				}
			}
			task.Distinct = len(definitions[id])
		}
	}
	tasks := slices.Collect(maps.Values(byID))
	slices.SortFunc(tasks, func(a, b *PrimitiveTask) int {
		return cmp.Or(cmp.Compare(len(b.Primary), len(a.Primary)), cmp.Compare(len(b.Callers), len(a.Callers)), cmp.Compare(b.Distinct, a.Distinct), strings.Compare(a.Operation.API, b.Operation.API), strings.Compare(a.Evidence, b.Evidence))
	})
	return tasks
}

func (e *primitiveEvidence) check(t *PrimitiveTask) error {
	op := t.Operation
	if t.Evidence != e.Key || e.Rule.Operation != op || len(e.Replay.Samples) != e.Replay.Compared || e.Replay.Compared == 0 {
		return errors.New("unverified primitive or stale evidence")
	}
	if e.Observed.Compared != 0 || e.Observed.Challenges != 0 || len(e.Observed.Bindings) > 0 {
		return errors.New("invalid primitive discovery record")
	}
	for _, site := range t.Sites {
		if site.Digest == "" || !slices.Contains(e.Replay.Bindings, site.Digest) {
			return errors.New("primitive has not been compared at this call site")
		}
	}
	for _, m := range []extensionir.PrimitiveMeasurements{e.Observed, e.Replay} {
		r, err := op.Induce(m)
		if err != nil {
			return err
		}
		if r.ID() != e.Rule.ID() {
			return errors.New("measured decision changed on replay")
		}
	}
	if op.Kind == extensionir.Binary64 {
		if e.Replay.Challenges != extensionir.NumericChallenges || !slices.Equal(e.Observed.Samples, e.Replay.Samples) {
			return errors.New("numeric results changed or exponent coverage is incomplete")
		}
	} else if op.Kind == extensionir.ConditionalDiagnostic {
		if e.Replay.Challenges != extensionir.DiagnosticChallenges(t.Sites) {
			return errors.New("missing formatted diagnostic challenges")
		}
	} else if e.Replay.Challenges != 0 {
		return errors.New("unexpected numeric challenges")
	}
	if op.Kind == extensionir.ResultValue && (!slices.Equal(t.reference, e.Observed.Samples) || !slices.Equal(t.reference, e.Replay.Samples)) {
		return errors.New("adapted value or error disagrees with oracle replay")
	}
	// Only a closed and reconstructed program can reach the IR parser,
	// so a forged proposal cannot import a local file or invoke a host.
	if _, diags, err := ir.LoadSource("primitive.bir", []byte(e.Rule.Decision), ir.CheckOptions{}); err != nil {
		return fmt.Errorf("primitive IR: %w %v", err, diags)
	}
	return nil
}

func (q *synthesisQueue) measurePrimitive(ctx context.Context, t *PrimitiveTask) error {
	if err := q.beforePublish(); err != nil {
		return err
	}
	if err := checkOraclePin(q.m, q.pin); err != nil {
		return err
	}
	op := t.Operation
	grants, err := actionGrants(q.m)
	if err != nil {
		return err
	}
	if op.Grant != "" && (!grants[op.Grant] || op.Grant != op.API) {
		return fmt.Errorf("missing grant %s before measurement", op.Grant)
	}
	q.opts.report("primitive", "Measuring %s · %d calling declarations · next gap for %d of %d distinct callers · %s", op.API, t.Distinct, t.reachable(q.primitives), len(t.Callers), op.Declaration)
	e := primitiveEvidence{Key: t.Evidence}
	req := extensionir.PrimitiveRequest{Operation: op, Sites: t.Sites}
	if op.Kind == extensionir.ResultValue {
		if err := q.checkResultInputs(t); err != nil {
			return err
		}
		e.Observed = extensionir.PrimitiveMeasurements{Source: op.ID(), Samples: t.reference}
		req.Arguments = t.arguments
	} else if err := synthesis.Driver(ctx, q.m, "primitive", req, &e.Observed); err != nil {
		return err
	}
	e.Rule, err = op.Induce(e.Observed)
	if err != nil {
		return err
	}
	req.Verify = &e.Rule
	if err := synthesis.Driver(ctx, q.m, "primitive", req, &e.Replay); err != nil {
		return err
	}
	if err := e.check(t); err != nil {
		return err
	}
	if err := q.beforePublish(); err != nil {
		return err
	}
	if err := checkOraclePin(q.m, q.pin); err != nil {
		return err
	}
	if op.Kind == extensionir.ResultValue {
		if err := q.checkResultInputs(t); err != nil {
			return err
		}
	}
	if err := synthesisJSON(q.m, t.Record, &e); err != nil {
		return err
	}
	step := t.step()
	step.Rule = e.Rule.ID()
	q.opts.reportStage(WorkEvent{Phase: "primitive", Measurement: &step}, "Learned %.12s for %s from %d measurements · %d independent checks · rescanning callers", e.Rule.ID(), op.API, len(e.Observed.Samples), e.Replay.Compared+e.Replay.Challenges)
	for _, id := range t.Callers {
		q.opts.report("prerequisite", "%s · %s", id, t.Next[id])
	}
	return nil
}

// Reuse needs an exact verified action at every requested site, even
// when the same method occurs in several helper declarations. The
// examples came from the current receipt and typed call graph. They
// never authorize a different operation, argument or grant.
func (t *PrimitiveTask) verifiedExamples(callers map[string]AcquisitionCaller) []string {
	var examples []string
	for _, site := range t.Sites {
		found := false
		for _, id := range t.Callers {
			for _, u := range callers[id].Reuse {
				if u.API != t.Operation.API || u.Via != site.Via || u.Source != site.File || u.Line != site.Line || u.Example == "" || u.Example == id {
					continue
				}
				examples = append(examples, u.Example)
				found = true
			}
		}
		if !found {
			return nil
		}
	}
	slices.Sort(examples)
	return slices.Compact(examples)
}

func (q *synthesisQueue) queuePrimitives(p *AcquisitionPlan, grants map[string]bool) error {
	q.primitives = map[string]*primitiveEvidence{}
	eligible := map[string]bool{}
	callers := map[string]AcquisitionCaller{}
	for _, g := range p.Gaps {
		inspect := investigable(g, grants)
		for _, c := range g.Callers {
			needs := q.catalog.Assessments[c.ID].Requested
			// A caller without an SDK binding may still have a complete
			// prefix of pure decisions or arithmetic. Never let this path
			// schedule an effect or a caller blocked on permission.
			if !inspect && (g.Missing != needPrimitive || slices.ContainsFunc(needs, func(n extensionir.PrimitiveNeed) bool {
				return n.Operation.Kind != extensionir.Binary64 && n.Operation.Kind != extensionir.ResultValue || n.Operation.Grant != "" || n.Operation.Effect != ""
			})) {
				continue
			}
			if !q.deferredOperation(c.ID) && len(needs) > 0 {
				eligible[c.ID] = true
				callers[c.ID] = c
			}
		}
	}
	if len(eligible) == 0 {
		return nil
	}
	engine, err := synthesis.CompilerFingerprint(q.m)
	if err != nil {
		return err
	}
	p.Primitives = groupPrimitives(q.catalog, eligible, q.pin.Digest, engine)
	for _, t := range p.Primitives {
		t.Examples = t.verifiedExamples(callers)
		if t.Operation.Kind == extensionir.ResultValue {
			if err := q.resultInputs(t, p); err != nil {
				t.waiting = err.Error()
				continue
			}
		}
		if t.Operation.Kind == extensionir.Enumeration && len(t.Examples) == 0 {
			continue
		}
		var saved primitiveEvidence
		if op := t.Operation; op.Grant != "" && (!grants[op.Grant] || op.Grant != op.API) {
			continue
		}
		if readAcquisition(q.m, t.Record, &saved) && saved.check(t) == nil {
			q.primitives[t.key()] = &saved
		}
	}
	for _, t := range q.primitiveOrder(p.Primitives) {
		op := t.Operation
		job := SynthesisTask{Stage: "discovery", Name: "acquire/primitive/" + t.key()[:24], Acquisition: true, Shared: true, Operations: t.Callers, Needs: []string{op.API}, Evidence: t.Evidence, Inputs: synthesisHash(t.Evidence, t.Sites, t.Examples), Budget: 1}
		if t.waiting != "" {
			job.Reason, t.Status = t.waiting, t.waiting
			q.add(job, false, nil)
			continue
		}
		if op.Kind == extensionir.Enumeration && len(t.Examples) == 0 {
			job.Reason = "need a verified example for each list call site"
			t.Status = job.Reason
			q.add(job, false, nil)
			continue
		}
		if op.Grant != "" && (!grants[op.Grant] || op.Grant != op.API) {
			job.Reason = "missing grant " + op.Grant
			t.Status = job.Reason
			q.add(job, false, nil)
			continue
		}
		saved, ok := q.primitives[t.key()]
		if ok {
			t.Status, t.Rule = "measured", saved.Rule.ID()
			if t.replay != nil {
				t.replay.Next = fmt.Sprintf("verified value and error conversion at %d sites in %d declarations", len(t.Sites), t.Distinct)
			}
		} else if !t.ready(q.primitives) {
			job.Reason = "waiting for the preceding primitive binding"
			t.Status = job.Reason
			q.add(job, false, nil)
			continue
		}
		if prev := q.st.Tasks[job.id()]; !ok && prev != nil && prev.Status == "proposed" {
			delete(q.st.Tasks, job.id())
		}
		id := q.add(job, ok, func(ctx context.Context) error { return q.measurePrimitive(ctx, t) })
		if !ok && q.st.Tasks[id].Status == "rejected" {
			t.Status = q.st.Tasks[id].Reason
		}
	}
	return nil
}

// Prefer the last measurement on an otherwise projectable path over
// starting another partial chain. The settled inputs, not a predicted
// sibling or the number of aliases, determine whether this could finish
// a caller. Keep the ordinary shared-task order for ties.
func (q *synthesisQueue) primitiveOrder(tasks []*PrimitiveTask) []*PrimitiveTask {
	counts := make(map[*PrimitiveTask]int)
	for _, t := range tasks {
		if _, measured := q.primitives[t.key()]; measured {
			continue
		}
		for _, id := range t.Callers {
			a, _, ok := q.projectableAssessment(id)
			if !ok || len(a.Requested) == 0 || a.Requested[len(a.Requested)-1].Operation != t.Operation {
				continue
			}
			if !slices.ContainsFunc(a.Requested[:len(a.Requested)-1], func(n extensionir.PrimitiveNeed) bool {
				_, measured := q.primitives[primitiveKey(n.Operation, n.Sites)]
				return !measured
			}) {
				counts[t]++
			}
		}
	}
	if len(counts) == 0 {
		return tasks
	}
	order := slices.Clone(tasks)
	slices.SortStableFunc(order, func(a, b *PrimitiveTask) int {
		return cmp.Compare(counts[b], counts[a])
	})
	return order
}

func (q *synthesisQueue) bindPrimitives(plan *extensionir.Assessment) error {
	if len(plan.Requested) == 0 {
		return nil
	}
	if plan.Proof == nil {
		return errors.New("unprojected program")
	}
	var learned []extensionir.PrimitiveRule
	for _, need := range plan.Requested {
		saved, ok := q.primitives[primitiveKey(need.Operation, need.Sites)]
		if !ok || saved.Rule.Operation != need.Operation {
			return fmt.Errorf("measure the typed primitive for %s", need.Operation.API)
		}
		rule := saved.Rule
		for _, site := range need.Sites {
			if site.Digest == "" || !slices.Contains(saved.Replay.Bindings, site.Digest) {
				return fmt.Errorf("unmeasured call site for %s", rule.Operation.API)
			}
		}
		switch rule.Operation.Kind {
		case extensionir.Lookup, extensionir.ResultValue, extensionir.SessionPrefix, extensionir.RegisteredCallback, extensionir.TerminalGuard, extensionir.ConditionalDiagnostic:
			for _, u := range plan.Proof.Uses {
				if u.Primitive != rule.ID() || rule.Operation.Kind == extensionir.ConditionalDiagnostic && u.Site == "" && u.Arity == 2 {
					continue
				}
				if u.Site == "" || !slices.ContainsFunc(need.Sites, func(s extensionir.PrimitiveSite) bool {
					return u.Site == s.Digest && u.File == s.File && u.Line == s.Line && u.Via == s.Via
				}) {
					return fmt.Errorf("unmeasured call site for %s", rule.Operation.API)
				}
			}
		}
		if slices.ContainsFunc(plan.Proof.Uses, func(u extensionir.Use) bool { return u.Primitive == rule.ID() }) {
			learned = append(learned, rule)
		}
	}
	plan.Learned = learned
	return plan.CheckPrimitives()
}

func (t *PrimitiveTask) ready(resolved map[string]*primitiveEvidence) bool {
	return t.reachable(resolved) > 0
}

// Primary is the initial priority, while reachable counts the callers
// whose earlier dependencies have now been measured.
func (t *PrimitiveTask) reachable(resolved map[string]*primitiveEvidence) int {
	n := 0
	for _, caller := range t.Callers {
		if !slices.ContainsFunc(t.After[caller], func(id string) bool { _, ok := resolved[id]; return !ok }) {
			n++
		}
	}
	return n
}
