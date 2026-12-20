// Package gate drives the project workflow: load and check the IR, compile
// every target, and run the verification gate that decides whether the
// generated packages may be trusted.
package gate

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/internal/proc"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// LoadIR parses and checks the project's IR with the manifest's targets.
func LoadIR(m *manifest.Manifest, strict bool) (*ir.Bundle, []ir.Diag, error) {
	return ir.Load(m.Path(m.IR.Root), ir.CheckOptions{Strict: strict, KnownTargets: m.TargetNames()})
}

// CompileReport is one target's compile outcome.
type CompileReport struct {
	Target     string
	Written    []string // generated files written or rewritten
	Unchanged  []string
	Scaffolded []string // once files created because they were absent
	Drift      []string // check mode: generated files that differ or are missing
	Missing    []string // check mode: once files that would be scaffolded
	Output     string   // delegated compiler output
}

// OK reports no drift.
func (r *CompileReport) OK() bool { return len(r.Drift) == 0 }

// Options for Compile.
type Options struct {
	Targets []string
	Check   bool
}

// Compile emits the packages. In check mode nothing is written; generated
// files that differ from a fresh emission are reported as drift.
func Compile(m *manifest.Manifest, b *ir.Bundle, opts Options) ([]*CompileReport, error) {
	return CompileContext(context.Background(), m, b, opts)
}

// CompileContext also bounds any project-owned interface compiler.
func CompileContext(ctx context.Context, m *manifest.Manifest, b *ir.Bundle, opts Options) ([]*CompileReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b != nil && len(b.Declarations) > 0 {
		return nil, fmt.Errorf("unlinked dialect declaration: an executable driver and verified contract are required before package emission")
	}
	targets := opts.Targets
	if len(targets) == 0 {
		targets = m.TargetNames()
	}
	if m.Compiler != nil {
		return delegate(ctx, m, opts)
	}
	var reports []*CompileReport
	for _, name := range targets {
		t, ok := m.Targets[name]
		if !ok {
			return nil, fmt.Errorf("target %s is not in %s", name, manifest.FileName)
		}
		be := backend.Backends[name]
		if be == nil {
			return nil, fmt.Errorf("no backend for target %s", name)
		}
		pkgDir := m.Path(t.Package)
		fixtures, err := filepath.Rel(pkgDir, m.Path(m.IR.Conformance))
		if err != nil {
			fixtures = m.Path(m.IR.Conformance)
		}
		bopts := backend.Options{Project: m.Name, Version: m.PackageVersion, Fixtures: filepath.ToSlash(fixtures), Target: backend.Target{Name: name, Package: t.Package, Module: t.Module, Ident: t.Ident}}
		out, err := be.Emit(b, bopts)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", name, err)
		}
		if err := addInterfaces(ctx, m, b, name, out, opts.Check); err != nil {
			return nil, fmt.Errorf("interfaces: %w", err)
		}
		r := &CompileReport{Target: name}
		for _, f := range out.Files {
			path := filepath.Join(pkgDir, f.Path)
			existing, readErr := os.ReadFile(path)
			exists := readErr == nil
			if f.Once {
				if exists {
					continue
				}
				if opts.Check {
					r.Missing = append(r.Missing, f.Path)
					continue
				}
				if err := writeFile(path, f.Content); err != nil {
					return nil, err
				}
				r.Scaffolded = append(r.Scaffolded, f.Path)
				continue
			}
			if exists && string(existing) == f.Content {
				r.Unchanged = append(r.Unchanged, f.Path)
				continue
			}
			if opts.Check {
				if exists {
					r.Drift = append(r.Drift, f.Path+" differs from a fresh compile")
				} else {
					r.Drift = append(r.Drift, f.Path+" is missing")
				}
				continue
			}
			if err := writeFile(path, f.Content); err != nil {
				return nil, err
			}
			r.Written = append(r.Written, f.Path)
		}
		reports = append(reports, r)
	}
	return reports, nil
}

func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// delegate runs the project's own compiler, as the manifest configures.
func delegate(ctx context.Context, m *manifest.Manifest, opts Options) ([]*CompileReport, error) {
	argv := append([]string(nil), m.Compiler.Argv...)
	if opts.Check {
		argv = append(argv, "--check")
	}
	cmd := proc.Command(ctx, argv[0], argv[1:]...)
	cmd.Dir = m.Path(m.Compiler.Dir)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	cmd.Env = append(os.Environ(), "BOUNDARIES_ROOT="+m.Root())
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	r := &CompileReport{Target: "(project compiler: " + strings.Join(m.Compiler.Argv, " ") + ")", Output: buf.String()}
	if err != nil {
		r.Drift = append(r.Drift, fmt.Sprintf("project compiler failed: %v", err))
	}
	return []*CompileReport{r}, nil
}

// TargetList validates a comma-separated target selection.
func TargetList(m *manifest.Manifest, spec string) ([]string, error) {
	if strings.TrimSpace(spec) == "" {
		return m.TargetNames(), nil
	}
	var out []string
	for _, t := range strings.Split(spec, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if _, ok := m.Targets[t]; !ok {
			return nil, fmt.Errorf("target %s is not in %s (targets: %s)", t, manifest.FileName, strings.Join(m.TargetNames(), ", "))
		}
		out = append(out, t)
	}
	sort.Strings(out)
	return out, nil
}
