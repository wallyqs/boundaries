package extensionir

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
)

// Library is an additional checked source package from the same pin.
// A library is data for analysis. Never import its compiled code into a
// generated application, execute init, or treat its namespace as a grant.
type Library struct {
	Package *types.Package
	Files   []*ast.File
	Info    *types.Info
}

type Libraries struct {
	Parent types.Importer
	ByPath map[string]Library
}

func (l Libraries) Import(path string) (*types.Package, error) {
	if pkg, ok := l.ByPath[path]; ok {
		return pkg.Package, nil
	}
	return l.Parent.Import(path)
}

// Only leaf packages with standard-library imports can participate. Every
// actually reachable call still needs an individually trusted pure port.
func (l Libraries) Check(path string, fs *token.FileSet, files []*ast.File) error {
	if path == "" || l.ByPath == nil || l.Parent == nil || len(files) == 0 || len(files) > 64 {
		return errors.New("invalid source library")
	}
	for _, f := range files {
		for _, im := range f.Imports {
			val := strings.Trim(im.Path.Value, "\"")
			if strings.Contains(strings.Split(val, "/")[0], ".") || val == "C" || val == "unsafe" || im.Name != nil && im.Name.Name == "_" {
				return fmt.Errorf("inadmissible import %s", im.Path.Value)
			}
		}
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	cfg := types.Config{Importer: l.Parent}
	pkg, err := cfg.Check(path, fs, files, info)
	if err != nil {
		return err
	}
	l.ByPath[path] = Library{pkg, files, info}
	return nil
}

func (p *ProgramIndex) AddLibraries(l Libraries, entry []*ast.File) {
	p.libraries = map[*types.Package]bool{}
	p.scalars = map[types.Object]constant.Value{}
	files := slices.Clone(entry)
	for _, pkg := range l.ByPath {
		if pkg.Package == nil || pkg.Info == nil || pkg.Package == p.Package {
			continue
		}
		p.libraries[pkg.Package] = true
		local := NewIndex(p.Tokens, pkg.Files, pkg.Package, pkg.Info)
		for key, fn := range local.Functions {
			p.Functions[pkg.Package.Path()+"."+key] = fn
		}
		maps.Copy(p.Info.Types, pkg.Info.Types)
		maps.Copy(p.Info.Selections, pkg.Info.Selections)
		maps.Copy(p.Info.Defs, pkg.Info.Defs)
		maps.Copy(p.Info.Uses, pkg.Info.Uses)
		files = append(files, pkg.Files...)
		// Allow a package scalar only when it has a constant initializer
		// and cannot be assigned or addressed anywhere in the checked graph.
		for _, f := range pkg.Files {
			for _, d := range f.Decls {
				g, ok := d.(*ast.GenDecl)
				if !ok || g.Tok != token.VAR {
					continue
				}
				for _, sp := range g.Specs {
					s, ok := sp.(*ast.ValueSpec)
					if !ok || len(s.Names) != len(s.Values) {
						continue
					}
					for i, n := range s.Names {
						obj := pkg.Info.Defs[n]
						if v := pkg.Info.Types[s.Values[i]].Value; obj != nil && v != nil {
							p.scalars[obj] = v
						}
					}
				}
			}
		}
	}
	if len(p.scalars) == 0 {
		return
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			drop := func(e ast.Expr) {
				if e == nil {
					return
				}
				switch x := ast.Unparen(e).(type) {
				case *ast.Ident:
					delete(p.scalars, p.Info.ObjectOf(x))
				case *ast.SelectorExpr:
					delete(p.scalars, p.Info.ObjectOf(x.Sel))
				}
			}
			switch x := n.(type) {
			case *ast.AssignStmt:
				for _, e := range x.Lhs {
					drop(e)
				}
			case *ast.IncDecStmt:
				drop(x.X)
			case *ast.RangeStmt:
				drop(x.Key)
				drop(x.Value)
			case *ast.UnaryExpr:
				if x.Op == token.AND {
					drop(x.X)
				}
			case *ast.SelectorExpr:
				if s := p.Info.Selections[x]; s != nil && s.Kind() == types.MethodVal {
					if _, ptr := s.Obj().(*types.Func).Signature().Recv().Type().(*types.Pointer); ptr {
						drop(x.X)
					}
				}
			}
			return true
		})
	}
}

func (p *projection) inLibrary() bool {
	if len(p.libraries) == 0 {
		return false
	}
	fn := p.Functions[p.fn]
	if fn == nil {
		return false
	}
	obj, ok := p.Info.Defs[fn.Name].(*types.Func)
	return ok && p.libraries[obj.Pkg()]
}

// Lower a sealed, single-method functional option to the exact underlying
// function type. Require a unique implementation and prove that it only
// forwards its parameters, unchanged and in order, to that function.
// There is no general interface dispatch or loader for executable code.
func (p *projection) functional(t *types.Named) (*types.Signature, bool) {
	face, ok := t.Underlying().(*types.Interface)
	if !ok || !p.libraries[t.Obj().Pkg()] || face.NumMethods() != 1 || face.Method(0).Exported() {
		return nil, false
	}
	pkg := t.Obj().Pkg()
	var result *types.Signature
	for _, sym := range pkg.Scope().Names() {
		tn, ok := pkg.Scope().Lookup(sym).(*types.TypeName)
		if !ok || tn.IsAlias() {
			continue
		}
		named, ok := tn.Type().(*types.Named)
		if !ok || named == t {
			continue
		}
		if _, ok := named.Underlying().(*types.Interface); ok {
			continue
		}
		if !types.Implements(named, face) && !types.Implements(types.NewPointer(named), face) {
			continue
		}
		sig, ok := named.Underlying().(*types.Signature)
		if !ok || result != nil || sig.Results().Len() != 0 || sig.Variadic() {
			return nil, false
		}
		obj, _, _ := types.LookupFieldOrMethod(named, false, pkg, face.Method(0).Name())
		method, ok := obj.(*types.Func)
		if !ok {
			return nil, false
		}
		fn := p.Functions[qualified(method)]
		if fn == nil || len(fn.Body.List) != 1 {
			return nil, false
		}
		stmt, ok := fn.Body.List[0].(*ast.ExprStmt)
		if !ok {
			return nil, false
		}
		call, ok := stmt.X.(*ast.CallExpr)
		if !ok || len(call.Args) != sig.Params().Len() {
			return nil, false
		}
		recv, ok := call.Fun.(*ast.Ident)
		if !ok || p.Info.ObjectOf(recv) != method.Signature().Recv() {
			return nil, false
		}
		for i, e := range call.Args {
			arg, ok := e.(*ast.Ident)
			if !ok || p.Info.ObjectOf(arg) != method.Signature().Params().At(i) {
				return nil, false
			}
		}
		result = sig
	}
	return result, result != nil
}

func (p *projection) functionType(n ast.Node, sig *types.Signature) term {
	if sig.Variadic() || sig.Params().Len() > 16 || sig.Results().Len() > 4 {
		return p.fail(n, "unbounded function type")
	}
	var args, results []term
	for i := 0; i < sig.Params().Len(); i++ {
		args = append(args, p.typ(n, sig.Params().At(i).Type()))
	}
	for i := 0; i < sig.Results().Len(); i++ {
		results = append(results, p.typ(n, sig.Results().At(i).Type()))
	}
	return form("callable", form("parameters", args...), form("results", results...))
}

// The syntax proof rejects a missing increment or inconsistent direction.
// A separate per-invocation fuel check in the generated loop covers integer
// overflow, a changed bound and nested loops.
func (p *projection) counted(s *ast.ForStmt) term {
	if !p.inLibrary() || !validSymbol(p.env.Catch) || !validSymbol(p.env.Stop) {
		return p.fail(s, "unbounded loop")
	}
	init, ok := s.Init.(*ast.AssignStmt)
	if !ok || init.Tok != token.DEFINE || len(init.Lhs) != 1 || len(init.Rhs) != 1 {
		return p.fail(s, "unbounded initializer")
	}
	first, ok := init.Lhs[0].(*ast.Ident)
	cond, checked := s.Cond.(*ast.BinaryExpr)
	advance, inc := s.Post.(*ast.IncDecStmt)
	if !ok || !checked || !inc {
		return p.fail(s, "unbounded loop")
	}
	cmp, cok := cond.X.(*ast.Ident)
	next, nok := advance.X.(*ast.Ident)
	if !cok || !nok || p.Info.Defs[first] == nil || p.Info.Uses[cmp] != p.Info.Defs[first] || p.Info.Uses[next] != p.Info.Defs[first] ||
		!(advance.Tok == token.INC && (cond.Op == token.LSS || cond.Op == token.LEQ) || advance.Tok == token.DEC && (cond.Op == token.GTR || cond.Op == token.GEQ)) {
		return p.fail(s, "inconsistent loop induction")
	}
	p.code.catch = p.env.Catch
	p.code.fuel = true
	return ref("counted", p.env.Stop, p.statement(s.Init), p.expr(s.Cond), p.statement(s.Post), p.statement(s.Body))
}
