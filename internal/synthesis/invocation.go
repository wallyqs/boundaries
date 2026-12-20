package synthesis

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"slices"
	"strings"
)

// Invocation describes a direct SDK call with a typed options record.
// Argument order, field destinations and option presence are pinned data.
// No host code, shell syntax or executable expression is accepted here.
type Invocation struct {
	Package    string        `json:"package"`
	Arguments  []string      `json:"arguments"`
	Types      []string      `json:"types"`
	Record     string        `json:"record"`
	Fields     []RecordField `json:"fields"`
	LabelPorts []string      `json:"label_ports,omitempty"`
	Selector   GroupEnum     `json:"selector"`
}

type RecordField struct {
	Field      string `json:"field"`
	Port       string `json:"port,omitempty"`
	Conversion string `json:"conversion,omitempty"`
	Explicit   bool   `json:"explicit,omitempty"`
}

type GroupEnum struct {
	Port    string   `json:"port"`
	Default string   `json:"default"`
	Values  []string `json:"values"`
}

// Match the positional parameter types of the indexed Go call, including
// pointers and slices. A method with a similar name or a different SDK
// signature cannot consume a projection constructed for this call.
func (i *Invocation) accepts(signature string) bool {
	if len(signature) > 2048 {
		return false
	}
	e, err := parser.ParseExpr(signature)
	if err != nil {
		return false
	}
	fn, ok := e.(*ast.FuncType)
	if !ok || fn.Params.NumFields() != len(i.Types) || fn.Results.NumFields() != 1 {
		return false
	}
	out, ok := fn.Results.List[0].Type.(*ast.Ident)
	if !ok || out.Name != "error" {
		return false
	}
	pos := 0
	for _, f := range fn.Params.List {
		var b bytes.Buffer
		if err := format.Node(&b, token.NewFileSet(), f.Type); err != nil {
			return false
		}
		for range max(1, len(f.Names)) {
			if i.Types[pos] != b.String() {
				return false
			}
			pos++
		}
	}
	return true
}

func exported(s string) bool {
	return len(s) <= 96 && token.IsIdentifier(s) && ast.IsExported(s)
}

func (p *ActionPath) checkInvocation() error {
	i := p.Invocation
	if i == nil {
		return nil
	}
	api := i.Package + "." + p.Operation
	if !exported(p.Operation) || !exported(i.Record) || i.Package == "" || len(i.Package) > 192 || strings.ContainsAny(i.Package, " \t\n\r\x00") ||
		!slices.ContainsFunc(p.Access, func(a PathAccess) bool { return a.API == api && a.Call == p.Operation }) {
		return fmt.Errorf("missing SDK function or record evidence")
	}
	if len(i.Arguments) == 0 || len(i.Arguments) > 12 || len(i.Arguments) != len(i.Types) || len(i.Fields) == 0 || len(i.Fields) > 32 || len(i.LabelPorts) > 4 {
		return fmt.Errorf("incomplete or oversized SDK argument record")
	}
	record := false
	for j, arg := range i.Arguments {
		if !token.IsIdentifier(arg) || len(arg) > 48 || slices.Contains(i.Arguments[:j], arg) || len(i.Types[j]) > 96 || i.Types[j] == "" {
			return fmt.Errorf("invalid or ambiguous SDK argument %d", j)
		}
		if arg == "record" {
			record = i.Types[j] == i.Record || strings.HasSuffix(i.Types[j], "."+i.Record)
		}
	}
	s := i.Selector
	if !record || p.Ports[s.Port] == "" || !token.IsIdentifier(p.Ports[s.Port]) || len(s.Values) < 2 || len(s.Values) > 16 || !slices.Contains(s.Values, s.Default) {
		return fmt.Errorf("missing record or shared selector")
	}
	for j, v := range s.Values {
		if len(v) > 48 || v == "" || strings.ContainsAny(v, "\n\r\x00") || slices.Contains(s.Values[:j], v) {
			return fmt.Errorf("invalid shared selector value")
		}
	}
	used := map[string]bool{s.Port: true}
	for _, key := range i.LabelPorts {
		if key == s.Port || p.Ports[key] == "" {
			return fmt.Errorf("invalid record label port %q", key)
		}
		used[key] = true
	}
	seen := map[string]bool{}
	for _, f := range i.Fields {
		if !exported(f.Field) || seen[f.Field] {
			return fmt.Errorf("invalid SDK field %q", f.Field)
		}
		seen[f.Field] = true
		if f.Port == "" && f.Conversion == "empty_map" && !f.Explicit {
			continue
		}
		if p.Ports[f.Port] == "" || f.Port == s.Port || f.Conversion != "" && (!token.IsIdentifier(f.Conversion) || len(f.Conversion) > 48) {
			return fmt.Errorf("unbound SDK field %s", f.Field)
		}
		used[f.Port] = true
	}
	if len(used) != len(p.Ports) {
		return fmt.Errorf("unused SDK input")
	}
	return nil
}
