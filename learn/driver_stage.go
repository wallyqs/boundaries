package learn

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/ircompat"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/provenance"
)

var errDriverChanged = errors.New("driver grant or project evidence changed before publication")

func driverPath(id string) string { return filepath.Join("compiler", "drivers", id+".json") }

// A newly installed compatible sequence gives a rejected job another
// strategy. Reopen it once, not once for every other installation or poll.
// Keep the scheduling key separate from the evidence checked at publication.
func driverJobInputs(task driverir.Task, candidates []driverir.Task) string {
	reusable := slices.ContainsFunc(candidates, func(other driverir.Task) bool {
		return compatibleSequence(task, other)
	})
	return synthesisHash("driver-inputs-v3", task.Evidence, reusable)
}

func (q *synthesisQueue) driverJobs() {
	if q.parent != nil || q.st.Phase != "all" || q.catalog.Dependencies == nil {
		return
	}
	tasks := slices.Clone(q.catalog.Dependencies.Drivers)
	slices.SortFunc(tasks, func(a, b driverir.Task) int {
		return cmp.Or(cmp.Compare(len(b.Consumers), len(a.Consumers)), strings.Compare(a.ID, b.ID))
	})
	for _, task := range tasks {
		var commands []string
		for _, c := range task.Consumers {
			commands = append(commands, c.Command)
		}
		if q.st.Focus != "" && !slices.ContainsFunc(commands, func(name string) bool { return slices.Contains(q.st.Scope, name) }) {
			continue
		}
		if task.Installed == "" {
			if task.State != driverir.Ready {
				// A missing grant or observer is an advisory dependency.
				// Checkpoint its evidence without enqueueing execution or
				// turning the whole project into a failed shell job.
				if task.Pin == q.pin.Digest && task.Evidence != "" && task.ID != "" {
					q.add(SynthesisTask{Stage: "adapters", Name: "driver/" + task.ID,
						Acquisition: true, Operations: commands, Needs: []string{task.API, task.State},
						Inputs: task.Evidence, Evidence: task.Evidence, Reason: driverAuthority(task, q.pin.Digest).Error()}, false, nil)
				}
				continue
			}
			if !synthesisModel(q.opts) {
				memo, err := readDriverMemo(q.m, task)
				if err != nil || !memo.complete(task) {
					continue
				}
			}
		}
		// A driver may have several consumers, but it belongs to the
		// executable queue. Shared is reserved for capabilityGraph, which
		// removes and rebuilds its own tasks during advisory reviews.
		t := SynthesisTask{Stage: "adapters", Name: "driver/" + task.ID, Operations: commands, Needs: []string{task.API, task.Protocol, task.Contract.Decision},
			Inputs: driverJobInputs(task, q.catalog.Dependencies.Drivers), Evidence: task.Evidence, Budget: 2}
		if steps, err := task.Expansion.Compose(); err == nil {
			t.Needs = append(t.Needs, steps...)
		}
		if !compositionProject(q.m) || q.m.GoShell() == nil {
			t.Reason = "Driver synthesis requires probe preflight and shell provenance"
		}
		q.add(t, task.Installed != "", func(ctx context.Context) error {
			return q.synthesizeDriver(ctx, task, commands)
		})
	}
}

// A checkpoint contains data-only proposals. No code, binary or acceptance
// result is trusted on restart. A new private checkout always revalidates it.
type driverMemo struct {
	Reuses  string                    `json:"reuses,omitempty"`
	Build   driverir.Installation     `json:"installation"`
	Rules   map[string]synthesis.Rule `json:"proposals,omitempty"`
	Choices map[string]string         `json:"choices,omitempty"`
	project *manifest.Manifest
	path    string
}

func (m *driverMemo) save() error { return synthesisJSON(m.project, m.path, m) }

func (q *synthesisQueue) replayingDriver() bool {
	return q != nil && q.memo != nil && !synthesisModel(q.opts)
}

// A local replay is eligible only if every consumer already has a
// proposal for this exact plan. This is a scheduling hint. Always rebuild
// probes, remeasure IR, recheck wiring and rerun the complete private gate.
func (m *driverMemo) complete(t driverir.Task) bool {
	if len(t.Consumers) == 0 || len(t.Consumers) != len(m.Rules) {
		return false
	}
	digest := driverir.Hash(m.Build)
	for _, c := range t.Consumers {
		rule := m.Rules[c.Command]
		if rule.Operation != c.Command || rule.Digest != t.Pin || rule.Rows == nil || rule.Rows.Flow == nil ||
			rule.Rows.Flow.ID != t.ID || rule.Rows.Flow.Digest != digest || len(rule.Bind) == 0 {
			return false
		}
	}
	return true
}

func readDriverMemo(project *manifest.Manifest, t driverir.Task) (*driverMemo, error) {
	name := filepath.Join(".boundaries", "driver-checkpoints", t.ID, t.Evidence+".json")
	fresh := func() *driverMemo { return &driverMemo{project: project, path: name} }
	path, _, err := stagePath(project.Root(), name)
	if errors.Is(err, os.ErrNotExist) {
		return fresh(), nil
	}
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil {
		return nil, err
	}
	m := fresh()
	if len(data) > 0 && len(data) < 1<<20 && synthesis.StrictJSON(data, m) == nil {
		if _, err := ircompat.CompileDriver(t, m.Build); err == nil {
			return m, nil
		}
	}
	return fresh(), nil
}

func (q *synthesisQueue) driverProposal(ctx context.Context, t driverir.Task) (*driverMemo, error) {
	if err := driverAuthority(t, q.pin.Digest); err != nil {
		return nil, err
	}
	m, err := readDriverMemo(q.m, t)
	if err != nil {
		return nil, err
	}
	if !synthesisModel(q.opts) && !m.complete(t) && !driverPrompt(t).determinate() {
		return nil, fmt.Errorf("%s needs a complete proposal or a DSPi model", t.API)
	}
	if m.Build.ID != "" {
		if err := checkDriver(ctx, t, m.Build); err != nil {
			return nil, err
		}
		q.opts.report("driver", "Rechecked saved effect sequence for %s", t.Contract.Decision)
		return m, nil
	}
	x, err := q.proposeDriver(ctx, t, m)
	if err != nil {
		return nil, err
	}
	if err := checkDriver(ctx, t, x); err != nil {
		return nil, err
	}
	m.Build = x
	if err := m.save(); err != nil {
		return nil, err
	}
	q.opts.report("driver", "Verified driver plan for %s on the fake transport. Saved a restart checkpoint", t.Contract.Decision)
	return m, nil
}

func (q *synthesisQueue) synthesizeDriver(ctx context.Context, t driverir.Task, ids []string) error {
	if q.parent != nil || len(ids) == 0 || t.Installed != "" || t.State != driverir.Ready || t.Check() != nil || t.ID != t.Key() || t.Evidence != t.Basis(q.pin.Digest) {
		return errors.New("unresolved or stale driver task")
	}
	opts := q.opts
	inputs, err := synthesis.Fingerprint(q.m)
	if err != nil {
		return err
	}
	prior, err := boundRoutes(q.m, q.catalog)
	if err != nil {
		return err
	}
	stage, err := stageSynthesis(ctx, q.m, q.pin)
	if err != nil {
		return err
	}
	defer stage.close()
	view := stage.project
	files := []string{synthesis.CatalogPath, synthesis.CommandPlanPath, synthesis.DependencyPath, provenance.ShellEvidencePath}
	for _, name := range files {
		if err := stage.remember(name); err != nil {
			return err
		}
	}
	if names, err := os.ReadDir(q.m.Path("bin")); err == nil {
		for _, f := range names {
			if f.Type().IsRegular() {
				if err := stage.remember(filepath.Join("bin", f.Name())); err != nil {
					return err
				}
			}
		}
	}
	opts.reportStage(WorkEvent{Phase: "driver", Symbols: ids}, "Checking %s for %d dependent commands in a private project", t.API, len(ids))
	memo, err := q.driverProposal(ctx, t)
	if err != nil {
		return err
	}
	path := driverPath(t.ID)
	if err := synthesisJSON(view, path, memo.Build); err != nil {
		return err
	}
	if err := q.beforePublish(); err != nil {
		return err
	}
	// Run the ordinary adapter, IR and family scheduler in the private copy.
	// Hide provisional publications from the supervisor and throughput meter.
	childOpts := opts
	childOpts.commandIDs = slices.Clone(ids)
	childOpts.workRun = nil
	childOpts.Handoff = ""
	childOpts.progress = privateDriverProgress(opts.progress)
	sub, err := newSynthesisQueue(view, q.pin, childOpts, ids[0], q.steps, nil)
	if err != nil {
		return err
	}
	sub.parent, sub.memo = q, memo
	if err := sub.runPass(ctx, 0); err != nil {
		return fmt.Errorf("driver %s: %w", t.Contract.Decision, err)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// A successful queue alone is not proof. Require exact bindings, the same
	// driver, no migration of old actions, and a current full-suite receipt.
	program, err := synthesis.ReadCatalog(view.Path(synthesis.RoutesPath))
	if err != nil {
		return err
	}
	for _, before := range prior.Routes {
		if synthesisHash(before) != synthesisHash(program.Lookup(before.ID)) {
			return fmt.Errorf("driver changed unrelated binding %s", before.ID)
		}
	}
	for _, id := range ids {
		r := program.Lookup(id)
		f, ok := sub.catalog.Findings[id]
		if !ok || f.Installed != driverir.Hash(memo.Build) || r == nil || r.Runtime == nil || r.Runtime.ValidationOnly ||
			r.Runtime.Rule == nil || r.Runtime.Rule.Rows == nil || r.Runtime.Rule.Rows.Flow == nil || r.Runtime.Rule.Rows.Flow.Digest != f.Installed {
			return fmt.Errorf("missing verified driver binding for %s", id)
		}
		files = append(files, synthesis.RulePath(id))
	}
	pkgs, err := stage.packageFiles(ctx)
	if err != nil {
		return err
	}
	receipt, err := synthesis.Current(view, program)
	if err != nil {
		return err
	}
	if err := receipt.Suite.Check(program, view.Synthesis); err != nil {
		return err
	}
	opts.reportStage(WorkEvent{Phase: "driver-staged", Symbols: ids},
		"Private build passed %d comparisons for %s. Running the project gate before publication", len(receipt.Cases), t.API)
	if err := verifySynthesis(ctx, view); err != nil {
		return err
	}
	files = append(files, pkgs...)
	files = append(files, path, view.IR.Root, view.IR.Ownership, view.Oracle.Inventory.Contract, filepath.Join(view.IR.Conformance, oracle.ProbeFixturesPrefix+FuncNameFor(t.Contract.Decision)+".json"),
		synthesis.ExamplesPath, synthesis.RoutesPath, receipt.Artifact, synthesis.ReceiptPath)
	for _, name := range view.Goal.AdapterRepair.Edit {
		// A new driver requires only data. No Go changes are promotable.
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
	// Verify authority/evidence just before starting the transaction and the
	// complete resulting fingerprint before committing it. Roll back on drift.
	opts.report("driver-publish", "Rechecking grant, source, plan and receipt for %s", t.API)
	guard := func(installed bool) error {
		if err := q.beforePublish(); err != nil {
			return err
		}
		current, err := synthesis.Fingerprint(q.m)
		if err != nil {
			return err
		}
		if !installed && current != inputs || installed && current != receipt.Inputs {
			return errDriverChanged
		}
		if installed {
			if _, err := synthesis.Current(q.m, program); err != nil {
				return err
			}
		}
		return checkDriver(ctx, t, memo.Build)
	}
	if err := stage.publishChecked(ctx, guard, files...); err != nil {
		return err
	}
	q.catalog, q.published = sub.catalog, receipt
	for _, id := range ids {
		if !slices.Contains(q.st.Scope, id) {
			q.st.Scope = append(q.st.Scope, id)
		}
	}
	if opts.progress != nil {
		opts.progress(WorkEvent{Kind: "published", Phase: "verified", Accepted: actionSnapshot(program, receipt), Driver: &DriverOutcome{ID: t.ID, Protocol: t.Protocol, Commands: slices.Clone(ids), Reuses: memo.Reuses}})
	}
	opts.report("verified", "Promoted driver %s and %d bindings with %d comparisons (%s)", t.API, len(ids), len(receipt.Cases), receipt.SHA[:12])
	return nil
}

// An inner queue can install a rule in its own temporary directory. Only
// the outer queue can publish it or complete the user's task.
func privateDriverProgress(report func(WorkEvent)) func(WorkEvent) {
	if report == nil {
		return nil
	}
	return func(e WorkEvent) {
		if e.Kind == "published" {
			return
		}
		if e.Kind == "stage" && (e.Phase == "verified" || e.Phase == "complete") {
			e.Phase = "driver-check"
			e.Message = "Private build · " + e.Message
		}
		report(e)
	}
}

func (q *synthesisQueue) cacheDriverRule(r synthesis.Rule) error {
	if q.memo == nil {
		return nil
	}
	if q.memo.Rules == nil {
		q.memo.Rules = map[string]synthesis.Rule{}
	}
	q.memo.Rules[r.Operation] = r
	return q.memo.save()
}
