// Package oracle manages the read-only reference checkout under repos/: it
// clones it, records which commit and content the fixtures were measured
// from, reports drift, and runs the project's extractor.
//
// The oracle is never edited and never imported by the compiler. Everything
// the harness knows about it is what the extractor measured and what this
// package pinned.
package oracle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/manifest"
)

// Pin records which oracle the committed fixtures were measured from.
type Pin struct {
	Name       string            `json:"name"`
	Repo       string            `json:"repo,omitempty"`
	Path       string            `json:"path"`
	Ref        string            `json:"ref,omitempty"`
	Commit     string            `json:"commit,omitempty"`
	Dirty      bool              `json:"dirty"`
	Digest     string            `json:"digest"`
	Files      int               `json:"files"`
	PinnedAt   string            `json:"pinned_at"`
	MeasuredAt string            `json:"measured_at,omitempty"`
	Tools      map[string]string `json:"tools,omitempty"`
}

// skipDirs are never part of the oracle's content digest.
var skipDirs = map[string]bool{".git": true, "node_modules": true, "target": true, ".build": true, "__pycache__": true, ".venv": true, "vendor": true}

// Inspect reports the current state of the oracle checkout.
func Inspect(m *manifest.Manifest) (*Pin, error) {
	dir := m.Path(m.Oracle.Path)
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("oracle checkout %s is missing; run `boundaries oracle add` (clone %s) or place the checkout there", m.Oracle.Path, m.Oracle.Repo)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("oracle path %s is not a directory", m.Oracle.Path)
	}
	p := &Pin{Name: m.Oracle.Name, Repo: m.Oracle.Repo, Path: m.Oracle.Path, Ref: m.Oracle.Ref, PinnedAt: time.Now().UTC().Format(time.RFC3339)}
	if isGit(dir) {
		p.Commit = strings.TrimSpace(gitOutput(dir, "rev-parse", "HEAD"))
		p.Dirty = strings.TrimSpace(gitOutput(dir, "status", "--porcelain", "--untracked-files=no")) != ""
	}
	digest, files, err := Digest(dir)
	if err != nil {
		return nil, err
	}
	p.Digest, p.Files = digest, files
	return p, nil
}

func isGit(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func gitOutput(dir string, args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// Digest hashes every file under dir (paths and contents, sorted) except
// build and dependency directories, so an oracle supplied without git, or
// one edited without committing, is still pinned by what it contains.
func Digest(dir string) (string, int, error) {
	paths, err := snapshotFiles(dir)
	if err != nil {
		return "", 0, err
	}
	sort.Strings(paths)
	h := sha256.New()
	for _, path := range paths {
		rel, _ := filepath.Rel(dir, path)
		data, err := os.ReadFile(path)
		if err != nil {
			return "", 0, err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(rel), len(data))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil)), len(paths), nil
}

func snapshotFiles(dir string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != dir && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	return paths, err
}

// CopySnapshot copies the files included in the oracle content digest.
func CopySnapshot(src, dest string) error {
	paths, err := snapshotFiles(src)
	if err != nil {
		return err
	}
	for _, path := range paths {
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ReadPin loads the pin file, or returns nil when none exists yet.
func ReadPin(m *manifest.Manifest) (*Pin, error) {
	data, err := os.ReadFile(m.Path(m.Oracle.Pin))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	p := &Pin{}
	if err := json.Unmarshal(data, p); err != nil {
		return nil, fmt.Errorf("%s: %v", m.Oracle.Pin, err)
	}
	return p, nil
}

// WritePin stores the pin file.
func WritePin(m *manifest.Manifest, p *Pin) error {
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	path := m.Path(m.Oracle.Pin)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// Drift compares the current checkout with the pin and lists differences.
func Drift(current, pinned *Pin) []string {
	if pinned == nil {
		return []string{"no pin recorded yet; run `boundaries oracle pin` after measuring"}
	}
	var out []string
	if current.Commit != pinned.Commit {
		out = append(out, fmt.Sprintf("commit %s differs from pinned %s", short(current.Commit), short(pinned.Commit)))
	}
	if current.Digest != pinned.Digest {
		out = append(out, "content digest differs from the pin: the fixtures were measured from a different oracle")
	}
	if current.Dirty && !pinned.Dirty {
		out = append(out, "checkout has uncommitted changes; the oracle must stay unmodified")
	}
	return out
}

func short(s string) string {
	if s == "" {
		return "(none)"
	}
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// Clone fetches the oracle into its path when the directory is absent.
func Clone(m *manifest.Manifest) (string, error) {
	return CloneContext(context.Background(), m)
}

// CloneContext leaves an existing checkout alone. A failed or interrupted
// checkout must not become the source of an automatic first pin.
func CloneContext(ctx context.Context, m *manifest.Manifest) (string, error) {
	dir := m.Path(m.Oracle.Path)
	if _, err := os.Stat(dir); err == nil {
		return "already present", nil
	}
	if m.Oracle.Repo == "" {
		return "", fmt.Errorf("oracle.repo is not set; place the checkout at %s by hand", m.Oracle.Path)
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".clone-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	work := filepath.Join(tmp, "checkout")
	args := []string{"clone", "--quiet", "--no-checkout", "--", m.Oracle.Repo, work}
	run := func(args ...string) error {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Env = append(m.OracleEnv(), "GIT_TERMINAL_PROMPT=0")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("git %s: %w\n%s", args[0], err, stderr.String())
		}
		return nil
	}
	if err := run(args...); err != nil {
		return "", err
	}
	ref := m.Oracle.Ref
	if ref == "" {
		ref = "HEAD"
	}
	if strings.HasPrefix(ref, "-") {
		return "", fmt.Errorf("invalid oracle ref %q", ref)
	}
	if err := run("-C", work, "checkout", "--quiet", "--detach", ref, "--"); err != nil {
		if remoteErr := run("-C", work, "checkout", "--quiet", "--detach", "origin/"+ref, "--"); remoteErr != nil {
			return "", err
		}
	}
	if err := os.Rename(work, dir); err != nil {
		return "", err
	}
	return "cloned", nil
}

// Fetch updates the checkout's remotes without touching the working tree
// and reports the upstream commits it is behind.
func Fetch(m *manifest.Manifest) (behind int, log string, err error) {
	dir := m.Path(m.Oracle.Path)
	if !isGit(dir) {
		return 0, "", fmt.Errorf("%s is not a git checkout", m.Oracle.Path)
	}
	cmd := exec.Command("git", "fetch", "--all", "--prune", "--quiet")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return 0, "", fmt.Errorf("git fetch: %v\n%s", err, stderr.String())
	}
	counts := strings.Fields(gitOutput(dir, "rev-list", "--left-right", "--count", "HEAD...@{upstream}"))
	if len(counts) == 2 {
		fmt.Sscanf(counts[1], "%d", &behind)
	}
	log = gitOutput(dir, "log", "--reverse", "--no-merges", "--date=short", "--format=%h\t%ad\t%s", "HEAD..@{upstream}")
	return behind, log, nil
}

// Measure runs the extractor command. The extractor is the project's: it
// runs the oracle and writes fixtures; the harness only runs it and
// records which oracle it ran against.
func Measure(m *manifest.Manifest, stdout, stderr *bytes.Buffer) error {
	if m.Oracle.Measure == nil || len(m.Oracle.Measure.Argv) == 0 {
		return fmt.Errorf("oracle.measure is not configured in %s", manifest.FileName)
	}
	if _, err := Inspect(m); err != nil {
		return err
	}
	cmd := exec.Command(m.Oracle.Measure.Argv[0], m.Oracle.Measure.Argv[1:]...)
	cmd.Dir = m.Path(m.Oracle.Measure.Dir)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.Env = append(os.Environ(),
		"BOUNDARIES_ROOT="+m.Root(),
		"BOUNDARIES_ORACLE="+m.Path(m.Oracle.Path),
		"BOUNDARIES_CONFORMANCE="+m.Path(m.IR.Conformance),
	)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("extractor %s: %v", strings.Join(m.Oracle.Measure.Argv, " "), err)
	}
	return nil
}

// ToolVersions records the toolchains that ran the extractor, for the pin.
func ToolVersions() map[string]string {
	out := map[string]string{}
	for _, tool := range []struct {
		name string
		args []string
	}{
		{"go", []string{"version"}}, {"node", []string{"--version"}}, {"python3", []string{"--version"}}, {"ruby", []string{"--version"}}, {"cargo", []string{"--version"}},
	} {
		if _, err := exec.LookPath(tool.name); err != nil {
			continue
		}
		if v, err := exec.Command(tool.name, tool.args...).Output(); err == nil {
			out[tool.name] = strings.TrimSpace(string(v))
		}
	}
	return out
}
