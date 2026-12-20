//go:build darwin || linux

package cli

import (
	"fmt"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
)

// The bottom grid and tab completion share the same vocabulary. Only
// literal choices belong here. Never complete from history or credentials.
type codeCommandItem struct {
	name, args, hint string
	edit             bool // unavailable in a read-only question
}

var codeCommands = []codeCommandItem{
	{"/help", "", "Browse commands and keyboard shortcuts", false},
	{"/traces", "[errors|runs|for TEXT]", "Inspect DSPi calls and conversations", false},
	{"/config", "[set KEY VALUE]", "Inspect project settings", false},
	{"/milestones", "", "Follow the live roadmap", false},
	{"/executable", "[build]", "Show the generated binary and its checks", false},
	{"/progress", "[QUESTION]", "Review saved progress with DSPi", false},
	{"/plan", "[GROUP]", "Inspect proposals by group, file, function or option", false},
	{"/exploration", "", "Follow source review and proposed tests", false},
	{"/commands", "[TEXT]", "Inspect bindings and accepted scenarios", false},
	{"/missing", "[TEXT]", "Inspect missing capabilities", false},
	{"/model", "", "Inspect the worker, model and budget", false},
	{"/status", "", "Show the saved goal and steering revision", true},
	{"/prompts", "", "Browse examples of questions and steering", false},
	{"/ask", "QUESTION", "Ask about milestones, current work or blockers", false},
	{"/steer", "TEXT", "Queue literal guidance for the next checkpoint", true},
	{"/discover", "", "Discover behaviors before implementing them", true},
	{"/implement", "", "Implement the saved plan", true},
	{"/pause", "", "Pause at a checkpoint", true},
	{"/resume", "", "Start or resume work", true},
	{"/prefer", "SYMBOL …", "Prioritize oracle symbols", true},
	{"/defer", "SYMBOL …", "Leave symbols pending", true},
	{"/undefer", "SYMBOL …", "Restore deferred symbols", true},
	{"/rlm", "", "Use RLM for both planners", true},
	{"/react", "", "Use ReAct for both planners", true},
	{"/planner", "NAME", "Choose a milestone planner", true},
	{"/review-planner", "NAME", "Choose a review planner", true},
	{"/effort", "[LEVEL]", "Inspect or change model effort", false},
	{"/fireworks", "", "Switch an idle local worker to paid inference", true},
	{"/cancel-switch", "", "Withdraw a pending Fireworks switch", true},
	{"/measurement", "", "Review oracle measurement permission", true},
	{"/approve", "", "Allow measurement for this pin", true},
	{"/deny", "", "Decline measurement for this pin", true},
	{"/clear", "log|steering", "Clear the display or steering guidance", true},
	{"/logs", "", "Return to live events", false},
	{"/home", "", "Show the Orbit knot", true},
	{"/quit", "", "Close the frontend", true},
	{"/examples", "", "Browse example prompts", false},
	{"/coverage", "", "Inspect executable coverage", false},

	{"/traces errors", "", "Show failed calls", false},
	{"/executable build", "", "Build and compare command runners", true},
	{"/traces runs", "", "Browse previous runs", false},
	{"/traces for", "TEXT", "Filter by symbol, stage, module, tool or call ID", false},
	{"/config fireworks", "", "Save Fireworks defaults using environment references", true},
	{"/config set", "KEY VALUE", "Save a project default", true},
	{"/config unset", "KEY", "Restore a launch default", true},
	{"/config reload", "", "Reload the file and project .env", true},
	{"/config show", "", "Inspect the next worker launch", false},
	{"/clear log", "", "Clear the local display", false},
	{"/clear steering", "", "Clear guidance and hide earlier steering messages", true},
	{"/effort auto", "", "Choose effort by task", true},
	{"/effort low", "", "Use low effort", true},
	{"/effort medium", "", "Use medium effort", true},
	{"/effort high", "", "Use high effort", true},
	{"/effort default", "", "Restore launch effort", true},
}

type codeCommandMenu struct {
	help, dismissed bool
	index, pageSize int
}

func (s *codeSession) commandMatches() []codeCommandItem {
	if s.follow && !s.asking || s.landing != nil || s.draft.at != len(s.draft.parts) {
		return nil
	}
	if !s.menu.help && (s.draft.at == 0 || s.draft.parts[0].Value != "/") {
		return nil
	}
	prefix := strings.ToLower(s.draft.text())
	group := prefix[:strings.LastIndexByte(prefix, ' ')+1]
	var matches []codeCommandItem
	add := func(c codeCommandItem) {
		if (!s.follow || !c.edit) && c.name != prefix && strings.HasPrefix(c.name, prefix) &&
			strings.LastIndexByte(c.name, ' ') == len(group)-1 {
			matches = append(matches, c)
		}
	}
	switch group {
	case "/config set ", "/config unset ":
		args := ""
		if group == "/config set " {
			args = "VALUE"
		}
		for _, key := range configKeys {
			add(codeCommandItem{group + key, args, "Project default", true})
		}
	case "/planner ", "/review-planner ":
		for _, value := range []string{"react", "rlm", "default"} {
			add(codeCommandItem{group + value, "", "Select planner", true})
		}
	default:
		for _, c := range codeCommands {
			// /plan is complete, even though /planner shares its prefix.
			if c.name == prefix {
				return nil
			}
			add(c)
		}
	}
	return matches
}

// Completion only edits the draft. Even /approve, /fireworks or /quit
// must be submitted as a complete command in a separate keystroke.
func (s *codeSession) commandKey(key ui.Key) bool {
	if key.Ctrl || key.Meta || key.Shift && !key.Tab || s.menu.dismissed && !key.Tab {
		return false
	}
	if !(key.Escape || key.UpArrow || key.DownArrow || key.PageUp || key.PageDown || key.Tab || key.Return) {
		return false
	}
	items := s.commandMatches()
	if len(items) == 0 {
		return false
	}
	m := &s.menu
	m.dismissed = false
	switch {
	case key.Escape:
		*m = codeCommandMenu{dismissed: true}
	case key.PageUp:
		m.index = max(0, m.index-max(1, m.pageSize))
	case key.PageDown:
		m.index = min(len(items)-1, m.index+max(1, m.pageSize))
	case key.UpArrow || key.Shift && key.Tab:
		m.index = (m.index + len(items) - 1) % len(items)
	case key.DownArrow:
		m.index = (m.index + 1) % len(items)
	default:
		c := items[m.index%len(items)]
		text := c.name
		if c.args != "" && !strings.HasPrefix(c.args, "[") {
			text += " "
		}
		s.draft.set(text)
		*m = codeCommandMenu{}
	}
	return true
}

// Reserve space above the prompt, leaving the live log and any side pane
// visible. Cells are ASCII command names. Fill down so ↑ and ↓ follow them.
func (s *codeSession) commandGrid(width, available int) ([]*ui.Node, string) {
	if s.menu.dismissed || available < 3 {
		return nil, ""
	}
	items := s.commandMatches()
	if len(items) == 0 {
		return nil, ""
	}
	cell := 18
	for _, c := range items {
		cell = max(cell, len(c.name)+3)
	}
	cols := max(1, min(6, width/cell))
	cell = width / cols
	var shortcuts []string
	if s.menu.help && available >= 9 {
		shortcuts = []string{"Ctrl+P/N history · Ctrl+A/E start/end · Ctrl+K/Y cut/yank · Ctrl+L clear",
			"Drag then y or Ctrl+C copy · Ctrl+C exit · Ctrl+Z suspend · Shift+↑↓ scroll"}
	}
	rows := min(9, max(1, available/2-len(shortcuts)), (len(items)+cols-1)/cols)
	m := &s.menu
	m.index %= len(items)
	m.pageSize = rows * cols
	first := m.index / m.pageSize * m.pageSize
	current := items[m.index]
	heading := fmt.Sprintf("Commands  %d/%d", m.index+1, len(items))
	lines := []*ui.Node{ui.Text(codeRowStyle(),
		ui.Span(ui.Style{"color": codeAccent, "bold": true}, heading),
		ui.Span(ui.Style{"color": codeBorder}, " "+strings.Repeat("─", max(0, width-len(heading)-1))))}
	for r := range rows {
		var parts []any
		for col := range cols {
			i := first + col*rows + r
			if i >= len(items) {
				break
			}
			label := items[i].name
			style := ui.Style{"color": codeCommand}
			pointer := "  "
			if i == m.index {
				pointer, style["inverse"], style["bold"] = "› ", true, true
			}
			parts = append(parts, ui.Span(ui.Style{"color": codeAccent}, pointer),
				ui.Span(style, label), strings.Repeat(" ", max(0, cell-len(label)-2)))
		}
		if len(parts) != 0 {
			lines = append(lines, ui.Text(codeRowStyle(), parts...))
		}
	}
	for _, keys := range shortcuts {
		lines = append(lines, ui.Text(ui.Style{"wrap": "truncate", "color": codeMuted}, keys))
	}
	usage := strings.TrimSpace(current.name + " " + current.args)
	lines = append(lines, ui.Text(codeRowStyle(),
		ui.Span(ui.Style{"color": codeAccent}, usage+"  "),
		ui.Span(ui.Style{"color": codeMuted}, current.hint)))
	footer := "↑↓ select · Tab complete · Esc close"
	if m.pageSize < len(items) {
		footer += " · PgUp/PgDn more"
	}
	return lines, footer
}
