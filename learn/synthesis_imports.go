package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// An SDK visible to an oracle or to a project compiler may still be
// unavailable in the emitted module. Probe each distinct import using
// Go's real module rules before scheduling probes, builds or proposals.
// Keep unrelated groups eligible, including other SDKs in this module.
func checkSDKImports(ctx context.Context, m *manifest.Manifest, c *synthesis.Catalog, opts Options) error {
	if c.Target != "go" || m.GoShell() == nil {
		return nil
	}
	dir := m.Path(m.Targets["go"].Package)
	groups := map[string][]*synthesis.Route{}
	var order []string
	for j := range c.Routes {
		r := &c.Routes[j]
		if !r.Projected() || r.Profile == "" || len(r.Missing) != 0 {
			continue
		}
		var pkg string
		switch p := r.Runtime.Path; {
		case p.Invocation != nil:
			pkg = p.Invocation.Package
		case p.Sequence != nil:
			pkg = p.Sequence.Package
		default:
			continue
		}
		if len(groups[pkg]) == 0 {
			order = append(order, pkg)
		}
		groups[pkg] = append(groups[pkg], r)
	}
	slices.Sort(order)
	for _, pkg := range order {
		if err := ctx.Err(); err != nil {
			return err
		}
		reason, err := sdkImportProblem(ctx, dir, pkg)
		if err != nil {
			return err
		}
		if reason == "" {
			continue
		}
		for _, r := range groups[pkg] {
			r.Missing = append(r.Missing, reason)
			r.Profile, r.Effects = "", nil
		}
		opts.report("blocked", "%s · %d affected command(s), other imports remain eligible", reason, len(groups[pkg]))
	}
	return nil
}

var sdkImportPath = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*(/[a-zA-Z0-9_][a-zA-Z0-9._-]*)*$`)

// Listing an arbitrary import path directly can succeed when building a
// package in the application would require go.mod updates. Use a virtual
// local package so the Go tool checks all indirect requirements as well.
// Do not edit the project, download code, run a generator or execute the SDK.
func sdkImportProblem(parent context.Context, dir, pkg string) (string, error) {
	if len(pkg) > 192 || !sdkImportPath.MatchString(pkg) || strings.Contains(pkg, "..") {
		return "", fmt.Errorf("invalid SDK package %q", pkg)
	}
	// Go indexes overlay paths by the physical working directory.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "boundaries-import-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	name := filepath.Base(tmp)
	src := filepath.Join(tmp, "import.go")
	overlay := filepath.Join(tmp, "overlay.json")
	if err := os.WriteFile(src, []byte(fmt.Sprintf("package trial\nimport _ %q\n", pkg)), 0600); err != nil {
		return "", err
	}
	data, err := json.Marshal(map[string]any{"Replace": map[string]string{filepath.Join(dir, name, "import.go"): src}})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(overlay, data, 0600); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-mod=readonly", "-buildvcs=false", "-deps", "-overlay="+overlay, "./"+name)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOVCS=*:off")
	_, err = cmd.Output()
	if err == nil {
		return "", nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return "", err
	}
	detail := strings.TrimSpace(string(exit.Stderr))
	for _, marker := range []string{"updates to go.mod needed", "missing go.sum entry", "no required module provides package", "no matching versions for query", "module lookup disabled by GOPROXY=off", "cannot find module providing package", "is replaced but not required"} {
		if strings.Contains(detail, marker) {
			return fmt.Sprintf("SDK import %s unavailable in the generated Go module (%s). Review its go.mod and go.sum", pkg, marker), nil
		}
	}
	// An interrupted, misconfigured or broken Go tool is not evidence of a
	// missing grant. Surface it without consuming action retry budgets.
	return "", fmt.Errorf("check SDK import %s: %s: %w", pkg, clipTraceText(redactTraceText(detail), 512), err)
}
