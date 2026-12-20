package ir

// Node keeps concrete types available to visitors. Every node has a
// source location, including instructions in dialect declarations.
type Node interface{ Position() Pos }

func (e *Expr) Position() Pos { return e.Pos }

// Declarations visits the module in source order. Use it directly as a
// range expression when the caller owns the traversal of nested blocks.
func (m *Module) Declarations(yield func(int, Decl) bool) {
	for i, d := range m.Decls {
		if !yield(i, d) {
			return
		}
	}
}

// Walk visits declarations and their instructions in source order.
// Stopping a range loop stops the traversal even inside a nested block.
func (m *Module) Walk(yield func(Node) bool) {
	for _, d := range m.Declarations {
		if !yield(d) {
			return
		}
		if children, ok := d.(interface{ walkChildren(func(Node) bool) bool }); ok && !children.walkChildren(yield) {
			return
		}
	}
}

func (f *Func) walkChildren(yield func(Node) bool) bool { return visitBlock(f.Body, yield) }

func visitBlock(stmts []Stmt, yield func(Node) bool) bool {
	for _, s := range stmts {
		if !yield(s) {
			return false
		}
		switch v := s.(type) {
		case *AssignStmt:
			if !yield(v.Expr) {
				return false
			}
		case *IfStmt:
			if !visitBlock(v.Then, yield) || !visitBlock(v.Else, yield) {
				return false
			}
		case *LoopStmt:
			if !visitBlock(v.Body, yield) {
				return false
			}
		case *ForStmt:
			if !visitBlock(v.Body, yield) {
				return false
			}
		}
	}
	return true
}

func walkStmts(stmts []Stmt, fn func(Stmt)) {
	visitBlock(stmts, func(n Node) bool {
		if s, ok := n.(Stmt); ok {
			fn(s)
		}
		return true
	})
}

func walkExprs(stmts []Stmt, fn func(*Expr)) {
	visitBlock(stmts, func(n Node) bool {
		if e, ok := n.(*Expr); ok {
			fn(e)
		}
		return true
	})
}
