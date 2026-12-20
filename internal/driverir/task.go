package driverir

import (
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
)

// Site records both the declaration of the caller and the call expression.
// Neither a name match nor a line number alone is sufficient.
type Site struct {
	Source string `json:"source"`
	Decl   int    `json:"declaration"`
	Via    string `json:"via"`
	Line   int    `json:"line"`
	Call   string `json:"call"`
}

const (
	Ready       = "needs_driver"
	Review      = "needs_grant"
	Unobserved  = "needs_observer"
	Unavailable = "needs_operation"
	Accepted    = "verified"
)

// Requirement describes the missing behavior of an existing typed operation.
// Controller facts must be independent of any one caller's choice of flags.
type Requirement struct {
	Expansion *Expansion          `json:"expansion,omitempty"`
	Protocol  string              `json:"protocol"`
	API       string              `json:"api"`
	Signature string              `json:"signature"`
	Sites     []Site              `json:"sites"`
	Contract  Contract            `json:"contract"`
	State     string              `json:"state"`
	Reason    string              `json:"reason"`
	Next      string              `json:"next"`
	Tests     []string            `json:"tests"`
	Choices   map[string][]string `json:"field_candidates,omitempty"`
}
type Finding struct {
	Requirement
	Branch    string `json:"branch"`
	Installed string `json:"installed_sha256,omitempty"`
}
type Consumer struct {
	Command string `json:"command"`
	Branch  string `json:"branch"`
}
type Task struct {
	Requirement
	ID        string     `json:"id"`
	Pin       string     `json:"oracle_digest"`
	Evidence  string     `json:"evidence_sha256"`
	Consumers []Consumer `json:"consumers"`
	Installed string     `json:"installed_sha256,omitempty"`
}

// ID remains stable across permission changes. Evidence includes the authority,
// ABI, SDK and observations so withdrawn grants also invalidate failed attempts.
func (r Requirement) Key() string {
	return Hash([]any{r.Protocol, r.API, r.Signature, r.Contract.Decision, r.Sites})
}
func (r Requirement) Basis(pin string) string { return Hash([]any{ABI, pin, r}) }
func (r Requirement) Check() error {
	if r.API == "" || r.Signature == "" || r.Protocol == "" || len(r.Sites) == 0 || len(r.Sites) > 16 || r.Reason == "" || r.Next == "" {
		return fmt.Errorf("incomplete driver requirement")
	}
	if r.Contract.Decision == "" || r.Contract.Grant.Operation != r.API {
		return fmt.Errorf("driver contract does not describe the cited operation")
	}
	for i, site := range r.Sites {
		if !fs.ValidPath(site.Source) || site.Source == "." || strings.Contains(site.Source, "\\") ||
			site.Decl < 1 || site.Line < site.Decl || site.Via != r.Contract.Decision || site.Call == "" || slices.Contains(r.Sites[:i], site) {
			return fmt.Errorf("invalid or duplicate driver site %d", i+1)
		}
	}
	for i, test := range r.Tests {
		if strings.TrimSpace(test) == "" || slices.Contains(r.Tests[:i], test) {
			return fmt.Errorf("invalid or duplicate driver variation %d", i+1)
		}
	}
	switch r.State {
	case Ready:
		if _, err := r.Expansion.Compose(); err != nil {
			return err
		}
		if err := r.Contract.Check(); err != nil {
			return err
		}
		if len(r.Tests) < 2 {
			return fmt.Errorf("need at least two development variations")
		}
		if len(r.Choices) != len(r.Contract.Roles) {
			return fmt.Errorf("unresolved driver ports")
		}
		for _, name := range slices.Sorted(maps.Keys(r.Contract.Roles)) {
			p := r.Contract.Roles[name]
			fields := r.Choices[name]
			if len(fields) == 0 || len(fields) > 32 {
				return fmt.Errorf("invalid field choices for %s", name)
			}
			for i, path := range fields {
				if !validPath(path) || r.Contract.Schema[p.Side][path] != p.Type || slices.Contains(fields[:i], path) {
					return fmt.Errorf("invalid field %s for %s", path, name)
				}
			}
		}
	case Unobserved, Review, Unavailable:
	default:
		return fmt.Errorf("invalid requirement state")
	}
	return nil
}

type Installation struct {
	Lowering   []string `json:"lowering,omitempty"`
	ID         string   `json:"id"`
	Pin        string   `json:"oracle_digest"`
	Evidence   string   `json:"evidence_sha256"`
	Plan       Plan     `json:"plan"`
	Variations []string `json:"variations"`
}

// A stale fingerprint is a request to inspect a trusted compiler upgrade.
// It is never sufficient evidence to change an installation.
const StaleEvidence = "installed driver needs evidence recheck"

// Compile checks freshly derived evidence, including on
// cache hits and while regenerating source from published rules.
func (r Requirement) Compile(pin string, x Installation) (Program, error) {
	if err := r.Check(); err != nil {
		return Program{}, err
	}
	if r.State != Ready || !sha.MatchString(pin) || x.Pin != pin || x.ID != r.Key() {
		return Program{}, fmt.Errorf("stale or unauthorized driver")
	}
	if x.Evidence != r.Basis(pin) {
		return Program{}, fmt.Errorf("%s: stale or unauthorized driver", StaleEvidence)
	}
	if expected, err := r.Expansion.Compose(); err != nil || !slices.Equal(expected, x.Lowering) {
		return Program{}, fmt.Errorf("compiler extension does not cover the inspected requirements")
	}
	if len(x.Variations) < 2 || len(x.Variations) > 8 {
		return Program{}, fmt.Errorf("expected two to eight controlled input variations")
	}
	for i, v := range x.Variations {
		if !slices.Contains(r.Tests, v) || slices.Contains(x.Variations[:i], v) {
			return Program{}, fmt.Errorf("invalid input variation")
		}
	}
	for role, path := range x.Plan.Fields {
		if !slices.Contains(r.Choices[role], path) {
			return Program{}, fmt.Errorf("field %s was not observed for %s", path, role)
		}
	}
	return Compile(r.Contract, x.Plan)
}

// Recheck keeps the grant, SDK, pin, source sites, ports, steps and limits
// fixed. Only the compiler and independent observer fingerprints may change.
// The caller must rederive the whole binding and rerun the project gate.
func (r Requirement) Recheck(pin string, previous Contract, x Installation) (Installation, error) {
	old := r
	old.Contract.Evidence = previous.Evidence
	old.Contract.Grant.Observe = previous.Grant.Observe
	if Hash(old.Contract) != Hash(previous) {
		return Installation{}, fmt.Errorf("driver contract or authority changed")
	}
	if _, err := old.Compile(pin, x); err != nil {
		return Installation{}, fmt.Errorf("invalid previous driver: %w", err)
	}
	x.Evidence = r.Basis(pin)
	x.Plan.Basis = Hash(r.Contract)
	if _, err := r.Compile(pin, x); err != nil {
		return Installation{}, err
	}
	return x, nil
}

// Ref links a compiler rule to one checked installation without embedding a
// second copy of the executable plan in the rule.
type Ref struct {
	ID       string `json:"id"`
	Digest   string `json:"sha256"`
	Decision string `json:"decision"`
	Repeated bool   `json:"repeated,omitempty"`
}

func (r Ref) Valid() bool {
	return sha.MatchString(r.ID) && sha.MatchString(r.Digest) && r.Decision != ""
}

// Blockers preserves the original diagnosis when a different strategy
// can now handle it. Lead with a missing prerequisite on denied paths.
func (t Task) Blockers() []string {
	if t.State != Ready {
		return []string{t.Next, t.Reason}
	}
	if t.Expansion != nil {
		return []string{t.Reason, t.Next}
	}
	return []string{t.Next}
}
