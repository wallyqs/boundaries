package extensionir

import (
	"errors"
	"go/ast"
	"go/types"
	"strings"
)

const RegisteredCallback = "registered-callback"

// CallbackType accepts a string selector and a one-argument event function
// returning a releasable handle and an error. Neither this shape nor a
// declaration can enable a new API. The exact grant is checked separately.
func CallbackType(f *types.Func) bool {
	if f == nil || f.Pkg() == nil {
		return false
	}
	sig := f.Signature()
	if sig.Recv() == nil || sig.Variadic() || sig.Params().Len() != 2 || sig.Results().Len() != 2 ||
		!types.Identical(sig.Params().At(0).Type(), types.Typ[types.String]) ||
		!types.Identical(sig.Results().At(1).Type(), types.Universe.Lookup("error").Type()) {
		return false
	}
	fn, ok := sig.Params().At(1).Type().Underlying().(*types.Signature)
	if !ok || fn.Params().Len() != 1 || fn.Variadic() || fn.Results().Len() != 0 {
		return false
	}
	for _, arg := range []*types.Var{sig.Recv(), sig.Results().At(0), fn.Params().At(0)} {
		ptr, ok := arg.Type().(*types.Pointer)
		if !ok {
			return false
		}
		named, ok := ptr.Elem().(*types.Named)
		if !ok || named.Obj().Pkg() != f.Pkg() || named.TypeArgs().Len() != 0 {
			return false
		}
		if _, ok := named.Underlying().(*types.Struct); !ok {
			return false
		}
	}
	return true
}

// LinkCallback records sites, not a replacement for the standard literal
// port. The untrusted address must come directly from an action receiver
// with no intervening writes. A successful handle must be released on
// every exit using the partner already covered by the observer.
func (p *ProgramIndex) LinkCallback(op Primitive, d Dialect, kit []Observer) bool {
	base, err := d.operation(op.API)
	if err != nil || op.Kind != RegisteredCallback || base.Kind != "sdk" || base.Grant != op.API || op.Grant != op.API || base.Effect != op.Effect || base.AddressArg != 1 || base.Learned != nil {
		return false
	}
	if p.callbacks == nil {
		p.callbacks = map[*ast.CallExpr]callbackPort{}
	}
	found := false
	for _, fn := range p.Functions {
		obj, _ := p.Info.Defs[fn.Name].(*types.Func)
		if obj == nil || obj.Signature().Recv() == nil {
			continue
		}
		var paired map[*ast.CallExpr]bool
		for i, s := range fn.Body.List {
			assign, ok := s.(*ast.AssignStmt)
			if !ok || i+2 >= len(fn.Body.List) || len(assign.Rhs) != 1 {
				continue
			}
			call, ok := assign.Rhs[0].(*ast.CallExpr)
			if !ok || len(call.Args) != 2 || call.Ellipsis.IsValid() {
				continue
			}
			method := p.target(call.Fun)
			if qualified(method) != op.API || !CallbackType(method) || CanonicalSignature(method) != op.Signature {
				continue
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || p.Info.Selections[sel] == nil || p.Info.Selections[sel].Kind() != types.MethodVal || len(p.Info.Selections[sel].Index()) != 1 || !types.Identical(p.Info.TypeOf(sel.X), method.Signature().Recv().Type()) {
				continue
			}
			if _, ok := sel.X.(*ast.Ident); !ok {
				continue
			}
			if _, ok := call.Args[1].(*ast.FuncLit); !ok {
				continue
			}
			addr, ok := call.Args[0].(*ast.SelectorExpr)
			if !ok || !types.Identical(p.Info.TypeOf(addr), types.Typ[types.String]) {
				continue
			}
			receiver, ok := addr.X.(*ast.Ident)
			pick := p.Info.Selections[addr]
			if !ok || p.Info.Uses[receiver] != obj.Signature().Recv() || pick == nil || pick.Kind() != types.FieldVal || len(pick.Index()) != 1 {
				continue
			}
			// Disallow all earlier escapes, aliasing or writes of this receiver.
			unique := true
			for n := range ast.Preorder(fn.Body) {
				if n.Pos() >= addr.Pos() {
					break
				}
				if id, ok := n.(*ast.Ident); ok && p.Info.ObjectOf(id) == obj.Signature().Recv() {
					unique = false
					break
				}
			}
			if !unique {
				continue
			}
			release, ok := fn.Body.List[i+2].(*ast.DeferStmt)
			if !ok {
				continue
			}
			if paired == nil {
				paired = p.PairedDefers(fn, d, kit)
			}
			if !paired[release.Call] {
				continue
			}
			p.callbacks[call] = callbackPort{op, addr.Sel.Name}
			found = true
		}
	}
	return found
}

type callbackPort struct {
	op    Primitive
	field string
}

// Keep the default and the operand distinct. The SDK receives the actual
// parser value. The default is used solely for independent observations.
func (p *projection) callbackAddress(port callbackPort) bool {
	idx := len(p.code.ports) - 1
	if idx < 0 || p.err != nil {
		return false
	}
	use := &p.code.ports[idx]
	if use.Operation != port.op.API || use.Site == "" || use.Primitive == "" || p.calls[p.fn] != 1 {
		return false
	}
	matches := 0
	for _, b := range p.env.Parser {
		if b.Field != port.field {
			continue
		}
		if b.Type != "string" || b.Missing != "" || b.Required || !b.Positional || b.Name == "" || len(b.Choices) > 0 || b.Default == "" || len(b.Default) > 256 || strings.ContainsAny(b.Default, " \r\n\t\x00") {
			return false
		}
		use.Address = b.Default
		use.AddressField = b.Field
		matches++
	}
	return matches == 1
}

func checkCallback(samples map[string]PrimitiveSample) error {
	want := []PrimitiveSample{
		{Input: "exact", State: "delivered", Continued: true, Calls: 1},
		{Input: "wildcard", State: "delivered", Continued: true, Calls: 2},
		{Input: "invalid", State: "failed", Calls: 1},
		{Input: "revoked", State: "denied"},
	}
	if len(samples) != len(want) {
		return errors.New("incomplete callback observations")
	}
	for _, s := range want {
		if samples[s.Input] != s {
			return errors.New("callback filtering, release, error or grant refusal differ")
		}
	}
	return nil
}
