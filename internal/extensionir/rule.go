package extensionir

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Protocol describes one trusted port. It contains no parser binding,
// call order, handler or command name. Key is the independently resolved
// API. Release names the only operation allowed to consume a lease.
type Protocol struct {
	Key       string   `json:"api"`
	Signature string   `json:"type"`
	Inputs    []string `json:"inputs,omitempty"`
	Output    string   `json:"output,omitempty"`
	Release   string   `json:"release,omitempty"`
}

// Input is an independently resolved parser slot in declaration order.
// Field belongs to the source receiver. Name belongs to the parser.
// Neither spelling may appear in a reusable rule.
type Input struct {
	Field    string `json:"field"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required,omitempty"`
}

// Reference slots are one-based. A parser slot and an intermediate
// result cannot be exchanged even when both have the same type.
type Reference struct {
	Input  int `json:"input,omitempty"`
	Result int `json:"result,omitempty"`
}

// A Pattern is a learned recognizer over typed source events. Effect
// order, arguments, preconditions and error paths are data. There is no
// expression evaluator for source text, path selection or command dispatch.
type Pattern struct {
	Kind string      `json:"kind"` // skip-if, skip-unless, invoke, release, propagate, return
	Port int         `json:"port,omitempty"`
	Args []Reference `json:"args,omitempty"`
}

type Slot struct {
	Type     string `json:"type"`
	Required bool   `json:"required,omitempty"`
}

// Rules are portable between structurally compatible callers. They do
// not include a source location, operation ID or a literal result.
type Rule struct {
	Version int        `json:"version"`
	Inputs  []Slot     `json:"inputs,omitempty"`
	Ports   []Protocol `json:"ports"`
	Program []Pattern  `json:"program"`
}

func (r Rule) ID() string { b, _ := json.Marshal(r); return sum(b) }

// Sites and slots are bound separately on each caller. They always refer
// to the current pin, never to the declaration that first taught the rule.
type Binding struct {
	Rule     string  `json:"rule_sha256"`
	Evidence string  `json:"witness_sha256"`
	Slots    []Input `json:"inputs,omitempty"`
	Lines    []int   `json:"lines"`
}

type Authority struct {
	Services map[string]string
	Ports    map[string]Protocol
	Granted  map[string]bool
}

func samePort(a, b Protocol) bool {
	return a.Key == b.Key && a.Signature == b.Signature && a.Output == b.Output && a.Release == b.Release && slices.Equal(a.Inputs, b.Inputs)
}

func (a Authority) allows(p Protocol) bool {
	spec, ok := a.Ports[p.Key]
	return ok && a.Granted[p.Key] && p.Key != "" && p.Signature != "" && samePort(spec, p)
}

// Validate only proves typing and effect discipline. Bind additionally
// checks the program against a fresh, ordered extraction from the pin.
func (r Rule) Validate(a Authority) error {
	if r.Version != 1 || len(r.Program) == 0 || len(r.Program) > 64 || len(r.Ports) == 0 || len(r.Ports) > 32 || len(r.Inputs) > 32 {
		return errors.New("unsupported rule version or bounds")
	}
	for i, p := range r.Ports {
		if !a.allows(p) {
			return fmt.Errorf("unavailable typed grant for %s", p.Key)
		}
		if slices.ContainsFunc(r.Ports[:i], func(u Protocol) bool { return p.Key == u.Key }) {
			return errors.New("duplicate rule port")
		}
	}
	results := map[int]string{}
	used := map[int]bool{}
	leases := map[int]string{}
	arg := func(ref Reference) string {
		switch {
		case ref.Input > 0 && ref.Input <= len(r.Inputs) && ref.Result == 0:
			return r.Inputs[ref.Input-1].Type
		case ref.Input == 0 && ref.Result > 0:
			return results[ref.Result]
		}
		return ""
	}
	pending := false
	calls := 0
	for j, n := range r.Program {
		if pending && n.Kind != "propagate" {
			return fmt.Errorf("step %d must check the prior error", j+1)
		}
		switch n.Kind {
		case "skip-if", "skip-unless":
			if calls != 0 || n.Port != 0 || len(n.Args) != 1 || arg(n.Args[0]) != "bool" {
				return errors.New("precondition must be a boolean parser slot before effects")
			}
		case "invoke", "release", "return":
			if n.Port < 1 || n.Port > len(r.Ports) {
				return fmt.Errorf("invalid port at step %d", j+1)
			}
			p := r.Ports[n.Port-1]
			used[n.Port] = true
			if len(p.Inputs) != len(n.Args) || len(n.Args) > 16 {
				return errors.New("wrong primitive arity")
			}
			for k, v := range n.Args {
				if got := arg(v); got == "" || got != p.Inputs[k] {
					return fmt.Errorf("wrong binding at step %d argument %d", j+1, k+1)
				}
			}
			if n.Kind == "release" {
				if len(n.Args) != 1 || leases[n.Args[0].Result] != p.Key || p.Output != "" || p.Release != "" {
					return errors.New("cleanup must consume one open lease")
				}
				delete(leases, n.Args[0].Result)
				continue
			}
			if len(leases) > 0 {
				return errors.New("schedule cleanup before another operation")
			}
			calls++
			if n.Kind == "return" {
				if j != len(r.Program)-1 || p.Output != "" || p.Release != "" {
					return errors.New("invalid terminal effect")
				}
			} else {
				pending = true
				if p.Output != "" {
					results[j+1] = p.Output
				}
				if p.Release != "" {
					if p.Output == "" {
						return errors.New("missing lease value")
					}
					leases[j+1] = p.Release
				}
			}
		case "propagate":
			if !pending || n.Port != 0 || len(n.Args) > 0 {
				return errors.New("unmatched error exit")
			}
			pending = false
		default:
			return fmt.Errorf("unknown extension step %q", n.Kind)
		}
	}
	if len(leases) != 0 || pending || len(used) != len(r.Ports) || calls == 0 || r.Program[len(r.Program)-1].Kind != "return" {
		return errors.New("incomplete call, cleanup or error path")
	}
	return nil
}

type Sample struct {
	Source      []byte
	Declaration Declaration
	Inputs      []Input
}

// Learn infers the ordered program and field bindings from one source
// example. Callers must provide independently type-checked sites and slots.
func Learn(x Sample, a Authority) (Rule, Binding, error) {
	w, err := Inspect(x.Source, x.Declaration)
	if err != nil {
		return Rule{}, Binding{}, err
	}
	r, b, err := lower(x, w, a)
	if err != nil {
		return Rule{}, Binding{}, err
	}
	if err = r.Validate(a); err != nil {
		return Rule{}, Binding{}, err
	}
	b.Evidence = w.Digest()
	b.Rule = r.ID()
	return r, b, nil
}

// Bind is deliberately stricter than a signature check. The very same
// rule must explain every step in a new caller and its exact provenance.
func (r Rule) Bind(x Sample, a Authority) (Binding, error) {
	if err := r.Validate(a); err != nil {
		return Binding{}, err
	}
	fresh, b, err := Learn(x, a)
	if err != nil {
		return Binding{}, err
	}
	if fresh.ID() != r.ID() {
		return Binding{}, errors.New("rule disagrees with source guards, ordered effects or argument binding")
	}
	return b, nil
}

// Host supplies the only executable operations. A rule cannot provide a
// host implementation, destination, time limit, or expected result.
type Host interface {
	Authority() Authority
	Invoke(context.Context, string, []any) (any, error)
}

func valueMatches(v any, typ string) bool {
	switch typ {
	case "bool":
		_, ok := v.(bool)
		return ok
	case "string":
		s, ok := v.(string)
		return ok && len(s) <= 64<<10
	case "int64":
		_, ok := v.(int64)
		return ok
	}
	return false
}

// Run rebinds immediately before I/O, checks all grants before the first
// call, and propagates cancellation. Only an approved provider of a lease
// can supply an opaque intermediate. A parser never supplies a handle.
func (r Rule) Run(ctx context.Context, x Sample, h Host, fields map[string]any) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	b, err := r.Bind(x, h.Authority())
	if err != nil {
		return err
	}
	if len(fields) != len(b.Slots) {
		return errors.New("unexpected parser input")
	}
	values := make([]any, len(b.Slots)+1)
	for i, f := range b.Slots {
		v, ok := fields[f.Name]
		if !ok || !valueMatches(v, f.Type) || f.Required && v == "" {
			return fmt.Errorf("invalid parser slot %d", i+1)
		}
		values[i+1] = v
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	results := map[int]any{}
	for j, node := range r.Program {
		args := make([]any, len(node.Args))
		for i, ref := range node.Args {
			if ref.Input > 0 {
				args[i] = values[ref.Input]
			} else {
				args[i] = results[ref.Result]
			}
		}
		switch node.Kind {
		case "skip-if", "skip-unless":
			if args[0].(bool) == (node.Kind == "skip-if") {
				return nil
			}
		case "propagate":
			if err != nil {
				return err
			}
		case "release":
			p := r.Ports[node.Port-1]
			defer func() {
				cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
				defer stop()
				_, cleanupErr := h.Invoke(cleanup, p.Key, args)
				if cleanupErr != nil {
					err = errors.Join(err, cleanupErr)
				}
			}()
		case "invoke", "return":
			if err := ctx.Err(); err != nil {
				return err
			}
			p := r.Ports[node.Port-1]
			if !h.Authority().allows(p) {
				return fmt.Errorf("grant changed for %s", p.Key)
			}
			results[j+1], err = h.Invoke(ctx, p.Key, args)
			if node.Kind == "return" {
				return err
			}
		}
	}
	return errors.New("invalid extension termination")
}
