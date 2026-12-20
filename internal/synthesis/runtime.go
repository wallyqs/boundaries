package synthesis

import (
	"encoding/hex"
	"fmt"
	"go/token"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
)

// DisplayColumn selects a typed host value and a checked rendering
// operation. Its label and fallback are literal data from the pin.
type DisplayColumn struct {
	Label     string `json:"label"`
	Field     string `json:"field"`
	Render    string `json:"render,omitempty"`
	Otherwise string `json:"otherwise,omitempty"`
}

// ActionPath is a bounded branch of an inventoried action. Call names are
// tied to resolved SDK methods, not inferred from a common spelling. The
// project must independently reconstruct the branch before emission.
type ActionPath struct {
	Acquired    *extensionir.Link `json:"acquired,omitempty"`
	Sequence    *OptionSequence   `json:"sequence,omitempty"`
	Choice      *EffectChoice     `json:"choice,omitempty"`
	Invocation  *Invocation       `json:"invocation,omitempty"`
	ZeroStrings []string          `json:"zero_strings,omitempty"`
	Columns     []DisplayColumn   `json:"columns,omitempty"`
	// The project derives the action statements from its trusted lowering.
	// Shared options are checked separately and can vary after discovery.
	Setup       int                   `json:"setup_statements"`
	BodySHA     string                `json:"body_sha256"`
	Family      string                `json:"family"`
	Operation   string                `json:"operation"`
	Messages    map[string]string     `json:"messages,omitempty"`
	Ports       map[string]string     `json:"ports"`
	Access      []PathAccess          `json:"access"`
	Projections map[string]RowProgram `json:"projections,omitempty"`
}

type PathAccess struct {
	CallSite
	Via string `json:"via"`
	API string `json:"api"`
}

// Runtime is a project-provided goal and an unordered set of trusted
// primitives. Inputs are supplied by parsed arguments (arg.*) and verified
// decisions (ir.*). All other resources must be produced by another step.
// The adapter is the ordered projection of these steps stored in Effects.
type Runtime struct {
	Path           *ActionPath   `json:"path,omitempty"`
	Goal           string        `json:"goal"`
	ValidationOnly bool          `json:"validation_only,omitempty"`
	Evidence       []CallSite    `json:"evidence"`
	Steps          []RuntimeStep `json:"steps"`
	Rule           *Rule         `json:"rule,omitempty"`
}

type CallSite struct {
	Location
	Call string `json:"call"`
}

type RuntimeStep struct {
	Effect   string   `json:"effect"`
	Requires []string `json:"requires"`
	Provides string   `json:"provides"`
}

// Assemble derives a deterministic order from the end result. Refuse
// ambiguity, cycles and effects unrelated to the goal, even when proposed
// by a model that inspected a larger registry.
func (r Route) Assemble() ([]string, error) {
	p := r.Runtime
	if p == nil || p.Goal == "" || len(p.Evidence) == 0 || len(p.Evidence) > 128 || len(p.Steps) == 0 || len(p.Steps) > 64 ||
		r.Group || r.Action == "" || r.Declaration == nil || r.Declaration.Line < 1 || !filepath.IsLocal(r.Declaration.Source) {
		return nil, fmt.Errorf("%s needs a bounded runtime graph with pinned action evidence", r.ID)
	}
	for _, site := range p.Evidence {
		if site.Call == "" || site.Line < 1 || !filepath.IsLocal(site.Source) || filepath.Clean(site.Source) != site.Source {
			return nil, fmt.Errorf("invalid runtime evidence for %s", r.ID)
		}
	}
	if p.Path != nil {
		if err := r.checkActionPath(); err != nil {
			return nil, err
		}
	}
	available := make(map[string]bool)
	for name := range r.Inputs {
		available["arg."+name] = true
	}
	for _, d := range r.Decisions {
		if d.Role == "" || available["ir."+d.Role] || slices.Contains(r.Observations, d.Function) {
			return nil, fmt.Errorf("invalid decision input %q", d.Role)
		}
		available["ir."+d.Role] = true
	}
	byResource := make(map[string]RuntimeStep)
	effects := make(map[string]bool)
	consumed := make(map[string]bool)
	for _, step := range p.Steps {
		duplicate := effects[step.Effect]
		if step.Effect == "ir.invoke" && p.Rule.Invocations() == 2 {
			if !(step.Provides == "node.invoke" && slices.Contains(step.Requires, "ir.decision") || step.Provides == "node.again" && slices.Contains(step.Requires, "ir.follow")) {
				return nil, fmt.Errorf("undeclared repeated invocation")
			}
			duplicate = false
		}
		if step.Effect == "" || duplicate || len(step.Requires) == 0 && !(r.DirectOutput() && step.Effect == extensionir.FreshValue) || len(step.Requires) > 32 {
			return nil, fmt.Errorf("missing requirements or duplicate runtime effect %q", step.Effect)
		}
		key := step.Provides
		if _, exists := byResource[key]; exists || key == "" || strings.HasPrefix(key, "arg.") || strings.HasPrefix(key, "ir.") {
			return nil, fmt.Errorf("ambiguous or reserved runtime resource %q", key)
		}
		effects[step.Effect] = true
		byResource[key] = step
	}
	var order []string
	visiting := make(map[string]bool)
	var supply func(string) error
	supply = func(key string) error {
		if available[key] {
			return nil
		}
		if visiting[key] {
			return fmt.Errorf("runtime dependency cycle at %s", key)
		}
		step, ok := byResource[key]
		if !ok {
			return fmt.Errorf("no capability supplies %s", key)
		}
		visiting[key] = true
		for _, need := range step.Requires {
			consumed[need] = true
			if err := supply(need); err != nil {
				return err
			}
		}
		delete(visiting, key)
		available[key] = true
		order = append(order, step.Effect)
		return nil
	}
	if err := supply(p.Goal); err != nil {
		return nil, err
	}
	if len(order) != len(p.Steps) {
		return nil, fmt.Errorf("unreachable effects outside runtime goal %s", p.Goal)
	}
	for _, d := range r.Decisions {
		if !consumed["ir."+d.Role] {
			return nil, fmt.Errorf("unused runtime decision %s", d.Role)
		}
	}
	return order, nil
}

func (r Route) CheckAdapter(effects []string) error {
	order, err := r.Assemble()
	if err != nil {
		return err
	}
	if !slices.Equal(order, effects) {
		for i, effect := range order {
			if i >= len(effects) || effects[i] != effect {
				return fmt.Errorf("step %d needs %s to satisfy the dependency order", i+1, effect)
			}
		}
		return fmt.Errorf("unexpected effect after %s", order[len(order)-1])
	}
	return nil
}

func (c *Catalog) allowedCapabilities() map[string]bool {
	allowed := make(map[string]bool)
	for _, cap := range c.Capabilities {
		_, duplicate := allowed[cap.Name]
		allowed[cap.Name] = !duplicate && cap.Input != "" && cap.Output != "" && len(cap.Effects) > 0 && cap.Limit != "" && cap.Start != "" && cap.Cleanup != ""
	}
	return allowed
}

// PrepareAdapters runs on a fresh project inventory, never on an installed
// program. An unsupported action remains a milestone and cannot prevent
// independent commands from being considered.
func (c *Catalog) PrepareAdapters(check func(CallSite) error) {
	allowed := c.allowedCapabilities()
	for i := range c.Routes {
		r := &c.Routes[i]
		if r.Runtime == nil {
			continue
		}
		r.Profile, r.Effects = "", nil
		order, err := r.Assemble()
		if err != nil {
			r.Missing = append(r.Missing, err.Error())
			continue
		}
		for _, site := range r.Runtime.Evidence {
			if check == nil {
				r.Missing = append(r.Missing, "Cannot validate runtime evidence")
				break
			}
			if err := check(site); err != nil {
				r.Missing = append(r.Missing, err.Error())
				break
			}
		}
		if p := r.Runtime.Path; p != nil {
			for _, want := range p.Access {
				found, typed := false, false
				for _, u := range c.HostUses[r.ID] {
					if u.CallSite == want.CallSite && u.API == want.API && u.Via == want.Via {
						found = true
						if seq := p.Sequence; seq != nil && u.Signature != "" && !seq.accepts(u.API, p.Operation, u.Signature) {
							r.Missing = append(r.Missing, fmt.Sprintf("variadic SDK signature disagrees with %s at %s:%d", u.API, u.Source, u.Line))
							typed = true
							break
						}
						if i := p.Invocation; i != nil && u.API == i.Package+"."+p.Operation && u.Signature != "" && !i.accepts(u.Signature) {
							r.Missing = append(r.Missing, fmt.Sprintf("SDK argument types disagree with %s at %s:%d", u.API, u.Source, u.Line))
							typed = true
							break
						}
						if u.Signature != "" {
							typed = true
							break
						}
					}
				}
				if !typed {
					need := "Missing typed call"
					if found {
						need = "Missing signature for indexed call"
					}
					r.Missing = append(r.Missing, fmt.Sprintf("%s %s in %s at %s:%d", need, want.API, want.Via, want.Source, want.Line))
				}
			}
		}
		for _, name := range order {
			if !allowed[name] {
				r.Missing = append(r.Missing, "Missing trusted runtime capability "+name)
			}
		}
		if len(r.Missing) == 0 {
			r.Profile, r.Effects = r.Runtime.Goal, order
		}
	}
}

// DirectOutput has no caller-controlled input or policy decision. The
// driver proves the exact producer and sink during each re-link. Require
// the complete effect graph here before allowing a nullary runtime step.
func (r Route) DirectOutput() bool {
	rt := r.Runtime
	if rt == nil || rt.Path == nil || rt.Path.Acquired == nil || !rt.Path.Acquired.Direct || !rt.Path.Acquired.Local ||
		len(r.Inputs)+len(r.Decisions)+len(r.Extensions)+len(r.Observations)+len(rt.Path.Ports)+len(rt.Path.ZeroStrings) > 0 ||
		len(rt.Steps) != 2 || len(rt.Evidence) != 2 {
		return false
	}
	source, sink := rt.Steps[0], rt.Steps[1]
	return source.Effect == extensionir.FreshValue && len(source.Requires) == 0 &&
		sink.Effect == "terminal.write" && slices.Equal(sink.Requires, []string{source.Provides}) &&
		sink.Provides == rt.Goal && rt.Evidence[0].Call != rt.Evidence[1].Call
}

// A projected path is usable only with complete effect and measurement
// evidence. In particular a field projection can never add a host operation
// or provide an arbitrary new symbol to the probe compiler.
func (r Route) checkActionPath() error {
	rt := r.Runtime
	p := rt.Path
	if _, err := hex.DecodeString(p.BodySHA); len(p.BodySHA) != 64 || err != nil || p.Setup < 1 || p.Setup > 8 {
		return fmt.Errorf("%s needs checked action statements", r.ID)
	}
	// A checked selector may route distinct options to different cases.
	portLimit, projectionLimit := 32, 8
	if p.Acquired != nil {
		projectionLimit = extensionir.DecisionLimit
		if err := p.Acquired.Check(); err != nil {
			return err
		}
		if p.Family != "acquired" || p.Choice != nil || p.Invocation != nil || p.Sequence != nil || len(p.Projections) != len(r.Decisions) {
			return fmt.Errorf("ambiguous learned action %s", r.ID)
		}
	} else if p.Family == "acquired" {
		return fmt.Errorf("missing extension link for %s", r.ID)
	}
	if p.Choice != nil {
		if err := r.checkEffectChoice(); err != nil {
			return fmt.Errorf("%s: %w", r.ID, err)
		}
		portLimit = 48
	}
	local := p.Acquired != nil && p.Acquired.Local
	direct := r.DirectOutput()
	if local {
		if p.Operation != "terminal" || len(p.Access) != 0 || len(r.Extensions) > 0 || len(p.Ports) == 0 && !direct || p.Setup != 1 || p.Acquired.Direct != direct {
			return fmt.Errorf("%s has an ambiguous terminal-only path", r.ID)
		}
		display, measured := false, false
		for _, step := range rt.Steps {
			switch step.Effect {
			case "terminal.write", "terminal.table":
				display = true
			case extensionir.FreshValue:
				if !direct {
					return fmt.Errorf("%s uses a fresh output outside its observer", r.ID)
				}
			case "ir.invoke":
				measured = true
			default:
				return fmt.Errorf("%s has nonlocal effect %s in a terminal-only path", r.ID, step.Effect)
			}
		}
		if !display || !measured && !direct {
			return fmt.Errorf("%s needs a measured display path", r.ID)
		}
	}
	if len(p.Projections) > projectionLimit {
		return fmt.Errorf("%s has %d predicate projections, limit %d", r.ID, len(p.Projections), projectionLimit)
	}
	if rt.Rule != nil || rt.ValidationOnly || p.Family == "" || p.Operation == "" ||
		!local && len(p.Access) == 0 || len(p.Access) > 32 || len(p.Ports)+len(p.ZeroStrings) > portLimit || len(r.Decisions) == 0 && !direct {
		return fmt.Errorf("%s needs a complete, bounded action path", r.ID)
	}
	if len(p.Columns) > 32 {
		return fmt.Errorf("%s has too many display columns", r.ID)
	}
	for _, row := range p.Columns {
		if row.Field == "" || len(row.Field) > 48 || len(row.Render) > 24 || row.Label == "" || len(row.Label) > 96 || len(row.Otherwise) > 96 ||
			strings.ContainsAny(row.Field+row.Label+row.Render+row.Otherwise, "\x00\r\n") {
			return fmt.Errorf("%s has invalid display column", r.ID)
		}
	}
	if len(p.Messages) > 8 {
		return fmt.Errorf("%s has too many action diagnostics", r.ID)
	}
	for key, msg := range p.Messages {
		if key == "" || len(key) > 32 || strings.ContainsAny(key, "\n\r\x00") {
			return fmt.Errorf("%s has an invalid action diagnostic key", r.ID)
		}
		if msg == "" || len(msg) > 256 || strings.ContainsAny(msg, "\n\r\x00") {
			return fmt.Errorf("%s diagnostic %q must be a single line of 1 to 256 bytes without NUL", r.ID, key)
		}
	}
	seen := map[string]bool{}
	for role, input := range p.Ports {
		if role == "" || input == "" || r.Inputs[input] == "" || seen[input] {
			return fmt.Errorf("%s has an unbound or repeated parser input %q", r.ID, role)
		}
		seen[input] = true
	}
	for i, k := range p.ZeroStrings {
		if k == "" || len(k) > 64 || p.Ports[k] != "" || slices.Contains(p.ZeroStrings[:i], k) || !token.IsIdentifier(k) {
			return fmt.Errorf("%s has ambiguous default for %q", r.ID, k)
		}
	}
	for i, site := range p.Access {
		if site.API == "" || site.Via == "" || !strings.HasSuffix(site.API, "."+site.Call) ||
			!slices.Contains(rt.Evidence, site.CallSite) || slices.Contains(p.Access[:i], site) {
			return fmt.Errorf("%s needs unique source evidence for %s", r.ID, site.API)
		}
	}
	if err := r.checkOptionSequence(); err != nil {
		return fmt.Errorf("%s: %w", r.ID, err)
	}
	if err := p.checkInvocation(); err != nil {
		return fmt.Errorf("%s: %w", r.ID, err)
	}
	for symbol, program := range p.Projections {
		if symbol == "" || !slices.ContainsFunc(r.Decisions, func(d Decision) bool { return d.Symbol == symbol }) ||
			len(program.Inputs) == 0 || len(program.Steps) == 0 && !program.DirectFlag() || len(program.Results) == 0 {
			return fmt.Errorf("%s has an unused or incomplete projection for %q", r.ID, symbol)
		}
	}
	return nil
}

func (r Route) Projected() bool { return r.Runtime != nil && r.Runtime.Path != nil }

// DirectFlag recognizes a measured boolean condition such as "if c.json".
// The parser value already is the result. Do not require synthetic row
// operations to make the graph nonempty or generalize this to other types.
func (p RowProgram) DirectFlag() bool {
	if len(p.Inputs) != 1 || len(p.Results) != 1 || len(p.Steps) != 0 {
		return false
	}
	for result, src := range p.Results {
		return result != "" && src != "" && p.Inputs[src] == "bool"
	}
	return false
}
