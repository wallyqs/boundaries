package synthesis

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
)

const (
	DependencyPath   = ".boundaries/dependencies.json"
	DependencySchema = 1
	DecisionUse      = "decision"
	ConfigurationUse = "configuration"
	ResourceUse      = "resource"
	EffectUse        = "effect"
	UnknownUse       = "unknown"
)

// A use is a call site, not a declaration. A shared accessor can supply
// different fields to two consumers, or even to two calls on one line.
// Driver authority is intentionally absent from these source records.
type DependencyUse struct {
	Caller      ActionHelper   `json:"caller"`
	Site        CallSite       `json:"site"`
	Column      int            `json:"column"`
	Declaration *ActionHelper  `json:"declaration,omitempty"`
	Branch      string         `json:"branch,omitempty"`
	Field       string         `json:"field,omitempty"`
	FieldLine   int            `json:"field_line,omitempty"`
	Consumer    *FieldConsumer `json:"consumer,omitempty"`
	Write       bool           `json:"write,omitempty"`
	Origin      string         `json:"origin,omitempty"`
	Outputs     []string       `json:"outputs,omitempty"`
	API         string         `json:"api,omitempty"`
	Signature   string         `json:"signature,omitempty"`
	Deferred    bool           `json:"deferred,omitempty"`
	Callback    bool           `json:"callback,omitempty"`
	Role        string         `json:"role"`
}

// FieldConsumer describes a direct use in the source. Argument positions
// start at one. A zero position means that the field is the receiver.
// Destination is a keyed field initialized with the result of that call.
// Neither a syntactic link nor a matching type proves the effective value.
type FieldConsumer struct {
	Site        CallSite `json:"site"`
	API         string   `json:"api,omitempty"`
	Argument    int      `json:"argument"`
	Destination string   `json:"destination,omitempty"`
}

type DependencyScope struct {
	Action    ActionHelper `json:"action"`
	Branch    string       `json:"branch,omitempty"`
	Uses      []int        `json:"uses"`
	Truncated bool         `json:"truncated,omitempty"`
}

// Uses are interned once across consumers. A scope stores indexes into this
// table, so adding one shared getter does not copy it into every command.
type DependencyPlan struct {
	// Display only. Keep syntax hints outside the hashed evidence so
	// refining their presentation cannot invalidate existing bindings.
	observations map[string]ActionObservation
	Drivers      []driverir.Task            `json:"drivers,omitempty"`
	Version      int                        `json:"version"`
	Digest       string                     `json:"oracle_digest"`
	Evidence     string                     `json:"evidence_sha256"`
	Uses         []DependencyUse            `json:"uses"`
	Scopes       map[string]DependencyScope `json:"scopes"`
	Gaps         []PrimitiveGap             `json:"missing_primitives,omitempty"`
}

type PrimitiveGap struct {
	Effect    string     `json:"effect"`
	API       string     `json:"api,omitempty"`
	Signature string     `json:"signature"`
	Scope     []string   `json:"commands"`
	Branches  []string   `json:"branches,omitempty"`
	Allowed   []string   `json:"allowed_effects,omitempty"`
	Observers []string   `json:"observers,omitempty"`
	Resources []Resource `json:"resources,omitempty"`
	Sites     []CallSite `json:"sites"`
	Limits    string     `json:"limits"`
	Cleanup   string     `json:"cleanup"`
	Tests     []string   `json:"tests"`
}

func (p *DependencyPlan) For(id string) []DependencyUse {
	if p == nil {
		return nil
	}
	var uses []DependencyUse
	for _, index := range p.Scopes[id].Uses {
		if index >= 0 && index < len(p.Uses) {
			uses = append(uses, p.Uses[index])
		}
	}
	return uses
}

func (p *DependencyPlan) Counts() (known, unknown int) {
	if p != nil {
		for _, u := range p.Uses {
			if u.Role == UnknownUse {
				unknown++
			} else {
				known++
			}
		}
	}
	return
}

func (p *DependencyPlan) Roles() map[ActionHelper][]string {
	roles := map[ActionHelper][]string{}
	if p == nil {
		return roles
	}
	for _, u := range p.Uses {
		if u.Declaration != nil && !slices.Contains(roles[*u.Declaration], u.Role) {
			roles[*u.Declaration] = append(roles[*u.Declaration], u.Role)
		}
	}
	for h, r := range roles {
		slices.Sort(r)
		if len(r) > 1 {
			roles[h] = slices.DeleteFunc(r, func(s string) bool { return s == UnknownUse })
		}
	}
	return roles
}

func (b *BranchEvidence) includes(line int) bool {
	if b == nil {
		return true
	}
	return line <= b.End && !slices.ContainsFunc(b.Exclude, func(r LineRange) bool { return r.First <= line && line <= r.Last })
}

func transform(api string) bool {
	pkg, fn, ok := strings.Cut(api, ".")
	if !ok {
		return false
	}
	switch pkg {
	case "strings":
		switch fn {
		case "Clone", "Compare", "Contains", "ContainsAny", "ContainsRune", "Count",
			"Cut", "CutPrefix", "CutSuffix", "EqualFold", "Fields", "HasPrefix", "HasSuffix",
			"Index", "IndexAny", "IndexByte", "IndexRune", "Join", "LastIndex", "LastIndexAny", "LastIndexByte",
			"Repeat", "Replace", "ReplaceAll", "Split", "SplitAfter", "SplitAfterN", "SplitN",
			"Title", "ToLower", "ToTitle", "ToUpper", "ToValidUTF8", "Trim", "TrimLeft", "TrimPrefix",
			"TrimRight", "TrimSpace", "TrimSuffix":
			return true
		}
	case "fmt":
		return fn == "Sprintf" || fn == "Sprint" || fn == "Errorf"
	case "strconv":
		return !strings.HasPrefix(fn, "Append") && fn != "NewReader"
	case "math":
		return true
	}
	return false
}

// Classifications are leads for choosing observations. Only a validated
// probe or a typed driver offer can make a lead executable.
func (inv *Inventory) sourceRole(h ActionHelper, visiting map[ActionHelper]bool, memo map[ActionHelper]string) string {
	if memo[h] != "" {
		return memo[h]
	}
	f := inv.goFacts[h]
	if f == nil || visiting[h] || len(visiting) >= 8 || f.truncated {
		return UnknownUse
	}
	if f.origin != "" {
		return ConfigurationUse
	}
	if f.allocates && slices.ContainsFunc(f.outputs, func(t string) bool { return strings.HasPrefix(t, "*") }) {
		return ResourceUse
	}
	visiting[h] = true
	defer delete(visiting, h)
	role := DecisionUse
	if len(f.outputs) == 0 || f.mutates {
		role = UnknownUse
	}
	for _, edge := range f.calls {
		if edge.Callback || edge.Deferred {
			role = UnknownUse
			continue
		}
		if edge.Declaration == nil {
			if !transform(edge.API) {
				role = UnknownUse
			}
			continue
		}
		switch inv.sourceRole(*edge.Declaration, visiting, memo) {
		case ResourceUse:
			if len(f.outputs) > 0 {
				memo[h] = ResourceUse
				return ResourceUse
			}
			role = UnknownUse
		case ConfigurationUse:
			// A reference passed straight through a wrapper remains a reference.
			// A normalization belongs to its own use within the wrapper.
			if len(f.outputs) > 0 {
				role = ConfigurationUse
			}
		case DecisionUse:
		default:
			role = UnknownUse
		}
	}
	if slices.ContainsFunc(f.outputs, func(t string) bool { return strings.HasPrefix(t, "*") }) && (f.mutates || len(f.outputs) > 1 && slices.Contains(f.outputs, "error")) {
		role = ResourceUse
	}
	if role == DecisionUse && slices.ContainsFunc(f.outputs, func(t string) bool { return t == "opaque" || strings.HasPrefix(t, "*") }) {
		role = UnknownUse
	}
	memo[h] = role
	return role
}

// A checked single-run wrapper can supply an already measured setting to
// a setup call. Trace just the argument's declared consumer. The callback
// itself remains unknown, and the watcher, other closures and deferred
// paths acquire no authority.
func (c *Catalog) observedArgument(o Offer, wrappers []ActionWrapper, caller ActionHelper, e goUse) bool {
	if e.Declaration == nil || e.Deferred || e.argumentOf.Line <= 0 || o.Rows == nil ||
		o.Rows.Wrapper == nil || *o.Rows.Wrapper != caller || !o.Rows.matchesWrappers(wrappers) ||
		!slices.Contains(o.Evidence, e.argumentOf) {
		return false
	}
	return slices.ContainsFunc(c.Projections, func(p ConsumerProjection) bool {
		return p.Caller == *e.Declaration
	})
}

// Classify walks pinned local edges before considering driver compatibility.
// A typed external call must match the owner AND the call site. No case
// relies on a spelling convention such as "Get", "New" or "Close".
func (inv *Inventory) Classify(c *Catalog) *DependencyPlan {
	if inv == nil || c == nil || inv.Digest != c.Digest || len(inv.goFacts) == 0 || c.Surface != "cli" {
		return nil
	}
	p := &DependencyPlan{observations: map[string]ActionObservation{}, Version: DependencySchema, Digest: inv.Digest, Scopes: map[string]DependencyScope{}}
	hash := sha256.New()
	fmt.Fprintln(hash, p.Version, p.Digest)
	memo := map[ActionHelper]string{}
	type siteKey struct {
		caller               ActionHelper
		ordinal              int
		api, signature, role string
	}
	intern := map[siteKey]int{}
	for _, r := range c.Routes {
		if r.Group || r.Declaration == nil || r.Action == "" {
			continue
		}
		action := ActionHelper{*r.Declaration, r.Action}
		if inv.goFacts[action] == nil {
			continue
		}
		op := inv.Lookup(r.ID)
		if op == nil || op.Declaration == nil || action.Location != *op.Declaration || op.Action != action.Symbol {
			continue
		}
		scope := DependencyScope{Action: action}
		if r.Runtime == nil || r.Runtime.ValidationOnly {
			obs := inv.goFacts[action].observation
			obs.Action = action
			p.observations[r.ID] = obs
		}
		o, offered := c.Offers[r.ID]
		if offered {
			scope.Branch = o.Branch()
		}
		type hostKey struct {
			name string
			site CallSite
		}
		hosts := map[hostKey]HostUse{}
		outward := map[string]bool{}
		for _, h := range c.HostUses[r.ID] {
			if !h.Supporting && h.Capability == "" {
				outward[h.Via] = true
			}
			hosts[hostKey{h.Via, h.CallSite}] = h
		}
		// Breadth first, so each direct edge is retained even for large
		// wrappers. Back edges remain visible, without unrolling recursion.
		visited := map[ActionHelper]bool{}
		todo := []ActionHelper{action}
		for _, w := range op.Wrappers {
			if w.Declaration != nil {
				todo = append(todo, ActionHelper{*w.Declaration, w.Symbol})
			}
		}
		for depth := 0; depth < 8 && len(todo) > 0; depth++ {
			level := todo
			todo = nil
			for _, caller := range level {
				if visited[caller] {
					continue
				}
				if len(visited) >= 128 || len(scope.Uses) >= 1024 || len(p.Uses) >= 65536 {
					scope.Truncated = true
					break
				}
				visited[caller] = true
				f := inv.goFacts[caller]
				if f == nil || f.truncated {
					scope.Truncated = true
				}
				if f == nil {
					continue
				}
				fmt.Fprintln(hash, r.ID, caller, f.hash)
				for i, e := range f.calls {
					u := e.DependencyUse
					if len(scope.Uses) >= 1024 || len(p.Uses) >= 65536 {
						scope.Truncated = true
						break
					}
					if caller == action && (!o.Context.includes(u.Site.Line) || u.FieldLine > 0 && !o.Context.includes(u.FieldLine)) {
						continue
					}
					u.Role = UnknownUse
					switch {
					case u.Callback: // Never infer permission to execute an opaque closure.
						if c.observedArgument(o, op.Wrappers, caller, e) && !visited[*u.Declaration] {
							todo = append(todo, *u.Declaration)
						}
					case u.Declaration != nil:
						target := *u.Declaration
						if !visited[target] {
							todo = append(todo, target)
						}
						if decl := inv.goFacts[target]; decl != nil {
							u.Outputs = decl.outputs
							u.Origin = decl.origin
						}
						u.Role = inv.sourceRole(target, map[ActionHelper]bool{}, memo)
						if body := inv.goFacts[target]; body != nil && outward[target.Symbol] && !body.mutates {
							u.Role = EffectUse
						}
						if offered && target == o.Helper && inv.HasHelper(op, o.Selection, target) {
							u.Role = DecisionUse
						}
					case transform(u.API):
						u.Role = DecisionUse
					default:
						if typed, ok := hosts[hostKey{caller.Symbol, u.Site}]; ok {
							u.Role, u.API, u.Signature = EffectUse, typed.API, typed.Signature
							if typed.Supporting && strings.Contains(typed.Signature, "(*") {
								u.Role = ResourceUse
							}
						}
					}
					key := siteKey{caller, i, u.API, u.Signature, u.Role}
					idx, ok := intern[key]
					if !ok {
						idx = len(p.Uses)
						intern[key] = idx
						p.Uses = append(p.Uses, u)
					}
					scope.Uses = append(scope.Uses, idx)
				}
			}
		}
		if len(todo) > 0 {
			scope.Truncated = true
		}
		p.Scopes[r.ID] = scope
	}
	if len(p.Scopes) == 0 {
		return nil
	}
	// Version the static evidence separately from the mutable primitive
	// registry, retry state, observations and acceptance receipt.
	enc := json.NewEncoder(hash)
	_ = enc.Encode(p.Uses)
	_ = enc.Encode(p.Scopes)
	p.Evidence = fmt.Sprintf("%x", hash.Sum(nil))
	return p
}

// CheckUse accepts a role only for the exact inspected source record.
// An unresolved dispatch can never be made executable by a prediction.
func (p *DependencyPlan) CheckUse(id string, index int, role string, caller ActionHelper, site CallSite) error {
	if p == nil || p.Version != DependencySchema || index < 0 || index >= len(p.Uses) || !slices.Contains(p.Scopes[id].Uses, index) {
		return fmt.Errorf("unknown dependency use for %s", id)
	}
	u := p.Uses[index]
	if u.Caller != caller || u.Site != site || role != u.Role || role == UnknownUse || u.Callback {
		return fmt.Errorf("unresolved or inconsistent dependency at %s:%d", site.Source, site.Line)
	}
	return nil
}

func (p *DependencyPlan) CheckBranch(id string, o Offer) error {
	b := o.Context
	if b == nil {
		return nil
	}
	if p == nil || p.Version != DependencySchema || p.Scopes[id].Action.Line < 1 || b.End < p.Scopes[id].Action.Line || len(b.Effects) == 0 || len(b.Effects) > 16 {
		return fmt.Errorf("missing pinned dependency scope for %s", id)
	}
	for _, x := range b.Exclude {
		if x.First < p.Scopes[id].Action.Line || x.Last < x.First || x.Last > b.End {
			return fmt.Errorf("invalid dependency branch interval")
		}
	}
	seen := map[CallSite]bool{}
	for _, binding := range b.Effects {
		if seen[binding.Site] || binding.API == "" || binding.Signature == "" || o.Primitives[binding.Primitive].Effect == "" || binding.Observer == "" || !slices.Contains(o.Scenarios, binding.Observer) || !slices.Contains(o.Evidence, binding.Site) {
			return fmt.Errorf("missing independent observation for %s at %s:%d", binding.API, binding.Site.Source, binding.Site.Line)
		}
		seen[binding.Site] = true
		matched := 0
		for _, index := range p.Scopes[id].Uses {
			if index < 0 || index >= len(p.Uses) {
				return fmt.Errorf("invalid dependency use for %s", id)
			}
			u := p.Uses[index]
			if !u.Deferred && u.Caller.Symbol == binding.Via && u.Site == binding.Site && u.API == binding.API && u.Signature == binding.Signature && p.CheckUse(id, index, EffectUse, u.Caller, binding.Site) == nil {
				matched++
			}
		}
		if matched != 1 {
			return fmt.Errorf("unresolved host use %s via %s at %s:%d", binding.API, binding.Via, binding.Site.Source, binding.Site.Line)
		}
	}
	return nil
}

func (p *DependencyPlan) RecordMissing(id string, o Offer, allowed map[string]bool) {
	if p == nil {
		return
	}
	effects := []string{}
	for _, prim := range o.Primitives {
		if allowed[prim.Effect] {
			effects = append(effects, prim.Effect)
		}
	}
	slices.Sort(effects)
	for _, name := range slices.Sorted(maps.Keys(o.Primitives)) {
		prim := o.Primitives[name]
		if allowed[prim.Effect] {
			continue
		}
		gap := PrimitiveGap{Effect: prim.Effect, Signature: fmt.Sprintf("%v -> %v", prim.In, prim.Out), Scope: []string{id}, Limits: "only this branch, bounded by the request deadline", Cleanup: "release acquired resources on every exit", Tests: slices.Clone(o.Scenarios), Sites: slices.Clone(o.Evidence)}
		gap.Branches = []string{o.Branch()}
		gap.Allowed = effects
		if o.Context != nil {
			gap.Resources = slices.Clone(o.Context.Resources)
			for _, b := range o.Context.Effects {
				if b.Primitive == name {
					gap.API, gap.Signature, gap.Sites = b.API, b.Signature, []CallSite{b.Site}
					gap.Observers = append(gap.Observers, b.Observer)
				}
			}
		}
		if i := slices.IndexFunc(p.Gaps, func(g PrimitiveGap) bool {
			return g.Effect == gap.Effect && g.Signature == gap.Signature && g.API == gap.API && slices.Equal(g.Resources, gap.Resources) && slices.Equal(g.Allowed, gap.Allowed)
		}); i != -1 {
			g := &p.Gaps[i]
			g.Scope = appendDistinct(g.Scope, id)
			g.Sites = appendDistinct(g.Sites, gap.Sites...)
			g.Branches = appendDistinct(g.Branches, gap.Branches...)
			g.Tests = appendDistinct(g.Tests, gap.Tests...)
			g.Observers = appendDistinct(g.Observers, gap.Observers...)
		} else {
			p.Gaps = append(p.Gaps, gap)
		}
	}
}

func appendDistinct[T comparable](items []T, additions ...T) []T {
	for _, a := range additions {
		if !slices.Contains(items, a) {
			items = append(items, a)
		}
	}
	return items
}

// DependencyIndex is a small display projection. The status panel need
// not decode the call graph on each refresh, and the worker never loads
// these hints as proof of a binding.
type DependencyIndex struct {
	Observations   map[string]ActionObservation `json:"observations,omitempty"`
	Drivers        []driverir.Task              `json:"drivers,omitempty"`
	Version        int                          `json:"version"`
	Evidence       string                       `json:"evidence_sha256"`
	Classified     int                          `json:"classified"`
	Unknown        int                          `json:"unknown"`
	Roles          map[string][]string          `json:"roles"`
	Gaps           []PrimitiveGap               `json:"missing_primitives,omitempty"`
	ReadCandidates []ReadCandidate              `json:"read_candidates,omitempty"`
}

// ReadCandidate links a blocked action to the exact SDK call used by
// another binding. Later calls are source locations to inspect, never a
// claim of data flow, a composition, or permission to execute the action.
type ReadCandidate struct {
	Command    string   `json:"command"`
	Example    string   `json:"example"`
	API        string   `json:"api"`
	Signature  string   `json:"signature"`
	Site       CallSite `json:"site"`
	Unresolved []string `json:"unresolved_after_read,omitempty"`
}

func (c *Catalog) readCandidates() []ReadCandidate {
	if c.Dependencies == nil || c.Dependencies.Digest != c.Digest {
		return nil
	}
	type method struct{ api, signature, name string }
	known := map[method]string{}
	for _, r := range c.Routes {
		i := c.Inspections[r.ID]
		if r.Group || i == nil || i.Driver == nil || i.Driver.Endpoint == "" || i.State != "bound" ||
			r.Runtime == nil || r.Runtime.ValidationOnly || !slices.Contains(r.Runtime.Evidence, i.Driver.Site) {
			continue
		}
		for _, h := range c.HostUses[r.ID] {
			if h.CallSite == i.Driver.Site && h.Call != "" && h.API != "" && h.Signature != "" && !h.Supporting {
				key := method{h.API, h.Signature, h.Call}
				if old := known[key]; old == "" || r.ID < old {
					known[key] = r.ID
				}
			}
		}
	}
	if len(known) == 0 {
		return nil
	}
	var paths []ReadCandidate
	for _, r := range c.Routes {
		if _, offered := c.Offers[r.ID]; offered || r.Group || r.Runtime != nil || r.Profile != "" || r.Declaration == nil {
			continue
		}
		// A concrete inspection (including a driver rejection) takes
		// precedence over an inferred lead from another caller.
		if c.Inspections[r.ID] != nil {
			continue
		}
		scope := c.Dependencies.Scopes[r.ID]
		if scope.Truncated || scope.Action.Symbol != r.Action || scope.Action.Location != *r.Declaration {
			continue
		}
		var match *ReadCandidate
		calls := map[string]bool{}
		for _, idx := range scope.Uses {
			if idx < 0 || idx >= len(c.Dependencies.Uses) {
				continue
			}
			u := &c.Dependencies.Uses[idx]
			if u.Caller != scope.Action || u.Callback || u.Deferred || u.Site.Source != scope.Action.Source || u.Site.Line <= scope.Action.Line || u.API == "" {
				continue
			}
			if match == nil {
				if example := known[method{u.API, u.Signature, u.Site.Call}]; example != "" && u.Role == EffectUse && u.Declaration == nil {
					match = &ReadCandidate{Command: r.ID, Example: example, API: u.API, Signature: u.Signature, Site: u.Site}
				}
				continue
			}
			if u.Site.Line > match.Site.Line && u.Role == UnknownUse {
				calls[u.API] = true
			}
		}
		if match != nil {
			match.Unresolved = slices.Sorted(maps.Keys(calls))
			paths = append(paths, *match)
		}
	}
	slices.SortFunc(paths, func(a, b ReadCandidate) int { return strings.Compare(a.Command, b.Command) })
	return paths
}

func (h ActionHelper) SharedID() string {
	return fmt.Sprintf("helper:%s@%s:%d", h.Symbol, h.Source, h.Line)
}

func (c *Catalog) Analysis() *DependencyIndex {
	if c.Dependencies == nil {
		return c.Hints
	}
	p := c.Dependencies
	known, unknown := p.Counts()
	a := &DependencyIndex{Version: p.Version, Evidence: p.Evidence, Classified: known, Unknown: unknown, Roles: map[string][]string{}, Gaps: p.Gaps}
	a.Drivers = p.Drivers
	a.ReadCandidates = c.readCandidates()
	a.Observations = p.observations
	for h, roles := range p.Roles() {
		a.Roles[h.SharedID()] = roles
	}
	return a
}
