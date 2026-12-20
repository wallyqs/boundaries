package provenance

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/ownership"
)

func optionIndex(data []byte, selector string) int {
	var reg struct {
		Flags []struct {
			Name string `json:"name"`
		} `json:"flags"`
	}
	if json.Unmarshal(data, &reg) == nil {
		for i, f := range reg.Flags {
			if f.Name == selector {
				return i
			}
		}
	}
	return -1
}

func stringLiteral(x ast.Expr) string {
	if lit, ok := x.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		s, _ := strconv.Unquote(lit.Value)
		return s
	}
	return ""
}

func nameOf(x ast.Expr) string {
	switch e := x.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		if v := nameOf(e.X); v != "" {
			return v + "." + e.Sel.Name
		}
	}
	return ""
}

type goSite struct {
	pos     token.Pos
	body    *ast.BlockStmt
	name    string
	aliases []string
	parent  map[string]*ast.AssignStmt
	flags   map[string]string
	objects map[string]*ast.Object
}

// Discover handlers from actual command registrations. Comments never
// select a handler. Unsupported fallbacks do not produce a site.
func registrations(block *ast.BlockStmt, prefix string, sites *[]goSite) {
	commandRegistrations(block, prefix, nil, sites)
}

// A group can also own string, negatable or defaulted inputs. Only
// credit a boolean that starts false and cannot take a default or an
// environment value before the handler's guard.
func groupSelector(s *ast.AssignStmt, key string) bool {
	if s.Tok != token.DEFINE || len(s.Rhs) != 1 {
		return false
	}
	call, ok := s.Rhs[0].(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "UnNegatableBool" {
		return false
	}
	f, ok := sel.X.(*ast.CallExpr)
	if !ok {
		return false
	}
	if short, ok := f.Fun.(*ast.SelectorExpr); ok && short.Sel.Name == "Short" {
		if len(f.Args) != 1 {
			return false
		}
		val, ok := f.Args[0].(*ast.BasicLit)
		if !ok || val.Kind != token.CHAR {
			return false
		}
		f, ok = short.X.(*ast.CallExpr)
		if !ok {
			return false
		}
	}
	return nameOf(f.Fun) == "cmd.Flag" && len(f.Args) == 2 && stringLiteral(f.Args[0]) == key
}

func commandRegistrations(block *ast.BlockStmt, prefix string, parent map[string]*ast.AssignStmt, sites *[]goSite) {
	groups := map[string]*ast.AssignStmt{}
	// Root options remain in scope across nested command groups.
	for name, decl := range parent {
		if strings.HasPrefix(name, "global_") {
			groups[name] = decl
		}
	}
	current := goSite{name: prefix, flags: map[string]string{}, parent: parent, objects: map[string]*ast.Object{}}
	for _, stmt := range block.List {
		switch s := stmt.(type) {
		case *ast.BlockStmt:
			commandRegistrations(s, current.name, groups, sites)
		case *ast.AssignStmt:
			if len(s.Rhs) != 1 || len(s.Lhs) != 1 {
				continue
			}
			lhs := nameOf(s.Lhs[0])
			if id, ok := s.Lhs[0].(*ast.Ident); ok && s.Tok == token.DEFINE && id.Obj != nil && id.Obj.Decl == s {
				current.objects[lhs] = id.Obj
			}
			// The fluent chain is an AST with the last call outermost.
			call, _ := s.Rhs[0].(*ast.CallExpr)
			for call != nil {
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				if len(call.Args) > 0 {
					value := stringLiteral(call.Args[0])
					switch sel.Sel.Name {
					case "Command":
						if lhs == "cmd" {
							current.name = strings.TrimSpace(prefix + " " + value)
						}
					case "Alias":
						if lhs == "cmd" {
							current.aliases = append([]string{value}, current.aliases...)
						}
					case "Arg":
						if strings.HasPrefix(lhs, "arg") {
							current.flags[lhs] = value
						}
					case "Flag":
						if !strings.HasPrefix(lhs, "arg") {
							current.flags[lhs] = value
						}
						if lhs == "group_"+value {
							if groupSelector(s, value) {
								groups[lhs] = s
							} else {
								// Do not let a defaulted enum witness a false-by-default boolean.
								groups["enum:"+lhs] = s
							}
						}
						if prefix == "" && nameOf(sel.X) == "app" && lhs == "global_"+strings.ReplaceAll(value, "-", "_") {
							groups[lhs] = s
						}
					}
				}
				call, _ = sel.X.(*ast.CallExpr)
			}
		case *ast.ExprStmt:
			call, ok := s.X.(*ast.CallExpr)
			if !ok || nameOf(call.Fun) != "cmd.Action" || len(call.Args) != 1 {
				continue
			}
			if cb, ok := call.Args[0].(*ast.FuncLit); ok {
				current.pos, current.body = s.Pos(), cb.Body
				*sites = append(*sites, current)
			}
		}
	}
}

// A fixed handler has to be reachable under precisely its canonical
// spelling and aliases, not merely declared somewhere in the file.
func dispatches(fn *ast.FuncDecl, h shellHandler) bool {
	if fn == nil {
		return false
	}
	count := 0
	for node := range ast.Preorder(fn.Body) {
		clause, ok := node.(*ast.CaseClause)
		if !ok {
			continue
		}
		for _, s := range clause.Body {
			stmt, ok := s.(*ast.ExprStmt)
			if !ok {
				continue
			}
			c, ok := stmt.X.(*ast.CallExpr)
			if !ok || nameOf(c.Fun) != h.binding.Handler {
				continue
			}
			names := []string{}
			for _, x := range clause.List {
				names = append(names, stringLiteral(x))
			}
			if !slices.Equal(names, append([]string{h.command}, h.aliases...)) {
				return false
			}
			count++
		}
	}
	return count == 1
}

func unsupportedExit(s ast.Stmt, name string) bool {
	ret, ok := s.(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return false
	}
	out, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || len(out.Args) != 1 || nameOf(out.Args[0]) != "pc" {
		return false
	}
	call, ok := out.Fun.(*ast.CallExpr)
	return ok && nameOf(call.Fun) == "unsupported" && len(call.Args) == 1 && stringLiteral(call.Args[0]) == name
}

func rejectsError(cond *ast.IfStmt) bool {
	x, ok := cond.Cond.(*ast.BinaryExpr)
	if !ok || cond.Init != nil || x.Op != token.NEQ || nameOf(x.X) != "err" || nameOf(x.Y) != "nil" || cond.Else != nil || len(cond.Body.List) != 1 {
		return false
	}
	ret, ok := cond.Body.List[0].(*ast.ReturnStmt)
	return ok && len(ret.Results) == 1 && nameOf(ret.Results[0]) == "err"
}

func (h shellHandler) checkScope(site goSite) error {
	if site.name != h.command || !slices.Equal(site.aliases, h.aliases) {
		return fmt.Errorf("registration or aliases differ for %s", site.name)
	}
	stmts := site.body.List
	if h.binding.Kind == "validation_only" {
		if len(stmts) != 3 {
			return fmt.Errorf("expected only a leading guard and unsupported fallback")
		}
		assign, ok := stmts[0].(*ast.AssignStmt)
		cond, isIf := stmts[1].(*ast.IfStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 ||
			nameOf(assign.Lhs[0]) != "_" || nameOf(assign.Lhs[1]) != "err" || !isIf || !rejectsError(cond) || !unsupportedExit(stmts[2], site.name) {
			return fmt.Errorf("validation-only handler must return its error and reject the unsupported action")
		}
	}
	if h.selector != "" {
		if len(stmts) > 0 {
			key := fmt.Sprintf("flag%d", h.flag)
			if cond, ok := stmts[0].(*ast.IfStmt); ok && cond.Init == nil && cond.Else == nil && len(cond.Body.List) == 1 && unsupportedExit(cond.Body.List[0], site.name) {
				stringGuard := h.liveMethod != "" || h.rows != nil && h.rows.Flow != nil && !h.rows.Flow.Repeated || h.rows != nil && h.rows.Table != nil
				if binary, ok := cond.Cond.(*ast.BinaryExpr); ok && stringGuard && binary.Op == token.NEQ {
					lit, ok := binary.Y.(*ast.BasicLit)
					star, deref := binary.X.(*ast.StarExpr)
					if ok && lit.Kind == token.STRING && lit.Value == `""` && deref && nameOf(star.X) == key && site.flags[key] == h.selector {
						return nil
					}
				}
				if neg, ok := cond.Cond.(*ast.UnaryExpr); ok && neg.Op == token.NOT && !stringGuard {
					if star, ok := neg.X.(*ast.StarExpr); ok {
						if h.rows != nil && h.rows.Reply != nil {
							// A matching spelling in another group, or a
							// shadowing local, cannot serve as this guard.
							parent := "group_" + h.selector
							if id, ok := star.X.(*ast.Ident); ok && id.Name == parent && id.Obj != nil && site.parent[parent] != nil && id.Obj.Decl == site.parent[parent] {
								return nil
							}
						} else if nameOf(star.X) == key && site.flags[key] == h.selector {
							return nil
						}
					}
				}
			}
		}
		return fmt.Errorf("missing leading scope guard for --%s", h.selector)
	}
	return nil
}

func (h shellHandler) comment() []string {
	lines := []string{"// Operation: " + h.id}
	for _, o := range h.binding.Oracle {
		lines = append(lines, "// Oracle: "+o.Ref())
	}
	var functions, host []string
	for _, d := range h.binding.Decisions {
		functions = append(functions, d.Function)
	}
	for _, e := range h.binding.Order {
		if e != "ir.invoke" {
			host = append(host, e)
		}
	}
	if len(functions) > 0 {
		lines = append(lines, "// IR: "+strings.Join(functions, ", "))
	}
	for _, input := range h.binding.Extensions {
		via := ""
		if d := input.Projection; d != nil {
			via = d.Function + " -> "
		}
		lines = append(lines, "// Input: "+input.Source+" -> "+via+input.Port)
	}
	if len(host) > 0 {
		lines = append(lines, "// Host: "+strings.Join(host, ", "))
	}
	return append(lines, "// Scope: "+h.binding.Scope)
}

type fault struct {
	id         string
	start, end int
	replace    string
}

type negativeChecks map[string]fault

func (f negativeChecks) add(name, id string, start, end int, replace string) {
	if f != nil && f[name].id == "" {
		f[name] = fault{id, start, end, replace}
	}
}

func (p *ShellPlan) CheckSource(src []byte) (map[string]ownership.Binding, error) {
	return p.inspect(src, nil)
}

func (p *ShellPlan) inspect(src []byte, checks negativeChecks) (map[string]ownership.Binding, error) {
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, p.spec.Generated, src, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	begin, end := bytes.Index(src, []byte(backend.MarkerBegin)), bytes.Index(src, []byte(backend.MarkerEnd))
	if begin < 0 || end < begin || bytes.Count(src, []byte(backend.MarkerBegin)) != 1 || bytes.Count(src, []byte(backend.MarkerEnd)) != 1 {
		return nil, fmt.Errorf("missing unique shell markers in %s", p.spec.Generated)
	}
	pos := func(x token.Pos) token.Position { return fs.PositionFor(x, false) }
	functions := map[string]*ast.FuncDecl{}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
			if functions[fn.Name.Name] != nil || fn.Body == nil {
				return nil, fmt.Errorf("%s: missing or ambiguous handler %s", p.spec.Generated, fn.Name)
			}
			functions[fn.Name.Name] = fn
		}
	}
	var qualifier string
	for _, imp := range file.Imports {
		if stringLiteral(imp.Path) == p.module && imp.Name != nil {
			qualifier = imp.Name.Name
		}
	}
	root := functions[p.spec.Entry]
	if root == nil {
		return nil, p.handlers[0].fail(1, "entry point %s missing", p.spec.Entry)
	}
	var inline []goSite
	registrations(root.Body, "", &inline)
	byLine := map[int]*ast.CommentGroup{}
	for _, cg := range file.Comments {
		if pos(cg.Pos()).Offset > begin && pos(cg.End()).Offset < end && strings.HasPrefix(cg.List[0].Text, "// Operation:") {
			byLine[pos(cg.End()).Line+1] = cg
		}
	}
	bindings := map[string]ownership.Binding{}
	for _, h := range p.handlers {
		rec := h.binding
		var site goSite
		switch {
		case rec.Kind == "application":
			site = goSite{pos: root.Pos(), body: root.Body}
		case strings.HasPrefix(rec.Handler, p.spec.Entry+"/"):
			i := slices.IndexFunc(inline, func(s goSite) bool { return s.name == h.command })
			if i < 0 {
				return nil, h.fail(pos(root.Pos()).Line, "no inline handler at its command registration")
			}
			site = inline[i]
			inline = slices.Delete(inline, i, i+1)
		default:
			fn := functions[rec.Handler]
			if fn == nil || !dispatches(functions[p.spec.Dispatch], h) {
				return nil, h.fail(pos(root.Pos()).Line, "missing or misrouted handler %s", rec.Handler)
			}
			var fixed []goSite
			registrations(fn.Body, "", &fixed)
			if len(fixed) != 1 {
				return nil, h.fail(pos(fn.Pos()).Line, "expected one registered action, got %d", len(fixed))
			}
			site = fixed[0]
			site.pos = fn.Pos()
			delete(functions, rec.Handler)
		}
		line := pos(site.pos).Line
		if pos(site.pos).Offset <= begin || pos(site.body.End()).Offset >= end {
			return nil, h.fail(line, "handler outside generated region")
		}
		cg := byLine[line]
		want := h.comment()
		if cg == nil || len(cg.List) != len(want) {
			return nil, h.fail(line, "missing or incomplete attribution immediately above handler")
		}
		delete(byLine, line)
		for i, c := range cg.List {
			if c.Text != want[i] {
				return nil, h.fail(pos(c.Pos()).Line, "expected %q, found %q", want[i], c.Text)
			}
			start, finish := pos(c.Pos()).Offset, pos(c.End()).Offset
			switch {
			case i == 0:
				checks.add("remove-comment", h.id, start, finish, "")
			case i == 1:
				checks.add("swap-oracle", h.id, start, finish, "// Oracle: other.go:other")
			case rec.Kind == "validation_only" && i == len(want)-1:
				checks.add("relabel-guard", h.id, start, finish, "// Scope: Full action")
			}
		}
		if rec.Kind != "application" {
			if err := h.checkScope(site); err != nil {
				return nil, h.fail(line, "%v", err)
			}
		}
		if h.pathRoute != nil {
			if i := h.pathRoute.Runtime.Path.Invocation; i != nil && !slices.ContainsFunc(file.Imports, func(imp *ast.ImportSpec) bool { return imp.Name == nil && stringLiteral(imp.Path) == i.Package }) {
				return nil, h.fail(line, "missing checked SDK import %s", i.Package)
			}
			if s := h.pathRoute.Runtime.Path.Sequence; s != nil && !slices.ContainsFunc(file.Imports, func(imp *ast.ImportSpec) bool { return imp.Name == nil && stringLiteral(imp.Path) == s.Package }) {
				return nil, h.fail(line, "missing checked options SDK %s", s.Package)
			}
			if h.pathRoute.Runtime.Path.Choice != nil {
				if err := p.checkEffectChoice(fs, h, site, qualifier, checks); err != nil {
					return nil, h.fail(line, "%v", err)
				}
			}
			if err := h.checkPathBody(fs, site, qualifier, checks); err != nil {
				return nil, h.fail(line, "%v", err)
			}
		}
		host, err := p.checkCalls(fs, h, site, qualifier, checks)
		if err != nil {
			return nil, h.fail(line, "%v", err)
		}
		rec.Host = host
		bindings[h.id] = rec
	}
	if len(inline) > 0 {
		return nil, fmt.Errorf("%s:%d: unowned or duplicate action cli:%s", p.spec.Generated, pos(inline[0].pos).Line, inline[0].name)
	}
	for _, group := range byLine {
		return nil, fmt.Errorf("%s:%d: orphan shell attribution %s", p.spec.Generated, pos(group.Pos()).Line, group.List[0].Text)
	}
	for name := range functions {
		if strings.HasPrefix(name, p.spec.Prefix) {
			return nil, fmt.Errorf("%s: unowned handler %s", p.spec.Generated, name)
		}
	}
	return bindings, nil
}

func (p *ShellPlan) CheckInstalled(m *manifest.Manifest, ledger bool) (map[string]ownership.Binding, error) {
	data, err := os.ReadFile(m.Path(filepath.Join(m.Targets["go"].Package, p.spec.Generated)))
	if err != nil {
		return nil, err
	}
	entries, err := p.CheckSource(data)
	if err != nil || !ledger {
		return entries, err
	}
	l, err := ownership.Load(ownership.Path(m))
	if err != nil {
		return nil, err
	}
	if err := l.CheckBindings(); err != nil {
		return nil, err
	}
	stored := l.Bindings["go"]
	for _, h := range p.handlers {
		if !reflect.DeepEqual(stored[h.id], entries[h.id]) {
			return nil, h.fail(1, "ownership ledger does not match generated calls, scope, or pinned evidence")
		}
	}
	if len(stored) != len(entries) {
		return nil, fmt.Errorf("unexpected binding in Go ownership ledger")
	}
	return entries, nil
}
