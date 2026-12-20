package ircompat

import (
	"errors"
	"fmt"
	"slices"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/ir"
)

// CompileDriver sends a proposal through exactly the same path as an
// installed module. Assign real IR positions even when the input came from
// a prediction. The caller supplies a freshly inspected task.
func CompileDriver(t driverir.Task, x driverir.Installation) (driverir.Program, error) {
	file := "driver_" + t.ID + ".bir"
	m, err := encode(file, ID(x), &x)
	if err == nil {
		m, err = ir.ParseModule(file, ir.FormatModule(m))
	}
	if err != nil {
		return driverir.Program{}, driverError(t.Requirement, m, "driver.contract", err)
	}
	return LinkDriver(t.Pin, t.Requirement, m)
}

// LinkDriver has no transport. No effects can run until it returns a
// program. Require a current operation, independent source evidence and
// a verified resource contract in addition to structural validity.
func LinkDriver(pin string, r driverir.Requirement, m *ir.Module) (driverir.Program, error) {
	var zero driverir.Program
	v, err := Read(m)
	if err != nil {
		return zero, driverError(r, m, "driver.contract", err)
	}
	x, ok := v.(*driverir.Installation)
	if !ok {
		return zero, driverError(r, m, "oracle.driver", errors.New("need a driver installation"))
	}
	if r.State != driverir.Ready {
		return zero, driverError(r, m, "host.read", fmt.Errorf("%s unavailable (%s): %s. %s", r.API, r.State, r.Reason, r.Next))
	}
	if x.Pin != pin || x.ID != r.Key() {
		return zero, driverError(r, m, "oracle.driver", fmt.Errorf("stale pin or unrelated driver for %s", r.API))
	}
	if x.Evidence != r.Basis(pin) {
		return zero, driverError(r, m, "oracle.driver", errors.New(driverir.StaleEvidence))
	}
	if err := checkGrant(m, r.Contract); err != nil {
		return zero, driverError(r, m, driverSite(r, *x), err)
	}
	p, err := r.Compile(pin, *x)
	if err != nil {
		return zero, driverError(r, m, driverSite(r, *x), err)
	}
	return p, nil
}

// ImportDriver checks an installed command's driver against its
// content-addressed reference and the backend's reconstructed contract.
// The project still checks live permissions before executing the program.
func ImportDriver(file string, raw []byte, pin string, ref driverir.Ref, c driverir.Contract) (*ir.Module, *driverir.Installation, error) {
	m, err := parseLegacy(file, raw)
	if err != nil {
		return nil, nil, err
	}
	value, err := Read(m)
	if err != nil {
		return nil, nil, err
	}
	x, ok := value.(*driverir.Installation)
	if !ok || !ref.Valid() || x.Pin != pin || x.ID != ref.ID || driverir.Hash(x) != ref.Digest {
		return nil, nil, driverError(driverir.Requirement{Contract: c}, m, "oracle.driver", errors.New("stale driver or mismatched plan hash"))
	}
	if c.Repeated != ref.Repeated || c.Decision != ref.Decision {
		return nil, nil, driverError(driverir.Requirement{Contract: c}, m, "driver.contract", errors.New("driver does not match the emitted binding"))
	}
	if _, err := linkPlan(c, m, x.Plan); err != nil {
		return nil, nil, err
	}
	return m, x, nil
}

// LinkPlan checks a standalone plan before installation. It supplies no
// permission to publish or execute the result.
func LinkPlan(c driverir.Contract, m *ir.Module) (driverir.Program, error) {
	var zero driverir.Program
	v, err := Read(m)
	if err != nil {
		return zero, err
	}
	p, ok := v.(*driverir.Plan)
	if !ok {
		return zero, errors.New("driver.contract: expected a standalone plan")
	}
	return linkPlan(c, m, *p)
}

func linkPlan(c driverir.Contract, m *ir.Module, p driverir.Plan) (driverir.Program, error) {
	var out driverir.Program
	err := checkGrant(m, c)
	if err == nil {
		out, err = driverir.Compile(c, p)
	}
	if err != nil {
		r := driverir.Requirement{Contract: c}
		return driverir.Program{}, driverError(r, m, driverSite(r, driverir.Installation{Plan: p}), err)
	}
	return out, nil
}

func checkGrant(m *ir.Module, c driverir.Contract) error {
	graph, err := ir.Link(nil, m)
	if err != nil {
		return err
	}
	return graph.RequireEffects(m.Name, func(e ir.Effect) bool {
		return c.Grant.Authority != "" && (e.Operation == c.Grant.Operation || e.Operation == c.Grant.Sink)
	})
}

// Locate an existing verifier failure. These hints never replace its
// verdict, nor can a model-provided source location satisfy an obligation.
func driverSite(r driverir.Requirement, x driverir.Installation) string {
	c, p := r.Contract, x.Plan
	switch {
	case c.Grant.Authority == "" || p.Read != c.Grant.Operation:
		return "host.read"
	case c.Grant.Observe == "":
		return "oracle.observe"
	case p.Terminal != c.Grant.Sink:
		return "host.emit"
	case p.Decision != c.Decision:
		return "driver.decide"
	case !p.Bounds.Within(c.Grant.Limits) || c.Repeated != (p.Bounds.Requests > 1):
		return "driver.limits"
	case p.Finally != c.Grant.Release:
		if p.Finally == "close" {
			return "driver.close"
		}
		return "driver.return_borrow"
	}
	if p.Basis != driverir.Hash(c) {
		return "driver.contract"
	}
	for role, port := range c.Roles {
		path := p.Fields[role]
		if c.Schema[port.Side][path] != port.Type || r.Choices != nil && !slices.Contains(r.Choices[role], path) {
			return "driver.field"
		}
	}
	if want, err := r.Expansion.Compose(); err != nil || !slices.Equal(want, x.Lowering) {
		return "driver.lowering"
	}
	if len(x.Variations) > 0 {
		return "driver.variations"
	}
	return "driver.contract"
}

func driverError(r driverir.Requirement, m *ir.Module, op string, cause error) error {
	e := &ir.LinkError{Cause: cause, Op: op}
	if len(r.Sites) > 0 {
		s := r.Sites[0]
		e.Oracle = ir.Pos{File: s.Source, Line: s.Line, Col: 1}
	}
	if m != nil {
		e.Pos = m.Pos
		e.Chain = []string{m.Name}
		var at *ir.Error
		if errors.As(cause, &at) {
			e.Pos = at.Pos
		}
		if len(m.Decls) > 0 {
			if d, ok := m.Decls[0].(*ir.DialectDecl); ok && d != nil {
				for _, item := range d.Steps {
					if item == nil {
						continue
					}
					if at != nil {
						if item.Pos == at.Pos {
							e.Op = item.Op
							break
						}
						continue
					}
					if item.Op != op {
						continue
					}
					e.Pos = item.Pos
					if op != "driver.field" {
						break
					}
					role, _ := item.Arg("role")
					path, _ := item.Arg("path")
					port, ok := r.Contract.Roles[role.Text]
					if !ok || r.Contract.Schema[port.Side][path.Text] != port.Type || r.Choices != nil && !slices.Contains(r.Choices[role.Text], path.Text) {
						break
					}
				}
			}
		}
	}
	for _, step := range r.Sites {
		if step.Via != "" {
			e.Chain = append(e.Chain, step.Via)
			break
		}
	}
	return e
}
