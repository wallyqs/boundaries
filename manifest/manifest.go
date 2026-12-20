// Package manifest reads and writes boundaries.json, the project manifest
// that names the oracle, the IR root, the fixtures, the targets and the
// commands a project supplies where the harness delegates to it.
package manifest

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// FileName is the manifest's file name at the project root.
const FileName = "boundaries.json"

// Manifest is the project manifest.
type Manifest struct {
	Version        int               `json:"version"`
	Name           string            `json:"name"`
	PackageVersion string            `json:"package_version"`
	IR             IR                `json:"ir"`
	Oracle         Oracle            `json:"oracle"`
	Targets        map[string]Target `json:"targets"`
	// Compiler, when set, replaces the built-in compiler: boundaries compile
	// runs this command instead, as nq, sumi and zizek would. The command
	// receives --check as its last argument for a drift check.
	Compiler  *Command   `json:"compiler,omitempty"`
	Goal      *Goal      `json:"goal,omitempty"`
	Synthesis *Synthesis `json:"synthesis,omitempty"`

	root string
}

// Synthesis separates read-only discovery from permission to execute
// a trusted oracle or a project-owned synthesis driver.
type Synthesis struct {
	// LocalByDefault disables implicit provider selection for work and code.
	// An explicit --model still takes precedence.
	LocalByDefault bool `json:"local_by_default,omitempty"`
	// An automatically installed adapter needs a local decision for the
	// current pin. An adapter in version control cannot grant permission.
	RequireApproval bool     `json:"require_measurement_approval,omitempty"`
	Discover        bool     `json:"discover,omitempty"`
	Python          bool     `json:"python,omitempty"`
	Driver          *Command `json:"driver,omitempty"`
	Binary          *Binary  `json:"binary,omitempty"`
}

// Binary opts a trusted CLI project into process-level comparison. Only the
// manifest supplies additional argv. Neither discovery nor model proposals
// can arrange for an arbitrary command to run.
type Binary struct {
	DriverSDKUpdates []DriverSDKUpdate `json:"driver_sdk_updates,omitempty"`
	// AffectedFirst opts a compatible driver into development case
	// ordering hints. It never reduces the cases required for a receipt.
	AffectedFirst bool         `json:"affected_first,omitempty"`
	Artifact      string       `json:"artifact"`
	OracleName    string       `json:"oracle_name,omitempty"`
	OracleBuild   []string     `json:"oracle_build"`
	Cases         []BinaryCase `json:"cases,omitempty"`
	Shell         *GoShell     `json:"shell_provenance,omitempty"`
}

// DriverSDKUpdate is a one-way allowance for an installed driver's exact
// SDK fingerprints. It cannot grant a call, alter limits or select a plan.
type DriverSDKUpdate struct {
	Driver string `json:"driver"`
	From   string `json:"from"`
	To     string `json:"to"`
}

func (b *Binary) validSDKUpdates() bool {
	if len(b.DriverSDKUpdates) > 64 {
		return false
	}
	seen := map[[2]string]bool{}
	for _, v := range b.DriverSDKUpdates {
		key := [2]string{v.Driver, v.From}
		if seen[key] || v.From == v.To {
			return false
		}
		seen[key] = true
		for _, d := range []string{v.Driver, v.From, v.To} {
			if len(d) != 64 || strings.ToLower(d) != d {
				return false
			}
			if _, err := hex.DecodeString(d); err != nil {
				return false
			}
		}
	}
	return true
}

// GoShell describes the trusted Go CLI emitter. Selectors are host
// implementation witnesses, never code to execute or model inputs.
type GoShell struct {
	Generated string              `json:"generated"`
	Entry     string              `json:"entry"`
	Dispatch  string              `json:"dispatch"`
	Prefix    string              `json:"handler_prefix"`
	Hosts     map[string][]string `json:"host_calls"`
}

func (m *Manifest) GoShell() *GoShell {
	if m.Synthesis == nil || m.Synthesis.Binary == nil {
		return nil
	}
	return m.Synthesis.Binary.Shell
}

type BinaryCase struct {
	ID   string   `json:"id"`
	Args []string `json:"args"`
}

// IR locates the IR and its fixtures, relative to the project root.
type IR struct {
	Root        string `json:"root"`
	Conformance string `json:"conformance"`
	Spec        string `json:"spec"`
	// Ownership is the decision ownership ledger; ir/ownership.json when
	// empty.
	Ownership string `json:"ownership,omitempty"`
}

// MaxProjectionRows bounds a complete source-derived matrix, including
// independent cases. Each adapter process still handles at most 16 rows.
const MaxProjectionRows = 128

// Oracle describes the read-only reference implementation.
type Oracle struct {
	Name string `json:"name"`
	// Repo is the URL to clone; empty when the checkout is supplied by hand.
	Repo string `json:"repo,omitempty"`
	// Path is the checkout directory, relative to the project root.
	Path string `json:"path"`
	// Ref is the branch, tag or commit to check out.
	Ref string `json:"ref,omitempty"`
	// Pin is the file recording which oracle the fixtures were measured from.
	Pin string `json:"pin"`
	// Measure runs the extractor: a program that executes the oracle and
	// writes fixtures under ir.conformance. It must never read the IR.
	Measure *Command `json:"measure,omitempty"`
	// Probe measures one inventory symbol. Its last argument is the symbol
	// ID. Stdin supplies JSON argument rows and stdout supplies outcomes.
	Probe *Command `json:"probe,omitempty"`
	// ProbeParallelism opts into parallel remeasurement of independent
	// fixture files. Single-symbol probing is always sequential.
	ProbeParallelism int `json:"probe_parallelism,omitempty"`
	// ProjectionRows opts in to larger deterministic action probes and fixture replay.
	ProjectionRows int `json:"projection_rows,omitempty"`
	// BuildGoProbe compiles a local go run adapter once per multi-file replay.
	BuildGoProbe bool `json:"build_go_probe,omitempty"`
	// Inventory lists the oracle's public surface for the contract.
	Inventory *Inventory `json:"inventory,omitempty"`
}

// Command is an argv to run from a directory relative to the project root.
type Command struct {
	Argv []string `json:"argv"`
	Dir  string   `json:"dir,omitempty"`
}

// GoProbeCommands separates the adapter build from its arguments. Accept
// only a single local package and flags shared by go run and go build.
func (o Oracle) GoProbeCommands(output string) (build, run []string, err error) {
	invalid := fmt.Errorf("oracle.build_go_probe requires go run with one local package and supported build flags")
	if o.Probe == nil || len(o.Probe.Argv) < 3 || o.Probe.Argv[0] != "go" || o.Probe.Argv[1] != "run" {
		return nil, nil, invalid
	}
	args := o.Probe.Argv[2:]
	for i, arg := range args {
		switch arg {
		case "-trimpath", "-buildvcs=false", "-mod=readonly", "-mod=vendor":
			continue
		}
		if arg != "." && (!strings.HasPrefix(arg, "./") || !filepath.IsLocal(arg) || strings.Contains(arg, "...") || strings.HasSuffix(arg, ".go")) {
			return nil, nil, invalid
		}
		build = append([]string{"go", "build", "-o", output}, args[:i+1]...)
		run = append([]string{output}, args[i+1:]...)
		return build, run, nil
	}
	return nil, nil, invalid
}

// Goal defines the project-owned command that can address a blocked goal.
// The command receives a JSON blocker on stdin.
type Goal struct {
	Repair        *Command       `json:"repair,omitempty"`
	AdapterRepair *AdapterRepair `json:"adapter_repair,omitempty"`
	// ReviewPaths adds Go sources and upstream tests to roadmap review.
	// These patterns never expand the set of executable discovery probes.
	ReviewPaths []string `json:"review_paths,omitempty"`
	// ReviewWhenBlocked lets continuous roadmap work inspect unreviewed
	// source and watch for new support when no probe is eligible.
	ReviewWhenBlocked bool `json:"review_when_blocked,omitempty"`
	// RequireCapabilitySupport keeps continuous reviews on shared work
	// the configured driver can measure. Explicit planning remains advisory.
	RequireCapabilitySupport bool `json:"require_capability_support,omitempty"`
	// ExtendProbes allows roadmap work to check a previously extracted
	// binding when its adapter offers a strict superset of measured inputs.
	ExtendProbes bool `json:"extend_probes,omitempty"`
}

// AdapterRepair opts into model-proposed edits to existing adapter files.
// Support files are copied alongside them so the staged commands can run.
type AdapterRepair struct {
	Edit      []string `json:"edit"`
	Support   []string `json:"support,omitempty"`
	ReadOnly  []string `json:"read_only,omitempty"`
	Prepare   *Command `json:"prepare,omitempty"`
	Preflight *Command `json:"preflight,omitempty"`
	Design    *Command `json:"design,omitempty"`
	Discover  *Command `json:"discover,omitempty"`
}

// Inventory configures the contract inventory.
type Inventory struct {
	// Kind is "go" for the built-in Go package inventory, or "command".
	Kind string `json:"kind"`
	// Package is the directory of the Go package to inventory, relative to
	// the project root, when Kind is "go".
	Package string `json:"package,omitempty"`
	// Command prints the inventory as JSON when Kind is "command".
	Command *Command `json:"command,omitempty"`
	// Contract is the reviewed contract file.
	Contract string `json:"contract"`
}

// Target is one generated package.
type Target struct {
	Package string `json:"package"`
	Module  string `json:"module"`
	Ident   string `json:"ident"`
}

// Root returns the project root the manifest was loaded from.
func (m *Manifest) Root() string { return m.root }

// Path resolves a manifest-relative path against the project root.
func (m *Manifest) Path(rel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	return filepath.Join(m.root, rel)
}

// OracleEnv supplies paths to project-owned adapters and keeps model
// credentials out of their environment.
func (m *Manifest) OracleEnv() []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "OPENAI_API_KEY", "FIREWORKS_API_KEY", "ANTHROPIC_API_KEY", "BOUNDARIES_ROOT", "BOUNDARIES_ORACLE", "BOUNDARIES_RESULT_PORTS":
			continue
		}
		env = append(env, entry)
	}
	return append(env, "BOUNDARIES_ROOT="+m.Root(), "BOUNDARIES_ORACLE="+m.Path(m.Oracle.Path))
}

// TargetNames lists the targets in a stable order.
func (m *Manifest) TargetNames() []string {
	var out []string
	for n := range m.Targets {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Find locates the manifest by walking up from dir.
func Find(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for {
		candidate := filepath.Join(abs, FileName)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return "", fmt.Errorf("no %s found in %s or any parent; run `boundaries init` to create a project", FileName, dir)
		}
		abs = parent
	}
}

// Load reads the manifest at path (a file or a directory holding one).
func Load(path string) (*Manifest, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		path = filepath.Join(path, FileName)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := &Manifest{}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	m.root, _ = filepath.Abs(filepath.Dir(path))
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return m, nil
}

// Save writes the manifest to its root.
func (m *Manifest) Save() error {
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(m.root, FileName), append(data, '\n'), 0o644)
}

// SetRoot binds a manifest built in memory to a directory.
func (m *Manifest) SetRoot(root string) { m.root, _ = filepath.Abs(root) }

// Validate checks the manifest's shape.
func (m *Manifest) Validate() error {
	var problems []string
	if m.Version != 1 {
		problems = append(problems, fmt.Sprintf("version must be 1, found %d", m.Version))
	}
	if m.Name == "" {
		problems = append(problems, "name is required")
	}
	if s := m.Synthesis; s != nil {
		if b := s.Binary; b != nil {
			if !b.validSDKUpdates() {
				problems = append(problems, "synthesis.binary.driver_sdk_updates needs at most 64 unambiguous driver, from and to SHA-256 digests")
			}
			if s := b.Shell; s != nil {
				_, goTarget := m.Targets["go"]
				if !filepath.IsLocal(s.Generated) || filepath.Clean(s.Generated) != s.Generated ||
					!strings.HasSuffix(s.Generated, "_gen.go") || s.Entry == "" || s.Dispatch == "" || s.Prefix == "" || len(s.Hosts) == 0 ||
					m.Synthesis.Driver == nil || !goTarget {
					problems = append(problems, "synthesis.binary.shell_provenance needs a Go driver, generated file, entry, dispatch, handler prefix and host calls")
				}
			}
			if b.OracleName != "" && (filepath.Base(b.OracleName) != b.OracleName || !filepath.IsLocal(b.OracleName) || b.OracleName == ".") {
				problems = append(problems, "synthesis.binary.oracle_name must be a filename")
			}
			if !filepath.IsLocal(b.Artifact) || filepath.Clean(b.Artifact) != b.Artifact || filepath.Dir(b.Artifact) != "bin" {
				problems = append(problems, "synthesis.binary.artifact must name a file directly under bin/")
			}
			if len(b.OracleBuild) < 2 || b.OracleBuild[0] == "" || !slices.Contains(b.OracleBuild[1:], "{output}") {
				problems = append(problems, "synthesis.binary.oracle_build requires an executable and an {output} argument")
			}
			if len(b.Cases) > 128 {
				problems = append(problems, "synthesis.binary supports at most 128 extra cases")
			}
			seen := map[string]bool{}
			for _, c := range b.Cases {
				if strings.TrimSpace(c.ID) == "" || seen[c.ID] || len(c.Args) == 0 {
					problems = append(problems, "synthesis.binary cases need unique IDs and nonempty args")
				}
				seen[c.ID] = true
			}
		}
		if s.Driver != nil && len(s.Driver.Argv) == 0 {
			problems = append(problems, "synthesis.driver requires argv")
		}
		if !filepath.IsLocal(m.Oracle.Path) || !filepath.IsLocal(m.Oracle.Pin) || filepath.Clean(m.Oracle.Path) == "." {
			problems = append(problems, "synthesis needs project-relative oracle.path and oracle.pin")
		}
	}
	if m.IR.Root == "" {
		problems = append(problems, "ir.root is required")
	}
	if m.IR.Conformance == "" {
		problems = append(problems, "ir.conformance is required")
	}
	if m.Oracle.Name == "" {
		problems = append(problems, "oracle.name is required")
	}
	if m.Oracle.Path == "" {
		problems = append(problems, "oracle.path is required")
	}
	if m.Oracle.Pin == "" {
		problems = append(problems, "oracle.pin is required")
	}
	if len(m.Targets) == 0 {
		problems = append(problems, "at least one target is required")
	}
	for name, t := range m.Targets {
		if !KnownTarget(name) {
			problems = append(problems, fmt.Sprintf("targets.%s: unknown target (known: %s)", name, strings.Join(KnownTargets, ", ")))
		}
		if t.Package == "" || t.Module == "" || t.Ident == "" {
			problems = append(problems, fmt.Sprintf("targets.%s: package, module and ident are required", name))
		}
	}
	if m.Oracle.Inventory != nil {
		inv := m.Oracle.Inventory
		switch inv.Kind {
		case "go":
			if inv.Package == "" {
				problems = append(problems, "oracle.inventory.package is required for kind go")
			}
		case "command":
			if inv.Command == nil || len(inv.Command.Argv) == 0 {
				problems = append(problems, "oracle.inventory.command is required for kind command")
			}
		default:
			problems = append(problems, fmt.Sprintf("oracle.inventory.kind must be go or command, found %q", inv.Kind))
		}
		if inv.Contract == "" {
			problems = append(problems, "oracle.inventory.contract is required")
		}
	}
	if m.Oracle.Probe != nil && (len(m.Oracle.Probe.Argv) == 0 || m.Oracle.Inventory == nil) {
		problems = append(problems, "oracle.probe requires argv and oracle.inventory")
	}
	if n := m.Oracle.ProbeParallelism; n < 0 || n > 4 || (n > 0 && m.Oracle.Probe == nil) {
		problems = append(problems, "oracle.probe_parallelism requires a probe and a value between 0 and 4")
	}
	if n := m.Oracle.ProjectionRows; n != 0 && (n < 32 || n > MaxProjectionRows || m.Oracle.Probe == nil) {
		problems = append(problems, fmt.Sprintf("oracle.projection_rows requires a probe and a value between 32 and %d", MaxProjectionRows))
	}
	if m.Oracle.BuildGoProbe {
		if _, _, err := m.Oracle.GoProbeCommands(""); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if m.Goal != nil && m.Goal.Repair != nil && len(m.Goal.Repair.Argv) == 0 {
		problems = append(problems, "goal.repair requires argv")
	}
	if m.Goal != nil {
		for _, pattern := range m.Goal.ReviewPaths {
			if _, err := path.Match(pattern, ""); err != nil || !filepath.IsLocal(pattern) || path.Clean(pattern) != pattern || !strings.HasSuffix(pattern, ".go") {
				problems = append(problems, fmt.Sprintf("goal.review_paths needs relative Go file patterns, found %q", pattern))
			}
		}
	}
	if m.Goal != nil && m.Goal.AdapterRepair != nil {
		if len(m.Goal.AdapterRepair.Edit) == 0 || m.Oracle.Probe == nil ||
			m.Oracle.Inventory == nil || m.Oracle.Inventory.Kind != "command" {
			problems = append(problems, "goal.adapter_repair requires editable files and configured oracle inventory and probe commands")
		} else {
			for _, cmd := range []*Command{m.Oracle.Probe, m.Oracle.Inventory.Command, m.Goal.AdapterRepair.Prepare, m.Goal.AdapterRepair.Preflight, m.Goal.AdapterRepair.Design, m.Goal.AdapterRepair.Discover} {
				if cmd != nil && cmd.Dir != "" && !filepath.IsLocal(cmd.Dir) {
					problems = append(problems, "goal.adapter_repair requires project-relative command directories")
				}
			}
			if cmd := m.Goal.AdapterRepair.Prepare; cmd != nil && len(cmd.Argv) == 0 {
				problems = append(problems, "goal.adapter_repair.prepare requires argv")
			}
			if cmd := m.Goal.AdapterRepair.Preflight; cmd != nil && len(cmd.Argv) == 0 {
				problems = append(problems, "goal.adapter_repair.preflight requires argv")
			}
			if cmd := m.Goal.AdapterRepair.Design; cmd != nil && (len(cmd.Argv) == 0 || m.Goal.AdapterRepair.Preflight == nil) {
				problems = append(problems, "goal.adapter_repair.design requires argv and preflight")
			}
			if cmd := m.Goal.AdapterRepair.Discover; cmd != nil && (len(cmd.Argv) == 0 || m.Goal.AdapterRepair.Preflight == nil || m.Goal.AdapterRepair.Prepare == nil) {
				problems = append(problems, "goal.adapter_repair.discover requires argv, preflight and prepare")
			}
			for _, name := range m.Goal.AdapterRepair.ReadOnly {
				if !slices.Contains(m.Goal.AdapterRepair.Support, name) || slices.Contains(m.Goal.AdapterRepair.Edit, name) {
					problems = append(problems, fmt.Sprintf("goal.adapter_repair.read_only file %q must be listed in support and excluded from edit", name))
				}
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("invalid manifest:\n  %s", strings.Join(problems, "\n  "))
	}
	return nil
}

// KnownTargets lists the backends the built-in compiler provides.
var KnownTargets = []string{"go", "python", "ruby", "rust", "typescript"}

// KnownTarget reports whether a backend exists for the name.
func KnownTarget(name string) bool {
	for _, t := range KnownTargets {
		if t == name {
			return true
		}
	}
	return false
}

// DefaultTarget returns the conventional package layout for a target.
func DefaultTarget(name, project, modulePrefix string) Target {
	ident := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(project, "-", "_"), ".", "_"))
	switch name {
	case "go":
		return Target{Package: "packages/go", Module: modulePrefix + "/" + project + ".go", Ident: ident}
	case "python":
		return Target{Package: "packages/python", Module: project, Ident: ident}
	case "typescript":
		return Target{Package: "packages/typescript", Module: project, Ident: ident}
	case "ruby":
		return Target{Package: "packages/ruby", Module: project, Ident: ident}
	case "rust":
		return Target{Package: "packages/rust", Module: project, Ident: ident}
	}
	return Target{Package: "packages/" + name, Module: project, Ident: ident}
}

// New builds a manifest for a new project with the conventional layout.
func New(name, modulePrefix, oracleName, oracleRepo, oracleRef string, targets []string) *Manifest {
	m := &Manifest{
		Version:        1,
		Name:           name,
		PackageVersion: "0.1.0",
		IR:             IR{Root: "ir/" + name + ".bir", Conformance: "ir/conformance", Spec: "ir/spec"},
		Oracle: Oracle{
			Name:    oracleName,
			Repo:    oracleRepo,
			Path:    "repos/" + oracleName,
			Ref:     oracleRef,
			Pin:     "ir/oracle.json",
			Measure: &Command{Argv: []string{"go", "run", "."}, Dir: "compiler/oracle"},
		},
		Targets: map[string]Target{},
	}
	for _, t := range targets {
		m.Targets[t] = DefaultTarget(t, name, modulePrefix)
	}
	return m
}
