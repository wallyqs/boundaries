package synthesis

import (
	"fmt"
	"slices"

	"github.com/wallyqs/boundaries.dev/contract"
)

// ConsumerProjection describes a value observed at a host boundary, never
// the settings object or the return type of the mixed helper itself.
type ConsumerProjection struct {
	Source    string       `json:"source"`
	Port      string       `json:"port"`
	Caller    ActionHelper `json:"caller"`
	Origin    string       `json:"origin"`
	Field     string       `json:"field"`
	Read      CallSite     `json:"read"`
	Transform CallSite     `json:"transform"`
	Observe   CallSite     `json:"observe"`
	API       string       `json:"api"`
	Signature string       `json:"signature"`
	Decision  Decision     `json:"decision"`
}

func (c *Catalog) Projection(id string) *ConsumerProjection {
	for i := range c.Projections {
		if c.Projections[i].Source == id {
			return &c.Projections[i]
		}
	}
	return nil
}

// Require the field read, transform and consumer in the same pinned
// function and reachable command. A proposal cannot select a field
// just because another command reads it from the same global.
func (p ConsumerProjection) matches(uses []DependencyUse) bool {
	var read, transform, observe int
	for _, u := range uses {
		if u.Caller != p.Caller || u.Callback || u.Deferred || u.Site.Source != p.Caller.Source || u.Site.Line < p.Caller.Line {
			continue
		}
		switch u.Site {
		case p.Read:
			if u.Role == ConfigurationUse && !u.Write && u.Origin == p.Origin && u.Field == p.Field && u.Declaration != nil {
				read++
			}
		case p.Transform:
			if u.Role == DecisionUse {
				transform++
			}
		case p.Observe:
			if u.Role == EffectUse && u.API == p.API && u.Signature != "" {
				observe++
			}
		}
	}
	return read == 1 && transform == 1 && observe == 1
}

func (c *Catalog) checkProjections() error {
	seen := map[string]bool{}
	for _, p := range c.Projections {
		d := p.Decision
		i := slices.IndexFunc(c.FlagSources, func(f FlagSource) bool { return f.ID() == p.Source })
		j := slices.IndexFunc(c.FlagPorts, func(f FlagPort) bool { return f.ID() == p.Port })
		if seen[p.Source] || seen[p.Caller.Symbol] || i < 0 || j < 0 || c.FlagSources[i].Type != c.FlagPorts[j].Type ||
			c.Dependencies == nil || c.Dependencies.Version != DependencySchema || c.Dependencies.Digest != c.Digest || p.Field == "" || p.Origin == "" || p.API == "" || p.Signature == "" ||
			p.Caller.Symbol == "" || d.Symbol != p.Caller.Symbol || d.Function != "@"+contract.FuncNameFor(d.Symbol) || d.Role != p.Port ||
			len(d.Arguments) == 0 || len(d.Arguments) != len(d.Types) || d.Returns == "" || d.Use == "" || d.Throws ||
			p.Read.Line > p.Transform.Line || p.Transform.Line >= p.Observe.Line {
			return fmt.Errorf("invalid consumer projection for %s", p.Source)
		}
		found := false
		for id := range c.Dependencies.Scopes {
			if p.matches(c.Dependencies.For(id)) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s needs a checked read of %s.%s followed by %s in %s", p.Source, p.Origin, p.Field, p.API, p.Caller.Symbol)
		}
		seen[p.Source], seen[p.Caller.Symbol] = true, true
	}
	return nil
}

func (p ConsumerProjection) Implemented(symbol *contract.Symbol, target string) bool {
	if symbol == nil || symbol.ID != p.Caller.Symbol || symbol.Source != p.Caller.Source || symbol.Line != p.Caller.Line || symbol.Signature != p.Signature {
		return false
	}
	return p.Decision.Matches(symbol, target)
}

// Preserve action ordering in Runtime. A projected input has its own
// checked call site inside the implementation of its host port.
func (r Route) AllDecisions() []Decision {
	all := r.Decisions
	for _, b := range r.Extensions {
		if b.Projection != nil {
			if len(all) == len(r.Decisions) {
				all = slices.Clone(all)
			}
			all = append(all, *b.Projection)
		}
	}
	return all
}

func (d Decision) Matches(s *contract.Symbol, target string) bool {
	if s == nil || d.Symbol != s.ID || d.Function == "" || d.Function[0] != '@' {
		return false
	}
	claim := s.Targets[target]
	return claim != nil && claim.Status == contract.Implemented && claim.Binding == d.Function
}
