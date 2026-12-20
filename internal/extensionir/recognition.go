package extensionir

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
)

// Recognizer describes a pattern common to multiple source methods. Only
// literal arguments and callback values at typed sites can become capture
// slots. Other expressions (including selectors for parser fields, error
// paths, guards, helpers, cleanup and receiver choices) stay fixed.
type Recognizer struct {
	Version int          `json:"version"`
	Block   string       `json:"block_sha256"`
	Calls   []Invocation `json:"calls"`
}

type Invocation struct {
	API       string    `json:"api"`
	Signature string    `json:"signature"`
	Step      int       `json:"step"`
	Arguments []Operand `json:"arguments,omitempty"`
}

type Operand struct {
	Form  string `json:"form"`
	Index int    `json:"capture,omitempty"`
	Fixed string `json:"fixed_sha256,omitempty"`
}

// Values are never synthesized by a model. Capture refers to a proven
// source position. The lowering still needs an implementation and a
// measurement for every reachable branch, including method values.
type Capture struct {
	Slot     int    `json:"slot"`
	Step     int    `json:"step"`
	Argument int    `json:"argument"`
	SHA      string `json:"sha256"`
}

type Match struct {
	Rule     string    `json:"rule_sha256"`
	Witness  string    `json:"witness_sha256"`
	Captures []Capture `json:"captures,omitempty"`
}

func (r Recognizer) ID() string { b, _ := json.Marshal(r); return sum(b) }

// Template returns a candidate structure with its potential captures.
// Compute this from the AST, since dropping the source between two
// indexed call sites would silently discard assignments or branches.
func (w *Witness) template(fn *ast.FuncDecl, sites map[*ast.CallExpr]int) string {
	type old struct {
		call  *ast.CallExpr
		index int
		value ast.Expr
	}
	var replaced []old
	for call, id := range sites {
		spec := w.Sites[id-1]
		for i, x := range call.Args {
			if capturable(x, spec, i) {
				replaced = append(replaced, old{call, i, x})
				// A marker not representable as a source identifier. Include site
				// and argument numbers so that moving two holes changes the shape.
				call.Args[i] = ast.NewIdent(fmt.Sprintf("«slot-%d-%d»", id, i))
			}
		}
	}
	digest := hashNode(fn.Body)
	for _, item := range replaced {
		item.call.Args[item.index] = item.value
	}
	return digest
}

func capturable(x ast.Expr, s Site, position int) bool {
	switch v := x.(type) {
	case *ast.BasicLit:
		return v.Kind == token.STRING || v.Kind == token.INT
	case *ast.SelectorExpr:
		// Go names a callback type just like any other named parameter.
		// Only selectors on local values may be considered, and only after
		// independent resolution as a method value by the type checker.
		_, ok := v.X.(*ast.Ident)
		return ok && slices.Contains(s.MethodValues, position+1)
	}
	return false
}

func compatibleArgument(sig string, count int) bool {
	if len(sig) > 2048 {
		return false
	}
	t, err := parser.ParseExpr(sig)
	f, ok := t.(*ast.FuncType)
	if err != nil || !ok {
		return false
	}
	n := f.Params.NumFields()
	if n > 0 {
		if _, variadic := f.Params.List[len(f.Params.List)-1].Type.(*ast.Ellipsis); variadic {
			return count >= n-1
		}
	}
	return count == n
}

// Infer aligns inspected source methods. The language has no wildcard for
// guards, effect sequences, cleanup, values computed at runtime, or type.
// An optional parameter is generalized only on a witnessed difference.
func Infer(ws ...*Witness) (Recognizer, error) {
	var zero Recognizer
	if len(ws) == 0 || len(ws) > 128 {
		return zero, errors.New("need one to 128 witnesses")
	}
	first := ws[0]
	if first == nil || first.Template == "" || len(first.Sites) == 0 {
		return zero, errors.New("missing typed source template")
	}
	r := Recognizer{Version: 1, Block: first.Template}
	for _, w := range ws {
		if w == nil || w.Template != r.Block || len(w.Steps) != len(first.Steps) || len(w.Sites) != len(first.Sites) {
			return zero, errors.New("different source preconditions or effects")
		}
	}
	slots := map[string]int{}
	for i, step := range first.Steps {
		if step.Site == 0 {
			continue
		}
		if step.Site < 1 || step.Site > len(first.Sites) {
			return zero, errors.New("unknown source site")
		}
		site := first.Sites[step.Site-1]
		if site.API == "" || !compatibleArgument(site.Type, len(step.Args)) || len(step.Forms) != len(step.Args) {
			return zero, errors.New("argument count disagrees with typed signature")
		}
		use := Invocation{API: site.API, Signature: site.Type, Step: i + 1}
		for _, w := range ws {
			x := w.Steps[i]
			if x.Site != step.Site || x.Kind != "call" || len(x.Args) != len(step.Args) || !slices.Equal(x.Forms, step.Forms) || !slices.Equal(step.Branches, x.Branches) {
				return zero, errors.New("changed argument forms or control flow")
			}
			u := w.Sites[x.Site-1]
			if u.API != site.API || u.Type != site.Type || u.Name != site.Name || !slices.Equal(u.MethodValues, site.MethodValues) {
				return zero, errors.New("changed typed operation")
			}
		}
		for j, hash := range step.Args {
			arg := Operand{Form: step.Forms[j], Fixed: hash}
			var column []string
			for _, w := range ws {
				column = append(column, w.Steps[i].Args[j])
			}
			if slices.ContainsFunc(column, func(s string) bool { return s != hash }) {
				if !slices.Contains([]string{"literal.STRING", "literal.INT"}, arg.Form) && !(arg.Form == "field" && slices.Contains(site.MethodValues, j+1)) {
					return zero, errors.New("difference is not a checked slot")
				}
				raw, _ := json.Marshal(column)
				key := arg.Form + ":" + string(raw)
				if slots[key] == 0 {
					slots[key] = len(slots) + 1
				}
				arg.Index, arg.Fixed = slots[key], ""
			}
			use.Arguments = append(use.Arguments, arg)
		}
		r.Calls = append(r.Calls, use)
	}
	if len(r.Calls) != len(first.Sites) {
		return zero, errors.New("unaccounted source site")
	}
	return r, nil
}

func (r Recognizer) Match(w *Witness) (Match, error) {
	var zero Match
	expected, err := Infer(w)
	if err != nil {
		return zero, err
	}
	if r.Version != 1 || r.Block != expected.Block || len(r.Calls) != len(expected.Calls) {
		return zero, errors.New("unmatched rule")
	}
	bound := Match{Rule: r.ID(), Witness: w.Digest()}
	slots := map[int]string{}
	for i, p := range r.Calls {
		e := expected.Calls[i]
		if p.API != e.API || p.Signature != e.Signature || p.Step != e.Step || len(p.Arguments) != len(e.Arguments) {
			return zero, errors.New("mismatched call order or signature")
		}
		site := w.Sites[w.Steps[e.Step-1].Site-1]
		for j, a := range p.Arguments {
			got := e.Arguments[j]
			if a == got {
				continue
			}
			if a.Index <= 0 || a.Index > len(slots)+1 || a.Form != got.Form || a.Fixed != "" ||
				(!slices.Contains([]string{"literal.STRING", "literal.INT"}, a.Form) && !(a.Form == "field" && slices.Contains(site.MethodValues, j+1))) {
				return zero, errors.New("unsupported or mismatched source argument")
			}
			if prior := slots[a.Index]; prior != "" && prior != got.Fixed {
				return zero, errors.New("inconsistent repeated argument")
			}
			slots[a.Index] = got.Fixed
			bound.Captures = append(bound.Captures, Capture{a.Index, p.Step, j + 1, got.Fixed})
		}
	}
	return bound, nil
}
