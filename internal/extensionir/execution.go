package extensionir

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// A Block is the independent inventory's prefix walk of one typed
// procedure. Opaque operand classes preserve use/definition equality.
// A literal, member name, decision function or Go expression is never
// deserialized from a learned program.
type Block struct {
	Shape []Instruction `json:"shape"`
}
type Instruction struct {
	Op    string `json:"op"`
	Arity int    `json:"n,omitempty"`
	Ref   string `json:"ref,omitempty"`
}

// A Reduction is a reusable postfix program. Each instruction consumes
// checked children and refers to an operand from the matched block.
// The verifier is intentionally separate from the induction algorithm.
type Reduction struct {
	Version int           `json:"version"`
	Source  string        `json:"shape_sha256"`
	Steps   []Instruction `json:"steps"`
}

func identity(v any) string    { raw, _ := json.Marshal(v); return sum(raw) }
func (r Reduction) ID() string { return identity(r) }

func describe(f routine) Block {
	var b Block
	slots := map[string]int{}
	var walk func(term)
	walk = func(t term) {
		s := Instruction{Op: t.Op, Arity: len(t.Args)}
		if t.Name != "" {
			category := ""
			switch t.Op {
			case "variable", "argument":
				category = "v"
			case "record":
				category = "r"
			case "read", "initialize":
				if strings.HasPrefix(t.Name, "F") {
					if _, err := strconv.Atoi(t.Name[1:]); err == nil {
						category = "f"
					}
				}
			case "bound", "routine":
				category = "h"
			case "source", "decision":
				category = "d"
			}
			if category == "" {
				// Include operators, port identities, types and literal values in
				// the match. An operand cannot be substituted based on its type.
				s.Ref = identity(t.Name)
			} else {
				key := category + "." + t.Name
				if slots[key] == 0 {
					slots[key] = len(slots) + 1
				}
				s.Ref = category + strconv.Itoa(slots[key])
			}
		}
		b.Shape = append(b.Shape, s)
		for _, ch := range t.Args {
			walk(ch)
		}
	}
	walk(form("procedure", form("parameters", f.Parameters...), form("returns", f.Returns...), f.Body))
	return b
}

// InduceReduction learns a closed program from ordered syntax facts.
// Boundaries runs this in the worker. The installed compiler only needs
// the verifier and interpreter. There is no implicit compile-on-miss.
func InduceReduction(b Block) (Reduction, error) {
	if len(b.Shape) == 0 || len(b.Shape) > 32768 {
		return Reduction{}, errors.New("invalid block size")
	}
	var next int
	r := Reduction{Version: 1, Source: identity(b)}
	var reduce func(int) error
	reduce = func(depth int) error {
		if depth > 256 || next >= len(b.Shape) {
			return errors.New("incomplete or deeply nested block")
		}
		n := b.Shape[next]
		next++
		if n.Op == "" || strings.Trim(n.Op, "abcdefghijklmnopqrstuvwxyz") != "" || n.Arity < 0 || n.Arity > 4096 {
			return errors.New("invalid operation or arity")
		}
		for i := 0; i < n.Arity; i++ {
			if err := reduce(depth + 1); err != nil {
				return err
			}
		}
		r.Steps = append(r.Steps, n)
		return nil
	}
	if err := reduce(0); err != nil {
		return Reduction{}, err
	}
	if next != len(b.Shape) || b.Shape[0].Op != "procedure" {
		return Reduction{}, errors.New("unconsumed block inputs")
	}
	return r, nil
}

// Execute the learned stack language from leaves to root. Check a
// bijection with the live typed tree, including call order, branch
// association, return points and cleanup. Nothing supplied by a proposer
// becomes text in the generated program, even for a valid instruction.
func (r Reduction) apply(live routine) (routine, error) {
	var empty routine
	b := describe(live)
	if r.Version != 1 || r.Source != identity(b) || len(r.Steps) != len(b.Shape) || len(r.Steps) > 32768 {
		return empty, errors.New("stale or mismatched reduction")
	}
	type node struct {
		v        term
		children []int
	}
	var source []node
	var add func(term) int
	add = func(t term) int {
		i := len(source)
		source = append(source, node{v: t})
		for _, a := range t.Args {
			next := add(a)
			source[i].children = append(source[i].children, next)
		}
		return i
	}
	add(form("procedure", form("parameters", live.Parameters...), form("returns", live.Returns...), live.Body))
	type slot struct {
		root  int
		value term
	}
	var stack []slot
	// Recover the post-order independently from the source tree. This
	// avoids accepting a valid stack depth with two effects permuted.
	order := []int{0}
	var sequence []int
	for len(order) > 0 {
		i := order[len(order)-1]
		order = order[:len(order)-1]
		sequence = append(sequence, i)
		order = append(order, source[i].children...)
	}
	for i, s := range r.Steps {
		at := sequence[len(sequence)-1-i]
		actual := source[at]
		if s != b.Shape[at] || s.Arity > len(stack) {
			return empty, fmt.Errorf("instruction %d disagrees with typed input %d", i+1, at+1)
		}
		result := ref(s.Op, actual.v.Name)
		start := len(stack) - s.Arity
		for j, expected := range actual.children {
			got := stack[start+j]
			if got.root != expected {
				return empty, errors.New("operand order changed")
			}
			result.Args = append(result.Args, got.value)
		}
		stack = append(stack[:start], slot{at, result})
	}
	if len(stack) != 1 || stack[0].root != 0 {
		return empty, errors.New("incomplete procedure")
	}
	args := stack[0].value.Args
	return routine{live.Name, args[0].Args, args[1].Args, args[2]}, nil
}

type Recipe struct {
	Primitives   []PrimitiveRule `json:"primitives,omitempty"`
	Version      int             `json:"version"`
	Pin          string          `json:"oracle_digest"`
	Source       Match           `json:"source"`
	Proof        string          `json:"program_sha256"`
	Parser       []ParserBinding `json:"parser"`
	Steps        []string        `json:"reductions"`
	Effects      []Use           `json:"effects"`
	Decisions    []Predicate     `json:"decisions"`
	Observations []string        `json:"observations"`
}

func (r Recipe) ID() string { return identity(r) }

// A Bundle stores a reusable recognizer, a library of learned reductions
// and an independently replayable binding for every matched declaration.
// No command path or generated source is a key in the rule language.
type Bundle struct {
	Rule       Recognizer           `json:"recognizer"`
	Bindings   []Recipe             `json:"bindings"`
	Library    map[string]Reduction `json:"library,omitempty"`
	References []string             `json:"procedures,omitempty"`
}

func (b *Bundle) Add(pin string, match Match, a Assessment, observations []string) error {
	if match.Rule != b.Rule.ID() || match.Witness == "" || pin == "" || a.Needs != "" || a.Proof == nil || len(a.Blocks) == 0 || len(a.Blocks) != len(a.Proof.Procedures) || len(observations) == 0 {
		return errors.New("incomplete extension evidence")
	}
	if b.Library == nil {
		b.Library = map[string]Reduction{}
	}
	if err := a.CheckPrimitives(); err != nil {
		return err
	}
	r := Recipe{Primitives: a.Learned, Version: 1, Pin: pin, Source: match, Proof: a.Proof.Digest, Parser: a.Bindings, Decisions: a.Proof.Decisions, Observations: observations}
	for _, v := range a.Proof.Uses {
		if v.Effect != "" {
			r.Effects = append(r.Effects, v)
		}
	}
	for _, block := range a.Blocks {
		op, err := InduceReduction(block)
		if err != nil {
			return err
		}
		key := op.ID()
		b.Library[key] = op
		r.Steps = append(r.Steps, key)
	}
	if len(r.Effects) == 0 {
		return errors.New("missing operation")
	}
	for _, prior := range b.Bindings {
		if prior.ID() == r.ID() {
			return nil
		}
	}
	b.Bindings = append(b.Bindings, r)
	return nil
}

func (c *Code) Blocks() []Block {
	var out []Block
	for _, fn := range c.body {
		out = append(out, describe(fn))
	}
	return out
}

// Replay requires independent parser, source and observation evidence.
// The compiler must freshly project the live method with current grants.
func (b *Bundle) Replay(r Recipe, pin string, w *Witness, a Assessment, c *Code, observations []string) (*Code, error) {
	if a.CheckPrimitives() != nil || !reflect.DeepEqual(r.Primitives, a.Learned) {
		return nil, errors.New("changed learned primitive")
	}
	if c == nil || a.Needs != "" || a.Proof == nil || r.Version != 1 || r.Pin == "" || pin != r.Pin || r.Proof != c.Proof().Digest || r.Proof != a.Proof.Digest || !reflect.DeepEqual(a.Bindings, r.Parser) || !reflect.DeepEqual(r.Decisions, c.Branches()) || len(r.Steps) != len(c.body) || len(observations) == 0 || !slices.Equal(observations, r.Observations) {
		return nil, errors.New("changed input, predicate, observer or procedure graph")
	}
	match, err := b.Rule.Match(w)
	if err != nil || !reflect.DeepEqual(match, r.Source) {
		return nil, errors.New("changed source recognition or capture")
	}
	var effects []Use
	for _, v := range c.ports {
		if v.Effect != "" {
			effects = append(effects, v)
		}
	}
	if len(effects) == 0 || !slices.Equal(effects, r.Effects) {
		return nil, errors.New("changed operation, cleanup or call order")
	}
	verified := *c
	verified.body = nil
	for i, key := range r.Steps {
		op, ok := b.Library[key]
		if !ok || op.ID() != key {
			return nil, errors.New("missing learned reduction")
		}
		f, err := op.apply(c.body[i])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.body[i].Name, err)
		}
		verified.body = append(verified.body, f)
	}
	return &verified, nil
}

// Index is the rule and the set of procedure IDs it consumes. Keep the
// procedures separately so an unrelated recognizer can use an existing
// implementation, and so each program can be withdrawn independently.
func (b *Bundle) Index() *Bundle {
	index := *b
	index.References = nil
	for id := range b.Library {
		index.References = append(index.References, id)
	}
	slices.Sort(index.References)
	index.Library = nil
	return &index
}

func ParseBundle(raw []byte) (*Bundle, error) {
	return ResolveBundle(raw, nil)
}

// ResolveBundle accepts self-contained previews and installed indexes.
// The resolver only receives an independently validated content address.
func ResolveBundle(raw []byte, resolve func(string) ([]byte, error)) (*Bundle, error) {
	if len(raw) > 8<<20 {
		return nil, errors.New("oversize extension")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var b Bundle
	if err := dec.Decode(&b); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF || len(b.Bindings) == 0 || len(b.Bindings) > 128 || len(b.Library) > 1024 {
		return nil, errors.New("invalid extension size or trailing data")
	}
	if len(b.References) > 0 {
		if resolve == nil || b.Library != nil || len(b.References) > 1024 || !slices.IsSorted(b.References) {
			return nil, errors.New("invalid external procedure index")
		}
		total := 0
		b.Library = map[string]Reduction{}
		for _, id := range b.References {
			if !validID(id) || b.Library[id].Version != 0 {
				return nil, errors.New("invalid external procedure id")
			}
			raw, err := resolve(id)
			if err != nil {
				return nil, fmt.Errorf("load procedure %.12s: %w", id, err)
			}
			total += len(raw)
			if len(raw) > 4<<20 || total > 16<<20 {
				return nil, errors.New("external procedure size exceeded")
			}
			d := json.NewDecoder(bytes.NewReader(raw))
			d.DisallowUnknownFields()
			var r Reduction
			if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF || r.ID() != id || r.Version != 1 || len(r.Steps) == 0 || len(r.Steps) > 32768 {
				return nil, errors.New("corrupt external procedure")
			}
			b.Library[id] = r
		}
		b.References = nil
	}
	used := map[string]bool{}
	seen := map[string]bool{}
	for _, r := range b.Bindings {
		if len(r.Steps) == 0 || r.Source.Rule != b.Rule.ID() || seen[r.ID()] {
			return nil, errors.New("invalid rule references or duplicate binding")
		}
		seen[r.ID()] = true
		for _, id := range r.Steps {
			op, ok := b.Library[id]
			if !ok || id != op.ID() {
				return nil, errors.New("missing or corrupted library member")
			}
			used[id] = true
		}
	}
	if len(used) != len(b.Library) {
		return nil, errors.New("unreferenced procedure")
	}
	return &b, nil
}

// Link is the receipt-sized subset of a recipe carried by a generated
// binding. The executable instructions live only in the content-addressed
// library and are replayed against the oracle before each build.
type Link struct {
	Direct     bool     `json:"direct_output,omitempty"`
	Local      bool     `json:"terminal_only,omitempty"`
	Rule       string   `json:"recognizer"`
	Binding    string   `json:"recipe"`
	Program    string   `json:"program"`
	Reductions []string `json:"reductions"`
}

func (r Recipe) Link() Link {
	return Link{Direct: freshPair(r.Effects) && len(r.Steps) == 1 && len(r.Parser)+len(r.Decisions) == 0, Local: (Proof{Uses: r.Effects}).LocalOutput(), Rule: r.Source.Rule, Binding: r.ID(), Program: r.Proof, Reductions: slices.Clone(r.Steps)}
}
func validID(id string) bool { return len(id) == 64 && strings.Trim(id, "0123456789abcdef") == "" }
func (l Link) Check() error {
	if l.Direct && (!l.Local || len(l.Reductions) != 1) {
		return errors.New("direct output requires one terminal procedure")
	}
	if len(l.Reductions) == 0 || len(l.Reductions) > 64 {
		return errors.New("need bounded learned procedures")
	}
	for _, v := range append([]string{l.Rule, l.Binding, l.Program}, l.Reductions...) {
		if !validID(v) {
			return errors.New("invalid learned reference")
		}
	}
	return nil
}
