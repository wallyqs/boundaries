package learn

import (
	"strings"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// These are case-ordering hints, never a cache of outcomes. Bind them to
// the exact accepted artifact by keeping them in its checksummed receipt.
const developmentKey = "development/v1/"

func developmentDependencies(m *manifest.Manifest, c *synthesis.Catalog, examples synthesis.Examples) map[string]string {
	b, _, err := gate.LoadIR(m, true)
	if err != nil {
		return nil
	}
	driver, err := driverVersion(m)
	if err != nil {
		return nil
	}
	return dependencyHashes(b, c, examples, driver)
}

func dependencyHashes(b *ir.Bundle, c *synthesis.Catalog, examples synthesis.Examples, driver string) map[string]string {
	if c.Application == nil || c.Surface != "cli" || driver == "" {
		return nil
	}
	// Record layout, host declarations, registration, emitter, permission
	// or runtime changes can affect every consumer.
	var global ir.Module
	for _, d := range b.RecordList() {
		global.Decls = append(global.Decls, d)
	}
	for _, d := range b.HostList() {
		global.Decls = append(global.Decls, d)
	}
	out := map[string]string{developmentKey + synthesis.ApplicationID: synthesisHash(driver, c.Digest, c.Target, c.Engine, c.Application, ir.FormatModule(&global))}
	for _, r := range c.Routes {
		used := map[string]string{}
		var visit func(string) bool
		visit = func(name string) bool {
			if _, seen := used[name]; seen {
				return true
			}
			symbol := strings.TrimPrefix(name, "@")
			f := b.Func(symbol)
			if f == nil {
				// Host declarations and the trusted driver are part of the
				// global key. Never treat an unresolved reference as a host.
				return b.Hosts[symbol] != nil
			}
			used[name] = ir.FormatModule(&ir.Module{Decls: []ir.Decl{f}})
			for _, child := range f.Callees() {
				if !visit(child) {
					return false
				}
			}
			return true
		}
		for _, d := range r.AllDecisions() {
			if !visit(d.Function) {
				return nil
			}
		}
		for _, fn := range r.Observations {
			if !visit(fn) {
				return nil
			}
		}
		// The route includes the typed adapter, argument and flag bindings,
		// effect ordering, observers, and any projections used by shared flags.
		out[developmentKey+r.ID] = synthesisHash(r, used, examples[r.ID])
	}
	return out
}

func (s *synthesisStage) developmentOrder(program *synthesis.Catalog, next map[string]string) []string {
	if len(next) == 0 {
		return nil
	}
	prior, err := boundRoutes(s.live, program)
	if err != nil {
		return nil
	}
	if receipt, err := synthesis.LastPublication(s.live, prior); err == nil {
		if ids := affectedCallers(prior, program, receipt.Dependencies, next); len(ids) > 0 {
			return ids
		}
	}
	return newActionCallers(prior, program)
}

// A newly learned record changes the global layout hash. The receipt
// can no longer predict every affected caller, but new bindings can still
// go first. These IDs affect ordering only. Success requires all cases.
func newActionCallers(prior, program *synthesis.Catalog) []string {
	var added []string
	for i := range program.Routes {
		r := &program.Routes[i]
		if old := prior.Lookup(r.ID); old == nil || old.Runtime != nil && old.Runtime.ValidationOnly && r.Projected() {
			added = append(added, r.ID)
		}
	}
	if len(added) == len(program.Routes) {
		return nil
	}
	return added
}

func affectedCallers(prior, program *synthesis.Catalog, old, next map[string]string) []string {
	root := developmentKey + synthesis.ApplicationID
	if old[root] == "" || old[root] != next[root] {
		return nil
	}
	for _, r := range prior.Routes {
		if old[developmentKey+r.ID] == "" || next[developmentKey+r.ID] == "" {
			return nil
		}
	}
	var ids []string
	for _, r := range program.Routes {
		key := developmentKey + r.ID
		if next[key] == "" {
			return nil
		}
		if old[key] != next[key] {
			ids = append(ids, r.ID)
		}
	}
	if len(ids) == len(program.Routes) {
		return nil
	}
	return ids
}
