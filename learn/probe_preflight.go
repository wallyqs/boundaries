package learn

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/proc"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

var errDiscoveryCapabilities = errors.New("remaining probe candidates need additional adapter capabilities")
var errDesignPending = fmt.Errorf("%w: a project design is available", errDiscoveryCapabilities)
var errDiscoveryDeferred = errors.New("remaining Go declarations are deferred in this pass")
var errProbeQuery = errors.New("oracle probe query failed")

type probeReadiness struct {
	Composition     *probeComposition   `json:"composition,omitempty"`
	Ready           bool                `json:"ready"`
	PreparedInputs  bool                `json:"prepared_inputs,omitempty"`
	Capability      string              `json:"capability,omitempty"`
	Design          string              `json:"design,omitempty"`
	Diagnostic      string              `json:"diagnostic,omitempty"`
	DraftFamily     string              `json:"draft_family,omitempty"`
	AcceptanceCases [][]json.RawMessage `json:"acceptance_cases,omitempty"`
	AdditionalCases [][]json.RawMessage `json:"additional_cases,omitempty"`
	symbol          string
}

type probePreflightCache struct {
	version string
	results map[string]probeReadiness
}

// probeResults shares the adapter's read-only preflight with discovery planning.
func probeResults(ctx context.Context, m *manifest.Manifest, opts Options, digest string, choices []discoveryChoice) (map[string]probeReadiness, error) {
	cache := opts.probePreflight
	if cache == nil {
		cache = &probePreflightCache{}
	}
	version := digest + ":" + adapterSupportVersion(m)
	if cache.version != version {
		cache.version = version
		cache.results = make(map[string]probeReadiness)
	}
	var unchecked []discoveryChoice
	for _, choice := range choices {
		if _, ok := cache.results[choice.ID]; !ok {
			unchecked = append(unchecked, choice)
		}
	}
	if len(unchecked) > 0 {
		var report map[string]probeReadiness
		err := runProbeQuery(ctx, m, m.Goal.AdapterRepair.Preflight, unchecked, &report)
		if err != nil {
			return cache.results, err
		}
		for _, choice := range unchecked {
			r := report[choice.ID]
			if r.DraftFamily != "" {
				r.symbol = choice.Symbol
			}
			cache.results[choice.ID] = r
		}
	}
	return cache.results, nil
}

// assessProbe classifies one candidate without installing an adapter. An
// empty status keeps unprepared fallback declarations outside the scope.
func assessProbe(choice *discoveryChoice, result probeReadiness, skip map[string]bool) (status, reason string) {
	prepared := result.Ready && result.PreparedInputs && (!choice.probed || len(result.AcceptanceCases) != 0)
	switch {
	case choice.fallback && !prepared:
		return "", ""
	case skip[choice.Symbol]:
		return "deferred", "deferred by work controls"
	case choice.Statement && !prepared:
		return "adapter", "a prepared statement probe"
	case choice.probed || result.Ready:
		choice.PreparedInputs = result.PreparedInputs && !choice.probed
		if choice.probed && len(result.AcceptanceCases) > 0 {
			// Reuse scaffold inputs if an earlier run installed the adapter
			// and stopped before finishing the binding.
			input, err := json.Marshal(result.AcceptanceCases)
			if err != nil || oracle.ValidateProbeInput(input) != nil ||
				validateAdapterRows(&contract.Symbol{Signature: choice.Signature}, result.AcceptanceCases) != nil {
				return "adapter", "valid prepared rows"
			}
			choice.PreparedInputs, choice.inputs = true, result.AcceptanceCases
		}
		return "ready", ""
	case result.Capability != "":
		return "adapter", result.Capability
	default:
		return "repair", "probe support has not been classified"
	}
}

// Only a live project preflight can offer a design. Saved plans and model
// output cannot opt in, expand the discovery scope or replace a ready probe.
func (opts Options) assessDiscoveryProbe(m *manifest.Manifest, choice *discoveryChoice, result probeReadiness) (string, string) {
	status, reason := assessProbe(choice, result, opts.discoverySkip)
	if status != "adapter" || choice.probed || choice.fallback || choice.Statement ||
		opts.discovery == nil || !opts.discovery.AfterAcceptance ||
		m.Goal == nil || m.Goal.AdapterRepair == nil || m.Goal.AdapterRepair.Design == nil ||
		strings.TrimSpace(result.Design) == "" || len(result.Design) > 8192 {
		return status, reason
	}
	if opts.designFailures[choice.Symbol].Design {
		return "adapter", reason + " (design attempts exhausted)"
	}
	choice.design = &result
	return "repair", "design a probe for " + reason
}

// selectProbeCandidates uses the project adapter's read-only assessment.
// Unclassified candidates remain available for model repair.
func selectProbeCandidates(ctx context.Context, m *manifest.Manifest, opts Options, digest string, choices []discoveryChoice) ([]discoveryChoice, error) {
	if len(choices) == 0 {
		return nil, errDiscoveryExhausted
	}
	if m.Goal == nil || m.Goal.AdapterRepair == nil || m.Goal.AdapterRepair.Preflight == nil {
		if slices.ContainsFunc(choices, func(choice discoveryChoice) bool { return choice.fallback }) {
			return nil, fmt.Errorf("fallback paths require probe preflight")
		}
		if len(opts.discoverySkip) > 0 {
			choices = slices.DeleteFunc(slices.Clone(choices), func(c discoveryChoice) bool { return opts.discoverySkip[c.Symbol] })
			if len(choices) == 0 {
				return nil, errDiscoveryDeferred
			}
		}
		if selected := opts.preferredDiscovery(choices); selected != nil {
			return selected, nil
		}
		return choices, nil
	}
	results, err := probeResults(ctx, m, opts, digest, choices)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if slices.ContainsFunc(choices, func(choice discoveryChoice) bool { return choice.fallback }) {
			return nil, fmt.Errorf("probe preflight for fallback paths: %w", err)
		}
		if opts.workRunID != "" {
			// An unavailable inspector is not evidence that an adapter is
			// missing. Let work retry instead of asking the model to edit it.
			return nil, err
		}
		opts.diagnostic("", "Probe preflight unavailable: %v", err)
	}
	var ready, statements, expanded, unclassified, designs []discoveryChoice
	var blocked []string
	deferred := 0
	for _, choice := range choices {
		status, reason := opts.assessDiscoveryProbe(m, &choice, results[choice.ID])
		switch status {
		case "deferred":
			deferred++
		case "adapter":
			blocked = append(blocked, choice.Symbol+" needs "+reason)
		case "ready":
			if choice.fallback {
				expanded = append(expanded, choice)
			} else if choice.Statement && !choice.probed {
				statements = append(statements, choice)
			} else {
				ready = append(ready, choice)
			}
		case "repair":
			if choice.design == nil {
				unclassified = append(unclassified, choice)
			} else if opts.workRunID != "" {
				designs = append(designs, choice)
			} else {
				blocked = append(blocked, choice.Symbol+" needs work to "+reason)
			}
		}
	}
	// Report every eligible candidate in this scope before narrowing to the
	// current priority tier, preferred symbol, or proposed milestone.
	total := len(ready) + len(statements) + len(expanded)
	summary := "no ready candidates"
	if total != 0 {
		summary = fmt.Sprintf("%d ready", total)
		if len(expanded) > 0 {
			summary += fmt.Sprintf(" (%d in fallback paths)", len(expanded))
		}
	} else if len(opts.verifiedProbes) > 0 {
		// The next step can still measure new cases on earlier bindings.
		summary = "0 ready for new bindings"
	}
	opts.report("plan", "Probe preflight found %s, %d eligible for repair, %d needing adapter support, %d deferred", summary, len(unclassified)+len(designs), len(blocked), deferred)
	if selected := opts.preferredDiscovery(ready, statements, expanded); selected != nil {
		return selected, nil
	}
	if len(ready) == 0 && len(statements) != 0 {
		opts.report("plan", "Ready to measure %d statement(s) inside pinned Go functions", len(statements))
		ready = statements
	}
	if len(ready) == 0 && len(expanded) != 0 {
		opts.report("discovery", "No ready probes in the primary scope. Found %d prepared candidate(s) in fallback paths", len(expanded))
		ready = expanded
	}
	if len(ready) > 0 {
		return ready, nil
	}
	if len(unclassified) == 0 && len(designs) > 0 {
		if !opts.designPass {
			return nil, errDesignPending
		}
		if selected := opts.preferredDiscovery(designs); selected != nil {
			return selected, nil
		}
		return designs, nil
	}
	if len(unclassified) == 0 && len(blocked) != 0 {
		return nil, fmt.Errorf("%w: %s", errDiscoveryCapabilities, strings.Join(blocked[:min(len(blocked), 4)], ", "))
	}
	if len(unclassified) == 0 {
		if deferred > 0 {
			return nil, errDiscoveryDeferred
		}
		return nil, errDiscoveryExhausted
	}
	return unclassified, nil
}

// Apply explicit steering after preflight. A preference for an unavailable
// probe must not block progress on the other eligible behaviors.
func (opts Options) preferredDiscovery(groups ...[]discoveryChoice) []discoveryChoice {
	for _, symbol := range opts.discoveryPrefer {
		for _, group := range groups {
			for _, c := range group {
				if c.Symbol == symbol {
					opts.report("plan", "Prioritizing %s from steering", symbol)
					return []discoveryChoice{c}
				}
			}
		}
	}
	return nil
}

func runProbeQuery(ctx context.Context, m *manifest.Manifest, spec *manifest.Command, query, result any) error {
	input, err := json.Marshal(query)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := proc.Command(ctx, spec.Argv[0], spec.Argv[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin = m.Path(spec.Dir), m.OracleEnv(), bytes.NewReader(input)
	if m.Goal != nil && m.Goal.AdapterRepair != nil && spec == m.Goal.AdapterRepair.Discover {
		cmd.Env = append(cmd.Env, "BOUNDARIES_DISCOVERY_SEQUENCES=1")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%w: %w", errProbeQuery, ctx.Err())
		}
		return fmt.Errorf("%w: %w: %s", errProbeQuery, err, strings.TrimSpace(stderr.String()))
	}
	if err := json.Unmarshal(output, result); err != nil {
		return fmt.Errorf("%w: %w", errProbeQuery, err)
	}
	return nil
}
