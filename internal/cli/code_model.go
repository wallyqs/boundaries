//go:build darwin || linux

package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/wallyqs/boundaries.dev/learn"
)

// Match whole prompts only. Questions and longer instructions must never
// change provider, start a worker or change the effort at a checkpoint.
func (s *codeSession) modelCommand(line string) (bool, error) {
	line = strings.TrimSuffix(line, ".")
	switch line {
	case "show prompts", "show examples", "/examples", "/prompts":
		s.showPrompts()
		return true, nil
	case "show model", "show effort", "show worker", "show budget", "/model", "/effort", "why is dspi disabled?":
		s.asking = false
		s.followLatest()
		s.refresh()
		s.describeWorker()
		return true, nil
	}
	level := effortShortcut(line)
	if v, ok := strings.CutPrefix(line, "/effort "); ok {
		level = v
	}
	if level == "" && line != "use fireworks" && line != "/fireworks" && line != "/cancel-switch" {
		return false, nil
	}
	if s.follow {
		return true, fmt.Errorf("follow mode is read-only")
	}
	if line == "/cancel-switch" {
		return true, s.cancelSwitch()
	}
	if s.switching != nil {
		return true, fmt.Errorf("wait for the worker switch or use /cancel-switch first")
	}
	if level == "" {
		return true, s.useFireworks(false)
	}
	switch level {
	case learn.AutoEffort, "low", "medium", "high", "default":
	default:
		return true, fmt.Errorf("use /effort auto, low, medium, high or default")
	}
	s.refresh()
	if s.readError != "" {
		return true, fmt.Errorf("cannot read work status: %s", s.readError)
	}
	if s.goal == nil || s.goal.Status == "complete" {
		if level == "default" {
			level = s.launchEffort
		}
		s.settings.options.Effort = level
		s.note("MODEL", "Effort for the next launch: "+level)
		return true, nil
	}
	if err := s.steer(learn.WorkSteering{Effort: level}); err != nil {
		return true, err
	}
	if localGoal(s.goal) {
		s.note("MODEL", "Effort saved. The worker is still local. Type show model for details.")
	}
	return true, nil
}

func localGoal(g *learn.GoalState) bool {
	if g == nil {
		return false
	}
	if g.Run != nil && (g.Run.Local || g.Run.Model != "") {
		return g.Run.Local
	}
	// Older workers include the mode only in the waiting message. This
	// hint is for display. Handoff checks the actual launch record.
	return strings.Contains(g.Detail, "Local mode, DSPi reviews disabled")
}

func (s *codeSession) describeWorker() {
	if s.readError != "" {
		s.note("ERROR", s.readError)
		return
	}
	g := s.goal
	if g == nil {
		switch opts := s.settings.options; {
		case s.follow:
			s.note("MODEL", "No saved run. Following the project read-only.")
		case opts.NoModel || opts.Model == "":
			s.note("MODEL", "No saved run. This session is configured for local work only.")
		default:
			s.note("MODEL", fmt.Sprintf("Next launch · %s · effort %s. Use /resume to start.", plainCodeText(opts.Model), plainCodeText(opts.Effort)))
		}
		return
	}
	var model, effort string
	local := localGoal(g)
	if g.Run != nil {
		model, effort = g.Run.Model, g.Run.Effort
	}
	run, err := learn.ReadThroughput(s.project)
	if err == nil && run != nil && run.RunID == g.RunID {
		if model == "" {
			model, local = run.Model, run.Model == ""
		}
		if effort == "" {
			effort = run.Effort
		}
		usage := fmt.Sprintf("%d model calls · %d provider failures", run.Run.Calls, run.Run.Errors)
		if run.Run.USD != nil {
			usage += fmt.Sprintf(" · $%.4f reported", *run.Run.USD)
		}
		if max := run.Budget["max_model_calls"]; max > 0 {
			usage += fmt.Sprintf(" · %d call limit", max)
		}
		if run.StopAfterUSD > 0 {
			usage += fmt.Sprintf(" · $%g stop threshold", run.StopAfterUSD)
		}
		if run.ModelScope == "acquisition" {
			usage += " · DSPi restricted to acquisition"
		}
		s.note("USAGE", usage)
	}
	switch {
	case local:
		message := "Local only. This worker was launched without a model. Changing effort alone cannot enable DSPi."
		if !s.follow && s.fireworksConfigured() {
			message += " Type use Fireworks to switch at a checkpoint."
		}
		s.note("MODEL", message)
	case model != "":
		s.note("MODEL", fmt.Sprintf("%s · %s · effort %s", g.Status, plainCodeText(model), plainCodeText(effort)))
		if effort == learn.AutoEffort {
			s.note("EFFORT", "Low for progress and inventory, medium for investigation and synthesis, high after two rejected IR drafts. Inspect calls with show traces.")
		}
	default:
		s.note("MODEL", "This checkpoint has no model information.")
	}
}

// An attached UI has a different launch configuration from the owner of
// the project lock. Never put provider credentials into the steering log.
func (s *codeSession) fireworksConfigured() bool {
	opts := s.settings.options
	return !opts.NoModel && opts.Model == "openai/firerouter" && opts.APIBase != "" && (opts.HasProviderKey() || os.Getenv("OPENAI_API_KEY") != "")
}

type codeWorkerSwitch struct {
	paused learn.GoalState
}

func (s *codeSession) filteredLaunch() bool {
	opts := s.settings.options
	return opts.DiscoverOnly || opts.Explore || opts.Phase != "" || opts.Handoff != "" || s.settings.focus != "" || len(s.settings.milestones) != 0
}

func (s *codeSession) useFireworks(attachOnly bool) error {
	if s.follow || !s.fireworksConfigured() {
		return fmt.Errorf("open code with the Fireworks model, endpoint and API key configured")
	}
	if s.managed {
		s.note("MODEL", "This session already manages a Fireworks worker.")
		return nil
	}
	s.refresh()
	if s.readError != "" {
		return fmt.Errorf("cannot read work status: %s", s.readError)
	}
	active, known := learn.WorkerActive(s.project)
	if !known {
		return fmt.Errorf("cannot determine who owns the worker lock")
	}
	if s.filteredLaunch() {
		return fmt.Errorf("switching requires an unfiltered code session")
	}
	if !active {
		if attachOnly {
			// The previous worker may have been paused deliberately.
			return nil
		}
		_, err := s.submit("/resume")
		return err
	}
	g := s.goal
	if g == nil || g.RunID == "" || !g.Roadmap || g.Focus != "" || g.Status != "waiting" {
		return fmt.Errorf("switching requires an idle, unfiltered roadmap worker")
	}
	run, err := learn.ReadThroughput(s.project)
	if err != nil || run == nil || run.RunID != g.RunID || run.Pin != g.OracleDigest || run.Focus != "" ||
		run.Phase != "" && run.Phase != "all" || run.Closed || run.Model != "" || run.Run.Calls != 0 || run.OpenCalls != 0 || !localGoal(g) {
		return fmt.Errorf("could not confirm an idle local-only worker. Type show model")
	}
	pause := true
	if err := learn.SteerWorkAt(s.project, g, learn.WorkSteering{Paused: &pause}); err != nil {
		return err
	}
	s.switching = &codeWorkerSwitch{paused: *g}
	s.switching.paused.SteeringRevision++
	s.note("MODEL", "Requested a local checkpoint. Fireworks will start after the worker releases the lock.")
	return nil
}

func (s *codeSession) cancelSwitch() error {
	if s.switching == nil {
		return fmt.Errorf("no worker switch is pending")
	}
	expected := &s.switching.paused
	s.switching = nil
	pause := false
	if err := learn.SteerWorkAt(s.project, expected, learn.WorkSteering{Paused: &pause}); err != nil {
		return err
	}
	s.note("MODEL", "Fireworks switch cancelled.")
	return nil
}

// Poll with the ordinary UI tick. A later pause, changed goal, or different
// worker supersedes this request. Never kill or race the current owner.
func (s *codeSession) advanceSwitch() bool {
	expected := &s.switching.paused
	g := s.goal
	if s.readError != "" {
		return false
	}
	if g == nil || g.RunID != expected.RunID || g.SteeringRevision > expected.SteeringRevision {
		s.switching = nil
		s.note("MODEL", "Worker or steering changed. Fireworks switch cancelled.")
		return true
	}
	active, known := learn.WorkerActive(s.project)
	if !known || active {
		return false
	}
	// The worker can write its checkpoint between the UI poll and the
	// lock check. Read the final state again after observing the release.
	g, err := learn.ReadWorkGoal(s.project)
	s.switching = nil
	if err != nil || g == nil || g.RunID != expected.RunID || g.Status != "paused" || g.SteeringRevision != expected.SteeringRevision {
		s.note("MODEL", "Local worker stopped without the expected checkpoint. Check /status before resuming.")
		return true
	}
	pause := false
	if err := learn.SteerWorkAt(s.project, expected, learn.WorkSteering{Paused: &pause}); err != nil {
		s.note("ERROR", err.Error())
		return true
	}
	s.note("MODEL", "Local checkpoint saved. Starting Fireworks.")
	s.start()
	return true
}
