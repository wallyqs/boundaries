package learn

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// WorkBaseline is observational. Neither the snapshots nor any of the
// derived throughput counters authorize execution, grants or publication.
type WorkBaseline struct {
	Version   int               `json:"version"`
	Oracle    string            `json:"oracle_digest"`
	Commit    string            `json:"commit,omitempty"`
	Authority AuthoritySnapshot `json:"authority"`
	Initial   AcceptedActions   `json:"initial"`
	Cases     [][3]string       `json:"case_ids,omitempty"`
	Available []string          `json:"recognized_actions,omitempty"`
	Leaves    int               `json:"leaves"`
	Missing   []string          `json:"incomplete,omitempty"`
}

type AuthoritySnapshot struct {
	Inputs  map[string]string `json:"sha256"`
	Counts  map[string]int    `json:"files"`
	Derived map[string]string `json:"derived_sha256,omitempty"`
	Missing []string          `json:"incomplete,omitempty"`
}

// An external evaluator can attest its identity without putting its cases
// in the worker. Originally installed IDs can only remove acquisition credit.
// This evidence is never passed to a planner, a model or an interpreter.
const TrialBasisPath = ".boundaries/trial-basis.json"

type trialBasis struct {
	Version   int      `json:"version"`
	Evaluator string   `json:"evaluator_sha256"`
	Recovered []string `json:"withheld_for_recovery,omitempty"`
}

func validFingerprint(x string) bool {
	if len(x) != 64 || strings.ToLower(x) != x {
		return false
	}
	_, err := hex.DecodeString(x)
	return err == nil
}

func loadTrialBasis(m *manifest.Manifest) (*trialBasis, error) {
	path := m.Path(TrialBasisPath)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > 256<<10 {
		return nil, fmt.Errorf("invalid trial evidence")
	}
	raw, err := os.ReadFile(path)
	var record trialBasis
	if err != nil || synthesis.StrictJSON(raw, &record) != nil || record.Version != 1 || !validFingerprint(record.Evaluator) {
		return nil, fmt.Errorf("invalid trial identity")
	}
	for _, id := range record.Recovered {
		if !strings.HasPrefix(id, "cli:") || strings.ContainsAny(id, "\x00\n\r") {
			return nil, fmt.Errorf("invalid recovery control")
		}
	}
	return &record, nil
}

func snapshotCases(r *synthesis.Receipt) ([][3]string, string, int) {
	rows := make([][3]string, 0, len(r.Cases))
	held := 0
	for _, c := range r.Cases {
		rows = append(rows, [3]string{c.Operation, c.Group, c.ID})
		if c.Group == "held-out" {
			held++
		}
	}
	slices.SortFunc(rows, func(x, y [3]string) int { return slices.Compare(x[:], y[:]) })
	// The external evaluator hashes the sorted JSON triples using the
	// default JSON separators. Command IDs, groups and IDs are ASCII.
	h := sha256.New()
	fmt.Fprint(h, "[")
	for i, row := range rows {
		if i > 0 {
			fmt.Fprint(h, ", ")
		}
		fmt.Fprintf(h, "[%q, %q, %q]", row[0], row[1], row[2])
	}
	fmt.Fprint(h, "]")
	return rows, fmt.Sprintf("%x", h.Sum(nil)), held
}

// derivedCompilerData identifies the data-only publications tracked by the
// accepted recipe and the separate derived hashes. Keep driver throughput
// and the authority ledger in agreement. A directory alone is not proof.
func derivedCompilerData(rel string) bool {
	dir, name := filepath.ToSlash(filepath.Dir(rel)), filepath.Base(rel)
	return slices.Contains([]string{"compiler/rules", "compiler/drivers", "compiler/extensions", "compiler/acquired", "compiler/reductions"}, dir) &&
		filepath.Ext(name) == ".json" && validFingerprint(strings.TrimSuffix(name, ".json"))
}

// Partition trusted files by role for useful change reports. A newly
// created file is covered even if it was not in the previous manifest.
// Data published by the compiler is measured separately, never silently
// made part of the trusted source or used as an authority grant.
func authoritySnapshot(m *manifest.Manifest) AuthoritySnapshot {
	s := AuthoritySnapshot{Inputs: map[string]string{}, Counts: map[string]int{}, Derived: map[string]string{}}
	missing := func(k string) {
		if !slices.Contains(s.Missing, k) {
			s.Missing = append(s.Missing, k)
		}
	}
	entries := map[string][]string{}
	add := func(role, name, path string) {
		v, err := synthesis.HashFile(path)
		if err != nil {
			missing(role)
			return
		}
		entries[role] = append(entries[role], filepath.ToSlash(name)+"\x00"+v)
	}
	if exe, err := os.Executable(); err != nil {
		missing("harness")
	} else {
		if actual, err := filepath.EvalSymlinks(exe); err == nil {
			exe = actual
		}
		if v, err := synthesis.HashFile(exe); err == nil {
			s.Inputs["harness"], s.Counts["harness"] = v, 1
		} else {
			missing("harness")
		}
	}
	add("manifest", manifest.FileName, m.Path(manifest.FileName))
	add("oracle", m.Oracle.Pin, m.Path(m.Oracle.Pin))
	if m.Oracle.Path != "" && filepath.IsLocal(m.Oracle.Path) && filepath.Clean(m.Oracle.Path) != "." {
		actual, err := oracle.Inspect(m)
		pin, readErr := oracle.ReadPin(m)
		if err != nil || readErr != nil || pin == nil || len(oracle.Drift(actual, pin)) != 0 {
			missing("pinned source")
		}
		if err == nil {
			s.Inputs["pinned source"] = actual.Digest
			s.Counts["pinned source"] = actual.Files
		}
	} else {
		missing("pinned source")
	}
	outputs := map[string]bool{}
	if m.Goal != nil && m.Goal.AdapterRepair != nil {
		for _, file := range m.Goal.AdapterRepair.Edit {
			if filepath.Ext(file) == ".json" {
				outputs[filepath.ToSlash(filepath.Clean(file))] = true
			}
		}
	}
	roots := []string{"compiler", "go.mod", "go.sum", "Taskfile.yml", "evals"}
	pkg, generated := "", ""
	if goTarget, ok := m.Targets["go"]; ok {
		pkg = filepath.Clean(goTarget.Package)
		roots = append(roots, pkg)
		if shell := m.GoShell(); shell != nil {
			generated = filepath.ToSlash(filepath.Join(pkg, shell.Generated))
		}
	}
	for _, root := range roots {
		if !filepath.IsLocal(root) || root == "." {
			missing("unsafe input path")
			continue
		}
		if _, err := os.Lstat(m.Path(root)); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(m.Path(root), func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "__pycache__" || d.Name() == ".git" {
					return fs.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(m.Root(), file)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			base := d.Name()
			dir := filepath.ToSlash(filepath.Dir(rel))
			role := "compiler"
			switch {
			case root == "evals":
				if !slices.Contains([]string{".go", ".py", ".mod", ".sum", ".json", ".txt", ".yml", ".yaml", ".sh", ".rs", ".rb", ".ts"}, filepath.Ext(base)) {
					return nil
				}
				role = "evaluator"
			case root == pkg:
				if rel == generated || dir == filepath.ToSlash(pkg) && slices.Contains([]string{"core_gen.go", "dispatch_gen_test.go", "API.md", "boundaries-provenance.json", "boundaries-capabilities.json"}, base) {
					return nil
				}
				role = "hosts"
			case outputs[rel]:
				role = "derived:probes"
			case derivedCompilerData(rel):
				role = "derived:" + filepath.Base(dir)
			case strings.HasSuffix(base, "-access.json") || strings.HasSuffix(base, "-policy.json") || base == "grants.json":
				role = "grants"
			case strings.HasPrefix(rel, "compiler/commands/") || strings.HasPrefix(rel, "compiler/acceptance/"):
				role = "observers"
			case strings.HasPrefix(rel, "compiler/projection/"):
				role = "recognizers"
			case strings.HasPrefix(rel, "compiler/commandir/"):
				// This package interleaves recognition and lowering. Changes to
				// either are trusted compiler changes, even without a new file.
				role = "emitters"
			case strings.HasPrefix(rel, "compiler/oracle/"):
				role = "probe compiler"
			}
			add(role, rel, file)
			return nil
		})
		if err != nil {
			missing("unreadable " + root)
		}
	}
	for role, files := range entries {
		slices.Sort(files)
		h := sha256.New()
		for _, entry := range files {
			fmt.Fprintf(h, "%d:%s", len(entry), entry)
		}
		v := fmt.Sprintf("%x", h.Sum(nil))
		if key, ok := strings.CutPrefix(role, "derived:"); ok {
			s.Derived[key] = v
			continue
		}
		s.Inputs[role] = v
		s.Counts[role] = len(files)
	}
	if trial, err := loadTrialBasis(m); err != nil {
		missing("trial identity")
	} else if trial != nil {
		s.Inputs["external judge"] = trial.Evaluator
		addHash, hashErr := synthesis.HashFile(m.Path(TrialBasisPath))
		if hashErr != nil {
			missing("trial identity")
		} else {
			s.Inputs["trial identity"] = addHash
		}
	} else if s.Inputs["evaluator"] == "" {
		missing("evaluator")
	}
	for _, k := range []string{"manifest", "compiler", "oracle"} {
		if s.Inputs[k] == "" {
			missing(k)
		}
	}
	if m.GoShell() != nil {
		for _, k := range []string{"hosts", "observers", "grants", "recognizers", "emitters"} {
			if s.Inputs[k] == "" {
				missing(k)
			}
		}
	}
	slices.Sort(s.Missing)
	return s
}

// ReadWorkBaseline takes no lock and never generates or repairs a receipt.
func ReadWorkBaseline(m *manifest.Manifest) (*WorkBaseline, error) {
	pin, err := oracle.ReadPin(m)
	if err != nil || pin == nil || m.Synthesis == nil || m.Synthesis.Binary == nil {
		return nil, fmt.Errorf("work baseline needs a pinned executable project")
	}
	c, err := synthesis.ReadCatalog(m.Path(synthesis.RoutesPath))
	if err != nil {
		return nil, err
	}
	if c.Digest != pin.Digest {
		return nil, fmt.Errorf("different oracle digest in installed command bindings")
	}
	r, err := synthesis.Current(m, c)
	if err != nil {
		return nil, err
	}
	b := &WorkBaseline{Version: 1, Oracle: pin.Digest, Commit: pin.Commit, Authority: authoritySnapshot(m), Initial: *actionSnapshot(c, r)}
	b.Cases, _, _ = snapshotCases(r)
	b.Missing = slices.Clone(b.Authority.Missing)
	if surface, err := synthesis.ReadCatalog(m.Path(synthesis.CatalogPath)); err == nil && surface.Digest == pin.Digest {
		for _, route := range surface.Routes {
			if !strings.HasPrefix(route.ID, "cli:") || route.Group {
				continue
			}
			b.Leaves++
			if route.Profile != "" && (route.Runtime == nil || !route.Runtime.ValidationOnly) && len(route.Missing) == 0 {
				b.Available = append(b.Available, route.ID)
			}
		}
		slices.Sort(b.Available)
	} else {
		b.Missing = append(b.Missing, "current inventory")
	}
	return b, nil
}
