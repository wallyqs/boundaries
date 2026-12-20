package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/dspi/dspy"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

var probeFunctionName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type behaviorError struct {
	symbol string
	err    error
}

func (e *behaviorError) Error() string { return e.err.Error() }
func (e *behaviorError) Unwrap() error { return e.err }

// Expand learns up to limit functions from the configured inventory. Existing
// fixtures take priority. For an unmeasured function, the model proposes
// arguments and the probe supplies the outcomes.
func Expand(ctx context.Context, m *manifest.Manifest, opts Options, limit int) (runErr error) {
	if m.Oracle.Probe == nil || m.Oracle.Inventory == nil {
		return fmt.Errorf("--extract requires oracle.probe and oracle.inventory in %s", manifest.FileName)
	}
	if limit <= 0 {
		return fmt.Errorf("extraction limit must be positive")
	}
	if opts.Model == "" {
		opts.Model = DefaultModel
	}
	if opts.Effort == "" {
		opts.Effort = "high"
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 4
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return err
	}
	if err := checkOraclePin(m, pin); err != nil {
		return err
	}
	bundle, _, err := gate.LoadIR(m, false)
	if err != nil {
		return err
	}
	fixtures, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return err
	}
	coverage := make(map[string]int)
	for _, fixture := range fixtures {
		coverage[fixture.Function]++
	}
	path := m.Path(m.Oracle.Inventory.Contract)
	targets := m.TargetNames()
	c, err := refreshedContract(m, pin)
	if err != nil {
		return err
	}

	var queue []*contract.Symbol
	names := make(map[string]string)
	for _, symbol := range c.Symbols {
		name := FuncNameFor(symbol.ID)
		if symbol.Kind != "func" && symbol.Kind != "method" {
			continue
		}
		if !probeFunctionName.MatchString(name) {
			continue
		}
		if prior, exists := names[name]; exists {
			return fmt.Errorf("oracle symbols %s and %s both map to @%s", prior, symbol.ID, name)
		}
		names[name] = symbol.ID
		if bundle.Funcs[name] == nil && plannedOnAllTargets(symbol, targets) {
			queue = append(queue, symbol)
		}
	}
	sort.Slice(queue, func(i, j int) bool {
		measuredI := coverage[FuncNameFor(queue[i].ID)] > 0
		measuredJ := coverage[FuncNameFor(queue[j].ID)] > 0
		if measuredI != measuredJ {
			return measuredI
		}
		return queue[i].ID < queue[j].ID
	})
	remaining := queue
	var plannedRows map[string][][]json.RawMessage
	if local := opts.localReplay; local != nil {
		i := slices.IndexFunc(queue, func(s *contract.Symbol) bool { return s.ID == local.symbol })
		if !opts.NoModel || i < 0 || coverage[FuncNameFor(local.symbol)] == 0 {
			return fmt.Errorf("%s no longer has a measured, planned binding", local.symbol)
		}
		queue = queue[i : i+1]
	} else if opts.FromPlan {
		queue, plannedRows, err = selectProposal(m, opts.Out, pin.Digest, c, queue, opts.DryRun)
		if err != nil {
			return err
		}
		if len(queue) == 0 {
			return nil
		}
	}
	if len(queue) == 0 {
		fmt.Fprintln(opts.Out, "no planned oracle functions remain in the configured inventory")
		fmt.Fprintln(opts.Out, "extend the oracle inventory and probe to start the next milestone")
		return nil
	}
	batch := queue[:min(limit, len(queue))]
	if !opts.DryRun {
		for _, target := range targets {
			tool := backend.Backends[target].Toolchain()
			if _, err := exec.LookPath(tool); err != nil {
				return fmt.Errorf("learn --extract requires the %s toolchain for %s: %w", tool, target, err)
			}
		}
		if err := c.Save(path); err != nil {
			return err
		}
	}
	milestone := &gate.ExtractionProgress{OracleDigest: pin.Digest, Milestone: opts.discoveryMilestone, Completed: []string{}}
	for _, symbol := range remaining {
		milestone.Remaining = append(milestone.Remaining, symbol.ID)
	}
	for _, symbol := range batch {
		milestone.Selected = append(milestone.Selected, symbol.ID)
	}
	if !opts.DryRun {
		if opts.workRun != nil {
			opts.workRun.baseline(len(bundle.PublicFuncs()), len(fixtures))
		}
		defer func() {
			runErr = errors.Join(runErr, recordMilestone(m, opts, milestone, runErr))
		}()
	}
	opts.Targets = targets
	for _, symbol := range batch {
		name := FuncNameFor(symbol.ID)
		count := coverage[name]
		if count == 0 {
			if rows := plannedRows[symbol.ID]; len(rows) > 0 {
				fmt.Fprintf(opts.Out, "%s -> @%s: measure %d reviewed input row(s) with the oracle\n", symbol.ID, name, len(rows))
			} else {
				fmt.Fprintf(opts.Out, "%s -> @%s: propose inputs and measure with the oracle\n", symbol.ID, name)
			}
		} else {
			fmt.Fprintf(opts.Out, "%s -> @%s: reuse %d measured fixture(s)\n", symbol.ID, name, count)
		}
		if opts.DryRun {
			continue
		}
		var staged string
		if count == 0 {
			opts.reportStep("measure", symbol.ID, 0, 0, "Measuring %s against the oracle", symbol.ID)
			staged, err = measureSymbol(ctx, m, opts, pin, symbol, name, plannedRows[symbol.ID])
			if err != nil {
				return &behaviorError{symbol.ID, fmt.Errorf("extract %s: %w", symbol.ID, err)}
			}
		} else {
			opts.reportStep("measure", symbol.ID, 0, 0, "Reusing %d oracle fixture(s) for %s", count, symbol.ID)
		}
		opts.Symbols = []string{symbol.ID}
		learning := opts
		if staged != "" && len(plannedRows[symbol.ID]) > 0 {
			learning.draftCandidates = draftCandidates(ctx, m, opts, c, symbol)
		}
		results, err := Run(ctx, m, learning)
		if len(results) == 1 && results[0].OK {
			opts.reportStep("ir", symbol.ID, 0, 0, "Verified and saved @%s", name)
			milestone.Completed = append(milestone.Completed, symbol.ID)
			milestone.Remaining = slices.DeleteFunc(milestone.Remaining, func(id string) bool { return id == symbol.ID })
			if err != nil {
				return err
			}
			continue
		}
		if staged != "" {
			if removeErr := os.Remove(staged); removeErr != nil {
				return fmt.Errorf("remove fixtures after unsuccessful learning of %s: %w", symbol.ID, removeErr)
			}
		}
		if err != nil {
			return &behaviorError{symbol.ID, err}
		}
		if len(results) == 1 && results[0].Reason != "" {
			return &behaviorError{symbol.ID, fmt.Errorf("%s was not learned: %s", symbol.ID, results[0].Reason)}
		}
		return &behaviorError{symbol.ID, fmt.Errorf("%s was not learned. Review the diagnostics above", symbol.ID)}
	}
	if opts.DryRun {
		if remaining := len(queue) - len(batch); remaining > 0 {
			fmt.Fprintf(opts.Out, "%d more oracle symbol(s) pending after this batch\n", remaining)
		}
		return nil
	}
	for _, symbol := range milestone.Remaining {
		if coverage[FuncNameFor(symbol)] > 0 {
			milestone.VerificationNote = "Full verification resumes when the remaining measured symbols have IR bindings."
			return nil
		}
	}
	// Let observers follow the active symbol until its checkpoint is saved.
	// A multi-symbol gate is attributed to the batch as a whole.
	active := WorkEvent{Phase: "verify"}
	if len(milestone.Completed) == 1 {
		active.Symbol = milestone.Completed[0]
	} else {
		active.Symbols = milestone.Completed
	}
	opts.reportStage(active, "Running the full project gate")
	report, err := gate.Verify(m, gate.VerifyOptions{RequireToolchains: true})
	if err != nil {
		return err
	}
	if !report.OK() {
		for _, step := range report.Steps {
			if step.Failed() {
				fmt.Fprintf(opts.Out, "verify %s: %s\n", step.Name, strings.Join(step.Lines, "; "))
			}
		}
		return fmt.Errorf("extraction batch did not pass the full gate; run boundaries verify for details")
	}
	milestone.Verified = true
	if err := previewRechecks(ctx, m, opts, pin.Digest, batch); err != nil {
		// A transient inspection failure must not invalidate a passed gate.
		// Normal discovery retries this check against the saved binding.
		opts.diagnostic(active.Symbol, "Could not preview follow-up probe cases: %v", err)
	}
	opts.reportStage(active, "The extraction batch passed the full project gate")
	fmt.Fprintln(opts.Out, "extraction batch passed verification on all configured targets")
	return nil
}

func checkOraclePin(m *manifest.Manifest, pin *oracle.Pin) error {
	current, err := oracle.Inspect(m)
	if err != nil {
		return err
	}
	if differences := oracle.Drift(current, pin); len(differences) > 0 {
		return fmt.Errorf("cannot extract from the oracle: %s", strings.Join(differences, "; "))
	}
	return nil
}

func refreshedContract(m *manifest.Manifest, pin *oracle.Pin) (*contract.Contract, error) {
	return refreshedContractContext(context.Background(), m, pin)
}

func refreshedContractContext(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin) (*contract.Contract, error) {
	fresh, err := contract.InventoryContext(ctx, m)
	if err != nil {
		return nil, err
	}
	ref := contract.OracleRef{Name: m.Oracle.Name, Digest: pin.Digest}
	targets := m.TargetNames()
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if os.IsNotExist(err) {
		return contract.Seed(fresh, targets, ref), nil
	}
	if err != nil {
		return nil, err
	}
	c.Sync(fresh, targets, ref)
	return c, nil
}

func plannedOnAllTargets(symbol *contract.Symbol, targets []string) bool {
	for _, target := range targets {
		claim := symbol.Targets[target]
		if claim == nil || claim.Status != contract.Planned {
			return false
		}
	}
	return true
}

func measureSymbol(ctx context.Context, m *manifest.Manifest, opts Options, pin *oracle.Pin, symbol *contract.Symbol, name string, reviewed [][]json.RawMessage) (string, error) {
	var cases []conformance.Case
	var err error
	if len(reviewed) == 0 {
		cases, err = suggestFixtures(ctx, m, opts, symbol, name)
	} else {
		input, encodeErr := json.Marshal(reviewed)
		if encodeErr != nil {
			return "", encodeErr
		}
		cases, err = oracle.Probe(ctx, m, symbol.ID, name, input)
	}
	if err != nil {
		return "", err
	}
	return stageFixtures(m, opts.Out, pin, symbol.ID, name, cases)
}

func suggestFixtures(ctx context.Context, m *manifest.Manifest, opts Options, symbol *contract.Symbol, name string) ([]conformance.Case, error) {
	if zeroArgumentProbe(symbol) {
		return oracle.Probe(ctx, m, symbol.ID, name, []byte(`[[]]`))
	}
	turn := opts.traceScope("inputs", symbol.ID)
	defer turn.finish()
	opts.modelContext = ctx
	source, _ := oracleSource(m, symbol.Source, symbol.Line, symbol.ID)
	if opts.steeringGuidance != "" {
		source += "\n\nUser steering guidance for the probe inputs: " + opts.steeringGuidance
	}
	predict, err := probeInputPredictor(opts)
	if err != nil {
		return nil, err
	}
	return proposeAndProbe(ctx, m, opts, predict, symbol, name, source)
}

func probeInputPredictor(opts Options) (*dspy.Predictor, error) {
	return dspy.Predict("declaration: str, feedback: str -> argument_rows: list[list[Any]]",
		opts.turn.moduleCallback(),
		dspy.WithLM(lmFor(opts)),
		dspy.WithCustomAdapter(structuredChatAdapter{ctx: opts.modelContext, trace: opts.turn}),
		dspy.WithInstructions("Return [[]] in argument_rows for a probe without arguments. Otherwise propose 2 to 16 distinct, bounded synthetic inputs covering branches and boundaries, with one row per call and one value per parameter in declaration order. Follow the probe signature if supplied. Otherwise put receiver state in a snake_case object only when the method uses the receiver. For a single string use [[\"one\"],[\"two\"]]. For a single list use [[[]],[[\"a\",\"b\"]]]. Encode bytes as objects such as {\"bytes_base64\":\"AP8=\"}. Return input values only."))
}

func probeInputRows(value dspi.Value) ([][]json.RawMessage, error) {
	raw, err := json.Marshal(dspi.ValueToGo(value))
	if err != nil {
		return nil, err
	}
	var rows [][]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("expected an array of argument rows: %w", err)
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("the model supplied no argument rows")
	}
	return rows, nil
}

func predictCandidateRows(ctx context.Context, m *manifest.Manifest, opts Options, candidate *milestoneCandidate, probe *contract.Symbol, feedback string) error {
	modelCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	opts.modelContext = modelCtx
	turn := opts.traceScope("inputs", candidate.Symbol)
	defer turn.finish()
	predict, err := probeInputPredictor(opts)
	if err != nil {
		return err
	}
	source, _ := oracleSource(m, candidate.Source, candidate.Line, candidate.Symbol)
	declaration := candidate.Symbol + "\n" + source
	if probe != nil {
		declaration = probe.Signature + "\n" + declaration
	}
	for attempt := 1; attempt <= 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		turn.start(attempt)
		opts.reportStep("inputs", candidate.Symbol, attempt, 2, "Preparing probe inputs for %s", candidate.Symbol)
		answer, err := predict.Forward(dspy.Inputs{"declaration": declaration, "feedback": feedback}, dspy.WithMaxTokens(4096))
		if modelCtx.Err() == context.DeadlineExceeded {
			return dspi.NewLMError("timeout", "probe input prediction reached its deadline for "+candidate.Symbol)
		}
		turn.parsed(err)
		var providerError *dspi.LMError
		if errors.As(err, &providerError) {
			return err
		}
		if err == nil {
			var rows [][]json.RawMessage
			rows, err = probeInputRows(answer.Get("argument_rows"))
			if err == nil {
				valid := matchingCandidateRows(rows, candidate.declaration, probe)
				turn.rows(len(rows), len(valid))
				candidate.AcceptanceCases = nil
				if len(valid) >= minimumProbeRows(candidate.declaration, probe) {
					candidate.AcceptanceCases = valid
					turn.validated(nil)
					return nil
				}
				err = fmt.Errorf("not enough distinct rows match the probe inputs")
			}
			turn.validated(err)
		}
		feedback = err.Error()
		opts.diagnostic(candidate.Symbol, "Probe inputs for %s: %s", candidate.Symbol, feedback)
	}
	return &behaviorError{candidate.Symbol, fmt.Errorf("prepare inputs for %s: %s", candidate.Symbol, feedback)}
}

func stageFixtures(m *manifest.Manifest, out io.Writer, pin *oracle.Pin, symbol, name string, cases []conformance.Case) (string, error) {
	if err := checkOraclePin(m, pin); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(cases, "", "  ")
	if err != nil {
		return "", err
	}
	dir := m.Path(m.IR.Conformance)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".extract-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(append(data, '\n'))
	closeErr := tmp.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	path := filepath.Join(dir, oracle.ProbeFixturesPrefix+name+".json")
	if err := os.Link(tmp.Name(), path); err != nil {
		return "", err
	}
	fmt.Fprintf(out, "measured %d fixture(s) for %s\n", len(cases), symbol)
	return path, nil
}

func proposeAndProbe(ctx context.Context, m *manifest.Manifest, opts Options, predict *dspy.Predictor, symbol *contract.Symbol, name, source string) ([]conformance.Case, error) {
	declaration := symbol.ID + " " + symbol.Signature + "\n" + source
	feedback := ""
	for attempt := 1; attempt <= opts.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		opts.turn.start(attempt)
		opts.reportStep("inputs", symbol.ID, attempt, opts.MaxAttempts, "Preparing probe inputs for %s", symbol.ID)
		prediction, err := predict.Forward(dspy.Inputs{"declaration": declaration, "feedback": feedback})
		opts.turn.parsed(err)
		if err != nil {
			var lmErr *dspi.LMError
			if errors.As(err, &lmErr) {
				return nil, err
			}
			feedback = err.Error()
		} else {
			rows, err := json.Marshal(dspi.ValueToGo(prediction.Get("argument_rows")))
			if err != nil {
				return nil, err
			}
			cases, err := oracle.Probe(ctx, m, symbol.ID, name, rows)
			opts.turn.validated(err)
			if err == nil {
				return cases, nil
			}
			feedback = err.Error()
		}
		fmt.Fprintf(opts.Out, "  input proposal %d/%d: %s\n", attempt, opts.MaxAttempts, feedback)
	}
	return nil, fmt.Errorf("no usable input proposal after %d attempt(s): %s", opts.MaxAttempts, feedback)
}
