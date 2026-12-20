package learn

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/dspi/dspy"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const discoveryPageSize = 12

// Short prepared statements can be inspected in the initial ReAct input.
// Keep the complete pinned expression with its ID. Truncated or omitted
// candidates still need a separate source read before submission.
func discoveryShortlist(source *sourceIndex, choices []discoveryChoice) string {
	const maxExcerpt = 512
	remaining := 4096
	var page strings.Builder
	page.WriteString("\nEligible declarations on the first page:")
	for _, choice := range choices[:min(len(choices), discoveryPageSize)] {
		fmt.Fprintf(&page, "\n- candidate_id=%q symbol=%q", choice.ID, choice.Symbol)
		if choice.PreparedInputs {
			page.WriteString(" (prepared_inputs)")
		}
		if choice.Statement {
			page.WriteString(" (statement)")
		}
		if choice.hypothesis != "" {
			fmt.Fprintf(&page, " unverified_test_idea=%q", choice.hypothesis)
		}
		if !choice.PreparedInputs || !choice.Statement || choice.Line < 1 || choice.end < choice.Line ||
			(choice.caseHeaders == "" && choice.end-choice.Line >= 8) || choice.end > len(source.files[choice.Source]) {
			continue
		}
		excerpt := choice.condition
		if choice.caseHeaders != "" {
			excerpt = choice.caseHeaders
		} else if excerpt == "" {
			excerpt = strings.TrimSpace(strings.Join(source.files[choice.Source][choice.Line-1:choice.end], "\n"))
		}
		if excerpt == "" || len(excerpt) > maxExcerpt {
			continue
		}
		quoted := strconv.Quote(excerpt)
		if len(quoted) > remaining {
			continue
		}
		fmt.Fprintf(&page, " pinned_source=%s", quoted)
		choice.readSource(source)
		remaining -= len(quoted)
	}
	return page.String()
}

type discoveryChoice struct {
	ActionProjection bool   `json:"action_projection,omitempty"`
	ID               string `json:"candidate_id"`
	Symbol           string `json:"symbol"`
	Source           string `json:"source"`
	Line             int    `json:"line"`
	Signature        string `json:"probe_signature,omitempty"`
	Extend           bool   `json:"extend,omitempty"`
	PreparedInputs   bool   `json:"prepared_inputs,omitempty"`
	Statement        bool   `json:"statement,omitempty"`
	end              int
	condition        string
	caseHeaders      string
	inputs           [][]json.RawMessage
	probed           bool
	small            bool
	fallback         bool
	hypothesis       string
	design           *probeReadiness
}

// Fallback patterns apply only to indexed Go sources. Resolve them against
// the same pin as the primary shortlist, never the live filesystem.
func fallbackSource(scope *gate.MilestoneDiscovery, filename string) bool {
	if len(scope.FallbackPaths) == 0 || path.Ext(filename) != ".go" || strings.HasSuffix(filename, "_test.go") || slices.Contains(scope.Paths, filename) {
		return false
	}
	return slices.ContainsFunc(scope.FallbackPaths, func(pattern string) bool {
		matched, _ := path.Match(pattern, filename)
		return matched
	})
}

// A nil result preserves free-form discovery for non-Go oracles. An empty
// result means the selected Go source has no declarations left to propose.
func discoveryChoices(source *sourceIndex, c *contract.Contract, opts Options, targets []string, bindings map[string]string, oracleBindings map[string]bool) []discoveryChoice {
	reviewed := make(map[string]bool)
	probed := make(map[string]*contract.Symbol)
	for _, symbol := range c.Symbols {
		for _, claim := range symbol.Targets {
			if claim != nil && (claim.Status == contract.Implemented || claim.Status == contract.Unsupported) {
				reviewed[symbol.ID] = true
			}
		}
		if plannedOnAllTargets(symbol, targets) {
			probed[symbol.ID] = symbol
		}
	}
	var choices []discoveryChoice
	for _, filename := range source.paths {
		extra := fallbackSource(opts.discovery, filename)
		if len(opts.discovery.Paths) > 0 && !slices.Contains(opts.discovery.Paths, filename) && !extra {
			continue
		}
		if path.Ext(filename) != ".go" {
			return nil
		}
		if strings.HasSuffix(filename, "_test.go") {
			continue
		}
		if choices == nil {
			choices = []discoveryChoice{}
		}
		for _, declaration := range source.goDecls[filename] {
			symbol := declaration.Symbol
			covered := func(id string) bool {
				_, bound := bindings[FuncNameFor(id)]
				return bound || oracleBindings[filename+":"+id] || reviewed[id]
			}
			if covered(symbol) {
				continue
			}
			registered := probed[symbol]
			// A verified parent already covers its parts. Finish any probes
			// registered earlier, even if the parent was learned meanwhile.
			if parent := declaration.statement.parent; parent != "" && registered == nil && covered(parent) {
				continue
			}
			if registered == nil && declaration.AcceptanceOnly {
				continue
			}
			choice := discoveryChoice{
				ID: fmt.Sprintf("%s:%d", filename, declaration.Line), Symbol: symbol,
				Source: filename, Line: declaration.Line, small: declaration.Small,
				Statement: declaration.statement.parent != "", end: declaration.statement.end,
				condition:   declaration.statement.condition,
				caseHeaders: declaration.statement.caseHeaders,
				fallback:    extra,
			}
			if registered != nil {
				choice.probed, choice.Signature = true, registered.Signature
			}
			choices = append(choices, choice)
		}
	}
	slices.SortStableFunc(choices, func(a, b discoveryChoice) int {
		if a.probed != b.probed {
			if a.probed {
				return -1
			}
			return 1
		}
		first, second := slices.Index(opts.discovery.Prefer, a.Symbol), slices.Index(opts.discovery.Prefer, b.Symbol)
		if first >= 0 || second >= 0 {
			if first < 0 {
				return 1
			}
			if second < 0 {
				return -1
			}
			return first - second
		}
		switch {
		case a.small == b.small:
			return 0
		case a.small:
			return -1
		default:
			return 1
		}
	})
	return choices
}

// The planner handles open choices, user guidance and missing inputs. Once work
// has a source-backed milestone with prepared inputs for every eligible
// member, it can consume the live shortlist in priority order, one at a time.
func usePreparedChoice(m *manifest.Manifest, opts Options, choices []discoveryChoice, group string) bool {
	if opts.workRun == nil || opts.discovery == nil || len(opts.goalSymbols) != 0 ||
		strings.TrimSpace(opts.steeringGuidance) != "" || len(choices) == 0 {
		return false
	}
	if len(choices) > 1 && (group == "" || !opts.consumePrepared) {
		return false
	}
	for _, c := range choices {
		if !c.PreparedInputs {
			return false
		}
		if c.probed {
			if len(c.inputs) == 0 {
				return false
			}
		} else if m.Goal == nil || m.Goal.AdapterRepair == nil || m.Goal.AdapterRepair.Prepare == nil {
			return false
		}
	}
	return true
}

func (c discoveryChoice) proposal(source *sourceIndex, claims *contract.Contract) (*milestoneProposal, error) {
	c.readSource(source)
	raw, err := json.Marshal(milestoneProposal{
		Title: "Extract " + c.Symbol,
		Candidates: []milestoneCandidate{{
			Symbol: c.Symbol, Source: c.Source, Line: c.Line, AcceptanceCases: c.inputs,
			Reason: fmt.Sprintf("The project probe provides inputs for %s at %s:%d.", c.Symbol, c.Source, c.Line),
		}},
	})
	if err != nil {
		return nil, err
	}
	plan, err := validateProposal(raw, source, claims)
	if err != nil {
		return nil, err
	}
	candidate := plan.Candidates[0]
	if candidate.Symbol != c.Symbol || candidate.Line != c.Line || len(candidate.AcceptanceCases) != len(c.inputs) {
		return nil, fmt.Errorf("prepared probe no longer matches the inspected source or input rows")
	}
	return plan, nil
}

func discoveryTools(source *sourceIndex, choices []discoveryChoice) []dspi.Tool {
	return []dspi.Tool{
		dspy.Tool("list_candidates", "List eligible declarations. Use a symbol or path substring as query, or an empty string. Pass the last candidate_id as after for the next page with the same query.", dspy.Args{"query": "string", "after": "string"}, func(args map[string]any) (any, error) {
			query, _ := args["query"].(string)
			after, _ := args["after"].(string)
			query = strings.ToLower(query)
			var page []discoveryChoice
			for _, choice := range choices {
				if !strings.Contains(strings.ToLower(choice.Symbol+" "+choice.Source), query) {
					continue
				}
				if after != "" {
					if choice.ID == after {
						after = ""
					}
					continue
				}
				if len(page) == discoveryPageSize {
					return map[string]any{"candidates": page, "next_after": page[len(page)-1].ID}, nil
				}
				page = append(page, choice)
			}
			return map[string]any{"candidates": page}, nil
		}),
		dspy.Tool("read_oracle_candidate", "Read the pinned declaration for an eligible candidate_id before submitting it.", dspy.Args{"candidate_id": "string"}, func(args map[string]any) (any, error) {
			id, _ := args["candidate_id"].(string)
			at := slices.IndexFunc(choices, func(choice discoveryChoice) bool { return choice.ID == id })
			if at < 0 {
				return nil, fmt.Errorf("choose a candidate_id from list_candidates")
			}
			choice := choices[at]
			excerpt := choice.readSource(source)
			return map[string]any{"candidate": choice, "excerpt": excerpt}, nil
		}),
	}
}

func (c discoveryChoice) readSource(source *sourceIndex) string {
	if c.caseHeaders != "" {
		// Mark the switch, never the uninspected actions inside it.
		source.readRange(c.Source, c.Line, c.Line)
		return fmt.Sprintf("%d case selection only: %s", c.Line, c.caseHeaders)
	}
	end := c.Line + 59
	if c.Statement {
		end = c.end
	}
	excerpt := source.readRange(c.Source, c.Line, end)
	if c.condition != "" {
		return fmt.Sprintf("%d boolean condition only: %s", c.Line, c.condition)
	}
	return excerpt
}
