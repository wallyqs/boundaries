package learn

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// Combining work never grants a permission. Only independently checked,
// currently reachable offers in the selected graph are eligible.
const maxCompilerBatch = 3

func familyKey(o synthesis.Offer) string {
	if o.Helper.Symbol == "" || len(o.Primitives) == 0 {
		return ""
	}
	var method, protocol, follow string
	var observers []string
	if o.Live != nil {
		method = o.Live.Method
	}
	if o.Rows != nil {
		if f := o.Rows.Flow; f != nil && f.Valid() {
			return synthesisHash(f, o.Helper, o.Rows.Wrapper, o.Rows.Setup, o.Rows.Projection)
		}
		method = o.Rows.Method
	}
	if s := o.Selection; s != nil {
		protocol = s.Protocol
		if s.Follow != nil {
			follow = s.Follow.Protocol
		}
	}
	if o.Context != nil {
		for _, e := range o.Context.Effects {
			observers = append(observers, e.API, e.Signature, e.Observer)
		}
	}
	// A shared page controller can be called with a different subset of
	// optional filters. Ignore just the query ports supplied by registered
	// CLI arguments when choosing a build batch. Keep the transport, setup,
	// response shape and measured program identical. Never change the
	// offers used for permission checks, wiring or independent comparison.
	if p := o.Rows; p != nil && p.Pages != nil {
		primitives := maps.Clone(o.Primitives)
		if query, ok := primitives["query"]; ok {
			query.In = maps.Clone(query.In)
			maps.DeleteFunc(query.In, func(key, typ string) bool {
				return o.Inputs[key] != "" && typ == "argument<"+key+">"
			})
			primitives["query"] = query
		}
		return synthesisHash(o.Helper, primitives, method, p.Wrapper, p.Setup,
			p.Pages.Size, p.Pages.Stride, p.Projection, observers)
	}
	// Per-caller guards, literal arguments, call sites and cases are deliberately
	// absent. They still have to pass the individual checks and comparisons.
	return synthesisHash(o.Helper, o.Primitives, method, protocol, follow, observers)
}

func (t *SynthesisTask) eligible(now time.Time) bool {
	return t != nil && (t.Status == "ready" || t.Status == "retry") && !t.NextRetry.After(now) && (t.Budget == 0 || t.Remaining > 0)
}

func (q *synthesisQueue) preferred(id string) bool {
	if slices.Contains(q.steer.Prefer, id) {
		return true
	}
	if q.inv != nil {
		if op := q.inv.Lookup(id); op != nil {
			return slices.Contains(q.steer.Prefer, op.Action)
		}
	}
	return false
}

// Collect only paths whose outstanding prerequisites can all run. A
// pending node with a missing, deferred or cooling-down ancestor does
// not count, even if another consumer of the same helper is ready.
func (q *synthesisQueue) pendingPath(id string, now time.Time, path map[string]bool) bool {
	t := q.st.Tasks[id]
	if t == nil || !q.seen[id] {
		return false
	}
	if t.Status == "verified" {
		return true
	}
	if done, seen := path[id]; seen {
		return done
	}
	if !t.eligible(now) && t.Status != "pending" {
		return false
	}
	path[id] = false
	for _, dep := range t.Depends {
		if !q.pendingPath(dep, now, path) {
			return false
		}
	}
	path[id] = true
	return true
}

func (q *synthesisQueue) batchLimit() int {
	if q.remaining > 0 {
		return min(q.remaining, maxCompilerBatch)
	}
	return maxCompilerBatch
}

// Prefer explicit steering, then the work that makes the most commands
// testable within the current task budget. Ties favor shorter paths.
func (q *synthesisQueue) nextExecutable(now time.Time) string {
	if q.catalog == nil || q.catalog.Surface != "cli" || q.st.Phase != "all" {
		return ""
	}
	type estimate struct{ count, cost int }
	scores := map[string]estimate{}
	families := map[string][]string{}
	var readyPaths []string
	prepare := map[string]bool{}
	for _, id := range q.st.Order {
		t := q.st.Tasks[id]
		if t == nil || t.Stage != "shell" || t.Shared || t.Name == synthesis.ApplicationID || t.Status == "verified" {
			continue
		}
		path := map[string]bool{}
		if !q.pendingPath(id, now, path) || (q.remaining > 0 && len(path) > q.remaining) {
			continue
		}
		if r := q.catalog.Lookup(t.Name); r != nil && r.Projected() && r.Profile != "" && len(r.Missing) == 0 && t.pathAttempts() == 0 && slices.Contains(q.st.Scope, t.Name) && !q.deferredOperation(t.Name) {
			if len(path) == 1 && t.eligible(now) {
				readyPaths = append(readyPaths, id)
			} else if !q.steer.PauseBeforeRepair && q.deterministicPath(id, path) {
				for step := range path {
					if step != id && q.st.Tasks[step].eligible(now) {
						prepare[step] = true
					}
				}
			}
		}
		if len(path) == 1 && t.Attempts == 0 {
			if k := familyKey(q.catalog.Offers[t.Name]); k != "" {
				families[k] = append(families[k], id)
			}
		}
		for step := range path {
			if !q.st.Tasks[step].eligible(now) {
				continue
			}
			old := scores[step]
			// This path includes one per-command shell task. Count shared
			// prerequisites once and cap the estimate at this pass's limit.
			if q.remaining > 0 && len(path)+old.count > q.remaining {
				continue
			}
			scores[step] = estimate{old.count + 1, max(old.cost, len(path))}
		}
	}
	// One full application replay can cover both ready actions and
	// freshly measured siblings. Prefer filling unused slots when the
	// remaining prerequisites are deterministic first attempts. A full
	// group, explicit steering, cooling work or a finite budget must not
	// be delayed on the expectation that something else might become ready.
	limit := q.pathLimit("shell")
	ready := min(len(readyPaths), limit)
	for _, step := range readyPaths {
		scores[step] = estimate{ready, ready}
	}
	if ready > 0 && ready < limit {
		for step := range prepare {
			e := scores[step]
			extra := min(ready, limit-e.count)
			if q.remaining > 0 {
				extra = min(extra, q.remaining-e.cost-e.count+1)
			}
			if e.count > 0 && extra > 0 {
				scores[step] = estimate{e.count + extra, e.cost + extra}
			}
		}
	}
	for _, ids := range families {
		for _, id := range ids {
			scores[id] = estimate{min(len(ids), q.batchLimit()), 1}
		}
	}
	var best string
	var rank, attempts int
	var top estimate
	for _, id := range q.st.Order {
		t := q.st.Tasks[id]
		if !t.eligible(now) {
			continue
		}
		score := scores[id]
		priority := 0
		if score.count > 0 {
			priority++
		}
		if q.preferred(t.Name) || slices.ContainsFunc(t.Operations, q.preferred) {
			priority += 2
		}
		if priority == 0 {
			continue
		}
		if best == "" || priority > rank || (priority == rank &&
			(score.count > top.count || score.count == top.count && (score.cost < top.cost || score.cost == top.cost && t.Attempts < attempts))) {
			best, rank, top, attempts = id, priority, score, t.Attempts
		}
	}
	return best
}

// Exclude model work and retries from lookahead. A missing prerequisite
// should never hold a checked action open indefinitely.
func (q *synthesisQueue) deterministicPath(id string, path map[string]bool) bool {
	for step := range path {
		if step == id {
			continue
		}
		t := q.st.Tasks[step]
		if t.Shared || t.pathAttempts() != 0 || t.Stage != "adapters" && t.Stage != "ir" || q.pathProjection(t.Name) == nil {
			return false
		}
	}
	return true
}

func (q *synthesisQueue) siblings(id string, now time.Time) []string {
	key := familyKey(q.catalog.Offers[id])
	if key == "" || q.st.Phase != "all" || q.batchLimit() < 2 {
		return nil
	}
	if t := q.st.Tasks["shell/"+id]; t == nil || t.Attempts > 1 {
		return nil
	}
	var group []string
	for _, step := range q.st.Order {
		t := q.st.Tasks[step]
		if !t.eligible(now) || t.Stage != "shell" || t.Attempts != 0 || t.Shared || t.Name == id || familyKey(q.catalog.Offers[t.Name]) != key {
			continue
		}
		r := q.catalog.Lookup(t.Name)
		if r == nil || r.Runtime != nil || q.deferredOperation(t.Name) {
			continue
		}
		group = append(group, t.Name)
		if len(group)+1 >= q.batchLimit() {
			break
		}
	}
	return group
}

type compilerCandidate struct {
	rule  synthesis.Rule
	route synthesis.Route
}

func (q *synthesisQueue) stageCandidates(ctx context.Context, candidates []compilerCandidate) (*stagedBinding, error) {
	program, err := boundRoutes(q.m, q.catalog)
	if err != nil {
		return nil, err
	}
	var rules []synthesis.Rule
	var routes []synthesis.Route
	for _, c := range candidates {
		routes = append(routes, c.route)
		rules = append(rules, c.rule)
	}
	if err := resolveExtensions(q.m, q.catalog, routes, nil); err != nil {
		return nil, err
	}
	for _, proposed := range routes {
		if old := program.Lookup(proposed.ID); old != nil {
			*old = proposed
		} else {
			program.Routes = append(program.Routes, proposed)
		}
	}
	slices.SortFunc(program.Routes, func(a, b synthesis.Route) int { return strings.Compare(a.ID, b.ID) })
	examples, err := loadExamples(q.m)
	if err != nil {
		return nil, err
	}
	return stageCompilerChange(ctx, q.m, q.opts, q.pin, program, examples, false, rules, nil)
}

// Prepare the peers with the same inspection, proposal and type checker
// as a solo proposal. A transport error on a peer does not reject the lead.
func (q *synthesisQueue) preparePeers(ctx context.Context, ids []string) ([]compilerCandidate, error) {
	var peers []compilerCandidate
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := q.opts.checkPublication(); err != nil {
			return nil, err
		}
		t := q.st.Tasks["shell/"+id]
		q.chargePeer(t)
		q.opts.reportStep("shell", id, t.Attempts, t.Budget, "Checking family member %s", id)
		var proposal compilerCandidate
		err := q.proposeRule(ctx, *q.catalog.Lookup(id), q.catalog.Offers[id], func(rule synthesis.Rule, r synthesis.Route) error {
			proposal = compilerCandidate{rule, r}
			return nil
		})
		if ctx.Err() != nil || errors.Is(err, errSteeringChanged) {
			return nil, errors.Join(ctx.Err(), err)
		}
		if err != nil {
			q.taskFailed(t, err)
		} else {
			peers = append(peers, proposal)
		}
		if err := q.st.save(q.m); err != nil {
			return nil, err
		}
	}
	return peers, nil
}

func (q *synthesisQueue) composeRule(ctx context.Context, r synthesis.Route, o synthesis.Offer) error {
	siblings := q.siblings(r.ID, time.Now())
	var peers []compilerCandidate
	var binding *stagedBinding
	defer func() {
		if binding != nil {
			binding.close()
		}
	}()
	err := q.proposeRule(ctx, r, o, func(rule synthesis.Rule, route synthesis.Route) error {
		// Do not spend a sibling's budget until the lead has a checked graph.
		// Otherwise an incomplete inspection discards successful peer work
		// and the scheduler has to ask for the same proposal a second time.
		if len(siblings) > 0 {
			ids := append([]string{r.ID}, siblings...)
			q.opts.reportStage(WorkEvent{Phase: "shell", Symbols: ids}, "Checking %d callers of %s together · %s", len(ids), o.Helper.Symbol, strings.Join(ids, ", "))
			var err error
			peers, err = q.preparePeers(ctx, siblings)
			siblings = nil
			if err != nil {
				return err
			}
		}
		batch := append([]compilerCandidate{{rule, route}}, peers...)
		trial, err := q.stageCandidates(ctx, batch)
		if err != nil && len(peers) > 0 && ctx.Err() == nil && !errors.Is(err, errSteeringChanged) {
			// Never attribute another caller's diagnosis to the lead or send a
			// held-out mismatch to the model. Recheck each member on its own.
			peers = nil
			q.opts.report("compiler", "Family trial did not pass. Rechecking %s separately and leaving its peers for individual checks", r.ID)
			trial, err = q.stageCandidates(ctx, batch[:1])
		}
		binding = trial
		return err
	})
	if err != nil {
		return err
	}
	if binding == nil {
		return fmt.Errorf("no verified compiler change for %s", r.ID)
	}
	if err := binding.install(ctx, q.opts); err != nil {
		return err
	}
	report := func(id string) {
		if q.parent != nil {
			q.opts.report("compiler", "Staged compiler rule %s for %s in the private build", synthesis.RulePath(id), id)
		} else {
			q.opts.report("compiler", "Promoted verified compiler rule %s for %s", synthesis.RulePath(id), id)
		}
	}
	for _, peer := range peers {
		id := peer.rule.Operation
		t := q.st.Tasks["shell/"+id]
		t.Status, t.Artifact, t.Updated = "verified", binding.receipt.SHA, binding.receipt.At
		report(id)
	}
	report(r.ID)
	return nil
}
