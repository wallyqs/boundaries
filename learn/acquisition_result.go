package learn

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// Bind only to the checked callee. The enclosing function's measurements
// and any other function with the same suffix are not interchangeable.
func (q *synthesisQueue) resultInputs(t *PrimitiveTask, p *AcquisitionPlan) error {
	op := t.Operation
	id := strings.TrimPrefix(op.API, op.Module+".")
	for _, r := range p.Replays {
		if r.Symbol == id && r.Role == "callee" && r.Signature == op.Signature && fmt.Sprintf("%s:%d", r.Source, r.Line) == op.Declaration && slices.Contains(r.Operations, op.API) {
			t.replay = r
			break
		}
	}
	if t.replay == nil || q.proof == nil || t.replay.Status != "matched" {
		return errors.New("need a matching oracle and generated decision replay")
	}
	b := q.proof.measured[id]
	if b.kind != "func" || b.signature != op.Signature || b.Binding != t.replay.Binding || b.Throws || len(b.rows) != t.replay.Fixtures {
		return errors.New("stale result signature or measurements")
	}
	for _, caller := range t.Callers {
		if !slices.Contains(t.replay.Callers, caller) {
			return errors.New("unchecked caller of the measured decision")
		}
	}
	args, ref, err := resultSamples(b.rows)
	if err != nil {
		return err
	}
	t.arguments, t.reference = args, ref
	t.Evidence = synthesisHash("result/1", t.Evidence, t.replay.Evidence)
	t.Record = filepath.Join(".boundaries", "acquisition", "primitives", t.Evidence+".json")
	return nil
}

func (q *synthesisQueue) checkResultInputs(t *PrimitiveTask) error {
	var receipt replayReceipt
	if t.replay == nil || !readAcquisition(q.m, t.replay.Record, &receipt) || receipt != t.replay.receipt() {
		return errors.New("missing measured decision replay")
	}
	v, err := synthesis.Fingerprint(q.m)
	if err != nil {
		return err
	}
	if v != q.proofVersion {
		return errors.New("decision changed during result comparison")
	}
	return nil
}

func resultSamples(rows []*conformance.Case) ([][]json.RawMessage, []extensionir.PrimitiveSample, error) {
	if len(rows) < 2 || len(rows) > extensionir.ResultRowLimit {
		return nil, nil, errors.New("need a bounded success and error corpus")
	}
	var args [][]json.RawMessage
	var out []extensionir.PrimitiveSample
	for _, c := range rows {
		var record map[string]json.RawMessage
		var cause *string
		if c == nil || c.ExpectedError != nil || json.Unmarshal(c.Expected, &record) != nil || len(record) != 2 || json.Unmarshal(record["error"], &cause) != nil {
			return nil, nil, errors.New("need a value and an optional string error")
		}
		delete(record, "error")
		for _, raw := range record {
			v, err := extensionir.ResultSample(c.Args, raw, cause)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, v)
		}
		args = append(args, c.Args)
	}
	return args, out, nil
}
