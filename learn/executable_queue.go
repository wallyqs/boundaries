package learn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

const cliRequestPath = ".boundaries/executable-request"

// CanQueueExecutable reports whether the ordinary worker has a library
// roadmap with checkpoints at which an executable request can be consumed.
func CanQueueExecutable(m *manifest.Manifest) bool {
	return BuiltinExecutable(m) && m.Oracle.Inventory != nil && m.Oracle.Inventory.Kind == "command" &&
		(m.Synthesis == nil || !m.Synthesis.Discover)
}

// RequestExecutable asks an inventory worker to pick up the independent
// executable milestone at its next checkpoint. This is never consent.
func RequestExecutable(m *manifest.Manifest) error {
	if !BuiltinExecutable(m) {
		return fmt.Errorf("this project does not use the built-in executable profile")
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return err
	}
	if pin == nil {
		return fmt.Errorf("wait for the oracle pin before requesting an executable")
	}
	return synthesisFile(m, cliRequestPath, []byte(pin.Digest+"\n"))
}

func executableRequested(m *manifest.Manifest, pin *oracle.Pin) bool {
	data, _, err := stageFile(m.Root(), cliRequestPath)
	return err == nil && strings.TrimSpace(string(data)) == pin.Digest
}

func executeMilestone(ctx context.Context, m *manifest.Manifest, opts Options) error {
	if !BuiltinExecutable(m) {
		return fmt.Errorf("the executable milestone requires a supported target without a configured driver")
	}
	pin, err := prepareSynthesis(ctx, m)
	if err != nil {
		return err
	}
	profiles, err := executableProfiles(m, pin)
	if err != nil {
		return err
	}
	return runExecutable(ctx, m, pin, opts, profiles)
}

// Projects initialized for automatic discovery can use this driver directly.
// Inventory projects retain their library goals and opt in from the prompt.
func (q *synthesisQueue) bootstrapCLI(ctx context.Context) (bool, error) {
	m, pin, s, opts := q.m, q.pin, q.st, q.opts
	if !BuiltinExecutable(m) || m.Synthesis == nil || !m.Synthesis.Discover || s.Focus != "" || opts.Phase != "" && opts.Phase != "all" && opts.Phase != "discovery" {
		return false, nil
	}
	profiles, err := executableProfiles(m, pin)
	if err != nil || len(profiles) == 0 {
		return false, err
	}
	if _, err := os.Stat(m.Path(synthesis.CLIStatePath)); os.IsNotExist(err) {
		proposal, err := proposedExecutable(m, pin, profiles[0])
		if err != nil {
			return true, err
		}
		if err := proposal.save(m); err != nil {
			return true, err
		}
	}
	opts.report("executable", "Proposed executable milestone %s from %s", runnerPaths(m), profiles[0].Entry.Source)
	if s.Phase == "discovery" {
		return false, nil
	}
	// A plain noninteractive inventory cannot grant permission or bind a
	// model. The saved proposal is visible to the next code session.
	if opts.ConfirmMeasurement == nil {
		if _, err := os.Stat(m.Path(cliApprovalPath)); os.IsNotExist(err) {
			s.Active, s.Status, s.Detail = "", "paused", "Executable proposed. Open code to review measurement."
			opts.report("paused", "%s", s.Detail)
			return true, s.save(m)
		}
	}
	s.Scope = []string{synthesis.ApplicationID}
	s.Active = "shell/" + synthesis.ApplicationID
	q.resetGraph()
	if err := s.save(m); err != nil {
		return true, err
	}
	previous, err := ReadExecutable(m)
	if err == nil && previous != nil && previous.Status == "verified" && slices.ContainsFunc(profiles, previous.Profile.Equal) && !opts.ReviewMeasurement {
		opts.report("executable", "Current executable %s passes its saved checks", previous.Artifacts())
	} else {
		err = runExecutable(ctx, m, pin, opts, profiles)
	}
	s.Active = ""
	s.Status, s.Detail = "complete", "The supported executable checks passed. See /executable for the measured scope."
	if err != nil {
		s.Status, s.Detail = "paused", clipTraceText(redactTraceText(err.Error()), 512)
	}
	q.add(SynthesisTask{Stage: "acceptance", Name: synthesis.ApplicationID, Operations: s.Scope, Inputs: q.plan.InventoryHash, Reason: s.Detail}, err == nil, nil)
	return true, errors.Join(err, s.save(m))
}

// The long-running inventory loop checks for opt-in even while other
// symbols are incomplete. A blocked executable never starves library work.
type executableWatch struct {
	enabled        bool
	seen           bool
	input          string
	optionSnapshot string
	pendingGroups  []string
}

func (w *executableWatch) pending(m *manifest.Manifest, pin *oracle.Pin) bool {
	return w.enabled && executableRequested(m, pin)
}
func (w *executableWatch) advance(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin, opts Options) error {
	if !w.enabled {
		return nil
	}
	requested := w.pending(m, pin)
	if requested {
		if err := os.Remove(m.Path(cliRequestPath)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	info, err := os.Stat(m.Path(m.IR.Root))
	if err != nil {
		return err
	}
	input := fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano())
	if !requested && w.seen && input == w.input {
		return nil
	}
	w.input, w.seen = input, true
	profiles, err := executableProfiles(m, pin)
	if err != nil {
		return err
	}
	if requested {
		return runExecutable(ctx, m, pin, opts, profiles)
	}
	if len(profiles) == 0 {
		return nil
	}
	prior, err := ReadExecutable(m)
	if err != nil {
		return err
	}
	if prior == nil || prior.Status == "proposed" {
		proposal, err := proposedExecutable(m, pin, profiles[0])
		if err != nil {
			return err
		}
		if prior != nil && prior.Version == proposal.Version && prior.Profile.Equal(proposal.Profile) &&
			slices.Equal(prior.Runners, proposal.Runners) && slices.Equal(prior.Checks, proposal.Checks) {
			return nil
		}
		opts.report("executable", "Proposed %s. Executable checks require local measurement approval", runnerPaths(m))
		return proposal.save(m)
	}
	if prior.Status == "stale" {
		return runExecutable(ctx, m, pin, opts, profiles)
	}
	return nil
}

// Once the library gate passes, promote the inventory's measurable options
// into one private executable build. A receipt covers the set, so a fresh
// checkpoint with no new candidates costs no model calls or comparisons.
func (w *executableWatch) advanceOptions(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin, opts Options, rows []gate.MilestoneStatus, state *GoalState) (OptionCounts, error) {
	var counts OptionCounts
	if !w.enabled || !symbolScope(rows) {
		return counts, nil
	}
	plan := opts.discoveryPlan
	if plan == nil || !plan.Declared || !slices.ContainsFunc(plan.Proposals, func(g DiscoveryMilestone) bool { return g.Kind == "option" }) {
		// A library adapter can create its inventory during the last
		// extraction round. A library-only project needs no CLI plan.
		groups, err := optionGroups(m, rows, nil)
		if err != nil || len(groups) == 0 {
			return counts, err
		}
		plan, err = buildDiscoveryPlan(ctx, m, opts, rows, pin.Digest)
		if err != nil {
			return counts, err
		}
	}
	if err := plan.refreshFunctions(m, rows); err != nil {
		var rebuildErr error
		plan, rebuildErr = buildDiscoveryPlan(ctx, m, opts, rows, pin.Digest)
		if rebuildErr != nil {
			return counts, rebuildErr
		}
	}
	refresh := func() error {
		if err := plan.refreshOptions(m, rows); err != nil {
			return err
		}
		counts = plan.OptionCounts()
		if counts.Total == 0 {
			return nil
		}
		snapshot := counts
		state.CLIOptions = &snapshot
		w.pendingGroups = nil
		for _, g := range plan.Proposals {
			if g.Kind == "option" && slices.ContainsFunc(g.Behaviors, func(b DiscoveryBehavior) bool { return !b.Verified }) {
				w.pendingGroups = append(w.pendingGroups, g.ID)
			}
		}
		if key := synthesisHash(plan.Milestones, plan.Proposals); key != w.optionSnapshot {
			if err := plan.save(m); err != nil {
				return err
			}
			w.optionSnapshot = key
			opts.report("options", "%s", counts.Summary())
		}
		return nil
	}
	if err := refresh(); err != nil || counts.Ready == 0 {
		return counts, err
	}
	profiles, err := executableProfiles(m, pin)
	if err != nil {
		return counts, err
	}
	if len(profiles) == 0 {
		return counts, fmt.Errorf("no supported executable entry point for the option probes")
	}
	if len(profiles) == 1 {
		// No ambiguous choices. The existing approval is still mandatory.
		opts.NoModel = true
		if opts.ConfirmMeasurement == nil {
			ok, err := approveMeasurementScope(ctx, m, pin, opts, nil, cliApprovalPath, executableScope(profiles[0]))
			if err != nil {
				return counts, err
			}
			if !ok {
				return counts, ErrMeasurementDeclined
			}
		}
	}
	before := counts.Verified
	state.Status, state.Detail, state.Blocker, state.NextRetry = "running", "Comparing the pending CLI options against the pinned oracle.", nil, nil
	if err := saveGoal(m, state); err != nil {
		return counts, err
	}
	if err := runExecutable(ctx, m, pin, opts, profiles); err != nil {
		return counts, err
	}
	if err := refresh(); err != nil {
		return counts, err
	}
	state.Rounds++
	if state.Run != nil {
		state.Run.Rounds++
		state.Run.OptionScopes += counts.Verified - before
	}
	if counts.Ready > 0 {
		return counts, fmt.Errorf("the selected executable profile did not cover all eligible options")
	}
	return counts, nil
}
