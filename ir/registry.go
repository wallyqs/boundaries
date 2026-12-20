package ir

import (
	"fmt"
	"sort"
	"strings"
)

// Version is the language version of a textual module. Legacy artifact
// formats carry their own versions and are checked by their adapters.
const Version = "1"

// Phase is the context in which an operation is legal. A proposal can
// select an operation, but it cannot register one or change its phase.
type Phase string

const (
	FunctionPhase  Phase = "function"
	DriverPhase    Phase = "driver"
	BindingPhase   Phase = "binding"
	ReductionPhase Phase = "reduction"
	CommandPhase   Phase = "command"
	ExtensionPhase Phase = "extension"
	EvidencePhase  Phase = "evidence"
)

// Form separates value-producing operations from statements and directives.
type Form string

const (
	Expression Form = "expression"
	Statement  Form = "statement"
	Directive  Form = "directive"
)

// OpSpec describes one trusted instruction. Operands and Result describe
// its type constraints. Verifier and Lowering identify the components that
// enforce the constraints and implement the operation respectively.
type OpSpec struct {
	Name     string
	Version  string
	Phase    Phase
	Form     Form
	Group    string
	MinArgs  int
	MaxArgs  int // -1 for variadic
	Operands string
	Result   string
	Verifier string
	Lowering string
	Doc      string
	// A reduction instruction consumes a bounded number of checked
	// terms and may reference only the registered source operand class.
	MinTerms, MaxTerms int
	Reference          string
}

func (s OpSpec) Dialect() string {
	d, _, _ := strings.Cut(s.Name, ".")
	return d
}

type registry map[string]OpSpec

func (r registry) register(s OpSpec) error {
	dialect, name, ok := strings.Cut(s.Name, ".")
	if !ok || !funcNameRe.MatchString(dialect) || !funcNameRe.MatchString(name) {
		return fmt.Errorf("operation %q needs a qualified name", s.Name)
	}
	if s.Version != Version {
		return fmt.Errorf("unknown version %q for %s", s.Version, s.Name)
	}
	if _, exists := r[s.Name]; exists {
		return fmt.Errorf("duplicate operation %s", s.Name)
	}
	switch s.Phase {
	case FunctionPhase, DriverPhase, CommandPhase, ExtensionPhase, BindingPhase, ReductionPhase, EvidencePhase:
	default:
		return fmt.Errorf("unknown phase %q for %s", s.Phase, s.Name)
	}
	if (s.Form != Expression && s.Form != Statement && s.Form != Directive) || s.MinArgs < 0 ||
		(s.MaxArgs != -1 && s.MaxArgs < s.MinArgs) || s.Verifier == "" || s.Lowering == "" || s.Result == "" || s.MinArgs != 0 && s.Operands == "" {
		return fmt.Errorf("invalid operation contract for %s", s.Name)
	}
	r[s.Name] = s
	return nil
}

// Registration is restricted to package initialization. In particular,
// no file, project driver or caller-provided SDK mapping can mutate this.
var instructions = registry{}

func register(s OpSpec) {
	if err := instructions.register(s); err != nil {
		panic(err)
	}
}

// LookupOperation returns a copy so callers cannot redirect a verifier.
func LookupOperation(name string) (OpSpec, bool) { s, ok := instructions[name]; return s, ok }

// Operations returns the available vocabulary in deterministic order.
// An empty phase includes every phase.
func Operations(phase Phase) []OpSpec {
	var all []OpSpec
	for _, s := range instructions {
		if phase == "" || phase == s.Phase {
			all = append(all, s)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	return all
}

func suggestion(name string, phase Phase, form Form) string {
	var candidates []string
	for n, s := range instructions {
		if s.Phase == phase && s.Form == form {
			candidates = append(candidates, n)
		}
	}
	if best := nearest(name, candidates); best != "" {
		return fmt.Sprintf("; did you mean %s?", best)
	}
	return ""
}

// ResolveOperation uses only legal spellings for a repair suggestion.
func ResolveOperation(pos Pos, name, version string, phase Phase, form Form) (OpSpec, error) {
	s, ok := LookupOperation(name)
	var problem string
	switch {
	case version != Version:
		problem = fmt.Sprintf("unknown module version %q (supported: %q)", version, Version)
	case !ok:
		problem = "unknown operation " + name + suggestion(name, phase, form)
	case s.Phase != phase:
		problem = fmt.Sprintf("%s belongs to the %s phase and cannot run in the %s phase%s", name, s.Phase, phase, suggestion(name, phase, form))
	case s.Form != form:
		problem = fmt.Sprintf("%s is a %s, expected %s%s", name, s.Form, form, suggestion(name, phase, form))
	default:
		return s, nil
	}
	return OpSpec{}, &Error{Pos: pos, Msg: problem}
}

func (p *parser) operation(t token, phase Phase, form Form) OpSpec {
	s, err := ResolveOperation(t.pos, t.text, Version, phase, form)
	if err != nil {
		p.fail(t.pos, "%s", err.(*Error).Msg)
	}
	return s
}

func init() {
	// These control constructs have structured syntax and typed AST nodes.
	// They have always been listed separately from expressions by ir ops.
	stmt := func(name string, n int, operands string) {
		register(OpSpec{Name: "core." + name, Version: Version, Phase: FunctionPhase, Form: Statement,
			Group: "control", MinArgs: n, MaxArgs: n, Operands: operands, Result: "unit",
			Verifier: "ir.check.block", Lowering: "backend"})
	}
	stmt("if", 1, "%condition: bool")
	stmt("loop", 0, "")
	stmt("for", 1, "%list: list<T>")
	stmt("break", 0, "")
	stmt("continue", 0, "")
	stmt("return", 1, "%value: return type")
	stmt("fail", 1, "%message: string")
	stmt("push", 2, "%list: list<T>, %item: T")
	stmt("set", 3, "%list: list<T>, %index: i64, %item: T")
}
