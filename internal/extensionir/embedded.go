package extensionir

import (
	"errors"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"io/fs"
	"path"
	"strconv"
	"strings"
)

// Embedded describes a read from an SDK's compiled-in data, not a file
// descriptor or a path on the user's machine. Admission requires a whole
// package check, a sealed receiver, and constant, approved keys.
const Embedded = "embedded"

// EmbeddedReaders recognizes small static packages. No init function,
// other import, extra global, side effect, or dynamic dispatch can hide in
// a dependency selected this way. The driver validates the active build
// set and the actual data names independently using the Go toolchain.
func EmbeddedReaders(files []*ast.File) map[string]bool {
	out := map[string]bool{}
	if len(files) != 1 {
		return nil
	}
	f := files[0]
	if len(f.Imports) != 1 || f.Imports[0].Name != nil || f.Imports[0].Path.Value != `"embed"` {
		return nil
	}
	stores := map[string]bool{}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			if d.Tok != token.VAR {
				return nil
			}
			for _, spec := range d.Specs {
				v, ok := spec.(*ast.ValueSpec)
				if !ok || len(v.Values) > 0 || len(v.Names) != 1 || v.Names[0].IsExported() {
					return nil
				}
				ty, ok := v.Type.(*ast.SelectorExpr)
				if !ok || ty.Sel.Name != "FS" {
					return nil
				}
				name, ok := ty.X.(*ast.Ident)
				if !ok || name.Name != "embed" {
					return nil
				}
				stores[v.Names[0].Name] = true
			}
		case *ast.FuncDecl:
			if d.Recv != nil || !d.Name.IsExported() || d.Body == nil || len(d.Body.List) != 1 || d.Type.TypeParams != nil {
				return nil
			}
		default:
			return nil
		}
	}
	for _, decl := range f.Decls {
		d, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		if len(d.Type.Params.List) != 1 || len(d.Type.Params.List[0].Names) != 1 || d.Type.Results == nil {
			return nil
		}
		arg := d.Type.Params.List[0].Names[0].Name
		ret, ok := d.Body.List[0].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			return nil
		}
		call, ok := ret.Results[0].(*ast.CallExpr)
		if !ok || call.Ellipsis.IsValid() || len(call.Args) != 1 {
			return nil
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "ReadFile" {
			return nil
		}
		store, ok := sel.X.(*ast.Ident)
		key, ok2 := call.Args[0].(*ast.Ident)
		if !ok || !ok2 || key.Name != arg || arg == store.Name || !stores[store.Name] {
			return nil
		}
		for _, r := range d.Type.Results.List {
			if len(r.Names) > 0 {
				return nil
			}
		}
		out[d.Name.Name] = true
	}
	return out
}

func EmbeddedType(f *types.Func) bool {
	sig := f.Signature()
	return sig.Recv() == nil && !sig.Variadic() && sig.Params().Len() == 1 && sig.Results().Len() == 2 &&
		types.Identical(sig.Params().At(0).Type(), types.Typ[types.String]) &&
		types.Identical(sig.Results().At(0).Type(), types.NewSlice(types.Typ[types.Byte])) &&
		types.Identical(sig.Results().At(1).Type(), types.Universe.Lookup("error").Type())
}

func (p *ProgramIndex) embeddedKey(call *ast.CallExpr) string {
	if len(call.Args) != 1 {
		return ""
	}
	v := p.Info.Types[call.Args[0]].Value
	if v == nil || v.Kind() != constant.String {
		return ""
	}
	key := constant.StringVal(v)
	if !ValidAsset(key) {
		return ""
	}
	return key
}

func ValidAsset(key string) bool {
	return len(key) < 256 && fs.ValidPath(key) && key != "." && !strings.ContainsAny(key, "\r\n\t\\:\x00")
}

func (r PrimitiveRule) AssetPort() (string, string, error) {
	op := r.Operation
	pkg := path.Base(op.Module)
	fn, ok := strings.CutPrefix(op.API, op.Module+".")
	if r.Check() != nil || op.Kind != Embedded || !ok || !token.IsIdentifier(pkg) || !token.IsIdentifier(fn) || !token.IsExported(fn) {
		return "", "", errors.New("invalid embedded port")
	}
	return pkg, fn, nil
}

func (r PrimitiveRule) ProbeAsset(key string) (string, error) {
	pkg, name, err := r.AssetPort()
	if err != nil || !ValidAsset(key) {
		return "", errors.New("invalid embedded asset")
	}
	return goTerm(form("invoke", ref("operation", pkg+"."+name), ref("constant", strconv.Quote(key)))), nil
}
