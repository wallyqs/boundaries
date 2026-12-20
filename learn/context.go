package learn

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/ownership"
)

// DefaultContextTokens is the soft input budget before reserving headroom.
const DefaultContextTokens = 16384

// Models behind a router can use different tokenizers. Estimate three bytes
// per token for code and JSON. Leave 30% for chat framing, tools and variation
// between tokenizers. This is an input target, independent of max_tokens.
func (o Options) contextBytes() int {
	n := o.ContextTokens
	if n < 0 {
		return 0
	}
	if n == 0 {
		n = DefaultContextTokens
	}
	return int(int64(min(n, 1<<28)) * 21 / 10)
}

func estimateTokens(bytes int) int { return (bytes + 2) / 3 }

// When rebuilding a missing public function, preserve private helpers
// named in the reviewed ledger. Only a group with a single known public
// owner can identify its helpers. Never annex another contract symbol or
// independently measured behavior into the current task.
func reviewedHelpers(m *manifest.Manifest, b *ir.Bundle, c *contract.Contract, measured map[string][]*conformance.Case) map[string]*ownership.Ledger {
	if c == nil {
		return nil
	}
	ledger, err := ownership.Load(ownership.Path(m))
	if err != nil {
		return nil // The project gate reports missing or invalid ledgers.
	}
	public := map[string]bool{}
	for _, s := range c.Symbols {
		public[FuncNameFor(s.ID)] = true
		for _, claim := range s.Targets {
			if claim != nil && claim.Binding != "" {
				public[strings.TrimPrefix(claim.Binding, "@")] = true
			}
		}
	}
	byOwner := make(map[string]*ownership.Ledger)
	for _, group := range ledger.Shared {
		if group == nil || group.Seeded {
			continue
		}
		var owner string
		var missing []string
		for _, ref := range group.Functions {
			name := strings.TrimPrefix(ref, "@")
			fn := b.Funcs[name]
			if public[name] || len(measured[name]) != 0 || fn != nil && fn.Public() {
				if owner != "" {
					owner = ""
					break
				}
				owner = name
			} else if fn == nil && probeFunctionName.MatchString(name) {
				missing = append(missing, "@"+name)
			}
		}
		if owner != "" && len(missing) > 0 {
			if byOwner[owner] == nil {
				byOwner[owner] = &ownership.Ledger{Version: ledger.Version}
			}
			subset := *group
			subset.Functions = missing
			byOwner[owner].Shared = append(byOwner[owner].Shared, &subset)
		}
	}
	return byOwner
}

// Record only sizes and counts. Prompt content follows the trace capture policy.
type contextStats struct {
	Before  int `json:"estimated_tokens_before"`
	After   int `json:"estimated_tokens_after"`
	Total   int `json:"declarations_total,omitempty"`
	Kept    int `json:"declarations_kept,omitempty"`
	Turns   int `json:"older_turns_compacted,omitempty"`
	Results int `json:"tool_results_compacted,omitempty"`
}

type instructionDecl struct {
	name, oracle, text string
}

type irInstructions struct {
	base, text string
	decls      []instructionDecl
	index      map[string]int
	kept       map[string]bool
	stats      *contextStats
}

func (p *irInstructions) add(name, oracle, text string) {
	p.decls = append(p.decls, instructionDecl{name, oracle, text})
}

var irRef = regexp.MustCompile("@([a-zA-Z_][a-zA-Z_0-9]*)")
var sourceIdent = regexp.MustCompile("[a-zA-Z_][a-zA-Z_0-9]*")

func contextKey(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, "_", ""))
}

// Add each signature with the complete closure of record types it names.
// Return the added bytes, or leave the selection unchanged if it doesn't fit.
func (p *irInstructions) include(name string, room int) int {
	seen := map[string]bool{}
	size := 0
	var visit func(string)
	visit = func(name string) {
		i, ok := p.index[name]
		if !ok || seen[name] || p.kept[name] {
			return
		}
		seen[name] = true
		text := p.decls[i].text
		size += len(text)
		for _, ref := range irRef.FindAllStringSubmatch(text, -1) {
			visit(ref[1])
		}
	}
	visit(name)
	if room >= 0 && size > room {
		return 0
	}
	for name := range seen {
		p.kept[name] = true
	}
	return size
}

// Keep the unchanged full prompt for small modules. In a large module,
// preserve the exact task, measurements, IR rules, and repair dependencies.
// The optional context comes from identifiers and provenance on this task.
func (p *irInstructions) selectDeclarations(t *Task, opts Options) {
	if len(p.decls) == 0 {
		p.text = p.base + "  (none yet)\n"
		return
	}
	size := len(p.base)
	for _, d := range p.decls {
		size += len(d.text)
	}
	taskSize := len(taskPrompt(t))
	limit := opts.contextBytes()
	var note string
	if limit > 0 && size+taskSize > limit {
		p.index = make(map[string]int, len(p.decls))
		for i, d := range p.decls {
			p.index[d.name] = i
		}
		p.kept = map[string]bool{}
		note = "  Showing related declarations only. The checker will report any name collisions.\n"
		room := limit - len(p.base) - taskSize - len(note)
		target := contextKey(t.FuncName)
		for _, d := range p.decls {
			switch contextKey(d.name) {
			case target, target + "result", target + "args":
				room -= p.include(d.name, -1)
			}
		}
		if t.repair != nil {
			body := ir.FormatModule(&ir.Module{Name: "current", Version: "1", Decls: []ir.Decl{t.repair}})
			for _, ref := range irRef.FindAllStringSubmatch(body, -1) {
				room -= p.include(ref[1], -1)
			}
		}
		words := map[string]bool{}
		for _, word := range sourceIdent.FindAllString(t.Source+" "+t.Signature, -1) {
			words[contextKey(word)] = true
		}
		var direct, nearby, helpers []string
		for _, d := range p.decls {
			file, symbol, _ := strings.Cut(d.oracle, ":")
			parts := strings.Split(symbol, ".")
			switch {
			case words[contextKey(d.name)] || symbol != "" && words[contextKey(parts[len(parts)-1])]:
				direct = append(direct, d.name)
			case file != "" && file == t.SourceRef:
				nearby = append(nearby, d.name)
			case strings.HasPrefix(d.text, "  host ") || strings.HasSuffix(d.text, " (private)\n"):
				helpers = append(helpers, d.name)
			}
		}
		for _, name := range slices.Concat(direct, helpers, nearby) {
			if room <= 0 {
				break
			}
			room -= p.include(name, room)
		}
		selectedSize := limit - taskSize - room
		if selectedSize >= size {
			note, p.kept = "", nil
		}
	}
	var out strings.Builder
	out.WriteString(p.base)
	out.WriteString(note)
	for _, d := range p.decls {
		if p.kept == nil || p.kept[d.name] {
			out.WriteString(d.text)
		}
	}
	p.text = out.String()
	if note != "" {
		p.stats = &contextStats{Before: estimateTokens(size + taskSize), After: estimateTokens(len(p.text) + taskSize), Total: len(p.decls), Kept: len(p.kept)}
	}
}

// Restore omitted signatures when a draft or a checker diagnostic names
// them. The checker still sees the entire module on every attempt.
func (p irInstructions) related(feedback, draft string) string {
	if p.stats == nil {
		return ""
	}
	inPrompt := p.kept
	p.kept = make(map[string]bool)
	for _, refs := range []string{feedback, draft} {
		for _, ref := range irRef.FindAllStringSubmatch(refs, -1) {
			p.include(ref[1], -1)
		}
	}
	var out strings.Builder
	for _, d := range p.decls {
		if p.kept[d.name] && !inPrompt[d.name] {
			if out.Len() == 0 {
				out.WriteString("\nAdditional existing declarations:\n")
			}
			out.WriteString(d.text)
		}
	}
	return out.String()
}

// IR retries carry the original task in the first user turn. Keep it paired
// with the most recent implementation and summarize intervening diagnostics.
// Individual attempts are still available in the on-disk transcript.
func (tr *transcriber) history(task string) []map[string]string {
	if tr.limit == 0 || len(tr.turns) == 0 {
		return tr.turns
	}
	before := tr.systemBytes + len(task)
	for _, turn := range tr.turns {
		before += len(turn["task"]) + len(turn["ir"])
	}
	stats := contextStats{Before: estimateTokens(before), After: estimateTokens(before)}
	if tr.trace != nil && tr.trace.context != nil {
		// The base estimate covers the initial task only. Include all retry
		// turns while accounting for the same omitted declarations once.
		prev := tr.trace.context
		stats.Before += prev.Before - prev.After
		stats.Total, stats.Kept = prev.Total, prev.Kept
		tr.trace.contextStats(&stats)
	}
	if before <= tr.limit || len(tr.turns) < 2 {
		return tr.turns
	}
	first := tr.turns[0]["task"]
	latest := tr.turns[len(tr.turns)-1]["ir"]
	var summary strings.Builder
	fmt.Fprintf(&summary, "%s\n\nEarlier checker feedback (%d superseded drafts):\n", first, len(tr.turns)-1)
	for _, turn := range tr.turns[max(1, len(tr.turns)-4):] {
		reason := strings.TrimPrefix(turn["task"], "The gate rejected that attempt:\n\n")
		reason, _, _ = strings.Cut(reason, "\nAdditional existing declarations:")
		summary.WriteString(clipTraceText(strings.Join(strings.Fields(reason), " "), 240) + "\n")
	}
	after := tr.systemBytes + len(task) + summary.Len() + len(latest)
	if after >= before {
		return tr.turns
	}
	stats.After, stats.Turns = estimateTokens(after), len(tr.turns)-1
	tr.trace.contextStats(&stats)
	return []map[string]string{{"task": summary.String(), "ir": latest}}
}
