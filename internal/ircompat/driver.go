package ircompat

import (
	"fmt"
	"maps"
	"slices"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/ir"
)

// DriverOperation is the single mapping used by the compatibility reader's
// inverse and the worker's typed proposal vocabulary. A known name still
// needs the current contract, including ownership and cleanup.
func DriverOperation(step string) string {
	switch step {
	case "read", "emit":
		return "host." + step
	case "borrow", "acquire", "decode", "decide", "advance", "close":
		return "driver." + step
	case "return":
		return "driver.return_borrow"
	}
	return ""
}

func (w *writer) driver(x driverir.Installation) {
	p := x.Plan
	name := x.ID
	if name == "" {
		name = driverir.Hash(p)
	}
	w.begin(ir.DriverPhase, "driver_"+name)
	if x.ID != "" {
		w.add("oracle.driver", x.ID, x.Pin, x.Evidence)
	}
	w.add("driver.contract", p.Version, p.ABI, p.Basis)
	w.record("driver.limits", p.Bounds)
	for _, role := range slices.Sorted(maps.Keys(p.Fields)) {
		w.add("driver.field", role, p.Fields[role])
	}
	for _, s := range p.Steps {
		switch s.Op {
		case "read":
			w.add(DriverOperation(s.Op), p.Read, s.OnError)
		case "emit":
			w.add(DriverOperation(s.Op), p.Terminal, s.OnError)
		case "decide":
			w.add(DriverOperation(s.Op), p.Decision, s.OnError)
		case "borrow", "acquire", "decode", "advance":
			w.add(DriverOperation(s.Op), s.OnError)
		default:
			w.err = fmt.Errorf("unsupported driver step %q", s.Op)
			return
		}
	}
	switch p.Finally {
	case "return", "close":
		w.add(DriverOperation(p.Finally))
	default:
		w.err = fmt.Errorf("driver needs cleanup, found %q", p.Finally)
		return
	}
	w.add("oracle.observe", p.Observe)
	if x.ID != "" {
		w.add("driver.variations", x.Variations)
		if len(x.Lowering) > 0 {
			w.add("driver.lowering", x.Lowering)
		}
	}
}

func (r *reader) driver(installed bool) (driverir.Installation, error) {
	var x driverir.Installation
	if installed {
		s := r.require("oracle.driver")
		x.ID, x.Pin, x.Evidence = s.text("id"), s.text("oracle_digest"), s.text("evidence_sha256")
	}
	p := &x.Plan
	contract := r.require("driver.contract")
	p.Version, p.ABI, p.Basis = contract.number("version"), contract.text("abi"), contract.text("basis_sha256")
	if p.Version != driverir.Version || p.ABI != driverir.ABI {
		r.fail(contract.Pos, "driver.contract: unsupported version %d or ABI %q", p.Version, p.ABI)
	}
	limitsPos := contract.Pos
	if r.peek() == "driver.limits" {
		limitsPos = r.d.Steps[r.index].Pos
	}
	r.record("driver.limits", &p.Bounds)
	p.Fields = map[string]string{}
	for r.peek() == "driver.field" {
		s := r.require("driver.field")
		role, path := s.text("role"), s.text("path")
		if role == "" || path == "" || p.Fields[role] != "" {
			r.fail(s.Pos, "driver.field: missing or duplicate role %q", role)
		}
		p.Fields[role] = path
	}
	take := func(name, op, onError string) step {
		s := r.require(name)
		if s.text("on_error") != onError {
			r.fail(s.Pos, "%s needs on_error = %q", name, onError)
		}
		p.Steps = append(p.Steps, driverir.Step{Op: op, OnError: onError})
		return s
	}
	borrow := r.peek() == "driver.borrow"
	if borrow {
		take("driver.borrow", "borrow", "abort")
	} else {
		take("driver.acquire", "acquire", "abort")
	}
	p.Read = take("host.read", "read", "finally").text("api")
	take("driver.decode", "decode", "finally")
	p.Decision = take("driver.decide", "decide", "finally").text("symbol")
	paginated := r.peek() == "driver.advance"
	if paginated {
		take("driver.advance", "advance", "finally")
	}
	p.Terminal = take("host.emit", "emit", "finally").text("sink")
	if borrow {
		r.require("driver.return_borrow")
		p.Finally = "return"
	} else {
		r.require("driver.close")
		p.Finally = "close"
	}
	observe := r.require("oracle.observe")
	p.Observe = observe.list("requires")
	if !slices.Equal(p.Observe, driverir.Observations()) {
		r.fail(observe.Pos, "oracle.observe must require the independent request, reply, stdout, stderr, status and cleanup checks")
	}
	if installed {
		v := r.require("driver.variations")
		x.Variations = v.list("names")
		if len(x.Variations) < 2 || len(x.Variations) > 8 {
			r.fail(v.Pos, "driver.variations requires two to eight controlled inputs")
		}
		for i, name := range x.Variations {
			if name == "" || slices.Contains(x.Variations[:i], name) {
				r.fail(v.Pos, "driver.variations has an empty or duplicate input")
			}
		}
		if r.peek() == "driver.lowering" {
			x.Lowering = r.require("driver.lowering").list("steps")
		}
	}
	if p.Read == "" || p.Decision == "" || len(p.Fields) == 0 {
		r.fail(contract.Pos, "driver.contract needs read and decision references and field bindings")
	}
	// Only positivity and traversal shape are intrinsic. Compile applies
	// the independently supplied backend limits before execution.
	b := p.Bounds
	if b.DeadlineMS <= 0 || b.Bytes <= 0 || b.Records <= 0 || !paginated && b.Requests != 1 || paginated && b.Requests < 2 {
		r.fail(limitsPos, "driver.limits: invalid operation budget or missing bounded advance")
	}
	return x, r.end()
}
