package learn

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// Lower an acyclic scalar expression over one observation. A driver can
// describe data paths but cannot supply code or an unchecked IR operation.
// The result is a draft. It still needs fixture replay and independent
// measurements before it can become an executable binding.
func rowDraft(p synthesis.RowProgram, t *Task) (*measuredDraft, error) {
	return lowerRow(p, t, false)
}

// Checked drivers can describe a record pair and a small state vector.
// Regular projections keep the original, narrower operation and size limits.
func lowerRow(p synthesis.RowProgram, t *Task, driver bool) (*measuredDraft, error) {
	if t == nil || !probeFunctionName.MatchString(t.FuncName) || len(t.FuncName) > 256 {
		return nil, fmt.Errorf("invalid row function name")
	}
	if driver {
		if err := driverir.CheckProjection(len(p.Inputs), len(p.Steps), len(p.Results)); err != nil {
			return nil, err
		}
	} else if len(p.Inputs) == 0 || len(p.Inputs) > 16 || len(p.Steps) == 0 && !p.DirectFlag() || len(p.Steps) > 32 || len(p.Results) == 0 || len(p.Results) > 8 {
		return nil, fmt.Errorf("invalid row projection budget")
	}
	var block strings.Builder
	var name string
	for _, part := range strings.Split(t.FuncName, "_") {
		if part != "" {
			name += strings.ToUpper(part[:1]) + part[1:]
		}
	}
	fmt.Fprintf(&block, "record @%sArgs {\n", name)
	c := conditionalIR{values: map[string]string{}}
	types := maps.Clone(p.Inputs)
	for _, key := range slices.Sorted(maps.Keys(types)) {
		if len(key) > 128 || !probeFunctionName.MatchString(key) || !slices.Contains([]string{"bool", "string", "i64", "f64"}, types[key]) {
			return nil, fmt.Errorf("invalid row field %q", key)
		}
		fmt.Fprintf(&block, "  %s: %s,\n", key, types[key])
		c.values[key] = c.emit("core.field (%%p0, %q)", key)
	}
	for j, step := range p.Steps {
		key := strconv.Itoa(j + 1)
		var args, kinds []string
		for _, a := range step.Args {
			if c.values[a] == "" {
				return nil, fmt.Errorf("row step %d references unknown input %q", j+1, a)
			}
			args = append(args, c.values[a])
			kinds = append(kinds, types[a])
		}
		if step.Op == "integer" && len(step.Args) == 0 {
			n, err := strconv.ParseInt(step.Text, 10, 64)
			if err != nil || strconv.FormatInt(n, 10) != step.Text {
				return nil, fmt.Errorf("invalid row integer at step %d", j+1)
			}
			types[key] = "i64"
			c.values[key] = step.Text
			continue
		}
		if step.Op == "text" && len(step.Args) == 0 && len(step.Text) <= 192 {
			types[key] = "string"
			c.values[key] = strconv.Quote(step.Text)
			continue
		}
		if len(step.Text) > 64 || step.Text != "" && step.Op != "suffix" && step.Op != "count" {
			return nil, fmt.Errorf("unexpected literal for row step %d", j+1)
		}
		switch {
		case driver && step.Op == "lt" && slices.Equal(kinds, []string{"string", "string"}):
			types[key] = "bool"
		case driver && step.Op == "utf8" && slices.Equal(kinds, []string{"string"}),
			driver && step.Op == "slice" && slices.Equal(kinds, []string{"bytes", "i64", "i64"}),
			driver && step.Op == "concat" && slices.Equal(kinds, []string{"bytes", "bytes"}):
			types[key] = "bytes"
		case step.Op == "sub" && slices.Equal(kinds, []string{"i64", "i64"}),
			step.Op == "length" && slices.Equal(kinds, []string{"string"}),
			driver && step.Op == "length" && slices.Equal(kinds, []string{"bytes"}):
			types[key] = "i64"
		case (step.Op == "starts_with" || step.Op == "ends_with" || step.Op == "contains") && slices.Equal(kinds, []string{"string", "string"}),
			step.Op == "eq" && len(kinds) == 2 && kinds[0] == kinds[1],
			step.Op == "not" && slices.Equal(kinds, []string{"bool"}),
			step.Op == "lt" && slices.Equal(kinds, []string{"i64", "i64"}):
			types[key] = "bool"
		case step.Op == "add" && slices.Equal(kinds, []string{"i64", "i64"}):
			types[key] = "i64"
		case step.Op == "slice" && slices.Equal(kinds, []string{"string", "i64", "i64"}),
			step.Op == "concat" && slices.Equal(kinds, []string{"string", "string"}):
			types[key] = "string"
		case step.Op == "select" && len(kinds) == 3 && kinds[0] == "bool" && kinds[1] == kinds[2]:
			types[key] = kinds[1]
		case step.Op == "i64_to_f64" && slices.Equal(kinds, []string{"i64"}):
			types[key] = "f64"
		case (step.Op == "and" || step.Op == "or") && slices.Equal(kinds, []string{"bool", "bool"}):
			types[key] = "bool"
		case step.Op == "uint_lt" && slices.Equal(kinds, []string{"i64", "i64"}):
			// The host passes the bit pattern of an unsigned counter as
			// i64. Across sign bits the negative operand is the larger.
			x, y := args[0], args[1]
			highX, highY := c.emit("core.lt (%s, 0)", x), c.emit("core.lt (%s, 0)", y)
			same := c.emit("core.eq (%s, %s)", highX, highY)
			less := c.emit("core.lt (%s, %s)", x, y)
			c.values[key] = c.emit("core.select (%s, %s, %s)", same, less, highY)
			types[key] = "bool"
			continue
		case step.Op == "count" && step.Text != "" && slices.Equal(kinds, []string{"string"}):
			// Split keeps empty pieces, including at both ends. A
			// nonempty literal delimiter makes this total on strings.
			parts := c.emit("core.split (%s, %q)", args[0], step.Text)
			size := c.emit("core.length (%s)", parts)
			c.values[key] = c.emit("core.sub (%s, 1)", size)
			types[key] = "i64"
			continue
		case step.Op == "suffix" && slices.Equal(kinds, []string{"string"}):
			types[key] = "string"
			c.values[key] = c.emit("core.concat (%s, %q)", args[0], step.Text)
			continue
		default:
			return nil, fmt.Errorf("unsupported row step %d: %s %v", j+1, step.Op, kinds)
		}
		c.values[key] = c.emit("core.%s (%s)", step.Op, strings.Join(args, ", "))
	}
	fmt.Fprintf(&block, "}\nrecord @%sResult {\n", name)
	var results []string
	for _, key := range slices.Sorted(maps.Keys(p.Results)) {
		src := p.Results[key]
		if len(key) > 128 || !probeFunctionName.MatchString(key) || types[src] == "" {
			return nil, fmt.Errorf("unresolved row result %q", key)
		}
		fmt.Fprintf(&block, "  %s: %s,\n", key, types[src])
		results = append(results, c.values[src])
	}
	fmt.Fprintf(&block, "}\nfunc @%s(%%p0: @%sArgs) -> @%sResult {\n", t.FuncName, name, name)
	ret := c.emit("core.record @%sResult (%s)", name, strings.Join(results, ", "))
	fmt.Fprintf(&block, "%s  core.return %s\n}\n", c.body.String(), ret)
	return &measuredDraft{block: block.String()}, nil
}
