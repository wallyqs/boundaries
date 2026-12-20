package learn

import (
	"context"
	"fmt"
	"os"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// checkProjectionBatch is only used inside a private acquisition stage.
// A row projection is a closed, source-checked expression with no calls to
// another draft. Checking the union avoids building a separate executable
// for each predicate. Returning nil, nil selects normal per-member checks
// (and their diagnostics and failure isolation) on the unchanged module.
func checkProjectionBatch(ctx context.Context, m *manifest.Manifest, opts Options, b *ir.Bundle, tasks []*Task, rules string) ([]*Result, error) {
	q := opts.synthesisQueue
	if q == nil || q.parent == nil || q.preflight == nil || q.memo != nil || !opts.NoModel || opts.DryRun ||
		m.Compiler != nil || len(tasks) < 2 || len(tasks) > extensionir.DecisionLimit {
		return nil, nil
	}
	root := m.Path(m.IR.Root)
	original, err := os.ReadFile(root)
	if err != nil {
		return nil, err
	}
	candidate := string(original)
	drafts := make([]*measuredDraft, len(tasks))
	for i, t := range tasks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p := q.pathProjection(t.SymbolID)
		if p == nil || t.repair != nil || t.SymbolID != opts.Symbols[i] {
			return nil, nil
		}
		drafts[i], err = rowDraft(*p, t)
		if err != nil {
			return nil, nil
		}
		candidate, err = spliceProjected(candidate, drafts[i].block, t, q)
		if err != nil {
			return nil, nil
		}
	}

	results := make([]*Result, len(tasks))
	for i, t := range tasks {
		t.draft, t.conditional = drafts[i], true
		res, dir, err := prepareTranscript(m, t, taskInstructions(m, b, rules, t, opts).text)
		if err != nil {
			return nil, err
		}
		if err := recordDraft(dir, t.draft); err != nil {
			return nil, err
		}
		results[i] = res
	}
	opts.report("ir", "Checking %d measured projections together", len(tasks))
	feedback, err := evaluateCandidate(ctx, m, opts, tasks, 0, string(original), candidate, root)
	if err != nil {
		return nil, err
	}
	if feedback != "" {
		opts.report("ir", "Checking projections individually after a grouped check failed: %s", clipTraceText(feedback, 256))
		return nil, nil
	}
	for _, r := range results {
		r.OK = true
		fmt.Fprintf(opts.Out, "ok: @%s replays %d fixture(s) on every target using %s. Transcript %s\n", r.Task.FuncName, len(r.Task.Cases), r.Task.draft.origin(), r.Transcript)
	}
	return results, nil
}
