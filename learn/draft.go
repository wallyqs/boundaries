package learn

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

type measuredDraft struct {
	from, block string
}

func (d measuredDraft) origin() string {
	if d.from == "" {
		return "the pinned source projection"
	}
	return "@" + d.from
}

// Registration changes the adapter version. Recheck the selected probe
// alongside the same-signature verified bindings before using any family
// hint. A missing or failed optional check keeps normal model dispatch.
func draftCandidates(ctx context.Context, m *manifest.Manifest, opts Options, c *contract.Contract, next *contract.Symbol) []*contract.Symbol {
	if !opts.consumePrepared || opts.workRun == nil || opts.steeringGuidance != "" || opts.IRInstructions != "" ||
		opts.probePreflight == nil || len(opts.verifiedProbes) == 0 || m.Compiler != nil || next.Signature == "" {
		return nil
	}
	hint := opts.probePreflight.results[fmt.Sprintf("%s:%d", next.Source, next.Line)]
	if !hint.Ready || !hint.PreparedInputs || hint.symbol != next.ID || hint.DraftFamily == "" || len(hint.DraftFamily) > 512 {
		return nil
	}
	verified := map[string]bool{}
	for _, v := range opts.verifiedProbes {
		verified[v.ID] = true
	}
	targets := m.TargetNames()
	var checks []discoveryChoice
	var sources []*contract.Symbol
	for _, s := range c.Symbols {
		if s.ID != next.ID && (!verified[s.ID] || s.Signature != next.Signature || slices.ContainsFunc(targets, func(name string) bool {
			claim := s.Targets[name]
			return claim == nil || claim.Status != contract.Implemented || claim.Binding != "@"+FuncNameFor(s.ID)
		})) {
			continue
		}
		checks = append(checks, discoveryChoice{ID: "draft:" + s.ID, Symbol: s.ID, Source: s.Source, Line: s.Line, Signature: s.Signature, probed: true})
		if s.ID != next.ID {
			sources = append(sources, s)
		}
	}
	if len(checks) < 2 {
		return nil
	}
	results, err := probeResults(ctx, m, opts, c.Oracle.Digest, checks)
	if err != nil {
		opts.diagnostic(next.ID, "Could not check candidate drafts. Using the model. %v", err)
		return nil
	}
	different := func(s *contract.Symbol) bool {
		r := results["draft:"+s.ID]
		return !r.Ready || !r.PreparedInputs || r.DraftFamily != hint.DraftFamily
	}
	if different(next) {
		return nil
	}
	return slices.DeleteFunc(sources, different)
}

// A project can identify structurally equivalent registrations. The key
// supplies no code. Only use IR from this scope's verified checkpoints
// whose probe was inspected against the same pin and support files.
func matchingDraft(sources []*contract.Symbol, b *ir.Bundle, fixtures map[string][]*conformance.Case, task *Task) *measuredDraft {
	for _, s := range sources {
		f := b.Func(FuncNameFor(s.ID))
		if f == nil || !f.Public() || f.Oracle() != s.Source+":"+s.ID || len(f.Attrs) != 1 || len(ir.Callees(f)) != 0 {
			continue
		}
		changes, ok := matchMeasurements(fixtures[f.Name], task.Cases)
		if !ok {
			continue
		}
		if block, ok := specializeDraft(f, task, changes); ok {
			return &measuredDraft{from: f.Name, block: block}
		}
	}
	return nil
}

// Require identical argument rows and successful results, preserving i64
// precision. A changed error must have a one-to-one correspondence with an
// old error. Never derive a branch or a return value from an example.
func matchMeasurements(old, next []*conformance.Case) (map[string]string, bool) {
	if len(old) != len(next) || len(old) < 2 {
		return nil, false
	}
	changes, inverse := map[string]string{}, map[string]string{}
	outcomes := map[string]bool{}
	same := func(a, b any) bool {
		x, err := canonicalJSON(a)
		y, other := canonicalJSON(b)
		return err == nil && other == nil && x == y
	}
	for i, a := range old {
		b := next[i]
		if filepath.Base(a.File) != oracle.ProbeFixturesPrefix+a.Function+".json" || filepath.Base(b.File) != oracle.ProbeFixturesPrefix+b.Function+".json" ||
			!same(a.Args, b.Args) || (a.ExpectedError == nil) != (b.ExpectedError == nil) {
			return nil, false
		}
		if a.ExpectedError == nil {
			if len(a.Expected) == 0 || !same(a.Expected, b.Expected) {
				return nil, false
			}
			value, _ := canonicalJSON(a.Expected)
			outcomes[value] = true
			continue
		}
		x, y := *a.ExpectedError, *b.ExpectedError
		if x == "" || y == "" || changes[x] != "" && changes[x] != y || inverse[y] != "" && inverse[y] != x {
			return nil, false
		}
		changes[x], inverse[y] = y, x
	}
	for x, y := range changes {
		if x == y {
			delete(changes, x)
		}
	}
	return changes, len(outcomes) >= 2
}

// Work on a fresh syntax tree. Substitute only complete literal failures
// or a literal immediately assigned to the failing binding. The formatter
// escapes diagnostics, including quotes or newlines, as IR string data.
func specializeDraft(f *ir.Func, task *Task, changes map[string]string) (string, bool) {
	src := ir.FormatModule(&ir.Module{Name: "draft", Version: "1", Decls: []ir.Decl{f}})
	mod, err := ir.ParseModule("draft.bir", src)
	if err != nil {
		return "", false
	}
	fn := mod.Decls[0].(*ir.Func)
	fn.Name, fn.Comments = task.FuncName, nil
	fn.Attr("oracle").Str = task.SourceRef + ":" + task.SymbolID
	applied := map[string]bool{}
	var visit func([]ir.Stmt)
	visit = func(stmts []ir.Stmt) {
		for i, stmt := range stmts {
			*ir.CommentsOf(stmt) = ir.StmtComments{}
			switch s := stmt.(type) {
			case *ir.IfStmt:
				visit(s.Then)
				visit(s.Else)
			case *ir.ForStmt:
				visit(s.Body)
			case *ir.LoopStmt:
				visit(s.Body)
			case *ir.FailStmt:
				lit := s.Message.Lit
				if s.Message.IsBinding() && i > 0 {
					if a, ok := stmts[i-1].(*ir.AssignStmt); ok && a.Target == s.Message.Binding && a.Expr.Op == "core.literal" {
						lit = a.Expr.Lit
					}
				}
				if lit != nil && lit.Kind == ir.LitString && changes[lit.Str] != "" {
					applied[lit.Str] = true
					lit.Str, lit.Raw = changes[lit.Str], ""
				}
			}
		}
	}
	visit(fn.Body)
	_, body, _ := strings.Cut(ir.FormatModule(mod), "\n")
	return strings.TrimSpace(strings.TrimSuffix(body, "}\n")), len(applied) == len(changes)
}
