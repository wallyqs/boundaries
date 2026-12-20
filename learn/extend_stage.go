package learn

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// A project driver needs the same modules, compiler rules, and shared
// extensions as a normal shell build, even for a fixture-only change.
// Projects without a driver can verify against just the IR and packages.
func probeProject(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin) (*manifest.Manifest, error) {
	if m.Synthesis != nil && m.Synthesis.Driver != nil {
		s, err := stageSynthesis(ctx, m, pin)
		if err != nil {
			return nil, err
		}
		return s.project, nil
	}
	dir, err := os.MkdirTemp("", "boundaries-extend-")
	if err != nil {
		return nil, err
	}
	stage := *m
	stage.SetRoot(dir)
	stage.Oracle.Path = m.Path(m.Oracle.Path)
	dirs := []string{filepath.Dir(m.IR.Root)}
	for _, name := range m.TargetNames() {
		dirs = append(dirs, m.Targets[name].Package)
	}
	for _, path := range dirs {
		if path == "." || !filepath.IsLocal(path) || filepath.Clean(path) != path {
			os.RemoveAll(dir)
			return nil, fmt.Errorf("probe extensions need project-local IR and package directories, got %q", path)
		}
		if err := oracle.CopySnapshot(m.Path(path), stage.Path(path)); err != nil {
			os.RemoveAll(dir)
			return nil, err
		}
	}
	return &stage, nil
}

// A fresh compiler check identifies the only generated files a repair
// may install. Driver sources, rules and once-files are never installed.
func stageProbeExtension(m, stage *manifest.Manifest, x *probeExtension, run *WorkRun) (map[string]adapterFile, error) {
	b, _, err := gate.LoadIR(m, false)
	if err != nil {
		return nil, err
	}
	f := b.Funcs[FuncNameFor(x.symbol.ID)]
	if f == nil || !slices.Contains(b.Root.Decls, ir.Decl(f)) || !f.Public() || f.Oracle() != x.symbol.Source+":"+x.symbol.ID {
		return nil, fmt.Errorf("expected %s to be a public binding in the root module", x.symbol.ID)
	}
	if run != nil && !run.haveBaseline {
		fixtures, err := conformance.LoadDir(m.Path(m.IR.Conformance))
		if err != nil {
			return nil, err
		}
		run.baseline(len(b.PublicFuncs()), len(fixtures))
	}
	reports, err := gate.Compile(m, b, gate.Options{Check: true})
	if err != nil {
		return nil, err
	}
	files := []string{m.IR.Root, x.path}
	for _, report := range reports {
		if !report.OK() || len(report.Missing) != 0 {
			return nil, fmt.Errorf("resolve package drift on %s before extending a binding", report.Target)
		}
		dir := m.Targets[report.Target].Package
		for _, name := range report.Unchanged {
			files = append(files, filepath.Join(dir, name))
		}
	}
	base := map[string]adapterFile{}
	for _, name := range files {
		if !filepath.IsLocal(name) || filepath.Clean(name) != name {
			return nil, fmt.Errorf("expected a project-local file, got %q", name)
		}
		file, err := readProjectFile(m.Path(name), false)
		if err != nil {
			return nil, err
		}
		copy, err := os.ReadFile(stage.Path(name))
		if err != nil || !bytes.Equal(file.data, copy) {
			return nil, fmt.Errorf("could not stage unchanged %s", name)
		}
		base[name] = file
	}
	if !bytes.Equal(base[x.path].data, x.original) {
		return nil, fmt.Errorf("probe fixtures changed during preflight")
	}
	return base, nil
}

func (x *probeExtension) run(ctx context.Context, m *manifest.Manifest, opts Options, pin *oracle.Pin) error {
	name := FuncNameFor(x.symbol.ID)
	opts.reportStep("measure", x.symbol.ID, 0, 0, "Checking %d new inputs and replaying %d previous inputs for %s", x.added(), len(x.cases), x.symbol.ID)
	if err := checkOraclePin(m, pin); err != nil {
		return err
	}
	cases, err := x.measure(ctx, m)
	if err != nil {
		return err
	}
	stage, err := probeProject(ctx, m, pin)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage.Root())
	base, err := stageProbeExtension(m, stage, x, opts.workRun)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(cases, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(stage.Path(x.path), append(data, '\n'), 0600); err != nil {
		return err
	}
	opts.reportStep("verify", x.symbol.ID, 0, 0, "Replaying the expanded oracle cases against @%s in a temporary project", name)
	report, err := gate.VerifyContext(ctx, stage, gate.VerifyOptions{RequireToolchains: true})
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !report.OK() {
		failures, err := x.counterexamples(report)
		if err != nil {
			return err
		}
		opts.reportStep("repair", x.symbol.ID, 0, 0, "The oracle disagrees with @%s on new inputs. Repairing its body in isolation", name)
		if err := x.repair(ctx, m, stage, opts, cases, failures); err != nil {
			return err
		}
		opts.reportStep("verify", x.symbol.ID, 0, 0, "Checking the repaired binding against the full project gate")
		report, err = gate.VerifyContext(ctx, stage, gate.VerifyOptions{RequireToolchains: true})
		if err != nil {
			return err
		}
		if !report.OK() {
			return fmt.Errorf("repair did not pass verification: %s", report.Render())
		}
	}
	changes := map[string][]byte{}
	for path, old := range base {
		file, err := readProjectFile(stage.Path(path), false)
		if err != nil {
			return err
		}
		if !bytes.Equal(file.data, old.data) {
			changes[path] = file.data
		}
	}
	if !bytes.Equal(changes[x.path], append(data, '\n')) {
		return fmt.Errorf("the measured fixtures changed during validation")
	}
	if err := checkOraclePin(m, pin); err != nil {
		return err
	}
	root, err := filepath.EvalSymlinks(m.Root())
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := installProjectFiles(root, base, changes, false); err != nil {
		return err
	}
	opts.reportStep("verify", x.symbol.ID, 0, 0, "Verified %d additional cases for @%s", x.added(), name)
	return recordMilestone(m, opts, &gate.ExtractionProgress{
		OracleDigest: pin.Digest, Milestone: opts.discoveryMilestone, Verified: true,
		Selected: []string{x.symbol.ID}, Completed: []string{x.symbol.ID}, ExtendedTo: len(cases),
	}, nil)
}

// Only a counterexample to this specific function justifies a model call.
// A toolchain error or unrelated failure leaves the binding alone.
func (x *probeExtension) counterexamples(report *gate.VerifyReport) ([]string, error) {
	name := FuncNameFor(x.symbol.ID)
	var failures []string
	for _, step := range report.Steps {
		if !step.Failed() {
			continue
		}
		before := len(failures)
		for _, line := range step.Lines {
			if strings.Contains(line, "("+name+")") || strings.Contains(line, name+"#") {
				failures = append(failures, redactTraceText(line))
			}
		}
		if !strings.HasPrefix(step.Name, "conformance ") || before == len(failures) {
			return nil, fmt.Errorf("cannot extend %s: %s: %s", x.symbol.ID, step.Name, strings.Join(step.Lines, " "))
		}
	}
	return failures, nil
}

func (x *probeExtension) repair(ctx context.Context, m, stage *manifest.Manifest, opts Options, cases []conformance.Case, failures []string) error {
	b, _, err := gate.LoadIR(stage, false)
	if err != nil {
		return err
	}
	source, ref := oracleSource(m, x.symbol.Source, x.symbol.Line, x.symbol.ID)
	name := FuncNameFor(x.symbol.ID)
	task := &Task{SymbolID: x.symbol.ID, FuncName: name, Signature: x.symbol.Signature, Source: source, SourceRef: ref,
		repair: b.Funcs[name], transcriptRoot: m.Root(), counterexamples: failures}
	for i := range cases {
		task.Cases = append(task.Cases, &cases[i])
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 4
	}
	if opts.Model == "" {
		opts.Model = DefaultModel
	}
	rules := opts.IRInstructions
	if rules == "" {
		rules = transcriptionRules
	}
	result, err := runTask(ctx, stage, opts, taskInstructions(stage, b, rules, task, opts), task)
	if err != nil {
		return err
	}
	if !result.OK {
		return fmt.Errorf("repair @%s: %s", name, result.Reason)
	}
	return nil
}
