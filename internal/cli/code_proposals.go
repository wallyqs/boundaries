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

// A partial "show discoveries" is still a request for a view. Require the
// complete command before taking a filter so longer guidance stays intact.
func discoveryQuery(q string) (string, bool) {
	q = strings.TrimRight(q, ".?")
	switch q {
	case "show plan", "show ir plan", "show discovery plan", "show discovery", "show discoveries", "discoveries", "show pending", "/plan":
		return "", true
	}
	if word, ok := strings.CutPrefix(q, "show "); ok && len(word) >= len("discov") && strings.HasPrefix("discoveries", word) {
		return "", true
	}
	for _, prefix := range []string{"/plan ", "show discoveries for ", "show discovery for ", "show discoveries "} {
		if focus, ok := strings.CutPrefix(q, prefix); ok && focus != "" {
			return focus, true
		}
	}
	return "", false
}

// Short option names are case sensitive, even in natural language.
func optionFocus(line, focus string) string {
	if len(focus) == 2 && strings.HasPrefix(focus, "-") {
		fields := strings.Fields(strings.TrimRight(strings.TrimSpace(line), ".?"))
		if len(fields) > 0 {
			return fields[len(fields)-1]
		}
	}
	return focus
}

// Proposed groups count source review separately from the roadmap's gate.
// The detail view always retains the source location behind each proposal.
func (s *codeSession) proposedRows(width int) []*ui.Node {
	if s.discovery == nil || len(s.discovery.Proposals) == 0 && s.planFocus == "" {
		return nil
	}
	var out []*ui.Node
	add := func(color, text string) {
		for _, line := range strings.Split(sumi.WrapText(plainCodeText(text), int64(width), "wrap"), "\n") {
			out = append(out, sideRow(color, false, line))
		}
	}
	reviewed := map[string]map[int]bool{}
	questions := map[string][]learn.Observation{}
	var activeFile string
	var activeLines []int
	if p := s.exploration; p != nil && p.OracleDigest == s.discovery.OracleDigest {
		if p.State == "exploring" {
			activeFile, activeLines = p.Active, p.ActiveLines
		}
		for _, f := range p.Files {
			reviewed[f.Source] = map[int]bool{}
			for _, line := range f.Reviewed {
				reviewed[f.Source][line] = true
			}
			questions[f.Source] = f.Proposals
		}
	}
	if s.planFocus == "" {
		add(codeMuted, "/plan GROUP or /plan --option to inspect")
	}
	found := false
	groups := s.discovery.Proposals
	if s.planFocus != "" {
		groups = slices.Concat(s.discovery.Milestones, groups)
	} else if s.showPlan {
		// Keep runnable option milestones above the C source review list.
		groups = slices.Clone(groups)
		slices.SortStableFunc(groups, func(a, b learn.DiscoveryMilestone) int { return strings.Compare(b.Kind, a.Kind) })
	}
	lastKind := ""
	for _, g := range groups {
		option := g.Kind == "option" && len(g.Behaviors) > 0 && g.Behaviors[0].Status != "" && g.Behaviors[0].Status != "review"
		if option && !s.showPlan {
			continue
		} // Already shown in the milestones pane.
		open := s.planFocus == "" || strings.Contains(strings.ToLower(g.ID+" "+g.Source), s.planFocus)
		done, active := 0, false
		var rows []learn.DiscoveryBehavior
		for _, b := range g.Behaviors {
			if strings.HasPrefix(s.planFocus, "-") {
				if b.Alias != s.planFocus && b.Symbol != s.planFocus {
					continue
				}
			} else if !open && !strings.Contains(strings.ToLower(b.Symbol), s.planFocus) {
				continue
			}
			if option && b.Verified || !option && reviewed[g.Source][b.Line] {
				done++
			}
			active = active || activeFile == g.Source && slices.Contains(activeLines, b.Line)
			rows = append(rows, b)
		}
		if len(rows) == 0 {
			continue
		}
		found = true
		if s.planFocus == "" && g.Kind != lastKind {
			lastKind = g.Kind
			if option {
				add(codeAccent, "Options · verified by executable")
			} else {
				add(codeAccent, "Source review")
			}
		}
		if g.Kind == "" {
			add(codeAccent, g.ID+" · roadmap")
		} else {
			out = append(out, discoveryRow(width, codeAccent, g.ID, done, len(rows), active))
		}
		if s.planFocus == "" {
			continue
		}
		add(codeMuted, g.Source)
		for _, b := range rows {
			label := b.Spelling()
			if option {
				label += " · " + b.Status
			}
			add(codeWarn, fmt.Sprintf("L%d  %s", b.Line, label))
			add(codeMuted, b.Reason)
			for _, q := range questions[g.Source] {
				if q.Symbol == b.Symbol && q.Line >= b.Line && (g.Kind == "" || q.Line == b.Line) {
					add(codeAccent, fmt.Sprintf("L%d  %s", q.Line, q.Behavior))
					add(codeMuted, q.Probe)
				}
			}
		}
	}
	if !found {
		add(codeMuted, "No proposals match. Use /plan to see every group.")
	}
	return out
}
