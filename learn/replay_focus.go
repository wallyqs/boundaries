package learn

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/ir"
)

// A long draft can make a single repair turn exceed the context budget.
// Try a relevant helper or a small edit to its caller, then allow a
// whole-draft repair. The match is a hint for the model.
// The checker and unabridged replay still decide whether the edit helps.
func (h *draftHistory) focusedPrompt(opts Options, tr *transcriber, t *Task, initial, detail string) string {
	if h.evidence == nil {
		return ""
	}
	base, err := parseDraft(h.best.Block)
	if err != nil {
		return ""
	}
	fn, failures := h.focusHelper(base, t)
	if fn == nil {
		return ""
	}
	shown, passing := h.evidence.repairExamples(t, failures, h.best.Guards)
	var context strings.Builder
	// Keep declarations needed to understand the helper and a short caller
	// excerpt. These lines describe context and are never applied as edits.
	deps := ir.Callees(fn)
	for _, decl := range base.Decls {
		switch f := decl.(type) {
		case *ir.Record:
			context.WriteString(draftDeclarations([]ir.Decl{f}))
		case *ir.Func:
			if slices.Contains(deps, f.Name) || fn.Public() && !f.Public() {
				fmt.Fprintf(&context, "func @%s(%s) -> %s%s\n", f.Name, paramList(f.Params), f.Ret, throwsText(f.Throws))
			}
			if slices.Contains(ir.Callees(f), fn.Name) {
				lines := strings.Split(draftDeclarations([]ir.Decl{f}), "\n")
				for i, line := range lines {
					if strings.Contains(line, "core.call @"+fn.Name+" ") {
						fmt.Fprintf(&context, "Called from @%s (excerpt)\n%s\n", f.Name, strings.Join(lines[max(0, i-3):min(i+5, len(lines))], "\n"))
						break
					}
				}
			}
		}
	}
	focus := *t
	focus.Source = focusSource(t, fn.Name)
	first := promptWithExamples(&focus, passing) +
		"\nThe fixtures above already pass. Preserve their results, including expected errors. Related declarations and calls follow.\n" + context.String()
	block := "```bir\n" + draftDeclarations([]ir.Decl{fn}) + "```"
	task := fmt.Sprintf("%d distinct failing fixture(s) for @%s. Investigate @%s first for a group of %d failures. These are public inputs. Preserve passing cases.\n", h.best.Failed, t.FuncName, fn.Name, len(failures))
	// Keep a bounded sample even when all failures have a large result.
	group := &replayEvidence{failures: h.evidence.failures}
	for _, c := range shown {
		group.order = append(group.order, c.Label())
	}
	_, samples, _ := strings.Cut(group.render(), "\n")
	task += samples + detail
	if fn.Public() {
		task += fmt.Sprintf(`
Repair the decision in the public function, including whether and when it calls helpers. Prefer a minimal change addressing one shared cause. Do not special-case individual inputs. Return one bir block with this format, replacing placeholders with IR:
// edit @%s
// old
<unique consecutive complete lines from the body, copied exactly>
// new
<replacement lines>
// end
Repeat the // old through // end section up to four times if needed. Add any new private helper declarations only after the last // end, with matching oracle provenance. All other declarations are retained. Do not reproduce the whole function.`, fn.Name)
	} else {
		task += "\nAccount for the caller. Start the bir block with // patch on its own line. Return only the complete changed private helper and any new private helpers it calls. Retain the signature and provenance. Do not special-case the examples."
	}
	before := tr.systemBytes + len(initial) + len(h.best.Block) + len(h.best.Feedback)
	after := tr.systemBytes + len(first) + len(block) + len(task)
	if after >= before {
		return ""
	}
	if fn.Public() {
		h.editScope = fn.Name
	}
	tr.turns = []map[string]string{{"task": first, "ir": block}}
	opts.reportStep("repair", t.SymbolID, 0, 0, "Focusing on @%s for %d of %d failures. Estimated input %d → %d tokens", fn.Name, len(failures), h.best.Failed, estimateTokens(before), estimateTokens(after))
	return task
}

// An over-restrictive check and an over-permissive check can be opposite
// failures of the same decision. Group them for repair, but report each
// original diagnostic verbatim to preserve the direction of the mismatch.
func (f *replayFailure) repairKey() string {
	if raw, ok := strings.CutPrefix(f.detail, "unexpected error "); ok {
		if msg, err := strconv.Unquote(raw); err == nil {
			return "error " + msg
		}
		// Python repr often uses single quotes. Only match literal text
		// when it contains no Python escapes we would have to interpret.
		if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' && !strings.Contains(raw, "\\") {
			return "error " + raw[1:len(raw)-1]
		}
	}
	key, _ := f.describe()
	return key
}

// Keep a bounded list of passing controls that another candidate broke.
// Indices refer to the exact measured task in the checkpoint digest.
// Revalidate every index against the current replay before showing it.
func replayChanges(t *Task, kept, other *replayEvidence, previous []int) (guards []int, fixed, regressed int) {
	const limit = 16
	for i, c := range t.Cases {
		label := c.Label()
		switch {
		case kept.failures[label] != nil && other.failures[label] == nil:
			fixed++
		case kept.failures[label] == nil && other.failures[label] != nil:
			regressed++
			if len(guards) < limit {
				guards = append(guards, i)
			}
		}
	}
	for _, i := range previous {
		if len(guards) == limit {
			break
		}
		if i >= 0 && i < len(t.Cases) && kept.failures[t.Cases[i].Label()] == nil && !slices.Contains(guards, i) {
			guards = append(guards, i)
		}
	}
	return guards, fixed, regressed
}

// The first few measurements in a file are often near duplicates. Show
// both accepted and rejected oracle inputs across the group, then find
// nearby passing examples to guard against fixing one side at the other's
// expense. Never sample from outside the task or use a partially passing
// row as a control.
func (e *replayEvidence) repairExamples(t *Task, failures []*conformance.Case, guards []int) (shown, controls []*conformance.Case) {
	if len(failures) == 0 {
		return nil, nil
	}
	key := e.failures[failures[0].Label()].repairKey()
	var accepted, rejected []*conformance.Case
	for _, row := range failures {
		if row.ExpectedError != nil {
			rejected = append(rejected, row)
		} else {
			accepted = append(accepted, row)
		}
	}
	for _, group := range [][]*conformance.Case{accepted, rejected} {
		n := min(len(group), max(3, 6-(len(failures)-len(group))))
		for i := range n {
			shown = append(shown, group[i*(len(group)-1)/max(1, n-1)])
		}
	}

	guarded := map[*conformance.Case]bool{}
	for _, i := range guards {
		if i >= 0 && i < len(t.Cases) {
			guarded[t.Cases[i]] = true
		}
	}
	var good, bad []*conformance.Case
	for _, row := range t.Cases {
		if e.failures[row.Label()] != nil {
			continue
		}
		if row.ExpectedError == nil {
			good = append(good, row)
		} else if guarded[row] || key == "error "+*row.ExpectedError {
			bad = append(bad, row)
		}
	}
	for _, group := range [][]*conformance.Case{bad, good} {
		// Greedily choose a neighbor for each end of the sample.
		for pass, row := range []*conformance.Case{shown[0], shown[len(shown)-1]} {
			if len(group) == 0 {
				break
			}
			best, score := 0, -1
			for i, c := range group {
				// Reserve one slot for a known regression when possible.
				if pass == 0 && guarded[group[best]] != guarded[c] {
					if guarded[c] {
						best, score = i, similarArgs(row, c)
					}
					continue
				}
				if n := similarArgs(row, c); n > score {
					best, score = i, n
				}
			}
			controls = append(controls, group[best])
			group = slices.Delete(group, best, best+1)
		}
	}
	return shown, controls
}

func similarArgs(a, b *conformance.Case) int {
	total := 0
	for i := range min(len(a.Args), len(b.Args)) {
		x, y := a.Args[i], b.Args[i]
		n := min(len(x), len(y))
		prefix := 0
		for prefix < n && x[prefix] == y[prefix] {
			prefix++
		}
		suffix := 0
		for suffix < n-prefix && x[len(x)-1-suffix] == y[len(y)-1-suffix] {
			suffix++
		}
		total += prefix + suffix
	}
	return total
}

func (h *draftHistory) focusHelper(base *ir.Module, t *Task) (*ir.Func, []*conformance.Case) {
	groups := map[string][]*conformance.Case{}
	var keys []string
	for _, label := range h.evidence.order {
		f := h.evidence.failures[label]
		key := f.repairKey()
		if _, found := groups[key]; !found {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], f.row)
	}
	slices.SortStableFunc(keys, func(a, b string) int { return len(groups[b]) - len(groups[a]) })
	// Prefer an actual throw site over sharing one word with a message.
	// An expected error that did not occur can also mean the helper was
	// never called. Give large callers their own turn in the rotation.
	called := map[string]bool{}
	sites := map[string][]*ir.Func{}
	var fn, entry *ir.Func
	for node := range base.Walk {
		switch n := node.(type) {
		case *ir.Func:
			fn = n
			if fn.Name == t.FuncName && fn.Public() && len(draftDeclarations([]ir.Decl{fn})) >= 2<<10 {
				entry = fn
			}
		case *ir.Expr:
			if n.Op == "core.call" {
				called[n.Callee] = true
			}
		case *ir.FailStmt:
			if fn != nil && n.Message.Lit != nil && n.Message.Lit.Kind == ir.LitString {
				k := "error " + n.Message.Lit.Str
				sites[k] = append(sites[k], fn)
			}
		}
	}
	type choice struct {
		fn    *ir.Func
		cases []*conformance.Case
	}
	var choices []choice
	window := 2
	if entry != nil {
		window = 6
	}
	lastFull := 0
	seen := map[string]bool{}
	for _, k := range keys {
		rows := groups[k]
		if len(rows) < 2 && entry == nil {
			break
		}
		var helper *ir.Func
		for _, f := range sites[k] {
			if called[f.Name] && !seen[f.Name] && helperKey(f, t) != "" {
				helper = f
				break
			}
		}
		if helper == nil && len(rows) > 1 {
			words := sourceIdent.FindAllString(strings.ToLower(k), -1)
			for _, d := range base.Decls {
				f, ok := d.(*ir.Func)
				if !ok || !called[f.Name] || seen[f.Name] || helperKey(f, t) == "" {
					continue
				}
				if slices.ContainsFunc(strings.Split(strings.TrimPrefix(f.Name, t.FuncName+"_"), "_"), func(w string) bool {
					return len(w) >= 4 && slices.Contains(words, w)
				}) {
					helper = f
					break
				}
			}
		}
		callerFirst := helper == nil || strings.HasPrefix(k, "fields ") || slices.ContainsFunc(rows, func(row *conformance.Case) bool { return row.ExpectedError != nil })
		if entry != nil && callerFirst {
			choices = append(choices, choice{entry, rows})
		}
		if helper != nil {
			choices = append(choices, choice{helper, rows})
			seen[helper.Name] = true
		}
		if entry != nil && !callerFirst {
			choices = append(choices, choice{entry, rows})
		}
		// Keep a whole-draft fallback for changes spanning declarations.
		if len(choices)-lastFull >= window {
			choices = append(choices, choice{})
			lastFull = len(choices)
		}
	}
	if len(choices) == 0 {
		return nil, nil
	}
	if lastFull < len(choices) {
		choices = append(choices, choice{})
	}
	i := max(h.best.Cursor, 0) % len(choices)
	h.best.Cursor, h.rotated = (i+1)%len(choices), true
	return choices[i].fn, choices[i].cases
}

// cExcerpt labels each complete source definition. Prefer ones whose name
// or body mentions the helper, with the oracle entry point as a fallback.
func focusSource(t *Task, name string) string {
	if !cSource(t.SourceRef) || !strings.HasPrefix(t.Source, "// "+t.SourceRef+":") {
		return t.Source
	}
	const limit = 8 << 10
	separator := "\n\n// " + t.SourceRef + ":"
	parts := strings.Split(t.Source, separator)
	words := strings.Split(strings.TrimPrefix(name, t.FuncName+"_"), "_")
	var selected []string
	for _, part := range parts[1:] {
		lower := strings.ToLower(part)
		if slices.ContainsFunc(words, func(w string) bool { return len(w) >= 4 && strings.Contains(lower, w) }) {
			selected = append(selected, "// "+t.SourceRef+":"+part)
		}
	}
	src := strings.Join(append(selected, parts[0]), "\n\n")
	if len(src) > limit {
		return clipTraceText(src, limit) + "\n// ... remainder omitted for this helper repair ..."
	}
	return src
}
