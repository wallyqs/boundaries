package provenance

import (
	"fmt"
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

// Check the typed request, the two inputs of the decision and the use of
// every output. A rendered table alone could be a constant or omit errors.
func checkTableDecision(fs *token.FileSet, h shellHandler, site goSite, checks negativeChecks) (token.Pos, error) {
	m, p := h.rows.Method, h.rows.Table
	bad := fmt.Errorf("missing verified table read, projection or display for %s", m)
	if m != "Healthz" || h.selector != "archive" || p == nil || len(p.Headers) != 6 ||
		p.Success < 1 || p.Success > 4096 || p.Preview < 1 || p.Preview > p.Threshold || p.Threshold > 256 ||
		h.rows.Reply != nil || h.rows.Pages != nil || h.rows.Choice != nil || len(h.rows.Paths) != 0 {
		return token.NoPos, bad
	}
	flags := map[string]string{}
	for local, flag := range site.flags {
		if token.IsIdentifier(local) {
			if flags[flag] != "" {
				return token.NoPos, bad
			}
			flags[flag] = "*" + local
		}
	}
	var head []string
	for _, x := range append([]string{p.Title}, p.Headers...) {
		if x == "" || len(x) > 96 || strings.ContainsAny(x, "%\r\n\t\x1b") {
			return token.NoPos, bad
		}
		head = append(head, strconv.Quote(x))
	}
	body := site.body.List
	for i, n := range body {
		loop, ok := n.(*ast.RangeStmt)
		if !ok || nameOf(loop.X) != "rows" || nameOf(loop.Key) != "_" || nameOf(loop.Value) != "row" || loop.Tok != token.DEFINE || i < 5 || len(loop.Body.List) != 9 {
			continue
		}
		want := fmt.Sprintf(`rows,err:=readStatusRows(nc,wait,*arg0,%s,%s,*group_reverse,"$SYS.REQ.SERVER.PING.HEALTHZ",(*serverdata.Live).Healthz,zmonitor.HealthzOptionsV1{
		 JSEnabledOnly:%s,JSServerOnly:%s,LeafRemotesConnected:%s,Account:%s,Stream:%s,Consumer:%s,Details:true})
		 if err!=nil{return err}
		 report:=newReportTable(%s)
		 clusters:=map[string]bool{}
		 var passed,failed,total int64`, flags["host"], flags["cluster"], flags["js-enabled"], flags["server-only"], flags["leaf-remotes-connected"], flags["account"], flags["stream"], flags["consumer"], strings.Join(head, ","))
		if !sameStatements(body[i-5:i], want) {
			return token.NoPos, bad
		}
		query, ok := body[i-5].(*ast.AssignStmt)
		if !ok || len(query.Rhs) != 1 {
			return token.NoPos, bad
		}
		request, ok := query.Rhs[0].(*ast.CallExpr)
		if !ok || len(request.Args) != 9 {
			return token.NoPos, bad
		}
		order, ok := request.Args[5].(*ast.StarExpr)
		if !ok {
			return token.NoPos, bad
		}
		reverse, ok := order.X.(*ast.Ident)
		if !ok || reverse.Obj == nil || site.parent["group_reverse"] == nil || reverse.Obj.Decl != site.parent["group_reverse"] {
			return token.NoPos, bad
		}
		steps := loop.Body.List
		a, ok := steps[0].(*ast.AssignStmt)
		if !ok || a.Tok != token.DEFINE || len(a.Lhs) != 1 || nameOf(a.Lhs[0]) != "decision" || len(a.Rhs) != 1 {
			return token.NoPos, bad
		}
		invoke, ok := a.Rhs[0].(*ast.CallExpr)
		if !ok || len(invoke.Args) != 1 || invoke.Ellipsis.IsValid() {
			return token.NoPos, bad
		}
		record, ok := invoke.Args[0].(*ast.CompositeLit)
		if !ok || len(record.Elts) != 2 {
			return token.NoPos, bad
		}
		fields := map[string]string{"Code": "int64(row.Data.StatusCode)", "Details": "int64(len(row.Data.Errors))"}
		for _, e := range record.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok || fields[nameOf(kv.Key)] == "" || !sameStatements([]ast.Stmt{&ast.ExprStmt{X: kv.Value}}, fields[nameOf(kv.Key)]) {
				return token.NoPos, bad
			}
			delete(fields, nameOf(kv.Key))
		}
		if !sameStatements(steps[1:], `
			report.AppendRow([]any{row.Server.Name,row.Server.Cluster,row.Server.Domain,fmt.Sprintf("%s (%d)",row.Data.Status,row.Data.StatusCode)})
			clusters[row.Server.Cluster]=true
			passed+=decision.Passed
			failed+=decision.Failed
			total+=int64(len(row.Data.Errors))
			if decision.Shown<0||decision.Shown>int64(len(row.Data.Errors)){return fmt.Errorf("invalid table detail count")}
			for _,detail:=range row.Data.Errors[:decision.Shown]{
				report.AppendRow([]any{"","","","",detail.Type.String(),detail.Error})
			}
			if decision.HasMore{report.AppendRow([]any{"","","",fmt.Sprintf("%d more errors",int64(len(row.Data.Errors))-decision.Shown)})}`) || !sameStatements(body[i+1:], `
			report.AppendFooter([]any{reportNumber(len(rows)),reportNumber(len(clusters)),"",fmt.Sprintf("ok: %d / err: %d",passed,failed),"",reportNumber(int(total))})
			if err:=writeReportTable(os.Stdout,report);err!=nil{return err}
			return nil`) {
			return token.NoPos, bad
		}
		add := func(name string, n ast.Node, change string) {
			checks.add(name, h.id, fs.PositionFor(n.Pos(), false).Offset, fs.PositionFor(n.End(), false).Offset, change)
		}
		detail, ok := steps[7].(*ast.RangeStmt)
		if !ok {
			return token.NoPos, bad
		}
		add("swap-row-method", request.Args[7], "(*serverdata.Live).OtherRead")
		add("bypass-row-decision", steps[3], "passed++")
		add("bypass-table-details", detail.X, "row.Data.Errors")
		add("swap-table-order", request.Args[5], "false")
		return invoke.Pos(), nil
	}
	return token.NoPos, bad
}
