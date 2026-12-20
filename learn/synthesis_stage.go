package learn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// A synthesis stage is a private project with the same pin. Never copy the
// supervisor, local credentials, worker ledger, model traces or existing
// executables into a stage. Publish explicit compiler-owned paths only.
type synthesisStage struct {
	live    *manifest.Manifest
	project *manifest.Manifest
	pin     *oracle.Pin
	prior   map[string][32]byte
	private driverPreview
}

func stageSynthesis(ctx context.Context, m *manifest.Manifest, pin *oracle.Pin) (s *synthesisStage, err error) {
	tmp, err := os.MkdirTemp("", "boundaries-synthesis-stage-")
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(tmp)
		}
	}()
	stage, err := manifest.Load(m.Root())
	if err != nil {
		return nil, err
	}
	stage.SetRoot(tmp)
	s = &synthesisStage{live: m, project: stage, pin: pin, prior: map[string][32]byte{}}
	roots := []string{manifest.FileName, filepath.Dir(m.IR.Root), "compiler", "go.mod", "go.sum", "docs/milestones.json"}
	for _, name := range m.TargetNames() {
		roots = append(roots, m.Targets[name].Package)
	}
	for _, dir := range roots {
		if !filepath.IsLocal(dir) || filepath.Clean(dir) == "." {
			return nil, fmt.Errorf("cannot stage directory %q", dir)
		}
		if _, err := os.Lstat(m.Path(dir)); errors.Is(err, os.ErrNotExist) {
			continue
		}
		err = filepath.WalkDir(m.Path(dir), func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			name, err := filepath.Rel(m.Root(), path)
			if err != nil {
				return err
			}
			if d.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("cannot stage a symlink at %s", name)
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") || slices.Contains([]string{"node_modules", "__pycache__", "target", "bin", "vendor"}, d.Name()) {
					return fs.SkipDir
				}
				return os.MkdirAll(stage.Path(name), 0755)
			}
			if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".") {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			s.prior[name] = sha256.Sum256(data)
			return writeAdapterFile(stage.Path(name), data, 0644)
		})
		if err != nil {
			return nil, err
		}
	}
	if pin.Commit != "" {
		clone := *stage
		clone.Oracle.Repo = m.Path(m.Oracle.Path)
		clone.Oracle.Ref = pin.Commit
		if _, err := oracle.CloneContext(ctx, &clone); err != nil {
			return nil, err
		}
	} else if err := oracle.CopySnapshot(m.Path(m.Oracle.Path), stage.Path(stage.Oracle.Path)); err != nil {
		return nil, err
	}
	if err := checkOraclePin(stage, pin); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *synthesisStage) close() { os.RemoveAll(s.project.Root()) }

// Remember an output we never copy into a stage, such as a previously
// accepted binary. The old file stays live until the staged suite passes.
func (s *synthesisStage) remember(path string) error {
	if _, ok := s.prior[path]; ok {
		return nil
	}
	name, _, err := stagePath(s.live.Root(), path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return err
	}
	s.prior[path] = [sha256.Size]byte(h.Sum(nil))
	return nil
}

func (s *synthesisStage) packageFiles(ctx context.Context) ([]string, error) {
	b, _, err := gate.LoadIR(s.project, true)
	if err != nil {
		return nil, err
	}
	reports, err := gate.CompileContext(ctx, s.project, b, gate.Options{})
	if err != nil {
		return nil, err
	}
	var files []string
	for _, r := range reports {
		if !r.OK() {
			return nil, fmt.Errorf("target %s has drift", r.Target)
		}
		for _, f := range slices.Concat(r.Unchanged, r.Written, r.Scaffolded) {
			name := filepath.Join(s.project.Targets[r.Target].Package, f)
			if p, ok := s.private[name]; ok {
				data, _, err := stageFile(s.project.Root(), name)
				if err != nil || !bytes.Equal(p.data, data) {
					return nil, errDriverChanged
				}
				continue
			}
			files = append(files, name)
		}
	}
	return files, nil
}

// Do not follow links in any path component. An upstream probe cannot
// redirect an install into a different project through a staged symlink.
func stagePath(root, rel string) (string, fs.FileMode, error) {
	if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel {
		return "", 0, fmt.Errorf("invalid publication path %q", rel)
	}
	path := root
	var info fs.FileInfo
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		path = filepath.Join(path, name)
		var err error
		info, err = os.Lstat(path)
		if err != nil {
			return "", 0, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", 0, fmt.Errorf("refusing symlink %s", path)
		}
	}
	if !info.Mode().IsRegular() {
		return "", 0, fmt.Errorf("not a regular file: %s", rel)
	}
	return path, info.Mode().Perm(), nil
}

func stageFile(root, rel string) ([]byte, fs.FileMode, error) {
	path, mode, err := stagePath(root, rel)
	if err != nil {
		return nil, 0, err
	}
	data, err := os.ReadFile(path)
	return data, mode, err
}

func (s *synthesisStage) publish(ctx context.Context, files ...string) error {
	return s.publishChecked(ctx, nil, files...)
}

func (s *synthesisStage) publishChecked(ctx context.Context, guard func(bool) error, files ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, project := range []*manifest.Manifest{s.project, s.live} {
		if err := checkOraclePin(project, s.pin); err != nil {
			return err
		}
	}
	type delta struct {
		name          string
		before, after []byte
		mode          fs.FileMode
		existed       bool
	}
	var pending []delta
	seen := map[string]bool{}
	for _, name := range files {
		if _, exists := s.private[name]; exists {
			return fmt.Errorf("cannot publish private driver preview %s", name)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		data, mode, err := stageFile(s.project.Root(), name)
		if err != nil {
			return err
		}
		before, oldMode, err := stageFile(s.live.Root(), name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		hash, existed := s.prior[name]
		if existed != (err == nil) || existed && sha256.Sum256(before) != hash {
			return fmt.Errorf("%s changed during synthesis, refusing to overwrite it", name)
		}
		if existed && bytes.Equal(data, before) {
			continue
		}
		if existed {
			mode = oldMode
		}
		pending = append(pending, delta{name, before, data, mode, existed})
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	rollback := func(n int, err error) error {
		for _, prev := range slices.Backward(pending[:n]) {
			if prev.existed {
				err = errors.Join(err, replaceProjectFile(s.live.Path(prev.name), prev.before, prev.mode))
			} else {
				err = errors.Join(err, os.Remove(s.live.Path(prev.name)))
			}
		}
		return err
	}
	if guard != nil {
		if err := guard(false); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	// Finish or roll back the short rename sequence even after cancellation.
	for i, d := range pending {
		path := s.live.Path(d.name)
		err := os.MkdirAll(filepath.Dir(path), 0755)
		if err == nil {
			err = replaceProjectFile(path, d.after, d.mode)
		}
		if err != nil {
			return rollback(i, err)
		}
	}
	if guard != nil {
		if err := guard(true); err != nil {
			return rollback(len(pending), err)
		}
		if err := ctx.Err(); err != nil {
			return rollback(len(pending), err)
		}
	}
	return nil
}
