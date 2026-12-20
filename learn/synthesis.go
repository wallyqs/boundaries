package learn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

func synthesisFile(m *manifest.Manifest, name string, data []byte) error {
	path := m.Path(name)
	if prior, err := os.ReadFile(path); err == nil && bytes.Equal(prior, data) {
		return nil
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return writePlanFile(dir, filepath.Base(path), data)
}

func synthesisJSON(m *manifest.Manifest, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return synthesisFile(m, name, append(data, '\n'))
}

func prepareSynthesis(ctx context.Context, m *manifest.Manifest) (*oracle.Pin, error) {
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin != nil {
		// A checkout is deliberately absent in a fresh project clone.
		// Restore the precise commit from the configured repository, never
		// a moving branch or a URL taken from a saved pin. Do not repair or
		// replace a checkout which already exists.
		if _, err := os.Lstat(m.Path(m.Oracle.Path)); os.IsNotExist(err) && pin.Commit != "" && m.Oracle.Repo != "" {
			restore := *m
			restore.Oracle.Ref = pin.Commit
			if _, err := oracle.CloneContext(ctx, &restore); err != nil {
				return nil, fmt.Errorf("restore pinned oracle: %w", err)
			}
		}
		return pin, checkOraclePin(m, pin)
	}
	if _, err := oracle.CloneContext(ctx, m); err != nil {
		return nil, err
	}
	pin, err = oracle.Inspect(m)
	if err != nil {
		return nil, err
	}
	if pin.Dirty || pin.Files == 0 {
		return nil, fmt.Errorf("cannot automatically pin a dirty or empty checkout at %s", m.Oracle.Path)
	}
	if ref := m.Oracle.Ref; ref != "" {
		resolved := false
		for _, name := range []string{ref, "origin/" + ref} {
			cmd := exec.CommandContext(ctx, "git", "rev-parse", "--verify", "--end-of-options", name+"^{commit}")
			cmd.Dir = m.Path(m.Oracle.Path)
			cmd.Env = m.OracleEnv()
			if output, err := cmd.Output(); err == nil && pin.Commit != "" && strings.TrimSpace(string(output)) == pin.Commit {
				resolved = true
				break
			}
		}
		if !resolved {
			return nil, fmt.Errorf("checkout at %s does not match requested oracle ref %q", m.Oracle.Path, ref)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return pin, synthesisJSON(m, m.Oracle.Pin, pin)
}

func synthesisWork(ctx context.Context, m *manifest.Manifest, opts Options, focus string, rounds, steps int) error {
	// An interactive session may reload a new manifest or select a driver
	// while other parts of the terminal are reading the original project.
	if opts.ConfirmMeasurement != nil {
		project := *m
		m = &project
	}
	if steps < 1 || steps > 16 || rounds < 0 {
		return fmt.Errorf("synthesis requires 1 to 16 steps and nonnegative rounds")
	}
	if !slices.Contains([]string{"", "all", "discovery", "capabilities", "adapters", "ir", "shell", "acceptance"}, opts.Phase) {
		return fmt.Errorf("unknown synthesis phase %q", opts.Phase)
	}
	if opts.Phase == "capabilities" && (m.Synthesis == nil || m.Synthesis.Driver == nil || m.Synthesis.Python) {
		return fmt.Errorf("--phase capabilities requires a project CLI synthesis driver")
	}
	opts.report("prepare", "Checking the oracle checkout and synthesis permissions")
	pin, err := prepareSynthesis(ctx, m)
	if err != nil {
		return err
	}
	for {
		q, err := newSynthesisQueue(m, pin, opts, focus, steps, nil)
		if err != nil {
			return err
		}
		err = q.runPass(ctx, rounds)
		opts.ReviewMeasurement = false
		if errors.Is(err, errSteeringChanged) && ctx.Err() == nil {
			opts.StartDiscover = false
			continue
		}
		var blocked *synthesisBlocked
		if opts.ConfirmMeasurement == nil || m.Synthesis == nil || !m.Synthesis.Discover || opts.DiscoverOnly || opts.Phase != "" || rounds != 0 || focus != "" ||
			ctx.Err() != nil || !(errors.As(err, &blocked) || err == nil && (q.st.Status == "blocked" || q.st.Phase == "discovery" && q.st.Status == "complete")) {
			return err
		}
		if blocked != nil {
			q.st.Detail = clipTraceText(redactTraceText(blocked.Error()), 512)
		} else if q.st.Phase == "discovery" {
			q.st.Detail = "Discovery saved. Type implement plan to continue."
		}
		if err := q.waitForSupport(ctx); err != nil {
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		opts.StartDiscover = false
	}
}

// A goal shares its steering scope with the executable queues. Standalone
// projects use a pin-scoped journal without manufacturing a roadmap goal.
func (q *synthesisQueue) runPass(ctx context.Context, rounds int) (runErr error) {
	m, pin, opts := q.m, q.pin, q.opts
	s := q.st
	if q.steer.Paused {
		s.Status = "paused"
		opts.report("paused", "Paused by steering. Send work steer --resume to continue")
		return s.save(m)
	}
	q.opts.synthesisQueue = q
	s.Active = "discovery/index"
	if err := s.save(m); err != nil {
		return err
	}
	defer func() {
		if runErr != nil && (s.Status == "running" || s.Status == "waiting") {
			s.Active, s.Status = "", "paused"
			runErr = errors.Join(runErr, s.save(m))
		}
	}()
	scan := q.opts
	interactive := opts.ConfirmMeasurement != nil && m.Synthesis != nil
	// The terminal's discovery-only pass must never run a project driver
	// or a command fallback before the user has approved measurement.
	staticOnly := s.Phase == "discovery" && (interactive || m.Synthesis != nil && m.Synthesis.RequireApproval)
	inspection := m
	if staticOnly || interactive && !executableProject(m) {
		view := *m
		view.Oracle.Inventory = nil
		inspection = &view
	}
	if executableProject(m) && !staticOnly && (interactive || m.Synthesis.RequireApproval) {
		if ok, err := q.authorizeMeasurement(ctx); err != nil || !ok {
			return err
		}
	}
	symbols := (s.Phase == "adapters" || s.Phase == "ir") && compositionProject(m) && (!executableProject(m) || s.Focus == "" || strings.Contains(s.Focus, "."))
	if symbols && (!executableProject(m) || m.Synthesis.Driver == nil) {
		return q.runSymbols(ctx, rounds)
	}
	// Typed measurement review belongs to its own resumable job. Runtime
	// profiles already have a trusted registration and a separate ReAct
	// inspection as part of the shell proposal.
	scan.Phase = s.Phase
	reviewCatalog := s.Phase == "discovery" && opts.ReviewPlanner == "rlm" && synthesisModel(opts)
	if reviewCatalog || (interactive || executableProject(m)) && s.Phase != "discovery" {
		scan.Phase = "index"
	}
	var err error
	q.inv, q.plan, err = discoverInterfaces(ctx, inspection, pin, scan, s.Focus, q.steps)
	if err != nil {
		return err
	}
	if handled, err := q.bootstrapCLI(ctx); handled || err != nil {
		return err
	}
	for _, b := range q.plan.Blockers {
		opts.report("blocked", "%s", b)
	}
	if len(q.plan.Milestones) == 0 {
		if interactive && m.Synthesis.Discover && !opts.DiscoverOnly && opts.Phase == "" {
			s.Status, s.Active, s.Scope = "blocked", "", nil
			s.Detail = "No public interfaces discovered. " + strings.Join(q.plan.Blockers, ", ")
			q.resetGraph()
			opts.report("blocked", "%s", s.Detail)
			return s.save(m)
		}
		return fmt.Errorf("no public interfaces discovered. %s", strings.Join(q.plan.Blockers, ", "))
	}
	first := q.plan.Milestones[0]
	opts.report("discovery", "%d proposed operations across %s. First is %s at %s:%d", len(q.plan.Milestones), strings.Join(q.inv.Languages, ", "), first.ID, first.Source, first.Line)
	if interactive && !staticOnly && autoPythonProject(m, q.inv) {
		if ok, err := q.authorizeMeasurement(ctx); err != nil || !ok {
			return err
		}
		// Keep the manifest unchanged until a measured probe passes the
		// staged gate. The first published adapter carries the requirement
		// for a separate, pin-scoped approval on this machine.
		cfg := *m.Synthesis
		cfg.Python, cfg.RequireApproval = true, true
		m.Synthesis = &cfg
		opts.report("adapters", "Selected the built-in Python library adapter for the pinned source")
	}
	if executableProject(m) && !staticOnly {
		q.catalog, err = executableInventory(ctx, m, pin, opts, q.inv)
		if err != nil && q.parent == nil && (q.includes("shell") || symbols) && m.Synthesis.Binary != nil && strings.Contains(err.Error(), driverir.StaleEvidence) {
			q.catalog, err = q.recheckInstalledDrivers(ctx)
		}
		if err != nil {
			if symbols && strings.Contains(err.Error(), driverir.StaleEvidence) {
				return fmt.Errorf("%w. Run work --phase all to recheck installed drivers before measuring executable decisions", err)
			}
			return err
		}
	}
	if q.preflight != nil {
		if err := q.preflight.linkFlags(q); err != nil {
			return err
		}
	}
	if symbols {
		q.indexSymbolOwners()
		return q.runSymbols(ctx, rounds)
	}
	s.Active = ""
	if s.Phase == "capabilities" {
		return q.reviewCapabilities(ctx)
	}
	if q.catalog != nil && q.catalog.Surface == "cli" && q.includes("acceptance") && m.Synthesis.Binary == nil {
		return errors.New(missingBinaryProfile)
	}
	if s.Phase == "all" && capabilityFocus(s.Focus) {
		return q.runCapability(ctx, rounds)
	}
	if reviewCatalog && !staticOnly {
		source, err := indexSource(m.Path(m.Oracle.Path), true)
		if err != nil {
			return err
		}
		if err := reviewInterface(ctx, opts, source, q.inv, q.catalog, q.plan, s.Focus, q.steps); err != nil {
			return err
		}
		if err := q.saveReview(ctx); err != nil {
			return err
		}
		first = q.plan.Milestones[0]
	}
	if s.Phase == "discovery" || !executableProject(m) {
		if interactive && !opts.DiscoverOnly && opts.Phase == "" {
			return q.reviewUnbound(ctx, rounds)
		}
		s.Scope = []string{first.ID}
		q.resetGraph()
		q.add(SynthesisTask{Stage: "discovery", Name: first.ID, Operations: s.Scope, Inputs: q.plan.InventoryHash}, true, nil)
		s.Status = "complete"
		if s.Phase != "discovery" {
			s.Status = "blocked"
			msg := "Measurement requires an enabled project synthesis driver or synthesis.python for a trusted Python library."
			q.add(SynthesisTask{Stage: "adapters", Name: first.ID, Operations: s.Scope, Needs: first.Dependencies, Reason: msg}, false, nil)
			opts.report("blocked", "Discovery saved to %s. %s", synthesis.PlanPath, msg)
		}
		return s.save(m)
	}
	if err := q.selectOperations(); err != nil {
		return err
	}
	opts.report("schedule", "Selected %d %s operation(s) for %s", len(s.Scope), q.catalog.Surface, s.Phase)
	return q.run(ctx, rounds, q.graph)
}

// Rebuild the cheap public index to notice a newly installed analyzer. Reuse
// reviewed measurements only when both the pin and the inventory still agree.
func discoverInterfaces(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin, opts Options, focus string, steps int) (*synthesis.Inventory, *synthesis.Plan, error) {
	opts.report("discovery", "Indexing public declarations, registrations, tests and dependencies")
	source, err := indexSource(m.Path(m.Oracle.Path), true)
	if err != nil {
		return nil, nil, err
	}
	inv, err := synthesis.Inspect(ctx, pin.Digest, source.files)
	if err != nil {
		return nil, nil, err
	}
	// No analyzer reads this oracle's language: fall back to the public
	// surface the project inventory command declares.
	if len(inv.Operations) == 0 && m.Oracle.Inventory != nil && m.Oracle.Inventory.Kind == "command" {
		symbols, err := contract.InventoryContext(ctx, m)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			inv.Blockers = append(inv.Blockers, "project inventory: "+err.Error())
		} else {
			decls := make([]synthesis.Declaration, 0, len(symbols))
			for _, s := range symbols {
				decls = append(decls, synthesis.Declaration{ID: s.ID, Kind: s.Kind, Signature: s.Signature, Source: s.Source, Line: s.Line})
			}
			inv.Declare(decls, source.files)
		}
	}
	snapshot, err := json.MarshalIndent(inv, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	snapshot = append(snapshot, '\n')
	p := synthesis.NewPlan(inv, m.TargetNames(), focus)
	p.InventoryHash = fmt.Sprintf("%x", sha256.Sum256(snapshot))
	var saved synthesis.Plan
	if prior, err := os.ReadFile(m.Path(synthesis.PlanPath)); err == nil && json.Unmarshal(prior, &saved) == nil &&
		saved.Digest == pin.Digest && saved.Version == p.Version && saved.InventoryHash == p.InventoryHash && slices.Equal(saved.Targets, p.Targets) {
		reviewed := map[string]synthesis.Milestone{}
		for _, r := range saved.Milestones {
			if r.Reviewed() {
				reviewed[r.ID] = r
			}
		}
		for i, op := range p.Milestones {
			if r, ok := reviewed[op.ID]; ok && r.Location == op.Location {
				o := inv.Lookup(op.ID)
				if o.Language == "python" && o.Surface == "library" && synthesis.NormalizeCall(*o, r.InputTypes, r.Rows) != nil {
					delete(reviewed, op.ID)
					continue
				}
				p.Milestones[i] = r
			}
		}
		slices.SortStableFunc(p.Milestones, func(a, b synthesis.Milestone) int {
			_, ra := reviewed[a.ID]
			_, rb := reviewed[b.ID]
			if ra == rb {
				return 0
			}
			if focus != "" && synthesis.Matches(*inv.Lookup(a.ID), focus) != synthesis.Matches(*inv.Lookup(b.ID), focus) {
				return 0
			}
			if ra {
				return -1
			}
			return 1
		})
	}
	if opts.Phase != "index" && opts.Phase != "shell" && opts.Phase != "acceptance" && len(p.Milestones) > 0 && !p.Milestones[0].Reviewed() && inv.Lookup(p.Milestones[0].ID).Surface != "application" && synthesisModel(opts) {
		if err := reviewInterface(ctx, opts, source, inv, nil, p, focus, steps); err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			p.Blockers = append(p.Blockers, "Model review incomplete. "+clipTraceText(redactTraceText(err.Error()), 512))
		}
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err := checkOraclePin(m, pin); err != nil {
		return nil, nil, err
	}
	if err := synthesisFile(m, synthesis.InventoryPath, snapshot); err != nil {
		return nil, nil, err
	}
	if err := synthesisFile(m, "docs/SYNTHESIS-PLAN.md", []byte(p.Markdown())); err != nil {
		return nil, nil, err
	}
	if err := synthesisJSON(m, synthesis.PlanPath, p); err != nil {
		return nil, nil, err
	}
	return inv, p, nil
}
