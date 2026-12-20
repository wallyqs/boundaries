package learn

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const replayDraftPath = "best-replay.json"

// A failing draft is only conversation context. Never load it as the
// project's IR or promote it from a saved score. Every model reply goes
// through the normal parser, checker, compiler and fresh fixture replays.
type replayDraft struct {
	Inputs   string `json:"inputs"`
	Block    string `json:"block"`
	Feedback string `json:"feedback"`
	Failed   int    `json:"failed"`
	Compared string `json:"compared_helpers,omitempty"`
	Cursor   int    `json:"repair_cursor,omitempty"`
	Guards   []int  `json:"guard_cases,omitempty"`
}

type draftHistory struct {
	dir, key      string
	originalDecls int
	best          *replayDraft
	improved      bool
	evidence      *replayEvidence
	rotated       bool
	compared      string
	editScope     string
	lastDelta     string
	followup      string
}

func newDraftHistory(m *manifest.Manifest, opts Options, t *Task, original, dir string) *draftHistory {
	if opts.workRun == nil || opts.discoveryPlan == nil || !opts.discoveryPlan.Declared || opts.synthesisQueue != nil || t.repair != nil || t.draft != nil || t.conditional || opts.DryRun {
		return nil
	}
	return opts.discoveryPlan.draftHistory(m, t, original, dir, opts.Targets)
}

func (p *DiscoveryPlan) draftHistory(m *manifest.Manifest, t *Task, original, dir string, targets []string) *draftHistory {
	mod, err := ir.ParseModule("original.bir", original)
	if err != nil {
		return nil
	}
	if len(targets) == 0 {
		targets = m.TargetNames()
	}
	key := func(source string) string {
		hash := sha256.New()
		if err := json.NewEncoder(hash).Encode([]any{"replay-v1", p.OracleDigest, original, t.SymbolID, t.SourceRef, source, t.Signature, t.Cases, m.TargetNames(), targets}); err != nil {
			return ""
		}
		return fmt.Sprintf("%x", hash.Sum(nil))
	}
	h := &draftHistory{dir: dir, key: key(t.Source), originalDecls: len(mod.Decls)}
	if h.key == "" {
		return nil
	}
	path := filepath.Join(dir, replayDraftPath)
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() <= 256<<10 {
		var d replayDraft
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &d) == nil && d.Inputs != "" &&
			d.Failed > 0 && d.Failed <= len(t.Cases) && d.Block != "" && d.Feedback != "" &&
			(d.Inputs == h.key || p.matchesSourceWindow(m, t, key, d.Inputs)) {
			h.best = &d
		}
	}
	return h
}

// A running C project may have checkpointed the fixed line window before
// helper context was available. Reconstruct that window from the same
// pinned definition. The module, targets and every measurement must match.
func (p *DiscoveryPlan) matchesSourceWindow(m *manifest.Manifest, t *Task, key func(string) string, saved string) bool {
	if !cSource(t.SourceRef) {
		return false
	}
	for _, group := range p.Milestones {
		if group.Source != t.SourceRef {
			continue
		}
		for _, b := range group.Behaviors {
			if b.Symbol == t.SymbolID {
				root, err := os.OpenRoot(m.Path(m.Oracle.Path))
				if err != nil {
					return false
				}
				defer root.Close()
				data, err := root.ReadFile(group.Source)
				return err == nil && cExcerpt(group.Source, data, b.Line, b.Symbol) == t.Source &&
					key(sourceWindow(group.Source, string(data), b.Line)) == saved
			}
		}
	}
	return false
}

func draftDeclarations(decls []ir.Decl) string {
	body := ir.FormatModule(&ir.Module{Name: "reply", Version: ir.Version, Decls: decls})
	_, body, _ = strings.Cut(body, "\n")
	return strings.TrimSuffix(body, "}\n")
}

func (h *draftHistory) remember(opts Options, t *Task, mod *ir.Module, evidence *replayEvidence, feedback string) {
	failed := len(evidence.order)
	if h == nil || failed <= 0 || len(mod.Decls) <= h.originalDecls {
		return
	}
	if h.best != nil && h.best.Failed <= failed {
		if h.evidence != nil {
			guards, repaired, regressed := replayChanges(t, h.evidence, evidence, h.best.Guards)
			h.best.Guards = guards
			h.lastDelta = fmt.Sprintf("%d newly passing, %d newly failing.", repaired, regressed)
			if h.rotated && repaired > 0 && regressed > 0 {
				changed := &replayEvidence{failures: evidence.failures}
				for _, label := range evidence.order {
					if h.evidence.failures[label] == nil {
						changed.order = append(changed.order, label)
						if len(changed.order) == 3 {
							break
						}
					}
				}
				_, h.followup, _ = strings.Cut(changed.render(), "\n")
			}
			if repaired+regressed == 0 {
				h.lastDelta = "That revision did not change which inputs failed. Recheck the caller and the path to the failure."
			}
			opts.reportStep("repair", t.SymbolID, 0, 0, "%s Keeping the previous draft", h.lastDelta)
		}
		return
	}
	d := &replayDraft{Inputs: h.key, Block: draftDeclarations(mod.Decls[h.originalDecls:]), Failed: failed, Feedback: feedback}
	if len(d.Block)+len(d.Feedback) > 256<<10 {
		return
	}
	previous := h.best
	if previous != nil && h.evidence != nil {
		d.Guards, _, _ = replayChanges(t, evidence, h.evidence, previous.Guards)
	}
	h.best, h.improved, h.evidence = d, true, evidence
	if h.save(opts, t) && previous != nil && opts.workRun != nil {
		opts.workRun.improvedDraft = t.SymbolID
	}
	opts.reportStep("repair", t.SymbolID, 0, 0, "Best draft for @%s: %d/%d fixtures matched across targets, %d still failing", t.FuncName, len(t.Cases)-failed, len(t.Cases), failed)
}

func (h *draftHistory) save(opts Options, t *Task) bool {
	raw, err := json.Marshal(h.best)
	if err == nil && len(raw) > 256<<10 {
		err = fmt.Errorf("draft exceeds the size limit")
	}
	if err == nil {
		err = writePlanFile(h.dir, replayDraftPath, raw)
	}
	if err != nil {
		opts.diagnostic(t.SymbolID, "Could not save the repair draft: %v", err)
	}
	return err == nil
}

// DSPi may already have decoded an explicit patch into its single IR
// field without a Markdown fence. Accept only the same unambiguous marker
// and still require the complete patch to parse. Never use a partial fence.
func (h *draftHistory) replyBlock(text string) (string, bool) {
	if h != nil && h.best != nil {
		text = strings.TrimSpace(text)
		first, rest, ok := strings.Cut(text, "\n")
		first, rest = strings.TrimSpace(first), strings.TrimSpace(rest)
		if ok && (first == "// patch" || h.editScope != "" && first == "// edit @"+h.editScope) {
			if !strings.Contains(rest, "```") {
				return text, true
			}
			// Some providers put the marker on its own line immediately
			// before the fence. Dropping it would erase all omitted helpers.
			if strings.HasPrefix(rest, "```bir\n") && strings.HasSuffix(rest, "\n```") && strings.Count(rest, "```") == 2 {
				if body, ok := extractBlock(rest); ok {
					return first + "\n" + body, true
				}
			}
			return "", false
		}
	}
	return extractBlock(text)
}

// A model may explicitly request a patch against the last replayed draft.
// Omitted declarations stay unchanged. A regular reply replaces the draft.
func (h *draftHistory) apply(reply string) (string, error) {
	first, rest, _ := strings.Cut(strings.TrimSpace(reply), "\n")
	if name, ok := strings.CutPrefix(strings.TrimSpace(first), "// edit @"); ok {
		return h.editBody(name, rest)
	}
	if strings.TrimSpace(first) != "// patch" {
		return reply, nil
	}
	if h == nil || h.best == nil {
		return "", fmt.Errorf("no previous replay draft, return a complete implementation")
	}
	base, err := parseDraft(h.best.Block)
	if err != nil {
		return "", fmt.Errorf("cannot read the previous draft, return a complete implementation")
	}
	edits, err := parseDraft(rest)
	if err != nil {
		return "", err
	}
	return mergeDraftPatch(base, edits, nil)
}

// A scoped body edit may add helpers, but only the selected function can
// change. Whole-function patches may replace multiple declarations.
func mergeDraftPatch(base, edits *ir.Module, scope *ir.Func) (string, error) {
	if len(edits.Decls) == 0 {
		return "", fmt.Errorf("a patch needs at least one complete function")
	}
	positions := map[string]int{}
	records := map[string]bool{}
	for i, decl := range base.Decls {
		switch f := decl.(type) {
		case *ir.Func:
			positions[f.Name] = i
		case *ir.Record:
			records[f.Name] = true
		}
	}
	// New compound results can need a private helper record. Require a
	// constructor in the patch and never replace an existing record.
	constructed := map[string]bool{}
	for node := range edits.Walk {
		if e, ok := node.(*ir.Expr); ok && e.Op == "core.record" {
			constructed[e.Callee] = true
		}
	}
	replaced := false
	seen := map[string]bool{}
	for _, decl := range edits.Decls {
		if record, ok := decl.(*ir.Record); ok {
			if records[record.Name] || !constructed[record.Name] {
				return "", fmt.Errorf("a patch may only add records constructed by the changed functions")
			}
			records[record.Name] = true
			base.Decls = append(base.Decls, record)
			continue
		}
		f, ok := decl.(*ir.Func)
		if !ok || seen[f.Name] {
			return "", fmt.Errorf("a patch can only contain distinct function declarations")
		}
		seen[f.Name] = true
		if i, exists := positions[f.Name]; exists {
			if scope != nil && f.Name != scope.Name {
				return "", fmt.Errorf("only @%s can change in this edit", scope.Name)
			}
			base.Decls[i] = f
			replaced = true
		} else if !f.Public() {
			if scope != nil && (f.Oracle() != scope.Oracle() || len(f.Targets()) != 0) {
				return "", fmt.Errorf("only new private helpers with the same oracle can follow // end")
			}
			base.Decls = append(base.Decls, f)
		} else {
			return "", fmt.Errorf("patch function @%s is missing from the previous draft. New helpers must be private", f.Name)
		}
	}
	if !replaced {
		return "", fmt.Errorf("include a complete changed function from the current draft so the new helpers are reachable")
	}
	return draftDeclarations(base.Decls), nil
}

func (h *draftHistory) repairPrompt(opts Options, tr *transcriber, t *Task, initial, feedback string) string {
	d := h.best
	// Give a small, partially successful change one chance to preserve
	// the previously passing inputs. Retain the original checked draft as
	// the edit base and use an existing attempt, never an extra request.
	delta := h.followup
	h.followup = ""
	h.rotated = false
	if delta != "" && !h.improved && feedback != "" && len(tr.turns) == 2 && len(tr.turns[1]["ir"]) <= 4<<10 {
		trial := tr.turns[1]
		tr.turns = tr.turns[:1]
		task := trial["task"] + "\n\nThe following proposed change was rejected and has NOT been applied. " + h.lastDelta +
			"\n" + trial["ir"] + "\nThese inputs passed before that change and failed with it:\n" + delta +
			"\nRevise the change against the original draft above. Address the shared decision, preserve these controls and use the same reply format."
		h.lastDelta = ""
		opts.reportStep("repair", t.SymbolID, 0, 0, "Revising the change to @%s with the newly failing inputs", t.FuncName)
		return task
	}
	h.editScope = ""
	tr.turns = []map[string]string{{"task": initial, "ir": "```bir\n" + d.Block + "```"}}
	detail := ""
	if feedback != "" && !h.improved {
		if h.lastDelta != "" {
			detail = "\n" + h.lastDelta + "\n"
		} else {
			detail = "\nThe most recent revision did not improve on this draft. Its first diagnostic was " + clipTraceText(singleLine(feedback), 360) + "\n"
		}
	}
	h.lastDelta = ""
	h.improved = false
	if tr.limit > 0 && tr.systemBytes+len(initial)+len(d.Block)+len(d.Feedback) > tr.limit {
		if task := h.focusedPrompt(opts, tr, t, initial, detail); task != "" {
			return task
		}
	}
	return "Repair the preceding checked draft. The following fixture failures are observed evidence. Preserve the cases already passing.\n" + d.Feedback + detail +
		"\nFor a small change start the bir block with // patch on its own line and include only the complete changed functions and any new private helpers. Omitted declarations are retained. Otherwise return a complete replacement block."
}

// A checkpoint score is a hint for the operator, never a verified binding.
// Avoid loading source on every UI tick unless a draft actually exists.
func (p *DiscoveryPlan) overlayDrafts(m *manifest.Manifest) {
	var symbols []string
	pending := map[string]*DiscoveryBehavior{}
	for _, g := range p.Milestones {
		for i := range g.Behaviors {
			b := &g.Behaviors[i]
			if b.Status != "ready" || b.Fixtures == 0 {
				continue
			}
			b.DraftFailed = 0
			file := m.Path(filepath.Join(".boundaries", "learn", FuncNameFor(b.Symbol), replayDraftPath))
			if info, err := os.Lstat(file); err == nil && info.Mode().IsRegular() {
				pending[b.Symbol] = b
				symbols = append(symbols, b.Symbol)
			}
		}
	}
	if len(symbols) == 0 {
		return
	}
	bundle, _, err := gate.LoadIR(m, false)
	if err != nil {
		return
	}
	tasks, _, err := Plan(m, bundle, Options{Symbols: symbols})
	if err != nil {
		return
	}
	original, err := os.ReadFile(m.Path(m.IR.Root))
	if err != nil {
		return
	}
	for _, t := range tasks {
		b := pending[t.SymbolID]
		if b == nil || len(t.Cases) != b.Fixtures {
			continue
		}
		dir := m.Path(filepath.Join(".boundaries", "learn", t.FuncName))
		if h := p.draftHistory(m, t, string(original), dir, nil); h != nil && h.best != nil {
			b.DraftFailed = h.best.Failed
			b.Reason = fmt.Sprintf("draft matched %d/%d fixtures, %d still failing", b.Fixtures-b.DraftFailed, b.Fixtures, b.DraftFailed)
		}
	}
}

func (p *DiscoveryPlan) draftSummary(m *manifest.Manifest, eligible []string) string {
	if p == nil || !p.Declared {
		return ""
	}
	p.overlayDrafts(m)
	for _, group := range p.Milestones {
		for _, b := range group.Behaviors {
			if b.DraftFailed > 0 && slices.Contains(eligible, b.Symbol) {
				return fmt.Sprintf("Best draft for @%s matched %d/%d fixtures (%d still failing).", FuncNameFor(b.Symbol), b.Fixtures-b.DraftFailed, b.Fixtures, b.DraftFailed)
			}
		}
	}
	return ""
}
