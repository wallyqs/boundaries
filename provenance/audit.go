// Package provenance proves where a package's behaviour comes from. Fixtures
// prove what a package does; this audit proves that every Core function is
// defined exactly once, inside the generated region of the generated core,
// and nowhere else, that the region is the one the compiler emitted, and
// that every host capability is implemented exactly once in the shell.
package provenance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Report is one target's audit.
type Report struct {
	Target   string
	Symbols  int
	Hosts    int
	Handlers int
	Problems []string
}

// OK reports a clean audit.
func (r *Report) OK() bool { return len(r.Problems) == 0 }

var skipDirs = map[string]bool{"node_modules": true, "target": true, ".build": true, "__pycache__": true, ".git": true, "dist": true, "classes": true}

// Audit checks one target package.
func Audit(m *manifest.Manifest, b *ir.Bundle, target string) (*Report, error) {
	return AuditContext(context.Background(), m, b, target)
}

func AuditContext(ctx context.Context, m *manifest.Manifest, b *ir.Bundle, target string) (*Report, error) {
	be := backend.Backends[target]
	if be == nil {
		return nil, fmt.Errorf("no backend for target %s", target)
	}
	t := m.Targets[target]
	opts := backend.Options{Project: m.Name, Version: m.PackageVersion, Target: backend.Target{Name: target, Package: t.Package, Module: t.Module, Ident: t.Ident}}
	pkgDir := m.Path(t.Package)
	r := &Report{Target: target}
	fail := func(format string, args ...any) { r.Problems = append(r.Problems, fmt.Sprintf(format, args...)) }

	provPath := filepath.Join(pkgDir, "boundaries-provenance.json")
	data, err := os.ReadFile(provPath)
	if err != nil {
		fail("no provenance manifest at %s; run `boundaries compile`", filepath.Join(t.Package, "boundaries-provenance.json"))
		return r, nil
	}
	var prov backend.Provenance
	if err := json.Unmarshal(data, &prov); err != nil {
		fail("%s: %v", provPath, err)
		return r, nil
	}
	coreFile := be.GeneratedCore(b, opts)
	if prov.Core != coreFile {
		fail("provenance names %s as the core, expected %s", prov.Core, coreFile)
	}
	corePath := filepath.Join(pkgDir, coreFile)
	core, err := os.ReadFile(corePath)
	if err != nil {
		fail("generated core %s is missing; run `boundaries compile`", coreFile)
		return r, nil
	}
	coreText := string(core)
	if strings.Count(coreText, backend.MarkerBegin) != 1 || strings.Count(coreText, backend.MarkerEnd) != 1 {
		fail("%s must carry exactly one begin and one end marker", coreFile)
		return r, nil
	}
	region, _ := backend.Region(coreText)
	sum := sha256.Sum256([]byte(region))
	if got := hex.EncodeToString(sum[:]); got != prov.RegionSHA {
		fail("the generated region of %s differs from what the compiler emitted (sha256 %s, manifest %s): it was edited by hand, or the package is stale", coreFile, got[:12], prov.RegionSHA[:12])
	}
	regionStart := strings.Index(coreText, backend.MarkerBegin)
	regionEnd := strings.LastIndex(coreText, backend.MarkerEnd)

	generated := map[string]bool{}
	for _, g := range prov.Generated {
		generated[filepath.ToSlash(g)] = true
	}
	// Only exact compiler-generated forwarding functions may share the
	// implementation's name. Never trust the list of generated paths alone.
	forwarders := map[string]string{}
	if target == "go" {
		files, err := backend.GoForwarders(b, opts)
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			forwarders[f.Path] = f.Content
		}
	}
	// Collect the package's source files.
	type source struct {
		rel     string
		text    string
		isCore  bool
		isGen   bool
		absPath string
	}
	var sources []source
	err = filepath.WalkDir(pkgDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != pkgDir && skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		for _, suffix := range be.SourceSuffixes() {
			if strings.HasSuffix(path, suffix) {
				rel, _ := filepath.Rel(pkgDir, path)
				rel = filepath.ToSlash(rel)
				text, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				if want, ok := forwarders[rel]; ok {
					delete(forwarders, rel)
					if string(text) == want && generated[rel] {
						break
					}
					fail("%s differs from the generated public API", rel)
				}
				sources = append(sources, source{rel: rel, text: string(text), isCore: path == corePath, isGen: generated[rel], absPath: path})
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for rel := range forwarders {
		fail("missing generated public API %s", rel)
	}
	// Every Core symbol: exactly one definition, inside the core's region.
	irSymbols := map[string]bool{}
	for _, f := range b.FuncList() {
		if tg := f.Targets(); tg == nil || containsString(tg, target) {
			irSymbols[f.Name] = true
		}
	}
	for _, name := range prov.Symbols {
		irName, public, isFunc := irNameOf(b, be, name)
		if !isFunc {
			continue
		}
		if !irSymbols[irName] {
			fail("provenance lists %s but the IR has no function @%s for this target; the package is stale", name, irName)
			continue
		}
		pattern := regexp.MustCompile("(?m)" + be.DefinitionPattern(irName, public))
		defs := 0
		for _, src := range sources {
			for _, loc := range pattern.FindAllStringIndex(src.text, -1) {
				defs++
				switch {
				case !src.isCore:
					fail("%s is defined in %s; Core functions are generated into %s only (a hand-written shadow is a parity bug)", name, src.rel, coreFile)
				case loc[0] < regionStart || loc[0] > regionEnd:
					fail("%s is defined outside the generated region of %s", name, src.rel)
				}
			}
		}
		if defs == 0 {
			fail("%s is not defined anywhere in the package; run `boundaries compile`", name)
		} else if defs > 1 {
			fail("%s is defined %d times; it must be defined exactly once", name, defs)
		}
		r.Symbols++
	}
	// Every IR function for this target appears in the manifest.
	listed := map[string]bool{}
	for _, name := range prov.Symbols {
		listed[name] = true
	}
	for _, f := range b.FuncList() {
		if tg := f.Targets(); tg != nil && !containsString(tg, target) {
			continue
		}
		if !listed[be.Binding(f.Name, f.Public())] {
			fail("@%s is in the IR but not in the package's provenance; the package is stale", f.Name)
		}
	}
	// Every host: exactly one definition, in a hand-written file.
	for _, h := range b.HostList() {
		name := be.HostBinding(h.Name)
		pattern := regexp.MustCompile("(?m)" + be.HostPattern(h.Name))
		defs := 0
		for _, src := range sources {
			n := len(pattern.FindAllStringIndex(src.text, -1))
			if n > 0 && src.isGen {
				fail("host %s is defined in generated file %s; hosts belong to the shell", name, src.rel)
			}
			defs += n
		}
		if defs == 0 {
			fail("host @%s (%s) is not implemented in the shell", h.Name, name)
		} else if defs > 1 {
			fail("host %s is defined %d times", name, defs)
		}
		r.Hosts++
	}
	if target == "go" && m.GoShell() != nil {
		program, err := synthesis.ReadCatalog(m.Path(synthesis.RoutesPath))
		if err == nil {
			plan, err := ResolveShell(ctx, m, b, program)
			if err != nil {
				fail("shell: %v", err)
			} else if handlers, err := plan.CheckInstalled(m, true); err != nil {
				fail("shell: %v", err)
			} else {
				r.Handlers = len(handlers)
			}
		} else if !os.IsNotExist(err) {
			fail("shell: %v", err)
		} else if _, err := os.Stat(filepath.Join(pkgDir, m.GoShell().Generated)); !os.IsNotExist(err) {
			fail("shell: generated handlers have no command bindings")
		}
	}
	return r, nil
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// irNameOf maps a provenance symbol back to the IR function it names.
func irNameOf(b *ir.Bundle, be backend.Backend, symbol string) (irName string, public bool, isFunc bool) {
	for _, f := range b.FuncList() {
		if be.Binding(f.Name, f.Public()) == symbol {
			return f.Name, f.Public(), true
		}
	}
	return "", false, false
}
