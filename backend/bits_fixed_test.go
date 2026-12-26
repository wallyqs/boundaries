package backend

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/wallyqs/boundaries.dev/ir"
)

const bitsFixedModule = `module @probe version "1" {
  func @bits(%a: i64, %b: i64) -> string attributes { oracle = "probe:bits" } {
    %and := core.bit_and (%a, %b)
    %or := core.bit_or (%a, %b)
    %xor := core.bit_xor (%a, %b)
    %sum := core.bit_xor (%xor, 255)
    %sum = core.mul (%sum, 2)
    %x := core.decimal (%and)
    %y := core.decimal (%or)
    %z := core.decimal (%xor)
    %w := core.decimal (%sum)
    %out := core.concat (%x, " ", %y, " ", %z, " ", %w)
    core.return %out
  }

  func @fixed(%v: f64, %places: i64) -> string attributes { oracle = "probe:fixed" } {
    %out := core.fixed (%v, %places)
    core.return %out
  }

  func @six(%v: f64) -> string attributes { oracle = "probe:six" } {
    %out := core.fixed (%v, 6)
    core.return %out
  }
}
`

// The operations give one answer in every language. The reference is Go's
// own strconv, whose result is correctly rounded.
func TestBitwiseAndFixedAgree(t *testing.T) {
	bits := [][2]int64{{0, 0}, {12, 10}, {0xffff, 0x1021}, {0x80000000, 1}, {0xffffffff, 0x80000000}, {0xffffffff, 0xffffffff}, {0xdeadbeef, 0x12345678}}
	values := []float64{0, math.Copysign(0, -1), 0.5, 1.5, 2.5, -2.5, 0.125, 0.375, 61.0078125, 61.0234375, 1.005, 0.1, -0.0000001, 60.000001, 1e21, 1.5e300,
		math.MaxFloat64, math.SmallestNonzeroFloat64, 9007199254740993, 123456789.123456789, 0.9999999, 999.9999995}
	places := []int{0, 1, 2, 6, 20}

	var want []string
	calls := map[string][]string{}
	call := func(f string, args ...string) {
		for lang := range map[string]bool{"go": true, "python": true, "ruby": true, "rust": true, "typescript": true} {
			calls[lang] = append(calls[lang], f+"("+strings.Join(args, ", ")+")")
		}
	}
	for _, b := range bits {
		want = append(want, fmt.Sprintf("%d %d %d %d", b[0]&b[1], b[0]|b[1], b[0]^b[1], (b[0]^b[1]^255)*2))
		call("bits", fmt.Sprint(b[0]), fmt.Sprint(b[1]))
	}
	for _, v := range values {
		// Every language reads this spelling as a float, and -0 as negative.
		lit := strconv.FormatFloat(v, 'e', -1, 64)
		if !strings.Contains(lit, ".") {
			lit = strings.Replace(lit, "e", ".0e", 1)
		}
		for _, p := range places {
			want = append(want, strconv.FormatFloat(v, 'f', p, 64))
			call("fixed", lit, fmt.Sprint(p))
		}
		want = append(want, strconv.FormatFloat(v, 'f', 6, 64))
		call("six", lit)
	}

	path := filepath.Join(t.TempDir(), "probe.bir")
	if err := os.WriteFile(path, []byte(bitsFixedModule), 0o644); err != nil {
		t.Fatal(err)
	}
	b, diags, err := ir.Load(path, ir.CheckOptions{})
	if err != nil || len(diags) > 0 {
		t.Fatal(err, diags)
	}
	lines := func(list []string, format string) string {
		var sb strings.Builder
		for _, c := range list {
			fmt.Fprintf(&sb, format+"\n", c)
		}
		return sb.String()
	}
	for _, c := range []struct {
		lang, tool, core, file string
		main                   func(core string) string
		run                    [][]string
	}{
		{"python", "python3", "core_gen.py", "probe.py", func(core string) string { return core + "\n" + lines(calls["python"], "print(%s)") }, [][]string{{"python3", "probe.py"}}},
		{"ruby", "ruby", "core_gen.rb", "probe.rb", func(core string) string { return core + "\n" + lines(calls["ruby"], "puts Probe.%s") }, [][]string{{"ruby", "probe.rb"}}},
		{"rust", "rustc", "core_gen.rs", "probe.rs", func(core string) string {
			return core + "\nfn main() {\n" + lines(calls["rust"], "println!(\"{}\", %s);") + "}\n"
		}, [][]string{{"rustc", "--edition", "2021", "-A", "warnings", "-o", "probe", "probe.rs"}, {"./probe"}}},
		{"typescript", "node", "core_gen.ts", "probe.ts", func(core string) string { return core + "\n" + lines(calls["typescript"], "console.log(%s);") }, [][]string{{"node", "probe.ts"}}},
		{"go", "go", "core_gen.go", "probe.go", func(core string) string {
			var sb strings.Builder
			for _, x := range calls["go"] {
				// A Go constant has no negative zero.
				x = strings.Replace(x, "(-0.0e+00", "(math.Copysign(0, -1)", 1)
				sb.WriteString("println(" + strings.ToUpper(x[:1]) + x[1:] + ")\n")
			}
			core = strings.Replace(core, "package probe\n", "package main\n\nimport \"math\"\n", 1)
			return core + "\nfunc main() {\n_ = math.Pi\n" + sb.String() + "}\n"
		}, [][]string{{"go", "run", "probe.go"}}},
	} {
		t.Run(c.lang, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(c.tool); err != nil {
				t.Skip("no " + c.tool)
			}
			out, err := Backends[c.lang].Emit(b, Options{Project: "probe", Version: "0.0.0", Target: Target{Name: c.lang, Ident: "probe", Module: "probe"}})
			if err != nil {
				t.Fatal(err)
			}
			dir, core := t.TempDir(), ""
			for _, f := range out.Files {
				if filepath.Base(f.Path) == c.core {
					core = f.Content
				}
			}
			if core == "" {
				t.Fatal("no core")
			}
			if err := os.WriteFile(filepath.Join(dir, c.file), []byte(c.main(core)), 0o644); err != nil {
				t.Fatal(err)
			}
			var got []byte
			for _, args := range c.run {
				cmd := exec.Command(args[0], args[1:]...)
				cmd.Dir = dir
				if got, err = cmd.CombinedOutput(); err != nil {
					t.Fatalf("%v: %v\n%s", args, err, got)
				}
			}
			have := strings.Split(strings.TrimSpace(string(got)), "\n")
			if len(have) != len(want) {
				t.Fatalf("%d lines, want %d:\n%s", len(have), len(want), got)
			}
			for i := range want {
				if have[i] != want[i] {
					t.Errorf("%s = %s, want %s", calls[c.lang][i], have[i], want[i])
				}
			}
		})
	}
}
