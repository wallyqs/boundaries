package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// DecisionReplay is evidence about an existing decision. It never grants
// a host effect, selects a runtime adapter or counts as a covered caller.
type DecisionReplay struct {
	Symbol     string   `json:"symbol"`
	Binding    string   `json:"binding"`
	Source     string   `json:"source"`
	Line       int      `json:"line"`
	Role       string   `json:"role"`
	Signature  string   `json:"go_signature"`
	Inputs     []string `json:"ir_inputs"`
	Result     string   `json:"ir_result"`
	Throws     bool     `json:"throws,omitempty"`
	Fixtures   int      `json:"fixtures"`
	Callers    []string `json:"callers"`
	Operations []string `json:"blocked_operations"`
	Status     string   `json:"status"`
	Next       string   `json:"next"`
	Evidence   string   `json:"evidence_sha256"`
	Record     string   `json:"record"`
}

type measuredBinding struct {
	DecisionReplay
	kind, signature string
	rows            []*conformance.Case
}

// Use names only as a cheap prefilter before loading measurements. The
// exact declaration, package, type and call graph are checked below.
func measuredCandidates(cat *synthesis.Catalog, c *contract.Contract) map[string]string {
	if cat.Surface != "cli" || cat.Target != "go" {
		return nil
	}
	names := map[string]bool{}
	for _, a := range cat.Assessments {
		for _, s := range replayCalls(a) {
			names[s.Procedure] = true
			names[s.API[strings.LastIndexByte(s.API, '.')+1:]] = true
		}
	}
	if len(names) == 0 {
		return nil
	}
	ids, bound := map[string]int{}, map[string]int{}
	out := map[string]string{}
	for _, s := range c.Symbols {
		ids[s.ID]++
		if claim := s.Targets[cat.Target]; claim != nil && claim.Status == contract.Implemented {
			name := strings.TrimPrefix(claim.Binding, "@")
			bound[name]++
			if names[s.ID] && name != "" && s.Signature != "" && (s.Kind == "func" || s.Kind == "method") {
				out[name] = s.ID
			}
		}
	}
	for name, id := range out {
		if ids[id] != 1 || bound[name] != 1 {
			delete(out, name)
		}
	}
	return out
}

func measuredFunction(s *contract.Symbol, b *ir.Bundle, f *ir.Func, rows []*conformance.Case) measuredBinding {
	shape := func(t *ir.Type) string {
		if t.Kind != ir.KindRecord {
			return t.String()
		}
		var fields []string
		for _, field := range b.Records[t.Name].Fields {
			fields = append(fields, field.Name+": "+field.Type.String())
		}
		return t.String() + "{" + strings.Join(fields, ", ") + "}"
	}
	r := DecisionReplay{Symbol: s.ID, Binding: "@" + f.Name, Source: s.Source, Line: s.Line, Result: shape(f.Ret), Throws: f.Throws, Fixtures: len(rows)}
	for _, p := range f.Params {
		r.Inputs = append(r.Inputs, p.Name+": "+shape(p.Type))
	}
	return measuredBinding{DecisionReplay: r, kind: s.Kind, signature: s.Signature, rows: rows}
}

// Resolve a direct imported function in the pinned module, without
// guessing from a package alias or the suffix of a qualified name.
func moduleAPI(root fs.FS, b measuredBinding) string {
	if b.kind != "func" || !fs.ValidPath(b.Source) || strings.Contains(b.Symbol, ".") {
		return ""
	}
	dir := path.Dir(b.Source)
	for d := dir; d != "."; d = path.Dir(d) {
		if _, err := fs.Stat(root, path.Join(d, "go.mod")); !errors.Is(err, fs.ErrNotExist) {
			return ""
		}
	}
	data, err := fs.ReadFile(root, "go.mod")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "module" {
			continue
		}
		return path.Join(fields[1], dir) + "." + b.Symbol
	}
	return ""
}

// After a speculative binding the next unknown call becomes the blocker.
// Keep the measured prerequisite addressable until it has been replayed.
func replayCalls(a extensionir.Assessment) []extensionir.UnresolvedCall {
	var out []extensionir.UnresolvedCall
	if a.BlockedCall != nil {
		out = append(out, *a.BlockedCall)
	}
	for _, n := range a.Requested {
		if n.Call != nil && (n.Operation.Kind == extensionir.TerminalGuard || n.Operation.Kind == extensionir.ResultValue && n.Call.API == n.Operation.API && n.Call.Signature == n.Operation.Signature) {
			out = append(out, *n.Call)
		}
	}
	return out
}

func (q *synthesisQueue) queueDecisionReplays(p *AcquisitionPlan) error {
	if q.proof == nil || len(q.proof.measured) == 0 {
		return nil
	}
	candidates := slices.Clone(p.Blockers)
	for _, g := range p.Gaps {
		if g.Missing == deniedEffect {
			continue
		}
		for _, caller := range g.Callers {
			if q.deferredOperation(caller.ID) || caller.Action == "" {
				continue
			}
			a := q.catalog.Assessments[caller.ID]
			for _, site := range replayCalls(a) {
				if a.BlockedCall != nil && site == *a.BlockedCall || !directDependency(q.catalog.AcquisitionCalls[caller.ID], site) {
					continue
				}
				candidates = append(candidates, ProjectionBlocker{API: site.API, Signature: site.Signature, Callers: []string{caller.ID}, Sites: []extensionir.UnresolvedCall{site}})
			}
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	dir := q.m.Path(q.m.Oracle.Path)
	if q.source == nil {
		index, err := indexOracleSource(dir)
		if err != nil {
			return err
		}
		q.source = index
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	apis := map[string]string{}
	for id, b := range q.proof.measured {
		if api := moduleAPI(root.FS(), b); api != "" {
			apis[api] = id
		}
	}
	seen := map[string]*DecisionReplay{}
	for _, gap := range candidates {
		for _, site := range gap.Sites {
			for _, role := range []string{"enclosing", "callee"} {
				id, sig := site.Procedure, site.EnclosingSignature
				if role == "callee" {
					id, sig = apis[site.API], site.Signature
				}
				b, ok := q.proof.measured[id]
				if !ok || sig == "" || q.steer.Deferred[id] || q.proof.bindings[b.Binding] != id {
					continue
				}
				if role == "enclosing" && (b.Source != site.File || b.Line != site.Declaration) || role == "callee" && b.signature != sig {
					continue
				}
				if !slices.ContainsFunc(q.source.goDecls[b.Source], func(d sourceDeclaration) bool {
					return d.Line == b.Line && d.Symbol == id && d.Method == (b.kind == "method")
				}) {
					continue
				}
				r := seen[id]
				if r == nil {
					v := b.DecisionReplay
					v.Role, v.Signature = role, sig
					r = &v
					seen[id] = r
					p.Replays = append(p.Replays, r)
				}
				for _, caller := range gap.Callers {
					if slices.Contains(replayCalls(q.catalog.Assessments[caller]), site) && !slices.Contains(r.Callers, caller) {
						r.Callers = append(r.Callers, caller)
					}
				}
				if !slices.Contains(r.Operations, gap.API) {
					r.Operations = append(r.Operations, gap.API)
				}
			}
		}
	}
	for _, r := range p.Replays {
		b := q.proof.measured[r.Symbol]
		slices.Sort(r.Callers)
		slices.Sort(r.Operations)
		r.Evidence = synthesisHash("decision-replay/1", p.Pin, q.proofVersion, b.DecisionReplay, b.signature, b.rows)
		r.Record = filepath.Join(".boundaries", "acquisition", "replays", r.Evidence+".json")
		r.Status, r.Next = "pending", "compare recorded inputs with the oracle and generated target"
		t := SynthesisTask{Stage: "discovery", Name: "acquire/replay/" + r.Symbol, Acquisition: true, Shared: true,
			Operations: r.Callers, Needs: []string{r.Binding}, Evidence: r.Evidence, Inputs: r.Evidence, Budget: 1}
		var saved replayReceipt
		done := readAcquisition(q.m, r.Record, &saved) && saved == r.receipt()
		if done {
			r.Status, r.Next = "matched", "map the typed inputs and result at the call site"
			if r.Role == "enclosing" {
				r.Next = "supply the measured inputs and preserve receiver changes, errors and host effects"
			}
		} else if q.m.Oracle.Probe == nil || len(q.m.Oracle.Probe.Argv) == 0 {
			t.Reason = "no configured oracle probe"
		}
		// A lost cache entry should repeat the read-only replay. Keep a
		// failed replay rejected until one of its inputs actually changes.
		if old := q.st.Tasks[t.id()]; !done && old != nil && old.Status == "proposed" {
			delete(q.st.Tasks, t.id())
		}
		key := q.add(t, done, func(ctx context.Context) error { return q.replayDecision(ctx, r, b.rows) })
		if task := q.st.Tasks[key]; !done && (task.Status == "blocked" || task.Status == "rejected") {
			r.Status, r.Next = task.Status, task.Reason
		}
	}
	return nil
}

type replayReceipt struct {
	Key      string `json:"evidence_sha256"`
	Binding  string `json:"binding"`
	Compared int    `json:"compared"`
}

func (r *DecisionReplay) receipt() replayReceipt {
	return replayReceipt{r.Evidence, r.Binding, r.Fixtures}
}

// Compare JSON values without rounding integers to float64 or depending on
// record key order. The probe's expected_error channel remains distinct.
func sameDecisionOutcome(a, b *conformance.Case) bool {
	if a.ExpectedError != nil || b.ExpectedError != nil {
		return a.ExpectedError != nil && b.ExpectedError != nil && *a.ExpectedError == *b.ExpectedError && a.Expected == nil && b.Expected == nil
	}
	x, err := canonicalJSON(a.Expected)
	y, other := canonicalJSON(b.Expected)
	return len(a.Expected) != 0 && len(b.Expected) != 0 && err == nil && other == nil && x == y
}

func (q *synthesisQueue) replayDecision(ctx context.Context, r *DecisionReplay, cases []*conformance.Case) error {
	current := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := q.beforePublish(); err != nil {
			return err
		}
		if err := checkOraclePin(q.m, q.pin); err != nil {
			return err
		}
		v, err := synthesis.Fingerprint(q.m)
		if err != nil {
			return err
		}
		if v != q.proofVersion {
			return errors.New("project changed during decision replay")
		}
		return nil
	}
	if err := current(); err != nil {
		return err
	}
	q.opts.report("reuse", "Replaying %s at %s:%d · %d measurements · %d callers", r.Binding, r.Source, r.Line, len(cases), len(r.Callers))
	args := make([][]json.RawMessage, len(cases))
	for i, c := range cases {
		args[i] = c.Args
	}
	input, err := json.Marshal(args)
	if err != nil {
		return err
	}
	got, err := oracle.ProjectionProbe(ctx, q.m, r.Symbol, strings.TrimPrefix(r.Binding, "@"), input)
	if err != nil {
		return err
	}
	if len(cases) == 0 || len(got) != len(cases) {
		return errors.New("incomplete decision replay")
	}
	for i, c := range cases {
		if !sameDecisionOutcome(c, &got[i]) {
			return fmt.Errorf("%s: pinned oracle disagrees with fixture %d", r.Binding, i+1)
		}
	}
	if err := replayGeneratedDecision(ctx, q.m, got); err != nil {
		return err
	}
	if err := current(); err != nil {
		return err
	}
	if err := synthesisJSON(q.m, r.Record, r.receipt()); err != nil {
		return err
	}
	q.opts.report("reuse", "%s matched all %d cases · caller binding still required", r.Binding, len(cases))
	return nil
}

func replayGeneratedDecision(ctx context.Context, m *manifest.Manifest, cases []conformance.Case) error {
	b, _, err := gate.LoadIR(m, true)
	if err != nil {
		return err
	}
	reports, err := gate.CompileContext(ctx, m, b, gate.Options{Targets: []string{"go"}, Check: true})
	if err != nil {
		return err
	}
	if len(reports) != 1 || !reports[0].OK() || len(reports[0].Missing) != 0 {
		return errors.New("generated Go package has drifted")
	}
	dir, err := os.MkdirTemp("", "boundaries-replay-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	data, err := json.Marshal(cases)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "replay.json"), data, 0600); err != nil {
		return err
	}
	tmp := *m
	tmp.IR.Conformance = dir
	res, _, err := conformance.RunContext(ctx, &tmp, "go")
	if err != nil {
		return err
	}
	if !res.OK() || res.Skipped != 0 || res.Passed != len(cases) {
		return fmt.Errorf("generated Go matched %d of %d fixtures", res.Passed, len(cases))
	}
	return nil
}
