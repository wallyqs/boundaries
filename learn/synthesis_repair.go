package learn

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// A positional Python API maps all arguments directly to one probe.
// CLI repair additionally requires an instrumented call from the driver.
func (q *synthesisQueue) repairsDecisions() bool {
	return q != nil && (q.m.Synthesis.Python || q.m.GoShell() != nil) && q.st.Phase == "all" && !q.steer.PauseBeforeRepair && synthesisModel(q.opts)
}

func canRepairDecision(opts Options, program *synthesis.Catalog, f *synthesis.Failure) bool {
	q := opts.synthesisQueue
	if !q.repairsDecisions() || f.HeldOut || f.Stage != "ir" || !slices.Contains(q.st.Scope, f.Operation) {
		return false
	}
	if program.Engine == synthesis.PythonEngine {
		return f.CaseID == "development"
	}
	return program.Surface == "cli" && program.Target == "go" && f.Trace != nil && q.m.GoShell() != nil
}

func tracedDecision(r *synthesis.Route, trace *synthesis.DecisionTrace) (synthesis.Decision, [][]json.RawMessage, error) {
	var decision synthesis.Decision
	if trace == nil || trace.Function == "" || len(trace.Calls) == 0 || len(trace.Calls) > 16 {
		return decision, nil, fmt.Errorf("missing or unbounded development trace for %s", r.ID)
	}
	for _, d := range r.Decisions {
		if d.Function != trace.Function {
			continue
		}
		if decision.Function != "" || d.Throws || len(d.Types) == 0 || d.Symbol == "" {
			return decision, nil, fmt.Errorf("ambiguous or unsupported decision %s", trace.Function)
		}
		decision = d
	}
	if decision.Function == "" {
		return decision, nil, fmt.Errorf("%s does not invoke %s", r.ID, trace.Function)
	}
	var inputs [][]json.RawMessage
	results := map[string]string{}
	for _, call := range trace.Calls {
		if len(call.Args) != len(decision.Types) || !synthesis.ValidValue(decision.Returns, call.Result) {
			return decision, nil, fmt.Errorf("invalid trace for %s", trace.Function)
		}
		for i, typ := range decision.Types {
			if !synthesis.ValidValue(typ, call.Args[i]) {
				return decision, nil, fmt.Errorf("trace argument %d needs %s", i+1, typ)
			}
		}
		key, err := canonicalJSON(call.Args)
		if err != nil {
			return decision, nil, err
		}
		result, err := canonicalJSON(call.Result)
		if err != nil {
			return decision, nil, err
		}
		if old, ok := results[key]; ok && old != result {
			return decision, nil, fmt.Errorf("inconsistent traced returns from %s", trace.Function)
		}
		results[key] = result
		inputs = append(inputs, call.Args)
	}
	return decision, inputs, nil
}

// Use the checked development inputs, never the rejected comparison's
// answers or independent rows. The new fixtures, IR, API and evidence
// remain private until the rebuilt artifact passes the complete suite.
func repairDecision(ctx context.Context, stage *synthesisStage, opts Options, program *synthesis.Catalog, examples synthesis.Examples, rejection *synthesis.Failure) ([]string, error) {
	if err := opts.checkPublication(); err != nil {
		return nil, err
	}
	m := stage.project
	id := rejection.Operation
	r := program.Lookup(id)
	if r == nil || rejection.HeldOut {
		return nil, fmt.Errorf("no direct probe mapping for %s", id)
	}
	inputs := examples[id]
	var d synthesis.Decision
	if program.Surface == "cli" {
		var err error
		d, inputs, err = tracedDecision(r, rejection.Trace)
		if err != nil {
			return nil, err
		}
		opts.report("trace", "Reproduced %s on %s and observed %d call(s) to %s", id, rejection.CaseID, len(inputs), d.Function)
	} else if len(r.Decisions) == 1 && r.Profile == synthesis.PythonEngine && len(inputs) > 0 {
		d = r.Decisions[0]
	} else {
		return nil, fmt.Errorf("no direct probe mapping for %s", id)
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil {
		return nil, err
	}
	pos := slices.IndexFunc(c.Symbols, func(s *contract.Symbol) bool { return s.ID == d.Symbol })
	if pos < 0 || d.Function != "@"+FuncNameFor(d.Symbol) {
		return nil, fmt.Errorf("missing verified binding for %s", id)
	}
	x := probeExtension{symbol: c.Symbols[pos], path: filepath.Join(m.IR.Conformance, oracle.ProbeFixturesPrefix+FuncNameFor(d.Symbol)+".json")}
	data, err := os.ReadFile(m.Path(x.path))
	if err != nil {
		return nil, err
	}
	if err := synthesis.StrictJSON(data, &x.cases); err != nil || len(x.cases) == 0 {
		return nil, fmt.Errorf("invalid baseline fixtures for %s", id)
	}
	var rows [][]json.RawMessage
	for _, test := range x.cases {
		rows = append(rows, test.Args)
	}
	for _, row := range inputs {
		if len(row) != len(d.Types) {
			return nil, fmt.Errorf("invalid development input for %s", id)
		}
		for i, typ := range d.Types {
			if !synthesis.ValidValue(typ, row[i]) {
				return nil, fmt.Errorf("development argument %d needs %s", i+1, typ)
			}
		}
	}
	if !x.expand(uniqueRows(slices.Concat(rows, inputs), nil)) {
		return nil, fmt.Errorf("no eligible new development inputs for %s", id)
	}
	opts.report("measure", "Rechecking %s against %d old and %d new development inputs", d.Function, len(x.cases), x.added())
	cases, err := x.measure(ctx, m)
	if err != nil {
		return nil, err
	}
	again, err := x.measure(ctx, m)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(cases, again) {
		return nil, fmt.Errorf("unstable probe results for %s", id)
	}
	if program.Surface == "cli" {
		// A differing CLI transcript does not license editing the IR.
		// Require a newly measured row where the pinned probe disagrees
		// with the traced return, then reproduce it by direct conformance.
		diverged := false
		for _, c := range cases[len(x.cases):] {
			if c.ExpectedError != nil || !synthesis.ValidValue(d.Returns, c.Expected) {
				return nil, fmt.Errorf("unsupported probe result for %s", d.Function)
			}
			args, _ := canonicalJSON(c.Args)
			expect, _ := canonicalJSON(c.Expected)
			for _, call := range rejection.Trace.Calls {
				input, _ := canonicalJSON(call.Args)
				got, _ := canonicalJSON(call.Result)
				if input == args && expect != got {
					diverged = true
				}
			}
		}
		if !diverged {
			return nil, fmt.Errorf("pinned probe agrees with %s, check the generated shell", d.Function)
		}
	}
	if err := synthesisJSON(m, x.path, cases); err != nil {
		return nil, err
	}
	report, err := gate.VerifyContext(ctx, m, gate.VerifyOptions{RequireToolchains: true})
	if err != nil {
		return nil, err
	}
	failures, err := x.counterexamples(report)
	if err != nil {
		return nil, err
	}
	if len(failures) == 0 {
		return nil, fmt.Errorf("direct replay passed for %s, check the runtime mapping", d.Function)
	}
	if err := opts.checkPublication(); err != nil {
		return nil, err
	}
	q := opts.synthesisQueue
	parent := q.st.Active
	name := id
	if program.Surface == "cli" {
		name = d.Symbol
	}
	q.st.Active = "ir/" + name
	defer func() { q.st.Active = parent }()
	if t := q.st.Tasks[q.st.Active]; t != nil {
		t.Attempts++
		t.Updated = time.Now().UTC()
	}
	if err := q.st.save(q.m); err != nil {
		return nil, err
	}
	opts.report("repair", "Repairing %s from independently remeasured development cases", d.Function)
	opts.Targets = m.TargetNames()
	if err := x.repair(ctx, stage.live, m, opts, cases, failures); err != nil {
		return nil, err
	}
	files, err := stage.packageFiles(ctx)
	if err != nil {
		return nil, err
	}
	if err := verifySynthesis(ctx, m); err != nil {
		return nil, err
	}
	return append(files, x.path, m.IR.Root), nil
}
