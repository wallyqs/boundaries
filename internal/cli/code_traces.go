//go:build darwin || linux

package cli

import (
	"fmt"
	"image"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
	"github.com/wallyqs/boundaries.dev/learn"
)

// The list cursor uses item units. A detail view keeps its own line offset
// and reads a single conversation only when the user selects that tab.
type codeTraces struct {
	run      string // Empty follows the worker across restarts.
	fallback string // Newest saved trace when no worker has a checkpoint.
	match    string
	page     *learn.TracePage
	history  []int64
	items    []int // indexes into page.Calls or a page navigation action
	errors   bool
	matched  int
	failures int
	choosing bool
	runs     []learn.TraceRun
	err      string
	top      int
	detail   *learn.TraceCall
	selected int
	tab      int
	blocks   []learn.TraceBlock
	lines    []codeLine
	width    int

	// Visible list geometry, in pane rows, from the last rendered frame.
	firstRow, rowsPerItem, visibleEnd int
}

const (
	traceNewer = -1
	traceOlder = -2
)

func traceCommand(line string) (string, bool) {
	q := strings.TrimSuffix(strings.ToLower(strings.Join(strings.Fields(line), " ")), "?")
	switch q {
	case "show traces", "show the traces", "show dspi traces", "/traces":
		return "", true
	case "show failed traces", "show traces errors", "/traces errors":
		return "errors", true
	case "show trace runs", "show traces runs", "/traces runs":
		return "runs", true
	}
	if cmd, text, ok := strings.Cut(q, " for "); ok && (cmd == "show traces" || cmd == "/traces") {
		return "for " + text, true
	}
	return "", false
}

func (s *codeSession) openTraces(mode string) {
	s.followLatest()
	s.report, s.asking = true, false
	_, match, _ := strings.Cut(mode, "for ")
	s.traces = &codeTraces{errors: mode == "errors", match: match}
	if mode == "runs" {
		s.chooseTraceRun()
		return
	}
	if s.goal == nil || s.goal.RunID == "" {
		if runs, err := learn.ReadTraceRuns(s.project); err != nil {
			s.traces.err = err.Error()
		} else if len(runs) > 0 {
			s.traces.fallback = runs[0].ID
		}
	}
	s.refreshTraces()
}

func (s *codeSession) chooseTraceRun() {
	t := s.traces
	runs, err := learn.ReadTraceRuns(s.project)
	t.choosing, t.runs, t.err = true, runs, ""
	if err != nil {
		t.err = err.Error()
	}
	t.top, s.scroll = 0, 0
	// Always offer the current worker, even before its first model call.
	if s.goal != nil && s.goal.RunID != "" {
		t.runs = slices.DeleteFunc(t.runs, func(r learn.TraceRun) bool { return r.ID == s.goal.RunID })
		t.runs = append([]learn.TraceRun{{ID: s.goal.RunID}}, t.runs...)
	}
}

func (t *codeTraces) list() {
	t.items, t.matched, t.failures = nil, 0, 0
	if len(t.history) > 0 {
		t.items = append(t.items, traceNewer)
	}
	if t.page == nil {
		return
	}
	for i, c := range t.page.Calls {
		if !t.matches(c) {
			continue
		}
		t.matched++
		if c.Failed() {
			t.failures++
		} else if t.errors {
			continue
		}
		t.items = append(t.items, i)
	}
	if t.page.Before > 0 {
		t.items = append(t.items, traceOlder)
	}
}

func (t *codeTraces) matches(c learn.TraceCall) bool {
	if t.match == "" {
		return true
	}
	contains := func(text string) bool { return strings.Contains(strings.ToLower(text), t.match) }
	return contains(c.Symbol) || contains(c.Stage) || contains(c.Module) || contains(c.Planner) || contains(c.ID) || contains(c.ModuleID) ||
		slices.ContainsFunc(c.Tools, func(tool learn.TraceTool) bool { return contains(tool.Name) })
}

func (t *codeTraces) call(i int) *learn.TraceCall {
	if i < 0 || i >= len(t.items) || t.items[i] < 0 {
		return nil
	}
	return &t.page.Calls[t.items[i]]
}

func (s *codeSession) refreshTraces() bool {
	t := s.traces
	// A press holds the frame. Keep its item indexes stable until the
	// release so a new call cannot steal the click.
	if s.selection != nil || t.choosing || t.detail != nil || len(t.history) > 0 {
		return false
	}
	id := t.run
	if id == "" && s.goal != nil {
		id = s.goal.RunID
	}
	if id == "" {
		id = t.fallback
	}
	if id == "" {
		if t.page == nil {
			return false
		}
		t.page, t.items, t.err = nil, nil, ""
		t.top, s.scroll = 0, 0
		return true
	}
	page, err := learn.ReadTracePage(s.project, id, 0, t.page)
	if err != nil {
		if t.page != nil && t.page.RunID != id {
			t.page, t.items, s.scroll = nil, nil, 0
		}
		if t.err == err.Error() {
			return false
		}
		t.err = err.Error()
		return true
	}
	if page == t.page && t.err == "" {
		return false
	}
	t.err = ""
	// At the top follow new calls. Once the user moves, keep the same
	// visible call selected even if multiple turns arrive on a single tick.
	var anchor string
	if s.scroll > 0 {
		if c := t.call(s.scroll); c != nil && c.RunID == id {
			anchor = c.ID
		}
	}
	t.page = page
	t.list()
	s.scroll = 0
	if anchor != "" {
		for i := range t.items {
			if c := t.call(i); c != nil && c.ID == anchor {
				s.scroll = i
				break
			}
		}
	}
	if s.scroll == 0 {
		t.top = 0
	}
	return true
}

func (s *codeSession) clickTrace(p image.Point) {
	t := s.traces
	if !s.report || t == nil || t.detail != nil || t.rowsPerItem == 0 {
		return
	}
	pane := s.screen.pane()
	row := p.Y - pane.Min.Y - t.firstRow
	if !p.In(pane) || row < 0 {
		return
	}
	index := t.top + row/t.rowsPerItem
	if index < t.visibleEnd {
		s.scroll = index
		s.selectTrace()
	}
}

func (s *codeSession) selectTrace() {
	t := s.traces
	if t.choosing {
		if s.scroll >= len(t.runs) {
			return
		}
		id := t.runs[s.scroll].ID
		if s.goal != nil && s.goal.RunID == id {
			id = ""
		}
		s.traces = &codeTraces{run: id, errors: t.errors, match: t.match}
		s.scroll = 0
		s.refreshTraces()
		return
	}
	if s.scroll >= len(t.items) {
		return
	}
	if c := t.call(s.scroll); c != nil {
		t.detail, t.selected = c, s.scroll
		s.showTraceTab(0)
		return
	}
	history := t.history
	if t.items[s.scroll] == traceOlder {
		history = append(history, t.page.Before)
	} else {
		history = history[:len(history)-1]
	}
	var end int64
	if len(history) > 0 {
		end = history[len(history)-1]
	}
	page, err := learn.ReadTracePage(s.project, t.page.RunID, end, nil)
	if err != nil {
		t.err = err.Error()
		return
	}
	if page == nil {
		history = nil
	}
	t.page, t.history, t.err = page, history, ""
	t.list()
	t.top, s.scroll = 0, 0
	if len(history) > 0 && len(t.items) > 1 {
		s.scroll = 1
	}
}

func (s *codeSession) showTraceTab(tab int) {
	t := s.traces
	s.scroll, t.tab, t.width, t.lines, t.blocks = 0, tab, 0, nil, nil
	if tab == 0 {
		return
	}
	side := "response"
	if tab == 2 {
		side = "request"
	}
	blocks, err := t.detail.ReadPayload(s.project, side)
	if err != nil {
		blocks = []learn.TraceBlock{{Label: "Unavailable", Text: err.Error()}}
	} else if len(blocks) == 0 {
		text := "No conversation text was recorded."
		if side == "response" && t.detail.ResponseFile == "" || side == "request" && t.detail.RequestFile == "" {
			text = "This " + side + " was not captured. For future successful calls, start the worker with --trace-llm=all."
		}
		blocks = []learn.TraceBlock{{Label: "No saved " + side, Text: text}}
	}
	t.blocks = blocks
}

func (s *codeSession) traceKey(key ui.Key) bool {
	if key.Ctrl || key.Meta || key.Shift && !key.Tab || s.snapshot != nil && key.Escape ||
		len(s.draft.parts) != 0 && !key.Escape {
		return false
	}
	t := s.traces
	switch {
	case key.Escape || key.LeftArrow:
		switch {
		case t.detail != nil:
			t.detail, t.lines, t.blocks = nil, nil, nil
			s.scroll = t.selected
			s.refreshTraces()
		case t.choosing:
			s.followLatest()
		case key.LeftArrow:
			s.chooseTraceRun()
		default:
			s.followLatest()
		}
	case key.Tab:
		if t.detail != nil {
			step := 1
			if key.Shift {
				step = 2
			}
			s.showTraceTab((t.tab + step) % 3)
		} else if !t.choosing {
			t.errors = !t.errors
			t.list()
			t.top, s.scroll = 0, 0
		}
	case key.Return || key.RightArrow:
		if t.detail == nil {
			s.selectTrace()
		} else {
			s.showTraceTab((t.tab + 1) % 3)
		}
	case key.UpArrow:
		s.scrollPanel(-1)
	case key.DownArrow:
		s.scrollPanel(1)
	case key.Home:
		s.scroll = 0
	case key.End:
		s.scroll = s.panelMax
	default:
		return false
	}
	return true
}

func (t *codeTraces) footer(mouse bool) string {
	open := "Enter"
	if mouse {
		open = "Click or Enter"
	}
	switch {
	case t.choosing:
		return "↑↓ choose run · " + open + " to open · Esc close"
	case t.detail != nil:
		return "Tab details / response / request · ↑↓ scroll · PgUp/PgDn page · Esc back"
	default:
		filter := "errors"
		if t.errors {
			filter = "all"
		}
		return fmt.Sprintf("↑↓ select · %s to inspect · Tab %s · ← runs · Esc close", open, filter)
	}
}
