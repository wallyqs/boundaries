//go:build darwin || linux

package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/learn"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/provenance"
)

// A section has a short model-facing description and local display lines.
// Raw diagnostics, the work log, and steering never go to the query model.
type codeReport struct {
	at        time.Time
	index     map[string]string
	rows      map[string][]codeLine
	plan      []codeMilestone
	localOnly bool
}

type codeMilestone struct {
	id, title, state        string
	done, total, discovered int
	subjects                []string
	shellAudit              bool
}

// Count only the fixed roadmap. A new discovery doesn't change the
// denominator, and a partial milestone must never round up to 100%.
func plannedPercent(done, total int) string {
	if total == 0 {
		return "—"
	}
	return fmt.Sprintf("%d%%", 100*done/total)
}

func newCodeReport() *codeReport {
	return &codeReport{at: time.Now(), index: make(map[string]string), rows: make(map[string][]codeLine)}
}

func (r *codeReport) add(key, label, text string) {
	r.rows[key] = append(r.rows[key], codeLine{r.at, label, text})
}

func (r *codeReport) section(key, label, text string) {
	r.index[key] = text
	r.add(key, label, text)
}

func readCodeReport(m *manifest.Manifest, goal *learn.GoalState, stage learn.WorkEvent, preflight string) *codeReport {
	r := newCodeReport()
	if m.Synthesis != nil {
		if p, err := learn.ReadInterfaceProgress(m); err != nil {
			r.add("commands", "PENDING", "Coverage unknown. "+err.Error())
		} else {
			r.index["commands"] = "Executable interface coverage, scoped decisions, generated routes and scenarios on the current artifact"
			r.index["capabilities"] = "Missing capabilities and currently blocked operations"
			for _, text := range append(p.Summary(), p.QueueLines()...) {
				r.add("commands", "SCOPE", text)
			}
			for _, op := range p.Rows("", false) {
				r.add("commands", "ROUTE", op.Label())
				for _, gap := range op.Missing {
					r.add("capabilities", "PENDING", op.Name+" · "+gap)
				}
			}
		}
	}
	review, reviewErr := learn.ReadExploration(m)
	if reviewErr != nil {
		r.section("exploration", "REVIEW", "Cannot read the source review. "+reviewErr.Error())
	} else if review != nil {
		r.section("exploration", "REVIEW", review.State+"  ·  "+review.Summary())
		if review.State == "complete" {
			r.add("exploration", "SCOPE", "The last source review finished. Only oracle measurements count toward implementation.")
		}
		if review.Active != "" {
			r.add("exploration", "SOURCE", review.Active)
		}
	} else {
		r.section("exploration", "REVIEW", "No source review checkpoint for this oracle yet.")
	}
	report, err := displayMilestones(m, false)
	var checkpoint *gate.Progress
	if err == nil {
		r.roadmap(report.Milestones)
		plan, planErr := learn.ReadDiscoveryPlan(m, report.Milestones)
		if planErr != nil {
			r.add("discovery", "DETAIL", planErr.Error())
		} else if plan != nil {
			r.index["discovery"] = "Proposed IR milestones, remaining behaviors and readiness"
			r.add("discovery", "IR PLAN", plan.Summary())
			for _, g := range plan.Milestones {
				for _, b := range g.Behaviors {
					if b.DraftFailed > 0 {
						r.add("discovery", "DRAFT", b.Symbol+" · "+b.Reason)
					}
				}
			}
			for _, g := range plan.Proposals {
				if g.Kind == "option" {
					done, total := g.Progress()
					r.add("discovery", "OPTIONS", fmt.Sprintf("%s · %d/%d verified scopes · %d pending", g.ID, done, total, total-done))
					continue
				}
				r.add("discovery", "PROPOSED", fmt.Sprintf("%s · %d %s candidates in %s for review", g.ID, len(g.Behaviors), g.Kind, g.Source))
			}
			if review != nil {
				if progress := review.ProgressFor(plan); progress.Unreviewed > 0 {
					r.add("exploration", "PENDING", progress.Summary())
				}
			}
			if matches := review.MatchPlan(plan); matches != nil {
				r.add("discovery", "REVIEW", matches.Summary())
			}
			if c := plan.Counts(); c.Total > c.Verified || plan.OptionCounts().Pending() > 0 {
				r.add("discovery", "PENDING", "Use /plan or d in follow mode to see remaining behaviors.")
			}
		}
		checkpoint = report.LastCheckpoint
	} else {
		r.index["roadmap"] = "No readable roadmap"
		if errors.Is(err, os.ErrNotExist) {
			r.add("roadmap", "ROADMAP", "No roadmap available. Define the initial milestones in docs/milestones.json.")
		} else {
			r.add("roadmap", "ROADMAP", "Cannot read the current roadmap. "+err.Error())
		}
		checkpoint, err = gate.LastProgress(m)
	}
	if err != nil {
		r.index["checkpoint"] = "Checkpoint unavailable"
		r.add("checkpoint", "IR", "Cannot read the checkpoint. "+err.Error())
	} else if checkpoint != nil {
		label := "Checkpoint"
		if checkpoint.Extraction != nil && checkpoint.Extraction.Verified {
			label = "Verified checkpoint"
		}
		r.section("checkpoint", "IR", fmt.Sprintf("%s  ·  %d public functions  ·  %d fixture cases", label, checkpoint.Public, checkpoint.Cases))
		if checkpoint.Title != "" {
			r.add("checkpoint", "LATEST", checkpoint.Title)
		}
	} else {
		r.section("checkpoint", "IR", "No saved extraction checkpoint yet.")
	}
	if throughput, err := learn.ReadThroughput(m); err == nil {
		// An attached worker can have stricter limits than the UI.
		if goal != nil && throughput.RunID == goal.RunID {
			r.localOnly = throughput.Budget["max_model_calls"] > 0 || throughput.StopAfterUSD > 0 || throughput.ModelScope == "acquisition"
		}
		for _, line := range throughput.Lines() {
			r.add("run", "RATE", line)
		}
	}
	if goal == nil {
		r.section("run", "WORK", "No saved work run.")
		return r
	}
	runText := strings.ToUpper(goal.Status)
	if goal.IsSynthesis() {
		r.section("run", "WORK", runText+" · "+goal.Detail)
		return r
	}
	if run := goal.Run; run != nil {
		runText += fmt.Sprintf("  ·  %d rounds this run  ·  %+d verified functions  ·  %+d cases", run.Rounds, run.Functions, run.Fixtures)
		if run.Actions != 0 {
			runText += fmt.Sprintf("  ·  %+d verified CLI actions", run.Actions)
		}
		if run.LastVerified != nil {
			runText += "  ·  last verified " + run.LastVerified.Local().Format("15:04:05")
		}
	} else {
		runText += fmt.Sprintf("  ·  %d total rounds", goal.Rounds)
	}
	r.section("run", "WORK", runText)
	if !goal.Roadmap && len(goal.Milestones) > 0 {
		r.add("run", "SCOPE", strings.Join(goal.Milestones, ", "))
	}
	if goal.Status == "running" && stage.Message != "" {
		r.add("run", "ACTIVE", stage.Message)
	} else if goal.Status != "waiting" && goal.Detail != "" {
		r.add("run", "STATUS", goal.Detail)
	}
	if !stage.Time.IsZero() && goal.Status == "running" && r.at.Sub(stage.Time) >= 45*time.Second {
		r.add("run", "UPDATED", "Last worker update "+r.at.Sub(stage.Time).Round(time.Second).String()+" ago")
	}
	r.index["blockers"] = fmt.Sprintf("Current blockers, pending symbols and retries. %d deferred discoveries", len(goal.DiscoveryFailures))
	if preflight != "" {
		r.add("blockers", "PROBES", preflight)
	}
	if goal.Status == "waiting" {
		text := goal.Detail
		if goal.NextRetry != nil {
			text, _, _ = strings.Cut(text, ". ")
			text = strings.TrimSuffix(text, ".") + "  ·  retry scheduled for " + goal.NextRetry.Local().Format("15:04:05")
		}
		r.add("blockers", "WAITING", text)
	}
	if n := len(goal.DiscoveryFailures); n > 0 {
		r.add("blockers", "DEFERRED", fmt.Sprintf("%d discoveries deferred", n))
	}
	if b := goal.Blocker; b != nil {
		if len(b.Symbols) > 0 {
			r.add("blockers", "PENDING", strings.Join(b.Symbols, ", "))
		}
		if n := len(b.Diagnostics); n > 0 && (goal.Status == "paused" || goal.Status == "waiting") {
			r.add("blockers", "DETAIL", b.Diagnostics[n-1])
		}
	}
	if len(r.rows["blockers"]) == 0 {
		r.add("blockers", "BLOCKERS", "No current blocker recorded.")
	}
	return r
}

func (r *codeReport) roadmap(rows []gate.MilestoneStatus) {
	var ready, symbols, implemented, checks, evidence, extra int
	discovery := false
	r.index["milestones"] = "All milestones with local status and item counts"
	r.index["pending"] = "Outstanding planned symbols and checks"
	for _, row := range rows {
		key := "milestone/" + row.ID
		label := strings.ToUpper(strings.ReplaceAll(row.State, "_", " "))
		if row.State == "ready" || row.State == "verified" {
			ready++
		}
		m := codeMilestone{id: row.ID, title: row.Title, state: row.State, discovered: len(row.Discovered)}
		for _, symbol := range row.Discovered {
			m.subjects = append(m.subjects, symbol.ID)
		}
		done := 0
		for _, symbol := range row.Symbols {
			m.subjects = append(m.subjects, symbol.ID)
			ok := len(symbol.Targets) > 0 && !slices.ContainsFunc(symbol.Targets, func(t gate.MilestoneTargetStatus) bool {
				return t.State != contract.Implemented || t.Fixtures == 0
			})
			state := "PENDING"
			if ok {
				done++
				implemented++
				state = "MEASURED"
			} else {
				r.add("pending", "SYMBOL", row.ID+"  ·  "+symbol.ID)
			}
			r.add(key, state, symbol.ID)
		}
		for _, check := range row.Checks {
			text := check.Name
			if check.Option != "" {
				text += " · " + check.Reason
				m.subjects = append(m.subjects, check.Option)
			}
			if check.Operation != "" {
				m.subjects = append(m.subjects, check.Operation)
			}
			if check.Evidence == provenance.ShellEvidencePath {
				m.shellAudit = true
			}
			state := "PENDING"
			if check.Recorded {
				done++
				evidence++
				state = "RECORDED"
			} else {
				r.add("pending", "CHECK", row.ID+"  ·  "+text)
			}
			r.add(key, state, text)
		}
		symbols += len(row.Symbols)
		checks += len(row.Checks)
		total := len(row.Symbols) + len(row.Checks)
		m.done, m.total = done, total
		r.plan = append(r.plan, m)
		extra += len(row.Discovered)
		discovery = discovery || row.Discovery != nil && row.Discovery.AfterAcceptance
		text := fmt.Sprintf("%s  ·  %d/%d planned (%s)  ·  %s", row.ID, done, total, plannedPercent(done, total), row.Title)
		if n := len(row.Discovered); n > 0 {
			text += fmt.Sprintf("  ·  +%d discoveries", n)
		}
		r.index[key] = label + " " + text
		r.add("milestones", label, text)
		r.rows[key] = append([]codeLine{{r.at, label, text}}, r.rows[key]...)
	}
	done, total := implemented+evidence, symbols+checks
	r.section("roadmap", "ROADMAP", fmt.Sprintf("%d/%d milestones ready  ·  %d/%d planned items (%s)", ready, len(rows), done, total, plannedPercent(done, total)))
	r.add("roadmap", "EVIDENCE", fmt.Sprintf("%d/%d planned symbols  ·  %d/%d checks recorded  ·  no new gate run", implemented, symbols, evidence, checks))
	if len(r.rows["pending"]) == 0 {
		r.add("pending", "PLANNED", "All planned items have local evidence.")
	}
	if discovery || extra != 0 {
		text := fmt.Sprintf("%d additional behaviors with verified checkpoints", extra)
		if discovery {
			text += "  ·  discovery is open-ended"
		}
		r.section("discovery", "DISCOVER", text)
	}
}
