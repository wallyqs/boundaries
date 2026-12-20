package extensionir

import (
	"go/ast"
	"go/token"
	"go/types"
)

// LinkScalars follows pure value helpers in a pinned dependency whose
// package as a whole cannot be treated as a library. Only the bodies
// reachable from an exact imported signature are linked. The ordinary
// projector still checks every operation, and the resulting procedures
// participate in the usual reduction, replay and withdrawal checks.
func (p *ProgramIndex) LinkScalars(path string, files []*ast.File, imp types.Importer, d Dialect) {
	if p == nil || p.Info == nil || path == "" || len(files) == 0 || imp == nil {
		return
	}
	var roots []*types.Func
	for _, object := range p.Info.Uses {
		fn, ok := object.(*types.Func)
		if ok && fn.Pkg() != nil && fn.Pkg().Path() == path && fn.Exported() &&
			scalarSignature(fn) && !d.Grants[qualified(fn)] && d.Calls[qualified(fn)].Kind == "" {
			roots = append(roots, fn)
		}
	}
	if len(roots) == 0 {
		return
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	cfg := types.Config{Importer: imp}
	pkg, err := cfg.Check(path, p.Tokens, files, info)
	if err != nil {
		return
	}
	lib := NewIndex(p.Tokens, files, pkg, info)
	for _, entry := range roots {
		if p.linkedScalars[entry] {
			continue
		}
		fn, ok := pkg.Scope().Lookup(entry.Name()).(*types.Func)
		if !ok || !types.Identical(fn.Type(), entry.Type()) {
			continue
		}
		group := scalarClosure{index: lib, env: d, selected: map[*types.Func]bool{}}
		if !group.include(fn) {
			continue
		}
		if p.linkedScalars == nil {
			p.linkedScalars = map[*types.Func]bool{}
		}
		if p.libraries == nil {
			p.libraries = map[*types.Package]bool{}
		}
		p.libraries[pkg] = true
		p.linkedScalars[entry] = true
		for member := range group.selected {
			if p.linkedScalars[member] {
				continue
			}
			p.linkedScalars[member] = true
			decl := lib.Functions[member.Name()]
			p.Functions[qualified(member)] = decl
			for n := range ast.Preorder(decl) {
				if x, ok := n.(ast.Expr); ok {
					if tv, exists := info.Types[x]; exists {
						p.Info.Types[x] = tv
					}
				}
				if id, ok := n.(*ast.Ident); ok {
					if obj := info.Defs[id]; obj != nil {
						p.Info.Defs[id] = obj
					}
					if obj := info.Uses[id]; obj != nil {
						p.Info.Uses[id] = obj
					}
				}
			}
		}
	}
}

func scalarSignature(f *types.Func) bool {
	s := f.Signature()
	if s.Recv() != nil || s.Variadic() || s.TypeParams().Len() != 0 || s.Params().Len() > 8 || s.Results().Len() != 1 {
		return false
	}
	for _, list := range []*types.Tuple{s.Params(), s.Results()} {
		for i := 0; i < list.Len(); i++ {
			base, ok := list.At(i).Type().(*types.Basic)
			if !ok || base.Info()&(types.IsBoolean|types.IsString|types.IsInteger) == 0 {
				return false
			}
		}
	}
	return true
}

type scalarClosure struct {
	index    *ProgramIndex
	env      Dialect
	selected map[*types.Func]bool // false while checking a recursive path
	steps    int
}

func (c *scalarClosure) include(fn *types.Func) bool {
	if ok, seen := c.selected[fn]; seen {
		return ok
	}
	if len(c.selected) >= 16 || !scalarSignature(fn) || c.env.Grants[qualified(fn)] || c.env.Calls[qualified(fn)].Kind != "" {
		return false
	}
	decl := c.index.Functions[fn.Name()]
	if decl == nil || c.index.Info.Defs[decl.Name] != fn || len(decl.Body.List) != 1 {
		return false
	}
	ret, ok := decl.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	c.selected[fn] = false
	c.selected[fn] = c.expression(fn.Signature().Params(), ret.Results[0])
	return c.selected[fn]
}

// No package state, addressable data, callbacks, I/O, loops or dynamic
// dispatch. External leaves must already be approved pure string tests.
func (c *scalarClosure) expression(params *types.Tuple, x ast.Expr) bool {
	c.steps++
	if c.steps > 128 {
		return false
	}
	x = ast.Unparen(x)
	if c.index.Info.Types[x].Value != nil {
		return true
	}
	switch v := x.(type) {
	case *ast.Ident:
		obj := c.index.Info.Uses[v]
		for i := 0; i < params.Len(); i++ {
			if obj == params.At(i) {
				return true
			}
		}
	case *ast.UnaryExpr:
		return v.Op == token.NOT && c.expression(params, v.X)
	case *ast.BinaryExpr:
		switch v.Op {
		case token.LAND, token.LOR, token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return c.expression(params, v.X) && c.expression(params, v.Y)
		}
	case *ast.CallExpr:
		f := c.index.target(v.Fun)
		if f == nil || f.Pkg() == nil || !scalarSignature(f) || len(v.Args) != f.Signature().Params().Len() {
			return false
		}
		for _, arg := range v.Args {
			if !c.expression(params, arg) {
				return false
			}
		}
		if f.Pkg() == c.index.Package {
			return c.include(f)
		}
		op, err := c.env.operation(qualified(f))
		return err == nil && f.Pkg().Path() == "strings" && op.Kind == "pure" && !op.Abort && op.Grant == "" && op.Learned == nil && types.Identical(f.Signature().Results().At(0).Type(), types.Typ[types.Bool])
	}
	return false
}
