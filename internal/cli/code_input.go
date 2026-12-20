//go:build darwin || linux

package cli

import (
	"strings"
	"unicode"
	"unicode/utf8"

	sumi "github.com/wallyqs/boundaries.dev/internal/sumi"
	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
)

const codePromptLimit = 4096

type codeDraft struct {
	parts []sumi.GraphemeCluster
	at    int
}

func (d codeDraft) text() string {
	return joinCodeClusters(d.parts)
}

func joinCodeClusters(parts []sumi.GraphemeCluster) string {
	var text strings.Builder
	for _, part := range parts {
		text.WriteString(part.Value)
	}
	return text.String()
}

func (d *codeDraft) set(text string) {
	d.parts = sumi.SegmentGraphemes(text)
	d.at = len(d.parts)
}

func (d *codeDraft) insert(text string) {
	before := joinCodeClusters(d.parts[:d.at])
	after := joinCodeClusters(d.parts[d.at:])
	available := codePromptLimit - len(before) - len(after)
	if available <= 0 {
		return
	}
	var inserted strings.Builder
	for _, r := range text {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			r = ' '
		case unicode.IsControl(r):
			continue
		}
		if inserted.Len()+utf8.RuneLen(r) > available {
			break
		}
		inserted.WriteRune(r)
	}
	if inserted.Len() == 0 {
		return
	}
	d.parts = sumi.SegmentGraphemes(before + inserted.String() + after)
	position := len(before) + inserted.Len()
	d.at = 0
	for offset := 0; d.at < len(d.parts) && offset < position; d.at++ {
		offset += len(d.parts[d.at].Value)
	}
}

func (d *codeDraft) erase(index int) {
	if index < 0 || index >= len(d.parts) {
		return
	}
	copy(d.parts[index:], d.parts[index+1:])
	d.parts[len(d.parts)-1] = sumi.GraphemeCluster{}
	d.parts = d.parts[:len(d.parts)-1]
	if index < d.at {
		d.at--
	}
}

func (s *codeSession) onPaste(text string) bool {
	s.selection = nil
	s.landing = nil
	s.menu = codeCommandMenu{}
	if !s.follow || s.asking {
		s.draft.insert(text)
	}
	return true
}

func (s *codeSession) scrollPanel(delta int) {
	s.scroll = min(s.panelMax, max(0, s.scroll+delta))
}

func (s *codeSession) scrollKey(key ui.Key) bool {
	viewing := s.follow && !s.asking
	if s.snapshot != nil && (key.Escape || key.End && (key.Shift || viewing)) {
		s.snapshot = nil
		return true
	}
	// Outside completion, arrows at the prompt recall history. Shift also
	// lets the keyboard reach the log while a side pane is open.
	page := key.PageUp || key.PageDown
	arrow := (key.UpArrow || key.DownArrow) && (key.Shift || viewing)
	if !page && !arrow {
		return false
	}
	delta := 1
	if key.DownArrow || key.PageDown {
		delta = -1
	}
	if s.report && !key.Shift {
		if page {
			delta *= max(1, s.panelStep)
		}
		s.scrollPanel(-delta)
	} else {
		if page {
			delta *= max(1, s.logHeight-1)
		}
		s.scrollLog(delta)
	}
	return true
}

func (s *codeSession) onKey(input string, key ui.Key) bool {
	// A terminal or multiplexer can send focus reports while the user
	// switches windows. They carry no input and must not clear a drag.
	if key.Sequence == "\x1b[I" || key.Sequence == "\x1b[O" {
		return true
	}
	if s.landing != nil {
		s.landing = nil
		// A plain dismissal leaves the underlying pane and draft intact.
		// Typing, including a coalesced command, goes straight to the prompt.
		if key.Escape || key.Return || strings.HasPrefix(key.Sequence, "\x1b[<") {
			return true
		}
	}
	if s.mouseEvent(key.Sequence) {
		return true
	}
	ctrlC := key.Ctrl && key.Name == "c" || input == "\x03"
	if sel := s.selection; sel != nil {
		s.selection = nil
		if key.Escape {
			return true
		}
		// Sumi can deliver copy and the following interrupt in one read.
		// Keep their order. Bracketed pastes go directly to onPaste.
		combined := len(input) > 1 && (input[0] == '\x03' || strings.HasPrefix(input, "y\x03"))
		if sel.anchor != sel.end && (combined || ctrlC || input == "y" && !key.Ctrl && !key.Meta) {
			s.copySelection(sel.text())
			if combined {
				return s.onKey(ui.DecodeKey(sumi.ParseKeypress(input[1:])))
			}
			return true
		}
	}
	// A read containing text and a control byte can arrive here even
	// with a read-only pane open.
	// Never submit a partial line on interrupt. Pastes go through onPaste.
	if ctrlC || strings.ContainsRune(input, '\x03') {
		return false
	}
	if i := strings.IndexByte(input, '\x1a'); i >= 0 || key.Ctrl && key.Name == "z" {
		if i > 0 && (!s.follow || s.asking) {
			s.draft.insert(input[:i])
		}
		s.suspendView()
		return true
	}
	if key.Ctrl && key.Name == "l" {
		s.menu = codeCommandMenu{}
		s.clearScreen()
		return true
	}
	if s.commandKey(key) {
		return true
	}
	if s.traces != nil && s.traceKey(key) {
		return true
	}
	if s.scrollKey(key) {
		return true
	}
	if key.Escape && (s.asking || s.report) {
		s.menu = codeCommandMenu{}
		if s.asking {
			s.asking = false
			s.draft = codeDraft{}
			s.historyPos = len(s.history)
		}
		s.followLatest()
		return true
	}
	if s.follow && !s.asking {
		if key.Ctrl || key.Meta {
			return true
		}
		switch {
		case input == "q" || key.Escape:
			return false
		case input == "/":
			// Slash commands are also a way into the read-only prompt.
			s.asking = true
			return s.onKey(input, key)
		case input == "?":
			s.followLatest()
			s.asking = true
			return true
		case input == "p":
			if s.report && !s.milestones && s.traces == nil {
				s.followLatest()
			} else {
				s.queryProgress("show progress", true)
			}
			return true
		case input == "t":
			if s.traces != nil {
				s.followLatest()
			} else {
				s.openTraces("")
			}
			return true
		case key.End || (input == "m" && s.milestones && !s.showPlan && !s.showReview && !s.showCommands) || (input == "d" && s.showPlan) || (input == "e" && s.showReview) || (input == "c" && s.showCommands):
			s.followLatest()
		case input == "c":
			s.openCoverage("", false)
		case input == "m":
			s.showMilestones()
		case input == "d":
			s.showDiscovery()
		case input == "e":
			s.showExploration()
		}
		return true
	}
	s.menu = codeCommandMenu{}
	switch {
	case key.Return:
		return s.sendDraft()
	case key.UpArrow:
		s.recall(-1)
	case key.DownArrow:
		s.recall(1)
	case key.LeftArrow:
		s.draft.at = max(0, s.draft.at-1)
	case key.RightArrow:
		s.draft.at = min(len(s.draft.parts), s.draft.at+1)
	case key.Home:
		s.draft.at = 0
	case key.End:
		s.draft.at = len(s.draft.parts)
	case key.Backspace:
		s.draft.erase(s.draft.at - 1)
	case key.Delete:
		s.draft.erase(s.draft.at)
	case key.Ctrl:
		s.controlKey(key.Name)
	case !key.Meta && !key.Tab && !key.Escape:
		// A terminal read can coalesce text and control bytes. Bracketed
		// pastes go through onPaste and never execute prompt bindings.
		const controls = "\r\n\t\x01\x05\x0b\x0c\x0e\x10\x15\x19"
		for end := strings.IndexAny(input, controls); end >= 0; end = strings.IndexAny(input, controls) {
			s.draft.insert(input[:end])
			switch input[end] {
			case '\t':
				s.commandKey(ui.Key{Tab: true})
			case '\r', '\n':
				if !s.commandKey(ui.Key{Return: true}) && !s.sendDraft() {
					return false
				}
				if s.follow && !s.asking {
					return true
				}
			default:
				s.controlKey(string('a' - 1 + input[end]))
			}
			input = input[end+1:]
			if input != "" {
				s.menu = codeCommandMenu{}
			}
		}
		s.draft.insert(input)
	}
	return true
}

func (s *codeSession) controlKey(name string) {
	switch name {
	case "a":
		s.draft.at = 0
	case "e":
		s.draft.at = len(s.draft.parts)
	case "k":
		d := &s.draft
		if d.at < len(d.parts) {
			if !secretConfigInput(d.text()) {
				s.killed = joinCodeClusters(d.parts[d.at:])
			}
			clear(d.parts[d.at:])
			d.parts = d.parts[:d.at]
		}
	case "y":
		s.draft.insert(s.killed)
	case "l":
		s.clearScreen()
	case "p":
		s.recall(-1)
	case "n":
		s.recall(1)
	case "u":
		s.draft = codeDraft{}
	}
}

func (s *codeSession) sendDraft() bool {
	line := strings.TrimSpace(s.draft.text())
	if line == "" {
		return true
	}
	secret := secretConfigInput(line)
	if !strings.EqualFold(line, "/help") {
		s.scroll, s.snapshot = 0, nil
		if !secret {
			s.note("YOU", line)
		}
	}
	keep, err := s.submit(line)
	if err != nil {
		s.note("ERROR", err.Error())
		if !secret {
			return true
		}
	}
	if !secret && (len(s.history) == 0 || s.history[len(s.history)-1] != line) {
		s.history = append(s.history, line)
		if len(s.history) > 100 {
			s.history = s.history[len(s.history)-100:]
		}
	}
	s.historyPos, s.unsubmitted, s.unsubmittedAt = len(s.history), "", 0
	s.draft = codeDraft{}
	return keep
}

func (s *codeSession) recall(delta int) {
	next := max(0, min(len(s.history), s.historyPos+delta))
	if next == s.historyPos {
		return
	}
	if s.historyPos == len(s.history) {
		s.unsubmitted = s.draft.text()
		s.unsubmittedAt = s.draft.at
		if secretConfigInput(s.unsubmitted) {
			s.unsubmitted, s.unsubmittedAt = "", 0
		}
	}
	s.historyPos = next
	if s.historyPos == len(s.history) {
		s.draft.set(s.unsubmitted)
		s.draft.at = min(s.unsubmittedAt, len(s.draft.parts))
	} else {
		s.draft.set(s.history[s.historyPos])
	}
}
