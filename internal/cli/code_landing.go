//go:build darwin || linux

package cli

import (
	"math"
	"os"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
)

type codeLanding struct {
	frame int
}

const (
	landingInterval = 50 * time.Millisecond
	landingDuration = 5 * time.Second
	landingFrames   = int(landingDuration / landingInterval)
)

// Keep the worker, its one-second polling cadence and the current pane alive
// behind the welcome screen. Sumi runs After callbacks on the UI loop.
func (s *codeSession) showLanding(automatic bool) {
	if s.follow || s.readError != "" || ui.ScreenReaderEnabled() || os.Getenv("TERM") == "dumb" {
		return
	}
	page := &codeLanding{}
	s.landing = page
	if s.app == nil {
		return
	}
	if automatic {
		s.app.After(landingDuration, func() {
			if s.landing == page {
				s.landing = nil
			}
		})
	}
	// Only one pending frame. Even a page left open with /home or
	// --no-start settles to a still image after the opening animation.
	var advance func()
	advance = func() {
		if s.landing != page {
			return
		}
		page.frame++
		if page.frame < landingFrames {
			s.app.After(landingInterval, advance)
		}
	}
	s.app.After(landingInterval, advance)
}

var codeWordmark = [...]string{
	"███   ██  █  █ █   █ ███   ██  ███  ███ ████  ███",
	"█  █ █  █ █  █ ██  █ █  █ █  █ █  █  █  █    █",
	"███  █  █ █  █ █ █ █ █  █ ████ ███   █  ███   ██",
	"█  █ █  █ █  █ █  ██ █  █ █  █ █ █   █  █       █",
	"███   ██   ██  █   █ ███  █  █ █  █ ███ ████ ███",
}

func (page *codeLanding) view(width, height int) *ui.Node {
	const caption = "Oracle  →  IR  →  Packages"
	const shortcuts = "show prompts   /traces   /help"
	// Ease into a three-quarter view where all three loops are visible.
	angle := 3.35 * math.Sin(math.Pi/2*float64(page.frame)/float64(landingFrames))
	content := ui.Style{"width": width, "height": height, "flexShrink": 0, "alignItems": "center", "justifyContent": "center"}
	subtitle := ui.Text(ui.Style{"color": codeMuted}, caption)
	keys := ui.Text(ui.Style{"color": codeAccent}, shortcuts)
	if width < 78 || height < 12 {
		content["flexDirection"] = "column"
		artHeight := min(28, max(8, height-3))
		return ui.Box(content, codeKnotView(min(width, 2*artHeight+8), artHeight, angle), subtitle, keys)
	}
	content["flexDirection"] = "row"
	colors := [...]string{"#e2ffed", "#aef1df", codeAccent, "#35bfc7", "#5191cd"}
	var intro []*ui.Node
	for i, row := range codeWordmark {
		intro = append(intro, ui.Text(ui.Style{"color": colors[i], "wrap": "truncate"}, row))
	}
	title := ui.Box(ui.Style{"flexDirection": "column", "width": 49, "height": 5}, intro...)
	gap := func() *ui.Node { return ui.Box(ui.Style{"height": 1}) }
	left := ui.Box(ui.Style{"width": 53, "flexShrink": 0, "flexDirection": "column", "alignItems": "center"},
		title, gap(), subtitle, gap(), keys)
	artWidth := min(68, width-53)
	return ui.Box(content, left, codeKnotView(artWidth, min(32, height-2), angle))
}
