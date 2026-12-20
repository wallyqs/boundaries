package synthesis

import (
	"go/ast"
	"go/token"
)

// ActionObservation records a few syntactic obstacles to a short,
// reproducible process check. These are hints for the next inspection.
// A select can have a deadline and a call can be on an untaken branch.
// Absence of a signal is never proof that an action is safe or bounded.
type ActionObservation struct {
	Action     ActionHelper `json:"action"`
	Conditions int          `json:"conditions,omitempty"`
	Signals    int          `json:"signal_line,omitempty"`
	Files      int          `json:"file_line,omitempty"`
	Process    int          `json:"process_line,omitempty"`
	Loop       int          `json:"loop_line,omitempty"`
	Receive    int          `json:"receive_line,omitempty"`
}

// Record only the first location for each test concern, never paths,
// argument values or a callback supplied to the application.
func (o *ActionObservation) inspect(n ast.Node, links lexicalLinks, set *token.FileSet) {
	var dst *int
	switch x := n.(type) {
	case *ast.IfStmt, *ast.CaseClause:
		o.Conditions++
	case *ast.ForStmt:
		if x.Cond == nil {
			dst = &o.Loop
		}
	case *ast.RangeStmt:
		// The result of a call may be a finite collection or a live channel.
		if _, ok := x.X.(*ast.CallExpr); ok {
			dst = &o.Loop
		}
	case *ast.UnaryExpr:
		if x.Op == token.ARROW {
			dst = &o.Receive
		}
	case *ast.CallExpr:
		_, api, _ := links.call(x.Fun)
		switch api {
		case "time.NewTicker", "time.Tick":
			dst = &o.Loop
		case "os/signal.Notify", "os/signal.NotifyContext":
			dst = &o.Signals
		case "os.Open", "os.OpenFile", "os.ReadFile", "os.WriteFile", "os.Create", "os.CreateTemp", "os.Remove", "os.RemoveAll", "os.Rename":
			dst = &o.Files
		case "os/exec.Command", "os/exec.CommandContext", "os.StartProcess":
			dst = &o.Process
		}
	}
	if dst != nil && *dst == 0 {
		*dst = set.PositionFor(n.Pos(), false).Line
	}
}
