package ircompat

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/ir"
)

// Import reads one legacy artifact. Only the original digest survives in
// the syntax tree. Export must reconstruct the entire value from the IR.
func Import(file string, raw []byte) (*ir.Module, error) {
	m, err := parseLegacy(file, raw)
	if err != nil {
		return nil, err
	}
	if _, err = Read(m); err != nil {
		return nil, err
	}
	return m, nil
}

func parseLegacy(file string, raw []byte) (*ir.Module, error) {
	if len(raw) > 16<<20 {
		return nil, fmt.Errorf("%s: oversized legacy artifact", file)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	var v any
	switch {
	case fields["plan"] != nil:
		v = new(driverir.Installation)
	case fields["abi"] != nil:
		v = new(driverir.Plan)
	case fields["recognizer"] != nil:
		v = new(extensionir.Bundle)
	case fields["block_sha256"] != nil:
		v = new(extensionir.Recognizer)
	case fields["program_sha256"] != nil:
		v = new(extensionir.Recipe)
	case fields["shape_sha256"] != nil:
		v = new(extensionir.Reduction)
	default:
		return nil, fmt.Errorf("%s: unrecognized legacy artifact", file)
	}
	if err := strict(raw, v); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return encode(file, digest(raw), v)
}

func encode(file, source string, v any) (*ir.Module, error) {
	w := writer{m: &ir.Module{Pos: ir.Pos{File: file, Line: 1, Col: 1}, Version: ir.Version}}
	origin := &ir.ArtifactOrigin{Source: source, Content: ID(v)}
	switch x := v.(type) {
	case *driverir.Installation:
		origin.Format = "driver"
		w.driver(*x)
	case *driverir.Plan:
		origin.Format = "plan"
		w.driver(driverir.Installation{Plan: *x})
	case *extensionir.Bundle:
		origin.Format = "extension"
		w.extension(*x)
	case *extensionir.Recognizer:
		origin.Format = "recognizer"
		w.recognizer(*x)
	case *extensionir.Recipe:
		origin.Format = "binding"
		w.binding(*x)
	case *extensionir.Reduction:
		origin.Format = "reduction"
		w.reduction(*x)
	default:
		return nil, fmt.Errorf("%s: unsupported legacy artifact %T", file, v)
	}
	if w.err != nil {
		return nil, fmt.Errorf("%s: %w", file, w.err)
	}
	root := w.m.Decls[0].(*ir.DialectDecl)
	root.Origin = origin
	w.m.Name = root.Name
	return w.m, nil
}

// Read checks the structural obligations of an artifact and returns a
// fresh view for its original verifier. Source, authority, and actual
// observations are deliberately not arguments to this operation.
func Read(m *ir.Module) (any, error) {
	if m == nil || len(m.Decls) == 0 {
		return nil, fmt.Errorf("missing artifact declaration")
	}
	if m.Version != ir.Version {
		return nil, fmt.Errorf("%s: unsupported module version %q", m.Pos, m.Version)
	}
	seen := map[string]bool{}
	var ds []*ir.DialectDecl
	for i, node := range m.Decls {
		d, ok := node.(*ir.DialectDecl)
		if !ok || d == nil || d.Name == "" || seen[d.Name] || (d.Origin != nil) != (i == 0) {
			return nil, fmt.Errorf("%s: expected distinct artifact declarations with a single legacy origin on the first", m.Pos)
		}
		seen[d.Name] = true
		for _, step := range d.Steps {
			if step == nil {
				return nil, fmt.Errorf("%s: missing instruction", d.Pos)
			}
			if err := ir.CheckInstruction(d.Phase, step); err != nil {
				return nil, err
			}
		}
		ds = append(ds, d)
	}
	d := ds[0]
	origin := d.Origin
	if m.Name != d.Name || !validID(origin.Source) || !validID(origin.Content) || len(ds) > 1 && origin.Format != "extension" {
		return nil, fmt.Errorf("%s: invalid artifact module, digest or extra declarations", d.Pos)
	}
	r := reader{d: d}
	var v any
	var err error
	switch origin.Format {
	case "driver", "plan":
		x, e := r.driver(origin.Format == "driver")
		err = e
		if origin.Format == "driver" {
			v = &x
		} else {
			v = &x.Plan
		}
	case "recognizer":
		x := r.recognizer()
		v, err = &x, r.end()
	case "binding":
		x, e := r.binding()
		v, err = &x, e
	case "reduction":
		x, e := r.reduction()
		v, err = &x, e
	case "extension":
		x, e := r.extension(ds[1:])
		v, err = &x, e
	default:
		return nil, fmt.Errorf("%s: unknown legacy format %q", d.Pos, origin.Format)
	}
	if err != nil {
		return nil, err
	}
	if ID(v) != origin.Content {
		return nil, fmt.Errorf("%s: %s @%s: changed content or lost fields", d.Pos, d.Phase, d.Name)
	}
	// Ensure the mapping is one-to-one even for optional operands and
	// symbolic references which are strings in the compatibility view.
	canonical, err := encode(m.Pos.File, origin.Source, v)
	if err != nil {
		return nil, err
	}
	if len(canonical.Decls) != len(ds) {
		return nil, fmt.Errorf("%s: lost declarations", d.Pos)
	}
	for i, decl := range ds {
		if err := decl.CheckAgainst(canonical.Decls[i].(*ir.DialectDecl)); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func Export(m *ir.Module) ([]byte, error) {
	v, err := Read(m)
	if err != nil {
		return nil, err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

// ParseFile reads syntax only. The caller must check the selected command
// against its project or validate a standalone compatibility artifact.
func ParseFile(file string) (*ir.Module, error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	if filepath.Ext(file) == ".bir" {
		return ir.ParseModule(file, string(raw))
	}
	return parseLegacy(file, raw)
}

// Load checks a standalone artifact and any installed neighbors.
func Load(file string) (*ir.Module, error) {
	m, err := ParseFile(file)
	if err != nil {
		return nil, err
	}
	if err := CheckArtifact(file, m); err != nil {
		return nil, err
	}
	return m, nil
}

// CheckArtifact validates one legacy module without invoking the project
// or running an oracle. An index may load only content-addressed neighbors.
func CheckArtifact(file string, m *ir.Module) error {
	if _, err := Read(m); err != nil {
		return err
	}
	d := m.Decls[0].(*ir.DialectDecl)
	base := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
	if validID(base) && !strings.HasSuffix(d.Name, "_"+base) {
		return fmt.Errorf("%s: stale installed ID for @%s", file, d.Name)
	}
	dir := filepath.Dir(file)
	if d.Origin.Format == "extension" && filepath.Base(dir) == "acquired" {
		_, err := ResolveExtension(m, func(id string) ([]byte, error) {
			return os.ReadFile(filepath.Join(filepath.Dir(dir), "reductions", id+".json"))
		})
		if err != nil {
			return fmt.Errorf("%s: extension.require: %w", file, err)
		}
	}
	return nil
}
