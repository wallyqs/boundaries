package synthesis

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/wallyqs/boundaries.dev/internal/driverir"
	"github.com/wallyqs/boundaries.dev/internal/extensionir"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/proc"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const CatalogPath = "docs/EXECUTABLES.json"
const RoutesPath = "ir/interfaces.json"
const AcceptancePath = "ir/acceptance"
const EvidencePath = ".boundaries/acceptance"

// Catalog describes the whole public surface. Routes is also the on-disk
// shape used in an implementation, where only selected bindings are present.
type Catalog struct {
	Assessments      map[string]extensionir.Assessment   `json:"-"`
	AcquisitionCalls map[string]extensionir.Dependencies `json:"-"`
	Findings         map[string]driverir.Finding         `json:"-"`
	Inspections      map[string]*Inspection              `json:"-"`
	// Reconstructed from the pin. Never accept classifications from a driver response.
	Dependencies *DependencyPlan      `json:"-"`
	Hints        *DependencyIndex     `json:"-"`
	Version      int                  `json:"version"`
	Digest       string               `json:"oracle_digest"`
	Surface      string               `json:"surface"`
	Target       string               `json:"target"`
	Engine       string               `json:"engine"`
	Capabilities []Capability         `json:"capabilities,omitempty"`
	Offers       map[string]Offer     `json:"offers,omitempty"`
	FlagSources  []FlagSource         `json:"flag_sources,omitempty"`
	Projections  []ConsumerProjection `json:"consumer_projections,omitempty"`
	FlagPorts    []FlagPort           `json:"flag_ports,omitempty"`
	HostUses     map[string][]HostUse `json:"host_uses,omitempty"`
	Application  *Route               `json:"application,omitempty"`
	Routes       []Route              `json:"routes"`
}

// HostUse identifies a reachable call in the pinned program. It is
// evidence for planning only. A matching name never grants an effect.
type HostUse struct {
	CallSite
	API         string `json:"api"`
	Via         string `json:"via"`
	Capability  string `json:"capability,omitempty"`
	Signature   string `json:"signature,omitempty"`
	Supporting  bool   `json:"supporting,omitempty"`
	Callback    string `json:"callback,omitempty"`
	CallbackArg int    `json:"callback_argument,omitempty"`
}

type Route struct {
	Location
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Aliases      []string          `json:"aliases,omitempty"`
	Group        bool              `json:"group,omitempty"`
	Hidden       bool              `json:"hidden,omitempty"`
	Action       string            `json:"action,omitempty"`
	Declaration  *Location         `json:"declaration,omitempty"`
	Wrappers     []ActionWrapper   `json:"wrappers,omitempty"`
	Registration json.RawMessage   `json:"registration,omitempty"`
	Existing     string            `json:"existing,omitempty"`
	Scope        string            `json:"scope,omitempty"`
	Profile      string            `json:"profile,omitempty"`
	Runtime      *Runtime          `json:"runtime,omitempty"`
	Inputs       map[string]string `json:"inputs,omitempty"`
	Extensions   []FlagBinding     `json:"extensions,omitempty"`
	Decisions    []Decision        `json:"decisions,omitempty"`
	Observations []string          `json:"observations,omitempty"`
	Effects      []string          `json:"effects,omitempty"`
	Scenarios    []string          `json:"scenarios,omitempty"`
	Missing      []string          `json:"missing,omitempty"`
	FollowUp     []string          `json:"follow_up,omitempty"`
	// OracleRefs are attached only to the checked emitter request.
	OracleRefs []string `json:"oracle_refs,omitempty"`
}

// A decision is a runtime use of a checked IR function. Observations are
// deliberately separate. They establish behavior without granting effects.
type Decision struct {
	Role      string   `json:"role"`
	Symbol    string   `json:"symbol"`
	Function  string   `json:"function"`
	Arguments []string `json:"arguments"`
	Types     []string `json:"types"`
	Returns   string   `json:"returns"`
	Throws    bool     `json:"throws,omitempty"`
	Use       string   `json:"use"`
}

func (c *Catalog) Lookup(id string) *Route {
	if id == ApplicationID {
		return c.Application
	}
	for i := range c.Routes {
		if c.Routes[i].ID == id {
			return &c.Routes[i]
		}
	}
	return nil
}

func (r Route) Matches(focus string) bool {
	return Matches(Operation{Name: r.Name, Aliases: r.Aliases}, focus) || strings.EqualFold(focus, r.ID)
}

// Select walks command components in their registration scope. For example,
// "schema req" must not also schedule the top-level "request" operation.
// This also recognizes a group alias followed by a local action alias.
func (c Catalog) Select(focus string) map[string]bool {
	ids := make(map[string]bool)
	if c.Application != nil {
		if strings.EqualFold(strings.TrimSpace(focus), ApplicationID) {
			return map[string]bool{ApplicationID: true}
		}
		if Matches(Operation{Name: "application", Aliases: []string{"root", "entry point", "entrypoint", "binary"}}, focus) {
			ids[ApplicationID] = true
		}
	}
	selectRoute := func(r *Route) {
		if !r.Group {
			ids[r.ID] = true
			return
		}
		// A group has no executable of its own. Select its descendant
		// leaves, including nested commands, using the canonical path.
		for _, child := range c.Routes {
			if !child.Group && strings.HasPrefix(child.Name, r.Name+" ") {
				ids[child.ID] = true
			}
		}
	}
	paths := make(map[string]map[string]*Route)
	for i := range c.Routes {
		r := &c.Routes[i]
		if strings.EqualFold(r.ID, strings.TrimSpace(focus)) {
			clear(ids)
			selectRoute(r)
			return ids
		}
		if c.Surface != "cli" {
			if r.Matches(focus) {
				ids[r.ID] = true
			}
			continue
		}
		parent, leaf := "", r.Name
		if at := strings.LastIndexByte(r.Name, ' '); at >= 0 {
			parent, leaf = r.Name[:at], r.Name[at+1:]
		}
		if paths[parent] == nil {
			paths[parent] = map[string]*Route{}
		}
		for _, name := range append([]string{leaf}, r.Aliases...) {
			paths[parent][strings.ToLower(name)] = r
		}
	}
	words := focusWords(focus)
	for i := 0; i < len(words); i++ {
		r := paths[""][words[i]]
		if r == nil {
			continue
		}
		for r.Group && i+1 < len(words) {
			child := paths[r.Name][words[i+1]]
			if child == nil {
				break
			}
			r = child
			i++
		}
		selectRoute(r)
	}
	return ids
}

func (r Route) Functions() []string {
	names := make([]string, 0, len(r.Decisions))
	for _, decision := range r.Decisions {
		names = append(names, decision.Function)
	}
	return names
}

func (r Route) Check(b *ir.Bundle, target string) error {
	if r.Runtime != nil {
		if r.Profile != r.Runtime.Goal {
			return fmt.Errorf("%s requires its declared runtime goal", r.ID)
		}
		if err := r.CheckAdapter(r.Effects); err != nil {
			return fmt.Errorf("%s: %w", r.ID, err)
		}
	}
	if r.Group || r.Profile == "" || len(r.Missing) > 0 || len(r.Scenarios) == 0 || len(r.Decisions) == 0 && !r.DirectOutput() || len(r.Effects) == 0 || r.Source == "" || r.Line < 1 {
		return fmt.Errorf("%s needs a complete runtime binding and source evidence", r.ID)
	}
	used := map[string]bool{}
	for _, d := range r.AllDecisions() {
		if d.Role == "" || d.Use == "" || used[d.Role] || d.Symbol == "" || !strings.HasPrefix(d.Function, "@") || slices.Contains(r.Observations, d.Function) {
			return fmt.Errorf("%s requires a unique runtime decision for %s", r.ID, d.Function)
		}
		used[d.Role] = true
		f := b.Funcs[strings.TrimPrefix(d.Function, "@")]
		if f == nil || !f.Public() || f.Targets() != nil && !slices.Contains(f.Targets(), target) {
			return fmt.Errorf("%s needs IR %s on %s", r.ID, d.Function, target)
		}
		if len(f.Params) != len(d.Arguments) || len(f.Params) != len(d.Types) || f.Ret.String() != d.Returns || f.Throws != d.Throws {
			return fmt.Errorf("%s result or argument count does not match %s", r.ID, d.Function)
		}
		for i, param := range f.Params {
			if d.Arguments[i] == "" || param.Type.String() != d.Types[i] {
				return fmt.Errorf("%s parameter %s needs a mapped %s", d.Function, param.Name, param.Type.String())
			}
		}
	}
	return nil
}

func (c Catalog) Validate(digest string) error {
	if c.Version != 1 || c.Digest == "" || c.Digest != digest || c.Engine == "" || c.Target == "" || (len(c.Routes) == 0 && c.Application == nil) || len(c.Routes) > 10000 {
		return fmt.Errorf("invalid or stale executable inventory")
	}
	if a := c.Application; a != nil {
		if c.Surface != "cli" || a.ID != ApplicationID || a.Name == "" || a.Group || a.Line < 1 || !filepath.IsLocal(a.Source) || filepath.Clean(a.Source) != a.Source || a.Profile == "" || len(a.Registration) == 0 || a.Registration[0] != '{' || len(a.Decisions) != 0 {
			return fmt.Errorf("invalid application registration, expected a CLI entry point and declarative parser profile")
		}
	}
	seen := map[string]bool{ApplicationID: true}
	for _, r := range c.Routes {
		if r.ID == "" || r.Name == "" || seen[r.ID] || len(r.ID) > 512 {
			return fmt.Errorf("empty or duplicate operation %q", r.ID)
		}
		if r.Source != "" && (!filepath.IsLocal(r.Source) || filepath.Clean(r.Source) != r.Source) {
			return fmt.Errorf("invalid registration location for %s", r.ID)
		}
		seen[r.ID] = true
	}
	return nil
}

func ReadCatalog(path string) (*Catalog, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var result Catalog
	if err := StrictJSON(data, &result); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &result, nil
}

func StrictJSON(data []byte, dest any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(dest); err != nil {
		return err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return fmt.Errorf("expected one JSON document")
	}
	return nil
}

// Driver is the only entry point to a project's compiler and comparator.
// argv belongs to the manifest. Model input never becomes a process argument.
func Driver(ctx context.Context, m *manifest.Manifest, phase string, input, result any) error {
	if m.Synthesis == nil || m.Synthesis.Driver == nil || len(m.Synthesis.Driver.Argv) == 0 {
		return fmt.Errorf("configure synthesis.driver")
	}
	if !slices.Contains([]string{"inventory", "emit", "compare", "primitive"}, phase) {
		return fmt.Errorf("invalid synthesis driver phase %s", phase)
	}
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	spec := m.Synthesis.Driver
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := proc.Command(ctx, spec.Argv[0], append(slices.Clone(spec.Argv[1:]), phase)...)
	cmd.Dir = m.Path(spec.Dir)
	cmd.Env = append(m.OracleEnv(), extensionir.ResultPortEnv+"="+resultPortEnv(m))
	if phase == "compare" {
		cmd.Env = append(cmd.Env, fmt.Sprintf("BOUNDARIES_JOBS=%d", Jobs(ctx)))
	}
	if _, ok := result.(*InventoryResponse); phase == "inventory" && ok {
		cmd.Env = append(cmd.Env, "BOUNDARIES_INSPECTION_SCHEMA=1", "BOUNDARIES_DRIVER_IR=1", "BOUNDARIES_SCOPE_IR=1")
	}
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		text := strings.TrimSpace(stderr.String())
		return fmt.Errorf("synthesis driver %s: %w: %s", phase, err, text[:min(len(text), 4096)])
	}
	if len(out) > 24<<20 {
		return fmt.Errorf("oversized synthesis %s response", phase)
	}
	if err := StrictJSON(out, result); err != nil {
		return fmt.Errorf("synthesis driver %s: %w", phase, err)
	}
	return nil
}

type OutputFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}
