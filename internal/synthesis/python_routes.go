package synthesis

import (
	"fmt"
	"slices"
)

const PythonEngine = "python-positional-v1"

func PythonRoute(p PythonProgram, function string) (Route, error) {
	r := Route{
		Location: p.Location, ID: p.Operation, Name: p.Name, Action: p.ID, Declaration: &p.Location,
		Profile: PythonEngine, Inputs: map[string]string{}, Effects: []string{"python.call", "python.return"},
		Scope:     "Typed positional arguments and return value",
		Scenarios: []string{"development", "independent"},
	}
	if !PythonName(p.Name) || p.Name == "_core" || p.Name == "_builtins" || len(p.InputTypes) != len(p.Parameters) || len(p.InputTypes) == 0 || !WireType(p.OutputType) {
		return r, fmt.Errorf("incomplete measurement for %s", p.ID)
	}
	var args []string
	for i, name := range p.Parameters {
		if !PythonName(name) || name == "_core" || name == "_builtins" || !WireType(p.InputTypes[i]) || r.Inputs[name] != "" {
			return r, fmt.Errorf("invalid parameter mapping for %s", p.ID)
		}
		r.Inputs[name] = p.InputTypes[i]
		args = append(args, "argument."+name)
	}
	if p.Exception != "" {
		if !slices.Contains([]string{"ValueError", "IndexError", "ZeroDivisionError", "TypeError", "OverflowError"}, p.Exception) {
			return r, fmt.Errorf("unsupported Python exception %s", p.Exception)
		}
		r.Effects = append(r.Effects, "python.raise."+p.Exception)
		r.Scope += " including " + p.Exception
		r.Scenarios = append(r.Scenarios, "exception")
	}
	r.Decisions = []Decision{{Role: "call", Symbol: p.ID, Function: function, Arguments: args, Types: p.InputTypes, Returns: p.OutputType, Throws: p.Exception != "", Use: "return value or translate the measured exception"}}
	return r, nil
}

func PythonSurface(inv *Inventory, reg PythonRegistry, funcName func(string) string) (*Catalog, error) {
	cat := &Catalog{Version: 1, Engine: PythonEngine, Target: "python", Surface: "library", Digest: inv.Digest, Capabilities: PythonCatalog()}
	for _, o := range inv.Operations {
		if o.Language != "python" || o.Surface != "library" {
			continue
		}
		r := Route{ID: o.ID, Location: o.Location, Name: o.Name, Missing: []string{"python.call: " + o.Signature}}
		if len(o.Effects) > 0 || o.Uncertain != "" {
			r.Missing = []string{fmt.Sprintf("%s requires a separate capability for %v %s", o.Signature, o.Effects, o.Uncertain)}
		}
		if i := slices.IndexFunc(reg.Probes, func(p PythonProgram) bool { return p.Operation == o.ID }); i >= 0 {
			p := reg.Probes[i]
			if p.Location != o.Location || p.Name != o.Name || len(p.Parameters) != len(o.Inputs) {
				return nil, fmt.Errorf("stale registration for %s", o.ID)
			}
			for j, field := range o.Inputs {
				if p.Parameters[j] != field.Name {
					return nil, fmt.Errorf("stale argument mapping for %s", o.ID)
				}
			}
			var err error
			r, err = PythonRoute(p, "@"+funcName(p.ID))
			if err != nil {
				return nil, err
			}
		}
		cat.Routes = append(cat.Routes, r)
	}
	return cat, cat.Validate(inv.Digest)
}
