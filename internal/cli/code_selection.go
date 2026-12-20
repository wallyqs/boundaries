//go:build darwin || linux

package cli

import (
	"image"
	"strings"

	sumi "github.com/wallyqs/boundaries.dev/internal/sumi"
	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
)

// Keep just the last visible tree. Render it to cells on a press, so the
// selection includes what the user saw even if the worker has advanced.
type codeScreen struct {
	root                *ui.Node
	width, height       int
	bodyHeight          int
	logWidth, logHeight int
}

// Both layouts align the pane with the bottom right of the workspace.
// Exclude the gap between columns and the pane's "│ " prefix.
func (f codeScreen) pane() image.Rectangle {
	r := image.Rect(1, 2, f.width-1, 2+f.bodyHeight)
	if f.logHeight < f.bodyHeight {
		r.Min.Y += f.logHeight
	} else {
		r.Min.X += f.logWidth + 1
	}
	r.Min.X += 2
	return r
}

// Coordinates are zero-based cells.
func (f codeScreen) region(p image.Point) image.Rectangle {
	body := image.Rect(1, 2, f.width-1, 2+f.bodyHeight)
	switch {
	case p.Y < body.Min.Y:
		return image.Rect(1, 0, f.width-1, body.Min.Y)
	case p.Y >= body.Max.Y:
		return image.Rect(1, body.Max.Y, f.width-1, f.height-1)
	case p.Y >= body.Min.Y+f.logHeight || f.logWidth < body.Dx() && p.X >= body.Min.X+f.logWidth:
		return f.pane()
	default:
		body.Max = body.Min.Add(image.Pt(f.logWidth, f.logHeight))
	}
	return body
}

type codeSelection struct {
	anchor, end image.Point
	region      image.Rectangle
	dragging    bool
	click       bool
	rows        []selectionRow
}

// During a long drag most rows keep the same span. Only split styled
// text again for rows where the selected columns actually changed.
type selectionRow struct {
	line        string
	left, right int
	text        string
	node        *ui.Node
}

func (s *codeSession) beginSelection(p image.Point) {
	s.selection = nil
	f := s.screen
	if f.root == nil || !p.In(image.Rect(0, 0, f.width, f.height-1)) {
		return
	}
	result, err := ui.Render(f.root, f.width)
	if err != nil {
		return
	}
	sel := &codeSelection{region: f.region(p), dragging: true, rows: make([]selectionRow, f.height-1)}
	lines := strings.Split(result.Output, "\n")
	for i := range sel.rows {
		// Empty Text nodes collapse in Sumi. A space preserves the row.
		line := " "
		if i < len(lines) && lines[i] != "" {
			line = lines[i]
		}
		sel.rows[i].line = line
	}
	sel.move(p)
	sel.anchor = sel.end
	s.selection = sel
}

func (sel *codeSelection) move(p image.Point) {
	r := sel.region
	sel.end.X = min(max(r.Min.X, p.X), r.Max.X-1)
	sel.end.Y = min(max(r.Min.Y, p.Y), r.Max.Y-1)
}

func (sel *codeSelection) span(y int) (int, int) {
	a, b := sel.anchor, sel.end
	if a.Y > b.Y || a.Y == b.Y && a.X > b.X {
		a, b = b, a
	}
	if y < a.Y || y > b.Y {
		return 0, 0
	}
	left, right := sel.region.Min.X, sel.region.Max.X
	if y == a.Y {
		left = a.X
	}
	if y == b.Y {
		right = b.X + 1
	}
	return left, right
}

func (sel *codeSelection) row(y int) *selectionRow {
	r := &sel.rows[y]
	left, right := sel.span(y)
	if r.node != nil && r.left == left && r.right == right {
		return r
	}
	r.left, r.right, r.text = left, right, ""
	if left < right {
		start, end, value := selectedCells(r.line, left, right)
		if value != "" {
			r.text = value
			r.node = ui.Text(codeRowStyle(),
				sumi.SliceAnsi(r.line, 0, int64(start)),
				ui.Span(ui.Style{"inverse": true}, value),
				sumi.SliceAnsi(r.line, int64(end), int64(len(r.line))))
			return r
		}
	}
	r.node = ui.Text(codeRowStyle(), r.line)
	return r
}

// Snap both ends out to whole graphemes. A terminal reports either cell
// of a wide character, and combining marks have no cell of their own.
func selectedCells(line string, left, right int) (int, int, string) {
	var text strings.Builder
	column, start := 0, left
	for _, token := range sumi.TokenizeAnsi(line) {
		if token.Type != "text" {
			continue
		}
		for _, c := range sumi.SegmentGraphemes(token.Value) {
			width := 1
			if len(c.Value) != 1 {
				width = int(sumi.StringWidth(c.Value))
			}
			if column+width > left && column < right {
				start = min(start, column)
				text.WriteString(c.Value)
			}
			column += width
			if column >= right {
				break
			}
		}
		if column >= right {
			break
		}
	}
	value := strings.TrimRight(text.String(), " ")
	return start, start + int(sumi.StringWidth(value)), value
}

func (sel *codeSelection) text() string {
	var lines []string
	for y := min(sel.anchor.Y, sel.end.Y); y <= max(sel.anchor.Y, sel.end.Y); y++ {
		lines = append(lines, sel.row(y).text)
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

func (sel *codeSelection) view() *ui.Node {
	nodes := make([]*ui.Node, 0, len(sel.rows)+1)
	for y := range sel.rows {
		nodes = append(nodes, sel.row(y).node)
	}
	nodes = append(nodes, ui.Text(ui.Style{"color": codeAccent, "wrap": "truncate"},
		" Ctrl+C or y copy · Esc clear · Wheel scroll · View held for selection"))
	return ui.Box(ui.Style{"height": len(nodes), "flexDirection": "column"}, nodes...)
}
