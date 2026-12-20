package learn

import (
	"slices"
	"strings"
)

const focusedReview = "followup"

// A plan can direct attention to a declaration. Only an exact, in-scope
// match in the pinned source index may supply the excerpt or the citation.
func (p *Exploration) followups(index *sourceIndex, plan *DiscoveryPlan, prev *Exploration, i int, anchors []explorationAnchor) []reviewBatch {
	if plan == nil || plan.OracleDigest != p.OracleDigest || plan.Requirements != p.Requirements {
		return nil
	}
	f := &p.Files[i]
	var old FileReview
	if prev != nil && prev.OracleDigest == p.OracleDigest {
		for _, prior := range prev.Files {
			if prior.Source == f.Source {
				old = prior
				break
			}
		}
	}
	lines := index.files[f.Source]
	seen := map[int]bool{}
	batches := f.statementReviews(plan, old, lines, i, seen)
	for _, group := range plan.Milestones {
		if group.Source != f.Source {
			continue
		}
		for _, b := range group.Behaviors {
			if b.Verified || b.Status == "deferred" || seen[b.Line] {
				continue
			}
			n := slices.IndexFunc(index.declarations(f.Source), func(d sourceDeclaration) bool {
				return d.Line == b.Line && d.Symbol == b.Symbol && d.statement.parent == ""
			})
			if n < 0 {
				continue
			}
			d := index.declarations(f.Source)[n]
			if d.Line < 1 || d.End < d.Line || d.End > len(lines) {
				continue
			}
			seen[b.Line] = true
			// A broad batch can cover many decisions while yielding only
			// a few suggestions. A question about a sibling isn't coverage.
			hasQuestion := false
			covered := map[int]bool{}
			for _, q := range f.Proposals {
				if q.Symbol == d.Symbol && q.Line >= d.Line && q.Line <= d.End {
					covered[q.Line] = true
					hasQuestion = true
				}
			}
			a := explorationAnchor{Line: d.Line, Symbol: d.Symbol, Kind: focusedReview}
			if !hasQuestion && f.needsReview(old, a, b.Status == "adapter") {
				text := singleLine(strings.Join(lines[d.Line-1:d.End], "\n"))
				a.Excerpt = clipTraceText(text, 3200)
				batches = append(batches, reviewBatch{i, []explorationAnchor{a}})
			}
			var decisions []explorationAnchor
			for _, a := range anchors {
				if a.Symbol != d.Symbol || a.Line <= d.Line || a.Line > d.End || covered[a.Line] || seen[a.Line] {
					continue
				}
				switch a.Kind {
				case "branch", "choice", "iteration":
					decisions = append(decisions, a)
				}
			}
			// A lone decision with no proposal already has a dedicated
			// declaration review. Keep a saved decision review across rescans.
			if !hasQuestion && len(decisions) == 1 && !slices.Contains(old.Focused, decisions[0].Line) {
				continue
			}
			var pending []explorationAnchor
			for _, a := range decisions {
				if f.needsReview(old, a, b.Status == "adapter") {
					a.Decision, a.Kind = a.Kind, focusedReview
					pending = append(pending, a)
				}
			}
			for batch := range slices.Chunk(pending, 5) {
				batches = append(batches, reviewBatch{i, batch})
			}
		}
	}
	return batches
}

// Remember successful empty responses as well as proposals. A previously
// blocked method can become ready without losing its earlier suggestions.
func (f *FileReview) needsReview(old FileReview, a explorationAnchor, eligible bool) bool {
	if !slices.Contains(old.Focused, a.Line) {
		if !eligible {
			return false
		}
		f.Followups++
		return true
	}
	f.Followups++
	q := slices.IndexFunc(old.Proposals, func(q Observation) bool {
		return q.Kind == focusedReview && q.Symbol == a.Symbol && q.Line == a.Line
	})
	if slices.Contains(old.Statements, a.Line) {
		f.Statements = append(f.Statements, a.Line)
	} else if a.Decision == "statement" && q < 0 {
		// This line was reviewed only as part of a blocked method.
		return true
	}
	f.Focused = append(f.Focused, a.Line)
	if q >= 0 {
		f.Proposals = append(f.Proposals, old.Proposals[q])
	}
	return false
}

// One broad anchor can represent ten flags. Seeing the group is not a
// test suggestion for each pending flag. Recover the individual statements
// from the pinned AST without running a discovery hook or trusting snippets
// from the plan. Also include requests to extend existing fixture sets.
func (f *FileReview) statementReviews(plan *DiscoveryPlan, old FileReview, lines []string, i int, seen map[int]bool) []reviewBatch {
	var batches []reviewBatch
	var owners map[int]statementLocation
	var order []string
	grouped := map[string][]explorationAnchor{}
	for _, group := range plan.Milestones {
		if group.Source != f.Source {
			continue
		}
		for _, b := range group.Behaviors {
			if b.Verified || b.Status != "ready" || seen[b.Line] || !strings.Contains(b.Symbol, ".") {
				continue
			}
			if owners == nil {
				owners = statementOwners(f.Source, lines)
			}
			loc := owners[b.Line]
			if loc.parent == "" || !strings.HasPrefix(b.Symbol, loc.parent+".") || b.Line < 1 || loc.end < b.Line || loc.end > len(lines) {
				continue
			}
			seen[b.Line] = true
			a := explorationAnchor{Line: b.Line, Symbol: loc.parent, Kind: focusedReview, Decision: "statement"}
			if slices.ContainsFunc(f.Proposals, func(q Observation) bool { return q.Line == a.Line && q.Symbol == a.Symbol }) ||
				!f.needsReview(old, a, true) {
				continue
			}
			text := strings.Join(lines[b.Line-1:loc.end], "\n")
			switch {
			case loc.isChoice(b.Symbol) && loc.caseHeaders != "":
				text = loc.caseHeaders
			case loc.isCondition(b.Symbol) && loc.condition != "":
				text = loc.condition
			case loc.isSequence(b.Symbol) && loc.sequenceEnd > 0:
				text = strings.Join(lines[b.Line-1:loc.sequenceEnd], "\n")
			}
			if grouped[loc.parent] == nil {
				order = append(order, loc.parent)
			}
			a.Excerpt = clipTraceText(singleLine(text), 1200)
			grouped[loc.parent] = append(grouped[loc.parent], a)
		}
	}
	for _, name := range order {
		for batch := range slices.Chunk(grouped[name], 5) {
			batches = append(batches, reviewBatch{i, batch})
		}
	}
	return batches
}

func (f *FileReview) earlierQuestions(symbol string) []string {
	var questions []string
	for i := len(f.Proposals) - 1; i >= 0 && len(questions) < 6; i-- {
		q := f.Proposals[i]
		if q.Symbol == symbol {
			questions = append(questions, clipTraceText(q.Behavior, 200))
		}
	}
	return questions
}
