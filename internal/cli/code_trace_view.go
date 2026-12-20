//go:build darwin || linux

package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	sumi "github.com/wallyqs/boundaries.dev/internal/sumi"
	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
	"github.com/wallyqs/boundaries.dev/learn"
)

func traceText(text string) string {
	return strings.ReplaceAll(plainCodeText(text), "\n", " ")
}

func traceCount(n int, unit string) string {
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

func traceModule(c *learn.TraceCall) string {
	if c.ModuleCall > 0 {
		return fmt.Sprintf("%s #%d", c.Module, c.ModuleCall)
	}
	if c.Module != "" {
		return c.Module
	}
	switch c.Planner {
	case "react":
		return "ReAct"
	case "rlm":
		return "RLM"
	}
	return ""
}

func traceTokens(c *learn.TraceCall) string {
	value := func(n any) string {
		if n == nil {
			return "–"
		}
		return fmt.Sprint(n)
	}
	text := value(c.InputTokens) + " in · " + value(c.OutputTokens) + " out"
	if c.ReasoningTokens != nil {
		text += " · " + value(c.ReasoningTokens) + " reasoning"
	}
	return text
}

func traceDuration(ms int64) string {
	if ms == 0 {
		return "<1ms"
	}
	d := time.Duration(ms) * time.Millisecond
	if d >= time.Second {
		d = d.Round(time.Millisecond * 10)
	}
	return d.String()
}

func traceModel(c *learn.TraceCall) string {
	if model, ok := c.ResponseModel.(string); ok && model != "" {
		return model
	}
	return c.Model
}

func (s *codeSession) pendingTrace() string {
	t, c := s.traces, s.log.call
	if s.goal == nil || s.goal.Status != "running" || t.run != "" || len(t.history) > 0 ||
		c.CallID == "" || c.RunID != s.goal.RunID {
		return ""
	}
	if t.page != nil && slices.ContainsFunc(t.page.Calls, func(row learn.TraceCall) bool { return row.ID == c.CallID }) {
		return ""
	}
	elapsed := max(time.Duration(0), s.clock.Sub(c.Time)).Round(time.Second)
	return fmt.Sprintf("● Running %s  %s", elapsed, traceText(strings.TrimSpace(c.Module+" "+c.Phase+" "+c.Symbol)))
}

func (s *codeSession) traceRows(width, height int) []*ui.Node {
	t := s.traces
	if t.detail != nil {
		return s.traceDetailRows(width, height)
	}
	var nodes []*ui.Node
	add := func(color string, bold bool, text string) {
		if len(nodes) < height {
			nodes = append(nodes, sideRow(color, bold, traceText(text)))
		}
	}
	message := func(text string) {
		wrapTraceText(text, width, func(line string) {
			add(codeMuted, false, line)
		})
	}
	n := len(t.items)
	if t.choosing {
		n = len(t.runs)
		add(codeAccent, true, "DSPi trace runs")
		if n == 0 && t.err == "" {
			message("No saved traces. Start work with --trace-llm=errors or --trace-llm=all.")
		}
	} else {
		name := "DSPi traces"
		if t.errors {
			name += " · Errors"
		}
		if p := t.page; p != nil {
			name += "  " + traceCount(t.matched, "call") + " · " + traceCount(t.failures, "error")
			add(codeAccent, true, name)
			if height >= 7 {
				label := "Run " + p.RunID[:min(8, len(p.RunID))]
				if p.Before > 0 || len(t.history) > 0 {
					label += fmt.Sprintf(" · page %d", len(t.history)+1)
				}
				if p.Skipped > 0 {
					label += fmt.Sprintf(" · %d unreadable", p.Skipped)
				}
				add(codeMuted, false, label)
			}
		} else {
			add(codeAccent, true, name)
		}
		if t.match != "" {
			add(codeAccent, false, "Filter  "+t.match)
		}
		if active := s.pendingTrace(); active != "" && height >= 4 && t.match == "" && !t.errors {
			add(codeWarn, true, active)
		}
		if t.page == nil || len(t.page.Calls) == 0 {
			if t.err == "" {
				message("No completed calls in this run. Use ← for saved runs. To record calls, start work with --trace-llm=errors or --trace-llm=all.")
			}
		} else if t.match != "" && t.matched == 0 {
			message("No matches on this page.")
		} else if t.errors && t.failures == 0 {
			message("No failed calls on this page. Tab shows all calls.")
		} else if c := t.call(s.scroll); c != nil && len(nodes)+4 <= height {
			add(codeMuted, false, traceTokens(c)+" · "+traceModel(c))
		}
	}
	if t.err != "" {
		message("Cannot read traces. " + t.err)
	}
	room := height - len(nodes)
	per := 1
	if room >= 4 {
		per = 2
	}
	if t.choosing && width >= 59 {
		per = 1
	}
	count := max(1, room/per)
	s.panelMax, s.panelStep = max(0, n-1), max(1, count-1)
	s.scroll = min(s.scroll, s.panelMax)
	t.top = min(s.scroll, max(t.top, s.scroll-count+1))
	t.firstRow, t.rowsPerItem, t.visibleEnd = len(nodes), per, min(n, t.top+count)
	for i := t.top; i < t.visibleEnd; i++ {
		color, first, second := codeMuted, "", ""
		switch {
		case t.choosing:
			r := t.runs[i]
			first = r.Updated.Local().Format("Jan 02  15:04:05")
			if s.goal != nil && s.goal.RunID == r.ID {
				first, color = "Current run", codeAccent
			}
			second = r.ID
			if per == 1 {
				first += "  " + second
			}
		case t.items[i] == traceOlder:
			first = "Older calls  →"
		case t.items[i] == traceNewer:
			first = "Newer calls  →"
		default:
			c := t.call(i)
			status := "ok"
			if c.Failed() {
				status, color = "ERR", codeWarn
			}
			label := strings.TrimSpace(traceModule(c) + " " + c.Stage)
			first = fmt.Sprintf("%s  %-3s  %s  %s", c.Started.Local().Format("15:04:05"), status, traceDuration(c.DurationMS), label)
			second = c.Symbol
			if len(c.Tools) > 0 {
				second = c.Tools[0].Name + "  " + second
			}
			if c.Error != "" {
				second = c.Error
			}
			if second == "" {
				second = traceTokens(c)
			}
		}
		if i == s.scroll {
			nodes = append(nodes, activeRow("▶ "+traceText(first)))
		} else {
			add(color, false, "  "+first)
		}
		if per == 2 {
			add(color, false, "  "+second)
		}
	}
	return nodes
}

func (s *codeSession) traceDetailRows(width, height int) []*ui.Node {
	t := s.traces
	c := t.detail
	title := []string{"Details", "Response", "Request"}[t.tab]
	header := []*ui.Node{sideRow(codeAccent, true, "DSPi trace  ·  "+title)}
	if height >= 4 {
		header = append(header, sideRow(codeWarn, true, traceText(strings.TrimSpace(traceModule(c)+" "+c.Stage+"  "+c.Symbol))))
	}
	// A captured prompt may contain hundreds of kilobytes. Wrap it once
	// per width and build Sumi nodes only for the on-screen lines.
	if t.width != width {
		t.width, t.lines = width, nil
		line := func(phase, text string) {
			wrapTraceText(text, width, func(row string) {
				t.lines = append(t.lines, codeLine{phase: phase, text: row})
			})
		}
		if t.tab == 0 {
			traceDetails(c, line)
		} else {
			for _, b := range t.blocks {
				line("label", traceText(b.Label))
				line("", b.Text)
			}
		}
	}
	room := max(0, height-len(header))
	s.panelMax, s.panelStep = max(0, len(t.lines)-room), max(1, room-1)
	s.scroll = min(s.scroll, s.panelMax)
	for _, r := range t.lines[s.scroll:min(len(t.lines), s.scroll+room)] {
		color := codeMuted
		if r.phase == "label" {
			color = codeAccent
		}
		if r.phase == "error" {
			color = codeWarn
		}
		header = append(header, sideRow(color, r.phase != "", r.text))
	}
	return header
}

// A payload can be a single 256 KiB line. Sumi's general ANSI wrapper
// repeatedly copies the entire string. Keep plain text as slices instead
// and give the Unicode segmenter only small windows ending on a rune.
func wrapTraceText(text string, width int, emit func(string)) {
	for line := range strings.SplitSeq(plainCodeText(text), "\n") {
		start, end, cells := 0, 0, 0
		space, before := 0, 0
		advance := func(size, n int) {
			if (cells+n > width || end-start > 16*width) && end > start {
				if space > start && cells-before+n <= width {
					emit(line[start:space])
					start, cells = space, cells-before
				} else {
					emit(line[start:end])
					start, cells = end, 0
				}
			}
			end, cells = end+size, cells+n
			if line[end-1] == ' ' {
				space, before = end, cells
			}
		}
		for end < len(line) {
			if line[end] < utf8.RuneSelf && (end+1 == len(line) || line[end+1] < utf8.RuneSelf) {
				advance(1, 1)
				continue
			}
			cut := min(end+96, len(line))
			for cut < len(line) && !utf8.RuneStart(line[cut]) {
				cut--
			}
			parts := sumi.SegmentGraphemes(line[end:cut])
			if cut < len(line) && len(parts) > 1 {
				// The last cluster might continue in the next window.
				parts = parts[:len(parts)-1]
			}
			for _, part := range parts {
				advance(len(part.Value), int(sumi.StringWidth(part.Value)))
			}
		}
		emit(line[start:])
	}
}

func traceDetails(c *learn.TraceCall, line func(string, string)) {
	line("label", fmt.Sprintf("%s  ·  %s  ·  attempt %d", c.Started.Local().Format("Jan 02 15:04:05"), traceDuration(c.DurationMS), c.Attempt))
	model := traceModel(c)
	if c.Model != "" && c.Model != model {
		model += " via " + c.Model
	}
	if c.Effort != "" {
		model += " · effort " + c.Effort
	}
	if c.CacheHit {
		model += " · cache hit"
	}
	line("", "Model  "+model)
	line("", "Tokens  "+traceTokens(c))
	status := "Provider " + c.Provider
	if c.Parse != "" {
		status += " · parse " + c.Parse
	}
	if c.Validation != "" {
		status += " · validation " + c.Validation
	}
	if c.Failed() {
		line("error", status)
	} else {
		line("label", status)
	}
	if c.Error != "" {
		line("error", c.Error)
	}
	if c.Field != "" {
		line("", "Field  "+c.Field)
	}
	if c.Offset > 0 {
		line("", fmt.Sprintf("JSON byte offset  %d", c.Offset))
	}
	if c.Submitted != nil && c.Accepted != nil {
		line("", fmt.Sprintf("Rows  %d/%d accepted", *c.Accepted, *c.Submitted))
	}
	if len(c.FinishReasons) > 0 {
		line("", "Finish  "+strings.Join(c.FinishReasons, ", "))
	}
	for _, tool := range c.Tools {
		kind := "label"
		if tool.Status == "error" {
			kind = "error"
		}
		line(kind, fmt.Sprintf("Tool  %s · %s · %s", tool.Name, tool.Status, traceDuration(tool.DurationMS)))
	}
	if c.ModuleStatus != "" {
		line("", fmt.Sprintf("Module  %s · %s", c.ModuleStatus, traceDuration(c.ModuleMS)))
	}
	if x := c.Context; x != nil {
		line("", fmt.Sprintf("Estimated context  %d → %d tokens", x.Before, x.After))
		if x.Total > 0 {
			line("", fmt.Sprintf("Declarations kept  %d/%d", x.Kept, x.Total))
		}
		if x.Turns+x.Results > 0 {
			line("", fmt.Sprintf("Compacted  %d turns · %d tool results", x.Turns, x.Results))
		}
	}
	if c.CaptureError != "" {
		line("error", "Capture  "+c.CaptureError)
	}
	if c.RequestFile == "" && c.ResponseFile == "" {
		line("", "No conversation captured. Use --trace-llm=all for future successful calls.")
	} else {
		line("label", "Tab to inspect saved response and request")
	}
	line("", "Call    "+c.ID)
	if c.ModuleID != "" {
		line("", "Module  "+c.ModuleID)
	}
	line("", "Run     "+c.RunID)
}
