package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// MeasurementRequest contains only facts from the checked out project.
// A model proposal, a saved plan and a steering entry cannot authorize it.
type MeasurementRequest struct {
	Oracle, Path, Commit, Digest, Engine string
	Targets                              []string
	Executable                           bool `json:"executable,omitempty"`
}

const measurementDecisionPath = ".boundaries/measurement-approval.json"

var ErrMeasurementDeclined = errors.New("measurement declined for this pin. Use /measurement in code to review")
var errMeasurementApprovalRequired = errors.New("this pin needs local measurement approval. Open boundaries code")

type measurementDecision struct {
	Version  int    `json:"version"`
	Digest   string `json:"oracle_digest"`
	Commit   string `json:"commit,omitempty"`
	Scope    string `json:"scope"`
	Approved bool   `json:"approved"`
}

func measurementScope(m *manifest.Manifest, pin *oracle.Pin) (MeasurementRequest, string) {
	engine := "built-in Python library adapter"
	config := m.Oracle
	if m.Synthesis.Driver != nil {
		engine = "configured project driver"
	} else if probe, inv, err := pythonDriverCommands(config); err == nil {
		config.Measure, config.Probe, config.Inventory = nil, probe, inv
	} else {
		engine = "configured project commands"
	}
	req := MeasurementRequest{Oracle: m.Oracle.Name, Path: m.Oracle.Path, Digest: pin.Digest, Commit: pin.Commit, Engine: engine, Targets: m.TargetNames()}
	return req, synthesisHash("measurement/v1", req, config, m.Synthesis.Driver, m.Synthesis.Binary, m.Goal)
}

// Python is the built-in positional library adapter. Activate it only for
// an eligible source declaration and target, never just for a .py file in
// an unrelated project's build scripts. Selection happens before execution.
func autoPythonProject(m *manifest.Manifest, inv *synthesis.Inventory) bool {
	if m.Synthesis == nil || !m.Synthesis.Discover || executableProject(m) || m.Synthesis.Binary != nil {
		return false
	}
	if _, ok := m.Targets["python"]; !ok {
		return false
	}
	if len(inv.EntryPoints) > 0 || slices.ContainsFunc(inv.Operations, func(op synthesis.Operation) bool { return op.Surface == "library" && op.Language != "python" }) {
		return false
	}
	if _, _, err := pythonDriverCommands(m.Oracle); err != nil || m.Oracle.Probe != nil || m.Oracle.Inventory != nil && m.Oracle.Inventory.Kind != "go" {
		return false
	}
	return slices.ContainsFunc(inv.Operations, func(op synthesis.Operation) bool {
		return op.Language == "python" && op.Surface == "library" && op.Uncertain == "" && len(op.Effects) == 0 && len(op.Inputs) > 0 && len(op.Inputs) <= 8
	})
}

// A decision is local to this checkout, revision, content, adapter and set
// of targets. Never save the user's answer if the checkout changed while
// the terminal was waiting for it.
func approvePinnedMeasurement(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin, opts Options, before func() error) (bool, error) {
	return approveMeasurementScope(ctx, m, pin, opts, before, measurementDecisionPath, measurementScope)
}

// Keep independent execution grants for the configured adapter and a new
// executable build. Approving a library probe must not authorize a binary.
func approveMeasurementScope(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin, opts Options, before func() error, path string, describe func(*manifest.Manifest, *oracle.Pin) (MeasurementRequest, string)) (bool, error) {
	req, scope := describe(m, pin)
	if scope == "" {
		return false, fmt.Errorf("cannot establish the current measurement scope")
	}
	var decision measurementDecision
	data, _, err := stageFile(m.Root(), path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	saved := json.Unmarshal(data, &decision) == nil && decision.Version == 1 && decision.Digest == pin.Digest && decision.Commit == pin.Commit && decision.Scope == scope
	if !saved || opts.ReviewMeasurement {
		if opts.ConfirmMeasurement == nil {
			return false, errMeasurementApprovalRequired
		}
		if before != nil {
			if err := before(); err != nil {
				return false, err
			}
		}
		opts.report("approval", "Approve measurement of %s at %s in code", m.Oracle.Name, pin.Digest)
		approved, err := opts.ConfirmMeasurement(ctx, req)
		if err != nil {
			return false, err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		current, err := oracle.ReadPin(m)
		if err != nil {
			return false, err
		}
		if current == nil || current.Commit != pin.Commit || current.Digest != pin.Digest {
			return false, fmt.Errorf("oracle pin changed during approval. Reopen code to review the new pin")
		}
		if err := checkOraclePin(m, pin); err != nil {
			return false, err
		}
		fresh, err := manifest.Load(m.Root())
		if err != nil {
			return false, err
		}
		if fresh.Synthesis == nil && path == measurementDecisionPath {
			return false, fmt.Errorf("synthesis settings changed during approval")
		}
		if _, key := describe(fresh, current); key != scope {
			return false, fmt.Errorf("measurement settings changed during approval. Review the new settings in code")
		}
		decision = measurementDecision{Version: 1, Digest: pin.Digest, Commit: pin.Commit, Scope: scope, Approved: approved}
		if err := synthesisJSON(m, path, decision); err != nil {
			return false, err
		}
	}
	return decision.Approved, nil
}

func (q *synthesisQueue) authorizeMeasurement(ctx context.Context) (bool, error) {
	m, pin, opts := q.m, q.pin, q.opts
	approved, err := approvePinnedMeasurement(ctx, m, pin, opts, func() error {
		q.st.Active, q.st.Status, q.st.Detail = "", "waiting", "Waiting for measurement approval in code"
		return q.st.save(m)
	})
	if err != nil {
		q.st.Detail = ""
		return false, err
	}
	if !approved {
		q.st.Active, q.st.Status, q.st.Detail = "", "paused", "Measurement declined for this pin. Use /measurement in code to review."
		opts.report("paused", "%s", q.st.Detail)
		return false, q.st.save(m)
	}
	q.st.Status, q.st.Detail = "running", ""
	if changed, err := q.changed(); err != nil {
		return false, err
	} else if changed {
		return false, errSteeringChanged
	}
	return true, nil
}
