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

// Check mutually exclusive effects against the actual go/ast objects as
// well as the action digest. A write mentioned somewhere in the handler
// is insufficient. It must occur only on the branch which authorizes it.
func (p *ShellPlan) checkEffectChoice(fs *token.FileSet, h shellHandler, site goSite, qualifier string, checks negativeChecks) error {
	r := h.pathRoute
	path := r.Runtime.Path
	c := path.Choice
	bad := func(why string) error { return fmt.Errorf("invalid effect choice: %s", why) }
	steps := site.body.List
	if len(steps) < 2 || len(c.Cases) < 2 || len(c.Inputs) == 0 {
		return bad("missing cases")
	}
	sw, ok := steps[len(steps)-1].(*ast.SwitchStmt)
	if !ok || sw.Init != nil || len(sw.Body.List) != len(c.Cases)+1 {
		return bad("missing terminal switch")
	}
	tag, ok := sw.Tag.(*ast.Ident)
	if !ok || tag.Obj == nil || tag.Name != "choice" {
		return bad("disconnected selector")
	}
	decl, ok := tag.Obj.Decl.(*ast.AssignStmt)
	if !ok || !slices.Contains(steps, ast.Stmt(decl)) {
		return bad("selector outside handler")
	}
	references := 0
	for n := range ast.Preorder(site.body) {
		if id, ok := n.(*ast.Ident); ok && id.Obj == tag.Obj {
			references++
		}
	}
	if references != 2 {
		return bad("reused or reassigned selector")
	}
	idx := slices.IndexFunc(r.Decisions, func(d synthesis.Decision) bool { return d.Role == c.Decision })
	if idx < 0 || len(r.Decisions[idx].Types) != 1 {
		return bad("missing measured decision")
	}
	d := r.Decisions[idx]
	fn := backend.Backends["go"].Binding(strings.TrimPrefix(d.Function, "@"), true)
	slots := map[string]string{}
	for name, flag := range site.flags {
		slots[flag] = name
	}
	var fields []string
	used := map[string]bool{}
	for _, in := range c.Inputs {
		arg := slots[path.Ports[in.Port]]
		if arg == "" {
			return bad("unknown parser input")
		}
		used[arg] = true
		fields = append(fields, in.Field+":*"+arg)
	}
	want := fmt.Sprintf("choice:=%s.%s(%s.%s{%s})", qualifier, fn, qualifier, strings.TrimPrefix(d.Types[0], "@"), strings.Join(fields, ","))
	if !sameStatements([]ast.Stmt{decl}, want) {
		return bad("selector is not the measured call on the registered inputs")
	}
	if len(c.Settings) != 0 {
		fields = nil
		for _, f := range c.Settings {
			arg := slots[path.Ports[f.Port]]
			if arg == "" {
				return bad("missing parser registration for setting")
			}
			used[arg] = true
			value := "*" + arg
			if f.Conversion == "not" {
				value = "!" + value
			}
			fields = append(fields, f.Field+":"+value)
		}
		found := false
		for _, s := range steps {
			as, ok := s.(*ast.AssignStmt)
			if !ok || as.Tok != token.DEFINE || len(as.Lhs) != 1 || nameOf(as.Lhs[0]) != "cfg" || len(as.Rhs) != 1 {
				continue
			}
			row, ok := as.Rhs[0].(*ast.CompositeLit)
			if !ok || found || !sameStatements([]ast.Stmt{s}, "cfg:="+nameOf(row.Type)+"{"+strings.Join(fields, ",")+"}") {
				return bad("record fields differ from parser settings")
			}
			found = true
		}
		if !found {
			return bad("no direct configuration record")
		}
	}
	// Names alone would allow a same-named local to shadow the parsed
	// value between selection and use, or a write through its pointer.
	for n := range ast.Preorder(site.body) {
		if id, ok := n.(*ast.Ident); ok && used[id.Name] && (id.Obj == nil || id.Obj != site.objects[id.Name]) {
			return bad("shadowed parser input")
		}
		if as, ok := n.(*ast.AssignStmt); ok {
			for _, lhs := range as.Lhs {
				if deref, ok := lhs.(*ast.StarExpr); ok {
					lhs = deref.X
				}
				if used[nameOf(lhs)] {
					return bad("modified parser input")
				}
			}
		}
	}
	replace := func(kind string, n ast.Node, text string) {
		checks.add(kind, h.id, fs.PositionFor(n.Pos(), false).Offset, fs.PositionFor(n.End(), false).Offset, text)
	}
	replace("bypass-effect-selector", tag, strconv.Quote(""))
	// Associate every permitted witness with one case. One host method
	// cannot supply two separately asserted effects in the same choice.
	effects := map[string]string{}
	for _, arm := range c.Cases {
		for _, e := range arm.Effects {
			for _, w := range p.spec.Hosts[e] {
				if effects[w] != "" && effects[w] != e {
					return bad("ambiguous host witness")
				}
				effects[w] = e
			}
		}
	}
	seen := map[token.Pos]bool{}
	for i, raw := range sw.Body.List {
		clause, ok := raw.(*ast.CaseClause)
		if !ok || len(clause.Body) == 0 {
			return bad("empty effect case")
		}
		if i == len(c.Cases) {
			if len(clause.List) != 0 || !sameStatements(clause.Body, `return fmt.Errorf("unsupported in this command scope: unknown effect selector")`) {
				return bad("unknown result must fail closed")
			}
			continue
		}
		arm := c.Cases[i]
		if len(clause.List) != 1 {
			return bad("ambiguous case")
		}
		key, ok := clause.List[0].(*ast.BasicLit)
		if !ok || key.Kind != token.STRING || stringLiteral(key) != arm.Value {
			return bad("wrong case value")
		}
		replace("misroute-effect", key, strconv.Quote("__other__"))
		if _, ok := clause.Body[len(clause.Body)-1].(*ast.ReturnStmt); !ok {
			return bad("case must return")
		}
		var got []string
		for j, s := range clause.Body {
			// The effect itself must be an unconditional statement of
			// the selected arm, never a reference in an unevaluated body.
			var direct ast.Expr
			switch stmt := s.(type) {
			case *ast.ReturnStmt:
				if j != len(clause.Body)-1 {
					return bad("unreachable statement after return")
				}
				if len(stmt.Results) == 1 {
					direct = stmt.Results[0]
				}
			case *ast.ExprStmt:
				direct = stmt.X
			case *ast.AssignStmt:
				if len(stmt.Rhs) == 1 {
					direct = stmt.Rhs[0]
				}
			case *ast.IfStmt:
				if stmt.Init != nil || stmt.Else != nil || len(stmt.Body.List) != 1 {
					return bad("expected a single error return")
				}
				if _, ok := stmt.Body.List[0].(*ast.ReturnStmt); !ok {
					return bad("expected a single error return")
				}
			default:
				return bad("unsupported effect statement")
			}
			for n := range ast.Preorder(s) {
				switch n.(type) {
				case *ast.BranchStmt, *ast.GoStmt, *ast.DeferStmt, *ast.FuncLit, *ast.ForStmt, *ast.RangeStmt:
					return bad("indirect control flow inside case")
				}
				call, ok := n.(*ast.CallExpr)
				if !ok {
					continue
				}
				e := effects[nameOf(call.Fun)]
				if e == "" {
					continue
				}
				if call != direct {
					return bad("indirect host effect")
				}
				if len(got) == 0 && arm.Destination != "" {
					dest := slots[path.Ports[arm.Destination]]
					if dest == "" || len(call.Args) < 1 {
						return bad("missing write destination")
					}
					actual, ok := call.Args[0].(*ast.StarExpr)
					if !ok || nameOf(actual.X) != dest {
						return bad("substituted write destination")
					}
					replace("redirect-effect-path", actual, strconv.Quote("other"))
				}
				seen[call.Pos()] = true
				got = append(got, e)
			}
		}
		if !slices.Equal(got, arm.Effects) {
			return bad(fmt.Sprintf("case %q needs %v, observed %v", arm.Value, arm.Effects, got))
		}
	}
	for n := range ast.Preorder(site.body) {
		if call, ok := n.(*ast.CallExpr); ok && effects[nameOf(call.Fun)] != "" && !seen[call.Pos()] {
			return bad("host call outside the selected case")
		}
	}
	return nil
}
