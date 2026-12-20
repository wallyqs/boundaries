package extensionir

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

// DecisionLimit bounds a complete learned program at projection, probe
// preparation and runtime linking.
const DecisionLimit = 32

// Predicate describes a scalar branch, not its result. The evaluator
// compiles the pinned expression separately. Only values flowing through
// the named receiver at the original branch site may feed its IR call.
type Predicate struct {
	Callback bool   `json:"callback,omitempty"`
	Symbol   string `json:"symbol"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Field    string `json:"field"`
	Type     string `json:"type"`
	Compare  string `json:"compare"`
	Value    string `json:"literal,omitempty"`
}

// BranchExpression is shared with the measurement tool. No call, pointer
// traversal, index or user-supplied expression is accepted here.
func BranchExpression(fs *token.FileSet, fn *ast.FuncDecl, stmt *ast.IfStmt) (Predicate, *ast.SelectorExpr) {
	var none Predicate
	if stmt.Init != nil || fn.Recv == nil || len(fn.Recv.List) != 1 || len(fn.Recv.List[0].Names) != 1 {
		return none, nil
	}
	recv := fn.Recv.List[0]
	rt := recv.Type
	if ptr, ok := rt.(*ast.StarExpr); ok {
		rt = ptr.X
	}
	typ, ok := rt.(*ast.Ident)
	if !ok {
		return none, nil
	}
	site := fs.PositionFor(stmt.Pos(), false)
	id := fmt.Sprintf("%s.%s.condition.branch%d", typ.Name, fn.Name.Name, site.Line)
	v := Predicate{Symbol: id, File: site.Filename, Line: site.Line, Compare: "bool"}
	x := ast.Unparen(stmt.Cond)
	switch e := x.(type) {
	case *ast.UnaryExpr:
		if e.Op != token.NOT {
			return none, nil
		}
		x = ast.Unparen(e.X)
		v.Compare = e.Op.String()
	case *ast.BinaryExpr:
		lit, ok := ast.Unparen(e.Y).(*ast.BasicLit)
		if !ok {
			return none, nil
		}
		switch lit.Kind {
		case token.INT:
			switch e.Op {
			case token.LEQ, token.LSS, token.GEQ, token.GTR, token.EQL, token.NEQ:
			default:
				return none, nil
			}
			n, err := strconv.ParseInt(lit.Value, 10, 31)
			if err != nil || strconv.FormatInt(n, 10) != lit.Value {
				return none, nil
			}
			v.Value = lit.Value
			v.Type = "int"
		case token.STRING:
			if e.Op != token.EQL && e.Op != token.NEQ {
				return none, nil
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || len(s) > 96 {
				return none, nil
			}
			v.Value = s
			v.Type = "string"
		default:
			return none, nil
		}
		x = ast.Unparen(e.X)
		v.Compare = e.Op.String()
	}
	if v.Type == "" {
		v.Type = "bool"
	}
	field, ok := x.(*ast.SelectorExpr)
	if !ok {
		return none, nil
	}
	obj, ok := ast.Unparen(field.X).(*ast.Ident)
	if !ok || obj.Name != recv.Names[0].Name || obj.Obj != recv.Names[0].Obj {
		return none, nil
	}
	v.Field = field.Sel.Name
	return v, field
}

func (p *projection) condition(s *ast.IfStmt) term {
	if p.env.Decision == nil || p.receiver == nil {
		return p.expr(s.Cond)
	}
	v, field := BranchExpression(p.Tokens, p.Functions[p.fn], s)
	if field == nil {
		return p.expr(s.Cond)
	}
	return p.measure(s, v, field)
}

func (p *projection) measure(s *ast.IfStmt, v Predicate, field *ast.SelectorExpr) term {
	sel := p.Info.Selections[field]
	if sel == nil || len(sel.Index()) != 1 || sel.Kind() != types.FieldVal || p.Info.ObjectOf(ast.Unparen(field.X).(*ast.Ident)) != p.receiver || types.TypeString(sel.Type(), nil) != v.Type {
		return p.expr(s.Cond)
	}
	return p.scalarDecision(s, v, field)
}
func (p *projection) scalarDecision(s ast.Node, v Predicate, field *ast.SelectorExpr) term {
	target := p.env.Decision(v.Symbol)
	if !validSymbol(target) || !strings.Contains(target, ".") {
		return p.fail(s, "invalid decision binding")
	}
	if len(p.code.decisions) >= DecisionLimit {
		return p.fail(s, "too many branch decisions")
	}
	for _, other := range p.code.decisions {
		if other.Symbol == v.Symbol {
			return p.fail(s, "ambiguous decision site")
		}
	}
	p.code.decisions = append(p.code.decisions, v)
	input := p.expr(field)
	if v.Type == "int" {
		input = form("convert", ref("type", "int64"), input)
	}
	return ref("decision", target, input, ref("source", v.Symbol))
}

// Branches returns the call order in the emitted declaration (helpers,
// then the entry point). Execution order is still the source control flow.
func (c *Code) Branches() []Predicate {
	bySymbol := map[string]Predicate{}
	for _, v := range c.decisions {
		bySymbol[v.Symbol] = v
	}
	var result []Predicate
	var visit func(term)
	visit = func(n term) {
		if n.Op == "decision" {
			result = append(result, bySymbol[n.Args[1].Name])
		}
		for _, a := range n.Args {
			visit(a)
		}
	}
	for i := 1; i < len(c.body); i++ {
		visit(c.body[i].Body)
	}
	if len(c.body) > 0 {
		visit(c.body[0].Body)
	}
	return result
}

// Partition places observations on both sides of the branch. The
// separation here is for development replay only. The acceptance judge
// selects its own additional cases, outside the worker.
func (v Predicate) Partition(replay bool) []any {
	switch v.Type {
	case "bool":
		if !replay {
			return []any{false, true}
		}
	case "int":
		n, err := strconv.ParseInt(v.Value, 10, 31)
		if err != nil {
			return nil
		}
		if replay {
			return []any{n - 2, n + 2, int64(-1 << 32), int64(1 << 32)}
		}
		return []any{n - 1, n, n + 1}
	case "string":
		if v.Compare == "starts_with" {
			if v.Value == "" {
				return nil
			}
			if replay {
				return []any{"Ω" + v.Value, v.Value + "\x00", v.Value + "\n", v.Value + "x.y.z"}
			}
			return []any{"", v.Value, v.Value + " value", "@" + v.Value}
		}
		if replay {
			return []any{v.Value + "\x00", "Ω" + v.Value, v.Value + "\n"}
		}
		return []any{v.Value, v.Value + " ", "@" + v.Value}
	}
	return nil
}
