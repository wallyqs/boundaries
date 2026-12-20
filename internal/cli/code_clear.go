//go:build darwin || linux

package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/learn"
)

func (s *codeSession) clearScreen() {
	s.clearLogAt = time.Now()
	s.activity = nil
	s.scroll, s.snapshot = 0, nil
}

func steeringInput(text string) bool {
	if _, ok := traceCommand(text); ok {
		return false
	}
	if learn.SteeringMode(text) != "" || plannerShortcut(text) != "" || effortShortcut(text) != "" {
		return true
	}
	if strings.HasPrefix(text, "/") {
		if text == "/effort" {
			return false
		}
		command, _, _ := strings.Cut(text, " ")
		switch command {
		case "/steer", "/planner", "/review-planner", "/effort", "/prefer", "/defer", "/undefer", "/pause", "/resume":
			return true
		}
		return false
	}
	return !progressQuestion(text)
}

func isSteeringLine(line codeLine) bool {
	return line.phase == "STEER" || line.phase == "YOU" && steeringInput(line.text) ||
		line.phase == "STATUS" && strings.Contains(line.text, "Steering revision")
}

func (s *codeSession) clearMessages(which string) error {
	switch which {
	case "log", "logs":
		s.clearScreen()
		return nil
	case "", "steering", "guidance":
	default:
		return fmt.Errorf("use /clear steering or /clear log")
	}
	if s.follow {
		return fmt.Errorf("clearing steering is unavailable in follow mode")
	}
	if s.switching != nil {
		return fmt.Errorf("wait for the worker switch or use /cancel-switch first")
	}
	s.refresh()
	if s.readError != "" {
		return fmt.Errorf("cannot read work status: %s", s.readError)
	}
	if s.goal != nil && s.goal.Status != "complete" {
		if err := learn.SteerWork(s.project, learn.WorkSteering{ClearGuidance: true}); err != nil {
			return err
		}
		s.refresh()
		s.note("CLEARED", "Guidance cleared for the next checkpoint. Pause and symbol settings are unchanged.")
	} else {
		s.note("CLEARED", "Steering messages hidden. No active goal to update.")
	}
	s.clearSteeringAt = time.Now()
	s.scroll, s.snapshot = 0, nil
	s.history = slices.DeleteFunc(s.history, steeringInput)
	s.historyPos = len(s.history)
	s.unsubmitted, s.unsubmittedAt = "", 0
	return nil
}
