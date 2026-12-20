package extensionir

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

// PairedDefers is an inventory hint. It may associate an already trusted
// service with the resource that created its receiver. It does not add an
// operation to the dialect or drop the call from the executable proof.
// Require a local acquired value, an immediate error return, and a defer
// on exactly that value before any intervening assignment or alias.
func (p *ProgramIndex) PairedDefers(fn *ast.FuncDecl, d Dialect, kit []Observer) map[*ast.CallExpr]bool {
	if p == nil || p.Info == nil || fn == nil || fn.Body == nil {
		return nil
	}
	var found map[*ast.CallExpr]bool
	body := fn.Body.List
	for i := 2; i < len(body); i++ {
		release, ok := body[i].(*ast.DeferStmt)
		if !ok || len(release.Call.Args) != 0 {
			continue
		}
		test, ok := body[i-1].(*ast.IfStmt)
		if !ok || test.Init != nil || test.Else != nil || len(test.Body.List) != 1 {
			continue
		}
		assign, ok := body[i-2].(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 {
			continue
		}
		value, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || p.Info.Defs[value] == nil {
			continue
		}
		e, ok := assign.Lhs[1].(*ast.Ident)
		if !ok || p.Info.ObjectOf(e) == nil || !types.Identical(p.Info.ObjectOf(e).Type(), types.Universe.Lookup("error").Type()) {
			continue
		}
		check, ok := ast.Unparen(test.Cond).(*ast.BinaryExpr)
		if !ok || check.Op != token.NEQ || !p.Info.Types[check.Y].IsNil() {
			continue
		}
		failure, ok := ast.Unparen(check.X).(*ast.Ident)
		if !ok || p.Info.Uses[failure] != p.Info.ObjectOf(e) {
			continue
		}
		ret, ok := test.Body.List[0].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			continue
		}
		operand, ok := ast.Unparen(ret.Results[0]).(*ast.Ident)
		if !ok || p.Info.Uses[operand] != p.Info.ObjectOf(e) {
			continue
		}
		call, ok := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
		if !ok {
			continue
		}
		acquire := p.target(call.Fun)
		api := qualified(acquire)
		start, err := d.operation(api)
		if err != nil || acquire == nil || start.Kind != "sdk" || start.Grant != api || !d.Grants[api] || acquire.Signature().Results().Len() != 2 {
			continue
		}
		sel, ok := ast.Unparen(release.Call.Fun).(*ast.SelectorExpr)
		if !ok {
			continue
		}
		receiver, ok := ast.Unparen(sel.X).(*ast.Ident)
		if !ok || p.Info.Uses[receiver] != p.Info.Defs[value] {
			continue
		}
		method := p.Info.Selections[sel]
		f := p.target(sel)
		if f == nil || method == nil || method.Kind() != types.MethodVal || len(method.Index()) != 1 {
			continue
		}
		sig := f.Signature()
		if sig.Recv() == nil || !types.Identical(sig.Recv().Type(), acquire.Signature().Results().At(0).Type()) || sig.Variadic() || sig.Params().Len() != 0 || sig.Results().Len() != 1 || !types.Identical(sig.Results().At(0).Type(), types.Universe.Lookup("error").Type()) {
			continue
		}
		finish, err := d.operation(qualified(f))
		if err != nil || finish.Kind != "service" || finish.Grant != "" || finish.Abort || finish.Learned != nil || finish.Effect == start.Effect {
			continue
		}
		// The observer must already understand both ends of this lifetime.
		if !slices.ContainsFunc(kit, func(k Observer) bool {
			return slices.Contains(k.Effects, start.Effect) && slices.Contains(k.Effects, finish.Effect)
		}) {
			continue
		}
		if found == nil {
			found = map[*ast.CallExpr]bool{}
		}
		found[release.Call] = true
	}
	return found
}
