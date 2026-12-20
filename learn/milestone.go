package learn

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/manifest"
)

func recordMilestone(m *manifest.Manifest, opts Options, batch *gate.ExtractionProgress, runErr error) error {
	out := opts.Out
	if runErr != nil {
		batch.Failure = runErr.Error()
	}
	date := time.Now().UTC().Format("2006-01-02")
	title := "Learn " + strings.Join(batch.Selected, ", ")
	if batch.ExtendedTo > 0 {
		title = fmt.Sprintf("Extend %s to %d measured cases", strings.Join(batch.Selected, ", "), batch.ExtendedTo)
	}
	progress, err := gate.CollectProgress(m, date, title)
	if err != nil {
		return err
	}
	progress.Extraction = batch
	history, err := gate.AppendProgress(m, progress)
	if err != nil {
		return err
	}
	if batch.Verified {
		opts.workRun.verified(progress.Public, progress.Cases)
	}
	var summary strings.Builder
	fmt.Fprintf(&summary, "# Current extraction milestone\n\n%s\n\n", title)
	fmt.Fprintf(&summary, "- Oracle digest `%s`\n", batch.OracleDigest)
	fmt.Fprintf(&summary, "- Completed — %s\n", symbolList(batch.Completed))
	fmt.Fprintf(&summary, "- Remaining — %s\n", symbolList(batch.Remaining))
	fmt.Fprintf(&summary, "- %d public functions and %d oracle fixtures\n", progress.Public, progress.Cases)
	if batch.Verified {
		summary.WriteString("- Verification passed on all configured targets.\n")
	} else if batch.VerificationNote != "" {
		fmt.Fprintf(&summary, "- %s\n", batch.VerificationNote)
	} else {
		summary.WriteString("- Verification is incomplete. See the failure in the checkpoint history.\n")
	}
	summary.WriteString("\n[Checkpoint history](history/progress.jsonl)\n")
	if len(batch.Remaining) > 0 {
		summary.WriteString("\nRun `boundaries learn --extract 3 --dry-run` to preview the next batch.\n")
	} else if batch.Verified && batch.Milestone != "" {
		fmt.Fprintf(&summary, "\nRun `boundaries work --milestone %s` to continue discovering behaviors for this roadmap milestone.\n", batch.Milestone)
	} else if batch.Verified {
		summary.WriteString("\nThe current inventory is complete. Extend the oracle inventory and probe to begin the next milestone.\n")
	} else {
		summary.WriteString("\nRun `boundaries verify` to diagnose the verification failure.\n")
	}
	path := m.Path("docs/EXTRACTION.md")
	if err := os.WriteFile(path, []byte(summary.String()), 0o644); err != nil {
		return err
	}
	rel, _ := filepath.Rel(m.Root(), history)
	fmt.Fprintf(out, "recorded extraction milestone in docs/EXTRACTION.md and %s\n", filepath.ToSlash(rel))
	if len(batch.Remaining) > 0 {
		fmt.Fprintf(out, "next oracle symbol is %s (%d pending)\n", batch.Remaining[0], len(batch.Remaining))
	}
	return nil
}

func symbolList(symbols []string) string {
	if len(symbols) == 0 {
		return "none"
	}
	return strings.Join(symbols, ", ")
}
