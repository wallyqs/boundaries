package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/ircompat"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/provenance"
)

type extensionCandidate struct {
	source SourceExtension
	app    SourceApplication
	plan   extensionir.Assessment
}

// A complete projection is useful for prioritizing measurements. It
// cannot authorize execution until each primitive has been bound.
func (q *synthesisQueue) projectableAssessment(id string) (extensionir.Assessment, string, bool) {
	a := q.catalog.Assessments[id]
	if a.Needs != "" || a.Proof == nil || len(a.Blocks) == 0 || len(a.Observations) == 0 {
		return a, a.Needs, false
	}
	if a.TerminalCalls != nil {
		if reason := terminalWitnessGap(a, q.m.GoShell()); reason != "" {
			return a, reason, false
		}
	}
	return a, "", true
}

// Use the same eligibility test before an LM review and before execution.
func (q *synthesisQueue) executableAssessment(id string) (extensionir.Assessment, string, bool) {
	a, reason, ok := q.projectableAssessment(id)
	if !ok {
		return a, reason, false
	}
	if err := q.bindPrimitives(&a); err != nil {
		return a, err.Error(), false
	}
	return a, "", true
}

func (q *synthesisQueue) reviewable(id string) bool {
	_, _, ok := q.executableAssessment(id)
	return ok && !q.deferredOperation(id)
}

func (q *synthesisQueue) collectExtension(s SourceExtension, g AcquisitionGap) {
	e := s.progress(g)
	for _, app := range s.Applications {
		a, reason, ok := q.executableAssessment(app.ID)
		if !ok {
			if reason != "" {
				e.Needs = app.ID + " · " + reason
			}
			continue
		}
		e.Stage = "executable proposal"
		e.Needs = "measure predicates and verify " + app.ID
		if !q.deferredOperation(app.ID) {
			q.extensions = append(q.extensions, extensionCandidate{s, app, a})
		}
	}
	q.st.Acquisition.Proposals = append(q.st.Acquisition.Proposals, e)
}

func (x extensionCandidate) expand(m *manifest.Manifest, pin string, b *extensionir.Bundle, plan extensionir.Assessment) (extensionir.Recipe, error) {
	if x.app.caller.Symbol == "" || x.app.caller.File != x.app.File || x.app.caller.Line != x.app.Line {
		return extensionir.Recipe{}, errors.New("oracle.caller: missing source declaration")
	}
	root, err := os.OpenRoot(m.Path(m.Oracle.Path))
	if err != nil {
		return extensionir.Recipe{}, err
	}
	defer root.Close()
	source, err := root.ReadFile(x.app.File)
	if err != nil {
		return extensionir.Recipe{}, err
	}
	return ircompat.Expand(b, pin, source, x.app.caller, x.app.Match, x.plan, plan)
}

func (x extensionCandidate) key() string {
	return synthesisHash("execute/v1", x.source.Rule, x.app, x.plan.Proof, x.plan.Bindings, x.plan.Observations)
}
func (x extensionCandidate) path() string {
	return filepath.Join("compiler", "acquired", x.source.Rule.ID()+".json")
}

// Executable work is separate from investigation. Never count a
// recognizer as a verified action, including when only its siblings pass.
func (q *synthesisQueue) queueExtensions() error {
	if len(q.extensions) == 0 {
		return nil
	}
	engine, err := synthesis.CompilerFingerprint(q.m)
	if err != nil {
		return err
	}
	for _, x := range q.extensions {
		key := x.key()
		name := x.taskName()
		t := SynthesisTask{Stage: "adapters", Name: name, Acquisition: true, Budget: 2, Operations: []string{x.app.ID}, Inputs: synthesisHash(engine, key), Evidence: key, Needs: []string{x.source.Rule.ID()}}
		task := q.add(t, false, func(ctx context.Context) error { return q.runExtensionGroup(ctx, x) })
		if v := q.st.Tasks[task]; v.Status == "rejected" {
			for i := range q.st.Acquisition.Proposals {
				e := &q.st.Acquisition.Proposals[i]
				if e.ID == x.source.Rule.ID() {
					e.Stage = "deferred"
					e.Needs = v.Reason
				}
			}
		}
	}
	return nil
}

func reductionPath(id string) string { return filepath.Join("compiler", "reductions", id+".json") }

func loadExtension(m *manifest.Manifest, x extensionCandidate) (*extensionir.Bundle, error) {
	raw, _, err := stageFile(m.Root(), x.path())
	if os.IsNotExist(err) {
		return &extensionir.Bundle{Rule: x.source.Rule}, nil
	}
	if err != nil {
		return nil, err
	}
	module, err := ircompat.Import(x.path(), raw)
	if err != nil {
		return nil, err
	}
	b, err := ircompat.ResolveExtension(module, func(id string) ([]byte, error) {
		data, _, err := stageFile(m.Root(), reductionPath(id))
		return data, err
	})
	if err != nil {
		return nil, err
	}
	if b.Rule.ID() != x.source.Rule.ID() {
		return nil, errors.New("recognizer identity changed")
	}
	return b, nil
}

func (q *synthesisQueue) installExtensions(ctx context.Context, xs []extensionCandidate) error {
	if q.parent != nil || q.opts.DisableAcquisition || len(xs) == 0 {
		return errors.New("unexpected nested acquisition")
	}
	if err := q.beforePublish(); err != nil {
		return err
	}
	if err := checkOraclePin(q.m, q.pin); err != nil {
		return err
	}
	prior, err := boundRoutes(q.m, q.catalog)
	if err != nil {
		return err
	}
	before, err := synthesis.Current(q.m, prior)
	if err != nil {
		return err
	}
	grants, err := actionGrants(q.m)
	if err != nil {
		return err
	}
	probes, err := probePackageFor(q.m)
	if err != nil {
		return err
	}
	prep := &extensionPreflight{probes: probes}
	var ids, decisions []string
	bundles := map[string]*extensionir.Bundle{}
	rules := map[string][]string{}
	created := map[string]bool{}
	expected := map[string]extensionir.Link{}
	dependencies := map[string][]DependencyStep{}
	for _, x := range xs {
		id := x.app.ID
		if q.st.Focus != "" && !slices.Contains(q.st.Scope, id) {
			return fmt.Errorf("acquisition outside the selected scope: %s", id)
		}
		if prior.Lookup(id) != nil || !x.source.replay(q.m) || x.plan.Proof == nil || x.plan.Needs != "" || q.deferredOperation(id) {
			return fmt.Errorf("unavailable or already installed caller %s", id)
		}
		for _, v := range x.source.Rule.Calls {
			if !grants[v.API] && !x.plan.SupportsProjection(v.API, v.Signature) {
				return fmt.Errorf("missing grant %s", v.API)
			}
		}
		ids = append(ids, id)
		key := x.source.Rule.ID()
		rules[key] = append(rules[key], id)
		b := bundles[x.path()]
		if b == nil {
			b, err = loadExtension(q.m, x)
			if err != nil {
				return err
			}
			created[key] = len(b.Bindings) == 0
			bundles[x.path()] = b
		}
		s := &stagedExtension{candidate: x}
		plan, err := s.resolveBinding(ctx, q)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return &rejectedExtensions{reason: err, byCaller: map[string]error{id: err}}
		}
		if err := prep.prepare(q, s, &plan); err != nil {
			return &rejectedExtensions{reason: err, byCaller: map[string]error{id: err}}
		}
		recipe, err := x.expand(q.m, q.pin.Digest, b, plan)
		if err != nil {
			return &rejectedExtensions{reason: err, byCaller: map[string]error{id: err}}
		}
		expected[id] = recipe.Link()
		dependencies[id] = q.st.Acquisition.linkedSteps(id, recipe.Primitives)
		for _, v := range recipe.Decisions {
			decisions = append(decisions, v.Symbol)
		}
		if err := synthesisJSON(q.m, filepath.Join(".boundaries", "acquisition", x.key(), "proposal.json"), b); err != nil {
			return err
		}
		q.opts.report("extension", "Induced %.12s for %s · %d checked procedures · %d scalar probes · %d observations", key, id, len(recipe.Steps), len(recipe.Decisions), len(recipe.Observations))
	}
	if err := prep.compile(ctx, q); err != nil {
		return err
	}
	stage, err := stageSynthesis(ctx, q.m, q.pin)
	if err != nil {
		return err
	}
	defer stage.close()
	view := stage.project
	files := []string{synthesis.CatalogPath, synthesis.CommandPlanPath, synthesis.DependencyPath, provenance.ShellEvidencePath}
	for _, name := range append(slices.Clone(files), before.Artifact, synthesis.ReceiptPath) {
		if err := stage.remember(name); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(bundles)) {
		b := bundles[name]
		index := b.Index()
		for _, id := range index.References {
			dst := reductionPath(id)
			if _, _, err := stageFile(view.Root(), dst); os.IsNotExist(err) {
				if err := synthesisJSON(view, dst, b.Library[id]); err != nil {
					return err
				}
				files = append(files, dst)
			} else if err != nil {
				return err
			}
			// Existing procedures must remain byte-for-byte unchanged. The
			// independent linker will check their digests before any use.
		}
		if err := synthesisJSON(view, name, index); err != nil {
			return err
		}
		files = append(files, name)
	}
	opts := q.opts
	opts.commandIDs, opts.workRun, opts.Handoff = slices.Clone(ids), nil, ""
	opts.NoModel, opts.DisableAcquisition = true, true
	opts.progress = privateDriverProgress(q.opts.progress)
	sub, err := newSynthesisQueue(view, q.pin, opts, ids[0], q.steps, nil)
	if err != nil {
		return err
	}
	sub.parent = q
	sub.preflight = prep
	q.opts.reportStage(WorkEvent{Phase: "extension", Symbols: ids}, "Measuring and compiling %s in a private checkout", strings.Join(ids, ", "))
	if err := sub.runPass(ctx, 0); err != nil {
		if ctx.Err() != nil || errors.Is(err, errSteeringChanged) || errors.Is(err, errDriverChanged) || probeUnavailable(err) {
			return err
		}
		for _, s := range prep.entries {
			if err := s.checkpoint(q, "blocked"); err != nil {
				return err
			}
		}
		for _, x := range xs {
			for _, taskID := range sub.st.Order {
				t := sub.st.Tasks[taskID]
				if t == nil || t.Status != "rejected" || !x.owns(t.Name) {
					continue
				}
				diagnostic := diagnoseTrial(x.app.ID, t, err)
				if storeErr := synthesisJSON(q.m, filepath.Join(x.folder(), "failures", synthesisHash(diagnostic)+".json"), diagnostic); storeErr != nil {
					return storeErr
				}
			}
		}
		return trialRejection(sub.st, xs, err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	next, err := synthesis.ReadCatalog(view.Path(synthesis.RoutesPath))
	if err != nil {
		return err
	}
	if len(next.Routes) != len(prior.Routes)+len(ids) || synthesisHash(next.Application) != synthesisHash(prior.Application) {
		return errors.New("unexpected action or application change")
	}
	for _, r := range prior.Routes {
		if synthesisHash(r) != synthesisHash(next.Lookup(r.ID)) {
			return fmt.Errorf("unexpected change to %s", r.ID)
		}
	}
	for _, id := range ids {
		r := next.Lookup(id)
		if r == nil || !r.Projected() || r.Runtime.ValidationOnly || r.Runtime.Path.Acquired == nil || synthesisHash(*r.Runtime.Path.Acquired) != synthesisHash(expected[id]) {
			return fmt.Errorf("no verified learned action for %s", id)
		}
	}
	pkgs, err := stage.packageFiles(ctx)
	if err != nil {
		return err
	}
	current, err := synthesis.Current(view, next)
	if err != nil {
		return err
	}
	if err := current.Suite.Check(next, view.Synthesis); err != nil {
		return err
	}
	if err := retainedCases(before, current); err != nil {
		return err
	}
	q.opts.report("extension", "Private binary passed %d cases, retaining all %d baseline cases. Checking the project gate", len(current.Cases), len(before.Cases))
	if err := verifySynthesis(ctx, view); err != nil {
		return err
	}
	files = append(files, pkgs...)
	files = append(files, view.IR.Root, view.IR.Ownership, view.Oracle.Inventory.Contract, synthesis.ExamplesPath, synthesis.RoutesPath)
	for _, name := range decisions {
		files = append(files, filepath.Join(view.IR.Conformance, oracle.ProbeFixturesPrefix+FuncNameFor(name)+".json"))
	}
	for _, s := range prep.entries {
		if !slices.EqualFunc(next.Lookup(s.plan.Caller).Extensions, s.plan.Flags, synthesis.FlagBinding.Equal) {
			return fmt.Errorf("shared input changed for %s", s.plan.Caller)
		}
		staged, err := s.stageResult(stage, current.Checksum)
		if err != nil {
			return err
		}
		files = append(files, staged...)
	}
	for _, name := range view.Goal.AdapterRepair.Edit {
		if filepath.Ext(name) == ".json" && strings.HasPrefix(filepath.ToSlash(name), "compiler/") {
			if _, err := os.Stat(view.Path(name)); err == nil {
				files = append(files, name)
			}
		}
	}
	files, err = stage.stageCapabilities(q, sub.catalog, files)
	if err != nil {
		return err
	}
	files = append(files, current.Artifact, synthesis.ReceiptPath)
	guard := func(installed bool) error {
		if err := q.beforePublish(); err != nil {
			return err
		}
		p, want := prior, before
		if installed {
			p, want = next, current
		}
		got, err := synthesis.Current(q.m, p)
		if err != nil || got.Checksum != want.Checksum || got.Inputs != want.Inputs {
			return errDriverChanged
		}
		return nil
	}
	if err := stage.publishChecked(ctx, guard, files...); err != nil {
		return err
	}
	q.catalog, q.published = sub.catalog, current
	for _, s := range prep.entries {
		for _, v := range s.revisions {
			q.opts.report("extension-repaired", "Repaired %s for %s · %s · passed %s", v.Stage, v.Caller, v.Change, v.Check)
		}
	}
	var published []PublishedRule
	for _, id := range slices.Sorted(maps.Keys(rules)) {
		programs := map[string][]string{}
		steps := map[string][]DependencyStep{}
		for _, caller := range rules[id] {
			programs[caller] = slices.Clone(expected[caller].Reductions)
			if len(dependencies[caller]) > 0 {
				steps[caller] = dependencies[caller]
			}
		}
		published = append(published, PublishedRule{ID: id, Callers: rules[id], Acquired: created[id], Programs: programs, Dependencies: steps})
	}
	for _, id := range ids {
		if !slices.Contains(q.st.Scope, id) {
			q.st.Scope = append(q.st.Scope, id)
		}
	}
	if q.opts.progress != nil {
		q.opts.progress(WorkEvent{Kind: "published", Phase: "verified", Accepted: actionSnapshot(next, current), Rules: published})
	}
	q.opts.report("verified", "Installed %d learned rules for %s with %d verified comparisons", len(published), strings.Join(ids, ", "), len(current.Cases))
	return nil
}

func retainedCases(old, next *synthesis.Receipt) error {
	type key struct{ op, group, id string }
	index := map[key]bool{}
	for _, c := range next.Cases {
		index[key{c.Operation, c.Group, c.ID}] = c.Problem == "" && json.Valid(c.Oracle) && json.Valid(c.Target)
	}
	for _, c := range old.Cases {
		if !index[key{c.Operation, c.Group, c.ID}] {
			return fmt.Errorf("lost baseline %s case for %s", c.Group, c.Operation)
		}
	}
	return nil
}
