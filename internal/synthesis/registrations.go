package synthesis

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"
)

// Go command builders frequently pass a parent to a helper in another
// file. Collect edges during the syntax pass, then resolve them in package
// scope. A helper can be called with different parent paths or literal
// command names. Never invoke a helper or guess the result of an expression.
type goRegistrations struct {
	declarations map[goSymbol]Location
	commands     map[int]commandSite
	http         map[int]string
	callers      map[parameter][]registrationCall
	calls        map[goSymbol][]string
	facts        map[goSymbol]*goFacts
}

type ActionWrapper struct {
	Symbol      string    `json:"symbol"`
	Declaration *Location `json:"declaration,omitempty"`
}

// Retain action factories rather than silently treating a decorated
// handler as equivalent to the bare handler.
func registrationAction(set *token.FileSet, expr ast.Expr, types map[string]string) (string, []ActionWrapper) {
	name := func(x ast.Expr) string {
		if sel, ok := x.(*ast.SelectorExpr); ok {
			if recv, ok := sel.X.(*ast.Ident); ok && types[recv.Name] != "" {
				return types[recv.Name] + "." + sel.Sel.Name
			}
		}
		return goText(set, x)
	}
	var wrappers []ActionWrapper
	for {
		call, ok := expr.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 {
			break
		}
		switch call.Args[0].(type) {
		case *ast.Ident, *ast.SelectorExpr, *ast.CallExpr:
			wrappers = append(wrappers, ActionWrapper{Symbol: name(call.Fun)})
			expr = call.Args[0]
		default:
			return name(expr), wrappers
		}
	}
	return name(expr), wrappers
}

type goSymbol struct{ pkg, name string }
type parameter struct {
	goSymbol
	slot int
}
type commandSite struct {
	parent  int
	owner   parameter
	nameArg int
}
type registrationCall struct {
	parent int
	args   []string
}
type registrationPath struct {
	name string
	args []string
}

func newGoRegistrations() *goRegistrations {
	return &goRegistrations{
		declarations: map[goSymbol]Location{},
		commands:     map[int]commandSite{},
		http:         map[int]string{},
		callers:      map[parameter][]registrationCall{},
		calls:        map[goSymbol][]string{},
		facts:        map[goSymbol]*goFacts{},
	}
}

func (g *goRegistrations) declare(pkg, sym string, loc Location) {
	key := goSymbol{pkg, sym}
	if _, exists := g.declarations[key]; exists {
		// Ambiguous build tags or duplicate declarations.
		loc = Location{}
	}
	g.declarations[key] = loc
}

func registrationInputs(set *token.FileSet, fn *ast.FuncDecl) (map[string]string, map[string]int) {
	types, params := map[string]string{}, map[string]int{}
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		field := fn.Recv.List[0]
		for _, name := range field.Names {
			types[name.Name] = strings.TrimPrefix(goText(set, field.Type), "*")
		}
	}
	slot := 0
	for _, field := range fn.Type.Params.List {
		typ := strings.TrimPrefix(goText(set, field.Type), "*")
		for _, name := range field.Names {
			params[name.Name] = slot
			types[name.Name] = typ
			slot++
		}
	}
	return types, params
}

func registrationType(set *token.FileSet, expr ast.Expr) string {
	if ref, ok := expr.(*ast.UnaryExpr); ok && ref.Op == token.AND {
		expr = ref.X
	}
	switch n := expr.(type) {
	case *ast.CompositeLit:
		return goText(set, n.Type)
	case *ast.CallExpr:
		if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "new" && len(n.Args) == 1 {
			return goText(set, n.Args[0])
		}
	}
	return ""
}

func (g *goRegistrations) command(index int, pkg, sym, owner string, params map[string]int, parent int, local bool, nameArg int) {
	s := commandSite{parent: -1, nameArg: nameArg, owner: parameter{goSymbol{pkg, sym}, -1}}
	if local {
		s.parent = parent
	} else if slot, ok := params[owner]; ok {
		s.owner.slot = slot
	}
	g.commands[index] = s
}

func (g *goRegistrations) observeCall(pkg, owner string, call *ast.CallExpr, vars map[string]int, types map[string]string) {
	var name string
	switch fn := call.Fun.(type) {
	case *ast.Ident:
		name = fn.Name
	case *ast.SelectorExpr:
		x, ok := fn.X.(*ast.Ident)
		if !ok || types[x.Name] == "" {
			return
		}
		name = types[x.Name] + "." + fn.Sel.Name
	default:
		return
	}
	// These are leads for further inspection, never proof that a
	// particular branch executes. Resolve declarations after all files.
	from := goSymbol{pkg, owner}
	if name != owner && len(g.calls[from]) < 256 && !slices.Contains(g.calls[from], name) {
		g.calls[from] = append(g.calls[from], name)
	}
	if len(vars) == 0 {
		return
	}
	for i, arg := range call.Args {
		id, ok := arg.(*ast.Ident)
		if !ok {
			continue
		}
		parent, ok := vars[id.Name]
		if !ok {
			continue
		}
		if _, ok := g.commands[parent]; !ok {
			continue
		}
		args := make([]string, len(call.Args))
		for j, a := range call.Args {
			if lit, ok := a.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				args[j] = literal(lit)
			}
		}
		key := parameter{goSymbol{pkg, name}, i}
		g.callers[key] = append(g.callers[key], registrationCall{parent, args})
	}
}

func (g *goRegistrations) link(inv *Inventory) {
	inv.goCalls = map[ActionHelper][]ActionHelper{}
	inv.linkDependencies(g)
	for owner, edges := range g.calls {
		source := g.declarations[owner]
		if source.Line <= 0 {
			continue
		}
		from := ActionHelper{Location: source, Symbol: owner.name}
		for _, name := range edges {
			if loc := g.declarations[goSymbol{owner.pkg, name}]; loc.Line > 0 {
				inv.goCalls[from] = append(inv.goCalls[from], ActionHelper{Location: loc, Symbol: name})
			}
		}
	}
	paths := map[int][]registrationPath{}
	active := map[int]bool{}
	const limit = 10000
	total := 0
	var expand func(int, int) []registrationPath
	expand = func(i, depth int) []registrationPath {
		if result, ok := paths[i]; ok {
			return result
		}
		if depth > 64 || active[i] || total >= limit {
			return nil
		}
		active[i] = true
		site := g.commands[i]
		var result []registrationPath
		appendPath := func(parent string, args []string) {
			name := inv.Operations[i].Name
			if site.nameArg >= 0 {
				if site.nameArg >= len(args) {
					return
				}
				name = args[site.nameArg]
			}
			if name == "" || len(name)+len(parent) > 508 || total >= limit {
				return
			}
			if parent != "" {
				name = parent + " " + name
			}
			result = append(result, registrationPath{name, args})
			total++
		}
		if site.parent >= 0 {
			for _, p := range expand(site.parent, depth+1) {
				appendPath(p.name, p.args)
			}
		} else if calls := g.callers[site.owner]; len(calls) > 0 && g.declarations[site.owner.goSymbol].Line > 0 {
			for _, c := range calls {
				for _, p := range expand(c.parent, depth+1) {
					appendPath(p.name, c.args)
				}
			}
		} else {
			appendPath("", nil)
		}
		delete(active, i)
		paths[i] = result
		return result
	}
	var linked []Operation
	for i, op := range inv.Operations {
		site, command := g.commands[i]
		pkg := g.http[i]
		if command {
			pkg = site.owner.pkg
		}
		if loc := g.declarations[goSymbol{pkg, op.Action}]; pkg != "" && loc.Line > 0 {
			op.Declaration = &loc
			if command {
				for _, name := range g.calls[goSymbol{pkg, op.Action}] {
					if decl := g.declarations[goSymbol{pkg, name}]; decl.Line > 0 {
						op.Helpers = append(op.Helpers, ActionHelper{Location: decl, Symbol: name})
					}
				}
			}
		}
		for j, w := range op.Wrappers {
			if loc := g.declarations[goSymbol{pkg, w.Symbol}]; pkg != "" && loc.Line > 0 {
				op.Wrappers[j].Declaration = &loc
			}
		}
		if !command {
			linked = append(linked, op)
			continue
		}
		for _, p := range expand(i, 0) {
			op.Name, op.ID = p.name, "cli:"+p.name
			linked = append(linked, op)
		}
	}
	if total >= limit {
		inv.Blockers = append(inv.Blockers, "Go registration expansion reached 10000 command paths")
	}
	inv.Operations = linked
}
