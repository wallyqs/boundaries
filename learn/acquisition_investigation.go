package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// This record is evidence for a later rule, not an executable binding.
// Index numbers are one-based references into the locally rebuilt facts.
type Investigation struct {
	Version    int              `json:"version"`
	Task       string           `json:"task"`
	Pin        string           `json:"oracle_digest"`
	Evidence   string           `json:"evidence_sha256"`
	Candidates []CallerEvidence `json:"callers"`
	Review     []string         `json:"review_callers,omitempty"`
	Missing    []string         `json:"unresolved,omitempty"`
	Choice     SourceChoice     `json:"proposal"`
	Planner    string           `json:"planner"`
}

type CallerEvidence struct {
	ID      string                   `json:"operation"`
	Witness *extensionir.Witness     `json:"witness"`
	Helpers []*extensionir.Witness   `json:"helpers,omitempty"`
	Roles   []string                 `json:"verified_decision_roles,omitempty"`
	Graph   extensionir.Dependencies `json:"call_graph"`
}

type SourceChoice struct {
	Caller         string `json:"caller"`
	Anchor         int    `json:"call_step"`
	Branches       []int  `json:"ordered_guards,omitempty"`
	Failure        []int  `json:"exits,omitempty"`
	Counterexample string `json:"counterexample"`
}

func (c CallerEvidence) choice(anchor int) SourceChoice {
	p := SourceChoice{Caller: c.ID, Anchor: anchor, Counterexample: c.Witness.Exclusion.Change}
	for i, s := range c.Witness.Steps {
		switch s.Kind {
		case "if", "case", "&&", "||", "communication":
			p.Branches = append(p.Branches, i+1)
		case "return", "jump":
			p.Failure = append(p.Failure, i+1)
		}
	}
	return p
}

func (c CallerEvidence) anchors(api string) []int {
	var steps []int
	for i, s := range c.Witness.Steps {
		if s.Site > 0 && s.Site <= len(c.Witness.Sites) && c.Witness.Sites[s.Site-1].API == api {
			steps = append(steps, i+1)
		}
	}
	return steps
}

// Rebuild the complete forced portion of a proposal. Neither a model nor a
// checkpoint may omit a failure exit or reverse a guard to obtain a match.
func (r *Investigation) validateChoice(api string, p SourceChoice) error {
	if len(r.Review) > 0 && !slices.Contains(r.Review, p.Caller) {
		return errors.New("select an executable caller from the review")
	}
	for _, c := range r.Candidates {
		if c.ID == p.Caller && slices.Contains(c.anchors(api), p.Anchor) {
			want := c.choice(p.Anchor)
			if want.Counterexample != p.Counterexample {
				return errors.New("identify the inspected alternate that must fail")
			}
			if !slices.Equal(want.Branches, p.Branches) || !slices.Equal(want.Failure, p.Failure) {
				return errors.New("changed branch order or failure paths")
			}
			return nil
		}
	}
	return errors.New("select an inspected direct call to the typed primitive")
}

func (r *Investigation) path() string {
	key := synthesisHash(r.Version, r.Pin, r.Task, r.Evidence, r.Planner)
	if len(r.Review) > 0 {
		key = synthesisHash(key, r.Review)
	}
	return ".boundaries/acquisition/" + key + "/investigation.json"
}

func readAcquisition(m *manifest.Manifest, path string, v any) bool {
	file := m.Path(path)
	st, err := os.Lstat(file)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 4<<20 {
		return false
	}
	raw, err := os.ReadFile(file)
	return err == nil && synthesis.StrictJSON(raw, v) == nil
}

func (r *Investigation) replay(m *manifest.Manifest, api string) bool {
	var got Investigation
	if !readAcquisition(m, r.path(), &got) || r.validateChoice(api, got.Choice) != nil {
		return false
	}
	live := *r
	live.Choice = got.Choice
	if synthesisHash(&live) != synthesisHash(&got) {
		return false
	}
	*r = live
	return true
}

func indexedWitness(index *sourceIndex, at synthesis.Location, symbol string, uses []synthesis.HostUse, grants map[string]bool) (*extensionir.Witness, error) {
	decl := extensionir.Declaration{File: at.Source, Line: at.Line, Symbol: symbol}
	for _, u := range uses {
		if !grants[u.API] || u.Via != symbol || u.Source != at.Source {
			return nil, fmt.Errorf("unapproved or unrelated typed site %s", u.API)
		}
		site := extensionir.Site{Line: u.Line, Name: u.Call, API: u.API, Type: u.Signature}
		if u.Callback != "" && u.CallbackArg > 0 {
			site.MethodValues = []int{u.CallbackArg}
		}
		if !slices.ContainsFunc(decl.Sites, func(v extensionir.Site) bool {
			return v.Line == site.Line && v.Name == site.Name && v.API == site.API && v.Type == site.Type
		}) {
			decl.Sites = append(decl.Sites, site)
		}
	}
	lines, ok := index.files[at.Source]
	if !ok {
		return nil, fmt.Errorf("missing indexed source %s", at.Source)
	}
	return extensionir.Inspect([]byte(strings.Join(lines, "\n")), decl)
}

func investigateFacts(src *sourceIndex, cat, program *synthesis.Catalog, g AcquisitionGap, grants map[string]bool) *Investigation {
	rec := &Investigation{Version: 1, Task: g.ID, Pin: cat.Digest, Evidence: g.Evidence, Planner: "structural"}
	for _, c := range g.Callers {
		var w *extensionir.Witness
		var err error
		if sites := c.projected(); len(sites) > 0 {
			a := cat.Assessments[c.ID]
			if len(c.Calls) != 0 || c.Delegation != nil && len(c.Display) > 0 || slices.ContainsFunc(sites, func(site extensionir.Site) bool { return !a.ProjectedSite(c.Action, site) }) {
				rec.Missing = append(rec.Missing, c.ID+": missing verified local projection")
				continue
			}
			w, err = extensionir.Inspect([]byte(strings.Join(src.files[c.At.Source], "\n")), extensionir.Declaration{File: c.At.Source, Line: c.At.Line, Symbol: c.Action, Sites: sites})
		} else {
			w, err = indexedWitness(src, c.At, c.Action, c.Calls, grants)
		}
		if err != nil {
			rec.Missing = append(rec.Missing, c.ID+": "+err.Error())
			continue
		}
		e := CallerEvidence{ID: c.ID, Witness: w, Graph: cat.AcquisitionCalls[c.ID]}
		// An indirect reference can help investigation, but cannot stand in for
		// a typed occurrence in the action itself.
		for _, u := range cat.HostUses[c.ID] {
			if u.Via == c.Action || u.API != g.Operation || !grants[u.API] || len(e.Helpers) >= 8 {
				continue
			}
			for _, d := range src.goDecls[u.Source] {
				if d.Symbol != u.Via || u.Line < d.Line || u.Line > d.End {
					continue
				}
				h, err := indexedWitness(src, synthesis.Location{Source: u.Source, Line: d.Line}, d.Symbol, []synthesis.HostUse{u}, grants)
				if err == nil {
					e.Helpers = append(e.Helpers, h)
				}
			}
		}
		for _, a := range c.Reuse {
			if a.API != g.Operation || program == nil {
				continue
			}
			for _, row := range program.Routes {
				if row.ID != a.Example {
					continue
				}
				for _, ref := range row.Decisions {
					if ref.Role != "" && !slices.Contains(e.Roles, ref.Role) {
						e.Roles = append(e.Roles, ref.Role)
					}
				}
			}
		}
		slices.Sort(e.Roles)
		rec.Candidates = append(rec.Candidates, e)
		if anchors := e.anchors(g.Operation); len(anchors) > 0 && rec.Choice.Caller == "" {
			rec.Choice = e.choice(anchors[0])
		}
	}
	return rec
}

// Keep a complete local record for induction. Limit the read-only model
// view after checking prerequisites, so earlier blocked rows cannot crowd
// out later executable callers. Bind the list into checkpoint identity.
func (q *synthesisQueue) reviewCallers(r *Investigation, api string) []string {
	var ids []string
	for _, c := range r.Candidates {
		if q.reviewable(c.ID) && len(c.anchors(api)) > 0 && !slices.Contains(ids, c.ID) {
			ids = append(ids, c.ID)
			if len(ids) == 24 {
				break
			}
		}
	}
	return ids
}

func (q *synthesisQueue) sourceFacts(g AcquisitionGap, program *synthesis.Catalog, grants map[string]bool) (*Investigation, error) {
	if q.source == nil {
		var err error
		q.source, err = indexOracleSource(q.m.Path(q.m.Oracle.Path))
		if err != nil {
			return nil, err
		}
	}
	// Reuse only within this scan of the pin and its typed inventory.
	if q.investigations == nil {
		q.investigations = map[string]*Investigation{}
	}
	var related []any
	for _, c := range g.Callers {
		a := q.catalog.Assessments[c.ID]
		related = append(related, q.catalog.AcquisitionCalls[c.ID], a.Proof, a.Bindings, a.Needs, a.Observations, q.reviewable(c.ID))
	}
	key := synthesisHash(g.Evidence, program.Digest, q.catalog.Digest, related)
	if prior := q.investigations[key]; prior != nil {
		// A model budget can run out after discovery cached the whole
		// queue. Keep completed reviews. Rebuild unreviewed facts with the
		// local planner instead of sending them to a disabled provider.
		if prior.Planner == "structural" || synthesisModel(q.opts.forAcquisition()) || prior.replay(q.m, g.Operation) {
			return prior, nil
		}
	}
	facts := investigateFacts(q.source, q.catalog, program, g, grants)
	if synthesisModel(q.opts.forAcquisition()) {
		facts.Review = q.reviewCallers(facts, g.Operation)
	}
	if len(facts.Review) > 0 {
		facts.Planner = "react"
		if q.opts.ReviewPlanner == "rlm" {
			facts.Planner = "rlm"
		}
	}
	q.investigations[key] = facts
	return facts, nil
}

func (q *synthesisQueue) investigate(ctx context.Context, g AcquisitionGap, facts *Investigation) error {
	if err := checkOraclePin(q.m, q.pin); err != nil {
		return err
	}
	rec := *facts
	if rec.Planner != "structural" {
		view := rec
		view.Choice = SourceChoice{}
		view.Candidates = slices.DeleteFunc(slices.Clone(rec.Candidates), func(c CallerEvidence) bool { return !slices.Contains(rec.Review, c.ID) })
		if err := reviewSourceChoice(ctx, q.opts.forAcquisition(), g, &view, q.source); err != nil {
			return err
		}
		rec.Choice = view.Choice
	}
	if err := rec.validateChoice(g.Operation, rec.Choice); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := q.beforePublish(); err != nil {
		return err
	}
	if err := checkOraclePin(q.m, q.pin); err != nil {
		return err
	}
	current, err := actionGrants(q.m)
	if err != nil {
		return err
	}
	for _, c := range rec.Candidates {
		for _, s := range c.Witness.Sites {
			if !current[s.API] && !q.catalog.Assessments[c.ID].ProjectedSite(c.Witness.Symbol, s) {
				return fmt.Errorf("grant changed for %s", s.API)
			}
		}
	}
	if err := synthesisJSON(q.m, rec.path(), &rec); err != nil {
		return err
	}
	q.opts.report("investigation", "%s chose %s step %d · %d guard(s), %d exit(s) · exclude %s · %d indexed caller(s)", rec.Planner, rec.Choice.Caller, rec.Choice.Anchor, len(rec.Choice.Branches), len(rec.Choice.Failure), rec.Choice.Counterexample, len(rec.Candidates))
	*facts = rec
	return nil
}

func publicFacts(v any) string {
	body, _ := json.Marshal(v)
	return string(body)
}
