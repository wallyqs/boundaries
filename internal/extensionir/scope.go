package extensionir

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

// Scope proves a successful, non-interactive return from an otherwise
// unsupported helper. The boundary must check the same argument conditions
// before opening a session. A miss terminates the invocation. None of
// the suffix (including an interactive or privileged fallback) is lowered.
type Scope struct {
	Procedure string      `json:"procedure"`
	File      string      `json:"file"`
	Line      int         `json:"line"`
	Requires  []Predicate `json:"requires"`
	Lookup    string      `json:"lookup"`
}

// BranchAtoms separates a conjunction into its original short-circuit
// operands. Only a conjunction with no init or else can be nested into
// if statements without duplicating branches or changing evaluation.
func BranchAtoms(s *ast.IfStmt) []ast.Expr {
	var out []ast.Expr
	var add func(ast.Expr)
	add = func(e ast.Expr) {
		if b, ok := ast.Unparen(e).(*ast.BinaryExpr); ok && b.Op == token.LAND && s.Init == nil && s.Else == nil {
			add(b.X)
			add(b.Y)
		} else {
			out = append(out, e)
		}
	}
	add(s.Cond)
	return out
}

func Atom(fs *token.FileSet, fn *ast.FuncDecl, s *ast.IfStmt, n int, expr ast.Expr) (Predicate, *ast.SelectorExpr) {
	test := *s
	test.Cond = expr
	v, sel := BranchExpression(fs, fn, &test)
	if sel != nil && n > 0 {
		v.Symbol += fmt.Sprintf("_%d", n+1)
	}
	return v, sel
}

// A cut is admitted only for a read whose *entire* key is proved by
// scalar parser fields, followed by a successful error check and a
// return. Never speculate past an unknown effect or drop a write.
func (p *projection) scopeFor(fn *ast.FuncDecl, s *ast.IfStmt) *Scope {
	if s.Init != nil || s.Else != nil || len(s.Body.List) != 2 || len(p.code.records) == 0 {
		return nil
	}
	set, ok := s.Body.List[0].(*ast.AssignStmt)
	if !ok || len(set.Rhs) != 1 || len(set.Lhs) < 1 {
		return nil
	}
	lookup, ok := set.Rhs[0].(*ast.CallExpr)
	if !ok || lookup.Ellipsis.IsValid() {
		return nil
	}
	f := p.target(lookup.Fun)
	if f == nil || f.Pkg() == p.Package {
		return nil
	}
	key := qualified(f)
	port, err := p.env.operation(key)
	if err != nil || port.Kind != "sdk" || !port.ReadOnly || port.Grant != key {
		return nil
	}
	test, ok := s.Body.List[1].(*ast.IfStmt)
	if !ok || test.Init != nil || test.Else != nil || len(test.Body.List) != 1 {
		return nil
	}
	ret, ok := test.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 0 {
		return nil
	}
	cond, ok := ast.Unparen(test.Cond).(*ast.BinaryExpr)
	if !ok || cond.Op != token.EQL {
		return nil
	}
	x, ok := cond.X.(*ast.Ident)
	y, nilID := cond.Y.(*ast.Ident)
	lhs, local := set.Lhs[len(set.Lhs)-1].(*ast.Ident)
	if !ok || !nilID || !local || p.Info.ObjectOf(x) != p.Info.ObjectOf(lhs) || p.Info.ObjectOf(y) != types.Universe.Lookup("nil") || !types.Identical(p.Info.TypeOf(x), types.Universe.Lookup("error").Type()) {
		return nil
	}
	at := p.position(s)
	scope := &Scope{Procedure: p.fn, File: at.Filename, Line: at.Line, Lookup: key}
	atoms := BranchAtoms(s)
	if len(atoms) != len(lookup.Args) || len(atoms) < 1 || len(atoms) > 8 {
		return nil
	}
	for i, e := range atoms {
		a, sel := Atom(p.Tokens, fn, s, i, e)
		if sel == nil || a.Compare != "!=" || a.Type != "string" || a.Value != "" || p.inputs[p.code.records[0].Name+"."+a.Field].Type != "string" {
			return nil
		}
		arg, ok := ast.Unparen(lookup.Args[i]).(*ast.SelectorExpr)
		if !ok || p.Info.ObjectOf(arg.Sel) != p.Info.ObjectOf(sel.Sel) {
			return nil
		}
		obj, ok := arg.X.(*ast.Ident)
		if !ok || p.Info.ObjectOf(obj) != p.receiver {
			return nil
		}
		scope.Requires = append(scope.Requires, a)
	}
	return scope
}

func (p *projection) guarded(fn *ast.FuncDecl) term {
	for i, stmt := range fn.Body.List {
		test, ok := stmt.(*ast.IfStmt)
		if !ok || i+1 >= len(fn.Body.List) {
			continue
		}
		scope := p.scopeFor(fn, test)
		if scope == nil {
			continue
		}
		if p.cut == nil && len(p.options) < 8 {
			p.options = append(p.options, test)
		}
		if test != p.cut {
			continue
		}
		// The helper must be reached synchronously, before any effect which
		// cannot safely be abandoned. The dialect, never the proposer, declares
		// the small set of approved reads and session management primitives.
		prefix := p.block(fn.Body.List[:i])
		predicates := []term{}
		for j, e := range BranchAtoms(test) {
			_, sel := Atom(p.Tokens, fn, test, j, e)
			condition := p.measure(test, scope.Requires[j], sel)
			if condition.Op != "decision" {
				return p.fail(test, "unverified scope key")
			}
			predicates = append(predicates, condition)
		}
		body := p.statement(test.Body)
		for j := len(predicates) - 1; j >= 0; j-- {
			body = form("block", form("if", form("absent"), predicates[j], body, form("absent")))
		}
		for _, u := range p.code.ports {
			op := p.env.Calls[u.Operation]
			if op.Kind != "pure" && !op.ReadOnly {
				return p.fail(test, "effect before unresolved fallback")
			}
		}
		p.code.scope = scope
		p.code.catch = p.env.Catch
		prefix.Args = append(prefix.Args, body, form("discard", form("invoke", ref("operation", p.env.Stop))))
		return prefix
	}
	return p.statement(fn.Body)
}
