package extensionir

import (
	"errors"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// A forwarded receiver may set fields which are not exposed by the outer
// parser. Never assume that a field is inert just because it has the same
// name as an unavailable flag. Resolve the actual keyed literal and retain
// a runtime refusal in place of every unselected branch.
type Forward struct {
	Reads     []Use     `json:"reads"`
	Call      Site      `json:"call"`
	Procedure string    `json:"procedure"`
	Refusals  []Refusal `json:"refusals,omitempty"`
}

type Refusal struct {
	Procedure string `json:"procedure"`
	Line      int    `json:"line"`
	Statement string `json:"source_sha256"`
}

type specialization struct {
	evidence Forward
	fixed    map[types.Object]constant.Value
	inactive map[ast.Stmt]bool
	unused   map[ast.Stmt]bool
}

func scalarZero(t types.Type) constant.Value {
	base, ok := types.Unalias(t).(*types.Basic)
	if !ok {
		return nil
	}
	switch {
	case base.Kind() == types.Bool:
		return constant.MakeBool(false)
	case base.Kind() == types.String:
		return constant.MakeString("")
	case base.Info()&types.IsInteger != 0:
		return constant.MakeInt64(0)
	}
	return nil
}

func (p *ProgramIndex) forward(root string, initial *ast.CompositeLit, params []Parameter) *specialization {
	fn := p.Functions[root]
	if fn == nil || fn.Body == nil || fn.Recv == nil || len(fn.Body.List) < 2 || initial == nil || len(initial.Elts) != 0 {
		return nil
	}
	n := len(fn.Body.List)
	ret, ok := fn.Body.List[n-1].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil
	}
	call, ok := ast.Unparen(ret.Results[0]).(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() {
		return nil
	}
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	ref, ok := ast.Unparen(sel.X).(*ast.Ident)
	f := p.target(sel)
	if !ok || f == nil || f.Pkg() != p.Package || f.Signature().Recv() == nil || f.Signature().Variadic() || p.Functions[Symbol(f)] == nil {
		return nil
	}
	assign, ok := fn.Body.List[n-2].(*ast.AssignStmt)
	if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return nil
	}
	obj, ok := assign.Lhs[0].(*ast.Ident)
	if !ok || p.Info.Defs[obj] == nil || p.Info.Uses[ref] != p.Info.Defs[obj] {
		return nil
	}
	lit, ok := ast.Unparen(assign.Rhs[0]).(*ast.CompositeLit)
	if !ok {
		return nil
	}
	typ, ok := types.Unalias(p.Info.TypeOf(lit)).(*types.Named)
	if !ok || typ.Obj().Pkg() != p.Package {
		return nil
	}
	st, ok := typ.Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	recv := p.Info.Defs[fn.Name].(*types.Func).Signature().Recv()
	// Reads from an empty outer receiver are usable only when this is
	// the sole consumer. Nonzero parser defaults are always bound slots.
	for node := range ast.Preorder(fn.Body) {
		id, ok := node.(*ast.Ident)
		if !ok {
			continue
		}
		if p.Info.Uses[id] == p.Info.Defs[obj] && id != ref {
			return nil
		}
		if p.Info.Uses[id] == recv && (id.Pos() < lit.Pos() || id.End() > lit.End()) {
			return nil
		}
	}
	v := &specialization{fixed: map[types.Object]constant.Value{}, inactive: map[ast.Stmt]bool{}, unused: map[ast.Stmt]bool{}}
	v.evidence.Procedure = Symbol(f)
	v.evidence.Call = Site{Line: p.position(call).Line, Name: f.Name(), API: qualified(f), Type: types.TypeString(f.Signature(), func(pkg *types.Package) string { return pkg.Name() })}
	for i := 0; i < st.NumFields(); i++ {
		field := st.Field(i)
		if value := scalarZero(field.Type()); value != nil {
			v.fixed[field] = value
		}
	}
	for _, x := range lit.Elts {
		item, ok := x.(*ast.KeyValueExpr)
		if !ok {
			return nil
		}
		key, ok := item.Key.(*ast.Ident)
		if !ok {
			return nil
		}
		field, ok := p.Info.Uses[key].(*types.Var)
		if !ok || !field.IsField() {
			return nil
		}
		delete(v.fixed, field)
		if t := p.Info.Types[item.Value]; t.Value != nil && scalarZero(field.Type()) != nil {
			v.fixed[field] = t.Value
			continue
		}
		switch from := ast.Unparen(item.Value).(type) {
		case *ast.Ident:
		case *ast.SelectorExpr:
			owner, ok := ast.Unparen(from.X).(*ast.Ident)
			access := p.Info.Selections[from]
			if !ok || p.Info.Uses[owner] != recv || access == nil || len(access.Index()) != 1 || access.Kind() != types.FieldVal {
				return nil
			}
			if z := scalarZero(field.Type()); z != nil && !slices.ContainsFunc(params, func(a Parameter) bool { return a.Field == from.Sel.Name }) {
				v.fixed[field] = z
			}
		default:
			return nil
		}
	}
	return v
}

// ForwardSite is a source fact, not authority. Admission also requires a
// checked transitive projection with at least one observed granted call.
func (p *ProgramIndex) ForwardSite(root string, origin *ast.CompositeLit) (Site, bool) {
	if f := p.forward(root, origin, nil); f != nil {
		return f.evidence.Call, true
	}
	return Site{}, false
}

func (p *ProgramIndex) ProjectDelegation(root string, params []Parameter, initial *ast.CompositeLit, d Dialect) (*Code, error) {
	if !validSymbol(d.Stop) || !validSymbol(d.Catch) {
		return nil, errors.New("forwarding requires a local refusal boundary")
	}
	v := p.forward(root, initial, params)
	if v == nil {
		return nil, errors.New("no closed delegation")
	}
	code, _, err := p.project(root, params, initial, d, nil, v, nil)
	if err != nil {
		return nil, err
	}
	if len(code.body) < 2 || code.body[1].Name != v.evidence.Procedure || len(v.evidence.Refusals) > 32 {
		return nil, errors.New("invalid delegated call path")
	}
	for _, use := range code.ports {
		op := d.Calls[use.Operation]
		if op.Kind == "sdk" {
			if use.Via == root || op.Grant != use.Operation || !d.Grants[op.Grant] || !op.ReadOnly || use.Effect == "" {
				return nil, errors.New("delegation requires approved transitive reads")
			}
			v.evidence.Reads = append(v.evidence.Reads, use)
		}
	}
	if len(v.evidence.Reads) == 0 {
		return nil, errors.New("no authorized read on delegated path")
	}
	code.forward = &v.evidence
	return code, nil
}

func (f *specialization) value(p *projection, x ast.Expr) constant.Value {
	if e := p.Info.Types[x]; e.Value != nil {
		return e.Value
	}
	switch e := ast.Unparen(x).(type) {
	case *ast.SelectorExpr:
		id, ok := ast.Unparen(e.X).(*ast.Ident)
		if ok && p.Info.Uses[id] == p.receiver {
			return f.fixed[p.Info.Uses[e.Sel]]
		}
	case *ast.UnaryExpr:
		if e.Op == token.NOT {
			if v := f.value(p, e.X); v != nil && v.Kind() == constant.Bool {
				return constant.MakeBool(!constant.BoolVal(v))
			}
		}
	case *ast.BinaryExpr:
		l := f.value(p, e.X)
		if l == nil {
			return nil
		}
		if l.Kind() == constant.Bool && (e.Op == token.LAND && !constant.BoolVal(l) || e.Op == token.LOR && constant.BoolVal(l)) {
			return l
		}
		r := f.value(p, e.Y)
		if r == nil || r.Kind() != l.Kind() {
			return nil
		}
		switch e.Op {
		case token.LAND, token.LOR:
			if l.Kind() == constant.Bool {
				return r
			}
		case token.EQL, token.NEQ:
			return constant.MakeBool(constant.Compare(l, e.Op, r))
		}
	}
	return nil
}

func (f *specialization) excluded(p *projection, s ast.Stmt) bool {
	off := func(x ast.Expr) bool {
		v := f.value(p, x)
		return v != nil && v.Kind() == constant.Bool && !constant.BoolVal(v)
	}
	switch x := s.(type) {
	case *ast.IfStmt:
		return x.Init == nil && x.Else == nil && off(x.Cond)
	case *ast.SwitchStmt:
		if x.Init != nil || x.Tag != nil || len(x.Body.List) == 0 {
			return false
		}
		for _, branch := range x.Body.List {
			c := branch.(*ast.CaseClause)
			if len(c.List) == 0 || slices.ContainsFunc(c.List, func(x ast.Expr) bool { return !off(x) }) {
				return false
			}
		}
		return true
	}
	return false
}

// Record potential exclusions first. Uses inside an excluded body cease
// to keep an otherwise inert local declaration live. Recompute until no
// closure can be dropped. No call or effectful initializer is discarded.
func (f *specialization) plan(p *projection, fn *ast.FuncDecl) {
	if p.receiver == nil || p.inLibrary() {
		return
	}
	var decls []ast.Stmt
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if s, ok := n.(ast.Stmt); ok && f.excluded(p, s) {
			f.inactive[s] = true
			f.evidence.Refusals = append(f.evidence.Refusals, Refusal{p.fn, p.position(s).Line, hashNode(s)})
			return false
		}
		switch s := n.(type) {
		case *ast.AssignStmt:
			decls = append(decls, s)
		case *ast.DeclStmt:
			decls = append(decls, s)
		}
		return true
	})
	refs := func(uses map[types.Object]int, all ast.Node, n int) {
		for v := range ast.Preorder(all) {
			if id, ok := v.(*ast.Ident); ok {
				if obj := p.Info.Uses[id]; obj != nil {
					uses[obj] += n
				}
			}
		}
	}
	uses := map[types.Object]int{}
	refs(uses, fn.Body, 1)
	for s := range f.inactive {
		if s.Pos() < fn.Pos() || s.End() > fn.End() {
			continue
		}
		switch stmt := s.(type) {
		case *ast.IfStmt:
			refs(uses, stmt.Body, -1)
		case *ast.SwitchStmt:
			for _, b := range stmt.Body.List {
				for _, body := range b.(*ast.CaseClause).Body {
					refs(uses, body, -1)
				}
			}
		}
	}
	for _, decl := range slices.Backward(decls) {
		var key *ast.Ident
		switch s := decl.(type) {
		case *ast.DeclStmt:
			d, ok := s.Decl.(*ast.GenDecl)
			if !ok || d.Tok != token.VAR || len(d.Specs) != 1 {
				continue
			}
			def := d.Specs[0].(*ast.ValueSpec)
			if len(def.Values) != 0 || len(def.Names) != 1 {
				continue
			}
			key = def.Names[0]
		case *ast.AssignStmt:
			if s.Tok != token.DEFINE || len(s.Lhs) != 1 || len(s.Rhs) != 1 {
				continue
			}
			switch rhs := s.Rhs[0].(type) {
			case *ast.FuncLit:
			case *ast.CompositeLit:
				if len(rhs.Elts) != 0 {
					continue
				}
			default:
				continue
			}
			key, _ = s.Lhs[0].(*ast.Ident)
		}
		if key != nil && key.Name != "_" && p.Info.Defs[key] != nil && uses[p.Info.Defs[key]] == 0 {
			f.unused[decl] = true
			refs(uses, decl, -1)
		}
	}
}

func (p *projection) refuse(s ast.Stmt) term {
	p.code.catch = p.env.Catch
	stop := form("block", form("discard", form("invoke", ref("operation", p.env.Stop))))
	if branch, ok := s.(*ast.IfStmt); ok {
		return form("if", form("absent"), p.condition(branch), stop, form("absent"))
	}
	var result []term
	for _, stmt := range s.(*ast.SwitchStmt).Body.List {
		for _, condition := range stmt.(*ast.CaseClause).List {
			result = append(result, form("if", form("absent"), p.expr(condition), stop, form("absent")))
		}
	}
	return form("block", result...)
}

// A continuation flag must guard the first statement and be reset by
// the loop itself. The host bounds its own reads separately. Keep the
// original guard, including its break, and bound the body independently
// of the remote peer. Never turn a publication into a retry loop.
func (p *projection) repeat(s *ast.ForStmt) term {
	bad := func() term { return p.fail(s, "unbounded loop") }
	list := s.Body.List
	if p.forward == nil || len(list) < 2 || !validSymbol(p.env.Stop) || !validSymbol(p.env.Catch) {
		return bad()
	}
	first, ok := list[0].(*ast.IfStmt)
	if !ok || first.Init != nil || first.Else != nil || len(first.Body.List) != 1 {
		return bad()
	}
	stop, ok := first.Body.List[0].(*ast.BranchStmt)
	if !ok || stop.Tok != token.BREAK || stop.Label != nil {
		return bad()
	}
	test, ok := ast.Unparen(first.Cond).(*ast.UnaryExpr)
	if !ok || test.Op != token.NOT {
		return bad()
	}
	id, ok := ast.Unparen(test.X).(*ast.Ident)
	if !ok || !p.writable(id) || !types.Identical(p.Info.TypeOf(id), types.Typ[types.Bool]) {
		return bad()
	}
	reset, read := false, false
	for _, s := range list[1:] {
		if a, ok := s.(*ast.AssignStmt); ok && a.Tok == token.ASSIGN && len(a.Lhs) == 1 && len(a.Rhs) == 1 {
			if lhs, ok := a.Lhs[0].(*ast.Ident); ok && p.Info.Uses[lhs] == p.Info.Uses[id] {
				value := p.Info.Types[a.Rhs[0]].Value
				if value != nil && value.Kind() == constant.Bool && !constant.BoolVal(value) {
					reset = true
				}
			}
		}
		var denied ast.Node
		ast.Inspect(s, func(n ast.Node) bool {
			if denied != nil {
				return false
			}
			if stmt, ok := n.(ast.Stmt); ok && p.forward.inactive[stmt] {
				return false
			}
			switch n := n.(type) {
			case *ast.ForStmt, *ast.GoStmt, *ast.DeferStmt, *ast.FuncLit:
				denied = n
				return false
			case *ast.CallExpr:
				if f := p.target(n.Fun); f != nil {
					key := qualified(f)
					if f.Pkg() == p.Package {
						key = Symbol(f)
					}
					op, ok := p.env.Calls[key]
					if !ok || op.Kind != "pure" && !op.ReadOnly && op.Effect != "terminal.write" {
						denied = n
						return false
					}
					if op.Kind == "sdk" && op.ReadOnly && op.Grant == key {
						read = true
					}
				} else if ident, ok := n.Fun.(*ast.Ident); (!ok || !isBuiltin(p, ident)) && !p.Info.Types[n.Fun].IsType() {
					denied = n
					return false
				}
			}
			return true
		})
		if denied != nil {
			return p.fail(denied, "unapproved operation in continuation loop")
		}
	}
	if !reset || !read {
		return bad()
	}
	p.code.catch = p.env.Catch
	return ref("repeat", p.env.Stop, p.statement(first), p.block(list[1:]))
}

func isBuiltin(p *projection, id *ast.Ident) bool {
	_, ok := p.Info.Uses[id].(*types.Builtin)
	return ok
}

// DelegatedSite identifies the typed entry into an observed read. The
// entry itself is local. Each transitive SDK call must still be re-linked
// and authorized by the project on every measurement and emission.
func (a Assessment) DelegatedSite(root string) (Site, bool) {
	p := a.Proof
	if p == nil || p.Forward == nil || len(p.Procedures) < 2 || p.Procedures[0] != root || p.Procedures[1] != p.Forward.Procedure || len(p.Forward.Reads) == 0 || len(a.Observations) == 0 || a.Needs != "" {
		return Site{}, false
	}
	s := p.Forward.Call
	if s.Line <= 0 || s.Name == "" || s.Type == "" || !strings.HasSuffix(s.API, "."+p.Forward.Procedure) || !strings.HasSuffix(p.Forward.Procedure, "."+s.Name) || len(s.MethodValues) != 0 {
		return Site{}, false
	}
	for _, u := range p.Forward.Reads {
		if u.Operation == "" || u.Effect == "" || u.Line <= 0 || !slices.Contains(p.Procedures[1:], u.Via) || !slices.Contains(p.Uses, u) {
			return Site{}, false
		}
	}
	if a.CheckObservations(a.Observations) != nil {
		return Site{}, false
	}
	return s, true
}

// ProjectedSite is the exact source anchor of a checked local projection.
// The authority for a host site always comes from the project grants.
func (a Assessment) ProjectedSite(root string, s Site) bool {
	if a.Proof == nil || len(a.Proof.Procedures) == 0 || a.Proof.Procedures[0] != root {
		return false
	}
	if a.OutputSite(s) {
		return true
	}
	v, ok := a.DelegatedSite(root)
	return ok && s.API == v.API && s.Name == v.Name && s.Line == v.Line && s.Type == v.Type && len(s.MethodValues) == 0
}

func (a Assessment) SupportsProjection(api, sig string) bool {
	if a.SupportsDisplay(api, sig) {
		return true
	}
	if a.Proof == nil || len(a.Proof.Procedures) == 0 {
		return false
	}
	s, ok := a.DelegatedSite(a.Proof.Procedures[0])
	return ok && s.API == api && s.Type == sig
}
