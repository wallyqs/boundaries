// Package extensionir describes evidence from which a worker may learn
// compiler rules. Inspection has no authority to execute a host operation.
package extensionir

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"slices"
	"strings"
)

// A Site comes from the type-checked inventory, never from an LM. A
// lexical match alone must not turn a selector into a host operation.
type Site struct {
	Line         int    `json:"line"`
	Name         string `json:"selector"`
	API          string `json:"api"`
	Type         string `json:"signature"`
	MethodValues []int  `json:"method_values,omitempty"`
}

type Declaration struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Symbol string `json:"symbol"`
	Sites  []Site `json:"typed_calls"`
}

// A step is an indexed source fact. Branches are signed enclosing step
// numbers (negative for an else). Calls inside a closure or defer are
// identified explicitly. The index alone is not an execution schedule.
type Step struct {
	Kind     string   `json:"kind"`
	Selector string   `json:"selector,omitempty"`
	Forms    []string `json:"operands,omitempty"`
	Line     int      `json:"line"`
	End      int      `json:"end,omitempty"`
	Branches []int    `json:"under,omitempty"`
	Shape    string   `json:"shape_sha256"`
	Site     int      `json:"site,omitempty"` // one-based into Declaration.Sites
	Args     []string `json:"arguments_sha256,omitempty"`
}

type Witness struct {
	Declaration
	End        int       `json:"end"`
	FileDigest string    `json:"source_sha256"`
	Body       string    `json:"structure_sha256"`
	Template   string    `json:"template_sha256"`
	Steps      []Step    `json:"steps"`
	Exclusion  Exclusion `json:"counterexample"`
}

// The exclusion is an actual alternate AST. It tests a nearby invalid
// mapping without executing a changed oracle or retaining source text.
type Exclusion struct {
	Step   int    `json:"step"`
	Change string `json:"change"`
	Body   string `json:"structure_sha256"`
}

func sum(b []byte) string {
	digest := sha256.Sum256(b)
	return hex.EncodeToString(digest[:])
}

func hashNode(n ast.Node) string {
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), n); err != nil {
		return ""
	}
	return sum(b.Bytes())
}

func symbol(d *ast.FuncDecl) string {
	if d.Recv == nil {
		return d.Name.Name
	}
	if len(d.Recv.List) != 1 {
		return ""
	}
	var t ast.Expr = d.Recv.List[0].Type
	if p, ok := t.(*ast.StarExpr); ok {
		t = p.X
	}
	if i, ok := t.(*ast.Ident); ok {
		return i.Name + "." + d.Name.Name
	}
	return ""
}

// Normalize bound local names only. Never rename selector names, package
// bindings or constants. Invented names are checked against free identifiers.
func normalize(d *ast.FuncDecl) {
	prefix := "_bound_"
	used := map[string]bool{}
	ast.Inspect(d, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			used[id.Name] = true
		}
		return true
	})
	for {
		collision := false
		for name := range used {
			if strings.HasPrefix(name, prefix) {
				collision = true
				break
			}
		}
		if !collision {
			break
		}
		prefix += "_"
	}
	names := map[*ast.Object]string{}
	ast.Inspect(d, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok || id.Obj == nil || id.Name == "_" {
			return true
		}
		decl, ok := id.Obj.Decl.(ast.Node)
		if !ok || decl.Pos() < d.Pos() || decl.End() > d.End() {
			return true
		}
		if _, ok := names[id.Obj]; !ok {
			names[id.Obj] = fmt.Sprintf("%s%d", prefix, len(names))
		}
		id.Name = names[id.Obj]
		return true
	})
	d.Name.Name = prefix + "action"
}

// Inspect requires an exact declaration and uniquely resolves every site.
// Hashes commit to conditions, constants and all unsupported statements,
// including ones not represented by a separate event.
func Inspect(src []byte, d Declaration) (*Witness, error) {
	if len(src) > 512<<10 || len(d.Sites) > 128 || !fs.ValidPath(d.File) || !strings.HasSuffix(d.File, ".go") || d.Symbol == "" || d.Line <= 0 {
		return nil, errors.New("invalid or oversized source evidence")
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, d.File, src, 0)
	if err != nil {
		return nil, fmt.Errorf("parse indexed Go source: %w", err)
	}
	line := func(p token.Pos) int { return fset.PositionFor(p, false).Line }
	var fn *ast.FuncDecl
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if !ok || line(fd.Pos()) != d.Line || symbol(fd) != d.Symbol {
			continue
		}
		if fn != nil {
			return nil, errors.New("ambiguous declaration")
		}
		fn = fd
	}
	if fn == nil || fn.Body == nil {
		return nil, errors.New("missing pinned declaration at indexed line")
	}
	if line(fn.End())-d.Line > 1200 {
		return nil, errors.New("declaration exceeds inspection limit")
	}
	d.Sites = slices.Clone(d.Sites)
	w := &Witness{Declaration: d, FileDigest: sum(src), End: line(fn.End())}
	binding := map[*ast.CallExpr]int{}
	for i, site := range d.Sites {
		if site.Line < d.Line || site.Line > w.End || site.Name == "" || site.API == "" || site.Type == "" {
			return nil, errors.New("missing typed call evidence")
		}
		var hits []*ast.CallExpr
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var id *ast.Ident
			switch x := c.Fun.(type) {
			case *ast.SelectorExpr:
				id = x.Sel
			case *ast.Ident:
				id = x
			}
			if id != nil && id.Name == site.Name && (line(id.Pos()) == site.Line || line(c.Pos()) == site.Line) {
				hits = append(hits, c)
			}
			return true
		})
		if len(hits) != 1 || binding[hits[0]] != 0 {
			return nil, fmt.Errorf("expected one typed occurrence of %s at %d", site.Name, site.Line)
		}
		binding[hits[0]] = i + 1
	}
	normalize(fn)
	w.Body = hashNode(fn)
	w.Template = w.template(fn, binding)
	var invert *ast.IfStmt
	var invertIndex, callIndex int
	var alternate *ast.CallExpr
	var under []int
	var failure error
	// Record evaluated subexpressions before the enclosing call and error
	// exits after the returned expression. Unsupported flow stays explicit.
	add := func(kind string, n ast.Node, expr ast.Node) int {
		if len(w.Steps) >= 768 {
			failure = errors.New("too many steps in declaration")
			return 0
		}
		s := Step{Kind: kind, Line: line(n.Pos()), End: line(n.End()), Branches: slices.Clone(under), Shape: hashNode(expr)}
		if c, ok := n.(*ast.CallExpr); ok {
			s.Site = binding[c]
			switch x := ast.Unparen(c.Fun).(type) {
			case *ast.SelectorExpr:
				s.Selector = x.Sel.Name
			case *ast.Ident:
				s.Selector = x.Name
			}
			for _, arg := range c.Args {
				s.Forms = append(s.Forms, operandForm(arg))
				s.Args = append(s.Args, hashNode(arg))
			}
		}
		if s.Shape == "" {
			failure = errors.New("unresolved source step")
		}
		w.Steps = append(w.Steps, s)
		return len(w.Steps)
	}
	var walk func(ast.Node)
	arm := func(index int, n ast.Node) { under = append(under, index); walk(n); under = under[:len(under)-1] }
	walk = func(root ast.Node) {
		if root == nil || failure != nil {
			return
		}
		ast.Inspect(root, func(n ast.Node) bool {
			if failure != nil {
				return false
			}
			switch x := n.(type) {
			case *ast.IfStmt:
				walk(x.Init)
				walk(x.Cond)
				idx := add("if", x, x.Cond)
				if invert == nil {
					invert, invertIndex = x, idx
				}
				arm(idx, x.Body)
				if x.Else != nil {
					arm(-idx, x.Else)
				}
				return false
			case *ast.ReturnStmt:
				for _, value := range x.Results {
					walk(value)
				}
				add("return", x, x)
				return false
			case *ast.CallExpr:
				walk(x.Fun)
				for _, arg := range x.Args {
					walk(arg)
				}
				idx := add("call", x, x)
				if alternate == nil || binding[alternate] == 0 && binding[x] != 0 {
					alternate, callIndex = x, idx
				}
				return false
			case *ast.DeferStmt:
				arm(add("defer", x, x), x.Call)
				return false
			case *ast.GoStmt:
				arm(add("go", x, x), x.Call)
				return false
			case *ast.FuncLit:
				arm(add("closure", x, x.Type), x.Body)
				return false
			case *ast.SwitchStmt:
				walk(x.Init)
				walk(x.Tag)
				arm(add("switch", x, x), x.Body)
				return false
			case *ast.TypeSwitchStmt:
				walk(x.Init)
				walk(x.Assign)
				arm(add("type-switch", x, x), x.Body)
				return false
			case *ast.SelectStmt:
				arm(add("select", x, x), x.Body)
				return false
			case *ast.CaseClause:
				idx := add("case", x, x)
				for _, c := range x.List {
					walk(c)
				}
				for _, v := range x.Body {
					arm(idx, v)
				}
				return false
			case *ast.CommClause:
				idx := add("communication", x, x)
				walk(x.Comm)
				for _, v := range x.Body {
					arm(idx, v)
				}
				return false
			case *ast.ForStmt:
				walk(x.Init)
				walk(x.Cond)
				idx := add("for", x, x)
				arm(idx, x.Body)
				arm(idx, x.Post)
				return false
			case *ast.RangeStmt:
				walk(x.X)
				arm(add("range", x, x), x.Body)
				return false
			case *ast.BranchStmt:
				add("jump", x, x)
				return false
			case *ast.SendStmt:
				walk(x.Chan)
				walk(x.Value)
				add("send", x, x)
				return false
			case *ast.UnaryExpr:
				if x.Op == token.ARROW {
					walk(x.X)
					add("receive", x, x)
					return false
				}
			case *ast.BinaryExpr:
				if x.Op == token.LAND || x.Op == token.LOR {
					walk(x.X)
					arm(add(x.Op.String(), x, x.X), x.Y)
					return false
				}
			}
			return true
		})
	}
	walk(fn.Body)
	if failure != nil {
		return nil, failure
	}
	switch {
	case invert != nil:
		invert.Cond = &ast.UnaryExpr{Op: token.NOT, X: &ast.ParenExpr{X: invert.Cond}}
		w.Exclusion = Exclusion{invertIndex, "invert-guard", hashNode(fn)}
	case alternate != nil:
		if len(alternate.Args) >= 2 && hashNode(alternate.Args[0]) != hashNode(alternate.Args[1]) {
			alternate.Args[0], alternate.Args[1] = alternate.Args[1], alternate.Args[0]
			w.Exclusion = Exclusion{callIndex, "swap-arguments", hashNode(fn)}
		} else {
			alternate.Fun = ast.NewIdent("_differentOperation")
			w.Exclusion = Exclusion{callIndex, "replace-call", hashNode(fn)}
		}
	default:
		return nil, errors.New("no distinguishing site for a counterexample")
	}
	if w.Body == "" || w.Body == w.Exclusion.Body || w.Exclusion.Body == "" {
		return nil, errors.New("inconclusive counterexample")
	}
	return w, nil
}

func (w *Witness) Digest() string { b, _ := json.Marshal(w); return sum(b) }

// Replay trusts the live inventory d and pinned bytes, not the cached span.
func (w *Witness) Replay(src []byte, d Declaration) error {
	now, err := Inspect(src, d)
	if err != nil {
		return err
	}
	if w == nil || now.Digest() != w.Digest() {
		return errors.New("stale or altered source witness")
	}
	return nil
}

// Operand forms are the vocabulary for inferring alignment across
// invocations. Values remain sealed by the argument digests.
func operandForm(x ast.Expr) string {
	switch x := ast.Unparen(x).(type) {
	case *ast.BasicLit:
		return "literal." + x.Kind.String()
	case *ast.Ident:
		if x.Obj == nil {
			switch x.Name {
			case "true", "false":
				return "literal.bool"
			case "nil":
				return "literal.nil"
			}
		}
		return "binding"
	case *ast.SelectorExpr:
		return "field"
	case *ast.CallExpr:
		return "application"
	case *ast.FuncLit:
		return "closure"
	case *ast.CompositeLit:
		return "record"
	case *ast.BinaryExpr:
		return "binary." + x.Op.String()
	case *ast.UnaryExpr:
		return "unary." + x.Op.String()
	case *ast.IndexExpr:
		return "index"
	case *ast.SliceExpr:
		return "slice"
	case *ast.StarExpr:
		return "indirect"
	}
	return "unresolved"
}

// Declarations includes void methods that cannot themselves be sampled
// as pure functions. Their callbacks and cleanup still need proof.
func Declarations(file string, src []byte) []Declaration {
	if !fs.ValidPath(file) || len(src) > 512<<10 || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
		return nil
	}
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, file, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	var out []Declaration
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || symbol(fn) == "" {
			continue
		}
		out = append(out, Declaration{File: file, Line: set.PositionFor(fn.Pos(), false).Line, Symbol: symbol(fn)})
	}
	return out
}
