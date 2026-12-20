package synthesis

import (
	"fmt"
	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
)

// Inspection is untrusted planning evidence. It is transported only by
// inventory. Runtime bindings must be reconstructed from the pin.
type Inspection struct {
	Driver   *DriverEvidence    `json:"driver,omitempty"`
	Evidence string             `json:"evidence_sha256,omitempty"`
	Decision *ActionHelper      `json:"decision,omitempty"`
	Action   ActionHelper       `json:"action"`
	Branch   string             `json:"branch"`
	State    string             `json:"state"`
	Uses     []HostUse          `json:"uses,omitempty"`
	Guards   []GuardEvidence    `json:"guards,omitempty"`
	Fields   []InputEvidence    `json:"fields,omitempty"`
	Writes   []ConditionalWrite `json:"writes,omitempty"`
	Reasons  []Issue            `json:"reasons,omitempty"`
	Parts    *Fragments         `json:"-"`
}

// DriverEvidence records the proposed limits for one typed source call.
// Only a successful in-memory transport check can populate Endpoint.
// This stays in the command plan. It never supplies runtime permissions,
// generated code or comparison answers.
type DriverEvidence struct {
	Site     CallSite `json:"site"`
	Protocol string   `json:"protocol"`
	Request  string   `json:"request,omitempty"`
	Response string   `json:"response,omitempty"`
	Endpoint string   `json:"measured_endpoint,omitempty"`
	Limits   string   `json:"limits"`
	Cleanup  string   `json:"cleanup"`
	Tests    []string `json:"tests"`
}

type Issue struct {
	Kind string `json:"kind"`
	Location
	Detail string `json:"detail"`
	Next   string `json:"next"`
}
type GuardEvidence struct {
	Location
	Input    string `json:"input"`
	Test     string `json:"test"`
	Excludes string `json:"excludes"`
}
type InputEvidence struct {
	Receiver string   `json:"receiver"`
	Site     CallSite `json:"site"`
	Input    string   `json:"input"`
	Member   string   `json:"member"`
	Type     string   `json:"type"`
	Default  []string `json:"default,omitempty"`
	Position int      `json:"position,omitempty"`
	Fields   []string `json:"fields,omitempty"`
}
type ConditionalWrite struct {
	Location
	Before   bool   `json:"before,omitempty"`
	Target   string `json:"target"`
	Left     string `json:"left"`
	Nonempty bool   `json:"nonempty,omitempty"`
	Operator string `json:"operator,omitempty"`
	Right    string `json:"right,omitempty"`
	Value    string `json:"value"`
}

// An inventory response can describe a guarded branch without an offer.
// The planner selects references, never executable code. The harness
// joins the pinned guard, decision, operation, observer and typed fields.
type Fragments struct {
	Selection  *Selection           `json:"selection,omitempty"`
	Guard      string               `json:"guard"`
	Decision   ActionHelper         `json:"decision"`
	Evidence   []CallSite           `json:"evidence"`
	Inputs     map[string]string    `json:"inputs"`
	Primitives map[string]Primitive `json:"primitives"`
	Scenarios  []string             `json:"scenarios"`
	Context    *BranchEvidence      `json:"context"`
	Event      *EventShape          `json:"event,omitempty"`
}

type EventShape struct {
	Transform *ReadTransform    `json:"transform,omitempty"`
	Nested    string            `json:"nested"`
	Setup     ActionHelper      `json:"setup"`
	Inherited []string          `json:"inherited"`
	Computed  map[string]string `json:"computed"`
}

type Projection struct {
	Transform *ReadTransform    `json:"transform,omitempty"`
	Nested    string            `json:"nested"`
	Setup     ActionHelper      `json:"setup"`
	Inputs    map[string]string `json:"inputs"`
	Fields    map[string]string `json:"fields"`
}

// Keep executable and planning JSON separate even when decoded together.
type InventoryResponse struct {
	Assessment map[string]extensionir.Assessment   `json:"acquisition_assessments,omitempty"`
	CallGraph  map[string]extensionir.Dependencies `json:"acquisition_calls,omitempty"`
	DriverIR   map[string]driverir.Finding         `json:"driver_ir,omitempty"`
	*Catalog
	Inspections map[string]*Inspection `json:"inspections,omitempty"`
	Fragments   map[string]*Fragments  `json:"fragments,omitempty"`
}

// Attach accepts observations, never a runtime or additional authority.
// Persist only Inspection. The next process has to inspect the driver again.
func (r *InventoryResponse) Attach() error {
	if r.Catalog == nil {
		return fmt.Errorf("missing runtime catalog")
	}
	r.Catalog.AcquisitionCalls = r.CallGraph
	r.Catalog.Assessments = r.Assessment
	// A direct driver offer must never bypass the reference check. This
	// kind of read is assembled only after independent source validation.
	for id, offer := range r.Offers {
		if offer.Live != nil && offer.Live.Projection != nil {
			return fmt.Errorf("unexpected preassembled projection for %s", id)
		}
	}
	for _, row := range r.Routes {
		if row.Runtime != nil && row.Runtime.Rule != nil && row.Runtime.Rule.Live != nil && row.Runtime.Rule.Live.Projection != nil {
			return fmt.Errorf("unexpected preassembled runtime for %s", row.ID)
		}
	}
	for id, i := range r.Inspections {
		row := r.Lookup(id)
		if row == nil || row.Group || i == nil || row.Declaration == nil || i.Action.Symbol != row.Action || i.Action.Location != *row.Declaration || i.Branch == "" {
			return fmt.Errorf("unresolved branch inspection for %s", id)
		}
		for _, u := range i.Uses {
			if !slices.Contains(r.HostUses[id], u) {
				return fmt.Errorf("inspection for %s cites an unrelated host call", id)
			}
		}
		if d := i.Driver; d != nil {
			if !slices.ContainsFunc(i.Uses, func(u HostUse) bool {
				return u.CallSite == d.Site && u.Via == i.Action.Symbol && u.Signature != ""
			}) || d.Protocol == "" || d.Limits == "" || d.Cleanup == "" || len(d.Tests) == 0 ||
				(d.Endpoint != "" && (d.Request == "" || d.Response == "")) {
				return fmt.Errorf("unresolved driver evidence for %s", id)
			}
		}
		i.Parts, i.Decision = nil, nil
		if i.State == "ready" && r.Fragments[id] == nil {
			return fmt.Errorf("missing branch fragments for %s", id)
		}
	}
	for id, f := range r.Fragments {
		a := r.Inspections[id]
		_, offered := r.Offers[id]
		if a == nil || f == nil || offered || a.State != "ready" || len(a.Reasons) != 0 || r.Lookup(id).Runtime != nil {
			return fmt.Errorf("unexpected branch fragments for %s", id)
		}
		a.Parts, a.Decision = f, &f.Decision
	}
	r.Catalog.Findings = r.DriverIR
	r.Catalog.Inspections = r.Inspections
	return nil
}

func (i *Inspection) Reject(kind, detail, next string) {
	i.State = "rejected"
	i.Reasons = append(i.Reasons, Issue{Kind: kind, Location: i.Action.Location, Detail: detail, Next: next})
	i.Parts = nil
}

func (i *Inspection) Next() string {
	if i == nil {
		return ""
	}
	if len(i.Reasons) > 0 {
		return i.Reasons[0].Detail + ". Next, " + i.Reasons[0].Next
	}
	if i.State == "ready" {
		return "Resolve the guarded offer from inspected inputs"
	}
	return ""
}

// The only exception to direct delegation is a projection of the action
// itself. Prove the setup edge separately so a projection cannot borrow a
// different receiver's count, permissions or lifetime.
func (inv *Inventory) HasDecision(op *Operation, s *Selection, live *LiveRead, rows *RowRead, want ActionHelper) bool {
	if rows != nil {
		if s != nil || live != nil || op == nil || op.Declaration == nil || !rows.matchesWrappers(op.Wrappers) {
			return false
		}
		if f := rows.Flow; f != nil {
			return f.Valid() && f.Decision == want.Symbol && rows.Reply == nil && rows.Choice == nil && rows.Wrapper != nil &&
				(op.Action == want.Symbol && *op.Declaration == want.Location || inv.HasHelper(op, nil, want)) && slices.Contains(inv.goCalls[want], rows.Setup)
		}
		if rows.Table != nil {
			return rows.Wrapper != nil && rows.Reply == nil && rows.Choice == nil && rows.Pages == nil &&
				op.Action == want.Symbol && *op.Declaration == want.Location && slices.Contains(inv.goCalls[want], rows.Setup)
		}
		if rows.Wrapper == nil {
			return rows.Pages == nil && rows.Choice == nil && op.Action == want.Symbol && *op.Declaration == want.Location && inv.HasHelper(op, nil, rows.Setup)
		}
		return rows.Reply == nil && (rows.Pages != nil) != (rows.Choice != nil) && inv.HasHelper(op, nil, want) && slices.Contains(inv.goCalls[want], rows.Setup)
	}
	if live == nil || live.Projection == nil {
		return inv.HasHelper(op, s, want)
	}
	return s == nil && op != nil && op.Declaration != nil && op.Action == want.Symbol && *op.Declaration == want.Location && inv.HasHelper(op, nil, live.Projection.Setup)
}

func (i *Inspection) Resolvable() bool {
	return i != nil && i.State == "ready" && i.Parts != nil && len(i.Reasons) == 0
}

// References reconstructs the unique supported join. It is a validation
// oracle only. Never place these answers or the assembled offer in a prompt.
func (i *Inspection) References() (map[string]string, error) {
	f := i.Parts
	if !i.Resolvable() || f == nil || f.Context == nil || len(f.Context.Effects) != 1 || len(f.Context.Resources) != 1 || f.Guard == "" || len(f.Scenarios) < 2 || len(i.Guards) == 0 || f.Decision.Symbol == "" {
		return nil, fmt.Errorf("expected a single bounded effect, guard, observer and decision")
	}
	x, res := f.Context.Effects[0], f.Context.Resources[0]
	if !slices.ContainsFunc(i.Uses, func(h HostUse) bool {
		return h.CallSite == x.Site && h.Signature == x.Signature && h.API == x.API && h.Via == x.Via
	}) ||
		!slices.ContainsFunc(i.Guards, func(g GuardEvidence) bool { return g.Input == f.Guard && g.Test != "" && g.Excludes != "" }) ||
		res.Ownership != "owned" || res.Limit != 1 || res.Deadline == "" || res.Release == "" || !slices.Contains(f.Scenarios, x.Observer) {
		return nil, fmt.Errorf("missing pinned guard, call, observation or cleanup")
	}
	refs := map[string]string{"guard": f.Guard, "decision": f.Decision.Symbol, "request": x.Site.Call, "observer": x.Observer, "release": res.Release}
	if ev := f.Event; ev != nil {
		if f.Selection != nil || f.Decision != i.Action || len(i.Writes) == 0 && (ev.Transform == nil || ev.Transform.Choice == nil) || len(i.Writes) > 16 || ev.Nested == "" || ev.Setup.Symbol == "" {
			return nil, fmt.Errorf("missing conditional evidence")
		}
		refs["setup"] = ev.Setup.Symbol
		for _, s := range i.Fields {
			if s.Member == "" || f.Inputs[s.Input] != s.Type || s.Type == "" || !slices.Contains(f.Evidence, s.Site) {
				return nil, fmt.Errorf("unresolved input %s", s.Input)
			}
			for _, key := range s.Fields {
				if key == "" || refs["field."+key] != "" {
					return nil, fmt.Errorf("ambiguous field %s", key)
				}
				refs["field."+key] = s.Input
			}
		}
	} else if f.Selection == nil || f.Selection.Argument == "" {
		return nil, fmt.Errorf("unresolved decision input")
	} else {
		refs["argument"] = f.Selection.Argument
	}
	return refs, nil
}

// Assemble accepts only references to evidence from this inspection.
// A proposal cannot introduce an API, flag, literal or observer.
func (i *Inspection) Assemble(refs map[string]string) (Offer, error) {
	want, err := i.References()
	if err != nil {
		return Offer{}, err
	}
	if len(refs) != len(want) {
		return Offer{}, fmt.Errorf("resolve each of %d evidence slots exactly once", len(want))
	}
	for _, k := range slices.Sorted(maps.Keys(want)) {
		v := want[k]
		if v == "" || refs[k] != v {
			return Offer{}, fmt.Errorf("reinspect %s against the pinned source and typed port", k)
		}
	}
	f := i.Parts
	o := Offer{Selector: refs["guard"], Helper: f.Decision, Selection: f.Selection, Evidence: f.Evidence, Inputs: f.Inputs, Primitives: f.Primitives, Scenarios: f.Scenarios, Context: f.Context}
	if ev := f.Event; ev != nil {
		p := &Projection{Transform: ev.Transform, Nested: ev.Nested, Setup: ev.Setup, Inputs: map[string]string{}, Fields: map[string]string{}}
		o.Live = &LiveRead{Method: refs["request"], Inherited: ev.Inherited, Fields: map[string]string{}, Projection: p}
		for k, v := range refs {
			key, ok := strings.CutPrefix(k, "field.")
			if !ok {
				continue
			}
			if member, ok := strings.CutPrefix(key, "decision."); ok {
				p.Inputs[member] = v
			} else {
				o.Live.Fields[key] = v
			}
		}
		for field := range ev.Computed {
			p.Fields[field] = contract.FuncNameFor(field)
		}
	}
	return o, nil
}

// A typed host call without a reviewed observer or permission remains a
// request for a driver change. Coalesce callers with the same contract.
func (p *DependencyPlan) RecordInspection(id string, a *Inspection) {
	if p == nil || a == nil {
		return
	}
	for _, u := range a.Uses {
		if u.Signature == "" || u.Via != a.Action.Symbol || !slices.ContainsFunc(a.Reasons, func(r Issue) bool {
			return (r.Kind == "unauthorized" || r.Kind == "observation" || r.Kind == "comparison") && r.Location == u.Location
		}) {
			continue
		}
		at := slices.IndexFunc(p.Gaps, func(g PrimitiveGap) bool { return g.API == u.API && g.Signature == u.Signature })
		if at < 0 {
			at = len(p.Gaps)
			p.Gaps = append(p.Gaps, PrimitiveGap{Effect: "driver.review", API: u.API, Signature: u.Signature, Limits: "one read, request deadline, no alternate input", Cleanup: "release the source and close the connection on every exit", Tests: []string{"alternate path before effects", "malformed response", "request timeout", "empty response"}})
		}
		g := &p.Gaps[at]
		if d := a.Driver; d != nil && d.Site == u.CallSite {
			g.Limits, g.Cleanup = d.Limits, d.Cleanup
			g.Tests = appendDistinct(g.Tests, d.Tests...)
		}
		if !slices.Contains(g.Scope, id) {
			g.Scope = append(g.Scope, id)
		}
		if !slices.Contains(g.Branches, a.Branch) {
			g.Branches = append(g.Branches, a.Branch)
		}
		if !slices.Contains(g.Sites, u.CallSite) {
			g.Sites = append(g.Sites, u.CallSite)
		}
	}
}

// ReadTransform describes closed scalar operations on a typed request
// and the shape of its optional row predicate. Enum values are observed
// by the probe, never inferred from the labels or the order of cases.
type ReadTransform struct {
	Constants map[string]bool   `json:"constants,omitempty"`
	Casts     map[string]string `json:"casts,omitempty"`
	Choice    *EnumChoice       `json:"choice,omitempty"`
	Skip      *EmptyFilter      `json:"skip,omitempty"`
}

type EnumChoice struct {
	Type    string            `json:"type"`
	Input   string            `json:"input"`
	Field   string            `json:"field"`
	Cases   map[string]string `json:"cases"`
	Default string            `json:"default"`
}

type EmptyFilter struct {
	Input string `json:"input"`
	Count string `json:"count"`
}
