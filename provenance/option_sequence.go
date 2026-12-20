package provenance

import (
	"fmt"
	"go/ast"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// Independently reconstruct the measured options record, loop and
// variadic call. Constructors are evaluated only for measured keys.
func (h shellHandler) checkOptionSequence(fs *token.FileSet, site goSite, slots map[string]string, qualifier string, checks negativeChecks) error {
	r := h.pathRoute
	p := r.Runtime.Path
	s := p.Sequence
	fail := func(why string) error { return fmt.Errorf("invalid SDK option sequence: %s", why) }
	idx := slices.IndexFunc(r.Decisions, func(d synthesis.Decision) bool { return d.Role == s.Decision })
	if idx < 0 || len(r.Decisions[idx].Types) != 1 || len(s.Options) == 0 || len(s.Options) > 24 || s.Receiver == "" {
		return fail("missing typed decision or options")
	}
	d := r.Decisions[idx]
	fn := backend.Backends["go"].Binding(strings.TrimPrefix(d.Function, "@"), true)
	var fields, arms []string
	expected := map[string]bool{}
	for _, o := range s.Options {
		port := p.Ports[o.Port]
		slot := slots[port]
		if slot == "" || site.objects[slot] == nil {
			return fail("unregistered parser value")
		}
		expected[slot] = true
		value := "*" + slot
		switch r.Inputs[port] {
		case "string":
		case "bool":
			if o.When == "present" {
				value += fmt.Sprintf("||optionPresent(pc,%q)", port)
			}
		case "i64", "duration":
			value = "int64(" + value + ")"
		case "u64":
			value = "int64(min(" + value + ",math.MaxInt64))"
		default:
			return fail("invalid parser type")
		}
		fields = append(fields, o.Field+":"+value)
		arg := ""
		if o.Argument != "" {
			arg = "*" + slot
		}
		if o.Argument == "uint" {
			arg = "uint(" + arg + ")"
		}
		arms = append(arms, fmt.Sprintf("case %q:queryOpts=append(queryOpts,%s.%s(%s))", o.Constructor, s.Qualifier, o.Constructor, arg))
	}
	body := site.body.List
	start := slices.IndexFunc(body, func(stmt ast.Stmt) bool {
		a, ok := stmt.(*ast.AssignStmt)
		return ok && a.Tok == token.DEFINE && len(a.Lhs) == 1 && nameOf(a.Lhs[0]) == "keys"
	})
	if start < 0 || len(body)-start < 4 {
		return fail("missing direct key list")
	}
	receiver := strings.ToLower(s.Receiver[:1]) + s.Receiver[1:]
	want := fmt.Sprintf(`keys:=%s.%s(%s.%s{%s})
queryOpts:=make([]%s.%s,0,len(keys))
for _,key:=range keys{switch key{
%s
default:return fmt.Errorf("unsupported in this command scope: unknown SDK option")
}}
found,err:=%s.%s(queryOpts...)`, qualifier, fn, qualifier, strings.TrimPrefix(d.Types[0], "@"), strings.Join(fields, ","), s.Qualifier, s.Element, strings.Join(arms, "\n"), receiver, p.Operation)
	if !sameStatements(body[start:start+4], want) {
		return fail("changed input, option order, constructor or result")
	}
	for node := range ast.Preorder(site.body) {
		if id, ok := node.(*ast.Ident); ok {
			if expected[id.Name] && id.Obj != site.objects[id.Name] {
				return fail("shadowed parser value")
			}
			if (id.Name == s.Qualifier || id.Name == qualifier || id.Name == "math") && id.Obj != nil {
				return fail("shadowed package")
			}
		}
		if assign, ok := node.(*ast.AssignStmt); ok {
			for _, lhs := range assign.Lhs {
				if star, ok := lhs.(*ast.StarExpr); ok {
					lhs = star.X
				}
				if expected[nameOf(lhs)] {
					return fail("changed parser value")
				}
			}
		}
	}
	mutate := func(kind string, n ast.Node, text string) {
		checks.add(kind, h.id, fs.PositionFor(n.Pos(), false).Offset, fs.PositionFor(n.End(), false).Offset, text)
	}
	// The exact four statements have already been checked. Make all
	// three substitutions in the actual parsed handler.
	loop := body[start+2].(*ast.RangeStmt)
	mutate("bypass-option-list", loop.X, "nil")
	sw := loop.Body.List[0].(*ast.SwitchStmt)
	first := sw.Body.List[0].(*ast.CaseClause)
	mutate("redirect-option-key", first.List[0], strconv.Quote("__other__"))
	call := first.Body[0].(*ast.AssignStmt).Rhs[0].(*ast.CallExpr).Args[1].(*ast.CallExpr)
	mutate("swap-option-constructor", call.Fun, s.Qualifier+".Other")
	return nil
}
