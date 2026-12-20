package learn

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// A roadmap can name the observable boundaries directly, with no file
// globs. Resolve exactly those functions. A flag in the same inventory,
// another function in the file or a call site is not a probe.
type declaredFunction struct {
	*contract.Symbol
	milestone string
	status    gate.MilestoneSymbolStatus
	verified  bool
}

// UsesInventoryRoadmap reports whether work follows a command inventory
// directly, without an executable discovery queue as the project default.
func UsesInventoryRoadmap(m *manifest.Manifest) bool {
	return m.Oracle.Inventory != nil && m.Oracle.Inventory.Kind == "command" &&
		(m.Synthesis == nil || !m.Synthesis.Discover && !executableProject(m))
}

func symbolScope(rows []gate.MilestoneStatus) bool {
	hasSymbols := false
	for _, row := range rows {
		if row.Discovery != nil {
			return false
		}
		hasSymbols = hasSymbols || len(row.Symbols) > 0
	}
	return hasSymbols
}

func declaredFunctions(rows []gate.MilestoneStatus, c *contract.Contract) ([]declaredFunction, error) {
	byID := make(map[string]*contract.Symbol)
	for _, s := range c.Symbols {
		if s.Kind == "func" || s.Kind == "method" {
			byID[s.ID] = s
		}
	}
	var functions []declaredFunction
	for _, row := range rows {
		for _, status := range row.Symbols {
			s, ok := byID[status.ID]
			if !ok {
				return nil, fmt.Errorf("%s: %s needs a function or method in the oracle inventory or an explicit discovery scope", row.ID, status.ID)
			}
			if s == nil { // already included by another milestone
				continue
			}
			byID[status.ID] = nil
			functions = append(functions, declaredFunction{s, row.ID, status, row.State == "verified"})
		}
	}
	return functions, nil
}

func (f declaredFunction) resolve(source *sourceIndex) (sourceDeclaration, error) {
	for _, d := range source.declarations(f.Source) {
		if d.Symbol == f.ID && d.Line == f.Line && d.statement.parent == "" {
			return d, nil
		}
	}
	return sourceDeclaration{}, fmt.Errorf("%s: no indexed definition of %s at %s:%d in the pinned oracle, check the inventory source and line", f.milestone, f.ID, f.Source, f.Line)
}

func (f declaredFunction) behavior(deferred bool) DiscoveryBehavior {
	b := DiscoveryBehavior{Symbol: f.ID, Line: f.Line, Status: "adapter", Reason: "needs measured fixtures or a prepared probe"}
	targets := f.status.Targets
	if len(targets) == 0 {
		return b
	}
	b.Fixtures = targets[0].Fixtures
	bound, planned := true, true
	for _, t := range targets {
		b.Fixtures = min(b.Fixtures, t.Fixtures)
		bound = bound && t.State == contract.Implemented
		planned = planned && t.State == contract.Planned
	}
	switch {
	case bound && b.Fixtures > 0:
		b.Status, b.Verified = "bound", f.verified
		b.Reason = fmt.Sprintf("%d fixtures, full gate pending", b.Fixtures)
		if b.Verified {
			b.Reason = fmt.Sprintf("%d fixtures verified", b.Fixtures)
		}
	case deferred:
		b.Status, b.Reason = "deferred", "deferred by steering"
	case !planned:
		b.Reason = "check target classifications, bindings and fixtures"
	case b.Fixtures > 0:
		b.Status, b.Reason = "ready", fmt.Sprintf("%d measured fixtures", b.Fixtures)
	}
	return b
}

// The checkout can stay pinned while the project adds a probe or corrects
// an option location. Target claims and fixture counts are refreshed live.
func inventoryDigest(c *contract.Contract) string {
	h := sha256.New()
	for _, s := range c.Symbols {
		fmt.Fprintf(h, "%q %q %q %d\n", s.ID, s.Kind, s.Source, s.Line)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (p *DiscoveryPlan) inventoryFunctions(source *sourceIndex, rows []gate.MilestoneStatus, c *contract.Contract, deferred map[string]bool) error {
	functions, err := declaredFunctions(rows, c)
	if err != nil {
		return err
	}
	p.Declared, p.InventoryDigest = true, inventoryDigest(c)
	for _, f := range functions {
		if _, err := f.resolve(source); err != nil {
			return err
		}
		i := slices.IndexFunc(p.Milestones, func(g DiscoveryMilestone) bool { return g.Source == f.Source && g.ID == f.milestone })
		if i < 0 {
			i = len(p.Milestones)
			p.Milestones = append(p.Milestones, DiscoveryMilestone{ID: f.milestone, Source: f.Source})
		}
		g := &p.Milestones[i]
		g.Behaviors = append(g.Behaviors, f.behavior(deferred[f.ID]))
	}
	p.Proposals = cProposals(source, functions, c)
	return nil
}

// Status reads are frequent in code. Recheck the current contract and
// bindings without indexing the entire oracle on each screen refresh.
func (p *DiscoveryPlan) refreshFunctions(m *manifest.Manifest, rows []gate.MilestoneStatus) error {
	if m.Oracle.Inventory == nil {
		return fmt.Errorf("discovery requires an oracle contract")
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil {
		return err
	}
	functions, err := declaredFunctions(rows, c)
	if err != nil {
		return err
	}
	remaining := map[string]declaredFunction{}
	for _, f := range functions {
		remaining[f.ID] = f
	}
	stale := fmt.Errorf("discovery inventory changed, rerun work --discover-only")
	if c.Oracle.Digest != p.OracleDigest || p.InventoryDigest != "" && p.InventoryDigest != inventoryDigest(c) {
		return stale
	}
	for _, g := range p.Milestones {
		for i, b := range g.Behaviors {
			f, ok := remaining[b.Symbol]
			if !ok || f.Source != g.Source || f.Line != b.Line || f.milestone != g.ID {
				return stale
			}
			delete(remaining, b.Symbol)
			g.Behaviors[i] = f.behavior(b.Status == "deferred")
		}
	}
	if len(remaining) > 0 {
		return stale
	}
	return nil
}

// Keep reviews within the selected bodies even when a file has several
// independent entry points. An already bound function has no pending anchors.
func declaredReviews(source *sourceIndex, rows []gate.MilestoneStatus, c *contract.Contract) ([]explorationFile, error) {
	functions, err := declaredFunctions(rows, c)
	if err != nil {
		return nil, err
	}
	var files []explorationFile
	for _, f := range functions {
		d, err := f.resolve(source)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(files, func(file explorationFile) bool { return file.name == f.Source })
		if i < 0 {
			i = len(files)
			files = append(files, explorationFile{name: f.Source})
		}
		if b := f.behavior(false); b.Status == "bound" || slices.ContainsFunc(f.status.Targets, func(t gate.MilestoneTargetStatus) bool { return t.State == contract.Unsupported }) {
			continue
		}
		lines := source.files[f.Source]
		if !cSource(f.Source) {
			anchors, err := sourceAnchors(f.Source, lines, nil)
			if err != nil {
				return nil, err
			}
			for _, a := range anchors {
				if a.Symbol == f.ID && a.Line >= d.Line && a.Line <= d.End {
					files[i].anchors = append(files[i].anchors, a)
				}
			}
			continue
		}
		add := func(line int, kind string) {
			body := singleLine(strings.Join(lines[line-1:min(d.End, line+2)], "\n"))
			files[i].anchors = append(files[i].anchors, explorationAnchor{Line: line, Symbol: f.ID, Kind: kind, Excerpt: clipTraceText(body, 560)})
		}
		add(d.Line, "function")
		for _, decision := range d.decisions {
			if decision.line != d.Line { // inline branch already in the declaration excerpt
				add(decision.line, decision.kind)
			}
		}
	}
	return addCReviews(files, source, cProposals(source, functions, c)), nil
}
