package synthesis

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/ircompat"
	"github.com/wallyqs/boundaries.dev/ir"
)

// Installed command modules describe only the selected action scopes.
// Help for unimplemented commands, private scenarios, SDK layouts and
// defaults stay in the independently checked, digest-bound inputs.
func commandName(id string) string {
	var name strings.Builder
	for _, c := range strings.ToLower(id) {
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			name.WriteRune(c)
		} else {
			name.WriteByte('_')
		}
	}
	return "command_" + name.String() + "_" + ircompat.ID(id)[:12]
}

type commandWriter struct {
	m    *ir.Module
	d    *ir.DialectDecl
	err  error
	line int
}

func (w *commandWriter) begin(name string) {
	w.line++
	w.d = &ir.DialectDecl{Name: name, Phase: ir.CommandPhase, Pos: ir.Pos{File: w.m.Pos.File, Line: w.line, Col: 3}}
	w.m.Decls = append(w.m.Decls, w.d)
}

func (w *commandWriter) add(op string, fields ...any) {
	if w.err != nil {
		return
	}
	w.line++
	s, err := ir.NewInstruction(ir.Pos{File: w.m.Pos.File, Line: w.line, Col: 5}, ir.CommandPhase, op, fields...)
	if err != nil {
		w.err = err
		return
	}
	w.d.Steps = append(w.d.Steps, s)
}

// CommandModule builds a typed view of the command catalog. This does
// not authorize any route. LinkCommands resolves all referenced records
// against the project before passing the result to the emitter.
func (c *Catalog) CommandModule() (*ir.Module, error) {
	if c == nil || c.Surface != "cli" {
		return nil, fmt.Errorf("command module requires a CLI catalog")
	}
	if err := c.Validate(c.Digest); err != nil {
		return nil, err
	}
	w := commandWriter{m: &ir.Module{Pos: ir.Pos{File: "interfaces.bir", Line: 1, Col: 1}, Name: "commands", Version: ir.Version}, line: 1}
	w.begin("catalog")
	w.add("oracle.catalog", c.Version, c.Digest, c.Engine, c.Target, ircompat.ID(c))
	if c.Application != nil {
		w.add("command.entry", commandName(c.Application.ID))
	}
	for _, r := range c.Routes {
		w.add("command.entry", commandName(r.ID))
	}
	scopes := c.flagScopes()
	if c.Application != nil {
		w.route(scopes, c.Application, true)
	}
	for i := range c.Routes {
		w.route(scopes, &c.Routes[i], false)
	}
	if w.err != nil {
		return nil, w.err
	}
	return w.m, nil
}

func (w *commandWriter) route(scopes flagScopes, r *Route, root bool) {
	if w.err != nil {
		return
	}
	w.line += 2 // closing brace and blank line
	w.begin(commandName(r.ID))
	w.add("command.path", r.ID, r.Name, r.Aliases, r.Hidden)
	w.add("oracle.registration", r.Source, r.Line, ircompat.ID(r.Registration))
	if r.Declaration != nil {
		w.add("oracle.action", r.Action, r.Declaration.Source, r.Declaration.Line)
	}
	var reg flagRegistration
	if len(r.Registration) > 0 {
		if err := json.Unmarshal(r.Registration, &reg); err != nil {
			w.err = fmt.Errorf("%s: oracle.registration: %w", r.Name, err)
			return
		}
	}
	if !root && len(r.Registration) > 0 && !slices.Equal(r.Aliases, reg.Aliases) {
		w.err = fmt.Errorf("%s: command.path: aliases differ from the registration at %s:%d", r.ID, r.Source, r.Line)
		return
	}
	option := func(owner, kind string, f flagOption) {
		typ := f.Type
		if typ == "" && f.Boolean {
			typ = "boolean"
		}
		w.add("command.option", owner, kind, f.Name, typ, f.Short, f.Required, f.Hidden)
	}
	for _, a := range reg.Args {
		option(r.ID, "argument", a)
	}
	inherit := false
	flags := map[string]bool{}
	scopes.each(*r, reg, func(owner string, f flagOption) {
		flags[FlagRef{Owner: owner, Name: f.Name}.ID()] = true
		if !root && owner == ApplicationID && len(scopes.root) > 0 {
			inherit = true
			return
		}
		option(owner, "flag", f)
	})
	if inherit {
		w.add("command.inherit", commandName(ApplicationID))
	}
	for _, name := range slices.Sorted(maps.Keys(r.Inputs)) {
		w.add("command.input", name, r.Inputs[name])
	}
	w.add("command.scope", r.Profile, r.Scope, r.Runtime != nil && r.Runtime.ValidationOnly)
	for _, f := range r.Extensions {
		if !flags[f.Source] {
			w.err = fmt.Errorf("%s: command.flag: %s is missing or shadowed at %s:%d", r.ID, f.Source, r.Source, r.Line)
			return
		}
		w.add("command.flag", f.Source, f.Port, f.Probe, ircompat.ID(f))
	}
	for _, d := range r.AllDecisions() {
		w.add("command.decision", d.Role, d.Symbol, strings.TrimPrefix(d.Function, "@"), d.Arguments, d.Types, d.Returns, d.Throws, d.Use)
	}
	if rt := r.Runtime; rt != nil {
		for _, site := range rt.Evidence {
			w.add("oracle.site", site.Source, site.Line, site.Call)
		}
		for _, step := range rt.Steps {
			w.add("command.step", step.Effect, step.Requires, step.Provides)
		}
		if rule := rt.Rule; rule != nil && rule.Rows != nil && rule.Rows.Flow != nil {
			flow := rule.Rows.Flow
			w.add("command.driver", "driver_"+flow.ID, flow.Digest)
		}
		if rt.Path != nil && rt.Path.Acquired != nil {
			link := rt.Path.Acquired
			w.add("command.apply", "binding_"+link.Binding, "recognizer_"+link.Rule, link.Program)
		}
	}
	w.add("command.dispatch", r.Effects, ircompat.ID(r.Runtime))
	w.add("oracle.scenarios", r.Scenarios, r.Observations)
}

// lowerRoute builds the executable binding from instructions. The
// external registration and backend layout stay opaque to this layer.
// Copy only those named inputs and refuse any disagreement on rejoin.
func lowerRoute(d *ir.DialectDecl, source Route) (Route, error) {
	r := Route{Registration: source.Registration, Wrappers: source.Wrappers, Existing: source.Existing,
		FollowUp: source.FollowUp, Missing: source.Missing, OracleRefs: source.OracleRefs, Group: source.Group}
	if source.Declaration == nil {
		r.Action = source.Action
	}
	if rt := source.Runtime; rt != nil {
		r.Runtime = &Runtime{Path: rt.Path, Rule: rt.Rule}
	}
	var projections []Decision
	for _, s := range d.Steps {
		arg := func(name string) ir.Argument { v, _ := s.Arg(name); return v }
		text := func(name string) string { return arg(name).Text }
		list := func(name string) []string {
			v := arg(name).Strings
			if len(v) == 0 {
				return nil
			}
			return slices.Clone(v)
		}
		loc := func() Location { return Location{Source: text("file"), Line: int(arg("line").Int)} }
		problem := func(reason string) (Route, error) {
			return Route{}, &ir.LinkError{Op: s.Op, Pos: s.Pos, Oracle: ir.Pos{File: source.Source, Line: source.Line, Col: 1}, Chain: []string{d.Name}, Cause: fmt.Errorf("%s: %s", source.Name, reason)}
		}
		switch s.Op {
		case "command.path":
			r.ID, r.Name, r.Aliases, r.Hidden = text("id"), text("path"), list("aliases"), arg("hidden").Bool
		case "oracle.registration":
			if ircompat.ID(r.Registration) != text("parser_sha256") {
				return problem("changed parser registration")
			}
			r.Location = loc()
		case "oracle.action":
			site := loc()
			r.Declaration = &site
			r.Action = text("symbol")
		case "command.option", "command.inherit":
			// The independently indexed parser owns defaults and conversions.
		case "command.input":
			if r.Inputs == nil {
				r.Inputs = map[string]string{}
			}
			r.Inputs[text("name")] = text("type")
		case "command.scope":
			r.Scope = text("description")
			r.Profile = text("profile")
			if r.Runtime != nil {
				r.Runtime.Goal = r.Profile
				r.Runtime.ValidationOnly = arg("validation_only").Bool
			}
		case "command.flag":
			if len(r.Extensions) >= len(source.Extensions) {
				return problem("unexpected flag projection")
			}
			f := source.Extensions[len(r.Extensions)]
			if f.Source != text("source") || f.Port != text("port") || f.Probe != text("probe") || ircompat.ID(f) != text("binding_sha256") {
				return problem("changed flag binding")
			}
			r.Extensions = append(r.Extensions, f)
		case "command.decision":
			v := Decision{Role: text("role"), Symbol: text("symbol"), Function: "@" + text("function"), Arguments: list("arguments"), Types: list("types"), Returns: text("returns"), Throws: arg("throws").Bool, Use: text("use")}
			if len(r.Decisions) < len(source.Decisions) {
				r.Decisions = append(r.Decisions, v)
			} else {
				projections = append(projections, v)
			}
		case "oracle.site":
			if r.Runtime == nil {
				return problem("missing runtime")
			}
			r.Runtime.Evidence = append(r.Runtime.Evidence, CallSite{Location: loc(), Call: text("call")})
		case "command.step":
			if r.Runtime == nil {
				return problem("missing runtime")
			}
			r.Runtime.Steps = append(r.Runtime.Steps, RuntimeStep{Effect: text("effect"), Requires: list("requires"), Provides: text("provides")})
		case "command.driver":
			if r.Runtime == nil || r.Runtime.Rule == nil || r.Runtime.Rule.Rows == nil {
				return problem("missing driver rule")
			}
			flow := r.Runtime.Rule.Rows.Flow
			if flow == nil || "driver_"+flow.ID != text("driver") || flow.Digest != text("installation_sha256") || !slices.ContainsFunc(r.Decisions, func(v Decision) bool { return flow.Decision == v.Symbol }) {
				return problem("stale driver reference")
			}
		case "command.apply":
			if r.Runtime == nil || r.Runtime.Path == nil {
				return problem("missing learned action")
			}
			link := r.Runtime.Path.Acquired
			if link == nil || "binding_"+link.Binding != text("binding") || "recognizer_"+link.Rule != text("recognizer") || link.Program != text("program_sha256") {
				return problem("stale learned binding")
			}
		case "command.dispatch":
			if ircompat.ID(r.Runtime) != text("backend_sha256") {
				return problem("changed runtime, resource order or parser goal")
			}
			r.Effects = list("effects")
		case "oracle.scenarios":
			r.Scenarios = list("cases")
			r.Observations = list("observations")
		default:
			return problem("unexpected command operation")
		}
	}
	for i, f := range r.Extensions {
		if f.Projection != nil {
			if len(projections) == 0 {
				return Route{}, fmt.Errorf("%s: command.flag: missing projection", r.ID)
			}
			r.Extensions[i].Projection = &projections[0]
			projections = projections[1:]
		}
	}
	if len(projections) > 0 || ircompat.ID(r) != ircompat.ID(source) {
		return Route{}, fmt.Errorf("%s: command.dispatch: %s differs from the indexed binding", d.Pos, source.ID)
	}
	return r, nil
}
