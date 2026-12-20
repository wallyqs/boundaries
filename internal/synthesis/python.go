package synthesis

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/proc"
)

const PythonProbePath = "compiler/oracle/python_probe.py"
const PythonProgramPath = "compiler/oracle/python-probes.json"

//go:embed python_probe.py
var PythonProbe []byte

func PythonCommand(mode string) []string {
	return []string{"python3", "-I", "-S", "-B", PythonProbePath, mode}
}

// PythonProgram contains only evidence locations, fixed resource names and
// typed data. Return values always come from the pinned binding.
type PythonProgram struct {
	Location
	ID           string              `json:"id"`
	Operation    string              `json:"operation"`
	Name         string              `json:"name"`
	Signature    string              `json:"signature"`
	Resources    []string            `json:"resources"`
	Parameters   []string            `json:"parameters"`
	InputTypes   []string            `json:"input_types"`
	OutputType   string              `json:"output_type"`
	Observations []string            `json:"observations"`
	Rows         [][]json.RawMessage `json:"argument_rows"`
	Exception    string              `json:"exception,omitempty"`
}

type PythonRegistry struct {
	Version int             `json:"version"`
	Digest  string          `json:"oracle_digest"`
	Probes  []PythonProgram `json:"probes"`
}

type Capability struct {
	Name    string   `json:"name"`
	Input   string   `json:"input"`
	Output  string   `json:"output"`
	Effects []string `json:"effects"`
	Limit   string   `json:"limit"`
	Start   string   `json:"start"`
	Cleanup string   `json:"cleanup"`
}

func PythonCatalog() []Capability {
	return []Capability{
		{"filesystem.temporary", "none", "workspace", []string{"temporary files"}, "one directory per batch", "create private empty directory", "remove on exit or cancellation"},
		{"python.call", "workspace, typed positional values", "return or exception", []string{"call trusted module"}, "16 rows, 32 KiB, 10 seconds per batch", "fresh isolated interpreter", "terminate process group and discard arguments"},
	}
}

var pyName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func PythonName(s string) bool { return pyName.MatchString(s) }

// NewPythonProgram resolves every field through the analyzer. It cannot
// accept free-standing paths, code, effects or expected answers.
func NewPythonProgram(o Operation, entry Milestone, resources []string, output string) (PythonProgram, error) {
	var p PythonProgram
	if o.Language != "python" || o.Surface != "library" || o.ID != entry.ID || entry.Location != o.Location || o.Line < 1 ||
		!filepath.IsLocal(o.Source) || filepath.Clean(o.Source) != o.Source || !strings.HasSuffix(o.Source, ".py") || !PythonName(o.Name) {
		return p, fmt.Errorf("a pinned public Python function declaration is required")
	}
	if len(o.Effects) > 0 || o.Uncertain != "" || len(o.Inputs) == 0 || len(o.Inputs) > 8 {
		return p, fmt.Errorf("%s needs a capability for %s, effects %v or non-positional arguments", o.Name, o.Uncertain, o.Effects)
	}
	if !slices.Equal(resources, []string{"filesystem.temporary", "python.call"}) {
		return p, fmt.Errorf("initialize filesystem.temporary then python.call exactly once")
	}
	module := strings.TrimSuffix(strings.ReplaceAll(o.Source, "/", "."), ".py")
	module = strings.TrimSuffix(module, ".__init__")
	for _, part := range strings.Split(module, ".") {
		if !PythonName(part) {
			return p, fmt.Errorf("invalid Python module component %q", part)
		}
	}
	if !WireType(output) || pythonType(o.Returns) != "" && output != pythonType(o.Returns) {
		return p, fmt.Errorf("choose a supported output type matching %q", o.Returns)
	}
	if len(entry.Rows) < 2 || len(entry.Rows) > 8 {
		return p, fmt.Errorf("need 2 to 8 measured argument rows")
	}
	if err := NormalizeCall(o, entry.InputTypes, entry.Rows); err != nil {
		return p, err
	}
	p = PythonProgram{Location: o.Location, ID: module + "." + o.Name, Operation: o.ID, Name: o.Name, Resources: resources, InputTypes: entry.InputTypes, OutputType: output, Observations: []string{"return", "exception.type", "exception.message"}}
	var signature []string
	for i, param := range o.Inputs {
		if param.Kind != "argument" || !PythonName(param.Name) {
			return PythonProgram{}, fmt.Errorf("unsupported parameter %s", param.Name)
		}
		p.Parameters = append(p.Parameters, param.Name)
		signature = append(signature, param.Name+" "+p.InputTypes[i])
	}
	p.Signature = "func(" + strings.Join(signature, ", ") + ") " + output
	p.Rows = distinctRows(entry.Rows)
	if len(p.Rows) < 2 {
		return p, fmt.Errorf("need distinct argument rows")
	}
	return p, nil
}

func distinctRows(rows [][]json.RawMessage) [][]json.RawMessage {
	seen := map[string]bool{}
	var out [][]json.RawMessage
	for _, row := range rows {
		b, _ := json.Marshal(row)
		if !seen[string(b)] {
			out = append(out, row)
			seen[string(b)] = true
		}
	}
	return out
}

// EdgeRows are never supplied by the model. Vary one argument at a time,
// including repeated list members and absence, without guessing any answer.
func (p PythonProgram) EdgeRows(heldOut bool) [][]json.RawMessage {
	values := map[string][]string{"i64": {"0", "-1", "1", "17"}, "string": {`""`, `"a"`, `"β"`}, "bool": {"false", "true"}, "f64": {"0.0", "-1.5", "2.25"}}
	if heldOut {
		values = map[string][]string{"i64": {"23", "-8", "76"}, "string": {`"界"`, `"\\\\n"`, `"orders.created"`}, "bool": {"true", "false"}, "f64": {"-2.125", "8.75"}}
	}
	rows := slices.Clone(p.Rows)
	for i, kind := range p.InputTypes {
		data := values[kind]
		if elem, ok := strings.CutPrefix(kind, "list<"); ok {
			elem = strings.TrimSuffix(elem, ">")
			elems := values[elem]
			data = []string{"[]", "[" + elems[0] + "]", "[" + elems[1] + "," + elems[0] + "," + elems[1] + "]"}
			for j, t := range p.InputTypes {
				if t == elem {
					v := string(p.Rows[0][j])
					data = append(data, "["+elems[1]+","+v+","+v+"]", "["+v+","+v+"]")
				}
			}
		}
		for _, val := range data {
			row := slices.Clone(p.Rows[0])
			row[i] = json.RawMessage(val)
			rows = append(rows, row)
		}
	}
	all := distinctRows(rows)
	return all[len(p.Rows):min(len(all), len(p.Rows)+12)]
}

// PythonCall starts a fresh process for a bounded batch. The manifest must
// already opt in to running a trusted checkout. Isolated mode removes user
// imports and site hooks. This is not an OS sandbox.
func PythonCall(ctx context.Context, root, checkout, symbol string, input []byte, pkg, module string) ([]byte, error) {
	if len(input) > 32768 {
		return nil, fmt.Errorf("Python input exceeds 32 KiB")
	}
	tmp, err := os.MkdirTemp("", "boundaries-python-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	mode := "probe"
	if pkg != "" {
		mode = "target"
	}
	cmd := proc.Command(ctx, "python3", "-I", "-S", "-B", filepath.Join(root, PythonProbePath), mode, symbol)
	cmd.Dir = tmp
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + tmp, "TMPDIR=" + tmp, "BOUNDARIES_ORACLE=" + checkout, "BOUNDARIES_PACKAGE=" + pkg, "BOUNDARIES_MODULE=" + module}
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("python %s %s: %w: %s", mode, symbol, err, strings.TrimSpace(stderr.String()))
	}
	if len(out) > 512*1024+1 {
		return nil, fmt.Errorf("Python output too large")
	}
	return out, nil
}
