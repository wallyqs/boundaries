package extensionir

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
)

// CallbackBranch retains the original expression. A caller with a type
// index must also confirm the callback's exact grant and field identity.
type CallbackBranch struct {
	Predicate
	Expression ast.Expr
	FieldNode  *ast.SelectorExpr
	Argument   *ast.Ident
	Handler    *ast.FuncLit
}

// CallbackBranches is shared by the source linker, probe anchoring and
// independent probe builder. Only direct string comparisons on the sole
// argument of a callback are replayable. Never evaluate the callback body.
func CallbackBranches(fs *token.FileSet, fn *ast.FuncDecl) []CallbackBranch {
	if fn == nil || fn.Recv == nil || len(fn.Recv.List) != 1 || fn.Body == nil {
		return nil
	}
	rt := fn.Recv.List[0].Type
	if ptr, ok := rt.(*ast.StarExpr); ok {
		rt = ptr.X
	}
	owner, ok := rt.(*ast.Ident)
	if !ok {
		return nil
	}
	var out []CallbackBranch
	for n := range ast.Preorder(fn.Body) {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 2 {
			continue
		}
		lit, ok := call.Args[1].(*ast.FuncLit)
		if !ok || lit.Type.Results != nil || len(lit.Type.Params.List) != 1 || len(lit.Type.Params.List[0].Names) != 1 {
			continue
		}
		param := lit.Type.Params.List[0].Names[0]
		if param.Name == "_" || param.Name == "strings" {
			continue
		}
		for _, stmt := range lit.Body.List {
			sw, ok := stmt.(*ast.SwitchStmt)
			if !ok || sw.Init != nil || sw.Tag != nil {
				continue
			}
			for _, cc := range sw.Body.List {
				clause, ok := cc.(*ast.CaseClause)
				if !ok || len(clause.List) != 1 {
					continue
				}
				expr := clause.List[0]
				var left, right ast.Expr
				var cmp string
				switch value := ast.Unparen(expr).(type) {
				case *ast.BinaryExpr:
					if value.Op != token.EQL && value.Op != token.NEQ {
						continue
					}
					left, right, cmp = value.X, value.Y, value.Op.String()
				case *ast.CallExpr:
					name, ok := value.Fun.(*ast.SelectorExpr)
					if !ok || name.Sel.Name != "HasPrefix" || len(value.Args) != 2 || value.Ellipsis.IsValid() {
						continue
					}
					id, ok := name.X.(*ast.Ident)
					if !ok || id.Name != "strings" || id.Obj != nil {
						continue
					}
					left, right, cmp = value.Args[0], value.Args[1], "starts_with"
				default:
					continue
				}
				field, ok := ast.Unparen(left).(*ast.SelectorExpr)
				if !ok || !token.IsExported(field.Sel.Name) {
					continue
				}
				id, ok := field.X.(*ast.Ident)
				if !ok || id.Name != param.Name || id.Obj != param.Obj {
					continue
				}
				literal, ok := ast.Unparen(right).(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					continue
				}
				text, err := strconv.Unquote(literal.Value)
				if err != nil || len(text) > 96 || cmp == "starts_with" && text == "" {
					continue
				}
				pos := fs.PositionFor(expr.Pos(), false)
				v := Predicate{Symbol: fmt.Sprintf("%s.%s.condition.branch%d", owner.Name, fn.Name.Name, pos.Line), File: pos.Filename, Line: pos.Line, Field: field.Sel.Name, Type: "string", Compare: cmp, Value: text, Callback: true}
				out = append(out, CallbackBranch{v, expr, field, param, lit})
			}
		}
	}
	return out
}

func (p *projection) registerBranches(call *ast.CallExpr) {
	if p.env.Decision == nil {
		return
	}
	for _, b := range CallbackBranches(p.Tokens, p.Functions[p.fn]) {
		if b.Handler != call.Args[1] {
			continue
		}
		pick := p.Info.Selections[b.FieldNode]
		if pick == nil || pick.Kind() != types.FieldVal || len(pick.Index()) != 1 || p.Info.Defs[b.Argument] == nil ||
			p.Info.Uses[b.FieldNode.X.(*ast.Ident)] != p.Info.Defs[b.Argument] || !types.Identical(pick.Type(), types.Typ[types.String]) {
			continue
		}
		if c, ok := ast.Unparen(b.Expression).(*ast.CallExpr); ok && qualified(p.target(c.Fun)) != "strings.HasPrefix" {
			continue
		}
		if p.events == nil {
			p.events = map[ast.Expr]CallbackBranch{}
		}
		p.events[b.Expression] = b
	}
}
