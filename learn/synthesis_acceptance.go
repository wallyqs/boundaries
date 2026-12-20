package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

func loadExamples(m *manifest.Manifest) (synthesis.Examples, error) {
	examples := synthesis.Examples{}
	wire, err := os.ReadFile(m.Path(synthesis.ExamplesPath))
	if errors.Is(err, os.ErrNotExist) {
		return examples, nil
	}
	if err != nil {
		return nil, err
	}
	if err := synthesis.StrictJSON(wire, &examples); err != nil || examples == nil {
		return nil, fmt.Errorf("invalid acceptance scenarios")
	}
	return examples, nil
}

var scenarioName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*(\.[A-Za-z0-9_][A-Za-z0-9_-]*)*$`)

// Predict supplies inputs only. The driver constructs the actual commands
// and owns all endpoints, credentials, paths, deadlines and observations.
func predictExamples(ctx context.Context, opts Options, route synthesis.Route, op *synthesis.Operation) ([][]json.RawMessage, error) {
	var rows [][]json.RawMessage
	task := map[string]any{"id": route.ID, "scope": route.Scope, "inputs": route.Inputs}
	instructions := "Propose two to four distinct input-only scenarios as argument_rows. No expected answers, source code, commands, addresses or credentials. "
	if route.Profile == synthesis.PythonEngine {
		task["arguments"] = route.Decisions[0].Arguments
		task["types"] = route.Decisions[0].Types
		instructions += "Return one JSON value per argument in the specified order. Use native arrays for lists. Include a normal value and a boundary or error case."
	} else {
		instructions += "Use exactly three values in each row: a short plain dotted subject such as orders.next, a literal nonempty single-line message and a count from 1 to 3. No flags, templates, wildcards or command names."
	}
	err := synthesisPredict(ctx, opts, "scenarios", route.ID, "argument_rows: list[list[Any]]", instructions, task, []string{"argument_rows"}, func(data []byte) error {
		var pred struct {
			Rows [][]json.RawMessage `json:"argument_rows"`
		}
		if err := json.Unmarshal(data, &pred); err != nil {
			return err
		}
		if len(pred.Rows) < 2 || len(pred.Rows) > 4 {
			return fmt.Errorf("provide two to four input scenarios")
		}
		if route.Profile == synthesis.PythonEngine {
			if err := synthesis.NormalizeCall(*op, route.Decisions[0].Types, pred.Rows); err != nil {
				return err
			}
		} else {
			for _, row := range pred.Rows {
				var name, body string
				var count int
				if len(row) == 3 {
					row[2] = json.RawMessage(strings.Trim(string(row[2]), `"`))
				}
				if len(row) != 3 || json.Unmarshal(row[0], &name) != nil || json.Unmarshal(row[1], &body) != nil || json.Unmarshal(row[2], &count) != nil ||
					len(name) > 64 || !scenarioName.MatchString(name) || body == "" || len(body) > 128 || strings.HasPrefix(body, "-") || strings.Contains(body, "{{") || strings.ContainsAny(body, "\x00\r\n") || count < 1 || count > 3 {
					return fmt.Errorf("use [subject, body, count] with a literal name, plain text and count 1..3")
				}
			}
		}
		wire, _ := json.Marshal(pred.Rows)
		if err := oracle.ValidateProbeInput(wire); err != nil {
			return err
		}
		if len(uniqueRows(pred.Rows, nil)) != len(pred.Rows) {
			return fmt.Errorf("provide distinct scenarios")
		}
		rows = pred.Rows
		return nil
	})
	return rows, err
}

func uniqueRows(rows, excluded [][]json.RawMessage) [][]json.RawMessage {
	seen := map[string]bool{}
	for _, r := range excluded {
		wire, _ := json.Marshal(r)
		seen[string(wire)] = true
	}
	var result [][]json.RawMessage
	for _, r := range rows {
		wire, _ := json.Marshal(r)
		if !seen[string(wire)] {
			result = append(result, r)
			seen[string(wire)] = true
		}
	}
	return result
}

func comparePython(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin, program *synthesis.Catalog, examples synthesis.Examples) (synthesis.Suite, error) {
	var suite synthesis.Suite
	reg, err := pythonPrograms(m, pin)
	if err != nil {
		return suite, err
	}
	t := m.Targets["python"]
	suite.Artifact = filepath.Join(t.Package, t.Ident, "api_gen.py")
	suite.SHA, err = synthesis.HashFile(m.Path(suite.Artifact))
	if err != nil {
		return suite, err
	}
	version, err := exec.CommandContext(ctx, "python3", "-I", "-S", "-B", "--version").Output()
	if err != nil {
		return suite, err
	}
	suite.Dependencies = map[string]string{"python": strings.TrimSpace(string(version)), "engine": program.Engine}
	for _, r := range program.Routes {
		i := slices.IndexFunc(reg.Probes, func(v synthesis.PythonProgram) bool { return v.Operation == r.ID })
		if i < 0 {
			return suite, fmt.Errorf("no registered callable for %s", r.ID)
		}
		p := reg.Probes[i]
		dev := uniqueRows(slices.Concat(p.Rows, examples[r.ID]), nil)
		hold := uniqueRows(p.EdgeRows(true), slices.Concat(dev, p.EdgeRows(false)))
		if len(hold) == 0 {
			return suite, &synthesis.Failure{Operation: r.ID, Stage: "adapters", Diagnostic: "no independent argument rows remain"}
		}
		compare := func(id, group string, rows [][]json.RawMessage) ([]pythonObservation, error) {
			ref, err := measurePython(ctx, m, p, rows, false)
			if err != nil {
				return nil, &synthesis.Failure{Operation: r.ID, Stage: "adapters", Diagnostic: err.Error()}
			}
			target, err := measurePython(ctx, m, p, rows, true)
			c := synthesis.Comparison{Operation: r.ID, ID: id, Group: group}
			c.Scenario, _ = json.Marshal(rows)
			c.Oracle, _ = json.Marshal(ref)
			c.Target, _ = json.Marshal(target)
			switch {
			case err != nil:
				c.Stage, c.Problem = "shell", err.Error()
			case !reflect.DeepEqual(ref, target):
				c.Stage, c.Problem = "ir", "return values or exception messages differ"
				for j, want := range ref {
					if want.Exception != target[j].Exception && want.Error != nil && target[j].Error != nil {
						c.Stage, c.Problem = "shell", "exception classes differ"
					}
				}
			}
			suite.Cases = append(suite.Cases, c)
			return ref, nil
		}
		observed, err := compare("development", "development", dev)
		if err != nil {
			return suite, err
		}
		if _, err := compare("independent", "held-out", hold); err != nil {
			return suite, err
		}
		if p.Exception != "" {
			pos := slices.IndexFunc(observed, func(v pythonObservation) bool { return v.Exception == p.Exception })
			var row []json.RawMessage
			if pos >= 0 {
				row = dev[pos]
			} else {
				extra := p.EdgeRows(false)
				measured, err := measurePython(ctx, m, p, extra, false)
				if err != nil {
					return suite, err
				}
				idx := slices.IndexFunc(measured, func(v pythonObservation) bool { return v.Exception == p.Exception })
				if idx < 0 {
					return suite, fmt.Errorf("cannot reproduce %s on %s", p.Exception, p.ID)
				}
				row = extra[idx]
			}
			if _, err := compare("exception", "development", [][]json.RawMessage{row}); err != nil {
				return suite, err
			}
		}
	}
	return suite, nil
}

// The "live" project of a driver subqueue is itself a temporary checkout.
// Keep its failures with the supervisor, outside private builds, driver
// checkpoints and repair inputs. Repeated failures of the same candidate
// should not accumulate full copies of every passing comparison.
type driverRejection struct {
	Driver    string   `json:"driver_id"`
	Evidence  string   `json:"evidence_sha256"`
	Pin       string   `json:"oracle_digest"`
	Consumers []string `json:"consumers"`
	Compared  int      `json:"compared"`
	Reason    string   `json:"reason"`
	synthesis.Suite
}

func saveRejection(live *manifest.Manifest, q *synthesisQueue, suite synthesis.Suite, cause error) (string, error) {
	path := filepath.Join(synthesis.EvidencePath, fmt.Sprintf("rejected-%d.json", time.Now().UnixNano()))
	var report any = suite
	if q != nil && q.parent != nil && q.memo != nil {
		live = q.parent.m
		build := q.memo.Build
		r := driverRejection{
			Driver: build.ID, Evidence: build.Evidence, Pin: build.Pin, Consumers: q.opts.commandIDs,
			Compared: len(suite.Cases), Reason: cause.Error(), Suite: suite,
		}
		r.Cases = nil
		seen := make(map[[3]string]bool)
		for _, c := range suite.Cases {
			key := [3]string{c.Operation, c.Group, c.Stage}
			if (c.Problem != "" || c.Stage != "") && !seen[key] {
				r.Cases = append(r.Cases, c)
				seen[key] = true
			}
		}
		key := synthesisHash(build.ID, build.Evidence, suite.SHA, r.Reason)
		path = filepath.Join(synthesis.EvidencePath, "rejected-driver-"+key+".json")
		report = r
	}
	if _, _, err := stagePath(live.Root(), path); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return path, synthesisJSON(live, path, report)
}

func checkSuite(ctx context.Context, stage *synthesisStage, opts Options, program *synthesis.Catalog, examples synthesis.Examples) (*synthesis.Receipt, error) {
	if err := opts.checkPublication(); err != nil {
		return nil, err
	}
	if q := opts.synthesisQueue; q != nil {
		// The command plan is a report. A stored negative test must
		// never outlive the source proof that it rejects before effects.
		for _, r := range program.Routes {
			if r.Runtime == nil || !r.Runtime.ValidationOnly {
				continue
			}
			if q.catalog == nil || synthesisHash(q.catalog.Lookup(r.ID)) != synthesisHash(r) && !q.catalog.Lookup(r.ID).PreservesValidation(&r) {
				return nil, fmt.Errorf("%s has stale validation inputs. Regenerate the binding from the pinned inventory", r.ID)
			}
		}
		restore, err := q.comparing(program)
		if err != nil {
			return nil, err
		}
		defer restore()
	}
	m := stage.project
	var suite synthesis.Suite
	var err error
	if program.Application != nil && len(program.Routes) == 0 {
		opts.report("acceptance", "Building the application for comparison against the pinned %s", m.Oracle.Name)
	} else {
		opts.report("acceptance", "Comparing %d bound operation(s) against the pinned %s · comparison limit %d", len(program.Routes), m.Oracle.Name, synthesis.Jobs(ctx))
	}
	var dependencies map[string]string
	if program.Engine == synthesis.PythonEngine {
		suite, err = comparePython(ctx, m, stage.pin, program, examples)
	} else {
		request := map[string]any{"program": program, "examples": examples}
		if spec := m.Synthesis.Binary; spec != nil && spec.AffectedFirst {
			dependencies = developmentDependencies(m, program, examples)
			if ids := stage.developmentOrder(program, dependencies); len(ids) > 0 {
				opts.reportStage(WorkEvent{Phase: "acceptance", Symbols: ids}, "Development checks first for %s, then the full suite", strings.Join(ids, ", "))
				request["development_first"] = ids
			}
		}
		err = synthesis.Driver(ctx, m, "compare", request, &suite)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	if program.Application != nil {
		spec := m.Synthesis.Binary
		if spec == nil || suite.Artifact != spec.Artifact {
			return nil, fmt.Errorf("the comparison driver must build the configured synthesis.binary.artifact")
		}
		opts.report("application", "Checking %d process cases on %s against the pin", len(synthesis.BinaryCases(spec)), suite.Artifact)
		root, err := gate.CompareBinary(ctx, m, suite.Artifact)
		if err != nil {
			return nil, err
		}
		if root.SHA != suite.SHA {
			return nil, fmt.Errorf("application and command comparisons used different artifacts")
		}
		suite.Cases = append(root.Cases, suite.Cases...)
		if suite.Dependencies == nil {
			suite.Dependencies = map[string]string{}
		}
		suite.Dependencies["application oracle"] = root.Dependencies["application oracle"]
	}
	if err := suite.Check(program, m.Synthesis); err != nil {
		path, writeErr := saveRejection(stage.live, opts.synthesisQueue, suite, err)
		if writeErr != nil {
			return nil, errors.Join(err, writeErr)
		}
		opts.report("acceptance", "Rejected comparison saved at %s", path)
		return nil, err
	}
	if !filepath.IsLocal(suite.Artifact) || filepath.Clean(suite.Artifact) != suite.Artifact ||
		(program.Engine != synthesis.PythonEngine && filepath.Dir(suite.Artifact) != "bin") {
		return nil, fmt.Errorf("invalid staged artifact path %q", suite.Artifact)
	}
	digest, err := synthesis.HashFile(m.Path(suite.Artifact))
	if err != nil || digest != suite.SHA {
		return nil, fmt.Errorf("differential evidence does not match the staged artifact")
	}
	inputs, err := synthesis.Fingerprint(m)
	if err != nil {
		return nil, err
	}
	// Only a complete comparison can establish the next dependency baseline.
	for name, digest := range dependencies {
		suite.Dependencies[name] = digest
	}
	receipt, err := synthesis.NewReceipt(stage.pin.Digest, inputs, suite)
	if err != nil {
		return nil, err
	}
	if err := synthesisJSON(m, synthesis.ReceiptPath, receipt); err != nil {
		return nil, err
	}
	return receipt, nil
}
