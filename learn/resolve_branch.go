package learn

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/dspi/dspy"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const inspectionSchema = 2

type branchProposal struct {
	Evidence string            `json:"evidence_sha256"`
	Refs     map[string]string `json:"refs"`
}

func resolutionPath(id string) string {
	return filepath.Join(".boundaries", "resolved", synthesisHash(id)+".json")
}

func resolutionKey(cat *synthesis.Catalog, id string) string {
	i := cat.Inspections[id]
	return synthesisHash(inspectionSchema, cat.Digest, id, i.Action, i.Branch, i.Guards, i.Fields, i.Writes, i.Uses, i.Parts, inspectBranch, selectEvidence)
}

func readResolution(journal *manifest.Manifest, id, evidence string) (branchProposal, bool) {
	var saved branchProposal
	file, _, err := stagePath(journal.Root(), resolutionPath(id))
	if err != nil || evidence == "" {
		return saved, false
	}
	if info, err := os.Stat(file); err != nil || info.Size() > 64<<10 {
		return saved, false
	}
	data, err := os.ReadFile(file)
	return saved, err == nil && synthesis.StrictJSON(data, &saved) == nil && saved.Evidence == evidence
}

// Before asking a model, check that the branch can be assembled within
// the reviewed driver. An unreviewed operation produces a durable request,
// never a model attempt. The command plan cannot revive a withdrawn grant.
func joinInspections(m, journal *manifest.Manifest, inv *synthesis.Inventory, cat *synthesis.Catalog) error {
	if len(cat.Inspections) == 0 {
		return nil
	}
	src, err := indexSource(m.Path(m.Oracle.Path), true)
	if err != nil {
		return err
	}
	check := runtimeEvidence(src)
	for _, id := range slices.Sorted(maps.Keys(cat.Inspections)) {
		a := cat.Inspections[id]
		if !a.Resolvable() {
			if a.State == "missing" {
				cat.Dependencies.RecordInspection(id, a)
			}
			continue
		}
		validate := func() (synthesis.Offer, error) {
			refs, err := a.References()
			if err != nil {
				return synthesis.Offer{}, err
			}
			o, err := a.Assemble(refs)
			if err != nil {
				return o, err
			}
			op := inv.Lookup(id)
			if op == nil || op.Action != a.Action.Symbol || op.Declaration == nil || *op.Declaration != a.Action.Location || op.Location != cat.Lookup(id).Location || !inv.HasDecision(op, o.Selection, o.Live, o.Rows, o.Helper) {
				return o, fmt.Errorf("missing pinned action, setup or decision")
			}
			for _, site := range o.Evidence {
				if err := check(site); err != nil {
					return o, err
				}
			}
			if o.Live != nil {
				if err := checkProjection(src, a, o); err != nil {
					return o, err
				}
			}
			return o, cat.CheckOfferFor(id, o)
		}
		o, err := validate()
		if err != nil {
			a.Reject("evidence", err.Error(), "resolve the pinned control flow and typed capability")
			continue
		}
		a.Evidence = resolutionKey(cat, id)
		// A private staging tree contains only the candidate rule and the
		// checked compiler inputs. Reconstruct its basis before composition.
		rule, err := synthesis.ReadRule(m.Root(), id)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if rule == nil {
			saved, ok := readResolution(journal, id, a.Evidence)
			if !ok {
				continue
			}
			o, err = a.Assemble(saved.Refs)
			if err != nil {
				continue
			}
		}
		if cat.Offers == nil {
			cat.Offers = map[string]synthesis.Offer{}
		}
		cat.Offers[id] = o
		a.State = "offered"
	}
	return nil
}

const inspectBranch = `Inspect the selected action using inspect_branch with its exact action symbol. Use only inspected source facts. Follow the live request, its guard and cleanup. Return the exact method name of the external request and the input name excluding the alternate path (without dashes). Do not return code or expected observations.`

const selectEvidence = `Assemble a guarded, read-only offer by returning refs as one flat dictionary from every listed slot to a single exact inspected name. Use the spelling from choices, including the receiver type in every decision or setup symbol. A field value must be the registered flag or positional name, never an SDK field or receiver member. Use the guard input name, the external request method name, the symbol whose conditional choices must be measured (the action itself for a conditional projection, otherwise the pure decision), the setup symbol if requested, the observer id, the cleanup port, and the positional argument if requested. For each field.* slot use its registered input name without leading dashes. Distinguish direct SDK fields from inputs to the decision. Follow assignments, including defaults and overrides. No code, examples or extra slots.`

// Each slot has a vocabulary, never an inferred assignment. In particular
// every SDK field can choose any registered input. Only the local checker
// knows which input has the right origin.
type evidencePrompt map[string]any

func (p evidencePrompt) responseFormat() dspi.Value {
	props := map[string]any{}
	for slot, names := range p["choices"].(map[string][]string) {
		props[slot] = map[string]any{"type": "string", "enum": names}
	}
	return dictionaryFormat("inspected_references", "refs", props)
}

func referenceChoices(i *synthesis.Inspection, slots []string) map[string][]string {
	f := i.Parts
	inputs := slices.Sorted(maps.Keys(f.Inputs))
	if f.Selection != nil {
		inputs = append(inputs, f.Selection.Argument)
	}
	for _, g := range i.Guards {
		inputs = append(inputs, g.Input)
	}
	symbols := []string{i.Action.Symbol, f.Decision.Symbol}
	if f.Event != nil {
		symbols = append(symbols, f.Event.Setup.Symbol)
	}
	var calls []string
	for _, h := range i.Uses {
		calls = append(calls, h.Call)
	}
	for _, names := range [][]string{inputs, symbols, calls} {
		slices.Sort(names)
	}
	inputs, symbols, calls = slices.Compact(inputs), slices.Compact(symbols), slices.Compact(calls)
	choices := map[string][]string{}
	for _, k := range slots {
		switch k {
		case "decision", "setup":
			choices[k] = symbols
		case "request":
			choices[k] = calls
		case "observer":
			choices[k] = []string{f.Context.Effects[0].Observer}
		case "release":
			choices[k] = []string{f.Context.Resources[0].Release}
		default:
			choices[k] = inputs
		}
	}
	return choices
}

func registrationEvidence(i *synthesis.Inspection) []synthesis.InputEvidence {
	fields := slices.Clone(i.Fields)
	for n := range fields {
		fields[n].Fields = nil
	}
	return fields
}

// The action being reviewed must be present even when more than sixteen
// siblings share its deadline. An alias contributes no new source evidence.
func (q *synthesisQueue) branchCatalog(selected *synthesis.Inspection) []any {
	row := func(i *synthesis.Inspection) any {
		return map[string]any{"symbol": i.Action.Symbol, "site": i.Action.Location, "branch": i.Branch}
	}
	catalog := []any{row(selected)}
	seen := map[string]bool{selected.Action.Symbol: true}
	deadline := selected.Parts.Context.Resources[0].Deadline
	for _, id := range q.st.Scope {
		other := q.catalog.Inspections[id]
		if other == nil || seen[other.Action.Symbol] || q.deferredOperation(id) || other.Parts == nil {
			continue
		}
		c := other.Parts.Context
		if c == nil || len(c.Resources) != 1 || c.Resources[0].Deadline != deadline {
			continue
		}
		seen[other.Action.Symbol] = true
		catalog = append(catalog, row(other))
		if len(catalog) == 16 {
			break
		}
	}
	return catalog
}

// Expose only pin facts and names of typed ports. In particular the model
// cannot see held-out arguments, output, implementation code or solved rules.
func (q *synthesisQueue) resolveBranch(ctx context.Context, id string) error {
	cat := q.catalog
	i := cat.Inspections[id]
	if !i.Resolvable() {
		return fmt.Errorf("no supported inspection for %s", id)
	}
	key := resolutionKey(cat, id)
	f := i.Parts
	src, err := indexSource(q.m.Path(q.m.Oracle.Path), true)
	if err != nil {
		return err
	}
	snippet := func(h synthesis.ActionHelper, n int) string {
		return clipTraceText(src.readRange(h.Source, h.Line, h.Line+n), 4500)
	}
	catalog := q.branchCatalog(i)
	view := map[string]any{"action": i.Action, "source": snippet(i.Action, min(64, f.Context.End-i.Action.Line)), "guards": i.Guards, "calls": i.Uses, "fields": registrationEvidence(i), "conditional_writes": i.Writes}
	if f.Event != nil {
		view["setup"] = f.Event.Setup
		view["acquire"] = snippet(f.Event.Setup, 25)
	} else {
		view["helper"] = f.Decision
		view["argument"] = f.Selection.Argument
	}
	seen := false
	tool := dspy.Tool("inspect_branch", "Read an exact action symbol and its guarded source facts. No execution.", dspy.Args{"symbol": "string"}, func(args map[string]any) (any, error) {
		if args["symbol"] != i.Action.Symbol {
			return nil, fmt.Errorf("inspect the selected action %s", i.Action.Symbol)
		}
		seen = true
		return view, nil
	})
	task := "Inspect the selected action " + i.Action.Symbol + " on the guarded read path."
	if err := synthesisAgentWithCatalog(ctx, q.opts, "dependencies", id, "request: str, guard: str", inspectBranch, task, catalog, []dspi.Tool{tool}, max(4, min(q.steps, 6)), func(p dspi.Prediction) error {
		if !seen || strings.TrimSpace(p.Text("request")) != f.Context.Effects[0].Site.Call || strings.TrimSpace(p.Text("guard")) != f.Guard {
			return fmt.Errorf("inspect the selected guard and external read before submitting")
		}
		return nil
	}); err != nil {
		return err
	}
	want, err := i.References()
	if err != nil {
		return err
	}
	slots := slices.Sorted(maps.Keys(want))
	view["slots"] = slots
	view["choices"] = referenceChoices(i, slots)
	view["observer"] = f.Context.Effects[0].Observer
	view["resources"] = f.Context.Resources
	var saved branchProposal
	if err := synthesisPredict(ctx, q.opts, "dependencies", id, "refs: dict[str, str]", selectEvidence, evidencePrompt(view), []string{"refs"}, func(data []byte) error {
		saved = branchProposal{}
		if err := synthesis.StrictJSON(data, &saved); err != nil {
			return err
		}
		o, err := i.Assemble(saved.Refs)
		if err != nil {
			return err
		}
		return cat.CheckOfferFor(id, o)
	}); err != nil {
		return err
	}
	if err := checkOraclePin(q.m, q.pin); err != nil {
		return err
	}
	saved.Evidence = key
	if err := synthesisJSON(q.m, resolutionPath(id), saved); err != nil {
		return err
	}
	next, err := executableInventory(ctx, q.m, q.pin, q.opts, q.inv)
	if err != nil {
		return err
	}
	if _, ok := next.Offers[id]; !ok || resolutionKey(next, id) != key {
		return fmt.Errorf("evidence changed before the offer was checked")
	}
	q.catalog = next
	q.opts.report("dependencies", "Checked %d evidence references for %s. Ready to measure %s", len(saved.Refs), id, f.Decision.Symbol)
	return nil
}
