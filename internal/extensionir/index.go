package extensionir

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// Types are resolved in the project's existing, read-only Go inventory.
// This index includes function-valued arguments, methods without error
// returns and all reachable helpers. The SDK grant list is checked later.
type ProgramIndex struct {
	terminal      *terminalBinding
	Package       *types.Package
	Tokens        *token.FileSet
	Info          *types.Info
	Functions     map[string]*ast.FuncDecl
	libraries     map[*types.Package]bool
	linkedScalars map[*types.Func]bool
	numeric       map[string]numericProcedure
	results       map[string]resultProcedure
	sessions      map[string]sessionProcedure
	callbacks     map[*ast.CallExpr]callbackPort
	scalars       map[types.Object]constant.Value
}

func Symbol(fn *types.Func) string {
	fn = fn.Origin()
	r := fn.Signature().Recv()
	if r == nil {
		return fn.Name()
	}
	t := types.Unalias(r.Type())
	if p, ok := t.(*types.Pointer); ok {
		t = types.Unalias(p.Elem())
	}
	if n, ok := t.(*types.Named); ok {
		return n.Obj().Name() + "." + fn.Name()
	}
	return ""
}

func NewIndex(set *token.FileSet, files []*ast.File, pkg *types.Package, info *types.Info) *ProgramIndex {
	p := &ProgramIndex{Package: pkg, Tokens: set, Info: info, Functions: map[string]*ast.FuncDecl{}}
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			obj, ok := info.Defs[fn.Name].(*types.Func)
			if !ok || obj.Pkg() != pkg {
				continue
			}
			name := Symbol(obj)
			if name != "" && name != "init" {
				p.Functions[name] = fn
			}
		}
	}
	return p
}

type Edge struct {
	Line      int    `json:"line"`
	Target    string `json:"target"`
	Role      string `json:"role"`
	Arguments int    `json:"arity,omitempty"`
}

type Procedure struct {
	Name  string `json:"symbol"`
	File  string `json:"file"`
	Line  int    `json:"line"`
	Edges []Edge `json:"calls,omitempty"`
}

type Dependencies struct {
	Procedures []Procedure `json:"procedures"`
	Unresolved []string    `json:"unresolved,omitempty"`
}

func (p *ProgramIndex) target(x ast.Expr) *types.Func {
	switch x := ast.Unparen(x).(type) {
	case *ast.IndexExpr:
		return p.target(x.X)
	case *ast.IndexListExpr:
		return p.target(x.X)
	case *ast.Ident:
		fn, _ := p.Info.Uses[x].(*types.Func)
		return fn
	case *ast.SelectorExpr:
		fn, _ := p.Info.Uses[x.Sel].(*types.Func)
		return fn
	}
	return nil
}

func qualified(fn *types.Func) string {
	if fn == nil || fn.Pkg() == nil {
		return ""
	}
	return fn.Pkg().Path() + "." + Symbol(fn)
}

func (p *ProgramIndex) position(n ast.Node) token.Position {
	return p.Tokens.PositionFor(n.Pos(), false)
}

func (p *ProgramIndex) describe(symbol string) (Procedure, bool) {
	fn := p.Functions[symbol]
	if fn == nil {
		return Procedure{}, false
	}
	pos := p.position(fn)
	out := Procedure{Name: symbol, File: pos.Filename, Line: pos.Line}
	add := func(x ast.Expr, arity int, callback bool) {
		e := Edge{Line: p.position(x).Line, Arguments: arity}
		f := p.target(x)
		switch {
		case f != nil && f.Pkg() == p.Package:
			e.Role, e.Target = "helper", Symbol(f)
		case f != nil && p.linkedScalars[f]:
			e.Role, e.Target = "helper", qualified(f)
		case f != nil:
			e.Role, e.Target = "external", qualified(f)
		case callback:
			return
		case p.Info.Types[x].IsType():
			return
		default:
			if name, ok := x.(*ast.Ident); ok {
				if _, builtin := p.Info.Uses[name].(*types.Builtin); builtin {
					return
				}
				e.Target = name.Name
			}
			if _, inline := x.(*ast.FuncLit); inline {
				return
			}
			e.Role = "indirect"
		}
		if callback {
			e.Role += "-value"
		}
		out.Edges = append(out.Edges, e)
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			add(c.Fun, len(c.Args), false)
			for _, x := range c.Args {
				add(x, 0, true)
			}
		}
		return true
	})
	return out, true
}

// Closure is an advisory graph, never a licence to skip the body of a
// helper. Only a separately verified primitive can cut off a traversal.
func (p *ProgramIndex) Closure(root string, primitives map[string]bool) Dependencies {
	var d Dependencies
	next := []string{root}
	seen := map[string]bool{}
	for len(next) > 0 {
		name := next[0]
		next = next[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		if len(seen) > 96 {
			d.Unresolved = append(d.Unresolved, "procedure bound reached")
			break
		}
		method, ok := p.describe(name)
		if !ok {
			d.Unresolved = append(d.Unresolved, name)
			continue
		}
		if len(method.Edges) > 256 {
			d.Unresolved = append(d.Unresolved, "edge bound reached in "+name)
			continue
		}
		for _, edge := range method.Edges {
			if strings.HasPrefix(edge.Role, "helper") && !primitives[edge.Target] {
				next = append(next, edge.Target)
			}
		}
		d.Procedures = append(d.Procedures, method)
	}
	slices.Sort(d.Unresolved)
	return d
}
