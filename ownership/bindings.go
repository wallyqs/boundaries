package ownership

import (
	"fmt"
	"slices"
	"strings"
)

// Binding describes generated orchestration. The outer ledger maps are
// keyed by target and canonical operation. Aliases share one owner.
type Binding struct {
	Kind         string       `json:"kind"`
	Scope        string       `json:"scope"`
	Generated    string       `json:"generated"`
	Handler      string       `json:"handler"`
	Registration string       `json:"registration"`
	Oracle       []Origin     `json:"oracle"`
	Profile      string       `json:"profile"`
	Rule         string       `json:"rule,omitempty"`
	RuleSHA      string       `json:"rule_sha256,omitempty"`
	Extensions   []HostInput  `json:"extensions,omitempty"`
	Decisions    []Invocation `json:"decisions,omitempty"`
	Order        []string     `json:"order"`
	Host         []HostCall   `json:"host"`
	Unsupported  []string     `json:"unsupported,omitempty"`
}

type Origin struct {
	Source string `json:"source"`
	Line   int    `json:"line"`
	Symbol string `json:"symbol"`
}

func (o Origin) Ref() string { return o.Source + ":" + o.Symbol }

type Invocation struct {
	Function string `json:"function"`
	Origin
}

type HostCall struct {
	Capability     string `json:"capability"`
	Implementation string `json:"implementation"`
}

// A shared input parameterizes an owned host operation. It has its own
// compiler rule and call witness, independent of the action rule.
type HostInput struct {
	Projection     *Invocation `json:"projection,omitempty"`
	Source         string      `json:"source"`
	Port           string      `json:"port"`
	Implementation string      `json:"implementation"`
	Rule           string      `json:"rule"`
	RuleSHA        string      `json:"rule_sha256"`
}

// Divergence is a reviewed observation. It is never an acceptance waiver.
// Unsupported modes have no pair of outcomes and belong on the binding.
type Divergence struct {
	Target     string `json:"target"`
	Operation  string `json:"operation"`
	Scope      string `json:"scope"`
	Oracle     string `json:"oracle"`
	Observed   string `json:"observed"`
	Reproducer string `json:"reproducer"`
	FollowUp   string `json:"follow_up"`
}

func (l *Ledger) CheckBindings() error {
	blank := func(s string) bool { return strings.TrimSpace(s) == "" }
	shared := map[string]bool{}
	for _, s := range l.Shared {
		if s == nil {
			return fmt.Errorf("empty shared decision")
		}
		for _, fn := range s.Functions {
			shared[fn] = true
		}
	}
	for target, operations := range l.Bindings {
		for id, b := range operations {
			if slices.ContainsFunc([]string{target, id, b.Scope, b.Handler, b.Profile, b.Generated, b.Registration}, blank) || len(b.Oracle) == 0 ||
				!slices.Contains([]string{"application", "action", "validation_only"}, b.Kind) {
				return fmt.Errorf("%s %s: incomplete binding ownership", target, id)
			}
			if blank(b.Rule) != blank(b.RuleSHA) || (b.Kind == "validation_only" && (len(b.Decisions) == 0 || len(b.Unsupported) == 0)) {
				return fmt.Errorf("%s %s: incomplete rule or validation-only scope", target, id)
			}
			ports := map[string]bool{}
			for _, input := range b.Extensions {
				if b.Kind != "action" || ports[input.Port] || slices.ContainsFunc([]string{input.Source, input.Port, input.Rule, input.RuleSHA, input.Implementation}, blank) ||
					!slices.ContainsFunc(b.Order, func(effect string) bool { return strings.HasPrefix(input.Port, effect+".") }) {
					return fmt.Errorf("%s %s: invalid shared host input %s", target, id, input.Port)
				}
				if d := input.Projection; d != nil && (!shared[d.Function] || !slices.Contains(b.Oracle, d.Origin)) {
					return fmt.Errorf("%s %s: missing projected decision or oracle reference for %s", target, id, input.Port)
				}
				ports[input.Port] = true
			}
			for _, ref := range b.Oracle {
				if blank(ref.Symbol) || blank(ref.Source) || ref.Line < 1 {
					return fmt.Errorf("%s %s: invalid oracle declaration", target, id)
				}
			}
			for _, decision := range b.Decisions {
				if !shared[decision.Function] || !slices.Contains(b.Oracle, decision.Origin) {
					return fmt.Errorf("%s %s: missing shared decision or oracle reference for %s", target, id, decision.Function)
				}
			}
			host := 0
			for _, effect := range b.Order {
				if effect == "ir.invoke" {
					if len(b.Decisions) == 0 {
						return fmt.Errorf("%s %s: IR step has no decision", target, id)
					}
					continue
				}
				if blank(effect) || host >= len(b.Host) || b.Host[host].Capability != effect || blank(b.Host[host].Implementation) {
					return fmt.Errorf("%s %s: missing or misordered host implementation for %s", target, id, effect)
				}
				host++
			}
			if host != len(b.Host) {
				return fmt.Errorf("%s %s: extra host implementation", target, id)
			}
		}
	}
	for i, d := range l.Divergences {
		_, ok := l.Bindings[d.Target][d.Operation]
		if !ok || slices.ContainsFunc([]string{d.Scope, d.Oracle, d.Observed, d.Reproducer, d.FollowUp}, blank) {
			return fmt.Errorf("divergence %d needs a binding, scope, both outcomes, reproducer and follow-up", i)
		}
	}
	return nil
}
