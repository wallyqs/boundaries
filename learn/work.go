package learn

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const (
	initialWorkRetryDelay = 30 * time.Second
	maxWorkRetryDelay     = 5 * time.Minute
	WorkLogPath           = ".boundaries/work.jsonl"
)

type WorkEvent struct {
	Measurement  *DependencyStep  `json:"primitive_measurement,omitempty"`
	Driver       *DriverOutcome   `json:"driver,omitempty"`
	Accepted     *AcceptedActions `json:"publication,omitempty"`
	Rules        []PublishedRule  `json:"verified_rules,omitempty"`
	Usage        *WorkUsage       `json:"usage,omitempty"`
	Intervention string           `json:"intervention,omitempty"`
	CallID       string           `json:"call_id,omitempty"`
	Module       string           `json:"module,omitempty"`
	RunID        string           `json:"run_id"`
	Time         time.Time        `json:"time"`
	Started      time.Time        `json:"stage_started"`
	Phase        string           `json:"stage"`
	Message      string           `json:"message"`
	Symbol       string           `json:"symbol,omitempty"`
	Symbols      []string         `json:"symbols,omitempty"`   // Batch verification has no single active symbol.
	Milestone    string           `json:"milestone,omitempty"` // Discovery scope, even before it has a symbol.
	Attempt      int              `json:"attempt,omitempty"`
	Attempts     int              `json:"attempts,omitempty"`
	Kind         string           `json:"kind"`
}

// WorkRun separates progress made by one invocation from the goal's
// cumulative rounds. Only a recorded checkpoint that passed the full
// verification gate can move the counters forward.
type WorkRun struct {
	Started       time.Time  `json:"started"`
	Model         string     `json:"model,omitempty"`
	Local         bool       `json:"local,omitempty"`
	Effort        string     `json:"effort,omitempty"`
	Planner       string     `json:"planner,omitempty"`
	ReviewPlanner string     `json:"review_planner,omitempty"`
	Rounds        int        `json:"rounds"`
	Functions     int        `json:"verified_public_delta"`
	Fixtures      int        `json:"verified_fixture_delta"`
	Actions       int        `json:"verified_action_delta,omitempty"`
	OptionScopes  int        `json:"verified_option_delta,omitempty"`
	LastVerified  *time.Time `json:"last_verified,omitempty"`

	haveBaseline                      bool
	initialFunctions, initialFixtures int
	initialActions                    *int
	// A saved improvement can schedule a retry but earns no verification credit.
	improvedDraft string
}

func (r *WorkRun) baseline(functions, fixtures int) {
	if r == nil || r.haveBaseline {
		return
	}
	r.haveBaseline = true
	r.initialFunctions, r.initialFixtures = functions, fixtures
}

func (r *WorkRun) verified(functions, fixtures int) {
	if r == nil || !r.haveBaseline {
		return
	}
	r.Functions, r.Fixtures = functions-r.initialFunctions, fixtures-r.initialFixtures
	now := time.Now()
	r.LastVerified = &now
}

// The executable queue publishes a private project directly. It does
// not go through the extraction milestone writer. Count only live files
// at the start and after a successful publication, including a repaired
// decision's new fixtures. Rechecking existing actions earns no credit.
func (r *WorkRun) synthesisProgress(m *manifest.Manifest, published bool) {
	if r == nil {
		return
	}
	if published || !r.haveBaseline {
		bundle, _, err := gate.LoadIR(m, false)
		if err == nil {
			if cases, err := conformance.LoadDir(m.Path(m.IR.Conformance)); err == nil {
				if published {
					r.verified(len(bundle.PublicFuncs()), len(cases))
				} else {
					r.baseline(len(bundle.PublicFuncs()), len(cases))
				}
			}
		}
	}
	if !published && r.initialActions != nil {
		return
	}
	program, err := synthesis.ReadCatalog(m.Path(synthesis.RoutesPath))
	if err != nil && (!os.IsNotExist(err) || published) {
		return
	}
	actions := 0
	if program != nil {
		actions = len(actionIDs(program))
	}
	if !published {
		r.initialActions = &actions
	} else if r.initialActions != nil {
		r.Actions = actions - *r.initialActions
	}
}

// Work runs the project roadmap or explicitly selected milestones with live
// progress and retries stalled automated work.
func Work(ctx context.Context, m *manifest.Manifest, opts Options, ids []string, focus string, rounds, steps int) error {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if opts.ReviewPlanner != "" {
		if err := opts.SetReviewPlanner(opts.ReviewPlanner); err != nil {
			return err
		}
	}
	if err := opts.configureWorkBudget(); err != nil {
		return err
	}
	if len(ids) == 1 && ids[0] == "executable" && BuiltinExecutable(m) && opts.Phase == "" {
		opts.Phase, ids = "executable", nil
	}
	if opts.Phase == "executable" && (opts.DiscoverOnly || opts.StartDiscover || opts.Explore || opts.Handoff != "" || len(ids) > 0 || focus != "") {
		return fmt.Errorf("run the executable milestone separately from discovery or another selection")
	}
	if opts.Handoff != "" {
		if len(ids) > 0 || focus != "" || opts.DiscoverOnly || opts.StartDiscover || opts.Explore || opts.Phase != "" && opts.Phase != "all" {
			return fmt.Errorf("use --handoff with a single executable milestone or cli: operation, without another selection")
		}
		requests, err := submitHandoff(m, opts.Handoff)
		if err != nil {
			return err
		}
		fmt.Fprintf(opts.Out, "Saved command handoff for %s. Check progress with work --status.\n", strings.Join(requests, ", "))
		ids = requests
	}
	if len(ids) > 0 && executableProject(m) && !opts.Explore {
		var operations []string
		for _, id := range ids {
			choices := []string{id}
			if !strings.HasPrefix(id, "cli:") && id != synthesis.ApplicationID {
				var err error
				choices, err = gate.MilestoneOperations(m, id)
				if err != nil {
					return err
				}
			}
			if len(choices) == 0 {
				operations = nil
				break
			}
			for _, op := range choices {
				if !slices.Contains(operations, op) {
					operations = append(operations, op)
				}
			}
		}
		if len(operations) > 0 {
			selection := strings.Join(operations, ", ")
			if focus != "" && focus != selection {
				return fmt.Errorf("milestone %s already selects %s. Omit --focus", strings.Join(ids, ", "), selection)
			}
			opts.commandIDs, focus, ids = operations, selection, nil
		}
	}
	synthesize := opts.Phase != "" || (len(ids) == 0 && m.Synthesis != nil && (m.Synthesis.Discover || executableProject(m) && (focus != "" || m.Goal == nil)) && !opts.Explore)
	if synthesize && (opts.Explore || len(ids) > 0) {
		return fmt.Errorf("run a synthesis phase separately from --explore or a roadmap --milestone")
	}
	if opts.Explore {
		if opts.NoModel {
			return fmt.Errorf("--explore needs a DSPi model. Use --discover-only to inventory local candidates")
		}
		if opts.DiscoverOnly {
			return fmt.Errorf("choose --explore or --discover-only")
		}
		return exploreWork(ctx, m, opts, ids, focus, rounds)
	}
	unlock, err := lockGoal(m)
	if err != nil {
		if opts.Handoff != "" && err == ErrWorkActive {
			fmt.Fprintln(opts.Out, "Another worker owns this project. The next unfiltered work checkpoint can pick up the handoff.")
			return nil
		}
		if opts.DiscoverOnly && err == ErrWorkActive {
			return fmt.Errorf("%w. Send work steer 'discover first' to the active worker", err)
		}
		return err
	}
	defer unlock()
	if CanQueueExecutable(m) && slices.ContainsFunc(ids, func(id string) bool { return strings.HasPrefix(id, "options-") }) {
		if groups, err := selectOptionGroups(m, ids); err != nil {
			return err
		} else if len(groups) > 0 {
			if focus != "" || opts.Phase != "" || opts.StartDiscover {
				return fmt.Errorf("select option groups separately from focus, phase or steering")
			}
			for _, g := range groups {
				for _, b := range g.Behaviors {
					if b.Status == "pending" {
						opts.optionIDs = append(opts.optionIDs, b.Symbol)
					}
				}
			}
			if opts.DiscoverOnly || len(opts.optionIDs) == 0 {
				return printOptionGroups(opts.Out, groups)
			}
			opts.Phase = "executable"
		}
	}
	if opts.DiscoverOnly && !synthesize {
		return discoverOnly(ctx, m, opts, ids)
	}
	// A configured roadmap can run both probes and executable milestones
	// before it enters an individual synthesis queue. Ask at the project
	// boundary, after acquiring the lock so an attached UI never prompts.
	if !synthesize && executableProject(m) && (opts.ConfirmMeasurement != nil || m.Synthesis.RequireApproval) {
		pin, err := prepareSynthesis(ctx, m)
		if err != nil {
			return err
		}
		approved, err := approvePinnedMeasurement(ctx, m, pin, opts, nil)
		if err != nil {
			return err
		}
		if !approved {
			return ErrMeasurementDeclined
		}
	}
	if err := os.MkdirAll(m.Path(".boundaries"), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(m.Path(WorkLogPath), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open work trace: %w", err)
	}
	defer file.Close()
	opts.workRunID = fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid())
	if opts.trace != nil {
		opts.workRunID = opts.trace.id
	}
	output := &workOutput{out: opts.Out, log: json.NewEncoder(file), runID: opts.workRunID}
	if executableProject(m) && m.Synthesis.Binary != nil {
		output.metrics = startThroughput(ctx, m, opts, focus, ids, rounds, steps)
		if output.metrics != nil {
			defer output.finishMetrics()
			// Tracing off still counts requests, without capturing content.
			if opts.trace == nil {
				opts.trace = &llmTrace{id: opts.workRunID, mode: "metrics"}
			}
		}
	}
	opts.Out = output
	opts.progress = output.report
	opts.adapterFeedback = make(map[string]string)
	opts.probePreflight = &probePreflightCache{}
	if opts.workRetryDelay <= 0 {
		opts.workRetryDelay = initialWorkRetryDelay
	}
	done, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		output.heartbeat(done, 15*time.Second)
	}()
	defer func() {
		close(done)
		<-stopped
	}()
	if opts.Phase == "executable" {
		if err := executeMilestone(ctx, m, opts); err != nil {
			return err
		}
		if len(opts.optionIDs) > 0 {
			groups, err := selectOptionGroups(m, ids)
			if err != nil {
				return err
			}
			return printOptionGroups(opts.Out, groups)
		}
		return nil
	}
	if synthesize {
		if err := synthesisWork(ctx, m, opts, focus, rounds, steps); err != nil {
			opts.report("error", "%v", err)
			return err
		}
		return nil
	}
	if err := runGoal(ctx, m, opts, ids, focus, rounds, steps, len(ids) == 0); err != nil {
		opts.report("error", "%v", err)
		return err
	}
	return nil
}

func waitForWorkRetry(ctx context.Context, delay time.Duration, updated func() (bool, error)) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		case <-ticker.C:
			changed, err := updated()
			if err != nil || changed {
				return err
			}
		}
	}
}

func (opts Options) report(phase, format string, args ...any) {
	opts.reportStep(phase, "", 0, 0, format, args...)
}

func (opts Options) reportStep(phase, symbol string, attempt, attempts int, format string, args ...any) {
	opts.reportStage(WorkEvent{Phase: phase, Symbol: symbol, Attempt: attempt, Attempts: attempts}, format, args...)
}

func (opts Options) reportStage(event WorkEvent, format string, args ...any) {
	if opts.progress != nil {
		event.Kind, event.Milestone = "stage", opts.discoveryMilestone
		event.Message = fmt.Sprintf(format, args...)
		opts.progress(event)
	}
}

func (opts Options) diagnostic(symbol, format string, args ...any) {
	if opts.progress != nil {
		opts.progress(WorkEvent{Symbol: symbol, Message: fmt.Sprintf(format, args...), Kind: "diagnostic"})
	} else if opts.Out != nil {
		fmt.Fprintf(opts.Out, format+"\n", args...)
	}
}

// ProbeSummary tracks the current round's read-only eligibility check.
// Older workers also emit this event, even if their saved plan is stale.
func (e WorkEvent) ProbeSummary(previous string) string {
	if e.Kind != "stage" {
		return previous
	}
	switch e.Phase {
	case "prepare", "round", "discover":
		return ""
	case "plan":
		if summary, ok := strings.CutPrefix(e.Message, "Probe preflight found "); ok {
			return summary
		}
		// The first check covers new bindings only. An extension can
		// still be running when that check reported zero ready.
		if bindings, ok := strings.CutPrefix(e.Message, "Found additional inputs for "); ok {
			summary := "new inputs for " + bindings
			if previous != "" {
				summary += ", " + previous
			}
			return summary
		}
	}
	return previous
}

// WorkProgress returns the latest stage and its elapsed time from the trace.
func WorkProgress(m *manifest.Manifest, runID string) (string, error) {
	f, err := os.Open(m.Path(WorkLogPath))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	var stage, diagnostic WorkEvent
	var probes string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 256*1024)
	for scanner.Scan() {
		var e WorkEvent
		if json.Unmarshal(scanner.Bytes(), &e) != nil || e.RunID != runID {
			continue
		}
		if e.Kind == "stage" {
			probes = e.ProbeSummary(probes)
			stage = e
			if e.Phase == "discover" || e.Phase == "round" {
				// A new pass supersedes diagnostics from the previous one.
				diagnostic = WorkEvent{}
			}
		} else if e.Kind == "diagnostic" {
			diagnostic = e
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if stage.Phase == "" {
		return "", nil
	}
	text := fmt.Sprintf("  [%s] %s (%s elapsed)\n", stage.Phase, stage.Message, time.Since(stage.Started).Round(time.Second))
	if stage.Symbol != "" {
		text += "  Active symbol: " + stage.Symbol + "\n"
	}
	if stage.Attempt > 0 {
		text += fmt.Sprintf("  Attempt %d of %d\n", stage.Attempt, stage.Attempts)
	}
	if probes != "" && stage.ProbeSummary("") == "" {
		text += "  This round's probe check — " + probes + "\n"
	}
	if diagnostic.Message != "" {
		text += "  Latest diagnostic: " + diagnostic.Message + "\n"
	}
	return text, nil
}

// Serialize stage updates with the ordinary learner and repair command logs.
type workOutput struct {
	mu      sync.Mutex
	out     io.Writer
	log     *json.Encoder
	runID   string
	stage   WorkEvent
	metrics *workMeter
}

func (w *workOutput) actionChanges() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.metrics == nil {
		return ""
	}
	run := &w.metrics.summary.Run
	if run.Latest.Receipt == "" {
		return ""
	}
	msg := fmt.Sprintf(" · %d new this run", len(run.Added))
	if len(run.Lost) != 0 {
		msg += fmt.Sprintf(" · %d lost", len(run.Lost))
	}
	return msg
}

func (w *workOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.out.Write(p)
}

func (w *workOutput) report(event WorkEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	event.RunID, event.Time = w.runID, time.Now()
	if event.Kind == "llm" || event.Kind == "usage" || event.Kind == "published" || event.Kind == "intervention" {
		event.Started = w.stage.Started
		w.record(event)
		return
	}
	if event.Kind == "stage" {
		event.Started = event.Time
		w.stage = event
		fmt.Fprintf(w.out, "%s [%s] %s\n", event.Time.Format("15:04:05"), event.Phase, event.Message)
	} else {
		event.Phase, event.Started = w.stage.Phase, w.stage.Started
		event.Attempt, event.Attempts = w.stage.Attempt, w.stage.Attempts
		fmt.Fprintln(w.out, event.Message)
	}
	w.record(event)
}

func (w *workOutput) record(event WorkEvent) {
	if w.metrics != nil {
		w.metrics.record(event)
	}
	if w.log != nil {
		if len(event.Message) > 16*1024 {
			event.Message = event.Message[:16*1024] + "…"
		}
		if err := w.log.Encode(event); err != nil {
			fmt.Fprintf(w.out, "Work trace unavailable: %v\n", err)
			w.log = nil
			if w.metrics != nil {
				w.metrics.gap("work trace unavailable")
			}
		}
	}
}

func (w *workOutput) heartbeat(done <-chan struct{}, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case now := <-ticker.C:
			w.mu.Lock()
			// Waiting already reports its trigger or retry time. In particular a
			// quiet watch can last for days without producing any new work.
			if w.stage.Phase != "" && w.stage.Phase != "waiting" && now.Sub(w.stage.Started) >= interval {
				fmt.Fprintf(w.out, "%s [%s] Still running after %s — %s\n", now.Format("15:04:05"), w.stage.Phase,
					now.Sub(w.stage.Started).Round(time.Second), w.stage.Message)
				event := w.stage
				event.Time, event.Kind = now, "heartbeat"
				w.record(event)
			}
			w.mu.Unlock()
		}
	}
}
