package synthesis

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
)

// A driver describes its registration evidence and optional host ports
// independently. A port can only parameterize an effect already owned by
// the route. No generated rule can introduce an effect or an argv value.
type FlagSource struct {
	FlagRef
	Type     string     `json:"type"`
	Evidence []CallSite `json:"evidence"`
}

func (f FlagRef) ID() string { return "flag:" + f.Owner + ":--" + f.Name }

type FlagPort struct {
	Effect string            `json:"effect"`
	Input  string            `json:"input"`
	Type   string            `json:"type"`
	Probe  string            `json:"probe"`
	Checks map[string]string `json:"checks"`
}

func (p FlagPort) ID() string { return p.Effect + "." + p.Input }

// FlagBinding is the projection installed on each affected branch. Keep
// the original action inputs and its independent scenario list intact.
type FlagBinding struct {
	Projection *Decision         `json:"projection,omitempty"`
	Source     string            `json:"source"`
	Port       string            `json:"port"`
	Probe      string            `json:"probe"`
	Checks     map[string]string `json:"checks"`
}

func (b FlagBinding) Equal(other FlagBinding) bool {
	return reflect.DeepEqual(b.Projection, other.Projection) && b.Source == other.Source && b.Port == other.Port && b.Probe == other.Probe && maps.Equal(b.Checks, other.Checks)
}

type FlagRule struct {
	Version int         `json:"version"`
	Digest  string      `json:"oracle_digest"`
	Basis   string      `json:"basis"`
	Binding FlagBinding `json:"binding"`
}

func FlagRulePath(id string) string {
	return filepath.Join("compiler", "extensions", fmt.Sprintf("%x.json", sha256.Sum256([]byte(id))))
}

func ReadFlagRule(root, id string) (*FlagRule, error) {
	data, err := os.ReadFile(filepath.Join(root, FlagRulePath(id)))
	if err != nil {
		return nil, err
	}
	var rule FlagRule
	if err := StrictJSON(data, &rule); err != nil {
		return nil, err
	}
	if rule.Version != 1 || rule.Digest == "" || rule.Basis == "" || rule.Binding.Source != id {
		return nil, fmt.Errorf("invalid shared compiler rule for %s", id)
	}
	return &rule, nil
}

func (c *Catalog) ValidateExtensions(check func(CallSite) error) error {
	seen := map[string]bool{}
	for _, f := range c.FlagSources {
		if c.Surface != "cli" || f.Owner == "" || f.Name == "" || f.Type == "" || seen[f.ID()] || len(f.Evidence) == 0 {
			return fmt.Errorf("invalid flag evidence for %s", f.ID())
		}
		seen[f.ID()] = true
		for _, loc := range f.Evidence {
			if err := check(loc); err != nil {
				return fmt.Errorf("%s: %w", f.ID(), err)
			}
		}
	}
	for _, p := range c.FlagPorts {
		if c.Surface != "cli" || p.Effect == "" || p.Input == "" || p.Type == "" || p.Probe == "" || seen[p.ID()] ||
			!slices.ContainsFunc(c.Capabilities, func(cap Capability) bool { return cap.Name == p.Effect }) {
			return fmt.Errorf("invalid optional runtime port %s", p.ID())
		}
		seen[p.ID()] = true
		if err := validateFlagChecks(p.ID(), p.Checks); err != nil {
			return err
		}
	}
	return c.checkProjections()
}

func validateFlagChecks(port string, checks map[string]string) error {
	var dev, held bool
	for id, group := range checks {
		if id == "" || (group != "development" && group != "held-out") {
			return fmt.Errorf("invalid %s check on %s", group, port)
		}
		dev = dev || group == "development"
		held = held || group == "held-out"
	}
	if !dev || !held {
		return fmt.Errorf("%s requires development and held-out checks", port)
	}
	return nil
}

// Resolve a typed proposal against the independent driver inventory. Pin
// the two descriptions, including call locations and the full check set.
func (c *Catalog) FlagProposal(id string, b FlagBinding) (*FlagRule, error) {
	rule, _, _, err := c.resolveFlag(id, b)
	return rule, err
}

func (c *Catalog) resolveFlag(id string, b FlagBinding) (*FlagRule, *FlagSource, *FlagPort, error) {
	i := slices.IndexFunc(c.FlagSources, func(f FlagSource) bool { return f.ID() == id })
	j := slices.IndexFunc(c.FlagPorts, func(p FlagPort) bool { return p.ID() == b.Port })
	if i < 0 || j < 0 || b.Source != id {
		return nil, nil, nil, fmt.Errorf("use the selected flag %s and an offered runtime port", id)
	}
	f, p := &c.FlagSources[i], &c.FlagPorts[j]
	if p.Type != f.Type || b.Probe != p.Probe || !maps.Equal(b.Checks, p.Checks) {
		return nil, nil, nil, fmt.Errorf("match the %s input type, probe and all required checks on %s", f.Type, p.ID())
	}
	if err := validateFlagChecks(p.ID(), p.Checks); err != nil {
		return nil, nil, nil, err
	}
	basis := []any{f, p}
	if b.Projection != nil {
		projection := c.Projection(id)
		if projection == nil || projection.Port != p.ID() || !reflect.DeepEqual(*b.Projection, projection.Decision) {
			return nil, nil, nil, fmt.Errorf("unverified host input decision for %s", id)
		}
		basis = append(basis, projection)
	}
	data, _ := json.Marshal(basis)
	b.Checks = maps.Clone(b.Checks)
	return &FlagRule{1, c.Digest, fmt.Sprintf("%x", sha256.Sum256(data)), b}, f, p, nil
}

// CanExtend checks the scoped registration (including shadowing), the
// existing effect and conflicts with both the base action and other ports.
func (c *Catalog) CanExtend(r Route, f FlagSource, p FlagPort) bool {
	if r.Profile == "" || r.Group || len(r.Missing) > 0 || r.Runtime != nil && r.Runtime.ValidationOnly ||
		f.Type != p.Type || !slices.Contains(r.Effects, p.Effect) || r.Inputs[f.Name] != "" ||
		!slices.Contains(c.RegisteredFlags(r.ID), f.FlagRef) {
		return false
	}
	for _, e := range r.Extensions {
		if e.Source == f.ID() || e.Port == p.ID() {
			return false
		}
	}
	for _, id := range r.RequiredScenarios() {
		if _, exists := p.Checks[id]; exists {
			return false
		}
	}
	return true
}

// Extend applies the same rule to newly composed actions as well as
// existing actions. The caller supplies the routes in the current trial.
func (c *Catalog) Extend(routes []Route, rule FlagRule) ([]string, error) {
	b := rule.Binding
	want, f, p, err := c.resolveFlag(b.Source, b)
	if err != nil {
		return nil, err
	}
	if rule.Version != want.Version || rule.Digest != want.Digest || rule.Basis != want.Basis {
		return nil, fmt.Errorf("stale compiler extension for %s", b.Source)
	}
	var ids []string
	for i := range routes {
		r := &routes[i]
		if c.CanExtend(*r, *f, *p) {
			if b.Projection != nil && !c.Projection(b.Source).matches(c.Dependencies.For(r.ID)) {
				// An observation in another action does not authorize this
				// action to use the same setting.
				continue
			}
			b.Checks = maps.Clone(want.Binding.Checks)
			r.Extensions = append(slices.Clone(r.Extensions), b)
			slices.SortFunc(r.Extensions, func(a, b FlagBinding) int { return strings.Compare(a.Source, b.Source) })
			ids = append(ids, r.ID)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

// A persisted route can be read without the original driver catalog.
// Validate the shape and independent coverage before trusting a receipt.
func (r Route) validateExtensions() error {
	if len(r.Extensions) == 0 {
		return nil
	}
	if r.ID == ApplicationID || r.Group || r.Profile == "" || len(r.Missing) > 0 || r.Runtime != nil && r.Runtime.ValidationOnly {
		return fmt.Errorf("%s cannot bind a shared input", r.ID)
	}
	sources, ports, cases := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, id := range r.Scenarios {
		cases[id] = true
	}
	for _, b := range r.Extensions {
		if !strings.HasPrefix(b.Source, "flag:") || b.Probe == "" || sources[b.Source] || ports[b.Port] ||
			!slices.ContainsFunc(r.Effects, func(effect string) bool {
				return effect != "" && strings.HasPrefix(b.Port, effect+".") && len(b.Port) > len(effect)+1
			}) {
			return fmt.Errorf("invalid shared input %s on %s for %s", b.Source, b.Port, r.ID)
		}
		if d := b.Projection; d != nil && (d.Role != b.Port || d.Function == "" || d.Symbol == "" || d.Throws || d.Use == "") {
			return fmt.Errorf("invalid projected input %s on %s", b.Port, r.ID)
		}
		sources[b.Source], ports[b.Port] = true, true
		if err := validateFlagChecks(b.Port, b.Checks); err != nil {
			return err
		}
		for id := range b.Checks {
			if cases[id] {
				return fmt.Errorf("shared input %s reuses scenario %s on %s", b.Source, id, r.ID)
			}
			cases[id] = true
		}
	}
	return nil
}

func (r Route) checkExtensions(root, digest string) error {
	if err := r.validateExtensions(); err != nil {
		return err
	}
	for _, b := range r.Extensions {
		rule, err := ReadFlagRule(root, b.Source)
		if err != nil {
			return fmt.Errorf("%s compiler extension: %w", r.ID, err)
		}
		if rule.Digest != digest || !rule.Binding.Equal(b) {
			return fmt.Errorf("stale compiler extension %s on %s", b.Source, r.ID)
		}
	}
	return nil
}

func (r Route) RequiredScenarios() []string {
	ids := slices.Clone(r.Scenarios)
	for _, b := range r.Extensions {
		ids = append(ids, slices.Sorted(maps.Keys(b.Checks))...)
	}
	return ids
}
