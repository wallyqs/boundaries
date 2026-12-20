package extensionir

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"go/types"
	"io/fs"
	"path"
	"strings"
)

const (
	ResultValue     = "measured-result"
	ResultPortEnv   = "BOUNDARIES_RESULT_PORTS"
	ResultPortLimit = 16 << 10
	ResultRowLimit  = 128
)

// ResultPort is derived from a checked public function in BoundariesIR.
// Only the compiler can choose the generated package. The submitted rule
// contains neither a binding to invoke nor code for the adapter.
type ResultPort struct {
	Symbol    string   `json:"symbol"`
	Source    string   `json:"source"`
	Line      int      `json:"line"`
	Signature string   `json:"signature"`
	Module    string   `json:"module"`
	Package   string   `json:"package"`
	Function  string   `json:"function"`
	Inputs    []string `json:"inputs"`
	Output    string   `json:"output"`
	Field     string   `json:"field"`
	Value     string   `json:"value"`
	Failure   string   `json:"failure"`
	Digest    string   `json:"ir_sha256"`
}

type resultProcedure struct {
	op   Primitive
	body routine
	port ResultPort
}

func (p *ProgramIndex) IndexResults(libs map[string][]*ast.File, ports []ResultPort, generated, alias string, d Dialect) []Primitive {
	if p == nil {
		return nil
	}
	p.results = nil
	if p.Info == nil || !token.IsIdentifier(alias) || alias == "_" || generated == "" {
		return nil
	}
	seen := map[string]int{}
	for _, v := range ports {
		seen[v.Symbol]++
	}
	var out []Primitive
	for _, v := range ports {
		if seen[v.Symbol] != 1 || v.Module != generated || v.Package != alias || v.Line < 1 || !fs.ValidPath(v.Source) || len(v.Digest) != 64 || v.Failure != "Error" || v.Field == "error" || v.Value == v.Failure ||
			!token.IsIdentifier(v.Symbol) || !token.IsExported(v.Symbol) || !token.IsIdentifier(v.Value) || !token.IsExported(v.Value) || !token.IsIdentifier(v.Function) || !token.IsExported(v.Function) {
			continue
		}
		var decl *ast.FuncDecl
		var module string
		matches := 0
		for name, files := range libs {
			if !strings.HasSuffix(name, "/"+path.Dir(v.Source)) {
				continue
			}
			for _, file := range files {
				if p.position(file).Filename != v.Source {
					continue
				}
				for _, item := range file.Decls {
					if fn, ok := item.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == v.Symbol {
						matches++
						decl, module = fn, name
					}
				}
			}
		}
		if matches != 1 || decl.Body == nil || p.position(decl).Line != v.Line {
			continue
		}
		api := module + "." + v.Symbol
		if _, ok := d.Calls[api]; ok || d.Grants[api] {
			continue
		}
		f := p.LookupSignature(api)
		if f == nil || !v.matches(f) {
			continue
		}
		var code bytes.Buffer
		if format.Node(&code, p.Tokens, decl) != nil {
			continue
		}
		body := v.adapter(f)
		op := Primitive{API: api, Kind: ResultValue, Signature: v.Signature, Module: module, Declaration: fmt.Sprintf("%s:%d", v.Source, v.Line), Digest: identity([]any{v, code.String(), body})}
		if p.results == nil {
			p.results = make(map[string]resultProcedure)
		}
		p.results[api] = resultProcedure{op, body, v}
		out = append(out, op)
	}
	return out
}

func (v ResultPort) matches(f *types.Func) bool {
	sig := f.Signature()
	if f.Name() != v.Symbol || CanonicalSignature(f) != v.Signature || sig.Recv() != nil || sig.TypeParams().Len() != 0 || sig.Variadic() || len(v.Inputs) == 0 || len(v.Inputs) > 8 || sig.Params().Len() != len(v.Inputs) || sig.Results().Len() != 2 || !types.Identical(sig.Results().At(1).Type(), types.Universe.Lookup("error").Type()) {
		return false
	}
	scalar := func(g types.Type, ir string) bool {
		return ir == "i64" && g == types.Typ[types.Int64] || ir == "bool" && g == types.Typ[types.Bool] || ir == "string" && g == types.Typ[types.String]
	}
	for i, k := range v.Inputs {
		g := sig.Params().At(i).Type()
		if !scalar(g, k) && !(k == "i64" && g == types.Typ[types.Int]) {
			return false
		}
	}
	return scalar(sig.Results().At(0).Type(), v.Output)
}

// Reconstruct (value, error) without discarding a nonzero value returned
// alongside an error. Evaluate the decision once. Percent signs in a
// diagnostic must never be interpreted as formatting instructions.
func (v ResultPort) adapter(f *types.Func) routine {
	s := f.Signature()
	r := routine{Name: qualified(f), Returns: []term{ref("type", s.Results().At(0).Type().String()), ref("type", "error")}}
	args := []term{ref("operation", v.Package+"."+v.Function)}
	for i := range v.Inputs {
		name := fmt.Sprintf("input%d", i)
		typ := s.Params().At(i).Type()
		r.Parameters = append(r.Parameters, ref("argument", name, ref("type", typ.String())))
		arg := ref("variable", name)
		if typ == types.Typ[types.Int] {
			arg = form("convert", ref("type", "int64"), arg)
		}
		args = append(args, arg)
	}
	result := ref("variable", "result")
	value, cause := ref("read", v.Value, result), ref("read", v.Failure, result)
	give := func(err term) term { return form("return", form("values", value, err)) }
	failure := form("invoke", ref("operation", "fmt.Errorf"), ref("constant", `"%s"`), ref("unary", "*", cause))
	r.Body = form("block", ref("assign", ":=", result, form("invoke", args...)),
		form("if", form("absent"), ref("binary", "!=", cause, form("nil")), form("block", give(failure)), form("absent")),
		give(form("nil")))
	return r
}

// The executable comparison and final caller use the same lowered body.
func (p *ProgramIndex) ResultExpression(op Primitive) (string, []string, error) {
	x, ok := p.results[op.API]
	if !ok || x.op != op {
		return "", nil, errors.New("missing checked result binding")
	}
	b := x.body
	var inputs []string
	for _, v := range b.Parameters {
		inputs = append(inputs, v.Args[0].Name)
	}
	return goTerm(form("closure", form("parameters", b.Parameters...), form("results", b.Returns...), b.Body)), inputs, nil
}

func (p *ProgramIndex) ResultBinding(r *PrimitiveRule) (Operation, error) {
	if r == nil || r.Check() != nil || r.Operation.Kind != ResultValue || p.results[r.Operation.API].op != r.Operation {
		return Operation{}, errors.New("stale result primitive")
	}
	return Operation{Kind: "pure", ReadOnly: true, Target: "result", Learned: r}, nil
}

func (p *projection) resultCall(n ast.Expr, f *types.Func, key string, op Operation, arity int) term {
	x, ok := p.results[key]
	if !ok || x.op != op.Learned.Operation || arity != len(x.port.Inputs) || !x.port.matches(f) || p.inLibrary() {
		return p.fail(n, "unchecked result conversion")
	}
	return p.linkClosed(n, key, x.body, 32+len(x.port.Inputs))
}

func (op Primitive) resultRule() (PrimitiveRule, error) {
	name, ok := strings.CutPrefix(op.API, op.Module+".")
	if !ok || !token.IsIdentifier(name) || !token.IsExported(name) || op.Grant != "" || op.Effect != "" {
		return PrimitiveRule{}, errors.New("invalid measured result")
	}
	src := fmt.Sprintf("module @primitive version \"1\" {\n  func @proceed(%%failure: optional<string>) -> bool attributes { oracle = %q } {\n    %%success := core.is_none (%%failure)\n    core.return %%success\n  }\n}\n", op.API)
	return PrimitiveRule{op, src, "no-error", []string{"call-decision", "test-optional-error", "return-value-and-error"}}, nil
}

// The projection and the inner process each canonicalize the same typed
// scalars. Retain hashes only, including the exact optional diagnostic.
func ResultSample(args []json.RawMessage, value json.RawMessage, failure *string) (PrimitiveSample, error) {
	scalar := func(raw json.RawMessage) (any, error) {
		var v any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if !json.Valid(raw) || d.Decode(&v) != nil {
			return nil, errors.New("invalid result value")
		}
		switch a := v.(type) {
		case string, bool:
			return a, nil
		case json.Number:
			return a.Int64()
		}
		return nil, errors.New("expected a non-null scalar")
	}
	var row []any
	for _, arg := range args {
		v, err := scalar(arg)
		if err != nil {
			return PrimitiveSample{}, err
		}
		row = append(row, v)
	}
	v, err := scalar(value)
	if err != nil {
		return PrimitiveSample{}, err
	}
	s := PrimitiveSample{Input: identity(row), State: identity([]any{v, failure}), Continued: failure == nil}
	if failure != nil {
		s.Diagnostic = "error"
	}
	return s, nil
}

func checkResults(evidence map[string]PrimitiveSample) error {
	var pass, fail bool
	for _, s := range evidence {
		if len(s.Input) != 64 || len(s.State) != 64 || s.Status != 0 || s.Calls != 0 || s.Continued && s.Diagnostic != "" || !s.Continued && s.Diagnostic != "error" {
			return errors.New("invalid measured result sample")
		}
		pass = pass || s.Continued
		fail = fail || !s.Continued
	}
	if !pass || !fail {
		return errors.New("need both outcomes of the error conversion")
	}
	return nil
}

// An error is represented by optional text. Permit only a test against
// nil followed by an immediate return. A newly declared error must have
// no other uses. Forwarding it is limited to the outer command boundary.
func (p *ProgramIndex) resultExit(fn *ast.FuncDecl, s *ast.AssignStmt, test *ast.IfStmt, inline bool) string {
	if test == nil || !inline && test.Init != nil || len(s.Lhs) != 2 || len(s.Rhs) != 1 || len(test.Body.List) != 1 {
		return ""
	}
	id, ok := s.Lhs[1].(*ast.Ident)
	if !ok || id.Name == "_" {
		return ""
	}
	obj, ok := p.Info.ObjectOf(id).(*types.Var)
	if !ok || obj.Pkg() == nil || obj.Pkg() != p.Package || obj.Parent() == nil || obj.Parent() == obj.Pkg().Scope() || obj.IsField() || !types.Identical(obj.Type(), types.Universe.Lookup("error").Type()) {
		return ""
	}
	cond := ast.Unparen(test.Cond)
	for {
		b, ok := cond.(*ast.BinaryExpr)
		if !ok {
			return ""
		}
		if b.Op != token.LOR {
			break
		}
		cond = ast.Unparen(b.X)
	}
	b := cond.(*ast.BinaryExpr)
	use, ok := ast.Unparen(b.X).(*ast.Ident)
	if !ok || b.Op != token.NEQ || p.Info.Uses[use] != obj || !p.Info.Types[b.Y].IsNil() {
		return ""
	}
	ret, ok := test.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return ""
	}
	forward, _ := ast.Unparen(ret.Results[0]).(*ast.Ident)
	if forward != nil && p.Info.Uses[forward] == obj {
		if cond != ast.Unparen(test.Cond) || test.Else != nil {
			return ""
		}
		// A deferred observer or closure could inspect the dynamic error type.
		// Reject any address taken of the local, even before assignment.
		for n := range ast.Preorder(fn.Body) {
			switch x := n.(type) {
			case *ast.FuncLit, *ast.DeferStmt, *ast.GoStmt:
				return ""
			case *ast.UnaryExpr:
				if x.Op == token.AND {
					if a, ok := ast.Unparen(x.X).(*ast.Ident); ok && p.Info.ObjectOf(a) == obj {
						return ""
					}
				}
			}
		}
		return "return-error"
	}
	if s.Tok != token.DEFINE || p.Info.Defs[id] != obj {
		return ""
	}
	for node := range ast.Preorder(fn.Body) {
		if name, ok := node.(*ast.Ident); ok && name != use && p.Info.Uses[name] == obj {
			return ""
		}
	}
	return "check-error"
}

// Include repeated uses within the same declaration. Their operands and
// failure paths are independent even when the entry points share a helper.
func (e *PrimitiveGap) Sites(p *ProgramIndex, op Primitive) []PrimitiveSite {
	site, ok := e.Site(p, op)
	if !ok {
		return nil
	}
	out := []PrimitiveSite{site}
	if op.Kind != ResultValue {
		return out
	}
	for node := range ast.Preorder(p.Functions[e.Procedure].Body) {
		c, ok := node.(*ast.CallExpr)
		if !ok || c.Pos() == e.at || qualified(p.target(c.Fun)) != op.API {
			continue
		}
		gap := PrimitiveGap{API: op.API, Procedure: e.Procedure, at: c.Pos(), location: p.position(c)}
		if other, ok := gap.Site(p, op); ok {
			out = append(out, other)
		}
	}
	return out
}
