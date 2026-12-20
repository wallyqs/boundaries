package learn

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
)

// PublishedRule comes from the publisher after acceptance. A proposal,
// failed attempt, staged rule or model's claim cannot generate this event.
type PublishedRule struct {
	Dependencies map[string][]DependencyStep `json:"dependencies_by_caller,omitempty"`
	ID           string                      `json:"sha256"`
	Callers      []string                    `json:"callers"`
	Acquired     bool                        `json:"acquired"`
	Programs     map[string][]string         `json:"reductions_by_caller,omitempty"`
}

// AutonomyTotals is a projection of the publication ledger. Rule reuse
// is useful even when assistance or recovery disqualifies every caller.
type AutonomyTotals struct {
	Initial     int                 `json:"starting_actions"`
	Installed   int                 `json:"verified_actions"`
	Comparisons int                 `json:"comparisons"`
	New         int                 `json:"new_rule_actions"`
	Existing    int                 `json:"existing_rule_actions"`
	Assisted    int                 `json:"externally_assisted"`
	Recovered   int                 `json:"recoveries"`
	Unknown     int                 `json:"unknown"`
	Rules       map[string][]string `json:"callers_by_rule"`
	Complete    bool                `json:"attribution_complete"`
}

type WorkAttribution struct {
	Totals       *AutonomyTotals    `json:"totals,omitempty"`
	FirstRun     string             `json:"first_run"`
	Started      time.Time          `json:"started"`
	Private      bool               `json:"private_trial"`
	Baseline     AuthoritySnapshot  `json:"baseline"`
	RunStart     AuthoritySnapshot  `json:"run_start"`
	Current      AuthoritySnapshot  `json:"current"`
	Initial      AcceptedActions    `json:"initial"`
	Installed    AcceptedActions    `json:"installed"`
	Known        []string           `json:"known_actions"`
	Ledger       []AttributionEvent `json:"ledger,omitempty"`
	Additions    []AttributedAction `json:"additions,omitempty"`
	Changes      int                `json:"implementation_changes"`
	Steering     int                `json:"steering"`
	Selections   int                `json:"scope_selections"`
	Restarts     int                `json:"restarts"`
	SinceChange  int                `json:"since_change"`
	Repairs      int                `json:"automatic_repairs"`
	Missing      []string           `json:"incomplete,omitempty"`
	Prerequisite string             `json:"next_prerequisite,omitempty"`
}

type AttributionEvent struct {
	At      time.Time         `json:"at"`
	Run     string            `json:"run_id"`
	Kind    string            `json:"kind"`
	Author  string            `json:"reported_author,omitempty"`
	Changed []string          `json:"components,omitempty"`
	Before  map[string]string `json:"before,omitempty"`
	After   map[string]string `json:"after,omitempty"`
	Actions []string          `json:"actions,omitempty"`
	Receipt string            `json:"receipt_sha256,omitempty"`
}

type AttributedAction struct {
	Dependencies []DependencyStep `json:"dependencies,omitempty"`
	Action       string           `json:"action"`
	Origin       string           `json:"origin"`
	Rule         string           `json:"rule_sha256,omitempty"`
	Programs     []string         `json:"reductions,omitempty"`
	Run          string           `json:"run_id"`
	Receipt      string           `json:"receipt_sha256"`
}

const (
	recoveredAction = "recovery"
	oldRuleAction   = "existing rule"
	newRuleAction   = "new rule"
	assistedAction  = "externally assisted"
	unknownAction   = "unknown"
)

func (a *WorkAttribution) gap(issue string) {
	if !slices.Contains(a.Missing, issue) {
		a.Missing = append(a.Missing, issue)
	}
}

func (a *WorkAttribution) log(e AttributionEvent) {
	// Full events are archived per run. Bound the live state, even if
	// the operator restarts an idle worker thousands of times.
	if len(a.Ledger) >= 1024 {
		a.Ledger = slices.Clone(a.Ledger[512:])
	}
	a.Ledger = append(a.Ledger, e)
}

func (a *WorkAttribution) intervene(run string, at time.Time, kind string, ids []string) {
	switch kind {
	case "restart":
		a.Restarts++
	case "steering":
		a.Steering++
	case "selected scope":
		a.Selections++
	case "driver or permissions changed", "driver changed":
		// The component diff is recorded once by observeAuthority.
		return
	case "external publication":
		a.Known = append(a.Known, except(ids, a.Known)...)
	default:
		a.Steering++
	}
	a.log(AttributionEvent{At: at, Run: run, Kind: kind, Actions: slices.Clone(ids)})
}

func (w *workMeter) startAttribution(at time.Time, prior *WorkSummary, readErr error, uncertain bool) {
	s := &w.summary
	var a *WorkAttribution
	if prior != nil {
		a = prior.Attribution
	}
	if a == nil || a.FirstRun == "" {
		a = &WorkAttribution{FirstRun: s.RunID, Started: at, Initial: s.Run.Initial, Known: slices.Clone(s.Run.Initial.IDs)}
		if prior != nil {
			a.log(AttributionEvent{At: at, Run: s.RunID, Kind: "previous attribution unavailable"})
		}
		if readErr != nil && !os.IsNotExist(readErr) {
			a.gap("prior evidence unreadable")
		}
	} else if prior != nil {
		if !prior.Closed {
			a.gap("previous run ended without attribution checkpoint")
		}
		if prior.Pin != s.Pin {
			a.gap("oracle pin changed")
			a.intervene(s.RunID, at, "restart", nil)
		}
	}
	s.Attribution = a
	if trial, err := loadTrialBasis(w.project); err == nil && trial != nil {
		a.Private = true
		a.Known = append(a.Known, except(trial.Recovered, a.Known)...)
	}
	if uncertain || s.Run.Initial.Receipt == "" {
		a.gap("starting receipt unavailable")
	}
	a.Installed = s.Run.Initial
	a.Known = append(a.Known, except(s.Run.Initial.IDs, a.Known)...)
	if uncertain {
		if c, err := synthesis.ReadCatalog(w.project.Path(synthesis.RoutesPath)); err == nil {
			a.Known = append(a.Known, except(actionIDs(c), a.Known)...)
		}
	}
	w.observeAuthority(at, true)
	a.RunStart = a.Current
	if a.FirstRun == s.RunID {
		a.Baseline = a.Current
	}
}

// Only changed components are retained with each event. Fingerprints
// immediately before shutdown become the next invocation's starting point.
func (w *workMeter) observeAuthority(at time.Time, between bool) {
	a := w.summary.Attribution
	if a == nil || w.project == nil {
		return
	}
	w.scanned = at
	current := authoritySnapshot(w.project)
	a.observe(current, w.summary.RunID, at, between, w.changeAuthor)
}
func (a *WorkAttribution) observe(current AuthoritySnapshot, run string, at time.Time, between bool, author string) {
	for _, k := range current.Missing {
		a.gap(k)
	}
	if a.Current.Inputs != nil {
		old, next := maps.Clone(a.Current.Inputs), maps.Clone(current.Inputs)
		if between {
			for k, v := range a.Current.Derived {
				old["derived "+k] = v
			}
			for k, v := range current.Derived {
				next["derived "+k] = v
			}
		}
		keys := slices.Sorted(maps.Keys(old))
		keys = append(keys, except(slices.Sorted(maps.Keys(next)), keys)...)
		e := AttributionEvent{At: at, Run: run, Before: map[string]string{}, After: map[string]string{}, Kind: "implementation changed during work"}
		if between {
			e.Kind = "implementation changed between runs"
		}
		for _, k := range keys {
			if old[k] != next[k] {
				e.Changed = append(e.Changed, k)
				e.Before[k], e.After[k] = old[k], next[k]
			}
		}
		if len(e.Changed) > 0 {
			e.Author = "unattributed"
			if author == "codex" || author == "human" || author == "other" {
				e.Author = author
			}
			a.log(e)
			a.Changes++
			a.SinceChange = 0
		}
	} else if a.FirstRun != run {
		a.gap("prior fingerprint unavailable")
	}
	a.Current = current
}

func (a *WorkAttribution) publish(run string, at time.Time, next AcceptedActions, rules []PublishedRule) {
	if a.Installed.Receipt == next.Receipt {
		return
	}
	added := except(next.IDs, a.Installed.IDs)
	a.Installed = next
	if len(added) == 0 {
		return
	}
	a.log(AttributionEvent{At: at, Run: run, Kind: "publication", Actions: added, Receipt: next.Receipt})
	for _, id := range added {
		item := AttributedAction{Action: id, Origin: oldRuleAction, Run: run, Receipt: next.Receipt}
		for _, rule := range rules {
			if !slices.Contains(rule.Callers, id) {
				continue
			}
			if !validFingerprint(rule.ID) || item.Rule != "" {
				a.gap("ambiguous rule receipt")
				continue
			}
			item.Rule = rule.ID
			item.Dependencies = slices.Clone(rule.Dependencies[id])
			for _, key := range rule.Programs[id] {
				if !validFingerprint(key) {
					a.gap("unverified procedure id")
					continue
				}
				if !slices.Contains(item.Programs, key) {
					item.Programs = append(item.Programs, key)
				}
			}
			if rule.Acquired || slices.ContainsFunc(a.Additions, func(v AttributedAction) bool { return v.Rule == rule.ID && v.Origin == newRuleAction }) {
				item.Origin = newRuleAction
			}
		}
		// Recovery always removes credit, including after a rollback or an
		// independent trial which deliberately withholds a solved binding.
		switch {
		case slices.Contains(a.Known, id):
			item.Origin = recoveredAction
		case len(a.Missing) > 0 || a.Current.Inputs == nil:
			item.Origin = unknownAction
		case a.Changes > 0 || a.Steering > 0 || a.Selections > 0 || a.Restarts > 0:
			item.Origin = assistedAction
		}
		a.Additions = append(a.Additions, item)
		if item.Origin != recoveredAction {
			a.Known = append(a.Known, id)
			if item.Origin != unknownAction {
				a.SinceChange++
			}
		}
	}
}

// Count distinct currently installed actions. A recheck, a lost binding
// and a subsequent reinstallation cannot each earn credit.
func (a *WorkAttribution) counts() (map[string]int, map[string]int) {
	out, rules := map[string]int{}, map[string]int{}
	seen := map[string]bool{}
	for _, v := range a.Additions {
		if !slices.Contains(a.Installed.IDs, v.Action) || seen[v.Action] {
			continue
		}
		seen[v.Action] = true
		out[v.Origin]++
		if v.Origin == newRuleAction {
			rules[v.Rule]++
		}
	}
	return out, rules
}

// ProcedureReuse reports a verified mapping, never additional actions.
func (a *WorkAttribution) ProcedureReuse() map[string][]string {
	all := map[string][]string{}
	for _, v := range a.Additions {
		if !slices.Contains(a.Installed.IDs, v.Action) {
			continue
		}
		for _, key := range v.Programs {
			if !slices.Contains(all[key], v.Action) {
				all[key] = append(all[key], v.Action)
			}
		}
	}
	maps.DeleteFunc(all, func(_ string, ids []string) bool { return len(ids) < 2 })
	return all
}

func (a *WorkAttribution) Progress() *AutonomyTotals {
	if a == nil {
		return nil
	}
	c, _ := a.counts()
	t := &AutonomyTotals{Initial: len(a.Initial.IDs), Installed: len(a.Installed.IDs), Comparisons: a.Installed.Cases,
		New: c[newRuleAction], Existing: c[oldRuleAction], Assisted: c[assistedAction], Recovered: c[recoveredAction],
		Unknown: c[unknownAction], Rules: map[string][]string{}, Complete: len(a.Missing) == 0}
	// Map each current action to its latest receipt, even if a later
	// recovery changed the mapping. Retain the original source of credit.
	seen := map[string]bool{}
	for _, v := range slices.Backward(a.Additions) {
		if !slices.Contains(a.Installed.IDs, v.Action) || seen[v.Action] {
			continue
		}
		seen[v.Action] = true
		if validFingerprint(v.Rule) {
			t.Rules[v.Rule] = append(t.Rules[v.Rule], v.Action)
		}
	}
	for k := range t.Rules {
		slices.Sort(t.Rules[k])
	}
	return t
}

// Panel is shared by the text report and the terminal. Keep the total
// rule count distinct from credit for learning those rules unaided.
func (a *WorkAttribution) Panel() []string {
	p := a.Progress()
	if p == nil {
		return nil
	}
	name := "Installed"
	if a.Private {
		name = "Private trial"
	}
	lines := []string{fmt.Sprintf("%s  %d → %d · %d cases", name, p.Initial, p.Installed, p.Comparisons)}
	if !p.Complete {
		lines = append(lines, "Attribution incomplete · credit unknown")
	} else {
		lines = append(lines, fmt.Sprintf("%d rules · %d assisted · %d autonomous", len(p.Rules), p.Assisted, p.New))
	}
	lines = append(lines, fmt.Sprintf("%d repairs · %d edits · %d restarts", a.Repairs, a.Changes, a.Restarts))
	return lines
}

func (a *WorkAttribution) Brief() string {
	if a == nil {
		return "Attribution unknown"
	}
	c, r := a.counts()
	prefix := "Installed"
	if a.Private {
		prefix = "Private trial"
	}
	if len(a.Missing) > 0 {
		return prefix + " · attribution incomplete"
	}
	if c[newRuleAction] == 0 {
		return fmt.Sprintf("%s · %d assisted · %d recovered · %d external changes", prefix, c[assistedAction], c[recoveredAction], a.Changes)
	}
	return fmt.Sprintf("%s · +%d from %d new rules · %d recovered · %d external changes", prefix, c[newRuleAction], len(r), c[recoveredAction], a.Changes)
}

func (a *WorkAttribution) Lines(s *WorkSummary) []string {
	c, _ := a.counts()
	stats := a.Progress()
	rules := stats.Rules
	out := []string{a.Brief(), fmt.Sprintf("Autonomy window %s · %d installed · %d existing rule · %d assisted · %d unknown", a.FirstRun, len(a.Installed.IDs), c[oldRuleAction], c[assistedAction], c[unknownAction]),
		fmt.Sprintf("%d implementation changes · %d steering · %d selections · %d restarts · %d repairs", a.Changes, a.Steering, a.Selections, a.Restarts, a.Repairs)}
	out = append(out, a.Panel()[:2]...)
	if len(a.Missing) > 0 {
		out = append(out, "Attribution gaps · "+strings.Join(a.Missing, ", "))
	}
	if a.Changes > 0 {
		n := c[newRuleAction] + c[assistedAction] + c[oldRuleAction]
		out = append(out, fmt.Sprintf("%.2f additions per implementation change · %d since last change", float64(n)/float64(a.Changes), a.SinceChange))
	}
	for _, key := range slices.Sorted(maps.Keys(rules)) {
		out = append(out, fmt.Sprintf("Rule %.12s · %d verified callers · %s", key, len(rules[key]), strings.Join(rules[key], ", ")))
	}
	for _, item := range a.Additions {
		if len(item.Dependencies) < 2 || !slices.Contains(a.Installed.IDs, item.Action) {
			continue
		}
		measured := 0
		for _, s := range item.Dependencies {
			if s.Order > 0 {
				measured++
			}
		}
		out = append(out, fmt.Sprintf("%s · %s · %d/%d measured in its publishing run · %s", item.Action, item.Origin, measured, len(item.Dependencies), dependencyPath(item.Dependencies)))
	}
	reuse := a.ProcedureReuse()
	for _, key := range slices.Sorted(maps.Keys(reuse)) {
		out = append(out, fmt.Sprintf("Shared procedure %.12s · %s", key, strings.Join(reuse[key], ", ")))
	}
	if s != nil && s.Window.Start.Equal(a.Started) {
		out = append(out, fmt.Sprintf("Time waiting for work · %s", time.Duration(s.Window.StageMS["waiting"])*time.Millisecond))
		if n := c[newRuleAction]; n > 0 {
			if s.Window.USD != nil && len(s.Window.Gaps) == 0 {
				out = append(out, fmt.Sprintf("Model cost per new-rule action · $%.5f", *s.Window.USD/float64(n)))
			} else {
				out = append(out, "Model cost per new-rule action unavailable")
			}
		}
	}
	for _, e := range slices.Backward(a.Ledger) {
		if len(e.Changed) > 0 {
			out = append(out, fmt.Sprintf("Last %s · %s · %s", e.Kind, e.Author, strings.Join(e.Changed, ", ")))
			break
		}
	}
	if a.Prerequisite != "" {
		out = append(out, "Next prerequisite · "+a.Prerequisite)
	}
	return out
}
