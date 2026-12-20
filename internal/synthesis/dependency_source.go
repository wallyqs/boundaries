package synthesis

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"slices"
	"strings"
)

// Keep only names, positions and types from the syntax pass. In particular
// do not retain syntax trees, argument values, callback bodies or defaults.
type goFacts struct {
	observation                   ActionObservation
	hash, origin                  string
	outputs                       []string
	calls                         []goUse
	allocates, mutates, truncated bool
}
type goUse struct {
	DependencyUse
	local string
	// Only a direct argument to an ordinary synchronous call in a single
	// closure. Preserve the site without retaining the AST or its values.
	argumentOf CallSite
}

// Resolve lexical aliases, not identifier spelling. Parser object identities
// distinguish shadowed bindings. An assignment after the definition makes
// an alias ambiguous even if it is only on one possible control path.
type lexicalLinks struct {
	alias    map[*ast.Object]ast.Expr
	params   map[*ast.Object]string
	imported map[string]string
}

func functionLinks(f *ast.File, fn *ast.FuncDecl, set *token.FileSet) lexicalLinks {
	l := lexicalLinks{map[*ast.Object]ast.Expr{}, map[*ast.Object]string{}, map[string]string{}}
	for _, im := range f.Imports {
		name := path.Base(literal(im.Path))
		if im.Name != nil {
			name = im.Name.Name
		}
		if name != "" && name != "." && name != "_" {
			l.imported[name] = literal(im.Path)
		}
	}
	for _, list := range []*ast.FieldList{fn.Recv, fn.Type.Params} {
		if list == nil {
			continue
		}
		for _, p := range list.List {
			for _, id := range p.Names {
				if id.Obj != nil {
					l.params[id.Obj] = strings.TrimPrefix(goText(set, p.Type), "*")
				}
			}
		}
	}
	assign := func(id *ast.Ident, value ast.Expr) {
		if id == nil || id.Obj == nil {
			return
		}
		if _, exists := l.alias[id.Obj]; exists {
			value = nil
		}
		l.alias[id.Obj] = value
	}
	for n := range ast.Preorder(fn.Body) {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for i, lhs := range x.Lhs {
				id, _ := lhs.(*ast.Ident)
				var rhs ast.Expr
				if len(x.Lhs) == len(x.Rhs) && x.Tok == token.DEFINE {
					rhs = x.Rhs[i]
				}
				assign(id, rhs)
			}
		case *ast.ValueSpec:
			for i, id := range x.Names {
				var rhs ast.Expr
				if len(x.Values) == len(x.Names) {
					rhs = x.Values[i]
				}
				assign(id, rhs)
			}
		}
	}
	return l
}

func (l lexicalLinks) root(e ast.Expr) ast.Expr {
	for range 8 {
		if e == nil {
			return nil
		}
		id, ok := ast.Unparen(e).(*ast.Ident)
		if !ok || id.Obj == nil {
			return ast.Unparen(e)
		}
		next, known := l.alias[id.Obj]
		if !known {
			return id
		}
		e = next
	}
	return nil
}

func (l lexicalLinks) call(e ast.Expr) (local, api, name string) {
	switch x := l.root(e).(type) {
	case *ast.Ident:
		if x.Obj == nil || x.Obj.Kind == ast.Fun {
			local = x.Name
		}
		name = x.Name
	case *ast.SelectorExpr:
		name = x.Sel.Name
		if recv, ok := l.root(x.X).(*ast.Ident); ok {
			if t := l.params[recv.Obj]; t != "" {
				local = t + "." + name
			} else if recv.Obj == nil && l.imported[recv.Name] != "" {
				api = l.imported[recv.Name] + "." + name
			}
		}
	}
	return
}

func (l lexicalLinks) origin(expr ast.Expr) string {
	switch x := l.root(expr).(type) {
	case *ast.Ident:
		if x.Name != "nil" && x.Name != "true" && x.Name != "false" && (x.Obj == nil || x.Obj.Kind == ast.Var && l.params[x.Obj] == "") {
			return x.Name
		}
	case *ast.SelectorExpr:
		if parent := l.origin(x.X); parent != "" {
			return parent + "." + x.Sel.Name
		}
	case *ast.UnaryExpr:
		if x.Op == token.AND {
			return l.origin(x.X)
		}
	}
	return ""
}

// Only follow direct method receivers and arguments. Passing through a
// conversion, a closure or another expression requires separate evidence.
func (l lexicalLinks) consumer(set *token.FileSet, s *ast.SelectorExpr, parents []ast.Node) *FieldConsumer {
	i := len(parents) - 2
	if i < 0 {
		return nil
	}
	expr := ast.Expr(s)
	if method, ok := parents[i].(*ast.SelectorExpr); ok && method.X == s && i > 0 {
		expr = method
		i--
	}
	call, ok := parents[i].(*ast.CallExpr)
	if !ok {
		return nil
	}
	arg := 0
	if expr == s {
		arg = slices.Index(call.Args, expr) + 1
		if arg == 0 {
			return nil
		}
	} else if call.Fun != expr {
		return nil
	}
	_, api, name := l.call(call.Fun)
	if name == "" {
		return nil
	}
	pos := call.Fun.Pos()
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		pos = sel.Sel.Pos()
	}
	loc := set.PositionFor(pos, false)
	c := &FieldConsumer{Site: CallSite{Location{loc.Filename, loc.Line}, name}, API: api, Argument: arg}
	if i > 0 {
		if kv, ok := parents[i-1].(*ast.KeyValueExpr); ok && kv.Value == call {
			if id, ok := kv.Key.(*ast.Ident); ok {
				c.Destination = id.Name
			}
		}
	}
	return c
}

func inspectFunction(set *token.FileSet, file *ast.File, fn *ast.FuncDecl, body string) *goFacts {
	at := func(p token.Pos) token.Position { return set.PositionFor(p, false) }
	facts := &goFacts{hash: fmt.Sprintf("%x", sha256.Sum256([]byte(body[at(fn.Pos()).Offset:at(fn.End()).Offset])))}
	links := functionLinks(file, fn, set)
	if fn.Type.Results != nil {
		for _, f := range fn.Type.Results.List {
			typ := goText(set, f.Type)
			if len(typ) > 96 || strings.ContainsAny(typ, "{\n\"`") {
				typ = "opaque"
			}
			for range max(1, len(f.Names)) {
				facts.outputs = append(facts.outputs, typ)
			}
		}
	}
	if len(fn.Body.List) == 1 && len(facts.outputs) == 1 {
		if ret, ok := fn.Body.List[0].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			facts.origin = links.origin(ret.Results[0])
		}
	}
	// A selector can consume a call immediately or through one or more
	// local aliases. Keep each read and write at its own location.
	type access struct {
		field    string
		pos      token.Pos
		write    bool
		callback bool
		branch   string
		consumer *FieldConsumer
	}
	accesses := map[*ast.CallExpr][]access{}
	writes := map[ast.Expr]bool{}
	for n := range ast.Preorder(fn.Body) {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for _, lhs := range x.Lhs {
				writes[lhs] = true
			}
		case *ast.IncDecStmt:
			writes[x.X] = true
		}
	}
	var parents []ast.Node
	var guards []string
	var callbacks int
	guard := map[ast.Node]string{}
	selectorAccess := func(s *ast.SelectorExpr) {
		base := links.root(s.X)
		if call, ok := base.(*ast.CallExpr); ok {
			accesses[call] = append(accesses[call], access{
				field: s.Sel.Name, pos: s.Sel.Pos(), write: writes[s], callback: callbacks > 0,
				branch: strings.Join(guards, "/"), consumer: links.consumer(set, s, parents),
			})
		}
	}
	type candidate struct {
		call *ast.CallExpr
		use  goUse
	}
	var calls []candidate
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if n == nil {
			top := parents[len(parents)-1]
			if guard[top] != "" {
				guards = guards[:len(guards)-1]
			}
			if _, ok := top.(*ast.FuncLit); ok {
				callbacks--
			}
			parents = parents[:len(parents)-1]
			return true
		}
		if len(calls) >= 256 {
			facts.truncated = true
			return false
		}
		if callbacks == 0 {
			facts.observation.inspect(n, links, set)
		}
		if _, ok := n.(*ast.FuncLit); ok {
			callbacks++
		}
		if g := guard[n]; g != "" {
			guards = append(guards, g)
		}
		parents = append(parents, n)
		switch x := n.(type) {
		case *ast.IfStmt:
			label := fmt.Sprintf("if@%d", at(x.If).Line)
			guard[x.Body] = label
			if x.Else != nil {
				guard[x.Else] = "!" + label
			}
		case *ast.SelectorExpr:
			if writes[x] {
				facts.mutates = true
			}
			if len(parents) >= 2 {
				if call, ok := parents[len(parents)-2].(*ast.CallExpr); ok && call.Fun == x {
					return true
				}
			}
			selectorAccess(x)
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				if _, ok := x.X.(*ast.CompositeLit); ok {
					facts.allocates = true
				}
			}
			if x.Op == token.ARROW {
				facts.mutates = true
			}
		case *ast.SendStmt, *ast.GoStmt:
			facts.mutates = true
		case *ast.CallExpr:
			local, api, name := links.call(x.Fun)
			if local == "new" {
				facts.allocates = true
			}
			if isConversion(local) {
				return true
			}
			pos := x.Fun.Pos()
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				pos = sel.Sel.Pos()
			}
			if name == "" {
				name = "unresolved"
			}
			loc := at(pos)
			use := goUse{local: local, DependencyUse: DependencyUse{
				Site: CallSite{Location{loc.Filename, loc.Line}, name}, Column: loc.Column,
				API: api, Branch: strings.Join(guards, "/"), Callback: callbacks > 0,
			}}
			if len(parents) > 1 {
				_, use.Deferred = parents[len(parents)-2].(*ast.DeferStmt)
			}
			if callbacks == 1 && len(parents) >= 3 {
				parent, direct := parents[len(parents)-2].(*ast.CallExpr)
				switch parents[len(parents)-3].(type) {
				case *ast.DeferStmt, *ast.GoStmt:
					direct = false
				}
				if direct && slices.Contains(parent.Args, ast.Expr(x)) {
					if id, ok := parent.Fun.(*ast.Ident); ok {
						p := at(id.Pos())
						use.argumentOf = CallSite{Location{p.Filename, p.Line}, id.Name}
					}
				}
			}
			calls = append(calls, candidate{x, use})
		}
		return true
	})
	for _, c := range calls {
		a := accesses[c.call]
		if len(a) == 0 {
			facts.calls = append(facts.calls, c.use)
			continue
		}
		for _, x := range a {
			if len(facts.calls) >= 512 {
				facts.truncated = true
				break
			}
			u := c.use
			// The accessor may be called before a conditional or callback
			// that actually consumes the field.
			u.Callback = u.Callback || x.callback
			if x.branch != "" {
				u.Branch = x.branch
			}
			u.Field, u.Write, u.FieldLine = x.field, x.write, at(x.pos).Line
			u.Consumer = x.consumer
			facts.calls = append(facts.calls, u)
		}
	}
	return facts
}

func isConversion(s string) bool {
	switch s {
	case "append", "len", "cap", "copy", "make", "new", "min", "max", "clear", "delete", "real", "imag", "complex", "close", "recover", "string", "rune", "byte", "bool", "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "float32", "float64":
		return true
	}
	return false
}

func (inv *Inventory) linkDependencies(g *goRegistrations) {
	inv.goFacts = map[ActionHelper]*goFacts{}
	for sym, f := range g.facts {
		loc := g.declarations[sym]
		if loc.Line == 0 {
			continue
		}
		owner := ActionHelper{loc, sym.name}
		inv.goFacts[owner] = f
		for i := range f.calls {
			u := &f.calls[i]
			u.Caller = owner
			if u.local == "" {
				continue
			}
			target := goSymbol{sym.pkg, u.local}
			if location := g.declarations[target]; location.Line > 0 {
				u.Declaration = &ActionHelper{location, u.local}
				if !slices.Contains(g.calls[sym], u.local) && len(g.calls[sym]) < 256 && sym != target {
					g.calls[sym] = append(g.calls[sym], u.local)
				}
			}
		}
	}
}
