package extensionir

import (
	"go/ast"
	"go/types"
)

// ScalarAccessor proves that a previously opaque SDK method only reads a
// chain of value fields from its receiver. The project supplies a function
// from the active SDK build and the caller's imported signature. Do not
// infer authority from a read-like name, from arity, or from the result.
func (d Dialect) ScalarAccessor(fn *ast.FuncDecl, method *types.Func) (Operation, bool) {
	var no Operation
	if fn == nil || method == nil || fn.Recv == nil || len(fn.Recv.List) != 1 || len(fn.Recv.List[0].Names) != 1 ||
		fn.Body == nil || len(fn.Body.List) != 1 || fn.Name.Name != method.Name() || !method.Exported() ||
		fn.Type.Params.NumFields() != 0 || fn.Type.Results.NumFields() != 1 || len(fn.Type.Results.List[0].Names) != 0 {
		return no, false
	}
	sig := method.Signature()
	if sig.Recv() == nil || sig.Params().Len() != 0 || sig.Results().Len() != 1 {
		return no, false
	}
	result, ok := types.Unalias(sig.Results().At(0).Type()).(*types.Basic)
	if !ok || result.Info()&(types.IsString|types.IsBoolean|types.IsInteger|types.IsFloat) == 0 {
		return no, false
	}
	field := fn.Recv.List[0]
	recv := types.Unalias(sig.Recv().Type())
	typ := field.Type
	ptr, indirect := recv.(*types.Pointer)
	star, pointer := typ.(*ast.StarExpr)
	if indirect != pointer {
		return no, false
	}
	if indirect {
		recv, typ = types.Unalias(ptr.Elem()), star.X
	}
	name, ok := typ.(*ast.Ident)
	owner, named := recv.(*types.Named)
	if !ok || !named || owner.Obj().Name() != name.Name || owner.Obj().Pkg() != method.Pkg() {
		return no, false
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return no, false
	}
	var chain []string
	x := ret.Results[0]
	for {
		sel, ok := x.(*ast.SelectorExpr)
		if !ok {
			break
		}
		chain = append(chain, sel.Sel.Name)
		x = sel.X
	}
	id, ok := x.(*ast.Ident)
	if !ok || len(chain) == 0 || len(chain) > 8 || id.Name == "_" || id.Name != field.Names[0].Name {
		return no, false
	}
	for i := len(chain) - 1; i >= 0; i-- {
		// An intermediate pointer is acceptable only for a declared data
		// record. Do not expose the pointer, traverse an opaque reference
		// such as a client, or infer a new permission from the getter.
		if ptr, ok := recv.(*types.Pointer); ok {
			record, ok := types.Unalias(ptr.Elem()).(*types.Named)
			if !ok || d.dataType(record) == "" {
				return no, false
			}
			recv = record
		}
		s, ok := recv.Underlying().(*types.Struct)
		if !ok {
			return no, false
		}
		var next types.Type
		for j := range s.NumFields() {
			v := s.Field(j)
			if v.Name() == chain[i] && !v.Embedded() {
				next = v.Type()
				break
			}
		}
		if next == nil {
			return no, false
		}
		recv = types.Unalias(next)
	}
	if !types.Identical(recv, result) {
		return no, false
	}
	proof := identity([]string{qualified(method), CanonicalSignature(method), hashNode(fn)})
	return Operation{Kind: "pure", Target: method.Name(), Method: true, ReadOnly: true, Accessor: proof}, true
}
