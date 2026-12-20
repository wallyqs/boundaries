package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/provenance"
)

// A project can extend generation with interface bindings without disabling
// the ordinary IR compiler or its provenance and drift checks.
func addInterfaces(ctx context.Context, m *manifest.Manifest, b *ir.Bundle, target string, out *backend.Output, check bool) error {
	if p, err := synthesis.ReadCLIProgram(m); err == nil {
		if slices.Contains(p.Targets, target) {
			if m.Synthesis != nil && (m.Synthesis.Driver != nil || m.Synthesis.Binary != nil || m.Synthesis.Python) {
				return fmt.Errorf("built-in executable conflicts with the configured synthesis driver")
			}
			pin, err := oracle.ReadPin(m)
			if err != nil || pin == nil {
				return fmt.Errorf("missing executable oracle pin")
			}
			if err := p.CheckRequest(m, b, pin.Digest); err != nil {
				return err
			}
			file, err := p.EmitCLI(m, b, pin.Digest, target)
			if err != nil {
				return err
			}
			path := m.Path(synthesis.CLIMainPath(m, target))
			if data, readErr := os.ReadFile(path); readErr == nil && !bytes.HasPrefix(data, []byte(synthesis.CLIHeader(target)+"\n")) {
				return fmt.Errorf("refusing to replace user file %s", path)
			} else if readErr != nil && !os.IsNotExist(readErr) {
				return readErr
			}
			out.Files = append(out.Files, file)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if m.Synthesis == nil || (!m.Synthesis.Python && m.Synthesis.Driver == nil) {
		return nil
	}
	routes, err := synthesis.ReadCatalog(m.Path(synthesis.RoutesPath))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, ok := m.Targets[routes.Target]; !ok {
		return fmt.Errorf("unknown interface target %q", routes.Target)
	}
	if routes.Target != target {
		return nil
	}
	var pin struct {
		Digest string `json:"digest"`
	}
	data, err := os.ReadFile(m.Path(m.Oracle.Pin))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &pin); err != nil {
		return err
	}
	if err := routes.Validate(pin.Digest); err != nil {
		return err
	}
	// Materialize dispatch from the shared module. Backend registrations
	// and grants are still rechecked independently by the project emitter.
	if routes.Surface == "cli" {
		linked, err := synthesis.LinkCommands(m.Root(), pin.Digest, b, routes)
		if err != nil {
			return err
		}
		routes = linked.Catalog
	}
	// A declarative root can be the first executable in a new project.
	// Only runtime action bindings require measured IR claims.
	if len(routes.Routes) > 0 {
		if m.Oracle.Inventory == nil {
			return fmt.Errorf("interface binding requires an oracle contract")
		}
		c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
		if err != nil {
			return err
		}
		if c.Oracle.Digest != pin.Digest {
			return fmt.Errorf("interface contract does not match the oracle pin")
		}
		claims := map[string]*contract.Claim{}
		for _, s := range c.Symbols {
			claims[s.ID] = s.Targets[target]
		}
		for _, r := range routes.Routes {
			if routes.Surface != "cli" {
				if err := r.CheckRule(m.Root(), pin.Digest); err != nil {
					return err
				}
				if err := r.Check(b, target); err != nil {
					return err
				}
			}
			for _, d := range r.AllDecisions() {
				claim := claims[d.Symbol]
				if claim == nil || claim.Status != contract.Implemented || claim.Binding != d.Function {
					return fmt.Errorf("dispatch to %s requires %s in the %s contract", d.Function, d.Symbol, target)
				}
			}
		}
	}
	plan, err := provenance.ResolveShell(ctx, m, b, routes)
	if err != nil {
		return err
	}
	if plan != nil {
		plan.Attribute(routes)
	}
	var files []synthesis.OutputFile
	if routes.Surface == "library" && target == "python" && m.Synthesis.Python {
		file, err := emitPythonAPI(m, routes)
		if err != nil {
			return err
		}
		files = []synthesis.OutputFile{file}
	} else if err := synthesis.Driver(ctx, m, "emit", routes, &files); err != nil {
		return err
	}
	if len(files) == 0 || len(files) > 64 {
		return fmt.Errorf("interface compiler returned %d files", len(files))
	}
	if plan != nil {
		i := slices.IndexFunc(files, func(f synthesis.OutputFile) bool { return f.Path == m.GoShell().Generated })
		if i < 0 {
			return fmt.Errorf("missing configured shell %s", m.GoShell().Generated)
		}
		if _, err := plan.CheckSource([]byte(files[i].Content)); err != nil {
			return err
		}
		if check {
			if _, err := plan.CheckInstalled(m, true); err != nil {
				return err
			}
		}
	}
	seen := map[string]bool{}
	for _, f := range out.Files {
		seen[f.Path] = true
	}
	for _, f := range files {
		ext := filepath.Ext(f.Path)
		if !filepath.IsLocal(f.Path) || filepath.Clean(f.Path) != f.Path || seen[f.Path] || !strings.HasSuffix(f.Path, "_gen"+ext) || !slices.Contains(backend.Backends[target].SourceSuffixes(), ext) {
			return fmt.Errorf("invalid or conflicting generated interface file %q", f.Path)
		}
		if !generatedInterface([]byte(f.Content)) {
			return fmt.Errorf("missing generated markers in %s", f.Path)
		}
		path := m.Path(m.Targets[target].Package)
		for _, part := range strings.Split(f.Path, string(filepath.Separator)) {
			path = filepath.Join(path, part)
			if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("refusing symlink in %s", f.Path)
			}
		}
		if old, err := os.ReadFile(path); err == nil {
			if !generatedInterface(old) {
				return fmt.Errorf("preserving a non-generated file at %s", f.Path)
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		seen[f.Path] = true
		out.Files = append(out.Files, backend.File{Path: f.Path, Content: f.Content})
	}
	return nil
}

func generatedInterface(body []byte) bool {
	return (bytes.HasPrefix(body, []byte("// Code generated by boundaries")) || bytes.HasPrefix(body, []byte("# Code generated by boundaries"))) &&
		bytes.Count(body, []byte("boundaries:generated begin")) == 1 && bytes.Count(body, []byte("boundaries:generated end")) == 1 &&
		bytes.Index(body, []byte("boundaries:generated begin")) < bytes.Index(body, []byte("boundaries:generated end"))
}

func emitPythonAPI(m *manifest.Manifest, c *synthesis.Catalog) (synthesis.OutputFile, error) {
	var file synthesis.OutputFile
	data, err := os.ReadFile(m.Path(synthesis.PythonProgramPath))
	if err != nil {
		return file, err
	}
	var registry synthesis.PythonRegistry
	if err := synthesis.StrictJSON(data, &registry); err != nil {
		return file, err
	}
	if c.Engine != synthesis.PythonEngine || registry.Digest != c.Digest || registry.Version != 1 {
		return file, fmt.Errorf("Python interface has a stale probe registry")
	}
	t := m.Targets["python"]
	if !synthesis.PythonName(t.Ident) {
		return file, fmt.Errorf("invalid Python package name %q", t.Ident)
	}
	var source strings.Builder
	source.WriteString("# Code generated by boundaries compile. DO NOT EDIT.\n# boundaries:generated begin\nimport builtins as _builtins\nfrom . import core_gen as _core\n")
	used := map[string]bool{}
	for _, r := range c.Routes {
		i := slices.IndexFunc(registry.Probes, func(p synthesis.PythonProgram) bool { return p.Operation == r.ID })
		if i < 0 || used[r.Name] {
			return file, fmt.Errorf("missing or ambiguous probe for %s", r.ID)
		}
		used[r.Name] = true
		p := registry.Probes[i]
		fn := contract.FuncNameFor(p.ID)
		expected, err := synthesis.PythonRoute(p, "@"+fn)
		if err != nil || !reflect.DeepEqual(r, expected) {
			return file, fmt.Errorf("Python binding for %s does not match its typed probe", r.ID)
		}
		args := strings.Join(p.Parameters, ", ")
		fmt.Fprintf(&source, "\n\ndef %s(%s, /):\n", p.Name, args)
		call := fmt.Sprintf("_core.%s(%s)", backend.Backends["python"].Binding(fn, true), args)
		if p.Exception == "" {
			fmt.Fprintf(&source, "    return %s\n", call)
		} else {
			fmt.Fprintf(&source, "    try:\n        return %s\n    except _core.%s as _exc:\n        raise _builtins.%s(_builtins.str(_exc)) from None\n", call, backend.PythonErrorClass(t.Ident), p.Exception)
		}
	}
	source.WriteString("# boundaries:generated end\n")
	file.Path = filepath.Join(t.Ident, "api_gen.py")
	file.Content = source.String()
	return file, nil
}
