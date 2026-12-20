package ir

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// LinkError keeps the failing instruction and the independent source
// location separate. Chain lists callers from the root to the failure.
type LinkError struct {
	Pos    Pos
	Oracle Pos
	Op     string
	Chain  []string
	Cause  error
}

func (e *LinkError) Unwrap() error { return e.Cause }
func (e *LinkError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s: %v", e.Pos, e.Op, e.Cause)
	if e.Oracle.File != "" {
		fmt.Fprintf(&b, " (oracle %s)", e.Oracle)
	}
	if len(e.Chain) > 0 {
		fmt.Fprintf(&b, " [via @%s]", strings.Join(e.Chain, " -> @"))
	}
	return b.String()
}

// A graph is an index of checked declarations, not an executable. Only
// the backend verifier can turn a requirement into an authorized program.
type Graph struct{ symbols map[string]*symbol }

// MaxExpansionTerms counts the instructions executed by one binding.
// Each invocation counts, even when several use one stored reduction.
const MaxExpansionTerms = 1 << 18

type symbol struct {
	phase   Phase
	pos     Pos
	host    bool
	terms   int
	edges   []link
	effects []Effect
}
type link struct {
	target   string
	phase    Phase
	pos      Pos
	op       string
	evidence bool
}

// Effect identifies a required operation, including the source of an
// expanded host call when available. Multiple sites are kept distinct.
type Effect struct {
	Name      string
	Operation string
	Pos       Pos
	Oracle    Pos
	Chain     []string
}

// Link combines an already checked Core bundle with additional dialect
// modules. Resolve both executable and evidence references exactly once.
// References to an extension from its caller are evidence, not recursion.
func Link(b *Bundle, modules ...*Module) (*Graph, error) {
	g := &Graph{symbols: map[string]*symbol{}}
	if b != nil {
		for name, h := range b.Hosts {
			effect := "@" + name
			if a := h.Attr("effect"); a != nil && a.Str != "" {
				effect = a.Str
			}
			g.symbols[name] = &symbol{pos: h.Pos, phase: FunctionPhase, host: true, effects: []Effect{{Name: effect, Operation: "@" + name, Pos: h.Pos}}}
		}
		for name, f := range b.Funcs {
			s := &symbol{pos: f.Pos, phase: FunctionPhase}
			walkExprs(f.Body, func(e *Expr) {
				if e.Op == "core.call" {
					s.edges = append(s.edges, link{e.Callee, FunctionPhase, e.Pos, e.Op, false})
				}
			})
			g.symbols[name] = s
		}
		for _, name := range slices.Sorted(maps.Keys(b.Declarations)) {
			if err := g.add(b.Declarations[name]); err != nil {
				return nil, err
			}
		}
	}
	for _, m := range modules {
		if m == nil || m.Version != Version {
			return nil, fmt.Errorf("missing or unsupported module while linking")
		}
		for _, node := range m.Declarations {
			d, ok := node.(*DialectDecl)
			if !ok || d == nil {
				return nil, fmt.Errorf("%s: expected a dialect declaration, load Core through the checked bundle", m.Pos)
			}
			if err := g.add(d); err != nil {
				return nil, err
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(g.symbols)) {
		s := g.symbols[name]
		expanded := 0
		for _, edge := range s.edges {
			target := g.symbols[edge.target]
			if target == nil || target.phase != edge.phase || target.host && edge.op != "core.call" {
				return nil, &LinkError{Pos: edge.pos, Op: edge.op, Chain: []string{name}, Cause: fmt.Errorf("needs a %s declaration for @%s", edge.phase, edge.target)}
			}

			if edge.op == "extension.reduce" {
				expanded += target.terms
				if expanded > MaxExpansionTerms {
					return nil, &LinkError{Pos: edge.pos, Op: edge.op, Chain: []string{name, edge.target}, Cause: fmt.Errorf("expansion exceeds %d instructions", MaxExpansionTerms)}
				}
			}
		}
	}
	return g, nil
}

func (g *Graph) add(d *DialectDecl) error {
	if prev := g.symbols[d.Name]; prev != nil {
		return &Error{Pos: d.Pos, Msg: fmt.Sprintf("duplicate declaration @%s (first at %s)", d.Name, prev.pos)}
	}
	if !funcNameRe.MatchString(d.Name) || len(d.Steps) == 0 {
		return &Error{Pos: d.Pos, Msg: "invalid or empty declaration @" + d.Name}
	}
	s := &symbol{pos: d.Pos, phase: d.Phase}
	g.symbols[d.Name] = s
	if d.Phase == ReductionPhase {
		s.terms = len(d.Steps) - 1 // Exclude extension.shape metadata.
	}
	for _, op := range d.Steps {
		if err := CheckInstruction(d.Phase, op); err != nil {
			return err
		}
		for _, param := range schemas[op.Op] {
			if param.Target == "" {
				continue
			}
			if v, ok := op.Arg(param.Name); ok {
				s.edges = append(s.edges, link{v.Text, param.Target, v.Pos, op.Op, param.Evidence})
			}
		}
		text := func(key string) string { v, _ := op.Arg(key); return v.Text }
		e := Effect{Pos: op.Pos}
		switch op.Op {
		case "command.dispatch":
			list, _ := op.Arg("effects")
			for _, name := range list.Strings {
				if name == "" {
					return &LinkError{Pos: op.Pos, Op: op.Op, Chain: []string{d.Name}, Cause: fmt.Errorf("empty dispatch effect")}
				}
				s.effects = append(s.effects, Effect{Name: name, Operation: op.Op, Pos: op.Pos})
			}
			continue
		case "host.read":
			e.Operation = text("api")
			e.Name = e.Operation
		case "host.emit":
			e.Operation = text("sink")
			e.Name = e.Operation
		case "host.effect":
			e.Name = text("effect")
			e.Operation = text("operation")
			n, _ := op.Arg("line")
			e.Oracle = Pos{File: text("file"), Line: int(n.Int), Col: 1}
		default:
			continue
		}
		if e.Name == "" || e.Operation == "" {
			return &LinkError{Pos: op.Pos, Op: op.Op, Chain: []string{d.Name}, Cause: fmt.Errorf("missing host operation or effect")}
		}
		s.effects = append(s.effects, e)
	}
	return nil
}

// Effects returns each reachable effect site once, with a shortest
// expansion path. Core recursion terminates without losing obligations.
// This is a transitive set. Execution order is still defined by the IR.
func (g *Graph) Effects(name string) ([]Effect, error) {
	if g == nil || g.symbols[name] == nil {
		return nil, fmt.Errorf("unknown declaration @%s", name)
	}
	parents := map[string]string{name: ""}
	work := []string{name}
	var result []Effect
	for i := 0; i < len(work); i++ {
		node := work[i]
		s := g.symbols[node]
		for _, e := range s.effects {
			for at := node; at != ""; at = parents[at] {
				e.Chain = append(e.Chain, at)
			}
			slices.Reverse(e.Chain)
			result = append(result, e)
		}
		for _, edge := range s.edges {
			if _, seen := parents[edge.target]; !edge.evidence && !seen {
				work = append(work, edge.target)
				parents[edge.target] = node
			}
		}
	}
	return result, nil
}

// RequireEffects checks the complete closure including callees, not just
// the uses visible in a proposed root. The caller supplies permissions.
func (g *Graph) RequireEffects(name string, allows func(Effect) bool) error {
	effects, err := g.Effects(name)
	if err != nil {
		return err
	}
	for _, e := range effects {
		if allows == nil || !allows(e) {
			return &LinkError{Pos: e.Pos, Oracle: e.Oracle, Op: e.Operation, Chain: e.Chain, Cause: fmt.Errorf("no grant for effect %q", e.Name)}
		}
	}
	return nil
}
