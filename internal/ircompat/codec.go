// Package ircompat translates installed artifacts into ordinary ir.Modules.
// It never acquires authority, executes a driver or edits a project.
package ircompat

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wallyqs/boundaries.dev/ir"
)

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func ID(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return digest(raw)
}
func validID(id string) bool { return len(id) == 64 && strings.Trim(id, "0123456789abcdef") == "" }

// JSON's default decoder silently accepts repeated keys and folded field
// names. Neither is a safe way to migrate an instruction or evidence ID.
func keys(d *json.Decoder, depth int) error {
	if depth > 64 {
		return fmt.Errorf("legacy input nesting exceeds 64")
	}
	t, err := d.Token()
	if err != nil {
		return err
	}
	switch t {
	case json.Delim('{'):
		known := map[string]bool{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return err
			}
			key, ok := k.(string)
			if !ok || known[key] {
				return fmt.Errorf("duplicate or invalid field %q at byte %d", key, d.InputOffset())
			}
			known[key] = true
			if err := keys(d, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for d.More() {
			if err := keys(d, depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = d.Token()
	return err
}

func strict(data []byte, dst any) error {
	if len(data) > 16<<20 || !utf8.Valid(data) {
		return fmt.Errorf("invalid or oversized legacy input")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := keys(dec, 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing data after legacy artifact")
	}
	dec = json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	// Refuse any input which cannot be faithfully represented by this
	// version of the checked Go type (including renamed fields).
	canonical, err := json.Marshal(dst)
	if err != nil {
		return err
	}
	read := func(raw []byte) any {
		var value any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if d.Decode(&value) != nil {
			return nil
		}
		return value
	}
	if !reflect.DeepEqual(read(data), read(canonical)) {
		return fmt.Errorf("noncanonical, missing or unrepresentable legacy fields")
	}
	return nil
}

type writer struct {
	m   *ir.Module
	d   *ir.DialectDecl
	err error
}

func (w *writer) begin(phase ir.Phase, name string) {
	w.d = &ir.DialectDecl{Pos: w.m.Pos, Name: name, Phase: phase}
	w.m.Decls = append(w.m.Decls, w.d)
}

// add takes operands in the order defined by the trusted dialect. nil
// omits an optional operand. No model controls the schema.
func (w *writer) add(op string, fields ...any) {
	if w.err != nil {
		return
	}
	s, err := ir.NewInstruction(w.d.Pos, w.d.Phase, op, fields...)
	if err != nil {
		w.err = err
		return
	}
	w.d.Steps = append(w.d.Steps, s)
}

// A flat record (one argument, decision, effect or capture) has the same
// named fields in both formats. Adapt each field using the IR schema.
// The checked record, never a raw JSON fragment, is held by the module.
func (w *writer) record(op string, v any) {
	if w.err != nil {
		return
	}
	spec, ok := ir.LookupOperation(op)
	if !ok {
		w.err = fmt.Errorf("unknown operation %s", op)
		return
	}
	data, err := json.Marshal(v)
	if err != nil {
		w.err = err
		return
	}
	var input map[string]json.RawMessage
	if err = json.Unmarshal(data, &input); err != nil {
		w.err = err
		return
	}
	values := make([]any, spec.MaxArgs)
	for i, f := range spec.Parameters() {
		b, ok := input[f.Name]
		if !ok {
			continue
		}
		delete(input, f.Name)
		var v any
		switch f.Class {
		case ir.NumberClass:
			v = new(int64)
		case ir.FlagClass:
			v = new(bool)
		case ir.StringsClass:
			v = new([]string)
		default:
			v = new(string)
		}
		if err = json.Unmarshal(b, v); err != nil {
			w.err = fmt.Errorf("%s.%s: %w", op, f.Name, err)
			return
		}
		values[i] = reflect.ValueOf(v).Elem().Interface()
	}
	if len(input) > 0 {
		w.err = fmt.Errorf("%s: record has unknown fields", op)
		return
	}
	w.add(op, values...)
}

type reader struct {
	d     *ir.DialectDecl
	index int
	err   error
}

func (r *reader) fail(pos ir.Pos, msg string, a ...any) {
	if r.err == nil {
		r.err = &ir.Error{Pos: pos, Msg: fmt.Sprintf("%s @%s: %s", r.d.Phase, r.d.Name, fmt.Sprintf(msg, a...))}
	}
}
func (r *reader) peek() string {
	if r.err != nil || r.index >= len(r.d.Steps) {
		return ""
	}
	return r.d.Steps[r.index].Op
}

type step struct{ *ir.Instruction }

func (r *reader) require(op string) step {
	if r.err == nil {
		if r.index >= len(r.d.Steps) {
			r.fail(r.d.Pos, "missing %s", op)
		} else {
			i := r.d.Steps[r.index]
			r.index++
			if i.Op == op {
				return step{i}
			}
			r.fail(i.Pos, "expected %s, found %s", op, i.Op)
		}
	}
	return step{&ir.Instruction{Pos: r.d.Pos}}
}
func (r *reader) end() error {
	if op := r.peek(); op != "" {
		r.fail(r.d.Steps[r.index].Pos, "unexpected %s", op)
	}
	return r.err
}
func (s step) text(key string) string       { a, _ := s.Arg(key); return a.Text }
func (s step) number(key string) int        { a, _ := s.Arg(key); return int(a.Int) }
func (s step) list(key string) []string     { a, _ := s.Arg(key); return slices.Clone(a.Strings) }
func (s step) id(key, prefix string) string { return strings.TrimPrefix(s.text(key), prefix+"_") }

func (r *reader) record(op string, dst any) {
	s := r.require(op)
	if r.err != nil {
		return
	}
	fields := make(map[string]any, len(s.Args))
	for _, a := range s.Args {
		switch a.Class {
		case ir.NumberClass:
			fields[a.Name] = a.Int
		case ir.FlagClass:
			fields[a.Name] = a.Bool
		case ir.StringsClass:
			fields[a.Name] = a.Strings
		default:
			fields[a.Name] = a.Text
		}
	}
	data, err := json.Marshal(fields)
	if err == nil {
		err = json.Unmarshal(data, dst)
	}
	if err != nil {
		r.fail(s.Pos, "%s: %v", op, err)
	}
}
