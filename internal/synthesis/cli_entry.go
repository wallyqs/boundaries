package synthesis

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const (
	CLIProgramPath = "ir/executable.json"
	CLIReceiptPath = "ir/acceptance/executable.json"
	CLIStatePath   = ".boundaries/executable.json"
)

// CLIProfile is a selection from a local inventory. Neither a proposed
// build command nor model-authored source can enter the executable compiler.
type CLIProfile struct {
	Entry          Location `json:"entry"`
	Builder        string   `json:"builder"`
	Request        string   `json:"request_ir,omitempty"`
	RequestTargets []string `json:"request_targets,omitempty"`
}

func (p CLIProfile) Equal(other CLIProfile) bool {
	return p.Entry == other.Entry && p.Builder == other.Builder && p.Request == other.Request && slices.Equal(p.RequestTargets, other.RequestTargets)
}

func (p CLIProfile) RequestFor(target string) string {
	// Version 1 programs only emitted a Go entry point.
	if slices.Contains(p.RequestTargets, target) || len(p.RequestTargets) == 0 && target == "go" {
		return p.Request
	}
	return ""
}

// CLIProgram is the small built-in application profile for a project that
// has no command driver yet. Help and version are static terminal resources.
// The diagnostic is a template, never a table of sampled command lines.
type CLIProgram struct {
	Version        int         `json:"version"`
	Digest         string      `json:"oracle_digest"`
	Profile        CLIProfile  `json:"profile"`
	Targets        []string    `json:"targets,omitempty"`
	Help           CLIMessage  `json:"help"`
	FullHelp       *CLIMessage `json:"full_help,omitempty"`
	ShortHelp      bool        `json:"short_help,omitempty"`
	ShortVersion   bool        `json:"short_version,omitempty"`
	RequestOptions []string    `json:"request_options,omitempty"`
	VersionText    CLIMessage  `json:"version_text"`
	Unknown        CLIMessage  `json:"unknown_option"`
}

type CLIMessage struct {
	Out    string `json:"stdout,omitempty"`
	Err    string `json:"stderr,omitempty"`
	Status int    `json:"exit_status"`
}

const optionSlot = "{option}"

func measureMessage(ctx context.Context, dir, binary string, args ...string) (CLIMessage, error) {
	r, err := observeBinary(ctx, dir, binary, args)
	if err != nil {
		return CLIMessage{}, err
	}
	if !utf8.Valid(r.Stdout) || !utf8.Valid(r.Stderr) || len(r.Stdout)+len(r.Stderr) == 0 {
		return CLIMessage{}, fmt.Errorf("%s needs a textual response", strings.Join(args, " "))
	}
	return CLIMessage{string(r.Stdout), string(r.Stderr), r.Status}, nil
}

// Infer the diagnostic from two different names. A third name reserved
// by the comparison driver exercises the compiled rule independently.
func MeasureCLI(ctx context.Context, dir, binary, digest string, p CLIProfile) (*CLIProgram, error) {
	result := &CLIProgram{Version: 1, Digest: digest, Profile: p}
	var err error
	result.Help, err = measureMessage(ctx, dir, binary, "--help")
	if err != nil {
		return nil, err
	}
	result.VersionText, err = measureMessage(ctx, dir, binary, "--version")
	if err != nil {
		return nil, err
	}
	if result.Help.Status != 0 || result.VersionText.Status != 0 || result.Help == result.VersionText {
		return nil, fmt.Errorf("this profile needs distinct, successful --help and --version responses")
	}
	short, err := measureMessage(ctx, dir, binary, "-h")
	if err == nil && short == result.Help {
		result.ShortHelp = true
	}
	help := result.Help.Out + result.Help.Err
	if p.Request != "" && strings.Contains(help, "-V, --version") {
		short, err = measureMessage(ctx, dir, binary, "-V")
		result.ShortVersion = err == nil && short == result.VersionText
	}
	// Some builds omit conditional entries from a compiled option table.
	// Compare the complete menu when explicitly advertised. A name in the
	// menu can explain a build difference but never certifies a behavior.
	if p.Request != "" && strings.Contains(help, "--help all") {
		if menu, err := measureMessage(ctx, dir, binary, "--help", "all"); err == nil && menu.Status == 0 && menu != result.Help {
			result.FullHelp = &menu
			if result.ShortHelp {
				if alias, err := measureMessage(ctx, dir, binary, "-h", "all"); err != nil || alias != menu {
					result.FullHelp = nil
				}
			}
		}
	}
	for i, v := range []string{"--unrecognized-parameter-a73", "--no-such-switch-f91"} {
		msg, err := measureMessage(ctx, dir, binary, v)
		if err != nil {
			return nil, err
		}
		if msg.Status == 0 || strings.Contains(msg.Out+msg.Err, optionSlot) {
			return nil, fmt.Errorf("no supported unknown-option diagnostic")
		}
		msg.Out = strings.ReplaceAll(msg.Out, v, optionSlot)
		msg.Err = strings.ReplaceAll(msg.Err, v, optionSlot)
		if i > 0 && msg != result.Unknown {
			return nil, fmt.Errorf("unknown-option diagnostic needs a different grammar")
		}
		result.Unknown = msg
	}
	return result, nil
}

func requestSignature(f *ir.Func, target string) bool {
	return f.Public() && (len(f.Targets()) == 0 || slices.Contains(f.Targets(), target)) &&
		len(f.Params) == 1 && f.Params[0].Type.String() == "list<string>" && f.Ret.String() == "list<string>" && f.Throws && f.Oracle() != ""
}

// CLIRequests recognizes the argv -> HTTP/1 wire profile from measured
// behavior, independent of the project name or the IR function spelling.
func CLIRequests(m *manifest.Manifest, b *ir.Bundle, digest string) (map[string][]string, error) {
	if m.Oracle.Inventory == nil || m.Oracle.Inventory.Contract == "" {
		return nil, nil
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if c.Oracle.Digest != digest {
		return nil, fmt.Errorf("the request contract does not match the oracle pin")
	}
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return nil, err
	}
	matches := make(map[string][]string)
	targets := m.TargetNames()
	for _, sym := range c.Symbols {
		if sym == nil || sym.Kind != "func" {
			continue
		}
		for _, target := range targets {
			claim := sym.Targets[target]
			if claim == nil || claim.Status != contract.Implemented || !strings.HasPrefix(claim.Binding, "@") {
				continue
			}
			f := b.Funcs[claim.Binding[1:]]
			if f == nil || !requestSignature(f, target) || f.Oracle() != sym.Source+":"+sym.ID {
				continue
			}
			if _, ok := matches[f.Name]; !ok && !hasRequestCases(cases, f.Name) {
				continue
			}
			matches[f.Name] = append(matches[f.Name], target)
		}
	}
	return matches, nil
}

func hasRequestCases(cases []*conformance.Case, name string) bool {
	var get, head, post, header bool
	for _, test := range cases {
		var args, wire []string
		if test.Function != name || len(test.Args) != 1 || json.Unmarshal(test.Args[0], &args) != nil ||
			json.Unmarshal(test.Expected, &wire) != nil || len(wire) != 1 || !strings.Contains(wire[0], " HTTP/1.1\r\nHost: ") {
			continue
		}
		get = get || strings.HasPrefix(wire[0], "GET ")
		head = head || slices.Contains(args, "-I") && strings.HasPrefix(wire[0], "HEAD ")
		post = post || slices.Contains(args, "-d") && strings.HasPrefix(wire[0], "POST ")
		header = header || slices.Contains(args, "-H")
	}
	return get && head && post && header
}

func (p *CLIProgram) CheckRequest(m *manifest.Manifest, b *ir.Bundle, digest string) error {
	if _, err := p.requestGrammar(); err != nil {
		return err
	}
	if p.Profile.Request == "" {
		return nil
	}
	names, err := CLIRequests(m, b, digest)
	if err != nil {
		return err
	}
	targets := p.Profile.RequestTargets
	if len(targets) == 0 && p.Version == 1 {
		targets = []string{"go"}
	}
	if len(targets) == 0 {
		return fmt.Errorf("missing request targets for @%s", p.Profile.Request)
	}
	for _, target := range targets {
		if !slices.Contains(names[p.Profile.Request], target) || !slices.Contains(p.Targets, target) {
			return fmt.Errorf("missing measured %s request binding @%s", target, p.Profile.Request)
		}
	}
	if len(p.RequestOptions) > 0 {
		options, err := RequestOptionCandidates(m, p.Profile.Request, digest)
		if err != nil {
			return err
		}
		for _, id := range p.RequestOptions {
			if !slices.Contains(options, id) {
				return fmt.Errorf("missing measured request option %s for @%s", id, p.Profile.Request)
			}
		}
	}
	return nil
}

func ReadCLIProgram(m *manifest.Manifest) (*CLIProgram, error) {
	data, err := os.ReadFile(m.Path(CLIProgramPath))
	if err != nil {
		return nil, err
	}
	var p CLIProgram
	if err = json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	if p.Version == 1 && len(p.Targets) == 0 {
		p.Targets = []string{"go"}
	}
	if p.Version != 1 && p.Version != 2 || len(p.Targets) == 0 || !slices.IsSorted(p.Targets) {
		return nil, fmt.Errorf("invalid executable program targets")
	}
	for i, name := range p.Targets {
		if _, ok := m.Targets[name]; !ok || i > 0 && name == p.Targets[i-1] {
			return nil, fmt.Errorf("invalid executable target %q", name)
		}
	}
	if _, err := p.requestGrammar(); err != nil {
		return nil, err
	}
	return &p, nil
}
