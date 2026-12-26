package ir

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Diag is one checker finding.
type Diag struct {
	Pos      Pos
	Severity string // "error" or "warning"
	Msg      string
	Line     string
}

func (d Diag) String() string {
	s := fmt.Sprintf("%s: %s: %s", d.Pos, d.Severity, d.Msg)
	if strings.TrimSpace(d.Line) != "" {
		s += "\n    " + strings.TrimSpace(d.Line)
	}
	return s
}

// CheckOptions configures Check.
type CheckOptions struct {
	// Strict reports advisory findings as warnings.
	Strict bool
	// KnownTargets, when set, is the set a `targets` attribute may name.
	KnownTargets []string
}

// HasErrors reports whether any diagnostic is an error.
func HasErrors(diags []Diag) bool {
	for _, d := range diags {
		if d.Severity == "error" {
			return true
		}
	}
	return false
}

var (
	funcNameRe   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	recordNameRe = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	bindingRe    = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
	fieldNameRe  = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

var funcAttrs = map[string]LitKind{"namespace": LitString, "oracle": LitString, "targets": LitString, "public": LitBool, "doc": LitString}
var hostAttrs = map[string]LitKind{"doc": LitString, "effect": LitString, "oracle": LitString}
var recordAttrs = map[string]LitKind{"public": LitBool, "oracle": LitString, "doc": LitString}

type checker struct {
	b     *Bundle
	opts  CheckOptions
	diags []Diag
}

func (c *checker) line(pos Pos) string {
	if c.b == nil || c.b.Lines == nil {
		return ""
	}
	lines := c.b.Lines[pos.File]
	if pos.Line >= 1 && pos.Line <= len(lines) {
		return lines[pos.Line-1]
	}
	return ""
}

func (c *checker) errorf(pos Pos, format string, args ...any) {
	c.diags = append(c.diags, Diag{Pos: pos, Severity: "error", Msg: fmt.Sprintf(format, args...), Line: c.line(pos)})
}

func (c *checker) warnf(pos Pos, format string, args ...any) {
	if c.opts.Strict {
		c.diags = append(c.diags, Diag{Pos: pos, Severity: "warning", Msg: fmt.Sprintf(format, args...), Line: c.line(pos)})
	}
}

// Check validates a loaded bundle and annotates it with resolved types. The
// backends require a bundle that checked without errors.
func Check(b *Bundle, opts CheckOptions) []Diag {
	c := &checker{b: b, opts: opts}
	for _, m := range b.Modules {
		if m.Version != Version {
			c.errorf(m.Pos, "unknown module version %q (supported: %q)", m.Version, Version)
		}
	}
	c.declarations()
	c.checkSurface()
	for _, d := range b.Declarations {
		if !funcNameRe.MatchString(d.Name) {
			c.errorf(d.Pos, "invalid %s symbol @%s", d.Phase, d.Name)
		}
		if len(d.Steps) == 0 {
			c.errorf(d.Pos, "empty %s @%s", d.Phase, d.Name)
		}
		for _, s := range d.Steps {
			if err := CheckInstruction(d.Phase, s); err != nil {
				diag := err.(*Error)
				c.errorf(diag.Pos, "%s", diag.Msg)
			}
		}
	}
	for _, f := range b.FuncList() {
		c.function(f)
	}
	b.Links = nil
	if !HasErrors(c.diags) {
		graph, err := Link(b)
		switch e := err.(type) {
		case nil:
			b.Links = graph
		case *LinkError:
			c.errorf(e.Pos, "%s: %v", e.Op, e.Cause)
		case *Error:
			c.errorf(e.Pos, "%s", e.Msg)
		default:
			c.errorf(Pos{}, "%v", err)
		}
	}
	sort.SliceStable(c.diags, func(i, j int) bool {
		a, b := c.diags[i].Pos, c.diags[j].Pos
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
	return c.diags
}

func (c *checker) checkAttrs(pos Pos, kind string, attrs []*Attr, allowed map[string]LitKind) {
	for _, a := range attrs {
		want, ok := allowed[a.Name]
		if !ok {
			var names []string
			for n := range allowed {
				names = append(names, n)
			}
			sort.Strings(names)
			c.errorf(pos, "%s attribute %q is not recognised (%s)", kind, a.Name, strings.Join(names, ", "))
			continue
		}
		if a.Kind != want {
			c.errorf(pos, "%s attribute %q must be a %s", kind, a.Name, want)
		}
	}
}

func (c *checker) declarations() {
	b := c.b
	for _, r := range b.RecordList() {
		if !recordNameRe.MatchString(r.Name) {
			c.errorf(r.Pos, "record @%s: record names are PascalCase", r.Name)
		}
		c.checkAttrs(r.Pos, "record", r.Attrs, recordAttrs)
		spelled := map[string]string{}
		for _, f := range r.Fields {
			if !fieldNameRe.MatchString(f.Name) {
				c.errorf(f.Pos, "record @%s: field %s: field names are snake_case", r.Name, f.Name)
			}
			c.typeExists(f.Pos, f.Type)
			key := pascalCase(f.Name)
			if prev, ok := spelled[key]; ok {
				c.errorf(f.Pos, "record @%s: fields %s and %s both spell %s in Go; rename one", r.Name, prev, f.Name, key)
				continue
			}
			spelled[key] = f.Name
		}
	}
	// Records may not contain themselves, directly or through lists and
	// optionals: a Go struct cannot hold itself by value.
	for _, r := range b.RecordList() {
		c.recordCycle(r, r.Name, map[string]bool{})
	}
	// A record and a function share one namespace in targets that spell
	// public functions in PascalCase (Go), so @Version and @version collide.
	for _, r := range b.RecordList() {
		for _, f := range b.FuncList() {
			if pascalCase(f.Name) == r.Name {
				c.errorf(r.Pos, "record @%s collides with func @%s: targets that spell functions in PascalCase cannot tell them apart; rename one", r.Name, f.Name)
			}
		}
	}
	// Go and TypeScript spell functions and hosts in camelCase or
	// PascalCase, which drops underscores: @parse_v1 and @parse_v_1 would
	// both become ParseV1.
	spelled := map[string]string{}
	for _, f := range b.FuncList() {
		key := pascalCase(f.Name)
		if prev, ok := spelled[key]; ok {
			c.errorf(f.Pos, "func @%s collides with func @%s: both spell %s in targets that drop underscores; rename one", f.Name, prev, key)
			continue
		}
		spelled[key] = f.Name
	}
	spelledHost := map[string]string{}
	for _, h := range b.HostList() {
		key := pascalCase(h.Name)
		if prev, ok := spelledHost[key]; ok {
			c.errorf(h.Pos, "host @%s collides with host @%s: both spell host%s in targets that drop underscores; rename one", h.Name, prev, key)
			continue
		}
		spelledHost[key] = h.Name
	}
	for _, h := range b.HostList() {
		if !funcNameRe.MatchString(h.Name) {
			c.errorf(h.Pos, "host @%s: host names are snake_case", h.Name)
		}
		c.checkAttrs(h.Pos, "host", h.Attrs, hostAttrs)
		for _, p := range h.Params {
			if !bindingRe.MatchString(p.Name) {
				c.errorf(h.Pos, "host @%s: parameter %%%s: binding names are snake_case", h.Name, p.Name)
			}
			c.typeExists(h.Pos, p.Type)
		}
		c.typeExists(h.Pos, h.Ret)
	}
	for _, f := range b.FuncList() {
		if !funcNameRe.MatchString(f.Name) {
			c.errorf(f.Pos, "func @%s: function names are snake_case", f.Name)
		}
		if strings.HasPrefix(f.Name, "bnd") {
			c.errorf(f.Pos, "func @%s: the bnd prefix is reserved for the compiler's runtime helpers", f.Name)
		}
		c.checkAttrs(f.Pos, "func", f.Attrs, funcAttrs)
		if f.Oracle() == "" {
			c.errorf(f.Pos, "func @%s has no oracle provenance: add attributes { oracle = \"<source>:<symbol>\" } naming the oracle code it reproduces", f.Name)
		}
		if a := f.Attr("targets"); a != nil {
			targets := splitList(a.Str)
			if len(targets) == 0 {
				c.errorf(f.Pos, "func @%s: targets is empty", f.Name)
			}
			if len(c.opts.KnownTargets) > 0 {
				for _, t := range targets {
					if !contains(c.opts.KnownTargets, t) {
						c.errorf(f.Pos, "func @%s: unknown target %q (known: %s)", f.Name, t, strings.Join(c.opts.KnownTargets, ", "))
					}
				}
			}
		}
		for _, p := range f.Params {
			if !bindingRe.MatchString(p.Name) {
				c.errorf(f.Pos, "func @%s: parameter %%%s: binding names are snake_case", f.Name, p.Name)
			}
			c.typeExists(f.Pos, p.Type)
		}
		c.typeExists(f.Pos, f.Ret)
	}
}

func (c *checker) recordCycle(r *Record, root string, seen map[string]bool) {
	if seen[r.Name] {
		return
	}
	seen[r.Name] = true
	for _, f := range r.Fields {
		for _, name := range recordNames(f.Type) {
			if name == root {
				c.errorf(r.Pos, "record @%s contains itself through field %s; recursive records cannot be laid out by value in every target", root, f.Name)
				return
			}
			if next := c.b.Records[name]; next != nil {
				c.recordCycle(next, root, seen)
			}
		}
	}
}

func recordNames(t *Type) []string {
	switch t.Kind {
	case KindRecord:
		return []string{t.Name}
	case KindList, KindOptional:
		return recordNames(t.Elem)
	}
	return nil
}

func (c *checker) typeExists(pos Pos, t *Type) bool {
	if t == nil {
		return false
	}
	switch t.Kind {
	case KindRecord:
		if c.b.Records[t.Name] == nil {
			c.errorf(pos, "unknown record @%s", t.Name)
			return false
		}
	case KindList, KindOptional:
		return c.typeExists(pos, t.Elem)
	}
	return true
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ---- function bodies ----

type varInfo struct {
	name    string
	typ     *Type
	pos     Pos
	isParam bool
	read    bool
	// fresh is true while a list binding may be mutated: it was produced by
	// core.list, core.copy, core.concat, core.slice or core.split and has not
	// since been stored, passed or returned.
	fresh    bool
	sharedAt Pos
	// iterating counts enclosing core.for loops over this binding.
	iterating int
}

type scope struct {
	vars   map[string]*varInfo
	parent *scope
}

func (s *scope) lookup(name string) *varInfo {
	for sc := s; sc != nil; sc = sc.parent {
		if v, ok := sc.vars[name]; ok {
			return v
		}
	}
	return nil
}

type fnCtx struct {
	c         *checker
	f         *Func
	loopDepth int
	all       []*varInfo
}

func (c *checker) function(f *Func) {
	fc := &fnCtx{c: c, f: f}
	root := &scope{vars: map[string]*varInfo{}}
	for _, p := range f.Params {
		v := &varInfo{name: p.Name, typ: p.Type, pos: f.Pos, isParam: true}
		root.vars[p.Name] = v
		fc.all = append(fc.all, v)
	}
	exits, returns := fc.block(f.Body, root)
	if !exits || !returns {
		c.errorf(f.Pos, "func @%s: not every path ends with core.return or core.fail", f.Name)
	}
	f.Locals = map[string]*Type{}
	for _, v := range fc.all {
		if !v.isParam {
			f.Locals[v.name] = v.typ
		}
		if !v.read && !v.isParam {
			c.errorf(v.pos, "func @%s: %%%s is declared but never read", f.Name, v.name)
		}
	}
}

// block checks a statement list. exits reports that control cannot fall
// through the end of the block; returns reports that every path through the
// block ends in core.return or core.fail (a break or continue is an exit that
// does not return).
func (fc *fnCtx) block(stmts []Stmt, sc *scope) (exits, returns bool) {
	c := fc.c
	for i, s := range stmts {
		if exits {
			c.errorf(s.Position(), "unreachable statement")
			return exits, returns
		}
		switch s := s.(type) {
		case *AssignStmt:
			fc.assign(s, sc)
		case *IfStmt:
			fc.operand(s.Cond, TBool, sc, false)
			thenScope := &scope{vars: map[string]*varInfo{}, parent: sc}
			tExit, tRet := fc.block(s.Then, thenScope)
			if s.HasElse {
				elseScope := &scope{vars: map[string]*varInfo{}, parent: sc}
				eExit, eRet := fc.block(s.Else, elseScope)
				exits, returns = tExit && eExit, tRet && eRet
			}
		case *LoopStmt:
			fc.loopDepth++
			body := &scope{vars: map[string]*varInfo{}, parent: sc}
			fc.block(s.Body, body)
			fc.loopDepth--
			if !hasBreak(s.Body) {
				// An infinite loop never falls through; it can only leave
				// through return or fail.
				exits, returns = true, true
			}
		case *ForStmt:
			listType := fc.operand(s.List, nil, sc, false)
			var elem *Type
			if listType != nil {
				if listType.Kind != KindList {
					c.errorf(s.Pos, "core.for iterates a list, not %s", listType)
				} else {
					elem = listType.Elem
				}
			}
			body := &scope{vars: map[string]*varInfo{}, parent: sc}
			var iterated *varInfo
			if s.List.IsBinding() {
				iterated = sc.lookup(s.List.Binding)
			}
			if iterated != nil {
				iterated.iterating++
			}
			fc.declare(s.Pos, s.Item, elem, body, false)
			if s.Index != "" {
				fc.declare(s.Pos, s.Index, TI64, body, false)
			}
			fc.loopDepth++
			fc.block(s.Body, body)
			fc.loopDepth--
			if iterated != nil {
				iterated.iterating--
			}
		case *BreakStmt:
			if fc.loopDepth == 0 {
				c.errorf(s.Pos, "core.break outside a loop")
			}
			exits = true
		case *ContinueStmt:
			if fc.loopDepth == 0 {
				c.errorf(s.Pos, "core.continue outside a loop")
			}
			exits = true
		case *ReturnStmt:
			fc.operand(s.Value, fc.f.Ret, sc, true)
			if s.Ascribed != nil && !s.Ascribed.Equal(fc.f.Ret) {
				c.errorf(s.Pos, "core.return ascribes %s but @%s returns %s", s.Ascribed, fc.f.Name, fc.f.Ret)
			}
			exits, returns = true, true
		case *FailStmt:
			fc.operand(s.Message, TString, sc, false)
			if !fc.f.Throws {
				c.errorf(s.Pos, "core.fail in @%s, which does not declare throws: write `-> %s throws`", fc.f.Name, fc.f.Ret)
			}
			exits, returns = true, true
		case *PushStmt:
			target := fc.mutableList(s.Pos, "core.push", s.List, sc)
			var elem *Type
			if target != nil {
				elem = target.typ.Elem
			}
			if s.Value.IsBinding() && target != nil && s.Value.Binding == target.name {
				c.errorf(s.Pos, "core.push %%%s into itself would make a cyclic list", target.name)
			}
			fc.operand(s.Value, elem, sc, true)
		case *SetStmt:
			target := fc.mutableList(s.Pos, "core.set", s.List, sc)
			var elem *Type
			if target != nil {
				elem = target.typ.Elem
			}
			fc.operand(s.Index, TI64, sc, false)
			if s.Value.IsBinding() && target != nil && s.Value.Binding == target.name {
				c.errorf(s.Pos, "core.set %%%s into itself would make a cyclic list", target.name)
			}
			fc.operand(s.Value, elem, sc, true)
		}
		_ = i
	}
	return exits, returns
}

func hasBreak(stmts []Stmt) bool {
	for _, s := range stmts {
		switch s := s.(type) {
		case *BreakStmt:
			return true
		case *IfStmt:
			if hasBreak(s.Then) || hasBreak(s.Else) {
				return true
			}
		}
	}
	return false
}

func (fc *fnCtx) declare(pos Pos, name string, typ *Type, sc *scope, fresh bool) *varInfo {
	c := fc.c
	if !bindingRe.MatchString(name) {
		c.errorf(pos, "%%%s: binding names are snake_case", name)
	}
	if prev := sc.lookup(name); prev != nil {
		if prev.isParam {
			c.errorf(pos, "%%%s is a parameter of @%s; a parameter cannot be redeclared", name, fc.f.Name)
		} else {
			c.errorf(pos, "%%%s is already declared at line %d; use '=' to mutate it, or choose another name (bindings do not shadow)", name, prev.pos.Line)
		}
		return prev
	}
	v := &varInfo{name: name, typ: typ, pos: pos, fresh: fresh}
	sc.vars[name] = v
	fc.all = append(fc.all, v)
	return v
}

func (fc *fnCtx) assign(s *AssignStmt, sc *scope) {
	c := fc.c
	var expected *Type
	var existing *varInfo
	if s.Declare {
		expected = s.Ascribed
	} else {
		existing = sc.lookup(s.Target)
		if existing == nil {
			c.errorf(s.Pos, "%%%s is not declared; use ':=' to declare it%s", s.Target, fc.suggestBinding(s.Target, sc))
		} else {
			if existing.isParam {
				c.errorf(s.Pos, "%%%s is a parameter of @%s; parameters are read-only, declare a new binding", s.Target, fc.f.Name)
			}
			expected = existing.typ
			if s.Ascribed != nil && !s.Ascribed.Equal(existing.typ) {
				c.errorf(s.Pos, "%%%s is %s, not %s", s.Target, existing.typ, s.Ascribed)
			}
		}
	}
	typ := fc.expr(s.Expr, expected, sc)
	if typ != nil && s.Ascribed != nil && !typ.Equal(s.Ascribed) {
		c.errorf(s.Pos, "%s produces %s, not %s", s.Expr.Op, typ, s.Ascribed)
	}
	if typ == nil && s.Ascribed != nil {
		typ = s.Ascribed
	}
	fresh := producesFresh(s.Expr)
	if s.Declare {
		if typ == nil {
			typ = expected
		}
		if typ == nil {
			c.errorf(s.Pos, "cannot infer the type of %%%s; ascribe it: %%%s := %s ... : <type>", s.Target, s.Target, s.Expr.Op)
		}
		fc.declare(s.Pos, s.Target, typ, sc, fresh)
		return
	}
	if existing != nil {
		existing.fresh = fresh
		if typ != nil && !typ.Equal(existing.typ) {
			c.errorf(s.Pos, "%%%s is %s; cannot assign %s", s.Target, existing.typ, typ)
		}
	}
}

func producesFresh(e *Expr) bool {
	switch e.Op {
	case "core.list", "core.copy", "core.concat", "core.slice", "core.split":
		return true
	}
	return false
}

func (fc *fnCtx) suggestBinding(name string, sc *scope) string {
	var names []string
	for s := sc; s != nil; s = s.parent {
		for n := range s.vars {
			names = append(names, n)
		}
	}
	if best := nearest(name, names); best != "" {
		return fmt.Sprintf("; did you mean %%%s?", best)
	}
	return ""
}

// mutableList resolves the target of core.push or core.set.
func (fc *fnCtx) mutableList(pos Pos, op string, o *Operand, sc *scope) *varInfo {
	c := fc.c
	if !o.IsBinding() {
		c.errorf(pos, "%s mutates a list binding, not a literal", op)
		return nil
	}
	v := sc.lookup(o.Binding)
	if v == nil {
		c.errorf(pos, "%%%s is not declared%s", o.Binding, fc.suggestBinding(o.Binding, sc))
		return nil
	}
	v.read = true
	o.Type = v.typ
	if v.typ == nil {
		return nil
	}
	if v.typ.Kind != KindList {
		c.errorf(pos, "%s needs a list; %%%s is %s", op, v.name, v.typ)
		return nil
	}
	switch {
	case v.isParam:
		c.errorf(pos, "%%%s is a parameter; parameters are read-only in every target, so copy it first: %%mine := core.copy (%%%s) : %s", v.name, v.name, v.typ)
		return nil
	case v.iterating > 0:
		c.errorf(pos, "%%%s is being iterated by an enclosing core.for and cannot be mutated inside it", v.name)
		return nil
	case !v.fresh:
		if v.sharedAt.Line > 0 {
			c.errorf(pos, "%%%s was passed, stored or returned at line %d and may be aliased; a list cannot be mutated after it is shared (core.copy it first)", v.name, v.sharedAt.Line)
		} else {
			c.errorf(pos, "%%%s was read from another value and may alias it; copy it with core.copy before mutating", v.name)
		}
		return nil
	}
	return v
}

// operand resolves an operand against an expected type (nil when the operand
// fixes its own type). consume marks list bindings as shared.
func (fc *fnCtx) operand(o *Operand, expected *Type, sc *scope, consume bool) *Type {
	c := fc.c
	if o.IsBinding() {
		v := sc.lookup(o.Binding)
		if v == nil {
			c.errorf(o.Pos, "%%%s is not declared%s", o.Binding, fc.suggestBinding(o.Binding, sc))
			return expected
		}
		v.read = true
		o.Type = v.typ
		if expected != nil && v.typ != nil && !v.typ.Equal(expected) {
			c.errorf(o.Pos, "%%%s is %s, expected %s", v.name, v.typ, expected)
		}
		if consume && v.typ != nil && v.typ.Kind == KindList && v.fresh {
			v.fresh = false
			v.sharedAt = o.Pos
		}
		return v.typ
	}
	lit := o.Lit
	var typ *Type
	switch lit.Kind {
	case LitInt:
		typ = TI64
		if expected != nil && expected.Kind == KindF64 {
			lit.Kind, lit.Float = LitFloat, float64(lit.Int)
			typ = TF64
		}
	case LitFloat:
		typ = TF64
	case LitString:
		typ = TString
		if expected != nil && expected.Kind == KindBytes {
			typ = TBytes
		}
	case LitBool:
		typ = TBool
	}
	if expected != nil && !typ.Equal(expected) {
		c.errorf(o.Pos, "literal %s is %s, expected %s", lit.Raw, typ, expected)
	}
	o.Type = typ
	return typ
}

func (fc *fnCtx) arity(e *Expr, spec *OpSpec) bool {
	n := len(e.Args)
	if n < spec.MinArgs || (spec.MaxArgs >= 0 && n > spec.MaxArgs) {
		want := fmt.Sprintf("%d", spec.MinArgs)
		if spec.MaxArgs < 0 {
			want = fmt.Sprintf("at least %d", spec.MinArgs)
		} else if spec.MaxArgs != spec.MinArgs {
			want = fmt.Sprintf("%d to %d", spec.MinArgs, spec.MaxArgs)
		}
		fc.c.errorf(e.Pos, "%s takes %s operand(s), found %d: %s %s", e.Op, want, n, e.Op, spec.Operands)
		return false
	}
	return true
}

// anchor picks the operand type for a homogeneous operation: the expected
// type when the result shares it, else the first binding's type, else the
// first literal's default.
func (fc *fnCtx) anchor(e *Expr, expected *Type, sc *scope) *Type {
	if expected != nil {
		return expected
	}
	for _, a := range e.Args {
		if a.IsBinding() {
			if v := sc.lookup(a.Binding); v != nil {
				return v.typ
			}
			return nil
		}
	}
	for _, a := range e.Args {
		if a.Lit != nil {
			switch a.Lit.Kind {
			case LitInt:
				return TI64
			case LitFloat:
				return TF64
			case LitString:
				return TString
			case LitBool:
				return TBool
			}
		}
	}
	return nil
}

func (fc *fnCtx) expr(e *Expr, expected *Type, sc *scope) *Type {
	t := fc.exprType(e, expected, sc)
	e.Type = t
	return t
}

func (fc *fnCtx) exprType(e *Expr, expected *Type, sc *scope) *Type {
	c := fc.c
	spec, err := ResolveOperation(e.Pos, e.Op, Version, FunctionPhase, Expression)
	if err != nil {
		c.errorf(e.Pos, "%s", err.(*Error).Msg)
		return nil
	}
	switch e.Op {
	case "core.literal":
		o := &Operand{Pos: e.Pos, Lit: e.Lit}
		var want *Type
		if expected != nil {
			switch {
			case e.Lit.Kind == LitString && (expected.Kind == KindString || expected.Kind == KindBytes):
				want = expected
			case e.Lit.Kind == LitInt && expected.IsNumeric():
				want = expected
			}
		}
		return fc.operand(o, want, sc, false)
	case "core.call":
		return fc.call(e, sc)
	case "core.record":
		r := c.b.Records[e.Callee]
		if r == nil {
			c.errorf(e.Pos, "unknown record @%s", e.Callee)
			return nil
		}
		if len(e.Args) != len(r.Fields) {
			c.errorf(e.Pos, "core.record @%s takes %d field value(s) in declaration order (%s), found %d", r.Name, len(r.Fields), fieldNames(r), len(e.Args))
			return RecordType(r.Name)
		}
		for i, a := range e.Args {
			fc.operand(a, r.Fields[i].Type, sc, true)
		}
		return RecordType(r.Name)
	}
	if !fc.arity(e, &spec) {
		for _, a := range e.Args {
			fc.operand(a, nil, sc, false)
		}
		return nil
	}
	num := func(t *Type) bool { return t != nil && t.IsNumeric() }
	switch e.Op {
	case "core.copy":
		return fc.operand(e.Args[0], expected, sc, false)
	case "core.select":
		fc.operand(e.Args[0], TBool, sc, false)
		anchor := expected
		if anchor == nil {
			anchor = fc.anchor(&Expr{Args: e.Args[1:]}, nil, sc)
		}
		fc.operand(e.Args[1], anchor, sc, true)
		fc.operand(e.Args[2], anchor, sc, true)
		return anchor
	case "core.field":
		rt := fc.operand(e.Args[0], nil, sc, false)
		if e.Args[1].Lit == nil || e.Args[1].Lit.Kind != LitString {
			c.errorf(e.Pos, "core.field names the field with a string literal: core.field (%%r, \"name\")")
			return nil
		}
		e.Args[1].Type = TString
		if rt == nil {
			return nil
		}
		if rt.Kind != KindRecord {
			c.errorf(e.Pos, "core.field reads a record, not %s", rt)
			return nil
		}
		r := c.b.Records[rt.Name]
		if r == nil {
			return nil
		}
		for _, f := range r.Fields {
			if f.Name == e.Args[1].Lit.Str {
				return f.Type
			}
		}
		c.errorf(e.Pos, "record @%s has no field %q (fields: %s)", r.Name, e.Args[1].Lit.Str, fieldNames(r))
		return nil
	case "core.add", "core.sub", "core.mul", "core.div", "core.min", "core.max":
		anchor := fc.anchor(e, expected, sc)
		if !num(anchor) {
			c.errorf(e.Pos, "%s needs i64 or f64 operands, found %s", e.Op, anchor)
		}
		for _, a := range e.Args {
			fc.operand(a, anchor, sc, false)
		}
		if e.Op == "core.div" {
			fc.literalDivisor(e, anchor)
		}
		return anchor
	case "core.neg", "core.abs":
		anchor := fc.anchor(e, expected, sc)
		if !num(anchor) {
			c.errorf(e.Pos, "%s needs an i64 or f64 operand, found %s", e.Op, anchor)
		}
		fc.operand(e.Args[0], anchor, sc, false)
		return anchor
	case "core.rem":
		for _, a := range e.Args {
			fc.operand(a, TI64, sc, false)
		}
		fc.literalDivisor(e, TI64)
		return TI64
	case "core.bit_and", "core.bit_or", "core.bit_xor":
		for _, a := range e.Args {
			fc.operand(a, TI64, sc, false)
		}
		return TI64
	case "core.eq", "core.ne":
		anchor := fc.anchor(e, nil, sc)
		if anchor != nil && !anchor.IsScalar() {
			c.errorf(e.Pos, "%s compares scalars; %s values compare field by field or item by item", e.Op, anchor)
		}
		for _, a := range e.Args {
			fc.operand(a, anchor, sc, false)
		}
		return TBool
	case "core.lt", "core.lte", "core.gt", "core.gte":
		anchor := fc.anchor(e, nil, sc)
		if anchor != nil && !anchor.IsOrdered() {
			c.errorf(e.Pos, "%s orders i64, f64, string or bytes, not %s", e.Op, anchor)
		}
		for _, a := range e.Args {
			fc.operand(a, anchor, sc, false)
		}
		return TBool
	case "core.and", "core.or", "core.not":
		for _, a := range e.Args {
			fc.operand(a, TBool, sc, false)
		}
		return TBool
	case "core.i64_to_f64":
		fc.operand(e.Args[0], TI64, sc, false)
		return TF64
	case "core.f64_to_i64":
		fc.operand(e.Args[0], TF64, sc, false)
		return TI64
	case "core.decimal":
		fc.operand(e.Args[0], TI64, sc, false)
		return TString
	case "core.fixed":
		fc.operand(e.Args[0], TF64, sc, false)
		fc.operand(e.Args[1], TI64, sc, false)
		return TString
	case "core.parse_i64":
		fc.operand(e.Args[0], TString, sc, false)
		return OptionalOf(TI64)
	case "core.utf8":
		fc.operand(e.Args[0], TString, sc, false)
		return TBytes
	case "core.from_utf8":
		fc.operand(e.Args[0], TBytes, sc, false)
		return OptionalOf(TString)
	case "core.byte":
		fc.operand(e.Args[0], TI64, sc, false)
		return TBytes
	case "core.from_codepoint":
		fc.operand(e.Args[0], TI64, sc, false)
		return TString
	case "core.codepoint_at":
		fc.operand(e.Args[0], TString, sc, false)
		fc.operand(e.Args[1], TI64, sc, false)
		return TI64
	case "core.byte_at":
		fc.operand(e.Args[0], TBytes, sc, false)
		fc.operand(e.Args[1], TI64, sc, false)
		return TI64
	case "core.length":
		t := fc.operand(e.Args[0], nil, sc, false)
		if t != nil && !t.IsSequence() {
			c.errorf(e.Pos, "core.length measures a string, bytes or list, not %s", t)
		}
		return TI64
	case "core.concat":
		anchor := fc.anchor(e, expected, sc)
		if anchor != nil && !anchor.IsSequence() {
			c.errorf(e.Pos, "core.concat joins strings, bytes or lists, not %s", anchor)
		}
		for _, a := range e.Args {
			fc.operand(a, anchor, sc, false)
		}
		return anchor
	case "core.slice":
		anchor := fc.anchor(&Expr{Args: e.Args[:1]}, expected, sc)
		if anchor != nil && !anchor.IsSequence() {
			c.errorf(e.Pos, "core.slice cuts a string, bytes or list, not %s", anchor)
		}
		fc.operand(e.Args[0], anchor, sc, false)
		fc.operand(e.Args[1], TI64, sc, false)
		fc.operand(e.Args[2], TI64, sc, false)
		return anchor
	case "core.get":
		t := fc.operand(e.Args[0], nil, sc, false)
		fc.operand(e.Args[1], TI64, sc, false)
		if t == nil {
			return nil
		}
		if t.Kind != KindList {
			c.errorf(e.Pos, "core.get indexes a list, not %s", t)
			return nil
		}
		return t.Elem
	case "core.contains", "core.starts_with", "core.ends_with":
		fc.operand(e.Args[0], TString, sc, false)
		fc.operand(e.Args[1], TString, sc, false)
		return TBool
	case "core.index_of":
		fc.operand(e.Args[0], TString, sc, false)
		fc.operand(e.Args[1], TString, sc, false)
		return TI64
	case "core.split":
		fc.operand(e.Args[0], TString, sc, false)
		fc.operand(e.Args[1], TString, sc, false)
		return ListOf(TString)
	case "core.join":
		fc.operand(e.Args[0], ListOf(TString), sc, false)
		fc.operand(e.Args[1], TString, sc, false)
		return TString
	case "core.repeat":
		fc.operand(e.Args[0], TString, sc, false)
		fc.operand(e.Args[1], TI64, sc, false)
		return TString
	case "core.trim_space", "core.trim_ascii", "core.ascii_lower", "core.ascii_upper":
		fc.operand(e.Args[0], TString, sc, false)
		return TString
	case "core.list":
		if expected == nil || expected.Kind != KindList {
			c.errorf(e.Pos, "core.list needs its type: %%x := core.list : list<T>")
			return nil
		}
		return expected
	case "core.some":
		var want *Type
		if expected != nil && expected.Kind == KindOptional {
			want = expected.Elem
		}
		t := fc.operand(e.Args[0], want, sc, true)
		if t == nil {
			return expected
		}
		if t.Kind == KindOptional {
			c.errorf(e.Pos, "core.some of an optional is not a type (optional<optional<...>>)")
			return nil
		}
		return OptionalOf(t)
	case "core.none":
		if expected == nil || expected.Kind != KindOptional {
			c.errorf(e.Pos, "core.none needs its type: %%x := core.none : optional<T>")
			return nil
		}
		return expected
	case "core.is_some", "core.is_none":
		t := fc.operand(e.Args[0], nil, sc, false)
		if t != nil && t.Kind != KindOptional {
			c.errorf(e.Pos, "%s tests an optional, not %s", e.Op, t)
		}
		return TBool
	case "core.unwrap":
		t := fc.operand(e.Args[0], nil, sc, false)
		if t == nil {
			return nil
		}
		if t.Kind != KindOptional {
			c.errorf(e.Pos, "core.unwrap takes an optional, not %s", t)
			return nil
		}
		return t.Elem
	case "core.unwrap_or":
		t := fc.operand(e.Args[0], nil, sc, false)
		if t == nil {
			fc.operand(e.Args[1], nil, sc, true)
			return nil
		}
		if t.Kind != KindOptional {
			c.errorf(e.Pos, "core.unwrap_or takes an optional, not %s", t)
			fc.operand(e.Args[1], nil, sc, true)
			return nil
		}
		fc.operand(e.Args[1], t.Elem, sc, true)
		return t.Elem
	}
	c.errorf(e.Pos, "operation %s has no typing rule", e.Op)
	return nil
}

func (fc *fnCtx) call(e *Expr, sc *scope) *Type {
	c := fc.c
	var params []*Param
	var ret *Type
	throws := false
	var calleeTargets []string
	if f := c.b.Funcs[e.Callee]; f != nil {
		params, ret, throws, calleeTargets = f.Params, f.Ret, f.Throws, f.Targets()
	} else if h := c.b.Hosts[e.Callee]; h != nil {
		params, ret, throws = h.Params, h.Ret, h.Throws
	} else {
		c.errorf(e.Pos, "unknown function @%s%s", e.Callee, suggestSymbol(c.b, e.Callee))
		for _, a := range e.Args {
			fc.operand(a, nil, sc, true)
		}
		return nil
	}
	if len(e.Args) != len(params) {
		c.errorf(e.Pos, "@%s takes %d argument(s), found %d", e.Callee, len(params), len(e.Args))
		for _, a := range e.Args {
			fc.operand(a, nil, sc, true)
		}
		return ret
	}
	for i, a := range e.Args {
		fc.operand(a, params[i].Type, sc, true)
	}
	if throws && !fc.f.Throws {
		c.errorf(e.Pos, "@%s throws, so @%s must declare throws", e.Callee, fc.f.Name)
	}
	if calleeTargets != nil {
		callerTargets := fc.f.Targets()
		if callerTargets == nil {
			c.errorf(e.Pos, "@%s is compiled only for %s but @%s is compiled for every target; restrict the caller's targets too", e.Callee, strings.Join(calleeTargets, ","), fc.f.Name)
		} else {
			for _, t := range callerTargets {
				if !contains(calleeTargets, t) {
					c.errorf(e.Pos, "@%s is compiled for %s but its callee @%s is not", fc.f.Name, t, e.Callee)
				}
			}
		}
	}
	return ret
}

func suggestSymbol(b *Bundle, name string) string {
	var names []string
	for n := range b.Funcs {
		names = append(names, n)
	}
	for n := range b.Hosts {
		names = append(names, n)
	}
	if best := nearest(name, names); best != "" {
		return fmt.Sprintf("; did you mean @%s?", best)
	}
	return ""
}

func fieldNames(r *Record) string {
	var names []string
	for _, f := range r.Fields {
		names = append(names, f.Name)
	}
	return strings.Join(names, ", ")
}

// pascalCase converts snake_case to PascalCase, the way the Go backend spells
// a public function.
func pascalCase(s string) string {
	var sb strings.Builder
	for _, part := range strings.Split(s, "_") {
		if part == "" {
			continue
		}
		sb.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return sb.String()
}

// literalDivisor rejects an i64 division or remainder by the literal 0. It is
// a trap every target would reach, and Go refuses to compile a constant
// integer division by zero, so the whole package would fail to build.
func (fc *fnCtx) literalDivisor(e *Expr, typ *Type) {
	if typ == nil || typ.Kind != KindI64 || len(e.Args) != 2 {
		return
	}
	d := e.Args[1]
	if !d.IsBinding() && d.Lit != nil && d.Lit.Kind == LitInt && d.Lit.Int == 0 {
		fc.c.errorf(e.Pos, "%s by the literal 0 always traps (and Go rejects it at compile time); guard the divisor or remove the path", e.Op)
	}
}
