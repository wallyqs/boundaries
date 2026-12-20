package learn

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

const goalFile = "goal.json"

// ErrWorkActive indicates another process owns the project's goal checkpoint.
var ErrWorkActive = errors.New("another boundaries goal or work run is active for this project")

func lockGoal(m *manifest.Manifest) (func(), error) { return lockProjectFile(m, "goal.lock") }

// GoalState is the saved acceptance scope and last outcome of a goal run.
type GoalState struct {
	RunID             string                      `json:"run_id,omitempty"`
	Run               *WorkRun                    `json:"run,omitempty"`
	Milestones        []string                    `json:"milestones"`
	Roadmap           bool                        `json:"roadmap,omitempty"`
	OracleDigest      string                      `json:"oracle_digest"`
	Requirements      string                      `json:"requirements_digest"`
	Focus             string                      `json:"focus,omitempty"`
	Status            string                      `json:"status"`
	Rounds            int                         `json:"rounds"`
	SteeringRevision  int                         `json:"steering_revision,omitempty"`
	SteeringOrigin    string                      `json:"steering_origin,omitempty"`
	Detail            string                      `json:"detail"`
	NextRetry         *time.Time                  `json:"next_retry,omitempty"`
	Blocker           *GoalBlocker                `json:"blocker,omitempty"`
	DiscoveryFailures map[string]discoveryFailure `json:"discovery_failures,omitempty"`
	PlannerNotes      plannerNotes                `json:"planner_notes,omitempty"`
	ActiveTask        *SynthesisTask              `json:"-"` // Live queue snapshot from ReadWorkGoal, never checkpointed.
	CommandReview     *CommandReviewProgress      `json:"command_review,omitempty"`
	Capabilities      *CapabilityProgress         `json:"capabilities,omitempty"`
	CLIOptions        *OptionCounts               `json:"cli_options,omitempty"`
}

type discoveryFailure struct {
	Attempts       int       `json:"attempts"`
	Reason         string    `json:"reason"`
	RetryAt        time.Time `json:"retry_at"`
	SupportVersion string    `json:"support_version,omitempty"`
	Extension      bool      `json:"extension,omitempty"`
	Design         bool      `json:"design,omitempty"`
}

// GoalBlocker is the input protocol for a configured repair command.
type GoalBlocker struct {
	Phase        string            `json:"phase"`
	Milestones   []string          `json:"milestones"`
	OracleDigest string            `json:"oracle_digest"`
	Symbols      []string          `json:"symbols,omitempty"`
	Diagnostics  []string          `json:"diagnostics"`
	Proposal     string            `json:"proposal,omitempty"`
	Progress     string            `json:"progress"`
	Dependencies map[string]string `json:"dependencies,omitempty"`
	Guidance     string            `json:"guidance,omitempty"`
	Deferred     []string          `json:"deferred_symbols,omitempty"`
}

func ReadGoal(m *manifest.Manifest) (*GoalState, error) {
	data, err := os.ReadFile(m.Path(".boundaries/" + goalFile))
	if err != nil {
		return nil, fmt.Errorf("read saved goal: %w", err)
	}
	var state GoalState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, err
	}
	return &state, nil
}

func (s *GoalState) Render() string {
	if s.IsSynthesis() {
		return fmt.Sprintf("Work %s · %s\n", s.Status, s.Detail)
	}
	var text strings.Builder
	scope := strings.Join(s.Milestones, ", ")
	if s.Roadmap {
		scope = fmt.Sprintf("project roadmap (%d milestones)", len(s.Milestones))
		if s.CLIOptions != nil {
			scope = fmt.Sprintf("%d library milestones and %d CLI options", len(s.Milestones), s.CLIOptions.Total)
		}
	}
	fmt.Fprintf(&text, "Goal %s — %s\n", s.Status, scope)
	fmt.Fprintf(&text, "%d work round(s). %s\n", s.Rounds, s.Detail)
	if run := s.Run; run != nil {
		fmt.Fprintf(&text, "  This run started %s · %d rounds · %+d verified public functions · %+d fixtures\n",
			run.Started.Format(time.RFC3339), run.Rounds, run.Functions, run.Fixtures)
		if run.Local {
			fmt.Fprintln(&text, "  Local only · DSPi disabled")
		} else if run.Model != "" && run.Effort != "" {
			fmt.Fprintf(&text, "  Model %s · effort %s\n", run.Model, run.Effort)
		}
		if run.Planner != "" && run.ReviewPlanner != "" {
			fmt.Fprintf(&text, "  Planners · milestones %s · reviews %s\n", run.Planner, run.ReviewPlanner)
		}
		if run.Actions != 0 {
			fmt.Fprintf(&text, "  %+d verified CLI action scopes this run\n", run.Actions)
		}
		if run.OptionScopes != 0 {
			fmt.Fprintf(&text, "  %+d verified CLI option scopes this run\n", run.OptionScopes)
		}
	}
	if s.NextRetry != nil {
		fmt.Fprintf(&text, "  Next retry %s\n", s.NextRetry.Format(time.RFC3339))
	}
	if c := s.CommandReview; c != nil {
		fmt.Fprintf(&text, "  %s\n", c.Summary())
	}
	if c := s.Capabilities; c != nil {
		fmt.Fprintf(&text, "  %s\n", c.Summary())
		for _, line := range c.Lines() {
			fmt.Fprintf(&text, "  %s\n", line)
		}
	}
	if s.Blocker != nil {
		if len(s.Blocker.Symbols) > 0 {
			fmt.Fprintf(&text, "  Pending symbols: %s\n", strings.Join(s.Blocker.Symbols, ", "))
		}
		for _, diagnostic := range s.Blocker.Diagnostics {
			fmt.Fprintf(&text, "  %s\n", diagnostic)
		}
		for _, symbol := range s.Blocker.Symbols {
			if dependency := s.Blocker.Dependencies[symbol]; dependency != "" {
				fmt.Fprintf(&text, "  %s — %s\n", symbol, dependency)
			}
		}
		if s.Blocker.Proposal != "" {
			fmt.Fprintf(&text, "  Proposal %s\n", s.Blocker.Proposal)
		}
	}
	return text.String()
}

func saveGoal(m *manifest.Manifest, state *GoalState) error {
	dir := m.Path(".boundaries")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return writePlanFile(dir, goalFile, append(data, '\n'))
}

// Goal advances selected roadmap milestones until the full gate verifies
// them, the work budget expires, or progress needs project-specific work.
func Goal(ctx context.Context, m *manifest.Manifest, opts Options, ids []string, focus string, rounds, steps int) error {
	if rounds < 1 {
		return fmt.Errorf("goal requires a positive --rounds and --steps between 1 and 16")
	}
	unlock, err := lockGoal(m)
	if err != nil {
		return err
	}
	defer unlock()
	return runGoal(ctx, m, opts, ids, focus, rounds, steps, false)
}

func runGoal(ctx context.Context, m *manifest.Manifest, opts Options, ids []string, focus string, rounds, steps int, roadmap bool) (runErr error) {
	if rounds < 0 {
		return fmt.Errorf("--rounds cannot be negative")
	}
	if steps < 1 || steps > 16 {
		return fmt.Errorf("--steps must be between 1 and 16")
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	command := "goal"
	if opts.progress != nil {
		command = "work"
	}
	defer dspi.ClearGlobalHistory()
	resume := fmt.Sprintf("Rerun %s to resume.", command)
	opts.report("prepare", "Checking the oracle pin and selected milestones")
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return err
	}
	if err := checkOraclePin(m, pin); err != nil {
		return err
	}
	state := &GoalState{Milestones: ids, Focus: focus, OracleDigest: pin.Digest}
	if roadmap {
		if err := loadRoadmapGoal(m, opts, state); err != nil {
			return err
		}
	} else if len(ids) == 0 {
		state, err = ReadGoal(m)
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("start a goal with --milestone ID from docs/milestones.json")
		}
		if err != nil {
			return err
		}
		if state.OracleDigest != pin.Digest {
			return fmt.Errorf("the saved goal uses a different oracle pin; select its milestones again")
		}
		if focus != "" && state.Focus != focus {
			state.Focus = focus
			state.PlannerNotes = nil
		}
	}
	opts.plannerNotes = &state.PlannerNotes
	state.RunID = opts.workRunID
	state.Run = nil
	var savedDiscovery *GoalState
	launchPlanner := cmp.Or(opts.Planner, "react")
	launchEffort := opts.Effort
	if command == "work" {
		state.Run = &WorkRun{Started: time.Now(), Planner: launchPlanner, ReviewPlanner: cmp.Or(opts.ReviewPlanner, "react"),
			Model: opts.Model, Local: opts.NoModel, Effort: launchEffort}
		opts.workRun = state.Run
		savedDiscovery, err = ReadGoal(m)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	checkpoint := func(status, detail string, blocker *GoalBlocker) error {
		state.Status, state.Detail, state.Blocker = status, detail, blocker
		if status != "waiting" {
			state.NextRetry = nil
		}
		if err := saveGoal(m, state); err != nil {
			return err
		}
		fmt.Fprint(opts.Out, state.Render())
		opts.report(status, "%s", detail)
		return nil
	}
	defer func() {
		if runErr != nil && (state.Status == "running" || state.Status == "waiting") {
			blocker := state.Blocker
			if blocker == nil {
				blocker = &GoalBlocker{
					Phase: "goal", Milestones: state.Milestones, OracleDigest: pin.Digest, Progress: "docs/history/progress.jsonl",
				}
			}
			blocker.Diagnostics = append(blocker.Diagnostics, runErr.Error())
			runErr = errors.Join(runErr, checkpoint("paused", "Address the blocker to continue. "+resume, blocker))
		}
	}()
	repaired := map[string]bool{}
	deferred := map[string]string{}
	dependencies := map[string]string{}
	// A nonempty value identifies the adapter version blocking a scope.
	// Empty values are other failures and must retain their timed retry.
	discoveryStalled := map[string]string{}
	discoveryTried := map[string]bool{}
	discoveryDrained := map[string]bool{}
	discoveryCursor := 0
	acceptanceVerified := false
	retryableDeferred := false
	retryDelay := opts.workRetryDelay
	generated := false
	steering := workSteeringState{}
	planLoaded := false
	localWork := opts.NoModel || command == "work" && roadmap && executableProject(m) && !synthesisModel(opts)
	autoPlan := !localWork && roadmap && m.Goal != nil && m.Goal.ReviewWhenBlocked
	autoReview := autoPlan && rounds == 0
	planVersion := ""
	// An automatic review borrows idle time after acceptance. Unlike an
	// explicit discovery-only command it must yield to new probe support.
	reviewBlockedAt := ""
	executables := synthesisWatch{enabled: command == "work" && roadmap && rounds == 0 && executableProject(m)}
	standalone := executableWatch{enabled: command == "work" && roadmap && CanQueueExecutable(m)}
	var verifiedRows []gate.MilestoneStatus
	var previousSelection []gate.MilestoneStatus
	probesChanged := func(support string) (bool, error) {
		next, err := readWorkSteering(m, state)
		return next.Revision != steering.Revision || executables.changed(m, steering) || steering.Mode != WorkDiscover && standalone.pending(m, pin) || support != "" && support != adapterSupportVersion(m) ||
			rounds == 0 && updatedAdapterSupport(m) != m, err
	}
	// Project inspection commands can fail while their code is being
	// updated. Keep the last saved plan until a complete scan succeeds.
	retryProbeQuery := func(cause error, support string) error {
		opts.diagnostic("", "Could not refresh discovery plan: %s", clipTraceText(redactTraceText(cause.Error()), 1024))
		when := time.Now().Add(retryDelay)
		state.NextRetry = &when
		if err := checkpoint("waiting", "Oracle probe inspection failed. Retrying automatically in "+retryDelay.String()+".", nil); err != nil {
			return err
		}
		if err := waitForWorkRetry(ctx, retryDelay, func() (bool, error) {
			return probesChanged(support)
		}); err != nil && ctx.Err() == nil {
			return err
		}
		retryDelay = min(retryDelay*2, maxWorkRetryDelay)
		return nil
	}
	refreshSteering := func() (bool, error) {
		if opts.workRunID == "" {
			return false, nil
		}
		latest, err := readWorkSteering(m, state)
		if err != nil || latest.Revision == steering.Revision {
			return false, err
		}
		steering = latest
		opts.Planner = cmp.Or(latest.Planner, launchPlanner)
		opts.Effort = cmp.Or(latest.Effort, launchEffort)
		state.Run.Effort = opts.Effort
		// The executable queue reads the review override from the same
		// journal. Keep its launch option intact for a later reset.
		state.Run.Planner = opts.Planner
		state.Run.ReviewPlanner = cmp.Or(latest.ReviewPlanner, opts.ReviewPlanner, "react")
		planVersion = ""
		changed := latest.Revision != state.SteeringRevision
		if changed {
			clear(discoveryTried)
			clear(state.DiscoveryFailures)
			state.PlannerNotes = nil
		}
		state.SteeringRevision = latest.Revision
		clear(deferred)
		clear(dependencies)
		clear(repaired)
		clear(discoveryStalled)
		clear(discoveryDrained)
		retryableDeferred = false
		retryDelay = opts.workRetryDelay
		if changed {
			opts.report("steer", "Applied steering revision %d: %s", latest.Revision, latest.summary())
		} else {
			// Restore the saved settings without counting an old journal
			// entry as a new human intervention in this run.
			opts.report("resume", "Restored steering revision %d: %s", latest.Revision, latest.summary())
		}
		return true, nil
	}
	// A finished source index is not the end of continuous implementation.
	// Do one focused review, then yield to the normal scheduler so newly
	// measurable decisions, compiler changes and steering take precedence.
	continueWork := func(detail, support string, blocker *GoalBlocker) error {
		// Verification or a source review may have taken place since the
		// round began. Rebuild the queue before starting another model call.
		if changed, err := refreshSteering(); err != nil || changed {
			return err
		}
		// Progress on an independent command cannot satisfy an
		// outstanding roadmap check. Preserve it across interrupts too.
		state.Blocker = blocker
		advanced, err := executables.advanceReview(ctx, state)
		if errors.Is(err, errSteeringChanged) {
			return nil
		}
		if ctx.Err() != nil {
			// The outer loop records the interrupted checkpoint.
			return nil
		}
		if err != nil {
			return err
		}
		if advanced {
			retryDelay = opts.workRetryDelay
		} else {
			when := time.Now().Add(retryDelay)
			state.NextRetry = &when
			if err := checkpoint("waiting", executables.retryMessage(detail, retryDelay), blocker); err != nil {
				return err
			}
			if err := waitForWorkRetry(ctx, retryDelay, func() (bool, error) {
				return probesChanged(support)
			}); err != nil && ctx.Err() == nil {
				return err
			}
			executables.afterWait(localWork && blocker == nil && support == "")
			retryDelay = min(2*retryDelay, maxWorkRetryDelay)
		}
		state.NextRetry = nil
		reviewBlockedAt, planVersion = "", ""
		clear(discoveryStalled)
		clear(discoveryTried)
		clear(discoveryDrained)
		return nil
	}
	for cycle := 0; ; cycle++ {
		// Keep full transcripts for each model operation, but release
		// DSPi's process-wide copies between work rounds.
		dspi.ClearGlobalHistory()
		if err := ctx.Err(); err != nil {
			return checkpoint("paused", "Interrupted. "+resume, state.Blocker)
		}
		if command == "work" && rounds == 0 {
			// The code view can share the original manifest. Only replace
			// this worker's pointer, and only at a checkpoint.
			if next := updatedAdapterSupport(m); next != m {
				m = next
				retryDelay = opts.workRetryDelay
				opts.report("plan", "Reloaded probe support files from %s", manifest.FileName)
			}
		}
		// Snapshot before the read. An edit made during a pass must be
		// visible at the next checkpoint, even if that pass publishes.
		if executables.enabled {
			executables.roadmap = roadmapRevision(m)
		}
		selected, roadmapReport, err := goalMilestones(m, state.Milestones, false)
		if err != nil {
			return err
		}
		digest, err := requirementsDigest(selected, m.TargetNames())
		if err != nil {
			return err
		}
		followCommands := executables.enabled && focus == "" && m.Synthesis.Driver != nil
		var addedChecks []string
		if state.Requirements == "" {
			state.Requirements = digest
		} else if state.Requirements != digest {
			if followCommands {
				addedChecks, err = addedCommandChecks(previousSelection, selected, m.TargetNames(), state.Requirements)
				if err != nil {
					return err
				}
			}
			if len(addedChecks) == 0 {
				return checkpoint("paused", "The milestone requirements changed. Select the milestones again to accept the new scope.", nil)
			}
			state.SteeringOrigin = steeringScope(state)
			state.Requirements = digest
			opts.report("roadmap", "Added executable checks at checkpoint: %s", strings.Join(addedChecks, ", "))
		}
		if savedDiscovery != nil {
			if state.Roadmap && savedDiscovery.Roadmap && savedDiscovery.OracleDigest == state.OracleDigest && savedDiscovery.Requirements == digest {
				state.SteeringOrigin = savedDiscovery.SteeringOrigin
			}
			if savedDiscovery.OracleDigest == state.OracleDigest && savedDiscovery.Requirements == digest && savedDiscovery.Focus == state.Focus {
				state.DiscoveryFailures = savedDiscovery.DiscoveryFailures
				state.PlannerNotes = savedDiscovery.PlannerNotes
				state.SteeringRevision = savedDiscovery.SteeringRevision
				for symbol, failure := range state.DiscoveryFailures {
					// Older workers exhausted designs on transient build errors.
					if failure.Design && oracle.IsGoCacheFailure(failure.Reason) {
						delete(state.DiscoveryFailures, symbol)
						opts.report("retry", "Rechecking %s after a previous Go build cache failure", symbol)
						continue
					}
					opts.adapterFeedback[symbol] = failure.Reason
				}
			}
			savedDiscovery = nil
		}
		if followCommands {
			// The old requirements were checked above. Only append new
			// executable milestones. Never change an explicit selection.
			extended, added, err := extendCommandRoadmap(state, selected, roadmapReport.Milestones, m.TargetNames())
			if err != nil {
				return err
			}
			if len(added) > 0 {
				selected = extended
				opts.report("roadmap", "Added executable milestone(s) at checkpoint: %s", strings.Join(added, ", "))
			}
			if len(added)+len(addedChecks) > 0 {
				acceptanceVerified, planLoaded, executables.seen = false, false, ""
				reviewBlockedAt = ""
			}
			previousSelection = selected
			opts.roadmapCommands = roadmapCommands(selected)
		}
		for _, row := range selected {
			for _, symbol := range row.Discovered {
				if !state.DiscoveryFailures[symbol.ID].Extension {
					delete(state.DiscoveryFailures, symbol.ID)
				}
			}
		}
		var supportVersion, designVersion string
		opts.designFailures = state.DiscoveryFailures
		for symbol, failure := range state.DiscoveryFailures {
			if failure.SupportVersion == "" {
				continue
			}
			if supportVersion == "" {
				supportVersion = adapterSupportVersion(m)
			}
			version := supportVersion
			if failure.Design {
				// Installing an unrelated registry entry doesn't change the
				// compiler or justify another pair of model calls.
				if designVersion == "" {
					designVersion = adapterVersion(m, false)
				}
				version = designVersion
			}
			if failure.SupportVersion != version {
				delete(state.DiscoveryFailures, symbol)
				delete(discoveryTried, symbol)
				delete(opts.adapterFeedback, symbol)
				clear(discoveryStalled)
				opts.report("discovery", "Retrying %s after probe support changed", symbol)
			}
		}
		if opts.StartDiscover && command == "work" {
			opts.StartDiscover = false
			state.Status, state.Detail = "running", "Starting discovery."
			if err := saveGoal(m, state); err != nil {
				return err
			}
			paused := false
			if err := SteerWork(m, WorkSteering{Mode: WorkDiscover, Paused: &paused}); err != nil {
				return err
			}
		}
		if changed, err := refreshSteering(); err != nil {
			return err
		} else if changed {
			reviewBlockedAt = ""
		}
		if steering.Paused {
			return checkpoint("paused", "Work paused by steering. Send work steer --resume, then rerun the same work command.", state.Blocker)
		}
		if steering.Mode != WorkDiscover {
			if err := standalone.advance(ctx, m, pin, opts); err != nil {
				if errors.Is(err, ErrMeasurementDeclined) || ctx.Err() != nil {
					return checkpoint("paused", "Executable measurement paused. "+resume, state.Blocker)
				}
				opts.report("blocked", "Executable milestone: %s. Continuing library work", clipTraceText(redactTraceText(err.Error()), 512))
			}
		}
		if executables.changed(m, steering) {
			state.Status, state.Detail, state.NextRetry = "running", "Checking executable interfaces.", nil
			if err := executables.advance(ctx, m, pin, opts, state, steering, steps); err != nil {
				if errors.Is(err, errSteeringChanged) {
					cycle--
					continue
				}
				if ctx.Err() != nil {
					return checkpoint("paused", "Interrupted during synthesis. "+resume, state.Blocker)
				}
				return err
			}
			planLoaded = false
			reviewBlockedAt = ""
			// Publication can change the contract, so refresh before using
			// any of the roadmap decisions captured above.
			cycle--
			continue
		}
		if localWork && steering.Mode == WorkDiscover {
			// Index and plan locally. A source review needs an enabled
			// model. Wait for new inputs or a change to implementation mode.
			plan, err := buildDiscoveryPlan(ctx, m, opts, selected, pin.Digest)
			if ctx.Err() != nil {
				return checkpoint("paused", "Discovery interrupted. "+resume, nil)
			}
			if err != nil {
				return err
			}
			detail := plan.Summary() + ". DSPi review disabled. Use /implement for checked paths or restart with --model to review source."
			if rounds > 0 {
				return checkpoint("paused", detail, nil)
			}
			if err := checkpoint("waiting", detail, nil); err != nil {
				return err
			}
			support := adapterSupportVersion(m)
			if err := waitForDiscoveryChange(ctx, func() (bool, error) { return probesChanged(support) }); err != nil && ctx.Err() == nil {
				return err
			}
			cycle--
			continue
		}
		if steering.Mode == WorkDiscover || reviewBlockedAt != "" {
			// Both steering and a registry edit can wake an idle review.
			// Refresh eligibility before resuming implementation in either case.
			planVersion = ""
			automatic := reviewBlockedAt != ""
			support := adapterSupportVersion(m)
			if automatic && support != reviewBlockedAt {
				reviewBlockedAt = ""
				clear(discoveryStalled)
				clear(discoveryTried)
				clear(discoveryDrained)
				cycle--
				continue
			}
			// Check before the gate, repair hooks or any extraction. A planning
			// pass consumes no implementation rounds, even after a restart.
			opts.report("discover", "Inspecting the pinned oracle without implementing behaviors")
			if err := checkOraclePin(m, pin); err != nil {
				return err
			}
			scan := opts
			scan.discoverySkip = steering.Deferred
			plan, err := buildDiscoveryPlan(ctx, m, scan, selected, pin.Digest)
			if ctx.Err() != nil {
				return checkpoint("paused", "Discovery interrupted. "+resume, nil)
			}
			if rounds == 0 && errors.Is(err, errProbeQuery) {
				if err := retryProbeQuery(err, support); err != nil {
					return err
				}
				cycle--
				continue
			}
			if err != nil {
				return fmt.Errorf("discover oracle behaviors: %w", err)
			}
			opts.discoveryPlan, planLoaded = plan, true
			opts.report("discover", "%s. Saved docs/DISCOVERY-PLAN.md", plan.Summary())
			state.Status, state.Detail, state.Blocker, state.NextRetry = "running", "Exploring oracle decisions without implementation.", nil, nil
			if err := saveGoal(m, state); err != nil {
				return err
			}
			updated := func() (bool, error) {
				return probesChanged(support)
			}
			review, reviewErr := explore(ctx, m, opts, reviewRequest{
				rows: selected, roadmap: roadmap, focus: strings.TrimSpace(state.Focus + "\n" + steering.Guidance),
				limit: rounds, changed: updated,
			})
			if ctx.Err() != nil {
				return checkpoint("paused", "Exploration interrupted. "+resume, nil)
			}
			if reviewErr != nil && !errors.Is(reviewErr, errExploring) {
				return reviewErr
			}
			changed, err := updated()
			if err != nil {
				return err
			}
			if changed {
				retryDelay = opts.workRetryDelay
				cycle--
				continue
			}
			var detail string
			switch {
			case review != nil && review.State == "complete":
				detail = plan.reviewComplete(automatic)
				if automatic {
					detail = executables.waiting(detail)
				}
			case automatic:
				detail = "Waiting for probe support while reviewing remaining oracle locations."
			case review == nil:
				detail = "Discovery only. Following the active exploration. Use /implement to start implementation."
			default:
				detail = "Discovery only. Source or focused reviews remain."
			}
			if rounds > 0 {
				return checkpoint("paused", detail+" "+resume, nil)
			}
			if review == nil || review.State != "complete" {
				when := time.Now().Add(retryDelay)
				state.NextRetry = &when
				if err := checkpoint("waiting", detail+" Checking again in "+retryDelay.String()+".", nil); err != nil {
					return err
				}
				if err := waitForWorkRetry(ctx, retryDelay, updated); err != nil && ctx.Err() == nil {
					return err
				}
				retryDelay = min(retryDelay*2, maxWorkRetryDelay)
				cycle--
				continue
			}
			if automatic {
				if err := continueWork(detail, support, nil); err != nil {
					return err
				}
				cycle--
				continue
			}
			if err := checkpoint("waiting", detail, nil); err != nil {
				return err
			}
			if err := waitForDiscoveryChange(ctx, updated); err != nil {
				if ctx.Err() != nil {
					return checkpoint("paused", "Interrupted. "+resume, nil)
				}
				return err
			}
			reviewBlockedAt = ""
			retryDelay = opts.workRetryDelay
			clear(discoveryStalled)
			clear(discoveryTried)
			clear(discoveryDrained)
			cycle--
			continue
		}
		if !planLoaded && command == "work" {
			planLoaded = true
			plan, err := ReadDiscoveryPlan(m, roadmapReport.Milestones)
			if symbolScope(selected) && UsesInventoryRoadmap(m) {
				// A function roadmap is already scoped by the project. Inspect
				// it before selecting work, even on a fresh code session.
				scan := opts
				scan.discoverySkip = steering.Deferred
				plan, err = buildDiscoveryPlan(ctx, m, scan, selected, pin.Digest)
				if err == nil {
					opts.discoveryPlan = plan
					opts.report("discover", "%s. Saved docs/DISCOVERY-PLAN.md", plan.Summary())
				} else {
					opts.report("discover", "Cannot index roadmap functions: %v", err)
				}
			} else if err != nil {
				opts.report("plan", "Ignoring saved discovery proposal: %v", err)
			} else if plan != nil {
				opts.discoveryPlan = plan
				opts.report("plan", "Using saved discovery proposal. %s", plan.Summary())
			}
		}
		blocker := &GoalBlocker{
			Milestones: state.Milestones, OracleDigest: pin.Digest,
			Progress:     "docs/history/progress.jsonl",
			Dependencies: maps.Clone(dependencies),
		}
		open := openGoalSymbols(selected)
		allowed := slices.DeleteFunc(slices.Clone(open), func(symbol string) bool { return steering.Deferred[symbol] })
		if len(open) > 0 && len(allowed) == 0 {
			blocker.Phase, blocker.Symbols = "learn", open
			return checkpoint("paused", "All remaining oracle symbols are deferred by steering.", blocker)
		}
		eligible := slices.DeleteFunc(slices.Clone(allowed), func(symbol string) bool {
			return dependencies[symbol] != "" || deferred[symbol] != ""
		})
		preferred := slices.DeleteFunc(slices.Clone(steering.Prefer), func(symbol string) bool {
			return !slices.Contains(eligible, symbol)
		})
		if len(preferred) > 0 {
			eligible = preferred
		}
		var afterAcceptance []gate.MilestoneStatus
		if len(open) == 0 && goalReady(selected) {
			if roadmap && command == "work" && !localWork {
				for _, row := range selected {
					if row.Discovery != nil && row.Discovery.AfterAcceptance {
						afterAcceptance = append(afterAcceptance, row)
					}
				}
			}
			if !acceptanceVerified {
				opts.report("verify", "Checking the selected milestones against the current project gate")
				verified, report, err := goalMilestones(m, state.Milestones, true)
				if err != nil {
					return err
				}
				acceptanceVerified = report.Verification == "passed" && goalVerified(verified)
				verifiedRows = verified
				if !acceptanceVerified {
					blocker.Phase, blocker.Diagnostics = "verify", report.Problems
				} else if len(afterAcceptance) > 0 {
					opts.report("discovery", "Roadmap acceptance passed. Continuing with oracle discovery")
				}
			}
			if acceptanceVerified {
				if len(afterAcceptance) == 0 {
					options, optionErr := standalone.advanceOptions(ctx, m, pin, opts, verifiedRows, state)
					if optionErr != nil || options.Pending() > 0 {
						blocker.Phase, blocker.Proposal = "options", "docs/DISCOVERY-PLAN.md"
						blocker.Milestones = standalone.pendingGroups
						detail := "Library milestones passed."
						if options.Total > 0 {
							detail += " " + options.Summary() + "."
						}
						if optionErr != nil {
							if ctx.Err() != nil {
								return checkpoint("paused", "Executable measurement interrupted. "+resume, blocker)
							}
							blocker.Diagnostics = []string{clipTraceText(redactTraceText(optionErr.Error()), 512)}
							if errors.Is(optionErr, ErrMeasurementDeclined) {
								return checkpoint("paused", detail+" Measurement declined. Use /measurement in code to reconsider.", blocker)
							}
							if errors.Is(optionErr, errMeasurementApprovalRequired) {
								return checkpoint("paused", detail+" Open code to review executable measurement.", blocker)
							}
							return checkpoint("paused", detail+" Option checks could not finish. See the diagnostic below.", blocker)
						}
						detail += " Inspect /plan GROUP for missing probes and host capabilities."
						if rounds > 0 {
							return checkpoint("paused", detail, blocker)
						}
						if err := continueWork(detail, adapterSupportVersion(m), blocker); err != nil {
							return err
						}
						cycle--
						continue
					}
					if executables.enabled && (autoReview || executables.incomplete()) {
						if err := continueWork("Roadmap verified.", "", nil); err != nil {
							return err
						}
						cycle--
						continue
					}
					detail := "The selected milestones passed the current project gate."
					if state.Roadmap {
						detail = "All roadmap milestones passed the current project gate."
					}
					return checkpoint("complete", detail, nil)
				}
				blocker.Phase = "discovery"
			}
		} else {
			acceptanceVerified = false
			clear(discoveryDrained)
		}
		if opts.NoModel && opts.discoveryPlan != nil && opts.discoveryPlan.Declared && command == "work" && len(eligible) > 0 && (rounds == 0 || cycle < rounds) {
			state.Status, state.Detail, state.NextRetry = "running", "Checking saved drafts against the current fixtures.", nil
			if err := saveGoal(m, state); err != nil {
				return err
			}
			saved, err := tryPriorHelpers(ctx, m, opts, eligible)
			if ctx.Err() != nil {
				return checkpoint("paused", "Interrupted. "+resume, state.Blocker)
			}
			if err != nil {
				return err
			}
			if saved {
				planLoaded = false
				cycle--
				continue
			}
		}
		if localWork && len(eligible) > 0 {
			blocker.Phase, blocker.Symbols = "learn", open
			detail := "Local synthesis drained. Enable a DSPi model to learn the remaining roadmap symbols."
			if best := opts.discoveryPlan.draftSummary(m, eligible); best != "" {
				detail = best + " Enable a DSPi model to continue repair."
			}
			blocker.Diagnostics = []string{detail}
			if executables.enabled {
				if err := continueWork(detail, adapterSupportVersion(m), blocker); err != nil {
					return err
				}
				cycle--
				continue
			}
			return checkpoint("paused", detail, blocker)
		}
		if rounds > 0 && cycle == rounds {
			stateBlocker := state.Blocker
			if blocker.Phase != "" {
				stateBlocker = blocker
			}
			return checkpoint("paused", "Work-round limit reached. "+resume, stateBlocker)
		}
		state.Rounds++
		if state.Run != nil {
			state.Run.Rounds = cycle + 1
		}
		state.Status, state.Detail, state.Blocker, state.NextRetry = "running", "Working on the selected milestones.", nil, nil
		if blocker.Phase == "discovery" {
			state.Detail = "Roadmap acceptance passed. Discovering more oracle behaviors."
		}
		if len(dependencies) > 0 {
			savedBlocker := *blocker
			savedBlocker.Phase, savedBlocker.Symbols = "learn", open
			state.Blocker = &savedBlocker
		}
		if err := saveGoal(m, state); err != nil {
			return err
		}
		round := fmt.Sprint(cycle + 1)
		if rounds > 0 {
			round += fmt.Sprintf(" of %d", rounds)
		}
		fmt.Fprintf(opts.Out, "\nGoal work round %s\n", round)
		opts.report("round", "Starting work round %s", round)

		stalled, providerUnavailable, planUnusable, modelBlocked := false, false, false, false
		switch {
		case blocker.Phase == "verify":
			// A process can stop between linking the measured cases and
			// installing the binding. The gate cannot pass until that exact
			// discovery resumes, even if the original roadmap is ready.
			if id, symbol := interruptedDiscovery(m, pin.Digest, afterAcceptance, steering); symbol != "" {
				work := opts
				work.FromPlan, work.discoveryMilestone = true, id
				work.reportStep("measure", symbol, 0, 0, "Resuming interrupted discovery of %s from saved oracle fixtures", symbol)
				err := Expand(ctx, m, work, 1)
				if ctx.Err() != nil {
					return checkpoint("paused", "Interrupted. "+resume, blocker)
				}
				if err == nil {
					retryDelay = opts.workRetryDelay
					continue
				}
				blocker.Diagnostics = append(blocker.Diagnostics, err.Error())
				providerUnavailable = transientModelError(err)
			}
			if !generated && slices.ContainsFunc(blocker.Diagnostics, func(problem string) bool {
				return strings.HasPrefix(problem, "compile --check — ")
			}) {
				generated = true
				bundle, _, err := gate.LoadIR(m, false)
				if err == nil {
					fmt.Fprintln(opts.Out, "Regenerating packages to repair compiler drift.")
					opts.report("compile", "Regenerating stale compiler output")
					_, err = gate.Compile(m, bundle, gate.Options{})
				}
				if err == nil {
					retryDelay = opts.workRetryDelay
					continue
				}
				blocker.Diagnostics = append(blocker.Diagnostics, "compile — "+err.Error())
			}
		case len(eligible) > 0:
			work := opts
			work.goalSymbols = eligible
			if state.Run != nil {
				state.Run.improvedDraft = ""
			}
			work.steeringGuidance = steering.Guidance
			attempted, err := advance(ctx, m, work, state.Focus, 1, steps)
			if ctx.Err() != nil {
				return checkpoint("paused", "Interrupted. "+resume, state.Blocker)
			}
			next, _, readErr := goalMilestones(m, state.Milestones, false)
			if readErr != nil {
				return readErr
			}
			remaining := openGoalSymbols(next)
			if (err == nil || len(attempted) > 0) && len(remaining) < len(open) {
				clear(deferred)
				retryableDeferred = false
				retryDelay = opts.workRetryDelay
				continue
			}
			blocker.Phase = "learn"
			blocker.Symbols = remaining
			reason := "No new IR binding was verified. Review the proposal for the required inventory or probe adapter."
			if err != nil {
				reason = err.Error()
				providerUnavailable = transientModelError(err)
				planUnusable = len(attempted) == 0 && errors.Is(err, errPlanResponse)
				modelBlocked = modelConfigurationError(err)
			}
			if len(attempted) > 0 {
				proposal, readErr := loadProposal(m, pin.Digest)
				if readErr == nil && slices.ContainsFunc(proposal.Candidates, func(candidate milestoneCandidate) bool {
					return slices.Contains(attempted, candidate.Symbol)
				}) {
					blocker.Proposal = "docs/NEXT-MILESTONE.md"
				}
			}
			deferAttempt := command == "work" && len(attempted) > 0 && !modelConfigurationError(err)
			if deferAttempt {
				var capability *adapterCapabilityError
				missingCapability := errors.As(err, &capability)
				retryableDeferred = retryableDeferred || (err != nil && !missingCapability)
				for _, symbol := range attempted {
					if slices.Contains(remaining, symbol) {
						if missingCapability {
							dependencies[symbol] = capability.Error()
							blocker.Dependencies[symbol] = capability.Error()
							opts.diagnostic(symbol, "%s blocked: %s", symbol, capability)
							continue
						}
						deferred[symbol] = reason
						if state.Run != nil && state.Run.improvedDraft == symbol && !providerUnavailable && !modelBlocked {
							opts.reportStep("repair", symbol, 0, 0, "Saved a better draft. @%s is still unverified", FuncNameFor(symbol))
						} else {
							opts.reportStep("defer", symbol, 0, 0, "%s stalled: %s", symbol, reason)
						}
					}
				}
			} else {
				blocker.Diagnostics = append(blocker.Diagnostics, reason)
				if err != nil {
					opts.diagnostic("", "%s", reason)
				}
			}
			pending := 0
			for _, symbol := range remaining {
				if steering.Deferred[symbol] || dependencies[symbol] != "" {
					continue
				}
				if diagnostic, ok := deferred[symbol]; ok {
					blocker.Diagnostics = append(blocker.Diagnostics, fmt.Sprintf("%s — %s", symbol, diagnostic))
				} else {
					pending++
				}
			}
			if deferAttempt {
				if pending > 0 {
					state.Blocker = blocker
					if err := saveGoal(m, state); err != nil {
						return err
					}
					opts.report("round", "Continuing with %d other pending behavior(s)", pending)
					continue
				}
				stalled = true
			}
		case len(open) > 0:
			blocker.Phase, blocker.Symbols = "learn", open
		case blocker.Phase == "discovery":
			// Post-acceptance discovery has no project repair hook to dispatch.
		default:
			blocker.Phase = "acceptance"
			blocker.Diagnostics = pendingGoalChecks(selected)
		}

		changed, err := refreshSteering()
		if err != nil {
			return err
		}
		if steering.Paused {
			return checkpoint("paused", "Work paused by steering. Send work steer --resume, then rerun the same work command.", blocker)
		}
		if changed {
			state.Blocker = blocker
			continue
		}
		// Only the executable queue can earn these receipts. Calling a
		// generic project repair hook would pause a healthy idle worker
		// or spend model calls retrying an unchanged rejection.
		if executables.enabled && blocker.Phase == "acceptance" && len(open) == 0 && onlyPendingCommands(selected) {
			if err := continueWork("Command acceptance is still pending.", "", blocker); err != nil {
				return err
			}
			continue
		}
		hasRepair := blocker.Phase != "discovery" && m.Goal != nil && m.Goal.Repair != nil
		repair := *blocker
		repair.Symbols = slices.DeleteFunc(slices.Clone(blocker.Symbols), func(symbol string) bool { return steering.Deferred[symbol] })
		repair.Guidance = steering.Guidance
		for _, symbol := range open {
			if steering.Deferred[symbol] {
				repair.Deferred = append(repair.Deferred, symbol)
			}
		}
		if hasRepair && len(blocker.Symbols) > 0 && len(repair.Symbols) == 0 {
			return checkpoint("paused", "All behaviors that need project repair are deferred by steering.", blocker)
		}
		key := blocker.Phase + "\n" + strings.Join(blocker.Symbols, "\n") + "\n" + strings.Join(blocker.Diagnostics, "\n")
		for _, symbol := range blocker.Symbols {
			key += "\n" + blocker.Dependencies[symbol]
		}
		var discovery []gate.MilestoneStatus
		if blocker.Phase == "discovery" {
			discovery = afterAcceptance
		} else if !localWork && command == "work" && !modelBlocked && (blocker.Phase == "acceptance" || blocker.Phase == "learn" && (stalled || len(eligible) == 0)) {
			for _, row := range selected {
				if row.Discovery != nil && slices.ContainsFunc(row.Checks, func(check gate.MilestoneCheckStatus) bool {
					return !check.Recorded
				}) {
					discovery = append(discovery, row)
				}
			}
		}
		discoveryExhausted := false
		blockedVersion := ""
		discoveryRetry := time.Time{}
		if len(discovery) > 0 && (!hasRepair || repaired[key]) && !providerUnavailable {
			if autoPlan && len(afterAcceptance) > 0 {
				// Inventory new behaviors before learning them. Once bound they
				// no longer appear in the shortlist and a later scan would miss
				// them in the milestone totals. This local preflight also runs
				// with a round limit. Only continuous work starts extra reviews.
				if version := adapterVersion(m, false); version != planVersion {
					supportVersion = adapterSupportVersion(m)
					clear(discoveryDrained)
					clear(discoveryStalled)
					opts.report("plan", "Refreshing proposed IR milestones against current probe support")
					scan := opts
					scan.discoverySkip = steering.Deferred
					plan, err := buildDiscoveryPlan(ctx, m, scan, selected, pin.Digest)
					if ctx.Err() != nil {
						return checkpoint("paused", "Interrupted. "+resume, blocker)
					}
					if rounds == 0 && errors.Is(err, errProbeQuery) {
						if err := retryProbeQuery(err, supportVersion); err != nil {
							return err
						}
						continue
					}
					if err != nil {
						opts.diagnostic("", "Could not refresh discovery plan: %v. Continuing with live preflight.", err)
					} else {
						planVersion = version
						opts.discoveryPlan = plan
						opts.report("plan", "Updated discovery plan. %s", plan.Summary())
					}
				}
			}
			// Exhaust ordinary work and extensions across all scopes before
			// asking the model to design a new adapter.
			var designs []gate.MilestoneStatus
			for i := 0; i < len(discovery)+len(designs); i++ {
				designPass := i >= len(discovery)
				var row gate.MilestoneStatus
				if designPass {
					row = designs[i-len(discovery)]
				} else {
					row = discovery[discoveryCursor%len(discovery)]
					discoveryCursor++
				}
				if _, stalled := discoveryStalled[row.ID]; stalled || discoveryDrained[row.ID] {
					continue
				}
				work := opts
				work.discovery = row.Discovery
				work.designPass = designPass
				work.discoveryMilestone = row.ID
				work.discoveryPrefer = steering.Prefer
				work.discoverySkip = maps.Clone(discoveryTried)
				now := time.Now()
				for symbol, failure := range state.DiscoveryFailures {
					if failure.Design {
						continue
					}
					if failure.SupportVersion != "" {
						work.discoverySkip[symbol] = true
					} else if failure.RetryAt.After(now) {
						work.discoverySkip[symbol] = true
						if discoveryRetry.IsZero() || failure.RetryAt.Before(discoveryRetry) {
							discoveryRetry = failure.RetryAt
						}
					}
				}
				for symbol := range steering.Deferred {
					work.discoverySkip[symbol] = true
				}
				for _, symbol := range open {
					work.discoverySkip[symbol] = true
				}
				work.steeringGuidance = steering.Guidance
				work.consumePrepared = blocker.Phase == "discovery" && strings.TrimSpace(state.Focus) == ""
				focus := strings.TrimSpace(strings.Join([]string{state.Focus, row.Discovery.Focus}, "\n"))
				op := *blocker
				op.Phase = "discovery"
				op.Diagnostics = append(slices.Clone(blocker.Diagnostics), "Discovering oracle behavior for "+row.ID)
				state.Blocker = &op
				if err := saveGoal(m, state); err != nil {
					return err
				}
				if designPass {
					work.report("discovery", "No prepared work remains. Checking probe designs for %s", row.ID)
				} else {
					work.report("discovery", "Finding the next oracle behavior for %s", row.ID)
				}
				if autoReview && len(afterAcceptance) != 0 && supportVersion == "" {
					// A probe installed during preflight must wake the review
					// immediately, even if the shortlist came back empty.
					supportVersion = adapterSupportVersion(m)
				}
				symbols, extension, err := advanceDiscovery(ctx, m, work, focus, steps, pin, row, len(afterAcceptance) != 0)
				if !designPass && len(afterAcceptance) > 0 && errors.Is(err, errDesignPending) {
					designs = append(designs, row)
					continue
				}
				if extension != nil && err == nil {
					delete(state.DiscoveryFailures, extension.symbol.ID)
				}
				if ctx.Err() != nil {
					return checkpoint("paused", "Interrupted. "+resume, state.Blocker)
				}
				if len(afterAcceptance) > 0 && errors.Is(err, errDiscoveryExhausted) {
					discoveryDrained[row.ID] = true
					opts.report("discovery", "No eligible probes remain for %s", row.ID)
					continue
				}
				if err == nil && len(symbols) == 0 {
					if extension == nil {
						opts.report("discovery", "Verified a new IR binding for %s", row.ID)
					} else {
						opts.report("discovery", "Expanded verified fixture coverage for %s", row.ID)
					}
					delete(repaired, key)
					clear(deferred)
					clear(dependencies)
					clear(discoveryStalled)
					retryableDeferred = false
					retryDelay = opts.workRetryDelay
					break
				}
				providerUnavailable = transientModelError(err)
				reason := "No new IR binding was verified"
				if err != nil {
					reason = err.Error()
				}
				opts.diagnostic(strings.Join(symbols, ", "), "Discovery for %s: %s", row.ID, reason)
				op.Symbols = symbols
				op.Diagnostics = append(op.Diagnostics, reason)
				if modelConfigurationError(err) || m.Oracle.Probe == nil || m.Oracle.Inventory == nil {
					return checkpoint("paused", "Discovery needs configuration. "+resume, &op)
				}
				blocker = &op
				if !providerUnavailable && len(symbols) > 0 {
					if state.DiscoveryFailures == nil {
						state.DiscoveryFailures = make(map[string]discoveryFailure)
					}
					var capability *adapterCapabilityError
					blockedOnSupport := errors.As(err, &capability)
					if blockedOnSupport && supportVersion == "" {
						supportVersion = adapterSupportVersion(m)
					}
					for _, symbol := range symbols {
						failure := state.DiscoveryFailures[symbol]
						failure.Design = blockedOnSupport && capability.designed
						if !failure.Design {
							discoveryTried[symbol] = true
						}
						failure.Attempts++
						failure.Extension = extension != nil
						failure.Reason = reason[:min(len(reason), 2048)]
						if blockedOnSupport {
							failure.SupportVersion = supportVersion
							if failure.Design {
								failure.SupportVersion = adapterVersion(m, false)
								planVersion = ""
							}
							failure.RetryAt = time.Time{}
						} else {
							failure.SupportVersion = ""
							cooldown := min(initialWorkRetryDelay<<min(max(failure.Attempts-1, 0), 4), maxWorkRetryDelay)
							failure.RetryAt = time.Now().Add(cooldown)
						}
						state.DiscoveryFailures[symbol] = failure
					}
					state.Blocker = blocker
					if err := saveGoal(m, state); err != nil {
						return err
					}
					opts.report("discovery", "Continuing discovery after deferring %s", strings.Join(symbols, ", "))
					break
				}
				discoveryStalled[row.ID] = ""
				if errors.Is(err, errDiscoveryCapabilities) {
					if supportVersion == "" {
						supportVersion = adapterSupportVersion(m)
					}
					discoveryStalled[row.ID] = supportVersion
					if len(designs) > 0 {
						continue
					}
				}
				break
			}
			if len(afterAcceptance) > 0 && !slices.ContainsFunc(afterAcceptance, func(row gate.MilestoneStatus) bool {
				return !discoveryDrained[row.ID]
			}) {
				if autoReview {
					// Fallback and review-only files can still contain unreviewed
					// decisions even when no executable candidate is eligible.
					opts.report("discover", "Probe queue empty. Checking for unreviewed oracle decisions before waiting")
					reviewBlockedAt = supportVersion
					continue
				}
				if executables.enabled && executables.incomplete() {
					if err := continueWork("No new oracle probes are ready.", supportVersion, nil); err != nil {
						return err
					}
					continue
				}
				return checkpoint("complete", "Roadmap acceptance passed and oracle discovery is exhausted.", nil)
			}
			discoveryExhausted = providerUnavailable || !slices.ContainsFunc(discovery, func(row gate.MilestoneStatus) bool {
				_, stalled := discoveryStalled[row.ID]
				return !stalled && !discoveryDrained[row.ID]
			})
			if !discoveryExhausted {
				continue
			}
			blockedVersion = blockedProbeVersion(discovery, discoveryDrained, discoveryStalled, state.DiscoveryFailures)
		}
		retry := command == "work" && (providerUnavailable || planUnusable || (stalled && retryableDeferred))
		if discoveryExhausted || retry && (providerUnavailable || planUnusable || !hasRepair || repaired[key]) {
			if rounds > 0 && cycle+1 >= rounds {
				return checkpoint("paused", "Work-round limit reached. "+resume, blocker)
			}
			if autoReview && len(afterAcceptance) != 0 && blockedVersion != "" &&
				discoveryRetry.IsZero() && !retryableDeferred && !providerUnavailable {
				opts.report("discover", "Remaining behaviors need adapters. Checking for unreviewed oracle decisions before waiting")
				reviewBlockedAt = blockedVersion
				continue
			}
			if autoReview && executables.enabled && discoveryExhausted && len(afterAcceptance) > 0 &&
				!providerUnavailable && !modelBlocked && !steering.PauseBeforeRepair {
				state.Blocker = blocker
				advanced, err := executables.advanceCapability(ctx, state, true)
				if ctx.Err() != nil || errors.Is(err, errSteeringChanged) {
					continue
				}
				if err != nil {
					return err
				}
				if advanced {
					retryDelay = opts.workRetryDelay
					continue
				}
			}
			// A strictly better, durable draft gives the next round new input.
			// Keep normal backoff on a plateau, model error or failed save.
			if stalled && retryableDeferred && !discoveryExhausted && !providerUnavailable && !planUnusable && !modelBlocked &&
				state.Run != nil && state.Run.improvedDraft != "" && deferred[state.Run.improvedDraft] != "" {
				clear(deferred)
				retryableDeferred = false
				retryDelay = opts.workRetryDelay
				opts.report("retry", "Continuing repair from the improved draft")
				continue
			}
			when := time.Now().Add(retryDelay)
			if discoveryExhausted && !providerUnavailable && discoveryRetry.After(when) {
				when = discoveryRetry
			}
			state.NextRetry = &when
			detail := fmt.Sprintf("No eligible discovery or learning work is ready. Retrying automatically in %s.", time.Until(when).Round(time.Second))
			if providerUnavailable {
				detail = fmt.Sprintf("The model provider is temporarily unavailable. Retrying automatically in %s.", retryDelay)
			} else if planUnusable {
				detail = fmt.Sprintf("The planner could not produce a usable proposal. Retrying automatically in %s.", retryDelay)
			} else if stalled && retryableDeferred {
				if best := opts.discoveryPlan.draftSummary(m, eligible); best != "" {
					detail = fmt.Sprintf("%s Retrying repair automatically in %s.", best, time.Until(when).Round(time.Second))
				}
			} else if blockedVersion != "" && discoveryRetry.IsZero() && !retryableDeferred {
				detail = fmt.Sprintf("Remaining oracle behaviors need adapter support. Watching for changes and checking again in %s.", time.Until(when).Round(time.Second))
			}
			if err := checkpoint("waiting", executables.waiting(detail), blocker); err != nil {
				return err
			}
			if err := waitForWorkRetry(ctx, time.Until(when), func() (bool, error) {
				return probesChanged(supportVersion)
			}); err != nil {
				if ctx.Err() != nil {
					return checkpoint("paused", "Interrupted. "+resume, blocker)
				}
				return err
			}
			clear(deferred)
			clear(discoveryStalled)
			clear(discoveryTried)
			retryableDeferred = false
			retryDelay = min(2*retryDelay, maxWorkRetryDelay)
			opts.report("retry", "Starting a new pass over pending behaviors")
			continue
		}
		// A missing manual report can outlive every runnable acceptance
		// check. Give the repair runner its normal attempt, then let
		// independent executable work proceed without crediting the check.
		canReviewWhilePending := executables.enabled && autoReview && blocker.Phase == "acceptance" && len(open) == 0 &&
			!steering.PauseBeforeRepair && !modelBlocked && !providerUnavailable && synthesisModel(opts) && executables.incomplete()
		if canReviewWhilePending && (!hasRepair || repaired[key]) {
			if err := continueWork("Roadmap acceptance is still pending.", "", blocker); err != nil {
				return err
			}
			continue
		}
		if !hasRepair {
			if len(blocker.Dependencies) > 0 && len(blocker.Diagnostics) == 0 {
				return checkpoint("paused", "The pending behaviors require project capabilities. "+resume, blocker)
			}
			if stalled {
				return checkpoint("paused", "Every remaining behavior stalled in this pass. "+resume, blocker)
			}
			return checkpoint("paused", "The next step needs project work. "+resume, blocker)
		}
		if repaired[key] {
			return checkpoint("paused", "The repair command did not resolve this blocker.", blocker)
		}
		if steering.PauseBeforeRepair {
			return checkpoint("paused", "Project repair paused by steering. Send work steer --allow-repair, then rerun the same work command.", blocker)
		}
		repaired[key] = true
		state.Blocker = blocker
		if err := saveGoal(m, state); err != nil {
			return err
		}
		fmt.Fprintf(opts.Out, "Running the configured repair command for %s.\n", blocker.Phase)
		opts.report("repair", "Running the project repair command for %s", blocker.Phase)
		noRunner, repairErr := repairGoal(ctx, m, opts.Out, &repair)
		if ctx.Err() != nil {
			return checkpoint("paused", "Interrupted. "+resume, blocker)
		}
		if blocker.Phase == "acceptance" {
			after, _, err := goalMilestones(m, state.Milestones, false)
			if err != nil {
				return err
			}
			remaining := pendingGoalChecks(after)
			passed := 0
			for _, check := range pendingAcceptanceChecks(selected) {
				if !slices.Contains(remaining, check) {
					passed++
					opts.report("acceptance", "Recorded evidence for %s", check)
				}
			}
			switch {
			case noRunner:
				opts.report("acceptance", "No configured runner applies to the pending acceptance checks")
			case passed == 0 && repairErr == nil:
				opts.report("acceptance", "Repair command recorded no new acceptance evidence")
			}
		}
		if repairErr != nil {
			err := repairErr
			blocker.Diagnostics = append(blocker.Diagnostics, err.Error())
			if len(discovery) > 0 && ctx.Err() == nil {
				opts.diagnostic("", "Project repair for %s: %v. Continuing with oracle discovery.", blocker.Phase, err)
				continue
			}
			return checkpoint("paused", "The configured repair command could not finish.", blocker)
		}
		reloaded, err := manifest.Load(m.Path(manifest.FileName))
		if err != nil {
			return err
		}
		m = reloaded
		if err := checkOraclePin(m, pin); err != nil {
			blocker.Diagnostics = append(blocker.Diagnostics, err.Error())
			return checkpoint("paused", "The pinned oracle changed during repair.", blocker)
		}
		if noRunner {
			if len(discovery) == 0 {
				if !canReviewWhilePending {
					return checkpoint("paused", "No configured repair runner applies to this blocker. "+resume, blocker)
				}
				opts.report("acceptance", "Leaving %d check(s) pending while working on independent executable milestones", len(blocker.Diagnostics))
			}
			continue
		}
		clear(deferred)
		clear(dependencies)
		retryableDeferred = false
		opts.report("repair", "Repair command exited and the oracle still matches the pin")
	}
}

// Only wait indefinitely when every nonempty scope is blocked on the
// same probe support. A pending retry must survive the last scope's scan.
func blockedProbeVersion(rows []gate.MilestoneStatus, drained map[string]bool, stalled map[string]string, failures map[string]discoveryFailure) string {
	for _, failure := range failures {
		if !failure.RetryAt.IsZero() {
			return ""
		}
	}
	version := ""
	for _, row := range rows {
		if drained[row.ID] {
			continue
		}
		v := stalled[row.ID]
		if v == "" || version != "" && v != version {
			return ""
		}
		version = v
	}
	return version
}

func transientModelError(err error) bool {
	var providerError *dspi.LMError
	if !errors.As(err, &providerError) {
		return false
	}
	switch providerError.Kind {
	case "timeout", "transport", "rate_limit", "server", "lock_timeout", "stream_assembly":
		return true
	default:
		return false
	}
}

func modelConfigurationError(err error) bool {
	var providerError *dspi.LMError
	if !errors.As(err, &providerError) {
		return false
	}
	switch providerError.Kind {
	case "auth", "billing", "configuration", "not_configured", "unsupported_model":
		return true
	default:
		return false
	}
}

func loadRoadmapGoal(m *manifest.Manifest, opts Options, state *GoalState) error {
	report, err := gate.Milestones(m, false)
	if err != nil {
		return err
	}
	state.Roadmap = true
	var pending []string
	for _, milestone := range report.Milestones {
		state.Milestones = append(state.Milestones, milestone.ID)
		if milestone.State != "ready" {
			pending = append(pending, milestone.ID)
		}
	}
	saved, err := ReadGoal(m)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if saved != nil && saved.OracleDigest == state.OracleDigest {
		if saved.Roadmap || slices.Equal(saved.Milestones, state.Milestones) {
			state.Rounds = saved.Rounds
		}
		if saved.Roadmap && state.Focus == "" {
			state.Focus = saved.Focus
		}
	}
	if CanQueueExecutable(m) && symbolScope(report.Milestones) {
		opts.report("roadmap", "Library roadmap · %d/%d pending. Checking executable options separately", len(pending), len(state.Milestones))
	} else {
		opts.report("roadmap", "Found %d pending milestone(s) out of %d", len(pending), len(state.Milestones))
	}
	if len(pending) > 0 {
		opts.report("roadmap", "Pending: %s", strings.Join(pending, ", "))
	}
	if slices.ContainsFunc(report.Milestones, func(row gate.MilestoneStatus) bool {
		return row.Discovery != nil && row.Discovery.AfterAcceptance
	}) {
		if opts.NoModel {
			opts.report("roadmap", "Local work checks executable paths and roadmap gates. Source reviews require a model")
		} else {
			opts.report("roadmap", "Continue discovering oracle behaviors after acceptance")
		}
	}
	return nil
}

func goalMilestones(m *manifest.Manifest, ids []string, verify bool) ([]gate.MilestoneStatus, *gate.MilestoneReport, error) {
	report, err := gate.Milestones(m, verify)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]gate.MilestoneStatus)
	for _, row := range report.Milestones {
		byID[row.ID] = row
	}
	var rows []gate.MilestoneStatus
	for _, id := range ids {
		row, ok := byID[id]
		if !ok {
			return nil, nil, fmt.Errorf("unknown goal milestone %q", id)
		}
		delete(byID, id)
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, nil, fmt.Errorf("select at least one roadmap milestone")
	}
	return rows, report, nil
}

func requirementsDigest(rows []gate.MilestoneStatus, targets []string) (string, error) {
	type requirement struct {
		ID        string
		Symbols   []string
		Checks    []string
		Discovery *gate.MilestoneDiscovery `json:",omitempty"`
	}
	var requirements []requirement
	for _, row := range rows {
		req := requirement{ID: row.ID, Discovery: row.Discovery}
		for _, symbol := range row.Symbols {
			req.Symbols = append(req.Symbols, symbol.ID)
		}
		for _, check := range row.Checks {
			name := check.Name
			if check.Operation != "" {
				name += "\x00" + check.Operation
			}
			req.Checks = append(req.Checks, name)
		}
		slices.Sort(req.Symbols)
		slices.Sort(req.Checks)
		requirements = append(requirements, req)
	}
	data, err := json.Marshal(struct {
		Milestones []requirement
		Targets    []string
	}{requirements, targets})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

// Only recover generated measurements for the pinned single-candidate
// discovery proposal. Unrelated or hand-written fixture failures still
// follow the normal verification and repair path.
func interruptedDiscovery(m *manifest.Manifest, digest string, rows []gate.MilestoneStatus, steering workSteeringState) (string, string) {
	if len(rows) == 0 || m.Oracle.Inventory == nil || m.Oracle.Probe == nil {
		return "", ""
	}
	plan, err := loadProposal(m, digest)
	if err != nil || len(plan.Candidates) != 1 {
		return "", ""
	}
	candidate := plan.Candidates[0]
	if steering.Deferred[candidate.Symbol] {
		return "", ""
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil || c.Oracle.Digest != digest || !slices.ContainsFunc(c.Symbols, func(s *contract.Symbol) bool {
		return s.ID == candidate.Symbol && s.Source == candidate.Source && s.Line == candidate.Line &&
			(s.Kind == "func" || s.Kind == "method") && plannedOnAllTargets(s, m.TargetNames())
	}) {
		return "", ""
	}
	name := FuncNameFor(candidate.Symbol)
	bundle, _, err := gate.LoadIR(m, false)
	if err != nil || bundle.Funcs[name] != nil || !probeFunctionName.MatchString(name) {
		return "", ""
	}
	fixtures, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil || !slices.ContainsFunc(fixtures, func(f *conformance.Case) bool {
		return f.Function == name && filepath.Base(f.File) == oracle.ProbeFixturesPrefix+name+".json"
	}) {
		return "", ""
	}
	for _, row := range rows {
		if scope := row.Discovery; scope != nil && (len(scope.Paths) == 0 || slices.Contains(scope.Paths, candidate.Source) || fallbackSource(scope, candidate.Source)) {
			return row.ID, candidate.Symbol
		}
	}
	return "", ""
}

func goalReady(rows []gate.MilestoneStatus) bool {
	return !slices.ContainsFunc(rows, func(row gate.MilestoneStatus) bool { return row.State != "ready" })
}

func goalVerified(rows []gate.MilestoneStatus) bool {
	return !slices.ContainsFunc(rows, func(row gate.MilestoneStatus) bool { return row.State != "verified" })
}

func openGoalSymbols(rows []gate.MilestoneStatus) []string {
	var open []string
	for _, row := range rows {
		for _, symbol := range row.Symbols {
			if !slices.Contains(open, symbol.ID) && !slices.ContainsFunc(symbol.Targets, func(target gate.MilestoneTargetStatus) bool {
				return target.State != "unlisted" && target.State != contract.Planned
			}) {
				open = append(open, symbol.ID)
			}
		}
	}
	return open
}

func pendingGoalChecks(rows []gate.MilestoneStatus) []string {
	var problems []string
	for _, row := range rows {
		for _, symbol := range row.Symbols {
			for _, target := range symbol.Targets {
				if target.State != contract.Implemented || target.Fixtures == 0 {
					problems = append(problems, fmt.Sprintf("%s [%s] %s with %d fixture(s)", symbol.ID, target.Target, target.State, target.Fixtures))
				}
			}
		}
		for _, check := range row.Checks {
			if !check.Recorded {
				problems = append(problems, check.Name)
			}
		}
	}
	return problems
}

func pendingAcceptanceChecks(rows []gate.MilestoneStatus) []string {
	var names []string
	for _, row := range rows {
		for _, check := range row.Checks {
			if !check.Recorded {
				names = append(names, check.Name)
			}
		}
	}
	return names
}

func repairGoal(ctx context.Context, m *manifest.Manifest, out io.Writer, blocker *GoalBlocker) (bool, error) {
	command := m.Goal.Repair
	payload, err := json.Marshal(blocker)
	if err != nil {
		return false, err
	}
	dir, err := os.MkdirTemp("", "boundaries-repair-result-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(dir)
	resultPath := filepath.Join(dir, "result.json")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, command.Argv[0], command.Argv[1:]...)
	cmd.Dir = m.Path(command.Dir)
	cmd.Env = append(os.Environ(), "BOUNDARIES_ROOT="+m.Root(), "BOUNDARIES_ORACLE="+m.Path(m.Oracle.Path), "BOUNDARIES_REPAIR_RESULT="+resultPath)
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		return false, err
	}
	data, err := os.ReadFile(resultPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var result struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return false, fmt.Errorf("read repair command result: %w", err)
	}
	if result.Status != "no_runner" {
		return false, fmt.Errorf("unknown repair command result %q", result.Status)
	}
	return true, nil
}
