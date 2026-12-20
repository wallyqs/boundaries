package extensionir

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

// TerminalPorts identifies trusted leaf effects of a command framework.
// No exported wrapper, command or diagnostic string is named in the kit.
type TerminalPorts struct {
	Receiver string
	Session  string
	Report   string
	Stop     string
}

// InspectTermination verifies a public variadic forwarding wrapper and its
// body at the pinned version. An unfamiliar guard, argument permutation,
// extra operation or exit order makes it ineligible even if a few examples
// happen to print the expected text.
func InspectTermination(wrapper, method *ast.FuncDecl, ports TerminalPorts) (string, error) {
	bad := fmt.Errorf("unresolved diagnostic forwarding or termination")
	if wrapper == nil || wrapper.Recv != nil || method == nil || method.Recv == nil || len(method.Recv.List) != 1 || method.Body == nil || wrapper.Body == nil ||
		len(wrapper.Body.List) != 1 || method.Type.Results != nil || wrapper.Type.Results != nil || method.Type.TypeParams != nil || wrapper.Type.TypeParams != nil {
		return "", bad
	}
	id := func(e ast.Expr) string {
		if n, ok := e.(*ast.Ident); ok {
			return n.Name
		}
		return ""
	}
	recv := method.Recv.List[0]
	ptr, ok := recv.Type.(*ast.StarExpr)
	if !ok || id(ptr.X) != ports.Receiver || len(recv.Names) != 1 {
		return "", bad
	}
	self := recv.Names[0].Name
	call := func(s ast.Stmt, receiver, name string, n int) *ast.CallExpr {
		v, ok := s.(*ast.ExprStmt)
		if !ok {
			return nil
		}
		x, ok := v.X.(*ast.CallExpr)
		if !ok || len(x.Args) != n {
			return nil
		}
		sel, ok := x.Fun.(*ast.SelectorExpr)
		if !ok || id(sel.X) != receiver || sel.Sel.Name != name {
			return nil
		}
		return x
	}
	params := func(f *ast.FuncDecl) []string {
		var names []string
		for i, a := range f.Type.Params.List {
			if len(a.Names) != 1 {
				return nil
			}
			names = append(names, a.Names[0].Name)
			if i == len(f.Type.Params.List)-1 {
				ell, ok := a.Type.(*ast.Ellipsis)
				if !ok {
					return nil
				}
				iface, ok := ell.Elt.(*ast.InterfaceType)
				if id(ell.Elt) != "any" && (!ok || len(iface.Methods.List) != 0) {
					return nil
				}
			} else if i == len(f.Type.Params.List)-2 {
				if id(a.Type) != "string" {
					return nil
				}
			} else if id(a.Type) != "error" {
				return nil
			}
		}
		return names
	}
	args, local := params(wrapper), params(method)
	if len(args) != len(local) || len(args) < 2 || len(args) > 3 {
		return "", bad
	}
	forward := call(wrapper.Body.List[0], ports.Session, method.Name.Name, len(args))
	if forward == nil || !forward.Ellipsis.IsValid() {
		return "", bad
	}
	for i, s := range args {
		if id(forward.Args[i]) != s {
			return "", bad
		}
	}
	// Abstract execution of the full input partition. The same primitive
	// is recognized through early returns, nested conditions, alternative
	// local names and optional temporary variables. No source template
	// or number of statements identifies a helper.
	const label, problem = "\x00label", "\x00error"
	kind := Diagnostic
	if len(args) == 3 {
		kind = ConditionalDiagnostic
	}
	for _, failed := range []bool{false, true} {
		for _, prefix := range []string{"", label} {
			m := terminalMachine{
				receiver: self, ports: ports,
				env:    map[string]string{local[len(local)-1]: "\x00rest", local[len(local)-2]: prefix},
				budget: 128,
			}
			expected := prefix
			if kind == ConditionalDiagnostic {
				cause := "\x00nil"
				if failed {
					cause = problem
					if expected != "" {
						expected += ": "
					}
					expected += problem
				}
				m.env[local[0]] = cause
			}
			if !m.eval(method.Body.List) {
				return "", bad
			}
			if kind == ConditionalDiagnostic && !failed {
				if m.exit || m.output != nil {
					return "", bad
				}
			} else if !m.exit || len(m.output) != 1 || m.output[0] != expected {
				return "", bad
			}
		}
	}
	return kind, nil
}

type terminalMachine struct {
	receiver       string
	ports          TerminalPorts
	env            map[string]string
	budget         int
	output         []string
	exit, returned bool
}

func (m *terminalMachine) value(e ast.Expr) (string, bool) {
	m.budget--
	if m.budget < 0 {
		return "", false
	}
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		if x.Name == "nil" {
			return "\x00nil", true
		}
		v, ok := m.env[x.Name]
		return v, ok
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			v, err := strconv.Unquote(x.Value)
			return v, err == nil && len(v) <= 64 && !strings.ContainsRune(v, 0)
		}
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			a, ok := m.value(x.X)
			b, ok2 := m.value(x.Y)
			if ok && ok2 && len(a)+len(b) <= 256 {
				return a + b, true
			}
		}
	case *ast.CallExpr:
		if receiver, name := terminalTarget(x); receiver == "fmt" && name == "Sprintf" {
			return m.format(x)
		}
	}
	return "", false
}
func terminalTarget(c *ast.CallExpr) (string, string) {
	if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
		if recv, ok := sel.X.(*ast.Ident); ok {
			return recv.Name, sel.Sel.Name
		}
	}
	return "", ""
}
func (m *terminalMachine) format(c *ast.CallExpr) (string, bool) {
	if len(c.Args) == 0 {
		return "", false
	}
	value, ok := m.value(c.Args[0])
	if !ok {
		return "", false
	}
	for _, a := range c.Args[1:] {
		arg, ok := m.value(a)
		if !ok {
			return "", false
		}
		if c.Ellipsis.IsValid() {
			return value, len(c.Args) == 2 && arg == "\x00rest" && !strings.Contains(value, "%")
		}
		left, right, ok := strings.Cut(value, "%s")
		if !ok || strings.Contains(left, "%") {
			return "", false
		}
		value = left + arg + right
		if len(value) > 256 {
			return "", false
		}
	}
	return value, !strings.Contains(value, "%")
}
func (m *terminalMachine) eval(body []ast.Stmt) bool {
	for _, item := range body {
		m.budget--
		if m.budget < 0 || m.returned || m.exit {
			return false
		}
		switch s := item.(type) {
		case *ast.IfStmt:
			c, ok := ast.Unparen(s.Cond).(*ast.BinaryExpr)
			if !ok || s.Init != nil || c.Op != token.EQL && c.Op != token.NEQ {
				return false
			}
			a, ok := m.value(c.X)
			b, ok2 := m.value(c.Y)
			// A partition is exhaustive only for empty-string and nil tests.
			if !ok || !ok2 || !(a == "" || b == "" || a == "\x00nil" || b == "\x00nil") {
				return false
			}
			if (a == b) == (c.Op == token.EQL) {
				if !m.eval(s.Body.List) {
					return false
				}
			} else if s.Else != nil {
				block, ok := s.Else.(*ast.BlockStmt)
				if !ok || !m.eval(block.List) {
					return false
				}
			}
			if m.returned || m.exit {
				return true
			}
		case *ast.AssignStmt:
			if len(s.Lhs) != 1 || len(s.Rhs) != 1 || s.Tok != token.ASSIGN && s.Tok != token.DEFINE {
				return false
			}
			id, ok := s.Lhs[0].(*ast.Ident)
			if !ok || id.Name == m.receiver || id.Name == "nil" || id.Name == "fmt" {
				return false
			}
			_, declared := m.env[id.Name]
			if declared != (s.Tok == token.ASSIGN) {
				return false
			}
			v, ok := m.value(s.Rhs[0])
			if !ok {
				return false
			}
			m.env[id.Name] = v
		case *ast.ReturnStmt:
			if len(s.Results) != 0 {
				return false
			}
			m.returned = true
		case *ast.ExprStmt:
			c, ok := s.X.(*ast.CallExpr)
			if !ok {
				return false
			}
			recv, op := terminalTarget(c)
			if recv != m.receiver {
				return false
			}
			switch op {
			case m.ports.Report:
				v, ok := m.format(c)
				if !ok {
					return false
				}
				m.output = append(m.output, v)
			case m.ports.Stop:
				if len(c.Args) != 1 || c.Ellipsis.IsValid() {
					return false
				}
				code, ok := c.Args[0].(*ast.BasicLit)
				if !ok || code.Kind != token.INT || code.Value != "1" {
					return false
				}
				m.exit = true
			default:
				return false
			}
		default:
			return false
		}
	}
	return true
}

func DiagnosticType(f *types.Func, kind string) bool {
	sig := f.Signature()
	args := sig.Params()
	if sig.Recv() != nil || !sig.Variadic() || sig.Results().Len() != 0 || sig.TypeParams().Len() != 0 || args.Len() < 2 {
		return false
	}
	last, ok := args.At(args.Len() - 1).Type().(*types.Slice)
	if !ok || !types.Identical(last.Elem(), types.Universe.Lookup("any").Type()) || !types.Identical(args.At(args.Len()-2).Type(), types.Typ[types.String]) {
		return false
	}
	if kind == Diagnostic {
		return args.Len() == 2
	}
	return kind == ConditionalDiagnostic && args.Len() == 3 && types.Identical(args.At(0).Type(), types.Universe.Lookup("error").Type())
}
