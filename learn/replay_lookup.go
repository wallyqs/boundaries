package learn

import (
	"fmt"
	"slices"

	"github.com/wallyqs/boundaries.dev/ir"
)

// A private scalar lookup is the one case where independent branches can
// be combined without copying unrelated declarations. Accept only exact
// equality on one string parameter, a distinct constant per case, and a
// constant fallback. Both early returns and a final result local occur in
// transcriptions. No fixture values or input-specific rules are inserted.
type helperLookup struct {
	keys     []string
	values   map[string]string
	fallback string
}

func readLookup(f *ir.Func) *helperLookup {
	if len(f.Params) != 1 || f.Params[0].Type.Kind != ir.KindString || f.Ret.Kind != ir.KindString || len(f.Body) < 3 {
		return nil
	}
	body := f.Body
	end, ok := body[len(body)-1].(*ir.ReturnStmt)
	if !ok {
		return nil
	}
	body = body[:len(body)-1]
	result := end.Value.Binding
	fallback := end.Value.Lit
	if result != "" {
		init, ok := body[0].(*ir.AssignStmt)
		if !ok || !init.Declare || init.Target != result || init.Expr.Op != "core.literal" {
			return nil
		}
		fallback = init.Expr.Lit
		body = body[1:]
	}
	if fallback == nil || fallback.Kind != ir.LitString || len(body)%2 != 0 || len(body) > 256 {
		return nil
	}
	out := &helperLookup{values: map[string]string{}, fallback: fallback.Str}
	for len(body) > 0 {
		test, ok := body[0].(*ir.AssignStmt)
		if !ok || test.Target == result || test.Target == f.Params[0].Name || test.Expr.Op != "core.eq" || len(test.Expr.Args) != 2 {
			return nil
		}
		arg, key := test.Expr.Args[0], test.Expr.Args[1].Lit
		if arg.Binding != f.Params[0].Name || key == nil || key.Kind != ir.LitString {
			return nil
		}
		branch, ok := body[1].(*ir.IfStmt)
		if !ok || branch.Cond.Binding != test.Target || branch.HasElse || len(branch.Then) != 1 {
			return nil
		}
		var value *ir.Literal
		switch stmt := branch.Then[0].(type) {
		case *ir.ReturnStmt:
			value = stmt.Value.Lit
		case *ir.AssignStmt:
			if result == "" || stmt.Declare || stmt.Target != result || stmt.Expr.Op != "core.literal" {
				return nil
			}
			value = stmt.Expr.Lit
		}
		if _, duplicate := out.values[key.Str]; duplicate || value == nil || value.Kind != ir.LitString {
			return nil
		}
		out.keys = append(out.keys, key.Str)
		out.values[key.Str] = value.Str
		body = body[2:]
	}
	return out
}

func (l *helperLookup) withFallback(f *ir.Func, fallback string) *ir.Func {
	next := *f
	next.Body = nil
	arg := f.Params[0].Name
	literal := func(value string) *ir.Operand { return &ir.Operand{Lit: &ir.Literal{Kind: ir.LitString, Str: value}} }
	for i, k := range l.keys {
		cond := fmt.Sprintf("match_%d", i+1)
		if cond == arg {
			cond += "_key"
		}
		test := &ir.Expr{Op: "core.eq", Args: []*ir.Operand{{Binding: arg}, literal(k)}}
		next.Body = append(next.Body, &ir.AssignStmt{Declare: true, Target: cond, Expr: test}, &ir.IfStmt{
			Cond: &ir.Operand{Binding: cond}, Then: []ir.Stmt{&ir.ReturnStmt{Value: literal(l.values[k])}},
		})
	}
	next.Body = append(next.Body, &ir.ReturnStmt{Value: literal(fallback)})
	return &next
}

// Keep source order and never resolve conflicting key values by voting.
// Every candidate fallback must have appeared in a compatible draft.
func mergeLookups(base *ir.Module, alternatives []helperAlternative) []helperAlternative {
	var merged []helperAlternative
	for i, decl := range base.Decls {
		f, ok := decl.(*ir.Func)
		if !ok || f.Public() {
			continue
		}
		l := readLookup(f)
		if l == nil {
			continue
		}
		count := len(l.keys)
		var defaults []string
		for _, alt := range alternatives {
			if alt.index != i {
				continue
			}
			other := readLookup(alt.fn)
			if other == nil {
				continue
			}
			if slices.ContainsFunc(other.keys, func(k string) bool { v, ok := l.values[k]; return ok && v != other.values[k] }) {
				continue
			}
			for _, k := range other.keys {
				if _, ok := l.values[k]; !ok {
					l.keys = append(l.keys, k)
					l.values[k] = other.values[k]
				}
			}
			if other.fallback != l.fallback && !slices.Contains(defaults, other.fallback) {
				defaults = append(defaults, other.fallback)
			}
		}
		if len(l.keys) > 128 {
			continue
		}
		if len(l.keys) > count {
			defaults = append(defaults, l.fallback)
		}
		for _, fallback := range defaults {
			merged = append(merged, helperAlternative{index: i, fn: l.withFallback(f, fallback), merged: true})
			if len(merged) == 2 {
				return merged
			}
		}
	}
	return merged
}
