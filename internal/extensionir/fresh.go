package extensionir

import (
	"errors"
	"go/ast"
	"go/types"
)

// Fresh values cannot be compared as stable bytes or treated as pure
// arguments. The only admitted use is a nullary trusted string producer
// feeding a terminal write, with no intermediate operations. The choice
// of protocol and the actual freshness check belong to the host.
const FreshValue = "terminal.fresh"

func freshPair(uses []Use) bool {
	if len(uses) != 2 {
		return false
	}
	// Source projection records a call before its operands. The runtime
	// must execute the producer first.
	out, in := uses[0], uses[1]
	return out.Effect == "terminal.write" && out.Arity == 1 &&
		in.Effect == FreshValue && in.Arity == 0 &&
		in.Operation != "" && out.Operation != "" && in.Operation != out.Operation &&
		in.Via != "" && in.Via == out.Via && in.File != "" && in.File == out.File &&
		out.Line > 0 && in.Line >= out.Line
}

// DirectOutput is deliberately narrower than "there were no predicates".
// Every complete projection and every re-link must also prove the AST
// shape with verifyFresh. A missing measurement cannot create this path.
func (p Proof) DirectOutput() bool {
	return freshPair(p.Uses) && len(p.Procedures) == 1 && p.Procedures[0] == p.Uses[0].Via &&
		len(p.Inputs)+len(p.Fields)+len(p.Excluded)+len(p.Decisions) == 0 && p.Scope == nil
}

func (p *projection) verifyFresh(root string) error {
	for _, u := range p.code.ports {
		if u.Effect != FreshValue {
			continue
		}
		reject := errors.New("a fresh value must feed one immediate terminal write and return nil")
		if !p.code.Proof().DirectOutput() || len(p.code.setup) != 0 {
			return reject
		}
		body := p.Functions[root].Body.List
		if len(body) != 2 {
			return reject
		}
		last, ok := body[1].(*ast.ReturnStmt)
		if !ok || len(last.Results) != 1 {
			return reject
		}
		id, ok := ast.Unparen(last.Results[0]).(*ast.Ident)
		if !ok || p.Info.Uses[id] != types.Universe.Lookup("nil") {
			return reject
		}
		stmt, ok := body[0].(*ast.ExprStmt)
		if !ok {
			return reject
		}
		write, ok := ast.Unparen(stmt.X).(*ast.CallExpr)
		if !ok || len(write.Args) != 1 || write.Ellipsis.IsValid() {
			return reject
		}
		value, ok := ast.Unparen(write.Args[0]).(*ast.CallExpr)
		if !ok || len(value.Args) != 0 || !types.Identical(p.Info.TypeOf(value), types.Typ[types.String]) {
			return reject
		}
		for i, call := range []*ast.CallExpr{write, value} {
			f := p.target(call.Fun)
			if f == nil || f.Signature().Recv() != nil || qualified(f) != p.code.ports[i].Operation {
				return reject
			}
		}
		return nil
	}
	return nil
}
