package learn

import (
	"reflect"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
)

// Replaying a saved set of extensions can discover its decisions in a
// different order from live acquisition. Only sort a contiguous suffix of
// record pairs and functions that we can independently regenerate exactly
// from acquired projections. Never move an unrelated or edited declaration.
func (q *synthesisQueue) orderAcquiredDecisions(m *ir.Module, current string) {
	if q == nil || q.catalog == nil || len(m.Decls) < 6 {
		return
	}
	programs := map[string]synthesis.RowProgram{}
	for _, r := range q.catalog.Routes {
		if !r.Projected() || r.Runtime.Path.Acquired == nil {
			continue
		}
		for id, p := range r.Runtime.Path.Projections {
			if prev, ok := programs[id]; ok && !reflect.DeepEqual(prev, p) {
				return
			}
			programs[id] = p
		}
	}
	if _, ok := programs[current]; !ok {
		return
	}
	type group struct {
		name  string
		decls []ir.Decl
	}
	var suffix []group
	for end := len(m.Decls); end >= 3; end -= 3 {
		f, ok := m.Decls[end-1].(*ir.Func)
		if !ok {
			break
		}
		file, id, ok := strings.Cut(f.Oracle(), ":")
		p, found := programs[id]
		if !ok || !found || file == "" || len(suffix) == 0 && id != current {
			break
		}
		task := &Task{SymbolID: id, FuncName: FuncNameFor(id), SourceRef: file}
		draft, err := rowDraft(p, task)
		if err != nil {
			break
		}
		const name = "generated"
		want, err := splice(`module @generated version "1" {}`, draft.block, task)
		decls := m.Decls[end-3 : end]
		if err != nil || want != ir.FormatModule(&ir.Module{Name: name, Version: "1", Decls: decls}) {
			break
		}
		suffix = append(suffix, group{f.Oracle(), slices.Clone(decls)})
	}
	if len(suffix) < 2 {
		return
	}
	slices.SortFunc(suffix, func(a, b group) int { return strings.Compare(a.name, b.name) })
	at := len(m.Decls) - 3*len(suffix)
	for _, part := range suffix {
		at += copy(m.Decls[at:], part.decls)
	}
}
