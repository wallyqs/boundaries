package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/wallyqs/boundaries.dev/ir"
)

// A loop borrows its item. The same name declared after the loop is a value
// of its own again, and is passed by reference like any other.
func TestRustNameReusedAfterLoop(t *testing.T) {
	rustc, err := exec.LookPath("rustc")
	if err != nil {
		t.Skip("no rustc")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "probe.bir")
	if err := os.WriteFile(path, []byte(`module @probe version "1" {
  func @size(%name: bytes) -> i64 attributes { oracle = "probe:size" } {
    %n := core.length (%name)
    core.return %n
  }

  func @total(%names: list<bytes>) -> i64 attributes { oracle = "probe:total" } {
    %sum := core.literal 0
    core.for %name in %names {
      %n := core.call @size (%name)
      %sum = core.add (%sum, %n)
    }
    %name := core.get (%names, 0)
    %n := core.call @size (%name)
    %sum = core.add (%sum, %n)
    core.return %sum
  }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	b, diags, err := ir.Load(path, ir.CheckOptions{})
	if err != nil || len(diags) > 0 {
		t.Fatal(err, diags)
	}
	out, err := rsBackend{}.Emit(b, Options{Project: "probe", Version: "0.0.0", Target: Target{Ident: "probe", Module: "probe"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range out.Files {
		if f.Path != "src/core_gen.rs" {
			continue
		}
		src := f.Content + "\nfn main() {\n    assert_eq!(total(&[vec![1, 2, 3], vec![4]]), 7);\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "probe.rs"), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(rustc, "--edition", "2021", "-A", "warnings", "-o", "probe", "probe.rs")
		cmd.Dir = dir
		if msg, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s\n%s", err, msg, f.Content)
		}
		if msg, err := exec.Command(filepath.Join(dir, "probe")).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, msg)
		}
		return
	}
	t.Fatal("no core")
}
