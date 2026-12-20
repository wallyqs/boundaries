package learn

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/provenance"
)

func executableProject(m *manifest.Manifest) bool {
	return m.Synthesis != nil && (m.Synthesis.Python || m.Synthesis.Driver != nil)
}

func helperLocations(helpers []synthesis.ActionHelper) string {
	var list []string
	for _, h := range helpers[:min(4, len(helpers))] {
		list = append(list, fmt.Sprintf("%s (%s:%d)", h.Symbol, h.Source, h.Line))
	}
	if more := len(helpers) - len(list); more > 0 {
		list = append(list, fmt.Sprintf("%d more in %s", more, synthesis.CommandPlanPath))
	}
	return strings.Join(list, ", ")
}

func executableGuidance(text string) bool {
	text = strings.ToLower(strings.TrimSpace(text))
	return text == "focus on executable commands" || text == "synthesize missing adapters" || strings.HasPrefix(text, "implement ") || strings.HasPrefix(text, "focus on ")
}

func compositionProject(m *manifest.Manifest) bool {
	return m.Goal != nil && m.Goal.AdapterRepair != nil && m.Goal.AdapterRepair.Preflight != nil && m.Oracle.Inventory != nil && m.Oracle.Probe != nil
}

func (q *synthesisQueue) selectOperations() error {
	s := q.st
	s.Scope = nil
	q.handoffs = nil
	if s.Phase == "all" && q.catalog.Digest != "" && (s.Focus == "" || q.opts.Handoff != "") {
		requests, err := readHandoffs(q.m, q.catalog.Digest)
		if err != nil {
			return err
		}
		q.handoffs = requests
	}
	// An acceptance pass rebuilds one artifact, so it must retest all
	// operations in that artifact, even when only one was just added.
	if s.Phase == "acceptance" {
		program, err := boundRoutes(q.m, q.catalog)
		if err != nil {
			return err
		}
		if q.catalog.Application != nil {
			if program.Application == nil || synthesisHash(program.Application) != synthesisHash(q.catalog.Application) {
				return fmt.Errorf("application entry point missing or stale. Run work --phase shell --focus application")
			}
			s.Scope = append(s.Scope, synthesis.ApplicationID)
		}
		for _, r := range program.Routes {
			s.Scope = append(s.Scope, r.ID)
		}
		if len(s.Scope) == 0 {
			return fmt.Errorf("acceptance needs an executable interface. Run --phase shell first")
		}
		return nil
	}
	if s.Focus != "" {
		selected := q.catalog.Select(s.Focus)
		if len(q.opts.commandIDs) > 0 {
			clear(selected)
			for _, id := range q.opts.commandIDs {
				if r := q.catalog.Lookup(id); r == nil || r.Group {
					return fmt.Errorf("unknown executable milestone %q. Select a canonical leaf from %s", id, synthesis.CommandPlanPath)
				}
				selected[id] = true
			}
		} else if strings.HasPrefix(s.Focus, "cli:") && q.catalog.Lookup(s.Focus) == nil {
			return fmt.Errorf("select a canonical command milestone from %s", synthesis.CommandPlanPath)
		}
		if q.parent == nil && q.catalog.Application != nil && q.includes("shell") && len(selected) > 0 {
			s.Scope = append(s.Scope, synthesis.ApplicationID)
		}
		for _, r := range q.catalog.Routes {
			if !r.Group && selected[r.ID] {
				s.Scope = append(s.Scope, r.ID)
			}
		}
		if len(s.Scope) > 0 {
			return nil
		}
		if !strings.EqualFold(s.Focus, "focus on executable commands") && s.Phase != "discovery" {
			return fmt.Errorf("no matching public operation for %q. Review %s", s.Focus, synthesis.CatalogPath)
		}
	}
	if s.Phase == "discovery" {
		s.Scope = []string{q.plan.Milestones[0].ID}
		return nil
	}
	// Default to capabilities that a project advertises. An explicit
	// operation without a profile remains in scope as a visible blocker.
	if q.m.Synthesis.Python {
		for _, op := range q.plan.Milestones {
			r := q.catalog.Lookup(op.ID)
			if r != nil && (r.Profile != "" || s.Phase == "adapters" || s.Phase == "all") {
				s.Scope = append(s.Scope, r.ID)
			}
		}
	} else {
		if q.catalog.Application != nil && q.includes("shell") {
			s.Scope = append(s.Scope, synthesis.ApplicationID)
		}
		s.Scope = append(s.Scope, q.catalog.CommandPlan().Eligible()...)
		var requested []string
		if s.Phase == "all" && s.Focus == "" {
			requested = slices.Clone(q.opts.roadmapCommands)
			// The roadmap is a starting point. Newly discovered source-
			// checked offers can be learned without a manual handoff.
			// Inventory hints alone cannot schedule a compiler change.
			if synthesisModel(q.opts) && !q.steer.PauseBeforeRepair {
				for _, r := range q.catalog.Routes {
					if _, ok := q.catalog.Offers[r.ID]; (ok || q.catalog.Inspections[r.ID].Resolvable()) && !r.Group && r.Runtime == nil && !slices.Contains(requested, r.ID) {
						requested = append(requested, r.ID)
					}
				}
			}
		}
		for _, h := range q.handoffs {
			if !slices.Contains(requested, h.Operation) {
				requested = append(requested, h.Operation)
			}
		}
		for _, id := range requested {
			if r := q.catalog.Lookup(id); r == nil || r.Group {
				q.opts.report("blocked", "Requested command %s is absent from the pinned inventory", id)
				continue
			}
			if !slices.Contains(s.Scope, id) {
				s.Scope = append(s.Scope, id)
			}
		}
	}
	if len(s.Scope) == 0 {
		return fmt.Errorf("no eligible executable profile for %q. Review %s", s.Focus, synthesis.CatalogPath)
	}
	return nil
}

func (q *synthesisQueue) entry(id string) *synthesis.Milestone {
	for i := range q.plan.Milestones {
		if q.plan.Milestones[i].ID == id {
			return &q.plan.Milestones[i]
		}
	}
	return nil
}

func (q *synthesisQueue) review(ctx context.Context, id string) error {
	if !synthesisModel(q.opts) {
		return fmt.Errorf("configure a DSPi model to design measurements for %s", id)
	}
	source, err := indexSource(q.m.Path(q.m.Oracle.Path), true)
	if err != nil {
		return err
	}
	entry := q.entry(id)
	if entry == nil {
		return fmt.Errorf("no inventoried signature for %s", id)
	}
	// A scoped review cannot accidentally consume an unrelated model choice.
	plan := *q.plan
	plan.Milestones = []synthesis.Milestone{*entry}
	if err := reviewInterface(ctx, q.opts, source, q.inv, q.catalog, &plan, q.st.Focus, q.steps); err != nil {
		return err
	}
	before := *entry
	*entry = plan.Milestones[0]
	if err := q.saveReview(ctx); err != nil {
		*entry = before
		return err
	}
	return nil
}

func (q *synthesisQueue) saveReview(ctx context.Context) error {
	if err := checkOraclePin(q.m, q.pin); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := synthesisFile(q.m, "docs/SYNTHESIS-PLAN.md", []byte(q.plan.Markdown())); err != nil {
		return err
	}
	return synthesisJSON(q.m, synthesis.PlanPath, q.plan)
}

// Observer names are IR references and cannot be used as symbols in an
// oracle request. Resolve them against an existing contract or a unique
// declaration in the pinned source. Never guess a path or source line.
func (q *synthesisQueue) resolve(name string, symbols map[string]*contract.Symbol) (string, error) {
	if !strings.HasPrefix(name, "@") {
		return name, nil
	}
	for id := range symbols {
		if "@"+FuncNameFor(id) == name {
			return id, nil
		}
	}
	if q.source == nil {
		var err error
		q.source, err = indexOracleSource(q.m.Path(q.m.Oracle.Path))
		if err != nil {
			return "", err
		}
	}
	var found []string
	for _, file := range q.source.paths {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		for _, d := range q.source.goDecls[file] {
			if "@"+FuncNameFor(d.Symbol) == name {
				found = append(found, d.Symbol)
			}
		}
	}
	if len(found) != 1 {
		return "", fmt.Errorf("%s needs one pinned oracle declaration, found %d", name, len(found))
	}
	return found[0], nil
}

func (q *synthesisQueue) decision(op string, name, fn string, symbols map[string]*contract.Symbol, version string) string {
	id, err := q.resolve(name, symbols)
	if err != nil {
		return q.add(SynthesisTask{Stage: "adapters", Name: name, Operations: []string{op}, Needs: []string{fn}, Reason: err.Error()}, false, nil)
	}
	s := symbols[id]
	if projected := q.pathProjection(id); projected != nil {
		// Adapter and IR failures can depend on the probe limits and
		// the worker's checker, even when the compiler supplied exactly
		// the same projection. Do not reset unrelated driver or model work.
		oracle := q.m.Oracle
		version = synthesisHash(version, projected, pathChecker(), oracle.Probe, oracle.ProjectionRows, oracle.BuildGoProbe, oracle.ProbeParallelism)
	}
	probe := SynthesisTask{Stage: "adapters", Name: id, Operations: []string{op}, Inputs: version}
	if dependency := q.sharedHelpers[id]; dependency != "" && s == nil {
		probe.Depends = []string{dependency}
	}
	if s != nil {
		probe.Needs = []string{s.Signature}
	}
	if s == nil && !compositionProject(q.m) {
		probe.Reason = "Configure an oracle preflight and probe compiler for " + id
	}
	adapter := q.add(probe, s != nil, func(ctx context.Context) error {
		return composeSymbol(ctx, q.m, q.opts, q.pin, id)
	})
	learn := SynthesisTask{Stage: "ir", Name: id, Operations: []string{op}, Depends: []string{adapter}, Needs: []string{fn}, Inputs: synthesisHash(version, s)}
	verified := false
	if s != nil {
		claim := s.Targets[q.catalog.Target]
		verified = claim != nil && claim.Status == contract.Implemented && claim.Binding == fn
		if verified && q.proof != nil {
			verified = q.proof.bindings[fn] == id
			if o, ok := q.catalog.Offers[op]; ok && o.Helper.Symbol == id {
				verified = verified && s.Source == o.Helper.Source && s.Line == o.Helper.Line && s.Signature != ""
			}
			for _, p := range q.catalog.Projections {
				if p.Caller.Symbol == id {
					verified = verified && p.Implemented(s, q.catalog.Target)
				}
			}
			if !verified {
				learn.Reason = fmt.Sprintf("Check the pinned source, signature and measured fixtures for %s before reusing %s", id, fn)
			}
		}
		if !verified && learn.Reason == "" && !plannedOnAllTargets(s, q.m.TargetNames()) {
			learn.Reason = fmt.Sprintf("Review the %s claim for %s. Expected %s", q.catalog.Target, id, fn)
		}
	}
	if !compositionProject(q.m) && !verified {
		learn.Reason = "Configure input preflight for " + id
	}
	return q.add(learn, verified, func(ctx context.Context) error { return q.learnActionPaths(ctx, s, symbols) })
}

func (q *synthesisQueue) pythonDecision(r synthesis.Route, symbols map[string]*contract.Symbol, version string) string {
	name := r.ID
	entry, op := q.entry(name), q.inv.Lookup(name)
	block := ""
	if op == nil || entry == nil {
		block = "Missing pinned Python declaration"
	} else if len(op.Effects) > 0 || op.Uncertain != "" || len(op.Inputs) == 0 || len(op.Inputs) > 8 {
		block = strings.Join(r.Missing, ", ")
		if block == "" {
			block = "Requires an approved positional signature for " + op.Signature
		}
	}
	present := r.Profile != ""
	review := q.add(SynthesisTask{Stage: "discovery", Name: name, Operations: []string{name}, Inputs: q.plan.InventoryHash, Reason: block}, present || entry != nil && entry.Reviewed(), func(ctx context.Context) error { return q.review(ctx, name) })
	a := SynthesisTask{Stage: "adapters", Name: name, Operations: []string{name}, Depends: []string{review}, Inputs: synthesisHash(version, entry), Reason: block}
	if op != nil {
		a.Needs = []string{"python.call " + op.Signature}
	}
	adapter := q.add(a, present, func(ctx context.Context) error {
		if err := composePython(ctx, q.m, q.pin, q.opts, *op, *entry); err != nil {
			return err
		}
		cat, err := executableInventory(ctx, q.m, q.pin, q.opts, q.inv)
		if err != nil {
			return err
		}
		q.catalog = cat
		return nil
	})
	var s *contract.Symbol
	var binding string
	if present {
		d := r.Decisions[0]
		s, binding = symbols[d.Symbol], d.Function
	}
	learn := SynthesisTask{Stage: "ir", Name: name, Operations: []string{name}, Depends: []string{adapter}, Inputs: synthesisHash(version, s, entry)}
	verified := false
	if present {
		learn.Needs = []string{binding}
		if s == nil {
			learn.Reason = "Restore the contract registration for " + r.Action
		} else if claim := s.Targets["python"]; claim != nil {
			verified = claim.Status == contract.Implemented && claim.Binding == binding
			if !verified && claim.Status != contract.Planned {
				learn.Reason = "Review the Python binding for " + r.Action
			}
		}
	}
	return q.add(learn, verified, func(ctx context.Context) error {
		reg, err := pythonPrograms(q.m, q.pin)
		if err != nil {
			return err
		}
		for _, p := range reg.Probes {
			if p.Operation == name {
				return pythonLearn(ctx, q.m, q.pin, q.opts, p)
			}
		}
		return fmt.Errorf("missing verified probe for %s", name)
	})
}

func (q *synthesisQueue) refreshProof(inputs string) error {
	if q.catalog.Dependencies == nil || q.proof != nil && inputs == q.proofVersion {
		return nil
	}
	proof, err := decisionEvidence(q.m, q.catalog)
	if err != nil {
		return err
	}
	q.proof, q.proofVersion = proof, inputs
	return nil
}

func (q *synthesisQueue) graph(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	m := q.m
	symbols := map[string]*contract.Symbol{}
	if m.Oracle.Inventory != nil {
		c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if c != nil {
			if c.Oracle.Digest != q.pin.Digest {
				return fmt.Errorf("oracle contract belongs to a different pin")
			}
			for _, s := range c.Symbols {
				symbols[s.ID] = s
			}
		}
	}
	if err := q.linkSharedHelpers(ctx, symbols); err != nil {
		return err
	}
	program, err := boundRoutes(m, q.catalog)
	if err != nil {
		return err
	}
	receipt, receiptErr := synthesis.Current(m, program)
	checked := receiptErr == nil && (q.st.Phase != "acceptance" || q.rechecked)
	if checked && q.st.VerifiedAt.Before(receipt.At) {
		q.st.LastVerified, q.st.VerifiedAt = "acceptance/"+receipt.Artifact, receipt.At
	}
	version := adapterVersion(m, false)
	inputs, err := synthesis.Fingerprint(m)
	if err != nil {
		return err
	}
	if err := q.refreshProof(inputs); err != nil {
		return err
	}
	compiler := ""
	if q.proof != nil && len(q.proof.pathInputs) > 0 {
		if compiler, err = synthesis.CompilerFingerprint(m); err != nil {
			return err
		}
	}
	// All installed routes share a single artifact and comparison suite.
	// Only one check can be ready for those inputs. A failed suite must
	// not be retried once per route before its blocker can be reported.
	var comparison, application string
	// A diagnostic from an explicit, model-free check can be acted on by
	// a subsequent full pass with a matching probe and repair permission.
	repair := q.repairsDecisions()
	q.driverJobs()
	for _, id := range q.st.Scope {
		route := q.catalog.Lookup(id)
		if route == nil {
			return fmt.Errorf("operation %s is no longer in the pinned inventory", id)
		}
		r := *route
		if id != synthesis.ApplicationID && q.deferredOperation(id) && q.st.Phase != "acceptance" {
			// A deferred action cannot hold a shared decision hostage or
			// contribute its unsupported dependencies to another action.
			q.add(SynthesisTask{Stage: "shell", Name: id, Operations: []string{id}, Reason: "Deferred by steering"}, false, nil)
			continue
		}
		offer, offered := q.catalog.Offers[id]
		if i := q.catalog.Inspections[id]; i != nil && i.Parts != nil && q.st.Phase == "all" {
			t := SynthesisTask{Stage: "discovery", Name: "resolve/" + id, Operations: []string{id},
				Evidence: i.Evidence, Inputs: synthesisHash(i.Evidence, q.st.Revision),
				Needs: []string{"checked branch", i.Parts.Decision.Symbol}, Budget: 2}
			switch {
			case !synthesisModel(q.opts):
				t.Reason = "Configure a DSPi model to resolve the offer"
			case q.steer.PauseBeforeRepair:
				t.Reason = "Compiler changes paused by steering"
			}
			q.add(t, offered, func(ctx context.Context) error { return q.resolveBranch(ctx, id) })
			if !offered {
				continue
			}
		}
		// Register the helper dependency even in a single-stage adapters
		// or IR pass. Otherwise the empty stage looks falsely complete.
		compose := offered && r.Runtime == nil && q.st.Phase != "acceptance"
		var deps []string
		if application != "" {
			deps = append(deps, application)
		}
		if m.Synthesis.Python {
			deps = append(deps, q.pythonDecision(r, symbols, version))
		} else {
			if compose {
				symbol := offer.Helper.Symbol
				deps = append(deps, q.decision(id, symbol, "@"+FuncNameFor(symbol), symbols, version))
			}
			for _, d := range r.AllDecisions() {
				deps = append(deps, q.decision(id, d.Symbol, d.Function, symbols, version))
			}
			for _, fn := range r.Observations {
				deps = append(deps, q.decision(id, fn, fn, symbols, version))
			}
		}
		installed := program.Lookup(id)
		bound := installed != nil && synthesisHash(installed) == synthesisHash(r)
		shell := SynthesisTask{Stage: "shell", Name: id, Operations: []string{id}, Depends: deps, Needs: r.Effects, Inputs: synthesisHash(r, version, q.proof.pathRetryInputs(r, compiler, inputs), repair)}
		if source := lostExtension(installed, &r); source != "" && !compose {
			shell.Reason = "Waiting for shared rule " + source
		} else if compose {
			shell.Inputs = synthesisHash(shell.Inputs, offer)
			shell.Needs = []string{"compiler rule", offer.Helper.Symbol}
			if !synthesisModel(q.opts) && !q.replayingDriver() {
				shell.Reason = "Configure a DSPi model to compose a compiler rule for " + id
			} else if q.steer.PauseBeforeRepair {
				shell.Reason = "Compiler changes paused by steering"
			}
		} else if !m.Synthesis.Python && (r.Profile == "" || len(r.Missing) > 0) {
			shell.Needs = r.Missing
			shell.Reason = strings.Join(r.Missing, ", ")
			if shell.Reason == "" {
				shell.Reason = "Missing trusted runtime profile for " + r.Name
			}
			candidates := synthesis.HostCandidates(r.Action, q.catalog.HostUses[id])
			if len(candidates) > 0 {
				var hints []string
				for _, u := range candidates {
					shell.Needs = append(shell.Needs, u.API)
					if len(hints) < 3 {
						hints = append(hints, fmt.Sprintf("%s (%s:%d)", u.API, u.Source, u.Line))
					}
				}
				shell.Reason += ". Check unmapped host calls " + strings.Join(hints, ", ")
			}
			if q.inv != nil {
				if op := q.inv.Lookup(id); op != nil && len(op.Helpers) > 0 {
					shell.Reason += ". Inspect " + helperLocations(op.Helpers)
				}
			}
		}
		shellID := q.add(shell, bound, func(ctx context.Context) error {
			if compose {
				return q.composeRule(ctx, r, offer)
			}
			if id == synthesis.ApplicationID {
				return synthesizeApplication(ctx, m, q.pin, q.opts, q.catalog)
			}
			if r.Projected() {
				return q.bindPaths(ctx, r)
			}
			return synthesizeRoute(ctx, m, q.pin, q.opts, q.inv, q.catalog, r)
		})
		a := SynthesisTask{Stage: "acceptance", Name: id, Operations: []string{id}, Depends: []string{shellID}, Needs: r.RequiredScenarios(), Inputs: synthesisHash(inputs, receiptErr == nil, repair)}
		// A command binding may still match while the top-level grammar
		// has changed. Do not recheck the old executable ahead of the
		// new entry point, which will compare all installed commands.
		if application != "" && q.st.Tasks[application].Status != "verified" {
			a.Depends = append(a.Depends, application)
		}
		if checked && bound {
			a.Artifact = receipt.SHA
		}
		if bound && comparison != "" {
			a.Depends = append(a.Depends, comparison)
		}
		audit := checked && bound && id == synthesis.ApplicationID && m.GoShell() != nil && provenance.CheckShellReport(m, program, receipt) != nil
		if audit {
			a.Needs = append(slices.Clone(a.Needs), "shell provenance")
			a.Inputs = synthesisHash(a.Inputs, receipt.Checksum)
		}
		task := q.add(a, checked && bound && !audit, func(ctx context.Context) error {
			if audit {
				return auditInstalledShell(ctx, m, q.pin, q.opts, program, receipt)
			}
			if id == synthesis.ApplicationID && q.includes("shell") {
				// A changed compiler may need to regenerate the same grammar.
				return synthesizeApplication(ctx, m, q.pin, q.opts, q.catalog)
			}
			return acceptBound(ctx, m, q.opts, q.pin, q.catalog)
		})
		if id == synthesis.ApplicationID {
			application = task
			if bound && q.includes("shell") && q.st.Tasks[task].Status == "ready" {
				// A new binding checks the whole application before publication.
				// It can reuse this registration even if a helper just changed.
				application = shellID
			}
		}
		if bound && comparison == "" && q.st.Tasks[task].Status != "blocked" {
			comparison = task
		}
	}
	return q.queueAcquisition(ctx, program, checked)
}

var errSteeringChanged = errors.New("synthesis stopped at a steering checkpoint")

func (q *synthesisQueue) beforePublish() error {
	if q.parent != nil {
		return q.parent.beforePublish()
	}
	changed, err := q.changed()
	if err != nil {
		return err
	}
	if changed {
		return errSteeringChanged
	}
	return nil
}

func (opts Options) checkPublication() error {
	if opts.synthesisQueue != nil {
		return opts.synthesisQueue.beforePublish()
	}
	return nil
}

// Discover executable projections from the same checked inventory as a
// full work pass. A declaration alone never admits an action probe.
func (q *synthesisQueue) indexSymbolOwners() {
	q.symbolOwners = map[string][]string{}
	for _, r := range q.catalog.Routes {
		if r.Group || !r.Projected() || r.Profile == "" || len(r.Missing) != 0 || q.deferredOperation(r.ID) {
			continue
		}
		for symbol := range r.Runtime.Path.Projections {
			if !q.steer.Deferred[symbol] && (q.st.Focus == "" || namesSymbol(q.st.Focus, symbol)) {
				q.symbolOwners[symbol] = append(q.symbolOwners[symbol], r.ID)
			}
		}
	}
}

func (q *synthesisQueue) pendingActionSymbols(c *contract.Contract) []string {
	known := map[string]bool{}
	for _, v := range c.Symbols {
		known[v.ID] = true
	}
	var pending []string
	for _, id := range slices.Sorted(maps.Keys(q.symbolOwners)) {
		if !known[id] && q.pathProjection(id) != nil {
			pending = append(pending, id)
		}
	}
	return pending
}

// Explicit stage runs can also name oracle symbols without any public
// interface. Only a declaration or an actual registry entry can be selected.
func (q *synthesisQueue) runSymbols(ctx context.Context, limit int) error {
	c, err := refreshedContractContext(ctx, q.m, q.pin)
	if err != nil {
		return err
	}
	s := q.st
	s.Scope = nil
	if s.Focus != "" {
		index, err := indexOracleSource(q.m.Path(q.m.Oracle.Path))
		if err != nil {
			return err
		}
		for _, file := range index.paths {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			for _, d := range index.goDecls[file] {
				if namesSymbol(s.Focus, d.Symbol) && !slices.Contains(s.Scope, d.Symbol) {
					s.Scope = append(s.Scope, d.Symbol)
				}
			}
		}
		for _, v := range c.Symbols {
			if namesSymbol(s.Focus, v.ID) && !slices.Contains(s.Scope, v.ID) {
				s.Scope = append(s.Scope, v.ID)
			}
		}
		if len(s.Scope) == 0 {
			return fmt.Errorf("no pinned symbol for %q", s.Focus)
		}
	} else if s.Phase == "adapters" {
		candidates, err := compositionChoices(ctx, q.m, q.opts, q.pin, c, "")
		if err != nil {
			return err
		}
		s.Scope = q.pendingActionSymbols(c)
		if len(s.Scope) > 0 {
			q.opts.report("adapters", "Found %d unregistered decisions on checked executable paths", len(s.Scope))
		}
		for _, v := range candidates {
			if !slices.Contains(s.Scope, v.Symbol) {
				s.Scope = append(s.Scope, v.Symbol)
			}
		}
	} else {
		for _, v := range c.Symbols {
			if plannedOnAllTargets(v, q.m.TargetNames()) {
				s.Scope = append(s.Scope, v.ID)
			}
		}
	}
	if len(s.Scope) == 0 {
		q.opts.report(s.Phase, "No unregistered compatible probe or planned decision in this selection")
	}
	if err := q.opts.checkPublication(); err != nil {
		return err
	}
	// Reconcile an adapter installed just before an earlier worker was
	// interrupted, without changing the contract on a read-only pass.
	if err := synthesisJSON(q.m, q.m.Oracle.Inventory.Contract, c); err != nil {
		return err
	}
	if q.catalog == nil {
		q.catalog = &synthesis.Catalog{Target: q.m.TargetNames()[0]}
	}
	s.Active = ""
	return q.run(ctx, limit, func(ctx context.Context) error {
		c, err := contract.Load(q.m.Path(q.m.Oracle.Inventory.Contract))
		if err != nil {
			return err
		}
		symbols := map[string]*contract.Symbol{}
		for _, v := range c.Symbols {
			symbols[v.ID] = v
		}
		version := adapterVersion(q.m, false)
		for _, name := range s.Scope {
			q.decision(name, name, "@"+FuncNameFor(name), symbols, version)
		}
		return nil
	})
}

// The ongoing roadmap worker yields to the interface queues at a
// checkpoint. Check for changes at most every few seconds during idle
// watches. Never contact the provider just to see if work is ready.
type synthesisWatch struct {
	// A failed pass cannot turn the last complete snapshot into an idle
	// queue. Keep the cause visible until a successful pass supersedes it.
	failure           string
	enabled           bool
	handoffs          string
	roadmap           string
	seen              string
	revision          int
	checked           time.Time
	commands          *CommandProgress
	queue             *synthesisQueue
	attempted         map[string]bool
	checkedExtensions bool
}

// A completed source review says nothing about whether an executable
// can run each command. Keep both results visible at the idle checkpoint.
func (w *synthesisWatch) waiting(detail string) string {
	if w.failure != "" {
		return "Executable checks incomplete. " + w.failure
	}
	c := w.commands
	if c == nil || c.total() == c.Verified {
		return detail
	}
	detail = strings.Replace(detail, "No pending behaviors in this plan.", "No pending IR decisions in this plan.", 1)
	if c.pending() == 0 {
		detail = strings.TrimSuffix(detail, " Work will resume automatically when probes or steering change.")
		return detail + " " + c.Summary() + ". Watching for compiler, probe, handoff and steering changes. Inspect missing host calls with status --commands --capabilities."
	}
	return detail + " " + c.Summary() + ". See " + synthesis.CommandPlanPath + "."
}

// A complete local queue has no provider, pending retry or new source to
// consult. Check the full executable fingerprint at the next checkpoint
// without invoking inventory, building the oracle or rewriting the journal.
// For an incomplete pass, keep retrying even if the files are unchanged.
func (w *synthesisWatch) afterWait(localIdle bool) {
	w.checked = time.Time{}
	if localIdle && w.failure == "" && w.queue != nil && w.queue.st != nil && w.queue.st.Status == "complete" &&
		w.queue.st.Next == "" && w.commands != nil && w.commands.pending() == 0 {
		return
	}
	w.seen = ""
	clear(w.attempted)
}

func (w *synthesisWatch) changed(m *manifest.Manifest, steer workSteeringState) bool {
	if !w.enabled || steer.Mode == WorkDiscover {
		return false
	}
	if w.seen == "" || w.revision != steer.Revision || w.handoffs != handoffRevision(m) || w.roadmap != roadmapRevision(m) {
		return true
	}
	if time.Since(w.checked) < 10*time.Second {
		return false
	}
	if w.seen != synthesisVersion(m) {
		// Leave the change visible when a poll wakes the outer goal loop.
		return true
	}
	w.checked = time.Now()
	return false
}

func synthesisVersion(m *manifest.Manifest) string {
	digest, err := synthesis.Fingerprint(m)
	if err != nil {
		return synthesisHash(err.Error())
	}
	// An executable may be removed or replaced independently of its source.
	if p, err := synthesis.ReadCatalog(m.Path(synthesis.RoutesPath)); err == nil {
		if _, err := synthesis.Current(m, p); err != nil {
			return synthesisHash(digest, err.Error())
		}
	}
	if m.GoShell() != nil {
		audit, _ := synthesis.HashFile(m.Path(provenance.ShellEvidencePath))
		return synthesisHash(digest, audit)
	}
	return digest
}

func (w *synthesisWatch) advance(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin, opts Options, goal *GoalState, steer workSteeringState, steps int) error {
	opts.workRun.synthesisProgress(m, false)
	if err := saveGoal(m, goal); err != nil {
		return err
	}
	// Capture before the pass. A handoff arriving during compilation must
	// still wake the worker at the next checkpoint.
	w.handoffs = handoffRevision(m)
	q, err := newSynthesisQueue(m, pin, opts, "", steps, goal)
	if err == nil {
		err = q.runPass(ctx, 0)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, errSteeringChanged) {
		return err
	}
	if w.revision != steer.Revision {
		clear(w.attempted)
	}
	w.seen, w.checked, w.revision = synthesisVersion(m), time.Now(), steer.Revision
	w.queue = q
	w.failure = ""
	w.checkedExtensions = false
	w.commands = nil
	if m.Synthesis.Driver != nil {
		if progress, readErr := ReadInterfaceProgress(m); readErr == nil && progress != nil && progress.Digest == pin.Digest {
			w.commands = progress.Commands
			if q != nil && progress.Queue != nil {
				q.st.Capabilities = progress.Queue.Capabilities
				goal.Capabilities = q.st.Capabilities
			}
		}
	}
	if err != nil {
		// A missing binding does not prevent the roadmap from learning
		// another function or discovering the missing capability.
		w.failure = clipTraceText(redactTraceText(err.Error()), 1200)
		opts.report("blocked", "Executable synthesis. %s", w.failure)
	}
	return nil
}
