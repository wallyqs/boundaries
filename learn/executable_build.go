package learn

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/proc"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

type buildOutput struct{ buf bytes.Buffer }

func (w *buildOutput) Write(p []byte) (int, error) {
	w.buf.Write(p[:min(len(p), (64<<10)-w.buf.Len())])
	return len(p), nil
}

// Builds run only in the private stage, with fixed argv and no inherited
// provider credentials, Go workspace, automatic toolchain or module fetch.
func runCLITool(ctx context.Context, dir string, argv ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := proc.Command(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = []string{"GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local", "GOENV=off", "CARGO_NET_OFFLINE=true", "LANG=C", "TZ=UTC", "BOUNDARIES_FIXTURES=" + filepath.Join(dir, "fixtures")}
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "GOCACHE", "GOMODCACHE", "GOPATH", "SDKROOT", "DEVELOPER_DIR", "SYSTEMROOT"} {
		if value := os.Getenv(name); value != "" {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	var out, stderr buildOutput
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("%s failed: %w. %s", argv[0], err, clipTraceText(redactTraceText(strings.TrimSpace(stderr.buf.String()+" "+out.buf.String())), 900))
	}
	return strings.TrimSpace(out.buf.String()), nil
}

func buildReference(ctx context.Context, m *manifest.Manifest, p synthesis.CLIProfile) (string, error) {
	root := m.Path(m.Oracle.Path)
	output := m.Path(".build/reference")
	if err := os.MkdirAll(filepath.Dir(output), 0700); err != nil {
		return "", err
	}
	switch p.Builder {
	case "go":
		source := filepath.FromSlash(p.Entry.Source)
		pkg := "./" + filepath.ToSlash(filepath.Dir(source))
		if _, err := os.Stat(filepath.Join(root, "go.mod")); os.IsNotExist(err) {
			pkg = "./" + filepath.ToSlash(source)
		}
		if _, err := runCLITool(ctx, root, "go", "build", "-trimpath", "-buildvcs=false", "-mod=readonly", "-o", output, pkg); err != nil {
			return "", err
		}
	case "extractor":
		if !extractorBuild(m) {
			return "", fmt.Errorf("the configured extractor build changed")
		}
		path, err := runCLITool(ctx, m.Path(m.Oracle.Measure.Dir), "go", "run", "-trimpath", "-buildvcs=false", "-mod=readonly", ".", "build")
		if err != nil {
			return "", err
		}
		output = path
	case "cmake":
		name := m.Oracle.Name
		if !executableName.MatchString(name) {
			return "", fmt.Errorf("cannot select a CMake target for this oracle")
		}
		build := m.Path(".build/cmake")
		if _, err := runCLITool(ctx, root, "cmake", "-S", root, "-B", build, "-DBUILD_TESTING=OFF", "-DBUILD_SHARED_LIBS=OFF", "-DCMAKE_BUILD_TYPE=Release"); err != nil {
			return "", err
		}
		if _, err := runCLITool(ctx, root, "cmake", "--build", build, "--parallel", "2", "--target", name); err != nil {
			return "", err
		}
		for _, dir := range []string{"", "src", "bin", "Release"} {
			path := filepath.Join(build, dir, name)
			if _, err := os.Lstat(path); err == nil {
				output = path
				break
			}
		}
	default:
		return "", fmt.Errorf("unknown reference build profile")
	}
	rel, err := filepath.Rel(m.Root(), output)
	// On macOS the private stage may use /var/folders while the
	// extractor's Getwd reports /private/var/folders. Resolve only the
	// trusted root. stagePath must still reject links inside .build.
	if err != nil || !filepath.IsLocal(rel) {
		if physical, e := filepath.EvalSymlinks(m.Root()); e == nil {
			rel, err = filepath.Rel(physical, output)
		}
	}
	if err != nil || !strings.HasPrefix(filepath.ToSlash(rel), ".build/") {
		return "", fmt.Errorf("the builder must return one file under the private .build directory")
	}
	path, mode, err := stagePath(m.Root(), rel)
	if err != nil || mode&0111 == 0 {
		return "", fmt.Errorf("the reference builder did not produce an executable under .build")
	}
	return path, nil
}

// Build all runners in one private stage. A target that fails replay,
// assembly or acceptance prevents publication of the entire new set.
func buildStandalone(ctx context.Context, stage *synthesisStage, p *synthesis.CLIProgram, opts Options) ([]string, error) {
	m := stage.project
	b, _, err := gate.LoadIR(m, true)
	if err != nil {
		return nil, err
	}
	if err := synthesisJSON(m, synthesis.CLIProgramPath, p); err != nil {
		return nil, err
	}
	reports, err := gate.CompileContext(ctx, m, b, gate.Options{Targets: p.Targets})
	if err != nil {
		return nil, err
	}
	files := []string{synthesis.CLIProgramPath}
	for _, report := range reports {
		target := report.Target
		pkg := m.Targets[target].Package
		main := synthesis.CLIMainPath(m, target)
		files = append(files, main, synthesis.CLIArtifact(m, target))
		for _, file := range report.Written {
			path := filepath.Join(pkg, file)
			if path == main {
				continue
			}
			if _, exists := stage.prior[path]; exists {
				return nil, fmt.Errorf("%s output %s is stale. Recompile the library first", target, file)
			}
			files = append(files, path)
		}
		for _, file := range report.Scaffolded {
			// Hidden project files are deliberately absent from the stage.
			// A scaffold such as .prettierignore may already exist live.
			// Never publish over an existing project-owned file.
			path := filepath.Join(pkg, file)
			if _, _, err := stagePath(stage.live.Root(), path); os.IsNotExist(err) {
				files = append(files, path)
			} else if err != nil {
				return nil, err
			}
		}
		opts.report("shell", "Building %s from %s", synthesis.CLIArtifact(m, target), main)
		if err := buildRunner(ctx, m, b, p, target, opts); err != nil {
			return nil, fmt.Errorf("%s runner: %w", target, err)
		}
	}
	return files, nil
}

// Re-emit scaffolding into a separate, empty tree so a project's modified
// shell, test files, build hooks and package configuration are never run.
func buildRunner(ctx context.Context, m *manifest.Manifest, b *ir.Bundle, p *synthesis.CLIProgram, target string, opts Options) error {
	scratch, err := os.MkdirTemp("", "boundaries-runner-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	t := m.Targets[target]
	be := backend.Backends[target]
	config := backend.Options{Project: m.Name, Version: m.PackageVersion, Fixtures: "fixtures", Target: backend.Target{Name: target, Package: t.Package, Module: t.Module, Ident: t.Ident}}
	entry := synthesis.CLIMain(m, target)
	main, _, err := stageFile(m.Root(), filepath.Join(t.Package, entry))
	if err != nil {
		return err
	}
	if err := writeAdapterFile(filepath.Join(scratch, entry), main, 0600); err != nil {
		return err
	}
	var core []byte
	request := p.Profile.RequestFor(target)
	if request != "" {
		generated, err := be.Emit(b, config)
		if err != nil {
			return err
		}
		for _, f := range generated.Files {
			if !filepath.IsLocal(f.Path) {
				return fmt.Errorf("invalid emitted path %q", f.Path)
			}
			if err := writeAdapterFile(filepath.Join(scratch, f.Path), []byte(f.Content), 0600); err != nil {
				return err
			}
			if f.Path == be.GeneratedCore(b, config) {
				core = []byte(f.Content)
			}
		}
		installed, _, err := stageFile(m.Root(), filepath.Join(t.Package, be.GeneratedCore(b, config)))
		if err != nil || len(core) == 0 || !bytes.Equal(installed, core) {
			return fmt.Errorf("missing or stale generated core")
		}
		n, err := replayRequest(ctx, m, scratch, request, config)
		if err != nil {
			return err
		}
		opts.report("conformance", "%s replayed %d fixtures for @%s", target, n, request)
	}
	output := m.Path(synthesis.CLIArtifact(m, target))
	if err := os.MkdirAll(filepath.Dir(output), 0755); err != nil {
		return err
	}
	switch target {
	case "go":
		if strings.ContainsAny(t.Module, "\r\n\t \"") {
			return fmt.Errorf("invalid Go module path")
		}
		if err := writeAdapterFile(filepath.Join(scratch, "go.mod"), []byte("module "+t.Module+"\n\ngo 1.22\n"), 0600); err != nil {
			return err
		}
		_, err = runCLITool(ctx, scratch, "go", "build", "-trimpath", "-buildvcs=false", "-mod=readonly", "-o", output, "./cmd/"+synthesis.CLIName(m))
	case "rust":
		_, err = runCLITool(ctx, scratch, "rustc", "--edition=2021", "--crate-name", "boundaries_cli", "-o", output, entry)
	case "python":
		err = buildPythonCommand(output, main, core, t.Ident)
	case "ruby":
		script := bytes.Join([][]byte{[]byte("#!/usr/bin/env ruby"), core, main}, []byte("\n"))
		err = writeAdapterFile(output, script, 0755)
	case "typescript":
		err = buildNodeCommand(ctx, scratch, output, entry, len(core) > 0)
	default:
		return fmt.Errorf("no command runner for %s", target)
	}
	return err
}

// Zip applications keep the generated module separate from the CLI even
// when its functions share names with the runner or a standard library.
func buildPythonCommand(output string, main, core []byte, ident string) error {
	var buf bytes.Buffer
	buf.WriteString("#!/usr/bin/env python3\n")
	z := zip.NewWriter(&buf)
	z.SetOffset(int64(buf.Len()))
	files := []struct {
		name string
		data []byte
	}{{"__main__.py", main}, {ident + "/__init__.py", nil}, {ident + "/core_gen.py", core}}
	if len(core) == 0 {
		files = files[:1]
	}
	for _, f := range files {
		w, err := z.Create(f.name)
		if err != nil {
			return err
		}
		if _, err = w.Write(f.data); err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	return writeAdapterFile(output, buf.Bytes(), 0755)
}

// Node's TypeScript loader is already required for conformance. Strip the
// same sources at build time and embed the checked module as an ESM data
// URL so the executable has no project-relative runtime dependencies.
func buildNodeCommand(ctx context.Context, scratch, output, entry string, withCore bool) error {
	const strip = `
const {readFileSync, writeFileSync} = require("node:fs");
const {stripTypeScriptTypes} = require("node:module");
for (const path of process.argv.slice(1)) {
  writeFileSync(path + ".js", stripTypeScriptTypes(readFileSync(path, "utf8")));
}
`
	args := []string{"node", "--no-warnings", "-e", strip, entry}
	if withCore {
		args = append(args, "src/core_gen.ts")
	}
	if _, err := runCLITool(ctx, scratch, args...); err != nil {
		return err
	}
	main, _, err := stageFile(scratch, entry+".js")
	if err != nil {
		return err
	}
	if withCore {
		core, _, err := stageFile(scratch, "src/core_gen.ts.js")
		if err != nil {
			return err
		}
		// This import is part of the template, before any measured text.
		const link = `await import("../../src/core_gen.ts")`
		pre, post, ok := bytes.Cut(main, []byte(link))
		if !ok {
			return fmt.Errorf("missing generated TypeScript import")
		}
		url := `await import("data:text/javascript;base64,` + base64.StdEncoding.EncodeToString(core) + `")`
		main = bytes.Join([][]byte{pre, []byte(url), post}, nil)
	}
	return writeAdapterFile(output, append([]byte("#!/usr/bin/env node\n"), main...), 0755)
}

func replayRequest(ctx context.Context, m *manifest.Manifest, dir, name string, config backend.Options) (int, error) {
	all, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return 0, err
	}
	cases := slices.DeleteFunc(all, func(c *conformance.Case) bool { return c.Function != name })
	data, err := json.Marshal(cases)
	if err != nil {
		return 0, err
	}
	if err := writeAdapterFile(filepath.Join(dir, "fixtures", "request.json"), data, 0600); err != nil {
		return 0, err
	}
	target := config.Target.Name
	args := backend.Backends[target].ConformanceCommand(config, filepath.Join(dir, "fixtures"))
	out, err := runCLITool(ctx, dir, args...)
	if err != nil {
		if target == "ruby" && strings.Contains(err.Error(), "Data") {
			return 0, fmt.Errorf("select Ruby 3.2+ on PATH: %w", err)
		}
		return 0, fmt.Errorf("replay @%s: %w", name, err)
	}
	for _, line := range strings.Split(out, "\n") {
		if row, ok := strings.CutPrefix(line, "BOUNDARIES_RESULT "); ok {
			var result conformance.Result
			if json.Unmarshal([]byte(row), &result) == nil && result.Target == target && result.OK() && result.Passed > 0 && result.Passed == len(cases) && result.Skipped == 0 {
				return result.Passed, nil
			}
		}
	}
	return 0, fmt.Errorf("incomplete %s replay for @%s", target, name)
}
