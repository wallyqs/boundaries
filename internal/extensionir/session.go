package extensionir

import (
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

const SessionPrefix = "session-prefix"

// SessionPort is a trusted, narrower entry to an existing session. Full
// returns a transport, a client and an error. Target opens just the same
// transport, with exactly the same scoped options. The caller cannot
// supply a server, another set of options, or a new SDK operation.
type SessionPort struct {
	Full, Options, Release, Target string
}

type sessionProcedure struct {
	op   Primitive
	port SessionPort
}

// A projected session must forward the same parameters under the same
// lock to the exact constructor called by the approved, wider factory.
func (p *ProgramIndex) wrapper(fn *ast.FuncDecl) (*types.Func, *types.Var) {
	if fn == nil || fn.Body == nil || fn.Recv != nil || len(fn.Body.List) != 3 {
		return nil, nil
	}
	sig := p.Info.Defs[fn.Name].(*types.Func).Signature()
	body := fn.Body.List
	first, ok := body[0].(*ast.ExprStmt)
	release, ok2 := body[1].(*ast.DeferStmt)
	ret, ok3 := body[2].(*ast.ReturnStmt)
	if !ok || !ok2 || !ok3 || len(ret.Results) != 1 {
		return nil, nil
	}
	lock, ok := first.X.(*ast.CallExpr)
	call, ok2 := ret.Results[0].(*ast.CallExpr)
	if !ok || !ok2 || !p.forwardParameters(call, sig) {
		return nil, nil
	}
	target := p.target(call.Fun)
	if target == nil || target.Pkg() != p.Package || !types.Identical(target.Signature(), sig) || target.Signature().Recv() != nil {
		return nil, nil
	}
	owner := func(c *ast.CallExpr, method string) *types.Var {
		s, ok := c.Fun.(*ast.SelectorExpr)
		if !ok || len(c.Args) != 0 || qualified(p.target(s)) != "sync.Mutex."+method {
			return nil
		}
		id, ok := s.X.(*ast.Ident)
		if !ok || p.Info.Selections[s] == nil || len(p.Info.Selections[s].Index()) != 1 {
			return nil
		}
		v, _ := p.Info.Uses[id].(*types.Var)
		if v == nil || v.Parent() != p.Package.Scope() {
			return nil
		}
		return v
	}
	mu := owner(lock, "Lock")
	if mu == nil || owner(release.Call, "Unlock") != mu {
		return nil, nil
	}
	return target, mu
}

func (p *ProgramIndex) forwardParameters(call *ast.CallExpr, sig *types.Signature) bool {
	if _, ok := call.Fun.(*ast.Ident); !ok || sig.Variadic() != call.Ellipsis.IsValid() || len(call.Args) != sig.Params().Len() {
		return false
	}
	for i, x := range call.Args {
		id, ok := x.(*ast.Ident)
		if !ok || p.Info.Uses[id] != sig.Params().At(i) {
			return false
		}
	}
	return true
}

// Identify the first result, including the guard on its cached value.
// Other helpers returning the same type are not evidence of equivalence.
func (p *ProgramIndex) sessionSource(whole *types.Func) *types.Func {
	sig := whole.Signature()
	res := sig.Results()
	if sig.Params().Len() != 2 || !sig.Variadic() || !types.Identical(sig.Params().At(0).Type(), types.Typ[types.String]) ||
		res.Len() != 3 || !types.Identical(res.At(2).Type(), types.Universe.Lookup("error").Type()) {
		return nil
	}
	if _, ok := res.At(0).Type().(*types.Pointer); !ok {
		return nil
	}
	fn := p.Functions[Symbol(whole)]
	if fn == nil || len(fn.Body.List) == 0 {
		return nil
	}
	body := fn.Body.List
	ret, ok := body[len(body)-1].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 3 {
		return nil
	}
	slot, ok := ret.Results[0].(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	owner, ok := slot.X.(*ast.Ident)
	if !ok || p.Info.Selections[slot] == nil || len(p.Info.Selections[slot].Index()) != 1 {
		return nil
	}
	same := func(x ast.Expr) bool {
		s, ok := x.(*ast.SelectorExpr)
		if !ok || p.Info.Uses[s.Sel] != p.Info.Uses[slot.Sel] {
			return false
		}
		id, ok := s.X.(*ast.Ident)
		return ok && p.Info.Uses[id] == p.Info.Uses[owner]
	}
	var inner *types.Func
	var bind *ast.AssignStmt
	for _, s := range body {
		guard, ok := s.(*ast.IfStmt)
		if !ok || guard.Init != nil || guard.Else != nil || len(guard.Body.List) != 2 {
			continue
		}
		cond, ok := guard.Cond.(*ast.BinaryExpr)
		if !ok || cond.Op != token.EQL || !same(cond.X) || !p.Info.Types[cond.Y].IsNil() {
			continue
		}
		assign, ok := guard.Body.List[0].(*ast.AssignStmt)
		if !ok || assign.Tok != token.ASSIGN || len(assign.Lhs) != 2 || !same(assign.Lhs[0]) || len(assign.Rhs) != 1 || p.failureExit(assign, guard.Body.List[1], Enumeration) != "return-error" {
			return nil
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok || !p.forwardParameters(call, sig) || inner != nil {
			return nil
		}
		inner = p.target(call.Fun)
		if inner == nil || inner.Pkg() != p.Package || inner.Signature().Recv() != nil {
			return nil
		}
		t := inner.Signature()
		if t.Results().Len() != 2 || !types.Identical(t.Results().At(0).Type(), res.At(0).Type()) || !types.Identical(t.Results().At(1).Type(), res.At(2).Type()) || !types.Identical(t.Params(), sig.Params()) || !t.Variadic() {
			return nil
		}
		bind = assign
	}
	if inner == nil {
		return nil
	}
	for n := range ast.Preorder(fn.Body) {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if x != bind {
				for _, v := range x.Lhs {
					if same(v) {
						return nil
					}
					if id, ok := v.(*ast.Ident); ok && p.Info.Uses[id] == p.Info.Uses[owner] {
						return nil
					}
				}
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND && same(x.X) {
				return nil
			}
		case *ast.ReturnStmt:
			if len(x.Results) != 3 || !same(x.Results[0]) && !p.Info.Types[x.Results[0]].IsNil() {
				return nil
			}
		case *ast.FuncLit, *ast.GoStmt, *ast.DeferStmt:
			return nil
		}
	}
	return inner
}

func (p *ProgramIndex) LinkSession(d Dialect, port SessionPort) []Primitive {
	if p == nil || p.Package == nil || p.Info == nil {
		return nil
	}
	full, err := d.operation(port.Full)
	options, optsErr := d.operation(port.Options)
	close, closeErr := d.operation(port.Release)
	if err != nil || optsErr != nil || closeErr != nil || full.Kind != "local" || options.Kind != "local" || options.Effect != full.Effect || close.Kind != "service" || !close.Method || !validSymbol(port.Target) || port.Target == full.Target {
		return nil
	}
	root := p.Functions[port.Full]
	whole, lock := p.wrapper(root)
	if whole == nil {
		return nil
	}
	inner := p.sessionSource(whole)
	if inner == nil || p.Functions[Symbol(inner)] == nil {
		return nil
	}
	if p.sessions == nil {
		p.sessions = map[string]sessionProcedure{}
	}
	var ops []Primitive
	for key, fn := range p.Functions {
		if _, exists := d.Calls[key]; exists {
			continue
		}
		next, mu := p.wrapper(fn)
		if next != inner || mu != lock {
			continue
		}
		obj := p.Info.Defs[fn.Name].(*types.Func)
		op := Primitive{API: qualified(obj), Signature: CanonicalSignature(obj), Module: p.Package.Path(), Kind: SessionPrefix, Effect: full.Effect}
		hashes := []string{identity(port), identity(full), identity(options), identity(close)}
		for _, decl := range []*ast.FuncDecl{fn, p.Functions[Symbol(inner)], p.Functions[Symbol(whole)], root} {
			at := p.position(decl)
			if op.Declaration != "" {
				op.Declaration += " → "
			}
			op.Declaration += fmt.Sprintf("%s:%d", at.Filename, at.Line)
			hashes = append(hashes, hashNode(decl))
		}
		op.Digest = identity(hashes)
		p.sessions[op.API] = sessionProcedure{op, port}
		ops = append(ops, op)
	}
	return ops
}

func (p *ProgramIndex) SessionBinding(d Dialect, r *PrimitiveRule) (Operation, error) {
	s, ok := p.sessions[r.Operation.API]
	if !ok || s.op != r.Operation || r.Check() != nil {
		return Operation{}, errors.New("unverified session constructor")
	}
	for _, key := range []string{s.port.Full, s.port.Options, s.port.Release} {
		if _, err := d.operation(key); err != nil {
			return Operation{}, err
		}
	}
	return Operation{Kind: "local", Effect: s.op.Effect, Target: s.port.Target, Learned: r}, nil
}

// Only an immediately checked constructor with a same-owner release can
// use the prefix. The executable consumes the normal parser's options.
func (p *ProgramIndex) sessionCall(op Primitive, call *ast.CallExpr, assign *ast.AssignStmt, cleanup ast.Stmt) bool {
	s, ok := p.sessions[op.API]
	if !ok || s.op != op || len(call.Args) != 2 || !call.Ellipsis.IsValid() || assign.Tok != token.DEFINE {
		return false
	}
	endpoint := p.Info.Types[call.Args[0]].Value
	if endpoint == nil || endpoint.Kind() != constant.String || constant.StringVal(endpoint) != "" {
		return false
	}
	opts, ok := call.Args[1].(*ast.CallExpr)
	if !ok || len(opts.Args) != 0 {
		return false
	}
	factory := p.target(opts.Fun)
	if factory == nil || factory.Pkg() != p.Package || Symbol(factory) != s.port.Options || factory.Signature().Recv() != nil {
		return false
	}
	release, ok := cleanup.(*ast.DeferStmt)
	if !ok || len(release.Call.Args) != 0 {
		return false
	}
	sel, ok := release.Call.Fun.(*ast.SelectorExpr)
	if !ok || qualified(p.target(sel)) != s.port.Release {
		return false
	}
	ref, ok := sel.X.(*ast.Ident)
	owner, ok2 := assign.Lhs[0].(*ast.Ident)
	method := p.Info.Selections[sel]
	return ok && ok2 && method != nil && method.Kind() == types.MethodVal && len(method.Index()) == 1 && p.Info.Defs[owner] != nil && p.Info.Uses[ref] == p.Info.Defs[owner]
}

func checkSession(samples map[string]PrimitiveSample) error {
	want := []PrimitiveSample{
		{Input: "reachable", State: "closed", Continued: true, Calls: 1},
		{Input: "refused", State: "failed", Calls: 1},
	}
	if len(samples) != len(want) {
		return errors.New("incomplete session observations")
	}
	for _, s := range want {
		if samples[s.Input] != s {
			return errors.New("session counts, release or error propagation differ")
		}
	}
	return nil
}
