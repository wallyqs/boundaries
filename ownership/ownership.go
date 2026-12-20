// Package ownership reads and checks the decision ownership ledger,
// ir/ownership.json: which behavioural decisions the IR owns (shared) and
// which still live natively in a target's shell (remaining), each with its
// evidence. It follows nq.dev's ledger and checks what nq.dev reviews by
// hand: that shared decisions are IR functions every claimed target reaches,
// and that remaining decisions name shell code that still exists.
package ownership

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wallyqs/boundaries.dev/balance"
	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// DefaultPath is the ledger's location when the manifest names none.
const DefaultPath = "ir/ownership.json"

// Ledger is ir/ownership.json.
type Ledger struct {
	Version     int                           `json:"version"`
	Scope       string                        `json:"scope"`
	Shared      []*Shared                     `json:"shared"`
	Remaining   []*Remaining                  `json:"remaining"`
	Bindings    map[string]map[string]Binding `json:"bindings,omitempty"`
	Divergences []Divergence                  `json:"divergences,omitempty"`
}

// Shared is a decision the IR owns.
type Shared struct {
	Decision string `json:"decision"`
	// Functions are the IR functions that make the decision (@name).
	Functions []string `json:"functions"`
	// Evidence says how the decision is known to match the oracle: the
	// fixtures and tests that measure it.
	Evidence string `json:"evidence"`
	// Seeded marks an entry `boundaries ownership init` wrote and nobody has
	// reviewed yet.
	Seeded bool `json:"seeded,omitempty"`
}

// Remaining is a decision a shell still makes natively.
type Remaining struct {
	Decision string `json:"decision"`
	// Sources are target:path[:symbol], the path relative to the target's
	// package directory: "python:subjects/shell.py:host_now".
	Sources []string `json:"sources"`
	// Evidence says why it stays native or what covers it.
	Evidence string `json:"evidence"`
	// Next is what would move it into the IR, when anything would.
	Next   string `json:"next,omitempty"`
	Seeded bool   `json:"seeded,omitempty"`
}

// Scope is the statement every ledger starts with.
const Scope = "Reviewed decision inventory, not a complete census. Shared entries name the IR functions that own a decision; remaining entries name the shell code that still decides natively, and why. Host capabilities (IO, clocks, storage, scheduling) belong to the shells by design. `boundaries balance` measures what is not yet listed."

// Path returns the ledger path for a project.
func Path(m *manifest.Manifest) string {
	if m.IR.Ownership != "" {
		return m.Path(m.IR.Ownership)
	}
	return m.Path(DefaultPath)
}

// Load reads a ledger.
func Load(path string) (*Ledger, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var l Ledger
	if err := json.Unmarshal(data, &l); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return &l, nil
}

// Save writes a ledger.
func (l *Ledger) Save(path string) error {
	if l.Shared == nil {
		l.Shared = []*Shared{}
	}
	if l.Remaining == nil {
		l.Remaining = []*Remaining{}
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// Source is a parsed remaining source.
type Source struct {
	Target, Path, Symbol string
}

// ParseSource splits target:path[:symbol].
func ParseSource(s string) (Source, error) {
	parts := strings.SplitN(s, ":", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return Source{}, fmt.Errorf("source %q is not target:path[:symbol]", s)
	}
	src := Source{Target: parts[0], Path: parts[1]}
	if len(parts) == 3 {
		src.Symbol = parts[2]
	}
	return src, nil
}

// Tracks reports whether a remaining entry names a shell function, or its
// whole file.
func (l *Ledger) Tracks(target, file, name string) bool {
	if l == nil {
		return false
	}
	for _, r := range l.Remaining {
		if r == nil {
			continue
		}
		for _, s := range r.Sources {
			src, err := ParseSource(s)
			if err != nil || src.Target != target || filepath.ToSlash(src.Path) != file {
				continue
			}
			if src.Symbol == "" || src.Symbol == name {
				return true
			}
		}
	}
	return false
}

// Check holds the ledger to the IR and the packages. Problems fail the
// gate; notes describe coverage.
func (l *Ledger) Check(m *manifest.Manifest, b *ir.Bundle, targets []string, cases []*conformance.Case) (problems, notes []string) {
	if err := l.CheckBindings(); err != nil {
		problems = append(problems, err.Error())
	}
	reach := map[string]map[string]string{} // target -> function -> public root reaching it
	for _, t := range targets {
		reach[t] = reachable(b, t)
	}
	fixtures := map[string]int{}
	for _, c := range cases {
		fixtures[c.Function]++
	}
	seeded := 0
	for i, s := range l.Shared {
		if s == nil {
			continue
		}
		label := fmt.Sprintf("shared[%d] %q", i, s.Decision)
		if s.Seeded {
			seeded++
		}
		if strings.TrimSpace(s.Decision) == "" {
			problems = append(problems, fmt.Sprintf("shared[%d]: decision is empty; say what is decided", i))
		}
		if strings.TrimSpace(s.Evidence) == "" {
			problems = append(problems, label+": no evidence; name the fixtures or tests that measure it against the oracle")
		}
		if len(s.Functions) == 0 {
			problems = append(problems, label+": names no IR function")
		}
		for _, fn := range s.Functions {
			name := strings.TrimPrefix(fn, "@")
			if b.Funcs[name] == nil {
				problems = append(problems, fmt.Sprintf("%s: @%s is not an IR function%s", label, name, suggest(b, name)))
				continue
			}
			var on, off []string
			measured := 0
			roots := map[string]bool{}
			for _, t := range targets {
				if root, ok := reach[t][name]; ok {
					on = append(on, t)
					roots[root] = true
				} else {
					off = append(off, t)
				}
			}
			for r := range roots {
				measured += fixtures[r]
			}
			switch {
			case len(on) == 0:
				problems = append(problems, fmt.Sprintf("%s: no public function reaches @%s on any target, so no package decides it through the IR", label, name))
			case len(off) > 0:
				notes = append(notes, fmt.Sprintf("@%s is reached on %s, not on %s", name, strings.Join(on, ", "), strings.Join(off, ", ")))
			}
			if len(on) > 0 && measured == 0 {
				notes = append(notes, fmt.Sprintf("@%s: no fixture exercises the public functions that reach it", name))
			}
		}
	}
	for target, bindings := range l.Bindings {
		for op, binding := range bindings {
			for _, d := range binding.Decisions {
				fn := strings.TrimPrefix(d.Function, "@")
				if fixtures[fn] == 0 || reach[target] != nil && reach[target][fn] == "" {
					problems = append(problems, fmt.Sprintf("%s %s: %s needs reachable, replayable fixtures", target, op, d.Function))
				}
			}
		}
	}
	for i, r := range l.Remaining {
		if r == nil {
			problems = append(problems, fmt.Sprintf("remaining[%d]: missing shell decision", i))
			continue
		}
		label := fmt.Sprintf("remaining[%d] %q", i, r.Decision)
		if r.Seeded {
			seeded++
		}
		if strings.TrimSpace(r.Decision) == "" {
			problems = append(problems, fmt.Sprintf("remaining[%d]: decision is empty; say what is decided", i))
		}
		if strings.TrimSpace(r.Evidence) == "" {
			problems = append(problems, label+": no evidence; say why it stays native or what covers it")
		}
		if len(r.Sources) == 0 {
			problems = append(problems, label+": names no source")
		}
		for _, s := range r.Sources {
			if p := checkSource(m, s); p != "" {
				problems = append(problems, label+": "+p)
			}
		}
	}
	if seeded > 0 {
		notes = append(notes, fmt.Sprintf("%d seeded entr(ies) await review: replace the placeholder decision and evidence, then drop \"seeded\"", seeded))
	}
	return problems, notes
}

func checkSource(m *manifest.Manifest, s string) string {
	src, err := ParseSource(s)
	if err != nil {
		return err.Error()
	}
	t, ok := m.Targets[src.Target]
	if !ok {
		return fmt.Sprintf("source %q names target %s, which the manifest does not declare", s, src.Target)
	}
	path := filepath.Join(m.Path(t.Package), src.Path)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Sprintf("source %q: %s does not exist in %s; update the ledger", s, src.Path, t.Package)
	}
	if balance.IsGenerated(string(data)) {
		return fmt.Sprintf("source %q is a generated file; a remaining decision lives in authored shell code", s)
	}
	if src.Symbol == "" {
		return ""
	}
	var names []string
	for _, f := range balance.Extract(src.Target, src.Path, string(data)) {
		if f.Name == src.Symbol {
			return ""
		}
		names = append(names, f.Name)
	}
	return fmt.Sprintf("source %q: %s defines no function %s%s", s, src.Path, src.Symbol, nearest(src.Symbol, names))
}

// reachable maps every function compiled for a target and reachable from
// one of its public functions to the public root that reaches it.
func reachable(b *ir.Bundle, target string) map[string]string {
	out := map[string]string{}
	compiled := func(f *ir.Func) bool {
		ts := f.Targets()
		return ts == nil || containsString(ts, target)
	}
	var visit func(name, root string)
	visit = func(name, root string) {
		f := b.Funcs[name]
		if f == nil || !compiled(f) {
			return
		}
		if _, seen := out[name]; seen {
			return
		}
		out[name] = root
		for _, callee := range callees(f.Body) {
			visit(callee, root)
		}
	}
	for _, f := range b.FuncList() {
		if f.Public() {
			visit(f.Name, f.Name)
		}
	}
	return out
}

func callees(stmts []ir.Stmt) []string {
	var out []string
	for _, s := range stmts {
		switch s := s.(type) {
		case *ir.AssignStmt:
			if s.Expr.Op == "core.call" {
				out = append(out, s.Expr.Callee)
			}
		case *ir.IfStmt:
			out = append(out, callees(s.Then)...)
			out = append(out, callees(s.Else)...)
		case *ir.LoopStmt:
			out = append(out, callees(s.Body)...)
		case *ir.ForStmt:
			out = append(out, callees(s.Body)...)
		}
	}
	return out
}

func suggest(b *ir.Bundle, name string) string {
	var names []string
	for _, f := range b.FuncList() {
		names = append(names, f.Name)
	}
	if n := nearest(name, names); n != "" {
		return strings.Replace(n, "did you mean ", "did you mean @", 1)
	}
	return ""
}

// nearest suggests the closest name, as the checker's errors do.
func nearest(name string, names []string) string {
	sort.Strings(names)
	best, bestD := "", 1<<30
	for _, n := range names {
		if d := distance(name, n); d < bestD {
			best, bestD = n, d
		}
	}
	if best == "" || bestD > len(name)/2+1 {
		return ""
	}
	return "; did you mean " + best + "?"
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Seed builds a first ledger for review: one shared entry per public IR
// function, with its measured fixtures as evidence, and one remaining entry
// per shell function that decides something, so nothing native starts out
// untracked. Every entry is marked seeded.
func Seed(b *ir.Bundle, cases []*conformance.Case, rep *balance.Report, oracleName string) *Ledger {
	l := &Ledger{Version: 1, Scope: Scope}
	fixtures := map[string]int{}
	for _, c := range cases {
		fixtures[c.Function]++
	}
	for _, f := range b.PublicFuncs() {
		decision := "@" + f.Name
		if a := f.Attr("doc"); a != nil && a.Str != "" {
			decision = a.Str
		}
		evidence := fmt.Sprintf("%d fixture(s) measured from %s (%s) replay on every target that compiles it.", fixtures[f.Name], oracleName, f.Oracle())
		l.Shared = append(l.Shared, &Shared{Decision: decision, Functions: []string{"@" + f.Name}, Evidence: evidence, Seeded: true})
	}
	if rep != nil {
		for _, t := range rep.Targets {
			for _, f := range t.Untracked {
				l.Remaining = append(l.Remaining, &Remaining{
					Decision: fmt.Sprintf("%s shell %s (%d decision(s)): describe what it decides", t.Target, f.Name, f.Decisions),
					Sources:  []string{t.Target + ":" + f.File + ":" + f.Name},
					Evidence: "unreviewed: say why it stays native, or move it into the IR",
					Seeded:   true,
				})
			}
		}
	}
	return l
}
