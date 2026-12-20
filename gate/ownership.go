package gate

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wallyqs/boundaries.dev/balance"
	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/ownership"
)

// Balance measures the project's IR/shell balance, consulting the ledger
// for which shell decisions are already accounted for.
func Balance(m *manifest.Manifest, b *ir.Bundle, targets []string) (*balance.Report, *ownership.Ledger, error) {
	ledger, err := ownership.Load(ownership.Path(m))
	if err != nil && !os.IsNotExist(err) {
		return nil, nil, err
	}
	rep, err := balance.Analyze(m, b, targets, ledger.Tracks)
	return rep, ledger, err
}

// ownershipStep checks the ledger and reports the balance. Ledger problems
// fail the gate; the balance is a measurement and only warns, including
// when a shell has grown more decisions since the last checkpoint.
func ownershipStep(r *VerifyReport, m *manifest.Manifest, b *ir.Bundle, targets []string) {
	step := r.step("ownership")
	path := ownership.Path(m)
	rel, _ := filepath.Rel(m.Root(), path)
	rep, ledger, err := Balance(m, b, targets)
	if err != nil {
		step.fail("%v", err)
		return
	}
	if ledger == nil {
		step.Warning = true
		step.note("no ledger at %s yet; `boundaries ownership init` seeds one for review", rel)
	} else {
		cases, _ := conformance.LoadDir(m.Path(m.IR.Conformance))
		problems, notes := ledger.Check(m, b, targets, cases)
		for _, p := range problems {
			step.fail("%s", p)
		}
		for _, n := range notes {
			step.note("%s", n)
		}
		step.note("%d shared decision(s), %d remaining shell decision(s)", len(ledger.Shared), len(ledger.Remaining))
	}
	last, _ := LastProgress(m)
	for _, t := range rep.Targets {
		step.note("%s: %d IR and %d shell decision(s) (%d in hosts), %s from the IR; %d untracked", t.Target, t.IRDecisions, t.ShellDecisions, t.HostDecisions, t.Share(), len(t.Untracked))
		if last == nil {
			continue
		}
		for _, prev := range last.Balance {
			if prev.Target == t.Target && t.ShellDecisions > prev.ShellDecisions {
				step.Warning = true
				step.note("%s: the shell grew from %d to %d decision(s) since the %s checkpoint; move the new ones into the IR or record them as remaining", t.Target, prev.ShellDecisions, t.ShellDecisions, last.Date)
			}
		}
	}
	if n := untracked(rep); n > 0 {
		step.Warning = true
		step.note("%d shell function(s) decide something the ledger does not list; `boundaries balance` names them", n)
	}
}

func untracked(rep *balance.Report) int {
	n := 0
	for _, t := range rep.Targets {
		n += len(t.Untracked)
	}
	return n
}

// Progress is one checkpoint's measurements, appended to
// docs/history/progress.jsonl by `boundaries handoff` so the trend of the
// transcription is a record, not a recollection.
type Progress struct {
	Date       string                    `json:"date"`
	Title      string                    `json:"title,omitempty"`
	Functions  int                       `json:"ir_functions"`
	Public     int                       `json:"ir_public"`
	Cases      int                       `json:"fixture_cases"`
	Measured   int                       `json:"public_measured"`
	Contract   map[string]map[string]int `json:"contract,omitempty"`
	Shared     int                       `json:"shared_decisions"`
	Remaining  int                       `json:"remaining_decisions"`
	Seeded     int                       `json:"seeded_entries"`
	Balance    []ProgressBalance         `json:"balance"`
	Extraction *ExtractionProgress       `json:"extraction,omitempty"`
}

// ExtractionProgress records the outcome and resume point of a learn batch.
type ExtractionProgress struct {
	OracleDigest string   `json:"oracle_digest"`
	Milestone    string   `json:"milestone,omitempty"`
	Selected     []string `json:"selected"`
	Completed    []string `json:"completed"`
	// ExtendedTo is the total case count after extending one existing binding.
	ExtendedTo       int      `json:"extended_to,omitempty"`
	Remaining        []string `json:"remaining"`
	Verified         bool     `json:"verified"`
	VerificationNote string   `json:"verification_note,omitempty"`
	Failure          string   `json:"failure,omitempty"`
}

// ProgressBalance is one target's balance at a checkpoint.
type ProgressBalance struct {
	Target          string `json:"target"`
	IRDecisions     int    `json:"ir_decisions"`
	ShellDecisions  int    `json:"shell_decisions"`
	HostDecisions   int    `json:"host_decisions"`
	UntrackedShells int    `json:"untracked"`
}

// ProgressPath is the checkpoint record.
func ProgressPath(m *manifest.Manifest) string {
	return filepath.Join(m.Root(), "docs", "history", "progress.jsonl")
}

// CollectProgress measures the project now.
func CollectProgress(m *manifest.Manifest, date, title string) (*Progress, error) {
	b, _, err := LoadIR(m, false)
	if err != nil {
		return nil, fmt.Errorf("the IR does not check; fix it before recording a checkpoint: %v", err)
	}
	p := &Progress{Date: date, Title: title, Functions: len(b.FuncList()), Public: len(b.PublicFuncs())}
	if cases, err := conformance.LoadDir(m.Path(m.IR.Conformance)); err == nil {
		p.Cases = len(cases)
		_, coverage := conformance.Validate(cases, b)
		for _, n := range coverage {
			if n > 0 {
				p.Measured++
			}
		}
	}
	if m.Oracle.Inventory != nil {
		if c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract)); err == nil {
			p.Contract = c.Summary()
		}
	}
	rep, ledger, err := Balance(m, b, m.TargetNames())
	if err != nil {
		return nil, err
	}
	if ledger != nil {
		p.Shared, p.Remaining = len(ledger.Shared), len(ledger.Remaining)
		for _, s := range ledger.Shared {
			if s.Seeded {
				p.Seeded++
			}
		}
		for _, r := range ledger.Remaining {
			if r.Seeded {
				p.Seeded++
			}
		}
	}
	for _, t := range rep.Targets {
		p.Balance = append(p.Balance, ProgressBalance{Target: t.Target, IRDecisions: t.IRDecisions, ShellDecisions: t.ShellDecisions, HostDecisions: t.HostDecisions, UntrackedShells: len(t.Untracked)})
	}
	return p, nil
}

// AppendProgress records a checkpoint.
func AppendProgress(m *manifest.Manifest, p *Progress) (string, error) {
	path := ProgressPath(m)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	line, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		return "", err
	}
	return path, nil
}

// LastProgress reads the most recent checkpoint, or nil when none exists.
func LastProgress(m *manifest.Manifest) (*Progress, error) {
	var last *Progress
	err := readProgress(m, func(p *Progress) { last = p })
	return last, err
}

func readProgress(m *manifest.Manifest, visit func(*Progress)) error {
	f, err := os.Open(ProgressPath(m))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		var p Progress
		if err := json.Unmarshal([]byte(text), &p); err != nil {
			return fmt.Errorf("%s: %v", ProgressPath(m), err)
		}
		visit(&p)
	}
	return sc.Err()
}
