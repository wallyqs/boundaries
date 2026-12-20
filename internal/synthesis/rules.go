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

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/ir"
)

// Offer describes the ports available at a guarded call. It contains no
// connections, invocation order, rendered output or generated code.
type Offer struct {
	Rows       *RowRead             `json:"rows,omitempty"`
	Selector   string               `json:"selector"`
	NoArgs     bool                 `json:"no_args,omitempty"`
	Selection  *Selection           `json:"selection,omitempty"`
	Live       *LiveRead            `json:"live,omitempty"`
	Helper     ActionHelper         `json:"helper"`
	Evidence   []CallSite           `json:"evidence"`
	Inputs     map[string]string    `json:"inputs"`
	Primitives map[string]Primitive `json:"primitives"`
	Scenarios  []string             `json:"scenarios"`
	Context    *BranchEvidence      `json:"context,omitempty"`
}

// Selection describes a positional input resolved by a pinned
// decision before the requested read. Via is the ordered call chain
// from the action to the decision, excluding those endpoints.
type Selection struct {
	Child       string            `json:"child,omitempty"`
	Argument    string            `json:"argument"`
	Optional    bool              `json:"optional,omitempty"`
	Protocol    string            `json:"protocol,omitempty"`
	SkipInvalid bool              `json:"skip_invalid,omitempty"`
	Via         []ActionHelper    `json:"via"`
	Failures    map[string]string `json:"failures"`
	BlankLine   bool              `json:"blank_line,omitempty"`
	Follow      *FollowSelection  `json:"follow,omitempty"`
}

// A follow-up reuses the same checked decision with inputs projected from
// the first observation. Both call paths must exist independently.
type FollowSelection struct {
	Protocol string            `json:"protocol"`
	Via      []ActionHelper    `json:"via"`
	Exclude  string            `json:"exclude"`
	Keys     [2]string         `json:"keys"`
	Failures map[string]string `json:"failures"`
}

func (s *Selection) Repeats() bool { return s != nil && s.Follow != nil }
func (r *Rule) Invocations() int {
	if r != nil && r.Selection.Repeats() {
		return 2
	}
	return 1
}

// LiveRead describes a query guarded by an empty archive option. Method
// and fields come only from the pinned SDK call, never from a prediction.
type LiveRead struct {
	Projection *Projection       `json:"projection,omitempty"`
	Method     string            `json:"method"`
	Fields     map[string]string `json:"fields,omitempty"`
	Inherited  []string          `json:"inherited"`
}

// BranchEvidence narrows the read-only analysis to the pinned path offered
// by the driver. All line limits apply to the registered action only.
type BranchEvidence struct {
	End       int          `json:"end"`
	Exclude   []LineRange  `json:"exclude,omitempty"`
	Effects   []EffectSite `json:"effects"`
	Resources []Resource   `json:"resources"`
}
type LineRange struct {
	First int `json:"first"`
	Last  int `json:"last"`
}
type EffectSite struct {
	Site      CallSite `json:"site"`
	Via       string   `json:"via"`
	API       string   `json:"api"`
	Signature string   `json:"signature"`
	Primitive string   `json:"primitive"`
	Observer  string   `json:"observer"`
}
type Resource struct {
	Port      string `json:"port"`
	Ownership string `json:"ownership"`
	Release   string `json:"release,omitempty"`
	Deadline  string `json:"deadline"`
	Limit     int    `json:"limit"`
}

type Primitive struct {
	Effect   string            `json:"effect"`
	In       map[string]string `json:"in"`
	Out      map[string]string `json:"out,omitempty"`
	Terminal bool              `json:"terminal,omitempty"`
	Release  string            `json:"release,omitempty"`
}

// A rule extends the compiler with a typed projection, never host code.
// Both the source pin and the offered ports are part of its identity.
type Rule struct {
	Rows      *RowRead          `json:"rows,omitempty"`
	Version   int               `json:"version"`
	Digest    string            `json:"oracle_digest"`
	Operation string            `json:"operation"`
	Basis     string            `json:"basis"`
	Selector  string            `json:"selector"`
	Function  string            `json:"function"`
	Bind      map[string]string `json:"bind"`
	Selection *Selection        `json:"selection,omitempty"`
	Live      *LiveRead         `json:"live,omitempty"`
}

// RulePath is derived from a pinned operation, never a model supplied path.
func RulePath(id string) string {
	return filepath.Join("compiler", "rules", fmt.Sprintf("%x.json", sha256.Sum256([]byte(id))))
}

// HasHelper independently checks every edge and source position. A route
// cannot borrow another action's decision merely by naming a real helper.
func (inv *Inventory) HasHelper(op *Operation, s *Selection, want ActionHelper) bool {
	if op == nil || op.Declaration == nil {
		return false
	}
	if s == nil {
		return slices.Contains(op.Helpers, want)
	}
	if len(s.Via) > 5 || s.Argument == "" || len(s.Failures) == 0 {
		return false
	}
	if next := s.Follow; next != nil {
		if len(next.Via) == 0 || slices.Equal(s.Via, next.Via) || next.Protocol == "" || len(next.Failures) == 0 ||
			!inv.HasHelper(op, &Selection{Argument: s.Argument, Via: next.Via, Failures: next.Failures}, want) {
			return false
		}
	}
	seen := map[ActionHelper]bool{{Location: *op.Declaration, Symbol: op.Action}: true}
	next := op.Helpers
	for _, h := range s.Via {
		if seen[h] || !slices.Contains(next, h) {
			return false
		}
		seen[h] = true
		next = inv.goCalls[h]
	}
	return !seen[want] && slices.Contains(next, want)
}

func ReadRule(root, id string) (*Rule, error) {
	data, err := os.ReadFile(filepath.Join(root, RulePath(id)))
	if err != nil {
		return nil, err
	}
	var r Rule
	if err := StrictJSON(data, &r); err != nil {
		return nil, err
	}
	if r.Version != 1 || r.Operation != id || r.Digest == "" || r.Basis == "" {
		return nil, fmt.Errorf("invalid compiler rule for %s", id)
	}
	return &r, nil
}

func (r Route) CheckRule(root, digest string) error {
	return r.linkRule(root, digest, nil)
}

func (r Route) linkRule(root, digest string, modules map[string]*ir.Module) error {
	if err := r.checkExtensions(root, digest); err != nil {
		return err
	}
	if r.Runtime == nil || r.Runtime.Rule == nil {
		return nil
	}
	rule, err := ReadRule(root, r.ID)
	if err != nil {
		return fmt.Errorf("%s compiler rule: %w", r.ID, err)
	}
	if _, err := rule.Rows.linkDriver(root, digest, modules); err != nil {
		return fmt.Errorf("%s driver: %w", r.ID, err)
	}
	if rule.Digest != digest || !reflect.DeepEqual(rule, r.Runtime.Rule) || len(r.Decisions) != rule.Invocations() || slices.ContainsFunc(r.Decisions, func(d Decision) bool { return rule.Function != d.Function }) {
		return fmt.Errorf("stale compiler rule for %s, regenerate the command binding", r.ID)
	}
	return nil
}

// Ports are derived from the checked IR, including every field of every
// record. An observer, opaque argument or guessed result is not callable.
func DecisionPorts(b *ir.Bundle, name, target string) (Primitive, error) {
	d := Primitive{Effect: "ir.invoke", In: map[string]string{}, Out: map[string]string{}}
	f := b.Funcs[strings.TrimPrefix(name, "@")]
	if !strings.HasPrefix(name, "@") || f == nil || !f.Public() || f.Targets() != nil && !slices.Contains(f.Targets(), target) || len(f.Params) == 0 {
		return d, fmt.Errorf("%s needs a public decision for %s", name, target)
	}
	add := func(t *ir.Type, ports map[string]string, prefix string) error {
		if t.Kind == ir.KindString {
			ports[prefix+"value"] = "string"
			return nil
		}
		rec := b.Records[t.Name]
		if t.Kind != ir.KindRecord || rec == nil || len(rec.Fields) == 0 {
			return fmt.Errorf("%s needs a record projection for %s", name, t)
		}
		for _, field := range rec.Fields {
			ports[prefix+field.Name] = field.Type.String()
		}
		return nil
	}
	for i, p := range f.Params {
		if err := add(p.Type, d.In, fmt.Sprintf("p%d.", i)); err != nil {
			return d, err
		}
	}
	return d, add(f.Ret, d.Out, "")
}

func (o Offer) Proposal(digest, id, selector, function string, bind map[string]string) Rule {
	data, _ := json.Marshal(o)
	r := Rule{Version: 1, Digest: digest, Operation: id, Basis: fmt.Sprintf("%x", sha256.Sum256(data)), Selector: selector, Function: function, Bind: maps.Clone(bind)}
	if o.Rows != nil {
		// Own the full expression graph. The proposal can be mutated during repair.
		var copy struct {
			Rows *RowRead `json:"rows"`
		}
		if json.Unmarshal(data, &copy) == nil {
			r.Rows = copy.Rows
		}
	}
	// The catalog remains the independent authority for every proposal,
	// including retries after the candidate has been edited.
	if o.Selection != nil {
		s := *o.Selection
		s.Via, s.Failures = slices.Clone(s.Via), maps.Clone(s.Failures)
		if s.Repeats() {
			t := *s.Follow
			t.Via, t.Failures = slices.Clone(t.Via), maps.Clone(t.Failures)
			s.Follow = &t
		}
		r.Selection = &s
	}
	if o.Live != nil {
		live := *o.Live
		live.Inherited, live.Fields = slices.Clone(live.Inherited), maps.Clone(live.Fields)
		if p := live.Projection; p != nil {
			copy := *p
			copy.Inputs, copy.Fields = maps.Clone(p.Inputs), maps.Clone(p.Fields)
			if tr := p.Transform; tr != nil {
				clone := *tr
				clone.Casts, clone.Constants = maps.Clone(tr.Casts), maps.Clone(tr.Constants)
				if tr.Choice != nil {
					choice := *tr.Choice
					choice.Cases = maps.Clone(choice.Cases)
					clone.Choice = &choice
				}
				if tr.Skip != nil {
					skip := *tr.Skip
					clone.Skip = &skip
				}
				copy.Transform = &clone
			}
			live.Projection = &copy
		}
		r.Live = &live
	}
	return r
}

func (o Offer) Branch() string {
	if o.Rows != nil && o.Rows.Flow != nil && !o.Rows.Flow.Repeated {
		return "without --" + o.Selector
	}
	if o.Live != nil || o.Rows != nil && o.Rows.Table != nil {
		return "without --" + o.Selector
	}
	if o.Selection.Repeats() && o.Selection.Follow.Exclude != "" {
		return "--" + o.Selector + " without --" + o.Selection.Follow.Exclude
	}
	return "--" + o.Selector
}

// Wiring returns the available sources and destinations to the planner.
// Never suggest an edge here. Compatible types alone do not establish
// which values the oracle used.
func (o Offer) Wiring(decision Primitive) (inputs, outputs map[string]string) {
	inputs, outputs = map[string]string{}, map[string]string{}
	for flag, typ := range o.Inputs {
		if flag != o.Selector {
			// A resource name, an optional filter and a lookup error may
			// all be strings. Preserve their roles at the selection boundary
			// so neither the planner nor the checker treats them as aliases.
			if o.Selection != nil && typ == "string" || (o.Live != nil || o.Rows != nil) && typ != "endpoint" && typ != "duration" {
				typ = "argument<" + flag + ">"
			}
			outputs["arg."+flag] = typ
		}
	}
	add := func(name string, p Primitive) {
		for k, t := range p.In {
			inputs[name+"."+k] = t
		}
		for k, t := range p.Out {
			outputs[name+"."+k] = t
		}
	}
	for name, p := range o.Primitives {
		add(name, p)
	}
	add("invoke", decision)
	if row := o.Rows; row != nil {
		for k, typ := range row.Projection.Inputs {
			if inputs["invoke.p0."+k] == typ {
				inputs["invoke.p0."+k] = "row<" + k + ">"
			}
		}
		for k := range row.Projection.Results {
			if outputs["invoke."+k] != "" {
				outputs["invoke."+k] = "computed<" + k + ">"
			}
		}
	}
	if o.Selection.Repeats() {
		add("again", decision)
		for input, typ := range decision.In {
			if typ != "string" {
				continue
			}
			if input == "p0.value" {
				inputs["again."+input] = "returned<" + o.Selection.Argument + ">"
				continue
			}
			_, field, ok := strings.Cut(input, ".")
			if !ok {
				continue
			}
			inputs["invoke."+input] = "field<" + field + ">"
			inputs["again."+input] = "returned_field<" + field + ">"
		}
		outputs["again.value"] = "reselected<" + o.Selection.Argument + ">"
	}
	if o.Live != nil {
		if p := o.Live.Projection; p != nil {
			for key, name := range p.Inputs {
				dest := "invoke.p0." + key
				if inputs[dest] != "" && inputs[dest] == o.Inputs[name] {
					inputs[dest] = "argument<" + name + ">"
				}
			}
			if p.Transform != nil && p.Transform.Skip != nil && outputs["invoke.keep_empty"] == "bool" {
				outputs["invoke.keep_empty"] = "computed<keep_empty>"
			}
			for _, key := range p.Fields {
				src := "invoke." + key
				if outputs[src] == "bool" || p.Transform != nil && p.Transform.Choice != nil && p.Transform.Choice.Field != "" && p.Fields[p.Transform.Choice.Field] == key && outputs[src] == "i64" {
					outputs[src] = "computed<" + key + ">"
				}
			}
		}
		// Only the projected fields declared by the target can fill
		// the decision record. An omitted response count defaults to
		// zero in the target, and is always an IR integer.
		for name, role := range o.Primitives["target"].Out {
			if role != "field<"+name+">" {
				continue
			}
			typ := o.Inputs[name]
			if typ == "uint32" || typ == "int" || typ == "" && name == "wait" {
				typ = "i64"
			}
			key := "invoke.p0." + name
			if typ != "" && inputs[key] == typ {
				inputs[key] = role
			}
		}
	}
	if s := o.Selection; s != nil {
		if inputs["invoke.p0.value"] == "string" {
			inputs["invoke.p0.value"] = "argument<" + s.Argument + ">"
		}
		if outputs["invoke.value"] == "string" {
			outputs["invoke.value"] = "selected<" + s.Argument + ">"
		}
	}
	return inputs, outputs
}

// Validate the driver's advertised operations against the same capability
// registry used by the rest of the runtime. A missing primitive blocks
// only the affected action and does not consume a model attempt.
func (c *Catalog) CheckOfferFor(id string, o Offer) error {
	if err := c.Dependencies.CheckBranch(id, o); err != nil {
		return err
	}
	if err := c.CheckOffer(o); err != nil {
		c.Dependencies.RecordMissing(id, o, c.allowedCapabilities())
		return err
	}
	return nil
}

func (c *Catalog) CheckOffer(o Offer) error {
	allowed := c.allowedCapabilities()
	effects := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(o.Primitives)) {
		p := o.Primitives[name]
		if !allowed[p.Effect] {
			return fmt.Errorf("missing trusted capability %s with inputs %s", p.Effect, strings.Join(slices.Sorted(maps.Keys(p.In)), ", "))
		}
		if name == "" || name == "arg" || name == "invoke" || name == "again" || strings.Contains(name, ".") || len(p.In) == 0 || effects[p.Effect] {
			return fmt.Errorf("invalid runtime primitive %q", name)
		}
		effects[p.Effect] = true
	}
	if !allowed["ir.invoke"] || effects["ir.invoke"] {
		return fmt.Errorf("missing or duplicate trusted capability ir.invoke")
	}
	return nil
}

// Compose checks a proposed dataflow and lowers it to the existing runtime
// graph. Dependency order follows the selected wires. The terminal must
// consume the decision and each acquired resource must be released.
func (c *Catalog) Compose(b *ir.Bundle, rule Rule, function string) (Route, error) {
	fail := func(f string, a ...any) (Route, error) { return Route{}, fmt.Errorf(f, a...) }
	base := c.Lookup(rule.Operation)
	o, ok := c.Offers[rule.Operation]
	selectorType := "bool"
	if o.Rows != nil && o.Rows.Flow != nil && !o.Rows.Flow.Repeated {
		selectorType = "string"
	}
	if o.Rows != nil && o.Rows.Table != nil {
		selectorType = "string"
	}
	if o.Live != nil {
		if o.Selection != nil || o.NoArgs || o.Live.Method == "" {
			return fail("invalid live read")
		}
		selectorType = "string"
	}
	if !ok || base == nil || base.Group || !o.Rows.matchesWrappers(base.Wrappers) || o.Rows != nil && (o.Live != nil || o.Selection != nil || o.NoArgs) || len(o.Evidence) == 0 || len(o.Scenarios) == 0 || o.Helper.Symbol == "" || o.Helper.Line < 1 || !filepath.IsLocal(o.Helper.Source) || o.Selector == "" || o.Inputs[o.Selector] != selectorType {
		return fail("no checked composition opportunity for %s", rule.Operation)
	}
	if rule.Basis != o.Proposal(c.Digest, rule.Operation, "", "", nil).Basis || rule.Version != 1 || c.Digest != rule.Digest || rule.Selector != o.Selector || rule.Function != function || !reflect.DeepEqual(o.Selection, rule.Selection) || !reflect.DeepEqual(o.Live, rule.Live) || !reflect.DeepEqual(o.Rows, rule.Rows) {
		return fail("compiler rule must match the pin, offered ports, guarded flag and verified helper for %s", base.ID)
	}
	if err := c.CheckOfferFor(rule.Operation, o); err != nil {
		return Route{}, err
	}
	decision, err := DecisionPorts(b, rule.Function, c.Target)
	if err != nil {
		return Route{}, err
	}
	ports, sources := o.Wiring(decision)
	if !withinPortBudget(o.Rows != nil && o.Rows.Flow != nil, ports, sources, rule.Bind) {
		return fail("composition exceeds the port budget")
	}
	for _, k := range slices.Sorted(maps.Keys(rule.Bind)) {
		if ports[k] == "" {
			return fail("unknown destination %s. Use an input port from the catalog", k)
		}
	}
	f := b.Funcs[strings.TrimPrefix(function, "@")]
	nodes := maps.Clone(o.Primitives)
	if nodes == nil || nodes["invoke"].Effect != "" {
		return fail("invalid primitive registry")
	}
	nodes["invoke"] = decision
	if o.Selection.Repeats() {
		if o.Context == nil || f.Throws || f.Ret.Kind != ir.KindString || len(f.Params) == 0 || f.Params[0].Type.Kind != ir.KindString {
			return fail("follow-up needs two pinned calls to the same string decision")
		}
		nodes["again"] = decision
	}
	used := map[string]bool{}
	for _, port := range slices.Sorted(maps.Keys(ports)) {
		src := rule.Bind[port]
		node, _, _ := strings.Cut(port, ".")
		producer, _, _ := strings.Cut(src, ".")
		if sources[src] != ports[port] || node == producer {
			return fail("%s needs a %s from another node, got %q", port, ports[port], src)
		}
		used[src] = true
	}
	// An offer may include alternative sources. Only a registered flag
	// exposed by this action must be consumed. The guard uses the selector.
	for _, flag := range c.RegisteredFlags(base.ID) {
		if name := flag.Name; name != o.Selector && o.Inputs[name] != "" && !used["arg."+name] {
			return fail("unused registered flag --%s. Bind arg.%s to a compatible destination or narrow the driver's offer", name, name)
		}
	}
	if o.Live != nil || o.Rows != nil {
		if f.Throws || f.Ret.Kind != ir.KindRecord {
			return fail("a live read requires a pure record projection")
		}
	} else if !f.Throws && (o.Selection == nil || f.Ret.Kind != ir.KindString) {
		return fail("a non-throwing projection must select a string for the requested read")
	}
	project := func(node, role string) Decision {
		d := Decision{Role: role, Symbol: o.Helper.Symbol, Function: function, Throws: f.Throws, Returns: f.Ret.String(), Use: "project the measured result into the terminal"}
		for i, p := range f.Params {
			if p.Type.Kind == ir.KindString {
				d.Types = append(d.Types, "string")
				d.Arguments = append(d.Arguments, rule.Bind[fmt.Sprintf("%s.p%d.value", node, i)])
				continue
			}
			var fields []string
			for _, field := range b.Records[p.Type.Name].Fields {
				fields = append(fields, field.Name+":"+rule.Bind[fmt.Sprintf("%s.p%d.%s", node, i, field.Name)])
			}
			slices.Sort(fields)
			d.Types = append(d.Types, p.Type.String())
			d.Arguments = append(d.Arguments, "{"+strings.Join(fields, ",")+"}")
		}
		return d
	}
	d := project("invoke", "decision")
	rt := &Runtime{Rule: &rule, Evidence: slices.Clone(o.Evidence)}
	var terminal string
	var releases []string
	for _, name := range slices.Sorted(maps.Keys(nodes)) {
		p := nodes[name]
		step := RuntimeStep{Effect: p.Effect, Provides: "node." + name}
		if name == "invoke" {
			step.Requires = []string{"ir." + d.Role}
		}
		if name == "again" {
			step.Requires = []string{"ir.follow"}
		}
		fromDecision := false
		for _, port := range slices.Sorted(maps.Keys(p.In)) {
			src := rule.Bind[name+"."+port]
			producer, _, _ := strings.Cut(src, ".")
			if producer == "invoke" {
				fromDecision = true
			}
			if producer != "arg" {
				src = "node." + producer
			}
			if !slices.Contains(step.Requires, src) {
				step.Requires = append(step.Requires, src)
			}
		}
		if p.Terminal {
			if terminal != "" || (!fromDecision && o.Selection == nil && o.Live == nil) || p.Release != "" {
				return fail("one terminal must consume the verified decision")
			}
			terminal = step.Provides
		}
		if p.Release != "" {
			if len(releases) > 0 && o.Context == nil || p.In[p.Release] == "" || len(p.Out) != 0 {
				return fail("invalid cleanup for %s", name)
			}
			releases = append(releases, name)
		}
		if name != "invoke" && name != "again" {
			for _, k := range slices.Sorted(maps.Keys(p.Out)) {
				if !used[name+"."+k] {
					return fail("unconsumed runtime output %s.%s", name, k)
				}
			}
		}
		rt.Steps = append(rt.Steps, step)
	}
	if terminal == "" {
		return fail("missing terminal")
	}
	if s := o.Selection; s != nil || o.Live != nil {
		// A post-selection read may feed the terminal. Prove a data path
		// from the selected value to that terminal, never through cleanup.
		flows := map[string]bool{"node.invoke": true}
		for range rt.Steps {
			for _, step := range rt.Steps {
				if !slices.Contains(releases, strings.TrimPrefix(step.Provides, "node.")) && slices.ContainsFunc(step.Requires, func(n string) bool { return flows[n] }) {
					flows[step.Provides] = true
				}
			}
		}
		if !flows[terminal] || s.Repeats() && (!flows["node.again"] || !used["again.value"]) {
			return fail("the decision must feed the terminal through the requested read")
		}
		if s != nil && (o.NoArgs || o.Inputs[s.Argument] != "string" || rule.Bind["invoke.p0.value"] != "arg."+s.Argument) {
			return fail("the selected %s must come from its positional input and feed the terminal", s.Argument)
		}
	}
	rt.Goal = terminal
	if len(releases) > 1 {
		// Context resources are declared in acquisition order.
		releases = nil
		for _, r := range slices.Backward(o.Context.Resources) {
			if name, _, ok := strings.Cut(r.Release, "."); ok {
				releases = append(releases, name)
			}
		}
	}
	for _, release := range releases {
		for i := range rt.Steps {
			if rt.Steps[i].Provides == "node."+release {
				rt.Steps[i].Requires = append(rt.Steps[i].Requires, rt.Goal)
				rt.Goal = rt.Steps[i].Provides
			}
		}
	}
	r := *base
	for i := range rt.Steps {
		if rt.Steps[i].Provides == rt.Goal {
			rt.Goal = base.ID + " " + o.Branch()
			rt.Steps[i].Provides = rt.Goal
			break
		}
	}
	r.Runtime, r.Inputs, r.Decisions, r.Scenarios, r.Missing = rt, maps.Clone(o.Inputs), []Decision{d}, slices.Clone(o.Scenarios), nil
	r.Scope = r.Name + " " + o.Branch() + " (read-only)"
	if o.Live != nil {
		r.Decisions[0].Use = "determine the response count before the live query"
	}
	if o.Rows != nil {
		r.Decisions[0].Use = "apply a measured projection to each returned row"
		if o.Rows.Flow != nil {
			if o.Rows.Flow.Repeated {
				r.Decisions[0].Use = "decide whether to retain a record and advance the request cursor"
			} else {
				r.Decisions[0].Use = "compute ordering, labels and totals for a single terminal render"
				if scope := o.Rows.Paths["scope"]; scope != "" {
					if len(scope) > 160 || strings.ContainsAny(scope, "\n\r\x00") {
						return fail("invalid driver scope")
					}
					r.Scope = r.Name + " " + scope
				}
			}
		}
		if o.Rows.Table != nil {
			r.Decisions[0].Use = "count status categories and select how many details to show per row"
		}
		if o.Rows.Pages != nil {
			r.Decisions[0].Use = "decide discovery, request state, page continuation and response handling"
			if field := o.Rows.Pages.Group; field != "" {
				r.Scope = r.Name + " --" + o.Selector + " (read-only, explicit " + field + ")"
			}
		}
		if o.Rows.Reply != nil {
			r.Decisions[0].Use = "resolve the first reply and failures before rendering the requested field"
		}
	}
	if o.NoArgs {
		r.Scope = r.Name + " --" + o.Selector + " (read-only, no positional arguments)"
	}
	if s := o.Selection; s != nil {
		r.Scope = r.Name + " --" + o.Selector + " (read-only, explicit " + s.Argument + ")"
		if s.Child != "" {
			if s.Optional || s.Repeats() || o.Inputs[s.Child] != "string" || s.Child == s.Argument || !used["arg."+s.Child] {
				return fail("a child selection needs a distinct explicit key")
			}
			r.Scope = r.Name + " --" + o.Selector + " (read-only, explicit " + s.Argument + " and " + s.Child + ")"
		}
		if s.Optional {
			r.Scope = r.Name + " --" + o.Selector + " (read-only, optional " + s.Argument + ")"
		}
		d.Use = "select the " + s.Argument + " before the requested read"
		r.Decisions[0] = d
		if s.Repeats() {
			follow := project("again", "follow")
			follow.Use = "select the follow-up from the returned identity"
			r.Decisions = append(r.Decisions, follow)
			r.Scope = r.Name + " " + o.Branch() + " (read-only, explicit " + s.Argument + ")"
		}
	}
	r.FollowUp = []string{"Other modes of " + r.Name}
	r.Profile = rt.Goal
	if r.Effects, err = r.Assemble(); err != nil {
		return Route{}, err
	}
	if err := o.CheckLifecycle(r.Effects, rule.Bind); err != nil {
		return Route{}, err
	}
	if err := r.Check(b, c.Target); err != nil {
		return Route{}, err
	}
	return r, nil
}

// ReplyPath binds an explicit lookup argument and host filter to the
// SDK options, then projects an optional field of the first response.
// The selector is a flag declared by the enclosing command.
type ReplyPath struct {
	Nested   string `json:"nested"`
	Field    string `json:"field"`
	Argument string `json:"argument"`
	Filter   string `json:"filter"`
	Value    string `json:"value"`
}

// PageRead binds a bounded read to the checked consumer of its elements.
// The stride can differ from the request size. Only observed source
// literals are carried here. Server payloads cannot choose the endpoint.
type PageRead struct {
	Size        int    `json:"size"`
	Stride      int    `json:"stride"`
	Group       string `json:"group,omitempty"`
	Empty       string `json:"empty"`
	Unavailable string `json:"unavailable"`
}

// TableRead records literal headings and status/detail thresholds observed in
// the oracle. These values cannot supply format strings or host operations.
type TableRead struct {
	Title     string   `json:"title"`
	Headers   []string `json:"headers"`
	Success   int      `json:"success"`
	Threshold int      `json:"threshold"`
	Preview   int      `json:"preview"`
}

// RowRead describes a projection over the result of an authorized SDK read.
// Steps operate on one row. Only the measured IR executes these decisions.
// The optional literal belongs to the calling action, not to the shared helper.
type RowRead struct {
	Flow       *driverir.Ref     `json:"flow,omitempty"`
	Table      *TableRead        `json:"table,omitempty"`
	Pages      *PageRead         `json:"pages,omitempty"`
	Reply      *ReplyPath        `json:"reply,omitempty"`
	Setup      ActionHelper      `json:"setup"`
	Wrapper    *ActionHelper     `json:"wrapper,omitempty"`
	Method     string            `json:"method"`
	Choice     *bool             `json:"choice,omitempty"`
	Paths      map[string]string `json:"paths,omitempty"`
	Projection RowProgram        `json:"projection"`
}

// A closed, acyclic expression graph. Inputs and operations are evidence
// for deterministic lowering, never source strings to paste into a host.
type RowProgram struct {
	Inputs  map[string]string `json:"inputs"`
	Steps   []RowStep         `json:"steps"`
	Results map[string]string `json:"results"`
}
type RowStep struct {
	Candidates []string `json:"candidates,omitempty"`
	Op         string   `json:"op"`
	Args       []string `json:"args"`
	Text       string   `json:"text,omitempty"`
}

func (r *RowRead) matchesWrappers(w []ActionWrapper) bool {
	if r == nil || r.Wrapper == nil {
		return len(w) == 0
	}
	return len(w) == 1 && w[0].Symbol == r.Wrapper.Symbol && w[0].Declaration != nil && *w[0].Declaration == r.Wrapper.Location
}

// The ordinary budget limits model-selected connections. A structured
// projection can expose a larger, fully determined record on both sides
// of the IR call. Only unique, type-directed connections qualify for it.
// The number of host calls and the resource grants are unchanged.
func withinPortBudget(driver bool, ports, sources, bind map[string]string) bool {
	if len(ports) == 0 || len(bind) > 96 {
		return false
	}
	if len(ports) <= 64 && len(bind) <= 64 {
		return true
	}
	if !driver || len(ports) != len(bind) || len(sources) > 128 {
		return false
	}
	for dest, typ := range ports {
		node, _, _ := strings.Cut(dest, ".")
		unique := ""
		for src, t := range sources {
			if typ == t && !strings.HasPrefix(src, node+".") {
				if unique != "" {
					return false
				}
				unique = src
			}
		}
		if unique == "" || unique != bind[dest] {
			return false
		}
	}
	return true
}
