package ircompat

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"github.com/wallyqs/boundaries.dev/ir"
)

// ResolveExtension reconstructs the compatibility view from checked IR,
// including every shared library member. Never open a path selected by an
// instruction. The owner resolves validated content IDs within its store.
func ResolveExtension(m *ir.Module, resolve func(id string) ([]byte, error)) (*extensionir.Bundle, error) {
	v, err := Read(m)
	if err != nil {
		return nil, err
	}
	if _, ok := v.(*extensionir.Bundle); !ok {
		return nil, errors.New("extension.match: need an extension index")
	}
	index, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	modules := []*ir.Module{m}
	total := 0
	bundle, err := extensionir.ResolveBundle(index, func(id string) ([]byte, error) {
		if resolve == nil {
			return nil, fmt.Errorf("extension.require: missing resolver for @procedure_%s", id)
		}
		raw, err := resolve(id)
		if err != nil {
			return nil, err
		}
		total += len(raw)
		if len(raw) > 4<<20 || total > 16<<20 {
			return nil, errors.New("external procedure size exceeded")
		}
		member, err := Import("reductions/"+id+".json", raw)
		if err != nil {
			return nil, err
		}
		if member.Name != "procedure_"+id {
			return nil, fmt.Errorf("extension.require: stale procedure reference %s", id)
		}
		modules = append(modules, member)
		return Export(member)
	})
	if err != nil {
		return nil, err
	}
	if _, err := ir.Link(nil, modules...); err != nil {
		return nil, err
	}
	return bundle, nil
}
