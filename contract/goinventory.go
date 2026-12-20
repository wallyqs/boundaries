package contract

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// InventoryGo lists the exported surface of the Go package in dir: functions,
// methods on exported types, types, constants and variables, with their
// signatures and source positions relative to the oracle root. Test files are
// skipped. This is the inventory NQ takes of nats.go, generalized.
func InventoryGo(dir, oracleRoot string) ([]*Symbol, error) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, parser.ParseComments)
	if err != nil {
		return nil, err
	}
	var symbols []*Symbol
	for _, pkg := range pkgs {
		if strings.HasSuffix(pkg.Name, "_test") {
			continue
		}
		var files []string
		for name := range pkg.Files {
			files = append(files, name)
		}
		sort.Strings(files)
		for _, name := range files {
			file := pkg.Files[name]
			for _, decl := range file.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if !d.Name.IsExported() {
						continue
					}
					id := d.Name.Name
					kind := "func"
					if d.Recv != nil && len(d.Recv.List) > 0 {
						recv := receiverName(d.Recv.List[0].Type)
						if recv == "" || !ast.IsExported(recv) {
							continue
						}
						id = recv + "." + d.Name.Name
						kind = "method"
					}
					symbols = append(symbols, &Symbol{ID: id, Kind: kind, Signature: render(fset, d.Type), Source: rel(oracleRoot, fset, d.Pos()), Line: fset.Position(d.Pos()).Line})
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch s := spec.(type) {
						case *ast.TypeSpec:
							if s.Name.IsExported() {
								symbols = append(symbols, &Symbol{ID: s.Name.Name, Kind: "type", Signature: typeKind(s.Type), Source: rel(oracleRoot, fset, s.Pos()), Line: fset.Position(s.Pos()).Line})
							}
						case *ast.ValueSpec:
							kind := "var"
							if d.Tok == token.CONST {
								kind = "const"
							}
							for _, n := range s.Names {
								if n.IsExported() {
									symbols = append(symbols, &Symbol{ID: n.Name, Kind: kind, Signature: render(fset, s.Type), Source: rel(oracleRoot, fset, n.Pos()), Line: fset.Position(n.Pos()).Line})
								}
							}
						}
					}
				}
			}
		}
	}
	sort.Slice(symbols, func(i, j int) bool { return symbols[i].ID < symbols[j].ID })
	return symbols, nil
}

func receiverName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return receiverName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return receiverName(t.X)
	case *ast.IndexListExpr:
		return receiverName(t.X)
	}
	return ""
}

func render(fset *token.FileSet, node ast.Node) string {
	if node == nil {
		return ""
	}
	var sb strings.Builder
	if err := printer.Fprint(&sb, fset, node); err != nil {
		return ""
	}
	return strings.Join(strings.Fields(sb.String()), " ")
}

func typeKind(expr ast.Expr) string {
	switch expr.(type) {
	case *ast.StructType:
		return "struct"
	case *ast.InterfaceType:
		return "interface"
	case *ast.FuncType:
		return "func"
	}
	return fmt.Sprintf("%T", expr)
}

func rel(root string, fset *token.FileSet, pos token.Pos) string {
	p := fset.Position(pos).Filename
	if r, err := filepath.Rel(root, p); err == nil && !strings.HasPrefix(r, "..") {
		return filepath.ToSlash(r)
	}
	return filepath.Base(p)
}
