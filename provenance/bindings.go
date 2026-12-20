package provenance

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/ownership"
)

// ShellPlan is derived afresh from the oracle and IR. Neither the registry
// of generated comments nor the ownership ledger is a source of truth.
type ShellPlan struct {
	spec     *manifest.GoShell
	module   string
	handlers []shellHandler
}

type shellHandler struct {
	pathRoute   *synthesis.Route
	flowRoute   *synthesis.Route
	id, command string
	aliases     []string
	binding     ownership.Binding
	selector    string
	liveMethod  string
	projection  *synthesis.Projection
	rows        *synthesis.RowRead
	flag        int
}

func (h shellHandler) fail(line int, detail string, args ...any) error {
	ref := h.binding.Oracle[0]
	return fmt.Errorf("%s %s:%d (oracle %s at line %d): %s", h.id, h.binding.Generated, line, ref.Ref(), ref.Line, fmt.Sprintf(detail, args...))
}

func atom(s string) bool {
	return s != "" && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n\u2028\u2029")
}

// Verify the checkout, then independently recover registrations and
// declarations. A saved interface inventory is a planning aid only.
func sourceSnapshot(ctx context.Context, m *manifest.Manifest, digest string) (*synthesis.Inventory, map[string][]string, error) {
	root := m.Path(m.Oracle.Path)
	got, _, err := oracle.Digest(root)
	if err != nil {
		return nil, nil, err
	}
	if got != digest {
		return nil, nil, fmt.Errorf("shell source does not match the pinned oracle")
	}
	files := map[string][]string{}
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() && p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor") {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		name, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(name)] = strings.Split(string(body), "\n")
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	inv, err := synthesis.Inspect(ctx, digest, files)
	return inv, files, err
}

// A measured symbol can reference a whole function or a named decision
// inside that function. Preserve its exact contract position in the ledger.
func declaration(files map[string][]string, s *contract.Symbol) (ownership.Origin, error) {
	origin := ownership.Origin{Source: s.Source, Line: s.Line, Symbol: s.ID}
	fail := func() (ownership.Origin, error) {
		return origin, fmt.Errorf("missing or ambiguous oracle declaration for %s at %s:%d", s.ID, s.Source, s.Line)
	}
	if !atom(s.ID) || !atom(s.Source) || s.Source == "." || !fs.ValidPath(s.Source) || strings.ContainsAny(s.Source, "\\:") || s.Line < 1 || s.Line > len(files[s.Source]) {
		return fail()
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, s.Source, strings.Join(files[s.Source], "\n"), parser.SkipObjectResolution)
	if err != nil {
		return origin, err
	}
	matches := 0
	for _, node := range f.Decls {
		fn, ok := node.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		name := fn.Name.Name
		if fn.Recv != nil && len(fn.Recv.List) == 1 {
			t := fn.Recv.List[0].Type
			if star, ok := t.(*ast.StarExpr); ok {
				t = star.X
			}
			id, ok := t.(*ast.Ident)
			if !ok {
				continue
			}
			name = id.Name + "." + name
		}
		if s.ID != name && !strings.HasPrefix(s.ID, name+".") {
			continue
		}
		start, end := fset.PositionFor(fn.Pos(), false).Line, fset.PositionFor(fn.End(), false).Line
		if s.Line < start || s.Line > end || s.ID == name && start != s.Line {
			return fail()
		}
		matches++
	}
	if matches != 1 {
		return fail()
	}
	return origin, nil
}

func ResolveShell(ctx context.Context, m *manifest.Manifest, b *ir.Bundle, program *synthesis.Catalog) (*ShellPlan, error) {
	spec := m.GoShell()
	if spec == nil {
		return nil, nil
	}
	if program.Target != "go" || program.Surface != "cli" || program.Application == nil {
		return nil, fmt.Errorf("shell provenance needs a Go command application")
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin == nil || pin.Digest != program.Digest {
		return nil, fmt.Errorf("shell bindings have no matching oracle pin")
	}
	if err := program.Validate(pin.Digest); err != nil {
		return nil, err
	}
	inv, files, err := sourceSnapshot(ctx, m, pin.Digest)
	if err != nil {
		return nil, err
	}
	symbols := map[string]*contract.Symbol{}
	if len(program.Routes) > 0 {
		if m.Oracle.Inventory == nil {
			return nil, fmt.Errorf("missing oracle contract for shell bindings")
		}
		c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
		if err != nil {
			return nil, err
		}
		if c.Oracle.Digest != pin.Digest {
			return nil, fmt.Errorf("shell contract has a different oracle pin")
		}
		for _, s := range c.Symbols {
			if s == nil || symbols[s.ID] != nil {
				return nil, fmt.Errorf("missing or ambiguous symbol in shell contract")
			}
			symbols[s.ID] = s
		}
	}
	p := &ShellPlan{spec: spec, module: m.Targets["go"].Module}
	for _, r := range append([]synthesis.Route{*program.Application}, program.Routes...) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !atom(r.ID) || !atom(r.Scope) || !atom(r.Profile) || !atom(r.Action) || len(r.OracleRefs) != 0 ||
			!fs.ValidPath(r.Source) || r.Source == "." || !atom(r.Source) || strings.ContainsAny(r.Source, "\\:") || r.Line < 1 {
			return nil, fmt.Errorf("%s: invalid shell identity, scope or supplied attribution", r.ID)
		}
		h := shellHandler{id: r.ID, command: r.Name, aliases: r.Aliases}
		rec := ownership.Binding{
			Kind: "action", Scope: r.Scope, Generated: spec.Generated, Handler: spec.Prefix + r.Name,
			Registration: fmt.Sprintf("%s:%d", r.Source, r.Line), Profile: r.Profile, Order: slices.Clone(r.Effects), Unsupported: slices.Clone(r.FollowUp),
		}
		loc := r.Location
		if r.ID == synthesis.ApplicationID {
			if r.Action != "main" || !slices.Contains(inv.EntryPoints, loc) || len(r.Decisions) != 0 {
				return nil, fmt.Errorf("%s: missing pinned main declaration at %s", r.ID, rec.Registration)
			}
			rec.Kind, rec.Handler = "application", spec.Entry
		} else {
			op := inv.Lookup(r.ID)
			if op == nil || op.Action != r.Action || op.Location != r.Location || op.Declaration == nil || r.Declaration == nil || *op.Declaration != *r.Declaration {
				return nil, fmt.Errorf("%s: expected pinned registration %s and declaration of %s", r.ID, rec.Registration, r.Action)
			}
			loc = *r.Declaration
			if err := r.CheckRule(m.Root(), pin.Digest); err != nil {
				return nil, err
			}
			if err := r.Check(b, "go"); err != nil {
				return nil, err
			}
			if rt := r.Runtime; rt != nil {
				if rt.ValidationOnly {
					rec.Kind = "validation_only"
				}
				if r.Projected() {
					h.pathRoute = &r
				}
				if rt.ValidationOnly || rt.Rule != nil || r.Projected() {
					rec.Handler = spec.Entry + "/" + r.Name
				}
				if rt.Rule != nil {
					rec.Rule = synthesis.RulePath(r.ID)
					rec.RuleSHA, err = synthesis.HashFile(m.Path(rec.Rule))
					if err != nil {
						return nil, err
					}
					if len(r.Decisions) != rt.Rule.Invocations() {
						return nil, fmt.Errorf("%s: rule does not call a delegated helper", r.ID)
					}
					h.selector = rt.Rule.Selector
					h.rows = rt.Rule.Rows
					if h.rows != nil && h.rows.Flow != nil {
						h.flowRoute = &r
					}
					if live := rt.Rule.Live; live != nil {
						h.liveMethod = live.Method
						h.projection = live.Projection
					}
					h.flag = optionIndex(r.Registration, h.selector)
					if h.rows != nil && h.rows.Reply != nil {
						if h.flag >= 0 {
							return nil, fmt.Errorf("%s: group selector --%s shadowed by local flag", r.ID, h.selector)
						}
					} else if h.flag < 0 {
						return nil, fmt.Errorf("%s: missing branch selector --%s", r.ID, h.selector)
					}
				}
			}
		}
		rec.Oracle = []ownership.Origin{{Source: loc.Source, Line: loc.Line, Symbol: r.Action}}
		for _, b := range r.Extensions {
			calls := spec.Hosts[b.Port]
			if rec.Kind != "action" || !atom(b.Source) || !atom(b.Port) || len(calls) != 1 ||
				!slices.ContainsFunc(r.Effects, func(effect string) bool { return strings.HasPrefix(b.Port, effect+".") }) {
				return nil, fmt.Errorf("%s: expected one trusted call for host input %s", r.ID, b.Port)
			}
			path := synthesis.FlagRulePath(b.Source)
			digest, err := synthesis.HashFile(m.Path(path))
			if err != nil {
				return nil, err
			}
			rec.Extensions = append(rec.Extensions, ownership.HostInput{Source: b.Source, Port: b.Port, Implementation: calls[0], Rule: path, RuleSHA: digest})
		}
		if rt := r.Runtime; rt != nil && rt.Rule != nil && rt.Rule.Selection != nil {
			via := rt.Rule.Selection.Via
			if next := rt.Rule.Selection.Follow; next != nil {
				via = slices.Concat(via, next.Via)
			}
			for _, h := range via {
				rec.Oracle = append(rec.Oracle, ownership.Origin{Source: h.Source, Line: h.Line, Symbol: h.Symbol})
			}
		}
		for i, d := range r.AllDecisions() {
			s := symbols[d.Symbol]
			if s == nil || s.Targets["go"] == nil || s.Targets["go"].Status != contract.Implemented || s.Targets["go"].Binding != d.Function {
				return nil, fmt.Errorf("%s: %s lacks a verified Go contract for %s", r.ID, d.Function, d.Symbol)
			}
			origin, err := declaration(files, s)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", r.ID, err)
			}
			if rt := r.Runtime; i < len(r.Decisions) && rt != nil && rt.Rule != nil && !inv.HasDecision(inv.Lookup(r.ID), rt.Rule.Selection, rt.Rule.Live, rt.Rule.Rows, synthesis.ActionHelper{Location: synthesis.Location{Source: origin.Source, Line: origin.Line}, Symbol: d.Symbol}) {
				return nil, fmt.Errorf("%s: rule does not call the pinned helper %s", r.ID, d.Symbol)
			}
			f := b.Funcs[strings.TrimPrefix(d.Function, "@")]
			if f == nil || f.Oracle() != origin.Ref() {
				return nil, fmt.Errorf("%s: %s needs oracle %s at line %d", r.ID, d.Function, origin.Ref(), s.Line)
			}
			if i == 0 && h.projection != nil {
				setup := h.projection.Setup
				fn := contract.FuncNameFor(setup.Symbol)
				if !slices.Contains(ir.Callees(f), fn) || b.Funcs[fn] == nil || b.Funcs[fn].Oracle() != setup.Source+":"+setup.Symbol {
					return nil, fmt.Errorf("%s: %s must consume the measured setup %s", r.ID, d.Function, setup.Symbol)
				}
			}
			invocation := ownership.Invocation{Function: d.Function, Origin: origin}
			if i < len(r.Decisions) {
				rec.Decisions = append(rec.Decisions, invocation)
			} else {
				j := slices.IndexFunc(r.Extensions, func(input synthesis.FlagBinding) bool { return input.Port == d.Role && input.Projection != nil })
				if j < 0 {
					return nil, fmt.Errorf("%s: unknown decision port %s", r.ID, d.Role)
				}
				rule, err := synthesis.ReadFlagRule(m.Root(), r.Extensions[j].Source)
				if err != nil || rule.Digest != pin.Digest || !rule.Binding.Equal(r.Extensions[j]) {
					return nil, fmt.Errorf("%s: unverified decision input on %s", r.ID, d.Role)
				}
				rec.Extensions[j].Projection = &invocation
			}
			if !slices.Contains(rec.Oracle, origin) {
				rec.Oracle = append(rec.Oracle, origin)
			}
		}
		for _, effect := range r.Effects {
			if effect != "ir.invoke" && (!atom(effect) || len(spec.Hosts[effect]) == 0) {
				return nil, fmt.Errorf("%s: missing trusted host implementation for %s", r.ID, effect)
			}
		}
		h.binding = rec
		p.handlers = append(p.handlers, h)
	}
	return p, nil
}

// Attribute only the copy sent to the trusted driver. These fields are
// never read from a candidate rule or persisted as route inputs.
func (p *ShellPlan) Attribute(program *synthesis.Catalog) {
	for _, h := range p.handlers {
		r := program.Lookup(h.id)
		for _, o := range h.binding.Oracle {
			r.OracleRefs = append(r.OracleRefs, o.Ref())
		}
	}
}
