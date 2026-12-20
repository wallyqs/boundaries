//go:build darwin || linux

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
	"github.com/wallyqs/boundaries.dev/learn"
	"github.com/wallyqs/boundaries.dev/manifest"
)

func runCode(args []string) error {
	fs := newFlags("code")
	settings := goalFlags(fs, true)
	autoFireworks := fs.Bool("auto-fireworks", false, "on attach, switch an idle local roadmap worker to this session's Fireworks configuration (can incur charges)")
	noStart := fs.Bool("no-start", false, "open the frontend without starting a worker")
	noMouse := fs.Bool("no-mouse", false, "use native terminal selection without in-app mouse scrolling")
	var follow bool
	fs.BoolVar(&follow, "f", false, "follow project work read-only, including across restarts")
	fs.BoolVar(&follow, "follow", false, "same as -f")
	const usage = "boundaries code [-f | --no-start] [--no-mouse] [work flags]"
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "Usage: "+usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: " + usage)
	}
	if settings.options.DiscoverOnly && settings.options.Explore {
		return fmt.Errorf("choose --explore or --discover-only")
	}
	if !ui.IsTerminal(os.Stdin) || !ui.IsTerminal(os.Stdout) {
		return fmt.Errorf("boundaries code needs an interactive terminal")
	}
	m, err := project()
	if err != nil {
		return err
	}
	settings.projectDefaults(m)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	s := &codeSession{ctx: ctx, project: m, settings: *settings, follow: follow, done: make(chan any, 1),
		defaults: launchDefaults(fs, settings), autoFireworks: *autoFireworks}
	if err := s.loadConfig(); err != nil {
		s.configProblem = err.Error()
		s.settings.options.NoModel = true
		*noStart = true
	}
	if s.autoFireworks && (s.follow || *noStart || !s.fireworksConfigured() || s.filteredLaunch()) {
		cancel()
		return fmt.Errorf("--auto-fireworks needs an unfiltered Fireworks launch with credentials and without -f or --no-start")
	}
	if !*noMouse && !ui.ScreenReaderEnabled() && os.Getenv("TERM") != "dumb" {
		s.mouse = os.Stdout
		s.clipboard = clipboardCommand()
	}
	app := ui.New(ui.Options{
		Name: "boundaries code", AlternateScreen: true, Incremental: true,
		// A selection takes Ctrl-C first. With no selection onKey exits.
		NoExitOnCtrlC: true,
		View:          s.view, OnKey: s.onKey, OnPaste: s.onPaste,
		Tick: time.Second, OnTick: s.tick, Events: s.done, OnEvent: s.onEvent,
		OnStart: func(app *ui.App) {
			s.app = app
			s.setMouse(true)
			s.showLanding(!*noStart)
			s.open(*noStart)
			if s.configProblem != "" {
				s.note("ERROR", s.configProblem+" Use /config to review settings.")
				s.showConfig()
			}
		},
	})
	stopSignals := s.watchTerminal(app)
	defer stopSignals()
	defer func() {
		cancel()
		if s.switching != nil {
			// Withdraw only our own pending pause on exit.
			_ = s.cancelSwitch()
		}
		s.worker.Wait()
		if s.stopMonitor != nil {
			s.stopMonitor()
		}
	}()
	defer s.setMouse(false)
	return app.Run()
}

type codeSession struct {
	ctx           context.Context
	app           *ui.App
	landing       *codeLanding
	project       *manifest.Manifest
	settings      goalSettings
	defaults      configDefaults
	configProblem string
	launchEffort  string
	autoFireworks bool
	switching     *codeWorkerSwitch
	measurement   *codeMeasurement
	done          chan any
	worker        sync.WaitGroup
	managed       bool
	follow        bool
	stopMonitor   func()
	suspend       func() error
	mouse         io.Writer
	clipboard     []string
	copyID        uint64
	cancelCopy    context.CancelFunc
	screen        codeScreen
	selection     *codeSelection
	copyNotice    string
	copyUntil     time.Time

	goal             *learn.GoalState
	status           string
	steering         string
	readError        string
	log              codeLog
	traces           *codeTraces
	activity         []codeLine
	clock            time.Time
	scroll           int // side pane, counted from the top
	snapshot         *codeScrollback
	logWidth         int
	logHeight        int
	milestones       bool
	panel            []codeLine
	plan             []codeMilestone
	discovery        *learn.DiscoveryPlan
	discoveryErr     string
	showPlan         bool
	planFocus        string
	showCommands     bool
	showMissing      bool
	coverageFocus    string
	coverage         *learn.InterfaceProgress
	coverageRead     time.Time
	coverageBusy     bool
	coverageErr      string
	throughput       *learn.WorkSummary
	queueFile        os.FileInfo
	showReview       bool
	exploration      *learn.Exploration
	reviewCheckpoint os.FileInfo
	reviewPin        os.FileInfo
	planRead         time.Time
	planErr          string
	lastVerified     string
	panelMax         int
	panelStep        int
	clearLogAt       time.Time
	clearSteeringAt  time.Time
	checkpoint       os.FileInfo
	progress         string
	asking           bool
	report           bool
	queryLabel       string
	queryID          uint64
	cancelQuery      context.CancelFunc

	draft         codeDraft
	menu          codeCommandMenu
	killed        string
	history       []string
	historyPos    int
	unsubmitted   string
	unsubmittedAt int
}

type codeWorkDone struct {
	err        error
	discovery  bool
	executable bool
}

func (s *codeSession) open(noStart bool) {
	s.refresh()
	if !noStart && learn.UsesInventoryRoadmap(s.project) {
		s.showMilestones()
	}
	if synth := s.project.Synthesis; synth != nil && synth.Discover && !noStart {
		if synth.Binary != nil {
			s.showMilestones()
		} else {
			s.openCoverage("", false)
		}
	}
	if s.follow {
		return
	}
	if s.settings.pprof != "" {
		s.openMonitor(s.settings.pprof)
	}
	if !noStart {
		if s.settings.options.Explore {
			s.settings.options.Explore = false
			if err := s.setMode(learn.WorkDiscover); err != nil {
				s.note("ERROR", err.Error())
			}
			return
		}
		if s.settings.options.DiscoverOnly {
			s.note("DISCOVER", "Inspecting the pinned oracle without implementing behaviors.")
		}
		s.start()
	}
}

func (s *codeSession) start() {
	if s.follow || s.managed || s.ctx.Err() != nil {
		return
	}
	if s.configProblem != "" {
		s.note("ERROR", s.configProblem+" Use /config to review settings.")
		return
	}
	settings := s.settings
	project := *s.project
	if fresh, err := manifest.Load(s.project.Root()); err != nil {
		if canReviewMeasurement(s.project) {
			s.note("ERROR", "Cannot check the current measurement settings. "+err.Error())
			return
		}
	} else if canReviewMeasurement(s.project) && !canReviewMeasurement(fresh) {
		s.note("ERROR", "The measurement configuration was removed. Reopen code to inspect the project.")
		return
	} else {
		project = *fresh
	}
	s.managed = true
	settings.projectDefaults(&project)
	if canReviewMeasurement(&project) || learn.BuiltinExecutable(&project) {
		settings.options.ConfirmMeasurement = s.requestMeasurement
	}
	settings.options.Out = io.Discard
	s.worker.Add(1)
	go func() {
		defer s.worker.Done()
		var err error
		if !settings.options.DiscoverOnly {
			err = settings.options.EnableLLMTrace(s.project, settings.traceMode)
		}
		if err == nil {
			err = settings.work(s.ctx, &project)
		}
		select {
		case s.done <- codeWorkDone{err: err, discovery: settings.options.DiscoverOnly, executable: settings.options.Phase == "executable"}:
		case <-s.ctx.Done():
		}
	}()
}

func (s *codeSession) onWorkDone(event codeWorkDone) {
	s.managed = false
	s.measurement = nil
	s.refresh()
	err := event.err
	if event.executable && !errors.Is(err, learn.ErrWorkActive) {
		s.showExecutable()
	}
	switch {
	case event.discovery && err == nil:
		s.note("DISCOVER", "Saved docs/DISCOVERY-PLAN.md. Use /implement to start work.")
		s.showDiscovery()
	case event.discovery:
		s.note("ERROR", err.Error())
	case errors.Is(err, learn.ErrMeasurementDeclined):
		s.note("PAUSED", err.Error())
	case errors.Is(err, learn.ErrWorkActive):
		s.note("WORK", "Attached to the active run for this project.")
		s.describeWorker()
		if s.autoFireworks && localGoal(s.goal) && s.goal.Status == "waiting" {
			if err := s.useFireworks(true); err != nil {
				s.note("MODEL", err.Error())
			}
		}
	case err != nil:
		s.note("ERROR", err.Error())
	}
}

func (s *codeSession) openMonitor(address string) {
	stop, err := startPprof(address, io.Discard)
	if err != nil {
		s.note("MONITOR", err.Error())
		return
	}
	s.stopMonitor = stop
	s.note("MONITOR", "Profiling and /varz on "+address)
}

func (s *codeSession) tick(time.Duration) bool {
	// A managed worker may spend hours waiting for probe support. Poll the
	// checkpoints, but don't lay out the whole terminal for a static frame.
	changed := s.refresh()
	if s.switching != nil && s.advanceSwitch() {
		changed = true
	}
	if s.copyNotice != "" && !s.clock.Before(s.copyUntil) {
		s.copyNotice = ""
		changed = true
	}
	return s.selection == nil && (changed || s.liveClock())
}

func (s *codeSession) liveClock() bool {
	return s.goal != nil && (s.goal.Status == "running" || s.goal.NextRetry != nil)
}

func (s *codeSession) refresh() bool {
	s.clock = time.Now()
	goal, err := learn.ReadWorkGoal(s.project)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	var status, steering string
	if err == nil && goal != nil {
		status = goal.Render()
		if !s.follow {
			steering, err = learn.WorkSteeringStatus(s.project, goal)
		}
	}
	if err != nil {
		if message := err.Error(); message != s.readError {
			s.readError = message
			s.note("ERROR", message)
			return true
		}
		return false
	}
	runID := ""
	if goal != nil {
		runID = goal.RunID
	}
	if s.log.runID != runID {
		s.snapshot = nil
		if s.follow {
			if !s.milestones && s.traces == nil {
				s.followLatest()
			}
			s.activity = nil
		}
	}
	changed, err := s.log.refresh(s.project.Path(learn.WorkLogPath), runID)
	if err != nil {
		if message := err.Error(); message != s.readError {
			s.readError = message
			s.note("ERROR", message)
			changed = true
		}
	} else {
		s.readError = ""
	}
	changed = changed || status != s.status || steering != s.steering
	s.goal, s.status, s.steering = goal, status, steering
	if s.traces != nil && s.refreshTraces() {
		changed = true
	}
	if s.report && s.queryLabel == executableLabel && s.refreshExecutable() {
		changed = true
	}
	if s.refreshExploration() {
		changed = true
	}
	checkpoint := (s.follow || s.milestones) && s.refreshCheckpoint()
	if checkpoint {
		changed = true
	}
	// A verified extraction updates the open pane on the next tick. Check
	// periodically for other changes, such as a new plan or manual evidence.
	if s.milestones && s.project.Synthesis != nil && (s.showCommands || !learn.UsesInventoryRoadmap(s.project)) {
		info, _ := os.Stat(s.project.Path(learn.SynthesisStatePath))
		queueChanged := info != nil && !unchangedCodeFile(s.queueFile, info)
		if !s.coverageBusy && (checkpoint || queueChanged || s.clock.Sub(s.coverageRead) >= 5*time.Second) {
			s.refreshCoverage()
			changed = true
		}
	}
	if s.milestones && !s.showCommands && (checkpoint || s.clock.Sub(s.planRead) >= 5*time.Second || s.planErr != "" && s.liveClock()) {
		changed = s.refreshMilestones() || changed
	}
	return changed
}

// An independent reviewer owns a separate checkpoint. Follow its progress
// without reloading the entire proposal list on every tick or keystroke.
func (s *codeSession) refreshExploration() bool {
	info, err := os.Stat(learn.ExplorationPath(s.project))
	var pin os.FileInfo
	if err == nil {
		// Restoring or replacing the pin can change which proposals are
		// current without changing the (potentially large) review file.
		pin, err = os.Stat(s.project.Path(s.project.Oracle.Pin))
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && s.reviewCheckpoint != nil {
			s.reviewCheckpoint, s.reviewPin, s.exploration = nil, nil, nil
			return true
		}
		return false
	}
	if unchangedCodeFile(s.reviewCheckpoint, info) && unchangedCodeFile(s.reviewPin, pin) {
		return false
	}
	p, err := learn.ReadExploration(s.project)
	if err != nil {
		return false
	}
	if p != nil && s.log.stage.Phase != "explore" && (s.exploration == nil || s.exploration.Active != p.Active || s.exploration.State != p.State) {
		s.note("EXPLORE", strings.TrimSpace(p.Summary()+"  "+p.Active))
	}
	s.reviewCheckpoint, s.reviewPin, s.exploration = info, pin, p
	return true
}

func unchangedCodeFile(old, current os.FileInfo) bool {
	return old != nil && os.SameFile(old, current) && old.ModTime() == current.ModTime() && old.Size() == current.Size()
}

func (s *codeSession) refreshCheckpoint() bool {
	info, err := os.Stat(gate.ProgressPath(s.project))
	if err != nil {
		changed := s.checkpoint != nil
		s.checkpoint, s.progress = nil, ""
		return changed
	}
	if unchangedCodeFile(s.checkpoint, info) {
		return false
	}
	p, err := gate.LastProgress(s.project)
	if err != nil {
		// A concurrent append may still be in progress. Retry next tick.
		return false
	}
	s.checkpoint, s.progress = info, ""
	if p != nil {
		label := "Checkpoint"
		if p.Extraction != nil && p.Extraction.Verified {
			label = "Verified"
		}
		s.progress = fmt.Sprintf("%s  ·  %d public functions  ·  %d fixtures  ·  %s", label, p.Public, p.Cases, plainCodeText(p.Title))
	}
	return true
}

func (s *codeSession) showMilestones() {
	s.followLatest()
	s.report, s.milestones = true, true
	s.refreshCheckpoint()
	s.refreshMilestones()
	if s.project.Synthesis != nil && !learn.UsesInventoryRoadmap(s.project) {
		s.refreshCoverage()
		if len(s.plan) == 0 && (s.project.Synthesis.Python || s.project.Synthesis.Discover) {
			s.showCommands = true
		}
	}
}

func (s *codeSession) showDiscovery() {
	s.showMilestones()
	s.showPlan = s.milestones
}

func (s *codeSession) showExploration() {
	s.showMilestones()
	s.showReview = s.milestones
}

func (s *codeSession) refreshMilestones() bool {
	s.planRead = time.Now()
	report, err := displayMilestones(s.project, false)
	var discovery *learn.DiscoveryPlan
	var discoveryErr error
	if err == nil {
		discovery, discoveryErr = learn.ReadDiscoveryPlan(s.project, report.Milestones)
		// Keep the previous counters during a partial JSON write. A
		// confirmed scope or pin change must invalidate them immediately.
		var syntax *json.SyntaxError
		if s.discovery != nil && errors.As(discoveryErr, &syntax) {
			err = discoveryErr
		}
	}
	if err != nil {
		// A worker may be between writes. Keep the last valid view and
		// retry, including when the pane was first opened during a write.
		changed := s.planErr != err.Error()
		s.planErr = err.Error()
		return changed
	}
	changed := s.planErr != ""
	s.planErr = ""
	last := ""
	if p := report.LastCheckpoint; p != nil && p.Extraction != nil && p.Extraction.Verified && len(p.Extraction.Completed) > 0 {
		last = p.Extraction.Completed[len(p.Extraction.Completed)-1]
	}
	r := newCodeReport()
	r.roadmap(report.Milestones)
	message := ""
	if discoveryErr != nil {
		message = discoveryErr.Error()
	}
	changed = s.refreshExploration() || changed || last != s.lastVerified || !reflect.DeepEqual(s.plan, r.plan) ||
		message != s.discoveryErr || !reflect.DeepEqual(discovery, s.discovery)
	s.plan, s.discovery, s.discoveryErr, s.lastVerified = r.plan, discovery, message, last
	return changed
}

func (s *codeSession) followLatest() {
	if s.cancelQuery != nil {
		s.cancelQuery()
		s.cancelQuery = nil
	}
	s.queryID++
	s.report, s.queryLabel = false, ""
	s.traces = nil
	s.panel, s.plan = nil, nil
	s.discovery, s.discoveryErr, s.showPlan = nil, "", false
	s.planFocus = ""
	s.planErr, s.lastVerified = "", ""
	s.showReview = false
	s.showCommands, s.showMissing, s.coverageFocus = false, false, ""
	s.panelMax, s.panelStep = 0, 0
	s.scroll, s.snapshot, s.milestones = 0, nil, false
}

func (s *codeSession) note(label, text string) {
	if label == "ERROR" {
		s.landing = nil
	}
	s.activity = append(s.activity, codeLine{time: time.Now(), phase: label, text: text})
	if len(s.activity) > codeLineLimit {
		s.activity = s.activity[len(s.activity)-codeLineLimit:]
	}
}

func (s *codeSession) submit(line string) (bool, error) {
	if s.follow && !s.asking {
		return true, fmt.Errorf("follow mode is read-only")
	}
	if strings.EqualFold(line, "/help") {
		s.menu = codeCommandMenu{help: true}
		return true, nil
	}
	if args, ok := configInput(line); ok {
		return true, s.configCommand(args)
	}
	lower := strings.ToLower(strings.Join(strings.Fields(line), " "))
	switch lower {
	case "/executable", "show executable":
		s.showExecutable()
		return true, nil
	case "/executable build", "build executable":
		return true, s.buildExecutable(false)
	}
	if handled, err := s.measurementCommand(lower); handled {
		return true, err
	}
	if handled, err := s.modelCommand(lower); handled {
		return true, err
	}
	switch strings.TrimSuffix(lower, ".") {
	case "pause work":
		line, lower = "/pause", "/pause"
	case "continue", "resume work":
		line, lower = "/resume", "/resume"
	}
	if lower == "/home" && !s.follow {
		s.showLanding(false)
		return true, nil
	}
	if mode, ok := traceCommand(lower); ok {
		s.openTraces(mode)
		return true, nil
	}
	switch lower {
	case "show command coverage", "show executable coverage", "show commands", "show api coverage", "/commands", "/coverage":
		s.openCoverage("", false)
		return true, nil
	case "show missing capabilities", "show missing commands", "/missing":
		s.openCoverage("", true)
		return true, nil
	case "show milestones", "show the milestones", "/milestones":
		s.asking = false
		s.showMilestones()
		return true, nil
	case "show exploration", "show exploration progress", "/exploration":
		s.asking = false
		s.showExploration()
		return true, nil
	}
	if focus, ok := discoveryQuery(lower); ok {
		s.asking = false
		s.showDiscovery()
		s.planFocus = optionFocus(line, focus)
		return true, nil
	}
	if learn.ClearsGuidance(lower) {
		return true, s.clearMessages("steering")
	}
	for _, prefix := range []string{"show command coverage for ", "show api coverage for ", "/commands ", "show missing capabilities for ", "/missing "} {
		if focus, ok := strings.CutPrefix(lower, prefix); ok {
			s.openCoverage(optionFocus(line, focus), strings.Contains(prefix, "missing"))
			return true, nil
		}
	}
	if mode := learn.SteeringMode(lower); mode != "" {
		if s.follow {
			return true, fmt.Errorf("follow mode is read-only. Use show plan to inspect discovery")
		}
		return true, s.setMode(mode)
	}
	if name := plannerShortcut(lower); name != "" {
		if s.follow {
			return true, fmt.Errorf("follow mode is read-only")
		}
		return true, s.steer(learn.WorkSteering{Planner: name, ReviewPlanner: name})
	}
	if lower == "show logs" || lower == "show log" || lower == "/logs" || lower == "show the logs" {
		s.followLatest()
		s.asking = false
		return true, nil
	}
	if s.report && !s.milestones {
		s.followLatest()
	}
	if !strings.HasPrefix(line, "/") {
		if s.follow || progressQuestion(line) {
			s.asking = false
			s.queryProgress(line, false)
			return true, nil
		}
		return true, s.steer(learn.WorkSteering{Guidance: line})
	}
	command, tail, _ := strings.Cut(line, " ")
	tail = strings.TrimSpace(tail)
	if command == "/clear" {
		return true, s.clearMessages(tail)
	}
	if command == "/ask" || command == "/progress" {
		if tail == "" && command == "/ask" {
			return true, fmt.Errorf("/ask needs a question")
		}
		if tail == "" {
			tail = "show progress"
		}
		s.asking = false
		s.queryProgress(tail, false)
		return true, nil
	}
	if s.follow {
		return true, fmt.Errorf("follow mode only accepts progress questions")
	}
	symbols := strings.Fields(tail)
	switch command {
	case "/planner", "/review-planner":
		if len(symbols) != 1 {
			return true, fmt.Errorf("%s needs react, rlm or default", command)
		}
		name := strings.ToLower(tail)
		if command == "/planner" {
			return true, s.steer(learn.WorkSteering{Planner: name})
		}
		return true, s.steer(learn.WorkSteering{ReviewPlanner: name})
	case "/steer":
		if tail == "" {
			return true, fmt.Errorf("/steer needs guidance")
		}
		return true, s.steer(learn.WorkSteering{Guidance: tail})
	case "/prefer", "/defer", "/undefer":
		if len(symbols) == 0 {
			return true, fmt.Errorf("%s needs one or more oracle symbols", command)
		}
		update := learn.WorkSteering{}
		switch command {
		case "/prefer":
			update.Prefer = symbols
		case "/defer":
			update.Defer = symbols
		case "/undefer":
			update.Undefer = symbols
		}
		return true, s.steer(update)
	}
	if len(symbols) != 0 {
		return true, fmt.Errorf("%s takes no arguments", command)
	}
	switch command {
	case "/quit":
		return false, nil
	case "/status":
		s.refresh()
		if s.status == "" {
			s.note("STATUS", "No saved goal. Use /resume to start work.")
		} else {
			s.note("STATUS", strings.TrimSpace(s.status+s.steering))
		}
	case "/pause":
		paused := true
		return true, s.steer(learn.WorkSteering{Paused: &paused})
	case "/resume":
		s.refresh()
		if s.goal != nil && s.goal.Status != "complete" {
			paused := false
			if err := s.steer(learn.WorkSteering{Paused: &paused}); err != nil {
				return true, err
			}
		}
		s.settings.options.DiscoverOnly = false
		s.settings.options.Explore = false
		s.start()
	default:
		return true, fmt.Errorf("unknown command %q. Use /help for controls", command)
	}
	return true, nil
}

func (s *codeSession) setMode(mode string) error {
	if s.switching != nil {
		return fmt.Errorf("wait for the worker switch or use /cancel-switch first")
	}
	s.refresh()
	if s.readError != "" {
		return fmt.Errorf("cannot read work status: %s", s.readError)
	}
	if s.managed && s.settings.options.DiscoverOnly {
		return fmt.Errorf("discovery is still running. Wait for the saved plan")
	}
	active := s.goal != nil && (s.goal.Status == "running" || s.goal.Status == "waiting")
	if mode == learn.WorkDiscover {
		showReview := s.showExploration
		if s.settings.options.NoModel || active && localGoal(s.goal) {
			showReview = s.showDiscovery
		}
		if active || s.managed {
			if err := s.steer(learn.WorkSteering{Mode: mode}); err != nil {
				return err
			}
			showReview()
			return nil
		}
		// Start without a race against the first implementation round.
		s.settings.options.DiscoverOnly, s.settings.options.Explore = false, false
		s.settings.options.StartDiscover = true
		s.note("DISCOVER", "Scanning the pinned oracle without implementing behaviors.")
		s.start()
		s.settings.options.StartDiscover = false
		showReview()
		return nil
	}
	if s.goal != nil && (s.goal.Status != "complete" || s.goal.IsSynthesis()) {
		paused := false
		if err := s.steer(learn.WorkSteering{Mode: mode, Paused: &paused}); err != nil {
			return err
		}
	}
	s.settings.options.DiscoverOnly = false
	s.settings.options.Explore = false
	if s.showReview {
		// The review can stay at 100% throughout implementation. Follow
		// the executable milestones when switching modes from this pane.
		s.showMilestones()
	}
	if !active {
		s.start()
	}
	return nil
}

func (s *codeSession) steer(update learn.WorkSteering) error {
	if s.switching != nil {
		return fmt.Errorf("wait for the worker switch or use /cancel-switch first")
	}
	if err := learn.SteerWork(s.project, update); err != nil {
		return err
	}
	s.note("STEER", "Queued for the next work checkpoint.")
	s.refresh()
	return nil
}
