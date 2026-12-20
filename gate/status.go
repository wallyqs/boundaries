package gate

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// Status renders the project's state as separate claims: what the IR
// declares, what the fixtures measure, what each package contains, what the
// contract classifies and which oracle it all comes from. A declared
// binding, a generated line and a replayed fixture are three different
// claims, so they are reported apart.
func Status(m *manifest.Manifest) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "project   %s (packages %s)\n", m.Name, m.PackageVersion)

	// Oracle
	pinned, _ := oracle.ReadPin(m)
	cur, err := oracle.Inspect(m)
	switch {
	case err != nil:
		fmt.Fprintf(&sb, "oracle    %s: checkout missing at %s\n", m.Oracle.Name, m.Oracle.Path)
	case pinned == nil:
		fmt.Fprintf(&sb, "oracle    %s at %s (%d files, digest %s), not pinned\n", m.Oracle.Name, shortCommit(cur.Commit), cur.Files, cur.Digest[:12])
	default:
		drift := oracle.Drift(cur, pinned)
		state := "matches the pin"
		if len(drift) > 0 {
			state = "DRIFT: " + strings.Join(drift, "; ")
		}
		fmt.Fprintf(&sb, "oracle    %s at %s (%d files), pinned %s, measured %s; %s\n", m.Oracle.Name, shortCommit(cur.Commit), cur.Files, shortCommit(pinned.Commit), orNone(pinned.MeasuredAt), state)
	}

	// IR
	b, diags, err := LoadIR(m, false)
	if err != nil {
		fmt.Fprintf(&sb, "ir        %s: %d error(s); run `boundaries ir check`\n", m.IR.Root, countErrors(diags))
		return sb.String()
	}
	public := len(b.PublicFuncs())
	fmt.Fprintf(&sb, "ir        %d module(s), %d function(s) (%d public), %d record(s), %d host(s)\n", len(b.Modules), len(b.FuncList()), public, len(b.RecordList()), len(b.HostList()))

	// Fixtures
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		fmt.Fprintf(&sb, "fixtures  unreadable: %v\n", err)
	} else {
		problems, coverage := conformance.Validate(cases, b)
		covered := 0
		var missing []string
		for name, n := range coverage {
			if n > 0 {
				covered++
			} else {
				missing = append(missing, "@"+name)
			}
		}
		sort.Strings(missing)
		fmt.Fprintf(&sb, "fixtures  %d case(s); %d of %d public function(s) measured (%s)", len(cases), covered, len(coverage), conformance.Fraction(covered, len(coverage)))
		if len(problems) > 0 {
			fmt.Fprintf(&sb, "; %d problem(s)", len(problems))
		}
		sb.WriteString("\n")
		if len(missing) > 0 {
			fmt.Fprintf(&sb, "          unmeasured: %s\n", strings.Join(missing, ", "))
		}
	}

	// Contract
	if m.Oracle.Inventory != nil {
		if c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract)); err == nil {
			summary := c.Summary()
			fmt.Fprintf(&sb, "contract  %d oracle symbol(s)\n", len(c.Symbols))
			for _, t := range c.Targets {
				s := summary[t]
				fmt.Fprintf(&sb, "          %-11s %d implemented, %d unsupported, %d planned\n", t, s[contract.Implemented], s[contract.Unsupported], s[contract.Planned])
			}
		} else {
			fmt.Fprintf(&sb, "contract  none yet (run `boundaries contract inventory`)\n")
		}
	}

	// Ownership and balance
	if rep, ledger, err := Balance(m, b, m.TargetNames()); err == nil {
		if ledger != nil {
			fmt.Fprintf(&sb, "ownership %d shared decision(s), %d remaining shell decision(s) (reviewed ledger)\n", len(ledger.Shared), len(ledger.Remaining))
		} else {
			fmt.Fprintf(&sb, "ownership no ledger yet (run `boundaries ownership init`)\n")
		}
		fmt.Fprintf(&sb, "balance   decisions from the IR against decisions in each shell (measured; `boundaries balance` details)\n")
		for _, t := range rep.Targets {
			fmt.Fprintf(&sb, "          %-11s %d IR, %d shell (%d in hosts), %s from the IR; %d untracked\n", t.Target, t.IRDecisions, t.ShellDecisions, t.HostDecisions, t.Share(), len(t.Untracked))
		}
	}

	// Targets
	fmt.Fprintf(&sb, "targets   physical source sizes, not ownership\n")
	for _, name := range m.TargetNames() {
		t := m.Targets[name]
		be := backend.Backends[name]
		tool := "toolchain missing"
		if be != nil {
			if _, err := exec.LookPath(be.Toolchain()); err == nil {
				tool = be.Toolchain() + " present"
			}
		}
		pkgDir := m.Path(t.Package)
		gen, authored := lineCounts(pkgDir, be)
		if gen == 0 && authored == 0 {
			fmt.Fprintf(&sb, "          %-11s %s; not compiled (%s)\n", name, t.Package, tool)
			continue
		}
		fmt.Fprintf(&sb, "          %-11s %s; %d generated line(s), %d authored line(s); %s\n", name, t.Package, gen, authored, tool)
	}
	return sb.String()
}

func orNone(s string) string {
	if s == "" {
		return "never"
	}
	return s
}

func countErrors(diags []ir.Diag) int {
	n := 0
	for _, d := range diags {
		if d.Severity == "error" {
			n++
		}
	}
	return n
}

// lineCounts separates generated from authored source lines in a package.
func lineCounts(pkgDir string, be backend.Backend) (generated, authored int) {
	if be == nil {
		return 0, 0
	}
	skip := map[string]bool{"node_modules": true, "target": true, ".build": true, "__pycache__": true, "dist": true}
	filepath.WalkDir(pkgDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != pkgDir && skip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		matched := false
		for _, suffix := range be.SourceSuffixes() {
			if strings.HasSuffix(path, suffix) {
				matched = true
			}
		}
		if !matched {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		n := strings.Count(string(data), "\n")
		if strings.Contains(string(data), "Code generated by boundaries compile") {
			generated += n
		} else {
			authored += n
		}
		return nil
	})
	return generated, authored
}
