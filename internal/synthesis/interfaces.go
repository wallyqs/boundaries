// Package synthesis describes public interfaces independently of the
// languages of the oracle and the generated packages.
package synthesis

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const InventoryPath = "docs/INTERFACES.json"
const PlanPath = "docs/SYNTHESIS-PLAN.json"

type Inventory struct {
	Version      int         `json:"version"`
	Digest       string      `json:"oracle_digest"`
	Languages    []string    `json:"languages"`
	Packages     []string    `json:"packages"`
	Build        []string    `json:"build"`
	Dependencies []string    `json:"dependencies"`
	EntryPoints  []Location  `json:"entry_points"`
	Tests        []string    `json:"tests"`
	Examples     []string    `json:"examples"`
	Schemas      []string    `json:"schemas"`
	Operations   []Operation `json:"operations"`
	// Rebuilt from the pin for every proof, never read from a saved plan.
	goCalls  map[ActionHelper][]ActionHelper
	goFacts  map[ActionHelper]*goFacts
	Blockers []string `json:"blockers,omitempty"`
}

type Location struct {
	Source string `json:"source"`
	Line   int    `json:"line"`
}

type Parameter struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Default  string `json:"default,omitempty"`
	Kind     string `json:"kind,omitempty"`
	Short    string `json:"short,omitempty"`
	Required bool   `json:"required,omitempty"`
	Line     int    `json:"line,omitempty"`
}

// A registration identifies the public interface. An action and declaration
// identify the behavior to probe. Neither establishes executable support.
type Operation struct {
	Location
	ID           string          `json:"id"`
	Surface      string          `json:"surface"`
	Language     string          `json:"language"`
	Name         string          `json:"name"`
	Aliases      []string        `json:"aliases,omitempty"`
	Signature    string          `json:"signature"`
	Action       string          `json:"action,omitempty"`
	Wrappers     []ActionWrapper `json:"wrappers,omitempty"`
	Helpers      []ActionHelper  `json:"helpers,omitempty"`
	Declaration  *Location       `json:"declaration,omitempty"`
	End          int             `json:"end,omitempty"`
	Inputs       []Parameter     `json:"inputs,omitempty"`
	Returns      string          `json:"returns,omitempty"`
	Observations []string        `json:"observations"`
	Dependencies []string        `json:"dependencies,omitempty"`
	Effects      []string        `json:"effects,omitempty"`
	Evidence     []Location      `json:"evidence,omitempty"`
	Uncertain    string          `json:"uncertain,omitempty"`
}

var observations = map[string][]string{
	"application": {"stdout", "stderr", "exit_status"},
	"cli":         {"stdout", "stderr", "exit_status", "effects"},
	"library":     {"return", "exception", "state"},
	"http":        {"status", "headers", "body", "state"},
	"parser":      {"value", "diagnostic", "position"},
	"protocol":    {"transcript", "state", "timing"},
	"terminal":    {"screen", "focus", "events"},
}

func (inv *Inventory) Lookup(id string) *Operation {
	for i := range inv.Operations {
		if inv.Operations[i].ID == id {
			return &inv.Operations[i]
		}
	}
	return nil
}

func compact(list []string) []string {
	slices.Sort(list)
	return slices.Compact(list)
}

// Inspect only parses the in-memory source snapshot. In particular, never
// import the package, run its build system or execute an upstream test.
func Inspect(ctx context.Context, digest string, files map[string][]string) (*Inventory, error) {
	inv := &Inventory{Version: 1, Digest: digest}
	python := map[string]string{}
	registrations := newGoRegistrations()
	names := slices.Sorted(maps.Keys(files))
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		base := path.Base(name)
		switch base {
		case "go.mod", "Cargo.toml", "pyproject.toml", "setup.cfg", "setup.py", "requirements.txt", "package.json", "Makefile", "Taskfile.yml", "Gemfile", "CMakeLists.txt":
			inv.Build = append(inv.Build, name)
		}
		if slices.Contains([]string{".proto", ".graphql", ".g4", ".ebnf", ".avsc", ".xsd"}, path.Ext(name)) || strings.Contains(strings.ToLower(base), "openapi.") {
			inv.Schemas = append(inv.Schemas, name)
		}
		example := strings.Contains("/"+name, "/examples/") || strings.HasPrefix(base, "example")
		test := strings.HasSuffix(name, "_test.go") || strings.HasPrefix(base, "test_") || strings.HasSuffix(name, "_test.py") || strings.Contains("/"+name, "/tests/")
		if test {
			inv.Tests = append(inv.Tests, name)
		}
		if example {
			inv.Examples = append(inv.Examples, name)
		}
		lang := map[string]string{".go": "go", ".py": "python", ".rs": "rust", ".ts": "typescript", ".rb": "ruby", ".js": "javascript", ".c": "c", ".cpp": "cpp", ".java": "java"}[path.Ext(name)]
		if lang == "" {
			continue
		}
		inv.Languages = append(inv.Languages, lang)
		if test || example {
			continue
		}
		switch lang {
		case "go":
			inv.goFile(name, strings.Join(files[name], "\n"), registrations)
		case "python":
			if base != "setup.py" && base != "conftest.py" {
				python[name] = strings.Join(files[name], "\n")
			}
		}
	}
	registrations.link(inv)
	if len(python) > 0 {
		if err := inv.pythonFiles(ctx, python); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			inv.Blockers = append(inv.Blockers, err.Error())
		}
	}
	inv.Languages = compact(inv.Languages)
	inv.Packages = compact(inv.Packages)
	inv.Dependencies = compact(inv.Dependencies)
	// Preserve every entry point in a multi-binary checkout. Only a
	// configured compiler may select one for execution.
	for i := range inv.Operations {
		op := &inv.Operations[i]
		if op.Surface == "application" {
			op.ID = ApplicationID
			if len(inv.EntryPoints) > 1 {
				op.ID = "application:" + op.Source
			}
			op.Name = "application"
			op.Aliases = []string{"root", "entry point", "entrypoint", "binary"}
			op.Signature = "process(argv []string)"
			op.Inputs = []Parameter{{Name: "argv", Type: "[]string"}}
			op.Effects = []string{"process", "terminal"}
		}
	}
	if len(inv.Operations) == 0 && len(inv.Blockers) == 0 {
		inv.Blockers = append(inv.Blockers, fmt.Sprintf("no public interface analyzer matched %v; provide declarations or a project inventory", inv.Languages))
	}
	seen := map[string]int{}
	for i := range inv.Operations {
		o := &inv.Operations[i]
		o.Observations = observations[o.Surface]
		o.Dependencies = compact(o.Dependencies)
		if o.ID == "" {
			o.ID = o.Surface + ":" + o.Source + "#" + o.Name
		}
		if prev, ok := seen[o.ID]; ok {
			inv.Operations[prev].Uncertain = "ambiguous registration"
			o.Uncertain = "ambiguous registration"
			o.ID += fmt.Sprintf("@%s:%d", o.Source, o.Line)
		}
		seen[o.ID] = i
	}
	inv.findEvidence(files)
	return inv, nil
}

// Index references once. A reference is a lead for inspection, not a passing test.
func (inv *Inventory) findEvidence(files map[string][]string) {
	index := map[string][]int{}
	for i, o := range inv.Operations {
		keys := append(strings.Fields(o.Name), o.Aliases...)
		for _, k := range keys {
			if len(k) > 1 {
				index[k] = append(index[k], i)
			}
		}
	}
	for _, file := range slices.Concat(inv.Tests, inv.Examples) {
		for n, line := range files[file] {
			for _, word := range strings.FieldsFunc(line, func(r rune) bool {
				return r != '_' && r != '-' && !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
			}) {
				for _, i := range index[word] {
					o := &inv.Operations[i]
					loc := Location{file, n + 1}
					if len(o.Evidence) < 4 && !slices.Contains(o.Evidence, loc) {
						o.Evidence = append(o.Evidence, loc)
					}
				}
			}
		}
	}
}

func goText(set *token.FileSet, n ast.Node) string {
	if n == nil {
		return ""
	}
	var b bytes.Buffer
	if format.Node(&b, set, n) != nil {
		return ""
	}
	return b.String()
}

func literal(x ast.Expr) string {
	if lit, ok := x.(*ast.BasicLit); ok {
		if lit.Kind == token.STRING || lit.Kind == token.CHAR {
			s, _ := strconv.Unquote(lit.Value)
			return s
		}
		return lit.Value
	}
	return ""
}

func (inv *Inventory) goFile(name, body string, registrations *goRegistrations) {
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, name, body, 0)
	if err != nil {
		inv.Blockers = append(inv.Blockers, err.Error())
		return
	}
	line := func(n ast.Node) int { return set.PositionFor(n.Pos(), false).Line }
	pkg := path.Dir(name) + ":" + f.Name.Name
	inv.Packages = append(inv.Packages, pkg)
	var deps []string
	for _, im := range f.Imports {
		d := literal(im.Path)
		if d != "" {
			inv.Dependencies = append(inv.Dependencies, d)
			if strings.Contains(d, ".") {
				deps = append(deps, d)
			}
		}
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		loc := Location{name, line(fn)}
		sym := fn.Name.Name
		if fn.Recv != nil {
			sym = strings.TrimPrefix(goText(set, fn.Recv.List[0].Type), "*") + "." + sym
		}
		registrations.declare(pkg, sym, loc)
		if fn.Body != nil {
			registrations.facts[goSymbol{pkg, sym}] = inspectFunction(set, f, fn, body)
		}
		if f.Name.Name == "main" && sym == "main" {
			inv.EntryPoints = append(inv.EntryPoints, loc)
			op := Operation{Location: loc, Language: "go", Surface: "application", Action: "main", End: set.PositionFor(fn.End(), false).Line, Uncertain: "confirm this program accepts noninteractive CLI probes"}
			// Use selectors in source, never strings in comments or help text.
			if fn.Body != nil {
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok {
						pkg, ok := sel.X.(*ast.Ident)
						if !ok {
							return true
						}
						switch pkg.Name + "." + sel.Sel.Name {
						case "os.Args", "flag.Parse", "fisk.New", "cobra.Command", "kingpin.Parse":
							op.Uncertain = ""
						}
					}
					return op.Uncertain != ""
				})
			}
			inv.Operations = append(inv.Operations, op)
		}
		if ast.IsExported(fn.Name.Name) && (fn.Recv == nil || ast.IsExported(sym)) && f.Name.Name != "main" && !strings.Contains("/"+name, "/internal/") {
			op := Operation{Location: loc, Surface: "library", Language: "go", Name: sym, Signature: goText(set, fn.Type), End: set.PositionFor(fn.End(), false).Line, Dependencies: slices.Clone(deps)}
			for _, field := range fn.Type.Params.List {
				if len(field.Names) == 0 {
					op.Inputs = append(op.Inputs, Parameter{Type: goText(set, field.Type)})
				}
				for _, param := range field.Names {
					op.Inputs = append(op.Inputs, Parameter{Name: param.Name, Type: goText(set, field.Type)})
				}
			}
			if fn.Type.Results != nil {
				for _, r := range fn.Type.Results.List {
					op.Returns += goText(set, r.Type) + " "
				}
				op.Returns = strings.TrimSpace(op.Returns)
			}
			switch fn.Name.Name {
			case "Parse", "Unmarshal", "Decode":
				op.Surface = "parser"
			case "Update", "View", "Render":
				op.Surface = "terminal"
			case "Connect", "Handshake", "RoundTrip":
				op.Surface = "protocol"
			}
			if op.Surface != "library" {
				op.Uncertain = "confirm surface from implementation and tests"
			}
			inv.Operations = append(inv.Operations, op)
		}
		if fn.Body != nil {
			inv.registrations(set, name, fn, deps, registrations, pkg, sym)
		}
	}
}

// Follow a fluent registration once, from Command to Alias and Action,
// retaining the variable used to attach flags, arguments and subcommands.
func (inv *Inventory) registrations(set *token.FileSet, file string, fn *ast.FuncDecl, deps []string, g *goRegistrations, pkg, sym string) {
	vars := map[string]int{}
	types, params := registrationInputs(set, fn)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		var expr ast.Expr
		var bind string
		switch x := n.(type) {
		case *ast.CallExpr:
			g.observeCall(pkg, sym, x, vars, types)
			return true
		case *ast.ValueSpec:
			if x.Type != nil {
				for _, id := range x.Names {
					types[id.Name] = strings.TrimPrefix(goText(set, x.Type), "*")
				}
			}
			return true
		case *ast.AssignStmt:
			if len(x.Rhs) != 1 || len(x.Lhs) != 1 {
				return true
			}
			bind = goText(set, x.Lhs[0])
			expr = x.Rhs[0]
			if typ := registrationType(set, expr); typ != "" {
				types[bind] = typ
			} else if x.Tok == token.DEFINE {
				delete(types, bind)
			}
		case *ast.ExprStmt:
			expr = x.X
		default:
			return true
		}
		var chain []*ast.CallExpr
		for {
			call, ok := expr.(*ast.CallExpr)
			if !ok {
				break
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				break
			}
			chain = append(chain, call)
			expr = sel.X
		}
		if len(chain) == 0 {
			return true
		}
		owner := goText(set, expr)
		idx, exists := vars[owner]
		var field *Parameter
		for _, call := range slices.Backward(chain) {
			sel := call.Fun.(*ast.SelectorExpr)
			var value string
			if len(call.Args) > 0 {
				value = literal(call.Args[0])
			}
			loc := Location{file, set.PositionFor(call.Pos(), false).Line}
			switch sel.Sel.Name {
			case "Command", "Commandf", "HandleFunc", "Handle":
				if owner == "exec" || len(call.Args) < 2 {
					return true
				}
				kind := "cli"
				nameArg := -1
				if sel.Sel.Name != "Command" && sel.Sel.Name != "Commandf" {
					kind = "http"
				} else if name, ok := call.Args[0].(*ast.Ident); ok {
					if slot, ok := params[name.Name]; ok {
						nameArg = slot
					}
				}
				if value == "" && nameArg < 0 {
					return true
				}
				o := Operation{Location: loc, ID: kind + ":" + value, Name: value, Surface: kind, Signature: goText(set, call), Language: "go", Dependencies: slices.Clone(deps)}
				if kind == "cli" {
					o.Effects = []string{"process", "terminal"}
					g.command(len(inv.Operations), pkg, sym, owner, params, idx, exists, nameArg)
				} else {
					g.http[len(inv.Operations)] = pkg
					o.Action = goText(set, call.Args[1])
					o.Effects = []string{"http"}
				}
				idx, exists = len(inv.Operations), true
				inv.Operations = append(inv.Operations, o)
				if bind != "" {
					vars[bind] = idx
				}
			case "Alias", "Aliases":
				if exists {
					for _, a := range call.Args {
						if v := literal(a); v != "" {
							inv.Operations[idx].Aliases = append(inv.Operations[idx].Aliases, v)
						}
					}
				}
			case "Action":
				if exists && len(call.Args) > 0 {
					op := &inv.Operations[idx]
					op.Action, op.Wrappers = registrationAction(set, call.Args[0], types)
				}
			case "Flag", "Arg":
				if exists && value != "" {
					field = &Parameter{Name: value, Kind: strings.ToLower(sel.Sel.Name), Line: loc.Line}
				}
			case "Default":
				if field != nil {
					field.Default = value
				}
			case "Short":
				if field != nil {
					field.Short = value
				}
			case "Required":
				if field != nil {
					field.Required = true
				}
			default:
				if field != nil {
					field.Type = strings.TrimSuffix(sel.Sel.Name, "Var")
				}
			}
		}
		if exists && field != nil {
			inv.Operations[idx].Inputs = append(inv.Operations[idx].Inputs, *field)
		}
		return true
	})
}

//go:embed inspect.py
var pythonInspector string

func (inv *Inventory) pythonFiles(ctx context.Context, files map[string]string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	input, err := json.Marshal(files)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "python3", "-I", "-S", "-B", "-c", pythonInspector)
	cmd.Stdin = bytes.NewReader(input)
	var data struct {
		Packages   []string    `json:"packages"`
		Imports    []string    `json:"imports"`
		Entry      []Location  `json:"entry"`
		Operations []Operation `json:"operations"`
		Blockers   []string    `json:"blockers"`
	}
	result, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("Python AST inventory requires python3 >=3.9: %w", err)
	}
	if err := json.Unmarshal(result, &data); err != nil {
		return err
	}
	inv.Operations = append(inv.Operations, data.Operations...)
	inv.EntryPoints = append(inv.EntryPoints, data.Entry...)
	inv.Dependencies = append(inv.Dependencies, data.Imports...)
	inv.Packages = append(inv.Packages, data.Packages...)
	inv.Blockers = append(inv.Blockers, data.Blockers...)
	return nil
}
