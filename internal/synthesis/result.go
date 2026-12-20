package synthesis

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/token"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

// Only describe the public interface of already implemented decisions.
// Inventory must work before the first compilation, so do not read the
// generated package to learn what it is allowed to call. The type checker
// in the driver resolves the corresponding pinned Go declaration separately.
func resultPorts(m *manifest.Manifest) []extensionir.ResultPort {
	inv, target := m.Oracle.Inventory, m.Targets["go"]
	if inv == nil || inv.Contract == "" || target.Ident == "" || target.Module == "" {
		return nil
	}
	c, err := contract.Load(m.Path(inv.Contract))
	if err != nil {
		return nil
	}
	var pin struct {
		Digest string `json:"digest"`
	}
	data, err := os.ReadFile(m.Path(m.Oracle.Pin))
	if err != nil || json.Unmarshal(data, &pin) != nil || pin.Digest == "" || pin.Digest != c.Oracle.Digest {
		return nil
	}
	b, _, err := ir.Load(m.Path(m.IR.Root), ir.CheckOptions{Strict: true, KnownTargets: m.TargetNames()})
	if err != nil {
		return nil
	}
	return publicResults(c, b, target)
}

func publicResults(c *contract.Contract, b *ir.Bundle, target manifest.Target) []extensionir.ResultPort {
	ids, bindings := map[string]int{}, map[string]int{}
	for _, s := range c.Symbols {
		if s == nil {
			return nil
		}
		ids[s.ID]++
		if t := s.Targets["go"]; t != nil && t.Status == contract.Implemented {
			bindings[t.Binding]++
		}
	}
	var out []extensionir.ResultPort
	for _, s := range c.Symbols {
		t := s.Targets["go"]
		if s.Kind != "func" || !token.IsIdentifier(s.ID) || !token.IsExported(s.ID) || s.Signature == "" || !fs.ValidPath(s.Source) || !strings.HasSuffix(s.Source, ".go") || s.Line <= 0 ||
			t == nil || t.Status != contract.Implemented || !strings.HasPrefix(t.Binding, "@") || ids[s.ID] != 1 || bindings[t.Binding] != 1 {
			continue
		}
		f := b.Funcs[strings.TrimPrefix(t.Binding, "@")]
		if f == nil || !f.Public() || f.Throws || f.Oracle() != s.Source+":"+s.ID || f.Ret.Kind != ir.KindRecord || len(f.Params) == 0 || len(f.Params) > 8 {
			continue
		}
		record := b.Records[f.Ret.Name]
		if record == nil || len(record.Fields) != 2 {
			continue
		}
		goName := func(name string) string { return backend.Backends["go"].Binding(name, true) }
		port := extensionir.ResultPort{Symbol: s.ID, Source: s.Source, Line: s.Line, Signature: s.Signature, Package: target.Ident, Module: target.Module, Function: goName(f.Name)}
		for _, field := range record.Fields {
			if field.Name == "error" && field.Type.String() == "optional<string>" {
				port.Failure = goName(field.Name)
			} else if scalarResult(field.Type) {
				port.Field, port.Value, port.Output = field.Name, goName(field.Name), field.Type.String()
			}
		}
		for _, param := range f.Params {
			if scalarResult(param.Type) {
				port.Inputs = append(port.Inputs, param.Type.String())
			}
		}
		if len(port.Inputs) != len(f.Params) || port.Value == "" || port.Failure == "" {
			continue
		}
		if digest := closedResult(b, f, record); digest != "" {
			port.Digest = digest
			out = append(out, port)
		}
	}
	return out
}

func scalarResult(t *ir.Type) bool {
	return t.Kind == ir.KindString || t.Kind == ir.KindI64 || t.Kind == ir.KindBool
}

// Reject an indirect host call, a recursive cycle and a dependency that
// would be absent on Go. Bind the entire transitive body to the receipt.
func closedResult(b *ir.Bundle, f *ir.Func, r *ir.Record) string {
	active, done := map[string]bool{}, map[string]bool{}
	m := &ir.Module{Decls: []ir.Decl{r}}
	var visit func(*ir.Func) bool
	visit = func(d *ir.Func) bool {
		if d == nil || active[d.Name] || d.Throws || d.Targets() != nil && !slices.Contains(d.Targets(), "go") {
			return false
		}
		if done[d.Name] {
			return true
		}
		if len(m.Decls) > 64 {
			return false
		}
		active[d.Name] = true
		m.Decls = append(m.Decls, d)
		for _, name := range ir.Callees(d) {
			if !visit(b.Funcs[name]) {
				return false
			}
		}
		delete(active, d.Name)
		done[d.Name] = true
		return true
	}
	if !visit(f) {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(ir.FormatModule(m))))
}

// Replace even a preexisting value. No fixture rows, expected outputs,
// source text or credentials are part of this optional driver protocol.
func resultPortEnv(m *manifest.Manifest) string {
	raw, err := json.Marshal(resultPorts(m))
	if err != nil || len(raw) > extensionir.ResultPortLimit {
		return "[]"
	}
	return string(raw)
}
