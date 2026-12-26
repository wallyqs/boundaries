package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// ExecutableState is an additional product milestone, independent of
// library function counts and ordinary command-driver acceptance receipts.
type ExecutableState struct {
	Version        int                  `json:"version"`
	Digest         string               `json:"oracle_digest"`
	Status         string               `json:"status"`
	Detail         string               `json:"detail"`
	Profile        synthesis.CLIProfile `json:"profile"`
	Runners        []ExecutableRunner   `json:"runners"`
	Checks         []synthesis.CLICheck `json:"checks"`
	Inputs         string               `json:"inputs_sha256,omitempty"`
	OracleSHA      string               `json:"reference_sha256,omitempty"`
	ProgramSHA     string               `json:"program_sha256,omitempty"`
	OptionFailures map[string]string    `json:"option_failures,omitempty"`
}

// ExecutableRunner identifies a single language's accepted source and
// standalone artifact. The paths are derived from the manifest.
type ExecutableRunner struct {
	Target   string `json:"target"`
	Artifact string `json:"artifact"`
	SHA      string `json:"artifact_sha256,omitempty"`
	MainSHA  string `json:"main_sha256,omitempty"`
	CoreSHA  string `json:"core_sha256,omitempty"`
}

func (s *ExecutableState) Artifacts() string {
	var paths []string
	for _, runner := range s.Runners {
		paths = append(paths, runner.Artifact)
	}
	return strings.Join(paths, ", ")
}

func (st *ExecutableState) save(m *manifest.Manifest) error {
	return synthesisJSON(m, synthesis.CLIStatePath, st)
}

func readExecutableState(m *manifest.Manifest, name string) (*ExecutableState, error) {
	data, _, err := stageFile(m.Root(), name)
	if err != nil {
		return nil, err
	}
	var s ExecutableState
	invalid := fmt.Errorf("invalid executable record in %s", name)
	if json.Unmarshal(data, &s) != nil || s.Digest == "" {
		return nil, invalid
	}
	if s.Version == 1 {
		// Keep ownership of Go artifacts published by the first driver.
		// The expanded scope still requires a fresh approval and replay.
		var legacy ExecutableRunner
		if json.Unmarshal(data, &legacy) != nil {
			return nil, invalid
		}
		legacy.Target = "go"
		s.Runners = []ExecutableRunner{legacy}
	} else if s.Version != 2 {
		return nil, invalid
	}
	if len(s.Runners) == 0 || len(s.Runners) > len(manifest.KnownTargets) || len(s.Checks) > len(s.Runners)*synthesis.MaxCLIChecks() {
		return nil, invalid
	}
	for i, r := range s.Runners {
		if !manifest.KnownTarget(r.Target) || i > 0 && r.Target <= s.Runners[i-1].Target || r.Artifact != synthesis.CLIArtifact(m, r.Target) {
			return nil, invalid
		}
	}
	return &s, nil
}

// A change in the measured request implementation must trigger another
// comparison, even when the installed binary itself is untouched.
func executableInputs(m *manifest.Manifest, pin *oracle.Pin, p synthesis.CLIProfile) (string, error) {
	_, scope := executableScope(p)(m, pin)
	if scope == "" {
		return "", fmt.Errorf("invalid executable measurement scope")
	}
	hashes := []string{scope}
	root := filepath.Dir(m.IR.Root)
	if !filepath.IsLocal(root) || root == "." {
		return "", fmt.Errorf("expected a project IR directory")
	}
	err := filepath.WalkDir(m.Path(root), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".bir") && !(p.Request != "" && strings.HasPrefix(path, m.Path(m.IR.Conformance)+string(os.PathSeparator)) && strings.HasSuffix(path, ".json")) {
			return nil
		}
		h, err := synthesis.HashFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(m.Root(), path)
		hashes = append(hashes, rel, h)
		return nil
	})
	if err != nil {
		return "", err
	}
	if p.Request != "" && m.Oracle.Inventory != nil {
		h, err := synthesis.HashFile(m.Path(m.Oracle.Inventory.Contract))
		if err != nil {
			return "", err
		}
		hashes = append(hashes, h)
	}
	return synthesisHash(hashes), nil
}

func (s *ExecutableState) current(m *manifest.Manifest, pin *oracle.Pin) error {
	if s.Version == 1 {
		return fmt.Errorf("the Go-only receipt predates per-target verification")
	}
	if pin == nil || s.Digest != pin.Digest || s.Status != "verified" || s.Version != 2 {
		return fmt.Errorf("no accepted executable for this pin")
	}
	inputs, err := executableInputs(m, pin, s.Profile)
	if err != nil {
		return err
	}
	if inputs != s.Inputs {
		return fmt.Errorf("executable inputs changed")
	}
	if err := s.hashFiles(m, true); err != nil {
		return err
	}
	p, err := synthesis.ReadCLIProgram(m)
	if err != nil {
		return err
	}
	if !p.Profile.Equal(s.Profile) || p.Digest != pin.Digest || !slices.Equal(p.Targets, m.TargetNames()) {
		return fmt.Errorf("executable profile changed")
	}
	checks := runnerChecks(p)
	if len(checks) != len(s.Checks) {
		return fmt.Errorf("incomplete executable receipt")
	}
	for i, c := range checks {
		if s.Checks[i].Runner != c.Runner || s.Checks[i].Name != c.Name || s.Checks[i].Option != c.Option || !s.Checks[i].Passed() {
			return fmt.Errorf("missing executable evidence for %s", c.Label())
		}
	}
	return nil
}

// hashFiles records the build outputs once, then independently rechecks
// them before publication, on status reads and on verification.
func (s *ExecutableState) hashFiles(m *manifest.Manifest, verify bool) error {
	check := func(name string, expected *string) error {
		path, _, err := stagePath(m.Root(), name)
		if err != nil {
			return err
		}
		hash, err := synthesis.HashFile(path)
		if err != nil {
			return err
		}
		if verify {
			if *expected != hash {
				return fmt.Errorf("%s is missing or has changed", name)
			}
		} else {
			*expected = hash
		}
		return nil
	}
	if err := check(synthesis.CLIProgramPath, &s.ProgramSHA); err != nil {
		return err
	}
	names := m.TargetNames()
	if len(s.Runners) != len(names) {
		return fmt.Errorf("executable target set changed")
	}
	var bundle *ir.Bundle
	for i, target := range names {
		r := &s.Runners[i]
		if r.Target != target || r.Artifact != synthesis.CLIArtifact(m, target) {
			return fmt.Errorf("missing %s executable", target)
		}
		if _, mode, err := stagePath(m.Root(), r.Artifact); err != nil || mode&0111 == 0 {
			return fmt.Errorf("missing executable permission on %s", r.Artifact)
		}
		if err := check(r.Artifact, &r.SHA); err != nil {
			return err
		}
		if err := check(synthesis.CLIMainPath(m, target), &r.MainSHA); err != nil {
			return err
		}
		if s.Profile.RequestFor(target) != "" {
			t := m.Targets[target]
			if bundle == nil {
				var err error
				bundle, err = ir.LoadBundle(m.Path(m.IR.Root))
				if err != nil {
					return err
				}
			}
			core := backend.Backends[target].GeneratedCore(bundle, backend.Options{Target: backend.Target{Name: target, Ident: t.Ident, Module: t.Module, Package: t.Package}})
			if err := check(filepath.Join(t.Package, core), &r.CoreSHA); err != nil {
				return err
			}
		}
	}
	return nil
}

func runnerChecks(p *synthesis.CLIProgram) []synthesis.CLICheck {
	var checks []synthesis.CLICheck
	for _, target := range p.Targets {
		for _, c := range p.ForTarget(target).Checks() {
			c.Runner = target
			checks = append(checks, c)
		}
	}
	return checks
}

// One reference build serves every independent comparison. Never share
// observations, fixture results or a successful check across targets.
func compareRunners(ctx context.Context, dir, ref string, m *manifest.Manifest, p *synthesis.CLIProgram, progress func(synthesis.CLICheck)) error {
	var problems []error
	for _, target := range p.Targets {
		if err := ctx.Err(); err != nil {
			return err
		}
		artifact := synthesis.CLIArtifact(m, target)
		err := synthesis.CheckCLI(ctx, dir, ref, m.Path(artifact), p.ForTarget(target), func(c synthesis.CLICheck) {
			c.Runner = target
			progress(c)
		})
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", target, err))
		}
	}
	return errors.Join(problems...)
}

func ReadExecutable(m *manifest.Manifest) (*ExecutableState, error) {
	if !BuiltinExecutable(m) {
		return nil, nil
	}
	s, err := readExecutableState(m, synthesis.CLIStatePath)
	if os.IsNotExist(err) || err == nil && s.Status == "verified" {
		s, err = readExecutableState(m, synthesis.CLIReceiptPath)
	}
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin == nil || pin.Digest != s.Digest {
		return nil, nil
	}
	if s.Status == "verified" {
		if err := s.current(m, pin); err != nil {
			s.Status, s.Detail = "stale", err.Error()+". Use /executable build to recheck."
		}
	}
	return s, nil
}

func (s *ExecutableState) Milestone() gate.MilestoneStatus {
	row := gate.MilestoneStatus{ID: "executable", Title: fmt.Sprintf("Executable · %d runners", len(s.Runners)), State: s.Status}
	if len(s.Runners) == 1 {
		row.Title = "Executable · " + s.Runners[0].Artifact
	}
	for _, check := range s.Checks {
		row.Checks = append(row.Checks, gate.MilestoneCheckStatus{Name: check.Label(), Recorded: s.Status != "stale" && check.Passed(), Reason: check.Problem, Evidence: synthesis.CLIReceiptPath})
	}
	for _, runner := range s.Runners {
		row.Checks = append(row.Checks, gate.MilestoneCheckStatus{Name: "Publish " + runner.Artifact, Recorded: s.Status == "verified", Reason: s.Detail, Evidence: synthesis.CLIReceiptPath})
	}
	return row
}

// CheckCounts separates accepted checks from those that still need
// measurement. An empty target reports the total for all runners.
func (s *ExecutableState) CheckCounts(target string) (passed, total int) {
	for _, c := range s.Checks {
		if target != "" && c.Runner != target && !(s.Version == 1 && target == "go") {
			continue
		}
		total++
		if s.Status != "stale" && c.Passed() {
			passed++
		}
	}
	return passed, total
}

func (s *ExecutableState) Render() string {
	var out strings.Builder
	passed, total := s.CheckCounts("")
	fmt.Fprintf(&out, "Executable · %s · %d/%d checks\n", s.Status, passed, total)
	for _, runner := range s.Runners {
		passed, total := s.CheckCounts(runner.Target)
		fmt.Fprintf(&out, "  %d/%d  %s\n", passed, total, runner.Artifact)
	}
	options := slices.ContainsFunc(s.Checks, func(c synthesis.CLICheck) bool { return c.Option != "" })
	if options {
		fmt.Fprintln(&out, "  Inspect options with status --commands or individual checks with status --milestones --json.")
	}
	for _, c := range s.Checks {
		if options && c.Problem == "" {
			continue
		}
		label := "pending"
		if s.Status == "stale" {
			label = "stale"
		} else if c.Passed() {
			label = "passed"
		} else if c.Problem != "" {
			label = "failed"
		}
		fmt.Fprintf(&out, "  %s  %s\n", label, c.Label())
	}
	fmt.Fprintln(&out, s.Detail)
	return out.String()
}

func proposedExecutable(m *manifest.Manifest, pin *oracle.Pin, profile synthesis.CLIProfile) (*ExecutableState, error) {
	p := synthesis.CLIProgram{Profile: profile, Targets: m.TargetNames()}
	options, err := synthesis.RequestOptionCandidates(m, profile.Request, pin.Digest)
	if err != nil {
		return nil, err
	}
	p.RequestOptions = options
	s := &ExecutableState{Version: 2, Digest: pin.Digest, Status: "proposed", Profile: profile, Checks: runnerChecks(&p),
		Detail: "Use /executable build in code to review and test these command runners."}
	for _, target := range p.Targets {
		s.Runners = append(s.Runners, ExecutableRunner{Target: target, Artifact: synthesis.CLIArtifact(m, target)})
	}
	return s, nil
}

func runExecutable(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin, opts Options, profiles []synthesis.CLIProfile) (err error) {
	opts.discoveryMilestone = "executable"
	if len(profiles) == 0 {
		return fmt.Errorf("no supported command entry point. Look for a Go main or C main with a CMake target or extractor build")
	}
	st, err := proposedExecutable(m, pin, profiles[0])
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			st.Status = "blocked"
			if ctx.Err() != nil || errors.Is(err, ErrMeasurementDeclined) {
				st.Status = "paused"
			}
			st.Detail = clipTraceText(redactTraceText(err.Error()), 512)
			opts.report(st.Status, "Executable %s. %s", st.Artifacts(), st.Detail)
			err = errors.Join(err, st.save(m))
		}
	}()
	st.Status, st.Detail = "planning", "Selecting an entry point, builder and measured bindings."
	if err = st.save(m); err != nil {
		return err
	}
	opts.report("executable", "Selecting an executable profile for %s", st.Artifacts())
	p, err := chooseExecutable(ctx, opts, profiles)
	if err != nil {
		return err
	}
	if !st.Profile.Equal(p) {
		selected, err := proposedExecutable(m, pin, p)
		if err != nil {
			return err
		}
		st = selected
	}
	st.Inputs, err = executableInputs(m, pin, p)
	if err != nil {
		return err
	}
	scope := executableScope(p)
	st.Status, st.Detail = "approval", "Waiting for measurement approval in code."
	if err = st.save(m); err != nil {
		return err
	}
	ok, err := approveMeasurementScope(ctx, m, pin, opts, nil, cliApprovalPath, scope)
	if err != nil {
		return err
	}
	if !ok {
		return ErrMeasurementDeclined
	}
	opts.report("executable", "Staging %s:%d and %s", p.Entry.Source, p.Entry.Line, st.Artifacts())
	st.Status, st.Detail = "building", "Building the approved reference in a private checkout."
	if err = st.save(m); err != nil {
		return err
	}
	stage, err := stageSynthesis(ctx, m, pin)
	if err != nil {
		return err
	}
	defer stage.close()
	work := stage.project
	for _, runner := range st.Runners {
		if err := stage.remember(runner.Artifact); err != nil {
			return err
		}
	}
	if err := guardExecutableOutputs(stage); err != nil {
		return err
	}
	guard := func(after bool) error {
		fresh, err := manifest.Load(m.Root())
		if err != nil {
			return err
		}
		for _, project := range []*manifest.Manifest{fresh, work} {
			inputs, err := executableInputs(project, pin, p)
			if err != nil {
				return err
			}
			if inputs != st.Inputs {
				return fmt.Errorf("executable inputs changed during synthesis")
			}
		}
		if after {
			return st.current(fresh, pin)
		}
		return nil
	}
	if err = guard(false); err != nil {
		return err
	}
	reference, err := buildReference(ctx, work, p)
	if err != nil {
		return err
	}
	st.OracleSHA, err = synthesis.HashFile(reference)
	if err != nil {
		return err
	}
	opts.report("measurement", "Measuring terminal resources and the unknown-option diagnostic")
	program, err := synthesis.MeasureCLI(ctx, work.Root(), reference, pin.Digest, p)
	if err != nil {
		return err
	}
	program.Version, program.Targets = 2, m.TargetNames()
	program.RequestOptions, err = synthesis.RequestOptionCandidates(work, p.Request, pin.Digest)
	if err != nil {
		return err
	}
	files, err := st.testCandidates(ctx, stage, reference, program, opts)
	if err != nil {
		return err
	}
	if digest, e := synthesis.HashFile(reference); e != nil || digest != st.OracleSHA {
		return fmt.Errorf("oracle executable changed during comparison")
	}
	st.Status, st.Detail = "verified", fmt.Sprintf("Published %s after %d process checks.", st.Artifacts(), len(st.Checks))
	if err = st.current(work, pin); err != nil {
		return err
	}
	if err = synthesisJSON(work, synthesis.CLIReceiptPath, st); err != nil {
		return err
	}
	if err = stage.publishChecked(ctx, guard, append(files, synthesis.CLIReceiptPath)...); err != nil {
		return err
	}
	opts.report("executable", "%s", st.Detail)
	return st.save(m)
}

// A failed new option is evidence about that option, not the whole CLI.
// Drop it on every target, rebuild once and replay the complete remaining
// program. Never lose an already accepted spelling on the same pin.
func (st *ExecutableState) testCandidates(ctx context.Context, stage *synthesisStage, reference string, program *synthesis.CLIProgram, opts Options) ([]string, error) {
	old, err := readExecutableState(stage.live, synthesis.CLIReceiptPath)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var retained []string
	if old != nil && old.Digest == st.Digest {
		for _, check := range old.Checks {
			if check.Option != "" && check.Passed() {
				if !slices.Contains(program.RequestOptions, check.Option) {
					return nil, fmt.Errorf("missing previously verified option %s", check.Option)
				}
				retained = append(retained, check.Option)
			}
		}
	}
	if len(opts.optionIDs) > 0 {
		program.RequestOptions = slices.DeleteFunc(program.RequestOptions, func(id string) bool {
			return !slices.Contains(retained, id) && !slices.Contains(opts.optionIDs, id)
		})
	}
	if len(program.RequestOptions) > 0 {
		opts.report("options", "Testing %d request options and their aliases against the oracle", len(program.RequestOptions))
	}
	files, err := st.compareCandidate(ctx, stage, reference, program, opts)
	if err == nil || ctx.Err() != nil || st.Status != "checking" {
		return files, err
	}
	failures := map[string]string{}
	for _, c := range st.Checks {
		if c.Passed() {
			continue
		}
		if c.Option == "" || slices.Contains(retained, c.Option) || c.Problem == "" {
			return nil, err
		}
		if _, seen := failures[c.Option]; !seen {
			failures[c.Option] = c.Label() + " · " + c.Problem
			opts.report("blocked", "%s remains pending. %s", c.Option, failures[c.Option])
		}
	}
	if len(failures) == 0 {
		return nil, err
	}
	st.OptionFailures = failures
	program.RequestOptions = slices.DeleteFunc(program.RequestOptions, func(id string) bool { return failures[id] != "" })
	opts.report("options", "Rebuilding and rechecking without %d failed option(s)", len(failures))
	rechecked, err := st.compareCandidate(ctx, stage, reference, program, opts)
	return append(files, rechecked...), err
}

func (st *ExecutableState) compareCandidate(ctx context.Context, stage *synthesisStage, reference string, program *synthesis.CLIProgram, opts Options) ([]string, error) {
	m, work := stage.live, stage.project
	st.Checks = runnerChecks(program)
	st.Status, st.Detail = "building", "Compiling command runners and checking their IR bindings."
	if err := st.save(m); err != nil {
		return nil, err
	}
	files, err := buildStandalone(ctx, stage, program, opts)
	if err != nil {
		return nil, err
	}
	if err := st.hashFiles(work, false); err != nil {
		return nil, err
	}
	st.Status, st.Detail = "checking", "Comparing process output, exit status and applicable loopback requests."
	count := 0
	err = compareRunners(ctx, work.Root(), reference, work, program, func(check synthesis.CLICheck) {
		st.Checks[count] = check
		count++
		label := "passed"
		if !check.Passed() {
			label = "failed"
		}
		opts.reportStep("acceptance", check.Option, 0, 0, "Executable %d/%d · %s %s", count, len(st.Checks), check.Label(), label)
		_ = st.save(m)
	})
	return files, err
}

// Never assume a preexisting target is disposable. Subsequent publications
// may only replace a previously accepted, unmodified set of owned outputs.
func guardExecutableOutputs(stage *synthesisStage) error {
	m := stage.live
	old, err := readExecutableState(m, synthesis.CLIReceiptPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if old == nil {
		old = &ExecutableState{}
	}
	owned := map[string]string{synthesis.CLIProgramPath: old.ProgramSHA}
	for _, target := range m.TargetNames() {
		path, main := synthesis.CLIArtifact(m, target), synthesis.CLIMainPath(m, target)
		owned[path], owned[main] = "", ""
		for _, r := range old.Runners {
			if r.Target == target {
				owned[path], owned[main] = r.SHA, r.MainSHA
			}
		}
	}
	for path, want := range owned {
		if before, ok := stage.prior[path]; ok && fmt.Sprintf("%x", before) != want {
			return fmt.Errorf("refusing to replace an unmanaged or modified %s", path)
		}
	}
	return nil
}

// VerifyExecutable never rebuilds or replaces the installed target.
func VerifyExecutable(ctx context.Context, m *manifest.Manifest, out io.Writer) error {
	st, err := readExecutableState(m, synthesis.CLIReceiptPath)
	if err != nil {
		return err
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return err
	}
	if err = st.current(m, pin); err != nil {
		return err
	}
	if err = checkOraclePin(m, pin); err != nil {
		return err
	}
	choices, err := executableProfiles(m, pin)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(choices, st.Profile.Equal) {
		return fmt.Errorf("executable profile no longer supported")
	}
	ok, err := approveMeasurementScope(ctx, m, pin, Options{}, nil, cliApprovalPath, executableScope(st.Profile))
	if err != nil {
		return err
	}
	if !ok {
		return ErrMeasurementDeclined
	}
	stage, err := stageSynthesis(ctx, m, pin)
	if err != nil {
		return err
	}
	defer stage.close()
	if err = st.current(m, pin); err != nil {
		return err
	}
	if inputs, err := executableInputs(stage.project, pin, st.Profile); err != nil || inputs != st.Inputs {
		return fmt.Errorf("staged executable inputs changed")
	}
	ref, err := buildReference(ctx, stage.project, st.Profile)
	if err != nil {
		return err
	}
	program, err := synthesis.ReadCLIProgram(m)
	if err != nil {
		return err
	}
	if err = compareRunners(ctx, stage.project.Root(), ref, m, program, func(c synthesis.CLICheck) {
		fmt.Fprintf(out, "  %s  %s\n", map[bool]string{true: "PASS", false: "FAIL"}[c.Passed()], c.Label())
	}); err != nil {
		return err
	}
	return st.current(m, pin)
}
