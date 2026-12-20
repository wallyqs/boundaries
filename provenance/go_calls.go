package provenance

import (
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/ownership"
)

// A single host wrapper can service several SDK reads. Witness the method
// expression (*pkg.Type).Method on the call that consumes the decision.
func readMethod(call *ast.CallExpr, want string) *ast.Ident {
	for _, arg := range call.Args {
		sel, ok := ast.Unparen(arg).(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != want {
			continue
		}
		ptr, ok := ast.Unparen(sel.X).(*ast.StarExpr)
		if !ok {
			continue
		}
		if typ, ok := ast.Unparen(ptr.X).(*ast.SelectorExpr); ok && typ.Sel.IsExported() {
			return sel.Sel
		}
	}
	return nil
}

// Collect only calls made inside this action. The application contains
// other actions as function literals. Their calls cannot credit the root.
func (p *ShellPlan) checkCalls(fs *token.FileSet, h shellHandler, site goSite, qualifier string, checks negativeChecks) ([]ownership.HostCall, error) {
	b := h.binding
	var reached map[token.Pos]bool
	if h.pathRoute != nil && h.pathRoute.Runtime.Path.Acquired != nil {
		var err error
		reached, err = acquiredClosures(site.body, h.pathRoute.Runtime.Path.Acquired, qualifier)
		if err != nil {
			return nil, err
		}
	}
	allowed := map[string]bool{}
	ports := map[string]bool{}
	projected := map[string]string{}
	projectionCalls := map[token.Pos]bool{}
	for _, input := range b.Extensions {
		allowed[input.Implementation] = true
		ports[input.Implementation] = true
		if d := input.Projection; d != nil {
			projected[input.Implementation] = backend.Backends["go"].Binding(strings.TrimPrefix(d.Function, "@"), true)
		}
	}
	for _, effect := range b.Order {
		for _, w := range p.spec.Hosts[effect] {
			allowed[w] = true
		}
	}
	var want, actual []string
	for _, d := range b.Decisions {
		name := backend.Backends["go"].Binding(strings.TrimPrefix(d.Function, "@"), true)
		want = append(want, name)
	}
	if len(want) > 0 && (qualifier == "" || qualifier == "_" || qualifier == ".") {
		return nil, fmt.Errorf("missing explicit import of IR package %s", p.module)
	}
	observed := map[string]token.Pos{}
	methods := map[token.Pos]*ast.Ident{}
	reads := map[token.Pos]*ast.CallExpr{}
	deferred := map[token.Pos]bool{}
	// For composed rules the compiler executes one straight-line sequence
	// of acquisitions, queries and IR calls. Cleanup is registered early.
	// Calls in an unused closure or a conditional branch cannot stand in
	// for a required top-level step in that sequence.
	topLevel := map[token.Pos]bool{}
	for _, stmt := range site.body.List {
		switch s := stmt.(type) {
		case *ast.AssignStmt:
			for _, value := range s.Rhs {
				topLevel[value.Pos()] = true
			}
		case *ast.DeferStmt:
			topLevel[s.Call.Pos()] = true
		}
	}
	var callbackDecision token.Pos
	if h.rows != nil {
		at, err := checkRowDecision(fs, h, site, checks)
		if err != nil {
			return nil, err
		}
		// Only the typed, structurally checked decision callback may
		// nest an IR call inside the composed driver.
		if h.rows.Flow != nil {
			callbackDecision = at
		}
		topLevel[at] = true
	}
	var decisionPos token.Pos
	var decisions []token.Pos
	var bad error
	ast.Inspect(site.body, func(n ast.Node) bool {
		if bad != nil {
			return false
		}
		name := ""
		switch x := n.(type) {
		case *ast.FuncLit:
			if b.Kind == "application" {
				return false
			}
			if h.pathRoute != nil && !reached[x.Pos()] || h.selector != "" && !(x.Pos() < callbackDecision && callbackDecision < x.End()) {
				bad = fmt.Errorf("unexpected closure inside a composed binding")
				return false
			}
		case *ast.DeferStmt:
			deferred[x.Call.Pos()] = true
		case *ast.IfStmt:
			if h.liveMethod != "" && x == site.body.List[0] {
				if guard, ok := x.Cond.(*ast.BinaryExpr); ok && guard.Op == token.NEQ {
					start := fs.PositionFor(guard.OpPos, false).Offset
					checks.add("invert-live-guard", h.id, start, start+len("!="), "==")
				}
			}
			if rejectsError(x) {
				name = "if err != nil"
			}
		case *ast.ReturnStmt:
			if len(x.Results) == 1 && nameOf(x.Results[0]) == "err" {
				name = "return err"
			}
		case *ast.UnaryExpr:
			if x.Op == token.ARROW {
				name = "<-" + nameOf(x.X)
			}
		case *ast.CallExpr:
			name = nameOf(x.Fun)
			if fn := projected[name]; fn != "" {
				// The verified decision must supply this port directly. A
				// detached call elsewhere cannot witness the effective input.
				var inner *ast.CallExpr
				if len(x.Args) == 1 {
					inner, _ = ast.Unparen(x.Args[0]).(*ast.CallExpr)
				}
				if inner == nil || nameOf(inner.Fun) != qualifier+"."+fn || observed[name].IsValid() {
					bad = fmt.Errorf("missing direct %s decision at %s", fn, name)
					return false
				}
				projectionCalls[inner.Pos()] = true
				checks.add("bypass-input-decision", h.id, fs.PositionFor(inner.Pos(), false).Offset, fs.PositionFor(inner.End(), false).Offset, "nil")
			}
			if h.liveMethod != "" && allowed[name] {
				methods[x.Pos()] = readMethod(x, h.liveMethod)
				reads[x.Pos()] = x
			}
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && qualifier != "" && id.Name == qualifier {
					if id.Obj != nil {
						bad = fmt.Errorf("IR qualifier %s is shadowed", qualifier)
						return false
					}
					if projectionCalls[x.Pos()] {
						return true
					}
					actual = append(actual, sel.Sel.Name)
					decisionPos = x.Pos()
					decisions = append(decisions, decisionPos)
					checks.add("change-ir-call", h.id, fs.PositionFor(sel.Sel.Pos(), false).Offset, fs.PositionFor(sel.Sel.End(), false).Offset, "OtherDecision")
				}
				if ports[name] {
					checks.add("omit-host-input", h.id, fs.PositionFor(sel.Sel.Pos(), false).Offset, fs.PositionFor(sel.Sel.End(), false).Offset, "MissingInput")
				} else if allowed[name] && name != "" {
					checks.add("omit-host-call", h.id, fs.PositionFor(sel.Sel.Pos(), false).Offset, fs.PositionFor(sel.Sel.End(), false).Offset, "MissingHostCall")
				} else if h.selector != "" && name != "" {
					for effect, witnesses := range p.spec.Hosts {
						if slices.Contains(witnesses, name) {
							bad = fmt.Errorf("undeclared host effect %s via %s", effect, name)
							return false
						}
					}
				}
			}
		}
		if name != "" && observed[name] == token.NoPos {
			observed[name] = n.Pos()
		}
		return true
	})
	if bad != nil {
		return nil, bad
	}
	if !slices.Equal(actual, want) {
		return nil, fmt.Errorf("expected IR calls %v, found %v", want, actual)
	}
	if b.Kind == "application" && observed[p.spec.Dispatch] == token.NoPos {
		return nil, fmt.Errorf("entry point lost %s", p.spec.Dispatch)
	}
	var host []ownership.HostCall
	var acquired, firstUse, previous token.Pos
	checkedRead := false
	for _, effect := range b.Order {
		if effect == "ir.invoke" {
			if len(decisions) == 0 {
				return nil, fmt.Errorf("missing IR invocation")
			}
			current := decisions[0]
			decisions = decisions[1:]
			if h.selector != "" && (current <= previous || !topLevel[current]) {
				return nil, fmt.Errorf("missing or out-of-order top-level decision")
			}
			previous = current
			continue
		}
		impl := ""
		for _, w := range p.spec.Hosts[effect] {
			if observed[w] != token.NoPos && (impl == "" || observed[w] < observed[impl]) {
				impl = w
			}
		}
		if impl == "" {
			return nil, fmt.Errorf("missing host effect %s, expected %v", effect, p.spec.Hosts[effect])
		}
		at := observed[impl]
		for _, input := range b.Extensions {
			if strings.HasPrefix(input.Port, effect+".") {
				if before := observed[input.Implementation]; before == token.NoPos || before >= at {
					return nil, fmt.Errorf("missing host input %s via %s before %s", input.Port, input.Implementation, impl)
				}
			}
		}
		if h.liveMethod != "" && previous == decisionPos && decisionPos.IsValid() && !deferred[at] {
			method := methods[at]
			if method == nil || !topLevel[at] {
				return nil, fmt.Errorf("expected top-level %s using the pinned SDK method %s", impl, h.liveMethod)
			}
			if h.projection != nil {
				if err := checkComputedRead(fs, h, site.body, decisionPos, reads[at], checks); err != nil {
					return nil, err
				}
			}
			checks.add("swap-live-method", h.id, fs.PositionFor(method.Pos(), false).Offset, fs.PositionFor(method.End(), false).Offset, "OtherRead")
			checkedRead = true
		}
		if strings.HasSuffix(impl, ".Close") && (!deferred[at] || !topLevel[at]) {
			return nil, fmt.Errorf("%s must be deferred on acquisition", impl)
		}
		if h.selector != "" {
			switch {
			case deferred[at]:
				if !strings.HasSuffix(impl, ".Close") || acquired == token.NoPos || at <= acquired || firstUse == token.NoPos || at >= firstUse {
					return nil, fmt.Errorf("expected %s to be deferred between acquisition and first use", impl)
				}
			case at <= previous:
				return nil, fmt.Errorf("out-of-order host effect %s", effect)
			case at < decisionPos && !topLevel[at]:
				return nil, fmt.Errorf("expected top-level host effect %s", effect)
			default:
				if acquired == token.NoPos {
					acquired = at
				} else if firstUse == token.NoPos {
					firstUse = at
				}
				previous = at
			}
		}
		host = append(host, ownership.HostCall{Capability: effect, Implementation: impl})
	}
	if h.selector != "" && len(decisions) > 0 {
		return nil, fmt.Errorf("extra decision outside the checked sequence")
	}
	if h.liveMethod != "" && !checkedRead {
		return nil, fmt.Errorf("no read using the pinned SDK method %s", h.liveMethod)
	}
	return host, nil
}

// Naming an IR function in a handler is insufficient. The measured count,
// discovery policy and every conditional option must reach the same read,
// unmodified. With a closed lowering, require the result binding immediately
// before that call. This also prevents a shadow or intervening reassignment.
func checkComputedRead(fs *token.FileSet, h shellHandler, body *ast.BlockStmt, pos token.Pos, read *ast.CallExpr, checks negativeChecks) error {
	if read == nil || len(read.Args) != 5 {
		return fmt.Errorf("missing measured read arguments")
	}
	var decision *ast.Ident
	for n, s := range body.List {
		a, ok := s.(*ast.AssignStmt)
		if !ok || len(a.Rhs) != 1 || a.Rhs[0].Pos() != pos || a.Tok != token.DEFINE || len(a.Lhs) != 1 || n+1 >= len(body.List) {
			continue
		}
		next, ok := body.List[n+1].(*ast.AssignStmt)
		if ok && len(next.Rhs) == 1 && next.Rhs[0] == read {
			decision, _ = a.Lhs[0].(*ast.Ident)
		}
	}
	if decision == nil || decision.Name == "_" {
		return fmt.Errorf("missing direct decision before monitoring read")
	}
	verify := func(v ast.Expr, key, role string) error {
		s, ok := v.(*ast.SelectorExpr)
		if !ok || s.Sel.Name != backend.Backends["go"].Binding(key, true) {
			return fmt.Errorf("bypassed measured %s on live read", key)
		}
		name, ok := s.X.(*ast.Ident)
		if !ok || name.Name != decision.Name || name.Obj != decision.Obj {
			return fmt.Errorf("wrong decision for %s on live read", key)
		}
		checks.add(role, h.id, fs.PositionFor(s.Pos(), false).Offset, fs.PositionFor(s.End(), false).Offset, "false")
		return nil
	}
	for j, key := range []string{"count", "discover"} {
		if err := verify(read.Args[j+1], key, "bypass-live-count"); err != nil {
			return err
		}
	}
	get := func(x ast.Expr, name string) ast.Expr {
		lit, ok := x.(*ast.CompositeLit)
		if !ok {
			return nil
		}
		var found ast.Expr
		for _, e := range lit.Elts {
			p, ok := e.(*ast.KeyValueExpr)
			if !ok {
				return nil
			}
			k, ok := p.Key.(*ast.Ident)
			if ok && k.Name == name {
				if found != nil {
					return nil
				}
				found = p.Value
			}
		}
		return found
	}
	opts := get(read.Args[4], h.projection.Nested)
	for _, field := range slices.Sorted(maps.Keys(h.projection.Fields)) {
		key := h.projection.Fields[field]
		value := get(opts, field)
		if tr := h.projection.Transform; tr != nil && tr.Choice != nil && field == tr.Choice.Field {
			cast, ok := value.(*ast.CallExpr)
			if !ok || len(cast.Args) != 1 || cast.Ellipsis.IsValid() {
				return fmt.Errorf("missing measured enum conversion for %s", key)
			}
			typ, ok := cast.Fun.(*ast.SelectorExpr)
			if !ok || typ.Sel.Name != tr.Choice.Type {
				return fmt.Errorf("wrong enum type for %s", key)
			}
			pkg, ok := typ.X.(*ast.Ident)
			if !ok || pkg.Name != "server" || pkg.Obj != nil {
				return fmt.Errorf("expected SDK type for %s", key)
			}
			value = cast.Args[0]
		}
		if err := verify(value, key, "bypass-live-choice"); err != nil {
			return err
		}
	}
	if tr := h.projection.Transform; tr != nil && tr.Skip != nil {
		for _, stmt := range body.List {
			g, ok := stmt.(*ast.IfStmt)
			if !ok || g.Pos() <= read.End() || g.Init != nil || g.Else != nil || len(g.Body.List) != 3 {
				continue
			}
			neg, ok := g.Cond.(*ast.UnaryExpr)
			if !ok || neg.Op != token.NOT {
				continue
			}
			if exactFilter(g, tr.Skip.Count) {
				return verify(neg.X, "keep_empty", "bypass-live-filter")
			}
		}
		return fmt.Errorf("missing measured empty-row filter")
	}
	return nil
}
