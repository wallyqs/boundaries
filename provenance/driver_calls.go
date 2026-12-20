package provenance

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
)

// Credit only a direct call with the checked plan and its one decision
// callback. The callback must use every projected field and return every
// declared result. An unused call, field substitution or second sink cannot
// stand in for the measured decision.
func checkDriverCall(fs *token.FileSet, h shellHandler, site goSite, checks negativeChecks) (token.Pos, error) {
	fail := func(why string) (token.Pos, error) {
		return token.NoPos, fmt.Errorf("invalid checked driver %s: %s", h.rows.Method, why)
	}
	r, p := h.flowRoute, h.rows
	if r == nil || !p.Flow.Valid() || len(r.Decisions) != 1 || len(r.Decisions[0].Types) != 1 {
		return fail("missing decision")
	}
	body := site.body.List
	if len(body) < 4 {
		return fail("missing host operations")
	}
	tail := body[len(body)-4:]
	start, ok := tail[0].(*ast.AssignStmt)
	if !ok || start.Tok != token.DEFINE || len(start.Rhs) != 1 || len(start.Lhs) != 2 || nameOf(start.Lhs[0]) != "document" || nameOf(start.Lhs[1]) != "err" ||
		!sameStatements(tail[1:], `if err!=nil{return err};if _,err:=fmt.Fprintln(os.Stdout,document);err!=nil{return err};return nil`) {
		return fail("return the checked document directly")
	}
	call, ok := start.Rhs[0].(*ast.CallExpr)
	if !ok || nameOf(call.Fun) != "runCheckedDriver" || len(call.Args) != 7 || nameOf(call.Args[0]) != "nc" || nameOf(call.Args[1]) != "wait" || stringLiteral(call.Args[3]) != p.Paths["config"] {
		return fail("plan, resource or timeout changed")
	}
	method := readMethod(call, p.Method)
	if method == nil {
		return fail("read operation changed")
	}
	mutate := func(kind string, n ast.Node, repl string) {
		checks.add(kind, h.id, fs.PositionFor(n.Pos(), false).Offset, fs.PositionFor(n.End(), false).Offset, repl)
	}
	mutate("swap-row-method", method, "OtherRead")
	mutate("alter-driver-plan", call.Args[3], `"{}"`)
	type field struct{ Name string }
	var reg struct{ Args, Flags []field }
	if json.Unmarshal(r.Registration, &reg) != nil {
		return fail("missing registration")
	}
	expected := map[string]string{}
	for key, typ := range r.Inputs {
		if key == h.selector || typ == "duration" || typ == "endpoint" {
			continue
		}
		expected[key] = "group_" + key
		if key == "js-domain" {
			expected[key] = "global_js_domain"
		}
		if i := slices.IndexFunc(reg.Args, func(f field) bool { return f.Name == key }); i >= 0 {
			expected[key] = fmt.Sprintf("arg%d", i)
		}
		if i := slices.IndexFunc(reg.Flags, func(f field) bool { return f.Name == key }); i >= 0 {
			expected[key] = fmt.Sprintf("flag%d", i)
		}
	}
	args, ok := call.Args[4].(*ast.CompositeLit)
	if !ok || len(args.Elts) != len(expected) {
		return fail("input arity")
	}
	for _, item := range args.Elts {
		kv, ok := item.(*ast.KeyValueExpr)
		if !ok {
			return fail("unkeyed input")
		}
		key := stringLiteral(kv.Key)
		ref, ok := kv.Value.(*ast.StarExpr)
		if !ok || expected[key] == "" || nameOf(ref.X) != expected[key] {
			return fail("input source changed")
		}
		if parent := expected[key]; strings.HasPrefix(parent, "group_") || strings.HasPrefix(parent, "global_") {
			id, ok := ref.X.(*ast.Ident)
			if !ok || id.Obj == nil || site.parent[parent] == nil || id.Obj.Decl != site.parent[parent] {
				return fail("lost inherited input")
			}
		}
		delete(expected, key)
		mutate("change-driver-input", kv.Value, "nil")
	}
	constants, ok := call.Args[5].(*ast.CompositeLit)
	if !ok {
		return fail("missing SDK constant mapping")
	}
	var names []string
	if p.Paths["enum"] != "" {
		names = strings.Split(p.Paths["enum"], ",")
	}
	if len(constants.Elts) != len(names) {
		return fail("changed SDK constants")
	}
	for i, expr := range constants.Elts {
		kv, ok := expr.(*ast.KeyValueExpr)
		if !ok || stringLiteral(kv.Key) != names[i] {
			return fail("missing SDK constant")
		}
		conv, ok := kv.Value.(*ast.CallExpr)
		if !ok || nameOf(conv.Fun) != "int64" || len(conv.Args) != 1 {
			return fail("constant conversion")
		}
		member, ok := conv.Args[0].(*ast.SelectorExpr)
		if !ok || member.Sel.Name != names[i] {
			return fail("changed constant")
		}
	}
	cb, ok := call.Args[6].(*ast.FuncLit)
	if !ok || len(cb.Body.List) != 2 {
		return fail("missing direct callback")
	}
	assignment, ok := cb.Body.List[0].(*ast.AssignStmt)
	if !ok || len(assignment.Rhs) != 1 {
		return fail("missing callback assignment")
	}
	decision, ok := assignment.Rhs[0].(*ast.CallExpr)
	if !ok || len(decision.Args) != 1 {
		return fail("missing decision call")
	}
	q, ok := decision.Fun.(*ast.SelectorExpr)
	if !ok {
		return fail("missing IR package")
	}
	fn := backend.Backends["go"].Binding
	var argsIR, results []string
	for _, key := range slices.Sorted(maps.Keys(p.Projection.Inputs)) {
		typ := map[string]string{"bool": "bool", "i64": "int64", "string": "string", "f64": "float64"}[p.Projection.Inputs[key]]
		if typ == "" {
			return fail("untyped row port")
		}
		argsIR = append(argsIR, fmt.Sprintf("%s:row[%q].(%s)", fn(key, true), key, typ))
	}
	for _, key := range slices.Sorted(maps.Keys(p.Projection.Results)) {
		results = append(results, fmt.Sprintf("%q:decision.%s", key, fn(key, true)))
	}
	want := fmt.Sprintf("decision:=%s.%s(%s.%s{%s});return driverRow{%s}", nameOf(q.X), fn(strings.TrimPrefix(r.Decisions[0].Function, "@"), true),
		nameOf(q.X), strings.TrimPrefix(r.Decisions[0].Types[0], "@"), strings.Join(argsIR, ","), strings.Join(results, ","))
	if !sameStatements(cb.Body.List, want) {
		return fail("decision input or result bypass")
	}
	mutate("bypass-row-decision", decision.Args[0], "nil")
	mutate("detach-driver-result", cb.Body.List[1], "return nil")
	return decision.Pos(), nil
}
