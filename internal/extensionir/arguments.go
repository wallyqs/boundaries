package extensionir

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

// inactiveBranches proves a helper's conditional body unreachable from
// this root. Account for every reference in the bounded closure, including
// references taken as values. A method expression can shift the operand
// positions, so it also disables specialization. Keep the original test
// as a fail-closed assertion in the generated code.
func (p *ProgramIndex) inactiveBranches(root string, env Dialect) map[*ast.IfStmt]bool {
	refs := map[*types.Func]int{}
	calls := map[*types.Func][]*ast.CallExpr{}
	dynamic := map[string]bool{}
	// Unlike the advisory call graph, follow *all* local function
	// references, including values first assigned to variables. Even
	// inside a closure they can supply a conflicting argument.
	queue := []string{root}
	seen := map[string]bool{root: true}
	for len(queue) > 0 {
		decl := p.Functions[queue[0]]
		queue = queue[1:]
		if decl == nil || decl.Body == nil {
			return nil
		}
		edges := 0
		for node := range ast.Preorder(decl.Body) {
			switch n := node.(type) {
			case *ast.Ident:
				f, ok := p.Info.Uses[n].(*types.Func)
				if !ok || f.Pkg() != p.Package {
					continue
				}
				edges++
				if edges > 256 {
					return nil
				}
				name := Symbol(f)
				// Projection checks the binding and its grants again. Never
				// reason about the internals of its replaced implementation.
				if env.Calls[name].Kind == "local" {
					if _, err := env.operation(name); err != nil {
						return nil
					}
					continue
				}
				if r := f.Signature().Recv(); r != nil && types.IsInterface(r.Type()) {
					// No local body exists. The ordinary projection must
					// resolve this dispatch separately.
					dynamic[f.Name()] = true
					continue
				}
				refs[f]++
				if !seen[name] {
					if len(seen) >= 96 {
						return nil
					}
					seen[name] = true
					queue = append(queue, name)
				}
			case *ast.CallExpr:
				f := p.target(n.Fun)
				if f == nil || f.Pkg() != p.Package || f.Signature().TypeParams().Len() != 0 {
					continue
				}
				if f.Signature().Recv() != nil {
					sel, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr)
					if !ok || p.Info.Selections[sel] == nil || p.Info.Selections[sel].Kind() != types.MethodVal {
						continue
					}
				}
				calls[f] = append(calls[f], n)
			}
		}
	}
	inactive := map[*ast.IfStmt]bool{}
	for f, sites := range calls {
		name := Symbol(f)
		fn := p.Functions[name]
		if name == root || dynamic[f.Name()] || refs[f] != len(sites) || fn == nil || fn.Body == nil || p.Info.Defs[fn.Name] != f {
			continue
		}
		for i := 0; i < f.Signature().Params().Len(); i++ {
			v := f.Signature().Params().At(i)
			if !types.Identical(v.Type(), types.Typ[types.Bool]) {
				continue
			}
			value, ok := p.fixedBool(sites, i)
			if !ok {
				continue
			}
			if s := p.onlyCondition(fn, v, value); s != nil {
				inactive[s] = true
				if len(inactive) > 32 {
					return nil
				}
			}
		}
	}
	return inactive
}

func (p *ProgramIndex) fixedBool(calls []*ast.CallExpr, index int) (bool, bool) {
	var first bool
	for i, call := range calls {
		if index >= len(call.Args) {
			return false, false
		}
		v := p.Info.Types[call.Args[index]].Value
		if v == nil || v.Kind() != constant.Bool || i > 0 && constant.BoolVal(v) != first {
			return false, false
		}
		first = constant.BoolVal(v)
	}
	return first, len(calls) > 0
}

// Require a single read of the parameter, directly in the guard. This
// excludes mutation, aliases, captures and tests with other effects.
func (p *ProgramIndex) onlyCondition(fn *ast.FuncDecl, param *types.Var, value bool) *ast.IfStmt {
	var found *ast.IfStmt
	reads := 0
	var nestedUntil token.Pos
	for n := range ast.Preorder(fn.Body) {
		if f, ok := n.(*ast.FuncLit); ok && f.End() > nestedUntil {
			nestedUntil = f.End()
		}
		if id, ok := n.(*ast.Ident); ok && p.Info.Uses[id] == param {
			reads++
			if reads > 1 || id.Pos() < nestedUntil {
				return nil
			}
		}
		s, ok := n.(*ast.IfStmt)
		if !ok || s.Init != nil || s.Else != nil {
			continue
		}
		expr := ast.Unparen(s.Cond)
		condition := value
		if unary, ok := expr.(*ast.UnaryExpr); ok && unary.Op == token.NOT {
			expr = ast.Unparen(unary.X)
			condition = !condition
		}
		if id, ok := expr.(*ast.Ident); ok && !condition && p.Info.Uses[id] == param {
			found = s
		}
	}
	if reads != 1 {
		return nil
	}
	return found
}
