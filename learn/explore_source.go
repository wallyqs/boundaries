package learn

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// An exploration anchor is a location the harness can substantiate, even
// when the current probe has no way to run the enclosing command. Only
// these IDs can be cited by the review model.
type explorationAnchor struct {
	Line     int      `json:"line"`
	Symbol   string   `json:"symbol"`
	Kind     string   `json:"kind"`
	Excerpt  string   `json:"excerpt"`
	Decision string   `json:"decision,omitempty"`
	Earlier  []string `json:"earlier_questions,omitempty"`
	// A grouped flag excerpt names the exact source line of each flag.
	// Keep those lines from the AST to validate individual citations.
	members []int
}

func (a explorationAnchor) cites(line int) bool {
	return a.Line == line || slices.Contains(a.members, line)
}

type explorationFile struct {
	name    string
	anchors []explorationAnchor
}

func explorationFiles(source *sourceIndex, rows []gate.MilestoneStatus, c *contract.Contract, reviewPaths []string, projections ...synthesis.ConsumerProjection) ([]explorationFile, error) {
	if symbolScope(rows) && len(reviewPaths) == 0 {
		return declaredReviews(source, rows, c)
	}
	var primary, fallback []string
	for _, r := range rows {
		if r.Discovery == nil {
			continue
		}
		for _, name := range discoveryPaths(source, r.Discovery) {
			if path.Ext(name) != ".go" || strings.HasSuffix(name, "_test.go") {
				continue
			}
			if fallbackSource(r.Discovery, name) {
				fallback = append(fallback, name)
			} else {
				primary = append(primary, name)
			}
		}
	}
	// Additional paths are explicitly review-only. Expand against the
	// pinned, bounded source index, never against the host filesystem.
	for _, name := range source.paths {
		for _, pattern := range reviewPaths {
			if ok, _ := path.Match(pattern, name); ok && path.Ext(name) == ".go" {
				fallback = append(fallback, name)
				break
			}
		}
	}
	// Exclude already reviewed declarations and individual statement probes.
	covered := map[string]map[int]bool{}
	for _, s := range c.Symbols {
		for target, claim := range s.Targets {
			if slices.ContainsFunc(projections, func(p synthesis.ConsumerProjection) bool { return p.Implemented(s, target) }) {
				continue
			}
			if claim != nil && (claim.Status == contract.Implemented || claim.Status == contract.Unsupported) {
				if covered[s.Source] == nil {
					covered[s.Source] = map[int]bool{}
				}
				covered[s.Source][s.Line] = true
			}
		}
	}
	var files []explorationFile
	seen := map[string]bool{}
	for _, name := range append(primary, fallback...) {
		if seen[name] {
			continue
		}
		seen[name] = true
		anchors, err := sourceAnchors(name, source.files[name], covered[name])
		if err != nil {
			return nil, err
		}
		files = append(files, explorationFile{name, anchors})
	}
	return files, nil
}

// sourceAnchors looks inside commands and effectful functions that the
// executable shortlist deliberately skips. No code from the oracle runs.
func sourceAnchors(name string, lines []string, covered map[int]bool) ([]explorationAnchor, error) {
	src := strings.Join(lines, "\n")
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return nil, err
	}
	if ast.IsGenerated(file) {
		return nil, nil
	}
	if strings.HasSuffix(name, "_test.go") {
		return testAnchors(file, fset, src), nil
	}
	var result []explorationAnchor
	line := func(n ast.Node) int { return fset.PositionFor(n.Pos(), false).Line }
	excerpt := func(n ast.Node) string {
		begin, end := fset.PositionFor(n.Pos(), false).Offset, fset.PositionFor(n.End(), false).Offset
		return singleLine(src[begin:end])
	}
	seen := map[int]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || covered[line(fn)] {
			continue
		}
		symbol := fn.Name.Name
		if fn.Recv != nil {
			receiver := goReceiverName(fn.Recv.List[0].Type)
			if receiver == "" {
				continue
			}
			symbol = receiver + "." + symbol
		}
		add := func(n ast.Node, kind, body string) {
			at := line(n)
			if seen[at] || covered[at] {
				return
			}
			seen[at] = true
			if len([]rune(body)) > 560 {
				body = string([]rune(body)[:560]) + "…"
			}
			result = append(result, explorationAnchor{Line: at, Symbol: symbol, Kind: kind, Excerpt: body})
		}
		first := len(result)
		// Group adjacent flag registrations by their owning command, so
		// the reviewer can discover precedence and combinations as well.
		type registration struct {
			start ast.Node
			names []string
			lines []int
		}
		var order []*registration
		flags := map[string]*registration{}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch stmt := n.(type) {
			case *ast.IfStmt:
				if covered[line(stmt)] {
					return true
				}
				cond := excerpt(stmt.Cond)
				if genericErrorCheck(stmt.Cond) || len(stmt.Body.List) == 0 {
					return true
				}
				// Include the decision and its first observable consequence.
				add(stmt, "branch", "if "+cond+" { "+excerpt(stmt.Body.List[0])+" }")
			case *ast.SwitchStmt:
				add(stmt, "choice", excerpt(stmt))
			case *ast.ForStmt:
				if stmt.Cond != nil {
					add(stmt, "iteration", excerpt(stmt))
				}
			case *ast.CallExpr:
				sel, ok := stmt.Fun.(*ast.SelectorExpr)
				if !ok || len(stmt.Args) == 0 || covered[line(stmt)] {
					return true
				}
				if !slices.Contains([]string{"Command", "Flag", "Arg"}, sel.Sel.Name) {
					return true
				}
				lit, ok := stmt.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(lit.Value)
				if err != nil || value == "" {
					return true
				}
				if sel.Sel.Name == "Flag" {
					owner := excerpt(sel.X)
					entry := fmt.Sprintf("--%s (%d)", value, line(stmt))
					if flags[owner] == nil || len(flags[owner].names) >= 10 || len(strings.Join(flags[owner].names, ", "))+2+len(entry) > 560 {
						flags[owner] = &registration{start: stmt}
						order = append(order, flags[owner])
					}
					flags[owner].names = append(flags[owner].names, entry)
					flags[owner].lines = append(flags[owner].lines, line(stmt))
				} else {
					add(stmt, "command", excerpt(stmt))
				}
			}
			return true
		})
		for _, group := range order {
			before := len(result)
			add(group.start, "flags", strings.Join(group.names, ", "))
			if len(result) > before {
				for _, n := range group.lines[1:] {
					if !seen[n] {
						result[before].members = append(result[before].members, n)
						seen[n] = true
					}
				}
			}
		}
		if len(result) == first && fn.Type.Results != nil && len(fn.Body.List) > 0 && line(fn)+32 >= fset.PositionFor(fn.End(), false).Line {
			add(fn, "function", excerpt(fn))
		}
	}
	// Keep flags and branches in source order within each review batch.
	slices.SortStableFunc(result, func(a, b explorationAnchor) int { return a.Line - b.Line })
	return result, nil
}

func genericErrorCheck(expr ast.Expr) bool {
	e, ok := expr.(*ast.BinaryExpr)
	if !ok || (e.Op != token.NEQ && e.Op != token.EQL) {
		return false
	}
	left, lok := e.X.(*ast.Ident)
	right, rok := e.Y.(*ast.Ident)
	return lok && rok && left.Name == "err" && right.Name == "nil"
}
