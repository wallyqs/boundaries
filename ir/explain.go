package ir

import (
	"fmt"
	"sort"
	"strings"
)

// Explain renders a low-token summary of a symbol: its signature, provenance,
// what it calls and what calls it, and the records it touches. It is for an
// agent that needs to know what a function is without reading its body.
func Explain(b *Bundle, name string) (string, error) {
	var sb strings.Builder
	if d := b.Declarations[name]; d != nil {
		formatDialect(&sb, d)
		return sb.String(), nil
	}
	if r := b.Records[name]; r != nil {
		vis := "private"
		if ns, ok := b.Surface("").Records[r.Name]; ok {
			vis = "public"
			if ns != "" {
				vis += " in " + ns
			}
		}
		fmt.Fprintf(&sb, "record @%s (%s, %s)\n", r.Name, vis, r.Pos)
		for _, f := range r.Fields {
			fmt.Fprintf(&sb, "  %s: %s\n", f.Name, f.Type)
		}
		var users []string
		for _, f := range b.FuncList() {
			if usesRecord(f, r.Name) {
				users = append(users, "@"+f.Name)
			}
		}
		sort.Strings(users)
		if len(users) > 0 {
			fmt.Fprintf(&sb, "  used by: %s\n", strings.Join(users, ", "))
		}
		return sb.String(), nil
	}
	if h := b.Hosts[name]; h != nil {
		fmt.Fprintf(&sb, "host @%s(%s) -> %s%s (%s)\n", h.Name, formatParams(h.Params), h.Ret, throwsText(h.Throws), h.Pos)
		if a := h.Attr("effect"); a != nil {
			fmt.Fprintf(&sb, "  effect: %s\n", a.Str)
		}
		if a := h.Attr("doc"); a != nil {
			fmt.Fprintf(&sb, "  %s\n", a.Str)
		}
		fmt.Fprintf(&sb, "  implemented by the shell of every target\n")
		fmt.Fprintf(&sb, "  called by: %s\n", joinOrNone(callers(b, name)))
		return sb.String(), nil
	}
	f := b.Funcs[name]
	if f == nil {
		return "", fmt.Errorf("no symbol @%s%s", name, suggestSymbol(b, name))
	}
	vis := "public"
	if !f.Public() {
		vis = "private"
	} else if ns := f.Namespace(); ns != "" {
		vis += " in " + ns
	}
	fmt.Fprintf(&sb, "func @%s(%s) -> %s%s (%s, %s)\n", f.Name, formatParams(f.Params), f.Ret, throwsText(f.Throws), vis, f.Pos)
	fmt.Fprintf(&sb, "  oracle: %s\n", f.Oracle())
	if t := f.Targets(); t != nil {
		fmt.Fprintf(&sb, "  targets: %s\n", strings.Join(t, ", "))
	}
	if a := f.Attr("doc"); a != nil {
		fmt.Fprintf(&sb, "  %s\n", a.Str)
	}
	stats := bodyStats(f.Body)
	fmt.Fprintf(&sb, "  body: %d statements, %d branches, %d loops, %d locals\n", stats.stmts, stats.ifs, stats.loops, len(f.Locals))
	fmt.Fprintf(&sb, "  calls: %s\n", joinOrNone(f.Callees()))
	if b.Links != nil {
		effects, err := b.Links.Effects(name)
		if err != nil {
			return "", err
		}
		for _, e := range effects {
			fmt.Fprintf(&sb, "  requires %s via @%s\n", e.Name, strings.Join(e.Chain, " -> @"))
		}
	}
	fmt.Fprintf(&sb, "  called by: %s\n", joinOrNone(callers(b, name)))
	if recs := recordsUsed(f); len(recs) > 0 {
		fmt.Fprintf(&sb, "  records: %s\n", strings.Join(recs, ", "))
	}
	return sb.String(), nil
}

func joinOrNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

type stats struct{ stmts, ifs, loops int }

func bodyStats(stmts []Stmt) stats {
	var st stats
	walkStmts(stmts, func(s Stmt) {
		st.stmts++
		switch s.(type) {
		case *IfStmt:
			st.ifs++
		case *LoopStmt, *ForStmt:
			st.loops++
		}
	})
	return st
}

// Callees returns the distinct direct @function and @host calls in lexical name order.
func (f *Func) Callees() []string {
	seen := map[string]bool{}
	var out []string
	walkExprs(f.Body, func(e *Expr) {
		if e.Op == "core.call" && !seen[e.Callee] {
			seen[e.Callee] = true
			out = append(out, "@"+e.Callee)
		}
	})
	sort.Strings(out)
	return out
}

func callers(b *Bundle, name string) []string {
	var out []string
	for _, f := range b.FuncList() {
		found := false
		walkExprs(f.Body, func(e *Expr) {
			if e.Op == "core.call" && e.Callee == name {
				found = true
			}
		})
		if found {
			out = append(out, "@"+f.Name)
		}
	}
	sort.Strings(out)
	return out
}

func usesRecord(f *Func, name string) bool {
	for _, p := range f.Params {
		if contains(recordNames(p.Type), name) {
			return true
		}
	}
	if contains(recordNames(f.Ret), name) {
		return true
	}
	found := false
	walkExprs(f.Body, func(e *Expr) {
		if e.Op == "core.record" && e.Callee == name {
			found = true
		}
		if e.Type != nil && contains(recordNames(e.Type), name) {
			found = true
		}
	})
	return found
}

func recordsUsed(f *Func) []string {
	seen := map[string]bool{}
	add := func(t *Type) {
		for _, n := range recordNames(t) {
			seen[n] = true
		}
	}
	for _, p := range f.Params {
		add(p.Type)
	}
	add(f.Ret)
	walkExprs(f.Body, func(e *Expr) {
		if e.Op == "core.record" {
			seen[e.Callee] = true
		}
		if e.Type != nil {
			add(e.Type)
		}
	})
	var out []string
	for n := range seen {
		out = append(out, "@"+n)
	}
	sort.Strings(out)
	return out
}

// Callees returns the functions and hosts a function calls, by name.
func Callees(f *Func) []string {
	var out []string
	for _, c := range f.Callees() {
		out = append(out, strings.TrimPrefix(c, "@"))
	}
	return out
}
