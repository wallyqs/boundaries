package learn

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// A new project can still work through its public surface without an
// execution adapter. Keep each reviewed proposal separate from acceptance.
func (q *synthesisQueue) reviewUnbound(ctx context.Context, rounds int) error {
	s := q.st
	s.Scope = nil
	for _, entry := range q.plan.Milestones {
		op := q.inv.Lookup(entry.ID)
		if s.Focus != "" && s.Focus != entry.ID && !synthesis.Matches(*op, s.Focus) && !strings.EqualFold(s.Focus, "focus on executable commands") {
			continue
		}
		s.Scope = append(s.Scope, entry.ID)
	}
	if len(s.Scope) == 0 {
		return fmt.Errorf("no public operation matches %q", s.Focus)
	}
	reason := "The indexed interfaces need a trusted measurement driver. Discovery is saved in " + synthesis.PlanPath
	if s.Phase == "discovery" {
		reason = "Discovery saved. Type implement plan to continue."
	}
	if !synthesisModel(q.opts) {
		q.resetGraph()
		s.Status, s.Detail = "blocked", reason
		if s.Phase == "discovery" {
			s.Status = "complete"
		}
		q.opts.report(s.Status, "%s", reason)
		return s.save(q.m)
	}
	return q.run(ctx, rounds, func(ctx context.Context) error {
		for _, id := range s.Scope {
			entry := q.entry(id)
			t := SynthesisTask{Stage: "discovery", Name: id, Operations: []string{id}, Inputs: q.plan.InventoryHash}
			q.add(t, entry.Reviewed(), func(ctx context.Context) error { return q.review(ctx, id) })
		}
		if s.Phase != "discovery" {
			q.add(SynthesisTask{Stage: "adapters", Name: "measurement", Operations: s.Scope, Reason: reason}, false, nil)
		}
		return nil
	})
}

// Keep ownership while idle. No model calls, scans or retries are made until
// the operator changes steering or supplies a new project configuration.
func (q *synthesisQueue) waitForSupport(ctx context.Context) error {
	m, s := q.m, q.st
	path := m.Path(manifest.FileName)
	start, err := os.Stat(path)
	if err != nil {
		return err
	}
	s.Status, s.Active = "waiting", ""
	if err := s.save(m); err != nil {
		return err
	}
	q.opts.report("waiting", "%s Watching for steering or a configuration change.", s.Detail)
	err = waitForDiscoveryChange(ctx, func() (bool, error) {
		changed, err := q.changed()
		if changed || err != nil {
			return changed, err
		}
		now, err := os.Stat(path)
		if err != nil {
			return false, nil
		}
		return !os.SameFile(start, now) || start.ModTime() != now.ModTime() || start.Size() != now.Size(), nil
	})
	if err != nil {
		if ctx.Err() == nil {
			return err
		}
		s.Status = "paused"
		return s.save(m)
	}
	fresh, err := manifest.Load(m.Root())
	if err != nil {
		return err
	}
	if fresh.Synthesis == nil || !fresh.Synthesis.Discover || fresh.Oracle.Path != m.Oracle.Path || fresh.Oracle.Pin != m.Oracle.Pin {
		return fmt.Errorf("project scope changed. Reopen code to inspect the new scope")
	}
	current, err := oracle.ReadPin(fresh)
	if err != nil {
		return err
	}
	if current == nil || current.Digest != q.pin.Digest || current.Commit != q.pin.Commit {
		return fmt.Errorf("oracle pin changed while waiting. Reopen code to inspect the new pin")
	}
	if err := checkOraclePin(fresh, q.pin); err != nil {
		return err
	}
	*m = *fresh
	return nil
}
