package ircompat

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/ir"
)

// MaxExpansionBytes bounds both stored and formatted expansion output.
const MaxExpansionBytes = 8 << 20

// Expand re-extracts one caller and turns a bounded projection into the
// same binding and reduction declarations used by the installer. Source
// and observed come from the independent index, never the proposed edits.
// Only commit the resulting library to the in-memory candidate on success.
// The emitter still reprojects and replays against the live typed program.
func Expand(b *extensionir.Bundle, pin string, source []byte, decl extensionir.Declaration, expected extensionir.Match, observed, proposed extensionir.Assessment) (extensionir.Recipe, error) {
	var zero extensionir.Recipe
	if b == nil || len(b.References) != 0 || !validID(pin) || decl.File == "" || decl.Line <= 0 || decl.Symbol == "" {
		return zero, errors.New("oracle.caller: need resolved library, pin and typed declaration")
	}
	name := "recognizer_" + b.Rule.ID()
	fail := func(op string, cause error) (extensionir.Recipe, error) {
		return zero, &ir.LinkError{Op: op, Pos: ir.Pos{File: name + ".bir", Line: 3, Col: 5}, Oracle: ir.Pos{File: decl.File, Line: decl.Line, Col: 1}, Chain: []string{name, decl.Symbol}, Cause: cause}
	}
	w, err := extensionir.Inspect(source, decl)
	if err != nil {
		return fail("extension.match", err)
	}
	match, err := b.Rule.Match(w)
	if err != nil {
		return fail("extension.match", err)
	}
	if !reflect.DeepEqual(match, expected) {
		return fail("extension.capture", errors.New("changed source witness or capture"))
	}
	p := observed.Proof
	if p == nil || proposed.Proof == nil || p.Version != 1 || p.Digest != proposed.Proof.Digest || len(p.Procedures) == 0 || len(p.Procedures) > 64 || len(observed.Blocks) != len(p.Procedures) || p.Procedures[0] != decl.Symbol {
		return fail("extension.reduce", errors.New("missing or mismatched typed procedure graph"))
	}
	if observed.Needs != "" || proposed.Needs != "" || !reflect.DeepEqual(observed.Bindings, proposed.Bindings) || !reflect.DeepEqual(observed.Learned, proposed.Learned) || !reflect.DeepEqual(p.Decisions, proposed.Proof.Decisions) {
		return fail("command.argument", errors.New("parser, primitive or decision differs from its typed source"))
	}
	if !slices.Equal(p.Uses, proposed.Proof.Uses) {
		return fail("host.effect", errors.New("changed effect, call order or cleanup"))
	}
	if !reflect.DeepEqual(observed.Blocks, proposed.Blocks) || !reflect.DeepEqual(p, proposed.Proof) {
		return fail("extension.reduce", errors.New("changed procedure, operand or declaration order"))
	}
	if err := observed.CheckObservations(proposed.Observations); err != nil {
		return fail("oracle.require", err)
	}
	terms := 0
	for i, block := range observed.Blocks {
		terms += len(block.Shape)
		if len(block.Shape) > 32768 || terms > ir.MaxExpansionTerms {
			return fail("extension.reduce", errors.New("instruction budget exceeded"))
		}
		if p.Procedures[i] == "" || slices.Contains(p.Procedures[:i], p.Procedures[i]) {
			return fail("extension.procedure", errors.New("duplicate or cyclic procedure declaration"))
		}
	}
	// Induce in a fresh library first. An existing binding may have a
	// different ordinal, so selecting the last stored caller is unsafe.
	single := extensionir.Bundle{Rule: b.Rule}
	if err := single.Add(pin, match, observed, proposed.Observations); err != nil {
		return fail("extension.reduce", err)
	}
	recipe := single.Bindings[0]
	candidate := extensionir.Bundle{Rule: b.Rule, Bindings: slices.Clone(b.Bindings), Library: maps.Clone(b.Library)}
	if candidate.Library == nil {
		candidate.Library = map[string]extensionir.Reduction{}
	}
	maps.Copy(candidate.Library, single.Library)
	if !slices.ContainsFunc(candidate.Bindings, func(x extensionir.Recipe) bool { return x.ID() == recipe.ID() }) {
		candidate.Bindings = append(candidate.Bindings, recipe)
	}
	raw, err := json.Marshal(&candidate)
	if err != nil || len(raw) > MaxExpansionBytes {
		return fail("extension.bind", errors.New("expanded library exceeds output budget"))
	}
	m, err := encode(name+".bir", digest(raw), &candidate)
	if err != nil {
		return fail("extension.bind", err)
	}
	text := ir.FormatModule(m)
	if len(text) > MaxExpansionBytes {
		return fail("extension.bind", errors.New("expanded module exceeds output budget"))
	}
	m, err = ir.ParseModule(name+".bir", text)
	if err != nil {
		return fail("extension.bind", err)
	}
	checked, err := ResolveExtension(m, nil)
	if err != nil {
		return fail("extension.reduce", err)
	}
	for _, v := range checked.Bindings {
		if v.ID() == recipe.ID() {
			*b = *checked
			return v, nil
		}
	}
	return fail("extension.bind", fmt.Errorf("lost binding %s", recipe.ID()))
}
