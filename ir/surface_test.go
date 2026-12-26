package ir

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestSurface(t *testing.T) {
	source := `module @probe version "1" {
  record @Leaf { data: bytes }
  record @Shared { inner: optional<list<@Leaf>> }
  record @Envelope { shared: @Shared }
  record @Detached attributes { public = true } { id: i64 }
  record @Secret attributes { public = false } { id: i64 }
  record @Private { id: i64 }
  host @read(%s: @Secret) -> @Private
  func @internal(%x: @Private) -> @Private attributes { oracle = "test:internal", public = false } {
    core.return %x
  }
  func @decode(%x: @Envelope) -> @Envelope attributes { oracle = "test:decode", namespace = "wire" } {
    core.return %x
  }
  func @encode(%x: @Shared) -> @Shared attributes { oracle = "test:encode", targets = "go", namespace = "storage" } {
    core.return %x
  }
}`
	b, diags, err := LoadSource("probe.bir", []byte(source), CheckOptions{})
	if err != nil {
		t.Fatal(err, diags)
	}
	want := Surface{[]string{"storage", "wire"}, map[string]string{"Detached": "", "Envelope": "wire", "Shared": "", "Leaf": ""}}
	if got := b.Surface("go"); !reflect.DeepEqual(got, want) {
		t.Errorf("go: %+v", got)
	}
	want = Surface{[]string{"wire"}, map[string]string{"Detached": "", "Envelope": "wire", "Shared": "wire", "Leaf": "wire"}}
	if got := b.Surface("python"); !reflect.DeepEqual(got, want) {
		t.Errorf("python: %+v", got)
	}
}

func TestSurfaceDiagnostics(t *testing.T) {
	cases := []struct{ attr, record, want string }{
		{`namespace = "../pkg"`, "", "invalid or reserved namespace"},
		{`namespace = ""`, "", "invalid or reserved namespace"},
		{`namespace = "struct"`, "", "invalid or reserved namespace"},
		{`namespace = "core"`, "", "invalid or reserved namespace"},
		{`namespace = "dispatch"`, "", "invalid or reserved namespace"},
		{`namespace = "wire_gen"`, "", "invalid or reserved namespace"},
		{`namespace = "thing"`, "", "collides with record"},
		{`namespace = "inspect"`, "", "collides with namespace"},
		{`namespace = true`, "", `"namespace" must be a string`},
		{`namespace = "wire", public = false`, "", "cannot declare a namespace"},
		{`namespace = "wire"`, `attributes { public = false }`, "private record @Thing is reachable"},
		{`public = true`, `attributes { public = "yes" }`, `"public" must be a bool`},
	}
	for _, tc := range cases {
		src := fmt.Sprintf(`module @probe version "1" {
  record @Thing %s { id: i64 }
  record @Wrapper { values: list<optional<@Thing>> }
  func @inspect(%%x: @Wrapper) -> @Wrapper attributes { oracle = "test:probe", %s } {
    core.return %%x
  }
}`, tc.record, tc.attr)
		_, diags, err := LoadSource("probe.bir", []byte(src), CheckOptions{})
		if err == nil || !strings.Contains(fmt.Sprint(diags), tc.want) {
			t.Errorf("%s %s: want %q, got %v: %v", tc.attr, tc.record, tc.want, err, diags)
		}
	}
}
