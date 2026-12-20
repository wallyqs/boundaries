package learn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const workSteeringPath = ".boundaries/work-steering.jsonl"

// Stay available for steering without repeatedly running the same scan.
func waitForDiscoveryChange(ctx context.Context, updated func() (bool, error)) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			changed, err := updated()
			if err != nil || changed {
				return err
			}
		}
	}
}

const (
	WorkDiscover  = "discover"
	WorkImplement = "implement"
)

// SteeringMode recognizes only complete control phrases. Questions and
// longer instructions remain queries or advisory guidance.
func SteeringMode(text string) string {
	switch strings.TrimSuffix(strings.ToLower(strings.Join(strings.Fields(text), " ")), ".") {
	case "discover", "discover only", "discover-only", "discover first", "explore ir", "keep exploring", "continue exploring", "/discover":
		return WorkDiscover
	case "work", "implement", "implement plan", "resume implementation", "/implement":
		return WorkImplement
	}
	return ""
}

// ClearsGuidance recognizes complete commands only. Older code sessions
// recorded these literally, which left them in every later planning prompt.
func ClearsGuidance(text string) bool {
	switch strings.TrimSuffix(strings.ToLower(strings.Join(strings.Fields(text), " ")), ".") {
	case "clear steering", "clear steering messages", "clear guidance", "/clear", "/clear steering", "/clear guidance":
		return true
	}
	return false
}

// WorkSteering is one user update for the current pinned goal. Guidance is
// advisory. Symbol deferrals and pause controls are enforced by the harness.
type WorkSteering struct {
	Mode              string   `json:"mode,omitempty"`
	Effort            string   `json:"effort,omitempty"`
	Planner           string   `json:"planner,omitempty"`
	ReviewPlanner     string   `json:"review_planner,omitempty"`
	Guidance          string   `json:"guidance,omitempty"`
	ClearGuidance     bool     `json:"clear_guidance,omitempty"`
	Prefer            []string `json:"prefer,omitempty"`
	ClearPreferences  bool     `json:"clear_preferences,omitempty"`
	Defer             []string `json:"defer,omitempty"`
	Undefer           []string `json:"undefer,omitempty"`
	Paused            *bool    `json:"paused,omitempty"`
	PauseBeforeRepair *bool    `json:"pause_before_repair,omitempty"`
}

type steeringEntry struct {
	Scope    string    `json:"scope"`
	QueuedAt time.Time `json:"queued_at"`
	WorkSteering
}

type workSteeringState struct {
	Mode              string
	Effort            string
	Planner           string
	ReviewPlanner     string
	Revision          int
	Guidance          string
	Prefer            []string
	Deferred          map[string]bool
	Paused            bool
	PauseBeforeRepair bool
}

// Empty fields leave earlier overrides alone. "default" removes an override
// so a resumed worker can supply its own launch settings for that scope.
func (s *workSteeringState) updateModelSettings(update WorkSteering) error {
	switch update.Effort {
	case "":
	case "default":
		s.Effort = ""
	case AutoEffort, "low", "medium", "high":
		s.Effort = update.Effort
	default:
		return fmt.Errorf("--effort must be auto, low, medium, high or default")
	}
	apply := func(name string, target *string, value string) error {
		switch value {
		case "":
		case "default":
			*target = ""
		case "react", "rlm":
			*target = value
		default:
			return fmt.Errorf("--%s must be react, rlm or default", name)
		}
		return nil
	}
	if err := apply("planner", &s.Planner, update.Planner); err != nil {
		return err
	}
	return apply("review-planner", &s.ReviewPlanner, update.ReviewPlanner)
}

func steeringScope(goal *GoalState) string {
	if goal.Roadmap && goal.SteeringOrigin != "" {
		return goal.SteeringOrigin
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(goal.OracleDigest+"\n"+
		goal.Requirements+"\n"+strings.Join(goal.Milestones, "\n"))))
}

// SteerWork queues an update without rewriting the checkpoint owned by work.
func SteerWork(m *manifest.Manifest, update WorkSteering) error {
	return SteerWorkAt(m, nil, update)
}

// SteerWorkAt guards a checkpoint handoff against a different worker or
// newer operator instructions. An ordinary steering request has no guard.
func SteerWorkAt(m *manifest.Manifest, expected *GoalState, update WorkSteering) error {
	goal, err := ReadGoal(m)
	queue, queueErr := ReadSynthesisState(m)
	if queueErr == nil && queue.Standalone && (errors.Is(err, os.ErrNotExist) || err == nil && queue.newerThanGoal(m)) {
		goal, err = synthesisAnchor(queue.Digest), nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("start boundaries work before sending steering updates")
	}
	if err != nil {
		return err
	}
	if goal.Status == "complete" {
		return fmt.Errorf("the saved goal is complete; start a new work run to steer it")
	}
	update.Guidance = strings.TrimSpace(update.Guidance)
	if update.Mode == "" && executableProject(m) && executableGuidance(update.Guidance) {
		update.Mode = WorkImplement
	}
	if ClearsGuidance(update.Guidance) {
		update.Guidance, update.ClearGuidance = "", true
	}
	if update.Mode != "" && update.Mode != WorkDiscover && update.Mode != WorkImplement {
		return fmt.Errorf("work mode must be discover or implement")
	}
	var check workSteeringState
	if err := check.updateModelSettings(update); err != nil {
		return err
	}
	if len(update.Guidance) > 4096 {
		return fmt.Errorf("work guidance exceeds 4096 bytes")
	}
	if update.ClearGuidance && update.Guidance != "" || update.ClearPreferences && len(update.Prefer) > 0 {
		return fmt.Errorf("clearing and setting the same steering option require separate updates")
	}
	symbols := slices.Concat(update.Prefer, update.Defer, update.Undefer)
	if update.Mode == "" && update.Planner == "" && update.ReviewPlanner == "" && update.Effort == "" &&
		update.Guidance == "" && !update.ClearGuidance && !update.ClearPreferences &&
		len(symbols) == 0 && update.Paused == nil && update.PauseBeforeRepair == nil {
		return fmt.Errorf("supply guidance or a steering flag")
	}
	for _, symbol := range update.Defer {
		if slices.Contains(update.Undefer, symbol) || slices.Contains(update.Prefer, symbol) {
			return fmt.Errorf("%s cannot be deferred and preferred or restored in the same update", symbol)
		}
	}
	if len(symbols) > 0 && goal.Requirements == "synthesis-v1" {
		for _, symbol := range symbols {
			if !slices.Contains(queue.Scope, symbol) && !slices.ContainsFunc(queue.Order, func(id string) bool { return queue.Tasks[id].Name == symbol }) {
				return fmt.Errorf("%q is outside the saved synthesis scope", symbol)
			}
		}
	} else if len(symbols) > 0 {
		known, err := gate.MilestoneSymbols(m, goal.Milestones)
		if err != nil {
			return err
		}
		// A live discovery can add symbols after the original roadmap was
		// written. Hints may order that proposal, never widen the goal.
		hint := ""
		if slices.ContainsFunc(symbols, func(id string) bool { return !slices.Contains(known, id) }) {
			plan, err := ReadDiscoveryPlan(m, nil)
			if err != nil {
				return fmt.Errorf("check proposed symbols: %w", err)
			}
			if plan != nil && plan.OracleDigest == goal.OracleDigest && plan.Requirements == goal.Requirements &&
				slices.Equal(plan.Scope, goal.Milestones) {
				hint = ". Check docs/DISCOVERY-PLAN.md. New probes become selectable after the plan refreshes"
				for _, group := range plan.Milestones {
					for _, b := range group.Behaviors {
						known = append(known, b.Symbol)
					}
				}
			} else if plan != nil {
				hint = ". The saved discovery plan belongs to a different goal scope"
			}
		}
		for _, symbol := range symbols {
			if !slices.Contains(known, symbol) {
				return fmt.Errorf("%q is outside the saved goal scope%s", symbol, hint)
			}
		}
	}
	data, err := json.Marshal(steeringEntry{Scope: steeringScope(goal), QueuedAt: time.Now(), WorkSteering: update})
	if err != nil {
		return err
	}
	// Each append writes exactly one entry, so the work process can poll
	// independently without competing for the goal checkpoint. Serialize
	// writers across the handoff's revision check and append.
	unlock, err := lockProjectFile(m, "steering.lock")
	if errors.Is(err, ErrWorkActive) {
		return fmt.Errorf("another steering update is being saved. Try again")
	}
	if err != nil {
		return err
	}
	defer unlock()
	if expected != nil {
		latest, err := ReadGoal(m)
		if err != nil {
			return err
		}
		current, err := readWorkSteering(m, latest)
		if err != nil {
			return err
		}
		if expected.RunID == "" || latest.RunID != expected.RunID || latest.Status == "complete" ||
			steeringScope(latest) != steeringScope(expected) || steeringScope(goal) != steeringScope(expected) ||
			current.Revision != expected.SteeringRevision {
			return fmt.Errorf("worker or steering changed during handoff. Check the current status")
		}
	}
	f, err := os.OpenFile(m.Path(workSteeringPath), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	line := append(data, '\n')
	n, err := f.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	return errors.Join(err, f.Sync(), f.Close())
}

func readWorkSteering(m *manifest.Manifest, goal *GoalState) (workSteeringState, error) {
	current := workSteeringState{Deferred: make(map[string]bool)}
	data, err := os.ReadFile(m.Path(workSteeringPath))
	if errors.Is(err, os.ErrNotExist) {
		return current, nil
	}
	if err != nil {
		return current, err
	}
	scope := steeringScope(goal)
	// A concurrent append can leave an incomplete last line in this read.
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return current, nil
	}
	for i, line := range bytes.Split(data[:end], []byte{'\n'}) {
		var entry steeringEntry
		if err := json.Unmarshal(line, &entry); err != nil {
			return current, fmt.Errorf("read work steering update %d: %w", i+1, err)
		}
		if entry.Scope != scope {
			continue
		}
		current.Revision++
		if err := current.updateModelSettings(entry.WorkSteering); err != nil {
			return current, fmt.Errorf("read work steering update %d: %w", i+1, err)
		}
		if entry.Mode != "" {
			if entry.Mode != WorkDiscover && entry.Mode != WorkImplement {
				return current, fmt.Errorf("unknown work mode in steering update %d", i+1)
			}
			current.Mode = entry.Mode
		}
		if entry.ClearGuidance || ClearsGuidance(entry.Guidance) {
			current.Guidance = ""
		} else if entry.Guidance != "" {
			current.Guidance = entry.Guidance
		}
		if entry.ClearPreferences || len(entry.Prefer) > 0 {
			current.Prefer = entry.Prefer
		}
		for _, id := range entry.Defer {
			current.Deferred[id] = true
		}
		for _, id := range entry.Undefer {
			delete(current.Deferred, id)
		}
		if entry.Paused != nil {
			current.Paused = *entry.Paused
		}
		if entry.PauseBeforeRepair != nil {
			current.PauseBeforeRepair = *entry.PauseBeforeRepair
		}
	}
	return current, nil
}

func (s workSteeringState) summary() string {
	var details []string
	if s.Mode != "" {
		details = append(details, "mode "+s.Mode)
	}
	if s.Effort != "" {
		details = append(details, "effort "+s.Effort)
	}
	if s.Planner != "" {
		details = append(details, "milestone planner "+s.Planner)
	}
	if s.ReviewPlanner != "" {
		details = append(details, "review planner "+s.ReviewPlanner)
	}
	if s.Guidance != "" {
		details = append(details, "guidance "+fmt.Sprintf("%q", s.Guidance))
	}
	if len(s.Prefer) > 0 {
		details = append(details, "prefer "+strings.Join(s.Prefer, ", "))
	}
	if len(s.Deferred) > 0 {
		symbols := make([]string, 0, len(s.Deferred))
		for symbol := range s.Deferred {
			symbols = append(symbols, symbol)
		}
		slices.Sort(symbols)
		details = append(details, "defer "+strings.Join(symbols, ", "))
	}
	if s.Paused {
		details = append(details, "work paused")
	}
	if s.PauseBeforeRepair {
		details = append(details, "pause before project repair")
	}
	if len(details) == 0 {
		return "default controls"
	}
	return strings.Join(details, " | ")
}

// WorkSteeringStatus shows queued settings and the applied checkpoint revision.
func WorkSteeringStatus(m *manifest.Manifest, goal *GoalState) (string, error) {
	current, err := readWorkSteering(m, goal)
	if err != nil || current.Revision == 0 {
		return "", err
	}
	status := fmt.Sprintf("Steering revision %d applied.", goal.SteeringRevision)
	if current.Revision > goal.SteeringRevision {
		status += fmt.Sprintf(" Revision %d queued.", current.Revision)
	}
	return fmt.Sprintf("%s Latest settings: %s\n", status, current.summary()), nil
}
