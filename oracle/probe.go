package oracle

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/proc"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const maxProbeRows = 16
const maxReplayRows = 2 * maxProbeRows

// ProbeFixturesPrefix identifies files produced by learn --extract.
const ProbeFixturesPrefix = "extracted-"

// ValidateProbeInput checks the wire format and limits without running the adapter.
func ValidateProbeInput(input []byte) error {
	_, err := parseProbeInput(input, maxProbeRows)
	return err
}

// ValidateReplayInput allows a second batch for a previously verified
// binding. The combined input still has to fit the original byte budget.
func ValidateReplayInput(input []byte) error {
	_, err := parseProbeInput(input, maxReplayRows)
	return err
}

// A project may opt in to a larger matrix for compiler-derived action
// projections. Ordinary probe proposals, user input and model output keep
// their original caps. The wire size and total deadline never increase.
func projectionLimit(m *manifest.Manifest) int {
	if n := m.Oracle.ProjectionRows; n >= maxReplayRows && n <= manifest.MaxProjectionRows {
		return n
	}
	return maxProbeRows
}

func ValidateProjectionInput(m *manifest.Manifest, input []byte) error {
	_, err := parseProbeInput(input, projectionLimit(m))
	return err
}

func ProjectionProbe(ctx context.Context, m *manifest.Manifest, symbol, name string, input []byte) ([]conformance.Case, error) {
	return measureProbe(ctx, m, symbol, name, input, projectionLimit(m))
}

func parseProbeInput(input []byte, limit int) ([][]json.RawMessage, error) {
	var rows [][]json.RawMessage
	if len(input) > 32*1024 || json.Unmarshal(input, &rows) != nil || len(rows) == 0 || len(rows) > limit {
		return nil, fmt.Errorf("expected 1 to %d JSON argument rows within 32 KiB", limit)
	}
	for _, row := range rows {
		if row == nil {
			return nil, fmt.Errorf("each argument row must be a JSON array")
		}
	}
	return rows, nil
}

// Probe runs the configured adapter with the proposed JSON argument rows.
func Probe(ctx context.Context, m *manifest.Manifest, symbol, name string, input []byte) ([]conformance.Case, error) {
	return measureProbe(ctx, m, symbol, name, input, maxProbeRows)
}

// ReplayProbe remeasures a recorded binding, including any extra inputs
// proposed by the project's preflight. Keep each adapter call within the
// normal batch size, with a single timeout and stable fixture numbering.
func ReplayProbe(ctx context.Context, m *manifest.Manifest, symbol, name string, input []byte) ([]conformance.Case, error) {
	return measureProbe(ctx, m, symbol, name, input, maxReplayRows)
}

func measureProbe(ctx context.Context, m *manifest.Manifest, symbol, name string, input []byte, limit int) ([]conformance.Case, error) {
	spec := m.Oracle.Probe
	if spec == nil || len(spec.Argv) == 0 {
		return nil, fmt.Errorf("oracle.probe is not configured")
	}
	rows, err := parseProbeInput(input, limit)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var cases []conformance.Case
	for batch := range slices.Chunk(rows, maxProbeRows) {
		wire := input
		if len(batch) != len(rows) {
			wire, err = json.Marshal(batch)
			if err != nil {
				return nil, err
			}
		}
		part, err := probeBatch(ctx, m, symbol, wire, len(batch))
		// A cache being pruned during go run can interrupt a single batch
		// out of hundreds. Retry that batch once under the same deadline.
		if err != nil && IsGoCacheFailure(err.Error()) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
			part, err = probeBatch(ctx, m, symbol, wire, len(batch))
		}
		if err != nil {
			return nil, err
		}
		cases = append(cases, part...)
	}
	for i := range cases {
		if (cases[i].Expected == nil) == (cases[i].ExpectedError == nil) {
			return nil, fmt.Errorf("oracle probe row %d must return exactly one of expected and expected_error", i+1)
		}
		cases[i].Name = fmt.Sprintf("extracted-%02d", i+1)
		cases[i].Function = name
		cases[i].Args = rows[i]
	}
	return cases, nil
}

func probeBatch(ctx context.Context, m *manifest.Manifest, symbol string, input []byte, count int) ([]conformance.Case, error) {
	spec := m.Oracle.Probe
	if m.Synthesis != nil && m.Synthesis.Python && slices.Equal(spec.Argv, synthesis.PythonCommand("probe")) && spec.Dir == "" {
		out, err := synthesis.PythonCall(ctx, m.Root(), m.Path(m.Oracle.Path), symbol, input, "", "")
		if err != nil {
			return nil, err
		}
		return decodeOutcomes(out, count)
	}
	argv := append(append([]string(nil), spec.Argv[1:]...), symbol)
	cmd := proc.Command(ctx, spec.Argv[0], argv...)
	cmd.Dir = m.Path(spec.Dir)
	cmd.Env = m.OracleEnv()
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("oracle probe: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return decodeOutcomes(output, count)
}

func decodeOutcomes(output []byte, count int) ([]conformance.Case, error) {
	var cases []conformance.Case
	if err := json.Unmarshal(output, &cases); err != nil || len(cases) != count {
		return nil, fmt.Errorf("oracle probe must return one JSON outcome per argument row")
	}
	return cases, nil
}

// RemeasureProbes refreshes automatically extracted fixtures from their
// recorded arguments. All probes must succeed before writing any outcomes.
func RemeasureProbes(ctx context.Context, m *manifest.Manifest) error {
	return RemeasureProbesWithProgress(ctx, m, nil)
}

// RemeasureProbesWithProgress reports the number of completed probe files.
// The callback runs serially, even for projects with independent probes.
func RemeasureProbesWithProgress(ctx context.Context, m *manifest.Manifest, progress func(done, total int)) error {
	if m.Oracle.Probe == nil {
		return nil
	}
	paths, err := filepath.Glob(filepath.Join(m.Path(m.IR.Conformance), ProbeFixturesPrefix+"*.json"))
	if err != nil || len(paths) == 0 {
		return err
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil {
		return err
	}
	symbolFor := map[string]string{}
	for _, symbol := range c.Symbols {
		for _, claim := range symbol.Targets {
			if claim != nil && claim.Status == contract.Implemented {
				name := strings.TrimPrefix(claim.Binding, "@")
				if previous := symbolFor[name]; previous != "" && previous != symbol.ID {
					return fmt.Errorf("ambiguous probe binding @%s for %s and %s", name, previous, symbol.ID)
				}
				symbolFor[name] = symbol.ID
			}
		}
	}
	refreshed := make([][]byte, len(paths))
	replay := func(ctx context.Context, m *manifest.Manifest, i int) error {
		path := paths[i]
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), ProbeFixturesPrefix), ".json")
		symbol := symbolFor[name]
		if symbol == "" {
			return fmt.Errorf("%s: no implemented oracle symbol bound to @%s", path, name)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var old []conformance.Case
		if err := json.Unmarshal(data, &old); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		rows := make([][]json.RawMessage, 0, len(old))
		for _, fixture := range old {
			if fixture.Function != name {
				return fmt.Errorf("%s: fixture targets @%s, expected @%s", path, fixture.Function, name)
			}
			rows = append(rows, fixture.Args)
		}
		input, err := json.Marshal(rows)
		if err != nil {
			return err
		}
		// Reproduce existing fixtures only. No new rows enter through this path.
		cases, err := measureProbe(ctx, m, symbol, name, input, max(maxReplayRows, projectionLimit(m)))
		if err != nil {
			return fmt.Errorf("remeasure %s: %w", symbol, err)
		}
		for i := range cases {
			cases[i].Name = old[i].Name
		}
		refreshed[i], err = json.MarshalIndent(cases, "", "  ")
		return err
	}
	if err := runProbeBatch(ctx, m, len(paths), m.Oracle.ProbeParallelism, replay, progress); err != nil {
		return err
	}
	for i, path := range paths {
		if err := os.WriteFile(path, append(refreshed[i], '\n'), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Build from this replay's tree, including staged adapter edits. Each
// symbol still gets an independent process, timeout and input validation.
// RunProbeBatch runs independent symbols in a single, read-only project.
// Callers keep the results in index order and write only after all checks
// pass. Commands for the same symbol run sequentially inside the callback.
// A compiled runner is valid only for the lifetime of this batch.
func RunProbeBatch(ctx context.Context, m *manifest.Manifest, count int, run func(context.Context, *manifest.Manifest, int) error) error {
	return runProbeBatch(ctx, m, count, min(m.Oracle.ProbeParallelism, synthesis.Jobs(ctx)), run, nil)
}

func runProbeBatch(ctx context.Context, m *manifest.Manifest, count, concurrency int, run func(context.Context, *manifest.Manifest, int) error, progress func(int, int)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.Oracle.BuildGoProbe && count > 1 {
		dir, err := os.MkdirTemp("", "boundaries-probe-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		m, err = buildReplayProbe(ctx, m, filepath.Join(dir, "probe"))
		if err != nil {
			return err
		}
	}
	return replayFiles(ctx, count, concurrency, func(ctx context.Context, i int) error { return run(ctx, m, i) }, progress)
}

func buildReplayProbe(ctx context.Context, m *manifest.Manifest, output string) (*manifest.Manifest, error) {
	build, run, err := m.Oracle.GoProbeCommands(output)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := proc.Command(ctx, build[0], build[1:]...)
	cmd.Dir, cmd.Env = m.Path(m.Oracle.Probe.Dir), m.OracleEnv()
	if data, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("build oracle probe: %w: %s", err, bytes.TrimSpace(data))
	}
	project := *m
	project.Oracle.Probe = &manifest.Command{Argv: run, Dir: m.Oracle.Probe.Dir}
	project.Oracle.BuildGoProbe = false
	return &project, nil
}

// Bound the number of child processes. On error or interruption, wait for
// all running probes to exit before the caller removes their staging tree.
func replayFiles(ctx context.Context, total, parallelism int, run func(context.Context, int) error, progress func(int, int)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	limit := min(max(parallelism, 1), 4)
	results := make(chan error, limit)
	if progress != nil {
		progress(0, total)
	}
	next, active := 0, 0
	for {
		for next < total && active < limit && ctx.Err() == nil {
			i := next
			go func() { results <- run(ctx, i) }()
			active++
			next++
		}
		if active == 0 {
			return context.Cause(ctx)
		}
		err := <-results
		active--
		if err != nil {
			cancel(err)
		} else if progress != nil && ctx.Err() == nil {
			progress(next-active, total)
		}
	}
}
