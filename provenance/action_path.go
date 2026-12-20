package provenance

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/printer"
	"go/token"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/backend"
)

// The compiler seals a position-independent block when reconstructing a
// bounded path from the pin. Check the actual parser slots and statements,
// including call arguments and conditionals. An unused invocation of the
// right helper is insufficient evidence for a path.
//
// A leading scope check and shared option setup may precede the block.
// Each approved extension adds one statement. The usual host, projection,
// cleanup and decision checks apply to the entire handler.
func (h shellHandler) checkPathBody(fs *token.FileSet, site goSite, qualifier string, checks negativeChecks) error {
	r := h.pathRoute
	p := r.Runtime.Path
	pre := p.Setup + len(r.Extensions)
	if pre < 1 || pre >= len(site.body.List) {
		return fmt.Errorf("missing action or setup")
	}
	var reg struct {
		Flags, Args []struct{ Name string }
		Guard       []guardField
	}
	if err := json.Unmarshal(r.Registration, &reg); err != nil {
		return err
	}
	scope := 0
	if p.Setup == 3 {
		if len(r.Extensions) != 0 || len(r.Decisions) == 0 || r.Decisions[0].Role != "guard" || !r.Decisions[0].Throws || len(r.Runtime.Steps) == 0 || r.Runtime.Steps[0].Effect != "cli.guard" {
			return fmt.Errorf("unapproved work before option scope")
		}
		scope = 2
	}
	if _, ok := site.body.List[scope].(*ast.RangeStmt); !ok {
		return fmt.Errorf("expected leading option scope guard")
	}
	ports := slices.Collect(maps.Values(p.Ports))
	slots := map[string]string{}
	expected := map[string]string{}
	for kind, opts := range map[string][]struct{ Name string }{"flag": reg.Flags, "arg": reg.Args} {
		for i, opt := range opts {
			// Options retained solely for parsing and help have no value
			// binding in this action. The option guard below covers them.
			if !slices.Contains(ports, opt.Name) {
				continue
			}
			key := fmt.Sprintf("%s%d", kind, i)
			if site.flags[key] != opt.Name || opt.Name == "" {
				return fmt.Errorf("expected registration %q at %s", opt.Name, key)
			}
			slots[key] = opt.Name
			expected[opt.Name] = key
		}
	}
	if i := p.Invocation; i != nil {
		key := p.Ports[i.Selector.Port]
		v := "group_" + key
		if expected[key] != "" || !validEnumBinding(site.parent["enum:"+v], key, i.Selector.Default, i.Selector.Values) {
			return fmt.Errorf("group parser disagrees with projected SDK selector")
		}
		slots[v], expected[key] = key, v
		if err := h.checkInvocation(fs, site, expected, qualifier, checks); err != nil {
			return err
		}
	}
	if len(slots) != len(p.Ports) || len(expected) != len(p.Ports) {
		return fmt.Errorf("missing or ambiguous parsed argument")
	}
	if p.Sequence != nil {
		if err := h.checkOptionSequence(fs, site, expected, qualifier, checks); err != nil {
			return err
		}
	}
	if scope != 0 {
		guard := backend.Backends["go"].Binding(strings.TrimPrefix(r.Decisions[0].Function, "@"), true)
		if !pureGuardPrefix(site.body.List[:scope], qualifier+"."+guard, reg.Guard, expected) {
			return fmt.Errorf("expected direct validation on parser slots before option scope")
		}
		// Even the correct decision function is unsafe if obtaining its
		// inputs can trigger work before an inherited rejection.
		call := site.body.List[0].(*ast.AssignStmt).Rhs[0].(*ast.CallExpr)
		input := call.Args[0].(*ast.CompositeLit).Elts[0].(*ast.KeyValueExpr).Value
		checks.add("read-before-validation", h.id, fs.PositionFor(input.Pos(), false).Offset, fs.PositionFor(input.End(), false).Offset, "readBeforeCheck()")
	}
	// Check the entire unextended handler, including its deny-by-default
	// flag guard. Remove exactly the extensions that were separately
	// authorized after discovery. No additional flags may disappear.
	body := &ast.BlockStmt{List: slices.Concat(site.body.List[:p.Setup], site.body.List[pre:])}
	var pass *ast.CaseClause
	ast.Inspect(body.List[scope], func(n ast.Node) bool {
		if c, ok := n.(*ast.CaseClause); ok && len(c.List) > 0 && pass == nil {
			pass = c
		}
		return true
	})
	if pass == nil {
		return fmt.Errorf("missing action option guard")
	}
	checks.add("widen-action-flags", h.id, fs.PositionFor(pass.List[0].Pos(), false).Offset, fs.PositionFor(pass.List[0].End(), false).Offset, `"unapproved"`)
	if len(r.Extensions) > 0 {
		original := pass.List
		defer func() { pass.List = original }()
		pass.List = slices.Clone(original)
		for _, b := range r.Extensions {
			_, name, ok := strings.Cut(b.Source, ":--")
			pos := slices.IndexFunc(pass.List, func(e ast.Expr) bool { return stringLiteral(e) == name })
			if !ok || name == "" || pos < 0 {
				return fmt.Errorf("missing approved option %s", b.Source)
			}
			pass.List = slices.Delete(pass.List, pos, pos+1)
		}
	}
	sum := sha256.New()
	if err := printer.Fprint(sum, token.NewFileSet(), body); err != nil {
		return err
	}
	if fmt.Sprintf("%x", sum.Sum(nil)) != p.BodySHA {
		return fmt.Errorf("action guard, decision or host wiring differs from checked source path")
	}
	offset := func(p token.Pos) int { return fs.PositionFor(p, false).Offset }
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.IfStmt:
			checks.add("bypass-action-guard", h.id, offset(x.Cond.Pos()), offset(x.Cond.End()), "false")
		case *ast.CallExpr:
			if qualifier != "" && strings.HasPrefix(nameOf(x.Fun), qualifier+".") && len(x.Args) > 0 {
				checks.add("change-action-decision-input", h.id, offset(x.Args[0].Pos()), offset(x.Args[0].End()), "nil")
			}
		case *ast.StarExpr:
			if input := slots[nameOf(x.X)]; input != "" {
				delete(expected, input)
				checks.add("change-action-argument", h.id, offset(x.X.Pos()), offset(x.X.End()), "otherArgument")
			}
		}
		return true
	})
	if len(expected) > 0 {
		return fmt.Errorf("disconnected parser inputs %v", slices.Sorted(maps.Keys(expected)))
	}
	return nil
}

type guardField struct{ Field, Option string }

// A checked offline action can inherit an earlier rejection. Verify the
// entire two-statement prefix independently of the compiler digest. In
// particular, reject a read or helper hidden inside a field initializer.
func pureGuardPrefix(list []ast.Stmt, fn string, fields []guardField, slots map[string]string) bool {
	if len(list) != 2 {
		return false
	}
	set, ok := list[0].(*ast.AssignStmt)
	if !ok || set.Tok != token.DEFINE || len(set.Lhs) != 2 || nameOf(set.Lhs[0]) != "_" || nameOf(set.Lhs[1]) != "err" || len(set.Rhs) != 1 {
		return false
	}
	call, ok := set.Rhs[0].(*ast.CallExpr)
	if !ok || nameOf(call.Fun) != fn || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return false
	}
	record, ok := call.Args[0].(*ast.CompositeLit)
	if !ok || nameOf(record.Type) != fn+"Receiver" || len(record.Elts) == 0 || len(record.Elts) != len(fields) {
		return false
	}
	for i, arg := range record.Elts {
		field, ok := arg.(*ast.KeyValueExpr)
		if !ok {
			return false
		}
		key, ok := field.Key.(*ast.Ident)
		if !ok || fields[i].Field == "" || key.Name != backend.Backends["go"].Binding(fields[i].Field, true) {
			return false
		}
		ref, ok := field.Value.(*ast.StarExpr)
		if !ok {
			return false
		}
		input, ok := ref.X.(*ast.Ident)
		if !ok || slots[fields[i].Option] != input.Name {
			return false
		}
	}
	check, ok := list[1].(*ast.IfStmt)
	if !ok || check.Init != nil || check.Else != nil || len(check.Body.List) != 1 {
		return false
	}
	condition, ok := check.Cond.(*ast.BinaryExpr)
	if !ok || condition.Op != token.NEQ || nameOf(condition.X) != "err" || nameOf(condition.Y) != "nil" {
		return false
	}
	ret, ok := check.Body.List[0].(*ast.ReturnStmt)
	return ok && len(ret.Results) == 1 && nameOf(ret.Results[0]) == "err"
}
