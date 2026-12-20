//go:build darwin || linux

package cli

import (
	"fmt"
	"strings"

	sumi "github.com/wallyqs/boundaries.dev/internal/sumi"
	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
	"github.com/wallyqs/boundaries.dev/learn"
)

// Keep both panes inside the space between the work header and the prompt.
// Narrow terminals stack them so a line still has room for a symbol name.
func (s *codeSession) workspaceView(width, height int) *ui.Node {
	log := func(w, h int) *ui.Node {
		return ui.Box(ui.Style{"width": w, "height": h, "flexShrink": 0, "flexDirection": "column", "overflow": "hidden"}, s.logView(w, h)...)
	}
	if !s.report {
		return log(width, height)
	}
	if width < 60 {
		top := height / 3
		return ui.Box(ui.Style{"height": height, "flexDirection": "column", "flexShrink": 0},
			log(width, top), s.sideView(width, height-top))
	}
	side := min(width/2, max(38, min(64, width*2/5)))
	if s.traces != nil {
		side = min(width-24, max(49, width/2))
		if s.traces.detail != nil {
			side = min(width-24, max(58, width*2/3))
		}
	}
	return ui.Box(ui.Style{"width": width, "height": height, "flexDirection": "row", "flexShrink": 0},
		log(width-side-1, height), ui.Box(ui.Style{"width": 1, "flexShrink": 0}), s.sideView(side, height))
}

func sideRow(color string, bold bool, text string) *ui.Node {
	return ui.Text(codeRowStyle(),
		ui.Span(ui.Style{"color": codeBorder}, "│ "),
		ui.Span(ui.Style{"color": color, "bold": bold}, text))
}

func (s *codeSession) sideView(width, height int) *ui.Node {
	var header, body []*ui.Node
	w := max(1, width-2)
	if s.traces != nil {
		return sideBox(width, height, s.traceRows(w, height))
	}
	if s.showCommands {
		header, body = s.coverageView(w, height)
	} else if s.milestones && s.planErr != "" && s.plan == nil && !s.showReview {
		header = append(header, sideRow(codeWarn, true, "Milestones · retrying"))
		for _, line := range strings.Split(sumi.WrapText(plainCodeText(s.planErr), int64(w), "wrap"), "\n") {
			body = append(body, sideRow(codeMuted, false, line))
		}
	} else if s.showReview {
		header, body = s.explorationView(w, height)
	} else if s.showPlan {
		header, body = s.discoveryView(w, height)
	} else if s.milestones {
		header, body = s.milestoneView(w, height)
	} else {
		for _, line := range s.panel {
			color := codeMuted
			if line.phase == "QUERY" || line.phase == "ROADMAP" || line.phase == "READY" || line.phase == "IR" {
				color = codeAccent
			} else if line.phase == "WAITING" || line.phase == "PENDING" || line.phase == "DETAIL" {
				color = codeWarn
			}
			text := plainCodeText(line.text)
			if line.phase != "QUERY" {
				text = line.phase + "  " + text
			}
			for _, chunk := range strings.Split(sumi.WrapText(text, int64(w), "wrap"), "\n") {
				body = append(body, sideRow(color, line.phase == "QUERY", chunk))
			}
		}
	}
	available := max(0, height-len(header))
	s.panelMax, s.panelStep = max(0, len(body)-available), max(1, available-1)
	s.scroll = min(s.scroll, s.panelMax)
	nodes := append(header, body[s.scroll:min(len(body), s.scroll+available)]...)
	return sideBox(width, height, nodes)
}

func sideBox(width, height int, nodes []*ui.Node) *ui.Node {
	for len(nodes) < height {
		nodes = append(nodes, sideRow(codeMuted, false, ""))
	}
	return ui.Box(ui.Style{"width": width, "height": height, "flexDirection": "column", "flexShrink": 0, "overflow": "hidden"}, nodes...)
}

// A read-only refresh never reruns the gate. The worker enters the option
// phase only after it passes. Label that result as a previous check.
func (s *codeSession) libraryCheckpoint(c learn.DiscoveryCounts) string {
	p, g := s.discovery, s.goal
	if p != nil && p.Declared && g != nil && g.CLIOptions != nil && g.CLIOptions.Total > 0 &&
		p.OracleDigest != "" && p.OracleDigest == g.OracleDigest && p.Requirements != "" && p.Requirements == g.Requirements &&
		c.Total > 0 && c.Bound+c.Verified == c.Total {
		return fmt.Sprintf("Last library gate  %d/%d passed", c.Total, c.Total)
	}
	return ""
}

func (s *codeSession) milestoneView(width, height int) (header, body []*ui.Node) {
	var ready, done, total, extra int
	for _, m := range s.plan {
		if m.state == "ready" || m.state == "verified" {
			ready++
		}
		done += m.done
		total += m.total
		extra += m.discovered
	}
	percent := plannedPercent(done, total)
	title := fmt.Sprintf("Milestones   %d/%d ready", ready, len(s.plan))
	if height < 4 {
		title = percent + " planned"
	} else if s.planErr != "" {
		title = "Milestones · last counts · retrying"
	} else if !s.planRead.IsZero() && s.liveClock() && len(title)+11 <= width {
		title += "   " + s.planRead.Format("15:04:05")
	}
	header = append(header, sideRow(codeAccent, true, title))
	active := s.activeWork()
	if height >= 3 {
		header = append(header, s.activityRows(active, width, max(1, height-7))...)
	}
	if height-len(header) >= 3 {
		summary := fmt.Sprintf("%s  %d/%d planned", percent, done, total)
		if s.discovery != nil {
			summary = fmt.Sprintf("Roadmap  %d/%d  %s", done, total, percent)
			if s.discovery.Declared {
				// Executable checks have their own row. Count the same public
				// functions here and in the verification line below.
				c := s.discovery.Counts()
				bound := c.Bound + c.Verified
				summary = fmt.Sprintf("IR functions  %d/%d bound  %s", bound, c.Total, plannedPercent(bound, c.Total))
			}
		}
		if extra > 0 {
			summary += fmt.Sprintf("  +%d", extra)
			if len(summary+" discovered") <= width {
				summary += " discovered"
			}
		}
		header = append(header, sideRow(codeMuted, false, summary))
	}
	if s.throughput != nil && height-len(header) >= 6 {
		t := s.throughput.Run
		header = append(header, sideRow(codeMuted, false, fmt.Sprintf("Actions  +%d  ·  %.1f/h  ·  %d in a row", len(t.Added), t.PerHour, t.Streak)))
		if a := s.throughput.Attribution; a != nil {
			for i, line := range a.Panel() {
				if height-len(header) < 4 {
					break
				}
				header = append(header, sideRow(codeMuted, i == 1, line))
			}
		}
	}
	if height-len(header) >= 3 {
		if s.discovery != nil {
			c := s.discovery.Counts()
			checkpoint := s.libraryCheckpoint(c)
			if s.discovery.Declared {
				oc := s.discovery.OptionCounts()
				if checkpoint != "" {
					header = append(header, sideRow(codeAccent, true, checkpoint))
				} else if oc.Total > 0 && c.Bound == c.Total {
					header = append(header, sideRow(codeMuted, false, "Library gate not checked in this view"))
				} else {
					header = append(header, sideRow(codeWarn, true, fmt.Sprintf("Verified by gate  %d/%d", c.Verified, c.Total)))
				}
				if oc.Total > 0 && height-len(header) >= 3 {
					header = append(header, sideRow(codeWarn, true, fmt.Sprintf("Options  %d/%d verified · %d pending", oc.Verified, oc.Total, oc.Pending())))
					if height-len(header) >= 4 {
						header = append(header, sideRow(codeMuted, false, fmt.Sprintf("%d ready to check · %d blocked", oc.Ready, oc.Pending()-oc.Ready)))
					}
				}
				for _, g := range s.discovery.Milestones {
					for _, b := range g.Behaviors {
						if b.DraftFailed > 0 && height-len(header) >= 4 {
							matched := b.Fixtures - b.DraftFailed
							header = append(header, sideRow(codeAccent, false, fmt.Sprintf("Draft %s  %d/%d  %s", plainCodeText(b.Symbol), matched, b.Fixtures, plannedPercent(matched, b.Fixtures))))
						}
					}
				}
			} else {
				header = append(header, sideRow(codeWarn, true, fmt.Sprintf("IR plan  %d/%d  %s  ·  %d pending", c.Verified, c.Total, plannedPercent(c.Verified, c.Total), c.Total-c.Verified)))
			}
			if ready := s.newlyReady(c); ready > 0 {
				header = append(header, sideRow(codeAccent, false, fmt.Sprintf("Live probe check  ·  %d ready", ready)))
			} else if height >= 8 && c.Verified < c.Total && checkpoint == "" {
				lines := strings.Split(sumi.WrapText(discoveryAvailability(c), int64(width), "wrap"), "\n")
				if height-len(header)-len(lines) >= 4 {
					for _, line := range lines {
						header = append(header, sideRow(codeMuted, false, line))
					}
				}
			}
		} else if s.discoveryErr != "" {
			header = append(header, sideRow(codeWarn, false, plainCodeText(s.discoveryErr)))
		} else if s.log.preflight != "" {
			header = append(header, sideRow(codeWarn, false, compactPreflight(s.log.preflight)))
		}
	}
	if p := s.coverage; p != nil && !learn.UsesInventoryRoadmap(s.project) && height-len(header) >= 3 {
		summary := "Accepted subsets  " + p.Acceptance()
		gaps := ""
		if c := p.Commands; c != nil && p.Leaves > 0 {
			summary = "Action scopes  " + p.ActionCoverage()
			gaps = fmt.Sprintf("%d guards only · %d blocked", c.ValidationOnly, c.Blocked)
			if !p.Current {
				gaps = fmt.Sprintf("%d to recheck · %d blocked", c.Recheck, c.Blocked)
			}
		}
		header = append(header, sideRow(codeWarn, true, summary))
		if gaps != "" && height-len(header) >= 3 {
			header = append(header, sideRow(codeWarn, false, gaps))
		}
		if s.goal != nil && s.goal.CommandReview != nil && height-len(header) >= 3 {
			c := s.goal.CommandReview
			header = append(header, sideRow(codeMuted, false, fmt.Sprintf("Command plans  %d/%d proposed", c.Proposed, c.Total)))
		}
		if site, ok := p.UnresolvedCall(""); ok && height-len(header) >= 5 {
			name := site.API[strings.LastIndexByte(site.API, '.')+1:]
			header = append(header, sideRow(codeWarn, false, plainCodeText("Unresolved call · "+name)))
			header = append(header, sideRow(codeMuted, false, plainCodeText(fmt.Sprintf("%s:%d", site.File, site.Line))))
		}
		c := p.CurrentCapabilities()
		if c != nil && height-len(header) >= 3 {
			header = append(header, sideRow(codeMuted, false, fmt.Sprintf("Shared  %d/%d verified · %d ready", c.Verified, c.Total, c.Ready)))
			if d := c.Dependencies; d != nil && height-len(header) >= 4 {
				header = append(header, sideRow(codeMuted, false, fmt.Sprintf("Uses %d · unresolved %d", d.Classified, d.Unknown)))
				if height-len(header) >= 4 {
					header = append(header, sideRow(codeMuted, false, fmt.Sprintf("Measured %d · used IR %d", d.MeasuredDecisions, d.VerifiedIR)))
				}
				header = append(header, active.driverRows(d.DriverRows(), height-len(header)-3)...)
				if height-len(header) >= 5 && len(d.ActionCandidates) > 0 {
					next := d.ActionCandidates[0]
					header = append(header, sideRow(codeMuted, false, fmt.Sprintf("Shared calls in %d blocked commands", len(d.ActionCandidates))))
					header = append(header, sideRow(codeWarn, false, plainCodeText("Review "+next.Summary())))
				}
				if height-len(header) >= 5 && len(d.DerivedDrivers) > 0 {
					header = append(header, sideRow(codeMuted, false, fmt.Sprintf("SDK read adapters · %d derived", len(d.DerivedDrivers))))
				}
				if height-len(header) >= 5 && len(d.ReadCandidates) > 0 {
					header = append(header, sideRow(codeWarn, false, fmt.Sprintf("Blocked callers of verified reads · %d", len(d.ReadCandidates))))
				}
				if height-len(header) >= 4 && d.DriverReviews+len(d.Resolve)+len(d.Rejected)+d.NewDecisions > 0 {
					header = append(header, sideRow(codeMuted, false, fmt.Sprintf("Offers %d ready · driver reviews %d · %d measured", len(d.Resolve), d.DriverReviews, d.NewDecisions)))
					if height-len(header) >= 4 {
						label := d.NextEvidence
						if len(d.Resolve) > 0 {
							label = "Inspect " + d.Resolve[0]
						}
						if label != "" {
							header = append(header, sideRow(codeWarn, false, plainCodeText(label)))
						}
					}
				}
			}
			if c.Active == "" && c.Next != "" && height-len(header) >= 4 {
				header = append(header, sideRow(codeMuted, false, plainCodeText("Next "+c.Next)))
			}
			if c.Active != "" && height-len(header) >= 3 && p.Queue != nil && p.Queue.Status == "running" &&
				s.goal != nil && s.goal.Status == "running" && s.goal.RunID == p.Queue.RunID && s.goal.ActiveTask != nil &&
				p.Queue.Active == s.goal.ActiveTask.Stage+"/"+s.goal.ActiveTask.Name {
				header = append(header, sideRow(codeWarn, true, plainCodeText(c.Active)))
			}
		}
		detail := p.Pending()
		if p.Queue != nil && height-len(header) >= 4 {
			for _, line := range p.QueueLines() {
				if strings.HasPrefix(line, "Blocked") || strings.HasPrefix(line, "Next") {
					detail = line
					break
				}
			}
		}
		if detail != "" && height-len(header) >= 3 {
			header = append(header, sideRow(codeWarn, false, plainCodeText(detail)))
		}
	}
	if s.exploration != nil && height >= 6 && height-len(header) >= 3 {
		c := s.exploration.ProgressFor(s.discovery)
		title := fmt.Sprintf("Review  %d/%d", c.Reviewed, c.Anchors)
		if c.Unreviewed > 0 {
			title = fmt.Sprintf("Review  %d pending", c.Unreviewed)
		} else if c.Reviewed == c.Anchors && c.Focused < c.Followups {
			title = fmt.Sprintf("Focused  %d/%d", c.Focused, c.Followups)
		}
		header = append(header, sideRow(codeMuted, false, fmt.Sprintf("%s · %d proposals", title, c.Proposals)))
	}
	if !s.follow && s.goal != nil && s.goal.Run != nil && height-len(header) >= 4 {
		run := s.goal.Run
		header = append(header, sideRow(codeMuted, false, fmt.Sprintf("Run  %+d functions · %+d fixtures", run.Functions, run.Fixtures)))
		if run.Actions != 0 && height-len(header) >= 4 {
			header = append(header, sideRow(codeAccent, false, fmt.Sprintf("Run  %+d verified CLI actions", run.Actions)))
		}
		if run.OptionScopes != 0 && height-len(header) >= 3 {
			header = append(header, sideRow(codeAccent, false, fmt.Sprintf("Run  %+d verified option scopes", run.OptionScopes)))
		}
	}
	details := height-len(header) >= len(s.plan)*2 && s.discovery == nil
	for _, m := range s.plan {
		color, marker := codeMuted, "○ "
		switch m.state {
		case "ready", "verified":
			color, marker = codeAccent, "● "
		case "in_progress":
			color, marker = codeWarn, "◐ "
		}
		current := active.roadmap(m)
		if current {
			marker = "▶ "
		}
		name := strings.ReplaceAll(plainCodeText(m.id), "\n", " ")
		// Keep percentages aligned and visible even beside long IDs.
		count := fmt.Sprintf("%4s", plannedPercent(m.done, m.total))
		items := fmt.Sprintf("%d/%d", m.done, m.total)
		if m.discovered > 0 {
			items += fmt.Sprintf(" +%d", m.discovered)
		}
		if int(sumi.StringWidth(marker+name+" "+items+" "+count)) <= width {
			count = items + " " + count
		}
		room := max(1, width-int(sumi.StringWidth(marker+count))-1)
		if int(sumi.StringWidth(name)) > room {
			name = sumi.WrapText(name, int64(room), "truncate")
		}
		space := max(1, width-int(sumi.StringWidth(marker+name+count)))
		text := marker + name + strings.Repeat(" ", space) + count
		if current {
			body = append(body, activeRow(text))
		} else {
			body = append(body, sideRow(color, false, text))
		}
		if details {
			body = append(body, sideRow(codeMuted, false, "  "+strings.ReplaceAll(plainCodeText(m.title), "\n", " ")))
		}
	}
	if s.discovery != nil && s.discovery.Declared {
		body = append(body, sideRow(codeMuted, false, "Use /plan for fixtures and sources."))
		body = append(body, s.proposedRows(width)...)
	} else if s.discovery != nil {
		pending, verified := s.discoveryGroups(width, active)
		if len(pending) > 0 {
			// Once the roadmap is ready, completed rows would otherwise
			// fill a short terminal and hide every unfinished IR group.
			rows := append([]*ui.Node{sideRow(codeWarn, true, "Pending IR milestones")}, pending...)
			if ready == len(s.plan) {
				if len(body) > 0 {
					rows = append(rows, sideRow(codeMuted, true, "Roadmap milestones"))
				}
				body = append(rows, body...)
			} else {
				body = append(body, rows...)
			}
		}
		body = append(body, verified...)
	} else if height-len(header) > len(body) {
		body = append(body, sideRow(codeMuted, false, "Local evidence  ·  + discoveries"))
	}
	return header, body
}

func compactPreflight(text string) string {
	return strings.NewReplacer("no ready candidates", "0 ready", " eligible for repair", " repair", " needing adapter support", " blocked").Replace(text)
}

// A worker can pick up a newly supported probe before it refreshes the
// saved plan. Show that round's actual readiness separately without
// changing any milestone counts or inventing verification evidence.
func (s *codeSession) newlyReady(c learn.DiscoveryCounts) int {
	if s.goal == nil || s.goal.Status != "running" {
		return 0
	}
	var n int
	if _, err := fmt.Sscanf(s.log.preflight, "%d ready", &n); err != nil || n <= c.Ready-c.Rechecks {
		return 0
	}
	return n
}

func discoveryAvailability(c learn.DiscoveryCounts) string {
	if c.Total == c.Verified {
		return "No pending behaviors in this plan"
	}
	text := fmt.Sprintf("%d ready", c.Ready)
	if c.Measured > 0 && c.Measured == c.Ready {
		text = fmt.Sprintf("%d ready to learn", c.Measured)
	}
	if c.Bound > 0 {
		text += fmt.Sprintf(" · %d bound pending verification", c.Bound)
	}
	if c.Rechecks > 0 {
		text = fmt.Sprintf("%d to recheck", c.Rechecks)
		if c.Ready > c.Rechecks {
			text = fmt.Sprintf("%d new · ", c.Ready-c.Rechecks) + text
		}
	}
	if c.Repair > 0 {
		text += fmt.Sprintf(" · %d for repair", c.Repair)
	}
	if c.Adapter == 1 {
		text += " · 1 needs an adapter"
	} else if c.Adapter > 1 {
		text += fmt.Sprintf(" · %d need adapters", c.Adapter)
	}
	if c.Deferred > 0 {
		text += fmt.Sprintf(" · %d deferred", c.Deferred)
	}
	return text
}

func discoveryRow(width int, color, name string, done, total int, active bool) *ui.Node {
	count := fmt.Sprintf("%d/%d %4s", done, total, plannedPercent(done, total))
	name = plainCodeText(name)
	room := max(1, width-len(count)-1)
	if int(sumi.StringWidth(name)) > room {
		name = sumi.WrapText(name, int64(room), "truncate")
	}
	text := name + strings.Repeat(" ", max(1, width-len(count)-int(sumi.StringWidth(name)))) + count
	if active {
		return activeRow(text)
	}
	return sideRow(color, false, text)
}

func (s *codeSession) discoveryGroups(width int, active codeActivity) (pending, verified []*ui.Node) {
	for _, group := range s.discovery.Milestones {
		done, total := group.Progress()
		current := active.discovery(group)
		name := group.ID
		if current {
			name = "▶ " + name
		}
		if done < total {
			pending = append(pending, discoveryRow(width, codeWarn, name, done, total, current))
			continue
		}
		if len(verified) == 0 {
			verified = append(verified, sideRow(codeMuted, true, "Verified IR milestones"))
		}
		verified = append(verified, discoveryRow(width, codeAccent, name, done, total, current))
	}
	return pending, verified
}

func (s *codeSession) discoveryView(width, height int) (header, body []*ui.Node) {
	title := "Proposed IR milestones"
	if s.discovery != nil && s.discovery.Declared {
		title = "Roadmap functions"
		if s.planFocus != "" {
			title = "Plan · " + plainCodeText(s.planFocus)
		}
	}
	if s.planErr != "" {
		title = "IR plan · last counts · retrying"
	}
	header = append(header, sideRow(codeAccent, true, title))
	add := func(color, text string) {
		for _, line := range strings.Split(sumi.WrapText(plainCodeText(text), int64(width), "wrap"), "\n") {
			body = append(body, sideRow(color, false, line))
		}
	}
	if s.discovery == nil {
		if s.discoveryErr != "" {
			add(codeWarn, s.discoveryErr)
		} else {
			add(codeMuted, "No discovery plan saved yet.")
			add(codeMuted, "Use discover first in an editable view or run work --discover-only.")
		}
		if s.log.preflight != "" {
			add(codeWarn, compactPreflight(s.log.preflight))
		}
		return header, body
	}
	if s.planFocus != "" && s.discovery.Declared {
		return header, s.proposedRows(width)
	}
	c := s.discovery.Counts()
	checkpoint := s.libraryCheckpoint(c)
	active := s.activeWork()
	if height >= 3 {
		header = append(header, s.activityRows(active, width, max(1, height-6))...)
	}
	if height >= 4 {
		label := checkpoint
		if label == "" {
			label = fmt.Sprintf("%s  %d/%d verified  ·  %d pending", plannedPercent(c.Verified, c.Total), c.Verified, c.Total, c.Total-c.Verified)
		}
		header = append(header, sideRow(codeAccent, true, label))
	}
	oc := s.discovery.OptionCounts()
	if oc.Total > 0 {
		add(codeWarn, fmt.Sprintf("Options  %d/%d verified · %d pending", oc.Verified, oc.Total, oc.Pending()))
		add(codeMuted, fmt.Sprintf("%d ready to check · %d blocked", oc.Ready, oc.Pending()-oc.Ready))
		if oc.Unlisted > 0 {
			add(codeMuted, fmt.Sprintf("%d absent from the oracle's --help all", oc.Unlisted))
		}
	}
	if checkpoint == "" && (c.Verified < c.Total || oc.Pending() == 0) {
		add(codeWarn, discoveryAvailability(c))
	}
	if ready := s.newlyReady(c); ready > 0 {
		add(codeAccent, fmt.Sprintf("Live probe check  ·  %d ready", ready))
	}
	matches := s.exploration.MatchPlan(s.discovery)
	if matches != nil {
		add(codeMuted, matches.Summary())
	}
	pending, verified := s.discoveryGroups(width, active)
	if !s.discovery.Declared {
		body = append(body, pending...)
	}
	for _, group := range s.discovery.Milestones {
		shown := false
		for _, b := range group.Behaviors {
			if b.Verified || b.Status == "bound" && checkpoint != "" {
				continue
			}
			if !shown {
				add(codeAccent, group.Source)
				shown = true
			}
			label := fmt.Sprintf("%d  %s", b.Line, b.Symbol)
			if active.subjects[b.Symbol] {
				body = append(body, activeLabel(width, label)...)
			} else {
				add(codeWarn, label)
			}
			detail := b.Status
			if b.Reason != "" {
				detail += " · " + b.Reason
			}
			add(codeMuted, "  "+detail)
			if question := matches.Example(b.Symbol); question != "" {
				add(codeMuted, fmt.Sprintf("  Review L%d · %s", matches.Lines[b.Symbol][0], question))
			}
		}
	}
	body = append(body, s.proposedRows(width)...)
	return header, append(body, verified...)
}

func (s *codeSession) explorationView(width, height int) (header, body []*ui.Node) {
	header = append(header, sideRow(codeAccent, true, "Oracle exploration"))
	add := func(color, text string) {
		for _, line := range strings.Split(sumi.WrapText(plainCodeText(text), int64(width), "wrap"), "\n") {
			body = append(body, sideRow(color, false, line))
		}
	}
	p := s.exploration
	if p == nil {
		add(codeMuted, "No source review checkpoint yet.")
		add(codeMuted, "Use explore IR in an editable view or run work --explore.")
		return header, body
	}
	c := p.ProgressFor(s.discovery)
	if c.Unreviewed > 0 {
		header = append(header, sideRow(codeWarn, true, fmt.Sprintf("%d proposed location(s) need review", c.Unreviewed)))
	} else if height >= 4 {
		done, total, unit := c.Reviewed, c.Anchors, "locations"
		if done == total && c.Focused < c.Followups {
			done, total, unit = c.Focused, c.Followups, "focused reviews"
		}
		header = append(header, sideRow(codeAccent, true, fmt.Sprintf("%d/%d %s  ·  %s", done, total, unit, plannedPercent(done, total))))
	}
	if height >= 5 {
		header = append(header, sideRow(codeMuted, false, fmt.Sprintf("%d/%d files  ·  %d proposals", c.Complete, c.Files, c.Proposals)))
	}
	if c.Unreviewed > 0 {
		add(codeMuted, "The previous review covered a different set of locations.")
		if !s.follow {
			add(codeMuted, "Use /discover to review the new locations.")
		}
	} else if p.State == "complete" {
		add(codeAccent, "Indexed source review complete")
		if s.discovery != nil {
			plan := s.discovery.Counts()
			add(codeWarn, fmt.Sprintf("IR plan · %d/%d verified", plan.Verified, plan.Total))
			if plan.Total > plan.Verified {
				add(codeWarn, discoveryAvailability(plan))
				hint := "/plan to inspect pending work"
				if s.follow {
					hint = "d to inspect pending work"
				} else if plan.Ready+plan.Repair > 0 && s.goal != nil && s.goal.Status == "waiting" && strings.HasPrefix(s.goal.Detail, "Discovery only.") {
					hint = "/plan for details · /implement to start"
				}
				add(codeMuted, hint)
			}
		} else if s.discoveryErr != "" {
			add(codeWarn, s.discoveryErr)
		}
	} else {
		add(codeWarn, strings.TrimSpace(strings.ToUpper(p.State)+"  "+p.Active))
	}
	if height >= 4 && c.Anchors == c.Reviewed && c.Focused < c.Followups {
		add(codeMuted, fmt.Sprintf("%d/%d locations reviewed", c.Reviewed, c.Anchors))
	} else if c.Followups > 0 {
		add(codeAccent, fmt.Sprintf("%d/%d focused reviews · %s", c.Focused, c.Followups, plannedPercent(c.Focused, c.Followups)))
	}
	// Render a bounded selection in the live view. A large saved review
	// shouldn't turn every keystroke into thousands of layout operations.
	if c.Proposals > 0 {
		add(codeMuted, "Proposals · awaiting measurement")
		for _, name := range p.Recent {
			for _, file := range p.Files {
				if file.Source != name || len(file.Proposals) == 0 {
					continue
				}
				b := file.Proposals[len(file.Proposals)-1]
				add(codeAccent, fmt.Sprintf("%s:%d", file.Source, b.Line))
				add(codeMuted, b.Behavior)
				break
			}
		}
		add(codeMuted, "All proposals in docs/EXPLORATION.md")
	}
	for _, file := range p.Files {
		color := codeMuted
		if file.Source == p.Active {
			color = codeWarn
		} else if len(file.Reviewed) == file.Total && len(file.Focused) == file.Followups {
			color = codeAccent
		}
		add(color, fmt.Sprintf("%d/%d  %s", len(file.Reviewed), file.Total, file.Source))
	}
	return header, body
}
