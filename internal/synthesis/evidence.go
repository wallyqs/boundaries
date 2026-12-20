package synthesis

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/manifest"
)

const ExamplesPath = AcceptancePath + "/scenarios.json"
const ReceiptPath = AcceptancePath + "/verified.json"

type Examples map[string][][]json.RawMessage

type Receipt struct {
	Version  int       `json:"version"`
	Digest   string    `json:"oracle_digest"`
	Inputs   string    `json:"inputs_sha256"`
	At       time.Time `json:"verified_at"`
	Checksum string    `json:"receipt_sha256,omitempty"`
	Suite
}

// Checksum protects the raw observations and dependency versions from
// accidental edits. This is an integrity check, not an authenticated signature.
func (r Receipt) checksum() (string, error) {
	r.Checksum = ""
	data, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

func NewReceipt(digest, inputs string, suite Suite) (*Receipt, error) {
	r := &Receipt{Version: 2, Digest: digest, Inputs: inputs, At: time.Now().UTC(), Suite: suite}
	sum, err := r.checksum()
	if err != nil {
		return nil, err
	}
	r.Checksum = sum
	return r, nil
}

type Suite struct {
	Artifact     string            `json:"artifact"`
	SHA          string            `json:"sha256"`
	Dependencies map[string]string `json:"dependencies"`
	Cases        []Comparison      `json:"cases"`
}

type Comparison struct {
	Operation string          `json:"operation"`
	ID        string          `json:"id"`
	Group     string          `json:"group"`
	Scenario  json.RawMessage `json:"scenario"`
	Oracle    json.RawMessage `json:"oracle"`
	Target    json.RawMessage `json:"target"`
	Stage     string          `json:"stage,omitempty"`
	Problem   string          `json:"problem,omitempty"`
	Port      string          `json:"repair_port,omitempty"`
	Trace     *DecisionTrace  `json:"decision_trace,omitempty"`
}

// DecisionTrace describes observed calls in a rejected development run.
// A return value is diagnostic only. The pinned probe supplies expectations.
type DecisionTrace struct {
	Function string         `json:"function"`
	Calls    []DecisionCall `json:"calls"`
}

type DecisionCall struct {
	Args   []json.RawMessage `json:"args"`
	Result json.RawMessage   `json:"result"`
}

type Failure struct {
	Operation  string
	Stage      string
	CaseID     string
	Diagnostic string
	Port       string
	HeldOut    bool
	Trace      *DecisionTrace
}

func (f *Failure) Error() string { return f.Operation + " needs " + f.Stage + ". " + f.Diagnostic }

// Unknown groups are never a source of training feedback. A held-out
// failure is for the local report only, including the case identifier.
func (c Comparison) failure(stage, problem string) *Failure {
	f := &Failure{Operation: c.Operation, Stage: stage, CaseID: c.ID, Diagnostic: c.ID + ": " + problem, HeldOut: c.Group != "development"}
	if !f.HeldOut && stage == "shell" {
		f.Port = c.Port
	}
	if !f.HeldOut && stage == "ir" {
		f.Trace = c.Trace
	}
	return f
}

func (s Suite) Check(program *Catalog, project *manifest.Synthesis) error {
	if program.Surface == "cli" && program.Application == nil {
		return fmt.Errorf("CLI acceptance requires %s. Run work --phase shell --focus application", ApplicationID)
	}
	if project != nil && project.Binary != nil && (program.Application == nil || s.Artifact != project.Binary.Artifact) {
		return fmt.Errorf("missing acceptance for the configured application")
	}
	if len(s.Cases) == 0 || len(s.Dependencies) == 0 {
		return fmt.Errorf("no differential evidence")
	}
	verified := map[string]map[string]string{}
	held := map[string]bool{}
	for _, c := range s.Cases {
		if c.Problem != "" || c.Stage != "" {
			if !slices.Contains([]string{"shell", "ir", "adapters", "acceptance"}, c.Stage) {
				return fmt.Errorf("invalid failure classification %q", c.Stage)
			}
			return c.failure(c.Stage, c.Problem)
		}
		if c.Trace != nil || c.Port != "" || program.Lookup(c.Operation) == nil || c.ID == "" || !slices.Contains([]string{"development", "held-out"}, c.Group) || len(c.Scenario) == 0 || len(c.Oracle) == 0 || len(c.Target) == 0 {
			return fmt.Errorf("invalid comparison for %s", c.Operation)
		}
		if verified[c.Operation] == nil {
			verified[c.Operation] = map[string]string{}
		}
		if verified[c.Operation][c.ID] != "" {
			return fmt.Errorf("duplicate scenario %s for %s", c.ID, c.Operation)
		}
		verified[c.Operation][c.ID] = c.Group
		if c.Group == "held-out" {
			held[c.Operation] = true
		}
	}
	if a := program.Application; a != nil {
		if err := a.validateExtensions(); err != nil {
			return err
		}
		if project == nil || project.Binary == nil {
			return fmt.Errorf("configure synthesis.binary to compare application entry points")
		}
		if err := s.CheckBinary(project.Binary); err != nil {
			return err
		}
		for _, id := range a.Scenarios {
			if verified[a.ID][id] == "" {
				return fmt.Errorf("missing scenario %s for %s", id, a.ID)
			}
		}
	}
	for _, r := range program.Routes {
		if err := r.validateExtensions(); err != nil {
			return err
		}
		if err := s.checkGuardedAction(r, verified[r.ID]); err != nil {
			return err
		}
		if !held[r.ID] {
			return fmt.Errorf("no independent check for %s", r.ID)
		}
		for _, required := range r.Scenarios {
			if verified[r.ID][required] == "" {
				return fmt.Errorf("missing scenario %s for %s", required, r.ID)
			}
		}
		for _, b := range r.Extensions {
			for id, group := range b.Checks {
				if verified[r.ID][id] != group || group == "" {
					return fmt.Errorf("missing %s check %s for %s on %s", group, id, b.Source, r.ID)
				}
			}
		}
	}
	return nil
}

func HashFile(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected a regular file at %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// Fingerprint binds receipts to authored and generated sources, project
// dependencies, IR, probes, inputs and fixtures. It excludes build output,
// logs, timestamps and the receipt itself. Reruns can compare it offline.
func Fingerprint(m *manifest.Manifest) (string, error) {
	return fingerprint(m, nil)
}

// CompilerFingerprint identifies the inputs shared across projected actions.
// It is only a scheduling hint for an unsuccessful attempt. Acceptance and
// publication always require Fingerprint over the complete installation.
func CompilerFingerprint(m *manifest.Manifest) (string, error) {
	return fingerprint(m, func(name string) bool {
		switch name {
		case manifest.FileName, "go.mod", "go.sum", ExamplesPath:
			return true
		}
		if strings.HasPrefix(name, "compiler/") {
			// Independent installed programs are pinned by each caller's
			// projection and grants. Do not revive an unchanged rejection
			// merely because another caller was accepted in this pass.
			if strings.HasPrefix(name, "compiler/acquired/") || strings.HasPrefix(name, "compiler/reductions/") {
				return false
			}
			// An automatically registered sibling probe adds a row. The
			// trusted implementation and the host grants remain inputs.
			if spec := m.Goal; spec != nil && spec.AdapterRepair != nil && strings.HasSuffix(name, ".json") && slices.Contains(spec.AdapterRepair.Edit, name) {
				return false
			}
			return true
		}
		for _, target := range m.Targets {
			if strings.HasPrefix(name, filepath.ToSlash(target.Package)+"/") {
				return !strings.HasSuffix(name, "_gen.go") && !strings.HasSuffix(name, "_gen_test.go") &&
					!slices.Contains([]string{"boundaries-provenance.json", "boundaries-capabilities.json"}, filepath.Base(name))
			}
		}
		// The queue adds each path's own decisions and measurements.
		return false
	})
}

func fingerprint(m *manifest.Manifest, include func(string) bool) (string, error) {
	h := sha256.New()
	fmt.Fprintln(h, runtime.Version())
	roots := []string{manifest.FileName, "go.mod", "go.sum", "compiler", filepath.Dir(m.IR.Root)}
	for _, target := range m.TargetNames() {
		roots = append(roots, m.Targets[target].Package)
	}
	for _, dir := range roots {
		if !filepath.IsLocal(dir) || filepath.Clean(dir) == "." {
			return "", fmt.Errorf("invalid source root %q", dir)
		}
		if _, err := os.Lstat(m.Path(dir)); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(m.Path(dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if strings.HasPrefix(entry.Name(), ".") || slices.Contains([]string{"node_modules", "__pycache__", "bin", "target", "vendor"}, entry.Name()) {
					return fs.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(m.Root(), path)
			if err != nil {
				return err
			}
			if filepath.ToSlash(rel) == ReceiptPath || strings.HasPrefix(entry.Name(), ".") || include != nil && !include(filepath.ToSlash(rel)) {
				return nil
			}
			if !slices.Contains([]string{".py", ".go", ".json", ".bir", ".mod", ".sum", ".txt", ".ts", ".rs", ".rb", ".toml", ".js", ".lock"}, filepath.Ext(rel)) {
				return nil
			}
			digest, err := HashFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "%s %s\n", digest, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// LastPublication verifies a historical receipt and its exact artifact.
// A newer driver may have invalidated its inputs. Use this only to avoid
// crediting restored actions. Current remains the publication/status gate.
func LastPublication(m *manifest.Manifest, program *Catalog) (*Receipt, error) {
	if program == nil {
		return nil, fmt.Errorf("no generated interface")
	}
	raw, err := os.ReadFile(m.Path(ReceiptPath))
	if err != nil {
		return nil, err
	}
	var receipt Receipt
	if err := StrictJSON(raw, &receipt); err != nil {
		return nil, err
	}
	if receipt.Version != 2 || receipt.Digest != program.Digest || receipt.At.IsZero() || !filepath.IsLocal(receipt.Artifact) {
		return nil, fmt.Errorf("acceptance evidence needs a new oracle or artifact check")
	}
	if sum, err := receipt.checksum(); err != nil || sum != receipt.Checksum {
		return nil, fmt.Errorf("acceptance evidence changed since verification")
	}
	if err := receipt.Check(program, m.Synthesis); err != nil {
		return nil, err
	}
	var hash string
	if program.Application != nil {
		hash, err = executableHash(m.Path(receipt.Artifact))
	} else {
		hash, err = HashFile(m.Path(receipt.Artifact))
	}
	if err != nil {
		return nil, err
	}
	if hash != receipt.SHA {
		return nil, fmt.Errorf("the accepted artifact has changed")
	}
	return &receipt, nil
}

func Current(m *manifest.Manifest, program *Catalog) (*Receipt, error) {
	receipt, err := LastPublication(m, program)
	if err != nil {
		return nil, err
	}
	hash, err := Fingerprint(m)
	if err != nil {
		return nil, err
	}
	if hash != receipt.Inputs {
		return nil, fmt.Errorf("interface inputs changed since acceptance")
	}
	return receipt, nil
}
