//go:build darwin || linux

package cli

import "github.com/wallyqs/boundaries.dev/learn"

// Examples are local UI content. Never send them to a planner or use
// a model to decide whether a control should run.
func (s *codeSession) showPrompts() {
	s.followLatest()
	s.asking = false
	s.report, s.queryLabel = true, "Prompt examples"
	group := func(title string, prompts ...string) {
		s.panel = append(s.panel, codeLine{phase: "QUERY", text: title})
		for _, prompt := range prompts {
			s.panel = append(s.panel, codeLine{phase: "›", text: prompt})
		}
	}
	group("Inspect the worker", "show model", "show budget", "show progress", "show milestones", "what is blocked?", "why is DSPi disabled?")
	group("Inspect project settings", "/config")
	if learn.BuiltinExecutable(s.project) {
		group("Inspect the command runners", "/executable")
	}
	group("Review discovery", "show plan", "show exploration")
	if s.project.Synthesis != nil {
		group("Inspect coverage", "show commands", "show missing capabilities")
		if s.coverage != nil && len(s.coverage.Operations) > 0 {
			name := plainCodeText(s.coverage.Operations[0].Name)
			group("Inspect an operation", "show command coverage for "+name, "show missing capabilities for "+name)
		}
	}
	group("Inspect DSPi calls", "show traces", "show traces for driver", "show failed traces", "show trace runs")
	if s.follow {
		group("Press ? to ask in read-only mode", "show logs")
		return
	}
	group("Save project settings", "/config fireworks", "/config set effort auto", "/config set trace-llm errors", "/config unset effort", "/config reload")
	if learn.BuiltinExecutable(s.project) {
		group("Build and compare command runners", "/executable build")
	}
	if s.measurement != nil {
		group("Decide for the displayed oracle pin", "/measurement", "allow measurement", "decline measurement")
	} else if canReviewMeasurement(s.project) && !s.managed {
		group("Review measurement permission", "/measurement")
	}
	if s.fireworksConfigured() && !s.filteredLaunch() {
		group("Switch an idle local worker to paid inference", "use Fireworks", "/cancel-switch")
	}
	group("Choose effort", "use automatic effort", "use low effort", "use medium effort", "use high effort", "/effort default")
	group("Choose a planner", "use ReAct", "use RLM", "/planner react", "/review-planner rlm", "use default planners")
	group("Discover, then implement", "discover first", "implement plan")
	if s.project.Synthesis != nil {
		group("Focus synthesis", "synthesize missing adapters", "focus on executable commands")
	}
	if g := s.goal; g != nil && g.Blocker != nil && len(g.Blocker.Symbols) > 0 {
		symbol := plainCodeText(g.Blocker.Symbols[0])
		group("Prioritize a pending symbol", "/prefer "+symbol, "/defer "+symbol, "/undefer "+symbol)
	}
	group("Guide a planner", "/steer Compare error cases first")
	group("Control work", "/status", "pause work", "resume work", "clear steering")
	group("Navigate", "/home", "show logs", "/clear log", "/help", "/quit")
}
