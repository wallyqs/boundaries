package extensionir

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"strings"
)

// Go lowers a freshly projected program into a single expression. Only a
// validated parser slot can be connected to an external variable. There
// is no injection point for source snippets, precomputed fixture output
// or model-provided identifiers.
func (c *Code) Go(inputs map[string]string) (string, error) {
	if c == nil || len(c.body) == 0 {
		return "", errors.New("missing checked program")
	}
	var b strings.Builder
	if c.catch != "" {
		fmt.Fprintf(&b, "func()(failure error){\ndefer %s(&failure)\n", c.catch)
	} else {
		b.WriteString("func()error{\n")
	}
	if len(c.terminalSites) > 0 {
		if !validSymbol(c.terminalQuery) || !validSymbol(c.terminalStop) || !validSymbol(c.catch) {
			return "", errors.New("missing terminal scope preflight")
		}
		fmt.Fprintf(&b, "if %s() { %s() }\n", c.terminalQuery, c.terminalStop)
	}
	if c.fuel {
		b.WriteString("remaining := 1048576\n")
	}
	for i := len(c.records) - 1; i >= 0; i-- {
		fmt.Fprintf(&b, "type frame%d struct{\n", i+1)
		for _, f := range c.records[i].Fields {
			fmt.Fprintf(&b, "%s %s\n", f.Name, goTerm(f.Args[0]))
		}
		b.WriteString("}\n")
	}
	bound := map[string]bool{}
	if len(c.records) > 0 {
		b.WriteString("state := &frame1{}\n_ = state\n")
		for _, init := range c.setup {
			fmt.Fprintf(&b, "state.%s = %s\n", init.Name, goTerm(init.Args[0]))
		}
		for _, f := range c.records[0].Fields {
			if len(f.Args) < 2 {
				continue
			}
			key := f.Args[1].Name
			slot := inputs[key]
			if !token.IsIdentifier(slot) || slot == "_" || bound[slot] {
				return "", fmt.Errorf("invalid parser variable for %s", key)
			}
			bound[slot] = true
			fmt.Fprintf(&b, "state.%s = %s\n", f.Name, slot)
		}
	}
	if len(bound) != len(inputs) || len(c.inputs) != len(inputs) {
		return "", errors.New("unconsumed parser binding")
	}
	for i, f := range c.body {
		if i != 0 {
			fmt.Fprintf(&b, "var step%d func%s%s\n", i+1, goList(f.Parameters), goResults(f.Returns))
		}
	}
	for i, f := range c.body {
		if i != 0 {
			fmt.Fprintf(&b, "step%d = func%s%s%s\n", i+1, goList(f.Parameters), goResults(f.Returns), goTerm(f.Body))
		}
	}
	b.WriteString(goTerm(c.body[0].Body))
	b.WriteString("\n}()")
	source := b.String()
	if len(source) > 512<<10 {
		return "", errors.New("projected action exceeds output bound")
	}
	if _, err := parser.ParseExpr(source); err != nil {
		return "", fmt.Errorf("invalid checked lowering: %w", err)
	}
	return source, nil
}

func goJoin(args []term, sep string) string {
	v := make([]string, len(args))
	for i, a := range args {
		v[i] = goTerm(a)
	}
	return strings.Join(v, sep)
}
func goList(args []term) string { return "(" + goJoin(args, ",") + ")" }
func goResults(args []term) string {
	if len(args) == 0 {
		return ""
	}
	return goList(args)
}
func goHead(x term) string {
	if x.Op == "absent" {
		return ""
	}
	return goTerm(x) + "; "
}

func goTerm(n term) string {
	a := n.Args
	x := func(i int) string { return goTerm(a[i]) }
	switch n.Op {
	case "absent":
		return ""
	case "nil", "break", "continue":
		return n.Op
	case "constant", "type", "variable", "global":
		return n.Name
	case "record":
		return "frame" + n.Name
	case "pointer":
		return "*" + x(0)
	case "variadic":
		return "..." + x(0)
	case "list":
		return "[]" + x(0)
	case "dictionary":
		return "map[" + x(0) + "]" + x(1)
	case "convert":
		return "(" + x(0) + ")(" + x(1) + ")"
	case "argument":
		return n.Name + " " + x(0)
	case "decision":
		return n.Name + "(" + n.Name + "Args{Value:" + x(0) + "}).Accept"
	case "read", "method":
		return x(0) + "." + n.Name
	case "bound":
		parameters := a[1].Args
		var names []string
		var args []term
		for i, v := range parameters[1:] {
			name := fmt.Sprintf("local%d", i)
			names = append(names, name)
			args = append(args, ref("argument", name, v.Args...))
		}
		returns := goResults(a[2].Args)
		signature := "func" + goList(args) + returns
		invoke := "step" + n.Name + "(" + strings.Join(append([]string{"self"}, names...), ",") + ")"
		if len(a[2].Args) > 0 {
			invoke = "return " + invoke
		}
		return "func(self " + goTerm(parameters[0].Args[0]) + ") " + signature + " {return " + signature + "{" + invoke + "}}(" + x(0) + ")"
	case "routine", "operation":
		key := n.Name
		if n.Op == "routine" {
			key = "step" + key
		}
		// A bound callback must be materialized by the call lowering, which
		// has its precise signature and all of its captures.
		if len(a) > 0 {
			return "«unbound-procedure»"
		}
		return key
	case "unary":
		return "(" + n.Name + x(0) + ")"
	case "binary":
		return "(" + x(0) + " " + n.Name + " " + x(1) + ")"
	case "receive":
		return "<-" + x(0)
	case "at":
		return x(0) + "[" + x(1) + "]"
	case "slice":
		return x(0) + "[" + x(1) + ":" + x(2) + "]"
	case "assert":
		return x(0) + ".(" + x(1) + ")"
	case "key":
		return x(0) + ":" + x(1)
	case "initialize":
		return n.Name + ":" + x(0)
	case "construct":
		return x(0) + "{" + goJoin(a[1:], ",") + "}"
	case "callable":
		return "func" + goList(a[0].Args) + goResults(a[1].Args)
	case "closure":
		return "func" + goList(a[0].Args) + goResults(a[1].Args) + x(2)
	case "invoke", "spread":
		target := a[0]
		var args []term
		if target.Op == "routine" || target.Op == "operation" {
			args = append(args, target.Args...)
			target.Args = nil
		}
		args = append(args, a[1:]...)
		suffix := ""
		if n.Op == "spread" {
			suffix = "..."
		}
		return goTerm(target) + "(" + goJoin(args, ",") + suffix + ")"
	case "values":
		return goJoin(a, ",")
	case "sequence":
		return goJoin(a, "\n")
	case "block":
		return "{\n" + goJoin(a, "\n") + "\n}"
	case "discard":
		return x(0)
	case "return", "defer":
		return n.Op + " " + x(0)
	case "count":
		return x(0) + n.Name
	case "declare":
		text := "var " + x(0)
		if len(a[1].Args) > 0 {
			text += " = " + x(1)
		}
		return text
	case "assign":
		return x(0) + " " + n.Name + " " + x(1)
	case "if":
		text := "if " + goHead(a[0]) + x(1) + " " + x(2)
		if a[3].Op != "absent" {
			text += " else " + x(3)
		}
		return text
	case "repeat":
		return "for pages := 0; ; pages++ {\n" + x(0) + "\nif pages >= 32 {" + n.Name + "()}\n" + x(1) + "\n}"
	case "counted":
		return "for " + x(0) + "; " + x(1) + "; " + x(2) + "{remaining--;if remaining<0{" + n.Name + "()}\n" + x(3) + "\n}"
	case "range":
		bind := ""
		if a[0].Op != "absent" {
			bind = x(0)
			if a[1].Op != "absent" {
				bind += "," + x(1)
			}
			bind += " := "
		}
		return "for " + bind + "range " + x(2) + " " + x(3)
	case "switch":
		return "switch " + goHead(a[0]) + x(1) + "{\n" + goJoin(a[2:], "\n") + "\n}"
	case "case":
		if len(a[0].Args) == 0 {
			return "default: " + x(1)
		}
		return "case " + x(0) + ": " + x(1)
	case "wait":
		return "for { select {\n" + goJoin(a, "\n") + "\n} }"
	case "on":
		return "case " + x(0) + ": " + x(1)
	}
	// A term is private and constructed only by the checker. Make an
	// unsupported lowering fail during parsing, never silently elide it.
	return "«invalid-operation»"
}
