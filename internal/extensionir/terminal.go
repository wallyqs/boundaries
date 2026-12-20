package extensionir

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

// TerminalGuard narrows a command to processes with redirected input or
// output. The only observable it can use is the project's existing boolean
// terminal query. The operation neither supplies a response nor calls a prompt.
const TerminalGuard = "noninteractive-return"

type terminalBinding struct {
	op     Primitive
	target string
}

// IndexTerminal binds the declared observation port to its exact source
// declaration in the pin. A function name or a bool return alone is insufficient.
func (p *ProgramIndex) IndexTerminal(packages map[string][]*ast.File, d Dialect) (Primitive, bool) {
	if p == nil || p.Info == nil || d.TerminalQuery == "" {
		return Primitive{}, false
	}
	id := d.TerminalQuery
	host, err := d.operation(id)
	f := p.LookupSignature(id)
	if err != nil || !terminalPort(host) || !terminalSignature(f) {
		return Primitive{}, false
	}
	var decl *ast.FuncDecl
	for _, file := range packages[f.Pkg().Path()] {
		for _, node := range file.Decls {
			fn, ok := node.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name != f.Name() {
				continue
			}
			if decl != nil || fn.Body == nil || fn.Type.TypeParams != nil || fn.Type.Params.NumFields() != 0 || fn.Type.Results.NumFields() != 1 {
				return Primitive{}, false
			}
			decl = fn
		}
	}
	if decl == nil {
		return Primitive{}, false
	}
	pos := p.position(decl)
	op := Primitive{Kind: TerminalGuard, API: id, Signature: CanonicalSignature(f), Module: f.Pkg().Path(), Effect: host.Effect, Declaration: fmt.Sprintf("%s:%d", pos.Filename, pos.Line), Digest: identity([]string{hashNode(decl), host.Target})}
	p.terminal = &terminalBinding{op, host.Target}
	return op, true
}

func terminalSignature(f *types.Func) bool {
	return f != nil && f.Pkg() != nil && f.Exported() && f.Signature().Recv() == nil && CanonicalSignature(f) == "func() bool"
}

func terminalPort(host Operation) bool {
	return host.Kind == "service" && host.Effect == "terminal.table" && host.ReadOnly &&
		host.Grant == "" && !host.Method && !host.Abort && !host.Callable &&
		host.Learned == nil && len(host.ReceiverFields) == 0 && host.Accessor == "" && host.AddressArg == 0
}

// Only a direct top-level negative test with an unconditional return
// dominates the remaining suffix. Reject compound conditions, aliases,
// multiple candidates, named results and jumps into the removed region.
func (p *ProgramIndex) terminalReturn(proc string, op Primitive) (*ast.IfStmt, *ast.CallExpr) {
	fn := p.Functions[proc]
	if p.terminal == nil || p.terminal.op != op || fn == nil || fn.Body == nil || fn.Recv != nil || fn.Type.Results.NumFields() == 0 {
		return nil, nil
	}
	for _, f := range fn.Type.Results.List {
		if len(f.Names) != 0 {
			return nil, nil
		}
	}
	var guard *ast.IfStmt
	var call *ast.CallExpr
	for i, stmt := range fn.Body.List {
		s, ok := stmt.(*ast.IfStmt)
		if !ok || i+1 >= len(fn.Body.List) || s.Init != nil || s.Else != nil || len(s.Body.List) != 1 {
			continue
		}
		ret, ok := s.Body.List[0].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != fn.Type.Results.NumFields() {
			continue
		}
		neg, ok := ast.Unparen(s.Cond).(*ast.UnaryExpr)
		if !ok || neg.Op != token.NOT {
			continue
		}
		c, ok := ast.Unparen(neg.X).(*ast.CallExpr)
		if !ok || c.Ellipsis.IsValid() || len(c.Args) != 0 {
			continue
		}
		f := p.target(c.Fun)
		if !terminalSignature(f) || qualified(f) != op.API {
			continue
		}
		if guard != nil {
			return nil, nil
		}
		guard, call = s, c
	}
	if guard == nil {
		return nil, nil
	}
	for n := range ast.Preorder(fn.Body) {
		switch x := n.(type) {
		case *ast.LabeledStmt:
			return nil, nil
		case *ast.BranchStmt:
			if x.Tok == token.GOTO {
				return nil, nil
			}
		}
	}
	return guard, call
}

func (p *ProgramIndex) terminalSite(proc string, op Primitive, call *ast.CallExpr) PrimitiveSite {
	at := p.position(call)
	site := PrimitiveSite{File: at.Filename, Line: at.Line, Column: at.Column, Via: proc, Failure: "refuse-interactive", Operands: []string{hashNode(p.Functions[proc])}}
	site.Digest = identity([]any{op.ID(), site})
	return site
}

// TerminalAlternative only describes a possible scope at the first
// unsupported operation. It never gives execution authority to that call.
func (p *ProgramIndex) TerminalAlternative(gap *PrimitiveGap) (PrimitiveNeed, bool) {
	if gap == nil || p.terminal == nil {
		return PrimitiveNeed{}, false
	}
	op := p.terminal.op
	guard, call := p.terminalReturn(gap.Procedure, op)
	if guard == nil || gap.at <= guard.End() || gap.at >= p.Functions[gap.Procedure].Body.End() {
		return PrimitiveNeed{}, false
	}
	site := p.terminalSite(gap.Procedure, op, call)
	return PrimitiveNeed{Operation: op, Sites: []PrimitiveSite{site}, Call: p.BlockedCall(gap)}, true
}

func (p *ProgramIndex) BindTerminal(d *Dialect, rule *PrimitiveRule) error {
	if p == nil || d == nil || rule == nil || p.terminal == nil || p.terminal.op != rule.Operation || d.terminal != nil || !validSymbol(d.Catch) || !validSymbol(d.Stop) || rule.Check() != nil || d.TerminalQuery != rule.Operation.API {
		return errors.New("missing terminal observation or refusal boundary")
	}
	host, err := d.operation(d.TerminalQuery)
	if err != nil || !terminalPort(host) || host.Target != p.terminal.target {
		return errors.New("unavailable terminal observation")
	}
	d.terminal = rule
	return nil
}

// Try the complete projection first, including its normal specializations.
// Each retry may restrict only the helper that actually failed. A different
// caller with a valid interactive path retains its original program.
func (p *ProgramIndex) ProjectReceiver(root string, params []Parameter, origin *ast.CompositeLit, env Dialect) (*Code, error) {
	var selected map[string]PrimitiveSite
	for {
		env.terminalCuts = selected
		code, err := p.projectReceiver(root, params, origin, env)
		var gap *PrimitiveGap
		if len(env.Parser) > 0 && errors.As(err, &gap) && gap.Procedure == root && env.PromptArgument[gap.API] > 0 {
			env.explicit = true
			env.allowText()
			alt, _, why := p.project(root, params, origin, env, nil, nil, nil)
			return alt, why
		}
		if err == nil || env.terminal == nil || len(selected) >= 8 || !errors.As(err, &gap) || gap.Procedure == root || selected[gap.Procedure].Digest != "" {
			return code, err
		}
		need, ok := p.TerminalAlternative(gap)
		if !ok || need.Operation != env.terminal.Operation {
			return nil, err
		}
		if selected == nil {
			selected = map[string]PrimitiveSite{}
		}
		selected[gap.Procedure] = need.Sites[0]
	}
}

// The entry point checks the terminal before doing any work. Re-check at
// the original position in case the descriptors changed. Keep earlier
// returns, typed SDK handles, error values and the order of effects intact.
func (p *projection) nonInteractive(fn *ast.FuncDecl, site PrimitiveSite) term {
	d := p.env
	if d.terminal == nil || p.inLibrary() || p.forward != nil || !validSymbol(d.Stop) || !validSymbol(d.Catch) {
		return p.fail(fn, "invalid terminal scope")
	}
	rule := d.terminal
	guard, call := p.terminalReturn(p.fn, rule.Operation)
	if call == nil || identity(p.terminalSite(p.fn, rule.Operation, call)) != identity(site) {
		return p.fail(fn, "unverified terminal branch")
	}
	host, err := d.operation(rule.Operation.API)
	if err != nil || !terminalPort(host) || host.Target != p.terminal.target || d.TerminalQuery != rule.Operation.API || rule.Check() != nil {
		return p.fail(fn, "changed terminal observation")
	}
	var body []term
	for _, s := range fn.Body.List {
		if s == guard {
			break
		}
		body = append(body, p.statement(s))
		if p.err != nil {
			return term{}
		}
	}
	check := p.expr(call)
	if p.err != nil {
		return term{}
	}
	if len(p.code.ports) == 0 {
		return p.fail(guard, "missing terminal observation")
	}
	u := &p.code.ports[len(p.code.ports)-1]
	if u.Operation != rule.Operation.API || u.Arity != 0 || u.Line != site.Line || u.Via != p.fn || u.File != site.File {
		return p.fail(guard, "different terminal observation")
	}
	u.Primitive, u.Site = rule.ID(), site.Digest
	p.code.catch = d.Catch
	p.code.terminalQuery, p.code.terminalStop = host.Target, d.Stop
	p.code.terminalSites = append(p.code.terminalSites, site)
	stop := form("block", form("discard", form("invoke", ref("operation", d.Stop))))
	body = append(body, form("if", form("absent"), check, stop, form("absent")), p.statement(guard.Body.List[0]))
	return form("block", body...)
}

// Include every actual use, even if another helper in the same projection
// acquired the observation first.
func (a *Assessment) AddTerminalSites() {
	if a.Proof == nil || len(a.Proof.TerminalSites) == 0 {
		return
	}
	for i := range a.Requested {
		need := &a.Requested[i]
		if need.Operation.Kind == TerminalGuard {
			need.Sites = slices.Clone(a.Proof.TerminalSites)
		}
	}
}

func checkTerminal(samples map[string]PrimitiveSample) error {
	if len(samples) != 4 {
		return errors.New("need all four terminal input/output combinations")
	}
	for _, name := range []string{"neither", "stdin", "stdout", "both"} {
		expected := PrimitiveSample{Input: name, State: "redirected", Continued: true}
		if name == "both" {
			expected.State, expected.Continued = "interactive", false
		}
		if samples[name] != expected {
			return errors.New("terminal observation did not separate redirected and interactive processes")
		}
	}
	return nil
}
