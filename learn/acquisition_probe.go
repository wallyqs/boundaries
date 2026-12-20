package learn

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// A line number alone cannot identify a branch in a method with sibling
// predicates. Anchor each input to the owner and original expression
// offsets. No text, predicate value or expected answer comes from a plan.
type probeAnchor struct {
	Symbol string `json:"symbol"`
	File   string `json:"file"`
	Owner  int    `json:"declaration"`
	Start  int    `json:"start_byte"`
	End    int    `json:"end_byte"`
}

func branchAnchors(root string, ds []extensionir.Predicate) ([]probeAnchor, error) {
	if len(ds) == 0 || len(ds) > extensionir.DecisionLimit {
		return nil, errors.New("missing or excessive decision sites")
	}
	found := map[string][]probeAnchor{}
	search := map[string]extensionir.Predicate{}
	files := map[string]bool{}
	for _, d := range ds {
		if !filepath.IsLocal(d.File) || filepath.Clean(d.File) != d.File || !strings.HasSuffix(d.File, ".go") || d.Line < 1 || d.Symbol == "" || search[d.Symbol].Symbol != "" {
			return nil, errors.New("invalid or duplicate probe location")
		}
		files[d.File] = true
		search[d.Symbol] = d
	}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		raw, _, err := stageFile(root, path)
		if err != nil {
			return nil, err
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, path, raw, 0)
		if err != nil {
			return nil, err
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Body == nil {
				continue
			}
			for _, entry := range extensionir.CallbackBranches(fs, fn) {
				if want, ok := search[entry.Symbol]; ok {
					if want != entry.Predicate {
						return nil, fmt.Errorf("callback expression changed for %s", entry.Symbol)
					}
					expr := entry.Expression
					found[entry.Symbol] = append(found[entry.Symbol], probeAnchor{entry.Symbol, path, fs.PositionFor(fn.Pos(), false).Line, fs.PositionFor(expr.Pos(), false).Offset, fs.PositionFor(expr.End(), false).Offset})
				}
			}
			for node := range ast.Preorder(fn.Body) {
				s, ok := node.(*ast.IfStmt)
				if !ok {
					continue
				}
				for n, expr := range extensionir.BranchAtoms(s) {
					v, sel := extensionir.Atom(fs, fn, s, n, expr)
					if sel == nil {
						continue
					}
					d, ok := search[v.Symbol]
					if !ok {
						continue
					}
					if d != v {
						return nil, fmt.Errorf("stale or ambiguous source for %s at %s:%d", d.Symbol, path, v.Line)
					}
					found[v.Symbol] = append(found[v.Symbol], probeAnchor{d.Symbol, path, fs.PositionFor(fn.Pos(), false).Line, fs.PositionFor(expr.Pos(), false).Offset, fs.PositionFor(expr.End(), false).Offset})
				}
			}
		}
	}
	var out []probeAnchor
	for _, d := range ds {
		if len(found[d.Symbol]) != 1 {
			return nil, fmt.Errorf("need one branch for %s at %s:%d, got %d", d.Symbol, d.File, d.Line, len(found[d.Symbol]))
		}
		out = append(out, found[d.Symbol][0])
	}
	return out, nil
}

// Determine the package closure of the trusted Go preparation command.
// Do not scan directories for unapproved files, interpret model-supplied
// imports or execute go generate. Non-Go resources (including embedded
// templates) keep their original grants and locations.
type probePackage struct {
	Entry   string
	Support []string
	Files   map[string]adapterFile
}

func probePackageFor(m *manifest.Manifest) (*probePackage, error) {
	if !compositionProject(m) || m.Goal.AdapterRepair.Prepare == nil {
		return nil, errors.New("no approved probe preparation command")
	}
	spec := m.Goal.AdapterRepair
	argv := spec.Prepare.Argv
	if len(argv) < 3 || argv[0] != "go" || argv[1] != "run" {
		return nil, nil
	} // opaque runtimes retain the declared support list
	p := &probePackage{Files: map[string]adapterFile{}}
	for _, a := range argv[2:] {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if !strings.HasPrefix(a, "./") || !filepath.IsLocal(a) || filepath.Clean(a) == "." || strings.Contains(a, "...") {
			return nil, nil
		}
		p.Entry = filepath.Clean(a)
		break
	}
	if p.Entry == "" || spec.Prepare.Dir != "" && spec.Prepare.Dir != "." {
		return nil, nil
	}
	root, err := filepath.EvalSymlinks(m.Root())
	if err != nil {
		return nil, err
	}
	pin, err := filepath.EvalSymlinks(m.Path(m.Oracle.Path))
	if err != nil {
		return nil, err
	}
	for _, name := range slices.Concat(spec.Edit, spec.Support) {
		f, err := readAdapterSource(root, pin, name)
		if err != nil {
			return nil, fmt.Errorf("approved probe dependency %s: %w", name, err)
		}
		p.Files[name] = f
	}
	mod := strings.Fields(string(p.Files["go.mod"].data))
	if len(mod) < 2 || mod[0] != "module" {
		return nil, errors.New("probe requires an approved go.mod with a module directive")
	}
	included := map[string]bool{p.Entry: true}
	stack := []string{p.Entry}
	for len(stack) > 0 {
		dir := stack[0]
		stack = stack[1:]
		have := false
		for _, name := range slices.Sorted(maps.Keys(p.Files)) {
			if filepath.Dir(name) != dir || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			have = true
			file, err := parser.ParseFile(token.NewFileSet(), name, p.Files[name].data, parser.ImportsOnly)
			if err != nil {
				return nil, err
			}
			for _, item := range file.Imports {
				path, err := strconv.Unquote(item.Path.Value)
				if err != nil {
					return nil, err
				}
				pkg, ok := strings.CutPrefix(path, mod[1]+"/")
				if !ok || included[pkg] {
					continue
				}
				if !filepath.IsLocal(pkg) || filepath.ToSlash(filepath.Clean(pkg)) != pkg {
					return nil, fmt.Errorf("invalid local import %s", path)
				}
				included[pkg] = true
				stack = append(stack, pkg)
			}
		}
		if !have {
			return nil, fmt.Errorf("missing approved probe support for package %s", dir)
		}
	}
	for _, name := range spec.Support {
		if !strings.HasSuffix(name, ".go") || included[filepath.Dir(name)] && !strings.HasSuffix(name, "_test.go") {
			p.Support = append(p.Support, name)
		} else {
			delete(p.Files, name)
		}
	}
	slices.Sort(p.Support)
	return p, nil
}

// Compile just the linked probe in isolation, without the application's
// source, the oracle clone or the solution library. A missing helper must
// fail here, before replaying any existing fixture or invoking the SDK.
func (p *probePackage) compile(ctx context.Context) error {
	dir, err := os.MkdirTemp("", "boundaries-probe-preflight-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for name, f := range p.Files {
		if err := writeAdapterFile(filepath.Join(dir, name), f.data, f.mode); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-trimpath", "-mod=readonly", "-o", filepath.Join(dir, "probe"), "./"+p.Entry)
	cmd.Dir = dir
	for _, name := range []string{"PATH", "HOME", "TMPDIR", "GOPATH", "GOCACHE", "GOMODCACHE", "GOROOT", "SYSTEMROOT"} {
		if s := os.Getenv(name); s != "" {
			cmd.Env = append(cmd.Env, name+"="+s)
		}
	}
	cmd.Env = append(cmd.Env, "GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off", "GOTELEMETRY=off")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("compile approved probe package %s: %w. Check the support grant for the missing declaration or import: %s", p.Entry, err, clipTraceText(string(out), 1024))
	}
	return nil
}
