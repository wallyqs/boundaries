package cli

import (
	"errors"
	"os"
	"slices"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/learn"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Keep the executable visible alongside hand-authored library milestones,
// without adding synthetic symbols to the learner's scope.
func displayMilestones(m *manifest.Manifest, verify bool) (*gate.MilestoneReport, error) {
	report, err := gate.Milestones(m, verify)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	st, readErr := learn.ReadExecutable(m)
	if readErr != nil {
		return nil, readErr
	}
	if st == nil && report == nil {
		return report, err
	}
	if report == nil {
		report = &gate.MilestoneReport{Project: m.Name}
	}
	if st != nil && !slices.ContainsFunc(report.Milestones, func(row gate.MilestoneStatus) bool { return row.ID == "executable" }) {
		report.Milestones = append(report.Milestones, st.Milestone())
	}
	options, err := learn.OptionMilestones(m, report.Milestones, st)
	if err != nil {
		return nil, err
	}
	for _, g := range options {
		if !slices.ContainsFunc(report.Milestones, func(row gate.MilestoneStatus) bool { return row.ID == g.ID }) {
			report.Milestones = append(report.Milestones, g)
		}
	}
	return report, nil
}
