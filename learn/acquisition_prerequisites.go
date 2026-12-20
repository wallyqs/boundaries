package learn

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// ProjectionBlocker records the first unresolved operation in a typed
// projection, which can be inside a helper shared across command families.
// Keep it separate from root prerequisites. A downstream missing operation
// must not prevent measurement of an earlier primitive in the same path.
type ProjectionBlocker struct {
	API       string                       `json:"api"`
	Signature string                       `json:"signature"`
	Callers   []string                     `json:"callers"`
	Distinct  int                          `json:"distinct_declarations"`
	Sites     []extensionir.UnresolvedCall `json:"sites"`
}

func directDependency(graph extensionir.Dependencies, site extensionir.UnresolvedCall) bool {
	if site.API == "" || site.Signature == "" || site.Procedure == "" || site.File == "" || site.Line < 1 || site.Column < 1 {
		return false
	}
	for _, f := range graph.Procedures {
		if f.Name != site.Procedure || f.File != site.File || site.Declaration != 0 && f.Line != site.Declaration {
			continue
		}
		for _, e := range f.Edges {
			if e.Role == "external" && e.Target == site.API && e.Line == site.Line {
				return true
			}
		}
	}
	return false
}

func (q *synthesisQueue) projectionBlockers(plan *AcquisitionPlan) []ProjectionBlocker {
	type key struct{ api, signature string }
	groups := map[key]*ProjectionBlocker{}
	roots := map[key]map[string]bool{}
	for _, g := range plan.Gaps {
		if g.Missing == deniedEffect {
			continue
		}
		for _, caller := range g.Callers {
			if q.deferredOperation(caller.ID) || caller.Action == "" {
				continue
			}
			a := q.catalog.Assessments[caller.ID]
			if a.Needs == "" || a.Proof != nil || a.BlockedCall == nil || !directDependency(q.catalog.AcquisitionCalls[caller.ID], *a.BlockedCall) {
				continue
			}
			site := *a.BlockedCall
			k := key{site.API, site.Signature}
			if groups[k] == nil {
				groups[k] = &ProjectionBlocker{API: site.API, Signature: site.Signature}
				roots[k] = map[string]bool{}
			}
			x := groups[k]
			x.Callers = append(x.Callers, caller.ID)
			roots[k][caller.Action] = true
			if !slices.Contains(x.Sites, site) {
				x.Sites = append(x.Sites, site)
			}
		}
	}
	var out []ProjectionBlocker
	for k, x := range groups {
		slices.Sort(x.Callers)
		x.Callers = slices.Compact(x.Callers)
		x.Distinct = len(roots[k])
		slices.SortFunc(x.Sites, func(a, b extensionir.UnresolvedCall) int {
			return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), strings.Compare(a.Procedure, b.Procedure))
		})
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b ProjectionBlocker) int {
		return cmp.Or(cmp.Compare(b.Distinct, a.Distinct), cmp.Compare(len(b.Callers), len(a.Callers)), strings.Compare(a.API, b.API), strings.Compare(a.Signature, b.Signature))
	})
	return out
}

func (b ProjectionBlocker) summary() string {
	at := b.Sites[0]
	return fmt.Sprintf("%s in %s (%s:%d) blocks %d commands via %d entry declarations", b.API, at.Procedure, at.File, at.Line, len(b.Callers), b.Distinct)
}

// Screen out projections that cannot witness a required terminal effect
// before asking the model to bind them or generating expensive probes.
// This is a rejection filter only. A match never replaces shell provenance.
func terminalWitnessGap(a extensionir.Assessment, shell *manifest.GoShell) string {
	if a.TerminalCalls == nil || a.Proof == nil || !a.Proof.LocalOutput() {
		return ""
	}
	if shell == nil {
		return "no shell provenance for projected terminal effects"
	}
	needed := map[string]bool{}
	for _, u := range a.Proof.Uses {
		if u.Effect != "" {
			needed[u.Effect] = true
		}
	}
	for _, effect := range slices.Sorted(maps.Keys(needed)) {
		names := a.TerminalCalls[effect]
		if !slices.ContainsFunc(names, func(n string) bool { return n != "" && slices.Contains(shell.Hosts[effect], n) }) {
			if len(names) == 0 {
				return "no stable named host call for " + effect
			}
			return fmt.Sprintf("missing host witness for %s in projected calls %v", effect, names)
		}
	}
	return ""
}
