//go:build darwin || linux

package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/wallyqs/boundaries.dev/learn"
	"github.com/wallyqs/boundaries.dev/manifest"
)

func canReviewMeasurement(m *manifest.Manifest) bool {
	return m.Synthesis != nil && (m.Synthesis.Discover || m.Synthesis.Python || m.Synthesis.Driver != nil)
}

// Only the UI loop owns the prompt. Never block the terminal on a worker
// read or route an approval through model selection or the steering log.
type codeMeasurement struct {
	req   learn.MeasurementRequest
	reply chan bool
}

func (s *codeSession) requestMeasurement(ctx context.Context, req learn.MeasurementRequest) (bool, error) {
	prompt := &codeMeasurement{req: req, reply: make(chan bool, 1)}
	select {
	case s.done <- prompt:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	select {
	case allow := <-prompt.reply:
		return allow, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (s *codeSession) showMeasurement(prompt *codeMeasurement) {
	s.landing = nil
	s.followLatest()
	s.measurement = prompt
	s.report, s.queryLabel = true, "Measurement approval"
	req := prompt.req
	s.panel = []codeLine{
		{phase: "QUERY", text: "Run the pinned oracle?"},
		{phase: "ORACLE", text: plainCodeText(req.Oracle)},
		{phase: "PATH", text: plainCodeText(req.Path)},
		{phase: "ADAPTER", text: plainCodeText(req.Engine)},
		{phase: "TARGETS", text: strings.Join(req.Targets, ", ")},
	}
	if req.Commit != "" {
		s.panel = append(s.panel, codeLine{phase: "COMMIT", text: req.Commit})
	}
	s.panel = append(s.panel,
		codeLine{phase: "DIGEST", text: req.Digest},
		codeLine{phase: "DETAIL", text: "Measurement runs code on this computer. Approve only an oracle and driver you trust."},
		codeLine{phase: "QUERY", text: "Remember this choice for this pin"},
		codeLine{phase: "›", text: "allow measurement"},
		codeLine{phase: "›", text: "decline measurement"})
}

func (s *codeSession) measurementCommand(line string) (bool, error) {
	line = strings.TrimSuffix(line, ".")
	if s.measurement != nil && (line == "pause work" || line == "/pause") {
		return true, fmt.Errorf("measurement is already on hold. Use /deny to pause for this pin")
	}
	switch line {
	case "allow measurement", "approve measurement", "/approve", "decline measurement", "/deny":
		if s.follow || s.measurement == nil {
			return true, fmt.Errorf("no pending approval in this session")
		}
		allow := line == "allow measurement" || line == "approve measurement" || line == "/approve"
		executable := s.measurement.req.Executable
		s.measurement.reply <- allow
		s.measurement = nil
		s.followLatest()
		if allow {
			s.note("APPROVAL", "Approved for this pin. Rechecking the checkout before measurement.")
			if executable {
				s.showExecutable()
			} else {
				s.openCoverage("", false)
			}
		} else {
			s.note("APPROVAL", "Measurement declined. Use /measurement to reconsider.")
		}
		return true, nil
	case "/measurement", "review measurement":
		if s.follow {
			return true, fmt.Errorf("follow mode is read-only")
		}
		if s.measurement != nil {
			s.showMeasurement(s.measurement)
			return true, nil
		}
		if st, _ := learn.ReadExecutable(s.project); st != nil && !s.managed {
			return true, s.buildExecutable(true)
		}
		if s.managed || s.switching != nil || !canReviewMeasurement(s.project) {
			return true, fmt.Errorf("review measurement in an idle synthesis project")
		}
		s.settings.options.ReviewMeasurement = true
		s.start()
		s.settings.options.ReviewMeasurement = false
		return true, nil
	}
	return false, nil
}
