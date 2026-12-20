package ir

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// LoadBundle parses the root module and everything it imports. Symbol
// tables are built; duplicate symbols are reported through the returned
// error. The bundle is not checked: call Check, or use Load.
func LoadBundle(root string) (*Bundle, error) {
	return loadBundle(root, nil)
}

func loadBundle(root string, rootSource []byte) (*Bundle, error) {
	b := &Bundle{Funcs: map[string]*Func{}, Hosts: map[string]*Host{}, Records: map[string]*Record{}, Declarations: map[string]*DialectDecl{}, Lines: map[string][]string{}}
	loaded := map[string]*Module{}
	var errs []string
	var load func(path string, from *Import) (*Module, error)
	load = func(path string, from *Import) (*Module, error) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if m := loaded[abs]; m != nil {
			return m, nil
		}
		src := rootSource
		if from != nil || src == nil {
			src, err = os.ReadFile(path)
		}
		if err != nil {
			if from != nil {
				return nil, fmt.Errorf("%s: import %q: %v", from.Pos, from.Path, err)
			}
			return nil, err
		}
		display := path
		if rel, err := filepath.Rel(".", path); err == nil && !strings.HasPrefix(rel, "..") {
			display = rel
		}
		m, err := ParseModule(display, string(src))
		if err != nil {
			return nil, err
		}
		loaded[abs] = m
		b.Lines[display] = strings.Split(string(src), "\n")
		if b.Root == nil {
			b.Root = m
		}
		b.Modules = append(b.Modules, m)
		for _, d := range m.Declarations {
			imp, ok := d.(*Import)
			if !ok {
				continue
			}
			target, err := load(filepath.Join(filepath.Dir(path), imp.Path), imp)
			if err != nil {
				return nil, err
			}
			if target.Name != imp.Module {
				errs = append(errs, fmt.Sprintf("%s: import @%s from %q: that file declares @%s", imp.Pos, imp.Module, imp.Path, target.Name))
			}
		}
		return m, nil
	}
	if _, err := load(root, nil); err != nil {
		return nil, err
	}
	for _, m := range b.Modules {
		for _, d := range m.Declarations {
			switch d := d.(type) {
			case *Record:
				if prev := b.Records[d.Name]; prev != nil {
					errs = append(errs, fmt.Sprintf("%s: record @%s is already declared at %s", d.Pos, d.Name, prev.Pos))
					continue
				}
				b.Records[d.Name] = d
			case *DialectDecl:
				if prev, where := symbolAt(b, d.Name); prev {
					errs = append(errs, fmt.Sprintf("%s: @%s is already declared at %s", d.Pos, d.Name, where))
					continue
				}
				b.Declarations[d.Name] = d
			case *Host:
				if prev, where := symbolAt(b, d.Name); prev {
					errs = append(errs, fmt.Sprintf("%s: @%s is already declared at %s", d.Pos, d.Name, where))
					continue
				}
				b.Hosts[d.Name] = d
			case *Func:
				if prev, where := symbolAt(b, d.Name); prev {
					errs = append(errs, fmt.Sprintf("%s: @%s is already declared at %s", d.Pos, d.Name, where))
					continue
				}
				b.Funcs[d.Name] = d
			}
		}
	}
	if len(errs) > 0 {
		return b, fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return b, nil
}

func symbolAt(b *Bundle, name string) (bool, Pos) {
	if d := b.Declarations[name]; d != nil {
		return true, d.Pos
	}
	if f := b.Funcs[name]; f != nil {
		return true, f.Pos
	}
	if h := b.Hosts[name]; h != nil {
		return true, h.Pos
	}
	return false, Pos{}
}

// Load parses, links and checks a bundle. It returns the bundle, the checker
// diagnostics, and an error when parsing or linking failed or when the
// checker found errors.
func Load(root string, opts CheckOptions) (*Bundle, []Diag, error) {
	return LoadSource(root, nil, opts)
}

// LoadSource checks an in-memory root module at its project path. Relative
// imports and diagnostics use the normal paths. A nil source reads the root
// from disk, as Load does.
func LoadSource(root string, source []byte, opts CheckOptions) (*Bundle, []Diag, error) {
	b, err := loadBundle(root, source)
	if err != nil {
		return b, nil, err
	}
	diags := Check(b, opts)
	if HasErrors(diags) {
		n := 0
		for _, d := range diags {
			if d.Severity == "error" {
				n++
			}
		}
		return b, diags, fmt.Errorf("%d error(s) in the IR", n)
	}
	return b, diags, nil
}
