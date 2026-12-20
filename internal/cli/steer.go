package cli

import (
	"fmt"
	"strings"

	"github.com/wallyqs/boundaries.dev/learn"
)

// Match complete commands only. Longer guidance and questions about RLM
// should never change how the next checkpoint runs.
func plannerShortcut(line string) string {
	switch strings.TrimSuffix(strings.ToLower(strings.Join(strings.Fields(line), " ")), ".") {
	case "use rlm", "/rlm":
		return "rlm"
	case "use react", "/react":
		return "react"
	case "use default planners":
		return "default"
	}
	return ""
}

func effortShortcut(line string) string {
	switch strings.TrimSuffix(strings.ToLower(strings.Join(strings.Fields(line), " ")), ".") {
	case "use automatic effort", "use auto effort":
		return learn.AutoEffort
	case "use low effort":
		return "low"
	case "use medium effort":
		return "medium"
	case "use high effort":
		return "high"
	case "use default effort":
		return "default"
	}
	return ""
}

func runWorkSteer(args []string) error {
	fs := newFlags("work steer")
	effort := fs.String("effort", "", "reasoning effort at the next checkpoint (auto, low, medium, high or default)")
	mode := fs.String("mode", "", "switch work to discover or implement at the next checkpoint")
	planner := fs.String("planner", "", "milestone planner at the next checkpoint (react, rlm or default to restore launch settings)")
	review := fs.String("review-planner", "", "interface and capability review planner (react, rlm or default). RLM requires Deno 2")
	var prefer, deferSymbols, undefer multiFlag
	fs.Var(&prefer, "prefer", "try this oracle symbol first (repeatable)")
	fs.Var(&deferSymbols, "defer", "leave this oracle symbol pending (repeatable)")
	fs.Var(&undefer, "undefer", "allow this deferred oracle symbol again (repeatable)")
	clear := fs.Bool("clear-guidance", false, "clear the saved advisory guidance")
	clearPreferences := fs.Bool("clear-preferences", false, "restore default symbol priority")
	pause := fs.Bool("pause", false, "pause work at its next checkpoint")
	resume := fs.Bool("resume", false, "clear a steering pause before rerunning work")
	pauseRepair := fs.Bool("pause-before-repair", false, "pause before invoking the general project repair hook")
	allowRepair := fs.Bool("allow-repair", false, "clear the pause-before-repair constraint")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("usage: boundaries work steer [flags] [\"guidance\"]; place flags before the quoted guidance")
	}
	if *pause && *resume || *pauseRepair && *allowRepair {
		return fmt.Errorf("pause and resume controls require separate updates")
	}
	update := learn.WorkSteering{
		Mode: *mode, Planner: *planner, ReviewPlanner: *review, Effort: *effort,
		Guidance: fs.Arg(0), ClearGuidance: *clear, ClearPreferences: *clearPreferences,
		Prefer: prefer, Defer: deferSymbols, Undefer: undefer,
	}
	if name := effortShortcut(update.Guidance); name != "" {
		if update.Effort != "" && update.Effort != name {
			return fmt.Errorf("conflicting steering effort")
		}
		update.Effort, update.Guidance = name, ""
	}
	if name := plannerShortcut(update.Guidance); name != "" {
		if update.Planner != "" && update.Planner != name || update.ReviewPlanner != "" && update.ReviewPlanner != name {
			return fmt.Errorf("conflicting steering planners")
		}
		update.Planner, update.ReviewPlanner, update.Guidance = name, name, ""
	}
	if action := learn.SteeringMode(update.Guidance); action != "" {
		if update.Mode != "" && update.Mode != action {
			return fmt.Errorf("conflicting steering modes")
		}
		update.Mode, update.Guidance = action, ""
	}
	if *pause || *resume {
		update.Paused = pause
	}
	if *pauseRepair || *allowRepair {
		update.PauseBeforeRepair = pauseRepair
	}
	m, err := project()
	if err != nil {
		return err
	}
	if err := learn.SteerWork(m, update); err != nil {
		return err
	}
	fmt.Println("Queued steering for the saved work goal. It takes effect at the next work checkpoint.")
	return nil
}
