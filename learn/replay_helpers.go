package learn

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Earlier responses sometimes solved one decision better than the overall
// best response. Only reuse a closed private helper with the same source,
// logical name and signature. A response is never run as a shell command.
type helperAlternative struct {
	index  int
	fn     *ir.Func
	merged bool
}

func helperKey(f *ir.Func, task *Task) string {
	if f.Public() || f.Oracle() != task.SourceRef+":"+task.SymbolID || len(f.Targets()) != 0 {
		return ""
	}
	name := strings.TrimPrefix(f.Name, task.FuncName+"_")
	var params []string
	for _, param := range f.Params {
		params = append(params, param.Type.String())
	}
	return fmt.Sprintf("%s(%s) -> %s%s", name, strings.Join(params, ","), f.Ret, throwsText(f.Throws))
}

func closedHelper(f *ir.Func) bool {
	mod := ir.Module{Decls: []ir.Decl{f}}
	for node := range mod.Walk {
		switch v := node.(type) {
		case *ir.ForStmt, *ir.LoopStmt:
			return false
		case *ir.Expr:
			if v.Op == "core.call" {
				return false
			}
		}
	}
	return true
}

func (h *draftHistory) recordedBlock(text string) (string, bool) {
	const field = "[[ ## ir ## ]]"
	if payload, ok := strings.CutPrefix(strings.TrimSpace(text), field); ok {
		text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(payload), "[[ ## completed ## ]]"))
	}
	return h.replyBlock(text)
}

// Reconsider a saved response only as untrusted input to the checker.
func (h *draftHistory) responses(yield func(string) bool) {
	for n := 1; n <= 4; n++ {
		file := filepath.Join(h.dir, fmt.Sprintf("attempt-%d-response.md", n))
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if block, ok := h.recordedBlock(string(data)); ok && !yield(block) {
			return
		}
	}
}

func (h *draftHistory) alternatives(base *ir.Module, t *Task) []helperAlternative {
	keys := map[string]int{}
	seen := map[string]bool{}
	for i, decl := range base.Decls {
		if f, ok := decl.(*ir.Func); ok {
			key := helperKey(f, t)
			if key == "" {
				continue
			}
			if _, found := keys[key]; found {
				keys[key] = -1
			} else {
				keys[key] = i
			}
			seen[draftDeclarations([]ir.Decl{f})] = true
		}
	}
	var result []helperAlternative
	for block := range h.responses {
		old, err := parseDraft(block)
		if err != nil {
			continue
		}
		for _, decl := range old.Decls {
			f, ok := decl.(*ir.Func)
			if !ok {
				continue
			}
			i, ok := keys[helperKey(f, t)]
			if !ok || i < 0 || !closedHelper(f) {
				continue
			}
			f.Name = base.Decls[i].(*ir.Func).Name
			text := draftDeclarations([]ir.Decl{f})
			if seen[text] {
				continue
			}
			seen[text] = true
			result = append(result, helperAlternative{index: i, fn: f})
		}
	}
	changes := append(mergeLookups(base, result), result...)
	return changes[:min(len(changes), 6)]
}

// Compare the identities of the failures on every backend. A better
// aggregate score cannot compensate for regressing a passing case.
func (e *replayEvidence) improves(old *replayEvidence) bool {
	if len(e.order) >= len(old.order) {
		return false
	}
	for label, f := range e.failures {
		prev := old.failures[label]
		if prev == nil {
			return false
		}
		for _, target := range f.targets {
			if !slices.Contains(prev.targets, target) {
				return false
			}
		}
	}
	return true
}

// Use a fresh project root and the built-in backends. Only the measured
// inputs of the selected function are needed to compare private helpers.
// Publication still runs the normal learner against the full project.
func scoreHelpers(ctx context.Context, m *manifest.Manifest, t *Task, original string, mod *ir.Module) (*ir.Bundle, *replayEvidence, error) {
	candidate, err := splice(original, draftDeclarations(mod.Decls), t)
	if err != nil {
		return nil, nil, err
	}
	b, _, err := ir.LoadSource(m.Path(m.IR.Root), []byte(candidate), ir.CheckOptions{KnownTargets: m.TargetNames()})
	if err != nil {
		return nil, nil, err
	}
	if m.Compiler != nil || len(b.Hosts) != 0 || len(b.Modules) != 1 || b.Funcs[t.FuncName] == nil || !b.Funcs[t.FuncName].Public() {
		return nil, nil, fmt.Errorf("helper replay requires a standalone, host-free module")
	}
	if problems, _ := conformance.Validate(t.Cases, b); len(problems) > 0 {
		return nil, nil, fmt.Errorf("%s", problems[0])
	}
	root, err := os.MkdirTemp("", "boundaries-replay-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(root)
	stage := *m
	stage.SetRoot(root)
	stage.IR.Conformance = "fixtures"
	rows := make([]*conformance.Case, len(t.Cases))
	for i, c := range t.Cases {
		row := *c
		row.File, row.Index = "trial.json", i
		rows[i] = &row
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return nil, nil, err
	}
	if err = writeAdapterFile(stage.Path("fixtures/trial.json"), raw, 0600); err != nil {
		return nil, nil, err
	}
	for _, target := range stage.Targets {
		if !filepath.IsLocal(target.Package) {
			return nil, nil, fmt.Errorf("non-local target path")
		}
	}
	if err = compileLearnedModule(ctx, &stage, b, nil); err != nil {
		return nil, nil, err
	}
	e := newReplayEvidence(&Task{Cases: rows})
	for _, target := range stage.TargetNames() {
		result, output, err := conformance.RunContext(ctx, &stage, target)
		if err != nil {
			return nil, nil, err
		}
		count := e.add(target, conformance.FailureLines(output, len(rows)+1))
		if result.Skipped != 0 || count != result.Failed+result.Errors || count+result.Passed != len(rows) {
			return nil, nil, fmt.Errorf("incomplete %s comparison", target)
		}
	}
	// Restore the public fixture names for diagnostics and comparison.
	failures := make(map[string]*replayFailure, len(e.order))
	for i, label := range e.order {
		f := e.failures[label]
		f.row = t.Cases[f.row.Index]
		e.order[i] = f.row.Label()
		failures[e.order[i]] = f
	}
	e.failures = failures
	return b, e, nil
}

func (h *draftHistory) comparisonKey(changes []helperAlternative) string {
	hash := sha256.New()
	fmt.Fprintf(hash, "private-helpers-v1\n%s\n%s\n", h.key, h.best.Block)
	for _, c := range changes {
		fmt.Fprintf(hash, "%d\n%s\n", c.index, draftDeclarations([]ir.Decl{c.fn}))
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

// A local worker can try the saved responses without a provider. Only
// submit an improvement to the regular extraction path if every measured
// case passed in isolation. Unsuccessful trials leave the project alone.
func tryPriorHelpers(ctx context.Context, m *manifest.Manifest, opts Options, ids []string) (bool, error) {
	if !opts.NoModel || opts.discoveryPlan == nil || !opts.discoveryPlan.Declared || opts.workRun == nil || m.Compiler != nil || opts.DryRun || len(opts.Targets) > 0 {
		return false, nil
	}
	b, _, err := gate.LoadIR(m, false)
	if err != nil || len(b.Hosts) != 0 || len(b.Modules) != 1 {
		return false, err
	}
	opts.Symbols = nil
	for _, g := range opts.discoveryPlan.Milestones {
		for _, row := range g.Behaviors {
			if row.Status == "ready" && slices.Contains(ids, row.Symbol) {
				file := m.Path(filepath.Join(".boundaries", "learn", FuncNameFor(row.Symbol), replayDraftPath))
				if info, err := os.Lstat(file); err == nil && info.Mode().IsRegular() {
					opts.Symbols = append(opts.Symbols, row.Symbol)
				}
			}
		}
	}
	if len(opts.Symbols) == 0 {
		return false, nil
	}
	tasks, _, err := Plan(m, b, opts)
	if err != nil {
		return false, err
	}
	path := m.Path(m.IR.Root)
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	original := string(raw)
	for _, t := range tasks {
		h := newDraftHistory(m, opts, t, original, m.Path(filepath.Join(".boundaries", "learn", t.FuncName)))
		if h == nil || h.best == nil {
			continue
		}
		block, err := h.tryHelpers(ctx, m, opts, t, original)
		if err != nil {
			return false, err
		}
		if block != "" {
			opts.localReplay = &helperReplay{symbol: t.SymbolID, inputs: h.key, block: block}
			err := Expand(ctx, m, opts, 1)
			return err == nil, err
		}
	}
	return false, ctx.Err()
}

// Attempt files rotate every round. A recorded checker rejection can
// outlive them. Only replay the assistant's IR for the very same draft.
// No request text, partial capture or tool output becomes a candidate.
func (h *draftHistory) savedPatches(m *manifest.Manifest, opts Options, t *Task) iter.Seq[string] {
	return func(yield func(string) bool) {
		seen := map[string]bool{}
		for block := range h.responses {
			if strings.HasPrefix(block, "// patch\n") && !seen[block] {
				seen[block] = true
				if !yield(block) {
					return
				}
			}
		}
		if opts.trace == nil || opts.trace.mode != "all" && opts.trace.mode != "errors" {
			return
		}
		runs, _ := ReadTraceRuns(m)
		entry := ""
		if mod, err := parseDraft(h.best.Block); err == nil {
			for _, d := range mod.Decls {
				if f, ok := d.(*ir.Func); ok && f.Public() && f.Name == t.FuncName {
					entry = strings.TrimSpace(draftDeclarations([]ir.Decl{f}))
				}
			}
		}
		budget := 4
		for _, run := range runs[:min(3, len(runs))] {
			page, err := ReadTracePage(m, run.ID, 0, nil)
			if err != nil || page == nil {
				continue
			}
			for _, call := range page.Calls {
				if call.Stage != "ir" || call.Symbol != t.SymbolID || call.Parse != "ok" || call.Validation != "error" ||
					(!strings.HasPrefix(call.Error, "The checker rejected the IR:") && !strings.HasPrefix(call.Error, "The patch was rejected:")) || call.ResponseFile == "" || call.RequestFile == "" {
					continue
				}
				if budget == 0 {
					return
				}
				budget--
				response, err := call.ReadPayload(m, "response")
				if err != nil || len(response) != 1 || response[0].Label != "assistant" {
					continue
				}
				block, ok := h.recordedBlock(response[0].Text)
				expected := strings.TrimSpace(h.best.Block)
				switch {
				case strings.HasPrefix(block, "// patch\n"):
				case strings.HasPrefix(block, "// edit @"+t.FuncName+"\n") && entry != "" && strings.HasPrefix(call.Error, "The patch was rejected:"):
					expected = entry
				default:
					continue
				}
				if !ok || seen[block] {
					continue
				}
				request, err := call.ReadPayload(m, "request")
				if err != nil {
					continue
				}
				for _, message := range request {
					if message.Label != "assistant" {
						continue
					}
					base, ok := extractBlock(message.Text)
					if ok && base == expected {
						seen[block] = true
						if !yield(block) {
							return
						}
						break
					}
				}
			}
		}
	}
}

// A new checker-guided repair can make an earlier patch executable. Try
// only explicit, previously invalid patches in a live repair session with
// freshly reproduced evidence. No model budget or installation is needed
// to score the repair. A perfect score still requires the full gate.
func (h *draftHistory) recoverPatch(ctx context.Context, m *manifest.Manifest, opts Options, t *Task, original string) (string, error) {
	if h == nil || h.best == nil || h.evidence == nil || opts.NoModel || m.Compiler != nil {
		return "", nil
	}
	path := m.Path(m.IR.Root)
	checks := ir.CheckOptions{KnownTargets: m.TargetNames()}
	for reply := range h.savedPatches(m, opts, t) {
		resume := *h
		resume.editScope = t.FuncName
		patch, err := resume.apply(reply)
		if err != nil {
			continue
		}
		src, err := splice(original, patch, t)
		if err != nil {
			continue
		}
		b, diags, err := ir.LoadSource(path, []byte(src), checks)
		detail := "the scoped body edits"
		if err != nil {
			var fixed string
			fixed, detail = repairRejectedDraft(original, t, b, diags)
			if fixed == "" {
				continue
			}
			b, _, err = ir.LoadSource(path, []byte(fixed), checks)
		} else if !strings.HasPrefix(reply, "// edit @") {
			continue
		}
		if err != nil || len(b.Root.Decls) <= h.originalDecls {
			continue
		}
		mod := &ir.Module{Decls: b.Root.Decls[h.originalDecls:]}
		opts.reportStep("repair", t.SymbolID, 0, 0, "Rechecking a saved patch for @%s after applying %s", t.FuncName, detail)
		trial, stop := context.WithTimeout(ctx, 45*time.Second)
		defer stop()
		candidate, next, err := scoreHelpers(trial, m, t, original, mod)
		if err != nil {
			opts.diagnostic(t.SymbolID, "Saved patch could not be replayed: %s", clipTraceText(singleLine(err.Error()), 240))
			return "", ctx.Err()
		}
		if len(next.order) == 0 {
			return draftDeclarations(mod.Decls), nil
		}
		if len(next.order) < h.best.Failed {
			h.remember(opts, t, candidate.Root, next, next.render())
		} else {
			opts.reportStep("repair", t.SymbolID, 0, 0, "Saved patch still failed %d fixtures. Keeping the best draft", len(next.order))
		}
		break
	}
	return "", ctx.Err()
}

// Only populated in memory after a complete private replay. The extraction
// path rechecks the pin, the refreshed inventory and the input digest.
type helperReplay struct {
	symbol, inputs, block string
}

// Compare at most six alternatives before resuming and after a failed
// model round. Neither comparison spends an additional request.
func (h *draftHistory) tryHelpers(ctx context.Context, m *manifest.Manifest, opts Options, t *Task, original string) (string, error) {
	if h == nil || h.best == nil || m.Compiler != nil || len(opts.Targets) > 0 && !slices.Equal(opts.Targets, m.TargetNames()) {
		return "", nil
	}
	base, err := parseDraft(h.best.Block)
	if err != nil {
		return "", nil
	}
	changes := h.alternatives(base, t)
	key := h.comparisonKey(changes)
	if h.best.Compared == key {
		if h.compared != key {
			opts.reportStep("repair", t.SymbolID, 0, 0, "Already checked these private helpers for @%s. Keeping the best draft", t.FuncName)
		}
		h.compared = key
		changes = nil
	}
	if len(changes) == 0 {
		// Reconstruct the failure groups from the real runners when a
		// large draft resumes. Never pick a patch from stored text alone.
		if opts.NoModel || h.evidence != nil || opts.contextBytes() == 0 || len(h.best.Block) < opts.contextBytes()/2 {
			return "", nil
		}
		opts.reportStep("repair", t.SymbolID, 0, 0, "Replaying @%s to locate the remaining failures", t.FuncName)
	} else {
		opts.reportStep("repair", t.SymbolID, 0, 0, "Checking %d private helper alternatives for @%s in isolated packages", len(changes), t.FuncName)
	}
	trial, stop := context.WithTimeout(ctx, 45*time.Second)
	defer stop()
	_, prior, err := scoreHelpers(trial, m, t, original, base)
	if err != nil || len(prior.order) != h.best.Failed {
		opts.diagnostic(t.SymbolID, "Skipping helper alternatives because the previous score could not be reproduced.")
		return "", nil
	}
	h.evidence = prior
	if len(changes) == 0 {
		return "", nil
	}
	complete := true
	initial := h.best
	for _, change := range changes {
		if trial.Err() != nil {
			return "", ctx.Err()
		}
		prev := base.Decls[change.index]
		base.Decls[change.index] = change.fn
		candidate, next, err := scoreHelpers(trial, m, t, original, base)
		if err != nil || !next.improves(prior) {
			complete = complete && err == nil
			base.Decls[change.index] = prev
			continue
		}
		action := "Reused @" + change.fn.Name + " from a prior draft"
		if change.merged {
			action = "Combined compatible branches from earlier drafts of @" + change.fn.Name
		}
		opts.reportStep("repair", t.SymbolID, 0, 0, "%s. %d fewer failures for @%s with no regressions", action, len(prior.order)-len(next.order), t.FuncName)
		if len(next.order) == 0 {
			return draftDeclarations(base.Decls), nil
		}
		h.remember(opts, t, candidate.Root, next, next.render())
		prior = next
	}
	if complete && h.best == initial && trial.Err() == nil {
		h.best.Compared, h.compared = key, key
		h.best.Feedback = prior.render()
		h.save(opts, t)
	}
	return "", ctx.Err()
}
