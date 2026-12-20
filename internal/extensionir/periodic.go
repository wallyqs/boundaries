package extensionir

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"time"
)

// ProcessTicker distinguishes a process that relies on SIGINT from a
// program which explicitly registers and closes a cancellation context.
const ProcessTicker = "time.ticker"

// A process owned ticker is distinct from a cooperative context loop.
// Preserve the source's interrupt disposition. The host must separately
// observe a real interrupt, the exit signal and release of all resources.
func (p *projection) periodic(s *ast.RangeStmt) term {
	bad := func() term { return p.fail(s, "need a checked process ticker with bounded display state") }
	if !p.env.ProcessTicks || p.calls[p.fn] != 1 || s.Key != nil || s.Value != nil || p.err != nil {
		return bad()
	}
	sel, ok := s.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "C" || types.TypeString(p.Info.TypeOf(sel.X), nil) != "*time.Ticker" {
		return bad()
	}
	name, ok := sel.X.(*ast.Ident)
	if !ok {
		return bad()
	}
	obj := p.Info.Uses[name]
	body := p.Functions[p.fn].Body.List
	if len(body) < 3 || body[len(body)-2] != s {
		return bad()
	}
	ret, ok := body[len(body)-1].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 || !p.Info.Types[ret.Results[0]].IsNil() {
		return bad()
	}
	var ticker *ast.CallExpr
	for _, stmt := range body[:len(body)-2] {
		a, ok := stmt.(*ast.AssignStmt)
		if !ok || a.Tok != token.DEFINE || len(a.Lhs) != 1 || len(a.Rhs) != 1 {
			continue
		}
		id, ok := a.Lhs[0].(*ast.Ident)
		if ok && p.Info.Defs[id] == obj {
			ticker, _ = a.Rhs[0].(*ast.CallExpr)
		}
	}
	if ticker == nil || qualified(p.target(ticker.Fun)) != "time.NewTicker" || len(ticker.Args) != 1 {
		return bad()
	}
	for id, v := range p.Info.Uses {
		if v == obj && id != name {
			return bad()
		}
	}
	value := p.Info.Types[ticker.Args[0]].Value
	if value == nil || value.Kind() != constant.Int {
		return bad()
	}
	delay, ok := constant.Int64Val(value)
	if !ok || delay < int64(250*time.Millisecond) || delay > int64(2*time.Second) || !p.boundedDisplay(s, body[:len(body)-2]) {
		return bad()
	}
	at := p.position(ticker)
	var owner *Use
	for i := range p.code.ports {
		u := &p.code.ports[i]
		if u.Operation == "time.NewTicker" {
			if owner != nil || u.Via != p.fn || u.Line != at.Line || u.File != at.Filename || u.Effect == "" {
				return bad()
			}
			owner = u
		}
	}
	if owner == nil {
		return bad()
	}
	owner.TickNanos = delay
	owner.Effect = ProcessTicker
	return form("range", form("absent"), form("absent"), p.expr(s.X), p.statement(s.Body))
}

// Persistent slices may grow only by one element after a matching trim.
// The size check, reslice and append must act on the same object in a
// single block. A plausible bound on a different row history is useless.
func (p *ProgramIndex) boundedDisplay(loop *ast.RangeStmt, prior []ast.Stmt) bool {
	// Histories start empty and are never handed to an earlier statement.
	histories := map[types.Object]bool{}
	for _, s := range prior {
		for node := range ast.Preorder(s) {
			if id, ok := node.(*ast.Ident); ok {
				delete(histories, p.Info.Uses[id])
			}
		}
		if a, ok := s.(*ast.AssignStmt); ok && a.Tok == token.DEFINE && len(a.Lhs) == 1 && len(a.Rhs) == 1 {
			id, ok := a.Lhs[0].(*ast.Ident)
			lit, literal := a.Rhs[0].(*ast.CompositeLit)
			if ok && literal && len(lit.Elts) == 0 && p.Info.Defs[id] != nil {
				histories[p.Info.Defs[id]] = true
			}
		}
	}
	allow := map[*ast.AssignStmt]bool{}
	for n := range ast.Preorder(loop.Body) {
		switch x := n.(type) {
		case *ast.BlockStmt:
			for i, s := range x.List {
				if i == 0 {
					continue
				}
				guard, ok := x.List[i-1].(*ast.IfStmt)
				add, ok2 := s.(*ast.AssignStmt)
				if ok && ok2 && p.rollingWindow(loop, guard, add, histories) {
					allow[guard.Body.List[0].(*ast.AssignStmt)], allow[add] = true, true
				}
			}
		case *ast.AssignStmt:
			if !allow[x] {
				for _, v := range x.Lhs {
					id, ok := v.(*ast.Ident)
					if !ok || id.Name != "_" && (p.Info.ObjectOf(id) == nil || p.Info.ObjectOf(id).Pos() < loop.Pos()) {
						return false
					}
				}
			}
		case *ast.UnaryExpr:
			if x.Op == token.AND || x.Op == token.ARROW {
				return false
			}
		case *ast.DeferStmt, *ast.GoStmt, *ast.ForStmt, *ast.SendStmt, *ast.SelectStmt, *ast.IncDecStmt, *ast.FuncLit:
			return false
		}
	}
	return true
}

func (p *ProgramIndex) rollingWindow(loop *ast.RangeStmt, guard *ast.IfStmt, add *ast.AssignStmt, histories map[types.Object]bool) bool {
	if guard.Init != nil || guard.Else != nil || len(guard.Body.List) != 1 || add.Tok != token.ASSIGN || len(add.Lhs) != 1 || len(add.Rhs) != 1 {
		return false
	}
	id, ok := add.Lhs[0].(*ast.Ident)
	if !ok || !histories[p.Info.Uses[id]] {
		return false
	}
	same := func(e ast.Expr) bool { v, ok := e.(*ast.Ident); return ok && p.Info.Uses[v] == p.Info.Uses[id] }
	builtin := func(e ast.Expr, key string, count int) bool {
		c, ok := e.(*ast.CallExpr)
		if !ok || c.Ellipsis.IsValid() || len(c.Args) != count || !same(c.Args[0]) {
			return false
		}
		fn, ok := c.Fun.(*ast.Ident)
		return ok && p.Info.Uses[fn] == types.Universe.Lookup(key)
	}
	test, ok := guard.Cond.(*ast.BinaryExpr)
	if !ok || test.Op != token.GTR || !builtin(test.X, "len", 1) || !builtin(add.Rhs[0], "append", 2) {
		return false
	}
	// A retained row must be fresh. Holding a reference to any prior
	// window can keep its backing storage alive indefinitely.
	row, ok := add.Rhs[0].(*ast.CallExpr).Args[1].(*ast.CompositeLit)
	if !ok || len(row.Elts) > 64 {
		return false
	}
	for _, elt := range row.Elts {
		t := p.Info.TypeOf(elt)
		if t == nil {
			return false
		}
		if _, scalar := t.Underlying().(*types.Basic); !scalar {
			return false
		}
	}
	for node := range ast.Preorder(row) {
		if ref, ok := node.(*ast.Ident); ok {
			obj := p.Info.Uses[ref]
			if histories[obj] || obj != nil && obj.Pos() >= loop.Pos() && obj.Pos() < loop.End() {
				// A tick-local alias or a rendering of an earlier window
				// could keep growing even when the row count is bounded.
				return false
			}
		}
	}
	bounded := func(e ast.Expr, max int64) bool {
		if e == nil {
			return false
		}
		c := p.Info.Types[e].Value
		if c == nil || c.Kind() != constant.Int {
			return false
		}
		v, ok := constant.Int64Val(c)
		return ok && v > 0 && v <= max
	}
	if !bounded(test.Y, 64) {
		return false
	}
	trim, ok := guard.Body.List[0].(*ast.AssignStmt)
	if !ok || trim.Tok != token.ASSIGN || len(trim.Lhs) != 1 || len(trim.Rhs) != 1 || !same(trim.Lhs[0]) {
		return false
	}
	slice, ok := trim.Rhs[0].(*ast.SliceExpr)
	return ok && same(slice.X) && bounded(slice.Low, 1) && slice.High == nil && !slice.Slice3
}
