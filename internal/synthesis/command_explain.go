package synthesis

import (
	"fmt"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/ir"
)

// Command matches an exact canonical path, full operation ID or local
// alias. Never pick a similarly named command for a focused explanation.
func (p *LinkedCommands) Command(name string) *Route {
	name = strings.TrimSpace(name)
	if r := p.Catalog.Lookup(name); r != nil {
		return r
	}
	if a := p.Catalog.Application; a != nil && (name == "application" || name == a.Name) {
		return a
	}
	for i, r := range p.Catalog.Routes {
		if slices.Contains(localPaths(r), name) {
			return &p.Catalog.Routes[i]
		}
	}
	return nil
}

// CommandView contains only the selected action and its implementing
// artifacts. Shared recognizers retain their identities and their other
// bindings, but a human summary follows only this caller's effects.
func (p *LinkedCommands) CommandView(r *Route) *ir.Module {
	name := commandName(r.ID)
	m := &ir.Module{Name: name, Version: ir.Version, Pos: p.Module.Pos}
	for _, node := range p.Module.Decls {
		d := node.(*ir.DialectDecl)
		if d.Name == name || d.Name == commandName(ApplicationID) {
			m.Decls = append(m.Decls, d)
		}
	}
	include := func(key string) *ir.Module {
		x := p.modules[key]
		if x != nil {
			m.Decls = append(m.Decls, x.Decls...)
		}
		return x
	}
	if rt := r.Runtime; rt != nil {
		if rule := rt.Rule; rule != nil && rule.Rows != nil && rule.Rows.Flow != nil {
			include("driver_" + rule.Rows.Flow.ID)
		}
		if rt.Path != nil && rt.Path.Acquired != nil {
			rule := include("recognizer_" + rt.Path.Acquired.Rule)
			if rule == nil {
				return m // A detached route cannot supply its own procedures.
			}
			// The index also declares sibling bindings. Include the complete
			// checked library once so a saved view can be linked independently.
			for _, step := range rule.Decls[0].(*ir.DialectDecl).Steps {
				if step.Op == "extension.require" {
					id, _ := step.Arg("procedure")
					include(id.Text)
				}
			}
		}
	}
	return m
}

// CheckCommandView validates a saved inspection against the project's
// current links. Comments and whitespace carry no verification authority.
// A detached view cannot grant access or replace a project binding.
func (p *LinkedCommands) CheckCommandView(core *ir.Bundle, view *ir.Module) (*Route, error) {
	if _, err := ir.Link(core, view); err != nil {
		return nil, err
	}
	var selected *Route
	for _, node := range view.Decls {
		d := node.(*ir.DialectDecl)
		if d.Name != view.Name || d.Phase != ir.CommandPhase {
			continue
		}
		id, _ := d.Steps[0].Arg("id")
		selected = p.Catalog.Lookup(id.Text)
		break
	}
	if selected == nil || commandName(selected.ID) != view.Name {
		return nil, fmt.Errorf("%s: command.path: no installed binding for @%s", view.Pos, view.Name)
	}
	want := p.CommandView(selected)
	if len(want.Decls) != len(view.Decls) {
		return nil, fmt.Errorf("%s: @%s: changed declaration count", view.Pos, view.Name)
	}
	for i, node := range view.Decls {
		if err := node.(*ir.DialectDecl).CheckAgainst(want.Decls[i].(*ir.DialectDecl)); err != nil {
			return nil, err
		}
	}
	return selected, nil
}

func (p *LinkedCommands) Explain(r *Route) string {
	var out strings.Builder
	fmt.Fprintf(&out, "%s  (%s:%d)\n", r.Name, r.Source, r.Line)
	if len(r.Aliases) > 0 {
		fmt.Fprintf(&out, "  aliases  %s\n", strings.Join(r.Aliases, ", "))
	}
	if r.Declaration != nil {
		fmt.Fprintf(&out, "  action   %s (%s:%d)\n", r.Action, r.Declaration.Source, r.Declaration.Line)
	}
	fmt.Fprintf(&out, "  scope    %s\n", r.Scope)
	if r.Runtime != nil && r.Runtime.ValidationOnly {
		out.WriteString("  validation only\n")
	}
	for _, v := range r.Extensions {
		fmt.Fprintf(&out, "  shared   %s -> %s\n", v.Source, v.Port)
	}
	for _, v := range r.AllDecisions() {
		fmt.Fprintf(&out, "  call     %s -> %s (%s) -> %s\n", v.Symbol, v.Function, strings.Join(v.Types, ", "), v.Returns)
	}
	if rt := r.Runtime; rt != nil {
		if rule := rt.Rule; rule != nil && rule.Rows != nil && rule.Rows.Flow != nil {
			module := p.modules["driver_"+rule.Rows.Flow.ID]
			fmt.Fprintf(&out, "  driver   @%s\n", module.Name)
			for _, op := range module.Decls[0].(*ir.DialectDecl).Steps {
				switch op.Op {
				case "oracle.driver", "driver.contract", "driver.lowering", "driver.variations":
					continue
				}
				fmt.Fprintf(&out, "    %s\n", ir.FormatInstruction(op))
			}
		}
		if rt.Path != nil && rt.Path.Acquired != nil {
			link := rt.Path.Acquired
			fmt.Fprintf(&out, "  rule     @recognizer_%s\n  caller   @binding_%s\n", link.Rule, link.Binding)
			for _, id := range link.Reductions {
				fmt.Fprintf(&out, "  reduce   @procedure_%s\n", id)
			}
		}
	}
	fmt.Fprintf(&out, "  effects  %s\n", strings.Join(r.Effects, " -> "))
	effects, _ := p.Graph.Effects(commandName(r.ID))
	for _, e := range effects {
		if e.Oracle.File != "" {
			fmt.Fprintf(&out, "    %s  %s (%s:%d)\n", e.Name, e.Operation, e.Oracle.File, e.Oracle.Line)
		}
	}
	fmt.Fprintf(&out, "  oracle   %s\n  %d required scenarios. Use verify to check execution.\n", p.Catalog.Digest, len(r.Scenarios))
	return out.String()
}
