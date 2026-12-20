package learn

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
)

// A projection is a closed expression language, not a Go-to-IR translator.
// It lowers only the guarded values inspected for this consumer. Inputs,
// field order and calls are checked against the current measured functions.
// Execution of the original pure slice supplies all test answers locally.
type conditionalIR struct {
	b      *ir.Bundle
	proof  *decisionProof
	site   *synthesis.Inspection
	body   strings.Builder
	values map[string]string
	calls  map[string]string
	next   int
}

func (c *conditionalIR) emit(format string, args ...any) string {
	c.next++
	name := fmt.Sprintf("%%v%d", c.next)
	fmt.Fprintf(&c.body, "  %s := %s\n", name, fmt.Sprintf(format, args...))
	return name
}

// Reuse a statement projection only when its pinned owner, measurement,
// record fields and result kind match. A same-shaped function from another
// action is not evidence for this one.
func (c *conditionalIR) call(owner synthesis.ActionHelper, kind ir.Kind, allowed ...string) (string, bool) {
	fn := FuncNameFor(owner.Symbol)
	f := c.b.Funcs[fn]
	if c.proof == nil || c.proof.bindings["@"+fn] != owner.Symbol || f == nil || f.Oracle() != owner.Source+":"+owner.Symbol || f.Throws || len(f.Params) != 1 || f.Ret.Kind != kind || f.Params[0].Type.Kind != ir.KindRecord {
		return "", false
	}
	rec := c.b.Records[f.Params[0].Type.Name]
	if rec == nil || len(allowed) > 0 && len(rec.Fields) != len(allowed) {
		return "", false
	}
	args := []string{}
	for _, field := range rec.Fields {
		v := c.values[field.Name]
		if v == "" || len(allowed) > 0 && !slices.Contains(allowed, field.Name) {
			return "", false
		}
		args = append(args, v)
	}
	// Pure helpers can feed multiple SDK fields. Reuse only an identical
	// call on the same SSA values, never one from before an override.
	key := fn + "(" + strings.Join(args, ", ") + ")"
	if value := c.calls[key]; value != "" {
		return value, true
	}
	if c.calls == nil {
		c.calls = make(map[string]string)
	}
	record := c.emit("core.record @%s (%s)", rec.Name, strings.Join(args, ", "))
	c.calls[key] = c.emit("core.call @%s (%s)", fn, record)
	return c.calls[key], true
}

func (c *conditionalIR) member(receiver string) string {
	for _, s := range c.site.Fields {
		if s.Receiver == receiver {
			return s.Member
		}
	}
	return ""
}

func (c *conditionalIR) update(w synthesis.ConditionalWrite, old string) (string, error) {
	left, right := c.member(w.Left), c.member(w.Right)
	if old == "" || c.values[left] == "" || w.Operator != "" && c.values[right] == "" {
		return "", fmt.Errorf("unresolved conditional inputs at %s:%d", w.Source, w.Line)
	}
	owner := c.site.Action
	if w.Before && w.Operator == "" && w.Value == "true" {
		h := owner
		h.Symbol += ".update." + w.Target
		if value, ok := c.call(h, ir.KindBool, left, c.member(w.Target)); ok {
			return value, nil
		}
	}
	pred := c.values[left]
	h := owner
	h.Symbol += ".condition." + w.Left + "_" + w.Right
	if w.Operator != "" {
		if measured, ok := c.call(h, ir.KindBool, left, right); ok {
			pred = measured
		} else {
			if w.Nonempty {
				pred = c.emit(`core.ne (%s, "")`, pred)
			}
			op := map[string]string{"&&": "and", "||": "or"}[w.Operator]
			if op == "" {
				return "", fmt.Errorf("unknown conditional operator")
			}
			pred = c.emit("core.%s (%s, %s)", op, pred, c.values[right])
		}
	} else if w.Nonempty {
		pred = c.emit(`core.ne (%s, "")`, pred)
	}
	v := c.values[c.member(w.Value)]
	switch w.Value {
	case "true", "false", "1":
		v = w.Value
	}
	if v == "" {
		return "", fmt.Errorf("unresolved value for %s", w.Target)
	}
	return c.emit("core.select (%s, %s, %s)", pred, v, old), nil
}

// Each case and the default need an independent observation. Capitalized
// SDK names are evidence of a constant, never an integer by convention.
func (c *conditionalIR) enum(t *Task, choice *synthesis.EnumChoice, output string) (string, error) {
	if choice == nil || c.site == nil || t == nil || output == "" {
		return "", fmt.Errorf("missing switch projection")
	}
	input := c.member(choice.Input)
	if c.values[input] == "" || len(choice.Cases) == 0 || len(choice.Cases) > 8 || choice.Cases[""] != "" || choice.Default == "" {
		return "", fmt.Errorf("unresolved switch selector or default")
	}
	values := map[string]string{}
	for _, row := range t.Cases {
		var args, out map[string]json.RawMessage
		var label string
		var n int64
		if row == nil || len(row.Args) != 1 || json.Unmarshal(row.Args[0], &args) != nil || json.Unmarshal(row.Expected, &out) != nil || string(args[input]) == "null" || string(out[output]) == "null" || json.Unmarshal(args[input], &label) != nil || json.Unmarshal(out[output], &n) != nil {
			return "", fmt.Errorf("missing typed observation for %s", output)
		}
		if _, ok := choice.Cases[label]; !ok {
			label = ""
		}
		v := strconv.FormatInt(n, 10)
		if old := values[label]; old != "" && old != v {
			return "", fmt.Errorf("conflicting observations for %s", output)
		}
		values[label] = v
	}
	if values[""] == "" || len(values) != len(choice.Cases)+1 {
		return "", fmt.Errorf("measure every switch arm for %s including default", output)
	}
	value := values[""]
	for _, label := range slices.Sorted(maps.Keys(choice.Cases)) {
		cond := c.emit("core.eq (%s, %q)", c.values[input], label)
		value = c.emit("core.select (%s, %s, %s)", cond, values[label], value)
	}
	return value, nil
}

func (c *conditionalIR) lower(t *Task) (*measuredDraft, error) {
	a := c.site
	event := a.Parts.Event
	inputTypes := map[string]string{}
	for _, s := range a.Fields {
		if slices.Contains(s.Fields, "decision."+s.Member) {
			inputTypes[s.Member] = s.Type
		}
	}
	setup := FuncNameFor(event.Setup.Symbol)
	base := c.b.Funcs[setup]
	if base == nil || len(base.Params) != 1 || base.Params[0].Type.Kind != ir.KindRecord || base.Ret.Kind != ir.KindRecord {
		return nil, fmt.Errorf("measure the setup observation @%s before projecting %s", setup, t.SymbolID)
	}
	for _, f := range c.b.Records[base.Params[0].Type.Name].Fields {
		inputTypes[f.Name] = f.Type.String()
	}
	var block strings.Builder
	var name string
	for _, p := range strings.Split(t.FuncName, "_") {
		if p != "" {
			name += strings.ToUpper(p[:1]) + p[1:]
		}
	}
	fmt.Fprintf(&block, "record @%sArgs {\n", name)
	for _, key := range slices.Sorted(maps.Keys(inputTypes)) {
		if !probeFunctionName.MatchString(key) || !slices.Contains([]string{"i64", "string", "bool"}, inputTypes[key]) {
			return nil, fmt.Errorf("unsupported projection field %s", key)
		}
		fmt.Fprintf(&block, "  %s: %s,\n", key, inputTypes[key])
		c.values[key] = c.emit("core.field (%%p0, %q)", key)
	}
	block.WriteString("}\n")
	for _, w := range a.Writes {
		if !w.Before {
			continue
		}
		name := c.member(w.Target)
		value, err := c.update(w, c.values[name])
		if err != nil {
			return nil, err
		}
		c.values[name] = value
	}
	observed, ok := c.call(event.Setup, ir.KindRecord)
	if !ok {
		return nil, fmt.Errorf("no verified setup projection @%s for %s", setup, t.SymbolID)
	}
	result, types := map[string]string{}, map[string]string{}
	for _, f := range c.b.Records[base.Ret.Name].Fields {
		result[f.Name] = c.emit("core.field (%s, %q)", observed, f.Name)
		types[f.Name] = f.Type.String()
	}
	if tr := event.Transform; tr != nil {
		if s := tr.Skip; s != nil {
			pred := c.values[c.member(s.Input)]
			if pred == "" {
				return nil, fmt.Errorf("missing input for zero-count filter")
			}
			result["keep_empty"] = c.emit("core.not (%s)", pred)
			types["keep_empty"] = "bool"
		}
	}
	for field, source := range event.Computed {
		key := FuncNameFor(field)
		if result[key] != "" || !probeFunctionName.MatchString(key) {
			return nil, fmt.Errorf("ambiguous output %s", key)
		}
		if tr := event.Transform; tr != nil && tr.Choice != nil && tr.Choice.Field == field {
			v, err := c.enum(t, tr.Choice, key)
			if err != nil {
				return nil, err
			}
			result[key], types[key] = v, "i64"
			continue
		}
		result[key] = c.values[source]
		if source == "" {
			result[key] = "false"
		}
		types[key] = "bool"
	}
	for _, w := range a.Writes {
		if w.Before {
			continue
		}
		key := FuncNameFor(w.Target)
		value, err := c.update(w, result[key])
		if err != nil {
			return nil, err
		}
		result[key] = value
	}
	fmt.Fprintf(&block, "record @%sResult {\n", name)
	var values []string
	for _, key := range slices.Sorted(maps.Keys(result)) {
		fmt.Fprintf(&block, "  %s: %s,\n", key, types[key])
		values = append(values, result[key])
	}
	fmt.Fprintf(&block, "}\nfunc @%s(%%p0: @%sArgs) -> @%sResult {\n", t.FuncName, name, name)
	ret := c.emit("core.record @%sResult (%s)", name, strings.Join(values, ", "))
	fmt.Fprintf(&block, "%s  core.return %s\n}\n", c.body.String(), ret)
	return &measuredDraft{from: setup, block: block.String()}, nil
}

func (q *synthesisQueue) conditionalDraft(b *ir.Bundle, t *Task) (*measuredDraft, error) {
	if q == nil || q.catalog == nil {
		return nil, nil
	}
	if p := q.pathProjection(t.SymbolID); p != nil {
		return lowerRow(*p, t, false)
	}
	for id, o := range q.catalog.Offers {
		if o.Rows != nil && o.Helper.Symbol == t.SymbolID {
			return lowerRow(o.Rows.Projection, t, o.Rows.Flow != nil)
		}
		i := q.catalog.Inspections[id]
		if o.Live == nil || o.Live.Projection == nil || o.Helper.Symbol != t.SymbolID || i == nil || i.Parts == nil || i.Parts.Event == nil {
			continue
		}
		c := conditionalIR{b: b, proof: q.proof, site: i, values: map[string]string{}}
		return c.lower(t)
	}
	return nil, nil
}
