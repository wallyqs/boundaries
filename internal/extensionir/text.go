package extensionir

import (
	"errors"
	"go/token"
	"maps"
	"slices"
	"strconv"
)

// TextFactory lists two existing local SDK operations, without a call
// order, operands or any command identifiers. Both signatures and all
// wiring come from the typed projection. Neither port confers I/O.
type TextFactory struct {
	Package, Constructor, Interface, Method string
	MaxBytes                                int
	Exclude                                 string
}

// TextUse describes the recovered operands in call order. The observer
// can exercise distinct inputs even when the parser order differs.
type TextUse struct {
	Factory  string   `json:"factory"`
	Apply    string   `json:"apply"`
	Fields   []string `json:"fields"`
	MaxBytes int      `json:"max_bytes"`
	Exclude  string   `json:"exclude,omitempty"`
}

func (f TextFactory) constructor() string { return f.Package + "." + f.Constructor }
func (f TextFactory) method() string      { return f.Package + "." + f.Interface + "." + f.Method }

func (f TextFactory) valid(d *Dialect) bool {
	valid := func(id string) bool { return token.IsIdentifier(id) && token.IsExported(id) }
	alias := d.DataPackages[f.Package]
	if alias == "_" || !token.IsIdentifier(alias) || !valid(f.Constructor) || !valid(f.Interface) || !valid(f.Method) {
		return false
	}
	if f.MaxBytes < 1 || f.MaxBytes > 4096 || len(f.Exclude) > 64 {
		return false
	}
	for _, id := range []string{f.constructor(), f.method()} {
		if _, exists := d.Calls[id]; exists || d.Grants[id] {
			return false
		}
	}
	return true
}

func (d *Dialect) allowText() {
	if len(d.TextFactories) == 0 {
		return
	}
	d.Calls = maps.Clone(d.Calls)
	d.Types = maps.Clone(d.Types)
	if d.Calls == nil {
		d.Calls = map[string]Operation{}
	}
	if d.Types == nil {
		d.Types = map[string]string{}
	}
	for _, f := range d.TextFactories {
		alias := d.DataPackages[f.Package]
		if !f.valid(d) {
			continue
		}
		d.Types[f.Package+"."+f.Interface] = alias + "." + f.Interface
		d.Calls[f.constructor()] = Operation{Kind: "pure", Target: alias + "." + f.Constructor}
		d.Calls[f.method()] = Operation{Kind: "pure", Method: true, Target: f.Method}
	}
}

func (p *projection) verifyText() error {
	for _, f := range p.env.TextFactories {
		var made, used int
		for _, u := range p.code.ports {
			if u.Operation == f.constructor() {
				made++
			}
			if u.Operation == f.method() {
				used++
			}
		}
		if made+used == 0 {
			continue
		}
		if p.code.text != nil || made != 1 || used != 1 || len(p.code.body) != 1 || !p.env.explicit {
			return errors.New("ambiguous local text operations")
		}
		if err := p.linkText(f); err != nil {
			return err
		}
	}
	return nil
}

// Follow a single-assignment value through a synchronous closure. The
// method receiver must come from the factory. No arbitrary interface,
// captured pointer or unverified argument may reach either operation.
func (p *projection) linkText(f TextFactory) error {
	invalid := errors.New("unverified local text operands")
	defs := map[string]term{}
	calls := map[string][]term{}
	uses := map[string]int{}
	var unsafe bool
	var instance string
	var create, apply term
	var inspect func(term)
	inspect = func(n term) {
		switch n.Op {
		case "defer", "go":
			unsafe = true
		case "variable":
			uses[n.Name]++
		case "assign":
			if n.Name == ":=" && len(n.Args[1].Args) == 1 && len(n.Args[0].Args) > 0 {
				lhs, rhs := n.Args[0].Args[0], n.Args[1].Args[0]
				if lhs.Op == "variable" && lhs.Name != "_" {
					if rhs.Op == "closure" {
						defs[lhs.Name] = rhs
					}
					if rhs.Op == "invoke" && len(rhs.Args) > 1 && rhs.Args[0].Op == "operation" && rhs.Args[0].Name == p.env.Calls[f.constructor()].Target {
						instance, create = lhs.Name, rhs
					}
				}
			}
		case "invoke":
			callee := n.Args[0]
			if callee.Op == "variable" {
				calls[callee.Name] = append(calls[callee.Name], n)
			}
			if callee.Op == "method" && callee.Name == f.Method {
				if apply.Op != "" {
					unsafe = true
				}
				apply = n
			}
		}
		for _, a := range n.Args {
			inspect(a)
		}
	}
	inspect(p.code.body[0].Body)
	if unsafe || instance == "" || len(apply.Args) != 2 || len(apply.Args[0].Args) != 1 || uses[instance] != 2 {
		return invalid
	}
	// Resolve the closure parameter only if its function is called exactly
	// once and neither the function nor the parameter escapes.
	resolve := func(arg term) term {
		if arg.Op != "variable" || uses[arg.Name] != 1 {
			return arg
		}
		for key, fn := range defs {
			if uses[key] != 2 || len(calls[key]) != 1 {
				continue
			}
			for i, param := range fn.Args[0].Args {
				if arg.Name == param.Name && i+1 < len(calls[key][0].Args) {
					return calls[key][0].Args[i+1]
				}
			}
		}
		return arg
	}
	owner := resolve(apply.Args[0].Args[0])
	if owner.Op != "variable" || owner.Name != instance {
		return invalid
	}
	text := &TextUse{Factory: f.constructor(), Apply: f.method(), MaxBytes: f.MaxBytes, Exclude: f.Exclude}
	var checks []term
	for _, arg := range append(slices.Clone(create.Args[1:]), resolve(apply.Args[1])) {
		if arg.Op != "read" || len(arg.Args) != 1 || arg.Args[0].Op != "variable" || arg.Args[0].Name != "state" {
			return invalid
		}
		field := ""
		for obj, name := range p.members {
			if name == arg.Name {
				field = obj.Name()
			}
		}
		if field == "" || slices.Contains(text.Fields, field) || !slices.ContainsFunc(p.code.explicit, func(v ExplicitInput) bool { return v.Condition.Field == field }) {
			return invalid
		}
		text.Fields = append(text.Fields, field)
		checks = append(checks, textGuard(arg, f.MaxBytes, f.Exclude, p.env.Stop))
	}
	p.code.text = text
	body := &p.code.body[0].Body
	body.Args = append(checks, body.Args...)
	return nil
}

func textGuard(arg term, limit int, exclude, stop string) term {
	bad := ref("binary", ">", form("invoke", ref("operation", "len"), arg), ref("constant", strconv.Itoa(limit)))
	if exclude != "" {
		bad = ref("binary", "||", bad, form("invoke", ref("operation", "strings.ContainsAny"), arg, ref("constant", strconv.Quote(exclude))))
	}
	reject := form("block", form("discard", form("invoke", ref("operation", stop))))
	return form("if", form("absent"), bad, reject, form("absent"))
}
