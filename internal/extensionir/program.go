package extensionir

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// A dialect is the trusted project's mapping from typed library functions
// to existing implementations. It is created in code, outside the proposal.
// Neither a rule nor a learned procedure can introduce an import or a port.
type Dialect struct {
	// TraceSite is a planning-only sink for successfully resolved sites.
	// It supplies no operations or grants and is omitted during linking.
	TraceSite func(Primitive, PrimitiveSite)
	// One-based destination slot of a prompt the compiler may exclude,
	// never invoke. Only immutable explicit string arguments are eligible.
	PromptArgument map[string]int
	// Text factories are local SDK computations whose arguments must
	// come from explicitly supplied parser inputs.
	TextFactories []TextFactory
	explicit      bool
	// Only an existing process observation may restrict interactive fallback.
	TerminalQuery string
	terminal      *PrimitiveRule
	terminalCuts  map[string]PrimitiveSite
	// ProcessTicks is restricted to standalone programs with an observer
	// that checks interruption, exit status and external resource cleanup.
	ProcessTicks bool
	Parser       []ParserBinding
	Calls        map[string]Operation
	Types        map[string]string
	DataPackages map[string]string
	Values       map[string]string
	Grants       map[string]bool
	// EmbeddedAssets holds only the compiled-in keys and digests from
	// checked dependency packages. Re-check each key at the call site.
	EmbeddedAssets map[string]map[string]string
	// RefuseOptionalReads only allows a narrower path that rejects the
	// denied branch. It can never add a call or authorize an effect.
	RefuseOptionalReads map[string]bool
	Decision            func(symbol string) string
	// Catch and Stop implement a typed, process-local error exit. Both
	// are trusted host functions. A proposer cannot name either one.
	Catch, Stop string
}

// Method ports receive an explicit receiver. The adapter may expose a
// method in its own right or a function with the receiver as argument 1.
type Operation struct {
	// ReceiverFields supplies a closed list of scalar or session fields to a
	// trusted local adapter. The caller must be the current receiver.
	ReceiverFields []string
	Accessor       string // proof digest of a verified scalar method
	Learned        *PrimitiveRule
	Kind           string // pure, service, sdk, local
	Effect         string
	Grant          string
	Target         string
	Callable       bool // returns a trusted pure formatter, bound once at its declaration
	Method         bool
	ReadOnly       bool // explicitly safe before an unselected fallback
	Abort          bool // a synchronous, typed early exit
	AddressArg     int  // one based, only literal strings may become observation addresses
}

func validSymbol(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if !token.IsIdentifier(p) || p == "_" {
			return false
		}
	}
	return true
}

func (d Dialect) operation(id string) (Operation, error) {
	p, ok := d.Calls[id]
	if !ok {
		return Operation{}, fmt.Errorf("missing primitive for %s", id)
	}
	if !validSymbol(p.Target) || p.Method && strings.Contains(p.Target, ".") {
		return Operation{}, errors.New("invalid trusted primitive name")
	}
	switch p.Kind {
	case "sdk":
		if p.Grant != id {
			return Operation{}, fmt.Errorf("need the original grant for %s", id)
		}
	case "pure":
		if p.Effect != "" {
			return Operation{}, errors.New("effect on a pure primitive")
		}
	case "service", "local":
	default:
		return Operation{}, fmt.Errorf("unknown primitive class for %s", id)
	}
	if p.Grant != "" && !d.Grants[p.Grant] {
		return Operation{}, fmt.Errorf("missing grant for %s", p.Grant)
	}
	if p.Kind != "pure" && p.Effect == "" {
		return Operation{}, fmt.Errorf("missing observation for %s", id)
	}
	return p, nil
}

// Code is immutable after projection. Only its proof crosses the
// inventory boundary. In particular there is no decoder for instructions.
// The compiler repeats the projection against live source and permissions
// before lowering. Each node is a closed operation and its ordered inputs.
type Code struct {
	text                        *TextUse
	explicit                    []ExplicitInput
	terminalSites               []PrimitiveSite
	terminalQuery, terminalStop string
	forward                     *Forward
	excluded                    []UnavailableRead
	inactive                    []Refusal
	body                        []routine
	records                     []record
	ports                       []Use
	inputs                      []Parameter
	fields                      []Parameter
	setup                       []term
	cost                        int
	decisions                   []Predicate
	scope                       *Scope
	catch                       string
	fuel                        bool
}

type Parameter struct {
	Owner string `json:"owner"`
	Field string `json:"field"`
	Type  string `json:"type"`
}

type Use struct {
	TickNanos    int64  `json:"interrupt_period_ns,omitempty"`
	Site         string `json:"site_sha256,omitempty"`
	Asset        string `json:"embedded_sha256,omitempty"`
	Accessor     string `json:"accessor_sha256,omitempty"`
	Primitive    string `json:"primitive_sha256,omitempty"`
	Address      string `json:"address,omitempty"`
	AddressField string `json:"address_field,omitempty"`
	Operation    string `json:"operation"`
	Effect       string `json:"effect,omitempty"`
	Via          string `json:"via"`
	File         string `json:"file"`
	Line         int    `json:"line"`
	Arity        int    `json:"arity"`
}

type Proof struct {
	Text          *TextUse          `json:"local_text,omitempty"`
	Explicit      []ExplicitInput   `json:"explicit_inputs,omitempty"`
	TerminalSites []PrimitiveSite   `json:"terminal_sites,omitempty"`
	Forward       *Forward          `json:"forward,omitempty"`
	Inactive      []Refusal         `json:"inactive_branches,omitempty"`
	Excluded      []UnavailableRead `json:"excluded,omitempty"`
	Scope         *Scope            `json:"scope,omitempty"`
	Decisions     []Predicate       `json:"decisions,omitempty"`
	Version       int               `json:"version"`
	Digest        string            `json:"program_sha256"`
	Procedures    []string          `json:"procedures"`
	Uses          []Use             `json:"uses"`
	Inputs        []Parameter       `json:"inputs,omitempty"`
	Instructions  int               `json:"instructions"`
	Fields        []Parameter       `json:"fields,omitempty"`
}

type term struct {
	Op   string
	Name string `json:",omitempty"`
	Args []term `json:",omitempty"`
}

type routine struct {
	Name                string
	Parameters, Returns []term
	Body                term
}

type record struct {
	Name   string
	Fields []term
}

func (c *Code) Proof() Proof {
	parts := []any{c.body, c.records, c.ports, c.inputs, c.setup, c.decisions}
	if c.scope != nil || c.catch != "" {
		parts = append(parts, c.scope, c.catch)
	}
	if c.forward != nil {
		parts = append(parts, c.forward)
	}
	if len(c.excluded) > 0 {
		parts = append(parts, c.excluded)
	}
	if len(c.inactive) > 0 {
		parts = append(parts, c.inactive)
	}
	if c.text != nil {
		parts = append(parts, c.text)
	}
	if len(c.explicit) > 0 {
		parts = append(parts, c.explicit)
	}
	if len(c.terminalSites) > 0 {
		parts = append(parts, c.terminalSites, c.terminalQuery, c.terminalStop)
	}
	b, _ := json.Marshal(parts)
	p := Proof{Forward: c.forward, Inactive: slices.Clone(c.inactive), Version: 1, Excluded: slices.Clone(c.excluded), Scope: c.scope, Decisions: c.Branches(), Digest: sum(b), Uses: slices.Clone(c.ports), Inputs: slices.Clone(c.inputs), Instructions: c.cost, Fields: slices.Clone(c.fields)}
	p.TerminalSites = slices.Clone(c.terminalSites)
	p.Explicit = slices.Clone(c.explicit)
	p.Text = c.text
	for _, f := range c.body {
		p.Procedures = append(p.Procedures, f.Name)
	}
	return p
}

type projection struct {
	forwardedRead map[string]bool
	events        map[ast.Expr]CallbackBranch
	numericOnly   bool
	forward       *specialization
	inactive      map[*ast.IfStmt]bool
	*ProgramIndex
	env      Dialect
	code     Code
	fn       string
	receiver *types.Var
	cut      *ast.IfStmt
	options  []*ast.IfStmt
	indirect map[types.Object]bool
	depth    int
	calls    map[string]int
	active   map[string]bool
	records  map[*types.TypeName]int
	members  map[*types.Var]string
	vars     map[types.Object]string
	inputs   map[string]Parameter
	err      error
}

func ref(op, name string, args ...term) term { return term{op, name, args} }
func form(op string, args ...term) term      { return ref(op, "", args...) }
func (p *projection) fail(n ast.Node, reason string) term {
	if p.err == nil {
		pos := p.position(n)
		p.err = fmt.Errorf("%s:%d in %s: %s", pos.Filename, pos.Line, p.fn, reason)
	}
	return term{}
}

func (p *projection) count(n ast.Node) bool {
	if p.err != nil {
		return false
	}
	p.code.cost++
	if p.code.cost > 8192 {
		p.fail(n, "exceeds the instruction limit")
		return false
	}
	return true
}

// Project specializes the verified method and its reachable procedure
// graph into a closed, typed program. It never executes an oracle method.
// Inputs are independently proven parser bindings supplied by the driver.
func (p *ProgramIndex) Project(root string, params []Parameter, env Dialect) (*Code, error) {
	return p.ProjectReceiver(root, params, nil, env)
}

// projectReceiver cross-checks the parser's traced constructor with the
// independently type-checked AST before considering any initial values.
func (p *ProgramIndex) projectReceiver(root string, params []Parameter, origin *ast.CompositeLit, env Dialect) (*Code, error) {
	code, choices, err := p.project(root, params, origin, env, nil, nil, nil)
	if err == nil || p == nil || p.Info == nil || !validSymbol(env.Catch) || !validSymbol(env.Stop) || env.Decision == nil {
		return code, err
	}
	for _, cut := range choices {
		alt, _, why := p.project(root, params, origin, env, cut, nil, nil)
		if why == nil && alt.scope != nil {
			return alt, nil
		}
		if why != nil && strings.Contains(why.Error(), " in "+root+": ") {
			err = why
		}
	}
	// Keep an already valid full or scoped projection unchanged. If a
	// helper path is still blocked, try the exact fixed arguments of this
	// entry point before asking for another operation.
	if inactive := p.inactiveBranches(root, env); len(inactive) > 0 {
		alt, _, why := p.project(root, params, origin, env, nil, nil, inactive)
		return alt, why
	}
	return nil, err
}

func (p *ProgramIndex) project(root string, params []Parameter, origin *ast.CompositeLit, env Dialect, cut *ast.IfStmt, forward *specialization, inactive map[*ast.IfStmt]bool) (*Code, []*ast.IfStmt, error) {
	if p == nil || p.Info == nil || p.Functions[root] == nil {
		return nil, nil, errors.New("missing typed entry point")
	}
	v := &projection{ProgramIndex: p, inactive: inactive, env: env, cut: cut, forward: forward, indirect: map[types.Object]bool{}, calls: map[string]int{}, active: map[string]bool{}, records: map[*types.TypeName]int{},
		members: map[*types.Var]string{}, vars: map[types.Object]string{}, inputs: map[string]Parameter{}}
	for _, slot := range params {
		key := slot.Owner + "." + slot.Field
		if !token.IsIdentifier(slot.Owner) || !token.IsIdentifier(slot.Field) || slot.Type == "" || v.inputs[key].Type != "" {
			return nil, nil, fmt.Errorf("invalid or duplicate input %s", key)
		}
		v.inputs[key] = slot
	}
	v.code.inputs = slices.Clone(params)
	v.routine(root)
	if v.err == nil && origin != nil {
		v.initialize(root, origin)
	}
	if v.err != nil {
		return nil, v.options, v.err
	}
	if err := v.verifyFresh(root); err != nil {
		return nil, nil, err
	}
	if err := v.verifyText(); err != nil {
		return nil, nil, err
	}
	if err := v.verifyScopes(); err != nil {
		return nil, nil, err
	}
	if len(v.code.ports) == 0 {
		return nil, nil, errors.New("procedure has no approved operations")
	}
	for i := range v.code.records {
		decl := &v.code.records[i]
		slices.SortFunc(decl.Fields, func(a, b term) int { return strings.Compare(a.Name, b.Name) })
	}
	return &v.code, nil, nil
}

func (p *projection) routine(name string) int {
	fn := p.Functions[name]
	if fn == nil {
		if p.err == nil {
			p.err = fmt.Errorf("unlinked procedure %s", name)
		}
		return 0
	}
	if p.active[name] {
		p.fail(fn, "unbounded recursive invocation")
		return 0
	}
	if known := p.calls[name]; known > 0 {
		return known
	}
	if len(p.code.body) >= 64 {
		p.fail(fn, "procedure limit exceeded")
		return 0
	}
	id := len(p.code.body) + 1
	p.code.body = append(p.code.body, routine{})
	p.calls[name] = id
	p.active[name] = true
	parent, receiver := p.fn, p.receiver
	p.fn = name
	sig, ok := p.Info.Defs[fn.Name].(*types.Func)
	if !ok {
		p.fail(fn, "missing signature")
		return 0
	}
	typ := sig.Signature()
	p.receiver = typ.Recv()
	f := routine{Name: name}
	if typ.Variadic() && id == 1 {
		p.fail(fn, "variadic entry point")
	}
	if id > 1 {
		if p.receiver != nil {
			f.Parameters = append(f.Parameters, p.parameter(fn, p.receiver))
		}
		f.Parameters = append(f.Parameters, p.parameters(fn, typ.Params())...)
		if typ.Variadic() && p.err == nil {
			seq := &f.Parameters[len(f.Parameters)-1].Args[0]
			if seq.Op != "list" {
				p.fail(fn, "unexpected variadic signature")
			} else {
				seq.Op = "variadic"
			}
		}
	} else {
		// Unreferenced context parameters are safe to omit. Any attempt to
		// read one will fail through the ordinary variable resolution below.
		if p.receiver != nil {
			p.vars[p.receiver] = "state"
			_ = p.typ(fn, p.receiver.Type())
		}
		if typ.Results().Len() != 1 || !types.Identical(typ.Results().At(0).Type(), types.Universe.Lookup("error").Type()) {
			p.fail(fn, "action must return an error")
		}
	}
	for i := 0; i < typ.Results().Len(); i++ {
		r := typ.Results().At(i)
		if r.Name() != "" && (id > 1 || p.inLibrary()) {
			f.Returns = append(f.Returns, p.parameter(fn, r))
		} else {
			if r.Name() != "" {
				p.fail(fn, "implicit named result")
			}
			f.Returns = append(f.Returns, p.typ(fn, r.Type()))
		}
	}
	if id > 1 && p.forward != nil {
		p.forward.plan(p, fn)
	}
	if id == 1 && p.env.explicit {
		f.Body = p.explicitAction(fn)
	} else if site, ok := p.env.terminalCuts[name]; ok && id > 1 {
		f.Body = p.nonInteractive(fn, site)
	} else if id > 1 && p.receiver != nil && typ.Results().Len() == 0 {
		f.Body = p.guarded(fn)
	} else {
		f.Body = p.statement(fn.Body)
	}
	p.code.body[id-1] = f
	p.fn, p.receiver = parent, receiver
	delete(p.active, name)
	return id
}

func (p *projection) parameter(n ast.Node, v *types.Var) term {
	return ref("argument", p.fresh(v), p.typ(n, v.Type()))
}
func (p *projection) parameters(n ast.Node, t *types.Tuple) []term {
	var out []term
	for i := 0; i < t.Len(); i++ {
		out = append(out, p.parameter(n, t.At(i)))
	}
	return out
}

func (p *projection) fresh(obj types.Object) string {
	if obj.Name() == "_" {
		return "_"
	}
	if s := p.vars[obj]; s != "" {
		return s
	}
	name := fmt.Sprintf("v%d", len(p.vars)+1)
	p.vars[obj] = name
	return name
}
func typeKey(t *types.TypeName) string {
	if t.Pkg() == nil {
		return t.Name()
	}
	return t.Pkg().Path() + "." + t.Name()
}
func (p *projection) record(t *types.Named) int {
	if slot := p.records[t.Obj()]; slot != 0 {
		return slot
	}
	p.code.records = append(p.code.records, record{Name: t.Obj().Name()})
	n := len(p.code.records)
	p.records[t.Obj()] = n
	return n
}

// Only accessed local fields enter the state schema. An unrelated field
// on the same oracle receiver cannot smuggle an additional capability.
func (p *projection) field(n ast.Node, t types.Type, v *types.Var) string {
	if s, ok := p.members[v]; ok {
		return s
	}
	t = types.Unalias(t)
	if ptr, ok := t.(*types.Pointer); ok {
		t = types.Unalias(ptr.Elem())
	}
	named, ok := t.(*types.Named)
	if !ok {
		p.fail(n, "anonymous field owner")
		return ""
	}
	if named.Obj().Pkg() != p.Package && !p.libraries[named.Obj().Pkg()] {
		if p.env.dataType(named) == "" || !v.Exported() {
			p.fail(n, "unapproved field owner "+typeKey(named.Obj()))
		}
		return v.Name()
	}
	idx := p.record(named)
	key := fmt.Sprintf("F%d", len(p.members)+1)
	p.members[v] = key
	name := named.Obj().Name() + "." + v.Name()
	if idx == 1 {
		p.code.fields = append(p.code.fields, Parameter{named.Obj().Name(), v.Name(), types.TypeString(v.Type(), nil)})
	}
	f := ref("field", key, p.typ(n, v.Type()))
	if arg, ok := p.inputs[name]; ok {
		if types.TypeString(v.Type(), nil) != arg.Type {
			p.fail(n, "inconsistent parser type for "+name)
		}
		f.Args = append(f.Args, ref("input", name))
	}
	p.code.records[idx-1].Fields = append(p.code.records[idx-1].Fields, f)
	return key
}

func (p *projection) typ(n ast.Node, t types.Type) term {
	if t == nil || p.err != nil {
		return term{}
	}
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 48 {
		return p.fail(n, "recursive or deep type")
	}
	switch x := types.Unalias(t).(type) {
	case *types.Basic:
		if x.Kind() != types.UnsafePointer && x.Kind() != types.Invalid && x.Info()&types.IsUntyped == 0 {
			return ref("type", x.Name())
		}
	case *types.Pointer:
		return form("pointer", p.typ(n, x.Elem()))
	case *types.Slice:
		return form("list", p.typ(n, x.Elem()))
	case *types.Map:
		return form("dictionary", p.typ(n, x.Key()), p.typ(n, x.Elem()))
	case *types.Interface:
		if x.Empty() {
			return ref("type", "any")
		}
	case *types.Named:
		if x.Obj().Pkg() == nil && x.Obj().Name() == "error" {
			return ref("type", "error")
		}
		if p.libraries[x.Obj().Pkg()] {
			switch v := x.Underlying().(type) {
			case *types.Struct:
				return ref("record", fmt.Sprint(p.record(x)))
			case *types.Basic:
				return p.typ(n, v)
			case *types.Signature:
				return p.functionType(n, v)
			case *types.Interface:
				if sig, ok := p.functional(x); ok {
					return p.functionType(n, sig)
				}
			}
		}
		if x.Obj().Pkg() == p.Package {
			switch base := x.Underlying().(type) {
			case *types.Struct:
				return ref("record", fmt.Sprint(p.record(x)))
			case *types.Slice:
				// Direct calls to local methods become explicit procedures.
				// Reject slices with exported methods, which may participate
				// in implicit formatting, encoding or interface dispatch.
				for i := 0; i < x.NumMethods(); i++ {
					if x.Method(i).Exported() {
						return p.fail(n, "named slice exposes methods")
					}
				}
				return p.typ(n, base)
			}
		}
		id := typeKey(x.Obj())
		if alias := p.env.dataType(x); validSymbol(alias) {
			return ref("type", alias)
		}
		return p.fail(n, "unapproved type "+id)
	}
	return p.fail(n, fmt.Sprintf("unsupported value type %s", t))
}

// Assessment is planning evidence. Even an empty list of unresolved
// operands grants no authority and supplies no executable solution.
type Assessment struct {
	// Advisory only. Neither a blocked call nor a predicted terminal
	// witness authorizes an effect, a source rule or a publication.
	BlockedCall   *UnresolvedCall     `json:"blocked_call,omitempty"`
	TerminalCalls map[string][]string `json:"terminal_calls,omitempty"`
	Outputs       []Site              `json:"terminal_sites,omitempty"`
	Requested     []PrimitiveNeed     `json:"primitive_needs,omitempty"`
	Learned       []PrimitiveRule     `json:"primitives,omitempty"`
	Instruments   []Observer          `json:"instruments,omitempty"`
	Blocks        []Block             `json:"blocks,omitempty"`
	Observations  []string            `json:"observations,omitempty"`
	Proof         *Proof              `json:"projection,omitempty"`
	Needs         string              `json:"needs,omitempty"`
	Slots         []Parameter         `json:"slots,omitempty"`
	Bindings      []ParserBinding     `json:"bindings,omitempty"`
}

// The project may allow exported data records in a public SDK. This
// implies neither access to unexported fields nor any method permission.
func (d Dialect) dataType(t *types.Named) string {
	id := t.Obj()
	if name := d.Types[typeKey(id)]; validSymbol(name) {
		return name
	}
	_, plain := t.Underlying().(*types.Struct)
	if !plain || id.Pkg() == nil || !id.Exported() || t.TypeParams().Len() > 0 {
		return ""
	}
	alias := d.DataPackages[id.Pkg().Path()]
	if !token.IsIdentifier(alias) {
		return ""
	}
	return alias + "." + id.Name()
}

type ParserBinding struct {
	Type       string   `json:"type"`
	Required   bool     `json:"required,omitempty"`
	Choices    []string `json:"choices,omitempty"`
	Field      string   `json:"field"`
	Parser     string   `json:"parser"`
	Name       string   `json:"option"`
	Line       int      `json:"line"`
	Positional bool     `json:"positional,omitempty"`
	Default    string   `json:"default,omitempty"`
	Missing    string   `json:"missing,omitempty"`
}

func (p *projection) initialize(root string, origin *ast.CompositeLit) {
	if len(p.code.records) == 0 {
		p.err = errors.New("missing receiver state")
		return
	}
	hash := hashNode(origin)
	var constructor *ast.CompositeLit
	for x, t := range p.Info.Types {
		lit, ok := x.(*ast.CompositeLit)
		if !ok || t.Type == nil {
			continue
		}
		typ, ok := types.Unalias(t.Type).(*types.Named)
		if !ok || typ.Obj().Pkg() != p.Package || typ.Obj().Name() != p.code.records[0].Name || hash == "" || hashNode(lit) != hash {
			continue
		}
		if constructor != nil && len(lit.Elts) > 0 {
			p.err = errors.New("ambiguous receiver initialization")
			return
		}
		constructor = lit
	}
	if constructor == nil {
		p.err = errors.New("unverified receiver initialization")
		return
	}
	p.fn = root
	for _, elem := range constructor.Elts {
		kv, ok := elem.(*ast.KeyValueExpr)
		if !ok {
			p.fail(elem, "positional receiver state")
			return
		}
		id, ok := kv.Key.(*ast.Ident)
		if !ok {
			p.fail(kv, "unbound initial field")
			return
		}
		obj, ok := p.Info.Uses[id].(*types.Var)
		if !ok {
			p.fail(kv, "unresolved initial member")
			return
		}
		ast.Inspect(kv.Value, func(n ast.Node) bool {
			switch q := n.(type) {
			case *ast.CallExpr:
				name, ok := q.Fun.(*ast.Ident)
				if !ok || name.Name != "make" || len(q.Args) != 1 {
					p.fail(n, "initializers may only create empty collections")
					return false
				}
				if _, ok := p.Info.Uses[name].(*types.Builtin); !ok {
					p.fail(n, "unresolved make operation")
				}
			case *ast.FuncLit, *ast.UnaryExpr:
				p.fail(n, "unsupported dynamic initialization")
			case *ast.Ident:
				if v, ok := p.Info.Uses[q].(*types.Var); ok && !v.IsField() {
					p.fail(q, "initialization depends on mutable state")
				}
			}
			return p.err == nil
		})
		if p.err != nil {
			return
		}
		if key := p.members[obj]; key != "" {
			val := p.expr(kv.Value)
			p.code.setup = append(p.code.setup, ref("initial", key, val))
		}
	}
}
