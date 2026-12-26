package backend

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallyqs/boundaries.dev/ir"
)

const deadStoresModule = `module @probe version "1" {
  // Resets that only some paths need, in a loop.
  func @scan(%input: bytes) -> i64 attributes { oracle = "probe:scan" } {
    %size := core.length (%input)
    %at := core.literal 0
    %width := core.literal 0
    %total := core.literal 0
    core.loop {
      %width = core.literal 0
      %done := core.gte (%at, %size)
      core.if %done { core.break }
      %b := core.byte_at (%input, %at)
      %wide := core.gt (%b, 127)
      core.if %wide { %width = core.literal 2 } else { %width = core.literal 1 }
      %at = core.add (%at, %width)
      core.if %wide {
        // read by the next iteration
        %total = core.add (%total, %b)
        core.continue
      }
      %total = core.add (%total, 1)
    }
    core.return %total
  }

  // The initial value matters: no item may match.
  func @last(%items: list<string>, %prefix: string) -> string attributes { oracle = "probe:last" } {
    %found := core.literal "none"
    core.for %item, %i in %items {
      %hit := core.starts_with (%item, %prefix)
      %first := core.eq (%i, 0)
      %both := core.or (%hit, %first)
      core.if %both { %found = core.copy (%item) }
    }
    core.return %found
  }

  // An unread result whose expression can trap is still evaluated.
  func @checked(%items: list<i64>, %pick: bool) -> i64 attributes { oracle = "probe:checked" } {
    %value := core.get (%items, 0)
    core.if %pick { %value = core.literal 1 } else { %value = core.literal 2 }
    core.return %value
  }
}
`

func rustCore(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probe.bir")
	if err := os.WriteFile(path, []byte(deadStoresModule), 0o644); err != nil {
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
		if f.Path == "src/core_gen.rs" {
			return f.Content
		}
	}
	t.Fatal("no core")
	return ""
}

func TestRustDropsDeadStores(t *testing.T) {
	core := rustCore(t)
	for _, want := range []string{
		"let mut width: i64;",
		"width = (2i64);",
		"let mut found: String = \"none\".to_string();",
		"let mut total: i64 = (0i64);",
		"total = (total + b);",
		"let mut value: i64;\n    let _ = items[(0i64) as usize].clone();",
	} {
		if !strings.Contains(core, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(core, "width = (0i64);") {
		t.Error("the reset nothing reads is still emitted")
	}
	if t.Failed() {
		t.Log(core)
	}
}

// rustc is the judge of both halves: nothing dead is left, and every binding
// without an initial value is assigned before it is read.
func TestRustCoreHasNoUnusedAssignments(t *testing.T) {
	rustc, err := exec.LookPath("rustc")
	if err != nil {
		t.Skip("no rustc")
	}
	dir := t.TempDir()
	src := rustCore(t) + `
fn main() {
    assert_eq!(scan(&[65, 200, 0, 66]), 1 + 200 + 1);
    let items = ["b".to_string(), "ax".to_string(), "c".to_string()];
    assert_eq!(last(&items, "a"), "ax");
    assert_eq!(last(&[], "a"), "none");
    assert_eq!(checked(&[7], true), 1);
    std::panic::set_hook(Box::new(|_| {}));
    assert!(std::panic::catch_unwind(|| checked(&[], true)).is_err());
}
`
	file := filepath.Join(dir, "probe.rs")
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "probe")
	if out, err := exec.Command(rustc, "--edition", "2021", "-D", "unused_assignments", "-o", bin, file).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := exec.Command(bin).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
