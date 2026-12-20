package ir

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// A dialect declaration is an ordered block. It uses the same Module and
// visitor as ordinary functions. Its instructions are checked against the
// grammar here before a backend can link them to source and authority.
type DialectDecl struct {
	Pos      Pos
	Name     string
	Phase    Phase
	Comments []string
	Origin   *ArtifactOrigin
	Steps    []*Instruction
	End      []string
}

// CheckAgainst compares a checked declaration with its canonical source.
// Ignore comments and formatting, but keep the location of the first
// mismatch in the supplied view. No printed spelling carries authority.
func (d *DialectDecl) CheckAgainst(want *DialectDecl) error {
	if d == nil || want == nil {
		return &Error{Msg: "missing dialect declaration"}
	}
	if d.Name != want.Name || d.Phase != want.Phase || (d.Origin == nil) != (want.Origin == nil) ||
		d.Origin != nil && *d.Origin != *want.Origin {
		return &Error{Pos: d.Pos, Msg: fmt.Sprintf("changed %s declaration or origin for @%s", want.Phase, want.Name)}
	}
	if len(d.Steps) != len(want.Steps) {
		return &Error{Pos: d.Pos, Msg: fmt.Sprintf("@%s requires %d instructions, found %d", want.Name, len(want.Steps), len(d.Steps))}
	}
	for i, got := range d.Steps {
		expected := want.Steps[i]
		if got == nil || expected == nil {
			return &Error{Pos: d.Pos, Msg: fmt.Sprintf("missing instruction %d in @%s", i+1, d.Name)}
		}
		if got.Op != expected.Op || len(got.Args) != len(expected.Args) {
			return &Error{Pos: got.Pos, Msg: fmt.Sprintf("@%s requires %s with %d operands at step %d", d.Name, expected.Op, len(expected.Args), i+1)}
		}
		for j, a := range got.Args {
			b := expected.Args[j]
			if a.Name != b.Name || a.Class != b.Class || a.Text != b.Text || a.Int != b.Int ||
				a.Bool != b.Bool || !slices.Equal(a.Strings, b.Strings) {
				return &Error{Pos: a.Pos, Msg: fmt.Sprintf("%s.%s differs from the current binding of @%s", got.Op, b.Name, d.Name)}
			}
		}
	}
	return nil
}

// A digest identifies an input. Neither digest authorizes execution.
// Source is the original bytes and Content is the canonical typed value.
type ArtifactOrigin struct {
	Format  string
	Source  string
	Content string
}

func (d *DialectDecl) Position() Pos             { return d.Pos }
func (d *DialectDecl) LeadingComments() []string { return d.Comments }
func (d *DialectDecl) walkChildren(yield func(Node) bool) bool {
	for _, s := range d.Steps {
		if !yield(s) {
			return false
		}
	}
	return true
}

// OperandClass describes an operand of a directive. In particular, a
// digest is never taken as the value, name or text behind that digest.
type OperandClass string

const (
	TextClass    OperandClass = "string"
	NumberClass  OperandClass = "i64"
	FlagClass    OperandClass = "bool"
	StringsClass OperandClass = "strings"
	DigestClass  OperandClass = "sha256"
	SymbolClass  OperandClass = "symbol"
	CaptureClass OperandClass = "capture"
	EffectClass  OperandClass = "effect"
)

type ParameterSpec struct {
	Name     string
	Class    OperandClass
	Optional bool
	// Target identifies the required declaration for a symbol. Evidence
	// references resolve like calls but do not execute the target.
	Target   Phase
	Evidence bool
}

type Instruction struct {
	Pos      Pos
	Op       string
	Args     []Argument
	Comments []string
}

func (i *Instruction) Position() Pos { return i.Pos }

type Argument struct {
	Pos     Pos
	Name    string
	Class   OperandClass
	Text    string
	Int     int64
	Bool    bool
	Strings []string
}

func (i *Instruction) Arg(name string) (Argument, bool) {
	for _, v := range i.Args {
		if v.Name == name {
			return v, true
		}
	}
	return Argument{}, false
}

// Named operands are kept in signature order irrespective of the input
// order. A per-operation schema is derived once from its trusted spec.
var schemas = map[string][]ParameterSpec{}

func (s OpSpec) Parameters() []ParameterSpec { return slices.Clone(schemas[s.Name]) }

func directive(phase Phase, name, signature, result, verifier, owner string) {
	var fields []ParameterSpec
	count := 0
	for _, word := range strings.Fields(signature) {
		label, typ, ok := strings.Cut(word, ":")
		key, opt := strings.CutSuffix(label, "?")
		if !ok || !fieldNameRe.MatchString(key) || slices.ContainsFunc(fields, func(p ParameterSpec) bool { return p.Name == key }) {
			panic("invalid field in " + name + ": " + word)
		}
		spec := ParameterSpec{Name: key, Class: OperandClass(typ), Optional: opt}
		if strings.HasPrefix(typ, "@") || strings.HasPrefix(typ, "&") {
			spec.Class = SymbolClass
			spec.Target = Phase(typ[1:])
			spec.Evidence = typ[0] == '&'
			switch spec.Target {
			case FunctionPhase, DriverPhase, ExtensionPhase, BindingPhase, ReductionPhase, CommandPhase:
			default:
				panic("unknown target phase in " + name + ": " + word)
			}
		}
		switch spec.Class {
		case TextClass, NumberClass, FlagClass, StringsClass, DigestClass, SymbolClass, CaptureClass, EffectClass:
		default:
			panic("invalid field type in " + name + ": " + word)
		}
		if !opt {
			count++
		}
		fields = append(fields, spec)
	}
	register(OpSpec{Name: name, Version: Version, Phase: phase, Form: Directive, Group: string(phase), MinArgs: count, MaxArgs: len(fields), Operands: signature, Result: result, Verifier: verifier, Lowering: owner})
	schemas[name] = fields
}

func init() {
	driver := func(op, fields, result string) {
		directive(DriverPhase, op, fields, result, "driverir.Compile", "driverir.Program.Run")
	}
	driver("oracle.driver", "id:sha256 oracle_digest:sha256 evidence_sha256:sha256", "reference")
	driver("driver.contract", "version:i64 abi:string basis_sha256:sha256", "contract")
	driver("driver.limits", "deadline_ms:i64 requests:i64 bytes:i64 records:i64", "budget")
	driver("driver.field", "role:string path:string", "port")
	driver("driver.acquire", "on_error:string", "owned")
	driver("driver.borrow", "on_error:string", "borrowed")
	driver("host.read", "api:string on_error:string", "reply")
	driver("driver.decode", "on_error:string", "records")
	driver("driver.decide", "symbol:string on_error:string", "rows")
	driver("driver.advance", "on_error:string", "cursor")
	driver("host.emit", "sink:effect on_error:string", "unit")
	driver("driver.close", "", "released")
	driver("driver.return_borrow", "", "returned")
	driver("oracle.observe", "requires:strings", "obligation")
	driver("driver.variations", "names:strings", "inputs")
	driver("driver.lowering", "steps:strings", "expansion")

	ext := func(op, fields, result string) {
		directive(ExtensionPhase, op, fields, result, "extensionir.Recognizer.Match", "extensionir.Bundle.Replay")
	}
	ext("extension.match", "version:i64 block_sha256:sha256", "pattern")
	ext("extension.call", "step:i64 api:string signature:string", "invocation")
	ext("extension.fixed", "form:string fixed_sha256:sha256", "reference")
	ext("extension.slot", "form:string capture:i64", "capture")
	ext("extension.bind", "binding:@binding", "binding")
	ext("extension.require", "procedure:&reduction", "procedure")

	binding := func(op, fields, result string) {
		directive(BindingPhase, op, fields, result, "extensionir.Bundle.Replay", "extensionir.Code")
	}
	binding("oracle.caller", "version:i64 oracle_digest:sha256 program_sha256:sha256 witness_sha256:sha256 recognizer:&extension", "reference")
	binding("extension.capture", "slot:i64 step:i64 argument:i64 sha256:sha256", "capture")
	binding("extension.primitive", "api:string signature:string module:string declaration:string source_sha256:sha256 kind:string effect?:effect grant?:string decision_ir:string guard:string steps:strings", "requirement")
	binding("command.argument", "option:string type:string field:string parser:string line:i64 required?:bool positional?:bool choices?:strings default?:string missing?:string", "input")
	binding("extension.reduce", "procedure:@reduction", "procedure")
	binding("host.effect", "operation:string effect:effect via:string file:string line:i64 arity:i64 address?:string address_field?:string site_sha256?:sha256 primitive_sha256?:sha256 embedded_sha256?:sha256 accessor_sha256?:sha256 interrupt_period_ns?:i64", "obligation")
	binding("extension.predicate", "symbol:string file:string line:i64 field:string type:string compare:string literal?:string callback?:bool", "predicate")
	binding("oracle.require", "observations:strings", "obligation")

	directive(ReductionPhase, "extension.shape", "version:i64 shape_sha256:sha256", "shape", "extensionir.Reduction", "extensionir.Bundle.Replay")
	// A postfix reduction consumes checked children. References are
	// alpha-renamed value, field, record, helper or decision slots, or
	// digests supplied by the typed source walk.
	terms := func(min, max int, ref, ops string) {
		for _, word := range strings.Fields(ops) {
			name := "extension." + word
			fields := "n?:i64"
			if min > 0 {
				fields = "n:i64"
			}
			if ref != "" {
				fields += " ref:capture"
			}
			directive(ReductionPhase, name, fields, "term", "extensionir.Reduction", "extensionir.Bundle.Replay")
			spec := instructions[name]
			spec.MinTerms, spec.MaxTerms, spec.Reference = min, max, ref
			instructions[name] = spec
		}
	}
	terms(0, 0, "", "absent break continue nil")
	terms(1, 1, "", "defer discard list pointer receive return variadic")
	terms(2, 2, "", "assert at callable case convert declare dictionary key on")
	terms(3, 3, "", "closure procedure slice")
	terms(4, 4, "", "if range")
	terms(0, 4096, "", "block parameters results returns sequence values")
	terms(1, 4096, "", "construct invoke wait")
	terms(2, 4096, "", "spread switch")
	terms(1, 1, "v", "argument")
	terms(0, 0, "v", "variable")
	terms(0, 0, "r", "record")
	terms(1, 1, "f#", "initialize read")
	terms(3, 3, "h", "bound")
	terms(0, 1, "h", "routine")
	terms(0, 0, "d", "source")
	terms(2, 2, "d", "decision")
	terms(0, 0, "#", "constant global type")
	terms(1, 1, "#", "count method unary")
	terms(2, 2, "#", "assign binary repeat")
	terms(4, 4, "#", "counted")
	terms(0, 4096, "#", "operation")
}

var slotName = regexp.MustCompile("^[vfrhd][1-9][0-9]{0,5}$")

func validDigest(s string) bool { return len(s) == 64 && strings.Trim(s, "0123456789abcdef") == "" }

func checkArgument(a Argument) error {
	switch a.Class {
	case DigestClass:
		if !validDigest(a.Text) {
			return fmt.Errorf("expected a SHA-256 reference")
		}
	case SymbolClass:
		if !funcNameRe.MatchString(a.Text) {
			return fmt.Errorf("invalid symbol @%s", a.Text)
		}
	case EffectClass:
		if a.Text == "" || strings.ContainsAny(a.Text, " \t\r\n") {
			return fmt.Errorf("expected an effect reference")
		}
	case CaptureClass:
		if !validDigest(a.Text) && !slotName.MatchString(a.Text) {
			return fmt.Errorf("expected a capture slot or opaque source digest")
		}
	}
	return nil
}

// CheckInstruction validates a programmatically constructed instruction
// just as the parser validates a text instruction. The linker still has
// to check ordering, resource lifetimes and evidence against the pin.
func CheckInstruction(phase Phase, i *Instruction) error {
	if i == nil {
		return &Error{Msg: "missing instruction"}
	}
	s, err := ResolveOperation(i.Pos, i.Op, Version, phase, Directive)
	if err != nil {
		return err
	}
	j := 0
	for _, field := range schemas[s.Name] {
		if j == len(i.Args) || i.Args[j].Name != field.Name {
			if field.Optional {
				continue
			}
			return &Error{Pos: i.Pos, Msg: fmt.Sprintf("%s needs %s:%s", i.Op, field.Name, field.Class)}
		}
		a := i.Args[j]
		j++
		if a.Class != field.Class {
			return &Error{Pos: a.Pos, Msg: fmt.Sprintf("%s.%s needs %s, found %s", i.Op, field.Name, field.Class, a.Class)}
		}
		if err := checkArgument(a); err != nil {
			return &Error{Pos: a.Pos, Msg: fmt.Sprintf("%s.%s: %s", i.Op, a.Name, err)}
		}
	}
	if j != len(i.Args) {
		return &Error{Pos: i.Args[j].Pos, Msg: fmt.Sprintf("%s: unexpected, misplaced or duplicate operand %q", i.Op, i.Args[j].Name)}
	}
	if s.Phase == ReductionPhase && s.Result == "term" {
		n, _ := i.Arg("n")
		if n.Int < int64(s.MinTerms) || n.Int > int64(s.MaxTerms) {
			return &Error{Pos: i.Pos, Msg: fmt.Sprintf("%s cannot consume %d terms (expected %d..%d)", i.Op, n.Int, s.MinTerms, s.MaxTerms)}
		}
		if ref, ok := i.Arg("ref"); ok {
			class := ref.Text[:1]
			if validDigest(ref.Text) {
				class = "#"
			}
			if !strings.Contains(s.Reference, class) {
				return &Error{Pos: ref.Pos, Msg: i.Op + ": wrong source operand class"}
			}
		}
	}
	return nil
}

// NewInstruction accepts typed values in signature order. A nil value
// skips an optional field, including between two required fields.
func NewInstruction(pos Pos, phase Phase, op string, fields ...any) (*Instruction, error) {
	spec, err := ResolveOperation(pos, op, Version, phase, Directive)
	if err != nil {
		return nil, err
	}
	if len(fields) > spec.MaxArgs {
		return nil, &Error{Pos: pos, Msg: op + ": too many operands"}
	}
	s := &Instruction{Op: op, Pos: pos}
	for i, f := range schemas[op] {
		if i >= len(fields) || fields[i] == nil {
			continue
		}
		a := Argument{Name: f.Name, Class: f.Class, Pos: pos}
		ok := true
		switch v := fields[i].(type) {
		case string:
			ok = f.Class != NumberClass && f.Class != StringsClass && f.Class != FlagClass
			a.Text = v
		case int:
			ok = f.Class == NumberClass
			a.Int = int64(v)
		case int64:
			ok = f.Class == NumberClass
			a.Int = v
		case bool:
			ok = f.Class == FlagClass
			a.Bool = v
		case []string:
			ok = f.Class == StringsClass
			a.Strings = slices.Clone(v)
		default:
			ok = false
		}
		if !ok {
			return nil, &Error{Pos: pos, Msg: fmt.Sprintf("%s.%s needs %s, found %T", op, f.Name, f.Class, fields[i])}
		}
		s.Args = append(s.Args, a)
	}
	if err := CheckInstruction(phase, s); err != nil {
		return nil, err
	}
	return s, nil
}

func init() {
	op := func(name, fields, result string) {
		directive(CommandPhase, name, fields, result, "synthesis.LinkCommands", "synthesis.Driver")
	}
	op("oracle.catalog", "version:i64 pin:sha256 engine:string target:string inputs_sha256:sha256", "catalog")
	op("command.entry", "declaration:&command", "route")
	op("command.path", "id:string path:string aliases:strings hidden:bool", "route")
	op("oracle.registration", "file:string line:i64 parser_sha256:sha256", "reference")
	op("oracle.action", "symbol:string file:string line:i64", "reference")
	op("command.option", "owner:string kind:string name:string type:string short:i64 required:bool hidden:bool", "parser")
	op("command.inherit", "parent:&command", "scope")
	op("command.input", "name:string type:string", "input")
	op("command.scope", "profile:string description:string validation_only:bool", "scope")
	op("command.flag", "source:string port:string probe:string binding_sha256:sha256", "projection")
	op("command.decision", "role:string symbol:string function:@function arguments:strings types:strings returns:string throws:bool use:string", "decision")
	op("oracle.site", "file:string line:i64 call:string", "reference")
	op("command.step", "effect:effect requires:strings provides:string", "resource")
	op("command.driver", "driver:@driver installation_sha256:sha256", "driver")
	op("command.apply", "binding:@binding recognizer:&extension program_sha256:sha256", "expansion")
	op("command.dispatch", "effects:strings backend_sha256:sha256", "action")
	op("oracle.scenarios", "cases:strings observations:strings", "obligation")
}
