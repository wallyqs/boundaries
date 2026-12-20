package gate

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/provenance"
)

// Step is one gate step's outcome.
type Step struct {
	Name    string
	OK      bool
	Skipped bool
	Warning bool
	Lines   []string
}

// Failed takes precedence over warnings. A single step can find both an
// invalid ledger entry and a non-fatal change to the IR balance.
func (s *Step) Failed() bool { return !s.OK && !s.Skipped }

// VerifyReport is the whole gate.
type VerifyReport struct {
	Steps []*Step
}

// OK reports whether every non-skipped step passed.
func (r *VerifyReport) OK() bool {
	for _, s := range r.Steps {
		if s.Failed() {
			return false
		}
	}
	return true
}

func (r *VerifyReport) step(name string) *Step {
	s := &Step{Name: name, OK: true}
	r.Steps = append(r.Steps, s)
	return s
}

func (s *Step) fail(format string, args ...any) {
	s.OK = false
	s.Lines = append(s.Lines, fmt.Sprintf(format, args...))
}

func (s *Step) note(format string, args ...any) {
	s.Lines = append(s.Lines, fmt.Sprintf(format, args...))
}

// VerifyOptions configure the gate.
type VerifyOptions struct {
	Targets []string
	// RequireToolchains fails a target whose toolchain is missing instead of
	// skipping it, which is what CI should do.
	RequireToolchains bool
	// SkipConformance leaves the runners out (structure only).
	SkipConformance bool
	// Binary runs the installed application. Private compilation stages
	// compare their own candidate only after the package gate succeeds.
	Binary     bool
	BinaryOnly bool
	AllHelp    bool
	Artifact   string
}

// Verify is the product gate: the IR checks, every public function has
// fixtures, the checked-in packages match a fresh compile, every package's
// provenance audits clean, every target replays every fixture, and the
// contract and oracle pin are consistent. Each claim is reported on its own.
func Verify(m *manifest.Manifest, opts VerifyOptions) (*VerifyReport, error) {
	return VerifyContext(context.Background(), m, opts)
}

// VerifyContext also stops delegated compilers and package runners when
// the worker cancels a staged verification.
func VerifyContext(ctx context.Context, m *manifest.Manifest, opts VerifyOptions) (*VerifyReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	report := &VerifyReport{}
	if opts.BinaryOnly {
		return report, report.application(ctx, m, opts)
	}
	targets := opts.Targets
	if len(targets) == 0 {
		targets = m.TargetNames()
	}

	// 1. IR
	irStep := report.step("ir check")
	b, diags, err := LoadIR(m, true)
	for _, d := range diags {
		if d.Severity == "error" {
			irStep.fail("%s", d)
		} else {
			irStep.note("%s", d)
		}
	}
	if err != nil {
		if len(diags) == 0 {
			irStep.fail("%v", err)
		}
		return report, nil
	}
	irStep.note("%d function(s), %d record(s), %d host(s) in %d module(s)", len(b.FuncList()), len(b.RecordList()), len(b.HostList()), len(b.Modules))

	// 2. fixtures
	fxStep := report.step("fixtures")
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		fxStep.fail("%v", err)
	} else {
		problems, coverage := conformance.Validate(cases, b)
		for _, p := range problems {
			fxStep.fail("%s", p)
		}
		var uncovered []string
		for name, n := range coverage {
			if n == 0 {
				uncovered = append(uncovered, "@"+name)
			}
		}
		sort.Strings(uncovered)
		if len(uncovered) > 0 {
			fxStep.fail("public function(s) with no fixture: %s (a function the oracle was never measured on cannot claim parity)", strings.Join(uncovered, ", "))
		}
		fxStep.note("%d case(s) for %d public function(s)", len(cases), len(coverage))
	}

	// 3. drift
	driftStep := report.step("compile --check")
	reports, err := CompileContext(ctx, m, b, Options{Targets: targets, Check: true})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		driftStep.fail("%v", err)
	} else {
		for _, r := range reports {
			for _, d := range r.Drift {
				driftStep.fail("%s: %s", r.Target, d)
			}
			for _, miss := range r.Missing {
				driftStep.fail("%s: %s has not been scaffolded; run `boundaries compile`", r.Target, miss)
			}
		}
		if driftStep.OK {
			driftStep.note("checked-in packages match a fresh compile")
		}
	}

	// 4. provenance
	if m.Compiler == nil {
		provStep := report.step("audit provenance")
		for _, t := range targets {
			r, err := provenance.AuditContext(ctx, m, b, t)
			if err != nil {
				provStep.fail("%s: %v", t, err)
				continue
			}
			for _, p := range r.Problems {
				provStep.fail("%s: %s", t, p)
			}
			if r.OK() {
				provStep.note("%s: %d symbol(s) defined once inside the generated region, %d host(s) in the shell", t, r.Symbols, r.Hosts)
				if r.Handlers > 0 {
					provStep.note("%s: %d generated handlers checked against pinned source, calls and ownership", t, r.Handlers)
				}
			}
		}
	}

	// 5. conformance
	if !opts.SkipConformance {
		for _, t := range targets {
			step := report.step("conformance " + t)
			be := backend.Backends[t]
			if be == nil {
				step.fail("no backend")
				continue
			}
			if _, err := exec.LookPath(be.Toolchain()); err != nil {
				if opts.RequireToolchains {
					step.fail("toolchain %s is not installed", be.Toolchain())
				} else {
					step.Skipped = true
					step.note("skipped: toolchain %s is not installed", be.Toolchain())
				}
				continue
			}
			res, output, err := conformance.RunContext(ctx, m, t)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				step.fail("%v", err)
				for _, line := range lastLines(output, 30) {
					step.note("%s", line)
				}
				continue
			}
			if !res.OK() {
				step.fail("%d passed, %d failed, %d error(s), %d skipped", res.Passed, res.Failed, res.Errors, res.Skipped)
				for _, line := range conformance.FailureLines(output, 20) {
					step.note("%s", line)
				}
				continue
			}
			step.note("%d passed, %d skipped (functions not compiled for this target)", res.Passed, res.Skipped)
		}
	}

	// 6. contract
	if m.Oracle.Inventory != nil {
		step := report.step("contract check")
		path := m.Path(m.Oracle.Inventory.Contract)
		if _, err := os.Stat(path); err != nil {
			step.Warning = true
			step.note("no contract at %s yet; run `boundaries contract inventory`", m.Oracle.Inventory.Contract)
		} else {
			c, err := contract.Load(path)
			if err != nil {
				step.fail("%v", err)
			} else {
				digest := ""
				if cur, err := oracle.Inspect(m); err == nil {
					digest = cur.Digest
				}
				for _, p := range c.Check(b, targets, digest) {
					step.fail("%s", p)
				}
				if step.OK {
					summary := c.Summary()
					for _, t := range targets {
						s := summary[t]
						step.note("%s: %d implemented, %d unsupported, %d planned", t, s[contract.Implemented], s[contract.Unsupported], s[contract.Planned])
					}
				}
			}
		}
	}

	// 7. ownership ledger and IR/shell balance
	ownershipStep(report, m, b, targets)

	// 8. oracle pin
	step := report.step("oracle pin")
	pinned, err := oracle.ReadPin(m)
	switch {
	case err != nil:
		step.fail("%v", err)
	case pinned == nil:
		step.Warning = true
		step.note("no pin at %s; run `boundaries oracle measure` or `boundaries oracle pin`", m.Oracle.Pin)
	default:
		cur, err := oracle.Inspect(m)
		if err != nil {
			step.Warning = true
			step.note("checkout not present; pin says %s at %s (digest %s)", pinned.Name, shortCommit(pinned.Commit), pinned.Digest[:12])
			break
		}
		drift := oracle.Drift(cur, pinned)
		for _, d := range drift {
			step.Warning = true
			step.note("%s", d)
		}
		if len(drift) == 0 {
			step.note("checkout matches the pin (%s, digest %s)", shortCommit(pinned.Commit), pinned.Digest[:12])
		}
	}
	if opts.Binary {
		return report, report.application(ctx, m, opts)
	}
	return report, nil
}

// CompareBinary refuses to run a changed checkout, even if the package
// gate could otherwise proceed using the checked-in fixtures.
func CompareBinary(ctx context.Context, m *manifest.Manifest, artifact string) (*synthesis.Suite, error) {
	return compareApplication(ctx, m, artifact, false)
}

func compareApplication(ctx context.Context, m *manifest.Manifest, artifact string, allHelp bool) (*synthesis.Suite, error) {
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	check := func() error {
		now, err := oracle.Inspect(m)
		if err != nil {
			return err
		}
		if drift := oracle.Drift(now, pin); len(drift) > 0 {
			return fmt.Errorf("cannot run binary checks: %s", strings.Join(drift, ", "))
		}
		return nil
	}
	if err := check(); err != nil {
		return nil, err
	}
	var extra []manifest.BinaryCase
	if allHelp {
		cat, err := synthesis.ReadCatalog(m.Path(synthesis.CatalogPath))
		if err != nil {
			return nil, fmt.Errorf("read the CLI inventory for --all-help: %w", err)
		}
		if err := cat.Validate(pin.Digest); err != nil {
			return nil, err
		}
		extra, err = synthesis.CommandHelpCases(cat)
		if err != nil {
			return nil, err
		}
	}
	suite, err := synthesis.CompareBinary(ctx, m, artifact, extra)
	if err != nil {
		return nil, err
	}
	return suite, check()
}

func (r *VerifyReport) application(ctx context.Context, m *manifest.Manifest, opts VerifyOptions) error {
	step := r.step("application entry point")
	suite, err := compareApplication(ctx, m, opts.Artifact, opts.AllHelp)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		step.fail("%v", err)
		return nil
	}
	n := 0
	for _, c := range suite.Cases {
		if c.Problem != "" {
			step.fail("%s %s — %s", c.ID, c.Scenario, c.Problem)
			n++
		}
	}
	step.note("%s matched the pinned executable in %d/%d cases (stdout, stderr, exit status)", suite.Artifact, len(suite.Cases)-n, len(suite.Cases))
	if opts.AllHelp {
		step.note("Included --help on %d canonical command paths. These checks do not count as command implementations.", len(suite.Cases)-len(synthesis.BinaryCases(m.Synthesis.Binary)))
	}
	if n > 0 {
		step.note("Run boundaries work --phase shell --focus application to rebuild the entry point")
	}
	return nil
}

func shortCommit(s string) string {
	if s == "" {
		return "no commit"
	}
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func lastLines(s string, n int) []string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// Render formats a verify report.
func (r *VerifyReport) Render() string {
	var sb strings.Builder
	for _, s := range r.Steps {
		mark := "ok  "
		switch {
		case s.Skipped:
			mark = "skip"
		case s.Warning && s.OK:
			mark = "warn"
		case !s.OK:
			mark = "FAIL"
		}
		fmt.Fprintf(&sb, "%s  %s\n", mark, s.Name)
		for _, line := range s.Lines {
			for i, l := range strings.Split(line, "\n") {
				if i == 0 {
					fmt.Fprintf(&sb, "      %s\n", l)
				} else {
					fmt.Fprintf(&sb, "        %s\n", l)
				}
			}
		}
	}
	if r.OK() {
		sb.WriteString("\nverify: ok\n")
	} else {
		sb.WriteString("\nverify: FAILED\n")
	}
	return sb.String()
}

// Unused import guard.
var _ = ir.HasErrors
