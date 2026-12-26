package backend

import (
	"regexp"
	"strings"

	"github.com/wallyqs/boundaries.dev/ir"
)

// Public bindings include their namespace. Inside the core all functions
// still refer directly to one another, including across public namespaces.
func qualify(target, ns, binding string) string {
	if ns == "" {
		return binding
	}
	switch target {
	case "rust":
		return ns + "::" + binding
	case "ruby":
		// The Ruby binding already includes the enclosing module.
		if i := strings.IndexAny(binding, ".:"); i >= 0 {
			return binding[:i] + "::" + pascal(ns) + binding[i:]
		}
		return pascal(ns) + "::" + binding
	case "typescript":
		return camel(ns) + "." + binding
	}
	return ns + "." + binding
}

// Qualify record names in rendered signatures without rewriting a name
// that is only a substring of a different type (Node and SyntaxNode).
var recordToken = regexp.MustCompile(`\b[A-Z][a-zA-Z0-9]*\b`)

func qualifyTypes(s ir.Surface, target, sig string) string {
	return recordToken.ReplaceAllStringFunc(sig, func(name string) string {
		return qualify(target, s.Records[name], name)
	})
}

// exportsFor lists a module's records and functions in declaration order.
func exportsFor(b *ir.Bundle, s ir.Surface, target, ns string) (records, functions []string) {
	for _, r := range b.RecordList() {
		if owner, ok := s.Records[r.Name]; ok && owner == ns {
			records = append(records, r.Name)
		}
	}
	for _, f := range funcsFor(b, target) {
		if f.Public() && f.Namespace() == ns {
			functions = append(functions, Backends[target].Binding(f.Name, true))
		}
	}
	return records, functions
}

// hostRecords lists the record dependencies of host signatures, including
// implementation-only records that a shell may have to construct.
func hostRecords(b *ir.Bundle) []string {
	seen := map[string]bool{}
	var names []string
	var visit func(t *ir.Type)
	visit = func(t *ir.Type) {
		for t.Kind == ir.KindList || t.Kind == ir.KindOptional {
			t = t.Elem
		}
		if t.Kind == ir.KindRecord && !seen[t.Name] {
			seen[t.Name] = true
			names = append(names, t.Name)
			for _, field := range b.Records[t.Name].Fields {
				visit(field.Type)
			}
		}
	}
	for _, h := range b.HostList() {
		for _, p := range h.Params {
			visit(p.Type)
		}
		visit(h.Ret)
	}
	return names
}
