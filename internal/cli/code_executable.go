//go:build darwin || linux

package cli

import (
	"fmt"
	"slices"

	"github.com/wallyqs/boundaries.dev/learn"
)

const executableLabel = "Executable checks"

func (s *codeSession) showExecutable() {
	s.followLatest()
	s.landing, s.asking = nil, false
	s.report, s.queryLabel = true, executableLabel
	s.refreshExecutable()
}

func (s *codeSession) refreshExecutable() bool {
	var rows []codeLine
	add := func(phase, text string) { rows = append(rows, codeLine{phase: phase, text: plainCodeText(text)}) }
	st, err := learn.ReadExecutable(s.project)
	switch {
	case err != nil:
		add("DETAIL", err.Error())
	case !learn.BuiltinExecutable(s.project):
		add("QUERY", "See /commands for configured driver coverage.")
	case st == nil:
		add("QUERY", "Command runners")
		add("DETAIL", "No executable checks recorded for this pin.")
	default:
		passed, total := st.CheckCounts("")
		add("QUERY", fmt.Sprintf("Command runners · %s · %d/%d", st.Status, passed, total))
		add("SOURCE", fmt.Sprintf("%s:%d · %s", st.Profile.Entry.Source, st.Profile.Entry.Line, st.Profile.Builder))
		for _, runner := range st.Runners {
			label := runner.Artifact + " · offline"
			if request := st.Profile.RequestFor(runner.Target); request != "" {
				label = runner.Artifact + " · @" + request + " → HTTP/1"
			}
			passed, total := st.CheckCounts(runner.Target)
			add("RUNNER", fmt.Sprintf("%d/%d  %s", passed, total, label))
		}
		for _, c := range st.Checks {
			switch {
			case st.Status == "stale":
				add("PENDING", c.Label()+" · recheck")
			case c.Passed():
				add("READY", c.Label())
			case c.Problem != "":
				add("DETAIL", c.Label()+" · "+c.Problem)
			default:
				add("PENDING", c.Label())
			}
		}
		add("DETAIL", st.Detail)
	}
	if !s.follow && learn.BuiltinExecutable(s.project) {
		add("›", "/executable build")
		if st != nil && st.Status == "paused" {
			add("›", "/measurement")
		}
	}
	changed := !slices.Equal(s.panel, rows)
	s.panel = rows
	return changed
}

func (s *codeSession) buildExecutable(review bool) error {
	if s.follow {
		return fmt.Errorf("follow mode is read-only")
	}
	if !learn.BuiltinExecutable(s.project) {
		return fmt.Errorf("the built-in executable needs a supported target without an existing synthesis driver")
	}
	if s.measurement != nil || s.switching != nil {
		return fmt.Errorf("finish the pending approval or worker switch first")
	}
	if s.managed {
		if !learn.CanQueueExecutable(s.project) || s.filteredLaunch() || s.settings.options.StartDiscover {
			return fmt.Errorf("use /executable build when this worker is idle")
		}
		if err := learn.RequestExecutable(s.project); err != nil {
			return err
		}
		s.note("WORK", "Executable requested for the next implementation checkpoint.")
		s.showExecutable()
		return nil
	}
	if s.configProblem != "" {
		return fmt.Errorf("review /config before launching work")
	}
	// start snapshots the settings synchronously. Never pin future
	// /resume calls to this one-shot executable phase.
	prev := s.settings
	defer func() { s.settings = prev }()
	s.settings.milestones, s.settings.focus = nil, ""
	o := &s.settings.options
	o.Phase, o.Handoff = "executable", ""
	o.Explore, o.DiscoverOnly, o.StartDiscover = false, false, false
	o.ReviewMeasurement = review
	s.showExecutable()
	s.start()
	return nil
}
