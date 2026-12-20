package gate

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/provenance"
)

const milestonePath = "docs/milestones.json"

// MilestoneOperation recognizes a roadmap slice that can run directly on
// the synthesis queue. Mixed milestones still need the full roadmap loop.
func MilestoneOperation(m *manifest.Manifest, id string) (string, error) {
	ops, err := MilestoneOperations(m, id)
	if err != nil || len(ops) != 1 {
		return "", err
	}
	return ops[0], nil
}

// MilestoneOperations returns all executable checks when the entire
// milestone can be run by the synthesis queue.
func MilestoneOperations(m *manifest.Manifest, id string) ([]string, error) {
	definitions, err := loadMilestones(m)
	if err != nil {
		return nil, err
	}
	for _, row := range definitions {
		if row.ID == id && len(row.Symbols) == 0 && row.Discovery == nil {
			// The application task covers every installed handler. Reuse
			// its receipt when the only missing evidence is the audit.
			if m.GoShell() != nil && len(row.Checks) == 1 && row.Checks[0].Evidence == provenance.ShellEvidencePath {
				return []string{synthesis.ApplicationID}, nil
			}
			var ops []string
			for _, check := range row.Checks {
				if check.Operation == "" {
					return nil, nil
				}
				if !slices.Contains(ops, check.Operation) {
					ops = append(ops, check.Operation)
				}
			}
			return ops, nil
		}
	}
	return nil, nil
}

// MilestoneSymbols reads roadmap scope without loading working IR or fixtures.
func MilestoneSymbols(m *manifest.Manifest, ids []string) ([]string, error) {
	definitions, err := loadMilestones(m)
	if err != nil {
		return nil, err
	}
	var symbols []string
	for _, definition := range definitions {
		if slices.Contains(ids, definition.ID) {
			symbols = append(symbols, definition.Symbols...)
		}
	}
	return symbols, nil
}

type milestoneDefinition struct {
	ID        string               `json:"id"`
	Title     string               `json:"title"`
	Symbols   []string             `json:"symbols"`
	Checks    []milestoneCheckSpec `json:"checks"`
	Discovery *MilestoneDiscovery  `json:"discovery,omitempty"`
}

// MilestoneDiscovery scopes the behaviors work can look for.
type MilestoneDiscovery struct {
	Focus           string   `json:"focus"`
	Paths           []string `json:"paths,omitempty"`
	FallbackPaths   []string `json:"fallback_paths,omitempty"`
	Prefer          []string `json:"prefer,omitempty"`
	AfterAcceptance bool     `json:"after_acceptance,omitempty"`
}

type milestoneCheckSpec struct {
	Name      string `json:"name"`
	Evidence  string `json:"evidence,omitempty"`
	Operation string `json:"operation,omitempty"`
}

type MilestoneReport struct {
	Project        string            `json:"project"`
	Milestones     []MilestoneStatus `json:"milestones"`
	Verification   string            `json:"verification"`
	Problems       []string          `json:"verification_problems,omitempty"`
	LastCheckpoint *Progress         `json:"last_checkpoint,omitempty"`
}

type MilestoneStatus struct {
	ID         string                  `json:"id"`
	Title      string                  `json:"title"`
	State      string                  `json:"state"`
	Symbols    []MilestoneSymbolStatus `json:"symbols,omitempty"`
	Checks     []MilestoneCheckStatus  `json:"checks,omitempty"`
	Discovery  *MilestoneDiscovery     `json:"discovery,omitempty"`
	Discovered []MilestoneSymbolStatus `json:"discovered,omitempty"`
}

type MilestoneSymbolStatus struct {
	ID         string                  `json:"id"`
	Targets    []MilestoneTargetStatus `json:"targets"`
	ExtendedTo int                     `json:"extended_to,omitempty"`
}

type MilestoneTargetStatus struct {
	Target   string `json:"target"`
	State    string `json:"state"`
	Binding  string `json:"binding,omitempty"`
	Fixtures int    `json:"fixtures"`
	Reason   string `json:"reason,omitempty"`
}

type MilestoneCheckStatus struct {
	Name      string `json:"name"`
	Option    string `json:"option,omitempty"`
	Alias     string `json:"alias,omitempty"`
	Status    string `json:"status,omitempty"`
	Evidence  string `json:"evidence,omitempty"`
	Operation string `json:"operation,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Recorded  bool   `json:"recorded"`
}

func currentOperations(m *manifest.Manifest) (*synthesis.Catalog, error) {
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin == nil {
		return nil, fmt.Errorf("missing oracle pin")
	}
	program, err := synthesis.ReadCatalog(m.Path(synthesis.RoutesPath))
	if err != nil {
		return nil, err
	}
	if err := program.Validate(pin.Digest); err != nil {
		return nil, err
	}
	if _, err := synthesis.Current(m, program); err != nil {
		return nil, err
	}
	return program, nil
}

// Milestones reports the roadmap against the current contract, IR, and
// fixtures. A fresh full gate is optional and runs once for the project.
func Milestones(m *manifest.Manifest, verify bool) (*MilestoneReport, error) {
	definitions, err := loadMilestones(m)
	if err != nil {
		return nil, err
	}
	bundle, _, err := LoadIR(m, false)
	if err != nil {
		return nil, fmt.Errorf("load milestone IR: %w", err)
	}
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return nil, err
	}
	fixtures := make(map[string][]*conformance.Case)
	for _, fixture := range cases {
		fixtures[fixture.Function] = append(fixtures[fixture.Function], fixture)
	}
	symbols := make(map[string]*contract.Symbol)
	var digest string
	if m.Oracle.Inventory != nil {
		c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if c != nil {
			digest = c.Oracle.Digest
			for _, symbol := range c.Symbols {
				symbols[symbol.ID] = symbol
			}
		}
	}
	report := &MilestoneReport{Project: m.Name, Verification: "not_run"}
	discovered := make(map[string]map[string]int)
	if err := readProgress(m, func(p *Progress) {
		report.LastCheckpoint = p
		batch := p.Extraction
		if batch == nil || batch.Milestone == "" || !batch.Verified || batch.OracleDigest != digest {
			return
		}
		if discovered[batch.Milestone] == nil {
			discovered[batch.Milestone] = make(map[string]int)
		}
		for _, symbol := range batch.Completed {
			discovered[batch.Milestone][symbol] = batch.ExtendedTo
		}
	}); err != nil {
		return nil, err
	}
	if verify {
		verification, err := Verify(m, VerifyOptions{RequireToolchains: true, Binary: m.Synthesis != nil && m.Synthesis.Binary != nil})
		if err != nil {
			return nil, err
		}
		report.Verification = "passed"
		for _, step := range verification.Steps {
			if step.Skipped || step.Failed() || (step.Name == "oracle pin" && step.Warning) {
				report.Verification = "failed"
				for _, note := range step.Lines {
					report.Problems = append(report.Problems, step.Name+" — "+note)
				}
			}
		}
	}
	targets := m.TargetNames()
	var accepted *synthesis.Catalog
	var acceptanceErr error
	for _, definition := range definitions {
		row := MilestoneStatus{ID: definition.ID, Title: definition.Title, Discovery: definition.Discovery}
		ready, started := true, false
		for _, id := range definition.Symbols {
			symbol := MilestoneSymbolStatus{ID: id}
			for _, target := range targets {
				status := milestoneTarget(id, target, symbols[id], bundle, fixtures)
				symbol.Targets = append(symbol.Targets, status)
				ready = ready && status.State == contract.Implemented && status.Fixtures > 0
				started = started || status.State != "unlisted" || status.Fixtures > 0
			}
			row.Symbols = append(row.Symbols, symbol)
		}
		for _, spec := range definition.Checks {
			check := MilestoneCheckStatus{Name: spec.Name, Evidence: spec.Evidence, Operation: spec.Operation}
			if spec.Operation != "" {
				if accepted == nil && acceptanceErr == nil {
					accepted, acceptanceErr = currentOperations(m)
				}
				switch {
				case acceptanceErr != nil:
					check.Reason = acceptanceErr.Error()
				case accepted.Lookup(spec.Operation) == nil:
					check.Reason = "No accepted binding for " + spec.Operation
				default:
					check.Recorded = true
				}
			} else if spec.Evidence == provenance.ShellEvidencePath {
				if err := provenance.CurrentShell(m); err != nil {
					check.Reason = err.Error()
				} else {
					check.Recorded = true
				}
			} else if spec.Evidence != "" {
				info, err := os.Stat(m.Path(spec.Evidence))
				if err != nil && !os.IsNotExist(err) {
					return nil, err
				}
				check.Recorded = err == nil && info.Mode().IsRegular() && info.Size() > 0
			}
			ready = ready && check.Recorded
			started = started || check.Recorded
			row.Checks = append(row.Checks, check)
		}
		for _, id := range slices.Sorted(maps.Keys(discovered[definition.ID])) {
			if slices.Contains(definition.Symbols, id) {
				continue
			}
			symbol := MilestoneSymbolStatus{ID: id, ExtendedTo: discovered[definition.ID][id]}
			for _, target := range targets {
				status := milestoneTarget(id, target, symbols[id], bundle, fixtures)
				symbol.Targets = append(symbol.Targets, status)
				symbol.ExtendedTo = min(symbol.ExtendedTo, status.Fixtures)
			}
			if len(symbol.Targets) > 0 && !slices.ContainsFunc(symbol.Targets, func(target MilestoneTargetStatus) bool {
				return target.State != contract.Implemented || target.Fixtures == 0
			}) {
				row.Discovered = append(row.Discovered, symbol)
				started = true
			}
		}
		switch {
		case ready && report.Verification == "passed":
			row.State = "verified"
		case ready:
			row.State = "ready"
		case started:
			row.State = "in_progress"
		default:
			row.State = "planned"
		}
		report.Milestones = append(report.Milestones, row)
	}
	return report, nil
}

func milestoneTarget(id, target string, symbol *contract.Symbol, bundle *ir.Bundle, fixtures map[string][]*conformance.Case) MilestoneTargetStatus {
	name := contract.FuncNameFor(id)
	status := MilestoneTargetStatus{Target: target, State: "unlisted", Fixtures: len(fixtures[name])}
	if symbol == nil || symbol.Targets[target] == nil {
		return status
	}
	claim := symbol.Targets[target]
	status.State, status.Binding, status.Reason = claim.Status, claim.Binding, claim.Reason
	if status.State != contract.Implemented {
		return status
	}
	name = strings.TrimPrefix(claim.Binding, "@")
	status.Fixtures = len(fixtures[name])
	function := bundle.Funcs[name]
	switch {
	case function == nil || !function.Public():
		status.State, status.Reason = "invalid_binding", "binding needs a public IR function"
	case function.Targets() != nil && !slices.Contains(function.Targets(), target):
		status.State, status.Reason = "invalid_binding", "binding is outside this target"
	default:
		if problems, _ := conformance.Validate(fixtures[name], bundle); len(problems) > 0 {
			status.State, status.Reason = "invalid_fixtures", problems[0]
		}
	}
	return status
}

func loadMilestones(m *manifest.Manifest) ([]milestoneDefinition, error) {
	data, err := os.ReadFile(m.Path(milestonePath))
	if err != nil {
		return nil, fmt.Errorf("load roadmap %s: %w", milestonePath, err)
	}
	var roadmap struct {
		Version    int                   `json:"version"`
		Milestones []milestoneDefinition `json:"milestones"`
	}
	if err := json.Unmarshal(data, &roadmap); err != nil {
		return nil, fmt.Errorf("%s: %w", milestonePath, err)
	}
	if roadmap.Version != 1 || len(roadmap.Milestones) == 0 {
		return nil, fmt.Errorf("%s requires version 1 and at least one milestone", milestonePath)
	}
	ids := map[string]bool{}
	for _, entry := range roadmap.Milestones {
		if strings.TrimSpace(entry.ID) == "" || strings.TrimSpace(entry.Title) == "" || ids[entry.ID] ||
			len(entry.Symbols)+len(entry.Checks) == 0 {
			return nil, fmt.Errorf("%s: each milestone needs a unique ID, a title, and symbols or checks", milestonePath)
		}
		ids[entry.ID] = true
		seen := map[string]bool{}
		for _, symbol := range entry.Symbols {
			if strings.TrimSpace(symbol) == "" || seen[symbol] {
				return nil, fmt.Errorf("%s: milestone %s has a blank or duplicate symbol", milestonePath, entry.ID)
			}
			seen[symbol] = true
		}
		for _, check := range entry.Checks {
			if check.Operation != "" && (strings.TrimSpace(check.Operation) != check.Operation || check.Evidence != synthesis.ReceiptPath) {
				return nil, fmt.Errorf("%s: milestone %s operation checks require an operation ID and %s", milestonePath, entry.ID, synthesis.ReceiptPath)
			}
			if strings.TrimSpace(check.Name) == "" || (check.Evidence != "" && !fs.ValidPath(check.Evidence)) {
				return nil, fmt.Errorf("%s: milestone %s checks need a name and a project-relative evidence path when supplied", milestonePath, entry.ID)
			}
		}
		if discovery := entry.Discovery; discovery != nil {
			if strings.TrimSpace(discovery.Focus) == "" || len(entry.Checks) == 0 {
				return nil, fmt.Errorf("%s: milestone %s discovery requires a focus and at least one acceptance check", milestonePath, entry.ID)
			}
			for _, path := range discovery.Paths {
				if !fs.ValidPath(path) || path == "." {
					return nil, fmt.Errorf("%s: milestone %s discovery path %q must be oracle-relative", milestonePath, entry.ID, path)
				}
			}
			if len(discovery.FallbackPaths) != 0 {
				if len(discovery.Paths) == 0 || m.Goal == nil || m.Goal.AdapterRepair == nil ||
					m.Goal.AdapterRepair.Preflight == nil || m.Goal.AdapterRepair.Prepare == nil {
					return nil, fmt.Errorf("%s: milestone %s fallback_paths needs primary paths, preflight and prepare", milestonePath, entry.ID)
				}
				for _, pattern := range discovery.FallbackPaths {
					if _, err := path.Match(pattern, ""); err != nil || !fs.ValidPath(pattern) || pattern == "." || strings.Contains(pattern, "\\") {
						return nil, fmt.Errorf("%s: milestone %s invalid oracle-relative fallback pattern %q", milestonePath, entry.ID, pattern)
					}
				}
			}
			preferred := make(map[string]bool)
			for _, symbol := range discovery.Prefer {
				if strings.TrimSpace(symbol) == "" || preferred[symbol] {
					return nil, fmt.Errorf("%s: milestone %s discovery has a blank or duplicate preferred symbol", milestonePath, entry.ID)
				}
				preferred[symbol] = true
			}
		}
	}
	return roadmap.Milestones, nil
}

func (r *MilestoneReport) Render() string {
	var out strings.Builder
	fmt.Fprintf(&out, "%s milestones\n", r.Project)
	counts := make(map[string]int)
	for _, milestone := range r.Milestones {
		counts[milestone.State]++
	}
	var totals []string
	for _, state := range []string{"verified", "ready", "in_progress", "planned"} {
		if n := counts[state]; n > 0 {
			totals = append(totals, fmt.Sprintf("%d %s", n, strings.ReplaceAll(state, "_", " ")))
			delete(counts, state)
		}
	}
	for _, state := range slices.Sorted(maps.Keys(counts)) {
		totals = append(totals, fmt.Sprintf("%d %s", counts[state], strings.ReplaceAll(state, "_", " ")))
	}
	fmt.Fprintln(&out, strings.Join(totals, ", "))
	options := slices.ContainsFunc(r.Milestones, func(row MilestoneStatus) bool {
		return len(row.Checks) > 0 && row.Checks[0].Option != ""
	})
	switch r.Verification {
	case "passed":
		if options {
			fmt.Fprintln(&out, "The library gate passed on all configured targets. CLI options require separate executable comparisons.")
		} else {
			fmt.Fprintln(&out, "Full verification passed on all configured targets.")
		}
	case "failed":
		fmt.Fprintln(&out, "Full verification failed.")
		for _, problem := range r.Problems {
			fmt.Fprintln(&out, "  "+problem)
		}
	default:
		fmt.Fprintln(&out, "Run with --verify to replay the current project gate.")
	}
	if checkpoint := r.LastCheckpoint; checkpoint != nil {
		fmt.Fprintf(&out, "Last checkpoint %s — %s (%d fixtures)\n", checkpoint.Date, checkpoint.Title, checkpoint.Cases)
	}
	firstGroup := true
	for _, milestone := range r.Milestones {
		// Keep the roadmap readable even with hundreds of flags. JSON
		// retains the evidence for every spelling and runner.
		if len(milestone.Checks) > 0 && milestone.Checks[0].Option != "" {
			if firstGroup {
				fmt.Fprintln(&out, "\nCLI options · use status --commands --focus GROUP or --focus=FLAG for details")
				firstGroup = false
			}
			var ready []string
			var passed int
			for _, check := range milestone.Checks {
				if check.Recorded {
					passed++
				} else if check.Status == "pending" {
					ready = append(ready, check.Option)
				}
			}
			n := len(milestone.Checks)
			fmt.Fprintf(&out, "  %s · %d/%d verified · %d ready to check · %d blocked\n", milestone.ID, passed, n, len(ready), n-passed-len(ready))
			if len(ready) > 0 {
				fmt.Fprintln(&out, "    "+strings.Join(ready, ", "))
			}
			continue
		}
		fmt.Fprintf(&out, "\n[%s] %s (%s)\n", strings.ReplaceAll(milestone.State, "_", " "), milestone.Title, milestone.ID)
		if options && milestone.ID == "executable" && len(milestone.Checks) > 0 && milestone.Checks[0].Evidence == synthesis.CLIReceiptPath {
			var recorded int
			for _, check := range milestone.Checks {
				if check.Recorded {
					recorded++
				}
			}
			fmt.Fprintf(&out, "  %d/%d checks recorded including publication. Use --json for each runner.\n", recorded, len(milestone.Checks))
			if detail := milestone.Checks[len(milestone.Checks)-1].Reason; detail != "" {
				fmt.Fprintln(&out, "  "+detail)
			}
			continue
		}
		for _, symbol := range milestone.Symbols {
			for _, target := range symbol.Targets {
				fmt.Fprintf(&out, "  %s [%s] %s, %d fixture(s)", symbol.ID, target.Target, strings.ReplaceAll(target.State, "_", " "), target.Fixtures)
				if target.Binding != "" {
					fmt.Fprintf(&out, " via %s", target.Binding)
				}
				if target.Reason != "" && target.State != contract.Implemented {
					fmt.Fprintf(&out, " — %s", target.Reason)
				}
				fmt.Fprintln(&out)
			}
		}
		for _, symbol := range milestone.Discovered {
			for _, target := range symbol.Targets {
				fmt.Fprintf(&out, "  %s [%s] discovered and implemented, %d fixture(s) via %s\n",
					symbol.ID, target.Target, target.Fixtures, target.Binding)
			}
		}
		for _, check := range milestone.Checks {
			state := "pending"
			if check.Recorded {
				state = "recorded"
			}
			if check.Status != "" {
				state = check.Status
			}
			fmt.Fprintf(&out, "  %s [%s]", check.Name, state)
			if check.Evidence != "" {
				fmt.Fprintf(&out, " %s", check.Evidence)
			}
			if check.Reason != "" {
				fmt.Fprintf(&out, " — %s", check.Reason)
			}
			fmt.Fprintln(&out)
		}
		if milestone.Discovery != nil && milestone.Discovery.AfterAcceptance {
			fmt.Fprintln(&out, "  Roadmap work continues discovering after acceptance.")
		}
	}
	return out.String()
}
