package synthesis

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/ircompat"
	"github.com/wallyqs/boundaries.dev/ir"
)

// IndexDriverTasks joins a typed backend observation with two independent
// indexes: the source dependency graph and the checked host call inventory.
// Never schedule a method solely on a name match or an untrusted saved task.
func (c *Catalog) IndexDriverTasks(check func(CallSite) error) error {
	p := c.Dependencies
	if p != nil {
		// Never reuse a previous index if support disappeared or any of
		// the newly inspected references fail validation.
		p.Drivers = nil
	}
	if len(c.Findings) == 0 {
		return nil
	}
	if p == nil || p.Digest != c.Digest || check == nil {
		return fmt.Errorf("driver tasks need current dependency evidence")
	}
	byKey := map[string]*driverir.Task{}
	for _, id := range slices.Sorted(maps.Keys(c.Findings)) {
		f := c.Findings[id]
		r := c.Lookup(id)
		if r == nil || r.Group || r.Hidden || r.Declaration == nil || f.Branch == "" {
			return fmt.Errorf("unresolved driver consumer %s", id)
		}
		if err := f.Check(); err != nil {
			return fmt.Errorf("driver for %s: %w", id, err)
		}
		uses := p.For(id)
		for _, s := range f.Sites {
			site := CallSite{Location{s.Source, s.Line}, s.Call}
			if !strings.HasSuffix(f.API, "."+s.Call) ||
				!slices.ContainsFunc(c.HostUses[id], func(h HostUse) bool {
					return h.Via == s.Via && h.API == f.API && h.Signature == f.Signature && h.CallSite == site
				}) || !slices.ContainsFunc(uses, func(u DependencyUse) bool {
				return u.Caller == (ActionHelper{Location{s.Source, s.Decl}, s.Via}) && u.Site == site && u.API == f.API && u.Signature == f.Signature
			}) {
				return fmt.Errorf("driver for %s cites unrelated source %s:%d", id, s.Source, s.Line)
			}
			if err := check(site); err != nil {
				return fmt.Errorf("driver for %s: %w", id, err)
			}
		}
		key := f.Key()
		o, offered := c.Offers[id]
		if f.Installed != "" {
			if !offered || f.State != driverir.Ready || o.Rows == nil || o.Rows.Flow == nil ||
				*o.Rows.Flow != (driverir.Ref{ID: key, Digest: f.Installed, Decision: f.Contract.Decision, Repeated: f.Contract.Repeated}) || !o.Rows.Flow.Valid() {
				return fmt.Errorf("unverified driver installation for %s", id)
			}
		} else if offered || r.Runtime != nil {
			return fmt.Errorf("conflicting driver for %s", id)
		}
		if byKey[key] == nil {
			byKey[key] = &driverir.Task{ID: key, Pin: c.Digest, Evidence: f.Basis(c.Digest), Requirement: f.Requirement, Installed: f.Installed}
		}
		t := byKey[key]
		if t.Evidence != f.Basis(c.Digest) || t.Installed != f.Installed {
			return fmt.Errorf("conflicting driver sources for %s", id)
		}
		t.Consumers = append(t.Consumers, driverir.Consumer{Command: id, Branch: f.Branch})
	}
	for _, id := range slices.Sorted(maps.Keys(byKey)) {
		p.Drivers = append(p.Drivers, *byKey[id])
	}
	return nil
}

// PendingDriver is a display hint for one consumer of an indexed task.
// Only IndexDriverTasks can authorize a job from a fresh inspection.
func (idx *DependencyIndex) PendingDriver(pin, command string) *driverir.Task {
	if t := idx.DriverFinding(pin, command); t != nil && t.State == driverir.Ready {
		return t
	}
	return nil
}

// DriverFinding includes diagnostics that do not authorize synthesis.
// In particular a denied or unobservable operation is never a pending job.
func (idx *DependencyIndex) DriverFinding(pin, command string) *driverir.Task {
	if idx == nil || pin == "" {
		return nil
	}
	for i := range idx.Drivers {
		t := &idx.Drivers[i]
		if t.Pin != pin || t.Installed != "" ||
			!slices.ContainsFunc(t.Consumers, func(c driverir.Consumer) bool { return c.Command == command }) {
			continue
		}
		if t.ID == t.Key() && t.Evidence == t.Basis(pin) && t.Check() == nil {
			return t
		}
	}
	return nil
}

func (p *RowRead) checkDriver(root, pin string) error {
	_, err := p.DriverAttestation(root, pin)
	return err
}

// DriverAttestation is recorded beside the source, artifact and receipt
// hashes. Resolve it from the installed plan on every audit, never from
// the planner's status or its restart checkpoint.
type DriverAttestation struct {
	ID           string `json:"id"`
	ABI          string `json:"abi"`
	Evidence     string `json:"evidence_sha256"`
	Installation string `json:"installation_sha256"`
	Plan         string `json:"plan_sha256"`
	SDK          string `json:"sdk"`
	Authority    string `json:"grant_sha256"`
	Observer     string `json:"observer_sha256"`
	Operation    string `json:"operation"`
}

func (p *RowRead) DriverAttestation(root, pin string) (*DriverAttestation, error) {
	return p.linkDriver(root, pin, nil)
}

func (p *RowRead) linkDriver(root, pin string, modules map[string]*ir.Module) (*DriverAttestation, error) {
	if p == nil || p.Flow == nil {
		return nil, nil
	}
	f := p.Flow
	if !f.Valid() || p.Method == "" || p.Reply != nil || p.Choice != nil || p.Wrapper == nil {
		return nil, fmt.Errorf("invalid effect plan reference")
	}
	name := filepath.Join(root, "compiler", "drivers", f.ID+".json")
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, fmt.Errorf("invalid driver file")
	}
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	if len(raw) > 1<<20 {
		return nil, fmt.Errorf("invalid driver size")
	}
	var header struct {
		Contract driverir.Contract
		Plan     driverir.Plan
	}
	if err := json.Unmarshal([]byte(p.Paths["config"]), &header); err != nil {
		return nil, err
	}
	module, x, err := ircompat.ImportDriver(name, raw, pin, *f, header.Contract)
	if err != nil {
		return nil, err
	}
	if driverir.Hash(header.Plan) != driverir.Hash(x.Plan) || !strings.HasSuffix(header.Plan.Read, "."+p.Method) {
		return nil, fmt.Errorf("driver does not match the emitted binding")
	}
	if modules != nil {
		modules[module.Name] = module
	}
	grant := header.Contract.Grant
	return &DriverAttestation{ID: x.ID, ABI: x.Plan.ABI, Evidence: x.Evidence, Installation: f.Digest, Plan: driverir.Hash(x.Plan), SDK: grant.SDK, Authority: grant.Authority, Observer: grant.Observe, Operation: grant.Operation}, nil
}
