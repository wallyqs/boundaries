package provenance

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"strconv"

	"github.com/wallyqs/boundaries.dev/backend"
)

// Match in the parsed syntax, independently of source whitespace, comments
// and user-controlled text. This is intentionally narrower than a search
// for a count identifier somewhere inside a predicate.
func sameStatements(actual []ast.Stmt, want string) bool {
	f, err := parser.ParseFile(token.NewFileSet(), "", "package p;func f(){"+want+"\n}", parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	var x, y bytes.Buffer
	return format.Node(&x, token.NewFileSet(), &ast.BlockStmt{List: actual}) == nil && format.Node(&y, token.NewFileSet(), f.Decls[0].(*ast.FuncDecl).Body) == nil && x.String() == y.String()
}

func exactFilter(g *ast.IfStmt, count string) bool {
	return token.IsIdentifier(count) && sameStatements(g.Body.List, fmt.Sprintf(`
    filtered:=rows[:0]
    for _,row:=range rows{if row.Data!=nil&&row.Data.%s!=0{filtered=append(filtered,row)}}
    rows=filtered`, count))
}

// Require one unconditional projection per actual query row. The query,
// row paths, delegation literal and sink must all agree with the offer.
func checkRowDecision(fs *token.FileSet, h shellHandler, site goSite, checks negativeChecks) (token.Pos, error) {
	fail := func() (token.Pos, error) {
		return token.NoPos, fmt.Errorf("missing direct projection of %s results into the JSON document", h.rows.Method)
	}
	p := h.rows
	if p.Flow != nil {
		return checkDriverCall(fs, h, site, checks)
	}
	if p.Table != nil {
		return checkTableDecision(fs, h, site, checks)
	}
	if p.Pages != nil {
		return checkPageDecision(fs, h, site, checks)
	}
	if p.Reply != nil {
		return checkReplyDecision(fs, h, site, checks)
	}
	body := site.body
	for i, stmt := range body.List {
		loop, ok := stmt.(*ast.RangeStmt)
		if !ok || i < 3 || i+1 >= len(body.List) || loop.Tok != token.DEFINE || nameOf(loop.Key) != "_" || nameOf(loop.Value) != "row" || nameOf(loop.X) != "rows" || len(loop.Body.List) < 2 {
			continue
		}
		query, ok := body.List[i-3].(*ast.AssignStmt)
		if !ok || query.Tok != token.DEFINE || len(query.Lhs) != 2 || nameOf(query.Lhs[0]) != "rows" || nameOf(query.Lhs[1]) != "err" || len(query.Rhs) != 1 || !sameStatements(body.List[i-2:i-1], "if err!=nil{return err}") {
			return fail()
		}
		read, ok := query.Rhs[0].(*ast.CallExpr)
		if !ok {
			return fail()
		}
		method := readMethod(read, p.Method)
		if method == nil {
			return fail()
		}
		assign, ok := loop.Body.List[0].(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || nameOf(assign.Lhs[0]) != "decision" || len(assign.Rhs) != 1 {
			return fail()
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return fail()
		}
		record, ok := call.Args[0].(*ast.CompositeLit)
		if !ok || len(record.Elts) != len(p.Projection.Inputs) {
			return fail()
		}
		inputs := map[string]ast.Expr{}
		for _, x := range record.Elts {
			f, ok := x.(*ast.KeyValueExpr)
			if !ok || inputs[nameOf(f.Key)] != nil {
				return fail()
			}
			inputs[nameOf(f.Key)] = f.Value
		}
		for key := range p.Projection.Inputs {
			v := inputs[backend.Backends["go"].Binding(key, true)]
			if p.Choice == nil {
				if v == nil {
					return fail()
				}
				if key == "all" {
					ptr, ok := v.(*ast.StarExpr)
					if !ok || site.flags[nameOf(ptr.X)] != "all" {
						return fail()
					}
					continue
				}
				expr := map[string]string{"name": "row.Stream.Name", "target": "int64(*arg0)", "parent": "int64(row.Stream.APILevel)", "child": "int64(row.Consumer.APILevel)"}[key]
				if expr == "" || !sameStatements([]ast.Stmt{&ast.ExprStmt{X: v}}, expr) {
					return fail()
				}
				continue
			}
			if key == "choice" {
				if nameOf(v) != strconv.FormatBool(*p.Choice) {
					return fail()
				}
			} else if nameOf(v) != "row."+p.Paths[key] {
				return fail()
			}
		}
		if !sameStatements(body.List[i+1:i+2], `data,err:=json.MarshalIndent(document,"","  ")`) {
			return fail()
		}
		if p.Choice == nil {
			if !sameStatements(body.List[i-1:i], "document:=assetDocument{}") || !sameStatements(loop.Body.List[1:], `
                if row.First&&decision.Include{document.Streams=append(document.Streams,row.Stream)}
                if row.HasChild&&decision.IncludeChild{
                    row.Consumer.Stream=decision.Display
                    document.Consumers=append(document.Consumers,row.Consumer)
                }`) {
				return fail()
			}
		} else if !sameStatements(body.List[i-1:i], "document:=map[string]float64{}") || !sameStatements(loop.Body.List[1:], "document[row."+p.Paths["key"]+"]=decision.Value") {
			return fail()
		}
		checks.add("swap-row-method", h.id, fs.PositionFor(method.Pos(), false).Offset, fs.PositionFor(method.End(), false).Offset, "OtherRead")
		where := loop.Body.List[1]
		checks.add("bypass-row-decision", h.id, fs.PositionFor(where.Pos(), false).Offset, fs.PositionFor(where.End(), false).Offset, "_ = decision")
		return call.Pos(), nil
	}
	return fail()
}

// Verify the exact query supplied to the SDK, including the user input
// and the host filter. Never substitute an unfiltered request.
func replyOptions(read *ast.CallExpr, h shellHandler, site goSite) bool {
	if len(read.Args) != 5 || nameOf(read.Args[0]) != "nc" || nameOf(read.Args[1]) != "wait" || stringLiteral(read.Args[2]) == "" {
		return false
	}
	method, ok := read.Args[3].(*ast.SelectorExpr)
	if !ok || readMethod(read, h.rows.Method) != method.Sel {
		return false
	}
	lit, ok := read.Args[4].(*ast.CompositeLit)
	if !ok {
		return false
	}
	opt, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || nameOf(opt.X) != "server" || !opt.Sel.IsExported() {
		return false
	}
	path := h.rows.Reply
	if !token.IsIdentifier(path.Nested) || !token.IsIdentifier(path.Field) || !ast.IsExported(path.Nested) || !ast.IsExported(path.Field) {
		return false
	}
	for key, flag := range site.flags {
		if flag != path.Filter || !token.IsIdentifier(key) {
			continue
		}
		want := fmt.Sprintf("_=server.%s{%s:server.%s{%s:*arg0},EventFilterOptions:server.EventFilterOptions{Name:*%s,ExactMatch:true}}", opt.Sel.Name, path.Nested, path.Nested, path.Field, key)
		return sameStatements([]ast.Stmt{&ast.AssignStmt{Lhs: []ast.Expr{ast.NewIdent("_")}, Tok: token.ASSIGN, Rhs: []ast.Expr{lit}}}, want)
	}
	return false
}

// A single-reply handler uses one decision even when the source returns
// no rows. Require the exact observed fields, failure and terminal path.
func checkReplyDecision(fs *token.FileSet, h shellHandler, site goSite, checks negativeChecks) (token.Pos, error) {
	p := h.rows
	field := p.Reply.Value
	invalid := fmt.Errorf("missing first reply decision or result for %s", p.Method)
	if !ast.IsExported(field) || !token.IsIdentifier(field) {
		return token.NoPos, invalid
	}
	b := site.body.List
	for i, stmt := range b {
		query, ok := stmt.(*ast.AssignStmt)
		if !ok || query.Tok != token.DEFINE || len(query.Lhs) != 3 || len(query.Rhs) != 1 || nameOf(query.Lhs[0]) != "row" || nameOf(query.Lhs[1]) != "empty" || nameOf(query.Lhs[2]) != "err" || i+4 >= len(b) {
			continue
		}
		read, ok := query.Rhs[0].(*ast.CallExpr)
		if !ok || !replyOptions(read, h, site) || !sameStatements(b[i+1:i+2], "if err!=nil{return err}") {
			return token.NoPos, invalid
		}
		method := readMethod(read, p.Method)
		assign, ok := b[i+2].(*ast.AssignStmt)
		if method == nil || !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 || nameOf(assign.Lhs[0]) != "decision" {
			return token.NoPos, invalid
		}
		call, ok := assign.Rhs[0].(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return token.NoPos, invalid
		}
		rec, ok := call.Args[0].(*ast.CompositeLit)
		want := map[string]string{"Empty": "empty", "Failed": "row.Error!=nil", "Description": "eventValue(row.Error).Description", "NoData": "row.Data==nil", "NoValue": "eventValue(row.Data)." + field + "==nil"}
		if !ok || len(rec.Elts) != len(want) {
			return token.NoPos, invalid
		}
		for _, arg := range rec.Elts {
			pair, ok := arg.(*ast.KeyValueExpr)
			if !ok {
				return token.NoPos, invalid
			}
			name := nameOf(pair.Key)
			if want[name] == "" || !sameStatements([]ast.Stmt{&ast.ExprStmt{X: pair.Value}}, want[name]) {
				return token.NoPos, invalid
			}
			delete(want, name)
		}
		if !sameStatements(b[i+3:i+5], `if decision.Reject{return fmt.Errorf("%s",decision.Reason)}
        data,err:=json.MarshalIndent(eventValue(row.Data).`+field+`,"","  ")`) {
			return token.NoPos, invalid
		}
		where := b[i+3]
		checks.add("swap-row-method", h.id, fs.PositionFor(method.Pos(), false).Offset, fs.PositionFor(method.End(), false).Offset, "OtherRead")
		checks.add("bypass-row-decision", h.id, fs.PositionFor(where.Pos(), false).Offset, fs.PositionFor(where.End(), false).Offset, "_ = decision")
		checks.add("bypass-reply-field", h.id, fs.PositionFor(b[i+4].Pos(), false).Offset, fs.PositionFor(b[i+4].End(), false).Offset, "data,err:=json.MarshalIndent(row,\"\",\"  \")")
		return call.Pos(), nil
	}
	return token.NoPos, invalid
}
