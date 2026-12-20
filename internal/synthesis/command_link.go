package synthesis

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/ircompat"
	"github.com/wallyqs/boundaries.dev/ir"
)

// LinkedCommands keeps the single module used for dispatch, its checked
// backend view and the index used by inspection. Only the independently
// measured project driver is allowed to emit the executable.
type LinkedCommands struct {
	Module  *ir.Module
	Catalog *Catalog
	Graph   *ir.Graph
	modules map[string]*ir.Module
}

func LinkCommands(root, pin string, b *ir.Bundle, input *Catalog) (*LinkedCommands, error) {
	if input == nil || b == nil {
		return nil, fmt.Errorf("missing indexed commands or checked decisions")
	}
	if err := input.Validate(pin); err != nil {
		return nil, err
	}
	module, err := input.CommandModule()
	if err != nil {
		return nil, err
	}
	c := *input
	c.Routes = nil
	c.Application = nil
	out := &LinkedCommands{Module: module, Catalog: &c, modules: map[string]*ir.Module{}}
	seen := map[string]string{}
	for _, node := range module.Decls[1:] {
		decl := node.(*ir.DialectDecl)
		id, _ := decl.Steps[0].Arg("id")
		original := input.Lookup(id.Text)
		if original == nil {
			return nil, fmt.Errorf("%s: unindexed command %q", decl.Pos, id.Text)
		}
		r, err := lowerRoute(decl, *original)
		if err != nil {
			return nil, err
		}
		if r.ID == ApplicationID {
			c.Application = &r
			continue
		}
		for _, path := range localPaths(r) {
			if prev := seen[path]; prev != "" && prev != r.ID {
				return nil, fmt.Errorf("%s: command.path: %q selects both %s and %s", decl.Pos, path, prev, r.ID)
			}
			seen[path] = r.ID
		}
		if err := r.linkRule(root, pin, out.modules); err != nil {
			return nil, commandError(decl, r, "command.dispatch", err)
		}
		if err := r.Check(b, c.Target); err != nil {
			return nil, commandError(decl, r, "command.decision", err)
		}
		if rt := r.Runtime; rt != nil && rt.Path != nil && rt.Path.Acquired != nil {
			if err := out.bindExtension(root, pin, r, *rt.Path.Acquired); err != nil {
				return nil, commandError(decl, r, "command.apply", err)
			}
		}
		c.Routes = append(c.Routes, r)
	}
	if ircompat.ID(&c) != ircompat.ID(input) {
		return nil, fmt.Errorf("oracle.catalog: linked commands differ from the input catalog")
	}
	modules := []*ir.Module{module}
	for _, k := range slices.Sorted(maps.Keys(out.modules)) {
		modules = append(modules, out.modules[k])
	}
	out.Graph, err = ir.Link(b, modules...)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Aliases are local to their own parent. Do not claim unrelated routes
// that happened to use the same leaf spelling.
func localPaths(r Route) []string {
	paths := []string{r.Name}
	parent := r.Name[:strings.LastIndexByte(r.Name, ' ')+1]
	for _, alias := range r.Aliases {
		paths = append(paths, parent+alias)
	}
	return paths
}

func commandError(d *ir.DialectDecl, r Route, op string, cause error) error {
	e := &ir.LinkError{Pos: d.Pos, Op: op, Chain: []string{d.Name}, Oracle: ir.Pos{File: r.Source, Line: r.Line, Col: 1}, Cause: fmt.Errorf("%s: %w", r.ID, cause)}
	for _, s := range d.Steps {
		if s.Op == op {
			e.Pos = s.Pos
			break
		}
	}
	if r.Declaration != nil {
		e.Oracle = ir.Pos{File: r.Declaration.Source, Line: r.Declaration.Line, Col: 1}
	}
	return e
}

// resolveMember is called only with IDs checked by Link.Check or the
// strict extension reader. Keep reads confined and capability-neutral.
func (p *LinkedCommands) resolveMember(root, dir, name, id string, maxBytes int64) (*ir.Module, error) {
	if m := p.modules[name]; m != nil {
		return m, nil
	}
	f, err := os.OpenInRoot(filepath.Join(root, "compiler", dir), id+".json")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, fmt.Errorf("%s: invalid member", f.Name())
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%s: oversized member", f.Name())
	}
	m, err := ircompat.Import(f.Name(), raw)
	if err != nil {
		return nil, err
	}
	if m.Name != name {
		return nil, fmt.Errorf("%s: stale reference @%s", f.Name(), name)
	}
	p.modules[name] = m
	return m, nil
}

func (p *LinkedCommands) bindExtension(root, pin string, r Route, link extensionir.Link) error {
	if err := link.Check(); err != nil {
		return err
	}
	module, err := p.resolveMember(root, "acquired", "recognizer_"+link.Rule, link.Rule, ircompat.MaxExpansionBytes)
	if err != nil {
		return err
	}
	v, err := ircompat.Read(module)
	if err != nil {
		return err
	}
	b, ok := v.(*extensionir.Bundle)
	if !ok {
		return fmt.Errorf("expected an extension index for @%s", module.Name)
	}
	var match bool
	for _, recipe := range b.Bindings {
		if recipe.ID() != link.Binding {
			continue
		}
		if recipe.Pin != pin || !reflect.DeepEqual(recipe.Link(), link) {
			return fmt.Errorf("changed oracle, procedure order or binding")
		}
		match = true
		for _, use := range recipe.Effects {
			if !slices.Contains(r.Effects, use.Effect) {
				return fmt.Errorf("%s:%d: %s requires undeclared effect %s", use.File, use.Line, use.Operation, use.Effect)
			}
		}
	}
	if !match {
		return fmt.Errorf("missing caller binding %s", link.Binding)
	}
	// ir.Link counts the expanded instructions per binding, including
	// repeated uses of each member of this shared library.
	for _, id := range b.References {
		if _, err := p.resolveMember(root, "reductions", "procedure_"+id, id, 4<<20); err != nil {
			return err
		}
	}
	return nil
}
