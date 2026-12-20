//go:build darwin || linux

package cli

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	sumi "github.com/wallyqs/boundaries.dev/internal/sumi"
	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
)

const (
	codeAccent  = "#61d6bd"
	codeCommand = "#65d9ff"
	codeMuted   = "#8f9eb0"
	codeBorder  = "#4e687b"
	codeWarn    = "#ffc478"
)

func (s *codeSession) view(columns, rows int) *ui.Node {
	if columns < 34 || rows < 16 {
		s.landing = nil
	}
	if s.selection != nil {
		if s.screen.width == columns && s.screen.height == rows {
			if s.selection.anchor == s.selection.end {
				return s.screen.root
			}
			return s.selection.view()
		}
		// Terminal cells no longer refer to the same text after a reflow.
		s.selection = nil
	}
	if rows < 7 || columns < 18 {
		s.screen = codeScreen{}
		s.logWidth, s.logHeight = 0, 0
		if s.follow && !s.asking {
			return ui.Text(codeRowStyle(), "READ ONLY · q exit")
		}
		return s.prompt(max(1, columns-2), false)
	}
	width := columns - 2
	logHeight := rows - 6
	status, detail := s.workTitle()
	if s.measurement != nil {
		status = "MEASUREMENT APPROVAL"
		detail = "Run trusted oracle code on this computer? Type /approve or /deny. Use /measurement for details."
	} else if s.switching != nil {
		status = "WAITING FOR LOCAL CHECKPOINT"
		detail = "Fireworks will start after the local worker releases the project. Type /cancel-switch to cancel."
	} else if s.goal != nil && (s.goal.Status == "running" || s.goal.Status == "waiting") {
		if localGoal(s.goal) {
			status = "LOCAL  ·  " + status
		} else if run := s.goal.Run; run != nil && run.Effort != "" {
			status += "  ·  effort " + run.Effort
		}
	}
	name := strings.ReplaceAll(plainCodeText(s.project.Name), "\n", " ")
	footer := "Enter send · / commands · Tab complete · ↑↓ history · PgUp/PgDn scroll · Ctrl+C exit · Ctrl+Z suspend"
	var controls *ui.Node
	if s.follow {
		status = "READ ONLY  ·  " + status
	}
	if s.follow && !s.asking {
		logHeight = rows - 4
		if s.goal != nil && s.goal.Run != nil {
			run := s.goal.Run
			summary := fmt.Sprintf("This run  ·  %+d public functions  ·  %+d fixtures", run.Functions, run.Fixtures)
			if run.Actions != 0 {
				summary += fmt.Sprintf("  ·  %+d CLI actions", run.Actions)
			}
			if run.LastVerified != nil && s.liveClock() {
				age := max(time.Duration(0), s.clock.Sub(*run.LastVerified)).Round(time.Second)
				summary += "  ·  verified " + age.String() + " ago"
			} else if run.LastVerified != nil {
				summary += "  ·  verified at " + run.LastVerified.Local().Format("15:04:05")
			}
			logHeight--
			controls = ui.Box(ui.Style{"flexDirection": "column", "height": 2, "flexShrink": 0},
				ui.Text(ui.Style{"color": codeAccent, "wrap": "truncate"}, summary),
				ui.Text(ui.Style{"color": codeMuted, "wrap": "truncate"}, s.progress))
		} else {
			controls = ui.Text(ui.Style{"color": codeAccent, "wrap": "truncate"}, s.progress)
		}
		footer = "q exit · p progress · ? ask · m milestones · t traces · d plan · e exploration · ↑↓ scroll · End latest"
		if s.project.Synthesis != nil {
			footer = "q exit · p progress · ? ask · m milestones · c commands · t traces · End latest · d plan · e review"
		}
	} else {
		controls = s.prompt(max(1, width-6), true)
		if s.asking {
			footer = "Read-only query  ·  Enter ask  ·  Esc cancel"
		}
	}
	if s.report {
		footer = "Esc close pane  ·  PgUp/PgDn scroll  ·  " + s.queryLabel
		if s.traces != nil {
			footer = s.traces.footer(s.mouse != nil)
		}
		if s.milestones {
			footer = "Esc close · PgUp/PgDn scroll · /commands · /plan · /exploration · /milestones"
			if s.follow {
				footer = "Esc close · m milestones · c commands · d plan · e exploration · ↑↓ scroll · q exit"
			}
		}
	}
	var workspace *ui.Node
	grid, menuFooter := s.commandGrid(width, logHeight-1)
	if len(grid) > 0 {
		logHeight -= len(grid)
		controls = ui.Box(ui.Style{"height": len(grid) + 3, "flexDirection": "column", "flexShrink": 0}, append(grid, controls)...)
	}
	if s.landing != nil {
		s.logWidth, s.logHeight = width, logHeight
		workspace = s.landing.view(width, logHeight)
	} else {
		workspace = s.workspaceView(width, logHeight)
	}
	if s.snapshot != nil {
		unit := "rows"
		if s.snapshot.offset == 1 {
			unit = "row"
		}
		footer = fmt.Sprintf("Esc latest · Viewing earlier events · %d %s up · Shift+↑↓ scroll", s.snapshot.offset, unit)
		if s.follow && !s.asking {
			footer += " · q exit"
		}
	}
	if s.mouse != nil && !s.report && !s.asking && s.snapshot == nil {
		footer = strings.Replace(footer, " · ", " · Drag to select · ", 1)
	}
	if s.landing != nil {
		footer = "Enter or Esc  Open workspace"
		if width >= 62 {
			footer += "  ·  Type to steer  ·  Ctrl+C exit"
		}
	}
	footerColor := codeMuted
	if menuFooter != "" {
		footer = menuFooter
	}
	if s.copyNotice != "" {
		footer, footerColor = s.copyNotice, codeAccent
	}
	// The body always starts on the third terminal row. Sumi collapses
	// empty Text nodes, and a worker diagnostic may span several lines.
	detail = strings.ReplaceAll(detail, "\n", " ")
	if detail == "" {
		detail = " "
	}
	root := ui.Box(ui.Style{"height": rows, "paddingX": 1, "flexDirection": "column"},
		ui.Text(codeRowStyle(), ui.Span(ui.Style{"color": codeAccent, "bold": true}, "Boundaries"),
			ui.Span(ui.Style{"color": codeMuted}, "  /  "), name, "    ", status),
		ui.Text(ui.Style{"color": codeMuted, "wrap": "truncate"}, detail),
		workspace,
		controls,
		ui.Text(ui.Style{"color": footerColor, "wrap": "truncate"}, footer),
	)
	if s.mouse != nil {
		s.screen = codeScreen{root: root, width: columns, height: rows, bodyHeight: logHeight, logWidth: s.logWidth, logHeight: s.logHeight}
	}
	return root
}

func codeRowStyle() ui.Style { return ui.Style{"wrap": "truncate"} }

func (s *codeSession) workTitle() (string, string) {
	if s.managed && s.settings.options.DiscoverOnly {
		return "DISCOVERY ONLY", "Inspecting pinned behaviors and grouping proposed IR milestones."
	}
	if p := s.exploration; p != nil && p.State == "exploring" && (s.goal == nil || s.goal.Status != "running" || s.log.stage.Phase == "explore") {
		c := p.Progress()
		progress := fmt.Sprintf("%d/%d locations", c.Reviewed, c.Anchors)
		if c.Reviewed == c.Anchors && c.Followups > 0 {
			progress = fmt.Sprintf("%d/%d focused reviews", c.Focused, c.Followups)
		}
		return fmt.Sprintf("EXPLORING  ·  %s  ·  %d proposed tests", progress, c.Proposals),
			fmt.Sprintf("%s  ·  %d/%d files reviewed  ·  IR unchanged by review", plainCodeText(p.Active), c.Complete, c.Files)
	}
	if s.goal == nil {
		if s.follow {
			return "WAITING", "Waiting for a project worker to start."
		}
		if s.managed {
			return "STARTING", "Opening the project roadmap"
		}
		return "READY", "Use /resume to start work."
	}
	label := strings.ToUpper(s.goal.Status)
	if s.goal.Status == "waiting" && s.goal.NextRetry == nil {
		label = "IDLE  ·  waiting for changes"
	}
	status := fmt.Sprintf("%s  ·  round %d", label, s.goal.Rounds)
	if s.goal.IsSynthesis() {
		status = label + "  ·  Synthesis"
	}
	if run := s.goal.Run; run != nil && !s.goal.IsSynthesis() {
		status = fmt.Sprintf("%s  ·  round %d  ·  %d total", label, run.Rounds, s.goal.Rounds)
	}
	detail := plainCodeText(s.goal.Detail)
	if s.goal.NextRetry != nil {
		remaining := max(time.Duration(0), s.goal.NextRetry.Sub(s.clock)).Round(time.Second)
		status += "  ·  retry in " + remaining.String()
	} else if s.goal.Status == "running" && !s.log.stage.Started.IsZero() {
		elapsed := max(time.Duration(0), s.clock.Sub(s.log.stage.Started)).Round(time.Second)
		detail = fmt.Sprintf("%s  ·  %s", plainCodeText(s.log.stage.Message), elapsed)
	}
	if s.follow && s.goal.Status == "running" && !s.log.stage.Time.IsZero() {
		if gap := s.clock.Sub(s.log.stage.Time); gap >= 45*time.Second {
			detail = "No worker update for " + gap.Round(time.Second).String() + "  ·  " + detail
		}
	}
	return status, detail
}

func (s *codeSession) prompt(width int, framed bool) *ui.Node {
	const marker = "› "
	var content *ui.Node
	if len(s.draft.parts) == 0 {
		hint := " Steer work or type /help  ·  Try show progress"
		if s.menu.help {
			hint = " Type / to filter commands"
		} else if s.measurement != nil {
			hint = " /approve or /deny for this pin"
		} else if s.asking {
			hint = " Ask about progress or milestones"
		}
		content = ui.Text(codeRowStyle(), ui.Span(ui.Style{"color": codeAccent, "bold": true}, marker),
			ui.Span(ui.Style{"inverse": true}, " "), ui.Span(ui.Style{"color": codeMuted}, hint))
	} else {
		parts := []any{ui.Span(ui.Style{"color": codeAccent, "bold": true}, marker)}
		content = ui.Text(codeRowStyle(), append(parts, s.draft.visible(width)...)...)
	}
	if framed {
		return ui.Box(ui.Style{"height": 3, "borderStyle": "round", "borderColor": codeBorder, "paddingX": 1, "flexShrink": 0}, content)
	}
	return content
}

func (d codeDraft) visible(width int) []any {
	// Compute the command boundary on the whole draft before clipping. A
	// slash inside a URL or a scrolled argument is ordinary input.
	commandEnd := 0
	if len(d.parts) > 0 && d.parts[0].Value == "/" {
		for commandEnd < len(d.parts) && d.parts[commandEnd].Value != " " {
			commandEnd++
		}
	}
	line := d.text()
	if args, ok := configInput(line); ok {
		if key, value := configAssignment(args); key == "api-key" && value != "" {
			d.parts = slices.Clone(d.parts)
			offset := strings.LastIndex(line, value)
			for i := range d.parts {
				if offset <= 0 {
					d.parts[i].Value = "•"
				}
				offset -= len(d.parts[i].Value)
			}
		}
	}
	cursor, right := " ", d.at
	if right < len(d.parts) {
		cursor = d.parts[right].Value
		right++
	}
	room := width - int(sumi.StringWidth(cursor))
	if room < 0 {
		return []any{ui.Span(ui.Style{"inverse": true}, " ")}
	}
	left := d.at
	for left > 0 {
		cells := int(sumi.StringWidth(d.parts[left-1].Value))
		if room < cells {
			break
		}
		room -= cells
		left--
	}
	end := right
	for end < len(d.parts) {
		cells := int(sumi.StringWidth(d.parts[end].Value))
		if room < cells {
			break
		}
		room -= cells
		end++
	}
	var parts []any
	span := func(start, stop int) {
		if start < commandEnd && start < stop {
			boundary := min(stop, commandEnd)
			parts = append(parts, ui.Span(ui.Style{"color": codeCommand, "bold": true}, joinCodeClusters(d.parts[start:boundary])))
			start = boundary
		}
		if start < stop {
			parts = append(parts, joinCodeClusters(d.parts[start:stop]))
		}
	}
	span(left, d.at)
	style := ui.Style{"inverse": true}
	if d.at < commandEnd {
		style["color"], style["bold"] = codeCommand, true
	}
	parts = append(parts, ui.Span(style, cursor))
	span(right, end)
	return parts
}

func plainCodeText(text string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}
