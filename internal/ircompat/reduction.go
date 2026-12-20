package ircompat

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/ir"
)

func (w *writer) reduction(r extensionir.Reduction) {
	w.begin(ir.ReductionPhase, "procedure_"+r.ID())
	w.add("extension.shape", r.Version, r.Source)
	for _, step := range r.Steps {
		var n any
		if step.Arity != 0 {
			n = step.Arity
		}
		if step.Ref != "" {
			w.add("extension."+step.Op, n, step.Ref)
		} else {
			w.add("extension."+step.Op, n)
		}
	}
}

// A postfix program determines a unique tree of opaque references. Check
// that its prefix walk reproduces the stored shape and the entire original
// program. This is an integrity check only. The indicated operands still
// need an independent extraction and the existing live replay.
func (r *reader) reduction() (out extensionir.Reduction, err error) {
	shape := r.require("extension.shape")
	out.Version, out.Source = shape.number("version"), shape.text("shape_sha256")
	if r.err != nil {
		return out, r.err
	}
	if out.Version != 1 || len(r.d.Steps) < 2 || len(r.d.Steps) > 32769 {
		return out, fmt.Errorf("%s: extension.shape requires version 1 and 1..32768 instructions", shape.Pos)
	}
	type node struct {
		instruction extensionir.Instruction
		children    []int
		depth       int
	}
	var tree []node
	var stack []int
	for r.peek() != "" {
		s := r.require(r.peek())
		op := strings.TrimPrefix(s.Op, "extension.")
		n := s.number("n")
		if op == "shape" || n < 0 || n > 4096 || n > len(stack) {
			return out, fmt.Errorf("%s: %s cannot consume %d of %d terms", s.Pos, s.Op, n, len(stack))
		}
		step := extensionir.Instruction{Op: op, Arity: n, Ref: s.text("ref")}
		base := len(stack) - n
		item := node{instruction: step, children: slices.Clone(stack[base:])}
		for _, idx := range item.children {
			item.depth = max(item.depth, tree[idx].depth+1)
		}
		if item.depth > 256 {
			return out, fmt.Errorf("%s: %s exceeds expansion depth 256", s.Pos, s.Op)
		}
		if op == "procedure" && r.peek() != "" {
			return out, fmt.Errorf("%s: extension.procedure must finish the reduction", s.Pos)
		}
		stack = append(stack[:base], len(tree))
		tree = append(tree, item)
		out.Steps = append(out.Steps, step)
	}
	if len(stack) != 1 || tree[stack[0]].instruction.Op != "procedure" {
		return out, fmt.Errorf("%s: extension.shape needs a single procedure result", shape.Pos)
	}
	root := tree[stack[0]]
	for i, kind := range []string{"parameters", "returns", "block"} {
		if tree[root.children[i]].instruction.Op != kind {
			return out, fmt.Errorf("%s: extension.procedure operand %d must be %s", shape.Pos, i+1, kind)
		}
	}
	slots := map[int]string{}
	block := extensionir.Block{Shape: make([]extensionir.Instruction, 0, len(tree))}
	for len(stack) > 0 {
		last := len(stack) - 1
		index := stack[last]
		item := tree[index]
		if ref := item.instruction.Ref; ref != "" && !validID(ref) {
			n, err := strconv.Atoi(ref[1:])
			if err != nil || n < 1 || n > len(slots)+1 || slots[n] != "" && slots[n] != ref {
				return out, fmt.Errorf("%s: extension.%s: unknown or changed capture %s", r.d.Steps[index+1].Pos, item.instruction.Op, ref)
			}
			slots[n] = ref
		}
		stack = stack[:last]
		block.Shape = append(block.Shape, item.instruction)
		for i := len(item.children) - 1; i >= 0; i-- {
			stack = append(stack, item.children[i])
		}
	}
	induced, err := extensionir.InduceReduction(block)
	if err != nil {
		return out, fmt.Errorf("%s: extension.shape: %w", shape.Pos, err)
	}
	if induced.Source != out.Source || !slices.Equal(induced.Steps, out.Steps) {
		return out, fmt.Errorf("%s: extension.shape: stale shape or changed operand order", shape.Pos)
	}
	return out, r.end()
}
