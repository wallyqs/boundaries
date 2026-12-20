package synthesis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/proc"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const ApplicationID = "application:root"

// BinaryCases is owned by the harness. A compiler cannot waive a probe or
// supply the reference answer. Additional project cases are held out.
func BinaryCases(b *manifest.Binary) []manifest.BinaryCase {
	cases := []manifest.BinaryCase{
		{ID: "no-arguments", Args: []string{}},
		{ID: "long-help", Args: []string{"--help"}},
		{ID: "short-help", Args: []string{"-h"}},
		{ID: "help-command", Args: []string{"help"}},
		{ID: "version", Args: []string{"--version"}},
		{ID: "unknown-command", Args: []string{"__boundaries_unknown__"}},
		{ID: "unknown-flag", Args: []string{"--boundaries-unknown-flag"}},
	}
	if b != nil {
		for _, c := range b.Cases {
			cases = append(cases, manifest.BinaryCase{ID: "project-" + c.ID, Args: c.Args})
		}
	}
	return cases
}

func binaryGroup(id string) string {
	switch id {
	case "no-arguments", "long-help", "version":
		return "development"
	}
	return "held-out"
}

var commandPath = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*( [A-Za-z0-9][A-Za-z0-9_-]*)*$`)

// CommandHelpCases is only used by an explicit help sweep. Never turn
// aliases, flags, model proposals or action arguments into process input.
func CommandHelpCases(c *Catalog) ([]manifest.BinaryCase, error) {
	if c.Surface != "cli" || c.Application == nil || len(c.Routes) == 0 || len(c.Routes) > 1024 {
		return nil, fmt.Errorf("a help sweep requires an application with 1 to 1024 registered command paths")
	}
	var cases []manifest.BinaryCase
	seen := map[string]bool{}
	for _, r := range c.Routes {
		if len(r.Name) > 256 || !commandPath.MatchString(r.Name) || seen[r.Name] {
			return nil, fmt.Errorf("cannot safely probe command path %q", r.Name)
		}
		seen[r.Name] = true
		args := append(strings.Fields(r.Name), "--help")
		cases = append(cases, manifest.BinaryCase{ID: "help/" + r.Name, Args: args})
	}
	return cases, nil
}

type processObservation struct {
	Stdout []byte `json:"stdout"`
	Stderr []byte `json:"stderr"`
	Status int    `json:"exit_status"`
}

type boundedBuffer struct {
	buf      bytes.Buffer
	overflow bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	const limit = 256 << 10
	n := min(len(p), limit-b.buf.Len())
	if n < len(p) {
		b.overflow = true
	}
	b.buf.Write(p[:n])
	return len(p), nil
}

func observeBinary(ctx context.Context, parent, executable string, args []string) (processObservation, error) {
	var result processObservation
	home, err := os.MkdirTemp(parent, "home-")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := proc.Command(ctx, executable, args...)
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "TMPDIR=" + home, "XDG_CONFIG_HOME=" + home,
		"PATH=" + os.Getenv("PATH"), "TZ=UTC", "LANG=C", "TERM=dumb", "NO_COLOR=1"}
	var out, stderr boundedBuffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	err = cmd.Run()
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || !exit.Exited()) {
		return result, err
	}
	if out.overflow || stderr.overflow {
		return result, fmt.Errorf("output exceeded 256 KiB per stream")
	}
	return processObservation{append([]byte{}, out.buf.Bytes()...), append([]byte{}, stderr.buf.Bytes()...), cmd.ProcessState.ExitCode()}, nil
}

func difference(args []string, want, got processObservation) string {
	var problems []string
	if want.Status != got.Status {
		problems = append(problems, fmt.Sprintf("exit status %d, expected %d", got.Status, want.Status))
	}
	for _, stream := range []struct {
		name      string
		want, got []byte
	}{{"stdout", want.Stdout, got.Stdout}, {"stderr", want.Stderr, got.Stderr}} {
		if bytes.Equal(stream.want, stream.got) {
			continue
		}
		i := 0
		for i < len(stream.want) && i < len(stream.got) && stream.want[i] == stream.got[i] {
			i++
		}
		problems = append(problems, fmt.Sprintf("%s differs at byte %d (%d bytes, expected %d)", stream.name, i, len(stream.got), len(stream.want)))
	}
	if len(problems) == 0 {
		return ""
	}
	var echo []string
	if !bytes.Equal(want.Stdout, got.Stdout) && json.Unmarshal(got.Stdout, &echo) == nil && echo != nil && slices.Equal(args, echo) {
		problems = append(problems, "target echoed argv as JSON, check the application dispatcher and fallback")
	}
	return strings.Join(problems, ", ")
}

func compareBinary(ctx context.Context, dir, reference, target string, cases []manifest.BinaryCase) ([]Comparison, error) {
	// Limit memory as well as processes. Fold a bounded batch in input order
	// so scheduling never changes the receipt, failure or evidence budget.
	var out []Comparison
	size := 0
	for batch := range slices.Chunk(cases, Jobs(ctx)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		results := make([]Comparison, len(batch))
		errs := make([]error, len(batch))
		var wg sync.WaitGroup
		for i, test := range batch {
			wg.Go(func() {
				results[i], errs[i] = compareProcessPair(ctx, dir, reference, target, test)
			})
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for i, c := range results {
			if errs[i] != nil {
				return nil, errs[i]
			}
			size += len(c.Oracle) + len(c.Target)
			if size > 16<<20 {
				return nil, fmt.Errorf("application evidence exceeded 16 MiB")
			}
			out = append(out, c)
		}
	}
	return out, nil
}

func compareProcessPair(ctx context.Context, dir, reference, target string, test manifest.BinaryCase) (Comparison, error) {
	want, err := observeBinary(ctx, dir, reference, test.Args)
	if err != nil {
		return Comparison{}, fmt.Errorf("%s oracle process: %w", test.ID, err)
	}
	got, err := observeBinary(ctx, dir, target, test.Args)
	if err != nil {
		return Comparison{}, fmt.Errorf("%s target process: %w", test.ID, err)
	}
	// A help example can display the current time. The two processes
	// may straddle a second boundary. For the optional help sweep only,
	// sample the oracle on the other side of the target and still require
	// an exact match. Never normalize the stored acceptance vectors.
	if strings.HasPrefix(test.ID, "help/") && difference(test.Args, want, got) != "" {
		after, err := observeBinary(ctx, dir, reference, test.Args)
		if err != nil {
			return Comparison{}, fmt.Errorf("%s oracle process: %w", test.ID, err)
		}
		if difference(test.Args, after, got) == "" {
			want = after
		}
	}
	c := Comparison{Operation: ApplicationID, ID: test.ID, Group: binaryGroup(test.ID)}
	c.Scenario, _ = json.Marshal(map[string][]string{"args": test.Args})
	c.Oracle, _ = json.Marshal(want)
	c.Target, _ = json.Marshal(got)
	if c.Problem = difference(test.Args, want, got); c.Problem != "" {
		c.Stage = "shell"
	}
	return c, nil
}

func executableHash(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
		return "", fmt.Errorf("%s is not executable", path)
	}
	return HashFile(path)
}

// CompareBinary builds the reference from the checkout verified by the gate.
// The target is the actual staged or installed executable. It is never built
// or modified during verification.
func CompareBinary(ctx context.Context, m *manifest.Manifest, target string, extra []manifest.BinaryCase) (*Suite, error) {
	if m.Synthesis == nil || m.Synthesis.Binary == nil {
		return nil, fmt.Errorf("configure synthesis.binary with an artifact and oracle_build")
	}
	spec := m.Synthesis.Binary
	if target == "" {
		target = spec.Artifact
	}
	path := m.Path(target)
	hash, err := executableHash(path)
	if err != nil {
		return nil, fmt.Errorf("application artifact %s: %w", target, err)
	}
	dir, err := os.MkdirTemp("", "boundaries-application-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	name := spec.OracleName
	if name == "" {
		name = filepath.Base(spec.Artifact)
	}
	reference := filepath.Join(dir, name)
	args := slices.Clone(spec.OracleBuild)
	if len(args) < 2 || !slices.Contains(args[1:], "{output}") {
		return nil, fmt.Errorf("synthesis.binary.oracle_build requires an executable and an {output} argument")
	}
	for i, arg := range args {
		if arg == "{output}" {
			args[i] = reference
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	cmd := proc.Command(ctx, args[0], args[1:]...)
	cmd.Env = m.OracleEnv()
	cmd.Dir = m.Path(m.Oracle.Path)
	var stderr boundedBuffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("build pinned executable: %w: %.2048s", err, stderr.buf.String())
	}
	refHash, err := executableHash(reference)
	if err != nil {
		return nil, fmt.Errorf("oracle_build must write {output}: %w", err)
	}
	cases, err := compareBinary(ctx, dir, reference, path, append(BinaryCases(spec), extra...))
	if err != nil {
		return nil, err
	}
	if got, err := executableHash(path); err != nil || got != hash {
		return nil, fmt.Errorf("application artifact changed during comparison")
	}
	return &Suite{Artifact: target, SHA: hash, Dependencies: map[string]string{"application oracle": refHash}, Cases: cases}, nil
}

// CheckBinary binds each case ID to its actual input and partition. IDs on
// their own would let a leaf-only or stale comparison stand in for a root.
func (s Suite) CheckBinary(spec *manifest.Binary) error {
	seen := make(map[string]Comparison)
	for _, c := range s.Cases {
		if c.Operation == ApplicationID {
			if _, ok := seen[c.ID]; ok {
				return fmt.Errorf("duplicate application case %q", c.ID)
			}
			seen[c.ID] = c
		}
	}
	tests := BinaryCases(spec)
	if len(seen) != len(tests) {
		return fmt.Errorf("expected %d application cases, got %d", len(tests), len(seen))
	}
	for _, test := range tests {
		c, ok := seen[test.ID]
		if !ok {
			return fmt.Errorf("missing application case %q", test.ID)
		}
		var input struct {
			Args []string `json:"args"`
		}
		if StrictJSON(c.Scenario, &input) != nil || input.Args == nil || !slices.Equal(test.Args, input.Args) || c.Group != binaryGroup(test.ID) {
			return fmt.Errorf("incorrect application case %q", test.ID)
		}
		if c.Stage != "" || c.Problem != "" {
			return c.failure("shell", c.Problem)
		}
		if err := checkProcessEvidence(c, test.Args); err != nil {
			return err
		}
	}
	return nil
}

func checkProcessEvidence(c Comparison, args []string) error {
	// Empty byte streams are encoded as "". A missing stream or status
	// must never be interpreted as a successful empty execution.
	var obs [2]processObservation
	for i, raw := range []json.RawMessage{c.Oracle, c.Target} {
		obs[i].Status = -1
		if StrictJSON(raw, &obs[i]) != nil || obs[i].Status < 0 || obs[i].Stdout == nil || obs[i].Stderr == nil {
			return fmt.Errorf("incomplete application observation for %s", c.ID)
		}
	}
	if msg := difference(args, obs[0], obs[1]); msg != "" {
		return c.failure("shell", msg)
	}
	return nil
}
