//go:build darwin || linux

package cli

import (
	"fmt"
	"slices"
	"strings"

	sumi "github.com/wallyqs/boundaries.dev/internal/sumi"
	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
	"github.com/wallyqs/boundaries.dev/learn"
)

// A reader owns its position and a frozen tail. The live log can continue to
// refresh and drop old events while the reader pages backwards in work.jsonl.
// Both lines and the wrapped row cache run newest first.
type codeScrollback struct {
	log      codeLog
	activity []codeLine
	lines    []codeLine
	rows     []codeLogRow
	width    int
	offset   int
}

type codeLogRow struct {
	line  int
	text  string
	first bool
}

func (s *codeSession) scrollLog(delta int) {
	if s.logHeight < 1 || s.logWidth < 1 {
		return
	}
	if s.snapshot == nil {
		if delta <= 0 {
			return
		}
		s.snapshot = &codeScrollback{log: s.log, activity: slices.Clone(s.activity)}
	}
	b := s.snapshot
	b.offset = max(0, b.offset+delta)
	b.fill(s, s.logWidth, s.logHeight)
	if b.offset == 0 {
		s.snapshot = nil
	}
}

// Merge the two time-ordered streams from the end. Local messages win
// ties, just as they do at the bottom of the live view.
func (b *codeScrollback) next(s *codeSession) bool {
	for {
		for len(b.log.lines) == 0 && b.log.before > 0 {
			if err := b.log.older(s.project.Path(learn.WorkLogPath)); err != nil {
				s.note("ERROR", "Reading earlier events: "+err.Error())
			}
		}
		i, j := len(b.log.lines)-1, len(b.activity)-1
		var line codeLine
		switch {
		case j >= 0 && (i < 0 || !b.activity[j].time.Before(b.log.lines[i].time)):
			line, b.activity = b.activity[j], b.activity[:j]
		case i >= 0:
			line, b.log.lines = b.log.lines[i], b.log.lines[:i]
		default:
			return false
		}
		if line.time.Before(s.clearLogAt) {
			b.log, b.activity = codeLog{}, nil
			return false
		}
		if line.time.Before(s.clearSteeringAt) && isSteeringLine(line) {
			continue
		}
		b.lines = append(b.lines, line)
		return true
	}
}

func codeLabelWidth(width int) int {
	if width < 27 {
		return 8 // phase only
	}
	return 19 // timestamp and phase
}

func (b *codeScrollback) wrap(index int) {
	body := plainCodeText(b.lines[index].text)
	parts := strings.Split(sumi.WrapText(body, int64(b.width-codeLabelWidth(b.width)), "wrap"), "\n")
	for j := len(parts) - 1; j >= 0; j-- {
		b.rows = append(b.rows, codeLogRow{line: index, text: parts[j], first: j == 0})
	}
}

func (b *codeScrollback) fill(s *codeSession, width, height int) {
	if width != b.width {
		b.width = width
		// Anchor a resize to the event at the bottom of the viewport.
		// A row count alone drifts when newer messages rewrap.
		if len(b.rows) > 0 {
			anchor := b.rows[b.offset].line
			start := b.offset
			for start > 0 && b.rows[start-1].line == anchor {
				start--
			}
			b.rows = nil
			for i := range anchor {
				b.wrap(i)
			}
			b.offset = len(b.rows) + (b.offset - start)
			b.wrap(anchor)
			b.offset = min(b.offset, len(b.rows)-1)
		}
	}
	next := 0
	if n := len(b.rows); n > 0 {
		next = b.rows[n-1].line + 1
	}
	for len(b.rows) < height+b.offset {
		if next == len(b.lines) && !b.next(s) {
			break
		}
		b.wrap(next)
		next++
	}
	b.offset = min(b.offset, max(0, len(b.rows)-height))
}

func (s *codeSession) logView(width, height int) []*ui.Node {
	s.logWidth, s.logHeight = width, height
	if height < 1 {
		return nil
	}
	b := s.snapshot
	if b != nil {
		b.fill(s, width, height)
		if b.offset == 0 {
			s.snapshot, b = nil, nil
		}
	}
	if b == nil {
		b = &codeScrollback{log: s.log, activity: s.activity}
		b.fill(s, width, height)
	}
	if len(b.rows) == 0 {
		message := "Work progress and steering will appear here."
		if s.follow {
			message = "Waiting for work events."
		}
		return []*ui.Node{ui.Text(ui.Style{"color": codeMuted, "wrap": "truncate"}, message)}
	}
	visible := make([]*ui.Node, 0, height)
	labelWidth := codeLabelWidth(width)
	for i := min(b.offset+height, len(b.rows)) - 1; i >= b.offset; i-- {
		row := b.rows[i]
		if !row.first {
			visible = append(visible, ui.Text(codeRowStyle(), strings.Repeat(" ", labelWidth), row.text))
			continue
		}
		line := b.lines[row.line]
		color := codeMuted
		switch line.phase {
		case "YOU", "STEER", "VERIFY":
			color = codeAccent
		case "ERROR", "NOTE":
			color = codeWarn
		}
		var label string
		if labelWidth == 8 {
			label = fmt.Sprintf("%-7.7s ", plainCodeText(line.phase))
		} else {
			label = fmt.Sprintf("%s  %-8.8s ", line.time.Format("15:04:05"), plainCodeText(line.phase))
		}
		visible = append(visible, ui.Text(codeRowStyle(), ui.Span(ui.Style{"color": color}, label), row.text))
	}
	return visible
}
