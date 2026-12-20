package ir

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

type parser struct {
	toks  []token
	lines []string
	file  string
	i     int
}

// ParseModule parses one module from source.
func ParseModule(file, src string) (m *Module, err error) {
	toks, lines, lerr := lex(file, src)
	if lerr != nil {
		return nil, lerr
	}
	p := &parser{toks: toks, lines: lines, file: file}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*Error); ok {
				m, err = nil, e
				return
			}
			panic(r)
		}
	}()
	return p.module(), nil
}

func (p *parser) peek() token { return p.toks[p.i] }

func (p *parser) next() token {
	t := p.toks[p.i]
	if t.kind != tokEOF {
		p.i++
	}
	return t
}

func (p *parser) fail(pos Pos, format string, args ...any) {
	line := ""
	if pos.Line >= 1 && pos.Line <= len(p.lines) {
		line = p.lines[pos.Line-1]
	}
	panic(&Error{Pos: pos, Msg: fmt.Sprintf(format, args...), Line: line})
}

func (p *parser) expectPunct(s string) token {
	t := p.next()
	if t.kind != tokPunct || t.text != s {
		p.fail(t.pos, "expected %q, found %s", s, t)
	}
	return t
}

func (p *parser) expectIdent(s string) token {
	t := p.next()
	if t.kind != tokIdent || t.text != s {
		p.fail(t.pos, "expected %q, found %s", s, t)
	}
	return t
}

func (p *parser) expectSymbol() token {
	t := p.next()
	if t.kind != tokSymbol {
		p.fail(t.pos, "expected @symbol, found %s", t)
	}
	return t
}

func (p *parser) expectBinding() token {
	t := p.next()
	if t.kind != tokBinding {
		p.fail(t.pos, "expected %%binding, found %s", t)
	}
	return t
}

func (p *parser) expectString() token {
	t := p.next()
	if t.kind != tokString {
		p.fail(t.pos, "expected a quoted string, found %s", t)
	}
	return t
}

func (p *parser) isPunct(s string) bool {
	t := p.peek()
	return t.kind == tokPunct && t.text == s
}

func (p *parser) isIdent(s string) bool {
	t := p.peek()
	return t.kind == tokIdent && t.text == s
}

// comments collects the comment tokens before the next real token.
func (p *parser) comments() []string {
	var out []string
	for p.peek().kind == tokComment {
		out = append(out, p.next().text)
	}
	return out
}

// trailingComment consumes a comment on the same line as the previous token.
func (p *parser) trailingComment() string {
	t := p.peek()
	if t.kind == tokComment && !t.newlineBefore {
		p.next()
		return t.text
	}
	return ""
}

func (p *parser) module() *Module {
	m := &Module{}
	m.Comments = p.comments()
	t := p.expectIdent("module")
	m.Pos = t.pos
	m.Name = p.expectSymbol().text
	p.expectIdent("version")
	version := p.expectString()
	m.Version = version.text
	if m.Version != Version {
		p.fail(version.pos, "unknown module version %q (supported: %q)", m.Version, Version)
	}
	p.expectPunct("{")
	for !p.isPunct("}") {
		comments := p.comments()
		if p.isPunct("}") {
			m.End = comments
			break
		}
		t := p.peek()
		if t.kind != tokIdent {
			p.fail(t.pos, "expected a declaration (import, record, host, func, command, driver, extension, binding or reduction), found %s", t)
		}
		switch t.text {
		case "driver", "extension", "binding", "reduction", "command":
			m.Decls = append(m.Decls, p.dialectDecl(comments))
		case "import":
			p.next()
			d := &Import{Pos: t.pos, Comments: comments}
			d.Module = p.expectSymbol().text
			p.expectIdent("from")
			d.Path = p.expectString().text
			m.Decls = append(m.Decls, d)
		case "record":
			m.Decls = append(m.Decls, p.record(comments, m))
		case "host":
			m.Decls = append(m.Decls, p.host(comments, m))
		case "func":
			m.Decls = append(m.Decls, p.funcDecl(comments, m))
		default:
			if best := nearest(t.text, []string{"import", "record", "host", "func", "driver", "extension", "binding", "reduction", "command"}); best != "" {
				p.fail(t.pos, "unknown declaration %q; did you mean %s?", t.text, best)
			}
			p.fail(t.pos, "unknown declaration %q (import, record, host, func, command, driver, extension, binding or reduction)", t.text)
		}
	}
	p.expectPunct("}")
	if t := p.peek(); t.kind != tokEOF {
		if t.kind == tokComment {
			m.After = p.comments()
			if t2 := p.peek(); t2.kind == tokEOF {
				return m
			}
		}
		p.fail(p.peek().pos, "unexpected %s after the module", p.peek())
	}
	return m
}

func (p *parser) typ() *Type {
	t := p.next()
	switch t.kind {
	case tokSymbol:
		return RecordType(t.text)
	case tokIdent:
		switch t.text {
		case "bool":
			return TBool
		case "i64":
			return TI64
		case "f64":
			return TF64
		case "string":
			return TString
		case "bytes":
			return TBytes
		case "list", "optional":
			p.expectPunct("<")
			elem := p.typ()
			p.expectPunct(">")
			if t.text == "list" {
				return ListOf(elem)
			}
			if elem.Kind == KindOptional {
				p.fail(t.pos, "optional<optional<...>> is not a type; an absent inner value would be indistinguishable from an absent outer one")
			}
			return OptionalOf(elem)
		}
	}
	p.fail(t.pos, "expected a type (bool, i64, f64, string, bytes, list<T>, optional<T> or @Record), found %s", t)
	return nil
}

func (p *parser) attrs() []*Attr {
	if !p.isIdent("attributes") {
		return nil
	}
	p.next()
	p.expectPunct("{")
	var out []*Attr
	for !p.isPunct("}") {
		t := p.next()
		if t.kind != tokIdent {
			p.fail(t.pos, "expected an attribute name, found %s", t)
		}
		p.expectPunct("=")
		v := p.next()
		a := &Attr{Name: t.text}
		switch v.kind {
		case tokString:
			a.Kind, a.Str = LitString, v.text
		case tokInt:
			n, err := strconv.ParseInt(v.text, 10, 64)
			if err != nil {
				p.fail(v.pos, "attribute %s: %v", t.text, err)
			}
			a.Kind, a.Int = LitInt, n
		case tokIdent:
			switch v.text {
			case "true":
				a.Kind, a.Bool = LitBool, true
			case "false":
				a.Kind, a.Bool = LitBool, false
			default:
				p.fail(v.pos, "attribute %s: expected a string, integer or boolean, found %s", t.text, v)
			}
		default:
			p.fail(v.pos, "attribute %s: expected a string, integer or boolean, found %s", t.text, v)
		}
		for _, prev := range out {
			if prev.Name == a.Name {
				p.fail(t.pos, "attribute %s repeated", a.Name)
			}
		}
		out = append(out, a)
		if p.isPunct(",") {
			p.next()
			continue
		}
		if !p.isPunct("}") {
			p.fail(p.peek().pos, "expected ',' or '}' in attributes, found %s", p.peek())
		}
	}
	p.expectPunct("}")
	return out
}

func (p *parser) record(comments []string, m *Module) *Record {
	t := p.expectIdent("record")
	r := &Record{Pos: t.pos, Comments: comments, Module: m}
	r.Name = p.expectSymbol().text
	r.Attrs = p.attrs()
	p.expectPunct("{")
	var pending []string
	for !p.isPunct("}") {
		pending = append(pending, p.comments()...)
		if p.isPunct("}") {
			if len(pending) > 0 {
				if len(r.Fields) == 0 {
					p.fail(r.Pos, "record @%s has no fields", r.Name)
				}
				last := r.Fields[len(r.Fields)-1]
				// Printed after the last field, as written.
				last.After = pending
			}
			break
		}
		ft := p.next()
		if ft.kind != tokIdent {
			p.fail(ft.pos, "expected a field name, found %s", ft)
		}
		p.expectPunct(":")
		f := &Field{Pos: ft.pos, Name: ft.text, Type: p.typ(), Leading: pending}
		pending = nil
		for _, prev := range r.Fields {
			if prev.Name == f.Name {
				p.fail(ft.pos, "field %s repeated in record @%s", f.Name, r.Name)
			}
		}
		r.Fields = append(r.Fields, f)
		if p.isPunct(",") {
			p.next()
			f.Trailing = p.trailingComment()
			continue
		}
		f.Trailing = p.trailingComment()
		if !p.isPunct("}") && p.peek().kind != tokComment {
			p.fail(p.peek().pos, "expected ',' or '}' after field %s, found %s", f.Name, p.peek())
		}
	}
	p.expectPunct("}")
	if len(r.Fields) == 0 {
		p.fail(r.Pos, "record @%s has no fields", r.Name)
	}
	return r
}

func (p *parser) params() []*Param {
	p.expectPunct("(")
	var out []*Param
	for !p.isPunct(")") {
		b := p.expectBinding()
		p.expectPunct(":")
		prm := &Param{Name: b.text, Type: p.typ()}
		for _, prev := range out {
			if prev.Name == prm.Name {
				p.fail(b.pos, "parameter %%%s repeated", prm.Name)
			}
		}
		out = append(out, prm)
		if p.isPunct(",") {
			p.next()
			continue
		}
		if !p.isPunct(")") {
			p.fail(p.peek().pos, "expected ',' or ')' in parameters, found %s", p.peek())
		}
	}
	p.expectPunct(")")
	return out
}

func (p *parser) host(comments []string, m *Module) *Host {
	t := p.expectIdent("host")
	h := &Host{Pos: t.pos, Comments: comments, Module: m}
	h.Name = p.expectSymbol().text
	h.Params = p.params()
	p.expectPunct("->")
	h.Ret = p.typ()
	if p.isIdent("throws") {
		p.next()
		h.Throws = true
	}
	h.Attrs = p.attrs()
	return h
}

func (p *parser) funcDecl(comments []string, m *Module) *Func {
	t := p.expectIdent("func")
	f := &Func{Pos: t.pos, Comments: comments, Module: m}
	f.Name = p.expectSymbol().text
	f.Params = p.params()
	p.expectPunct("->")
	f.Ret = p.typ()
	if p.isIdent("throws") {
		p.next()
		f.Throws = true
	}
	f.Attrs = p.attrs()
	f.Body = p.block()
	return f
}

func (p *parser) block() []Stmt {
	p.expectPunct("{")
	var out []Stmt
	for !p.isPunct("}") {
		pos := p.peek().pos
		comments := p.comments()
		if p.isPunct("}") {
			if len(comments) > 0 {
				if len(out) == 0 {
					// Nothing to attach it to, and dropping it would lose a
					// transcription note on the next `ir fmt`.
					p.fail(pos, "a comment in an empty block has no statement to attach to; move it above the block")
				}
				c := CommentsOf(out[len(out)-1])
				c.After = comments
			}
			break
		}
		s := p.stmt()
		c := CommentsOf(s)
		c.Leading = comments
		if tc := p.trailingComment(); tc != "" {
			c.Trailing = tc
		}
		out = append(out, s)
	}
	p.expectPunct("}")
	return out
}

func (p *parser) operand() *Operand {
	t := p.next()
	switch t.kind {
	case tokBinding:
		return &Operand{Pos: t.pos, Binding: t.text}
	case tokInt:
		n, err := strconv.ParseInt(t.text, 10, 64)
		if err != nil {
			p.fail(t.pos, "integer literal %s is outside i64", t.text)
		}
		return &Operand{Pos: t.pos, Lit: &Literal{Kind: LitInt, Int: n, Raw: t.text}}
	case tokFloat:
		return &Operand{Pos: t.pos, Lit: p.floatLit(t)}
	case tokString:
		return &Operand{Pos: t.pos, Lit: &Literal{Kind: LitString, Str: t.text, Raw: quoteString(t.text)}}
	case tokIdent:
		switch t.text {
		case "true", "false":
			return &Operand{Pos: t.pos, Lit: &Literal{Kind: LitBool, Bool: t.text == "true", Raw: t.text}}
		case "nan", "inf":
			return &Operand{Pos: t.pos, Lit: p.floatLit(t)}
		}
	}
	p.fail(t.pos, "expected a %%binding or a literal, found %s", t)
	return nil
}

func (p *parser) floatLit(t token) *Literal {
	switch t.text {
	case "nan":
		return &Literal{Kind: LitFloat, Float: nan(), Raw: "nan"}
	case "inf":
		return &Literal{Kind: LitFloat, Float: inf(1), Raw: "inf"}
	case "-inf":
		return &Literal{Kind: LitFloat, Float: inf(-1), Raw: "-inf"}
	}
	v, err := strconv.ParseFloat(t.text, 64)
	if err != nil {
		p.fail(t.pos, "float literal %s: %v", t.text, err)
	}
	return &Literal{Kind: LitFloat, Float: v, Raw: t.text}
}

func (p *parser) operands() []*Operand {
	p.expectPunct("(")
	var out []*Operand
	for !p.isPunct(")") {
		out = append(out, p.operand())
		if p.isPunct(",") {
			p.next()
			continue
		}
		if !p.isPunct(")") {
			p.fail(p.peek().pos, "expected ',' or ')' in operands, found %s", p.peek())
		}
	}
	p.expectPunct(")")
	return out
}

func (p *parser) ascription() *Type {
	if p.isPunct(":") {
		p.next()
		return p.typ()
	}
	return nil
}

func (p *parser) stmt() Stmt {
	t := p.peek()
	switch t.kind {
	case tokBinding:
		p.next()
		op := p.next()
		if op.kind != tokPunct || (op.text != ":=" && op.text != "=") {
			p.fail(op.pos, "expected ':=' (declare) or '=' (mutate) after %%%s, found %s", t.text, op)
		}
		s := &AssignStmt{Pos: t.pos, Target: t.text, Declare: op.text == ":="}
		s.Expr = p.expr()
		s.Ascribed = p.ascription()
		return s
	case tokIdent:
		if spec, ok := LookupOperation(t.text); ok && spec.Phase == FunctionPhase && spec.Form == Expression {
			p.fail(t.pos, "%s produces a value; bind it: %%name := %s (...)", t.text, t.text)
		}
		if strings.Contains(t.text, ".") {
			p.operation(t, FunctionPhase, Statement)
		}
		switch t.text {
		case "core.if":
			p.next()
			s := &IfStmt{Pos: t.pos}
			s.Cond = p.operand()
			s.Then = p.block()
			if p.isIdent("else") {
				p.next()
				s.HasElse = true
				s.Else = p.block()
			}
			return s
		case "core.loop":
			p.next()
			return &LoopStmt{Pos: t.pos, Body: p.block()}
		case "core.for":
			p.next()
			s := &ForStmt{Pos: t.pos}
			s.Item = p.expectBinding().text
			if p.isPunct(",") {
				p.next()
				s.Index = p.expectBinding().text
			}
			p.expectIdent("in")
			s.List = p.operand()
			s.Body = p.block()
			return s
		case "core.break":
			p.next()
			return &BreakStmt{Pos: t.pos}
		case "core.continue":
			p.next()
			return &ContinueStmt{Pos: t.pos}
		case "core.return":
			p.next()
			if p.isIdent("core.record") {
				p.fail(p.peek().pos, "bind core.record before returning it. Write %%result := core.record @Name (...) on its own line, then core.return %%result")
			}
			s := &ReturnStmt{Pos: t.pos}
			s.Value = p.operand()
			s.Ascribed = p.ascription()
			return s
		case "core.fail":
			p.next()
			return &FailStmt{Pos: t.pos, Message: p.operand()}
		case "core.push":
			p.next()
			if p.isPunct("(") {
				p.fail(p.peek().pos, "core.push is a statement. Write core.push %%list, %%value without parentheses")
			}
			s := &PushStmt{Pos: t.pos}
			s.List = p.operand()
			p.expectPunct(",")
			s.Value = p.operand()
			return s
		case "core.set":
			p.next()
			if p.isPunct("(") {
				p.fail(p.peek().pos, "core.set is a statement. Write core.set %%list, %%index, %%value without parentheses")
			}
			s := &SetStmt{Pos: t.pos}
			s.List = p.operand()
			p.expectPunct(",")
			s.Index = p.operand()
			p.expectPunct(",")
			s.Value = p.operand()
			return s
		}
		p.fail(t.pos, "unknown statement %q (statements: %%x := op, %%x = op, core.if, core.loop, core.for, core.break, core.continue, core.return, core.fail, core.push, core.set)", t.text)
	}
	p.fail(t.pos, "expected a statement, found %s", t)
	return nil
}

func (p *parser) expr() *Expr {
	t := p.next()
	if t.kind == tokBinding {
		p.fail(t.pos, "expected an operation (core.*), found %%%s. To assign this value use core.copy (%%%s)", t.text, t.text)
	}
	if t.kind != tokIdent || !strings.Contains(t.text, ".") {
		p.fail(t.pos, "expected an operation (core.*), found %s", t)
	}
	spec := p.operation(t, FunctionPhase, Expression)
	e := &Expr{Pos: t.pos, Op: t.text}
	switch t.text {
	case "core.literal":
		o := p.operand()
		if o.Lit == nil {
			p.fail(o.Pos, "core.literal takes a literal, not a binding")
		}
		e.Lit = o.Lit
		return e
	case "core.call", "core.record":
		e.Callee = p.expectSymbol().text
		e.Args = p.operands()
		return e
	}
	if p.isPunct("(") {
		e.Args = p.operands()
	} else if spec.MinArgs > 0 {
		p.fail(p.peek().pos, "%s takes operands: %s (...)", t.text, t.text)
	}
	return e
}

// nearest returns the candidate within edit distance 2 of name, the closest
// first and ties broken alphabetically so diagnostics are deterministic.
func nearest(name string, candidates []string) string {
	sort.Strings(candidates)
	best, bestDist := "", 3
	for _, c := range candidates {
		if d := editDistance(name, c); d < bestDist {
			best, bestDist = c, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}
