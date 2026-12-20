package provenance

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
)

// A learned path can contain callbacks. Do not let a detached helper
// satisfy the ordinary host or IR witnesses. In addition to the entire
// checked body digest, require a returned invocation, one local procedure
// per replayed reduction and a call path to each one from the entry point.
func acquiredClosures(body *ast.BlockStmt, link *extensionir.Link, qualifier string) (map[token.Pos]bool, error) {
	if err := link.Check(); err != nil {
		return nil, err
	}
	if body == nil || len(body.List) == 0 {
		return nil, errors.New("empty learned action")
	}
	ret, ok := body.List[len(body.List)-1].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil, errors.New("expected direct learned action return")
	}
	invoke, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || len(invoke.Args) != 0 {
		return nil, errors.New("expected a closed action invocation")
	}
	fn, ok := invoke.Fun.(*ast.FuncLit)
	if !ok || fn.Type.Params.NumFields() != 0 || fn.Type.Results.NumFields() != 1 || nameOf(fn.Type.Results.List[0].Type) != "error" {
		return nil, errors.New("missing immediate learned action")
	}
	list := fn.Body.List
	if len(list) == 0 {
		return nil, errors.New("empty procedure graph")
	}
	root, ok := list[len(list)-1].(*ast.BlockStmt)
	if !ok {
		return nil, errors.New("missing executable entry block")
	}
	helpers := map[string]*ast.FuncLit{}
	for _, s := range list[:len(list)-1] {
		a, ok := s.(*ast.AssignStmt)
		if !ok || len(a.Lhs) != 1 || len(a.Rhs) != 1 || a.Tok != token.ASSIGN {
			continue
		}
		impl, ok := a.Rhs[0].(*ast.FuncLit)
		if !ok {
			continue
		}
		id := nameOf(a.Lhs[0])
		if helpers[id] != nil || id != fmt.Sprintf("step%d", len(helpers)+2) {
			return nil, errors.New("duplicate or out-of-order learned procedure")
		}
		helpers[id] = impl
	}
	if len(helpers)+1 != len(link.Reductions) {
		return nil, errors.New("learned procedure count changed")
	}
	allowed := map[token.Pos]bool{fn.Pos(): true}
	visiting := map[string]bool{}
	visited := map[string]bool{}
	var bad error
	var visit func(ast.Node)
	visit = func(b ast.Node) {
		predicates := map[token.Pos]bool{}
		mark := func(cond ast.Expr) {
			test, ok := cond.(*ast.SelectorExpr)
			if !ok || test.Sel.Name != "Accept" {
				return
			}
			if call, ok := test.X.(*ast.CallExpr); ok && len(call.Args) == 1 && !call.Ellipsis.IsValid() {
				predicates[call.Pos()] = true
			}
		}
		ast.Inspect(b, func(n ast.Node) bool {
			if bad != nil {
				return false
			}
			switch x := n.(type) {
			case *ast.FuncLit:
				allowed[x.Pos()] = true
			case *ast.IfStmt:
				mark(x.Cond)
			case *ast.SwitchStmt:
				// Only a single boolean test in a tagless switch consumes a
				// measured callback decision. Neither a switch tag nor an
				// unused invocation in its body is a predicate.
				if x.Tag == nil && x.Init == nil {
					for _, s := range x.Body.List {
						if c, ok := s.(*ast.CaseClause); ok && len(c.List) == 1 {
							mark(c.List[0])
						}
					}
				}
			case *ast.CallExpr:
				if sel, ok := x.Fun.(*ast.SelectorExpr); ok && nameOf(sel.X) == qualifier && qualifier != "" && !predicates[x.Pos()] {
					bad = errors.New("learned IR call must drive a measured branch")
					return false
				}
				name := nameOf(x.Fun)
				if helper := helpers[name]; helper != nil {
					if visiting[name] {
						bad = errors.New("recursive learned procedure")
						return false
					}
					if !visited[name] {
						visiting[name] = true
						visit(helper)
						delete(visiting, name)
						visited[name] = true
					}
				}
			}
			return true
		})
	}
	visit(root)
	if bad != nil {
		return nil, bad
	}
	if len(visited) != len(helpers) {
		return nil, errors.New("unreachable learned procedure")
	}
	return allowed, nil
}
