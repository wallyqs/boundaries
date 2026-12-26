// Package backend compiles a checked BoundariesIR bundle into target
// packages. Each backend emits the generated core (inside region markers), a
// conformance dispatcher, a conformance runner and the package manifests,
// and scaffolds the hand-written shell and package metadata once.
package backend

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/ir"
)

// Target describes one target package as the manifest declares it.
type Target struct {
	Name    string // go, python, typescript, ruby, rust
	Package string // package directory, relative to the project root
	Module  string // module path, crate name, npm name, gem name or distribution name
	Ident   string // the identifier the package uses inside the language
}

// Options configures one emission.
type Options struct {
	Project  string // project name, for manifests and documentation
	Version  string // package version
	Target   Target
	Fixtures string // fixtures directory, relative to the package directory
}

// File is one emitted file, relative to the package directory. Once files
// are scaffolded when absent and never overwritten: they are the shell and
// the package metadata the project owns.
type File struct {
	Path    string
	Content string
	Once    bool
}

// Output is one backend's emission.
type Output struct {
	Files []File
}

func (o *Output) add(path, content string) {
	o.Files = append(o.Files, File{Path: path, Content: content})
}

func (o *Output) once(path, content string) {
	o.Files = append(o.Files, File{Path: path, Content: content, Once: true})
}

// Backend compiles a bundle for one language.
type Backend interface {
	Name() string
	// Emit produces every file of the package.
	Emit(b *ir.Bundle, opts Options) (*Output, error)
	// ConformanceCommand is the argv that runs the package's conformance
	// runner from the package directory against a fixtures directory.
	ConformanceCommand(opts Options, fixturesDir string) []string
	// TestCommand is the argv that runs the package's own test suite.
	TestCommand(opts Options) []string
	// Toolchain names the executable the commands need.
	Toolchain() string
	// GeneratedCore is the path of the generated core file, relative to the
	// package directory, for the provenance audit.
	GeneratedCore(b *ir.Bundle, opts Options) string
	// DefinitionPattern renders the regular expression that matches a
	// definition of the named IR function in this language.
	DefinitionPattern(symbol string, public bool) string
	// Binding spells an IR function in this language.
	Binding(name string, public bool) string
	// HostBinding spells a host capability in this language.
	HostBinding(name string) string
	// HostPattern renders the regular expression that matches a host
	// definition in this language.
	HostPattern(name string) string
	// SourceGlob lists the file suffixes the provenance audit scans.
	SourceSuffixes() []string
}

// Backends is the registry, by name.
var Backends = map[string]Backend{}

func register(b Backend) { Backends[b.Name()] = b }

// Names lists the registered backends in a stable order.
func Names() []string {
	var out []string
	for n := range Backends {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Markers are the region markers every generated core carries.
const (
	MarkerBegin = "boundaries:generated begin"
	MarkerEnd   = "boundaries:generated end"
)

// ---- shared emission helpers ----

type writer struct {
	sb     strings.Builder
	indent int
	unit   string
}

func newWriter(unit string) *writer { return &writer{unit: unit} }

func (w *writer) line(format string, args ...any) {
	if format == "" {
		w.sb.WriteString("\n")
		return
	}
	w.sb.WriteString(strings.Repeat(w.unit, w.indent))
	if len(args) == 0 {
		w.sb.WriteString(format)
	} else {
		fmt.Fprintf(&w.sb, format, args...)
	}
	w.sb.WriteString("\n")
}

func (w *writer) raw(s string) { w.sb.WriteString(s) }

func (w *writer) in()  { w.indent++ }
func (w *writer) out() { w.indent-- }

func (w *writer) String() string { return w.sb.String() }

// funcsFor returns the functions compiled for a target, in bundle order.
func funcsFor(b *ir.Bundle, target string) []*ir.Func {
	var out []*ir.Func
	for _, f := range b.FuncList() {
		if t := f.Targets(); t == nil || containsString(t, target) {
			out = append(out, f)
		}
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// needs tracks which runtime helpers a generated file uses so the prelude
// stays as small as the code needs.
type needs map[string]bool

func (n needs) use(name string) string {
	n[name] = true
	return name
}

func (n needs) sorted() []string {
	var out []string
	for k := range n {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// camel converts snake_case to camelCase; pascal to PascalCase.
func camel(s string) string {
	parts := strings.Split(s, "_")
	var sb strings.Builder
	for i, p := range parts {
		if p == "" {
			continue
		}
		if i == 0 && sb.Len() == 0 {
			sb.WriteString(p)
			continue
		}
		sb.WriteString(strings.ToUpper(p[:1]) + p[1:])
	}
	return sb.String()
}

func pascal(s string) string {
	c := camel(s)
	if c == "" {
		return c
	}
	return strings.ToUpper(c[:1]) + c[1:]
}

// Capabilities is the boundaries-capabilities.json manifest: the public
// surface of a generated package, by IR name and target binding.
type Capabilities struct {
	Project   string            `json:"project"`
	Version   string            `json:"version"`
	Target    string            `json:"target"`
	Package   string            `json:"package"`
	Functions []CapFunction     `json:"functions"`
	Records   []CapRecord       `json:"records"`
	Hosts     []CapHost         `json:"hosts"`
	Notes     map[string]string `json:"notes,omitempty"`
}

// CapFunction describes one function.
type CapFunction struct {
	Name    string   `json:"name"`
	Binding string   `json:"binding"`
	Params  []string `json:"params"`
	Returns string   `json:"returns"`
	Throws  bool     `json:"throws"`
	Public  bool     `json:"public"`
	Oracle  string   `json:"oracle"`
}

// CapRecord describes one record.
type CapRecord struct {
	Name    string            `json:"name"`
	Binding string            `json:"binding"`
	Fields  map[string]string `json:"fields"`
	Order   []string          `json:"order"`
}

// CapHost describes one host capability the shell implements.
type CapHost struct {
	Name    string   `json:"name"`
	Binding string   `json:"binding"`
	Params  []string `json:"params"`
	Returns string   `json:"returns"`
	Throws  bool     `json:"throws"`
	Effect  string   `json:"effect,omitempty"`
}

// Provenance is the boundaries-provenance.json manifest: which files are
// generated, the digest of the generated region, and every symbol the region
// defines. The audit checks the package against it.
type Provenance struct {
	Project   string   `json:"project"`
	Target    string   `json:"target"`
	Core      string   `json:"core"`
	Generated []string `json:"generated"`
	RegionSHA string   `json:"region_sha256"`
	Symbols   []string `json:"symbols"`
	Hosts     []string `json:"hosts"`
}

func capabilities(b *ir.Bundle, opts Options, bind func(string, bool) string, bindRecord func(string) string, bindHost func(string) string) string {
	surface := b.Surface(opts.Target.Name)
	c := Capabilities{Project: opts.Project, Version: opts.Version, Target: opts.Target.Name, Package: opts.Target.Module, Functions: []CapFunction{}, Records: []CapRecord{}, Hosts: []CapHost{}}
	for _, f := range funcsFor(b, opts.Target.Name) {
		cf := CapFunction{Name: f.Name, Binding: qualify(opts.Target.Name, f.Namespace(), bind(f.Name, f.Public())), Returns: f.Ret.String(), Throws: f.Throws, Public: f.Public(), Oracle: f.Oracle(), Params: []string{}}
		for _, p := range f.Params {
			cf.Params = append(cf.Params, p.Name+": "+p.Type.String())
		}
		c.Functions = append(c.Functions, cf)
	}
	for _, r := range b.RecordList() {
		if !surface.Public(r.Name) {
			continue
		}
		cr := CapRecord{Name: r.Name, Binding: qualify(opts.Target.Name, surface.Records[r.Name], bindRecord(r.Name)), Fields: map[string]string{}}
		for _, f := range r.Fields {
			cr.Fields[f.Name] = f.Type.String()
			cr.Order = append(cr.Order, f.Name)
		}
		c.Records = append(c.Records, cr)
	}
	for _, h := range b.HostList() {
		ch := CapHost{Name: h.Name, Binding: bindHost(h.Name), Returns: h.Ret.String(), Throws: h.Throws, Params: []string{}}
		if a := h.Attr("effect"); a != nil {
			ch.Effect = a.Str
		}
		for _, p := range h.Params {
			ch.Params = append(ch.Params, p.Name+": "+p.Type.String())
		}
		c.Hosts = append(c.Hosts, ch)
	}
	out, _ := json.MarshalIndent(c, "", "  ")
	return string(out) + "\n"
}

func (o *Output) addProvenance(opts Options, core, region string, symbols, hosts []string) {
	var generated []string
	for _, f := range o.Files {
		if !f.Once {
			generated = append(generated, f.Path)
		}
	}
	generated = append(generated, "boundaries-provenance.json")
	sum := sha256.Sum256([]byte(region))
	p := Provenance{Project: opts.Project, Target: opts.Target.Name, Core: core, Generated: generated, RegionSHA: hex.EncodeToString(sum[:]), Symbols: symbols, Hosts: hosts}
	if p.Symbols == nil {
		p.Symbols = []string{}
	}
	if p.Hosts == nil {
		p.Hosts = []string{}
	}
	out, _ := json.MarshalIndent(p, "", "  ")
	o.add("boundaries-provenance.json", string(out)+"\n")
}

// region extracts the text between the markers of a generated file.
func Region(content string) (string, bool) {
	start := strings.Index(content, MarkerBegin)
	end := strings.LastIndex(content, MarkerEnd)
	if start < 0 || end < 0 || end < start {
		return "", false
	}
	return content[start:end], true
}

// apiDoc renders the API.md every package carries: the public surface in the
// target's own spelling, with the oracle each function reproduces.
func apiDoc(b *ir.Bundle, opts Options, language string, bind func(string, bool) string, sig func(*ir.Func) string, bindRecord func(string) string, bindField func(string) string, typ func(*ir.Type) string) string {
	w := newWriter("")
	w.line("# %s for %s", opts.Project, language)
	w.line("")
	w.line("Generated by `boundaries compile` from the project's IR. Do not edit: change the IR and recompile. Every function names the oracle code it reproduces; the fixtures under the project's `ir/conformance/` are the measured behaviour each one is held to.")
	w.line("")
	surface := b.Surface(opts.Target.Name)
	if len(surface.Records) > 0 {
		w.line("## Records")
		w.line("")
		for _, r := range b.RecordList() {
			if !surface.Public(r.Name) {
				continue
			}
			w.line("### `%s`", qualify(opts.Target.Name, surface.Records[r.Name], bindRecord(r.Name)))
			w.line("")
			if a := r.Attr("doc"); a != nil {
				w.line("%s", a.Str)
				w.line("")
			}
			w.line("| Field | Type |")
			w.line("| --- | --- |")
			for _, f := range r.Fields {
				w.line("| `%s` | `%s` |", bindField(f.Name), qualifyTypes(surface, opts.Target.Name, typ(f.Type)))
			}
			w.line("")
		}
	}
	w.line("## Functions")
	w.line("")
	for _, f := range funcsFor(b, opts.Target.Name) {
		if !f.Public() {
			continue
		}
		binding := bind(f.Name, true)
		qualified := qualify(opts.Target.Name, f.Namespace(), binding)
		w.line("### `%s`", qualified)
		w.line("")
		w.line("```")
		signature := strings.Replace(sig(f), binding+"(", qualified+"(", 1)
		w.line("%s", qualifyTypes(surface, opts.Target.Name, signature))
		w.line("```")
		w.line("")
		if a := f.Attr("doc"); a != nil {
			w.line("%s", a.Str)
			w.line("")
		}
		w.line("Oracle: `%s`.", f.Oracle())
		w.line("")
	}
	if hosts := b.HostList(); len(hosts) > 0 {
		w.line("## Host capabilities")
		w.line("")
		w.line("The hand-written shell implements these; the generated core calls them and never decides what they do.")
		w.line("")
		for _, h := range hosts {
			eff := ""
			if a := h.Attr("effect"); a != nil {
				eff = " (" + a.Str + ")"
			}
			w.line("- `%s`%s", h.Name, eff)
		}
		w.line("")
	}
	return w.String()
}

// names assigns the target spelling of every IR binding in one function and
// of the temporaries the lowering introduces. Case conversion is lossy (a_1
// and a1 both camel-case to a1, _x to x) and escaping is a suffix that a real
// binding may already spell (len becomes len_, as does %len_), so every
// spelling is checked against the ones already handed out and escaped again
// until it is unique.
type names struct {
	byIR map[string]string
	used map[string]bool
}

func newNames() *names { return &names{byIR: map[string]string{}, used: map[string]bool{}} }

// bind returns the spelling of an IR binding, choosing it on first use. base
// is the converted name; clash reports module symbols, reserved words and
// helper prefixes the spelling must avoid.
func (n *names) bind(irName, base string, clash func(string) bool) string {
	if s, ok := n.byIR[irName]; ok {
		return s
	}
	s := n.fresh(base, clash)
	n.byIR[irName] = s
	return s
}

// fresh reserves a spelling for a compiler temporary.
func (n *names) fresh(base string, clash func(string) bool) string {
	if base == "" {
		base = "v"
	}
	s := base
	for n.used[s] || clash(s) {
		s += "_"
	}
	n.used[s] = true
	return s
}

// unprefix keeps a binding's spelling out of the namespace the runtime
// helpers and compiler temporaries own. Appending an escape would never
// leave it (bnd_x_ still starts with bnd_), so the spelling gains a leading
// v instead: bnd_x becomes v_bnd_x, bndX becomes vBndX.
func unprefix(s, prefix string) string {
	if !strings.HasPrefix(s, prefix) {
		return s
	}
	if !strings.Contains(prefix, "_") {
		return "v" + strings.ToUpper(s[:1]) + s[1:]
	}
	return "v" + s
}

// literalDivisor reports the divisor of an i64 core.div or core.rem when it
// is a literal. The checker rejects a literal 0, so the lowering may drop the
// zero check and, in Python and Ruby, the helper call: a call per division
// measured 2.3x the cost of the inline expression on CPython.
func literalDivisor(e *ir.Expr) (int64, bool) {
	if e.Type == nil || e.Type.Kind != ir.KindI64 || len(e.Args) != 2 {
		return 0, false
	}
	d := e.Args[1]
	if d.IsBinding() || d.Lit == nil || d.Lit.Kind != ir.LitInt || d.Lit.Int == 0 || d.Lit.Int == math.MinInt64 {
		return 0, false
	}
	return d.Lit.Int, true
}

// truncDiv renders truncating division by a non-zero literal in a language
// whose integer division floors (Python //, Ruby /): divide magnitudes and
// restore the sign. a is a binding or literal, so repeating it is free of
// effects. cond and alt spell the conditional (Python "if"/"else", Ruby
// "?"/":").
func truncDiv(a string, c int64, op, cond, alt string) string {
	m := c
	if m < 0 {
		m = -m
	}
	pos, neg := a+" "+op+" "+strconv.FormatInt(m, 10), "-(-"+a+" "+op+" "+strconv.FormatInt(m, 10)+")"
	if c < 0 {
		pos, neg = "-("+pos+")", "(-"+a+" "+op+" "+strconv.FormatInt(m, 10)+")"
	}
	return conditional(a+" >= 0", pos, neg, cond, alt)
}

// truncRem renders the remainder with the dividend's sign, by a non-zero
// literal; its sign does not depend on the divisor's.
func truncRem(a string, c int64, op, cond, alt string) string {
	if c < 0 {
		c = -c
	}
	m := strconv.FormatInt(c, 10)
	return conditional(a+" >= 0", a+" "+op+" "+m, "-(-"+a+" "+op+" "+m+")", cond, alt)
}

func conditional(test, then, els, cond, alt string) string {
	if cond == "if" {
		return "(" + then + " if " + test + " else " + els + ")"
	}
	return "(" + test + " " + cond + " " + then + " " + alt + " " + els + ")"
}
