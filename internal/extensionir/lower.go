package extensionir

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
)

// The reader implements a closed language of source events. New rules
// combine those events. A partial read cannot drop an unsupported branch,
// call or side effect, even when a type or name looks familiar.
type reader struct {
	set      *token.FileSet
	w        *Witness
	a        Authority
	receiver *ast.Object
	fields   map[string]int
	outputs  map[*ast.Object]int
	pending  *ast.Object
	used     map[int]bool
	rule     Rule
	base     Binding
}

func lower(x Sample, w *Witness, a Authority) (Rule, Binding, error) {
	b := &reader{set: token.NewFileSet(), w: w, a: a, fields: map[string]int{}, outputs: map[*ast.Object]int{}, used: map[int]bool{}, rule: Rule{Version: 1}}
	f, err := parser.ParseFile(b.set, w.File, x.Source, 0)
	if err != nil {
		return Rule{}, Binding{}, err
	}
	for _, v := range f.Decls {
		fn, ok := v.(*ast.FuncDecl)
		if !ok || b.line(fn) != w.Line || symbol(fn) != w.Symbol {
			continue
		}
		if fn.Recv == nil || len(fn.Recv.List) != 1 || len(fn.Recv.List[0].Names) != 1 || fn.Recv.List[0].Names[0].Obj == nil ||
			fn.Type.Results == nil || fn.Type.Results.NumFields() != 1 || !builtin(fn.Type.Results.List[0].Type, "error") {
			return Rule{}, Binding{}, errors.New("need a method with one error exit")
		}
		b.receiver = fn.Recv.List[0].Names[0].Obj
		for i, s := range x.Inputs {
			if s.Name == "" || !token.IsIdentifier(s.Field) || b.fields[s.Field] != 0 || !slices.Contains([]string{"string", "int64", "bool"}, s.Type) || slices.ContainsFunc(x.Inputs[:i], func(v Input) bool { return v.Name == s.Name }) {
				return Rule{}, Binding{}, errors.New("ambiguous or unsupported parser slot")
			}
			b.fields[s.Field] = i + 1
			b.rule.Inputs = append(b.rule.Inputs, Slot{s.Type, s.Required})
		}
		b.base.Slots = slices.Clone(x.Inputs)
		for _, s := range fn.Body.List {
			if err := b.statement(s); err != nil {
				return Rule{}, Binding{}, fmt.Errorf("%s:%d: %w", w.File, b.line(s), err)
			}
		}
		if len(b.used) != len(w.Sites) {
			return Rule{}, Binding{}, errors.New("unaccounted typed call")
		}
		return b.rule, b.base, nil
	}
	return Rule{}, Binding{}, errors.New("missing method")
}

func (b *reader) line(n ast.Node) int { return b.set.PositionFor(n.Pos(), false).Line }
func builtin(n ast.Node, name string) bool {
	id, ok := n.(*ast.Ident)
	return ok && id.Name == name && id.Obj == nil
}

func (b *reader) emit(x ast.Node, n Pattern) {
	b.base.Lines = append(b.base.Lines, b.line(x))
	b.rule.Program = append(b.rule.Program, n)
}

func (b *reader) member(x ast.Expr) string {
	s, ok := x.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	id, ok := s.X.(*ast.Ident)
	if !ok || id.Obj != b.receiver {
		return ""
	}
	return s.Sel.Name
}

func (b *reader) reference(x ast.Expr) (Reference, error) {
	if index := b.fields[b.member(x)]; index != 0 {
		return Reference{Input: index}, nil
	}
	if id, ok := x.(*ast.Ident); ok && id.Obj != nil && b.outputs[id.Obj] != 0 {
		return Reference{Result: b.outputs[id.Obj]}, nil
	}
	return Reference{}, errors.New("expected parser field or bound result")
}

func (b *reader) call(n ast.Node, x ast.Expr, kind string, out bool) error {
	c, ok := x.(*ast.CallExpr)
	if !ok || c.Ellipsis.IsValid() {
		return errors.New("expected fixed invocation")
	}
	s, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return errors.New("expected typed selector")
	}
	site := slices.IndexFunc(b.w.Sites, func(site Site) bool { return site.Line == b.line(s.Sel) && site.Name == s.Sel.Name })
	if site < 0 || b.used[site] {
		return fmt.Errorf("unresolved selector %s", s.Sel.Name)
	}
	u := b.w.Sites[site]
	p, ok := b.a.Ports[u.API]
	if !ok || u.Type != p.Signature || p.Key != u.API || !b.a.allows(p) || out != (p.Output != "") {
		return errors.New("no matching signature and grant")
	}
	b.used[site] = true
	port := slices.IndexFunc(b.rule.Ports, func(q Protocol) bool { return q.Key == p.Key })
	if port < 0 {
		port = len(b.rule.Ports)
		b.rule.Ports = append(b.rule.Ports, p)
	}
	node := Pattern{Kind: kind, Port: port + 1}
	if kind == "release" {
		ref, err := b.reference(s.X)
		if err != nil || ref.Result == 0 || len(c.Args) != 0 {
			return errors.New("cleanup must refer to a prior result")
		}
		node.Args = append(node.Args, ref)
	} else if service := b.member(s.X); service == "" || service != b.a.Services[u.API] {
		return errors.New("unresolved service receiver")
	}
	for _, arg := range c.Args {
		ref, err := b.reference(arg)
		if err != nil {
			return err
		}
		node.Args = append(node.Args, ref)
	}
	b.emit(n, node)
	return nil
}

func (b *reader) statement(stmt ast.Stmt) error {
	switch s := stmt.(type) {
	case *ast.IfStmt:
		if s.Init != nil || s.Else != nil || len(s.Body.List) != 1 {
			return errors.New("unsupported conditional scope")
		}
		ret, ok := s.Body.List[0].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			return errors.New("not a single early exit")
		}
		if b.pending != nil {
			cmp, ok := s.Cond.(*ast.BinaryExpr)
			if !ok || cmp.Op != token.NEQ || !builtin(cmp.Y, "nil") {
				return errors.New("need an error guard")
			}
			lhs, lok := cmp.X.(*ast.Ident)
			rhs, rok := ret.Results[0].(*ast.Ident)
			if !lok || !rok || lhs.Obj != b.pending || rhs.Obj != b.pending {
				return errors.New("different error checked or returned")
			}
			b.emit(s, Pattern{Kind: "propagate"})
			b.pending = nil
			return nil
		}
		if !builtin(ret.Results[0], "nil") {
			return errors.New("unknown early exit")
		}
		kind, cond := "skip-if", s.Cond
		if not, ok := s.Cond.(*ast.UnaryExpr); ok && not.Op == token.NOT {
			kind, cond = "skip-unless", not.X
		}
		ref, err := b.reference(cond)
		if err != nil {
			return err
		}
		b.emit(s, Pattern{Kind: kind, Args: []Reference{ref}})
	case *ast.AssignStmt:
		if b.pending != nil || s.Tok != token.DEFINE || len(s.Rhs) != 1 || len(s.Lhs) < 1 || len(s.Lhs) > 2 {
			return errors.New("ambiguous assignment")
		}
		failure, ok := s.Lhs[len(s.Lhs)-1].(*ast.Ident)
		if !ok || failure.Obj == nil || failure.Name == "_" || b.outputs[failure.Obj] != 0 || failure.Obj == b.receiver {
			return errors.New("need a distinct error binding")
		}
		if err := b.call(s, s.Rhs[0], "invoke", len(s.Lhs) == 2); err != nil {
			return err
		}
		b.pending = failure.Obj
		if len(s.Lhs) == 2 {
			result, ok := s.Lhs[0].(*ast.Ident)
			if !ok || result.Obj == nil || result.Obj.Decl != s || result.Obj == b.pending || result.Name == "_" {
				return errors.New("need a new result binding")
			}
			b.outputs[result.Obj] = len(b.rule.Program)
		}
	case *ast.DeferStmt:
		return b.call(s, s.Call, "release", false)
	case *ast.ReturnStmt:
		if len(s.Results) != 1 {
			return errors.New("expected a terminal operation")
		}
		return b.call(s, s.Results[0], "return", false)
	default:
		return fmt.Errorf("unresolved control or operation %T", stmt)
	}
	return nil
}
