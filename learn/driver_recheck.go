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

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// A trusted compiler update can invalidate every installed driver's evidence
// at once. Inspect all of them in an empty private registry, then replay the
// exact previous plans and rules as one transaction. Never ask a model to
// replace an old plan, infer an old grant, or work around a failed recheck.
func (q *synthesisQueue) recheckInstalledDrivers(ctx context.Context) (*synthesis.Catalog, error) {
	return q.recheckDriverEvidence(ctx, q.replayInstalledDrivers)
}

// If a concurrent compiler update invalidated the private stage, the
// current files have never been checked. Give them one fresh pass before
// the normal retry delay. Never retry a failed comparison, an unchanged
// rejection, or a change to the project configuration in this queue.
func (q *synthesisQueue) recheckDriverEvidence(ctx context.Context, replay func(context.Context, string) (*synthesis.Catalog, error)) (*synthesis.Catalog, error) {
	config := q.m.Path(manifest.FileName)
	initial, err := synthesis.HashFile(config)
	if err != nil {
		return nil, err
	}
	inputs, err := synthesis.Fingerprint(q.m)
	if err != nil {
		return nil, err
	}
	catalog, err := replay(ctx, inputs)
	// Only the direct pre-publication sentinel is retryable. A joined
	// error can include a failed rollback or other independent failures.
	if err != errDriverChanged {
		return catalog, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if stop := q.beforePublish(); stop != nil {
		return nil, stop
	}
	next, readErr := synthesis.Fingerprint(q.m)
	if readErr != nil || next == inputs {
		return nil, err
	}
	if current, checkErr := synthesis.HashFile(config); checkErr != nil || initial != current {
		return nil, err
	}
	q.opts.report("driver-recheck", "Project inputs changed during verification. Discarded the candidate and retrying once with fresh inputs")
	return replay(ctx, next)
}

func (q *synthesisQueue) replayInstalledDrivers(ctx context.Context, inputs string) (*synthesis.Catalog, error) {
	q.opts.report("driver-recheck", "Checking installed plans and grants against the current compiler")
	stage, err := stageSynthesis(ctx, q.m, q.pin)
	if err != nil {
		return nil, err
	}
	defer stage.close()
	view := stage.project
	program, err := synthesis.ReadCatalog(view.Path(synthesis.RoutesPath))
	if err != nil {
		return nil, err
	}
	pin := q.pin.Digest
	if err = program.Validate(pin); err != nil {
		return nil, err
	}

	installed := map[string]driverir.Installation{}
	rules := map[string]*synthesis.Rule{}
	for _, r := range program.Routes {
		if r.Runtime == nil || r.Runtime.Rule == nil || r.Runtime.Rule.Rows == nil || r.Runtime.Rule.Rows.Flow == nil {
			continue
		}
		rule, err := synthesis.ReadRule(view.Root(), r.ID)
		if err != nil {
			return nil, err
		}
		if synthesisHash(rule) != synthesisHash(r.Runtime.Rule) {
			return nil, fmt.Errorf("driver rule changed for %s", r.ID)
		}
		proof, err := rule.Rows.DriverAttestation(view.Root(), pin)
		if err != nil {
			return nil, err
		}
		file := view.Path(driverPath(proof.ID))
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		var x driverir.Installation
		if err = synthesis.StrictJSON(raw, &x); err != nil {
			return nil, err
		}
		installed[x.ID] = x
		rules[r.ID] = rule
	}
	if len(installed) == 0 {
		return nil, errors.New("no valid installed driver to recheck")
	}
	for id := range installed {
		if err := os.Remove(view.Path(driverPath(id))); err != nil {
			return nil, err
		}
	}
	inspect := func() (*synthesis.Catalog, error) {
		resp := synthesis.InventoryResponse{Catalog: new(synthesis.Catalog)}
		if err := synthesis.Driver(ctx, view, "inventory", q.inv, &resp); err != nil {
			return nil, err
		}
		if err := resp.Attach(); err != nil {
			return nil, err
		}
		if err := resp.Catalog.Validate(pin); err != nil {
			return nil, err
		}
		return resp.Catalog, nil
	}
	cat, err := inspect()
	if err != nil {
		return nil, err
	}
	ids := slices.Sorted(maps.Keys(rules))
	checked := map[string]driverir.Installation{}
	var drivers []driverir.Installation
	for _, id := range ids {
		rule := rules[id]
		f, ok := cat.Findings[id]
		if !ok || f.State != driverir.Ready || f.Key() != rule.Rows.Flow.ID {
			return nil, fmt.Errorf("no longer approved for %s", id)
		}
		var header struct{ Contract driverir.Contract }
		if err := json.Unmarshal([]byte(rule.Rows.Paths["config"]), &header); err != nil {
			return nil, err
		}
		var x driverir.Installation
		before, after := header.Contract.Grant.SDK, f.Contract.Grant.SDK
		if before == after {
			x, err = f.Recheck(pin, header.Contract, installed[f.Key()])
		} else {
			err = fmt.Errorf("driver %s SDK changed from %s to %s. Review the module change before authorizing a driver_sdk_updates entry", f.Key(), before, after)
			for _, change := range q.m.Synthesis.Binary.DriverSDKUpdates {
				if change.Driver == f.Key() && change.From == before && change.To == after {
					q.opts.report("driver-recheck", "Testing approved SDK change for %s, %.12s to %.12s", f.API, before, after)
					x, err = f.RecheckSDK(pin, header.Contract, installed[f.Key()], change.Driver, change.From, change.To)
					break
				}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		if other, exists := checked[x.ID]; exists {
			if driverir.Hash(x) != driverir.Hash(other) {
				return nil, fmt.Errorf("conflicting consumers of %s", f.API)
			}
			continue
		}
		checked[x.ID] = x
		if driverir.Hash(x) != driverir.Hash(installed[x.ID]) {
			drivers = append(drivers, x)
		}
		if err := synthesisJSON(view, driverPath(x.ID), x); err != nil {
			return nil, err
		}
	}
	if len(drivers) == 0 {
		return nil, errors.New("no stale driver implementation to recheck")
	}
	cat, err = inspect()
	if err != nil {
		return nil, err
	}
	var proposals []synthesis.Rule
	for _, id := range ids {
		rule, offer := rules[id], cat.Offers[id]
		next := offer.Proposal(pin, id, rule.Selector, rule.Function, rule.Bind)
		// The inventory is independent of the installed catalog. Substituting
		// only the previously checked rows must reproduce its original basis.
		offer.Rows = rule.Rows
		if offer.Proposal(pin, id, rule.Selector, rule.Function, rule.Bind).Basis != rule.Basis {
			return nil, fmt.Errorf("source offer changed for %s", id)
		}
		if err := sameDriverRule(*rule, next); err != nil {
			return nil, fmt.Errorf("%s: %w", id, err)
		}
		program.Lookup(id).Runtime.Rule = &next
		proposals = append(proposals, next)
		if err := synthesisJSON(view, synthesis.RulePath(id), next); err != nil {
			return nil, err
		}
	}

	opts := q.opts
	opts.Phase = "shell"
	// The validation-only routes must also be checked against a fresh
	// inventory. Keep the preview entirely separate from live progress.
	preview := *q
	state := *q.st
	state.Phase = opts.Phase
	preview.st = &state
	opts.synthesisQueue = &preview
	preview.opts = opts
	preview.catalog, err = executableInventory(ctx, view, q.pin, opts, q.inv)
	if err != nil {
		return nil, err
	}
	// Adapters and IR need the projected decisions, never a new approval.
	// The registry and rules above live only in the scratch copy. Shell
	// must repeat the recheck against the then-current inputs and pass the
	// full gate before it can install any of them.
	// Recheck before either handoff. A stale preview also invalidates the
	// shell proposal, so do not spend a full gate on it.
	if current, err := synthesis.Fingerprint(q.m); err != nil || current != inputs {
		return nil, errDriverChanged
	}
	if !q.includes("shell") {
		if err := synthesisJSON(view, synthesis.RoutesPath, program); err != nil {
			return nil, err
		}
		files := []string{synthesis.RoutesPath}
		// Driver digests are also embedded in the generated handlers and
		// their ownership records. Compile those in the same private view.
		// Never carry a private binary or an approval into the live tree.
		if spec := view.GoShell(); spec != nil {
			if _, err = stage.packageFiles(ctx); err != nil {
				return nil, err
			}
			ledger, err := ledgerForBindings(ctx, view, program)
			if err != nil {
				return nil, err
			}
			files = append(files, filepath.Join(view.Targets["go"].Package, spec.Generated), ledger)
		}
		for _, d := range drivers {
			files = append(files, driverPath(d.ID))
		}
		for _, r := range proposals {
			files = append(files, synthesis.RulePath(r.Operation))
		}
		q.preview = make(driverPreview, len(files))
		for _, name := range files {
			data, _, err := stageFile(view.Root(), name)
			if err != nil {
				return nil, err
			}
			q.preview[name] = previewFile{old: stage.prior[name], data: data}
		}
		opts.report("driver-recheck", "Inspected %d installed driver(s) privately for %s. Shell must replay them before publication", len(drivers), q.st.Phase)
		return preview.catalog, nil
	}
	examples, err := loadExamples(q.m)
	if err != nil {
		return nil, err
	}
	opts.report("driver-recheck", "Replaying %d existing driver(s) and the full application gate without changing bindings", len(drivers))
	binding, err := stageCompilerInputs(ctx, q.m, opts, q.pin, program, examples, false, proposals, nil, drivers)
	if err != nil {
		return nil, err
	}
	defer binding.close()
	if binding.inputs != inputs || binding.catalog == nil {
		return nil, errDriverChanged
	}
	guard := func(done bool) error {
		if err := q.beforePublish(); err != nil {
			return err
		}
		if done {
			live, err := synthesis.Current(q.m, program)
			if err != nil {
				return err
			}
			if live.Checksum != binding.receipt.Checksum {
				return errDriverChanged
			}
		} else if current, err := synthesis.Fingerprint(q.m); err != nil || current != inputs {
			return errDriverChanged
		}
		return nil
	}
	if err := binding.publishChecked(ctx, guard, binding.files...); err != nil {
		return nil, err
	}
	q.published = binding.receipt
	// This path publishes outside a shell task. Persist the refreshed
	// receipt even though the action set is unchanged. On a reduced
	// checkout the installed bindings are already excluded from credit.
	if q.opts.progress != nil {
		q.opts.progress(WorkEvent{Kind: "published", Phase: "verified", Accepted: actionSnapshot(program, binding.receipt)})
	}
	q.opts.report("driver-recheck", "Revalidated %d existing driver(s) with %d comparisons. No new actions", len(drivers), len(binding.receipt.Cases))
	return binding.catalog, nil
}

// Compare all data besides the hashes already checked by Requirement.Recheck.
// This includes the serialized renderer and every field projection.
func sameDriverRule(old, next synthesis.Rule) error {
	if next.Rows == nil || next.Rows.Flow == nil || old.Rows == nil || old.Rows.Flow == nil {
		return errors.New("driver lost its projection")
	}
	config := func(r synthesis.Rule) (map[string]json.RawMessage, error) {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal([]byte(r.Rows.Paths["config"]), &obj); err != nil {
			return nil, err
		}
		delete(obj, "Plan")
		delete(obj, "Contract")
		return obj, nil
	}
	a, err := config(old)
	if err != nil {
		return err
	}
	b, err := config(next)
	if err != nil {
		return err
	}
	rows, ref := *old.Rows, *old.Rows.Flow
	rows.Paths = maps.Clone(rows.Paths)
	ref.Digest = next.Rows.Flow.Digest
	rows.Flow = &ref
	rows.Paths["config"] = next.Rows.Paths["config"]
	old.Rows, old.Basis = &rows, next.Basis
	if synthesisHash(a) != synthesisHash(b) || synthesisHash(old) != synthesisHash(next) {
		return errors.New("compiler changed the installed plan or mapping")
	}
	return nil
}

// Carry re-derived evidence into the scratch copies used to verify
// adapters and IR. Never persist it to the queue or the live registry.
type previewFile struct {
	old  [32]byte
	data []byte
}
type driverPreview map[string]previewFile

func (s *synthesisStage) applyPreview(q *synthesisQueue) error {
	if q == nil || len(q.preview) == 0 {
		return nil
	}
	if q.st == nil || q.st.Phase != "ir" && q.st.Phase != "adapters" || s.project.Root() == s.live.Root() {
		return errDriverChanged
	}
	s.private = q.preview
	for name, p := range s.private {
		if hash, ok := s.prior[name]; !ok || hash != p.old {
			return errDriverChanged
		}
		file, mode, err := stagePath(s.project.Root(), name)
		if err != nil {
			return err
		}
		if err = replaceProjectFile(file, p.data, mode); err != nil {
			return err
		}
	}
	return nil
}
