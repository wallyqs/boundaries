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

// The selected roadmap, pending work and evidence counts are independent
// of what the worker is doing. Match only the live step and its dependents.
type codeActivity struct {
	name, milestone, phase string
	attempt, attempts      int
	subjects               map[string]bool
	shellAudit             bool
}

func (s *codeSession) activeWork() codeActivity {
	if s.goal == nil || s.goal.Status != "running" {
		return codeActivity{}
	}
	if p := s.goal.CommandReview; p != nil && p.Active != "" {
		return codeActivity{name: p.Active, subjects: map[string]bool{p.Active: true}}
	}
	stage := s.log.stage
	if stage.RunID != "" && s.goal.RunID != "" && stage.RunID != s.goal.RunID {
		stage = learn.WorkEvent{}
	}
	a := codeActivity{
		name: stage.Symbol, milestone: stage.Milestone, phase: stage.Phase,
		attempt: stage.Attempt, attempts: stage.Attempts,
		shellAudit: stage.Phase == "provenance", subjects: make(map[string]bool),
	}
	if stage.Symbol != "" {
		a.subjects[stage.Symbol] = true
	}
	for _, symbol := range stage.Symbols {
		a.subjects[symbol] = true
	}
	// Compilation and nested acceptance stages can omit the symbol.
	// A shared IR or adapter job can advance several operations at once.
	if t := s.goal.ActiveTask; t != nil {
		if a.name == "" {
			a.name = t.Name
		}
		if a.phase == "" {
			a.phase = t.Stage
		}
		a.subjects[t.Name] = true
		for _, op := range t.Operations {
			a.subjects[op] = true
		}
	}
	return a
}

func (a codeActivity) roadmap(m codeMilestone) bool {
	return a.milestone != "" && a.milestone == m.id || a.shellAudit && m.shellAudit ||
		len(a.subjects) > 0 && slices.ContainsFunc(m.subjects, func(id string) bool { return a.subjects[id] })
}

func (a codeActivity) discovery(group learn.DiscoveryMilestone) bool {
	return len(a.subjects) > 0 && slices.ContainsFunc(group.Behaviors, func(b learn.DiscoveryBehavior) bool {
		return a.subjects[b.Symbol]
	})
}

// Operations can share a protocol. Name the method before the protocol
// and show active callers first when the pane has room for only one.
func (a codeActivity) driverRows(tasks []learn.DriverProgress, room int) (rows []*ui.Node) {
	for _, active := range []bool{true, false} {
		for _, task := range tasks {
			if len(rows)+2 > room {
				return rows
			}
			if task.State == "verified" || active != slices.ContainsFunc(task.Commands, func(id string) bool { return a.subjects[id] }) {
				continue
			}
			method := task.API[strings.LastIndexByte(task.API, '.')+1:]
			label := plainCodeText(method + " · " + strings.ReplaceAll(task.State, "_", " ") + " · " + task.Protocol)
			if active {
				rows = append(rows, activeRow("▶ "+label))
			} else {
				rows = append(rows, sideRow(codeWarn, false, label))
			}
			if x := task.Expansion; x != nil && len(rows)+3 <= room {
				rows = append(rows, sideRow(codeMuted, false, plainCodeText(x.Stage+" · "+x.Diagnostic)))
			}
			if task.Reason != "" {
				rows = append(rows, sideRow(codeMuted, false, plainCodeText(task.Reason)))
			}
			if task.Next != "" && len(rows) < room {
				rows = append(rows, sideRow(codeMuted, false, plainCodeText(task.Next)))
			}
		}
	}
	return rows
}

func activeRow(text string) *ui.Node {
	return ui.Text(codeRowStyle(),
		ui.Span(ui.Style{"color": codeBorder}, "│ "),
		ui.Span(ui.Style{"color": "#10232c", "backgroundColor": codeAccent, "bold": true}, text))
}

func activeLabel(width int, text string) []*ui.Node {
	var rows []*ui.Node
	for _, line := range strings.Split(sumi.WrapText("▶ "+plainCodeText(text), int64(width), "wrap"), "\n") {
		rows = append(rows, activeRow(line))
	}
	return rows
}

// Keep the current work visible without moving the reader's scroll position.
// List the specific IR group before a potentially much broader roadmap row.
func (s *codeSession) activityRows(a codeActivity, width, room int) (rows []*ui.Node) {
	if room <= 0 {
		return nil
	}
	var active []codeMilestone
	// A discovery group can mirror a roadmap milestone. Keep its position,
	// but use the roadmap counts in the milestones pane when both match.
	positions := make(map[string]int)
	add := func(m codeMilestone) {
		if i, ok := positions[m.id]; ok {
			active[i] = m
			return
		}
		positions[m.id] = len(active)
		active = append(active, m)
	}
	var last *ui.Node
	if s.discovery != nil {
		for _, group := range s.discovery.Milestones {
			if a.discovery(group) {
				done, total := group.Progress()
				add(codeMilestone{id: group.ID, done: done, total: total})
			} else if !s.showPlan && s.lastVerified != "" && slices.ContainsFunc(group.Behaviors, func(b learn.DiscoveryBehavior) bool {
				return b.Verified && b.Symbol == s.lastVerified
			}) {
				done, total := group.Progress()
				last = discoveryRow(width, codeMuted, "Last "+group.ID, done, total, false)
			}
		}
	}
	if !s.showPlan {
		for _, m := range s.plan {
			if a.roadmap(m) {
				add(m)
			}
		}
	}
	// Reserve room for scrolling through the rest of the plan.
	n := min(len(active), 3, room)
	for i, m := range active[:n] {
		prefix := "Now  "
		if i == n-1 && n < len(active) {
			prefix = fmt.Sprintf("Now +%d  ", len(active)-n)
		}
		rows = append(rows, discoveryRow(width, codeAccent, prefix+m.id, m.done, m.total, true))
	}
	if a.name != "" {
		// Registrations share long prefixes. Keep the distinguishing suffix.
		name := strings.ReplaceAll(plainCodeText(a.name), "\n", " ")
		if n == 0 {
			return []*ui.Node{activeRow("Now  " + sumi.WrapText(name, int64(max(1, width-5)), "truncate-start"))}
		}
		if room > n {
			if a.phase != "" {
				name = strings.ToUpper(strings.ReplaceAll(plainCodeText(a.phase), "\n", " ")) + " · " + name
			}
			if a.attempt > 0 && a.attempts > 0 {
				detail := fmt.Sprintf("%s · attempt %d/%d", name, a.attempt, a.attempts)
				if int(sumi.StringWidth(detail)) <= width-2 {
					name = detail
				}
			}
			rows = append(rows, sideRow(codeAccent, false, "  "+sumi.WrapText(name, int64(max(1, width-2)), "truncate-start")))
		}
	} else if n == 0 && last != nil {
		rows = append(rows, last)
	}
	return rows
}
