package learn

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"strings"
)

// oracleSiblingDeclarations gives adapter proposals the declarations for Go
// identifiers that the selected function uses from other files in its package.
func oracleSiblingDeclarations(dir, name string, line int) string {
	if !fs.ValidPath(name) || path.Ext(name) != ".go" {
		return ""
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer root.Close()
	tree := root.FS()
	data, err := fs.ReadFile(tree, name)
	if err != nil {
		return ""
	}
	files := token.NewFileSet()
	parsed, err := parser.ParseFile(files, name, data, 0)
	if err != nil {
		return ""
	}
	var function *ast.FuncDecl
	for _, declaration := range parsed.Decls {
		if fn, ok := declaration.(*ast.FuncDecl); ok && files.Position(fn.Pos()).Line <= line && line <= files.Position(fn.End()).Line {
			function = fn
			break
		}
	}
	if function == nil {
		return ""
	}
	wanted := make(map[string]bool)
	for _, id := range parsed.Unresolved {
		if function.Pos() <= id.Pos() && id.Pos() < function.End() {
			wanted[id.Name] = true
		}
	}
	if len(wanted) == 0 {
		return ""
	}
	folder := path.Dir(name)
	entries, err := fs.ReadDir(tree, folder)
	if err != nil {
		return ""
	}
	var output strings.Builder
	for _, entry := range entries {
		sibling := path.Join(folder, entry.Name())
		if sibling == name || !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") ||
			path.Ext(sibling) != ".go" || strings.HasSuffix(sibling, "_test.go") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() > 256<<10 {
			continue
		}
		data, err := fs.ReadFile(tree, sibling)
		if err != nil {
			continue
		}
		file, err := parser.ParseFile(files, sibling, data, parser.SkipObjectResolution)
		if err != nil || file.Name.Name != parsed.Name.Name {
			continue
		}
		for _, decl := range file.Decls {
			switch declaration := decl.(type) {
			case *ast.FuncDecl:
				if declaration.Recv == nil && wanted[declaration.Name.Name] {
					writeOracleDependency(&output, files, data, declaration, sibling, "function")
				}
			case *ast.GenDecl:
				kind := declaration.Tok.String()
				if declaration.Lparen.IsValid() {
					kind += " declaration group"
				}
				for _, spec := range declaration.Specs {
					switch item := spec.(type) {
					case *ast.TypeSpec:
						if wanted[item.Name.Name] {
							writeOracleDependency(&output, files, data, item, sibling, kind)
						}
					case *ast.ValueSpec:
						for _, identifier := range item.Names {
							if wanted[identifier.Name] {
								writeOracleDependency(&output, files, data, item, sibling, kind)
								break
							}
						}
					}
				}
			}
		}
	}
	return output.String()
}

func writeOracleDependency(out *strings.Builder, files *token.FileSet, data []byte, node ast.Node, source, kind string) {
	start, end := files.Position(node.Pos()), files.Position(node.End())
	if end.Offset-start.Offset > 2048 || out.Len()+end.Offset-start.Offset > 8192 {
		return
	}
	fmt.Fprintf(out, "\n\n// %s:%d (%s)\n%s", source, start.Line, kind, data[start.Offset:end.Offset])
}
