package learn

import (
	"fmt"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/ir"
)

// Narrow repairs of a large entry point need not retranscribe unrelated
// branches. An edit is a model reply format, never syntax accepted by IR.
// Match whole, unique lines in the selected function's body only, then
// parse the complete function again. No paths or line offsets come from
// the model. The ordinary splice, checker and runners still apply.
func (h *draftHistory) editBody(name, edit string) (string, error) {
	if h == nil || h.best == nil || name == "" || name != h.editScope {
		return "", fmt.Errorf("edits must target the selected function in the current repair")
	}
	base, err := parseDraft(h.best.Block)
	if err != nil {
		return "", err
	}
	var fn *ir.Func
	for _, d := range base.Decls {
		if f, ok := d.(*ir.Func); ok && f.Name == name {
			fn = f
			break
		}
	}
	if fn == nil {
		return "", fmt.Errorf("no function @%s in the current draft", name)
	}
	text := strings.TrimSpace(draftDeclarations([]ir.Decl{fn}))
	lines := strings.Split(text, "\n")
	header := slices.IndexFunc(lines, func(line string) bool {
		return strings.HasPrefix(strings.TrimSpace(line), "func @"+name+"(")
	})
	if header < 0 || len(lines) < header+2 || strings.TrimSpace(lines[len(lines)-1]) != "}" {
		return "", fmt.Errorf("cannot locate body of @%s", name)
	}
	body := lines[header+1 : len(lines)-1]
	rest := strings.Split(strings.TrimSpace(edit), "\n")
	take := func(marker string) ([]string, error) {
		for i, line := range rest {
			switch strings.TrimSpace(line) {
			case marker:
				part := rest[:i]
				rest = rest[i+1:]
				return part, nil
			case "// old", "// new", "// end":
				return nil, fmt.Errorf("expected %s before %s", marker, line)
			}
		}
		return nil, fmt.Errorf("missing %s in @%s edit", marker, name)
	}
	changes := 0
	for len(rest) > 0 && strings.TrimSpace(rest[0]) == "// old" {
		if changes >= 4 {
			return "", fmt.Errorf("limit a repair to four replacements")
		}
		rest = rest[1:]
		old, err := take("// new")
		if err != nil {
			return "", err
		}
		replacement, err := take("// end")
		if err != nil {
			return "", err
		}
		if len(old) == 0 || strings.Trim(strings.Join(old, ""), " \t\n\r{}") == "" {
			return "", fmt.Errorf("include a unique, nonempty span of complete original lines")
		}
		pos := -1
		for i := 0; i+len(old) <= len(body); i++ {
			if slices.EqualFunc(body[i:i+len(old)], old, func(a, b string) bool { return strings.TrimSpace(a) == strings.TrimSpace(b) }) {
				if pos >= 0 {
					return "", fmt.Errorf("ambiguous text in @%s, include more context in // old", name)
				}
				pos = i
			}
		}
		if pos < 0 {
			return "", fmt.Errorf("no match in @%s for %q, copy complete lines from the draft", name, clipTraceText(strings.TrimSpace(old[0]), 120))
		}
		body = slices.Replace(body, pos, pos+len(old), replacement...)
		changes++
		for len(rest) > 0 && strings.TrimSpace(rest[0]) == "" {
			rest = rest[1:]
		}
		// A repeated header is harmless only for the same function.
		if len(rest) > 0 && strings.HasPrefix(strings.TrimSpace(rest[0]), "// edit @") {
			if strings.TrimSpace(rest[0]) != "// edit @"+name || len(rest) < 2 || strings.TrimSpace(rest[1]) != "// old" {
				return "", fmt.Errorf("each replacement must target @%s and start with // old", name)
			}
			rest = rest[1:]
		}
	}
	if changes == 0 {
		return "", fmt.Errorf("expected // old, // new and // end on separate lines")
	}
	complete := strings.Join(lines[:header+1], "\n") + "\n" + strings.Join(body, "\n") + "\n}"
	updated, err := parseDraft(complete)
	if err != nil {
		return "", err
	}
	if len(updated.Decls) != 1 {
		return "", fmt.Errorf("a replacement must stay inside @%s", name)
	}
	revised, ok := updated.Decls[0].(*ir.Func)
	if !ok || revised.Name != name {
		return "", fmt.Errorf("edit changed the declaration of @%s", name)
	}
	if len(rest) > 0 {
		additions, err := parseDraft(strings.Join(rest, "\n"))
		if err != nil {
			return "", err
		}
		updated.Decls = append(updated.Decls, additions.Decls...)
	}
	return mergeDraftPatch(base, updated, fn)
}
