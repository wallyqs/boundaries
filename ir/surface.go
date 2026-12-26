package ir

import (
	"regexp"
	"sort"
	"strings"
)

// Namespace is the public submodule containing this function. The empty
// string is the package root. Calls inside the IR still use the IR name.
func (f *Func) Namespace() string {
	if a := f.Attr("namespace"); a != nil && a.Kind == LitString {
		return a.Str
	}
	return ""
}

// Surface describes a target's public API. Records maps exported record
// names to their namespace. A missing entry denotes an implementation type.
type Surface struct {
	Namespaces []string
	Records    map[string]string
}

// Public reports whether the named record is exported on this target.
func (s Surface) Public(name string) bool {
	_, ok := s.Records[name]
	return ok
}

// Surface follows public signatures through lists, optionals and fields.
// Records shared between namespaces live at the root. Host signatures and
// function bodies do not constitute a public use. An empty target considers
// all functions, for checking declarations independently of emission.
func (b *Bundle) Surface(target string) Surface {
	s := Surface{Records: make(map[string]string)}
	groups := map[string]bool{}
	var visit func(*Type, string)
	visit = func(t *Type, ns string) {
		for t != nil && (t.Kind == KindList || t.Kind == KindOptional) {
			t = t.Elem
		}
		if t == nil || t.Kind != KindRecord || b.Records[t.Name] == nil {
			return
		}
		if prev, ok := s.Records[t.Name]; ok {
			if prev == ns || prev == "" {
				return
			}
			// A shared record brings its entire field closure to the root.
			ns = ""
		}
		s.Records[t.Name] = ns
		for _, field := range b.Records[t.Name].Fields {
			visit(field.Type, ns)
		}
	}
	for _, r := range b.RecordList() {
		if a := r.Attr("public"); a != nil && a.Bool {
			visit(RecordType(r.Name), "")
		}
	}
	for _, f := range b.FuncList() {
		if !f.Public() {
			continue
		}
		if ts := f.Targets(); target != "" && ts != nil && !contains(ts, target) {
			continue
		}
		ns := f.Namespace()
		if ns != "" {
			groups[ns] = true
		}
		for _, p := range f.Params {
			visit(p.Type, ns)
		}
		visit(f.Ret, ns)
	}
	for ns := range groups {
		s.Namespaces = append(s.Namespaces, ns)
	}
	sort.Strings(s.Namespaces)
	return s
}

// A namespace is used as a package, module, import binding and directory.
// Keep one portable spelling across targets and disallow path components.
var namespaceRE = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z][a-z0-9]*)*$`)

var reservedNamespaces = strings.Fields(`
    internal main shell core dispatch api mod testdata vendor error
    abstract and as assert async await become box break case catch chan class const
    continue crate debugger def default defer del do dyn elif else enum except
    export extends extern false final finally fn for from func function go global
    goto if impl implements import in instanceof interface is let loop macro match
    move mut new nonlocal not null or override package pass priv private protected pub public raise
    range ref return select self static struct super switch this throw trait true
    try type typeof union unsafe unsized use var virtual void where while with yield
`)

func (c *checker) checkSurface() {
	s := c.b.Surface("")
	for _, r := range c.b.RecordList() {
		if a := r.Attr("public"); a != nil && a.Kind == LitBool && !a.Bool && s.Public(r.Name) {
			c.errorf(r.Pos, "private record @%s is reachable from the public API", r.Name)
		}
	}
	// Ruby constants and TypeScript export names drop underscores.
	used := map[string]string{}
	for _, f := range c.b.FuncList() {
		if a := f.Attr("namespace"); a != nil && a.Kind == LitString {
			ns := f.Namespace()
			if !f.Public() {
				c.errorf(f.Pos, "private func @%s cannot declare a namespace", f.Name)
			}
			if !namespaceRE.MatchString(ns) || strings.HasSuffix(ns, "_gen") || contains(reservedNamespaces, ns) {
				c.errorf(f.Pos, "func @%s: invalid or reserved namespace %q", f.Name, ns)
				continue
			}
			key := pascalCase(ns)
			if other, ok := used[key]; ok && other != ns {
				c.errorf(f.Pos, "namespace %q collides with namespace %q", ns, other)
			}
			if c.b.Records[key] != nil {
				c.errorf(f.Pos, "namespace %q collides with record @%s", ns, key)
			}
			used[key] = ns
		}
	}
	for _, f := range c.b.FuncList() {
		if ns, ok := used[pascalCase(f.Name)]; ok {
			c.errorf(f.Pos, "func @%s collides with namespace %q", f.Name, ns)
		}
	}
}
