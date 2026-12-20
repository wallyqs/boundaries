package ir

import (
	"fmt"
	"strings"
)

// Kind is the kind of a Type.
type Kind int

const (
	KindBool Kind = iota + 1
	KindI64
	KindF64
	KindString
	KindBytes
	KindList
	KindOptional
	KindRecord
)

// Type is a BoundariesIR type. Scalars are bool, i64, f64, string and bytes;
// aggregates are list<T>, optional<T> (T itself not optional) and named
// records. There are no maps, no unions and no functions: a behaviour that
// needs them is modelled through records and lists, or through a host.
type Type struct {
	Kind Kind
	Elem *Type  // list and optional element
	Name string // record name
}

var (
	TBool   = &Type{Kind: KindBool}
	TI64    = &Type{Kind: KindI64}
	TF64    = &Type{Kind: KindF64}
	TString = &Type{Kind: KindString}
	TBytes  = &Type{Kind: KindBytes}
)

// ListOf returns list<elem>.
func ListOf(elem *Type) *Type { return &Type{Kind: KindList, Elem: elem} }

// OptionalOf returns optional<elem>.
func OptionalOf(elem *Type) *Type { return &Type{Kind: KindOptional, Elem: elem} }

// RecordType returns the named record type.
func RecordType(name string) *Type { return &Type{Kind: KindRecord, Name: name} }

func (t *Type) String() string {
	if t == nil {
		return "<unresolved>"
	}
	switch t.Kind {
	case KindBool:
		return "bool"
	case KindI64:
		return "i64"
	case KindF64:
		return "f64"
	case KindString:
		return "string"
	case KindBytes:
		return "bytes"
	case KindList:
		return "list<" + t.Elem.String() + ">"
	case KindOptional:
		return "optional<" + t.Elem.String() + ">"
	case KindRecord:
		return "@" + t.Name
	}
	return "?"
}

// Equal reports structural equality.
func (t *Type) Equal(o *Type) bool {
	if t == nil || o == nil {
		return t == o
	}
	if t.Kind != o.Kind {
		return false
	}
	switch t.Kind {
	case KindList, KindOptional:
		return t.Elem.Equal(o.Elem)
	case KindRecord:
		return t.Name == o.Name
	}
	return true
}

// IsScalar reports whether the type is one of the five scalars.
func (t *Type) IsScalar() bool {
	switch t.Kind {
	case KindBool, KindI64, KindF64, KindString, KindBytes:
		return true
	}
	return false
}

// IsNumeric reports i64 or f64.
func (t *Type) IsNumeric() bool { return t.Kind == KindI64 || t.Kind == KindF64 }

// IsSequence reports string, bytes or list: the types core.length and
// core.slice accept.
func (t *Type) IsSequence() bool {
	return t.Kind == KindString || t.Kind == KindBytes || t.Kind == KindList
}

// IsOrdered reports whether core.lt and friends accept the type.
func (t *Type) IsOrdered() bool {
	return t.Kind == KindI64 || t.Kind == KindF64 || t.Kind == KindString || t.Kind == KindBytes
}

// ParseType parses a type string such as "list<optional<@Version>>".
func ParseType(s string) (*Type, error) {
	s = strings.TrimSpace(s)
	p := &typeParser{s: s}
	t, err := p.parse()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.i != len(p.s) {
		return nil, fmt.Errorf("unexpected %q after type", p.s[p.i:])
	}
	return t, nil
}

type typeParser struct {
	s string
	i int
}

func (p *typeParser) skipSpace() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t') {
		p.i++
	}
}

func (p *typeParser) ident() string {
	start := p.i
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			p.i++
			continue
		}
		break
	}
	return p.s[start:p.i]
}

func (p *typeParser) parse() (*Type, error) {
	p.skipSpace()
	if p.i >= len(p.s) {
		return nil, fmt.Errorf("missing type")
	}
	if p.s[p.i] == '@' {
		p.i++
		name := p.ident()
		if name == "" {
			return nil, fmt.Errorf("missing record name after @")
		}
		return RecordType(name), nil
	}
	name := p.ident()
	switch name {
	case "bool":
		return TBool, nil
	case "i64":
		return TI64, nil
	case "f64":
		return TF64, nil
	case "string":
		return TString, nil
	case "bytes":
		return TBytes, nil
	case "list", "optional":
		p.skipSpace()
		if p.i >= len(p.s) || p.s[p.i] != '<' {
			return nil, fmt.Errorf("%s needs <element>", name)
		}
		p.i++
		elem, err := p.parse()
		if err != nil {
			return nil, err
		}
		p.skipSpace()
		if p.i >= len(p.s) || p.s[p.i] != '>' {
			return nil, fmt.Errorf("missing > after %s element", name)
		}
		p.i++
		if name == "list" {
			return ListOf(elem), nil
		}
		if elem.Kind == KindOptional {
			return nil, fmt.Errorf("optional<optional<...>> is not a type; an absent inner value would be indistinguishable from an absent outer one")
		}
		return OptionalOf(elem), nil
	case "":
		return nil, fmt.Errorf("unexpected %q in type", p.s[p.i:])
	}
	return nil, fmt.Errorf("unknown type %q (bool, i64, f64, string, bytes, list<T>, optional<T> or @Record)", name)
}
