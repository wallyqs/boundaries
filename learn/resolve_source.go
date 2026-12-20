package learn

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// Independently check the receiver, registrations and conditional writes
// before the first model call. A matching name or a line number in a
// diagnostic is not proof that an assignment belongs to this branch.
func checkProjection(src *sourceIndex, i *synthesis.Inspection, o synthesis.Offer) error {
	file := i.Action.Source
	lines := src.files[file]
	fs := token.NewFileSet()
	tree, err := parser.ParseFile(fs, file, strings.Join(lines, "\n"), parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	line := func(n ast.Node) int { return fs.PositionFor(n.Pos(), false).Line }
	var fn *ast.FuncDecl
	for _, d := range tree.Decls {
		if f, ok := d.(*ast.FuncDecl); ok && line(f) == i.Action.Line {
			fn = f
			break
		}
	}
	if fn == nil || fn.Recv == nil || len(fn.Recv.List) != 1 || len(fn.Recv.List[0].Names) != 1 || fn.Body == nil || fs.PositionFor(fn.End(), false).Line != o.Context.End {
		return fmt.Errorf("missing pinned action body for %s", i.Action.Symbol)
	}
	recv := fn.Recv.List[0].Names[0].Name
	ident := func(x ast.Expr) string {
		if id, ok := x.(*ast.Ident); ok {
			return id.Name
		}
		return ""
	}
	field := func(x ast.Expr) string {
		if sel, ok := x.(*ast.SelectorExpr); ok && ident(sel.X) == recv {
			return sel.Sel.Name
		}
		return ""
	}
	// Resolve the exact parser invocation, destination and original input
	// name. A second field with the same scalar type is not interchangeable.
	slots := map[string]synthesis.InputEvidence{}
	for _, s := range i.Fields {
		if s.Site.Source != file || s.Site.Line < 1 || s.Site.Line > len(lines) || s.Receiver == "" || slots[s.Receiver].Input != "" {
			return fmt.Errorf("ambiguous field reference %s", s.Member)
		}
		matched := 0
		ast.Inspect(tree, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok || line(c) != s.Site.Line || len(c.Args) == 0 || len(c.Args) != 1 && s.Site.Call != "EnumVar" || c.Ellipsis.IsValid() {
				return true
			}
			f, ok := c.Fun.(*ast.SelectorExpr)
			ptr, addr := c.Args[0].(*ast.UnaryExpr)
			if !ok || f.Sel.Name != s.Site.Call || !addr || ptr.Op != token.AND {
				return true
			}
			m, ok := ptr.X.(*ast.SelectorExpr)
			if !ok || m.Sel.Name != s.Receiver {
				return true
			}
			var defaults []string
			for node, ok := f.X.(*ast.CallExpr); ok; {
				method, yes := node.Fun.(*ast.SelectorExpr)
				if !yes || len(node.Args) == 0 {
					break
				}
				if method.Sel.Name == "Default" {
					v, literal := node.Args[0].(*ast.BasicLit)
					if !literal || v.Kind != token.STRING || len(node.Args) != 1 || defaults != nil {
						break
					}
					value, err := strconv.Unquote(v.Value)
					if err != nil {
						break
					}
					defaults = []string{value}
				}
				if method.Sel.Name == "Flag" || method.Sel.Name == "Arg" {
					if v, ok := node.Args[0].(*ast.BasicLit); ok && v.Value == strconv.Quote(s.Input) && (s.Position > 0) == (method.Sel.Name == "Arg") && slices.Equal(defaults, s.Default) {
						matched++
					}
					break
				}
				node, ok = method.X.(*ast.CallExpr)
			}
			return true
		})
		if matched != 1 {
			return fmt.Errorf("unresolved registration for %s", s.Member)
		}
		slots[s.Receiver] = s
	}
	var writes []synthesis.ConditionalWrite
	// Follow the actual locals. A matching method on a different object
	// cannot prove that the acquired resource was used or released.
	var resource, options string
	closed, request := false, false
	var incomplete bool
	tr := o.Live.Projection.Transform
	sawSwitch, sawFilter := false, false
	casts, constants := 0, 0
	server := func(e ast.Expr) string {
		if sel, ok := e.(*ast.SelectorExpr); ok && ident(sel.X) == "server" {
			return sel.Sel.Name
		}
		return ""
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SwitchStmt:
			if tr == nil || tr.Choice == nil || sawSwitch || options == "" || request || x.Init != nil || field(x.Tag) != tr.Choice.Input || !verifySwitch(x, options, tr.Choice) {
				incomplete = true
			}
			sawSwitch = true
			return false
		case *ast.RangeStmt:
			if tr == nil || tr.Skip == nil || sawFilter || !request || !verifyFilter(x, recv, ident(x.Value), tr.Skip) {
				incomplete = true
			}
			sawFilter = true
			return false
		case *ast.FuncLit, *ast.GoStmt, *ast.ForStmt, *ast.SelectStmt:
			incomplete = true
			return false
		case *ast.AssignStmt:
			if x.Tok != token.DEFINE || len(x.Rhs) != 1 {
				break
			}
			switch value := x.Rhs[0].(type) {
			case *ast.CallExpr:
				if method := field(value.Fun); method != "" && strings.HasSuffix(o.Live.Projection.Setup.Symbol, "."+method) {
					if resource != "" || len(x.Lhs) != 2 || len(value.Args) != 0 {
						incomplete = true
						break
					}
					resource = ident(x.Lhs[0])
				}
			case *ast.CompositeLit:
				if options != "" || len(x.Lhs) != 1 || !closed {
					incomplete = true
					break
				}
				options = ident(x.Lhs[0])
			}
		case *ast.CallExpr:
			sel, ok := x.Fun.(*ast.SelectorExpr)
			if !ok {
				if !slices.Contains(o.Evidence, synthesis.CallSite{Location: synthesis.Location{Source: file, Line: line(x)}, Call: ident(x.Fun)}) {
					incomplete = true
				}
				return true
			}
			name := sel.Sel.Name
			if name == o.Live.Method && line(sel.Sel) == o.Context.Effects[0].Site.Line {
				request = closed && ident(sel.X) == resource && options != "" && len(x.Args) == 1 && ident(x.Args[0]) == options
			} else if field(sel) != "" && strings.HasSuffix(o.Live.Projection.Setup.Symbol, "."+name) {
				if resource == "" || closed {
					incomplete = true
				}
			} else if !slices.Contains(o.Evidence, synthesis.CallSite{Location: synthesis.Location{Source: file, Line: line(sel.Sel)}, Call: name}) {
				incomplete = true
			}
		case *ast.DeferStmt:
			sel, ok := x.Call.Fun.(*ast.SelectorExpr)
			if closed || resource == "" || !ok || ident(sel.X) != resource || sel.Sel.Name != "Close" || len(x.Call.Args) != 0 {
				incomplete = true
				return false
			}
			closed = true
		case *ast.KeyValueExpr:
			if tr != nil {
				key := ident(x.Key)
				if cast := tr.Casts[key]; cast != "" {
					call, ok := x.Value.(*ast.CallExpr)
					if !ok || server(call.Fun) != cast || len(call.Args) != 1 || call.Ellipsis.IsValid() || !slices.Contains(slots[field(call.Args[0])].Fields, key) {
						incomplete = true
					}
					casts++
				} else if constant, ok := tr.Constants[key]; ok {
					if ident(x.Value) != strconv.FormatBool(constant) {
						incomplete = true
					}
					constants++
				} else if _, ok := x.Value.(*ast.Ident); ok {
					incomplete = true
				}
			}
			if name := field(x.Value); name != "" {
				slot, known := slots[name]
				key := ident(x.Key)
				if !known || key == "" || !slices.Contains(slot.Fields, key) && i.Parts.Event.Computed[key] != slot.Member {
					incomplete = true
				}
			}
		case *ast.IfStmt:
			if x.Init != nil || x.Else != nil || len(x.Body.List) == 0 {
				incomplete = true
				return false
			}
			if _, ok := x.Body.List[0].(*ast.ReturnStmt); ok {
				return true
			}
			w := synthesis.ConditionalWrite{Before: resource == ""}
			expr := x.Cond
			if b, ok := expr.(*ast.BinaryExpr); ok && (b.Op == token.LOR || b.Op == token.LAND) {
				w.Operator, w.Right = b.Op.String(), field(b.Y)
				expr = b.X
			}
			if b, ok := expr.(*ast.BinaryExpr); ok && b.Op == token.NEQ {
				lit, ok := b.Y.(*ast.BasicLit)
				if !ok || lit.Value != `""` {
					incomplete = true
					return false
				}
				w.Nonempty = true
				expr = b.X
			}
			w.Left = field(expr)
			for _, stmt := range x.Body.List {
				row, ok := stmt.(*ast.AssignStmt)
				if !ok || row.Tok != token.ASSIGN || len(row.Lhs) != 1 || len(row.Rhs) != 1 {
					incomplete = true
					continue
				}
				left, ok := row.Lhs[0].(*ast.SelectorExpr)
				if !ok {
					incomplete = true
					continue
				}
				if w.Before {
					if ident(left.X) != recv {
						incomplete = true
					}
				} else if parent, ok := left.X.(*ast.SelectorExpr); !ok || options == "" || ident(parent.X) != options || parent.Sel.Name != o.Live.Projection.Nested {
					incomplete = true
				}
				w.Location = synthesis.Location{Source: file, Line: line(row)}
				w.Target = left.Sel.Name
				w.Value = field(row.Rhs[0])
				switch v := row.Rhs[0].(type) {
				case *ast.Ident:
					w.Value = v.Name
				case *ast.BasicLit:
					w.Value = v.Value
				}
				if w.Left == "" || w.Value == "" || w.Operator != "" && w.Right == "" {
					incomplete = true
				}
				writes = append(writes, w)
			}
		}
		return true
	})
	if tr != nil && (sawSwitch != (tr.Choice != nil) || sawFilter != (tr.Skip != nil) || constants != len(tr.Constants) || casts != len(tr.Casts)) {
		incomplete = true
	}
	if incomplete || !request || !slices.Equal(i.Writes, writes) {
		return fmt.Errorf("unverified dispatch, conditional field or cleanup for %s", i.Action.Symbol)
	}
	return nil
}

func verifySwitch(sw *ast.SwitchStmt, local string, ch *synthesis.EnumChoice) bool {
	if len(sw.Body.List) != len(ch.Cases)+1 || ch.Default == "" || ch.Field == "" {
		return false
	}
	seen := map[string]bool{}
	for _, stmt := range sw.Body.List {
		c, ok := stmt.(*ast.CaseClause)
		if !ok || len(c.Body) != 1 || len(c.List) > 1 {
			return false
		}
		label, want := "", ch.Default
		if len(c.List) > 0 {
			lit, ok := c.List[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return false
			}
			v, err := strconv.Unquote(lit.Value)
			if err != nil || v == "" {
				return false
			}
			label, want = v, ch.Cases[v]
		}
		a, ok := c.Body[0].(*ast.AssignStmt)
		if !ok || a.Tok != token.ASSIGN || len(a.Lhs) != 1 || len(a.Rhs) != 1 || seen[label] || want == "" {
			return false
		}
		seen[label] = true
		l, ok := a.Lhs[0].(*ast.SelectorExpr)
		r, valid := a.Rhs[0].(*ast.SelectorExpr)
		if !ok || !valid || l.Sel.Name != ch.Field || r.Sel.Name != want {
			return false
		}
		x, ok := l.X.(*ast.Ident)
		y, valid := r.X.(*ast.Ident)
		if !ok || !valid || x.Name != local || y.Name != "server" {
			return false
		}
	}
	return seen[""]
}

func verifyFilter(loop *ast.RangeStmt, recv, row string, filter *synthesis.EmptyFilter) bool {
	if row == "" || row == recv || !token.IsIdentifier(filter.Input) || !ast.IsExported(filter.Count) {
		return false
	}
	expr := fmt.Sprintf(`package p;func f(){for _,%[1]s:=range responses{
		if %[2]s.%[3]s && (%[1]s.Data==nil || %[1]s.Data.%[4]s==0){continue}
		j,err:=json.Marshal(%[1]s); if err!=nil{return err}; fmt.Println(string(j))
	}}`, row, recv, filter.Input, filter.Count)
	tree, err := parser.ParseFile(token.NewFileSet(), "", expr, parser.SkipObjectResolution)
	if err != nil {
		return false
	}
	var expected, actual bytes.Buffer
	return format.Node(&expected, token.NewFileSet(), tree.Decls[0].(*ast.FuncDecl).Body.List[0]) == nil && format.Node(&actual, token.NewFileSet(), loop) == nil && bytes.Equal(expected.Bytes(), actual.Bytes())
}
