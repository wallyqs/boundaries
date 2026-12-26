package backend

import "github.com/wallyqs/boundaries.dev/ir"

// deadStores finds the assignments of a function whose value nothing reads:
// every path from there assigns the binding again or leaves its scope. The
// IR writes initial values and resets that a given path may not need, which
// is harmless, but a target whose compiler reports them should not emit them.
//
// It is the usual backward liveness, iterated over loops. An assignment that
// can be dropped does not count as reading its operands, so a chain of them
// is found at once.
func deadStores(f *ir.Func) map[*ir.AssignStmt]bool {
	l := &liveness{dead: map[*ir.AssignStmt]bool{}}
	l.block(f.Body, live{}, nil, nil)
	return l.dead
}

// live is a set of bindings whose current value may still be read.
type live map[string]bool

func (s live) clone() live {
	out := make(live, len(s))
	for name := range s {
		out[name] = true
	}
	return out
}

func (s live) add(t live) (grew bool) {
	for name := range t {
		if !s[name] {
			s[name], grew = true, true
		}
	}
	return grew
}

func (s live) read(operands ...*ir.Operand) {
	for _, o := range operands {
		if o != nil && o.IsBinding() {
			s[o.Binding] = true
		}
	}
}

type liveness struct{ dead map[*ir.AssignStmt]bool }

// block returns what is live before stmts, given what is live after them and
// where a break or a continue goes. It may modify out.
func (l *liveness) block(stmts []ir.Stmt, out, onBreak, onContinue live) live {
	for i := len(stmts) - 1; i >= 0; i-- {
		switch s := stmts[i].(type) {
		case *ir.AssignStmt:
			// Set on every visit: the last one over a loop sees the final sets.
			l.dead[s] = !out[s.Target]
			delete(out, s.Target)
			if !l.dead[s] || !droppable(s.Expr) {
				out.read(s.Expr.Args...)
			}
		case *ir.IfStmt:
			then := l.block(s.Then, out.clone(), onBreak, onContinue)
			out = l.block(s.Else, out, onBreak, onContinue)
			out.add(then)
			out.read(s.Cond)
		case *ir.LoopStmt:
			head := live{}
			for head.add(l.block(s.Body, head.clone(), out, head)) {
			}
			out = head
		case *ir.ForStmt:
			// The list may be empty, so what is live after is live before.
			head := out.clone()
			for {
				body := l.block(s.Body, head.clone(), out, head)
				delete(body, s.Item)
				delete(body, s.Index)
				if !head.add(body) {
					break
				}
			}
			out = head
			out.read(s.List)
		case *ir.BreakStmt:
			out = onBreak.clone()
		case *ir.ContinueStmt:
			out = onContinue.clone()
		case *ir.ReturnStmt:
			out = live{}
			out.read(s.Value)
		case *ir.FailStmt:
			out = live{}
			out.read(s.Message)
		case *ir.PushStmt:
			out.read(s.List, s.Value)
		case *ir.SetStmt:
			out.read(s.List, s.Index, s.Value)
		}
	}
	return out
}

// droppable reports whether evaluating e can be skipped when its value is not
// needed. Calls may reach a host, throw or not return, and some operations
// trap; an operation not listed here is kept.
func droppable(e *ir.Expr) bool {
	switch e.Op {
	case "core.literal", "core.copy", "core.select", "core.record", "core.field",
		"core.add", "core.sub", "core.mul", "core.neg", "core.min", "core.max", "core.abs",
		"core.bit_and", "core.bit_or", "core.bit_xor",
		"core.eq", "core.ne", "core.lt", "core.lte", "core.gt", "core.gte",
		"core.and", "core.or", "core.not",
		"core.i64_to_f64", "core.decimal", "core.parse_i64", "core.utf8", "core.from_utf8",
		"core.length", "core.concat", "core.slice", "core.contains", "core.starts_with",
		"core.ends_with", "core.index_of", "core.join", "core.trim_space", "core.trim_ascii",
		"core.ascii_lower", "core.ascii_upper",
		"core.list", "core.some", "core.none", "core.is_some", "core.is_none", "core.unwrap_or":
		return true
	}
	return false
}
