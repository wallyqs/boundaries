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
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/dspi/dspy"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

type irCorpus struct {
	Version int `json:"version"`
	Oracle  struct {
		Commit string `json:"commit"`
		Digest string `json:"digest"`
	} `json:"oracle"`
	Target   string                 `json:"target"`
	Baseline string                 `json:"baseline_ir"`
	Splits   map[string][]irExample `json:"splits"`
}

type irExample struct {
	ID    string `json:"id"`
	Input struct {
		Function  string `json:"function"`
		Signature string `json:"signature"`
		Source    struct {
			Path     string `json:"path"`
			Excerpts []struct {
				Text string `json:"text"`
			} `json:"excerpts"`
		} `json:"source"`
		Fixtures []*conformance.Case `json:"fixtures"`
	} `json:"input"`
	Score struct {
		Fixtures []*conformance.Case `json:"fixtures"`
	} `json:"score"`
}

type IRTrial struct {
	Symbol     string `json:"symbol"`
	ModelCalls int    `json:"model_calls"`
	Passed     bool   `json:"passed"`
	Feedback   string `json:"feedback,omitempty"`
}

type IRComparison struct {
	FirstAttemptPasses int       `json:"first_attempt_passes"`
	Passed             int       `json:"passed"`
	ModelCalls         int       `json:"model_calls"`
	Trials             []IRTrial `json:"trials"`
}

type IRExperiment struct {
	OracleDigest          string         `json:"oracle_digest"`
	Target                string         `json:"target"`
	Examples              map[string]int `json:"examples"`
	Model                 string         `json:"model,omitempty"`
	Attempts              int            `json:"attempts,omitempty"`
	MetricCalls           int64          `json:"gepa_metric_calls,omitempty"`
	PromptsTried          int            `json:"gepa_prompts_tried,omitempty"`
	OptimizedInstructions string         `json:"optimized_instructions,omitempty"`
	Baseline              *IRComparison  `json:"baseline,omitempty"`
	Optimized             *IRComparison  `json:"optimized,omitempty"`
}

func loadIRCorpus(m *manifest.Manifest, path string) (*irCorpus, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var corpus irCorpus
	if err := json.Unmarshal(data, &corpus); err != nil {
		return nil, err
	}
	if corpus.Version != 1 || len(corpus.Splits) != 3 {
		return nil, fmt.Errorf("expected a version 1 IR corpus with train, validation, and test splits")
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin == nil || corpus.Oracle.Digest != pin.Digest || corpus.Oracle.Commit != pin.Commit {
		return nil, fmt.Errorf("IR corpus uses a different oracle pin")
	}
	if err := checkOraclePin(m, pin); err != nil {
		return nil, err
	}
	be := backend.Backends[corpus.Target]
	if _, configured := m.Targets[corpus.Target]; be == nil || !configured {
		return nil, fmt.Errorf("IR corpus target %q needs a configured built-in backend", corpus.Target)
	}
	if _, err := exec.LookPath(be.Toolchain()); err != nil {
		return nil, fmt.Errorf("IR corpus target %s requires %s: %w", corpus.Target, be.Toolchain(), err)
	}
	module, err := ir.ParseModule("baseline.bir", corpus.Baseline)
	if err != nil {
		return nil, err
	}
	bindings := make(map[string]bool)
	for _, declaration := range module.Decls {
		if fn, ok := declaration.(*ir.Func); ok {
			bindings[fn.Name] = true
		}
	}
	seen := make(map[string]bool)
	for _, split := range []string{"train", "validation", "test"} {
		examples := corpus.Splits[split]
		if len(examples) == 0 {
			return nil, fmt.Errorf("IR corpus %s split is empty", split)
		}
		for _, example := range examples {
			name := example.Input.Function
			if example.ID == "" || seen[example.ID] || !probeFunctionName.MatchString(name) || bindings[name] {
				return nil, fmt.Errorf("invalid or repeated corpus example %q for @%s", example.ID, name)
			}
			seen[example.ID], bindings[name] = true, true
			if len(example.Input.Source.Excerpts) == 0 || example.Input.Source.Path == "" ||
				len(example.Input.Fixtures) == 0 || len(example.Score.Fixtures) == 0 {
				return nil, fmt.Errorf("%s requires source, prompt fixtures, and scoring fixtures", example.ID)
			}
			seenArgs := make(map[string]bool)
			for _, fixture := range append(slices.Clone(example.Input.Fixtures), example.Score.Fixtures...) {
				if fixture == nil || fixture.Function != name || (fixture.Expected == nil) == (fixture.ExpectedError == nil) {
					return nil, fmt.Errorf("%s has an invalid fixture for @%s", example.ID, name)
				}
				// Canonicalize JSON key order while preserving integer precision.
				raw, _ := json.Marshal(fixture.Args)
				dec := json.NewDecoder(strings.NewReader(string(raw)))
				dec.UseNumber()
				var args any
				if err := dec.Decode(&args); err != nil {
					return nil, err
				}
				key, err := json.Marshal(args)
				if err != nil {
					return nil, err
				}
				if seenArgs[string(key)] {
					return nil, fmt.Errorf("%s repeats fixture input %s", example.ID, key)
				}
				seenArgs[string(key)] = true
			}
		}
	}
	return &corpus, nil
}

// OptimizeIR tunes only the transcription rules and evaluates both prompts
// with the same learner and built-in target in disposable projects.
func OptimizeIR(ctx context.Context, m *manifest.Manifest, opts Options, path string, budget int, check bool) (*IRExperiment, error) {
	corpus, err := loadIRCorpus(m, path)
	if err != nil {
		return nil, err
	}
	report := &IRExperiment{OracleDigest: corpus.Oracle.Digest, Target: corpus.Target, Examples: make(map[string]int)}
	for split, examples := range corpus.Splits {
		report.Examples[split] = len(examples)
	}
	if budget < len(corpus.Splits["validation"]) || opts.MaxAttempts < 1 {
		return nil, fmt.Errorf("metric budget must cover the validation split and --attempts must be positive")
	}
	root, err := os.MkdirTemp("", "boundaries-gepa-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)
	base := manifest.New(m.Name, "example.com/boundaries-gepa", m.Oracle.Name, "", "", []string{corpus.Target})
	base.SetRoot(root)
	if err := writeAdapterFile(base.Path(base.IR.Root), []byte(corpus.Baseline), 0o644); err != nil {
		return nil, err
	}
	bundle, _, err := gate.LoadIR(base, false)
	if err != nil {
		return nil, fmt.Errorf("invalid corpus baseline IR: %w", err)
	}
	if check {
		return report, nil
	}
	if opts.Model == "" {
		opts.Model = DefaultModel
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	selectedLM := lmFor(opts)
	report.Model, report.Attempts = selectedLM.Model(), opts.MaxAttempts
	reflectionLM := &gepaLM{LM: selectedLM, ctx: ctx}
	program := &irTuning{
		ctx: ctx, base: base, bundle: bundle, baseline: corpus.Baseline, target: corpus.Target,
		opts: opts, examples: make(map[string]irExample),
	}
	signature, err := dspy.Signature(transcribeSignature, dspy.WithInstructions(transcriptionRules))
	if err != nil {
		return nil, err
	}
	predictors := dspi.ValueFromGo([]any{map[string]any{"name": irPredictor, "signature": signature.ToValue()}})
	train := program.dataset(corpus.Splits["train"])
	validation := program.dataset(corpus.Splits["validation"])
	fmt.Fprintf(opts.Out, "Tuning the IR prompt with GEPA (%d training, %d validation, budget %d metric calls)\n",
		report.Examples["train"], report.Examples["validation"], budget)
	tuned, err := dspy.GEPA(reflectionLM, program, newGEPARandom(0), newGEPARandom(0), predictors, train, validation, dspi.GEPAOptions{
		MaxMetricCalls: int64(budget), Seed: int64(0),
		ReflectionMinibatchSize:    int64(min(3, report.Examples["train"])),
		CandidateSelectionStrategy: "pareto", ComponentSelector: "round_robin",
		SkipPerfectScore: true, PerfectScore: 1,
	})
	if problem := errors.Join(program.err, reflectionLM.err, err); problem != nil {
		return nil, fmt.Errorf("GEPA tuning: %w", problem)
	}
	rules, err := gepaRules(tuned.BestProgram)
	if err != nil {
		return nil, err
	}
	report.OptimizedInstructions = rules
	report.MetricCalls = tuned.TotalMetricCalls
	if candidates, ok := tuned.Candidates.(*dspi.List); ok {
		report.PromptsTried = len(candidates.Items)
	}
	tests := corpus.Splits["test"]
	report.Baseline, err = program.compare("baseline", transcriptionRules, tests)
	if err != nil {
		return nil, err
	}
	report.Optimized, err = program.compare("optimized", rules, tests)
	if err != nil {
		return nil, err
	}
	return report, nil
}

const irPredictor = "transcribe_ir"

type irTuning struct {
	ctx      context.Context
	base     *manifest.Manifest
	bundle   *ir.Bundle
	baseline string
	target   string
	opts     Options
	examples map[string]irExample
	err      error
}

func (p *irTuning) dataset(examples []irExample) dspi.Value {
	items := dspi.NewList()
	for _, example := range examples {
		p.examples[example.ID] = example
		item := dspi.NewExample(map[string]any{"id": example.ID}).WithInputs("id")
		items.Items = append(items.Items, item.ToValue())
	}
	return items
}

func gepaRules(program dspi.Value) (string, error) {
	items, ok := program.(*dspi.List)
	if ok && len(items.Items) == 1 {
		entry, ok := items.Items[0].(*dspi.Map)
		if ok {
			name, _ := entry.Get("name")
			signature, _ := entry.Get("signature")
			rules := dspi.SignatureFromValue(signature).Instructions
			if name == irPredictor && strings.TrimSpace(rules) != "" {
				return rules, nil
			}
		}
	}
	return "", fmt.Errorf("GEPA returned no IR prompt instructions")
}

func (p *irTuning) Run(program, inputs dspi.Value) (dspi.GEPARun, error) {
	if p.err != nil {
		return dspi.GEPARun{}, p.err
	}
	rules, err := gepaRules(program)
	if err != nil {
		return dspi.GEPARun{}, err
	}
	values, _ := dspi.ValueToGo(inputs).(map[string]any)
	id, _ := values["id"].(string)
	example, ok := p.examples[id]
	if !ok {
		return dspi.GEPARun{}, fmt.Errorf("unknown GEPA example %q", id)
	}
	trial, task, output, err := p.run(example, rules, 1)
	if err != nil {
		p.err = err
		return dspi.GEPARun{}, err
	}
	fmt.Fprintf(p.opts.Out, "GEPA evaluated %s (pass=%t)\n", id, trial.Passed)
	response := dspi.NewPrediction(map[string]any{"passed": trial.Passed, "feedback": trial.Feedback})
	trace := dspi.ValueFromGo([]any{map[string]any{
		"predictor_name": irPredictor,
		"inputs":         map[string]any{"task": task, "history": map[string]any{"messages": []any{}}},
		"outputs":        map[string]any{"ir": output},
	}})
	return dspi.GEPARun{Prediction: response.ToValue(), Trace: trace}, nil
}

func (p *irTuning) Score(_ dspi.Example, prediction dspi.Prediction, _, _, _, _ dspi.Value) (dspi.Value, error) {
	score := 0
	if prediction.Get("passed") == true {
		score = 1
	}
	feedback := prediction.Text("feedback")
	if score == 1 {
		feedback = "The IR checked, compiled, and passed all visible and scoring fixtures."
	}
	return dspi.NewPrediction(map[string]any{"score": score, "feedback": feedback}).ToValue(), nil
}

func (p *irTuning) compare(label, rules string, examples []irExample) (*IRComparison, error) {
	result := &IRComparison{}
	for _, example := range examples {
		fmt.Fprintf(p.opts.Out, "%s held-out evaluation for %s\n", label, example.ID)
		trial, _, _, err := p.run(example, rules, p.opts.MaxAttempts)
		if err != nil {
			return nil, err
		}
		result.Trials = append(result.Trials, trial)
		result.ModelCalls += trial.ModelCalls
		if trial.Passed {
			result.Passed++
			if trial.ModelCalls == 1 {
				result.FirstAttemptPasses++
			}
		}
	}
	return result, nil
}

func (p *irTuning) run(example irExample, rules string, attempts int) (IRTrial, string, string, error) {
	trial := IRTrial{Symbol: example.ID}
	root, err := os.MkdirTemp(p.base.Root(), "trial-")
	if err != nil {
		return trial, "", "", err
	}
	defer os.RemoveAll(root)
	m := *p.base
	m.SetRoot(root)
	var excerpts []string
	for _, excerpt := range example.Input.Source.Excerpts {
		excerpts = append(excerpts, excerpt.Text)
	}
	task := Task{
		SymbolID: example.ID, FuncName: example.Input.Function, Signature: example.Input.Signature,
		Source: strings.Join(excerpts, "\n\n"), SourceRef: example.Input.Source.Path, Cases: example.Input.Fixtures,
	}
	prompt := taskPrompt(&task)
	instructions := taskInstructions(&m, p.bundle, rules, &task, p.opts)
	transcriber, err := newTranscriber(p.opts, instructions.text)
	if err != nil {
		return trial, prompt, "", err
	}
	user, output := prompt, ""
	for range attempts {
		if err := p.ctx.Err(); err != nil {
			return trial, prompt, output, err
		}
		trial.ModelCalls++
		reply, err := transcriber.ask(user)
		var lmErr *dspi.LMError
		if errors.As(err, &lmErr) {
			return trial, prompt, output, err
		}
		output = reply.ir
		if output == "" {
			output = reply.raw
		}
		switch {
		case err != nil:
			trial.Feedback = "Response format error: " + err.Error()
		case reply.truncated:
			trial.Feedback = "The model's IR reply was truncated."
		default:
			block, ok := extractBlock(reply.ir)
			if !ok {
				trial.Feedback = "Return the complete declarations in a fenced bir block."
				break
			}
			trial.Feedback, err = p.checkDraft(&m, &task, block, example.Score.Fixtures)
			if err != nil {
				return trial, prompt, output, err
			}
			if trial.Feedback == "" || strings.HasPrefix(trial.Feedback, "Scoring fixtures:") {
				trial.Passed = trial.Feedback == ""
				return trial, prompt, output, nil
			}
		}
		user = "The gate rejected that attempt:\n\n" + trial.Feedback + "\n\nFix the IR and resend the complete fenced block."
	}
	return trial, prompt, output, nil
}

func (p *irTuning) checkDraft(m *manifest.Manifest, task *Task, block string, scoring []*conformance.Case) (string, error) {
	draft, err := splice(p.baseline, block, task)
	if err != nil {
		return err.Error(), nil
	}
	if err := writeAdapterFile(m.Path(m.IR.Root), []byte(draft), 0o644); err != nil {
		return "", err
	}
	bundle, diags, err := gate.LoadIR(m, false)
	if err != nil {
		var lines []string
		for _, diagnostic := range diags {
			lines = append(lines, diagnostic.String())
		}
		if len(lines) == 0 {
			lines = append(lines, err.Error())
		}
		return "The IR checker rejected the draft:\n" + strings.Join(lines, "\n"), nil
	}
	if fn := bundle.Funcs[task.FuncName]; fn == nil || !fn.Public() {
		return fmt.Sprintf("Declare the public function @%s.", task.FuncName), nil
	}
	if problems, _ := conformance.Validate(task.Cases, bundle); len(problems) > 0 {
		return "Prompt fixture signatures do not match:\n" + strings.Join(problems, "\n"), nil
	}
	if _, err := gate.Compile(m, bundle, gate.Options{Targets: []string{p.target}}); err != nil {
		return "Compiler error: " + err.Error(), nil
	}
	if failure, err := p.replay(m, task.Cases); failure != "" || err != nil {
		return failure, err
	}
	if problems, _ := conformance.Validate(scoring, bundle); len(problems) > 0 {
		return "Scoring fixtures:\n" + strings.Join(problems, "\n"), nil
	}
	failure, err := p.replay(m, scoring)
	if failure != "" {
		failure = "Scoring fixtures:\n" + failure
	}
	return failure, err
}

func (p *irTuning) replay(m *manifest.Manifest, cases []*conformance.Case) (string, error) {
	data, err := json.Marshal(cases)
	if err != nil {
		return "", err
	}
	if err := writeAdapterFile(m.Path(filepath.Join(m.IR.Conformance, "eval.json")), data, 0o644); err != nil {
		return "", err
	}
	ctx, stop := context.WithTimeout(p.ctx, 30*time.Second)
	defer stop()
	result, output, err := conformance.RunContext(ctx, m, p.target)
	if err := p.ctx.Err(); err != nil {
		return "", err
	}
	if err == nil && result.Passed == len(cases) && result.Failed == 0 && result.Errors == 0 && result.Skipped == 0 {
		return "", nil
	}
	summary := "Fixture replay failed"
	if err != nil {
		summary += ": " + err.Error()
	}
	// Keep the expected and actual lines printed below each failing case.
	return summary + "\n" + strings.Join(tail(output, 25), "\n"), nil
}
