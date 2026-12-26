package backend

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/ir"
)

type pyBackend struct{}

func init() { register(pyBackend{}) }

func (pyBackend) Name() string      { return "python" }
func (pyBackend) Toolchain() string { return "python3" }

func (pyBackend) GeneratedCore(_ *ir.Bundle, o Options) string {
	return o.Target.Ident + "/core_gen.py"
}

func (pyBackend) SourceSuffixes() []string { return []string{".py"} }

func (pyBackend) ConformanceCommand(Options, string) []string {
	return []string{"python3", "-I", "conformance.py"}
}

func (pyBackend) TestCommand(Options) []string { return []string{"python3", "-I", "conformance.py"} }

func (pyBackend) DefinitionPattern(symbol string, public bool) string {
	return `^def\s+` + pyFuncName(symbol, public) + `\(`
}

func (pyBackend) Binding(name string, public bool) string { return pyFuncName(name, public) }
func (pyBackend) HostBinding(name string) string          { return pyHostName(name) }
func (pyBackend) HostPattern(name string) string          { return `^def\s+` + pyHostName(name) + `\(` }

var pyReserved = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield
		int float str bytes bool list dict set tuple len range print min max abs enumerate any all object type id input open map filter sum sorted reversed isinstance math`) {
		pyReserved[w] = true
	}
}

func pyFuncName(name string, public bool) string {
	if !public {
		return "_" + name
	}
	if pyReserved[name] {
		return name + "_"
	}
	return name
}

func pyHostName(name string) string { return "host_" + name }

// pyField escapes record fields that are Python keywords.
func pyField(name string) string {
	if pyReserved[name] {
		return name + "_"
	}
	return name
}

func (g *pyGen) recordName(name string) string {
	if !g.surface.Public(name) {
		return "_" + name
	}
	return name
}

func (g *pyGen) pyType(t *ir.Type) string {
	switch t.Kind {
	case ir.KindBool:
		return "bool"
	case ir.KindI64:
		return "int"
	case ir.KindF64:
		return "float"
	case ir.KindString:
		return "str"
	case ir.KindBytes:
		return "bytes"
	case ir.KindList:
		return "list[" + g.pyType(t.Elem) + "]"
	case ir.KindOptional:
		return g.pyType(t.Elem) + " | None"
	case ir.KindRecord:
		return g.recordName(t.Name)
	}
	return "object"
}

// pyString renders a str literal; pyBytes a bytes literal.
func pyString(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			sb.WriteString(`\"`)
		case r == '\\':
			sb.WriteString(`\\`)
		case r == '\n':
			sb.WriteString(`\n`)
		case r == '\r':
			sb.WriteString(`\r`)
		case r == '\t':
			sb.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&sb, `\x%02x`, r)
		case r == 0xFFFD:
			// Escaped so the replacement character stays visible in review.
			sb.WriteString(`\ufffd`)
		default:
			sb.WriteRune(r)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

func pyBytes(s string) string {
	var sb strings.Builder
	sb.WriteString(`b"`)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			sb.WriteString(`\"`)
		case c == '\\':
			sb.WriteString(`\\`)
		case c >= 0x20 && c < 0x7f:
			sb.WriteByte(c)
		default:
			fmt.Fprintf(&sb, `\x%02x`, c)
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

type pyGen struct {
	surface ir.Surface
	b       *ir.Bundle
	opts    Options
	w       *writer
	needs   needs
	taken   map[string]bool
	f       *ir.Func
	locals  *names
}

func (g *pyGen) local(name string) string {
	return g.locals.bind(name, unprefix(name, "_bnd"), g.clash)
}

// clash reports spellings a local must avoid: reserved words and module
// symbols. The runtime helpers' prefix is kept out by unprefix.
func (g *pyGen) clash(s string) bool { return pyReserved[s] || g.taken[s] }

// PythonErrorClass identifies the checked core error for generated API bindings.
func PythonErrorClass(ident string) string { return pascal(ident) + "Error" }

func (g *pyGen) errorClass() string { return PythonErrorClass(g.opts.Target.Ident) }

func (pyBackend) Emit(b *ir.Bundle, opts Options) (*Output, error) {
	g := &pyGen{surface: b.Surface("python"), b: b, opts: opts, needs: needs{}, taken: map[string]bool{}}
	funcs := funcsFor(b, "python")
	for _, f := range funcs {
		g.taken[pyFuncName(f.Name, f.Public())] = true
	}
	for _, r := range b.RecordList() {
		g.taken[g.recordName(r.Name)] = true
	}
	body := newWriter("    ")
	g.w = body
	var symbols []string
	if len(b.RecordList()) > 0 {
		body.line("_bnd_object_new = object.__new__")
		body.line("")
		body.line("")
	}
	for _, r := range b.RecordList() {
		g.record(r)
		symbols = append(symbols, g.recordName(r.Name))
	}
	for _, f := range funcs {
		g.function(f)
		symbols = append(symbols, pyFuncName(f.Name, f.Public()))
	}
	helpers := g.prelude()

	out := newWriter("    ")
	out.line("# Code generated by boundaries compile; DO NOT EDIT.")
	out.line("#")
	out.line("# The generated core of %s: every function here is compiled from the project's", opts.Project)
	out.line("# IR and reproduces the oracle it names. Behaviour lives in the IR; shell.py")
	out.line("# supplies the host capabilities and any idiomatic wrappers.")
	out.line("# The emitter shapes this file; formatters (black, ruff format) leave it alone.")
	out.line("# fmt: off")
	out.line("from __future__ import annotations")
	out.line("")
	out.line("import math")
	out.line("from dataclasses import dataclass")
	out.line("")
	out.line("# %s", MarkerBegin)
	out.line("")
	records, functions := exportsFor(b, g.surface, "python", "")
	out.line("__all__ = [")
	for _, n := range append(append([]string{g.errorClass()}, records...), functions...) {
		out.line("    %q,", n)
	}
	out.line("]")
	out.line("")
	out.line("")
	out.line("class %s(Exception):", g.errorClass())
	out.line("    \"\"\"Raised by functions whose IR declares throws; the message is the IR's core.fail text.\"\"\"")
	out.line("")
	out.line("")
	if hosts := b.HostList(); len(hosts) > 0 {
		out.line("# Host capabilities the shell must implement (see shell.py):")
		for _, h := range hosts {
			g.locals = newNames()
			out.line("#   def %s(%s) -> %s", pyHostName(h.Name), g.params(h.Params), g.pyType(h.Ret))
		}
		out.line("")
		out.line("")
	}
	out.raw(body.String())
	out.raw(helpers)
	if len(b.HostList()) > 0 {
		out.line("")
		out.line("from . import shell as _shell  # noqa: E402  (hosts resolve at call time)")
	}
	out.line("")
	out.line("# %s", MarkerEnd)
	core := out.String()
	region, _ := Region(core)

	ident := opts.Target.Ident
	o := &Output{}
	o.add(ident+"/core_gen.py", core)
	var imports string
	for _, ns := range g.surface.Namespaces {
		w := newWriter("    ")
		w.line("# Code generated by boundaries compile; DO NOT EDIT.")
		records, functions := exportsFor(b, g.surface, "python", ns)
		w.line("from .core_gen import (")
		for _, n := range append(records, functions...) {
			w.line("    %s as %s,", n, n)
		}
		w.line(")")
		o.add(ident+"/"+ns+"_gen.py", w.String())
		o.once(ident+"/"+ns+".py", fmt.Sprintf("from .%s_gen import *  # noqa: F401,F403\n", ns))
		imports += fmt.Sprintf("from . import %s as %s  # noqa: F401\n", ns, ns)
	}
	o.add(ident+"/dispatch_gen.py", g.dispatch(funcs))
	o.add("conformance.py", strings.NewReplacer("__FIXTURES__", opts.Fixtures, "__PKG__", ident).Replace(pyRunner))
	o.add("API.md", apiDoc(b, opts, "Python", pyFuncName, g.signature, func(n string) string { return n }, pyField, g.pyType))
	o.add("boundaries-capabilities.json", capabilities(b, opts, pyFuncName, func(n string) string { return n }, pyHostName))
	var hostNames []string
	for _, h := range b.HostList() {
		hostNames = append(hostNames, pyHostName(h.Name))
	}
	o.addProvenance(opts, ident+"/core_gen.py", region, symbols, hostNames)
	o.once("pyproject.toml", fmt.Sprintf("[build-system]\nrequires = [\"setuptools>=61\"]\nbuild-backend = \"setuptools.build_meta\"\n\n[project]\nname = %q\nversion = %q\ndescription = \"%s, compiled from its IR by boundaries\"\nrequires-python = \">=3.10\"\n\n[tool.setuptools]\npackages = [%q]\n", opts.Target.Module, opts.Version, opts.Project, ident))
	o.once(ident+"/__init__.py", fmt.Sprintf("\"\"\"%s for Python, compiled from the project's IR by boundaries.\n\nThe generated core is core_gen; this package re-exports it. shell.py holds the\nhand-written host capabilities and any idiomatic wrappers.\n\"\"\"\n\nfrom .core_gen import *  # noqa: F401,F403\nfrom . import shell as shell  # noqa: F401\n%s", opts.Project, imports))
	o.once(ident+"/shell.py", g.shell())
	o.once("README.md", fmt.Sprintf("# %s for Python\n\nDistribution `%s`, package `%s`, Python 3.10 or later, standard library only.\n\nCompiled from the project's IR by `boundaries compile`. The generated core\n(`%s/core_gen.py`) owns every behavioural decision; the shell (`%s/shell.py`)\nowns the host capabilities and any idiomatic wrappers. Edit the IR or the\nshell, never the generated files.\n\n- `API.md` lists the public functions and the oracle each one reproduces.\n- `python3 conformance.py` replays the fixtures measured from the oracle.\n", opts.Project, opts.Target.Module, ident, ident, ident))
	return o, nil
}

func (g *pyGen) params(params []*ir.Param) string {
	parts := make([]string, len(params))
	for i, p := range params {
		parts[i] = g.local(p.Name) + ": " + g.pyType(p.Type)
	}
	return strings.Join(parts, ", ")
}

func (g *pyGen) signature(f *ir.Func) string {
	g.locals = newNames()
	return fmt.Sprintf("def %s(%s) -> %s", pyFuncName(f.Name, f.Public()), g.params(f.Params), g.pyType(f.Ret))
}

func (g *pyGen) record(r *ir.Record) {
	w := g.w
	w.line("@dataclass(frozen=True)")
	w.line("class %s:", g.recordName(r.Name))
	w.in()
	if a := r.Attr("doc"); a != nil {
		w.line("\"\"\"%s\"\"\"", a.Str)
	} else {
		w.line("\"\"\"An immutable record from the IR.\"\"\"")
	}
	w.line("")
	for _, f := range r.Fields {
		w.line("%s: %s", pyField(f.Name), g.pyType(f.Type))
	}
	w.out()
	w.line("")
	w.line("")
	// core.record builds through this factory rather than the generated
	// __init__: filling the instance __dict__ directly gives the same type,
	// equality, hash and immutability, and measured 39% cheaper on CPython
	// 3.14 (bbtree measured 40%). The public constructor is unchanged.
	var params []string
	for i := range r.Fields {
		params = append(params, fmt.Sprintf("a%d", i))
	}
	w.line("def _bnd_new_%s(%s) -> %s:", r.Name, strings.Join(params, ", "), g.recordName(r.Name))
	w.in()
	w.line("o = _bnd_object_new(%s)", g.recordName(r.Name))
	if len(r.Fields) > 0 {
		w.line("d = o.__dict__")
		for i, f := range r.Fields {
			w.line("d[%q] = a%d", pyField(f.Name), i)
		}
	}
	w.line("return o")
	w.out()
	w.line("")
	w.line("")
}

func (g *pyGen) function(f *ir.Func) {
	g.f = f
	g.locals = newNames()
	w := g.w
	w.line("def %s(%s) -> %s:", pyFuncName(f.Name, f.Public()), g.params(f.Params), g.pyType(f.Ret))
	w.in()
	doc := "Oracle: " + f.Oracle()
	if a := f.Attr("doc"); a != nil {
		doc = a.Str + "\n\n" + strings.Repeat("    ", w.indent) + doc
	}
	w.line("\"\"\"%s\"\"\"", doc)
	g.block(f.Body)
	w.out()
	w.line("")
	w.line("")
}

func (g *pyGen) block(stmts []ir.Stmt) {
	w := g.w
	if len(stmts) == 0 {
		w.line("pass")
		return
	}
	for _, s := range stmts {
		c := ir.CommentsOf(s)
		for _, lc := range c.Leading {
			w.line("#%s", commentText(lc))
		}
		switch s := s.(type) {
		case *ir.AssignStmt:
			w.line("%s = %s", g.local(s.Target), g.expr(s.Expr))
		case *ir.IfStmt:
			w.line("if %s:", g.operand(s.Cond))
			w.in()
			g.block(s.Then)
			w.out()
			if s.HasElse {
				w.line("else:")
				w.in()
				g.block(s.Else)
				w.out()
			}
		case *ir.LoopStmt:
			w.line("while True:")
			w.in()
			g.block(s.Body)
			w.out()
		case *ir.ForStmt:
			if s.Index != "" {
				w.line("for %s, %s in enumerate(%s):", g.local(s.Index), g.local(s.Item), g.operand(s.List))
			} else {
				w.line("for %s in %s:", g.local(s.Item), g.operand(s.List))
			}
			w.in()
			g.block(s.Body)
			w.out()
		case *ir.BreakStmt:
			w.line("break")
		case *ir.ContinueStmt:
			w.line("continue")
		case *ir.ReturnStmt:
			w.line("return %s", g.operand(s.Value))
		case *ir.FailStmt:
			w.line("raise %s(%s)", g.errorClass(), g.operand(s.Message))
		case *ir.PushStmt:
			w.line("%s.append(%s)", g.operand(s.List), g.operand(s.Value))
		case *ir.SetStmt:
			w.line("%s = %s", g.index(s.List, s.Index), g.operand(s.Value))
		}
	}
}

func (g *pyGen) operand(o *ir.Operand) string {
	if o.IsBinding() {
		return g.local(o.Binding)
	}
	return g.literal(o.Lit, o.Type)
}

func (g *pyGen) literal(l *ir.Literal, t *ir.Type) string {
	switch l.Kind {
	case ir.LitBool:
		if l.Bool {
			return "True"
		}
		return "False"
	case ir.LitInt:
		if t != nil && t.Kind == ir.KindF64 {
			if l.Int < 0 {
				return "(" + strconv.FormatInt(l.Int, 10) + ".0)"
			}
			return strconv.FormatInt(l.Int, 10) + ".0"
		}
		if l.Int < 0 {
			return "(" + strconv.FormatInt(l.Int, 10) + ")"
		}
		return strconv.FormatInt(l.Int, 10)
	case ir.LitFloat:
		switch {
		case math.IsNaN(l.Float):
			return "math.nan"
		case math.IsInf(l.Float, 1):
			return "math.inf"
		case math.IsInf(l.Float, -1):
			return "(-math.inf)"
		}
		s := strconv.FormatFloat(l.Float, 'g', -1, 64)
		if !strings.ContainsAny(s, ".e") {
			s += ".0"
		}
		if l.Float < 0 {
			return "(" + s + ")"
		}
		return s
	case ir.LitString:
		if t != nil && t.Kind == ir.KindBytes {
			return pyBytes(l.Str)
		}
		return pyString(l.Str)
	}
	return "None"
}

func (g *pyGen) expr(e *ir.Expr) string {
	a := func(i int) string { return g.operand(e.Args[i]) }
	at := func(i int) *ir.Type { return e.Args[i].Type }
	switch e.Op {
	case "core.literal":
		return g.literal(e.Lit, e.Type)
	case "core.call":
		var args []string
		for _, x := range e.Args {
			args = append(args, g.operand(x))
		}
		if g.b.Hosts[e.Callee] != nil {
			return "_shell." + pyHostName(e.Callee) + "(" + strings.Join(args, ", ") + ")"
		}
		callee := g.b.Funcs[e.Callee]
		return pyFuncName(callee.Name, callee.Public()) + "(" + strings.Join(args, ", ") + ")"
	case "core.record":
		var parts []string
		for i := range e.Args {
			parts = append(parts, a(i))
		}
		return "_bnd_new_" + e.Callee + "(" + strings.Join(parts, ", ") + ")"
	case "core.field":
		return a(0) + "." + pyField(e.Args[1].Lit.Str)
	case "core.copy":
		if at(0).Kind == ir.KindList {
			return "list(" + a(0) + ")"
		}
		return a(0)
	case "core.select":
		return "(" + a(1) + " if " + a(0) + " else " + a(2) + ")"
	case "core.add":
		return "(" + a(0) + " + " + a(1) + ")"
	case "core.sub":
		return "(" + a(0) + " - " + a(1) + ")"
	case "core.mul":
		return "(" + a(0) + " * " + a(1) + ")"
	case "core.div":
		if e.Type.Kind == ir.KindF64 {
			return g.needs.use("_bnd_fdiv") + "(" + a(0) + ", " + a(1) + ")"
		}
		if c, ok := literalDivisor(e); ok {
			return truncDiv(a(0), c, "//", "if", "else")
		}
		return g.needs.use("_bnd_div") + "(" + a(0) + ", " + a(1) + ")"
	case "core.rem":
		if c, ok := literalDivisor(e); ok {
			return truncRem(a(0), c, "%", "if", "else")
		}
		return g.needs.use("_bnd_rem") + "(" + a(0) + ", " + a(1) + ")"
	case "core.bit_and":
		return "(" + a(0) + " & " + a(1) + ")"
	case "core.bit_or":
		return "(" + a(0) + " | " + a(1) + ")"
	case "core.bit_xor":
		return "(" + a(0) + " ^ " + a(1) + ")"
	case "core.neg":
		return "(-" + a(0) + ")"
	case "core.min":
		return "min(" + a(0) + ", " + a(1) + ")"
	case "core.max":
		return "max(" + a(0) + ", " + a(1) + ")"
	case "core.abs":
		return "abs(" + a(0) + ")"
	case "core.eq":
		return "(" + a(0) + " == " + a(1) + ")"
	case "core.ne":
		return "(" + a(0) + " != " + a(1) + ")"
	case "core.lt", "core.lte", "core.gt", "core.gte":
		op := map[string]string{"core.lt": "<", "core.lte": "<=", "core.gt": ">", "core.gte": ">="}[e.Op]
		return "(" + a(0) + " " + op + " " + a(1) + ")"
	case "core.and":
		return "(" + a(0) + " and " + a(1) + ")"
	case "core.or":
		return "(" + a(0) + " or " + a(1) + ")"
	case "core.not":
		return "(not " + a(0) + ")"
	case "core.i64_to_f64":
		return "float(" + a(0) + ")"
	case "core.f64_to_i64":
		return "int(" + a(0) + ")"
	case "core.fixed":
		return "format(" + a(0) + ", f\".{" + a(1) + "}f\")"
	case "core.decimal":
		return "str(" + a(0) + ")"
	case "core.parse_i64":
		return g.needs.use("_bnd_parse_i64") + "(" + a(0) + ")"
	case "core.utf8":
		return a(0) + ".encode(\"utf-8\")"
	case "core.from_utf8":
		return g.needs.use("_bnd_from_utf8") + "(" + a(0) + ")"
	case "core.byte":
		return "bytes([" + a(0) + "])"
	case "core.from_codepoint":
		return g.needs.use("_bnd_from_codepoint") + "(" + a(0) + ")"
	case "core.codepoint_at":
		return "ord(" + g.index(e.Args[0], e.Args[1]) + ")"
	case "core.byte_at":
		return g.index(e.Args[0], e.Args[1])
	case "core.length":
		return "len(" + a(0) + ")"
	case "core.concat":
		var parts []string
		for i := range e.Args {
			parts = append(parts, a(i))
		}
		return "(" + strings.Join(parts, " + ") + ")"
	case "core.slice":
		return g.needs.use("_bnd_slice") + "(" + a(0) + ", " + a(1) + ", " + a(2) + ")"
	case "core.get":
		return g.index(e.Args[0], e.Args[1])
	case "core.contains":
		return "(" + a(1) + " in " + a(0) + ")"
	case "core.starts_with":
		return a(0) + ".startswith(" + a(1) + ")"
	case "core.ends_with":
		return a(0) + ".endswith(" + a(1) + ")"
	case "core.index_of":
		return a(0) + ".find(" + a(1) + ")"
	case "core.split":
		return a(0) + ".split(" + a(1) + ")"
	case "core.join":
		return a(1) + ".join(" + a(0) + ")"
	case "core.repeat":
		return g.needs.use("_bnd_repeat") + "(" + a(0) + ", " + a(1) + ")"
	case "core.trim_space":
		return a(0) + ".strip(\"\\t\\n\\v\\f\\r \\x85\\xa0\\u1680\\u2000\\u2001\\u2002\\u2003\\u2004\\u2005\\u2006\\u2007\\u2008\\u2009\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000\")"
	case "core.trim_ascii":
		return a(0) + ".strip(\" \\t\\n\\r\\f\\v\")"
	case "core.ascii_lower":
		return g.needs.use("_bnd_ascii_lower") + "(" + a(0) + ")"
	case "core.ascii_upper":
		return g.needs.use("_bnd_ascii_upper") + "(" + a(0) + ")"
	case "core.list":
		return "[]"
	case "core.some":
		return a(0)
	case "core.none":
		return "None"
	case "core.is_some":
		return "(" + a(0) + " is not None)"
	case "core.is_none":
		return "(" + a(0) + " is None)"
	case "core.unwrap":
		return g.needs.use("_bnd_unwrap") + "(" + a(0) + ")"
	case "core.unwrap_or":
		return "(" + a(1) + " if " + a(0) + " is None else " + a(0) + ")"
	}
	panic("python backend: no lowering for " + e.Op)
}

var pyHelpers = map[string]string{
	"_bnd_div": `def _bnd_div(a: int, b: int) -> int:
    q = abs(a) // abs(b)
    return -q if (a < 0) != (b < 0) else q
`,
	"_bnd_rem": `def _bnd_rem(a: int, b: int) -> int:
    q = abs(a) // abs(b)
    if (a < 0) != (b < 0):
        q = -q
    return a - b * q
`,
	"_bnd_fdiv": `def _bnd_fdiv(a: float, b: float) -> float:
    if b == 0.0:
        if a == 0.0 or a != a:
            return math.nan
        return math.copysign(math.inf, a) * math.copysign(1.0, b)
    return a / b
`,
	"_bnd_oob": `def _bnd_oob() -> int:
    raise IndexError("index out of range")
`,
	"_bnd_parse_i64": `def _bnd_parse_i64(s: str) -> int | None:
    body = s[1:] if s[:1] in ("+", "-") else s
    # isdigit alone admits other scripts' digits; on ASCII it is exactly 0-9.
    if not (body.isascii() and body.isdigit()):
        return None
    v = int(s)
    if v < -(1 << 63) or v >= (1 << 63):
        return None
    return v
`,
	"_bnd_from_utf8": `def _bnd_from_utf8(b: bytes) -> str | None:
    try:
        return b.decode("utf-8")
    except UnicodeDecodeError:
        return None
`,
	"_bnd_from_codepoint": `def _bnd_from_codepoint(cp: int) -> str:
    if cp < 0 or cp > 0x10FFFF or 0xD800 <= cp <= 0xDFFF:
        raise ValueError("invalid code point")
    return chr(cp)
`,
	"_bnd_slice": `def _bnd_slice(seq, start: int, end: int):
    n = len(seq)
    start = min(max(start, 0), n)
    end = min(max(end, start), n)
    return seq[start:end]
`,
	"_bnd_repeat": `def _bnd_repeat(s: str, n: int) -> str:
    if n < 0:
        raise ValueError("negative repeat count")
    return s * n
`,
	"_bnd_ascii_lower": `_BND_LOWER = str.maketrans("ABCDEFGHIJKLMNOPQRSTUVWXYZ", "abcdefghijklmnopqrstuvwxyz")


def _bnd_ascii_lower(s: str) -> str:
    return s.translate(_BND_LOWER)
`,
	"_bnd_ascii_upper": `_BND_UPPER = str.maketrans("abcdefghijklmnopqrstuvwxyz", "ABCDEFGHIJKLMNOPQRSTUVWXYZ")


def _bnd_ascii_upper(s: str) -> str:
    return s.translate(_BND_UPPER)
`,
	"_bnd_unwrap": `def _bnd_unwrap(o):
    if o is None:
        raise ValueError("unwrap of an absent value")
    return o
`,
}

func (g *pyGen) prelude() string {
	names := g.needs.sorted()
	if len(names) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("# Runtime primitives the lowering uses. They implement the Core operations'\n# documented semantics where Python's own differ.\n\n\n")
	for _, n := range names {
		sb.WriteString(pyHelpers[n])
		sb.WriteString("\n\n")
	}
	return sb.String()
}

func (g *pyGen) dispatch(funcs []*ir.Func) string {
	w := newWriter("    ")
	w.line("# Code generated by boundaries compile; DO NOT EDIT.")
	w.line("#")
	w.line("# The conformance dispatch table: how the runner decodes fixture arguments,")
	w.line("# calls each public function and encodes its result.")
	w.line("from . import core_gen")
	for _, ns := range g.surface.Namespaces {
		w.line("from . import %s_gen", ns)
	}
	module := func(ns string) string {
		if ns == "" {
			return "core_gen"
		}
		return ns + "_gen"
	}
	w.line("")
	w.line("# %s", MarkerBegin)
	w.line("")
	w.line("ERROR = core_gen.%s", g.errorClass())
	w.line("")
	w.line("RECORDS = {")
	for _, r := range g.b.RecordList() {
		if !g.surface.Public(r.Name) {
			continue
		}
		var fields []string
		for _, f := range r.Fields {
			fields = append(fields, fmt.Sprintf("(%q, %q, %q)", f.Name, pyField(f.Name), f.Type.String()))
		}
		w.line("    %q: (%s.%s, [%s]),", r.Name, module(g.surface.Records[r.Name]), r.Name, strings.Join(fields, ", "))
	}
	w.line("}")
	w.line("")
	w.line("FUNCTIONS = {")
	for _, f := range funcs {
		if !f.Public() {
			continue
		}
		var params []string
		for _, p := range f.Params {
			params = append(params, fmt.Sprintf("%q", p.Type.String()))
		}
		throws := "False"
		if f.Throws {
			throws = "True"
		}
		w.line("    %q: (%s.%s, [%s], %q, %s),", f.Name, module(f.Namespace()), pyFuncName(f.Name, true), strings.Join(params, ", "), f.Ret.String(), throws)
	}
	w.line("}")
	w.line("")
	w.line("# %s", MarkerEnd)
	return w.String()
}

func (g *pyGen) shell() string {
	w := newWriter("    ")
	w.line("\"\"\"The hand-written shell of %s for Python.", g.opts.Project)
	w.line("")
	w.line("It implements the host capabilities the IR declares and may add idiomatic")
	w.line("wrappers over the generated core. It must not decide anything the IR owns.")
	w.line("\"\"\"")
	w.line("")
	hosts := g.b.HostList()
	if len(hosts) == 0 {
		w.line("# The IR declares no host capabilities yet. When it does, implement them here")
		w.line("# as functions named host_<name>; the generated core calls them.")
		return w.String()
	}
	if records := hostRecords(g.b); len(records) > 0 {
		for i, name := range records {
			records[i] = g.recordName(name)
		}
		w.line("from .core_gen import %s", strings.Join(records, ", "))
		w.line("")
	}
	for _, h := range hosts {
		g.locals = newNames()
		w.line("")
		w.line("def %s(%s) -> %s:", pyHostName(h.Name), g.params(h.Params), g.pyType(h.Ret))
		if a := h.Attr("doc"); a != nil {
			w.line("    \"\"\"%s\"\"\"", a.Str)
		} else {
			w.line("    \"\"\"Implements the IR host capability @%s.\"\"\"", h.Name)
		}
		w.line("    raise NotImplementedError(\"host @%s is not implemented in the Python shell\")", h.Name)
		w.line("")
	}
	return w.String()
}

const pyRunner = `# Code generated by boundaries compile; DO NOT EDIT.
#
# Replays every fixture the oracle extractor measured through the generated
# core. BOUNDARIES_FIXTURES overrides the fixtures directory.
import base64
import json
import math
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from __PKG__.dispatch_gen import ERROR, FUNCTIONS, RECORDS  # noqa: E402


def _bnd_parse_type(t: str):
    t = t.strip()
    if t.startswith("list<"):
        return ("list", _bnd_parse_type(t[5:-1]))
    if t.startswith("optional<"):
        return ("optional", _bnd_parse_type(t[9:-1]))
    if t.startswith("@"):
        return ("record", t[1:])
    return (t, None)


def _bnd_decode(v, t: str):
    kind, elem = _bnd_parse_type(t)
    if kind == "optional":
        return None if v is None else _bnd_decode(v, t[9:-1])
    if v is None:
        raise ValueError(f"expected {t}, got null")
    if kind == "bool":
        if not isinstance(v, bool):
            raise ValueError(f"expected bool, got {v!r}")
        return v
    if kind == "i64":
        if isinstance(v, bool) or not isinstance(v, (int, float)) or int(v) != v:
            raise ValueError(f"expected i64, got {v!r}")
        return int(v)
    if kind == "f64":
        if isinstance(v, str):
            return {"NaN": math.nan, "Infinity": math.inf, "-Infinity": -math.inf}[v]
        if isinstance(v, bool) or not isinstance(v, (int, float)):
            raise ValueError(f"expected f64, got {v!r}")
        return float(v)
    if kind == "string":
        if not isinstance(v, str):
            raise ValueError(f"expected string, got {v!r}")
        return v
    if kind == "bytes":
        if not isinstance(v, dict) or "bytes_base64" not in v:
            raise ValueError(f"expected bytes, got {v!r}")
        return base64.b64decode(v["bytes_base64"])
    if kind == "list":
        if not isinstance(v, list):
            raise ValueError(f"expected list, got {v!r}")
        return [_bnd_decode(x, t[5:-1]) for x in v]
    if kind == "record":
        cls, fields = RECORDS[elem]
        if not isinstance(v, dict):
            raise ValueError(f"expected {elem}, got {v!r}")
        return cls(*[_bnd_decode(v.get(name), ft) for name, _attr, ft in fields])
    raise ValueError(f"unknown type {t}")


def _bnd_encode(v, t: str):
    kind, elem = _bnd_parse_type(t)
    if kind == "optional":
        return None if v is None else _bnd_encode(v, t[9:-1])
    if kind == "i64":
        # Python integers do not overflow; a result outside i64 is a value
        # the 64-bit targets cannot produce, so report it rather than pass.
        if not -(1 << 63) <= v < (1 << 63):
            raise ValueError(f"i64 result out of range: {v}")
        return v
    if kind == "f64":
        if math.isnan(v):
            return "NaN"
        if math.isinf(v):
            return "Infinity" if v > 0 else "-Infinity"
        return float(v)
    if kind == "bytes":
        return {"bytes_base64": base64.b64encode(v).decode("ascii")}
    if kind == "list":
        return [_bnd_encode(x, t[5:-1]) for x in v]
    if kind == "record":
        _, fields = RECORDS[elem]
        return {name: _bnd_encode(getattr(v, attr), ft) for name, attr, ft in fields}
    return v


def _bnd_canonical(v) -> str:
    return json.dumps(v, sort_keys=True, separators=(",", ":"), ensure_ascii=False)


def _bnd_main() -> int:
    fixtures = os.environ.get("BOUNDARIES_FIXTURES") or os.path.join(os.path.dirname(os.path.abspath(__file__)), "__FIXTURES__")
    files = []
    for root, _, names in os.walk(fixtures):
        files.extend(os.path.join(root, n) for n in names if n.endswith(".json"))
    files.sort()
    passed = failed = skipped = errors = 0
    for path in files:
        with open(path, encoding="utf-8") as fh:
            cases = json.load(fh)
        for i, case in enumerate(cases):
            fn_name = case.get("function")
            label = f"{os.path.basename(path)}#{i} {case.get('name')} ({fn_name})"
            entry = FUNCTIONS.get(fn_name)
            if entry is None:
                skipped += 1
                continue
            fn, params, ret, _throws = entry
            try:
                args = [_bnd_decode(v, t) for v, t in zip(case.get("args", []), params)]
                if len(args) != len(params):
                    raise ValueError(f"{fn_name} takes {len(params)} argument(s), fixture has {len(case.get('args', []))}")
            except Exception as exc:  # noqa: BLE001
                print(f"ERROR {label}: {exc}")
                errors += 1
                continue
            failure = None
            result = None
            try:
                result = fn(*args)
            except ERROR as exc:
                failure = str(exc)
            except Exception as exc:  # noqa: BLE001
                print(f"ERROR {label}: trap {type(exc).__name__}: {exc}")
                errors += 1
                continue
            if "expected_error" in case:
                if failure is None:
                    print(f"FAIL {label}: expected error {case['expected_error']!r}, got {_bnd_canonical(_bnd_encode(result, ret))}")
                    failed += 1
                elif failure != case["expected_error"]:
                    print(f"FAIL {label}: expected error {case['expected_error']!r}, got {failure!r}")
                    failed += 1
                else:
                    passed += 1
                continue
            if failure is not None:
                print(f"FAIL {label}: unexpected error {failure!r}")
                failed += 1
                continue
            try:
                want = _bnd_canonical(_bnd_encode(_bnd_decode(case.get("expected"), ret), ret))
            except Exception as exc:  # noqa: BLE001
                print(f"ERROR {label}: expected value does not decode: {exc}")
                errors += 1
                continue
            try:
                got = _bnd_canonical(_bnd_encode(result, ret))
            except Exception as exc:  # noqa: BLE001
                print(f"ERROR {label}: {exc}")
                errors += 1
                continue
            if got != want:
                print(f"FAIL {label}:\n  expected {want}\n  got      {got}")
                failed += 1
                continue
            passed += 1
    print("BOUNDARIES_RESULT " + json.dumps({"target": "python", "passed": passed, "failed": failed, "skipped": skipped, "errors": errors}))
    return 1 if failed or errors else 0


if __name__ == "__main__":
    sys.exit(_bnd_main())
`

// index renders seq[i] with the IR's trap on a negative index. Python
// raises IndexError past the end by itself; only a negative index needs a
// guard, since Python would count it from the end, and a non-negative
// literal needs none. Inline, because a helper call per element access is
// the dominant cost of a Python loop (bbtree measured the same).
func (g *pyGen) index(seq, idx *ir.Operand) string {
	i := g.operand(idx)
	if !idx.IsBinding() && idx.Lit != nil && idx.Lit.Kind == ir.LitInt && idx.Lit.Int >= 0 {
		return g.operand(seq) + "[" + i + "]"
	}
	return g.operand(seq) + "[" + i + " if " + i + " >= 0 else " + g.needs.use("_bnd_oob") + "()]"
}
