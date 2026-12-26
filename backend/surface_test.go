package backend

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wallyqs/boundaries.dev/ir"
)

// Exercise the actual package entry points, including the once-only shells.
// The grouped function consumes a root record and returns its own record.
// Neither the host nor an intermediate value should expand the public API.
const surfaceModule = `module @probe version "1" {
  record @Scratch { n: i64 }
  record @HostState attributes { public = false } { ok: bool }
  record @Marker attributes { public = true } { ok: bool }
  record @Value { n: i64 }
  record @Packet { value: @Value }
  host @inspect_state(%state: @HostState) -> @HostState
  func @make_value(%n: i64) -> @Value attributes { oracle = "probe:make" } {
    %temp := core.record @Scratch (%n)
    %i := core.field (%temp, "n")
    %value := core.record @Value (%i)
    core.return %value
  }
  func @send_value(%v: @Value) -> @Packet attributes { oracle = "probe:send", namespace = "wire_tools" } {
    %packet := core.record @Packet (%v)
    core.return %packet
  }
}`

func TestPublicModules(t *testing.T) {
	b, diags, err := ir.LoadSource("probe.bir", []byte(surfaceModule), ir.CheckOptions{})
	if err != nil {
		t.Fatal(err, diags)
	}
	for _, tc := range []struct {
		target, function, record, path, source string
		cmd                                    []string
	}{
		{"go", "wire_tools.SendValue", "wire_tools.Packet", "use_test.go", `package probe_test
import (
    "testing"
    "probe"
    "probe/wire_tools"
)
func TestExports(t *testing.T) {
    var p wire_tools.Packet = wire_tools.SendValue(probe.MakeValue(42))
    if p.Value.N != 42 { t.Fatal(p) }
    _ = probe.Marker{}
}`, []string{"go", "test", "-run", "TestExports", "./..."}},
		{"python", "wire_tools.send_value", "wire_tools.Packet", "use.py", `import probe
from probe.wire_tools import Packet, send_value
assert probe.wire_tools.send_value is send_value
assert send_value(probe.make_value(42)) == Packet(probe.Value(42))
assert probe.Marker(True).ok
assert not {"Packet", "send_value", "Scratch", "HostState", "_Scratch", "dataclass", "math"} & vars(probe).keys()
`, []string{"python3", "use.py"}},
		{"ruby", "Probe::WireTools.send_value", "Probe::WireTools::Packet", "use.rb", `require_relative "lib/probe"
packet = Probe::WireTools.send_value(Probe.make_value(42))
raise unless packet.class.name == "Probe::WireTools::Packet" && packet.value.n == 42
raise if Probe.respond_to?(:send_value) || Probe.respond_to?(:host_inspect_state)
raise if (Probe.constants & [:Packet, :HostState, :Scratch]).any?
raise unless Probe::Marker.new(ok: true).ok
`, []string{"ruby", "use.rb"}},
		{"rust", "wire_tools::send_value", "wire_tools::Packet", "tests/use.rs", `#[test]
fn exports() {
    let p: probe::wire_tools::Packet = probe::wire_tools::send_value(&probe::make_value(42));
    assert_eq!(p.value.n, 42);
    assert!(probe::Marker{ok:true}.ok);
}
`, []string{"cargo", "test", "--quiet", "--tests", "exports"}},
		{"typescript", "wireTools.sendValue", "wireTools.Packet", "use.ts", `import * as probe from "./src/mod.ts";
const p: probe.wireTools.Packet = probe.wireTools.sendValue(probe.makeValue(42));
const marker: probe.Marker = { ok: true };
if (p.value.n !== 42 || !marker.ok || "sendValue" in probe) throw new Error("bad exports");
// @ts-expect-error The namespace owns this type.
type Bad = probe.Packet;
// @ts-expect-error An intermediate record cannot be imported.
type Hidden = probe.Scratch;
// @ts-expect-error Host-only records also stay private.
type Host = probe.HostState;
`, []string{"node", "use.ts"}},
	} {
		t.Run(tc.target, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			write := func(path, source string) {
				t.Helper()
				file := filepath.Join(dir, path)
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			opts := Options{Project: "probe", Version: "0.0.1", Target: Target{Name: tc.target, Ident: "probe", Module: "probe"}}
			out, err := Backends[tc.target].Emit(b, opts)
			if err != nil {
				t.Fatal(err)
			}
			for _, f := range out.Files {
				write(f.Path, f.Content)
				switch f.Path {
				case "API.md":
					if strings.Contains(f.Content, "Scratch") || strings.Contains(f.Content, "HostState") ||
						!strings.Contains(f.Content, tc.function+"(") || !strings.Contains(f.Content, tc.record) {
						t.Error(f.Content)
					}
				case "boundaries-capabilities.json":
					var cap Capabilities
					if err := json.Unmarshal([]byte(f.Content), &cap); err != nil {
						t.Fatal(err)
					}
					if len(cap.Records) != 3 || cap.Records[2].Binding != tc.record ||
						len(cap.Functions) != 2 || cap.Functions[1].Binding != tc.function {
						t.Error(f.Content)
					}
				default:
					if (strings.Contains(f.Path, "dispatch") || strings.Contains(f.Path, "conformance")) &&
						(strings.Contains(f.Content, "Scratch") || strings.Contains(f.Content, "HostState")) {
						t.Errorf("private decoder in %s", f.Path)
					}
				}
			}
			write(tc.path, tc.source)
			run := func(t *testing.T, args ...string) string {
				t.Helper()
				if _, err := exec.LookPath(args[0]); err != nil {
					t.Skip("no " + args[0])
				}
				cmd := exec.Command(args[0], args[1:]...)
				if args[0] == "cargo" {
					cmd.Env = append(os.Environ(), "RUSTFLAGS=-Dnon_snake_case -Dunused_parens")
				}
				cmd.Dir = dir
				output, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%v: %v\n%s", args, err, output)
				}
				return string(output)
			}
			run(t, tc.cmd...)
			if tc.target == "typescript" {
				t.Run("types", func(t *testing.T) {
					if _, err := exec.LookPath("tsc"); err != nil {
						t.Skip("no tsc")
					}
					write("tsconfig.probe.json", `{"extends":"./tsconfig.json","compilerOptions":{"types":[]},"include":["use.ts"]}`)
					run(t, "tsc", "-p", "tsconfig.probe.json")
				})
			}
			if tc.target == "rust" {
				t.Run("rustfmt", func(t *testing.T) {
					run(t, "rustfmt", "--edition", "2021", "--check", "tests/conformance.rs")
				})
				// Separate imports ensure the compiler diagnoses each leaked
				// name independently of what the other imports do.
				for _, name := range []string{"send_value", "Packet", "Scratch", "HostState"} {
					write("tests/private.rs", "use probe::"+name+";\n")
					cmd := exec.Command("cargo", "check", "--quiet", "--test", "private")
					cmd.Dir = dir
					output, err := cmd.CombinedOutput()
					if err == nil || !strings.Contains(string(output), "error[E0432]") {
						t.Errorf("expected unresolved import for %s, got %v: %s", name, err, output)
					}
				}
			}
			if tc.target == "go" {
				doc := run(t, "go", "doc", "-all", ".")
				for _, forbidden := range []string{"Packet", "SendValue", "Scratch", "HostState"} {
					if strings.Contains(doc, forbidden) {
						t.Errorf("unexpected %s:\n%s", forbidden, doc)
					}
				}
			}
		})
	}
}

// Visibility also applies to projects without a namespace declaration.
// Their core and shell paths must stay compatible with an existing checkout.
func TestFlatSurface(t *testing.T) {
	src := strings.Replace(surfaceModule, `, namespace = "wire_tools"`, "", 1)
	b, diags, err := ir.LoadSource("probe.bir", []byte(src), ir.CheckOptions{})
	if err != nil {
		t.Fatal(err, diags)
	}
	for lang, tc := range map[string]struct{ path, hidden, visible string }{
		"go":         {"core_gen.go", "type bndScratch struct", "type Packet struct"},
		"python":     {"probe/core_gen.py", "class _Scratch:", "class Packet:"},
		"ruby":       {"lib/probe/core_gen.rb", "private_constant :Scratch", "Packet = Data.define"},
		"rust":       {"src/core_gen.rs", "pub(crate) struct Scratch", "pub struct Packet"},
		"typescript": {"src/core_gen.ts", "\ninterface Scratch {", "export interface Packet"},
	} {
		opts := Options{Project: "probe", Version: "0.0.1", Target: Target{Name: lang, Ident: "probe", Module: "probe"}}
		out, err := Backends[lang].Emit(b, opts)
		if err != nil {
			t.Fatal(err)
		}
		core := ""
		for _, f := range out.Files {
			if strings.Contains(f.Path, "api_gen") || strings.Contains(f.Path, "internal/core") {
				t.Errorf("%s: unexpected module path %s", lang, f.Path)
			}
			if f.Path == tc.path {
				core = f.Content
			}
		}
		if !strings.Contains(core, tc.hidden) || !strings.Contains(core, tc.visible) {
			t.Errorf("%s: missing %q or %q from %s", lang, tc.hidden, tc.visible, tc.path)
		}
	}
}
