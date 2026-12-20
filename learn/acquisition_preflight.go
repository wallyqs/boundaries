package learn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// This is an untrusted, resumable intermediate proposal. The compiler
// supplies the primitive catalog and the current declarations. Only a
// plan re-derived from that evidence can enter a private build.
type executionPlan struct {
	Evidence  string                  `json:"evidence_sha256"`
	Caller    string                  `json:"caller"`
	Support   []string                `json:"probe_support"`
	Anchors   []probeAnchor           `json:"branch_sites"`
	Observers []string                `json:"observers"`
	Effects   []extensionir.Use       `json:"ordered_effects"`
	Flags     []synthesis.FlagBinding `json:"shared_flags"`
}

type stageRevision struct {
	Evidence string `json:"evidence_sha256"`
	Caller   string `json:"caller"`
	Stage    string `json:"stage"`
	Before   string `json:"rejected_sha256"`
	After    string `json:"replacement_sha256"`
	Change   string `json:"change"`
	Check    string `json:"check"`
	Result   string `json:"replay"`
	Receipt  string `json:"receipt_sha256,omitempty"`
}

type stagedExtension struct {
	candidate                extensionCandidate
	plan                     executionPlan
	revisions                []stageRevision
	original                 *executionPlan
	originalBinding, binding bindingProposal
}

type extensionPreflight struct {
	probes  *probePackage
	entries []*stagedExtension
}

func (s *stagedExtension) path() string {
	return filepath.Join(s.candidate.folder(), "execution.json")
}

func (s *stagedExtension) revise(stage, change, check string, before, after any) {
	s.revisions = append(s.revisions, stageRevision{Evidence: s.candidate.key(), Caller: s.candidate.app.ID, Stage: stage,
		Before: synthesisHash(before), After: synthesisHash(after), Change: change, Check: check, Result: "pending"})
}

// Only the offer can be corrected. Never edit the inventory, a permission,
// a trusted primitive, a rule for another caller, or a judge's cases.
func (s *stagedExtension) reconcile(want executionPlan, approved []string) error {
	p := &s.plan
	if p.Evidence != want.Evidence || p.Caller != want.Caller {
		return errors.New("stale execution evidence, re-inspect the pinned declaration")
	}
	if !slices.Equal(p.Support, want.Support) {
		for _, path := range p.Support {
			if !slices.Contains(approved, path) {
				return fmt.Errorf("probe dependency %q needs an explicit support grant", path)
			}
		}
		missing := except(want.Support, p.Support)
		change := fmt.Sprintf("recomputed the approved package closure (%d files)", len(want.Support))
		if len(missing) > 0 {
			change = fmt.Sprintf("included %s from the approved package closure", missing[0])
		}
		s.revise("probe dependency", change, "private probe compile and measured replay", p.Support, want.Support)
		p.Support = want.Support
	}
	if !slices.Equal(p.Anchors, want.Anchors) {
		s.revise("branch location", "resolved the receiver, declaration and expression span", "independent pinned predicate replay", p.Anchors, want.Anchors)
		p.Anchors = want.Anchors
	}
	if !slices.Equal(p.Effects, want.Effects) {
		s.revise("effect order", "recovered ordered calls and cleanup from the typed procedures", "independent operation trace", p.Effects, want.Effects)
		p.Effects = want.Effects
	}
	if !slices.Equal(p.Observers, want.Observers) {
		s.revise("observation plan", "recomposed the required instruments from effects", "independent observation and cleanup", p.Observers, want.Observers)
		p.Observers = want.Observers
	}
	return nil
}

// Do this before putting any rule in the private checkout. The verdict
// of the independent driver on re-link is required as a second check.
func (f *extensionPreflight) prepare(q *synthesisQueue, s *stagedExtension, a *extensionir.Assessment) error {
	x := s.candidate
	if a.Proof == nil || len(a.Proof.Procedures) == 0 || a.Proof.Digest == "" {
		return errors.New("missing source projection")
	}
	if a.TerminalCalls != nil {
		if reason := terminalWitnessGap(*a, q.m.GoShell()); reason != "" {
			return errors.New(reason)
		}
	}
	var sites []probeAnchor
	if !a.Proof.DirectOutput() {
		var err error
		sites, err = branchAnchors(q.m.Path(q.m.Oracle.Path), a.Proof.Decisions)
		if err != nil {
			return err
		}
	}
	checks, err := extensionir.ObservationPlan(a.Proof.Uses, a.Instruments)
	if err != nil {
		return err
	}
	if !slices.Equal(checks, a.Observations) {
		return errors.New("typed effects and project observation obligations disagree")
	}
	want := executionPlan{Evidence: x.key(), Caller: x.app.ID, Anchors: sites, Observers: checks}
	if f.probes != nil {
		want.Support = f.probes.Support
	}
	for _, u := range a.Proof.Uses {
		if u.Effect != "" {
			want.Effects = append(want.Effects, u)
		}
	}
	s.plan = want
	if _, err := os.Lstat(q.m.Path(s.path())); err == nil {
		var previous executionPlan
		if !readAcquisition(q.m, s.path(), &previous) {
			return errors.New("invalid execution proposal")
		}
		s.original = &previous
		s.plan = previous
		if err := s.reconcile(want, q.m.Goal.AdapterRepair.Support); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := a.CheckObservations(s.plan.Observers); err != nil {
		return err
	}
	a.Observations = slices.Clone(s.plan.Observers)
	// Assemble the recipe from the checked proposal. A fresh projection
	// must replay this exact sequence, including repeated operations.
	proof := *a.Proof
	proof.Uses = slices.Clone(proof.Uses)
	i := 0
	for j, u := range proof.Uses {
		if u.Effect != "" {
			proof.Uses[j] = s.plan.Effects[i]
			i++
		}
	}
	a.Proof = &proof
	f.entries = append(f.entries, s)
	return nil
}

// Fresh inventory independently resolves the parser, the application
// registration (including shadowing), the consuming host call, input type,
// probe and complete case set. Never make a flag work by dropping it.
func (f *extensionPreflight) linkFlags(q *synthesisQueue) error {
	if q.parent == nil || q.catalog == nil {
		return errors.New("a private checked inventory is required")
	}
	for _, s := range f.entries {
		r := q.catalog.Lookup(s.plan.Caller)
		if r == nil || r.Runtime == nil || r.Runtime.Path == nil || r.Runtime.Path.Acquired == nil {
			return fmt.Errorf("cannot link learned caller %s", s.plan.Caller)
		}
		// Inventory already checked the source, runtime and access graph.
		// Preserve its primary cause instead of asking for a probe for
		// every decision on a route that cannot be linked.
		if len(r.Missing) > 0 {
			err := fmt.Errorf("cannot link learned caller %s: %s", s.plan.Caller, strings.Join(r.Missing, ", "))
			return &rejectedExtensions{reason: err, byCaller: map[string]error{s.plan.Caller: err}}
		}
		b := *r
		b.Extensions = nil
		next := []synthesis.Route{b}
		if err := resolveExtensions(q.m, q.catalog, next, nil); err != nil {
			return err
		}
		flags := next[0].Extensions
		if !slices.EqualFunc(flags, r.Extensions, synthesis.FlagBinding.Equal) {
			return errors.New("independent shared flag resolution disagrees")
		}
		if err := s.relink(flags); err != nil {
			return &rejectedExtensions{reason: err, byCaller: map[string]error{s.plan.Caller: err}}
		}
		r.Extensions = slices.Clone(s.plan.Flags)
		if err := s.checkpoint(q.parent, "pending"); err != nil {
			return err
		}
	}
	return nil
}

func (s *stagedExtension) repairFile(r stageRevision) string {
	return filepath.Join(s.candidate.folder(), "repairs", synthesisHash(r)+".json")
}

// Leave the rejected draft in place until the entire publication is
// committed. On interruption the next process independently derives the
// same correction from that draft, even without a new model call.
func (s *stagedExtension) checkpoint(q *synthesisQueue, result string) error {
	for _, v := range s.revisions {
		name := s.repairFile(v)
		v.Result = result
		if err := synthesisJSON(q.m, name, &v); err != nil {
			return err
		}
		if result == "pending" {
			q.opts.report("extension-repair", "Checking %s for %s · %s", v.Stage, v.Caller, v.Change)
		}
	}
	return nil
}

func (s *stagedExtension) stageResult(stage *synthesisStage, receipt string) ([]string, error) {
	if !validFingerprint(receipt) {
		return nil, errors.New("missing comparison receipt")
	}
	binding := filepath.Join(s.candidate.folder(), "binding.json")
	names := []string{s.path(), binding}
	for _, name := range names {
		if err := stage.remember(name); err != nil {
			return nil, err
		}
	}
	if _, exists := stage.prior[s.path()]; exists || s.original != nil {
		var current executionPlan
		if s.original == nil || !readAcquisition(stage.live, s.path(), &current) || synthesisHash(current) != synthesisHash(*s.original) {
			return nil, errors.New("execution proposal changed during comparison")
		}
	}
	var prior bindingProposal
	if !readAcquisition(stage.live, binding, &prior) || synthesisHash(prior) != synthesisHash(s.originalBinding) {
		return nil, errors.New("binding proposal changed during comparison")
	}
	if err := synthesisJSON(stage.project, binding, &s.binding); err != nil {
		return nil, err
	}
	if err := synthesisJSON(stage.project, s.path(), &s.plan); err != nil {
		return nil, err
	}
	for _, v := range s.revisions {
		name := s.repairFile(v)
		if err := stage.remember(name); err != nil {
			return nil, err
		}
		v.Result, v.Receipt = "passed", receipt
		if err := synthesisJSON(stage.project, name, &v); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, nil
}

func (f *extensionPreflight) compile(ctx context.Context, q *synthesisQueue) error {
	if f.probes == nil {
		return nil
	}
	q.opts.report("extension", "Checking the isolated probe package with %d approved support files", len(f.probes.Support))
	return f.probes.compile(ctx)
}

func (s *stagedExtension) relink(flags []synthesis.FlagBinding) error {
	if s.plan.Flags != nil && !slices.EqualFunc(s.plan.Flags, flags, synthesis.FlagBinding.Equal) {
		for _, old := range s.plan.Flags {
			if !slices.ContainsFunc(flags, func(v synthesis.FlagBinding) bool { return v.Source == old.Source }) {
				return fmt.Errorf("no authorized registration and typed consuming call for %s on %s", old.Source, s.plan.Caller)
			}
		}
		s.revise("shared flag", "relinked the parser registration to the typed host input", "explicit and omitted flag comparisons", s.plan.Flags, flags)
	}
	s.plan.Flags = slices.Clone(flags)
	return nil
}
