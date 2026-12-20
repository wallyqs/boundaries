package balance

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Target is one target's balance.
type Target struct {
	Target string `json:"target"`
	// IRDecisions counts the decisions compiled into this target from the
	// IR: core.if, core.loop, core.for, core.select, core.and and core.or.
	IRDecisions int `json:"ir_decisions"`
	// ShellDecisions counts the decisions written natively in the shell;
	// HostDecisions is the part inside host capability implementations,
	// which belong to the shell by design.
	ShellDecisions int     `json:"shell_decisions"`
	HostDecisions  int     `json:"host_decisions"`
	ShellLines     int     `json:"shell_lines"`
	Functions      []*Func `json:"functions"`
	// Untracked are shell functions that decide something and that no
	// `remaining` entry of the ownership ledger accounts for.
	Untracked []*Func `json:"untracked"`
}

// IRShare is the fraction of this target's decisions compiled from the IR;
// ok is false when neither side decides anything yet.
func (t *Target) IRShare() (share float64, ok bool) {
	total := t.IRDecisions + t.ShellDecisions
	if total == 0 {
		return 0, false
	}
	return float64(t.IRDecisions) / float64(total), true
}

// Share renders IRShare as a percentage, or n/a.
func (t *Target) Share() string {
	s, ok := t.IRShare()
	if !ok {
		return "n/a"
	}
	return fmt.Sprintf("%.0f%%", 100*s)
}

// Candidate is a shell function, by normalized name, that decides
// something in one or more targets: the natural next decision to move into
// the IR, most valuable when several targets each re-implement it.
type Candidate struct {
	Name      string           `json:"name"`
	Targets   map[string]*Func `json:"targets"`
	Decisions int              `json:"decisions"`
	Score     int              `json:"score"`
	// Divergent marks re-implementations whose decision counts differ
	// widely between targets: a likely behavioural difference, not only
	// duplicated effort.
	Divergent bool `json:"divergent"`
	Tracked   bool `json:"tracked"`
}

// Report is the balance of every target.
type Report struct {
	Targets    []*Target    `json:"targets"`
	Candidates []*Candidate `json:"candidates"`
}

// Tracker reports whether the ownership ledger lists a shell function as a
// remaining native decision.
type Tracker func(target, file, name string) bool

// Analyze measures every target's package against the IR.
func Analyze(m *manifest.Manifest, b *ir.Bundle, targets []string, tracked Tracker) (*Report, error) {
	if tracked == nil {
		tracked = func(string, string, string) bool { return false }
	}
	rep := &Report{}
	for _, name := range targets {
		be := backend.Backends[name]
		t, ok := m.Targets[name]
		if be == nil || !ok {
			continue
		}
		tb := &Target{Target: name, IRDecisions: IRDecisions(b, name)}
		fns, lines, err := shellFuncs(m.Path(t.Package), name, be)
		if err != nil {
			return nil, err
		}
		tb.ShellLines = lines
		hosts := map[string]bool{}
		for _, h := range b.HostList() {
			hosts[be.HostBinding(h.Name)] = true
		}
		core := coreCalls(b, name, be)
		for _, f := range fns {
			f.Calls = core(f.body)
			switch {
			case hosts[f.Name]:
				f.Kind = "host"
			case f.Kind == "file":
			case f.Name == "main":
				f.Kind = "entry"
			case len(f.Calls) > 0:
				f.Kind = "wrapper"
			case f.Decisions > 0:
				f.Kind = "logic"
			default:
				f.Kind = "glue"
			}
			tb.ShellDecisions += f.Decisions
			if f.Kind == "host" {
				tb.HostDecisions += f.Decisions
			}
			if f.Decisions > 0 && f.Kind != "host" && f.Kind != "entry" && !tracked(name, f.File, f.Name) {
				tb.Untracked = append(tb.Untracked, f)
			}
		}
		tb.Functions = fns
		rep.Targets = append(rep.Targets, tb)
	}
	rep.Candidates = candidates(rep.Targets, tracked)
	return rep, nil
}

// IRDecisions counts the decisions of the functions compiled for a target.
func IRDecisions(b *ir.Bundle, target string) int {
	n := 0
	var walk func([]ir.Stmt)
	walk = func(stmts []ir.Stmt) {
		for _, s := range stmts {
			switch s := s.(type) {
			case *ir.AssignStmt:
				switch s.Expr.Op {
				case "core.select", "core.and", "core.or":
					n++
				}
			case *ir.IfStmt:
				n++
				walk(s.Then)
				walk(s.Else)
			case *ir.LoopStmt:
				n++
				walk(s.Body)
			case *ir.ForStmt:
				n++
				walk(s.Body)
			}
		}
	}
	for _, f := range b.FuncList() {
		if ts := f.Targets(); ts != nil && !contains(ts, target) {
			continue
		}
		walk(f.Body)
	}
	return n
}

// shellFuncs walks a package for authored source: files of the target's
// language that carry no generated marker and are not tests.
func shellFuncs(dir, target string, be backend.Backend) ([]*Func, int, error) {
	var out []*Func
	lines := 0
	skipDir := map[string]bool{"node_modules": true, "target": true, ".build": true, "__pycache__": true, "dist": true, "tests": true, "test": true, "spec": true, ".git": true, "vendor": true}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && skipDir[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !hasSuffix(path, be.SourceSuffixes()) || isTest(d.Name()) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		src := string(data)
		if IsGenerated(src) {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		lines += strings.Count(src, "\n")
		out = append(out, Extract(target, filepath.ToSlash(rel), src)...)
		return nil
	})
	if os.IsNotExist(err) {
		return nil, 0, nil
	}
	return out, lines, err
}

// IsGenerated reports whether a source file is emitted by boundaries
// compile, whose header every generated file carries.
func IsGenerated(src string) bool {
	head := src
	if len(head) > 600 {
		head = head[:600]
	}
	return strings.Contains(head, "Code generated by boundaries compile")
}

func isTest(name string) bool {
	return strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py") ||
		strings.HasSuffix(name, "_test.rb") || strings.HasSuffix(name, "_spec.rb") || strings.HasSuffix(name, ".test.ts") || strings.HasSuffix(name, ".spec.ts")
}

func hasSuffix(path string, suffixes []string) bool {
	for _, s := range suffixes {
		if strings.HasSuffix(path, s) {
			return true
		}
	}
	return false
}

// coreCalls returns a function listing the generated-core functions a body
// calls, by the target's spelling of every public IR function.
func coreCalls(b *ir.Bundle, target string, be backend.Backend) func(string) []string {
	type binding struct {
		ir string
		re *regexp.Regexp
	}
	var bs []binding
	for _, f := range b.FuncList() {
		if !f.Public() {
			continue
		}
		if ts := f.Targets(); ts != nil && !contains(ts, target) {
			continue
		}
		bs = append(bs, binding{f.Name, regexp.MustCompile(`\b` + regexp.QuoteMeta(be.Binding(f.Name, true)) + `\s*\(`)})
	}
	return func(body string) []string {
		var out []string
		for _, x := range bs {
			if x.re.MatchString(body) {
				out = append(out, "@"+x.ir)
			}
		}
		return out
	}
}

var camelBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)

// Normalize spells a function name the same way across targets: snake
// case, without Ruby's ?/! suffixes.
func Normalize(name string) string {
	name = strings.TrimRight(name, "?!=")
	name = camelBoundary.ReplaceAllString(name, "${1}_$2")
	return strings.Trim(strings.ToLower(name), "_")
}

func candidates(targets []*Target, tracked Tracker) []*Candidate {
	byName := map[string]*Candidate{}
	for _, t := range targets {
		for _, f := range t.Functions {
			if f.Decisions == 0 || f.Kind == "host" || f.Kind == "entry" || f.Kind == "file" {
				continue
			}
			key := Normalize(f.Name)
			c := byName[key]
			if c == nil {
				c = &Candidate{Name: key, Targets: map[string]*Func{}, Tracked: true}
				byName[key] = c
			}
			if prev := c.Targets[t.Target]; prev == nil || f.Decisions > prev.Decisions {
				c.Targets[t.Target] = f
			}
			if !tracked(t.Target, f.File, f.Name) {
				c.Tracked = false
			}
		}
	}
	var out []*Candidate
	for _, c := range byName {
		lo, hi := -1, 0
		for _, f := range c.Targets {
			c.Decisions += f.Decisions
			if lo < 0 || f.Decisions < lo {
				lo = f.Decisions
			}
			if f.Decisions > hi {
				hi = f.Decisions
			}
		}
		c.Score = c.Decisions * len(c.Targets)
		c.Divergent = len(c.Targets) > 1 && hi >= 3 && hi >= 2*lo
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Render prints the report for people.
func (r *Report) Render(top int) string {
	var sb strings.Builder
	sb.WriteString("Decisions compiled from the IR against decisions written in each shell. A measurement, not ownership: the ledger (boundaries ownership) records which decisions are shared and why the rest stay native.\n\n")
	sb.WriteString("target       IR   shell  (host)  IR share  shell lines  untracked\n")
	for _, t := range r.Targets {
		fmt.Fprintf(&sb, "%-11s %4d  %5d  %6d  %8s  %11d  %9d\n", t.Target, t.IRDecisions, t.ShellDecisions, t.HostDecisions, t.Share(), t.ShellLines, len(t.Untracked))
	}
	for _, t := range r.Targets {
		if len(t.Untracked) == 0 {
			continue
		}
		fmt.Fprintf(&sb, "\n%s: shell decisions the ledger does not account for\n", t.Target)
		for _, f := range t.Untracked {
			fmt.Fprintf(&sb, "  %s:%d %s (%s, %d decision(s))\n", f.File, f.Line, f.Name, f.Kind, f.Decisions)
		}
	}
	if len(r.Candidates) > 0 {
		sb.WriteString("\nCandidates to move into the IR, most re-implemented first\n")
		for i, c := range r.Candidates {
			if top > 0 && i >= top {
				fmt.Fprintf(&sb, "  ... %d more (--top 0 lists all)\n", len(r.Candidates)-top)
				break
			}
			var parts []string
			for _, t := range sortedKeys(c.Targets) {
				parts = append(parts, fmt.Sprintf("%s %d", t, c.Targets[t].Decisions))
			}
			flags := ""
			if c.Divergent {
				flags += "  DIVERGENT"
			}
			if c.Tracked {
				flags += "  (in the ledger)"
			}
			fmt.Fprintf(&sb, "  %-32s %s%s\n", c.Name, strings.Join(parts, ", "), flags)
		}
	}
	return sb.String()
}

func sortedKeys(m map[string]*Func) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
