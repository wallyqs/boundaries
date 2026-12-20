//go:build darwin || linux

package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	sumi "github.com/wallyqs/boundaries.dev/internal/sumi"
	"github.com/wallyqs/boundaries.dev/internal/sumi/ui"
	"github.com/wallyqs/boundaries.dev/learn"
	"github.com/wallyqs/boundaries.dev/manifest"
)

type coverageResult struct {
	throughput *learn.WorkSummary
	report     *learn.InterfaceProgress
	err        string
}

func (s *codeSession) openCoverage(focus string, missing bool) {
	s.followLatest()
	s.asking = false
	s.milestones, s.report, s.showCommands = true, true, true
	s.coverageFocus, s.showMissing = focus, missing
	s.refreshCoverage()
}

// Loading the IR and hashing a built executable can take several frames.
// Keep terminal key handling independent of these local reads.
func (s *codeSession) refreshCoverage() {
	if s.coverageBusy {
		return
	}
	s.coverageBusy = true
	// Record the queue at the start of every read, including when opening
	// the pane. A change during the read will invalidate the next tick.
	s.queueFile, _ = os.Stat(s.project.Path(learn.SynthesisStatePath))
	project := *s.project
	read := func() coverageResult {
		if fresh, err := manifest.Load(project.Root()); err == nil {
			project = *fresh
		}
		report, err := learn.ReadInterfaceProgress(&project)
		if err != nil {
			return coverageResult{err: err.Error()}
		}
		throughput, _ := learn.ReadThroughput(&project)
		return coverageResult{report: report, throughput: throughput}
	}
	if s.done == nil || s.ctx == nil {
		s.applyCoverage(read())
		return
	}
	s.worker.Add(1)
	go func() {
		defer s.worker.Done()
		event := read()
		select {
		case s.done <- event:
		case <-s.ctx.Done():
		}
	}()
}

func (s *codeSession) applyCoverage(event coverageResult) {
	s.throughput = event.throughput
	s.coverageBusy = false
	s.coverageRead = time.Now()
	s.coverage, s.coverageErr = event.report, event.err
}

func (s *codeSession) coverageView(width, height int) (header, body []*ui.Node) {
	title := "Command coverage"
	p := s.coverage
	if p != nil && p.CLIOptions != nil {
		title = "CLI option coverage"
	} else if p != nil && p.Surface == "library" {
		title = "Library coverage"
	} else if p != nil && p.Surface == "" && p.ReviewTotal > 0 {
		title = "Discovery plan"
	}
	if s.showMissing {
		title = "Missing capabilities"
	}
	header = append(header, sideRow(codeAccent, true, title))
	line := func(color string, bold bool, text string) {
		for _, chunk := range strings.Split(sumi.WrapText(plainCodeText(text), int64(width), "wrap"), "\n") {
			body = append(body, sideRow(color, bold, chunk))
		}
	}
	if s.coverageErr != "" {
		line(codeWarn, false, "Coverage unknown. "+s.coverageErr)
		return
	}
	if p == nil {
		line(codeMuted, false, "Reading saved evidence…")
		return
	}
	rows := p.Rows(s.coverageFocus, s.showMissing)
	active := s.activeWork()
	for _, text := range p.SummaryFor(rows) {
		if strings.HasPrefix(text, "Accepted subsets") && height > 5 {
			header = append(header, sideRow(codeAccent, true, text))
		} else {
			line(codeMuted, false, text)
		}
	}
	if s.goal != nil && s.goal.Status == "running" && s.goal.ActiveTask != nil {
		task := s.goal.ActiveTask
		line(codeAccent, true, "Active · "+task.Stage+"/"+task.Name)
	}
	if !s.showMissing && s.coverageFocus == "" {
		for _, text := range s.throughput.Lines() {
			line(codeMuted, false, text)
		}
	}
	for _, text := range p.SharedLines(s.coverageFocus) {
		line(codeAccent, false, text)
	}
	for _, text := range p.QueueLines() {
		if strings.HasPrefix(text, "Active · ") {
			continue
		}
		color := codeMuted
		if strings.HasPrefix(text, "Blocked") {
			color = codeWarn
		}
		line(color, false, text)
	}
	filter := p.Focused(s.coverageFocus)
	if filter != nil {
		line(codeAccent, true, filter.String())
	}
	for _, op := range rows {
		color := codeWarn
		if len(op.Accepted) > 0 {
			color = codeAccent
		}
		if active.subjects[op.ID] || op.OptionGroup != "" && active.subjects[op.Name] {
			body = append(body, activeLabel(width, op.Label())...)
		} else {
			line(color, true, op.Label())
		}
		if s.coverageFocus != "" || op.Finding != nil && op.Finding.Expansion != nil {
			for _, source := range p.CommandSourceLines(op) {
				line(codeMuted, false, source)
			}
		}
		if op.Scope != "" {
			line(codeMuted, false, op.Scope)
		}
		if !s.showMissing {
			if op.Adapter != "" && len(op.Effects) > 0 {
				line(codeMuted, false, op.Adapter+" · "+strings.Join(op.Effects, " → "))
			}
			if len(op.Required) > 0 {
				line(codeMuted, false, fmt.Sprintf("Runtime IR %d/%d · %d observations", len(op.Verified), len(op.Required), len(op.Observed)))
			}
			if len(op.Accepted) > 0 {
				line(codeMuted, false, strings.Join(op.Accepted, ", "))
			}
		}
		if len(op.FollowUp) > 0 {
			line(codeWarn, false, "Follow-up · "+strings.Join(op.FollowUp, ", "))
		}
		for _, need := range op.Missing {
			line(codeWarn, false, need)
		}
	}
	if len(rows) == 0 && (p.Leaves > 0 || p.Application != nil) && s.showMissing && (filter == nil || filter.Leaves > 0 || filter.Application) {
		line(codeMuted, false, "No missing capabilities recorded for this selection.")
	} else if len(rows) == 0 && p.Leaves > 0 && filter == nil {
		line(codeMuted, false, "No matching operations in this view.")
	}
	return
}
