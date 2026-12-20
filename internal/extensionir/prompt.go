package extensionir

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

// ExplicitInput identifies a prompt that cannot run in the verified scope.
// The site is retained for the inventory and never becomes a host grant.
type ExplicitInput struct {
	Condition Predicate `json:"condition"`
	Prompt    Site      `json:"prompt"`
	Digest    string    `json:"excluded_sha256"`
}

// RefusesPrompt lets the discovery and link steps distinguish an excluded
// typed site from an operation they would actually have to authorize.
func (a Assessment) RefusesPrompt(root, file string, site Site) bool {
	if a.Proof == nil || !a.Proof.LocalOutput() || len(a.Proof.Procedures) == 0 || a.Proof.Procedures[0] != root || site.API == "" || site.Type == "" || site.Line <= 0 || len(site.MethodValues) != 0 {
		return false
	}
	for _, u := range a.Proof.Uses {
		if u.Operation == site.API {
			return false
		}
	}
	for _, v := range a.Proof.Explicit {
		if v.Condition.File == file && v.Prompt.Line == site.Line && v.Prompt.API == site.API && v.Prompt.Type == site.Type && v.Prompt.Name == site.Name && len(v.Digest) == 64 && slices.Contains(a.Proof.Decisions, v.Condition) {
			return true
		}
	}
	return false
}

// A prompt is recognizable only as a direct, ungranted call taking the
// address of the exact parser destination. A different field, alias,
// callback, method value or a second prompt cannot establish this scope.
func (p *projection) omittedPrompt(body *ast.BlockStmt, field *ast.SelectorExpr) (Site, bool) {
	var site Site
	for n := range ast.Preorder(body) {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			continue
		}
		f := p.target(call.Fun)
		if f == nil {
			continue
		}
		api := qualified(f)
		slot := p.env.PromptArgument[api]
		if slot == 0 {
			continue
		}
		sig := f.Signature()
		if slot < 1 || slot > len(call.Args) || site.API != "" || f.Pkg() == nil || f.Pkg() == p.Package || sig.Recv() != nil || sig.Results().Len() != 1 || !types.Identical(sig.Results().At(0).Type(), types.Universe.Lookup("error").Type()) || p.env.Grants[api] || p.env.Calls[api].Kind != "" {
			return Site{}, false
		}
		ptr, ok := ast.Unparen(call.Args[slot-1]).(*ast.UnaryExpr)
		if !ok || ptr.Op != token.AND {
			return Site{}, false
		}
		x, ok := ast.Unparen(ptr.X).(*ast.SelectorExpr)
		if !ok || p.Info.Selections[x] == nil || len(p.Info.Selections[x].Index()) != 1 || p.Info.Uses[x.Sel] != p.Info.Uses[field.Sel] {
			return Site{}, false
		}
		recv, ok := ast.Unparen(x.X).(*ast.Ident)
		if !ok || p.Info.Uses[recv] != p.receiver {
			return Site{}, false
		}
		site = Site{API: api, Type: types.TypeString(sig, func(pkg *types.Package) string { return pkg.Name() }), Name: f.Name(), Line: p.position(call).Line}
	}
	return site, site.API != ""
}

func (p *projection) promptBranch(fn *ast.FuncDecl, s *ast.IfStmt, rest []ast.Stmt) (ExplicitInput, *ast.SelectorExpr) {
	var none ExplicitInput
	cond, field := BranchExpression(p.Tokens, fn, s)
	if field == nil || s.Else != nil || cond.Type != "string" || cond.Value != "" || len(s.Body.List) == 0 || p.Info.Selections[field] == nil {
		return none, nil
	}
	if len(p.code.records) == 0 || p.inputs[p.code.records[0].Name+"."+cond.Field].Type != "string" || !slices.ContainsFunc(p.env.Parser, func(b ParserBinding) bool {
		return b.Positional && b.Parser == "StringVar" && b.Field == cond.Field && b.Type == "string" && b.Default == "" && b.Missing == ""
	}) {
		return none, nil
	}
	excluded := s.Body
	switch cond.Compare {
	case "==":
	case "!=":
		if _, ok := s.Body.List[len(s.Body.List)-1].(*ast.ReturnStmt); !ok || len(rest) == 0 {
			return none, nil
		}
		excluded = &ast.BlockStmt{List: rest}
	default:
		return none, nil
	}
	site, ok := p.omittedPrompt(excluded, field)
	if !ok {
		return none, nil
	}
	return ExplicitInput{Condition: cond, Prompt: site, Digest: hashNode(excluded)}, field
}

// Retain the original tests as measured decisions. Missing arguments
// refuse locally. Only the complementary path can reach the original
// computation. Never install this narrowing on a network or file action.
func (p *projection) explicitAction(fn *ast.FuncDecl) term {
	if p.receiver == nil || p.inLibrary() || p.env.Decision == nil || !validSymbol(p.env.Stop) || !validSymbol(p.env.Catch) {
		return p.fail(fn, "missing input refusal boundary")
	}
	// Only direct field accesses can use the receiver. Passing its
	// address through an alias could change a supposedly fixed input.
	receivers := map[*ast.Ident]bool{}
	for n := range ast.Preorder(fn.Body) {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && p.Info.Selections[x] != nil && p.Info.Selections[x].Kind() == types.FieldVal {
				receivers[id] = true
			}
		case *ast.Ident:
			if p.Info.Uses[x] == p.receiver && !receivers[x] {
				return p.fail(x, "escaping scoped receiver")
			}
		case *ast.LabeledStmt:
			return p.fail(x, "label in scoped action")
		case *ast.BranchStmt:
			if x.Tok == token.GOTO {
				return p.fail(x, "jump in scoped action")
			}
		}
	}
	var guards, result []term
	list := fn.Body.List
	for i, stmt := range list {
		if p.err != nil {
			return term{}
		}
		if s, ok := stmt.(*ast.IfStmt); ok {
			if v, x := p.promptBranch(fn, s, list[i+1:]); x != nil {
				test := p.measure(s, v.Condition, x)
				if test.Op != "decision" || len(p.code.explicit) >= 8 || slices.ContainsFunc(p.code.explicit, func(prev ExplicitInput) bool { return prev.Condition.Field == v.Condition.Field }) {
					return p.fail(s, "ambiguous explicit input")
				}
				p.code.explicit = append(p.code.explicit, v)
				p.code.catch = p.env.Catch
				stop := form("discard", form("invoke", ref("operation", p.env.Stop)))
				// Inputs are immutable (checked by verifyScopes). Evaluate
				// every original guard before any output or SDK call, even
				// when the oracle could return early on malformed inputs.
				if v.Condition.Compare == "!=" {
					// Keep the measured decision itself as the condition.
					// The successful branch owns the preceding computation
					// and the original returning block, in their source order.
					accepted := form("block", append(result, p.statement(s.Body))...)
					result = []term{form("if", form("absent"), test, accepted, form("absent")), stop, form("return", form("values", form("nil")))}
					break
				}
				guards = append(guards, form("if", form("absent"), test, form("block", stop), form("absent")))
				continue
			}
		}
		result = append(result, p.statement(stmt))
	}
	if len(p.code.explicit) == 0 {
		return p.fail(fn, "no verified prompt exclusions")
	}
	return form("block", append(guards, result...)...)
}
