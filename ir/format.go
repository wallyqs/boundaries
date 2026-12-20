package ir

import (
	"fmt"
	"strings"
)

// FormatModule renders a module in canonical form: two-space indentation,
// one statement per line, attributes on the header line, comments preserved
// where they were attached. Reparsing the output yields the same AST.
func FormatModule(m *Module) string {
	var sb strings.Builder
	for _, c := range m.Comments {
		fmt.Fprintf(&sb, "//%s\n", commentText(c))
	}
	fmt.Fprintf(&sb, "module @%s version %s {\n", m.Name, quoteString(m.Version))
	for i, d := range m.Declarations {
		if i > 0 {
			sb.WriteString("\n")
		}
		for _, c := range d.LeadingComments() {
			fmt.Fprintf(&sb, "  //%s\n", commentText(c))
		}
		switch d := d.(type) {
		case *DialectDecl:
			formatDialect(&sb, d)
		case *Import:
			fmt.Fprintf(&sb, "  import @%s from %s\n", d.Module, quoteString(d.Path))
		case *Record:
			fmt.Fprintf(&sb, "  record @%s%s {\n", d.Name, formatAttrs(d.Attrs))
			for _, f := range d.Fields {
				for _, c := range f.Leading {
					fmt.Fprintf(&sb, "    //%s\n", commentText(c))
				}
				trailing := ""
				if f.Trailing != "" {
					trailing = " //" + commentText(f.Trailing)
				}
				fmt.Fprintf(&sb, "    %s: %s,%s\n", f.Name, f.Type, trailing)
				for _, c := range f.After {
					fmt.Fprintf(&sb, "    //%s\n", commentText(c))
				}
			}
			sb.WriteString("  }\n")
		case *Host:
			fmt.Fprintf(&sb, "  host @%s(%s) -> %s%s%s\n", d.Name, formatParams(d.Params), d.Ret, throwsText(d.Throws), formatAttrs(d.Attrs))
		case *Func:
			fmt.Fprintf(&sb, "  func @%s(%s) -> %s%s%s {\n", d.Name, formatParams(d.Params), d.Ret, throwsText(d.Throws), formatAttrs(d.Attrs))
			formatBlock(&sb, d.Body, 2)
			sb.WriteString("  }\n")
		}
	}
	for _, c := range m.End {
		fmt.Fprintf(&sb, "  //%s\n", commentText(c))
	}
	sb.WriteString("}\n")
	for _, c := range m.After {
		fmt.Fprintf(&sb, "//%s\n", commentText(c))
	}
	return sb.String()
}

func commentText(c string) string {
	if c == "" || strings.HasPrefix(c, " ") {
		return c
	}
	return " " + c
}

func throwsText(throws bool) string {
	if throws {
		return " throws"
	}
	return ""
}

func formatParams(params []*Param) string {
	parts := make([]string, len(params))
	for i, p := range params {
		parts[i] = fmt.Sprintf("%%%s: %s", p.Name, p.Type)
	}
	return strings.Join(parts, ", ")
}

func formatAttrs(attrs []*Attr) string {
	if len(attrs) == 0 {
		return ""
	}
	parts := make([]string, len(attrs))
	for i, a := range attrs {
		switch a.Kind {
		case LitString:
			parts[i] = fmt.Sprintf("%s = %s", a.Name, quoteString(a.Str))
		case LitInt:
			parts[i] = fmt.Sprintf("%s = %d", a.Name, a.Int)
		case LitBool:
			parts[i] = fmt.Sprintf("%s = %t", a.Name, a.Bool)
		}
	}
	return " attributes { " + strings.Join(parts, ", ") + " }"
}

func formatBlock(sb *strings.Builder, stmts []Stmt, depth int) {
	indent := strings.Repeat("  ", depth)
	for _, s := range stmts {
		c := CommentsOf(s)
		for _, lc := range c.Leading {
			fmt.Fprintf(sb, "%s//%s\n", indent, commentText(lc))
		}
		trailing := ""
		if c.Trailing != "" {
			trailing = " //" + commentText(c.Trailing)
		}
		switch s := s.(type) {
		case *AssignStmt:
			op := "="
			if s.Declare {
				op = ":="
			}
			fmt.Fprintf(sb, "%s%%%s %s %s%s%s\n", indent, s.Target, op, FormatExpr(s.Expr), ascription(s.Ascribed), trailing)
		case *IfStmt:
			fmt.Fprintf(sb, "%score.if %s {%s\n", indent, FormatOperand(s.Cond), trailing)
			formatBlock(sb, s.Then, depth+1)
			if s.HasElse {
				fmt.Fprintf(sb, "%s} else {\n", indent)
				formatBlock(sb, s.Else, depth+1)
			}
			fmt.Fprintf(sb, "%s}\n", indent)
		case *LoopStmt:
			fmt.Fprintf(sb, "%score.loop {%s\n", indent, trailing)
			formatBlock(sb, s.Body, depth+1)
			fmt.Fprintf(sb, "%s}\n", indent)
		case *ForStmt:
			if s.Index != "" {
				fmt.Fprintf(sb, "%score.for %%%s, %%%s in %s {%s\n", indent, s.Item, s.Index, FormatOperand(s.List), trailing)
			} else {
				fmt.Fprintf(sb, "%score.for %%%s in %s {%s\n", indent, s.Item, FormatOperand(s.List), trailing)
			}
			formatBlock(sb, s.Body, depth+1)
			fmt.Fprintf(sb, "%s}\n", indent)
		case *BreakStmt:
			fmt.Fprintf(sb, "%score.break%s\n", indent, trailing)
		case *ContinueStmt:
			fmt.Fprintf(sb, "%score.continue%s\n", indent, trailing)
		case *ReturnStmt:
			fmt.Fprintf(sb, "%score.return %s%s%s\n", indent, FormatOperand(s.Value), ascription(s.Ascribed), trailing)
		case *FailStmt:
			fmt.Fprintf(sb, "%score.fail %s%s\n", indent, FormatOperand(s.Message), trailing)
		case *PushStmt:
			fmt.Fprintf(sb, "%score.push %s, %s%s\n", indent, FormatOperand(s.List), FormatOperand(s.Value), trailing)
		case *SetStmt:
			fmt.Fprintf(sb, "%score.set %s, %s, %s%s\n", indent, FormatOperand(s.List), FormatOperand(s.Index), FormatOperand(s.Value), trailing)
		}
		for _, ac := range c.After {
			fmt.Fprintf(sb, "%s//%s\n", indent, commentText(ac))
		}
	}
}

func ascription(t *Type) string {
	if t == nil {
		return ""
	}
	return " : " + t.String()
}

// FormatExpr renders an expression.
func FormatExpr(e *Expr) string {
	switch e.Op {
	case "core.literal":
		return "core.literal " + FormatLiteral(e.Lit)
	case "core.call", "core.record":
		return fmt.Sprintf("%s @%s (%s)", e.Op, e.Callee, formatOperands(e.Args))
	}
	if len(e.Args) == 0 {
		return e.Op
	}
	return fmt.Sprintf("%s (%s)", e.Op, formatOperands(e.Args))
}

func formatOperands(args []*Operand) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = FormatOperand(a)
	}
	return strings.Join(parts, ", ")
}

// FormatOperand renders an operand.
func FormatOperand(o *Operand) string {
	if o.IsBinding() {
		return "%" + o.Binding
	}
	return FormatLiteral(o.Lit)
}

// FormatLiteral renders a literal in its source spelling.
func FormatLiteral(l *Literal) string {
	if l.Raw != "" {
		return l.Raw
	}
	switch l.Kind {
	case LitInt:
		return fmt.Sprintf("%d", l.Int)
	case LitFloat:
		return fmt.Sprintf("%g", l.Float)
	case LitString:
		return quoteString(l.Str)
	case LitBool:
		return fmt.Sprintf("%t", l.Bool)
	}
	return "?"
}
