package learn

import (
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// OptionCounts describes executable behavior, independent of both library
// bindings and the number of source locations a reviewer has inspected.
type OptionCounts struct {
	Total    int `json:"total"`
	Verified int `json:"verified"`
	Ready    int `json:"ready"`
	Unlisted int `json:"unlisted,omitempty"`
}

// A hand-authored milestone takes precedence over an inferred group ID.
func selectOptionGroups(m *manifest.Manifest, ids []string) ([]DiscoveryMilestone, error) {
	r, err := gate.Milestones(m, false)
	if err != nil {
		return nil, err
	}
	st, err := ReadExecutable(m)
	if err != nil {
		return nil, err
	}
	groups, err := optionGroups(m, r.Milestones, st)
	if err != nil {
		return nil, err
	}
	var selected []DiscoveryMilestone
	for _, g := range groups {
		if slices.Contains(ids, g.ID) && !slices.ContainsFunc(r.Milestones, func(row gate.MilestoneStatus) bool { return row.ID == g.ID }) {
			selected = append(selected, g)
		}
	}
	if len(selected) > 0 && len(selected) != len(ids) {
		return nil, fmt.Errorf("select distinct executable option groups separately from library milestones")
	}
	return selected, nil
}

func printOptionGroups(w io.Writer, groups []DiscoveryMilestone) error {
	for _, g := range groups {
		done, total := g.Progress()
		fmt.Fprintf(w, "%s · %d/%d verified scopes · %d pending\n", g.ID, done, total, total-done)
		for _, b := range g.Behaviors {
			fmt.Fprintf(w, "  %s [%s] %s\n", b.Spelling(), b.Status, b.Reason)
		}
	}
	return nil
}

func (c OptionCounts) Pending() int { return c.Total - c.Verified }
func (c OptionCounts) Summary() string {
	s := fmt.Sprintf("CLI options · %d/%d verified scopes · %d pending (%d ready to check, %d blocked)", c.Verified, c.Total, c.Pending(), c.Ready, c.Pending()-c.Ready)
	if c.Unlisted > 0 {
		s += fmt.Sprintf(" · %d absent from the oracle's --help all", c.Unlisted)
	}
	return s
}

func (p *DiscoveryPlan) OptionCounts() (c OptionCounts) {
	if p == nil {
		return c
	}
	for _, g := range p.Proposals {
		if g.Kind != "option" {
			continue
		}
		for _, b := range g.Behaviors {
			c.Total++
			if b.Unlisted {
				c.Unlisted++
			}
			if b.Verified {
				c.Verified++
			} else if b.Status == "pending" {
				c.Ready++
			}
		}
	}
	return c
}

func (b DiscoveryBehavior) Spelling() string {
	if b.Alias != "" {
		return b.Alias + ", " + b.Symbol
	}
	return b.Symbol
}

// Re-read only the option tables. Never grant a measurement, infer an
// argument or credit a behavior from an editable discovery plan. A
// narrowed function selection must not acquire unrelated CLI work.
func optionGroups(m *manifest.Manifest, rows []gate.MilestoneStatus, st *ExecutableState) ([]DiscoveryMilestone, error) {
	if !CanQueueExecutable(m) || !symbolScope(rows) || m.Oracle.Inventory.Contract == "" {
		return nil, nil
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil {
		return nil, err
	}
	declared := map[string]bool{}
	for _, row := range rows {
		for _, s := range row.Symbols {
			declared[s.ID] = true
		}
	}
	files := map[string][]string{}
	hasRoot := false
	for _, s := range c.Symbols {
		if s == nil || !cSource(s.Source) {
			continue
		}
		if s.Kind == "func" {
			if !declared[s.ID] {
				return nil, nil
			}
			hasRoot = true
		}
		if s.Kind == "option" {
			files[s.Source] = nil
		}
	}
	if !hasRoot || len(files) == 0 {
		return nil, nil
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin == nil || c.Oracle.Digest != pin.Digest {
		return nil, fmt.Errorf("option inventory does not match the oracle pin")
	}
	for name := range files {
		data, _, err := stageFile(m.Path(m.Oracle.Path), name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files[name] = strings.Split(string(data), "\n")
	}
	groups := cOptionProposals(&sourceIndex{files: files}, c)
	if len(groups) == 0 {
		return nil, nil
	}
	// A new binding may be available before the next executable build.
	// Recompute readiness from the checked contract and measured inputs.
	bundle, _, err := gate.LoadIR(m, false)
	if err != nil {
		return nil, err
	}
	requests, err := synthesis.CLIRequests(m, bundle, pin.Digest)
	if err != nil {
		return nil, err
	}
	var eligible []string
	for request, targets := range requests {
		if !slices.Equal(targets, m.TargetNames()) {
			continue
		}
		options, err := synthesis.RequestOptionCandidates(m, request, pin.Digest)
		if err != nil {
			return nil, err
		}
		eligible = append(eligible, options...)
	}
	var checks []synthesis.CLICheck
	var failures map[string]string
	// The progress record describes the private candidate, which may be
	// building, interrupted or rejected. Keep counting the live executable
	// while its independent receipt and all its inputs are still current.
	if st != nil && st.Status != "verified" && st.Status != "stale" {
		installed, err := readExecutableState(m, synthesis.CLIReceiptPath)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if installed != nil && installed.current(m, pin) == nil {
			st = installed
		}
	}
	if st != nil && st.Digest == pin.Digest && st.Status == "verified" {
		checks, failures = st.Checks, st.OptionFailures
	}
	classifyOptions(groups, m.TargetNames(), eligible, checks, failures)
	if slices.ContainsFunc(checks, func(c synthesis.CLICheck) bool { return c.Name == "--help all" && c.Passed() }) {
		program, err := synthesis.ReadCLIProgram(m)
		if err != nil {
			return nil, err
		}
		if h := program.FullHelp; h != nil {
			compareOptionMenu(groups, h.Out+"\n"+h.Err)
		}
	}
	return groups, nil
}

// Only read the option column from a recognizable full menu. Help text
// mentions other flags in descriptions and is never evidence of support.
func compareOptionMenu(groups []DiscoveryMilestone, menu string) {
	listed := make(map[string]bool)
	for line := range strings.SplitSeq(menu, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 1 && len(fields[0]) == 3 && fields[0][0] == '-' && fields[0][2] == ',' {
			fields = fields[1:]
		}
		if len(fields) > 0 && strings.HasPrefix(fields[0], "--") {
			listed[fields[0]] = true
		}
	}
	if !listed["--help"] || !listed["--version"] {
		return
	}
	for _, g := range groups {
		for i := range g.Behaviors {
			b := &g.Behaviors[i]
			if !listed[b.Symbol] {
				b.Unlisted = true
				b.Reason = "Absent from this build's --help all. " + b.Reason
			} else if b.Verified && b.Symbol == "--help" {
				b.Reason = "Standalone help and the full option menu on all targets"
			}
		}
	}
}

func classifyOptions(groups []DiscoveryMilestone, targets, eligible []string, checks []synthesis.CLICheck, failures map[string]string) {
	// ReadExecutable validates the complete, ordered check set (including
	// both spellings) and every artifact hash. Still require a comparison
	// for every selected target. Partial coverage is not a verified scope.
	passed := map[string]map[string]bool{}
	for _, check := range checks {
		if !check.Passed() {
			continue
		}
		name := strings.TrimPrefix(check.Name, "HTTP option ")
		if passed[name] == nil {
			passed[name] = map[string]bool{}
		}
		passed[name][check.Runner] = true
	}
	covered := func(name string) bool {
		return len(targets) > 0 && !slices.ContainsFunc(targets, func(t string) bool { return !passed[name][t] })
	}
	for _, g := range groups {
		for i := range g.Behaviors {
			b := &g.Behaviors[i]
			id := b.Symbol
			scope := synthesis.RequestOptionScope(id)
			terminal := id == "--help" || id == "--version"
			if terminal {
				scope = "Standalone terminal output"
			}
			b.Status, b.Verified = "blocked", false
			switch {
			case scope != "" && covered(id) && (b.Alias == "" || covered(b.Alias)):
				b.Status, b.Verified, b.Reason = "verified", true, scope+" on all targets"
			case scope != "" && covered(id):
				b.Reason = "Only the long spelling passed. Needs an independent " + b.Alias + " comparison"
			case failures[id] != "":
				b.Reason = "Comparison failed. " + failures[id]
			case terminal || slices.Contains(eligible, id):
				b.Status, b.Reason = "pending", "Ready for executable comparison · "+scope
			case scope != "":
				b.Reason = "Needs a measured argv example and a checked HTTP request binding on every target"
			default:
				b.Reason = optionRequirement(g.ID, id)
			}
		}
	}
}

func optionRequirement(group, id string) string {
	switch id {
	case "--location", "--location-trusted", "--follow", "--max-redirs", "--proto-redir", "--post301", "--post302", "--post303":
		return "Needs redirect handling and a loopback probe comparing the follow-up request"
	case "--insecure":
		return "Needs a TLS-enabled oracle, HTTPS transport and certificate verification probes"
	case "--silent", "--show-error", "--verbose", "--progress-bar":
		return "Needs a probe comparing progress and diagnostics on stderr"
	case "--upload-file", "--output", "--remote-name", "--config", "--cookie-jar":
		return "Needs a sandboxed file effect and an independent file comparison"
	}
	switch group {
	case "options-tls":
		return "Needs a TLS-enabled oracle and HTTPS handshake probes"
	case "options-proxy":
		return "Needs an isolated proxy and observation of both connections"
	case "options-auth":
		return "Needs a controlled authentication challenge with synthetic credentials"
	case "options-ftp", "options-imap", "options-scp", "options-sftp", "options-smtp", "options-telnet", "options-tftp":
		return "Needs a loopback " + strings.ToUpper(strings.TrimPrefix(group, "options-")) + " peer and protocol adapter"
	case "options-dns":
		return "Needs a controlled resolver and DNS observations"
	case "options-http":
		return "Needs a bounded HTTP probe and runner support for this option"
	}
	return "Needs an independent executable probe for this option"
}

// OptionMilestones exposes one acceptance check per canonical flag.
// This leaves the function roadmap and its verification denominator intact.
func OptionMilestones(m *manifest.Manifest, rows []gate.MilestoneStatus, st *ExecutableState) ([]gate.MilestoneStatus, error) {
	groups, err := optionGroups(m, rows, st)
	if err != nil {
		return nil, err
	}
	var out []gate.MilestoneStatus
	for _, g := range groups {
		done, total := g.Progress()
		row := gate.MilestoneStatus{ID: g.ID, Title: fmt.Sprintf("CLI options · %d/%d verified scopes", done, total), State: "planned"}
		if done == total {
			row.State = "verified"
		} else if done > 0 {
			row.State = "in_progress"
		}
		for _, b := range g.Behaviors {
			check := gate.MilestoneCheckStatus{Name: b.Spelling(), Option: b.Symbol, Alias: b.Alias, Status: b.Status, Recorded: b.Verified, Reason: b.Reason}
			if b.Verified {
				check.Evidence = synthesis.CLIReceiptPath
			}
			row.Checks = append(row.Checks, check)
		}
		out = append(out, row)
	}
	return out, nil
}

func (p *DiscoveryPlan) refreshOptions(m *manifest.Manifest, rows []gate.MilestoneStatus) error {
	if !p.Declared || !CanQueueExecutable(m) {
		return nil
	}
	st, err := ReadExecutable(m)
	if err != nil {
		return err
	}
	groups, err := optionGroups(m, rows, st)
	if err != nil {
		return err
	}
	p.Proposals = slices.DeleteFunc(p.Proposals, func(g DiscoveryMilestone) bool { return g.Kind == "option" })
	p.Proposals = append(p.Proposals, groups...)
	return nil
}

// The built-in executable profile has no command driver catalog. Use
// the same option inventory and accepted checks as the milestones view,
// even before a discovery plan has been written. Never turn the source
// review or an old adapter queue into executable coverage.
func (p *InterfaceProgress) loadOptionProgress(m *manifest.Manifest) error {
	report, err := gate.Milestones(m, false)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	st, err := ReadExecutable(m)
	if err != nil {
		return err
	}
	groups, err := optionGroups(m, report.Milestones, st)
	if err != nil || len(groups) == 0 {
		return err
	}
	counts := (&DiscoveryPlan{Proposals: groups}).OptionCounts()
	p.CLIOptions, p.Surface, p.Queue = &counts, "cli", nil
	p.Groups, p.Leaves = len(groups), counts.Total
	p.Bound, p.Accepted = counts.Verified, counts.Verified
	p.Current = counts.Verified > 0 || st != nil && st.Status == "verified"
	for _, g := range groups {
		for _, b := range g.Behaviors {
			op := OperationProgress{
				ID: "cli:" + b.Symbol, Name: b.Symbol, State: b.Status, OptionGroup: g.ID, Bound: b.Verified,
				Declaration: &synthesis.Location{Source: g.Source, Line: b.Line},
			}
			if b.Alias != "" {
				op.Aliases = []string{b.Alias}
				p.Aliases++
			}
			switch {
			case b.Verified:
				op.Accepted = []string{b.Reason}
				p.Scenarios++
			case b.Status == "pending":
				op.FollowUp = []string{b.Reason}
			default:
				op.Missing = []string{strings.TrimPrefix(b.Reason, "Needs ")}
			}
			p.Operations = append(p.Operations, op)
		}
	}
	return nil
}

func (p *InterfaceProgress) optionRows(focus string, missing bool) []OperationProgress {
	var rows []OperationProgress
	focus = strings.TrimSpace(focus)
	for _, op := range p.Operations {
		if missing && op.Bound {
			continue
		}
		// Short options are case sensitive. A complete option name must
		// not also select a different flag that shares the same prefix.
		if focus == "" || focus == op.ID || focus == op.OptionGroup || focus == op.Name || slices.Contains(op.Aliases, focus) ||
			!strings.HasPrefix(focus, "-") && strings.Contains(op.Name, strings.ToLower(focus)) {
			rows = append(rows, op)
		}
	}
	slices.SortStableFunc(rows, func(a, b OperationProgress) int {
		if a.State == "pending" && b.State != "pending" {
			return -1
		}
		if a.State != "pending" && b.State == "pending" {
			return 1
		}
		return strings.Compare(a.State, b.State)
	})
	return rows
}
