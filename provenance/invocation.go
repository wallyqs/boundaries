package provenance

import (
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
)

// Group selectors must use the exact enum and default registered on the
// direct parent. A child, global env var or shadowing local is insufficient.
func validEnumBinding(s *ast.AssignStmt, key, initial string, values []string) bool {
	if s == nil || s.Tok != token.DEFINE || len(s.Rhs) != 1 || len(s.Lhs) != 1 || nameOf(s.Lhs[0]) != "group_"+key {
		return false
	}
	call, ok := s.Rhs[0].(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() || len(call.Args) != len(values) {
		return false
	}
	for i, v := range values {
		if v == "" || stringLiteral(call.Args[i]) != v {
			return false
		}
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Enum" {
		return false
	}
	def, ok := sel.X.(*ast.CallExpr)
	if !ok || len(def.Args) != 1 || def.Ellipsis.IsValid() || stringLiteral(def.Args[0]) != initial {
		return false
	}
	fn, ok := def.Fun.(*ast.SelectorExpr)
	if !ok || fn.Sel.Name != "Default" {
		return false
	}
	flag, ok := fn.X.(*ast.CallExpr)
	return ok && nameOf(flag.Fun) == "cmd.Flag" && !flag.Ellipsis.IsValid() && len(flag.Args) == 2 && stringLiteral(flag.Args[0]) == key
}

// Verify the typed invocation independently of the whole-block digest.
// Compare the real parser slots and every assignment, including absence
// checks. The record must reach the endpoint and its result must reach
// the deferred terminal operation within this handler.
func (h shellHandler) checkInvocation(fs *token.FileSet, site goSite, slots map[string]string, qualifier string, checks negativeChecks) error {
	r := h.pathRoute
	p := r.Runtime.Path
	i := p.Invocation
	fail := func(why string) error { return fmt.Errorf("invalid SDK invocation: %s", why) }
	if len(r.Decisions) != 1 || p.Setup != 2 || len(r.Extensions) != 0 || len(i.Fields) == 0 || len(i.Fields) > 32 || len(i.Arguments) != len(i.Types) {
		return fail("unsupported shape")
	}
	enum := slots[p.Ports[i.Selector.Port]]
	binding := site.parent["enum:"+enum]
	if binding == nil {
		return fail("missing parent selector")
	}
	replace := func(kind string, n ast.Node, code string) {
		checks.add(kind, h.id, fs.PositionFor(n.Pos(), false).Offset, fs.PositionFor(n.End(), false).Offset, code)
	}
	// validEnumBinding already checked this registration chain.
	value := binding.Rhs[0].(*ast.CallExpr).Fun.(*ast.SelectorExpr).X.(*ast.CallExpr).Args[0]
	replace("change-group-default", value, strconv.Quote("other"))
	commands := site.body.List
	start := len(commands) - len(i.Fields) - 7
	if start < 2 {
		return fail("missing SDK setup")
	}
	decl := commands[start:]
	// Follow checked declarations across nested registration blocks.
	found := map[string]bool{}
	for n := range ast.Preorder(site.body) {
		id, ok := n.(*ast.Ident)
		if !ok {
			continue
		}
		var parent *ast.AssignStmt
		switch id.Name {
		case enum:
			parent = binding
		case "global_server", "global_timeout":
			parent = site.parent[id.Name]
		default:
			continue
		}
		if parent == nil || id.Obj == nil || id.Obj.Decl != parent {
			return fail("shadowed " + id.Name)
		}
		found[id.Name] = true
	}
	if !found[enum] || !found["global_server"] || !found["global_timeout"] {
		return fail("disconnected selector or endpoint")
	}
	sdk := path.Base(i.Package)
	fn := backend.Backends["go"].Binding(strings.TrimPrefix(r.Decisions[0].Function, "@"), true)
	label := strconv.Quote(p.Messages["label"])
	if len(i.LabelPorts) > 0 {
		args := []string{label}
		for _, port := range i.LabelPorts {
			args = append(args, "*"+slots[p.Ports[port]])
		}
		label = "fmt.Sprintf(" + strings.Join(args, ",") + ")"
	}
	if !sameStatements(decl[:3], fmt.Sprintf(`mode:=%s.%s(%s.%sArgs{Format:*%s})
 check:=&%s.Result{Name:%s,Check:%q,NameSpace:%q,RenderFormat:%s.RenderFormat(mode.Format)}
 cfg:=%s.%s{}`, qualifier, fn, qualifier, fn, enum, sdk, label, p.Messages["check"], "nats_server_check", sdk, sdk, i.Record)) {
		return fail("result or options initialization")
	}
	for j, f := range i.Fields {
		key := p.Ports[f.Port]
		v := "*" + slots[key]
		switch f.Conversion {
		case "empty_map":
			v = "map[string]string{}"
		case "seconds":
			v = "(" + v + ").Seconds()"
		case "duration", "regexp":
			v = "(" + v + ").String()"
		case "":
		default:
			return fail("unknown field conversion")
		}
		want := "cfg." + f.Field + "=" + v
		if f.Explicit {
			want = fmt.Sprintf("if optionPresent(pc,%q){%s}", key, want)
		}
		if !sameStatements(decl[3+j:4+j], want) {
			return fail("bad input to " + f.Field)
		}
	}
	item := decl[3]
	if s, ok := item.(*ast.IfStmt); ok {
		item = s.Body.List[0]
	}
	assign, ok := item.(*ast.AssignStmt)
	if !ok || len(assign.Lhs) != 1 {
		return fail("missing first assignment")
	}
	replace("change-sdk-field", assign.Lhs[0], "cfg.Other")
	tail := decl[3+len(i.Fields):]
	byRole := map[string]string{"endpoint": "*global_server", "options": "options", "timeout": "*global_timeout",
		"manager": "[]jsm.Option{jsm.WithTimeout(*global_timeout)}", "logger": "api.NewDiscardLogger()", "record": "cfg", "result": "check"}
	var args []string
	for _, arg := range i.Arguments {
		if byRole[arg] == "" || slices.Contains(args, byRole[arg]) {
			return fail("invalid argument")
		}
		args = append(args, byRole[arg])
	}
	if !sameStatements(tail, fmt.Sprintf(`defer check.GenericExit()
 err:=%s.%s(%s)
 check.CriticalIfErrf(err,%q,err)
 return nil`, sdk, p.Operation, strings.Join(args, ","), p.Messages["failure"])) {
		return fail("call, arguments or terminal path")
	}
	call := tail[1].(*ast.AssignStmt).Rhs[0].(*ast.CallExpr)
	replace("swap-sdk-call", call.Fun, sdk+".Other")
	return nil
}
