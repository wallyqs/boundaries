package learn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// A driver can contain a finite ambiguity between source literals of
// the same type. Only a measured decision in the private IR learner can
// resolve it. Never use the executable scorer or show a fixture to DSPi.
func (q *synthesisQueue) chooseDriverIR(ctx context.Context, m *manifest.Manifest, opts Options, res *Result, original, rootPath, dir string) (bool, error) {
	t := res.Task
	var p synthesis.RowProgram
	slot := -1
	for _, o := range q.catalog.Offers {
		if o.Rows == nil || o.Rows.Flow == nil || o.Helper.Symbol != t.SymbolID || o.Rows.Flow.ID != q.memo.Build.ID {
			continue
		}
		p = o.Rows.Projection
		for j, step := range p.Steps {
			if len(step.Candidates) == 0 {
				continue
			}
			if slot != -1 || step.Op != "integer" || len(step.Candidates) != 2 || step.Candidates[0] == step.Candidates[1] || !slices.Contains(step.Candidates, step.Text) {
				return true, errors.New("unsupported ambiguity in driver IR")
			}
			for _, v := range step.Candidates {
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil || strconv.FormatInt(n, 10) != v {
					return true, errors.New("invalid driver integer")
				}
			}
			slot = j
		}
		break
	}
	if slot == -1 {
		return false, nil
	}
	p.Steps = slices.Clone(p.Steps)
	candidates := p.Steps[slot].Candidates
	failed := errors.New("The proposed literal failed independent IR measurements. Try the other source value.")
	var fatal error
	verify := func(v string) error {
		if !slices.Contains(candidates, v) {
			return errors.New("choose one of the two source integers")
		}
		p.Steps[slot].Text = v
		draft, err := lowerRow(p, t, true)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("decision-%d.bir", res.Attempts)), []byte(draft.block), 0644); err != nil {
			fatal = err
			return errors.New("cannot save local IR draft")
		}
		feedback, err := evaluate(ctx, m, opts, t, res.Attempts, original, draft.block, rootPath)
		if err != nil {
			fatal = err
			return errors.New("local driver check unavailable")
		}
		if feedback != "" {
			opts.report("ir", "Rejected %s for %s at the measured decision. Repairing the IR only", v, t.SymbolID)
			return failed
		}
		res.OK = true
		if q.memo.Choices == nil {
			q.memo.Choices = map[string]string{}
		}
		q.memo.Choices[t.SymbolID] = v
		return nil
	}
	if cached, ok := q.memo.Choices[t.SymbolID]; ok {
		if verify(cached) == nil {
			opts.report("ir", "Rechecked saved decision for %s", t.SymbolID)
			return true, nil
		}
		if fatal != nil {
			return true, fatal
		}
	}
	if q.replayingDriver() {
		return true, errors.New("missing or invalid saved driver literal")
	}
	err := synthesisPredict(ctx, opts, "driver-ir", t.SymbolID, "choice: str",
		"Choose the source integer that advances the repeated request. Return its exact decimal string. On measurement failure try the other candidate.",
		map[string]any{"integer_candidates": candidates, "symbol": t.SymbolID}, []string{"choice"}, func(data []byte) error {
			if fatal != nil {
				return errors.New("local verifier unavailable")
			}
			res.Attempts++
			var pick struct {
				Choice string `json:"choice"`
			}
			if err := synthesis.StrictJSON(data, &pick); err != nil {
				return err
			}
			return verify(pick.Choice)
		})
	if fatal != nil {
		return true, fatal
	}
	if err != nil {
		return true, err
	}
	return true, q.memo.save()
}
