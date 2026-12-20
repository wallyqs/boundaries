package learn

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Projects can identify smaller behaviors such as flag declarations inside
// command setup. Keep these anchored to indexed, in-scope Go statements. The
// model can select them only after the project's preflight confirms support.
func discoverStatements(ctx context.Context, m *manifest.Manifest, index *sourceIndex, scope []string) error {
	if m.Goal == nil || m.Goal.AdapterRepair == nil || m.Goal.AdapterRepair.Discover == nil {
		return nil
	}
	var paths []string
	for _, name := range index.paths {
		if path.Ext(name) == ".go" && !strings.HasSuffix(name, "_test.go") && (len(scope) == 0 || slices.Contains(scope, name)) {
			paths = append(paths, name)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	var offers []struct {
		Symbol string `json:"symbol"`
		Source string `json:"source"`
		Line   int    `json:"line"`
	}
	if err := runProbeQuery(ctx, m, m.Goal.AdapterRepair.Discover, paths, &offers); err != nil {
		return err
	}
	seen := make(map[string]bool)
	additions := make(map[string][]sourceDeclaration)
	owners := make(map[string]map[int]statementLocation)
	for _, offer := range offers {
		filename := offer.Source
		if !slices.Contains(paths, filename) {
			return fmt.Errorf("statement %q is outside discovery scope", filename)
		}
		if owners[filename] == nil {
			owners[filename] = statementOwners(filename, index.files[filename])
		}
		location := owners[filename][offer.Line]
		parent := location.parent
		name := FuncNameFor(offer.Symbol)
		if parent == "" || !strings.HasPrefix(offer.Symbol, parent+".") || len(offer.Symbol) <= len(parent)+1 ||
			len(offer.Symbol) > 160 || !probeFunctionName.MatchString(name) || strings.ContainsAny(offer.Symbol, "/\n\r") {
			return fmt.Errorf("%q must identify a statement inside its parent function at %s:%d", offer.Symbol, filename, offer.Line)
		}
		if seen[name] || slices.ContainsFunc(index.goDecls[filename], func(d sourceDeclaration) bool {
			return d.Line == offer.Line || d.Symbol == offer.Symbol
		}) {
			return fmt.Errorf("duplicate statement or symbol %q at %s:%d", offer.Symbol, filename, offer.Line)
		}
		if location.isCondition(offer.Symbol) {
			if location.condition == "" {
				return fmt.Errorf("condition %q must identify an if statement without an initializer at %s:%d", offer.Symbol, filename, offer.Line)
			}
			location.end = location.conditionEnd
		} else if location.isChoice(offer.Symbol) {
			if location.caseHeaders == "" {
				return fmt.Errorf("choice %q must identify a switch without a tag or initializer at %s:%d", offer.Symbol, filename, offer.Line)
			}
		} else {
			location.condition = ""
			location.caseHeaders = ""
			if location.isSequence(offer.Symbol) {
				if location.sequenceEnd == 0 {
					return fmt.Errorf("sequence %q must start a run of guarded appends at %s:%d", offer.Symbol, filename, offer.Line)
				}
				location.end = location.sequenceEnd
			}
		}
		seen[name] = true
		delete(owners[filename], offer.Line)
		additions[filename] = append(additions[filename], sourceDeclaration{
			Symbol: offer.Symbol, Line: offer.Line, Arity: -1, statement: location,
		})
	}
	for filename, declarations := range additions {
		index.goDecls[filename] = append(index.goDecls[filename], declarations...)
	}
	return nil
}

type statementLocation struct {
	parent       string
	end          int
	condition    string
	conditionEnd int
	sequenceEnd  int
	caseHeaders  string
}

// The symbol preserves which part of a statement was measured, even when
// transcribing a saved plan after discovery has finished.
func (l statementLocation) isCondition(symbol string) bool {
	return strings.HasPrefix(symbol, l.parent+".condition.")
}

func (l statementLocation) isSequence(symbol string) bool {
	return strings.HasPrefix(symbol, l.parent+".sequence.")
}

func (l statementLocation) isChoice(symbol string) bool {
	return strings.HasPrefix(symbol, l.parent+".choice.")
}

// A choice observation identifies the selected field, without evaluating
// case bodies. Recover only its ordered headers from the pinned source.
func choiceExcerpt(sw *ast.SwitchStmt, fset *token.FileSet, src string) string {
	if sw.Init != nil || sw.Tag != nil || len(sw.Body.List) < 2 || len(sw.Body.List) > 8 {
		return ""
	}
	var out strings.Builder
	out.WriteString("switch {\n")
	for _, node := range sw.Body.List {
		c, ok := node.(*ast.CaseClause)
		if !ok || len(c.List) > 1 {
			return ""
		}
		pos := fset.PositionFor(c.Pos(), false)
		colon := fset.PositionFor(c.Colon, false)
		if colon.Offset-pos.Offset > 512 {
			return ""
		}
		out.WriteString(src[pos.Offset : colon.Offset+1])
		out.WriteByte('\n')
	}
	return out.String() + "}"
}

func statementOwners(filename string, lines []string) map[int]statementLocation {
	fset := token.NewFileSet()
	src := strings.Join(lines, "\n")
	file, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	owners := make(map[int]statementLocation)
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		owner := fn.Name.Name
		if fn.Recv != nil {
			owner = goReceiverName(fn.Recv.List[0].Type) + "." + owner
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch n.(type) {
			case *ast.ExprStmt, *ast.AssignStmt, *ast.IfStmt, *ast.SwitchStmt, *ast.ReturnStmt:
				line := fset.PositionFor(n.Pos(), false).Line
				if _, exists := owners[line]; exists {
					owners[line] = statementLocation{} // Multiple statements would share one candidate ID.
				} else {
					location := statementLocation{parent: owner, end: fset.PositionFor(n.End(), false).Line}
					if sw, ok := n.(*ast.SwitchStmt); ok {
						location.caseHeaders = choiceExcerpt(sw, fset, src)
					}
					if test, ok := n.(*ast.IfStmt); ok && test.Init == nil {
						start := fset.PositionFor(test.Cond.Pos(), false)
						end := fset.PositionFor(test.Cond.End(), false)
						if end.Offset-start.Offset <= 4096 && end.Line-line < 60 {
							location.condition = src[start.Offset:end.Offset]
							location.conditionEnd = end.Line
						}
					}
					owners[line] = location
				}
			}
			return true
		})
		// Derive the entire range from the pinned AST. A project can
		// offer the first line, but cannot choose an arbitrary end or
		// start halfway through the options for one slice.
		for rest := fn.Body.List; len(rest) > 0; {
			dest := guardedAppend(rest[0])
			n := 1
			for dest != "" && n < len(rest) && guardedAppend(rest[n]) == dest {
				n++
			}
			if n >= 2 && n <= 16 {
				first := fset.PositionFor(rest[0].Pos(), false)
				last := fset.PositionFor(rest[n-1].End(), false)
				loc := owners[first.Line]
				if loc.parent == owner && last.Line-first.Line < 60 && last.Offset-first.Offset <= 4096 {
					loc.sequenceEnd = last.Line
					owners[first.Line] = loc
				}
			}
			rest = rest[n:]
		}
	}
	return owners
}

func guardedAppend(stmt ast.Stmt) string {
	branch, ok := stmt.(*ast.IfStmt)
	if !ok || branch.Init != nil || branch.Else != nil || len(branch.Body.List) != 1 {
		return ""
	}
	a, ok := branch.Body.List[0].(*ast.AssignStmt)
	if !ok || a.Tok != token.ASSIGN || len(a.Lhs) != 1 || len(a.Rhs) != 1 {
		return ""
	}
	left, ok := a.Lhs[0].(*ast.Ident)
	call, isCall := a.Rhs[0].(*ast.CallExpr)
	if !ok || !isCall || len(call.Args) != 2 || call.Ellipsis.IsValid() {
		return ""
	}
	f, ok := call.Fun.(*ast.Ident)
	dst, isID := call.Args[0].(*ast.Ident)
	if !ok || f.Name != "append" || !isID || dst.Name != left.Name {
		return ""
	}
	return left.Name
}

// branchLocation is for a selected action path only. A callback case
// is not an independent candidate for unconstrained statement discovery.
// Keep the case body (and all other branches) outside the measurement.
func branchLocation(filename string, lines []string, line int, symbol string) statementLocation {
	normal := statementOwners(filename, lines)[line]
	if normal.condition != "" && normal.isCondition(symbol) {
		return normal
	}
	parent, _, ok := strings.Cut(symbol, ".condition.branch")
	if !ok {
		return normal
	}
	src := strings.Join(lines, "\n")
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, filename, src, 0)
	if err != nil {
		return statementLocation{}
	}
	var result statementLocation
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 || goReceiverName(fn.Recv.List[0].Type)+"."+fn.Name.Name != parent {
			continue
		}
		for _, b := range extensionir.CallbackBranches(fs, fn) {
			if b.Line != line || b.Symbol != symbol {
				continue
			}
			start, end := fs.PositionFor(b.Expression.Pos(), false), fs.PositionFor(b.Expression.End(), false)
			if b.Argument.Obj == nil || result.parent != "" || end.Offset-start.Offset > 512 {
				return statementLocation{}
			}
			result = statementLocation{parent: parent, end: end.Line, condition: src[start.Offset:end.Offset], conditionEnd: end.Line}
		}
	}
	return result
}
