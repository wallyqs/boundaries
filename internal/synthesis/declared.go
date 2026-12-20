package synthesis

import (
	"path"
	"slices"
	"strings"
)

// Declaration is one public symbol a project inventory lists for an oracle
// no source analyzer reads (a C library, a command line tool). It carries
// the contract inventory's fields.
type Declaration struct {
	ID        string
	Kind      string
	Signature string
	Source    string
	Line      int
}

// declaredSurfaces maps an inventory kind to the surface it is measured on.
// An unknown kind is a library symbol marked uncertain.
var declaredSurfaces = map[string]string{
	"func": "library", "function": "library", "method": "library",
	"option": "cli", "flag": "cli", "command": "cli",
}

// Declare adds the operations a project inventory declares when no source
// analyzer found any. The analyzer blocker is dropped once at least one
// operation is declared; evidence is indexed as for analyzed operations.
// Declarations never establish executable support.
func (inv *Inventory) Declare(decls []Declaration, files map[string][]string) {
	if len(inv.Operations) > 0 || len(decls) == 0 {
		return
	}
	seen := map[string]bool{}
	for _, d := range decls {
		if d.ID == "" || seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		surface, ok := declaredSurfaces[d.Kind]
		if !ok {
			surface = "library"
		}
		lang := map[string]string{".go": "go", ".py": "python", ".rs": "rust", ".ts": "typescript", ".rb": "ruby", ".js": "javascript", ".c": "c", ".h": "c", ".cpp": "cpp", ".java": "java"}[path.Ext(d.Source)]
		o := Operation{
			Location:     Location{Source: d.Source, Line: d.Line},
			ID:           surface + ":" + d.ID,
			Surface:      surface,
			Language:     lang,
			Name:         d.ID,
			Signature:    d.Signature,
			Observations: observations[surface],
		}
		if !ok {
			o.Uncertain = "project inventory kind " + d.Kind + " has no known surface"
		}
		inv.Operations = append(inv.Operations, o)
	}
	inv.Blockers = slices.DeleteFunc(inv.Blockers, func(b string) bool {
		return strings.HasPrefix(b, "no public interface analyzer matched")
	})
	inv.findEvidence(files)
}
