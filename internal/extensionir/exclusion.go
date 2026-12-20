package extensionir

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strings"
)

// UnavailableRead records the *unavailable* path of a local computation. It
// must be rederived on every link and has no representation as a port.
type UnavailableRead struct {
	Procedure string    `json:"procedure"`
	Condition Predicate `json:"condition"`
	Forbidden string    `json:"forbidden"`
}

// Admit only a denied optional read paired with a complete alternative
// assignment. An absent parser slot must stay zero. Test the original
// condition anyway, failing closed rather than evaluating the read.
func (p *projection) excludeRead(s *ast.IfStmt) (term, bool) {
	if p.err != nil || len(p.env.RefuseOptionalReads) == 0 || p.receiver == nil || p.inLibrary() || p.env.Decision == nil ||
		s.Init != nil || len(s.Body.List) != 1 || !validSymbol(p.env.Catch) || !validSymbol(p.env.Stop) || len(p.code.records) == 0 {
		return term{}, false
	}
	other, ok := s.Else.(*ast.BlockStmt)
	if !ok || len(other.List) != 1 {
		return term{}, false
	}
	read, ok := s.Body.List[0].(*ast.AssignStmt)
	fallback, otherOK := other.List[0].(*ast.AssignStmt)
	if !ok || !otherOK || read.Tok != token.ASSIGN || fallback.Tok != token.ASSIGN || len(read.Rhs) != 1 || len(fallback.Rhs) != 1 || len(read.Lhs) != 2 || len(fallback.Lhs) != 2 {
		return term{}, false
	}
	for i, expr := range read.Lhs {
		x, ok := expr.(*ast.Ident)
		y, ok2 := fallback.Lhs[i].(*ast.Ident)
		if !ok || !ok2 || p.Info.ObjectOf(x) == nil || p.Info.ObjectOf(x) != p.Info.ObjectOf(y) {
			return term{}, false
		}
	}
	call, ok := read.Rhs[0].(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return term{}, false
	}
	f := p.target(call.Fun)
	if f == nil || f.Pkg() == nil || f.Signature().Recv() != nil || f.Pkg() == p.Package {
		return term{}, false
	}
	key := qualified(f)
	if _, ok := p.env.Calls[key]; ok || p.env.Grants[key] || !p.env.RefuseOptionalReads[key] {
		return term{}, false
	}
	pred, field := BranchExpression(p.Tokens, p.Functions[p.fn], s)
	arg, ok := call.Args[0].(*ast.SelectorExpr)
	if !ok || field == nil || pred.Type != "string" || pred.Compare != "!=" || pred.Value != "" ||
		p.inputs[p.code.records[0].Name+"."+pred.Field].Field != "" || p.Info.ObjectOf(field.Sel) != p.Info.ObjectOf(arg.Sel) {
		return term{}, false
	}
	id, ok := arg.X.(*ast.Ident)
	if !ok || p.Info.ObjectOf(id) != p.receiver {
		return term{}, false
	}
	check := p.measure(s, pred, field)
	if check.Op != "decision" {
		return p.fail(s, "missing optional read decision"), true
	}
	p.code.excluded = append(p.code.excluded, UnavailableRead{p.fn, pred, key})
	p.code.catch = p.env.Catch
	stop := form("block", form("discard", form("invoke", ref("operation", p.env.Stop))))
	return form("if", form("absent"), check, stop, p.statement(other)), true
}

// LocalOutput excludes every SDK, filesystem, subscription, connection
// and timer effect. It still needs a successful comparison on a live
// process. A typed output port alone is never a proof of success.
func (p Proof) LocalOutput() bool {
	if freshPair(p.Uses) {
		return true
	}
	output := false
	for _, u := range p.Uses {
		switch u.Effect {
		case "":
		case "terminal.write", "terminal.table":
			output = true
		default:
			return false
		}
	}
	return output
}

func (p *projection) verifyScopes() error {
	if p.code.scope == nil && len(p.code.excluded) == 0 && len(p.code.terminalSites) == 0 && len(p.code.explicit) == 0 {
		return nil
	}
	if len(p.code.excluded) > 0 && (len(p.code.excluded) > 4 || !p.code.Proof().LocalOutput()) {
		return errors.New("an excluded read requires terminal-only effects")
	}
	critical := map[string]bool{}
	fields := map[string]bool{}
	mark := func(name string, field string) {
		critical[fmt.Sprint(p.calls[name])] = true
		for o, key := range p.members {
			if o.Name() == field {
				fields[key] = true
			}
		}
	}
	if len(p.code.explicit) > 0 {
		if !p.code.Proof().LocalOutput() {
			return errors.New("explicit inputs require terminal-only effects")
		}
		for _, v := range p.code.explicit {
			mark(p.code.body[0].Name, v.Condition.Field)
		}
	}
	for _, site := range p.code.terminalSites {
		critical[fmt.Sprint(p.calls[site.Via])] = true
	}
	for _, v := range p.code.excluded {
		mark(v.Procedure, v.Condition.Field)
	}
	if scope := p.code.scope; scope != nil {
		for _, arg := range scope.Requires {
			mark(scope.Procedure, arg.Field)
		}
	}
	for _, v := range p.code.setup {
		if fields[v.Name] {
			return errors.New("constructor changes a restricted field")
		}
	}
	// A scoped procedure cannot escape its synchronous caller. Include
	// direct and transitive wrappers and inspect the actual instructions,
	// after removal of the inaccessible suffix.
	var inspect func(term, bool, bool, func(string, bool))
	inspect = func(n term, escape, write bool, visit func(string, bool)) {
		switch n.Op {
		case "bound":
			visit(n.Name, true)
		case "routine":
			visit(n.Name, escape)
		case "closure", "defer":
			escape = true
		case "read":
			if write && fields[n.Name] {
				visit("", true)
			}
		}
		for i, x := range n.Args {
			assign := write || n.Op == "assign" && i == 0 || n.Op == "unary" && n.Name == "&" || n.Op == "count"
			inspect(x, escape, assign, visit)
		}
	}
	var failures []string
	for changed := true; changed; {
		changed = false
		for i, b := range p.code.body {
			inspect(b.Body, false, false, func(target string, escapes bool) {
				if target == "" {
					failures = append(failures, "mutable scoped operand")
					return
				}
				if !critical[target] {
					return
				}
				if escapes {
					failures = append(failures, "asynchronous or deferred restricted scope")
					return
				}
				key := fmt.Sprint(i + 1)
				if !critical[key] {
					critical[key] = true
					changed = true
				}
			})
		}
		if len(failures) > 0 {
			return errors.New(strings.Join(failures, ", "))
		}
	}
	return nil
}

// OutputSites indexes existing, synchronous display ports in the entry
// declaration. They are source anchors for local recognizers only. No
// permission or method name is inferred from a display label.
func (p *ProgramIndex) OutputSites(root string, d Dialect) []Site {
	return p.outputSites(root, d, nil)
}

// A scoped action may display through a local closure and also print
// instructions inside its omitted prompt loop. Only calls actually present
// in the checked projection may anchor its recognizer.
func (p *ProgramIndex) ProjectedOutputSites(root string, d Dialect, proof Proof) []Site {
	if len(proof.Explicit) == 0 {
		return p.OutputSites(root, d)
	}
	return p.outputSites(root, d, &proof)
}

func (p *ProgramIndex) outputSites(root string, d Dialect, proof *Proof) []Site {
	fn := p.Functions[root]
	if fn == nil || fn.Body == nil {
		return nil
	}
	var writes, tables []Site
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if _, ok := n.(*ast.FuncLit); ok && proof == nil {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		f := p.target(call.Fun)
		if f == nil || f.Pkg() == nil || f.Pkg() == p.Package {
			return true
		}
		api := qualified(f)
		op, err := d.operation(api)
		if err != nil || op.Kind != "service" || op.Grant != "" || op.Abort {
			return true
		}
		line := p.position(call).Line
		if proof != nil && !slices.ContainsFunc(proof.Uses, func(u Use) bool {
			return u.Operation == api && u.Via == root && u.Line == line && u.File == p.position(call).Filename && u.Effect == op.Effect
		}) {
			return true
		}
		site := Site{API: api, Type: f.Signature().String(), Name: f.Name(), Line: line}
		switch op.Effect {
		case "terminal.write":
			writes = append(writes, site)
		case "terminal.table":
			tables = append(tables, site)
		}
		return true
	})
	if len(writes) > 0 {
		return writes
	}
	return tables
}

// A successful, terminal-only projection is necessary even for a display
// call that the compiler already knows. Never reinterpret a host request
// as an output and never confer a grant on a transitive callee.
func (a Assessment) OutputSite(site Site) bool {
	if a.Proof == nil || len(a.Proof.Procedures) == 0 || !a.Proof.LocalOutput() || site.API == "" || site.Type == "" || site.Line <= 0 {
		return false
	}
	matched := false
	for _, s := range a.Outputs {
		if site.API == s.API && site.Line == s.Line && site.Name == s.Name && site.Type == s.Type && len(s.MethodValues) == 0 && len(site.MethodValues) == 0 {
			matched = true
			break
		}
	}
	if !matched {
		return false
	}
	for _, u := range a.Proof.Uses {
		if u.Via == a.Proof.Procedures[0] && u.Line == site.Line && u.Operation == site.API && (u.Effect == "terminal.write" || u.Effect == "terminal.table") {
			return true
		}
	}
	return false
}
func (a Assessment) SupportsDisplay(api, sig string) bool {
	for _, s := range a.Outputs {
		if s.API == api && s.Type == sig && a.OutputSite(s) {
			return true
		}
	}
	return false
}
