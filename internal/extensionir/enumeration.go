package extensionir

import (
	"errors"
	"go/ast"
	"go/constant"
	"go/types"
)

// EnumerationType is a shape test, never authority. The caller must
// independently establish the exact SDK method, grant and observer.
func EnumerationType(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil || !fn.Exported() {
		return false
	}
	s := fn.Signature()
	if s.Recv() == nil || s.Variadic() || s.Params().Len() != 1 || s.Results().Len() != 2 ||
		!types.Identical(s.Results().At(0).Type(), types.NewSlice(types.Typ[types.String])) ||
		!types.Identical(s.Results().At(1).Type(), types.Universe.Lookup("error").Type()) {
		return false
	}
	for _, v := range []*types.Var{s.Recv(), s.Params().At(0)} {
		ptr, ok := v.Type().(*types.Pointer)
		if !ok {
			return false
		}
		n, ok := ptr.Elem().(*types.Named)
		if !ok || n.Obj().Pkg() != fn.Pkg() || n.TypeArgs().Len() != 0 {
			return false
		}
		if _, ok := n.Underlying().(*types.Struct); !ok {
			return false
		}
	}
	return true
}

// An error exit may return additional empty values. Never discard a
// secondary effect, a nonempty fallback or the previously loaded handle.
func (p *ProgramIndex) emptyResults(values []ast.Expr) bool {
	for _, v := range values {
		x := p.Info.Types[v]
		if x.IsNil() {
			continue
		}
		if x.Value == nil || x.Value.Kind() != constant.String || constant.StringVal(x.Value) != "" {
			return false
		}
	}
	return true
}

// A single successful response cannot distinguish a page from a list.
// Check both pages, the empty list, an upstream error and pre-I/O refusal.
func checkEnumeration(observed map[string]PrimitiveSample) error {
	expected := []PrimitiveSample{
		{Input: "empty", State: "empty", Continued: true, Calls: 1},
		{Input: "pages", State: "ordered", Continued: true, Calls: 2},
		{Input: "failure", State: "failed", Calls: 1},
		{Input: "denied", State: "denied"},
	}
	if len(expected) != len(observed) {
		return errors.New("incomplete enumeration measurements")
	}
	for _, s := range expected {
		if observed[s.Input] != s {
			return errors.New("enumeration results, errors, order or revocation diverged")
		}
	}
	return nil
}
