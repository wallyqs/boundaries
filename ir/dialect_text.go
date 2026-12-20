package ir

import (
	"fmt"
	"strconv"
	"strings"
)

func (p *parser) dialectDecl(comments []string) *DialectDecl {
	t := p.next()
	d := &DialectDecl{Pos: t.pos, Name: p.expectSymbol().text, Phase: Phase(t.text), Comments: comments}
	if p.isIdent("legacy") {
		p.next()
		f := p.expectString()
		p.expectIdent("source")
		source := p.expectString()
		p.expectIdent("content")
		content := p.expectString()
		if f.text == "" || !validDigest(source.text) || !validDigest(content.text) {
			p.fail(f.pos, "expected a legacy format and two SHA-256 digests")
		}
		d.Origin = &ArtifactOrigin{Format: f.text, Source: source.text, Content: content.text}
	}
	p.expectPunct("{")
	for !p.isPunct("}") {
		comments := p.comments()
		if p.isPunct("}") {
			d.End = comments
			break
		}
		op := p.next()
		if op.kind != tokIdent {
			p.fail(op.pos, "expected a %s instruction, found %s", t.text, op)
		}
		spec := p.operation(op, d.Phase, Directive)
		s := &Instruction{Pos: op.pos, Op: op.text, Comments: comments}
		fields := schemas[spec.Name]
		if len(fields) > 0 || p.isPunct("(") {
			p.expectPunct("(")
			args := make(map[string]Argument, len(fields))
			for !p.isPunct(")") {
				k := p.next()
				if k.kind != tokIdent {
					p.fail(k.pos, "%s: expected operand name", op.text)
				}
				if _, ok := args[k.text]; ok {
					p.fail(k.pos, "%s: duplicate operand %q", op.text, k.text)
				}
				var class OperandClass
				for _, field := range fields {
					if k.text == field.Name {
						class = field.Class
						break
					}
				}
				if class == "" {
					var names []string
					for _, field := range fields {
						names = append(names, field.Name)
					}
					if best := nearest(k.text, names); best != "" {
						p.fail(k.pos, "%s: unknown operand %q; did you mean %s?", op.text, k.text, best)
					}
					p.fail(k.pos, "%s: unknown operand %q", op.text, k.text)
				}
				p.expectPunct("=")
				args[k.text] = p.argument(k.text, class)
				if !p.isPunct(",") {
					break
				}
				p.next()
			}
			p.expectPunct(")")
			for _, field := range fields {
				if v, ok := args[field.Name]; ok {
					s.Args = append(s.Args, v)
				}
			}
		}
		if err := CheckInstruction(d.Phase, s); err != nil {
			diag := err.(*Error)
			p.fail(diag.Pos, "%s", diag.Msg)
		}
		d.Steps = append(d.Steps, s)
		if len(d.Steps) > 65536 {
			p.fail(op.pos, "too many instructions in %s @%s", d.Phase, d.Name)
		}
	}
	p.expectPunct("}")
	return d
}

func (p *parser) argument(name string, class OperandClass) Argument {
	a := Argument{Pos: p.peek().pos, Name: name, Class: class}
	switch class {
	case NumberClass:
		t := p.next()
		n, err := strconv.ParseInt(t.text, 10, 64)
		if t.kind != tokInt || err != nil {
			p.fail(t.pos, "%s requires an i64 operand", name)
		}
		a.Int = n
	case FlagClass:
		t := p.next()
		if t.kind != tokIdent || t.text != "true" && t.text != "false" {
			p.fail(t.pos, "%s requires a bool operand", name)
		}
		a.Bool = t.text == "true"
	case SymbolClass:
		a.Text = p.expectSymbol().text
	case StringsClass:
		p.expectPunct("(")
		a.Strings = []string{}
		for !p.isPunct(")") {
			a.Strings = append(a.Strings, p.expectString().text)
			if !p.isPunct(",") {
				break
			}
			p.next()
		}
		p.expectPunct(")")
	default:
		a.Text = p.expectString().text
	}
	return a
}

func FormatInstruction(s *Instruction) string {
	var b strings.Builder
	b.WriteString(s.Op)
	// Even when all fields are optional, keep a uniform call spelling.
	if len(schemas[s.Op]) > 0 || len(s.Args) > 0 {
		b.WriteString(" (")
		for i, a := range s.Args {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(a.Name + " = ")
			switch a.Class {
			case NumberClass:
				b.WriteString(strconv.FormatInt(a.Int, 10))
			case FlagClass:
				b.WriteString(strconv.FormatBool(a.Bool))
			case SymbolClass:
				b.WriteString("@" + a.Text)
			case StringsClass:
				b.WriteByte('(')
				for j, t := range a.Strings {
					if j > 0 {
						b.WriteString(", ")
					}
					b.WriteString(quoteString(t))
				}
				b.WriteByte(')')
			default:
				b.WriteString(quoteString(a.Text))
			}
		}
		b.WriteByte(')')
	}
	return b.String()
}

func formatDialect(b *strings.Builder, d *DialectDecl) {
	fmt.Fprintf(b, "  %s @%s", d.Phase, d.Name)
	if v := d.Origin; v != nil {
		fmt.Fprintf(b, " legacy %s source %s content %s", quoteString(v.Format), quoteString(v.Source), quoteString(v.Content))
	}
	b.WriteString(" {\n")
	for _, op := range d.Steps {
		for _, line := range op.Comments {
			fmt.Fprintf(b, "    //%s\n", commentText(line))
		}
		fmt.Fprintf(b, "    %s\n", FormatInstruction(op))
	}
	for _, line := range d.End {
		fmt.Fprintf(b, "    //%s\n", commentText(line))
	}
	b.WriteString("  }\n")
}
