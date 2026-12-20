package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// A repaired harness can also change the verdict. Hash it at most once
// per worker, independent of the generated target's changing binary.
var pathChecker = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	sum, _ := synthesis.HashFile(exe)
	return sum
})

// A failed deterministic handler is not new work when the only change is
// a successful sibling publication. Include its own checked calls, measured
// helpers and shared compiler. A missing proof retains the conservative
// whole-project retry behavior. Never use this key as acceptance evidence.
func (p *decisionProof) pathRetryInputs(r synthesis.Route, compiler, all string) string {
	if !r.Projected() || compiler == "" || p == nil || pathChecker() == "" {
		return all
	}
	var helpers []string
	for _, d := range r.AllDecisions() {
		digest := p.pathInputs[d.Function]
		if digest == "" {
			return all
		}
		helpers = append(helpers, digest)
	}
	return synthesisHash(pathChecker(), compiler, helpers)
}

const boolField = `[a-z][a-z0-9_]{0,127} bool`

var booleanRecord = regexp.MustCompile(`^func\(input struct \{ (` + boolField + `(; ` + boolField + `){0,3}) \}\) struct \{ ` + boolField + `(; ` + boolField + `){0,7} \}$`)

// Prove the complete domain of a small boolean product. Require one
// canonical JSON record per assignment. Decoding into a map would allow
// duplicate fields, null values or duplicate rows to stand in for evidence.
func exhaustiveBooleanRecord(sig string, rows [][]json.RawMessage) bool {
	m := booleanRecord.FindStringSubmatch(sig)
	if m == nil {
		return false
	}
	fields := strings.Split(m[1], "; ")
	if len(rows) != 1<<len(fields) {
		return false
	}
	expected := make(map[string]bool, len(rows))
	for mask := range len(rows) {
		value := map[string]bool{}
		for i, field := range fields {
			value[strings.TrimSuffix(field, " bool")] = mask&(1<<i) != 0
		}
		if len(value) != len(fields) {
			return false
		}
		record, err := json.Marshal(value)
		if err != nil {
			return false
		}
		expected[string(record)] = true
	}
	for _, row := range rows {
		if len(row) != 1 || !expected[string(row[0])] {
			return false
		}
		delete(expected, string(row[0]))
	}
	return len(expected) == 0
}

// Deterministic candidates need no provider budget. They share a single
// replay and publication, even with one comparison slot. Keep each batch
// small enough to isolate failures and yield to steering between trials.
// Checking a set of pure projections costs one replay of all existing
// probe fixtures. Shell groups are smaller to limit comparison retries.
const (
	maxPathProbes  = 24
	maxPathActions = 16
)

func (q *synthesisQueue) pathLimit(stage string) int {
	limit := maxPathProbes
	if stage == "shell" {
		limit = maxPathActions
	}
	if q.remaining > 0 {
		return min(limit, q.remaining)
	}
	return limit
}

func (t *SynthesisTask) pathAttempts() int {
	if t.Budget != 0 || t.PriorAttempts < 0 || t.PriorAttempts > t.Attempts {
		return t.Attempts
	}
	return t.Attempts - t.PriorAttempts
}

// Independent deterministic projections can share a private regression
// replay. A batch is never larger than the remaining caller budget and
// only includes first attempts already ready in the selected graph.
func (q *synthesisQueue) pathPeers(stage, name string, now time.Time) []*SynthesisTask {
	if q == nil || q.catalog == nil || q.st == nil || q.st.Phase != "all" && q.st.Phase != stage {
		return nil
	}
	limit := q.pathLimit(stage)
	if limit < 2 {
		return nil
	}
	lead := q.st.Tasks[stage+"/"+name]
	if lead == nil || lead.pathAttempts() != 1 || lead.Status != "running" || lead.Shared {
		return nil
	}
	if (stage == "adapters" || stage == "ir") && (q.steer.PauseBeforeRepair || q.pathProjection(name) == nil) {
		return nil
	}
	var peers, fill []*SynthesisTask
	for _, id := range q.st.Order {
		t := q.st.Tasks[id]
		if !t.eligible(now) || t.Stage != stage || t.Name == name || t.pathAttempts() != 0 || t.Shared || !q.seen[id] || q.steer.Deferred[t.Name] {
			continue
		}
		switch stage {
		case "adapters", "ir":
			if q.pathProjection(t.Name) == nil {
				continue
			}
		case "shell":
			a, b := q.catalog.Lookup(name), q.catalog.Lookup(t.Name)
			if a == nil || b == nil || !a.Projected() || !b.Projected() || b.Profile == "" || len(b.Missing) > 0 || q.deferredOperation(b.ID) || !slices.Contains(q.st.Scope, b.ID) {
				continue
			}
			// All source-checked routes share the same target, isolation
			// and regression gate. Keep direct siblings adjacent, then
			// avoid a fresh application build for spare capacity.
			if a.Runtime.Path.Family != b.Runtime.Path.Family {
				if len(fill) < limit-1 && !q.preferred(name) {
					fill = append(fill, t)
				}
				continue
			}
		default:
			return nil
		}
		peers = append(peers, t)
		if len(peers)+1 >= limit {
			break
		}
	}
	return append(peers, fill[:min(len(fill), limit-1-len(peers))]...)
}

// The group was tried in this round, but a peer omitted from a smaller
// retry has no independent verdict. Preserve its own retry budget and
// ability to join a later trial. Count it once against the caller limit.
func (q *synthesisQueue) releasePathPeers(keep []string) {
	q.pathGroup = slices.DeleteFunc(q.pathGroup, func(t *SynthesisTask) bool {
		if slices.Contains(keep, t.Name) {
			return false
		}
		q.additional++
		return true
	})
}

func (q *synthesisQueue) chargePeer(t *SynthesisTask) {
	q.additional++
	t.Attempts++
	t.Updated = time.Now().UTC()
	if t.Budget > 0 {
		t.Remaining = max(t.Budget-t.Attempts, 0)
	}
}

func (q *synthesisQueue) prepareActionProbes(ctx context.Context, m *manifest.Manifest, opts Options, pin *oracle.Pin, c *contract.Contract, first *milestoneCandidate) error {
	solo := func() error { return repairAdapter(ctx, m, opts, pin, c, first) }
	if !first.synthesisProbe || first.design != nil {
		return solo()
	}
	other := map[string]milestoneCandidate{}
	names := []string{first.Symbol}
	for _, t := range q.pathPeers("adapters", first.Symbol, time.Now()) {
		if err := opts.checkPublication(); err != nil {
			return err
		}
		choices, err := compositionChoices(ctx, m, opts, pin, c, t.Name)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || len(choices) != 1 || choices[0].Symbol != t.Name || !choices[0].synthesisProbe || choices[0].design != nil {
			continue
		}
		q.pathGroup = append(q.pathGroup, t)
		other[t.Name] = choices[0]
		names = append(names, t.Name)
	}
	if len(other) == 0 {
		return solo()
	}
	// Every subset must pass the same compiler check. Establish that
	// the unmodified project can pass it before replaying the entire
	// fixture suite, or a stale ledger can cause repeated bisection.
	if err := q.checkProbeBase(ctx); err != nil {
		return err
	}
	return q.checkPathMembers(ctx, "adapters", names, func(group []string) error {
		if len(group) == 1 {
			return solo()
		}
		opts.reportStage(WorkEvent{Phase: "adapters", Symbols: group}, "Checking %d action probes with one existing-probe replay · %s", len(group), strings.Join(group, ", "))
		var peers []milestoneCandidate
		for _, name := range group[1:] {
			peers = append(peers, other[name])
		}
		return repairAdapter(ctx, m, opts, pin, c, first, peers...)
	})
}

var errProbeBase = errors.New("the existing project failed compile --check before any edits")

// Check the unedited compiler and ledger in the same private view used
// by verifyComposition. Never regenerate the control to make it pass.
// Treat an unavailable control like an unavailable probe environment:
// no member verdict, no candidate budget spent, and a fresh check on retry.
func (q *synthesisQueue) checkProbeBase(ctx context.Context) error {
	stage, err := stageSynthesis(ctx, q.m, q.pin)
	if err != nil {
		return err
	}
	defer stage.close()
	if err := stage.applyPreview(q); err != nil {
		return err
	}
	q.opts.report("adapters", "Checking the current project before composing the probe batch")
	b, _, err := gate.LoadIR(stage.project, true)
	if err == nil {
		var reports []*gate.CompileReport
		reports, err = gate.CompileContext(ctx, stage.project, b, gate.Options{Check: true})
		for _, r := range reports {
			if err != nil {
				break
			}
			if len(r.Drift) > 0 {
				err = fmt.Errorf("%s: generated file differs: %s", r.Target, r.Drift[0])
			}
			if err == nil && len(r.Missing) > 0 {
				err = fmt.Errorf("%s: missing scaffold: %s", r.Target, r.Missing[0])
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errProbeBase, err)
	}
	return nil
}

// A projected command is already wired by a checked source path. Build all
// compatible callers together and require the complete installed suite
// before publishing. Reconstruct every retry from the live installation.
func (q *synthesisQueue) bindPaths(ctx context.Context, r synthesis.Route) error {
	solo := func() error { return synthesizeRoute(ctx, q.m, q.pin, q.opts, q.inv, q.catalog, r) }
	peers := q.pathPeers("shell", r.ID, time.Now())
	if len(peers) == 0 {
		return solo()
	}
	b, _, err := gate.LoadIR(q.m, true)
	if err != nil {
		return err
	}
	if err := r.Check(b, q.catalog.Target); err != nil {
		return err
	}
	names := []string{r.ID}
	for _, t := range peers {
		candidate := q.catalog.Lookup(t.Name)
		if q.inv.Lookup(t.Name) == nil || candidate.Check(b, q.catalog.Target) != nil {
			continue
		}
		q.pathGroup = append(q.pathGroup, t)
		names = append(names, t.Name)
	}
	if len(names) == 1 {
		return solo()
	}
	examples, err := loadExamples(q.m)
	if err != nil {
		return err
	}
	inputs, err := synthesis.Fingerprint(q.m)
	if err != nil {
		return err
	}
	for pass := 0; len(names) > 1; pass++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := q.opts.checkPublication(); err != nil {
			return err
		}
		program, err := boundRoutes(q.m, q.catalog)
		if err != nil {
			return err
		}
		for _, name := range names {
			next := *q.catalog.Lookup(name)
			if old := program.Lookup(name); old != nil {
				*old = next
			} else {
				program.Routes = append(program.Routes, next)
			}
		}
		slices.SortFunc(program.Routes, func(a, b synthesis.Route) int { return strings.Compare(a.ID, b.ID) })
		q.opts.reportStage(WorkEvent{Phase: "shell", Symbols: names}, "Checking %d projected actions in one private build · %s", len(names), strings.Join(names, ", "))
		binding, err := stageBinding(ctx, q.m, q.opts, q.pin, program, examples, false)
		if err == nil {
			defer binding.close()
			if binding.inputs != inputs {
				return fmt.Errorf("project inputs changed during the action trial")
			}
			if err := binding.install(ctx, q.opts); err != nil {
				return err
			}
			for _, name := range names[1:] {
				t := q.st.Tasks["shell/"+name]
				t.Status, t.Artifact, t.Updated = "verified", binding.receipt.SHA, binding.receipt.At
			}
			return nil
		}
		if ctx.Err() != nil || errors.Is(err, errSteeringChanged) || probeUnavailable(err) || errors.Is(err, context.DeadlineExceeded) || oracle.IsGoCacheFailure(err.Error()) {
			return err
		}
		if current, e := synthesis.Fingerprint(q.m); e != nil || current != inputs {
			return err
		}
		smaller := smallerPathGroup(names, err, pass)
		q.opts.report("shell", "Joint action check failed (%s). Rechecking %d of %d actions from the last verified installation", clipTraceText(redactTraceText(err.Error()), 512), len(smaller), len(names))
		q.releasePathPeers(smaller[1:])
		names = smaller
	}
	return solo()
}

// memberFailure is internal attribution from the checker. Never use
// diagnostic text, caller-supplied names or model output to drop a peer.
type memberFailure struct {
	symbol string
	err    error
}

func (e *memberFailure) Error() string { return e.symbol + ": " + e.err.Error() }
func (e *memberFailure) Unwrap() error { return e.err }

// Every retry rebuilds its own private project. A successful subset
// cannot install a failed member. An omitted peer remains ready for a
// separate verdict. Do not re-run an unavailable environment per member.
func (q *synthesisQueue) checkPathMembers(ctx context.Context, stage string, names []string, check func([]string) error) error {
	for pass := 0; ; pass++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := q.opts.checkPublication(); err != nil {
			return err
		}
		err := check(names)
		if err == nil || len(names) < 2 || ctx.Err() != nil || errors.Is(err, errSteeringChanged) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || probeUnavailable(err) || oracle.IsGoCacheFailure(err.Error()) {
			return err
		}
		next := smallerPathGroup(names, err, pass)
		q.opts.report(stage, "Joint check failed (%s). Rechecking %d of %d members in a fresh private project", clipTraceText(redactTraceText(err.Error()), 512), len(next), len(names))
		q.releasePathPeers(next[1:])
		names = next
	}
}

// Keep the lead so status and publication always refer to the same task.
// A named comparison can isolate its peer immediately. A compiler error
// can be due to any interaction, so shrink the group geometrically.
// After two group retries, fall back to the lead alone. Peers that
// have no independent verdict stay available for a later joint build.
func smallerPathGroup(names []string, err error, pass int) []string {
	if len(names) < 2 {
		return names
	}
	if pass >= 2 {
		return names[:1]
	}
	var comparison *synthesis.Failure
	var member *memberFailure
	var failed string
	switch {
	case errors.As(err, &comparison):
		failed = comparison.Operation
	case errors.As(err, &member):
		failed = member.symbol
	}
	if failed != "" {
		if i := slices.Index(names, failed); i > 0 {
			return slices.Delete(slices.Clone(names), i, i+1)
		}
		return names[:1]
	}
	return names[:(len(names)+1)/2]
}

func (q *synthesisQueue) learnActionPaths(ctx context.Context, lead *contract.Symbol, symbols map[string]*contract.Symbol) error {
	peers := q.pathPeers("ir", lead.ID, time.Now())
	if len(peers) == 0 {
		return learnRegistered(ctx, q.m, q.opts, q.pin, lead)
	}
	rows, err := registeredInputs(ctx, q.m, lead)
	if err != nil {
		return err
	}
	items := map[string]measurement{lead.ID: {lead, rows}}
	names := []string{lead.ID}
	for _, t := range peers {
		next := symbols[t.Name]
		if next == nil {
			continue
		}
		if err := q.opts.checkPublication(); err != nil {
			return err
		}
		input, err := registeredInputs(ctx, q.m, next)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			continue
		}
		q.pathGroup = append(q.pathGroup, t)
		items[next.ID] = measurement{next, input}
		names = append(names, t.Name)
	}
	return q.checkPathMembers(ctx, "ir", names, func(group []string) error {
		if len(group) > 1 {
			q.opts.reportStage(WorkEvent{Phase: "ir", Symbols: group}, "Checking %d measured decisions in one private project · %s", len(group), strings.Join(group, ", "))
		}
		batch := make([]measurement, 0, len(group))
		for _, id := range group {
			batch = append(batch, items[id])
		}
		return measureBindings(ctx, q.m, q.opts, q.pin, batch)
	})
}

// A stopped joint pass has no verdict for any member. Only charge a
// deterministic peer once the staged result has been checked. In particular,
// a Ctrl-C during an existing-probe replay must not force N serial replays
// on resume. The lead's environment retry is refunded by attempt itself.
func (q *synthesisQueue) finishPathAttempt(t *SynthesisTask, canceled, err error) {
	group := q.pathGroup
	q.pathGroup = nil
	interrupted := canceled != nil || errors.Is(err, errSteeringChanged)
	if interrupted && q.published == nil {
		switch t.Stage {
		case "adapters", "ir":
			if q.pathProjection(t.Name) == nil {
				return
			}
		case "shell":
			if q.catalog == nil {
				return
			}
			r := q.catalog.Lookup(t.Name)
			if r == nil || !r.Projected() {
				return
			}
		default:
			return
		}
		t.Attempts = max(t.Attempts-1, 0)
		t.Remaining = max(t.Budget-t.Attempts, 0)
		return
	}
	if err != nil {
		q.additional += len(group)
		return
	}
	for _, peer := range group {
		q.chargePeer(peer)
	}
}
