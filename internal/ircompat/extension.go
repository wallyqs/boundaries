package ircompat

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/ir"
)

func (w *writer) recognizer(v extensionir.Recognizer) {
	w.begin(ir.ExtensionPhase, "recognizer_"+v.ID())
	w.add("extension.match", v.Version, v.Block)
	for _, c := range v.Calls {
		w.add("extension.call", c.Step, c.API, c.Signature)
		for _, a := range c.Arguments {
			if a.Index != 0 {
				w.add("extension.slot", a.Form, a.Index)
			} else {
				w.add("extension.fixed", a.Form, a.Fixed)
			}
		}
	}
}

func (w *writer) extension(b extensionir.Bundle) {
	w.recognizer(b.Rule)
	for _, v := range b.Bindings {
		w.add("extension.bind", "binding_"+v.ID())
	}
	for _, id := range b.References {
		w.add("extension.require", "procedure_"+id)
	}
	for _, v := range b.Bindings {
		w.binding(v)
	}
	for _, id := range slices.Sorted(maps.Keys(b.Library)) {
		if b.Library[id].ID() != id {
			w.err = fmt.Errorf("stale procedure %s", id)
			return
		}
		w.reduction(b.Library[id])
	}
}

func optional(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func (w *writer) binding(v extensionir.Recipe) {
	w.begin(ir.BindingPhase, "binding_"+v.ID())
	w.add("oracle.caller", v.Version, v.Pin, v.Proof, v.Source.Witness, "recognizer_"+v.Source.Rule)
	for _, x := range v.Source.Captures {
		w.record("extension.capture", x)
	}
	for _, x := range v.Primitives {
		p := x.Operation
		w.add("extension.primitive", p.API, p.Signature, p.Module, p.Declaration, p.Digest, p.Kind, optional(p.Effect), optional(p.Grant), x.Decision, x.Guard, x.Order)
	}
	for _, x := range v.Parser {
		w.record("command.argument", x)
	}
	for _, id := range v.Steps {
		w.add("extension.reduce", "procedure_"+id)
	}
	for _, x := range v.Effects {
		w.record("host.effect", x)
	}
	for _, x := range v.Decisions {
		w.record("extension.predicate", x)
	}
	w.add("oracle.require", v.Observations)
}

func (r *reader) recognizer() extensionir.Recognizer {
	s := r.require("extension.match")
	v := extensionir.Recognizer{Version: s.number("version"), Block: s.text("block_sha256")}
	if v.Version != 1 {
		r.fail(s.Pos, "extension.match: unsupported recognizer version %d", v.Version)
	}
	last, slots := 0, 0
	for r.peek() == "extension.call" {
		c := r.require("extension.call")
		call := extensionir.Invocation{API: c.text("api"), Signature: c.text("signature"), Step: c.number("step")}
		if call.API == "" || call.Signature == "" || call.Step <= last {
			r.fail(c.Pos, "extension.call: expected a typed call in source order")
		}
		last = call.Step
		for r.peek() == "extension.slot" || r.peek() == "extension.fixed" {
			op := r.require(r.peek())
			a := extensionir.Operand{Form: op.text("form"), Fixed: op.text("fixed_sha256"), Index: op.number("capture")}
			if a.Form == "" {
				r.fail(op.Pos, "%s: missing argument form", op.Op)
			}
			if op.Op == "extension.slot" {
				if a.Index < 1 || a.Index > slots+1 || !slices.Contains([]string{"literal.INT", "literal.STRING", "field"}, a.Form) {
					r.fail(op.Pos, "extension.slot: invalid capture position or form")
				}
				slots = max(slots, a.Index)
			}
			call.Arguments = append(call.Arguments, a)
		}
		v.Calls = append(v.Calls, call)
	}
	if len(v.Calls) == 0 || len(v.Calls) > 4096 {
		r.fail(s.Pos, "extension.match: invalid call count")
	}
	return v
}

func (r *reader) binding() (extensionir.Recipe, error) {
	s := r.require("oracle.caller")
	v := extensionir.Recipe{Version: s.number("version"), Pin: s.text("oracle_digest"), Proof: s.text("program_sha256"),
		Source: extensionir.Match{Rule: s.id("recognizer", "recognizer"), Witness: s.text("witness_sha256")}}
	if v.Version != 1 {
		r.fail(s.Pos, "oracle.caller: unsupported binding version %d", v.Version)
	}
	for r.peek() == "extension.capture" {
		var x extensionir.Capture
		r.record("extension.capture", &x)
		v.Source.Captures = append(v.Source.Captures, x)
	}
	for r.peek() == "extension.primitive" {
		p := r.require("extension.primitive")
		x := extensionir.PrimitiveRule{Operation: extensionir.Primitive{
			API: p.text("api"), Signature: p.text("signature"), Module: p.text("module"), Declaration: p.text("declaration"),
			Digest: p.text("source_sha256"), Kind: p.text("kind"), Effect: p.text("effect"), Grant: p.text("grant"),
		}, Decision: p.text("decision_ir"), Guard: p.text("guard"), Order: p.list("steps")}
		if err := x.Check(); err != nil {
			r.fail(p.Pos, "extension.primitive: %v", err)
		}
		v.Primitives = append(v.Primitives, x)
	}
	for r.peek() == "command.argument" {
		var x extensionir.ParserBinding
		r.record("command.argument", &x)
		v.Parser = append(v.Parser, x)
	}
	for r.peek() == "extension.reduce" {
		v.Steps = append(v.Steps, r.require("extension.reduce").id("procedure", "procedure"))
	}
	for r.peek() == "host.effect" {
		var x extensionir.Use
		r.record("host.effect", &x)
		v.Effects = append(v.Effects, x)
	}
	for r.peek() == "extension.predicate" {
		var x extensionir.Predicate
		r.record("extension.predicate", &x)
		v.Decisions = append(v.Decisions, x)
	}
	v.Observations = r.require("oracle.require").list("observations")
	if len(v.Effects) == 0 || len(v.Observations) == 0 {
		r.fail(s.Pos, "oracle.caller: missing host effects or observations")
	}
	if err := v.Link().Check(); err != nil {
		r.fail(s.Pos, "oracle.caller: %v", err)
	}
	return v, r.end()
}

// A rule cannot introduce new slots or change the field they bind. A
// shared slot in a single match must have the same witnessed value.
func checkCaptures(rule extensionir.Recognizer, source extensionir.Match) error {
	if source.Rule != rule.ID() {
		return fmt.Errorf("oracle.caller: stale recognizer reference")
	}
	values := map[int]string{}
	i := 0
	for _, call := range rule.Calls {
		for j, a := range call.Arguments {
			if a.Index == 0 {
				continue
			}
			if i >= len(source.Captures) {
				return fmt.Errorf("missing extension.capture for slot %d", a.Index)
			}
			c := source.Captures[i]
			i++
			if c.Slot != a.Index || c.Step != call.Step || c.Argument != j+1 || !validID(c.SHA) || values[c.Slot] != "" && values[c.Slot] != c.SHA {
				return fmt.Errorf("extension.capture: mismatched slot %d at step %d argument %d", a.Index, call.Step, j+1)
			}
			values[c.Slot] = c.SHA
		}
	}
	if i != len(source.Captures) {
		return fmt.Errorf("unexpected extension.capture")
	}
	return nil
}

func (r *reader) extension(rest []*ir.DialectDecl) (b extensionir.Bundle, err error) {
	b.Rule = r.recognizer()
	byName := map[string]*ir.DialectDecl{}
	for _, d := range rest {
		byName[d.Name] = d
	}
	used := map[string]bool{}
	for r.peek() == "extension.bind" {
		op := r.require("extension.bind")
		name := op.text("binding")
		d := byName[name]
		if d == nil || d.Phase != ir.BindingPhase {
			r.fail(op.Pos, "extension.bind: missing binding @%s", name)
			break
		}
		delete(byName, name)
		v, err := (&reader{d: d}).binding()
		if err != nil {
			return b, err
		}
		if err := checkCaptures(b.Rule, v.Source); err != nil {
			return b, fmt.Errorf("%s: %w", d.Pos, err)
		}
		if name != "binding_"+v.ID() {
			r.fail(op.Pos, "extension.bind: stale binding @%s", name)
		}
		for _, k := range v.Steps {
			used[k] = true
		}
		b.Bindings = append(b.Bindings, v)
	}
	for r.peek() == "extension.require" {
		op := r.require("extension.require")
		id := op.id("procedure", "procedure")
		if !used[id] {
			r.fail(op.Pos, "extension.require: unused or duplicate procedure %s", id)
		}
		delete(used, id)
		b.References = append(b.References, id)
	}
	if err := r.end(); err != nil {
		return b, err
	}
	if len(b.Bindings) == 0 || len(b.Bindings) > 128 || len(b.References) > 1024 || !slices.IsSorted(b.References) {
		return b, fmt.Errorf("%s: invalid binding count or procedure index", r.d.Pos)
	}
	if len(byName) > 0 {
		if len(b.References) > 0 || len(byName) > 1024 {
			return b, fmt.Errorf("%s: conflicting or oversized procedure library", r.d.Pos)
		}
		b.Library = map[string]extensionir.Reduction{}
		for _, name := range slices.Sorted(maps.Keys(byName)) {
			d := byName[name]
			key := strings.TrimPrefix(name, "procedure_")
			if !used[key] || d.Phase != ir.ReductionPhase {
				return b, fmt.Errorf("%s: unreferenced declaration @%s", d.Pos, name)
			}
			p, err := (&reader{d: d}).reduction()
			if err != nil {
				return b, err
			}
			if p.ID() != key {
				return b, fmt.Errorf("%s: stale procedure @%s", d.Pos, name)
			}
			b.Library[key] = p
			delete(used, key)
		}
	}
	if len(used) > 0 {
		return b, fmt.Errorf("%s: extension.reduce: missing procedure %s", r.d.Pos, slices.Sorted(maps.Keys(used))[0])
	}
	return b, nil
}
