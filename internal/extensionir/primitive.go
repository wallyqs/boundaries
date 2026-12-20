package extensionir

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/constant"
	"go/format"
	"go/token"
	"go/types"
	"strconv"
	"strings"
)

// Primitive describes a resolved operation, independently of command
// names. A signature match can suggest a measurement, never grant I/O.
// Declaration hashes bind the implementation, including forwarding wrappers.
type Primitive struct {
	API         string `json:"api"`
	Signature   string `json:"signature"`
	Module      string `json:"module"`
	Declaration string `json:"declaration"`
	Digest      string `json:"source_sha256"`
	Kind        string `json:"kind"`
	Effect      string `json:"effect"`
	Grant       string `json:"grant,omitempty"`
}

const (
	Diagnostic            = "report"
	ConditionalDiagnostic = "report-error"
	Lookup                = "lookup"
	Enumeration           = "enumeration"
)

func (p Primitive) ID() string { return identity(p) }

type PrimitiveSite struct {
	Asset    string   `json:"embedded_key,omitempty"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Column   int      `json:"column"`
	Via      string   `json:"procedure"`
	Failure  string   `json:"failure"`
	Operands []string `json:"operands"`
	Digest   string   `json:"site_sha256"`
}

type PrimitiveNeed struct {
	Operation Primitive       `json:"operation"`
	Sites     []PrimitiveSite `json:"sites"`
	Call      *UnresolvedCall `json:"call,omitempty"`
	Next      string          `json:"next,omitempty"`
}

// Samples contain only outcomes, never oracle text to embed in a program.
// The two corresponding child processes exercise the same inputs.
type PrimitiveSample struct {
	Input      string `json:"input"`
	Status     int    `json:"exit"`
	Continued  bool   `json:"continued"`
	Diagnostic string `json:"diagnostic,omitempty"`
	State      string `json:"state,omitempty"`
	Calls      int    `json:"calls,omitempty"`
}

type PrimitiveRequest struct {
	Operation Primitive           `json:"operation"`
	Sites     []PrimitiveSite     `json:"sites,omitempty"`
	Verify    *PrimitiveRule      `json:"verify,omitempty"`
	Arguments [][]json.RawMessage `json:"arguments,omitempty"`
}
type PrimitiveMeasurements struct {
	Source     string            `json:"operation_sha256"`
	Samples    []PrimitiveSample `json:"samples"`
	Compared   int               `json:"compared,omitempty"`
	Challenges int               `json:"challenges,omitempty"`
	Bindings   []string          `json:"verified_sites,omitempty"`
}

// The worker induces the guard from both arms of the observation. The
// project independently requires it to agree with the declaration. The
// host implements only a diagnostic sink and the typed resource reader.
type PrimitiveRule struct {
	Operation Primitive `json:"operation"`
	Decision  string    `json:"decision_ir"`
	Guard     string    `json:"guard"`
	Order     []string  `json:"steps"`
}

func (r PrimitiveRule) ID() string { return identity(r) }
func (r PrimitiveRule) Check() error {
	want, err := r.Operation.Expected()
	if err != nil {
		return err
	}
	if r.ID() != want.ID() {
		return errors.New("primitive guard, operand or effect order disagrees with declaration")
	}
	return nil
}

func (p Primitive) Expected() (PrimitiveRule, error) {
	if len(p.Digest) != 64 || p.Signature == "" || p.Declaration == "" || p.API == "" || p.Module == "" || p.Effect == "" && p.Kind != Embedded && p.Kind != Binary64 && p.Kind != ResultValue {
		return PrimitiveRule{}, errors.New("incomplete primitive evidence")
	}
	switch p.Kind {
	case TerminalGuard:
		if p.Grant != "" || p.Signature != "func() bool" || p.Effect != "terminal.table" {
			return PrimitiveRule{}, errors.New("invalid terminal query")
		}
		return p.program("redirected", []string{"check-terminal", "refuse-interactive", "check-at-source", "return"}), nil
	case RegisteredCallback:
		if p.Grant != p.API {
			return PrimitiveRule{}, errors.New("missing exact callback grant")
		}
		return p.program("success", []string{"parser-address", "register", "check-error", "defer-release"}), nil
	case SessionPrefix:
		if p.Grant != "" {
			return PrimitiveRule{}, errors.New("session prefix cannot add a grant")
		}
		return p.program("success", []string{"scoped-options", "open-transport", "check-error", "defer-close"}), nil
	case ResultValue:
		return p.resultRule()
	case Binary64:
		return p.numericRule()
	case Embedded:
		if p.Effect != "" || p.Grant != "" {
			return PrimitiveRule{}, errors.New("embedded data cannot grant access to external state")
		}
		return p.program("found", []string{"literal-key", "read-embedded", "return"}), nil
	case Diagnostic:
		return p.program("always", []string{"format", "diagnostic", "stop"}), nil
	case ConditionalDiagnostic:
		return p.program("failed", []string{"test", "prefix", "diagnostic", "stop"}), nil
	case Enumeration:
		if p.Grant != p.API {
			return PrimitiveRule{}, fmt.Errorf("missing exact list grant for %s", p.API)
		}
		return p.program("success", []string{"unfiltered", "list", "check-error", "return"}), nil
	case Lookup:
		if p.Grant != p.API {
			return PrimitiveRule{}, fmt.Errorf("missing exact read grant for %s", p.API)
		}
		return p.program("present", []string{"validate-key", "request", "check-result", "return"}), nil
	}
	return PrimitiveRule{}, errors.New("unknown operation class")
}

func (p Primitive) program(guard string, order []string) PrimitiveRule {
	operand := "%" + guard
	if guard == "always" {
		operand = "true"
	}
	param := "%" + guard + ": bool"
	if guard == "always" {
		param = ""
	}
	src := fmt.Sprintf("module @primitive version \"1\" {\n  func @proceed(%s) -> bool attributes { oracle = %q } {\n    core.return %s\n  }\n}\n", param, p.API, operand)
	return PrimitiveRule{p, src, guard, order}
}

func (p Primitive) Induce(m PrimitiveMeasurements) (PrimitiveRule, error) {
	limit := 16
	if p.Kind == ResultValue {
		limit = ResultRowLimit
	}
	if m.Source != p.ID() || len(m.Samples) == 0 || len(m.Samples) > limit {
		return PrimitiveRule{}, errors.New("stale or empty primitive measurements")
	}
	evidence := map[string]PrimitiveSample{}
	for _, s := range m.Samples {
		if _, ok := evidence[s.Input]; ok || s.Input == "" {
			return PrimitiveRule{}, errors.New("ambiguous primitive evidence")
		}
		evidence[s.Input] = s
	}
	var rule PrimitiveRule
	switch {
	case p.Kind == TerminalGuard:
		if err := checkTerminal(evidence); err != nil {
			return PrimitiveRule{}, err
		}
		return p.Expected()
	case p.Kind == RegisteredCallback:
		if err := checkCallback(evidence); err != nil {
			return PrimitiveRule{}, err
		}
		return p.Expected()
	case p.Kind == SessionPrefix:
		if err := checkSession(evidence); err != nil {
			return PrimitiveRule{}, err
		}
		return p.Expected()
	case p.Kind == ResultValue:
		if err := checkResults(evidence); err != nil {
			return PrimitiveRule{}, err
		}
		return p.Expected()
	case p.Kind == Binary64:
		if err := checkNumeric(evidence); err != nil {
			return PrimitiveRule{}, err
		}
		return p.Expected()
	case evidence["available"].State == "embedded":
		if len(evidence) != 2 || !evidence["available"].Continued || evidence["absent"].Continued || evidence["absent"].State != "absent" {
			return PrimitiveRule{}, errors.New("invalid embedded observations")
		}
		for _, s := range evidence {
			if s.Calls != 0 || s.Status != 0 || s.Diagnostic != "" {
				return PrimitiveRule{}, errors.New("effect on a static data source")
			}
		}
		rule = p.program("found", []string{"literal-key", "read-embedded", "return"})
	case evidence["empty"].State == "empty":
		if err := checkEnumeration(evidence); err != nil {
			return PrimitiveRule{}, err
		}
		rule = p.program("success", []string{"unfiltered", "list", "check-error", "return"})
	case evidence["present"].State == "present":
		found, missing, denied := evidence["present"], evidence["missing"], evidence["denied"]
		if len(evidence) != 3 || found.Calls != 1 || !found.Continued || missing.State != "missing" || missing.Calls != 1 || missing.Continued ||
			denied.State != "denied" || denied.Calls != 0 || denied.Continued || found.Status != 0 || missing.Status != 0 || denied.Status != 0 {
			return PrimitiveRule{}, errors.New("lookup must distinguish missing from refused before I/O")
		}
		rule = p.program("present", []string{"validate-key", "request", "check-result", "return"})
	case evidence["diagnostic"].Diagnostic == "message":
		s := evidence["diagnostic"]
		if len(evidence) != 1 || s.Status != 1 || s.Continued {
			return PrimitiveRule{}, errors.New("diagnostic did not terminate")
		}
		rule = p.program("always", []string{"format", "diagnostic", "stop"})
	default:
		ok, with, without := evidence["success"], evidence["failure"], evidence["no-prefix"]
		if len(evidence) != 3 || !ok.Continued || ok.Status != 0 || ok.Diagnostic != "" || with.Continued || without.Continued ||
			with.Status != 1 || without.Status != 1 || with.Diagnostic != "prefix: error" || without.Diagnostic != "error" {
			return PrimitiveRule{}, errors.New("unresolved diagnostic, fallthrough or termination")
		}
		rule = p.program("failed", []string{"test", "prefix", "diagnostic", "stop"})
	}
	return rule, rule.Check()
}

// PrimitiveGap is the precise expression at which a projection stopped.
// A transitive dependency, a later occurrence or another command using
// the same SDK method does not establish a reusable binding here.
type PrimitiveGap struct {
	API, Procedure string
	at             token.Pos
	location       token.Position
}

func (p *projection) missingPrimitive(n ast.Node, key string) *PrimitiveGap {
	return &PrimitiveGap{API: key, Procedure: p.fn, at: n.Pos(), location: p.position(n)}
}

func (e *PrimitiveGap) Error() string {
	return fmt.Sprintf("%s:%d in %s: missing primitive for %s", e.location.Filename, e.location.Line, e.Procedure, e.API)
}

// Site accepts a direct expression statement (termination), or a lookup
// with a verified error path. Resolve the selector again before both
// measurement and emission. Never match on an error message or line alone.
func (e *PrimitiveGap) Site(p *ProgramIndex, op Primitive) (PrimitiveSite, bool) {
	fn := p.Functions[e.Procedure]
	if e.API != op.API || fn == nil || fn.Body == nil || !e.at.IsValid() {
		return PrimitiveSite{}, false
	}
	read := op.Kind == Lookup || op.Kind == Enumeration || op.Kind == SessionPrefix || op.Kind == RegisteredCallback
	var call *ast.CallExpr
	var failure string
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if n == nil || call != nil || n.Pos() > e.at || e.at >= n.End() {
			return false
		}
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		if op.Kind == Binary64 {
			if c, ok := n.(*ast.CallExpr); ok && c.Pos() == e.at {
				call = c
				failure = "total"
				return false
			}
			return true
		}
		block, ok := n.(*ast.BlockStmt)
		if !ok {
			return true
		}
		for i, stmt := range block.List {
			if stmt.Pos() > e.at || e.at >= stmt.End() {
				continue
			}
			if op.Kind == ResultValue {
				var assign *ast.AssignStmt
				var test *ast.IfStmt
				direct, inline := stmt.(*ast.IfStmt)
				if inline {
					test = direct
					assign, _ = test.Init.(*ast.AssignStmt)
				} else if i+1 < len(block.List) {
					assign, _ = stmt.(*ast.AssignStmt)
					test, _ = block.List[i+1].(*ast.IfStmt)
				}
				if assign != nil && len(assign.Rhs) == 1 {
					if c, ok := assign.Rhs[0].(*ast.CallExpr); ok && c.Pos() == e.at {
						call = c
						failure = p.resultExit(fn, assign, test, inline)
					}
				}
				continue
			}
			switch s := stmt.(type) {
			case *ast.ReturnStmt:
				// A lookup may return its exact pair to the caller. Keep
				// this distinct from a checked local error or a fallback.
				if op.Kind != Lookup || block != fn.Body || i != len(block.List)-1 || len(s.Results) != 1 {
					continue
				}
				c, _ := ast.Unparen(s.Results[0]).(*ast.CallExpr)
				if c != nil && c.Pos() == e.at && p.directPair(fn, c) {
					call, failure = c, "return-pair"
				}
			case *ast.ExprStmt:
				if read || op.Kind == Embedded {
					continue
				}
				c, _ := s.X.(*ast.CallExpr)
				if c != nil && c.Pos() == e.at {
					call = c
					failure = "terminate"
				}
			case *ast.AssignStmt:
				if op.Kind != Embedded && !read || len(s.Rhs) != 1 || len(s.Lhs) != 2 || read && i+1 >= len(block.List) {
					continue
				}
				c, _ := s.Rhs[0].(*ast.CallExpr)
				if c != nil && c.Pos() == e.at {
					call = c
					if op.Kind == Embedded {
						failure = "data-error"
					} else {
						failure = p.failureExit(s, block.List[i+1], op.Kind)
						if op.Kind == SessionPrefix && (failure != "return-error" || i+2 >= len(block.List) || !p.sessionCall(op, c, s, block.List[i+2])) {
							failure = ""
						}
					}
				}
			}
		}
		return call == nil
	})
	if call == nil || failure == "" || call.Ellipsis.IsValid() && op.Kind != SessionPrefix {
		return PrimitiveSite{}, false
	}
	target := p.target(call.Fun)
	if target == nil || qualified(target) != op.API || CanonicalSignature(target) != op.Signature {
		return PrimitiveSite{}, false
	}
	at := p.position(call)
	if at != e.location {
		return PrimitiveSite{}, false
	}
	site := PrimitiveSite{Via: e.Procedure, File: at.Filename, Line: at.Line, Column: at.Column, Failure: failure}
	if op.Kind == RegisteredCallback {
		port, ok := p.callbacks[call]
		if !ok || port.op != op || failure != "return-error" {
			return PrimitiveSite{}, false
		}
		site.Operands = append(site.Operands, "receiver:"+types.TypeString(target.Signature().Recv().Type(), nil), "parser:"+port.field)
	} else if op.Kind == SessionPrefix {
		site.Operands = append(site.Operands, "scope:"+p.sessions[op.API].port.Options)
	} else if op.Kind == ResultValue {
		x, ok := p.results[op.API]
		if !ok || x.op != op || !x.port.matches(target) || len(call.Args) != len(x.port.Inputs) {
			return PrimitiveSite{}, false
		}
		for i, arg := range call.Args {
			if !types.Identical(p.Info.TypeOf(arg), target.Signature().Params().At(i).Type()) {
				return PrimitiveSite{}, false
			}
		}
	} else if op.Kind == Binary64 {
		if p.numeric[op.API].op != op || !binary64Signature(target) || len(call.Args) != 1 || !types.Identical(p.Info.TypeOf(call.Args[0]), types.Typ[types.Float64]) {
			return PrimitiveSite{}, false
		}
	} else if op.Kind == Embedded {
		site.Asset = p.embeddedKey(call)
		if site.Asset == "" || !EmbeddedType(target) {
			return PrimitiveSite{}, false
		}
	} else if read {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || len(call.Args) != 1 || p.Info.Selections[sel] == nil || p.Info.Selections[sel].Kind() != types.MethodVal ||
			!types.Identical(p.Info.TypeOf(sel.X), target.Signature().Recv().Type()) {
			return PrimitiveSite{}, false
		}
		if op.Kind == Enumeration {
			if !EnumerationType(target) || !p.Info.Types[call.Args[0]].IsNil() || failure != "return-error" {
				return PrimitiveSite{}, false
			}
		}
		site.Operands = append(site.Operands, "receiver:"+types.TypeString(p.Info.TypeOf(sel.X), nil))
	} else if !p.safeDiagnostic(call, op) {
		return PrimitiveSite{}, false
	} else if op.Kind == ConditionalDiagnostic && len(call.Args) > 2 {
		site.Failure = "format-error"
	}
	for _, arg := range call.Args {
		site.Operands = append(site.Operands, types.TypeString(p.Info.TypeOf(arg), nil))
	}
	var code bytes.Buffer
	if format.Node(&code, p.Tokens, fn) != nil {
		return PrimitiveSite{}, false
	}
	site.Digest = identity([]any{op.ID(), e.Procedure, at.Offset, p.Tokens.PositionFor(fn.End(), false).Offset, site, code.String()})
	return site, true
}

func (p *ProgramIndex) directPair(fn *ast.FuncDecl, call *ast.CallExpr) bool {
	owner, _ := p.Info.Defs[fn.Name].(*types.Func)
	target := p.target(call.Fun)
	if owner == nil || target == nil {
		return false
	}
	results, out := owner.Signature().Results(), target.Signature().Results()
	if results.Len() != 2 || !types.Identical(results, out) || results.At(0).Name() != "" || results.At(1).Name() != "" ||
		!types.Identical(results.At(1).Type(), types.Universe.Lookup("error").Type()) {
		return false
	}
	// For now accept only a direct, synchronous return. Named results,
	// deferred cleanup and closures need separate lifetime evidence.
	for n := range ast.Preorder(fn.Body) {
		switch n.(type) {
		case *ast.FuncLit, *ast.DeferStmt, *ast.GoStmt:
			return false
		}
	}
	return true
}

// A helper that returns an unchecked pair must have a checked consumer
// at every projected invocation. No wrapper, alias or callback may hide
// the original error. The ordinary projection also verifies the exit.
func (p *projection) handlesRead(fun ast.Expr) bool {
	var handled bool
	ast.Inspect(p.Functions[p.fn].Body, func(n ast.Node) bool {
		if n == nil || handled || n.Pos() > fun.Pos() || n.End() <= fun.Pos() {
			return false
		}
		if _, closure := n.(*ast.FuncLit); closure {
			return false
		}
		block, ok := n.(*ast.BlockStmt)
		if !ok {
			return true
		}
		for i, stmt := range block.List {
			a, ok := stmt.(*ast.AssignStmt)
			if !ok || len(a.Rhs) != 1 || len(a.Lhs) != 2 || i+1 >= len(block.List) {
				continue
			}
			c, ok := ast.Unparen(a.Rhs[0]).(*ast.CallExpr)
			if !ok || c.Fun != fun {
				continue
			}
			value, vok := a.Lhs[0].(*ast.Ident)
			cause, eok := a.Lhs[1].(*ast.Ident)
			if !vok || !eok || value.Name == "_" || cause.Name == "_" || p.Info.ObjectOf(cause) == nil {
				return false
			}
			next := block.List[i+1]
			if p.failureExit(a, next, Lookup) == "return-error" {
				handled = true
				return false
			}
			if s, ok := next.(*ast.ExprStmt); ok {
				if stop, ok := s.X.(*ast.CallExpr); ok && len(stop.Args) > 0 {
					rule := p.env.Calls[qualified(p.target(stop.Fun))].Learned
					arg, ok := ast.Unparen(stop.Args[0]).(*ast.Ident)
					handled = rule != nil && rule.Operation.Kind == ConditionalDiagnostic && ok && p.Info.ObjectOf(cause) == p.Info.ObjectOf(arg)
				}
			}
			return false
		}
		return true
	})
	return handled
}

func CanonicalSignature(f *types.Func) string {
	sig := f.Signature()
	receiver := ""
	if sig.Recv() != nil {
		receiver = types.TypeString(sig.Recv().Type(), nil) + " "
	}
	return receiver + types.TypeString(sig, nil)
}

func (p *ProgramIndex) failureExit(assign *ast.AssignStmt, next ast.Stmt, kind string) string {
	test, ok := next.(*ast.IfStmt)
	if !ok || test.Init != nil || test.Else != nil || len(test.Body.List) != 1 {
		return ""
	}
	expr, ok := test.Cond.(*ast.BinaryExpr)
	if !ok {
		return ""
	}
	name, ok := expr.X.(*ast.Ident)
	assigned, ok2 := assign.Lhs[1].(*ast.Ident)
	nilID, ok3 := expr.Y.(*ast.Ident)
	if !ok || !ok2 || !ok3 || p.Info.ObjectOf(nilID) != types.Universe.Lookup("nil") || p.Info.ObjectOf(name) == nil || p.Info.ObjectOf(name) != p.Info.ObjectOf(assigned) {
		return ""
	}
	ret, ok := test.Body.List[0].(*ast.ReturnStmt)
	if !ok {
		return ""
	}
	if expr.Op == token.EQL && len(ret.Results) >= 2 {
		resource, ok := assign.Lhs[0].(*ast.Ident)
		last, lastOK := ret.Results[len(ret.Results)-1].(*ast.Ident)
		if !ok || !lastOK || p.Info.ObjectOf(last) != types.Universe.Lookup("nil") || p.Info.ObjectOf(resource) == nil {
			return ""
		}
		for _, result := range ret.Results[:len(ret.Results)-1] {
			if v, ok := result.(*ast.Ident); ok && p.Info.ObjectOf(v) == p.Info.ObjectOf(resource) {
				return "fallthrough"
			}
		}
	}
	if expr.Op == token.NEQ && len(ret.Results) > 0 {
		if len(ret.Results) > 1 && (kind != Enumeration || !p.emptyResults(ret.Results[:len(ret.Results)-1])) {
			return ""
		}
		value, ok := ret.Results[len(ret.Results)-1].(*ast.Ident)
		if ok && p.Info.ObjectOf(value) == p.Info.ObjectOf(assigned) {
			return "return-error"
		}
	}
	return ""
}

func (p *ProgramIndex) safeDiagnostic(call *ast.CallExpr, op Primitive) bool {
	index := 0
	if op.Kind == ConditionalDiagnostic {
		index = 1
		if len(call.Args) < 2 {
			return false
		}
		id, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
		if !ok || !types.Identical(p.Info.TypeOf(id), types.Universe.Lookup("error").Type()) {
			return false
		}
	}
	if len(call.Args) < index+1 || call.Ellipsis.IsValid() {
		return false
	}
	v := p.Info.Types[call.Args[index]].Value
	if v == nil || v.Kind() != constant.String {
		return false
	}
	args := call.Args[index+1:]
	if !diagnosticFormat(constant.StringVal(v), len(args)) || index == 0 && len(args) != 0 {
		return false
	}
	for _, arg := range args {
		// The oracle evaluates the operands even on success. Only allow
		// direct string field reads from the action receiver. No methods,
		// conversions, indexing or potentially nil intermediate objects.
		sel, ok := ast.Unparen(arg).(*ast.SelectorExpr)
		if !ok || p.Info.Selections[sel] == nil || len(p.Info.Selections[sel].Index()) != 1 ||
			p.Info.Selections[sel].Kind() != types.FieldVal || !types.Identical(p.Info.TypeOf(arg), types.Typ[types.String]) {
			return false
		}
		if _, ok := ast.Unparen(sel.X).(*ast.Ident); !ok {
			return false
		}
	}
	return true
}

func diagnosticFormat(text string, n int) bool {
	return len(text) < 1024 && n >= 0 && n <= 2 && strings.Count(text, "%") == n && strings.Count(text, "%s") == n
}

// Only lower a synchronous statement with a checked error operand and a
// constant label with at most two string operands. Side effects, a
// deferred exit and the termination of another goroutine are outside scope.
func (p *projection) diagnostic(call *ast.CallExpr, op Operation) term {
	rule := op.Learned
	if rule == nil || rule.Check() != nil || !p.safeDiagnostic(call, rule.Operation) || p.inLibrary() || !op.Abort {
		return p.fail(call, "unverified termination primitive")
	}
	if _, ok := p.use(call, rule.Operation.API, len(call.Args)); !ok {
		return term{}
	}
	index := 0
	var cause term
	if rule.Guard == "failed" {
		index = 1
		cause = p.expr(call.Args[0])
	}
	var fields []term
	for _, arg := range call.Args[index+1:] {
		owner := ast.Unparen(ast.Unparen(arg).(*ast.SelectorExpr).X).(*ast.Ident)
		if p.receiver == nil || p.Info.Uses[owner] != p.receiver {
			return p.fail(arg, "diagnostic requires a direct receiver field")
		}
		fields = append(fields, p.expr(arg))
	}
	if len(fields) > 0 && !validSymbol(p.env.Stop) {
		return p.fail(call, "formatted diagnostics require a refusal path")
	}
	return rule.termination(op.Target, p.env.Stop, cause, constant.StringVal(p.Info.Types[call.Args[index]].Value), fields...)
}

// The terminal wrapper formats a second time after substituting its fields.
// Keep those values literal on the error path. A successful check must
// continue even if it never would have been able to render the failure.
const DiagnosticFieldLimit = 1024

func (r PrimitiveRule) termination(sink, stop string, cause term, prefix string, fields ...term) term {
	label := ref("constant", strconv.Quote(prefix))
	if len(fields) > 0 {
		label = form("invoke", append([]term{ref("operation", "fmt.Sprintf"), label}, fields...)...)
	}
	emit := func(v term) term { return form("discard", form("invoke", ref("operation", sink), v)) }
	if r.Guard == "always" {
		return emit(label)
	}
	args := []term{ref("operation", "fmt.Sprintf"), ref("constant", strconv.Quote("%s")), cause}
	if prefix != "" {
		args = []term{ref("operation", "fmt.Sprintf"), ref("constant", strconv.Quote("%s: %s")), label, cause}
	}
	var body []term
	for _, field := range fields {
		body = append(body, textGuard(field, DiagnosticFieldLimit, "%", stop))
	}
	body = append(body, emit(form("invoke", args...)))
	return form("if", form("absent"), ref("binary", "!=", cause, form("nil")), form("block", body...), form("absent"))
}

// ProbeDiagnostic emits only the instruction under test with fixed local
// variable names. Its probe uses the same lowering as installed handlers.
func (r PrimitiveRule) ProbeDiagnostic(prefix string) (string, error) {
	return r.ProbeDiagnosticFields(prefix, 0)
}

func (r PrimitiveRule) ProbeDiagnosticFields(prefix string, n int) (string, error) {
	if r.Check() != nil || !diagnosticFormat(prefix, n) || r.Operation.Kind != ConditionalDiagnostic && (r.Operation.Kind != Diagnostic || n != 0) {
		return "", errors.New("unsupported diagnostic probe")
	}
	var fields []term
	for i := 0; i < n; i++ {
		fields = append(fields, ref("at", "", ref("variable", "words"), ref("constant", strconv.Itoa(i))))
	}
	return goTerm(r.termination("stopWithDiagnostic", "rejectFormatted", ref("variable", "cause"), prefix, fields...)), nil
}

// DiagnosticArities lists the additional success and failure probes
// needed to cover the distinct forms used at these sites.
func DiagnosticArities(sites []PrimitiveSite) []int {
	seen := [3]bool{}
	for _, site := range sites {
		n := len(site.Operands) - 2
		if site.Failure == "format-error" && n >= 1 && n <= 2 {
			seen[n] = true
		}
	}
	var out []int
	for n, ok := range seen {
		if ok {
			out = append(out, n)
		}
	}
	return out
}

// DiagnosticChallenges counts both outcomes at each observed arity and
// two out-of-scope values per position on the error path.
func DiagnosticChallenges(sites []PrimitiveSite) int {
	n := 0
	for _, size := range DiagnosticArities(sites) {
		n += 2 + 2*size
	}
	return n
}

func (a Assessment) CheckPrimitives() error {
	required := map[string]bool{}
	if a.Proof != nil {
		for _, u := range a.Proof.Uses {
			if u.Primitive != "" {
				required[u.Primitive] = true
			}
		}
	}
	for _, r := range a.Learned {
		if !required[r.ID()] || r.Check() != nil {
			return errors.New("invalid, duplicate or unused learned primitive")
		}
		for _, u := range a.Proof.Uses {
			if u.Primitive == r.ID() && (u.Operation != r.Operation.API || u.Effect != r.Operation.Effect) {
				return errors.New("primitive bound to wrong operation")
			}
		}
		delete(required, r.ID())
	}
	if len(required) > 0 {
		return errors.New("missing learned primitive")
	}
	return nil
}

// LookupSignature reads the exact typed declaration at the current pin.
func (p *ProgramIndex) LookupSignature(api string) *types.Func {
	for _, obj := range p.Info.Uses {
		if f, ok := obj.(*types.Func); ok && f.Pkg() != nil && qualified(f) == api {
			return f
		}
	}
	return nil
}

// CheckSite prevents a saved plan from widening a caller's operand or
// changing its error handling. Resolve from a fresh typed tree at the pin.
func (p *ProgramIndex) CheckSite(op Primitive, site PrimitiveSite) error {
	if op.Kind == TerminalGuard {
		_, call := p.terminalReturn(site.Via, op)
		if call == nil || identity(p.terminalSite(site.Via, op, call)) != identity(site) {
			return errors.New("different terminal return site")
		}
		return nil
	}
	fn := p.Functions[site.Via]
	if fn == nil || fn.Body == nil {
		return errors.New("unknown primitive caller")
	}
	for n := range ast.Preorder(fn.Body) {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			continue
		}
		at := p.position(call)
		if at.Filename != site.File || at.Line != site.Line || at.Column != site.Column {
			continue
		}
		gap := &PrimitiveGap{API: op.API, Procedure: site.Via, at: call.Pos(), location: at}
		actual, ok := gap.Site(p, op)
		if ok && identity(site) == identity(actual) {
			return nil
		}
	}
	return errors.New("stale primitive site, changed operands or unverified failure path")
}

// Method returns only a receiver method from the checked read domain.
// The operand order is fixed by the original method signature.
func (r PrimitiveRule) Method() (string, error) {
	if r.Check() != nil || (r.Operation.Kind != Lookup && r.Operation.Kind != Enumeration) || !strings.HasPrefix(r.Operation.API, r.Operation.Module+".") {
		return "", errors.New("no checked read binding")
	}
	owner, name, ok := strings.Cut(strings.TrimPrefix(r.Operation.API, r.Operation.Module+"."), ".")
	if !ok || !token.IsIdentifier(owner) || !token.IsIdentifier(name) || !token.IsExported(name) {
		return "", errors.New("invalid lookup method")
	}
	return name, nil
}

// ProbeLookup uses the ordinary call lowering. There are no source
// strings or arbitrary identifiers in a submitted measurement request.
func (r PrimitiveRule) ProbeLookup() (string, error) {
	name, err := r.Method()
	if err != nil {
		return "", err
	}
	arg := ref("variable", "key")
	if r.Operation.Kind == Enumeration {
		arg = form("nil")
	}
	return goTerm(form("invoke", ref("method", name, ref("variable", "manager")), arg)), nil
}
