package extensionir

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

func (p *projection) block(list []ast.Stmt) term {
	var code []term
	for _, s := range list {
		code = append(code, p.statement(s))
		if p.err != nil {
			break
		}
	}
	return form("block", code...)
}
func (p *projection) expressionList(in []ast.Expr) term {
	var out []term
	for _, e := range in {
		out = append(out, p.expr(e))
	}
	return form("values", out...)
}

func (p *projection) statement(n ast.Stmt) term {
	if n == nil {
		return form("absent")
	}
	if !p.count(n) {
		return term{}
	}
	if p.forward != nil {
		if p.forward.unused[n] {
			return form("absent")
		}
		if p.forward.inactive[n] {
			return p.refuse(n)
		}
	}
	switch s := n.(type) {
	case *ast.BlockStmt:
		return p.block(s.List)
	case *ast.EmptyStmt:
		return form("absent")
	case *ast.ExprStmt:
		if c, ok := s.X.(*ast.CallExpr); ok {
			if f := p.target(c.Fun); f != nil {
				if op := p.env.Calls[qualified(f)]; op.Learned != nil && op.Abort {
					return p.diagnostic(c, op)
				}
			}
		}
		return form("discard", p.expr(s.X))
	case *ast.ReturnStmt:
		return form("return", p.expressionList(s.Results))
	case *ast.DeferStmt:
		return form("defer", p.call(s.Call))
	case *ast.BranchStmt:
		if s.Label == nil && (s.Tok == token.BREAK || s.Tok == token.CONTINUE) {
			return form(s.Tok.String())
		}
	case *ast.IncDecStmt:
		if !p.writable(s.X) {
			return p.fail(n, "unowned counter")
		}
		return ref("count", s.Tok.String(), p.expr(s.X))
	case *ast.DeclStmt:
		decl, ok := s.Decl.(*ast.GenDecl)
		if !ok {
			return p.fail(n, "untyped declaration")
		}
		// Constants and record declarations are materialized by the symbol
		// and type tables at each actual use, even in a grouped declaration.
		if decl.Tok == token.CONST || decl.Tok == token.TYPE {
			return form("absent")
		}
		if decl.Tok != token.VAR {
			return p.fail(n, "unsupported local declaration")
		}
		var list []term
		for _, spec := range decl.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok || len(value.Names) == 0 {
				return p.fail(n, "expected local bindings")
			}
			if len(value.Names) > 1 && len(value.Values) > 0 {
				return p.fail(n, "ambiguous grouped initializer")
			}
			for _, name := range value.Names {
				v, ok := p.Info.Defs[name].(*types.Var)
				if !ok {
					return p.fail(n, "missing local variable")
				}
				list = append(list, form("declare", p.parameter(n, v), p.expressionList(value.Values)))
			}
		}
		return form("sequence", list...)
	case *ast.AssignStmt:
		bitwise := p.numericOnly && (s.Tok == token.AND_ASSIGN || s.Tok == token.OR_ASSIGN || s.Tok == token.AND_NOT_ASSIGN || s.Tok == token.XOR_ASSIGN)
		if !bitwise && !slices.Contains([]token.Token{token.DEFINE, token.ASSIGN, token.ADD_ASSIGN, token.SUB_ASSIGN, token.MUL_ASSIGN, token.QUO_ASSIGN}, s.Tok) {
			return p.fail(n, "unapproved assignment")
		}
		for _, x := range s.Lhs {
			if !p.writable(x) {
				return p.fail(x, "unowned assignment")
			}
		}
		// Only a single-assignment lexical function literal or a trusted
		// formatter can be used indirectly. Neither can be rebound or
		// passed by address.
		if s.Tok == token.DEFINE && len(s.Lhs) == 1 && len(s.Rhs) == 1 {
			if id, ok := s.Lhs[0].(*ast.Ident); ok {
				_, closed := s.Rhs[0].(*ast.FuncLit)
				if call, ok := s.Rhs[0].(*ast.CallExpr); ok {
					if f := p.target(call.Fun); f != nil && f.Pkg() != p.Package {
						op, err := p.env.operation(qualified(f))
						_, function := p.Info.TypeOf(call).(*types.Signature)
						closed = err == nil && op.Kind == "pure" && op.Callable && function
					}
				}
				if closed && p.Info.Defs[id] != nil {
					p.indirect[p.Info.Defs[id]] = true
				}
			}
		}
		return ref("assign", s.Tok.String(), p.expressionList(s.Lhs), p.expressionList(s.Rhs))
	case *ast.IfStmt:
		if p.inactive[s] {
			p.code.inactive = append(p.code.inactive, Refusal{p.fn, p.position(s).Line, hashNode(s)})
			return p.refuse(s)
		}
		if guard, ok := p.excludeRead(s); ok {
			return guard
		}
		return form("if", p.statement(s.Init), p.condition(s), p.statement(s.Body), p.statement(s.Else))
	case *ast.RangeStmt:
		if s.Tok != token.DEFINE && s.Tok != token.ILLEGAL {
			return p.fail(s, "range needs local variables")
		}
		switch p.Info.TypeOf(s.X).Underlying().(type) {
		case *types.Slice, *types.Map, *types.Array:
		case *types.Chan:
			return p.periodic(s)
		default:
			return p.fail(s, "range needs a finite collection")
		}
		return form("range", p.expr(s.Key), p.expr(s.Value), p.expr(s.X), p.statement(s.Body))
	case *ast.SwitchStmt:
		cases := []term{p.statement(s.Init), p.expr(s.Tag)}
		for _, v := range s.Body.List {
			c, ok := v.(*ast.CaseClause)
			if !ok {
				return p.fail(v, "expected a case")
			}
			cases = append(cases, form("case", p.expressionList(c.List), p.block(c.Body)))
		}
		return form("switch", cases...)
	case *ast.ForStmt:
		// A service loop needs a checked cancellation path. Arbitrary loops,
		// go statements, channel writes and dynamic dispatch remain unsupported.
		if s.Init != nil || s.Cond != nil || s.Post != nil {
			return p.counted(s)
		}
		if len(s.Body.List) != 1 {
			return p.repeat(s)
		}
		sel, ok := s.Body.List[0].(*ast.SelectStmt)
		if !ok {
			return p.fail(s, "expected a cancellable event loop")
		}
		return p.wait(sel)
	}
	return p.fail(n, fmt.Sprintf("unresolved statement %T", n))
}

func (p *projection) writable(n ast.Expr) bool {
	switch v := ast.Unparen(n).(type) {
	case *ast.Ident:
		if v.Name == "_" {
			return true
		}
		obj, ok := p.Info.ObjectOf(v).(*types.Var)
		return ok && !p.indirect[obj] && (obj.Pkg() == nil || obj.Parent() != obj.Pkg().Scope())
	case *ast.SelectorExpr:
		return p.writable(v.X)
	case *ast.IndexExpr:
		return p.writable(v.X)
	}
	return false
}

func (p *projection) wait(s *ast.SelectStmt) term {
	if len(s.Body.List) < 2 || len(s.Body.List) > 8 {
		return p.fail(s, "need a bounded set of receive arms")
	}
	var cases []term
	cancel := false
	for _, clause := range s.Body.List {
		item, ok := clause.(*ast.CommClause)
		if !ok {
			return p.fail(s, "invalid receive arm")
		}
		comm, ok := item.Comm.(*ast.ExprStmt)
		if !ok {
			return p.fail(s, "unsupported communication")
		}
		recv, ok := comm.X.(*ast.UnaryExpr)
		if !ok || recv.Op != token.ARROW {
			return p.fail(s, "unsupported send")
		}
		switch e := recv.X.(type) {
		case *ast.CallExpr:
			if qualified(p.target(e.Fun)) != "context.Context.Done" || len(item.Body) == 0 {
				return p.fail(e, "unverified cancellation")
			}
			if _, ok := item.Body[len(item.Body)-1].(*ast.ReturnStmt); !ok {
				return p.fail(e, "cancellation does not exit")
			}
			cancel = true
		case *ast.SelectorExpr:
			if e.Sel.Name != "C" || types.TypeString(p.Info.TypeOf(e.X), nil) != "*time.Ticker" {
				return p.fail(e, "unapproved event stream")
			}
		default:
			return p.fail(recv, "unknown receive port")
		}
		cases = append(cases, form("on", p.expr(recv), p.block(item.Body)))
	}
	if !cancel {
		return p.fail(s, "missing cancellation exit")
	}
	return form("wait", cases...)
}
