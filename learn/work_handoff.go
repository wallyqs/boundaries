package learn

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

const handoffDir = ".boundaries/handoffs"

func roadmapRevision(m *manifest.Manifest) string {
	sum, err := synthesis.HashFile(m.Path("docs/milestones.json"))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		return synthesisHash(err.Error())
	}
	return sum
}

// Only standalone executable checks can be added to a running worker.
// Mixed milestones require selection through the full goal machinery.
func commandMilestone(row gate.MilestoneStatus) bool {
	return row.Discovery == nil && len(row.Symbols) == 0 && len(row.Checks) > 0 &&
		!slices.ContainsFunc(row.Checks, func(c gate.MilestoneCheckStatus) bool { return !commandID(c.Operation) })
}

func roadmapCommands(rows []gate.MilestoneStatus) []string {
	var ids []string
	for _, row := range rows {
		if commandMilestone(row) {
			for _, check := range row.Checks {
				if !slices.Contains(ids, check.Operation) {
					ids = append(ids, check.Operation)
				}
			}
		}
	}
	return ids
}

func onlyPendingCommands(rows []gate.MilestoneStatus) bool {
	pending := false
	for _, row := range rows {
		for _, c := range row.Checks {
			if !c.Recorded {
				if !commandMilestone(row) {
					return false
				}
				pending = true
			}
		}
	}
	return pending
}

// Compare with the last checkpoint, ignoring progress that can change
// during verification. Removing the new CLI checks must reproduce the
// exact old requirements, including symbols, discovery paths and targets.
func addedCommandChecks(before, now []gate.MilestoneStatus, targets []string, requirements string) ([]string, error) {
	if len(before) != len(now) {
		return nil, nil
	}
	original := slices.Clone(now)
	var added []string
	for i, row := range now {
		old := before[i]
		if len(row.Checks) <= len(old.Checks) || !commandMilestone(old) || !commandMilestone(row) {
			continue
		}
		pending := slices.Clone(row.Checks)
		for _, check := range old.Checks {
			j := slices.IndexFunc(pending, func(c gate.MilestoneCheckStatus) bool {
				return check.Name == c.Name && check.Operation == c.Operation && check.Evidence == c.Evidence
			})
			if j < 0 {
				return nil, nil
			}
			pending = slices.Delete(pending, j, j+1)
		}
		for _, c := range pending {
			added = append(added, c.Operation)
		}
		original[i].Checks = old.Checks
	}
	if len(added) == 0 {
		return nil, nil
	}
	digest, err := requirementsDigest(original, targets)
	if err != nil || digest != requirements {
		return nil, err
	}
	return added, nil
}

// The caller has already checked the digest of the original selection.
// Follow the file's order so restart computes exactly the same digest.
// Keep the original steering scope across additions, including pauses,
// discovery-only mode and deferred symbols.
func extendCommandRoadmap(goal *GoalState, selected, all []gate.MilestoneStatus, targets []string) ([]gate.MilestoneStatus, []string, error) {
	if !goal.Roadmap || len(all) <= len(selected) {
		return selected, nil, nil
	}
	var rows []gate.MilestoneStatus
	var ids, added []string
	for _, row := range all {
		if !slices.Contains(goal.Milestones, row.ID) {
			if !commandMilestone(row) {
				continue
			}
			added = append(added, row.ID)
		}
		rows, ids = append(rows, row), append(ids, row.ID)
	}
	if len(added) == 0 {
		return selected, nil, nil
	}
	digest, err := requirementsDigest(rows, targets)
	if err != nil {
		return nil, nil, err
	}
	goal.SteeringOrigin = steeringScope(goal)
	goal.Milestones, goal.Requirements = ids, digest
	return rows, added, nil
}

// A handoff is a durable request for a public command. No executable,
// model configuration, implementation, or success claim comes from it.
type CommandHandoff struct {
	Digest    string    `json:"oracle_digest"`
	Operation string    `json:"operation"`
	Requested time.Time `json:"requested"`
}

func (h CommandHandoff) path() string {
	return filepath.Join(handoffDir, synthesisHash(h.Digest, h.Operation)+".json")
}

func commandID(id string) bool {
	name, ok := strings.CutPrefix(id, "cli:")
	return ok && len(id) <= 512 && name != "" && strings.Join(strings.Fields(name), " ") == name && !strings.ContainsAny(name, "\x00\r\n")
}

// Submit outside the work lock so that a running roadmap worker can pick
// this up. Same-pin duplicate requests replace one another atomically.
func submitHandoff(m *manifest.Manifest, target string) ([]string, error) {
	if m.Synthesis == nil || m.Synthesis.Driver == nil || m.Synthesis.Binary == nil {
		return nil, fmt.Errorf("work --handoff requires a configured executable driver and binary")
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin == nil || pin.Digest == "" {
		return nil, fmt.Errorf("pin the oracle before handing off commands")
	}
	ids := []string{target}
	if !commandID(target) {
		ids, err = gate.MilestoneOperations(m, target)
		if err != nil {
			return nil, err
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("handoff %q needs an executable milestone or a canonical cli: command ID", target)
	}
	catalog, err := synthesis.ReadCatalog(m.Path(synthesis.CatalogPath))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, id := range ids {
		if !commandID(id) {
			return nil, fmt.Errorf("handoff requires a CLI command, got %q", id)
		}
		if catalog != nil && catalog.Digest == pin.Digest {
			if r := catalog.Lookup(id); r == nil || r.Group {
				return nil, fmt.Errorf("unknown command leaf %q in %s", id, synthesis.CatalogPath)
			}
		}
	}
	for _, id := range ids {
		h := CommandHandoff{pin.Digest, id, time.Now().UTC()}
		if err := synthesisJSON(m, h.path(), h); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func readHandoffs(m *manifest.Manifest, digest string) ([]CommandHandoff, error) {
	files, err := os.ReadDir(m.Path(handoffDir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []CommandHandoff
	for _, file := range files {
		if !file.Type().IsRegular() || !strings.HasSuffix(file.Name(), ".json") || strings.HasPrefix(file.Name(), ".") {
			continue
		}
		name := filepath.Join(handoffDir, file.Name())
		data, err := os.ReadFile(m.Path(name))
		if err != nil {
			return nil, err
		}
		var h CommandHandoff
		if err := synthesis.StrictJSON(data, &h); err != nil || !commandID(h.Operation) || h.path() != name || h.Requested.IsZero() {
			return nil, fmt.Errorf("invalid command handoff in %s", name)
		}
		if h.Digest == digest {
			out = append(out, h)
		}
	}
	slices.SortFunc(out, func(a, b CommandHandoff) int { return a.Requested.Compare(b.Requested) })
	return out, nil
}

func handoffRevision(m *manifest.Manifest) string {
	pin, err := oracle.ReadPin(m)
	if err != nil || pin == nil {
		return ""
	}
	requests, err := readHandoffs(m, pin.Digest)
	if err != nil {
		return synthesisHash(err.Error())
	}
	if len(requests) == 0 {
		return ""
	}
	return synthesisHash(requests)
}
