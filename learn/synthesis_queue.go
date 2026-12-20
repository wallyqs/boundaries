package learn

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

const SynthesisStatePath = ".boundaries/synthesis.json"

var synthesisPhases = []string{"discovery", "adapters", "ir", "shell", "acceptance"}

// SynthesisState is a journal of scheduling decisions, never an authority
// for executing code or claiming parity. Every pass reconstructs the graph
// from the pin, the project catalog, installed contracts and current receipt.
type SynthesisState struct {
	Acquisition  *AcquisitionPlan          `json:"acquisition,omitempty"`
	Capabilities *CapabilityProgress       `json:"capabilities,omitempty"`
	Standalone   bool                      `json:"standalone,omitempty"`
	Version      int                       `json:"version"`
	Digest       string                    `json:"oracle_digest"`
	RunID        string                    `json:"run_id"`
	Focus        string                    `json:"focus,omitempty"`
	Phase        string                    `json:"phase"`
	Scope        []string                  `json:"scope"`
	Tasks        map[string]*SynthesisTask `json:"tasks"`
	Order        []string                  `json:"order"`
	Status       string                    `json:"status"`
	Detail       string                    `json:"detail,omitempty"`
	Model        string                    `json:"model,omitempty"`
	Local        bool                      `json:"local,omitempty"`
	Effort       string                    `json:"effort,omitempty"`
	Active       string                    `json:"active,omitempty"`
	Next         string                    `json:"next,omitempty"`
	Cursor       int                       `json:"cursor"`
	Revision     int                       `json:"steering_revision"`
	LastVerified string                    `json:"last_verified,omitempty"`
	VerifiedAt   time.Time                 `json:"verified_at,omitzero"`
	Updated      time.Time                 `json:"updated"`
}

type SynthesisTask struct {
	HeldOut         bool     `json:"independent_rejection,omitempty"`
	DevelopmentCase string   `json:"development_case,omitempty"`
	Acquisition     bool     `json:"acquisition,omitempty"`
	Evidence        string   `json:"evidence_sha256,omitempty"`
	Budget          int      `json:"attempt_limit,omitempty"`
	Remaining       int      `json:"attempts_left,omitempty"`
	Shared          bool     `json:"shared_capability,omitempty"`
	Stage           string   `json:"stage"`
	Name            string   `json:"name"`
	Operations      []string `json:"operations"`
	Depends         []string `json:"depends_on,omitempty"`
	Needs           []string `json:"requires,omitempty"`
	Status          string   `json:"status"`
	Reason          string   `json:"reason,omitempty"`
	RepairStage     string   `json:"repair_stage,omitempty"`
	Inputs          string   `json:"inputs_sha256"`
	Artifact        string   `json:"artifact_sha256,omitempty"`
	Attempts        int      `json:"attempts"`
	// Keep lifetime counts for unbudgeted tasks without making a
	// rejection on old evidence disqualify the next joint trial.
	PriorAttempts int       `json:"prior_attempts,omitempty"`
	Retries       int       `json:"retries,omitempty"`
	NextRetry     time.Time `json:"next_retry,omitzero"`
	Updated       time.Time `json:"updated,omitzero"`
}

func (t SynthesisTask) id() string { return t.Stage + "/" + t.Name }

func ReadSynthesisState(m *manifest.Manifest) (*SynthesisState, error) {
	data, err := os.ReadFile(m.Path(SynthesisStatePath))
	if err != nil {
		return nil, err
	}
	var state SynthesisState
	if err := synthesis.StrictJSON(data, &state); err != nil {
		return nil, fmt.Errorf("read %s: %w", SynthesisStatePath, err)
	}
	if state.Version != 1 || state.Digest == "" || state.Cursor < 0 || state.Cursor >= len(synthesisPhases) || state.Tasks == nil {
		return nil, fmt.Errorf("invalid synthesis checkpoint at %s", SynthesisStatePath)
	}
	for id, t := range state.Tasks {
		if t == nil || t.id() != id || !slices.Contains(synthesisPhases, t.Stage) || t.Attempts < 0 || t.Retries < 0 || t.Budget < 0 || t.Remaining < 0 || t.Remaining > t.Budget {
			return nil, fmt.Errorf("invalid task %q in %s", id, SynthesisStatePath)
		}
	}
	for _, id := range state.Order {
		if state.Tasks[id] == nil {
			return nil, fmt.Errorf("unknown task %q in %s", id, SynthesisStatePath)
		}
	}
	return &state, nil
}

func (s *SynthesisState) save(m *manifest.Manifest) error {
	s.Updated = time.Now().UTC()
	return synthesisJSON(m, SynthesisStatePath, s)
}

func synthesisHash(inputs ...any) string {
	h := sha256.New()
	e := json.NewEncoder(h)
	for _, in := range inputs {
		_ = e.Encode(in)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

type synthesisQueue struct {
	parent         *synthesisQueue
	preflight      *extensionPreflight // scoped to one private learned rule transaction
	memo           *driverMemo
	preview        driverPreview
	m              *manifest.Manifest
	pin            *oracle.Pin
	opts           Options
	st             *SynthesisState
	steer          workSteeringState
	anchor         *GoalState
	steps          int
	remaining      int              // task limit including this task, zero means unbounded
	additional     int              // sibling tasks attempted in this round
	pathGroup      []*SynthesisTask // deterministic peers staged by the current attempt
	inv            *synthesis.Inventory
	plan           *synthesis.Plan
	catalog        *synthesis.Catalog
	source         *sourceIndex
	investigations map[string]*Investigation
	induced        map[string][]SourceExtension
	extensions     []extensionCandidate
	primitives     map[string]*primitiveEvidence
	// The following maps are rebuilt from live inputs. The checkpoint
	// cannot inject a symbol, executable, model prompt or argument row.
	jobs          map[string]func(context.Context) error
	seen          map[string]bool
	configuration string
	handoffs      []CommandHandoff
	published     *synthesis.Receipt
	rechecked     bool
	sharedHelpers map[string]string
	// Symbol-only passes have no command IDs in st.Scope. Keep their
	// checked callers separately, rebuilt from the inventory on each run.
	symbolOwners map[string][]string
	proof        *decisionProof
	proofVersion string
}

func newSynthesisQueue(m *manifest.Manifest, pin *oracle.Pin, opts Options, focus string, steps int, anchor *GoalState) (*synthesisQueue, error) {
	state, err := ReadSynthesisState(m)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if state == nil || state.Digest != pin.Digest {
		state = &SynthesisState{Version: 1, Digest: pin.Digest, Tasks: map[string]*SynthesisTask{}}
	}
	state.Standalone = anchor == nil
	if anchor == nil {
		anchor = synthesisAnchor(pin.Digest)
	}
	steer, err := readWorkSteering(m, anchor)
	if err != nil {
		return nil, err
	}
	opts.ReviewPlanner = cmp.Or(steer.ReviewPlanner, opts.ReviewPlanner)
	opts.Effort = cmp.Or(steer.Effort, opts.Effort)
	if focus == "" && steer.Guidance != "" && executableGuidance(steer.Guidance) {
		focus = steer.Guidance
	}
	if strings.EqualFold(focus, "synthesize missing adapters") {
		focus = ""
		if opts.Phase == "" || opts.Phase == "all" {
			opts.Phase = "adapters"
		}
	}
	state.RunID, state.Focus, state.Phase = opts.workRunID, focus, opts.Phase
	if state.Phase == "" {
		state.Phase = "all"
	}
	if state.Phase != "capabilities" && (opts.DiscoverOnly || opts.StartDiscover || steer.Mode == WorkDiscover) {
		state.Phase = "discovery"
	}
	state.Status, state.Active, state.Next = "running", "", ""
	state.Detail = ""
	state.Local, state.Model, state.Effort = opts.NoModel, opts.Model, opts.Effort
	state.Capabilities = nil
	state.Revision = steer.Revision
	config := synthesisHash(pin.Digest, opts.Model, opts.APIBase, opts.Effort, opts.ContextTokens, opts.MaxAttempts, synthesisModel(opts), steer.Revision, m.Synthesis, m.TargetNames())
	return &synthesisQueue{m: m, pin: pin, opts: opts, st: state, steer: steer, anchor: anchor, steps: steps, configuration: config}, nil
}

func synthesisAnchor(digest string) *GoalState {
	return &GoalState{OracleDigest: digest, Requirements: "synthesis-v1", Status: "running"}
}

func (q *synthesisQueue) changed() (bool, error) {
	latest, err := readWorkSteering(q.m, q.anchor)
	return latest.Revision != q.st.Revision, err
}

func (q *synthesisQueue) includes(stage string) bool {
	return q.st.Phase == "all" || q.st.Phase == stage || (stage == "discovery" && q.st.Phase == "adapters") || (stage == "acceptance" && q.st.Phase == "shell")
}

func (q *synthesisQueue) deferredOperation(id string) bool {
	if q.steer.Deferred[id] {
		return true
	}
	if q.inv != nil && len(q.steer.Deferred) != 0 {
		if op := q.inv.Lookup(id); op != nil {
			return q.steer.Deferred[op.Action]
		}
	}
	return false
}

// add deduplicates shared decisions and attaches all their dependents.
// Completion is derived from evidence even after an unclean interruption.
// A rejected attempt stays ineligible until an input or steering changes.
func (q *synthesisQueue) add(t SynthesisTask, complete bool, job func(context.Context) error) string {
	id := t.id()
	old := q.st.Tasks[id]
	if q.seen[id] {
		for _, name := range t.Operations {
			if !slices.Contains(old.Operations, name) {
				old.Operations = append(old.Operations, name)
			}
		}
		return id
	}
	q.seen[id] = true
	q.st.Order = append(q.st.Order, id)
	if t.Acquisition {
		t.Inputs = synthesisHash("acquire/1", t.Inputs, t.Name, t.Needs)
	} else {
		t.Inputs = synthesisHash(q.configuration, t.Inputs, t.Name, t.Needs)
	}
	// Only a resubmission of this operation reopens a rejected proposal.
	// Never invalidate the rest of the queue on an unrelated handoff.
	for _, h := range q.handoffs {
		if slices.Contains(t.Operations, h.Operation) {
			t.Inputs = synthesisHash(t.Inputs, h.Requested)
		}
	}
	if old != nil {
		t.Attempts, t.Updated = old.Attempts, old.Updated
		if t.Budget == 0 {
			t.PriorAttempts = old.PriorAttempts
			if old.Status == "rejected" && old.Inputs != t.Inputs {
				t.PriorAttempts = t.Attempts
			}
		}
	}
	if t.Budget > 0 {
		if old == nil || old.Inputs != t.Inputs {
			t.Attempts = 0
		}
		t.Remaining = max(t.Budget-t.Attempts, 0)
	}
	q.st.Tasks[id] = &t
	q.jobs[id] = job
	switch {
	case complete && t.Acquisition:
		t.Status, t.Reason = "proposed", ""
	case complete:
		t.Status, t.Reason = "verified", ""
	case t.Reason != "" || job == nil:
		t.Status = "blocked"
	case q.steer.Deferred[t.Name] || slices.ContainsFunc(t.Operations, q.deferredOperation):
		t.Status, t.Reason = "blocked", "Deferred by steering"
	case q.steer.PauseBeforeRepair && t.Stage == "adapters":
		t.Status, t.Reason = "blocked", "Adapter installation paused by steering"
	case old != nil && old.Inputs == t.Inputs && old.Status == "rejected" && !old.buildOutOfSpace(errors.New(old.Reason)):
		t.Status, t.Reason, t.Remaining = "rejected", old.Reason, 0
		t.RepairStage = old.RepairStage
		t.HeldOut, t.DevelopmentCase = old.HeldOut, old.DevelopmentCase
	case t.Budget > 0 && t.Remaining == 0:
		t.Status, t.Reason = "rejected", "Review budget exhausted for this evidence"
	case old != nil && old.Inputs == t.Inputs && old.Status == "retry":
		t.Status, t.Reason, t.Retries, t.NextRetry = "retry", old.Reason, old.Retries, old.NextRetry
	default:
		t.Status = "ready"
		for _, dep := range t.Depends {
			if parent := q.st.Tasks[dep]; parent == nil || parent.Status != "verified" {
				t.Status, t.Reason = "pending", "Waiting for "+dep
				break
			}
		}
	}
	return id
}

func (q *synthesisQueue) resetGraph() {
	q.jobs = make(map[string]func(context.Context) error)
	q.seen = make(map[string]bool)
	q.st.Order = nil
	q.st.Next = ""
}

// Rotate over stages, skipping unavailable dependencies. A delayed retry
// never prevents an unrelated proposal from being evaluated.
func (q *synthesisQueue) next(now time.Time) (string, time.Time) {
	if id := q.nextExecutable(now); id != "" {
		return id, time.Time{}
	}
	var retry time.Time
	var waiting, refresh string
	for offset := range synthesisPhases {
		stage := synthesisPhases[(q.st.Cursor+offset)%len(synthesisPhases)]
		if !q.includes(stage) {
			continue
		}
		best := ""
		for _, id := range q.st.Order {
			t := q.st.Tasks[id]
			if t.Stage != stage || (t.Status != "ready" && t.Status != "retry") {
				continue
			}
			if t.NextRetry.After(now) {
				if retry.IsZero() || t.NextRetry.Before(retry) {
					retry, waiting = t.NextRetry, id
				}
				continue
			}
			if slices.Contains(q.steer.Prefer, t.Name) {
				return id, time.Time{}
			}
			// Staging the next command will also check the root. Avoid an
			// extra full build after each adapter or IR change. If the next
			// binding stalls, the application still gets its own comparison.
			if t.Stage == "acceptance" && t.Name == synthesis.ApplicationID && q.includes("shell") && t.Status == "ready" {
				refresh = id
				continue
			}
			if best == "" || t.Attempts < q.st.Tasks[best].Attempts {
				best = id
			}
		}
		if best != "" {
			if id := q.readyRecognizer(q.st.Tasks[best], now); id != "" {
				return id, time.Time{}
			}
			return best, time.Time{}
		}
	}
	if refresh != "" {
		return refresh, time.Time{}
	}
	return waiting, retry
}

func (q *synthesisQueue) attempt(ctx context.Context, id string) (err error) {
	s := q.st
	t := s.Tasks[id]
	q.published = nil
	q.pathGroup = nil
	s.Active, s.Next, s.Status = id, "", "running"
	t.Status, t.Reason, t.NextRetry = "running", "", time.Time{}
	t.Attempts++
	if t.Budget > 0 {
		t.Remaining = max(t.Budget-t.Attempts, 0)
	}
	t.Updated = time.Now().UTC()
	s.Cursor = (slices.Index(synthesisPhases, t.Stage) + 1) % len(synthesisPhases)
	s.Next, _ = q.next(time.Now())
	if err = s.save(q.m); err != nil {
		return err
	}
	q.opts.reportStep(t.Stage, t.Name, t.Attempts, 0, "Running %s", id)
	if ctx.Err() == nil {
		err = q.jobs[id](ctx)
	}
	s.Active = ""
	t.Updated = time.Now().UTC()
	q.finishPathAttempt(t, ctx.Err(), err)
	if receipt := q.published; receipt != nil {
		t.Artifact = receipt.SHA
		// An interrupt can arrive on either side of the progress event.
		// Refresh from the jointly published snapshot before acknowledging it.
		if progress, readErr := ReadInterfaceProgress(q.m); readErr == nil && progress.Current && progress.SHA == receipt.SHA {
			s.Capabilities = progress.SharedProgress()
			if q.anchor != nil {
				q.anchor.Capabilities = s.Capabilities
			}
		}
		if ctx.Err() != nil {
			t.Status, s.Status = "verified", "paused"
			s.LastVerified, s.VerifiedAt = id, receipt.At
			return errors.Join(ctx.Err(), q.saveRunProgress(), s.save(q.m))
		}
	}
	// A stop or a permission race did not reject this proposal. Preserve
	// the checkpoint and its remaining attempts for the next fresh scan.
	if (ctx.Err() != nil || errors.Is(err, errSteeringChanged) || errors.Is(err, errDriverChanged)) && (strings.HasPrefix(t.Name, "driver/") || t.Acquisition) {
		t.Attempts--
		t.Remaining = max(t.Budget-t.Attempts, 0)
		if errors.Is(err, errDriverChanged) {
			t.Status, t.Reason, s.Status = "ready", errDriverChanged.Error(), "paused"
			return errors.Join(err, s.save(q.m))
		}
	}
	if ctx.Err() != nil {
		t.Status, t.Reason, s.Status = "ready", "Interrupted before the next checkpoint", "paused"
		return errors.Join(ctx.Err(), s.save(q.m))
	}
	if errors.Is(err, errSteeringChanged) {
		t.Status, s.Status = "ready", "steered"
		return errors.Join(err, s.save(q.m))
	}
	if probeUnavailable(err) && (t.Stage == "adapters" || t.Stage == "ir") {
		// Preserve the attempt for the next checkpoint. An explicit
		// one-shot command returns the environment error immediately.
		t.Attempts = max(0, t.Attempts-1)
		if t.Budget > 0 {
			t.Remaining = max(0, t.Budget-t.Attempts)
		}
		if s.Standalone {
			t.Status, t.Reason, s.Status = "ready", clipTraceText(redactTraceText(err.Error()), 512), "paused"
			return errors.Join(err, s.save(q.m))
		}
	}
	if err == nil {
		t.Status = "verified"
		if t.Shared && t.Stage == "discovery" {
			t.Status = "proposed"
		} else {
			s.LastVerified, s.VerifiedAt = id, t.Updated
		}
		if t.Stage == "shell" || t.Stage == "acceptance" {
			q.rechecked = true
		}
		// A driver can publish verified IR, fixtures and bindings together
		// during the adapter stage, with no later shell task to update the goal.
		if q.published != nil || t.Stage == "ir" || t.Stage == "shell" || t.Stage == "acceptance" {
			if err := q.saveRunProgress(); err != nil {
				return err
			}
		}
	} else {
		q.taskFailed(t, err)
	}
	return s.save(q.m)
}

func (q *synthesisQueue) saveRunProgress() error {
	if q.opts.workRun == nil {
		return nil
	}
	q.opts.workRun.synthesisProgress(q.m, true)
	return saveGoal(q.m, q.anchor)
}

// A project probe may report that it could not start its disposable
// test environment. A different proposed adapter cannot repair that.
// Honor only the explicit probe diagnostic or a failed check of the
// unmodified project. A staged candidate mismatch is a separate verdict.
func probeUnavailable(err error) bool {
	return errors.Is(err, errProbeBase) || err != nil && strings.Contains(err.Error(), "boundaries probe environment unavailable:")
}

// Local verification does not need a new model proposal after a failed
// build. Only reopen the deterministic build, never a comparison verdict
// (its output could contain arbitrary text) or a budgeted synthesis task.
func (t *SynthesisTask) buildOutOfSpace(err error) bool {
	if t.Budget != 0 || t.Acquisition || t.HeldOut || t.RepairStage != "" || t.DevelopmentCase != "" ||
		(t.Stage != "acceptance" && (t.Stage != "shell" || t.Name != synthesis.ApplicationID)) {
		return false
	}
	var failure *synthesis.Failure
	if errors.As(err, &failure) {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) {
		return true
	}
	// A child Go tool reports the OS error on stderr, without an errno.
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "no space left on device") &&
		(strings.Contains(s, "/go-build") || strings.Contains(s, "/pkg/tool/") || strings.Contains(s, "go: writing "))
}

func (q *synthesisQueue) taskFailed(t *SynthesisTask, err error) {
	id := t.id()
	t.Reason = clipTraceText(redactTraceText(err.Error()), 1024)
	var comparison *synthesis.Failure
	if errors.As(err, &comparison) {
		t.RepairStage = comparison.Stage
		t.HeldOut = comparison.HeldOut
		if t.HeldOut {
			t.Reason = "independent gate rejected the candidate"
			t.DevelopmentCase = ""
		} else {
			t.DevelopmentCase = comparison.CaseID
		}
		if t.Stage == "shell" && comparison.Operation != "" && comparison.Operation != t.Name {
			t.Reason = clipTraceText("Regression in "+comparison.Operation+" while checking "+t.Name+". "+t.Reason, 1024)
		}
	}
	diskFull := t.buildOutOfSpace(err)
	if (t.Budget == 0 || t.Remaining > 0) && (diskFull || transientModelError(err) || errors.Is(err, context.DeadlineExceeded) || oracle.IsGoCacheFailure(t.Reason) || probeUnavailable(err) && (t.Stage == "adapters" || t.Stage == "ir")) {
		t.Status = "retry"
		t.Retries++
		delay := min(q.opts.workRetryDelay<<min(8, t.Retries-1), maxWorkRetryDelay)
		if probeUnavailable(err) || diskFull {
			delay = max(delay, 30*time.Second)
		}
		t.NextRetry = t.Updated.Add(delay)
		q.opts.report("retry", "%s will retry in %s. %s", id, delay, t.Reason)
	} else {
		t.Status, t.Remaining = "rejected", 0
		q.opts.report("blocked", "%s. %s", id, t.Reason)
	}
}

func (q *synthesisQueue) run(ctx context.Context, limit int, rebuild func(context.Context) error) error {
	defer dspi.ClearGlobalHistory()
	s := q.st
	for n := 0; ; {
		dspi.ClearGlobalHistory()
		if err := ctx.Err(); err != nil {
			return err
		}
		q.resetGraph()
		if err := rebuild(ctx); err != nil {
			return err
		}
		if changed, err := q.changed(); err != nil {
			return err
		} else if changed {
			s.Status = "steered"
			q.opts.report("steer", "Steering changed. Saved the last verified checkpoint")
			return errors.Join(errSteeringChanged, s.save(q.m))
		}
		q.remaining = max(0, limit-n)
		q.additional = 0
		id, when := q.next(time.Now())
		s.Next = id
		if id == "" {
			return q.finish()
		}
		if limit > 0 && n >= limit {
			s.Status = "pending"
			q.opts.report("pending", "Reached the round limit. Next is %s", id)
			return s.save(q.m)
		}
		if !when.IsZero() {
			s.Status = "waiting"
			if err := s.save(q.m); err != nil {
				return err
			}
			q.opts.report("waiting", "Next retry for %s at %s", id, when.Local().Format(time.TimeOnly))
			if err := waitForWorkRetry(ctx, time.Until(when), q.changed); err != nil {
				return err
			}
			continue
		}
		if err := q.attempt(ctx, id); err != nil {
			return err
		}
		n += 1 + q.additional
	}
}

type synthesisBlocked struct {
	reasons  []string
	accepted []string
	selected int
}

func (e *synthesisBlocked) Error() string {
	summary := "no eligible synthesis task"
	if n := len(e.accepted); n > 0 && n < e.selected {
		names := strings.Join(e.accepted[:min(n, 5)], ", ")
		if n > 5 {
			names += fmt.Sprintf(" and %d more", n-5)
		}
		summary = fmt.Sprintf("verified %d/%d selected operations through acceptance (%s). Remaining work is blocked", n, e.selected, names)
	}
	return summary + ". " + strings.Join(e.reasons, ". ")
}

func (q *synthesisQueue) finish() error {
	s := q.st
	var blockers, accepted []string
	for _, id := range s.Order {
		t := s.Tasks[id]
		if t.Acquisition || !q.includes(t.Stage) {
			continue
		}
		if t.Status == "verified" {
			// Only count current acceptance tasks in the rebuilt graph. The
			// checkpoint may retain results for other selections or binaries.
			if t.Stage == "acceptance" && t.Artifact != "" && slices.Contains(s.Scope, t.Name) {
				accepted = append(accepted, t.Name)
			}
			continue
		}
		for t.Status == "pending" {
			name := strings.TrimPrefix(t.Reason, "Waiting for ")
			if dep := s.Tasks[name]; dep != nil && dep != t {
				id, t = name, dep
			} else {
				break
			}
		}
		reason := t.Reason
		if t.Status == "ready" && !q.includes(t.Stage) {
			reason = "Run --phase " + t.Stage + " first or use --phase all"
		}
		msg := id + ". " + reason
		if !slices.Contains(blockers, msg) {
			blockers = append(blockers, msg)
		}
	}
	if len(blockers) > 0 {
		s.Status = "blocked"
		if err := s.save(q.m); err != nil {
			return err
		}
		return &synthesisBlocked{reasons: blockers, accepted: accepted, selected: len(s.Scope)}
	}
	s.Status = "complete"
	event := "complete"
	if !s.Standalone {
		event = "verified"
	}
	if s.Phase == "all" {
		q.opts.report(event, "%s", q.acceptanceSummary(accepted))
	} else {
		q.opts.report(event, "Completed %s for %d selected operation(s)", s.Phase, len(s.Scope))
	}
	return s.save(q.m)
}

// The application entry point has its own acceptance task. Neither it nor
// a validation-only route is another executable command. A rejected private
// acquisition leaves the previous receipt intact and can coexist with a
// successful pass over the installed scope.
func (q *synthesisQueue) acceptanceSummary(accepted []string) string {
	if q.catalog == nil || q.catalog.Surface != "cli" {
		return fmt.Sprintf("Verified %d selected operation(s) through acceptance", len(accepted))
	}
	actions, validation := 0, 0
	for _, id := range accepted {
		r := q.catalog.Lookup(id)
		if r == nil || r.Group || !strings.HasPrefix(id, "cli:") {
			continue
		}
		if r.Runtime != nil && r.Runtime.ValidationOnly {
			validation++
		} else {
			actions++
		}
	}
	detail := fmt.Sprintf("Verified %d command action(s)", actions)
	if validation > 0 {
		detail += fmt.Sprintf(" · %d validation only", validation)
	}
	if slices.Contains(accepted, synthesis.ApplicationID) {
		detail += " · application entry point verified"
	}
	if out, ok := q.opts.Out.(*workOutput); ok && q.parent == nil {
		detail += out.actionChanges()
	}
	var rejected []string
	for _, id := range q.st.Order {
		t := q.st.Tasks[id]
		if t == nil || !t.Acquisition || t.Status != "rejected" || !strings.HasPrefix(t.Name, "acquire/execute/") {
			continue
		}
		for _, op := range t.Operations {
			if !slices.Contains(accepted, op) && !slices.Contains(rejected, op) {
				rejected = append(rejected, op)
			}
		}
	}
	if n := len(rejected); n > 0 {
		detail += fmt.Sprintf(" · %d rejected acquisition(s) (%s)", n, strings.Join(rejected[:min(3, n)], ", "))
	}
	plan := q.catalog.CommandPlan()
	if n := len(plan.Milestones) - len(plan.Eligible()); n > 0 {
		detail += fmt.Sprintf(". %d command leaves still need capabilities or source evidence. See %s", n, synthesis.CommandPlanPath)
	}
	return detail
}

func (s *SynthesisState) newerThanGoal(m *manifest.Manifest) bool {
	stat, err := os.Stat(m.Path(".boundaries/" + goalFile))
	return os.IsNotExist(err) || err == nil && s.Updated.After(stat.ModTime())
}

// The shell tool tests its build before it may submit it. Account for that
// nested acceptance work on every binding in the staged artifact. None of
// these comparisons become verified until publication succeeds.
func (q *synthesisQueue) comparing(program *synthesis.Catalog) (func(), error) {
	s := q.st
	parent := s.Active
	selected := strings.TrimPrefix(parent, "shell/")
	for id, t := range s.Tasks {
		op, acceptance := strings.CutPrefix(id, "acceptance/")
		if !acceptance || program.Lookup(op) == nil {
			continue
		}
		if t == nil || id == parent {
			continue
		}
		t.Attempts++
		t.Updated = time.Now().UTC()
		if op == selected {
			s.Active = id
		}
	}
	if err := s.save(q.m); err != nil {
		return nil, err
	}
	return func() { s.Active = parent }, nil
}
