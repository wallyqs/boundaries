package learn

import (
	"go/ast"
	"go/token"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Extract scenarios, not whole test files. A named table row or subtest
// gets its own location so a long test cannot hide all but its first case.
// Tests are never compiled or executed by this pass.
func testAnchors(file *ast.File, fset *token.FileSet, src string) []explorationAnchor {
	var anchors []explorationAnchor
	seen := map[int]bool{}
	excerpt := func(n ast.Node) string {
		return singleLine(src[fset.PositionFor(n.Pos(), false).Offset:fset.PositionFor(n.End(), false).Offset])
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil || fn.Type.Params.NumFields() != 1 || fn.Type.Results != nil {
			continue
		}
		name := fn.Name.Name
		suffix, test := strings.CutPrefix(name, "Test")
		r, _ := utf8.DecodeRuneInString(suffix)
		if !test || unicode.IsLower(r) {
			continue
		}
		param := fn.Type.Params.List[0]
		ptr, ok := param.Type.(*ast.StarExpr)
		if !ok || len(param.Names) != 1 {
			continue
		}
		typ, ok := ptr.X.(*ast.SelectorExpr)
		if !ok || typ.Sel.Name != "T" {
			continue
		}
		t := param.Names[0].Name
		add := func(n ast.Node, kind, evidence string) {
			line := fset.PositionFor(n.Pos(), false).Line
			if !seen[line] {
				seen[line] = true
				anchors = append(anchors, explorationAnchor{Line: line, Symbol: name, Kind: kind, Excerpt: clipTraceText(singleLine(evidence), 560)})
			}
		}
		var scenario func(ast.Node, string, string, *ast.BlockStmt)
		scenario = func(start ast.Node, kind, title string, body *ast.BlockStmt) {
			parts := []string{title}
			ast.Inspect(body, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.CompositeLit:
					// A table-driven test can carry many distinct inputs.
					for _, item := range v.Elts {
						kv, ok := item.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						k, ok := kv.Key.(*ast.Ident)
						val, literal := kv.Value.(*ast.BasicLit)
						if ok && strings.EqualFold(k.Name, "name") && literal && val.Kind == token.STRING {
							add(v, "testcase", excerpt(v))
							return false
						}
					}
				case *ast.IfStmt:
					if len(parts) < 6 && !genericErrorCheck(v.Cond) {
						parts = append(parts, "if "+clipTraceText(excerpt(v.Cond), 165))
					}
				case *ast.CallExpr:
					if sel, ok := v.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Run" && excerpt(sel.X) == t && len(v.Args) == 2 {
						if sub, ok := v.Args[1].(*ast.FuncLit); ok {
							scenario(v, "subtest", excerpt(v.Args[0]), sub.Body)
							return false
						}
					}
					if len(parts) < 6 && len(v.Args) >= 2 && excerpt(v.Args[0]) == t {
						if _, setup := v.Args[len(v.Args)-1].(*ast.FuncLit); !setup {
							parts = append(parts, clipTraceText(excerpt(v), 200))
						}
					}
				}
				return true
			})
			add(start, kind, strings.Join(parts, " | "))
		}
		scenario(fn, "test", name, fn.Body)
	}
	slices.SortStableFunc(anchors, func(a, b explorationAnchor) int { return a.Line - b.Line })
	return anchors
}
