package learn

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// The queue contains no expected values. Even the inputs of a resumed job
// have to come from a currently authorized probe and pass its wire checks.
type measurement struct {
	symbol *contract.Symbol
	rows   [][]json.RawMessage
}

func learnMeasured(ctx context.Context, m *manifest.Manifest, opts Options, pin *oracle.Pin, s *contract.Symbol, rows [][]json.RawMessage) error {
	return measureBindings(ctx, m, opts, pin, []measurement{{s, rows}})
}

// All members use their own current probe and fixture file. The build,
// full project verification and publication are shared. A failing peer
// cannot leave a generated package ahead of the installed contract.
func measureBindings(ctx context.Context, m *manifest.Manifest, opts Options, pin *oracle.Pin, items []measurement) error {
	opts.Symbols = nil
	encoded := make([][]byte, len(items))
	projected := make([]bool, len(items))
	for i, item := range items {
		s := item.symbol
		if !synthesisModel(opts) && !opts.synthesisQueue.replayingDriver() && opts.synthesisQueue.pathProjection(s.ID) == nil {
			return fmt.Errorf("learning %s needs a configured DSPi model", s.ID)
		}
		if !probeFunctionName.MatchString(FuncNameFor(s.ID)) || slices.Contains(opts.Symbols, s.ID) {
			return fmt.Errorf("invalid binding for %s", s.ID)
		}
		data, err := json.Marshal(item.rows)
		if err != nil {
			return err
		}
		projected[i] = m.Oracle.ProjectionRows != 0 && opts.synthesisQueue.pathProjection(s.ID) != nil
		if projected[i] {
			err = oracle.ValidateProjectionInput(m, data)
		} else {
			err = oracle.ValidateReplayInput(data)
		}
		if err != nil {
			return &memberFailure{s.ID, err}
		}
		opts.Symbols = append(opts.Symbols, s.ID)
		encoded[i] = data
	}
	stage, err := stageSynthesis(ctx, m, pin)
	if err != nil {
		return err
	}
	defer stage.close()
	if err := stage.applyPreview(opts.synthesisQueue); err != nil {
		return err
	}
	view := stage.project
	for _, item := range items {
		opts.report("ir", "Measuring %d inputs from the current probe for %s", len(item.rows), item.symbol.ID)
	}
	measured := make([][]conformance.Case, len(items))
	if err := oracle.RunProbeBatch(ctx, view, len(items), func(ctx context.Context, runner *manifest.Manifest, i int) error {
		id := items[i].symbol.ID
		probe := oracle.ReplayProbe
		if projected[i] {
			probe = oracle.ProjectionProbe
		}
		cases, err := probe(ctx, runner, id, FuncNameFor(id), encoded[i])
		if err != nil {
			return &memberFailure{id, err}
		}
		measured[i] = cases
		return nil
	}); err != nil {
		return err
	}

	var fixtures []string
	for i, item := range items {
		s := item.symbol
		name := FuncNameFor(s.ID)
		if _, err := stageFixtures(view, opts.Out, pin, s.ID, name, measured[i]); err != nil {
			return err
		}
		fixtures = append(fixtures, filepath.Join(m.IR.Conformance, oracle.ProbeFixturesPrefix+name+".json"))
	}
	opts.Targets = view.TargetNames()
	opts.transcriptRoot = m.Root()
	results, err := runLearn(ctx, view, opts, true)
	if err != nil {
		return err
	}
	for _, result := range results {
		if !result.OK {
			return &memberFailure{result.Task.SymbolID, fmt.Errorf("IR repair for %s: %s", result.Task.SymbolID, result.Reason)}
		}
	}
	for _, id := range opts.Symbols {
		if !slices.ContainsFunc(results, func(r *Result) bool { return r.Task.SymbolID == id }) {
			return fmt.Errorf("no verified binding for %s", id)
		}
	}
	files, err := stage.packageFiles(ctx)
	if err != nil {
		return err
	}
	if err := verifySynthesis(ctx, view); err != nil {
		return err
	}
	files = append(files, fixtures...)
	files = append(files, m.IR.Root, m.Oracle.Inventory.Contract)
	if err := opts.checkPublication(); err != nil {
		return err
	}
	if err := stage.publish(ctx, files...); err != nil {
		return err
	}
	for _, item := range items {
		opts.report("verified", "Verified @%s against %d measurements on %s", FuncNameFor(item.symbol.ID), len(item.rows), strings.Join(m.TargetNames(), ", "))
	}
	return nil
}

func learnRegistered(ctx context.Context, m *manifest.Manifest, opts Options, pin *oracle.Pin, s *contract.Symbol) error {
	input, err := registeredInputs(ctx, m, s)
	if err != nil {
		return err
	}
	return learnMeasured(ctx, m, opts, pin, s, input)
}

func registeredInputs(ctx context.Context, m *manifest.Manifest, s *contract.Symbol) ([][]json.RawMessage, error) {
	choice := discoveryChoice{Symbol: s.ID, ID: fmt.Sprintf("%s:%d", s.Source, s.Line), Line: s.Line, Source: s.Source, Signature: s.Signature, Extend: true}
	var report map[string]probeReadiness
	if err := runProbeQuery(ctx, m, m.Goal.AdapterRepair.Preflight, []discoveryChoice{choice}, &report); err != nil {
		return nil, err
	}
	r := report[choice.ID]
	if !r.Ready || !r.PreparedInputs || len(r.AcceptanceCases) == 0 {
		return nil, fmt.Errorf("%s needs verified probe inputs. %s", s.ID, r.Diagnostic)
	}
	return slices.Concat(r.AcceptanceCases, r.AdditionalCases), nil
}
