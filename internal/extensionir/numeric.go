package extensionir

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"runtime"
	"strings"
)

// Binary64 is a value procedure, not permission to call an arbitrary
// function in a dependency. Only the reference probe calls the original.
// The executable is linked from the checked, closed body in this index.
const Binary64 = "binary64"

type numericProcedure struct {
	op   Primitive
	body routine
	cost int
}

func binary64Signature(f *types.Func) bool {
	if f == nil || f.Pkg() == nil || f.Pkg().Path() != "math" || !f.Exported() {
		return false
	}
	s := f.Signature()
	return s.Recv() == nil && s.TypeParams().Len() == 0 && !s.Variadic() && s.Params().Len() == 1 && s.Results().Len() == 1 && s.Params().At(0).Type() == types.Typ[types.Float64] && s.Results().At(0).Type() == types.Typ[types.Float64]
}

// IndexNumeric resolves public, previously unbound scalar calls against
// the standard library selected by the same Go build. Do not copy a
// package, its initializers, mutable state or unverified instructions.
func (p *ProgramIndex) IndexNumeric(files []*ast.File, imp types.Importer, env Dialect) []Primitive {
	if p == nil {
		return nil
	}
	p.numeric = nil
	if p.Info == nil || len(files) == 0 || imp == nil {
		return nil
	}
	roots := map[string]*types.Func{}
	for _, obj := range p.Info.Uses {
		f, ok := obj.(*types.Func)
		if ok && binary64Signature(f) && !env.Grants[qualified(f)] && env.Calls[qualified(f)].Kind == "" {
			roots[qualified(f)] = f
		}
	}
	if len(roots) == 0 {
		return nil
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}, Types: map[ast.Expr]types.TypeAndValue{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	cfg := types.Config{Importer: imp}
	pkg, err := cfg.Check("math", p.Tokens, files, info)
	if err != nil {
		return nil
	}
	lib := NewIndex(p.Tokens, files, pkg, info)
	var out []Primitive
	for key, f := range roots {
		decl := lib.Functions[f.Name()]
		if decl == nil {
			continue
		}
		actual, ok := info.Defs[decl.Name].(*types.Func)
		if !ok || !types.Identical(f.Type(), actual.Type()) || !binary64Signature(actual) {
			continue
		}
		op, ok := lib.numericBody(decl, actual)
		if !ok {
			continue
		}
		if p.numeric == nil {
			p.numeric = map[string]numericProcedure{}
		}
		p.numeric[key] = op
		out = append(out, op.op)
	}
	return out
}

// The numeric language is deliberately smaller than full projection.
// There are no indirect calls, package variables, external data, memory
// operations, loops or recursion. The two bit views are the only leaves.
func (p *ProgramIndex) numericBody(decl *ast.FuncDecl, f *types.Func) (numericProcedure, bool) {
	var zero numericProcedure
	if decl.Body == nil || f.Signature().Results().At(0).Name() != "" {
		return zero, false
	}
	nodes := 0
	for n := range ast.Preorder(decl.Body) {
		nodes++
		if nodes > 512 {
			return zero, false
		}
		switch t := n.(type) {
		case *ast.BlockStmt, *ast.IfStmt, *ast.ReturnStmt, *ast.ParenExpr, *ast.DeclStmt, *ast.ValueSpec, *ast.BasicLit:
		case *ast.GenDecl:
			if t.Tok != token.CONST {
				return zero, false
			}
		case *ast.AssignStmt:
			if t.Tok == token.QUO_ASSIGN || len(t.Lhs) != 1 || len(t.Rhs) != 1 {
				return zero, false
			}
			if _, ok := t.Lhs[0].(*ast.Ident); !ok {
				return zero, false
			}
		case *ast.Ident:
			switch o := p.Info.ObjectOf(t).(type) {
			case *types.Const, *types.TypeName:
			case *types.Func:
				if !bitView(o) {
					return zero, false
				}
			case *types.Var:
				if o.Pkg() == nil || o.Parent() == o.Pkg().Scope() || o.IsField() {
					return zero, false
				}
			default:
				return zero, false
			}
		case *ast.UnaryExpr:
			if t.Op != token.NOT && t.Op != token.SUB && t.Op != token.ADD {
				return zero, false
			}
		case *ast.BinaryExpr:
			switch t.Op {
			case token.SHL, token.SHR:
				if p.Info.Types[t.Y].Value == nil && !unsigned(p.Info.TypeOf(t.Y)) {
					return zero, false
				}
			case token.QUO, token.REM:
				return zero, false
			}
		case *ast.CallExpr:
			if len(t.Args) != 1 || t.Ellipsis.IsValid() {
				return zero, false
			}
			if p.Info.Types[t.Fun].IsType() {
				if !unsigned(p.Info.TypeOf(t)) || !unsigned(p.Info.TypeOf(t.Args[0])) {
					return zero, false
				}
			} else if !bitView(p.target(t.Fun)) {
				return zero, false
			}
		default:
			return zero, false
		}
	}
	// Lower through the regular statement and expression checker, with
	// only closed bit-preserving casts and no command environment.
	d := Dialect{Calls: map[string]Operation{}}
	for _, key := range []string{"math.Float64bits", "math.Float64frombits"} {
		d.Calls[key] = Operation{Kind: "pure", Target: key, ReadOnly: true}
	}
	key := qualified(f)
	v := projection{ProgramIndex: p, env: d, fn: f.Name(), vars: map[types.Object]string{}, numericOnly: true}
	r := routine{Name: key, Parameters: v.parameters(decl, f.Signature().Params()), Returns: []term{ref("type", "float64")}}
	r.Body = v.statement(decl.Body)
	if v.err != nil || len(v.code.body) > 0 || len(v.code.records) > 0 || v.code.cost > 256 {
		return zero, false
	}
	pos := p.position(decl)
	op := Primitive{API: key, Signature: CanonicalSignature(f), Module: "math", Declaration: fmt.Sprintf("%s:%d", pos.Filename, pos.Line), Kind: Binary64, Digest: identity([]any{runtime.Version(), runtime.GOARCH, hashNode(decl), r})}
	return numericProcedure{op, r, v.code.cost}, true
}

func unsigned(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Info()&types.IsUnsigned != 0
}

func bitView(f *types.Func) bool {
	if f == nil || f.Pkg() == nil || f.Pkg().Path() != "math" {
		return false
	}
	sig := f.Signature()
	if sig.Recv() != nil || sig.Params().Len() != 1 || sig.Results().Len() != 1 {
		return false
	}
	from, to := sig.Params().At(0).Type(), sig.Results().At(0).Type()
	return f.Name() == "Float64bits" && from == types.Typ[types.Float64] && to == types.Typ[types.Uint64] ||
		f.Name() == "Float64frombits" && from == types.Typ[types.Uint64] && to == types.Typ[types.Float64]
}

func (p *ProgramIndex) NumericExpression(op Primitive) (string, error) {
	x, ok := p.numeric[op.API]
	if !ok || x.op != op {
		return "", errors.New("unknown or stale numeric body")
	}
	b := x.body
	return goTerm(form("closure", form("parameters", b.Parameters...), form("results", b.Returns...), b.Body)), nil
}

// NumericBinding checks the public entry, then links only the typed
// instructions derived from the current source. A stored rule cannot
// supply a program or name a target to be called by the generated CLI.
func (p *ProgramIndex) NumericBinding(r *PrimitiveRule) (Operation, error) {
	if r == nil || r.Check() != nil || r.Operation.Kind != Binary64 || p.numeric[r.Operation.API].op != r.Operation {
		return Operation{}, errors.New("unknown numeric binding")
	}
	return Operation{Kind: "pure", ReadOnly: true, Target: "scalar", Learned: r}, nil
}

func (p *projection) numericCall(n ast.Expr, f *types.Func, key string, op Operation, arity int) term {
	x, ok := p.numeric[key]
	if !ok || arity != 1 || !binary64Signature(f) || op.Learned.Operation != x.op || p.inLibrary() {
		return p.fail(n, "unverified numeric call")
	}
	return p.linkClosed(n, key, x.body, x.cost)
}

func (p *projection) linkClosed(n ast.Expr, key string, body routine, cost int) term {
	if id := p.calls[key]; id != 0 {
		return ref("routine", fmt.Sprint(id))
	}
	if len(p.code.body) >= 64 || p.code.cost+cost > 8192 {
		return p.fail(n, "closed projection exceeds bound")
	}
	p.code.cost += cost
	p.code.body = append(p.code.body, body)
	id := len(p.code.body)
	p.calls[key] = id
	return ref("routine", fmt.Sprint(id))
}

func (p Primitive) numericRule() (PrimitiveRule, error) {
	name, ok := strings.CutPrefix(p.API, "math.")
	if p.Module != "math" || !ok || !token.IsIdentifier(name) || !ast.IsExported(name) || p.Grant != "" || p.Effect != "" {
		return PrimitiveRule{}, errors.New("invalid numeric declaration")
	}
	// Compare bit patterns so negative zero, infinities and NaN payloads
	// cannot disappear in JSON or a language's floating-point equality.
	src := fmt.Sprintf("module @primitive version \"1\" {\n  func @proceed(%%reference: bytes, %%generated: bytes) -> bool attributes { oracle = %q } {\n    %%equal := core.eq (%%reference, %%generated)\n    core.return %%equal\n  }\n}\n", p.API)
	return PrimitiveRule{p, src, "same-bits", []string{"read-value", "evaluate-closed-body", "compare-bits"}}, nil
}

// NumericChallenges covers both signs at every binary64 exponent.
const NumericChallenges = 2 << 11

// NumericInputs are raw binary64 encodings. Keep both zeros, the
// smallest subnormals, neighbors of a tie and non-finite values.
func NumericInputs() []string {
	return []string{
		"0000000000000000", "8000000000000000", "0000000000000001", "8000000000000001",
		"3fdfffffffffffff", "3fe0000000000000", "3fe0000000000001", "bfe0000000000000",
		"3ff8000000000000", "c004000000000000", "432fffffffffffff", "4330000000000000",
		"7fefffffffffffff", "7ff0000000000000", "fff0000000000000", "7ff800000000002a",
	}
}

func checkNumeric(evidence map[string]PrimitiveSample) error {
	inputs := NumericInputs()
	if len(evidence) != len(inputs) {
		return errors.New("incomplete numeric comparison")
	}
	for _, in := range inputs {
		s, ok := evidence[in]
		if !ok || len(s.State) != 16 || strings.Trim(s.State, "0123456789abcdef") != "" || s.Status != 0 || !s.Continued || s.Calls != 0 || s.Diagnostic != "" {
			return errors.New("invalid or effectful numeric result")
		}
	}
	return nil
}
