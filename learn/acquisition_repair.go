package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/dspi/dspy"
	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// A proposal references parser destinations and the effect sites of the
// newly recognized procedure. The surrounding typed program, observers,
// globals, expression values and grants are never proposal fields.
type bindingProposal struct {
	Evidence string   `json:"evidence_sha256"`
	By       string   `json:"source"`
	Fields   []string `json:"fields"`
	Calls    []int    `json:"sites"`
	Captures []int    `json:"capture_slots,omitempty"`
}

type repairRecord struct {
	Failure *proposalFailure `json:"failure,omitempty"`
	Stage   string           `json:"stage"`
	Site    int              `json:"first_difference"`
	Before  bindingProposal  `json:"rejected"`
	After   bindingProposal  `json:"replacement"`
	Reason  string           `json:"evidence"`
}

type typedSite struct {
	ID   int    `json:"id"`
	Via  string `json:"procedure"`
	API  string `json:"api"`
	Line int    `json:"line"`
}

func (x extensionCandidate) sites() []typedSite {
	var sites []typedSite
	if x.plan.Proof == nil || len(x.plan.Proof.Procedures) == 0 {
		return nil
	}
	root := x.plan.Proof.Procedures[0]
	if s, ok := x.plan.DelegatedSite(root); ok && slices.ContainsFunc(x.source.Rule.Calls, func(i extensionir.Invocation) bool { return i.API == s.API && i.Signature == s.Type }) {
		sites = append(sites, typedSite{1, root, s.API, s.Line})
	}
	for _, u := range x.plan.Proof.Uses {
		if !slices.ContainsFunc(x.source.Rule.Calls, func(s extensionir.Invocation) bool { return s.API == u.Operation }) || u.Via != x.plan.Proof.Procedures[0] || u.Effect == "" {
			continue
		}
		sites = append(sites, typedSite{len(sites) + 1, u.Via, u.Operation, u.Line})
	}
	// An index is independent of runtime order. Use source positions to
	// disambiguate repeated calls of the same method, preserving ties.
	slices.SortStableFunc(sites, func(a, b typedSite) int { return strings.Compare(a.API, b.API) })
	for i := range sites {
		sites[i].ID = i + 1
	}
	return sites
}

func (x extensionCandidate) derive() bindingProposal {
	p := bindingProposal{Evidence: x.key(), By: "structural", Captures: x.captureSlots()}
	for _, b := range x.plan.Bindings {
		p.Fields = append(p.Fields, b.Field)
	}
	sites := x.sites()
	slices.SortStableFunc(sites, func(a, b typedSite) int { return a.Line - b.Line })
	for _, s := range sites {
		p.Calls = append(p.Calls, s.ID)
	}
	return p
}

// Use only public identifiers from the pinned declarations. Do not send
// private source, a stored proposal, any case or the comparator's output.
func (x extensionCandidate) propose(ctx context.Context, opts Options) (bindingProposal, error) {
	if x.plan.Proof == nil || len(x.plan.Proof.Procedures) == 0 {
		return bindingProposal{}, errors.New("missing source declaration")
	}
	sites := x.sites()
	type field struct {
		Name  string `json:"name"`
		Field string `json:"field"`
		Type  string `json:"type"`
		Line  int    `json:"line"`
	}
	scope, err := x.bindingScope()
	if err != nil {
		return bindingProposal{}, err
	}
	ambiguous := x.ambiguousFields()
	var fields []field
	var options []string
	var editable []int
	for i, b := range x.plan.Bindings {
		if !ambiguous[b.Type] {
			continue
		}
		editable = append(editable, i)
		fields = append(fields, field{b.Name, b.Field, b.Type, b.Line})
		options = append(options, b.Name)
	}
	slices.SortStableFunc(fields, func(a, b field) int { return strings.Compare(a.Name, b.Name) })
	const toolName = "inspect_extension_operands"
	inspected := false
	tool := dspy.Tool(toolName, "Read parser assignments and typed call sites for the selected pinned procedure.", dspy.Args{"procedure": "string"}, func(params map[string]any) (any, error) {
		if params["procedure"] != x.plan.Proof.Procedures[0] {
			return nil, errors.New("select the supplied procedure")
		}
		inspected = true
		return map[string]any{"ir": scope, "destinations": fields, "sites": sites, "fixed_capture_slots": x.captureSlots()}, nil
	})
	payload := publicFacts(map[string]any{"procedure": x.plan.Proof.Procedures[0], "options": options, "site_count": len(sites)})
	p := x.derive()
	p.By = "react"
	err = synthesisAgent(ctx, opts, "acquisition", "ExtensionSynthesizer", "destinations: str, order: str",
		"ExtensionSynthesizer. Inspect the procedure using inspect_extension_operands. Bind each option to its declared receiver field. In destinations return only the comma-separated fields in the exact option order of the task. In order return only the comma-separated integer site IDs in ascending source line order, preserving occurrence order for ties. No brackets, paths, values or commentary.", payload, []dspi.Tool{tool}, 4, func(a dspi.Prediction) error {
			if !inspected {
				return errors.New("inspect_extension_operands is required")
			}
			proposal := bindingProposal{Evidence: p.Evidence, By: p.By, Captures: p.Captures, Fields: slices.Clone(p.Fields)}
			names := strings.Split(a.Text("destinations"), ",")
			if len(names) != len(editable) {
				return errors.New("return one destination per unresolved option")
			}
			for i, name := range names {
				name = strings.TrimSpace(name)
				if !slices.ContainsFunc(fields, func(f field) bool { return name == f.Field && f.Type == x.plan.Bindings[editable[i]].Type }) {
					return errors.New("select only declared field names")
				}
				proposal.Fields[editable[i]] = name
			}
			if err := json.Unmarshal([]byte("["+a.Text("order")+"]"), &proposal.Calls); err != nil {
				return errors.New("return comma-separated integer site IDs")
			}
			for _, id := range proposal.Calls {
				if id < 1 || id > len(sites) {
					return errors.New("unknown site number")
				}
			}
			if len(proposal.Calls) != len(sites) {
				return errors.New("return each destination and site exactly once")
			}
			p = proposal
			return nil
		})
	return p, err
}

func firstDifference[T comparable](a, b []T) int {
	for i := 0; i < min(len(a), len(b)); i++ {
		if a[i] != b[i] {
			return i + 1
		}
	}
	if len(a) != len(b) {
		return min(len(a), len(b)) + 1
	}
	return 0
}

// Repair one class of operands at a time, always from fresh evidence.
// Proposals cannot supply literal values, new grants or a new observer.
func (x extensionCandidate) repair(p bindingProposal) ([]repairRecord, error) {
	var records []repairRecord
	target := x.derive()
	if p.Evidence != target.Evidence || len(p.Fields) > 256 || len(p.Calls) > 256 || len(p.Captures) > max(256, len(target.Captures)) {
		return nil, errors.New("stale or oversized binding proposal")
	}
	for range 3 {
		r := repairRecord{Before: p}
		if n := firstDifference(p.Captures, target.Captures); n > 0 {
			r.Stage, r.Site = "capture binding", n
			r.Reason = "capture slot at the pinned call argument"
			r.Failure = x.mismatch("extension.capture", n, r.Reason)
			p.Captures = slices.Clone(target.Captures)
		} else if n := firstDifference(p.Fields, target.Fields); n > 0 {
			r.Stage, r.Site = "argument mapping", n
			r.Reason = "receiver field of the verified parser assignment"
			r.Failure = x.mismatch("command.argument", n, r.Reason)
			p.Fields = slices.Clone(target.Fields)
		} else if n := firstDifference(p.Calls, target.Calls); n > 0 {
			r.Stage, r.Site = "effect ordering", n
			r.Reason = "original positions of the typed call sites, including repetitions"
			r.Failure = x.mismatch("host.effect", n, r.Reason)
			p.Calls = slices.Clone(target.Calls)
		} else {
			break
		}
		p.By = "repair"
		r.After = p
		records = append(records, r)
	}
	return records, nil
}

func (x extensionCandidate) assemble(p bindingProposal) (extensionir.Assessment, error) {
	a := x.plan
	if a.Proof == nil || len(a.Proof.Procedures) == 0 {
		return a, errors.New("missing source declaration")
	}
	if p.Evidence != x.key() || len(p.Fields) != len(a.Bindings) {
		return a, errors.New("unresolved parser destinations")
	}
	if n := firstDifference(p.Captures, x.captureSlots()); n > 0 {
		return a, x.mismatch("extension.capture", n, "capture does not match the pinned operand")
	}
	a.Bindings = slices.Clone(a.Bindings)
	for i, field := range p.Fields {
		a.Bindings[i].Field = field
		if field != x.plan.Bindings[i].Field {
			return a, fmt.Errorf("receiver field at registration %d does not match the pin", i+1)
		}
	}
	sites := x.sites()
	if len(p.Calls) != len(sites) {
		return a, errors.New("lost call site")
	}
	prev := 0
	seen := map[int]bool{}
	for _, id := range p.Calls {
		if id < 1 || id > len(sites) || seen[id] || sites[id-1].Line < prev {
			return a, errors.New("invalid effect order")
		}
		if prev == sites[id-1].Line {
			return a, errors.New("ambiguous same-line sites require a finer source span")
		}
		seen[id] = true
		prev = sites[id-1].Line
	}
	return a, nil
}

func (x extensionCandidate) folder() string {
	return filepath.Join(".boundaries", "acquisition", x.key())
}

func (s *stagedExtension) resolveBinding(ctx context.Context, q *synthesisQueue) (extensionir.Assessment, error) {
	x := s.candidate
	if err := ctx.Err(); err != nil {
		return x.plan, err
	}
	if x.plan.Proof == nil || len(x.plan.Proof.Procedures) == 0 {
		return x.plan, errors.New("missing source declaration")
	}
	path := filepath.Join(x.folder(), "binding.json")
	var p bindingProposal
	if !readAcquisition(q.m, path, &p) || p.Evidence != x.key() {
		p = x.derive()
		opts := q.opts.forAcquisition()
		if synthesisModel(opts) && len(x.ambiguousFields()) > 0 && len(p.Calls) > 0 {
			proposed, err := x.propose(ctx, opts)
			if ctx.Err() != nil {
				return x.plan, ctx.Err()
			}
			if err == nil {
				p = proposed
			} else {
				if heldOutComparison(err) {
					return x.plan, errors.New("independent comparison rejected the candidate")
				}
				q.opts.report("extension", "No valid model assignment for %s. Retrying with the independently resolved typed assignments", x.app.ID)
				p.By = "structural fallback"
			}
		}
		if err := synthesisJSON(q.m, path, &p); err != nil {
			return x.plan, err
		}
	}
	s.originalBinding = p
	revisions, err := x.repair(p)
	if err != nil {
		return x.plan, err
	}
	for _, r := range revisions {
		if ctx.Err() != nil {
			return x.plan, ctx.Err()
		}
		name := filepath.Join(x.folder(), "hypotheses", synthesisHash(r)+".json")
		if err := synthesisJSON(q.m, name, &r); err != nil {
			return x.plan, err
		}
		s.revise(r.Stage, fmt.Sprintf("resolved position %d using %s", r.Site, r.Failure), "independent parser, operands and effect replay", r.Before, r.After)
		p = r.After
	}
	s.binding = p
	return x.assemble(p)
}

type trialDiagnostic struct {
	Stage    string `json:"stage"`
	Caller   string `json:"caller"`
	Case     string `json:"development_case,omitempty"`
	Strategy string `json:"next"`
}

func diagnoseTrial(id string, t *SynthesisTask, err error) trialDiagnostic {
	if t != nil && (t.HeldOut || strings.Contains(strings.ToLower(t.Reason), "held-out")) || err != nil && (heldOutComparison(err) || strings.Contains(strings.ToLower(err.Error()), "held-out")) {
		return trialDiagnostic{Stage: "independent gate", Strategy: "block publication"}
	}
	d := trialDiagnostic{Caller: id}
	var f *synthesis.Failure
	if errors.As(err, &f) {
		d.Stage, d.Case = f.Stage, f.CaseID
	}
	if t != nil {
		if d.Case == "" {
			d.Case = t.DevelopmentCase
		}
		if d.Stage == "" {
			d.Stage = t.RepairStage
		}
		if d.Stage == "" {
			d.Stage = t.Stage
		}
	}
	switch d.Stage {
	case "adapters":
		d.Strategy = "recheck the probe and its typed operands"
	case "ir":
		d.Strategy = "replay the failing development decision in isolation"
	case "shell":
		d.Strategy = "check effect order and terminal rendering"
	default:
		d.Stage = "source"
		d.Strategy = "inspect the declared calls and callback graph"
	}
	return d
}
