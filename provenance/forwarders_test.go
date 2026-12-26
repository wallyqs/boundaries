package provenance

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

func TestGoForwarderAudit(t *testing.T) {
	b, diags, err := ir.LoadSource("probe.bir", []byte(`module @probe version "1" {
  func @echo(%x: i64) -> i64 attributes { oracle = "probe:echo", namespace = "wire" } {
    core.return %x
  }
}`), ir.CheckOptions{})
	if err != nil {
		t.Fatal(err, diags)
	}
	dir := t.TempDir()
	m := manifest.New("probe", "example.org", "probe", "", "", []string{"go"})
	target := m.Targets["go"]
	target.Package = dir
	m.Targets["go"] = target
	out, err := backend.Backends["go"].Emit(b, backend.Options{
		Project: m.Name, Version: m.PackageVersion,
		Target: backend.Target{Name: "go", Ident: target.Ident, Module: target.Module, Package: dir},
	})
	if err != nil {
		t.Fatal(err)
	}
	var wrapper string
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const file = "wire/core_gen.go"
	for _, f := range out.Files {
		write(f.Path, f.Content)
		if f.Path == file {
			wrapper = f.Content
		}
	}
	check := func(want string) {
		t.Helper()
		r, err := Audit(m, b, "go")
		if err != nil {
			t.Fatal(err)
		}
		if r.OK() != (want == "") || !strings.Contains(strings.Join(r.Problems, "\n"), want) {
			t.Fatalf("want %q, got %v", want, r.Problems)
		}
	}
	check("")
	write(file, strings.Replace(wrapper, "return bndcore.Echo(x)", "return 7", 1))
	check("differs from the generated public API")
	if err := os.Remove(filepath.Join(dir, file)); err != nil {
		t.Fatal(err)
	}
	check("missing generated public API")
	write(file, wrapper)
	write("other.go", "package probe\nfunc Echo(x int64) int64 { return x }\n")
	check("hand-written shadow")
}
