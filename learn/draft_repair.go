package learn

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/ir"
)

// Only a rejected model draft can be repaired. The checker supplies the
// exact first unreachable statement in each block. Leave the original
// module, imported declarations, the grammar and the gate untouched.
func repairRejectedDraft(original string, task *Task, b *ir.Bundle, diags []ir.Diag) (string, string) {
	if b == nil || b.Root == nil {
		return "", ""
	}
	fixes := blockFixes{unreachable: map[ir.Pos]bool{}, redeclared: map[ir.Pos]bool{}, shared: map[draftShare]bool{}}
	rename := false
	throws := map[string]bool{}
	for _, d := range diags {
		if d.Severity != "error" || d.Pos.File != b.Root.Pos.File {
			continue
		}
		switch {
		case d.Msg == "unreachable statement":
			fixes.unreachable[d.Pos] = true
		case strings.Contains(d.Msg, " is already declared at line ") && strings.Contains(d.Msg, "use '=' to mutate it"):
			fixes.redeclared[d.Pos] = true
		case strings.HasSuffix(d.Msg, ": binding names are snake_case"):
			rename = true
		default:
			if match := sharedDraftList.FindStringSubmatch(d.Msg); match != nil {
				line, _ := strconv.Atoi(match[2])
				fixes.shared[draftShare{line, match[1]}] = true
			}
			if match := missingThrows.FindStringSubmatch(d.Msg); match != nil {
				throws[match[1]] = true
			}
		}
	}
	if !rename && len(fixes.unreachable)+len(fixes.redeclared)+len(fixes.shared)+len(throws) == 0 {
		return "", ""
	}
	originalModule, err := ir.ParseModule("original.bir", original)
	if err != nil {
		return "", ""
	}
	saved := map[string]bool{}
	for _, decl := range originalModule.Decls {
		if f, ok := decl.(*ir.Func); ok {
			saved[f.Name] = true
		}
	}
	renamed, propagated := 0, 0
	for _, decl := range b.Root.Decls {
		f, ok := decl.(*ir.Func)
		if !ok || saved[f.Name] && (task.repair == nil || task.FuncName != f.Name) {
			continue
		}
		if len(fixes.shared) > 0 {
			fixes.reserved = map[string]bool{}
			for _, r := range draftBindings(f) {
				fixes.reserved[*r] = true
			}
		}
		if len(fixes.unreachable)+len(fixes.redeclared)+len(fixes.shared) > 0 {
			fixes.apply(&f.Body)
		}
		if rename {
			renamed += renameDraftBindings(f)
		}
		if throws[f.Name] && !saved[f.Name] && !f.Public() && !f.Throws {
			f.Throws = true
			propagated++
		}
	}
	if renamed+fixes.removed+fixes.mutations+fixes.copies+propagated == 0 {
		return "", ""
	}
	var edits []string
	if renamed > 0 {
		edits = append(edits, fmt.Sprintf("%d binding renames", renamed))
	}
	if fixes.removed > 0 {
		edits = append(edits, fmt.Sprintf("%d unreachable statements removed", fixes.removed))
	}
	if fixes.mutations > 0 {
		edits = append(edits, fmt.Sprintf("%d repeated declarations changed to assignments", fixes.mutations))
	}
	if fixes.copies > 0 {
		edits = append(edits, fmt.Sprintf("core.copy at %d list sharing site(s)", fixes.copies))
	}
	if propagated > 0 {
		edits = append(edits, fmt.Sprintf("%d private helpers propagating errors", propagated))
	}
	return ir.FormatModule(b.Root), strings.Join(edits, ", ")
}

var sharedDraftList = regexp.MustCompile(`^%(\w+) was passed, stored or returned at line (\d+) and may be aliased;`)

type draftShare struct {
	line int
	name string
}

type blockFixes struct {
	unreachable, redeclared    map[ir.Pos]bool
	shared                     map[draftShare]bool
	reserved                   map[string]bool
	removed, mutations, copies int
}

// Preserve the value at the sharing site. Copying at each rejected push
// instead can turn an otherwise linear loop into a quadratic one. Only use
// the checker's exact operand and line. It will recheck the result.
func (f *blockFixes) snapshots(s ir.Stmt) []ir.Stmt {
	if len(f.shared) == 0 {
		return nil
	}
	var args []*ir.Operand
	switch v := s.(type) {
	case *ir.AssignStmt:
		args = v.Expr.Args
	case *ir.ReturnStmt:
		args = []*ir.Operand{v.Value}
	case *ir.SetStmt:
		args = []*ir.Operand{v.Value}
	case *ir.PushStmt:
		args = []*ir.Operand{v.Value}
	}
	var copies []ir.Stmt
	for _, arg := range args {
		if arg == nil || !f.shared[draftShare{arg.Pos.Line, arg.Binding}] || arg.Type == nil || arg.Type.Kind != ir.KindList {
			continue
		}
		name := arg.Binding + "_snapshot"
		for i := 2; f.reserved[name]; i++ {
			name = fmt.Sprintf("%s_snapshot_%d", arg.Binding, i)
		}
		f.reserved[name] = true
		source := &ir.Operand{Binding: arg.Binding}
		copies = append(copies, &ir.AssignStmt{Declare: true, Target: name, Expr: &ir.Expr{Op: "core.copy", Args: []*ir.Operand{source}}})
		arg.Binding = name
		f.copies++
	}
	return copies
}

func (f *blockFixes) apply(body *[]ir.Stmt) {
	// A second declaration in this exact block cannot introduce a nested
	// variable. Do not infer mutations of an outer local or parameter.
	declared := map[string]bool{}
	out := make([]ir.Stmt, 0, len(*body))
	for i, s := range *body {
		if f.unreachable[s.Position()] {
			f.removed += len(*body) - i
			break
		}
		out = append(out, f.snapshots(s)...)
		out = append(out, s)
		switch v := s.(type) {
		case *ir.AssignStmt:
			if v.Declare && f.redeclared[v.Pos] && declared[v.Target] {
				v.Declare = false
				f.mutations++
			} else if v.Declare && !f.redeclared[v.Pos] {
				declared[v.Target] = true
			}
		case *ir.IfStmt:
			f.apply(&v.Then)
			f.apply(&v.Else)
		case *ir.LoopStmt:
			f.apply(&v.Body)
		case *ir.ForStmt:
			f.apply(&v.Body)
		}
	}
	*body = out
}

// Include unbound references when reserving names. An error should never
// silently turn into a reference to a different value.
func draftBindings(f *ir.Func) []*string {
	var refs []*string
	operands := func(args ...*ir.Operand) {
		for _, o := range args {
			if o != nil && o.IsBinding() {
				refs = append(refs, &o.Binding)
			}
		}
	}
	for _, p := range f.Params {
		refs = append(refs, &p.Name)
	}
	module := ir.Module{Decls: []ir.Decl{f}}
	for node := range module.Walk {
		switch v := node.(type) {
		case *ir.AssignStmt:
			refs = append(refs, &v.Target)
		case *ir.Expr:
			operands(v.Args...)
		case *ir.IfStmt:
			operands(v.Cond)
		case *ir.ForStmt:
			refs = append(refs, &v.Item, &v.Index)
			operands(v.List)
		case *ir.ReturnStmt:
			operands(v.Value)
		case *ir.FailStmt:
			operands(v.Message)
		case *ir.PushStmt:
			operands(v.List, v.Value)
		case *ir.SetStmt:
			operands(v.List, v.Index, v.Value)
		}
	}
	return refs
}

// Rename references as well as definitions. Never rewrite literal text.
func renameDraftBindings(f *ir.Func) int {
	refs := draftBindings(f)
	reserved := map[string]bool{}
	for _, r := range refs {
		reserved[*r] = true
	}
	renamed := map[string]string{}
	for _, r := range refs {
		if *r == "" || *r == strings.ToLower(*r) {
			continue
		}
		name := renamed[*r]
		if name == "" {
			base := FuncNameFor(*r)
			name = base
			for i := 2; reserved[name]; i++ {
				name = fmt.Sprintf("%s_%d", base, i)
			}
			reserved[name] = true
			renamed[*r] = name
		}
		*r = name
	}
	return len(renamed)
}

// These patterns recognize entire model-output lines. Parsing and checking
// still decide whether each literal and operation is legal at that position.
const (
	draftLiteral    = `(?:true|false|-?[0-9]+(?:\.[0-9]+)?|"(?:[^"\\\r\n]|\\.)*")`
	draftOperand    = `(?:%\w+|` + draftLiteral + `)`
	draftTarget     = `(?m)^([ \t]*(?:(?:core\.if[ \t]+(?:%\w+|true|false)|\}[ \t]*else)[ \t]*\{[ \t]*)?%\w+[ \t]*`
	draftEnd        = `([ \t]*(?:\}[ \t]*)?(?://[^\n]*)?\r?)$`
	draftComparison = `core\.(?:eq|ne|lt|lte|gt|gte)[ \t]*\([ \t]*` + draftOperand + `[ \t]*,[ \t]*` + draftOperand + `[ \t]*\)`
	draftCondition  = `(` + draftComparison + `|%\w+|true|false)`
)

// A single nested expression, in an assignment with no other operands,
// is evaluated exactly once at the same point. Calls with named callees,
// conditional contexts and partial lines are deliberately excluded.
var nestedOperand = regexp.MustCompile(`(?m)^([ \t]*)(%\w+[ \t]*:?=[ \t]*core\.\w+[ \t]*\()[ \t]*(core\.\w+[ \t]*\([ \t]*` + draftOperand + `(?:[ \t]*,[ \t]*` + draftOperand + `)*[ \t]*\))[ \t]*(\)[ \t]*(?://[^\n]*)?\r?)$`)

func liftNestedOperand(src string) string {
	n := 0
	return nestedOperand.ReplaceAllStringFunc(src, func(line string) string {
		fields := nestedOperand.FindStringSubmatch(line)
		var local string
		for {
			n++
			local = fmt.Sprintf("%%operand_%d", n)
			if !strings.Contains(src, local) {
				break
			}
		}
		return fields[1] + local + " := " + fields[3] + "\n" + fields[1] + fields[2] + local + fields[4]
	})
}

var inlineComparison = regexp.MustCompile(`(?m)^([ \t]*)(%\w+[ \t]*:?=[ \t]*core\.(?:and|or)[ \t]*\()[ \t]*` + draftCondition + `[ \t]*,[ \t]*` + draftCondition + `[ \t]*(\)[ \t]*(?://[^\n]*)?\r?)$`)
var missingThrows = regexp.MustCompile(`^@\w+ throws, so @(\w+) must declare throws$`)

// Lift only scalar comparisons on a complete and/or assignment. They have no
// effects. Never hoist a call, a partial expression or a branch condition.
func liftDraftComparisons(src string) string {
	n := 0
	return inlineComparison.ReplaceAllStringFunc(src, func(line string) string {
		fields := inlineComparison.FindStringSubmatch(line)
		var result strings.Builder
		for _, i := range []int{3, 4} {
			if !strings.HasPrefix(fields[i], "core.") {
				continue
			}
			var name string
			for {
				n++
				name = fmt.Sprintf("%%comparison_%d", n)
				if !strings.Contains(src, name) {
					break
				}
			}
			fmt.Fprintf(&result, "%s%s := %s\n", fields[1], name, fields[i])
			fields[i] = name
		}
		if result.Len() == 0 {
			return line
		}
		return result.String() + fields[1] + fields[2] + fields[3] + ", " + fields[4] + fields[5]
	})
}
