// Package driverir checks a small, structured language for sequencing effects.
// Plans can select ports and a measured decision. They cannot describe a
// destination, run host code or mint a capability. The caller must supply a
// fresh, trusted Contract on every compilation.
package driverir

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

const Version = 1
const ABI = "bounded-read/1"

type Limits struct {
	DeadlineMS int `json:"deadline_ms"`
	Requests   int `json:"requests"`
	Bytes      int `json:"bytes"`
	Records    int `json:"records"`
}

func (b Limits) Within(max Limits) bool {
	return b.DeadlineMS > 0 && b.DeadlineMS <= max.DeadlineMS && b.Requests > 0 && b.Requests <= max.Requests &&
		b.Bytes > 0 && b.Bytes <= max.Bytes && b.Records > 0 && b.Records <= max.Records
}

// Grant comes exclusively from the trusted backend. Names are references,
// never arbitrary Go expressions. SDK identity includes the library versions
// and request/response types, endpoint identity and observed dispatch.
type Grant struct {
	Operation string `json:"operation"`
	SDK       string `json:"sdk"`
	Authority string `json:"authority_sha256"`
	Observe   string `json:"observer_sha256"`
	Ownership string `json:"ownership"`
	Release   string `json:"release"`
	Sink      string `json:"sink"`
	Limits    Limits `json:"limits"`
}

// A port binds a fixed role to one SDK field. The schema for each side is
// reflected by the backend. It includes collection traversal explicitly.
type Port struct {
	Side string `json:"side"`
	Type string `json:"type"`
}

// Contract is reconstructed from source and configuration. Schema describes
// the complete selectable surface. Roles are the typed slots required by the
// extracted branch, and do not encode the output of its decision.
type Contract struct {
	Grant    Grant                        `json:"grant"`
	Decision string                       `json:"decision"`
	Evidence string                       `json:"evidence_sha256"`
	Schema   map[string]map[string]string `json:"schema"`
	Roles    map[string]Port              `json:"ports"`
	Repeated bool                         `json:"repeated"`
}

// A single entry and one shared finally block make cleanup independent of
// whether decoding, the decision, iteration or the terminal failed.
type Step struct {
	Op      string `json:"op"`
	OnError string `json:"on_error,omitempty"`
}
type Plan struct {
	Version  int               `json:"version"`
	ABI      string            `json:"abi"`
	Basis    string            `json:"basis_sha256"`
	Read     string            `json:"read"`
	Decision string            `json:"decision"`
	Terminal string            `json:"terminal"`
	Steps    []Step            `json:"steps"`
	Fields   map[string]string `json:"fields"`
	Bounds   Limits            `json:"bounds"`
	Observe  []string          `json:"observe"`
	Finally  string            `json:"finally"`
}

func Hash(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

var ident = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z_0-9]*$`)
var sha = regexp.MustCompile(`^[0-9a-f]{64}$`)

func validPath(s string) bool {
	if len(s) > 256 {
		return false
	}
	for _, p := range strings.Split(s, ".") {
		if !ident.MatchString(strings.TrimSuffix(p, "[]")) {
			return false
		}
	}
	return true
}

func (c Contract) Check() error {
	g := c.Grant
	if g.Operation == "" || g.SDK == "" || !sha.MatchString(g.Authority) || !sha.MatchString(c.Evidence) || g.Sink == "" {
		return fmt.Errorf("needs grant, SDK and source evidence")
	}
	if !sha.MatchString(g.Observe) {
		return fmt.Errorf("needs independent observer")
	}
	if !(g.Ownership == "borrow" && g.Release == "return" || g.Ownership == "acquire" && g.Release == "close") {
		return fmt.Errorf("invalid resource ownership or cleanup")
	}
	if !g.Limits.Within(Limits{300000, 1024, 256 << 20, 1 << 20}) || c.Repeated && g.Limits.Requests < 2 {
		return fmt.Errorf("invalid resource limits")
	}
	if c.Decision == "" || len(c.Roles) == 0 || len(c.Roles) > 128 {
		return fmt.Errorf("missing typed decision")
	}
	for _, k := range slices.Sorted(maps.Keys(c.Roles)) {
		p := c.Roles[k]
		if !ident.MatchString(k) || (p.Side != "request" && p.Side != "reply") || p.Type == "" || !slices.Contains(slices.Collect(maps.Values(c.Schema[p.Side])), p.Type) {
			return fmt.Errorf("invalid %s port %s", p.Side, k)
		}
	}
	if c.Repeated && c.Roles["cursor"] != (Port{"request", "i64"}) {
		return fmt.Errorf("repeat requires a typed cursor")
	}
	return nil
}

func (c Contract) Sequence() []string {
	s := []string{c.Grant.Ownership, "read", "decode", "decide"}
	if c.Repeated {
		s = append(s, "advance")
	}
	return append(s, "emit")
}

func Observations() []string {
	return []string{"request", "reply", "stdout", "stderr", "status", "cleanup"}
}

// Assemble fills fixed references from the contract. Neither the plan nor the
// serialized references below are sufficient to authorize an effect.
func (c Contract) Assemble(ops []string, fields map[string]string, points []string) Plan {
	p := Plan{Version: Version, ABI: ABI, Basis: Hash(c), Read: c.Grant.Operation, Decision: c.Decision, Terminal: c.Grant.Sink, Fields: maps.Clone(fields), Bounds: c.Grant.Limits, Observe: slices.Clone(points), Finally: c.Grant.Release}
	if !c.Repeated {
		p.Bounds.Requests = 1
	}
	for i, op := range ops {
		failure := "finally"
		if i == 0 {
			failure = "abort"
		}
		p.Steps = append(p.Steps, Step{op, failure})
	}
	return p
}

// Program is sealed at compile time. Mutating an input plan after checking
// cannot change the program to be lowered by the trusted backend.
type Program struct {
	code   []byte
	bounds Limits
	loop   bool
}

func (p Program) Bytes() []byte { return slices.Clone(p.code) }

func Compile(c Contract, plan Plan) (Program, error) {
	var z Program
	if err := c.Check(); err != nil {
		return z, err
	}
	if plan.Version != Version || plan.ABI != ABI || plan.Basis != Hash(c) {
		return z, fmt.Errorf("stale driver, authority or evidence")
	}
	if plan.Read != c.Grant.Operation || plan.Decision != c.Decision || plan.Terminal != c.Grant.Sink {
		return z, fmt.Errorf("undeclared read, decision or terminal")
	}
	if !plan.Bounds.Within(c.Grant.Limits) || !c.Repeated && plan.Bounds.Requests != 1 || c.Repeated && plan.Bounds.Requests < 2 {
		return z, fmt.Errorf("invalid loop bounds")
	}
	seq := c.Sequence()
	if plan.Finally != c.Grant.Release || len(plan.Steps) != len(seq) {
		return z, fmt.Errorf("incomplete effect sequence or cleanup")
	}
	for i, op := range seq {
		fail := "finally"
		if i == 0 {
			fail = "abort"
		}
		if plan.Steps[i] != (Step{op, fail}) {
			return z, fmt.Errorf("step %d requires %s, on error %s", i+1, op, fail)
		}
	}
	if !slices.Equal(plan.Observe, Observations()) {
		return z, fmt.Errorf("incomplete observations")
	}
	if len(plan.Fields) != len(c.Roles) {
		return z, fmt.Errorf("incomplete port bindings")
	}
	for _, role := range slices.Sorted(maps.Keys(c.Roles)) {
		path := plan.Fields[role]
		port := c.Roles[role]
		if !validPath(path) || c.Schema[port.Side][path] != port.Type {
			return z, fmt.Errorf("port %s needs %s of type %s", role, port.Side, port.Type)
		}
	}
	code, err := json.Marshal(plan)
	if err != nil {
		return z, err
	}
	return Program{code, plan.Bounds, c.Repeated}, nil
}
