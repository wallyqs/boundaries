package learn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// A probe extension is proposed by project preflight, never by model output
// or the saved plan. Keep every previously measured argument in its original
// position, even when a preflight has reordered the rows.
type probeExtension struct {
	symbol   *contract.Symbol
	path     string
	original []byte
	cases    []conformance.Case
	rows     [][]json.RawMessage
}

func (x *probeExtension) added() int { return len(x.rows) - len(x.cases) }

// Prefer a new behavior unless steering explicitly selected an existing
// binding. Only extend probes after the roadmap passed its gate.
func advanceDiscovery(ctx context.Context, m *manifest.Manifest, opts Options, focus string, steps int, pin *oracle.Pin, row gate.MilestoneStatus, accepted bool) ([]string, *probeExtension, error) {
	extend := accepted && m.Goal != nil && m.Goal.ExtendProbes && m.Oracle.Inventory != nil && len(row.Discovered) > 0
	var x *probeExtension
	var err error
	if extend && slices.ContainsFunc(row.Discovered, func(b gate.MilestoneSymbolStatus) bool { return slices.Contains(opts.discoveryPrefer, b.ID) }) {
		x, err = nextProbeExtension(ctx, m, opts, row, pin, true)
		if err != nil {
			return nil, nil, err
		}
	}
	if x == nil {
		if extend {
			opts.verifiedProbes = row.Discovered
		}
		pending, e := advance(ctx, m, opts, focus, 1, steps)
		if !extend || !(errors.Is(e, errDiscoveryCapabilities) || errors.Is(e, errDiscoveryExhausted) || errors.Is(e, errDiscoveryDeferred)) {
			return pending, nil, e
		}
		x, err = nextProbeExtension(ctx, m, opts, row, pin, false)
		if err != nil {
			return nil, nil, err
		}
		if x == nil {
			return pending, nil, e
		}
	}
	if err := x.run(ctx, m, opts, pin); err != nil {
		return []string{x.symbol.ID}, x, err
	}
	return nil, x, nil
}

func nextProbeExtension(ctx context.Context, m *manifest.Manifest, opts Options, row gate.MilestoneStatus, pin *oracle.Pin, preferredOnly bool) (*probeExtension, error) {
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil {
		return nil, err
	}
	if c.Oracle.Digest != pin.Digest {
		return nil, fmt.Errorf("cannot extend a contract from a different oracle")
	}
	all, err := probeExtensions(ctx, m, opts, row, c)
	if err != nil {
		return nil, err
	}
	var first *probeExtension
	rank := len(opts.discoveryPrefer)
	eligible := make(map[string]*probeExtension)
	for i := range all {
		id := all[i].symbol.ID
		if opts.discoverySkip[id] {
			continue
		}
		eligible[id] = &all[i]
		if n := slices.Index(opts.discoveryPrefer, id); n >= 0 && n < rank {
			first, rank = &all[i], n
		} else if first == nil && !preferredOnly {
			first = &all[i]
		}
	}
	if first == nil {
		if !preferredOnly && len(all) > 0 {
			return nil, errDiscoveryDeferred
		}
		return nil, nil
	}
	if err := opts.discoveryPlan.noteRechecks(m, row.ID, eligible); err != nil {
		opts.diagnostic(first.symbol.ID, "Could not update the saved plan with rechecks: %v", err)
	}
	if len(eligible) == 1 {
		opts.report("plan", "Found additional inputs for 1 verified binding")
	} else {
		opts.report("plan", "Found additional inputs for %d verified bindings", len(eligible))
	}
	return first, nil
}

func probeExtensions(ctx context.Context, m *manifest.Manifest, opts Options, row gate.MilestoneStatus, c *contract.Contract) ([]probeExtension, error) {
	if len(row.Discovered) == 0 {
		return nil, nil
	}
	verified := map[string]int{}
	for _, b := range row.Discovered {
		if len(b.Targets) != 0 {
			verified[b.ID] = b.Targets[0].Fixtures
		}
	}
	var bindings []*contract.Symbol
	for _, s := range c.Symbols {
		if verified[s.ID] == 0 {
			continue
		}
		if slices.ContainsFunc(m.TargetNames(), func(name string) bool {
			claim := s.Targets[name]
			return claim == nil || claim.Status != contract.Implemented || claim.Binding != "@"+FuncNameFor(s.ID)
		}) {
			continue
		}
		bindings = append(bindings, s)
	}
	opts.discovery = row.Discovery
	return inspectExtensions(ctx, m, opts, c.Oracle.Digest, bindings, verified)
}

// Update the plan before publishing the first checkpoint. Some inspectors
// only offer follow-up cases once the adapter is registered. This is a
// preview only. The next round still checks the checkpoint and contract
// before it can run an extension.
func previewRechecks(ctx context.Context, m *manifest.Manifest, opts Options, digest string, batch []*contract.Symbol) error {
	if ctx.Err() != nil || opts.discoveryPlan == nil || !slices.Contains(opts.discoveryPlan.Scope, opts.discoveryMilestone) {
		return nil
	}
	checks, err := inspectExtensions(ctx, m, opts, digest, batch, nil)
	if err != nil || len(checks) == 0 {
		return err
	}
	eligible := make(map[string]*probeExtension, len(checks))
	for i := range checks {
		eligible[checks[i].symbol.ID] = &checks[i]
	}
	return opts.discoveryPlan.noteRechecks(m, opts.discoveryMilestone, eligible)
}

// For a just-verified batch the checkpoint counts are not available yet.
// In both cases require the full original fixture set in the proposed rows.
func inspectExtensions(ctx context.Context, m *manifest.Manifest, opts Options, digest string, bindings []*contract.Symbol, verified map[string]int) ([]probeExtension, error) {
	discovery := opts.discovery
	if m.Goal == nil || !m.Goal.ExtendProbes || m.Goal.AdapterRepair == nil || m.Goal.AdapterRepair.Preflight == nil ||
		m.Compiler != nil || m.Oracle.Probe == nil || discovery == nil || !discovery.AfterAcceptance || len(bindings) == 0 {
		return nil, nil
	}
	var choices []discoveryChoice
	symbols := map[string]*contract.Symbol{}
	for _, s := range bindings {
		if s.Signature == "" || s.Line < 1 || !filepath.IsLocal(s.Source) || !probeFunctionName.MatchString(FuncNameFor(s.ID)) {
			continue
		}
		if len(discovery.Paths) != 0 && !slices.Contains(discovery.Paths, s.Source) && !fallbackSource(discovery, s.Source) {
			continue
		}
		choices = append(choices, discoveryChoice{
			ID: "extend:" + s.ID, Symbol: s.ID, Source: s.Source, Line: s.Line,
			Signature: s.Signature, Extend: true, probed: true,
		})
		symbols[s.ID] = s
	}
	results, err := probeResults(ctx, m, opts, digest, choices)
	if err != nil {
		return nil, fmt.Errorf("inspect existing probes: %w", err)
	}
	var extensions []probeExtension
	for _, q := range choices {
		r := results[q.ID]
		if !r.Ready || !r.PreparedInputs || len(r.AcceptanceCases)+len(r.AdditionalCases) <= verified[q.Symbol] {
			continue
		}
		// The optional second batch is supplied only by project preflight.
		// It cannot enlarge an initial proposal or replace the original rows.
		if !validProbeBatch(r.AcceptanceCases) || len(r.AdditionalCases) > 0 && !validProbeBatch(r.AdditionalCases) {
			continue
		}
		x := probeExtension{symbol: symbols[q.Symbol], path: filepath.Join(m.IR.Conformance, oracle.ProbeFixturesPrefix+FuncNameFor(q.Symbol)+".json")}
		x.original, err = os.ReadFile(m.Path(x.path))
		if os.IsNotExist(err) {
			continue // Never adopt manually maintained fixture files.
		}
		if err != nil {
			return nil, err
		}
		decoder := json.NewDecoder(bytes.NewReader(x.original))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&x.cases) != nil || len(x.cases) == 0 || verified != nil && len(x.cases) != verified[q.Symbol] {
			continue
		}
		if !x.expand(slices.Concat(r.AcceptanceCases, r.AdditionalCases)) {
			continue
		}
		extensions = append(extensions, x)
	}
	return extensions, nil
}

func validProbeBatch(rows [][]json.RawMessage) bool {
	wire, err := json.Marshal(rows)
	return err == nil && oracle.ValidateProbeInput(wire) == nil
}

func (x *probeExtension) expand(proposed [][]json.RawMessage) bool {
	wire, err := json.Marshal(proposed)
	if err != nil || oracle.ValidateReplayInput(wire) != nil || validateAdapterRows(x.symbol, proposed) != nil {
		return false
	}
	known := map[string]bool{}
	for i, c := range x.cases {
		if c.Function != FuncNameFor(x.symbol.ID) || c.Name != fmt.Sprintf("extracted-%02d", i+1) {
			return false
		}
		key, err := canonicalJSON(c.Args)
		if err != nil || known[key] {
			return false
		}
		known[key] = true
		x.rows = append(x.rows, c.Args)
	}
	seen := map[string]bool{}
	for _, args := range proposed {
		key, err := canonicalJSON(args)
		if err != nil || seen[key] {
			return false
		}
		seen[key] = true
		if known[key] {
			delete(known, key)
			continue
		}
		x.rows = append(x.rows, args)
	}
	return len(known) == 0 && x.added() > 0
}

// Measure the old rows together with the new ones. A changed baseline
// means probe drift, not permission to replace established expectations.
func (x *probeExtension) measure(ctx context.Context, m *manifest.Manifest) ([]conformance.Case, error) {
	data, err := json.Marshal(x.rows)
	if err != nil {
		return nil, err
	}
	cases, err := oracle.ReplayProbe(ctx, m, x.symbol.ID, FuncNameFor(x.symbol.ID), data)
	if err != nil {
		return nil, err
	}
	for i, old := range x.cases {
		before, err := canonicalJSON(old)
		if err != nil {
			return nil, err
		}
		after, err := canonicalJSON(cases[i])
		if err != nil || before != after {
			return nil, fmt.Errorf("probe drift for %s on %s, keeping the original fixtures", x.symbol.ID, old.Name)
		}
		cases[i] = old
	}
	return cases, nil
}
