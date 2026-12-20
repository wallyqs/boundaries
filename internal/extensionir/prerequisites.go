package extensionir

import (
	"errors"
	"go/ast"
	"go/types"
	"slices"
)

// UnresolvedCall identifies a concrete cause of a projection failure. An
// operation shared through a helper can block many distinct entry points.
// Keep the actual typed call site, even if it is not a direct host use.
type UnresolvedCall struct {
	API                string `json:"api"`
	Signature          string `json:"signature"`
	Procedure          string `json:"procedure"`
	Declaration        int    `json:"declaration,omitempty"`
	EnclosingSignature string `json:"enclosing_signature,omitempty"`
	File               string `json:"file"`
	Line               int    `json:"line"`
	Column             int    `json:"column"`
}

// BlockedCall takes evidence from the checked declaration, never from
// parsing a diagnostic. Ignore method values and uncertain dispatch.
func (p *ProgramIndex) BlockedCall(err error) *UnresolvedCall {
	var gap *PrimitiveGap
	if !errors.As(err, &gap) || gap == nil || p == nil || !gap.at.IsValid() {
		return nil
	}
	fn := p.Functions[gap.Procedure]
	if fn == nil || fn.Body == nil {
		return nil
	}
	var site *UnresolvedCall
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if n == nil || site != nil || gap.at < n.Pos() || gap.at >= n.End() {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || ast.Unparen(call.Fun).Pos() != gap.at {
			return true
		}
		target := p.target(call.Fun)
		at := p.position(ast.Unparen(call.Fun))
		if target != nil && qualified(target) == gap.API && at == gap.location {
			site = &UnresolvedCall{API: gap.API, Signature: CanonicalSignature(target),
				Procedure: gap.Procedure, File: at.Filename, Line: at.Line, Column: at.Column}
			if enclosing, ok := p.Info.Defs[fn.Name].(*types.Func); ok && Symbol(enclosing) == gap.Procedure {
				site.Declaration = p.position(fn).Line
				site.EnclosingSignature = CanonicalSignature(enclosing)
			}
		}
		return true
	})
	return site
}

// TerminalWitnesses predicts the static names a terminal-only projection
// can offer the shell audit. A method on a synthesized receiver has no
// stable selector. It cannot stand in for a named sink. The audit still
// checks the emitted Go independently, including site reachability.
func (p Proof) TerminalWitnesses(d Dialect) map[string][]string {
	if !p.LocalOutput() {
		return nil
	}
	out := make(map[string][]string)
	for _, use := range p.Uses {
		if use.Effect == "" {
			continue
		}
		calls := out[use.Effect]
		op := d.Calls[use.Operation]
		if !op.Method && validSymbol(op.Target) && op.Effect == use.Effect && !slices.Contains(calls, op.Target) {
			calls = append(calls, op.Target)
		}
		out[use.Effect] = calls
	}
	for _, names := range out {
		slices.Sort(names)
	}
	return out
}
