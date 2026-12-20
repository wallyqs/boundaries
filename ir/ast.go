// Package ir implements BoundariesIR: the MLIR-styled textual intermediate
// representation that a boundaries project transcribes its oracle into, and
// that the backends compile into each target package.
//
// The syntax is a costume, not a semantics: a module is a set of typed
// functions whose bodies are a small structured imperative language with
// lexically scoped mutable bindings. That is the shape that let the NQ, Sumi
// and Zizek corpora be transcribed from their oracles without restructuring
// the oracle's control flow, and it is the shape a coding agent can author
// and a checker can hold to account.
package ir

import "fmt"

// Pos is a source position. Line and Col are 1-based.
type Pos struct {
	File string
	Line int
	Col  int
}

func (p Pos) String() string {
	if p.File == "" {
		return fmt.Sprintf("%d:%d", p.Line, p.Col)
	}
	return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Col)
}

// Module is one .bir file.
type Module struct {
	Pos      Pos
	Name     string
	Version  string
	Comments []string
	Decls    []Decl
	// End holds comments after the last declaration, before the closing
	// brace; After, comments following the module.
	End   []string
	After []string
}

// Decl is a top-level import, record, host, function or dialect declaration.
type Decl interface {
	Position() Pos
	LeadingComments() []string
}

// Import pulls another module into the bundle.
type Import struct {
	Pos      Pos
	Module   string
	Path     string
	Comments []string
}

// Record is an immutable product type.
type Record struct {
	Pos      Pos
	Name     string
	Fields   []*Field
	Attrs    []*Attr
	Comments []string
	Module   *Module
}

// Field is one record field.
type Field struct {
	Pos      Pos
	Name     string
	Type     *Type
	Leading  []string // comments on the lines above the field
	Trailing string   // a comment on the field's own line
	After    []string // comments after the last field, before the brace
}

// Host declares a function the hand-written shell of every target must
// implement: the seam where the IR reaches the platform (clocks, random
// numbers, sockets) without owning it.
type Host struct {
	Pos      Pos
	Name     string
	Params   []*Param
	Ret      *Type
	Throws   bool
	Attrs    []*Attr
	Comments []string
	Module   *Module
}

// Func is a Core function. Every function names the oracle code it reproduces.
type Func struct {
	Pos      Pos
	Name     string
	Params   []*Param
	Ret      *Type
	Throws   bool
	Attrs    []*Attr
	Body     []Stmt
	Comments []string
	Module   *Module

	// Filled by the checker.
	Locals map[string]*Type // every binding declared in the body, by name
}

// Param is a function or host parameter.
type Param struct {
	Name string
	Type *Type
}

// Attr is one `name = value` entry of an attributes block.
type Attr struct {
	Name string
	Str  string
	Int  int64
	Bool bool
	Kind LitKind
}

func (d *Import) Position() Pos { return d.Pos }
func (d *Record) Position() Pos { return d.Pos }
func (d *Host) Position() Pos   { return d.Pos }
func (d *Func) Position() Pos   { return d.Pos }

func (d *Import) LeadingComments() []string { return d.Comments }
func (d *Record) LeadingComments() []string { return d.Comments }
func (d *Host) LeadingComments() []string   { return d.Comments }
func (d *Func) LeadingComments() []string   { return d.Comments }

// Attr lookup helpers.

func attrOf(attrs []*Attr, name string) *Attr {
	for _, a := range attrs {
		if a.Name == name {
			return a
		}
	}
	return nil
}

// Attr returns the named attribute or nil.
func (f *Func) Attr(name string) *Attr { return attrOf(f.Attrs, name) }

// Attr returns the named attribute or nil.
func (h *Host) Attr(name string) *Attr { return attrOf(h.Attrs, name) }

// Attr returns the named attribute or nil.
func (r *Record) Attr(name string) *Attr { return attrOf(r.Attrs, name) }

// Public reports whether the function is part of the package's public API.
// Functions are public unless `public = false`.
func (f *Func) Public() bool {
	a := f.Attr("public")
	return a == nil || a.Kind != LitBool || a.Bool
}

// Oracle returns the oracle provenance attribute, or "".
func (f *Func) Oracle() string {
	if a := f.Attr("oracle"); a != nil && a.Kind == LitString {
		return a.Str
	}
	return ""
}

// Targets returns the declared target list, or nil for "every target".
func (f *Func) Targets() []string {
	a := f.Attr("targets")
	if a == nil || a.Kind != LitString {
		return nil
	}
	return splitList(a.Str)
}

// Stmt is a body statement.
type Stmt interface {
	Position() Pos
	stmtNode()
}

// Comments carried by statements.
type StmtComments struct {
	Leading  []string
	Trailing string
	// After holds the comments between the last statement of a block and
	// its closing brace; the formatter prints them after the statement.
	After []string
}

// AssignStmt is `%x := expr : T` (declare) or `%x = expr : T` (mutate).
type AssignStmt struct {
	Pos      Pos
	Target   string
	Declare  bool
	Expr     *Expr
	Ascribed *Type
	StmtComments
}

// IfStmt is `core.if %c { ... } else { ... }`.
type IfStmt struct {
	Pos     Pos
	Cond    *Operand
	Then    []Stmt
	Else    []Stmt
	HasElse bool
	StmtComments
}

// LoopStmt is `core.loop { ... }`; the only loop, exited by core.break.
type LoopStmt struct {
	Pos  Pos
	Body []Stmt
	StmtComments
}

// ForStmt is `core.for %item in %list { ... }` or
// `core.for %item, %index in %list { ... }`.
type ForStmt struct {
	Pos   Pos
	Item  string
	Index string
	List  *Operand
	Body  []Stmt
	StmtComments
}

// BreakStmt is `core.break`.
type BreakStmt struct {
	Pos Pos
	StmtComments
}

// ContinueStmt is `core.continue`.
type ContinueStmt struct {
	Pos Pos
	StmtComments
}

// ReturnStmt is `core.return %v : T`.
type ReturnStmt struct {
	Pos      Pos
	Value    *Operand
	Ascribed *Type
	StmtComments
}

// FailStmt is `core.fail %message`: the function's declared error.
type FailStmt struct {
	Pos     Pos
	Message *Operand
	StmtComments
}

// PushStmt is `core.push %list, %value`.
type PushStmt struct {
	Pos   Pos
	List  *Operand
	Value *Operand
	StmtComments
}

// SetStmt is `core.set %list, %index, %value`.
type SetStmt struct {
	Pos   Pos
	List  *Operand
	Index *Operand
	Value *Operand
	StmtComments
}

func (s *AssignStmt) Position() Pos   { return s.Pos }
func (s *IfStmt) Position() Pos       { return s.Pos }
func (s *LoopStmt) Position() Pos     { return s.Pos }
func (s *ForStmt) Position() Pos      { return s.Pos }
func (s *BreakStmt) Position() Pos    { return s.Pos }
func (s *ContinueStmt) Position() Pos { return s.Pos }
func (s *ReturnStmt) Position() Pos   { return s.Pos }
func (s *FailStmt) Position() Pos     { return s.Pos }
func (s *PushStmt) Position() Pos     { return s.Pos }
func (s *SetStmt) Position() Pos      { return s.Pos }

func (*AssignStmt) stmtNode()   {}
func (*IfStmt) stmtNode()       {}
func (*LoopStmt) stmtNode()     {}
func (*ForStmt) stmtNode()      {}
func (*BreakStmt) stmtNode()    {}
func (*ContinueStmt) stmtNode() {}
func (*ReturnStmt) stmtNode()   {}
func (*FailStmt) stmtNode()     {}
func (*PushStmt) stmtNode()     {}
func (*SetStmt) stmtNode()      {}

// Comments returns the statement's comment block.
func CommentsOf(s Stmt) *StmtComments {
	switch s := s.(type) {
	case *AssignStmt:
		return &s.StmtComments
	case *IfStmt:
		return &s.StmtComments
	case *LoopStmt:
		return &s.StmtComments
	case *ForStmt:
		return &s.StmtComments
	case *BreakStmt:
		return &s.StmtComments
	case *ContinueStmt:
		return &s.StmtComments
	case *ReturnStmt:
		return &s.StmtComments
	case *FailStmt:
		return &s.StmtComments
	case *PushStmt:
		return &s.StmtComments
	case *SetStmt:
		return &s.StmtComments
	}
	return nil
}

// Expr is the right-hand side of an assignment: one operation applied to
// operands that are bindings or literals. Expressions never nest.
type Expr struct {
	Pos    Pos
	Op     string // "core.add", "core.call", "core.literal", ...
	Callee string // for core.call and core.record: the @symbol
	Args   []*Operand
	Lit    *Literal // for core.literal
	Type   *Type    // resolved by the checker
}

// Operand is a binding reference or a literal.
type Operand struct {
	Pos     Pos
	Binding string
	Lit     *Literal
	Type    *Type // resolved by the checker
}

// IsBinding reports whether the operand names a binding.
func (o *Operand) IsBinding() bool { return o.Binding != "" }

// LitKind classifies literals.
type LitKind int

const (
	LitInt LitKind = iota + 1
	LitFloat
	LitString
	LitBool
)

func (k LitKind) String() string {
	switch k {
	case LitInt:
		return "int"
	case LitFloat:
		return "float"
	case LitString:
		return "string"
	case LitBool:
		return "bool"
	}
	return "?"
}

// Literal is a constant operand.
type Literal struct {
	Kind  LitKind
	Int   int64
	Float float64
	Str   string
	Bool  bool
	Raw   string // the source spelling, for formatting
}

// Bundle is a set of modules loaded through imports, with symbol tables.
type Bundle struct {
	Root         *Module
	Modules      []*Module
	Funcs        map[string]*Func
	Hosts        map[string]*Host
	Records      map[string]*Record
	Declarations map[string]*DialectDecl
	// Links is populated only after successful checking. It contains
	// references and effect requirements, never grants or observations.
	Links *Graph
	// Lines holds each module's source lines, by the file name the parser
	// recorded, so diagnostics can quote the offending line.
	Lines map[string][]string
}

// Func returns the function or nil.
func (b *Bundle) Func(name string) *Func { return b.Funcs[name] }

// FuncList returns every function in bundle order.
func (b *Bundle) FuncList() []*Func {
	var out []*Func
	for _, m := range b.Modules {
		for _, d := range m.Declarations {
			if f, ok := d.(*Func); ok {
				out = append(out, f)
			}
		}
	}
	return out
}

// HostList returns every host in bundle order.
func (b *Bundle) HostList() []*Host {
	var out []*Host
	for _, m := range b.Modules {
		for _, d := range m.Declarations {
			if h, ok := d.(*Host); ok {
				out = append(out, h)
			}
		}
	}
	return out
}

// RecordList returns every record in bundle order.
func (b *Bundle) RecordList() []*Record {
	var out []*Record
	for _, m := range b.Modules {
		for _, d := range m.Declarations {
			if r, ok := d.(*Record); ok {
				out = append(out, r)
			}
		}
	}
	return out
}

// PublicFuncs returns the public functions in bundle order.
func (b *Bundle) PublicFuncs() []*Func {
	var out []*Func
	for _, f := range b.FuncList() {
		if f.Public() {
			out = append(out, f)
		}
	}
	return out
}

func splitList(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == ',' {
			if t := trimSpace(cur); t != "" {
				out = append(out, t)
			}
			cur = ""
			continue
		}
		cur += string(r)
	}
	if t := trimSpace(cur); t != "" {
		out = append(out, t)
	}
	return out
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t') {
		end--
	}
	return s[start:end]
}
