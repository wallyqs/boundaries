package synthesis

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
)

// FlagRef identifies a public flag and the parser that declares it.
// Its registration is evidence for follow-up, never permission to use it.
// Keep only canonical names. Defaults, environment values and help text
// have no place in the model's list of gaps.
type FlagRef struct {
	Owner string `json:"owner"`
	Name  string `json:"name"`
}

// FlagFollowUp groups the same registration across canonical command leaves.
type FlagFollowUp struct {
	FlagRef
	Commands []string `json:"commands"`
}

func FlagFollowUps(gaps map[string][]FlagRef) []FlagFollowUp {
	groups := map[FlagRef][]string{}
	for id, flags := range gaps {
		for _, f := range flags {
			groups[f] = append(groups[f], id)
		}
	}
	var result []FlagFollowUp
	for gap, ids := range groups {
		slices.Sort(ids)
		result = append(result, FlagFollowUp{gap, slices.Compact(ids)})
	}
	slices.SortFunc(result, func(a, b FlagFollowUp) int {
		return cmp.Or(cmp.Compare(len(b.Commands), len(a.Commands)), strings.Compare(a.Owner, b.Owner), strings.Compare(a.Name, b.Name))
	})
	return result
}

type flagOption struct {
	Name     string `json:"name"`
	Hidden   bool   `json:"hidden"`
	Type     string `json:"type"`
	Short    int    `json:"short"`
	Required bool   `json:"required"`
	Boolean  bool   `json:"boolean"`
}

type flagRegistration struct {
	Aliases []string     `json:"aliases"`
	Flags   []flagOption `json:"flags"`
	Globals []flagOption `json:"globals"`
	Args    []flagOption `json:"args"`
}

func readFlags(r *Route) flagRegistration {
	var reg flagRegistration
	if r == nil || json.Unmarshal(r.Registration, &reg) != nil {
		return flagRegistration{}
	}
	return reg
}

type flagScopes struct {
	root   []flagOption
	groups map[string]*Route
}

func (c *Catalog) flagScopes() flagScopes {
	s := flagScopes{root: readFlags(c.Application).Flags, groups: map[string]*Route{}}
	for i := range c.Routes {
		if r := &c.Routes[i]; r.Group {
			s.groups[r.Name] = r
		}
	}
	return s
}

// Prefer the closest declaration, including hidden overrides. A positional
// argument with the same name cannot establish coverage of an inherited flag.
func (s flagScopes) each(r Route, reg flagRegistration, yield func(string, flagOption)) {
	seen := map[string]bool{}
	add := func(owner string, flags []flagOption) {
		for _, f := range flags {
			if f.Name == "" || seen[f.Name] {
				continue
			}
			seen[f.Name] = true
			yield(owner, f)
		}
	}
	add(r.ID, reg.Flags)
	for path := r.Name; ; {
		i := strings.LastIndexByte(path, ' ')
		if i < 0 {
			break
		}
		path = path[:i]
		if parent := s.groups[path]; parent != nil {
			add(parent.ID, readFlags(parent).Flags)
		}
	}
	add(ApplicationID, s.root)
	add(ApplicationID, reg.Globals)
}

func (s flagScopes) outside(r Route, inputs map[string]string) []FlagRef {
	reg := readFlags(&r)
	var gaps []FlagRef
	s.each(r, reg, func(owner string, f flagOption) {
		positional := slices.ContainsFunc(reg.Args, func(a flagOption) bool { return a.Name == f.Name })
		if !f.Hidden && (inputs[f.Name] == "" || positional) {
			gaps = append(gaps, FlagRef{owner, f.Name})
		}
	})
	return gaps
}

// RegisteredFlags includes inherited options even before the project has
// proposed an adapter. This lets a scoped measurement review see them.
func (c *Catalog) RegisteredFlags(id string) []FlagRef {
	if c == nil || c.Surface != "cli" || id == ApplicationID {
		return nil
	}
	if r := c.Lookup(id); r != nil && !r.Group {
		return c.flagScopes().outside(*r, nil)
	}
	return nil
}

// SupportingCalls are leads for inspecting shared setup. The call graph
// alone cannot prove which option reaches a particular call.
func SupportingCalls(uses []HostUse) []HostUse {
	var calls []HostUse
	for _, u := range uses {
		if u.Supporting {
			calls = append(calls, u)
		}
	}
	return calls
}

// UnboundFlags joins the application, parent groups and leaf registration
// with the current profile or proposed ports. A parser can recognize a flag
// even when the action rejects it. Keep this separate from route identity,
// acceptance and blockers for the narrower branch.
func (c *Catalog) UnboundFlags() map[string][]FlagRef {
	if c.Surface != "cli" {
		return nil
	}
	scopes := c.flagScopes()
	result := map[string][]FlagRef{}
	for _, r := range c.Routes {
		if r.Group || r.Runtime != nil && r.Runtime.ValidationOnly {
			continue
		}
		inputs := r.Inputs
		if r.Profile == "" {
			offer, ok := c.Offers[r.ID]
			if !ok {
				continue
			}
			inputs = offer.Inputs
		}
		gaps := slices.DeleteFunc(scopes.outside(r, inputs), func(f FlagRef) bool {
			return slices.ContainsFunc(r.Extensions, func(b FlagBinding) bool { return b.Source == f.ID() })
		})
		if len(gaps) > 0 {
			result[r.ID] = gaps
		}
	}
	return result
}
