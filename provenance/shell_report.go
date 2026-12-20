package provenance

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/ownership"
)

const ShellEvidencePath = ".boundaries/acceptance/shell-provenance.json"

type ShellReport struct {
	Drivers     map[string]synthesis.DriverAttestation `json:"drivers,omitempty"`
	Version     int                                    `json:"version"`
	Pin         string                                 `json:"oracle_digest"`
	Inputs      string                                 `json:"inputs_sha256"`
	Artifact    string                                 `json:"artifact"`
	ArtifactSHA string                                 `json:"artifact_sha256"`
	LedgerSHA   string                                 `json:"ledger_sha256"`
	SourceSHA   string                                 `json:"generated_sha256"`
	ReceiptSHA  string                                 `json:"receipt_sha256"`
	Operations  []string                               `json:"operations"`
	Actions     int                                    `json:"actions"`
	Guards      int                                    `json:"validation_only"`
	Comparisons int                                    `json:"passed_comparisons"`
	Checks      []string                               `json:"passed_checks"`
	Rejected    []string                               `json:"rejected_mutations"`
}

func shellIdentity(m *manifest.Manifest, program *synthesis.Catalog, receipt *synthesis.Receipt) (*ShellReport, error) {
	if m.GoShell() == nil || program == nil || program.Target != "go" || program.Application == nil || receipt == nil ||
		receipt.Digest != program.Digest || receipt.Checksum == "" || receipt.Artifact != m.Synthesis.Binary.Artifact {
		return nil, fmt.Errorf("no accepted application with shell provenance")
	}
	ledger, err := synthesis.HashFile(ownership.Path(m))
	if err != nil {
		return nil, err
	}
	file, err := synthesis.HashFile(m.Path(filepath.Join(m.Targets["go"].Package, m.GoShell().Generated)))
	if err != nil {
		return nil, err
	}
	r := &ShellReport{Version: 1, Pin: program.Digest, Inputs: receipt.Inputs, Artifact: receipt.Artifact, ArtifactSHA: receipt.SHA,
		LedgerSHA: ledger, SourceSHA: file, ReceiptSHA: receipt.Checksum, Comparisons: len(receipt.Cases),
		Checks:     []string{"pinned-source", "compile", "ownership", "handler-calls", "conformance", "binary-acceptance"},
		Operations: []string{synthesis.ApplicationID}, Rejected: []string{"remove-comment", "swap-oracle", "omit-host-call"}}
	live := false
	for _, op := range program.Routes {
		r.Operations = append(r.Operations, op.ID)
		if op.Runtime != nil && op.Runtime.Rule != nil && op.Runtime.Rule.Rows != nil {
			d, err := op.Runtime.Rule.Rows.DriverAttestation(m.Root(), program.Digest)
			if err != nil {
				return nil, fmt.Errorf("%s driver: %w", op.ID, err)
			}
			if d != nil {
				if r.Drivers == nil {
					r.Drivers = map[string]synthesis.DriverAttestation{}
					r.Checks = append(r.Checks, "driver-evidence")
				}
				r.Drivers[op.ID] = *d
			}
		}
		if op.Runtime != nil && op.Runtime.Rule != nil && op.Runtime.Rule.Live != nil {
			live = true
		}
		if op.Runtime != nil && op.Runtime.ValidationOnly {
			r.Guards++
		} else {
			r.Actions++
		}
	}
	if len(program.Routes) > 0 {
		r.Rejected = append(r.Rejected, "change-ir-call")
	}
	if r.Guards > 0 {
		r.Rejected = append(r.Rejected, "relabel-guard")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool {
		return r.Runtime != nil && r.Runtime.Rule != nil && r.Runtime.Rule.Rows != nil
	}) {
		r.Rejected = append(r.Rejected, "bypass-row-decision", "swap-row-method")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool {
		return r.Runtime != nil && r.Runtime.Rule != nil && r.Runtime.Rule.Rows != nil && r.Runtime.Rule.Rows.Flow != nil
	}) {
		r.Rejected = append(r.Rejected, "alter-driver-plan", "detach-driver-result", "change-driver-input")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool {
		return r.Runtime != nil && r.Runtime.Rule != nil && r.Runtime.Rule.Rows != nil && r.Runtime.Rule.Rows.Reply != nil
	}) {
		r.Rejected = append(r.Rejected, "bypass-reply-field")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool {
		return r.Runtime != nil && r.Runtime.Rule != nil && r.Runtime.Rule.Rows != nil && r.Runtime.Rule.Rows.Pages != nil
	}) {
		r.Rejected = append(r.Rejected, "bypass-page-advance")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool {
		return r.Runtime != nil && r.Runtime.Rule != nil && r.Runtime.Rule.Rows != nil && r.Runtime.Rule.Rows.Table != nil
	}) {
		r.Rejected = append(r.Rejected, "bypass-table-details", "swap-table-order")
	}
	if live {
		r.Rejected = append(r.Rejected, "invert-live-guard", "swap-live-method")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool {
		return r.Runtime != nil && r.Runtime.Rule != nil && r.Runtime.Rule.Live != nil && r.Runtime.Rule.Live.Projection != nil
	}) {
		r.Rejected = append(r.Rejected, "bypass-live-count", "bypass-live-choice")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool {
		if r.Runtime == nil || r.Runtime.Rule == nil || r.Runtime.Rule.Live == nil {
			return false
		}
		p := r.Runtime.Rule.Live.Projection
		return p != nil && p.Transform != nil && p.Transform.Skip != nil
	}) {
		r.Rejected = append(r.Rejected, "bypass-live-filter")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool { return len(r.Extensions) > 0 }) {
		r.Rejected = append(r.Rejected, "omit-host-input")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool {
		return slices.ContainsFunc(r.Extensions, func(b synthesis.FlagBinding) bool { return b.Projection != nil })
	}) {
		r.Rejected = append(r.Rejected, "bypass-input-decision")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool { return r.Projected() }) {
		r.Checks = append(r.Checks, "action-wiring")
		r.Rejected = append(r.Rejected, "bypass-action-guard", "change-action-decision-input", "widen-action-flags")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool { return r.Projected() && len(r.Runtime.Path.Ports) > 0 }) {
		r.Rejected = append(r.Rejected, "change-action-argument")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool { return r.Projected() && r.Runtime.Path.Setup == 3 }) {
		r.Rejected = append(r.Rejected, "read-before-validation")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool { return r.Projected() && r.Runtime.Path.Invocation != nil }) {
		r.Checks = append(r.Checks, "sdk-invocation")
		r.Rejected = append(r.Rejected, "swap-sdk-call", "change-sdk-field", "change-group-default")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool { return r.Projected() && r.Runtime.Path.Sequence != nil }) {
		r.Checks = append(r.Checks, "sdk-option-sequence")
		r.Rejected = append(r.Rejected, "bypass-option-list", "redirect-option-key", "swap-option-constructor")
	}
	if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool { return r.Projected() && r.Runtime.Path.Choice != nil }) {
		r.Checks = append(r.Checks, "effect-choice")
		r.Rejected = append(r.Rejected, "bypass-effect-selector", "misroute-effect")
		if slices.ContainsFunc(program.Routes, func(r synthesis.Route) bool {
			return r.Projected() && r.Runtime.Path.Choice != nil && slices.ContainsFunc(r.Runtime.Path.Choice.Cases, func(arm synthesis.EffectCase) bool { return arm.Destination != "" })
		}) {
			r.Rejected = append(r.Rejected, "redirect-effect-path")
		}
	}
	slices.Sort(r.Operations)
	slices.Sort(r.Rejected)
	return r, nil
}

// ReportShell runs only after conformance and acceptance. Exercise the
// exact audit on independent in-memory mutations of the private output.
// Never write a faulty file, even in the staged package.
func ReportShell(ctx context.Context, m *manifest.Manifest, b *ir.Bundle, program *synthesis.Catalog, receipt *synthesis.Receipt) (*ShellReport, error) {
	report, err := shellIdentity(m, program, receipt)
	if err != nil {
		return nil, err
	}
	plan, err := ResolveShell(ctx, m, b, program)
	if err != nil {
		return nil, err
	}
	if _, err := plan.CheckInstalled(m, true); err != nil {
		return nil, err
	}
	body, err := os.ReadFile(m.Path(filepath.Join(m.Targets["go"].Package, plan.spec.Generated)))
	if err != nil {
		return nil, err
	}
	faults := negativeChecks{}
	if _, err := plan.inspect(body, faults); err != nil {
		return nil, err
	}
	if !slices.Equal(report.Rejected, slices.Sorted(maps.Keys(faults))) {
		return nil, fmt.Errorf("missing shell audit controls, expected %v, got %v", report.Rejected, slices.Sorted(maps.Keys(faults)))
	}
	for _, name := range report.Rejected {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		f := faults[name]
		candidate := bytes.Join([][]byte{body[:f.start], []byte(f.replace), body[f.end:]}, nil)
		if _, err := plan.CheckSource(candidate); err == nil || !strings.Contains(err.Error(), f.id) {
			return nil, fmt.Errorf("shell audit failed to isolate %s in %s: %v", name, f.id, err)
		}
	}
	return report, nil
}

// CheckShellReport is cheap enough for status. Current ensures the sealed
// receipt still matches every input and the installed executable. Also
// compare the operation set and exact negative controls, even after edits.
func CheckShellReport(m *manifest.Manifest, program *synthesis.Catalog, receipt *synthesis.Receipt) error {
	path := m.Path(ShellEvidencePath)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return fmt.Errorf("missing shell audit, run work --milestone shell-provenance")
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return fmt.Errorf("shell audit must be a regular file of at most 4 MiB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var got ShellReport
	if err := synthesis.StrictJSON(data, &got); err != nil {
		return fmt.Errorf("invalid shell audit: %w", err)
	}
	expected, err := shellIdentity(m, program, receipt)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, *expected) {
		return fmt.Errorf("shell provenance changed since verification")
	}
	return nil
}

// CurrentShell verifies both receipts and the pinned checkout. This never
// executes a compiled program or asks the model to review its own work.
func CurrentShell(m *manifest.Manifest) error {
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return err
	}
	if pin == nil {
		return fmt.Errorf("missing oracle pin")
	}
	program, err := synthesis.ReadCatalog(m.Path(synthesis.RoutesPath))
	if err != nil {
		return err
	}
	if err := program.Validate(pin.Digest); err != nil {
		return err
	}
	receipt, err := synthesis.Current(m, program)
	if err != nil {
		return err
	}
	if err := CheckShellReport(m, program, receipt); err != nil {
		return err
	}
	sum, _, err := oracle.Digest(m.Path(m.Oracle.Path))
	if err != nil {
		return err
	}
	if sum != pin.Digest {
		return fmt.Errorf("shell oracle changed since acceptance")
	}
	return nil
}
