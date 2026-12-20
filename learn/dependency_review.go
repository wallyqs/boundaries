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
)

// The review selects observations from the source index. Its only durable
// output is a set of references. Neither prose nor data from a live run
// can become an adapter, an option value or a permission.
type dependencyReview struct {
	Evidence string            `json:"evidence_sha256"`
	Planner  string            `json:"planner"`
	Roles    map[string]string `json:"roles"`
}

type consumerEvidence struct {
	rows    map[string]synthesis.DependencyUse
	indexes map[string]int
}

func consumerRows(p *synthesis.DependencyPlan, id string, o synthesis.Offer) consumerEvidence {
	rows := consumerEvidence{map[string]synthesis.DependencyUse{}, map[string]int{}}
	if p == nil || o.Context == nil {
		return rows
	}
	for _, index := range p.Scopes[id].Uses {
		if index < 0 || index >= len(p.Uses) {
			continue
		}
		u := p.Uses[index]
		if u.Callback || u.Deferred {
			continue
		}
		switch u.Role {
		case synthesis.EffectUse:
			if !slices.ContainsFunc(o.Context.Effects, func(b synthesis.EffectSite) bool { return b.Via == u.Caller.Symbol && b.Site == u.Site }) {
				continue
			}
		case synthesis.ConfigurationUse:
			if u.Field == "" || u.Write || !slices.Contains(o.Evidence, u.Site) {
				continue
			}
		case synthesis.DecisionUse:
			if u.Declaration == nil || *u.Declaration != o.Helper || !slices.Contains(o.Evidence, u.Site) {
				continue
			}
		case synthesis.ResourceUse:
			if u.Caller != p.Scopes[id].Action || !slices.Contains(o.Evidence, u.Site) {
				continue
			}
		default:
			continue
		}
		ref := fmt.Sprintf("u%d", len(rows.rows)+1)
		rows.rows[ref], rows.indexes[ref] = u, index
	}
	return rows
}

func (ev consumerEvidence) validate(p *synthesis.DependencyPlan, id string, roles map[string]string) error {
	if len(roles) != len(ev.rows) {
		return fmt.Errorf("classify each of the %d inspected call references once", len(ev.rows))
	}
	for _, ref := range slices.Sorted(maps.Keys(ev.rows)) {
		u := ev.rows[ref]
		if err := p.CheckUse(id, ev.indexes[ref], roles[ref], u.Caller, u.Site); err != nil {
			return fmt.Errorf("%s: %w. Recheck the caller and the consumed field", ref, err)
		}
	}
	return nil
}

const inspectConsumers = `Inspect the read operations on the selected branch. Call inspect_consumer once for each listed consumer method, using its exact symbol. Only use the read-only facts returned by the tool. Find the first and last consumers in source order. They are the same for a single consumer. Submit the first consumer symbol and the last consumer symbol. Never submit code, values, credentials or expected output.`
const classifyConsumers = `Return roles as a flat dictionary from every listed uN reference to exactly one role. Use "configuration" for access to shared settings consumed at a field, "decision" for a pure subject or key calculation delegated to measured IR, "resource" for acquiring or borrowing a handle, and "effect" for the external reads themselves. Never invent identifiers. Return no prose.`

// One read-only inspection per new branch. Keep the evidence key separate
// from support versions. A missing host primitive prevents reaching this
// function. On restoration, validated classifications are reusable.
func (q *synthesisQueue) reviewConsumers(ctx context.Context, r synthesis.Route, o synthesis.Offer) error {
	if o.Context == nil {
		return nil
	}
	p := q.catalog.Dependencies
	if err := p.CheckBranch(r.ID, o); err != nil {
		return err
	}
	ev := consumerRows(p, r.ID, o)
	if len(ev.rows) == 0 || len(ev.rows) > 48 {
		return fmt.Errorf("need 1 to 48 bounded pinned consumer observations")
	}
	key := synthesisHash(p.Version, p.Digest, r.ID, p.Scopes[r.ID].Action, o.Branch(), ev.rows, inspectConsumers, classifyConsumers)
	file := filepath.Join(".boundaries", "dependencies", synthesisHash(r.ID)+".json")
	var saved dependencyReview
	if data, err := os.ReadFile(q.m.Path(file)); err == nil && synthesis.StrictJSON(data, &saved) == nil && key == saved.Evidence && ev.validate(p, r.ID, saved.Roles) == nil {
		q.opts.report("dependencies", "Reusing %d checked dependency uses for %s", len(ev.rows), r.ID)
		return nil
	}
	if q.replayingDriver() {
		return fmt.Errorf("missing verified dependency review for %s", r.ID)
	}
	// Copy only symbolic facts. No opaque handles, callbacks, option values,
	// fixtures, expected answers, or unchecked source fragments reach DSPi.
	consumers := map[string]map[string]synthesis.DependencyUse{}
	rows := map[string]synthesis.DependencyUse{}
	for ref, u := range ev.rows {
		u.Role = ""
		if consumers[u.Caller.Symbol] == nil {
			consumers[u.Caller.Symbol] = map[string]synthesis.DependencyUse{}
		}
		consumers[u.Caller.Symbol][ref] = u
		rows[ref] = u
	}
	var catalog []any
	var targets []string
	for _, b := range o.Context.Effects {
		if !slices.Contains(targets, b.Via) {
			targets = append(targets, b.Via)
			catalog = append(catalog, map[string]any{"consumer": b.Via, "site": b.Site})
		}
	}
	seen := map[string]bool{}
	tool := dspy.Tool("inspect_consumer", "Inspect one exact consumer symbol and its caller sites. No execution.", dspy.Args{"symbol": "string"}, func(args map[string]any) (any, error) {
		sym, _ := args["symbol"].(string)
		if !slices.Contains(targets, sym) {
			return nil, fmt.Errorf("use one of %s", strings.Join(targets, ", "))
		}
		var via []synthesis.CallSite
		for _, u := range p.For(r.ID) {
			if u.Caller == p.Scopes[r.ID].Action && u.Declaration != nil && u.Declaration.Symbol == sym {
				via = append(via, u.Site)
			}
		}
		seen[sym] = true
		return map[string]any{"action": r.Action, "calls": via, "uses": consumers[sym], "setup": consumers[r.Action]}, nil
	})
	task := fmt.Sprintf("Review %s %s. Consumers: %s. Compare the calls in the action by source line. Return exact symbols.", r.ID, o.Branch(), strings.Join(targets, ", "))
	validate := func(answer dspi.Prediction) error {
		if len(seen) != len(targets) || strings.TrimSpace(answer.Text("first")) != targets[0] || strings.TrimSpace(answer.Text("last")) != targets[len(targets)-1] {
			return fmt.Errorf("inspect each listed consumer and follow the calls in the action in source order")
		}
		return nil
	}
	if err := synthesisAgentWithCatalog(ctx, q.opts, "dependencies", r.ID, "first: str, last: str", inspectConsumers, task, catalog, []dspi.Tool{tool}, max(5, q.steps), validate); err != nil {
		return err
	}
	var review dependencyReview
	if err := synthesisPredict(ctx, q.opts, "dependencies", r.ID, "roles: dict[str, str]", classifyConsumers, rows, []string{"roles"}, func(data []byte) error {
		review = dependencyReview{}
		if err := synthesis.StrictJSON(data, &review); err != nil {
			return err
		}
		return ev.validate(p, r.ID, review.Roles)
	}); err != nil {
		return err
	}
	review.Planner = q.opts.ReviewPlanner
	if review.Planner == "" {
		review.Planner = "react"
	}
	review.Evidence = key
	if err := checkOraclePin(q.m, q.pin); err != nil {
		return err
	}
	q.opts.report("dependencies", "Validated %d pinned uses for %s", len(review.Roles), r.ID)
	return synthesisJSON(q.m, file, review)
}
