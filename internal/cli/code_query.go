//go:build darwin || linux

package cli

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/learn"
)

// Route status requests before steering. A question cannot turn into a
// worker instruction if the query model fails or the project has no goal.
func progressQuestion(line string) bool {
	q := strings.ToLower(strings.Join(strings.Fields(line), " "))
	if _, ok := discoveryQuery(q); ok {
		return true
	}
	if strings.HasSuffix(q, "?") || strings.HasPrefix(q, "what ") || strings.HasPrefix(q, "why ") || strings.HasPrefix(q, "how many ") {
		return true
	}
	q = strings.TrimSuffix(q, ".")
	switch q {
	case "show model", "show effort", "show worker", "show budget", "show prompts", "show examples":
		return true
	}
	q = strings.TrimPrefix(q, "please ")
	for _, prefix := range []string{"show me ", "show ", "list ", "give me ", "check ", "display "} {
		if strings.HasPrefix(q, prefix) {
			q = strings.TrimPrefix(q, prefix)
			break
		}
	}
	for _, prefix := range []string{"the ", "our ", "current ", "project ", "work ", "roadmap "} {
		q = strings.TrimPrefix(q, prefix)
	}
	for _, subject := range []string{"command coverage", "commands", "api coverage", "executable coverage", "missing capabilities", "missing commands"} {
		if q == subject || strings.HasPrefix(q, subject+" ") {
			return true
		}
	}
	for _, subject := range []string{"exploration", "is it done exploring", "is it still exploring", "has it finished exploring"} {
		if q == subject || strings.HasPrefix(q, subject+" ") {
			return true
		}
	}
	for _, subject := range []string{"progress", "status", "discovery plan", "pending", "milestone", "milestones", "roadmap", "blockers", "what is left", "what's left", "what is blocked", "what's blocked", "how far along", "how is it going", "what is the status", "what's the status"} {
		if q == subject || strings.HasPrefix(q, subject+" ") {
			return true
		}
	}
	return false
}

func (r *codeReport) localSelection(question string) []string {
	q := strings.ToLower(question)
	for _, key := range slices.Sorted(maps.Keys(r.index)) {
		if id, ok := strings.CutPrefix(key, "milestone/"); ok && strings.Contains(q, strings.ToLower(id)) {
			return []string{key}
		}
	}
	switch {
	case strings.Contains(q, "missing capabilit"), strings.Contains(q, "missing command"):
		return []string{"capabilities", "commands"}
	case strings.Contains(q, "coverage"), strings.Contains(q, "command"), strings.Contains(q, "executable"):
		return []string{"commands", "capabilities"}
	case strings.Contains(q, "explor"), strings.Contains(q, "discover"):
		return []string{"exploration", "discovery", "run", "blockers"}
	case strings.Contains(q, "left"), strings.Contains(q, "pending"), strings.Contains(q, "remaining"):
		return []string{"roadmap", "pending", "discovery", "exploration", "blockers"}
	case strings.Contains(q, "mileston"), strings.Contains(q, "roadmap"):
		return []string{"roadmap", "milestones"}
	case strings.Contains(q, "blocked"), strings.Contains(q, "blocker"), strings.Contains(q, "stuck"), strings.Contains(q, "waiting"):
		return []string{"run", "blockers"}
	default:
		return []string{"roadmap", "checkpoint", "run", "discovery", "exploration", "commands", "blockers"}
	}
}

// The review, executable plan and reason for waiting are separate facts.
// Preserve them even if the query model selects just the worker status.
func (r *codeReport) answerSections(keys, local []string) []string {
	var required []string
	switch {
	case len(local) > 0 && local[0] == "exploration":
		required = local
	case len(local) > 0 && (local[0] == "commands" || local[0] == "capabilities"):
		required = local
	case slices.Contains(local, "pending"):
		required = []string{"discovery", "exploration"}
	}
	for _, section := range required {
		if len(r.rows[section]) > 0 && !slices.Contains(keys, section) {
			keys = append(keys, section)
		}
	}
	return keys
}

type codeQueryResult struct {
	id         uint64
	lines      []codeLine
	label      string
	milestones bool
}

func (s *codeSession) queryProgress(question string, localOnly bool) {
	s.followLatest()
	s.refresh()
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancelQuery = cancel
	s.report = true
	s.panel = []codeLine{{s.clock, "QUERY", "Reading local progress…"}}
	s.queryLabel = "Reading progress"
	id, project, opts, events := s.queryID, s.project, s.settings.options, s.done
	goal, stage, probes := s.goal, s.log.stage, s.log.preflight
	// The progress selector runs outside the worker's request meter. It
	// must never bypass a worker budget or an explicit local-only session.
	localOnly = localOnly || opts.NoModel || localGoal(goal) || opts.MaxModelCalls != 0 || opts.StopAfterUSD != 0 || opts.ModelScope == "acquisition"
	if goal != nil && goal.Run != nil && goal.Run.Effort != "" && !s.follow {
		opts.Effort = goal.Run.Effort
	}
	s.worker.Add(1)
	go func() {
		defer s.worker.Done()
		defer cancel()
		r := readCodeReport(project, goal, stage, probes)
		local := r.localSelection(question)
		send := func(keys []string, label string) {
			keys = r.answerSections(keys, local)
			lines := []codeLine{{r.at, "QUERY", question}}
			for _, key := range keys {
				rows := r.rows[key]
				if key == "blockers" && slices.Contains(keys, "roadmap") && len(rows) > 2 {
					rows = rows[:2]
				}
				lines = append(lines, rows...)
			}
			result := codeQueryResult{id: id, lines: lines, label: label}
			wantPlan := slices.Contains(keys, "milestones") || strings.Contains(strings.ToLower(question), "mileston") && slices.Contains(local, "milestones")
			result.milestones = wantPlan && local[0] != "exploration"
			select {
			case events <- result:
			case <-ctx.Done():
			}
		}
		if localOnly || r.localOnly || opts.Model == "" && opts.LM == nil {
			send(local, "Local snapshot")
			return
		}
		send(local, "Local snapshot  ·  Asking DSPi…")
		keys, err := learn.SelectProgress(ctx, opts, question, r.index)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				send(local, "Local snapshot  ·  DSPi unavailable")
			}
			return
		}
		send(keys, "DSPi  ·  Saved evidence at "+r.at.Format(time.TimeOnly))
	}()
}

func (s *codeSession) onEvent(event any) bool {
	// Sumi interprets false here as quit. Unlike OnTick, an unchanged
	// snapshot or a late reply after closing the pane must keep running.
	switch result := event.(type) {
	case *codeMeasurement:
		s.showMeasurement(result)
	case codeCopyDone:
		if result.id != s.copyID {
			return true
		}
		s.cancelCopy = nil
		if result.err != nil {
			s.copyViaTerminal(result.text)
		} else {
			s.copyStatus("Copied selection to clipboard")
		}
	case coverageResult:
		s.applyCoverage(result)
	case codeWorkDone:
		s.onWorkDone(result)
	case codeQueryResult:
		if result.id != s.queryID || !s.report {
			return true
		}
		if result.milestones {
			// Bind the pane to the current project. A late model response
			// must never replace newer checkpoint counts with a snapshot.
			s.showMilestones()
		} else {
			s.panel, s.queryLabel = result.lines, result.label
		}
	}
	return true
}
