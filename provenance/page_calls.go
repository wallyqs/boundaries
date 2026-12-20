package provenance

import (
	"fmt"
	"go/ast"
	"go/token"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
)

// A page has two offsets. The cursor belongs to the request. The offset
// reported by a server is only evidence for that server's continuation.
// Substitution can otherwise silently omit all but the first response.
func checkPageDecision(fs *token.FileSet, h shellHandler, site goSite, checks negativeChecks) (token.Pos, error) {
	p := h.rows.Pages
	body := site.body.List
	invalid := fmt.Errorf("missing checked page request, decision or output for %s", h.rows.Method)
	grouped := p.Group != ""
	if !token.IsIdentifier(h.rows.Method) || !ast.IsExported(h.rows.Method) || p.Size <= 0 || p.Stride <= 0 || grouped && p.Group != "account" {
		return token.NoPos, invalid
	}
	flags := map[string]string{}
	for local, flag := range site.flags {
		if token.IsIdentifier(local) {
			flags[flag] = "*" + local
		}
	}
	limit, account, state, subject, user := "*arg0", flags["account"], flags["state"], flags["subject"], flags["username"]
	if grouped {
		if len(body) < 2 || !sameStatements(body[1:2], `if *arg0==""{return fmt.Errorf("unsupported in this command scope: missing positional argument")}`) {
			return token.NoPos, invalid
		}
		limit, account, state, subject, user = "*arg1", "*arg0", `""`, `""`, `""`
	}
	for i, stmt := range body {
		loop, ok := stmt.(*ast.RangeStmt)
		if !ok || i < 2 || i+3 >= len(body) || len(loop.Body.List) != 5 || loop.Tok != token.DEFINE || nameOf(loop.Key) != "row" || loop.Value != nil || nameOf(loop.X) != "pages.Read" {
			continue
		}
		// Match argument roles independently of flag registration order.
		query := fmt.Sprintf(`pages:=newEventPages(nc,wait,%s,%s,%q,(*serverdata.Live).%s,server.ConnzEventOptions{
 ConnzOptions:server.ConnzOptions{Subscriptions:true,Username:true,User:%s,Account:%s,FilterSubject:%s,Limit:%d},
 EventFilterOptions:server.EventFilterOptions{Name:%s,Cluster:%s,ExactMatch:true}},%d,%q)
 var entries []connectionEntry`, limit, state, "$SYS.REQ.SERVER.PING."+strings.ToUpper(h.rows.Method), h.rows.Method, user, account, subject, p.Size, flags["host"], flags["cluster"], p.Stride, p.Unavailable)
		if !sameStatements(body[i-2:i], query) {
			return token.NoPos, invalid
		}
		setup, ok := body[i-2].(*ast.AssignStmt)
		if !ok || len(setup.Rhs) != 1 {
			return token.NoPos, invalid
		}
		read, ok := setup.Rhs[0].(*ast.CallExpr)
		if !ok || len(read.Args) <= 5 {
			return token.NoPos, invalid
		}
		decision, ok := loop.Body.List[0].(*ast.AssignStmt)
		if !ok || decision.Tok != token.DEFINE || len(decision.Lhs) != 1 || nameOf(decision.Lhs[0]) != "decision" || len(decision.Rhs) != 1 {
			return token.NoPos, invalid
		}
		call, ok := decision.Rhs[0].(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			return token.NoPos, invalid
		}
		record, ok := call.Args[0].(*ast.CompositeLit)
		if !ok || len(record.Elts) != len(h.rows.Projection.Inputs) {
			return token.NoPos, invalid
		}
		required := map[string]bool{}
		for k := range h.rows.Projection.Inputs {
			required[backend.Backends["go"].Binding(k, true)] = true
		}
		for _, arg := range record.Elts {
			pair, ok := arg.(*ast.KeyValueExpr)
			if !ok || !required[nameOf(pair.Key)] || nameOf(pair.Value) != "row."+nameOf(pair.Key) {
				return token.NoPos, invalid
			}
			delete(required, nameOf(pair.Key))
		}
		if !sameStatements(loop.Body.List[1:], `
 if row.Setup{pages.Configure(decision.Discover,decision.State);continue}
 if decision.Reject{return fmt.Errorf("%s",decision.Reason)}
 if decision.Include{entries=append(entries,row.Entries...)}
 if decision.More{pages.Advance(decision.Next)}`) ||
			!sameStatements(body[i+1:i+3], fmt.Sprintf(`if pages.Err!=nil{return pages.Err}
 if len(entries)==0{return fmt.Errorf("%%s",%q)}`, p.Empty)) {
			return token.NoPos, invalid
		}
		tail := body[i+3:]
		if grouped {
			if len(tail) < 5 || !sameStatements(tail[:4], `
 summary:=connectionSummary{Account:*arg0,Entries:entries,Connections:len(entries)}
 seen:=map[string]bool{}
 for _,entry:=range entries{
 if entry.ConnInfo==nil||entry.Info==nil{return fmt.Errorf("incomplete response identity")}
 if entry.Account!=entries[0].Account{return fmt.Errorf("received results for multiple accounts, expected %v",*arg0)}
 summary.InMsgs+=entry.InMsgs
 summary.OutMsgs+=entry.OutMsgs
 summary.InBytes+=entry.InBytes
 summary.OutBytes+=entry.OutBytes
 summary.Subs+=len(entry.Subs)
 if !seen[entry.Info.ID]{seen[entry.Info.ID]=true;summary.Servers=append(summary.Servers,entry.Info)}
 }
 if entries[0].Account!=*arg0{return fmt.Errorf("did not receive any results for account %s",*arg0)}`) || !sameStatements(tail[4:5], `data,err:=json.MarshalIndent(summary,"","  ")`) {
				return token.NoPos, invalid
			}
		} else if !sameStatements(tail[:1], `data,err:=json.MarshalIndent(entries,"","  ")`) {
			return token.NoPos, invalid
		}
		add := func(name string, n ast.Node, change string) {
			checks.add(name, h.id, fs.PositionFor(n.Pos(), false).Offset, fs.PositionFor(n.End(), false).Offset, change)
		}
		add("bypass-row-decision", loop.Body.List[3], "_=decision")
		add("bypass-page-advance", loop.Body.List[4], "if decision.More{pages.Advance(row.Offset)}")
		add("swap-row-method", read.Args[5], "(*serverdata.Live).OtherRead")
		return call.Pos(), nil
	}
	return token.NoPos, invalid
}
