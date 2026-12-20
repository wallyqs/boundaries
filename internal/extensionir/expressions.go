package extensionir

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strconv"
	"strings"
)

// Constants come exclusively from the checked declaration or an imported
// constant. Values entered by a planner are never part of this language.
func (p *projection) literal(n ast.Expr, v constant.Value) term {
	if v == nil {
		return p.fail(n, "unresolved literal")
	}
	var value string
	switch v.Kind() {
	case constant.Bool:
		value = strconv.FormatBool(constant.BoolVal(v))
	case constant.String:
		s := constant.StringVal(v)
		if len(s) > 2048 {
			return p.fail(n, "literal exceeds projection limit")
		}
		value = strconv.Quote(s)
	case constant.Int:
		value = v.ExactString()
	case constant.Float:
		f, _ := constant.Float64Val(v)
		value = strconv.FormatFloat(f, 'g', -1, 64)
		if !strings.ContainsAny(value, ".eE") {
			value += ".0"
		}
		if _, err := strconv.ParseFloat(value, 64); err != nil {
			return p.fail(n, "unsupported float")
		}
	default:
		return p.fail(n, "unknown literal kind")
	}
	lit := ref("constant", value)
	// In particular a typed time unit must remain a duration.
	if t := p.Info.TypeOf(n); t != nil {
		if _, ok := types.Unalias(t).(*types.Named); ok {
			return form("convert", p.typ(n, t), lit)
		}
	}
	return lit
}

func (p *projection) symbol(n ast.Expr, o types.Object) term {
	if o == nil {
		return p.fail(n, "missing object")
	}
	switch o := o.(type) {
	case *types.Const:
		return p.literal(n, o.Val())
	case *types.Nil:
		return form("nil")
	case *types.TypeName:
		return p.typ(n, o.Type())
	case *types.Var:
		if name := p.vars[o]; name != "" {
			return ref("variable", name)
		}
		if o.Pkg() != nil && o.Parent() == o.Pkg().Scope() {
			key := o.Pkg().Path() + "." + o.Name()
			if scalar := p.scalars[o]; scalar != nil {
				return p.literal(n, scalar)
			}
			if alias := p.env.Values[key]; validSymbol(alias) && !p.inLibrary() {
				return ref("global", alias)
			}
			return p.fail(n, "unapproved global "+key)
		}
		return p.fail(n, "unbound local input "+o.Name())
	}
	return p.fail(n, "unbound object "+o.Name())
}

func (p *projection) use(n ast.Node, key string, arity int) (Operation, bool) {
	op, err := p.env.operation(key)
	if err != nil {
		if _, exists := p.env.Calls[key]; !exists && p.err == nil {
			p.err = p.missingPrimitive(n, key)
			return Operation{}, false
		}
		p.fail(n, err.Error())
		return Operation{}, false
	}
	if p.inLibrary() && op.Kind != "pure" {
		p.fail(n, "effect in library "+key)
		return Operation{}, false
	}
	if op.Abort {
		if !validSymbol(p.env.Catch) {
			p.fail(n, "missing error boundary")
			return Operation{}, false
		}
		p.code.catch = p.env.Catch
	}
	var id, asset, binding string
	if op.Learned != nil {
		if op.Learned.Check() != nil || op.Learned.Operation.API != key || op.Effect != op.Learned.Operation.Effect || op.Learned.Operation.Grant != op.Grant {
			p.fail(n, "invalid primitive evidence for "+key)
			return Operation{}, false
		}
		decl := op.Learned.Operation
		site, ok := p.missingPrimitive(n, key).Site(p.ProgramIndex, decl)
		if !ok {
			p.fail(n, "unverified operands, receiver or failure path for "+key)
			return Operation{}, false
		}
		if decl.Kind == SessionPrefix || decl.Kind == RegisteredCallback || decl.Kind == Lookup {
			binding = site.Digest
		}
		if site.Failure == "return-pair" {
			if p.forwardedRead == nil {
				p.forwardedRead = map[string]bool{}
			}
			p.forwardedRead[p.fn] = true
		}
		if site.Failure == "format-error" {
			binding = site.Digest
		}
		if p.env.TraceSite != nil && (decl.Kind == Lookup || site.Failure == "format-error") {
			p.env.TraceSite(decl, site)
		}
		if decl.Kind == ResultValue {
			if site.Failure == "return-error" && p.calls[p.fn] != 1 {
				p.fail(n, "unverified result error escape")
				return Operation{}, false
			}
			binding = site.Digest
		}
		if decl.Kind == Embedded {
			asset = p.env.EmbeddedAssets[decl.Module][site.Asset]
			if len(asset) != 64 {
				p.fail(n, "unavailable embedded key for "+key)
				return Operation{}, false
			}
		}
		id = op.Learned.ID()
	}
	at := p.position(n)
	p.code.ports = append(p.code.ports, Use{Site: binding, Asset: asset, Accessor: op.Accessor, Primitive: id, Operation: key, Effect: op.Effect, Via: p.fn, File: at.Filename, Line: at.Line, Arity: arity})
	return op, true
}

func (p *projection) fieldPath(x *ast.SelectorExpr, obj term, t types.Type, path []int) (term, types.Type) {
	for _, idx := range path {
		if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
			t = ptr.Elem()
		}
		str, ok := t.Underlying().(*types.Struct)
		if !ok || idx < 0 || idx >= str.NumFields() {
			return p.fail(x, "inconsistent field receiver"), nil
		}
		f := str.Field(idx)
		obj = ref("read", p.field(x, t, f), obj)
		t = f.Type()
	}
	return obj, t
}

func (p *projection) operation(n ast.Expr, f *types.Func, arity int) term {
	key := qualified(f)
	if p.numericOnly {
		if !bitView(f) || arity != 1 {
			return p.fail(n, "unapproved operation in numeric body")
		}
		op, ok := p.use(n, key, arity)
		if !ok {
			return term{}
		}
		return ref("operation", op.Target)
	}
	library := p.libraries[f.Pkg()] || p.linkedScalars[f]
	local := f.Pkg() == p.Package || library
	if _, prefix := p.sessions[key]; prefix {
		local = false
	} else if local && !library {
		key = Symbol(f)
	}
	var receiver []term
	if f.Signature().Recv() != nil {
		sel, ok := ast.Unparen(n).(*ast.SelectorExpr)
		if !ok {
			return p.fail(n, "unbound receiver")
		}
		target := p.Info.Selections[sel]
		if target == nil || target.Kind() != types.MethodVal {
			return p.fail(n, "unresolved method receiver")
		}
		base := p.expr(sel.X)
		actualType := target.Recv()
		path := target.Index()
		// Local frames use numbered fields. Expose only their embedding
		// path. SDK adapters own the external receiver, including any
		// private fields through which Go promotes its methods.
		for len(path) > 1 {
			t := types.Unalias(actualType)
			if ptr, ok := t.(*types.Pointer); ok {
				t = types.Unalias(ptr.Elem())
			}
			owner, ok := t.(*types.Named)
			if !ok || owner.Obj().Pkg() != p.Package && !p.libraries[owner.Obj().Pkg()] {
				break
			}
			base, actualType = p.fieldPath(sel, base, actualType, path[:1])
			if p.err != nil {
				return term{}
			}
			path = path[1:]
		}
		if library {
			if named, ok := types.Unalias(target.Recv()).(*types.Named); ok {
				if _, ok := p.functional(named); ok && arity >= 0 {
					return base
				}
			}
		}
		if local {
			_, expected := types.Unalias(f.Signature().Recv().Type()).(*types.Pointer)
			_, actual := types.Unalias(actualType).(*types.Pointer)
			if expected && !actual {
				base = ref("unary", "&", base)
			}
			if !expected && actual {
				base = ref("unary", "*", base)
			}
		}
		receiver = []term{base}
	}
	if local && p.env.Calls[key].Kind != "local" {
		if library && arity < 0 {
			return p.fail(n, "library method value requires a direct invocation")
		}
		id := p.routine(key)
		if p.err == nil && p.forwardedRead[key] && (arity < 0 || !p.handlesRead(n)) {
			return p.fail(n, "unchecked forwarded lookup from "+key)
		}
		if arity == -1 && len(receiver) > 0 && p.err == nil {
			f := p.code.body[id-1]
			return ref("bound", fmt.Sprint(id), receiver[0], form("parameters", f.Parameters...), form("results", f.Returns...))
		}
		return ref("routine", fmt.Sprint(id), receiver...)
	}
	if op := p.env.Calls[key]; op.Learned != nil && op.Abort {
		return p.fail(n, "termination requires a synchronous statement")
	}
	op, ok := p.use(n, key, arity)
	if !ok {
		return term{}
	}
	if op.Learned != nil && op.Learned.Operation.Kind == ResultValue {
		return p.resultCall(n, f, key, op, arity)
	}
	if op.Learned != nil && op.Learned.Operation.Kind == Binary64 {
		return p.numericCall(n, f, key, op, arity)
	}
	if len(op.ReceiverFields) != 0 {
		if op.Kind != "local" || op.Method || arity != 0 || len(receiver) != 1 || p.receiver == nil || len(op.ReceiverFields) > 16 {
			return p.fail(n, "invalid bound field operation")
		}
		sel := ast.Unparen(n).(*ast.SelectorExpr)
		id, plain := ast.Unparen(sel.X).(*ast.Ident)
		if !plain || p.Info.Uses[id] != p.receiver || len(p.Info.Selections[sel].Index()) != 1 {
			return p.fail(n, "field projection requires a direct receiver")
		}
		owner := p.receiver.Type()
		var args []term
		for _, name := range op.ReceiverFields {
			field, path, _ := types.LookupFieldOrMethod(owner, true, p.Package, name)
			v, ok := field.(*types.Var)
			if !ok || len(path) != 1 || !v.IsField() || v.Embedded() {
				return p.fail(n, "unavailable adapter field "+name)
			}
			args = append(args, ref("read", p.field(n, owner, v), receiver[0]))
		}
		return ref("operation", op.Target, args...)
	}
	if op.Method && len(receiver) != 1 {
		return p.fail(n, "expected a receiver")
	}
	if op.Method {
		return ref("method", op.Target, receiver...)
	}
	return ref("operation", op.Target, receiver...)
}

func (p *projection) call(n *ast.CallExpr) term {
	var target term
	if p.Info.Types[n.Fun].IsType() {
		if len(n.Args) != 1 {
			return p.fail(n, "invalid conversion")
		}
		return form("convert", p.typ(n, p.Info.TypeOf(n)), p.expr(n.Args[0]))
	}
	if f := p.target(n.Fun); f != nil {
		if f.Signature().TypeParams().Len() > 0 && p.env.Calls[qualified(f)].Kind != "pure" {
			return p.fail(n, "generic invocation requires a typed specialization")
		}
		port, registered := p.callbacks[n]
		if registered && p.err == nil && p.env.Calls[port.op.API].Learned == nil {
			if _, err := p.env.operation(port.op.API); err != nil {
				return p.fail(n, err.Error())
			}
			p.err = p.missingPrimitive(n.Fun, port.op.API)
			return term{}
		}
		target = p.operation(n.Fun, f, len(n.Args))
		if registered {
			if !p.callbackAddress(port) {
				return p.fail(n, "missing registered callback address")
			}
			p.registerBranches(n)
		}
		if slot := p.env.Calls[qualified(f)].AddressArg; slot > 0 && p.err == nil {
			if slot > len(n.Args) || len(p.code.ports) == 0 {
				return p.fail(n, "address missing from typed call")
			}
			addr := p.Info.Types[n.Args[slot-1]].Value
			if addr != nil && addr.Kind() == constant.String {
				p.code.ports[len(p.code.ports)-1].Address = constant.StringVal(addr)
			}
		}
	} else if selector, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr); ok && p.inLibrary() {
		variable, ok := p.Info.ObjectOf(selector.Sel).(*types.Var)
		if !ok || !variable.IsField() {
			return p.fail(n, "indirect library call")
		}
		t, ok := types.Unalias(variable.Type()).(*types.Named)
		if !ok || !p.libraries[t.Obj().Pkg()] {
			return p.fail(n, "untrusted function field")
		}
		if _, ok := t.Underlying().(*types.Signature); !ok {
			return p.fail(n, "untyped function field")
		}
		target = p.expr(selector)
	} else if name, ok := ast.Unparen(n.Fun).(*ast.Ident); ok {
		obj := p.Info.Uses[name]
		if built, ok := obj.(*types.Builtin); ok {
			if built.Name() == "panic" && p.inLibrary() && validSymbol(p.env.Stop) && validSymbol(p.env.Catch) && len(n.Args) == 1 && p.Info.Types[n.Args[0]].Value != nil {
				p.code.catch = p.env.Catch
				return form("invoke", ref("operation", p.env.Stop))
			}
			if !slices.Contains([]string{"len", "cap", "append", "make", "delete", "copy", "min", "max", "new", "clear"}, built.Name()) {
				return p.fail(n, "unsupported builtin "+built.Name())
			}
			target = ref("operation", built.Name())
		} else if v, ok := obj.(*types.Var); ok {
			if p.indirect[v] {
				target = p.symbol(name, v)
			} else {
				// Indirect calls are allowed only for a declared nominal callable
				// such as a trusted cancellation handle.
				t, ok := types.Unalias(v.Type()).(*types.Named)
				if !ok {
					return p.fail(n, "untyped indirect call")
				}
				if _, ok := p.use(n, typeKey(t.Obj()), len(n.Args)); !ok {
					return term{}
				}
				target = p.symbol(name, v)
			}
		} else {
			return p.fail(n, "unresolved indirect call")
		}
	} else {
		return p.fail(n, "unsupported indirect call")
	}
	args := []term{target}
	for i, x := range n.Args {
		if p.unusedForward(n, i, x) {
			args = append(args, form("nil"))
		} else {
			args = append(args, p.expr(x))
		}
	}
	if n.Ellipsis.IsValid() {
		return form("spread", args...)
	}
	return form("invoke", args...)
}

// The entry point has no parser context. It may forward an otherwise
// unavailable pointer to an explicitly blank local parameter. Never
// discard an expression, a read by the callee, or a host operand.
func (p *projection) unusedForward(call *ast.CallExpr, i int, arg ast.Expr) bool {
	if p.calls[p.fn] != 1 {
		return false
	}
	id, ok := ast.Unparen(arg).(*ast.Ident)
	if !ok {
		return false
	}
	v, ok := p.Info.Uses[id].(*types.Var)
	if !ok || p.vars[v] != "" {
		return false
	}
	if _, ptr := types.Unalias(v.Type()).(*types.Pointer); !ptr {
		return false
	}
	callee := p.target(call.Fun)
	if callee == nil || callee.Pkg() != p.Package || p.env.Calls[Symbol(callee)].Kind == "local" || callee.Signature().Variadic() {
		return false
	}
	dest := callee.Signature().Params()
	if i >= dest.Len() || dest.At(i).Name() != "_" || !types.Identical(dest.At(i).Type(), v.Type()) {
		return false
	}
	entry := p.Info.Defs[p.Functions[p.fn].Name].(*types.Func).Signature().Params()
	for j := 0; j < entry.Len(); j++ {
		if v == entry.At(j) {
			return true
		}
	}
	return false
}

func (p *projection) expr(n ast.Expr) term {
	if n == nil {
		return form("absent")
	}
	if !p.count(n) {
		return term{}
	}
	if b, ok := p.events[n]; ok {
		return p.scalarDecision(n, b.Predicate, b.FieldNode)
	}
	if p.Info.Types[n].IsType() {
		return p.typ(n, p.Info.TypeOf(n))
	}
	if v := p.Info.Types[n].Value; v != nil {
		return p.literal(n, v)
	}
	switch x := n.(type) {
	case *ast.ParenExpr:
		return p.expr(x.X)
	case *ast.Ident:
		if x.Name == "_" {
			return ref("variable", "_")
		}
		if v, ok := p.Info.Defs[x].(*types.Var); ok {
			return ref("variable", p.fresh(v))
		}
		if f, ok := p.Info.Uses[x].(*types.Func); ok {
			return p.operation(x, f, -1)
		}
		return p.symbol(x, p.Info.Uses[x])
	case *ast.CallExpr:
		return p.call(x)
	case *ast.SelectorExpr:
		if f, ok := p.Info.Uses[x.Sel].(*types.Func); ok {
			return p.operation(x, f, -1)
		}
		s := p.Info.Selections[x]
		if s == nil {
			return p.symbol(x, p.Info.Uses[x.Sel])
		}
		if s.Kind() != types.FieldVal {
			return p.fail(n, "unresolved selector")
		}
		obj, _ := p.fieldPath(x, p.expr(x.X), s.Recv(), s.Index())
		return obj
	case *ast.BinaryExpr:
		switch x.Op {
		case token.EQL, token.NEQ, token.GTR, token.LSS, token.LEQ, token.GEQ, token.LAND, token.LOR, token.ADD, token.SUB, token.MUL, token.QUO, token.REM, token.AND, token.OR, token.SHL, token.SHR:
			return ref("binary", x.Op.String(), p.expr(x.X), p.expr(x.Y))
		}
	case *ast.UnaryExpr:
		switch x.Op {
		case token.NOT, token.AND, token.SUB, token.ADD:
			return ref("unary", x.Op.String(), p.expr(x.X))
		case token.ARROW:
			return form("receive", p.expr(x.X))
		}
	case *ast.StarExpr:
		return ref("unary", "*", p.expr(x.X))
	case *ast.IndexExpr:
		return form("at", p.expr(x.X), p.expr(x.Index))
	case *ast.SliceExpr:
		if !x.Slice3 {
			return form("slice", p.expr(x.X), p.expr(x.Low), p.expr(x.High))
		}
	case *ast.FuncLit:
		sig, ok := p.Info.TypeOf(n).(*types.Signature)
		if !ok || sig.Variadic() {
			return p.fail(n, "unsupported callback signature")
		}
		in := p.parameters(n, sig.Params())
		var out []term
		for i := 0; i < sig.Results().Len(); i++ {
			if sig.Results().At(i).Name() != "" {
				return p.fail(n, "named callback result")
			}
			out = append(out, p.typ(n, sig.Results().At(i).Type()))
		}
		return form("closure", form("parameters", in...), form("results", out...), p.statement(x.Body))
	case *ast.CompositeLit:
		t := p.Info.TypeOf(n)
		if t == nil {
			return p.fail(n, "unbound aggregate")
		}
		fields := []term{p.typ(n, t)}
		for i, v := range x.Elts {
			if pair, ok := v.(*ast.KeyValueExpr); ok {
				if _, isStruct := t.Underlying().(*types.Struct); isStruct {
					id, ok := pair.Key.(*ast.Ident)
					if !ok {
						return p.fail(n, "non-identifier record key")
					}
					field, ok := p.Info.Uses[id].(*types.Var)
					if !ok {
						return p.fail(n, "unresolved record member")
					}
					fields = append(fields, ref("initialize", p.field(n, t, field), p.expr(pair.Value)))
				} else {
					fields = append(fields, form("key", p.expr(pair.Key), p.expr(pair.Value)))
				}
			} else {
				if st, ok := t.Underlying().(*types.Struct); ok {
					// Record layouts are compacted during projection. Preserve the
					// original field identity, never the projected field order.
					owner, named := types.Unalias(t).(*types.Named)
					if !named || owner.Obj().Pkg() != p.Package || len(x.Elts) != st.NumFields() || st.Field(i).Name() == "_" {
						return p.fail(n, "unverified positional record initialization")
					}
					fields = append(fields, ref("initialize", p.field(n, t, st.Field(i)), p.expr(v)))
					continue
				}
				fields = append(fields, p.expr(v))
			}
		}
		return form("construct", fields...)
	case *ast.TypeAssertExpr:
		if x.Type != nil {
			return form("assert", p.expr(x.X), p.typ(x, p.Info.TypeOf(x.Type)))
		}
	}
	return p.fail(n, fmt.Sprintf("unresolved expression %T", n))
}
