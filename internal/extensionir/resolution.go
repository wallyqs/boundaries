package extensionir

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// A port is a trusted implementation of a single primitive. Requiring
// the grant separately prevents a witness, rule or callback granting it.
// Pure ports and platform services need an existing implementation too.
type Port struct {
	Kind           string `json:"kind"`
	Grant          string `json:"grant,omitempty"`
	Implementation string `json:"implementation"`
}

// An inventory is deliberately independent of any caller or solution.
// It cannot contain a call order, condition, argument value or answer.
type Registry struct {
	Ports  map[string]Port
	Grants map[string]bool
}

type Obligation struct {
	File           string `json:"file"`
	Line           int    `json:"line"`
	Procedure      string `json:"via"`
	Target         string `json:"target"`
	Role           string `json:"role"`
	Need           string `json:"needs,omitempty"`
	Implementation string `json:"primitive,omitempty"`
}

type Resolution struct {
	Reachable []string     `json:"reachable"`
	Uses      []Obligation `json:"operations"`
	Gaps      []Obligation `json:"prerequisites,omitempty"`
}

func (r Registry) check(target string, p Port) error {
	if p.Implementation == "" || target == "" {
		return errors.New("missing implementation")
	}
	switch p.Kind {
	case "sdk":
		if target != p.Grant {
			return errors.New("operation must require its own grant")
		}
	case "pure", "system", "adapter":
	default:
		return fmt.Errorf("unknown operation class %q", p.Kind)
	}
	if p.Grant != "" && !r.Grants[p.Grant] {
		return fmt.Errorf("missing grant for %s", p.Grant)
	}
	return nil
}

// Resolve checks every transitive dependency, including callbacks on a
// granted call. A recognized adapter can subsume a local implementation,
// but an unrelated same-named selector cannot act as a primitive.
func (r Registry) Resolve(d Dependencies, root string) Resolution {
	var out Resolution
	addGap := func(o Obligation, need string) { o.Need = need; out.Gaps = append(out.Gaps, o) }
	procs := map[string]Procedure{}
	for _, f := range d.Procedures {
		if _, dup := procs[f.Name]; dup || f.Name == "" || f.Line <= 0 || f.File == "" {
			addGap(Obligation{Target: f.Name}, "ambiguous procedure")
			continue
		}
		procs[f.Name] = f
	}
	seen := map[string]bool{}
	todo := []string{root}
	for len(todo) > 0 {
		id := todo[0]
		todo = todo[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		p, ok := procs[id]
		if !ok {
			addGap(Obligation{Target: id}, "missing declaration")
			continue
		}
		out.Reachable = append(out.Reachable, id)
		for _, e := range p.Edges {
			row := Obligation{File: p.File, Line: e.Line, Procedure: id, Target: e.Target, Role: e.Role}
			local := e.Role == "helper" || e.Role == "helper-value"
			switch {
			case e.Line < p.Line:
				addGap(row, "invalid call site")
				continue
			case e.Role == "indirect":
				addGap(row, "resolve indirect call")
				continue
			case !local && e.Role != "external" && e.Role != "external-value":
				addGap(row, "unclassified call")
				continue
			}
			port, ok := r.Ports[e.Target]
			if local && (!ok || port.Kind != "adapter") {
				todo = append(todo, e.Target)
				continue
			}
			if !ok {
				if !r.Grants[e.Target] {
					addGap(row, "unclassified external operation")
				} else {
					addGap(row, "typed lowering")
				}
				continue
			}
			if err := r.check(e.Target, port); err != nil {
				addGap(row, err.Error())
				continue
			}
			row.Implementation = port.Implementation
			out.Uses = append(out.Uses, row)
		}
	}
	for _, why := range d.Unresolved {
		addGap(Obligation{Target: why}, "incomplete call graph")
	}
	// Missing grants and unknown edges precede implementation problems.
	rank := func(o Obligation) int {
		switch {
		case strings.HasPrefix(o.Need, "missing grant"):
			return 0
		case o.Need == "unclassified external operation":
			return 1
		case o.Need == "typed lowering":
			return 3
		default:
			return 2
		}
	}
	slices.SortStableFunc(out.Gaps, func(a, b Obligation) int { return cmp.Compare(rank(a), rank(b)) })
	return out
}

func (r Resolution) Ready() error {
	if len(r.Gaps) > 0 {
		o := r.Gaps[0]
		return fmt.Errorf("%s: %s at %s:%d", o.Need, o.Target, o.File, o.Line)
	}
	if len(r.Reachable) == 0 || len(r.Uses) == 0 {
		return errors.New("empty execution proof")
	}
	return nil
}
