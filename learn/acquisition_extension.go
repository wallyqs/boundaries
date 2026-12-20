package learn

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Recognition is independent of an executable rule. A newly recognized
// caller must still have complete operation, observation and gate evidence.
type SourceExtension struct {
	Version      int                    `json:"version"`
	Evidence     string                 `json:"evidence_sha256"`
	Rule         extensionir.Recognizer `json:"recognizer"`
	Training     []string               `json:"training"`
	Applications []SourceApplication    `json:"applications"`
}
type SourceApplication struct {
	ID           string             `json:"operation"`
	Match        extensionir.Match  `json:"match"`
	File         string             `json:"source"`
	Line         int                `json:"line"`
	Dependencies []SourceDependency `json:"dependencies,omitempty"`

	// Only the live inventory supplies typed call sites. A cached proposal
	// cannot reconstruct a declaration or grant an operation.
	caller extensionir.Declaration
}
type SourceDependency struct {
	Role       string             `json:"role"`
	Symbol     string             `json:"symbol"`
	Location   synthesis.Location `json:"location"`
	Proof      string             `json:"witness_sha256,omitempty"`
	Operations []string           `json:"operations,omitempty"`
}

func (s *SourceExtension) path() string {
	return path.Join(".boundaries/acquisition", s.Evidence, "recognizer.json")
}

func (s *SourceExtension) replay(m *manifest.Manifest) bool {
	var got SourceExtension
	return readAcquisition(m, s.path(), &got) && synthesisHash(s) == synthesisHash(&got)
}

func resolveDependency(index *sourceIndex, role, symbol string) SourceDependency {
	d := SourceDependency{Role: role, Symbol: symbol}
	if index.effectDecls == nil {
		index.effectDecls = map[string][]synthesis.Location{}
		for _, file := range index.paths {
			if !strings.HasSuffix(file, ".go") {
				continue
			}
			for _, f := range extensionir.Declarations(file, []byte(strings.Join(index.files[file], "\n"))) {
				index.effectDecls[f.Symbol] = append(index.effectDecls[f.Symbol], synthesis.Location{Source: file, Line: f.Line})
			}
		}
	}
	variants := index.effectDecls[symbol]
	if len(variants) != 1 {
		return d
	}
	d.Location = variants[0]
	w, _ := indexedWitness(index, d.Location, symbol, nil, nil)
	if w != nil {
		d.Proof = w.Digest()
		for _, s := range w.Steps {
			if s.Kind == "call" && s.Selector != "" {
				d.Operations = append(d.Operations, s.Selector)
			}
		}
	}
	return d
}

func application(index *sourceIndex, c AcquisitionCaller, w *extensionir.Witness, match extensionir.Match) SourceApplication {
	app := SourceApplication{ID: c.ID, Match: match, File: w.File, Line: w.Line, caller: w.Declaration}
	if index == nil {
		return app
	}
	var symbols []string
	add := func(role, symbol string) {
		if symbol == "" || slices.Contains(symbols, symbol) || len(symbols) >= 24 {
			return
		}
		symbols = append(symbols, symbol)
		d := resolveDependency(index, role, symbol)
		if role == "callback" || d.Location.Line != 0 {
			app.Dependencies = append(app.Dependencies, d)
		}
	}
	for _, site := range c.Calls {
		if site.Callback != "" {
			add("callback", site.Callback)
		}
	}
	receiver, _, _ := strings.Cut(c.Action, ".")
	for _, step := range w.Steps {
		if step.Site == 0 && step.Selector != "" {
			add("local candidate", receiver+"."+step.Selector)
		}
	}
	return app
}

// Derive candidate groups by pinned block shape rather than a list of
// commands. Duplicate aliases of the same declaration are not independent
// training examples. Always rescan all callers against the inferred pattern.
func induceExtensions(index *sourceIndex, g AcquisitionGap, r *Investigation) ([]SourceExtension, error) {
	if err := r.validateChoice(g.Operation, r.Choice); err != nil {
		return nil, err
	}
	byID := map[string]AcquisitionCaller{}
	for _, c := range g.Callers {
		byID[c.ID] = c
	}
	var keys []string
	groups := map[string][]CallerEvidence{}
	for _, c := range r.Candidates {
		if len(c.anchors(g.Operation)) == 0 {
			continue
		}
		if _, ok := byID[c.ID]; !ok {
			return nil, errors.New("investigation outside caller set")
		}
		k := c.Witness.Template
		if len(groups[k]) == 0 {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], c)
	}
	var out []SourceExtension
	for _, k := range keys {
		group := groups[k]
		slices.SortStableFunc(group, func(a, b CallerEvidence) int {
			if a.ID == b.ID {
				return 0
			}
			if a.ID == r.Choice.Caller {
				return -1
			}
			if b.ID == r.Choice.Caller {
				return 1
			}
			return strings.Compare(a.ID, b.ID)
		})
		var seed []*extensionir.Witness
		var owners []string
		// Grow the narrowest recognizer that accounts for all independently
		// witnessed variations. An additional caller does not train a rule
		// when the existing rule can already match it.
		for _, e := range group {
			if prev, err := extensionir.Infer(seed...); err == nil {
				if _, ok := prev.Match(e.Witness); ok == nil {
					continue
				}
			}
			seed = append(seed, e.Witness)
			owners = append(owners, e.ID)
		}
		pattern, err := extensionir.Infer(seed...)
		if err != nil {
			return nil, err
		}
		entry := SourceExtension{Version: 1, Rule: pattern, Training: owners}
		for _, e := range r.Candidates {
			match, err := pattern.Match(e.Witness)
			if err != nil {
				continue
			}
			entry.Applications = append(entry.Applications, application(index, byID[e.ID], e.Witness, match))
		}
		if len(entry.Applications) == 0 {
			return nil, errors.New("empty recognizer")
		}
		entry.Evidence = synthesisHash("induction/1", r.Pin, entry.Rule, entry.Training, entry.Applications)
		out = append(out, entry)
	}
	slices.SortStableFunc(out, func(a, b SourceExtension) int { return len(b.Applications) - len(a.Applications) })
	return out, nil
}

func (q *synthesisQueue) queueInduction(g AcquisitionGap, r *Investigation) error {
	if q.induced == nil {
		q.induced = map[string][]SourceExtension{}
	}
	k := synthesisHash(g.Evidence, r)
	entries, found := q.induced[k]
	var err error
	if !found {
		entries, err = induceExtensions(q.source, g, r)
		if err == nil {
			q.induced[k] = entries
		}
	}
	if err != nil {
		q.add(SynthesisTask{Stage: "discovery", Name: g.ID + "/recognize", Shared: true, Acquisition: true, Evidence: g.Evidence, Inputs: g.Evidence, Reason: err.Error()}, false, nil)
		return nil
	}
	for _, entry := range entries {
		key := entry.Rule.ID()
		t := SynthesisTask{Stage: "discovery", Name: "acquire/recognition/" + key[:24], Shared: true, Acquisition: true, Budget: 1, Evidence: entry.Evidence, Inputs: entry.Evidence}
		for _, c := range entry.Applications {
			t.Operations = append(t.Operations, c.ID)
		}
		done := entry.replay(q.m)
		if done {
			q.collectExtension(entry, g)
		}
		q.add(t, done, func(ctx context.Context) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := q.beforePublish(); err != nil {
				return err
			}
			if err := checkOraclePin(q.m, q.pin); err != nil {
				return err
			}
			grants, err := actionGrants(q.m)
			if err != nil {
				return err
			}
			for _, u := range entry.Rule.Calls {
				if grants[u.API] {
					continue
				}
				for _, app := range entry.Applications {
					if !q.catalog.Assessments[app.ID].SupportsProjection(u.API, u.Signature) {
						return fmt.Errorf("grant missing for %s", u.API)
					}
				}
			}
			if err := synthesisJSON(q.m, entry.path(), &entry); err != nil {
				return err
			}
			q.opts.report("recognition", "Derived %.12s from %d source example(s) · %d caller(s) · execution proof pending", key, len(entry.Training), len(entry.Applications))
			return nil
		})
	}
	return nil
}

type ExtensionProgress struct {
	ID       string   `json:"sha256"`
	Callers  []string `json:"callers"`
	Distinct int      `json:"distinct_declarations"`
	Record   string   `json:"evidence"`
	Stage    string   `json:"stage"`
	Needs    string   `json:"prerequisite,omitempty"`
}

func (s SourceExtension) progress(g AcquisitionGap) ExtensionProgress {
	e := ExtensionProgress{ID: s.Rule.ID(), Record: s.path(), Stage: "recognized"}
	declarations := map[string]bool{}
	for _, app := range s.Applications {
		e.Callers = append(e.Callers, app.ID)
		declarations[app.Match.Witness] = true
	}
	e.Distinct = len(declarations)
	e.Needs = "prove the operation and error paths for " + strings.Join(e.Callers, ", ")
	if g.Missing == needObserver {
		e.Needs = g.Next
	}
	return e
}
