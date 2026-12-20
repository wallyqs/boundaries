package synthesis

import (
	"fmt"
	"go/token"
	"slices"
	"strings"
)

// EffectChoice links a measured string decision to mutually exclusive
// terminal paths. Shared setup and cleanup are outside the cases. The
// flat effect order lists the union for permission and ownership checks.
type EffectChoice struct {
	Settings []RecordField `json:"settings,omitempty"`
	Decision string        `json:"decision"`
	Inputs   []ChoiceInput `json:"inputs"`
	Cases    []EffectCase  `json:"cases"`
}

type ChoiceInput struct {
	Field string `json:"field"`
	Port  string `json:"port"`
}

type EffectCase struct {
	Value   string   `json:"value"`
	Effects []string `json:"effects"`
	// A write to a caller-selected path takes this slot as the first argument.
	Destination string `json:"destination,omitempty"`
}

func (r Route) checkEffectChoice() error {
	p := r.Runtime.Path
	c := p.Choice
	if c == nil {
		return nil
	}
	if c.Decision == "" || p.Invocation != nil || len(c.Inputs) < 1 || len(c.Inputs) > 8 || len(c.Cases) < 2 || len(c.Cases) > 8 {
		return fmt.Errorf("expected a single measured selector and 2 to 8 effect cases")
	}
	idx := slices.IndexFunc(r.Decisions, func(d Decision) bool { return d.Role == c.Decision })
	if idx < 0 {
		return fmt.Errorf("missing effect selector %q", c.Decision)
	}
	d := r.Decisions[idx]
	if d.Returns != "string" || d.Throws || len(d.Types) != 1 || !strings.HasPrefix(d.Types[0], "@") || !exported(d.Types[0][1:]) {
		return fmt.Errorf("expected a non-throwing record-to-string selector")
	}
	// These direct record fields are data. Only a boolean negation
	// may intervene between a parser slot and the typed record.
	if len(c.Settings) > 16 {
		return fmt.Errorf("too many direct option settings")
	}
	for j, f := range c.Settings {
		kind := r.Inputs[p.Ports[f.Port]]
		if !exported(f.Field) || kind == "" || f.Explicit || f.Conversion != "" && (f.Conversion != "not" || kind != "bool") || slices.ContainsFunc(c.Settings[:j], func(x RecordField) bool { return f.Field == x.Field || f.Port == x.Port }) {
			return fmt.Errorf("invalid direct setting %q", f.Field)
		}
	}
	var args []string
	used := map[string]bool{}
	slots := map[string]string{}
	for _, a := range c.Inputs {
		port := p.Ports[a.Port]
		kind := r.Inputs[port]
		if !exported(a.Field) || used[a.Field] || !token.IsIdentifier(a.Port) || slots[a.Port] != "" || port == "" || kind != "string" && kind != "bool" {
			return fmt.Errorf("invalid effect selector input %q", a.Field)
		}
		used[a.Field], slots[a.Port] = true, kind
		args = append(args, a.Port+":"+port)
	}
	if !slices.Equal(d.Arguments, []string{"{" + strings.Join(args, ",") + "}"}) {
		return fmt.Errorf("effect selector inputs disagree with the declared record")
	}
	byEffect := map[string]int{}
	byResource := map[string]int{}
	for i, step := range r.Runtime.Steps {
		byEffect[step.Effect] = i + 1
	}
	prev := 0
	for a, arm := range c.Cases {
		if arm.Value != "" && !token.IsIdentifier(arm.Value) || len(arm.Value) > 64 || slices.ContainsFunc(c.Cases[:a], func(old EffectCase) bool { return old.Value == arm.Value }) ||
			len(arm.Effects) == 0 || len(arm.Effects) > 12 || arm.Destination != "" && slots[arm.Destination] != "string" {
			return fmt.Errorf("invalid effect case %q", arm.Value)
		}
		for j, e := range arm.Effects {
			cur := byEffect[e]
			if cur <= prev || prev > 0 && cur != prev+1 {
				return fmt.Errorf("missing, repeated or out-of-order case effect %q", e)
			}
			step := r.Runtime.Steps[cur-1]
			if j == 0 {
				if !slices.Contains(step.Requires, "ir."+c.Decision) {
					return fmt.Errorf("effect %s does not depend on its selector", e)
				}
				if arm.Destination != "" && !slices.Contains(step.Requires, "arg."+p.Ports[arm.Destination]) {
					return fmt.Errorf("effect %s needs its destination", e)
				}
			} else if !slices.Contains(step.Requires, r.Runtime.Steps[prev-1].Provides) {
				return fmt.Errorf("effect %s is detached from the preceding case step", e)
			}
			byResource[step.Provides] = a + 1
			prev = cur
		}
	}
	for _, s := range r.Runtime.Steps {
		if branch := byResource[s.Provides]; branch != 0 {
			for _, input := range s.Requires {
				if from := byResource[input]; from != 0 && from != branch {
					return fmt.Errorf("%s depends on another effect case", s.Effect)
				}
			}
		}
	}
	return nil
}
