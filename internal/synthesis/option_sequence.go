package synthesis

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// OptionSequence is a variadic SDK call whose ordered constructor
// names come from a measured list decision. Only typed parser slots
// can supply arguments. No expression is evaluated from the catalog.
type OptionSequence struct {
	Package   string          `json:"package"`
	Qualifier string          `json:"qualifier"`
	Receiver  string          `json:"receiver"`
	Element   string          `json:"element"`
	Item      string          `json:"item"`
	Decision  string          `json:"decision"`
	Options   []OptionFactory `json:"options"`
}

type OptionFactory struct {
	Field       string `json:"field"`
	Port        string `json:"port"`
	When        string `json:"when"`
	Constructor string `json:"constructor"`
	Argument    string `json:"argument,omitempty"`
}

func (s *OptionSequence) accepts(api, method, sig string) bool {
	name, ok := strings.CutPrefix(api, s.Package+".")
	if !ok {
		return true
	}
	var parameters, results []string
	if name == s.Receiver+"."+method {
		parameters = []string{"..." + s.Qualifier + "." + s.Element}
		results = []string{"[]*" + s.Qualifier + "." + s.Item, "error"}
	} else {
		i := slices.IndexFunc(s.Options, func(o OptionFactory) bool { return o.Constructor == name })
		if i < 0 {
			return true
		} // Other requirements, e.g. opening the parent.
		if arg := s.Options[i].Argument; arg != "" {
			parameters = []string{arg}
		}
		results = []string{s.Qualifier + "." + s.Element}
	}
	if len(sig) > 2048 {
		return false
	}
	expr, err := parser.ParseExpr(sig)
	fn, ok := expr.(*ast.FuncType)
	if err != nil || !ok {
		return false
	}
	matches := func(fields *ast.FieldList, want []string) bool {
		if fields.NumFields() != len(want) {
			return false
		}
		if fields == nil {
			return true
		}
		for _, f := range fields.List {
			for range max(1, len(f.Names)) {
				if types.ExprString(f.Type) != want[0] {
					return false
				}
				want = want[1:]
			}
		}
		return true
	}
	return matches(fn.Params, parameters) && matches(fn.Results, results)
}

func (r Route) checkOptionSequence() error {
	p := r.Runtime.Path
	s := p.Sequence
	if s == nil {
		return nil
	}
	if p.Invocation != nil || p.Choice != nil || !exported(p.Operation) || !exported(s.Receiver) || !exported(s.Item) || !exported(s.Element) || !token.IsIdentifier(s.Qualifier) || s.Qualifier == "_" || s.Package == "" || len(s.Package) > 192 || strings.ContainsAny(s.Package, " \t\n\r\x00") || len(s.Options) == 0 || len(s.Options) > 24 {
		return fmt.Errorf("invalid variadic SDK call")
	}
	evidence := func(symbol string) bool {
		return slices.ContainsFunc(p.Access, func(a PathAccess) bool { return a.API == s.Package+"."+symbol && a.Via == r.Action })
	}
	index := slices.IndexFunc(r.Decisions, func(d Decision) bool { return d.Role == s.Decision })
	if index < 0 || !evidence(s.Receiver+"."+p.Operation) {
		return fmt.Errorf("missing sequence decision or method evidence")
	}
	d := r.Decisions[index]
	if s.Decision == "" || d.Returns != "list<string>" || d.Throws || len(d.Types) != 1 || !strings.HasPrefix(d.Types[0], "@") || !exported(d.Types[0][1:]) {
		return fmt.Errorf("expected a record-to-option-list decision")
	}
	var fields []string
	for i, o := range s.Options {
		if !exported(o.Field) || !exported(o.Constructor) || !token.IsIdentifier(o.Port) || p.Ports[o.Port] == "" || !evidence(o.Constructor) || slices.ContainsFunc(s.Options[:i], func(other OptionFactory) bool {
			return other.Field == o.Field || other.Port == o.Port || other.Constructor == o.Constructor
		}) {
			return fmt.Errorf("invalid or ambiguous option factory %q", o.Constructor)
		}
		kind := r.Inputs[p.Ports[o.Port]]
		valid := false
		switch kind {
		case "bool":
			valid = o.Argument == "" && (o.When == "true" || o.When == "present")
		case "string":
			valid = o.Argument == "string" && o.When == "nonempty"
		case "duration":
			valid = o.Argument == "time.Duration" && o.When == "positive"
		case "i64":
			valid = o.Argument == "int" && o.When == "positive" || o.Argument == "uint" && o.When == "nonnegative"
		case "u64":
			valid = (o.Argument == "uint" || o.Argument == "uint64") && o.When == "positive"
		}
		if !valid {
			return fmt.Errorf("incompatible selector and constructor argument for %s", o.Constructor)
		}
		fields = append(fields, o.Port+":"+p.Ports[o.Port])
	}
	if !slices.Equal(d.Arguments, []string{"{" + strings.Join(fields, ",") + "}"}) {
		return fmt.Errorf("option sequence is disconnected from its parser inputs")
	}
	return nil
}
