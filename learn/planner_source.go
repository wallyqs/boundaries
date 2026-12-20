package learn

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/dspi/dspy"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

type sourceIndex struct {
	files       map[string][]string
	paths       []string
	read        map[string]map[int]bool
	goDecls     map[string][]sourceDeclaration
	cDecls      map[string][]sourceDeclaration
	effectDecls map[string][]synthesis.Location
}

type sourceDeclaration struct {
	Symbol         string `json:"symbol"`
	Line           int    `json:"line"`
	End            int    `json:"-"`
	Arity          int    `json:"-"`
	ByteParams     []int  `json:"-"`
	Method         bool   `json:"method,omitempty"`
	UsesReceiver   bool   `json:"-"`
	AcceptanceOnly bool   `json:"-"`
	Small          bool   `json:"-"`
	statement      statementLocation
	decisions      []cDecision
	calls          []cCall
	fileLocal      bool
}

func indexOracleSource(dir string) (*sourceIndex, error) {
	return indexSource(dir, false)
}

func indexSource(dir string, project bool) (*sourceIndex, error) {
	return indexSourceForProbe(dir, project, "")
}

// An explicitly selected command decision can be the observable output of a
// void function. Keep these out of ordinary value-returning IR discovery.
func indexSourceForProbe(dir string, project bool, focus string) (*sourceIndex, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	index := &sourceIndex{files: map[string][]string{}, read: map[string]map[int]bool{}, goDecls: map[string][]sourceDeclaration{}, cDecls: map[string][]sourceDeclaration{}}
	const maxFileSize = 256 << 10
	const maxIndexSize = 24 << 20
	total := 0
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if name != "." && (strings.HasPrefix(entry.Name(), ".") || slices.Contains(
				[]string{"vendor", "node_modules", "target", "testdata"}, entry.Name())) {
				return fs.SkipDir
			}
			return nil
		}
		metadata := project && (slices.Contains([]string{"go.mod", "Cargo.toml", "pyproject.toml", "setup.cfg", "requirements.txt", "package.json", "Makefile", "Taskfile.yml", "Gemfile", "CMakeLists.txt", "openapi.json", "openapi.yaml", "openapi.yml"}, entry.Name()) ||
			slices.Contains([]string{".graphql", ".proto", ".xsd", ".avsc", ".ebnf", ".g4"}, path.Ext(name)))
		if !entry.Type().IsRegular() || strings.HasPrefix(entry.Name(), ".") ||
			!metadata && !slices.Contains([]string{".go", ".py", ".ts", ".js", ".rs", ".rb", ".c", ".h", ".cpp", ".java", ".swift", ".kt", ".cs"}, path.Ext(name)) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxFileSize || int64(total)+info.Size() > maxIndexSize {
			return nil
		}
		data, err := fs.ReadFile(root.FS(), name)
		if err != nil {
			return err
		}
		total += len(data)
		index.paths = append(index.paths, name)
		index.files[name] = strings.Split(string(data), "\n")
		if path.Ext(name) == ".go" {
			index.goDecls[name] = goProbeDeclarations(name, data, focus)
		} else if !project && cSource(name) {
			index.cDecls[name] = cDeclarations(data)
		}
		return nil
	})
	return index, err
}

func (s *sourceIndex) searchTool() dspi.Tool {
	return dspy.Tool("search_oracle", "Find up to 15 case-insensitive literal matches in indexed oracle source. Search for one identifier or short phrase.", dspy.Args{"query": "string"}, func(args map[string]any) (any, error) {
		query, _ := args["query"].(string)
		query = strings.ToLower(strings.TrimSpace(query))
		if len(query) < 2 || len(query) > 120 {
			return nil, fmt.Errorf("provide a query between 2 and 120 bytes")
		}
		matches := []string{}
		for _, name := range s.paths {
			for i, line := range s.files[name] {
				if strings.Contains(strings.ToLower(line), query) {
					matches = append(matches, fmt.Sprintf("%s:%d %s", name, i+1, excerptLine(line)))
					if len(matches) == 15 {
						return matches, nil
					}
				}
			}
		}
		return matches, nil
	})
}

func (s *sourceIndex) readTool() dspi.Tool {
	return dspy.Tool("read_oracle", "Read up to 60 source lines in an indexed oracle file from a one-based line number.", dspy.Args{"path": "string", "start": "integer"}, func(args map[string]any) (any, error) {
		name, _ := args["path"].(string)
		lines, ok := s.files[name]
		if !ok {
			return nil, fmt.Errorf("path is not an indexed oracle source file")
		}
		var start int
		switch n := args["start"].(type) {
		case int64:
			if n >= 1 && n <= int64(len(lines)) {
				start = int(n)
			}
		case float64:
			if n >= 1 && n <= float64(len(lines)) && float64(int(n)) == n {
				start = int(n)
			}
		case int:
			start = n
		}
		if start < 1 || start > len(lines) {
			return nil, fmt.Errorf("start must be a valid one-based oracle line number")
		}
		return s.readLines(name, start), nil
	})
}

func (s *sourceIndex) readSymbolTool() dspi.Tool {
	return dspy.Tool("read_oracle_symbol", "Find and read an exact Go function, Go method or C function definition. Supply a function name or Receiver.method. Returns the canonical symbol, path and declaration line to submit.", dspy.Args{"symbol": "string"}, func(args map[string]any) (any, error) {
		symbol, _ := args["symbol"].(string)
		symbol = strings.TrimSpace(symbol)
		if symbol == "" || len(symbol) > 120 {
			return nil, fmt.Errorf("provide a function name or Receiver.method")
		}
		matches := []map[string]any{}
		for _, name := range s.paths {
			for _, decl := range s.declarations(name) {
				if decl.matches(symbol) {
					matches = append(matches, map[string]any{
						"symbol": decl.Symbol, "source": name, "line": decl.Line,
						"method": decl.Method, "excerpt": s.readLines(name, decl.Line),
					})
					if len(matches) == 5 {
						return matches, nil
					}
				}
			}
		}
		return matches, nil
	})
}

func (s *sourceIndex) readLines(name string, start int) string {
	return s.readRange(name, start, start+59)
}

func (s *sourceIndex) readRange(name string, start, end int) string {
	if s.read[name] == nil {
		s.read[name] = map[int]bool{}
	}
	lines := s.files[name]
	var output strings.Builder
	for i := start - 1; i < min(len(lines), end, start+59); i++ {
		s.read[name][i+1] = true
		fmt.Fprintf(&output, "%d %s\n", i+1, excerptLine(lines[i]))
	}
	return output.String()
}

func excerptLine(line string) string {
	runes := []rune(strings.TrimRight(line, "\r"))
	if len(runes) > 240 {
		return string(runes[:240]) + "…"
	}
	return string(runes)
}

// declaration resolves a candidate to an inspected declaration. The exact
// location wins, or a unique inspected name can correct a stale line number.
func (s *sourceIndex) declaration(source string, line int, symbol string) (sourceDeclaration, bool) {
	if path.Ext(source) != ".go" && !cSource(source) {
		ok := s.read[source][line] && strings.Contains(s.files[source][line-1], symbol)
		return sourceDeclaration{Symbol: symbol, Line: line, Arity: -1}, ok
	}
	var match sourceDeclaration
	count := 0
	for _, decl := range s.declarations(source) {
		if !s.read[source][decl.Line] || !decl.matches(symbol) {
			continue
		}
		if decl.Line == line {
			return decl, true
		}
		match = decl
		count++
	}
	return match, count == 1
}

func (d sourceDeclaration) matches(symbol string) bool {
	if d.statement.parent != "" {
		return d.Symbol == symbol
	}
	_, short, qualified := strings.Cut(d.Symbol, ".")
	return d.Symbol == symbol || (qualified && short == symbol)
}

func goDeclarations(source string, data []byte) []sourceDeclaration {
	return goProbeDeclarations(source, data, "")
}

func goProbeDeclarations(source string, data []byte, focus string) []sourceDeclaration {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, source, data, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	var declarations []sourceDeclaration
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Type.Results == nil && focus == "" {
			continue
		}
		arity, byteParams := goParameterShape(fn.Type.Params)
		symbol := fn.Name.Name
		var receiverVar string
		if fn.Recv != nil {
			receiver := goReceiverName(fn.Recv.List[0].Type)
			if receiver == "" {
				continue
			}
			symbol = receiver + "." + symbol
			if names := fn.Recv.List[0].Names; len(names) != 0 && names[0].Name != "_" {
				receiverVar = names[0].Name
			}
			if arity >= 0 {
				arity++
			}
			for i := range byteParams {
				byteParams[i]++
			}
		}
		if fn.Type.Results == nil && !namesSymbol(focus, symbol) {
			continue
		}
		usesReceiver, needsAcceptance, usesEffects := goProbeTraits(fn.Body, receiverVar)
		line := fset.PositionFor(fn.Pos(), false).Line
		end := fset.PositionFor(fn.End(), false).Line
		declarations = append(declarations, sourceDeclaration{
			Symbol: symbol, Line: line, End: end,
			Arity: arity, ByteParams: byteParams, Method: fn.Recv != nil,
			UsesReceiver: usesReceiver, AcceptanceOnly: needsAcceptance,
			Small: !usesEffects && fn.Body != nil && end-line < 25,
		})
	}
	return declarations
}

func goProbeTraits(body *ast.BlockStmt, receiver string) (usesReceiver, needsAcceptance, usesEffects bool) {
	if body == nil {
		return false, false, false
	}
	ast.Inspect(body, func(node ast.Node) bool {
		switch expr := node.(type) {
		case *ast.Ident:
			usesReceiver = usesReceiver || receiver != "" && expr.Name == receiver
		case *ast.CallExpr:
			var name string
			switch target := expr.Fun.(type) {
			case *ast.Ident:
				name = target.Name
			case *ast.SelectorExpr:
				name = target.Sel.Name
				if pkg, ok := target.X.(*ast.Ident); ok {
					switch pkg.Name {
					case "survey":
						needsAcceptance = needsAcceptance || strings.HasPrefix(name, "Ask")
					case "nats", "natscontext":
						needsAcceptance = needsAcceptance || name == "Connect"
					case "time":
						usesEffects = usesEffects || slices.Contains([]string{"Now", "Sleep", "Since", "Until"}, name)
					case "os", "rand":
						usesEffects = true
					case "fisk":
						usesEffects = usesEffects || strings.HasPrefix(name, "Fatal")
					}
				}
			}
			switch name {
			case "connectAndSetup", "connectAndAskStream", "prepareHelper", "prepareHelperWithoutContext", "askConfirmation":
				needsAcceptance = true
			}
		}
		return true
	})
	return usesReceiver, needsAcceptance, usesEffects
}

func goReceiverName(t ast.Expr) string {
	if pointer, ok := t.(*ast.StarExpr); ok {
		t = pointer.X
	}
	switch indexed := t.(type) {
	case *ast.IndexExpr:
		t = indexed.X
	case *ast.IndexListExpr:
		t = indexed.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// A registered probe can expose different inputs than the source method.
// Some adapters combine a named receiver with unnamed arguments, which Go
// accepts as a type after removing the synthetic receiver parameter name.
func goProbeParameters(signature string) (*ast.FieldList, []string) {
	expr, err := parser.ParseExpr(signature)
	receiver := strings.HasPrefix(signature, "func(receiver ")
	if err != nil && receiver {
		expr, err = parser.ParseExpr("func(" + strings.TrimPrefix(signature, "func(receiver "))
	}
	fn, ok := expr.(*ast.FuncType)
	if err != nil || !ok {
		return nil, nil
	}
	var fields []string
	if receiver && len(fn.Params.List) > 0 {
		if shape, ok := fn.Params.List[0].Type.(*ast.StructType); ok {
			for _, f := range shape.Fields.List {
				if _, optional := f.Type.(*ast.StarExpr); optional || f.Tag != nil {
					continue
				}
				for _, name := range f.Names {
					fields = append(fields, name.Name)
				}
			}
		}
	}
	return fn.Params, fields
}

func goParameterShape(params *ast.FieldList) (int, []int) {
	arity := 0
	var byteParams []int
	for _, param := range params.List {
		if _, variadic := param.Type.(*ast.Ellipsis); variadic {
			return -1, byteParams
		}
		count := max(1, len(param.Names))
		if array, ok := param.Type.(*ast.ArrayType); ok && array.Len == nil {
			if element, ok := array.Elt.(*ast.Ident); ok && (element.Name == "byte" || element.Name == "uint8") {
				for i := range count {
					byteParams = append(byteParams, arity+i)
				}
			}
		}
		arity += count
	}
	return arity, byteParams
}
