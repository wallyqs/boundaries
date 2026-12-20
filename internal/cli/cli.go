// Package cli implements the boundaries command line.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/backend"
	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/learn"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
	"github.com/wallyqs/boundaries.dev/ownership"
	"github.com/wallyqs/boundaries.dev/provenance"
	"github.com/wallyqs/boundaries.dev/scaffold"
)

// Version is the harness version.
const Version = "0.1.0"

const usage = `boundaries: learn an oracle's behaviour into an IR and compile it into native packages.

Start with an oracle:

  boundaries init [dir] --oracle-repo URL [--oracle-ref REF]
  boundaries code                   inspect the pin, approve measurement and follow the worker

Individual commands:

  boundaries init <dir>             scaffold a project (oracle, IR, specs, docs, skills, Taskfile)
  boundaries oracle add             clone the oracle under repos/ and pin it
  boundaries oracle measure         run the extractor; it measures the oracle into ir/conformance/
  boundaries oracle plan            propose a milestone with --planner react or rlm
  boundaries contract inventory     list the oracle's public surface into ir/contract.json
  boundaries ir check               validate the IR (--strict for advisory findings)
  boundaries ir explain SYMBOL|FILE inspect a symbol or a checked artifact (--format bir|json)
  boundaries ir explain --command PATH  follow one bound command through its decisions and effects
  boundaries ir ops --dialect NAME  list the operations and operand types in a dialect
  boundaries compile                emit packages/<target> from the IR
  boundaries verify                 fixtures, drift, provenance, conformance, contract, pin and configured binary
  boundaries verify --binary-only   compare the installed application with the pinned executable
  boundaries status                 report every claim separately, or list milestone progress with --milestones
  boundaries status --commands      show executable coverage and current acceptance evidence
  boundaries ownership              the reviewed ledger: decisions the IR owns, decisions left in shells
  boundaries balance                measure IR against shell decisions; rank shell logic to move into the IR
  boundaries learn                  drive a model to transcribe planned symbols, with the gate as its repair loop
  boundaries advance                plan, learn, and verify successive extraction milestones
  boundaries goal                   pursue or resume a verified roadmap goal
  boundaries work                   work through the roadmap with live progress
  boundaries work --handoff ID      request a command milestone from this or the next roadmap worker
  boundaries work --discover-only   save proposed IR milestones before implementing
  boundaries work --explore         review oracle decisions and propose tests with DSPi
  boundaries work steer             send guidance or constraints to the saved work goal
  boundaries code                   open the terminal frontend for work and steering
  boundaries code -f                follow work in a read-only terminal
  boundaries gepa                   tune and compare IR transcription prompts offline
  boundaries handoff                record a checkpoint in docs/history and HANDOFF.md

Other commands:

  boundaries oracle status|pin|fetch
  boundaries contract sync|check
  boundaries ir fmt [--check] [files] | explain <symbol> | ops
  boundaries conformance [--targets a,b] [--validate]
  boundaries audit [--targets a,b]
  boundaries target add <name>
  boundaries skills install
  boundaries version

Flags common to project commands: -C <dir> runs in another directory.
`

// Main runs the command line.
func Main(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	// -C <dir> may precede the command.
	if cmd == "-C" && len(rest) >= 2 {
		if err := os.Chdir(rest[0]); err != nil {
			return err
		}
		cmd, rest = rest[1], rest[2:]
	}
	switch cmd {
	case "version":
		fmt.Println("boundaries " + Version)
		return nil
	case "init":
		return runInit(rest)
	case "oracle":
		return runOracle(rest)
	case "contract":
		return runContract(rest)
	case "ir":
		return runIR(rest)
	case "compile":
		return runCompile(rest)
	case "conformance":
		return runConformance(rest)
	case "audit":
		return runAudit(rest)
	case "verify":
		return runVerify(rest)
	case "status":
		return runStatus(rest)
	case "target":
		return runTarget(rest)
	case "learn":
		return runLearn(rest)
	case "gepa":
		return runGEPA(rest)
	case "advance":
		return runAdvance(rest)
	case "goal", "work":
		return runGoalCommand(cmd, rest)
	case "code":
		return runCode(rest)
	case "handoff":
		return runHandoff(rest)
	case "balance":
		return runBalance(rest)
	case "ownership":
		return runOwnership(rest)
	case "skills":
		return runSkills(rest)
	}
	return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
}

func project() (*manifest.Manifest, error) {
	path, err := manifest.Find(".")
	if err != nil {
		return nil, err
	}
	return manifest.Load(path)
}

// positional splits one leading or trailing positional argument from flags,
// so `cmd <arg> --flag` and `cmd --flag <arg>` both work.
func positional(args []string) (string, []string) {
	var flags []string
	pos := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") && !isBoolFlag(a) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		if pos == "" {
			pos = a
		} else {
			flags = append(flags, a)
		}
	}
	return pos, flags
}

func isBoolFlag(a string) bool {
	switch strings.TrimLeft(a, "-") {
	case "check", "strict", "dry-run", "validate", "require-toolchains", "skip-conformance", "synthesize-python":
		return true
	}
	return false
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	return fs
}

// ---- init ----

func runInit(args []string) error {
	fs := newFlags("init")
	name := fs.String("name", "", "project name (default: the directory's base name)")
	modulePrefix := fs.String("module-prefix", "github.com/example", "prefix for the Go module path and similar identities")
	oracleName := fs.String("oracle", "", "oracle name; its checkout lives at repos/<name> (default: the project name)")
	oracleRepo := fs.String("oracle-repo", "", "git URL to clone the oracle from")
	oracleRef := fs.String("oracle-ref", "", "branch, tag or commit of the oracle to pin")
	python := fs.Bool("synthesize-python", false, "allow work to execute a trusted Python library in temporary copies and learn its functions")
	targets := fs.String("targets", "go,python,typescript,ruby,rust", "comma-separated targets")
	dir, flags := positional(args)
	if err := fs.Parse(flags); err != nil {
		return err
	}
	if dir == "" && *oracleRepo != "" {
		dir = "."
	}
	if dir == "" || fs.NArg() != 0 {
		return fmt.Errorf("usage: boundaries init [dir] [--name N] [--oracle-repo URL] [--oracle-ref REF] [--targets go,python,...]")
	}
	if *name == "" {
		abs, _ := filepath.Abs(dir)
		*name = filepath.Base(abs)
	}
	if *oracleName == "" {
		*oracleName = *name
	}
	var list []string
	for _, t := range strings.Split(*targets, ",") {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if !manifest.KnownTarget(t) {
			return fmt.Errorf("unknown target %q (known: %s)", t, strings.Join(manifest.KnownTargets, ", "))
		}
		list = append(list, t)
	}
	if info, err := os.Stat(*oracleRepo); err == nil && info.IsDir() {
		abs, err := filepath.Abs(*oracleRepo)
		if err != nil {
			return err
		}
		*oracleRepo = abs
	}
	m := manifest.New(*name, *modulePrefix, *oracleName, *oracleRepo, *oracleRef, list)
	if *oracleRepo != "" || *python {
		m.Synthesis = &manifest.Synthesis{Discover: true, Python: *python}
		if err := m.Validate(); err != nil {
			return err
		}
	}
	m.SetRoot(dir)
	created, err := scaffold.Project(m)
	if err != nil {
		return err
	}
	for _, f := range created {
		fmt.Println("created " + f)
	}
	if m.Synthesis != nil {
		command := "boundaries code"
		if filepath.Clean(dir) != "." {
			command = fmt.Sprintf("boundaries -C %q code", dir)
		}
		fmt.Printf("\n%s is ready. Run %s to pin the oracle and start discovery.\n", *name, command)
	} else {
		fmt.Printf("\n%s is ready. Next: cd %s && boundaries oracle add && boundaries oracle measure\n", *name, dir)
	}
	return nil
}

// ---- oracle ----

func runOracle(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: boundaries oracle add|status|pin|fetch|measure|plan")
	}
	m, err := project()
	if err != nil {
		return err
	}
	switch args[0] {
	case "plan":
		fs := newFlags("oracle plan")
		var opts learn.Options
		plannerFlags(fs, &opts)
		traceMode := llmTraceFlag(fs)
		model := fs.String("model", learn.DefaultModel, "DSPi provider/model name")
		apiBase := fs.String("api-base", "", "provider endpoint override")
		effort := fs.String("effort", "medium", "model reasoning effort")
		focus := fs.String("focus", "", "oracle area or CLI behavior to investigate")
		steps := fs.Int("steps", 8, "maximum planner iterations per attempt")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("usage: boundaries oracle plan [--focus TOPIC] [--model MODEL]")
		}
		opts.Model, opts.APIBase, opts.Effort, opts.Out = *model, *apiBase, *effort, os.Stdout
		if err := opts.EnableLLMTrace(m, *traceMode); err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return learn.ProposeMilestoneContext(ctx, m, opts, *focus, *steps)
	case "add":
		state, err := oracle.Clone(m)
		if err != nil {
			return err
		}
		fmt.Printf("oracle %s: %s at %s\n", m.Oracle.Name, state, m.Oracle.Path)
		return pinOracle(m, false)
	case "status":
		cur, err := oracle.Inspect(m)
		if err != nil {
			return err
		}
		pinned, err := oracle.ReadPin(m)
		if err != nil {
			return err
		}
		fmt.Printf("checkout  %s at %s (dirty: %t, %d files, digest %s)\n", m.Oracle.Path, orNone(cur.Commit), cur.Dirty, cur.Files, cur.Digest[:12])
		if pinned == nil {
			fmt.Println("pin       none")
			return nil
		}
		fmt.Printf("pin       %s (digest %s), pinned %s, measured %s\n", orNone(pinned.Commit), pinned.Digest[:12], pinned.PinnedAt, orNone(pinned.MeasuredAt))
		for _, d := range oracle.Drift(cur, pinned) {
			fmt.Println("drift     " + d)
		}
		return nil
	case "pin":
		return pinOracle(m, false)
	case "fetch":
		behind, log, err := oracle.Fetch(m)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d upstream commit(s) not in the checkout\n", m.Oracle.Name, behind)
		if log != "" {
			fmt.Print(log)
		}
		return nil
	case "measure":
		var stdout, stderr bytes.Buffer
		if m.Oracle.Measure != nil || m.Oracle.Probe == nil {
			if m.Oracle.Measure != nil {
				fmt.Printf("measuring %s with: %s\n", m.Oracle.Name, strings.Join(m.Oracle.Measure.Argv, " "))
			}
			err := oracle.Measure(m, &stdout, &stderr)
			os.Stdout.Write(stdout.Bytes())
			os.Stderr.Write(stderr.Bytes())
			if err != nil {
				return err
			}
		}
		if err := oracle.RemeasureProbes(context.Background(), m); err != nil {
			return err
		}
		// Validate what the extractor produced against the IR when the IR
		// loads; a project measuring before it has IR still gets its pin.
		if b, _, err := gate.LoadIR(m, false); err == nil {
			cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
			if err != nil {
				return err
			}
			problems, coverage := conformance.Validate(cases, b)
			for _, p := range problems {
				fmt.Println("fixture problem: " + p)
			}
			covered := 0
			for _, n := range coverage {
				if n > 0 {
					covered++
				}
			}
			fmt.Printf("fixtures: %d case(s), %d of %d public function(s) measured\n", len(cases), covered, len(coverage))
			if len(problems) > 0 {
				return fmt.Errorf("%d fixture problem(s)", len(problems))
			}
		}
		return pinOracle(m, true)
	}
	return fmt.Errorf("unknown oracle command %q", args[0])
}

func pinOracle(m *manifest.Manifest, measured bool) error {
	cur, err := oracle.Inspect(m)
	if err != nil {
		return err
	}
	prev, _ := oracle.ReadPin(m)
	if prev != nil {
		cur.MeasuredAt = prev.MeasuredAt
		cur.Tools = prev.Tools
	}
	if measured {
		cur.MeasuredAt = time.Now().UTC().Format(time.RFC3339)
		cur.Tools = oracle.ToolVersions()
	}
	if cur.Dirty {
		fmt.Println("warning: the oracle checkout has uncommitted changes; the oracle must stay unmodified")
	}
	if err := oracle.WritePin(m, cur); err != nil {
		return err
	}
	fmt.Printf("pinned %s: %s (digest %s) in %s\n", m.Oracle.Name, orNone(cur.Commit), cur.Digest[:12], m.Oracle.Pin)
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

// ---- contract ----

func runContract(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: boundaries contract inventory|sync|check")
	}
	m, err := project()
	if err != nil {
		return err
	}
	if m.Oracle.Inventory == nil {
		return fmt.Errorf("oracle.inventory is not configured in %s", manifest.FileName)
	}
	path := m.Path(m.Oracle.Inventory.Contract)
	switch args[0] {
	case "inventory":
		symbols, err := contract.Inventory(m)
		if err != nil {
			return err
		}
		cur, err := oracle.Inspect(m)
		if err != nil {
			return err
		}
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s exists; `boundaries contract sync` merges a fresh inventory without discarding reviewed classifications", m.Oracle.Inventory.Contract)
		}
		c := contract.Seed(symbols, m.TargetNames(), contract.OracleRef{Name: m.Oracle.Name, Digest: cur.Digest})
		if err := c.Save(path); err != nil {
			return err
		}
		fmt.Printf("wrote %s: %d symbol(s), every target planned; classify each one as implemented (naming its @binding), unsupported (with a reason) or planned\n", m.Oracle.Inventory.Contract, len(c.Symbols))
		return nil
	case "sync":
		c, err := contract.Load(path)
		if err != nil {
			return err
		}
		symbols, err := contract.Inventory(m)
		if err != nil {
			return err
		}
		cur, err := oracle.Inspect(m)
		if err != nil {
			return err
		}
		added, removed := c.Sync(symbols, m.TargetNames(), contract.OracleRef{Name: m.Oracle.Name, Digest: cur.Digest})
		if err := c.Save(path); err != nil {
			return err
		}
		fmt.Printf("synced %s: %d added (planned), %d removed\n", m.Oracle.Inventory.Contract, len(added), len(removed))
		for _, a := range added {
			fmt.Println("  + " + a)
		}
		for _, r := range removed {
			fmt.Println("  - " + r)
		}
		return nil
	case "check":
		c, err := contract.Load(path)
		if err != nil {
			return err
		}
		b, diags, err := gate.LoadIR(m, false)
		if err != nil {
			printDiags(diags)
			return err
		}
		digest := ""
		if cur, err := oracle.Inspect(m); err == nil {
			digest = cur.Digest
		}
		problems := c.Check(b, m.TargetNames(), digest)
		for _, p := range problems {
			fmt.Println(p)
		}
		summary := c.Summary()
		for _, t := range c.Targets {
			s := summary[t]
			fmt.Printf("%-11s %d implemented, %d unsupported, %d planned\n", t, s[contract.Implemented], s[contract.Unsupported], s[contract.Planned])
		}
		if len(problems) > 0 {
			return fmt.Errorf("%d contract problem(s)", len(problems))
		}
		return nil
	}
	return fmt.Errorf("unknown contract command %q", args[0])
}

// ---- ir ----

func runIR(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: boundaries ir check|fmt|explain|ops")
	}
	switch args[0] {
	case "ops":
		return listOperations(args[1:])
	case "check":
		fs := newFlags("ir check")
		strict := fs.Bool("strict", false, "report advisory findings as well as errors")
		artifact := fs.String("artifact", "", "check one legacy JSON or typed .bir artifact without executing it")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return fmt.Errorf("usage: boundaries ir check [--strict] [--artifact FILE]")
		}
		if *artifact != "" {
			return inspectArtifact(*artifact, "check")
		}
		m, err := project()
		if err != nil {
			return err
		}
		b, diags, err := gate.LoadIR(m, *strict)
		printDiags(diags)
		if err != nil {
			return err
		}
		fmt.Printf("%s: ok (%d function(s), %d record(s), %d host(s) in %d module(s))\n", m.IR.Root, len(b.FuncList()), len(b.RecordList()), len(b.HostList()), len(b.Modules))
		return nil
	case "fmt":
		fs := newFlags("ir fmt")
		check := fs.Bool("check", false, "report files that are not canonical without rewriting them")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		files := fs.Args()
		if len(files) == 0 {
			m, err := project()
			if err != nil {
				return err
			}
			files, _ = filepath.Glob(filepath.Join(filepath.Dir(m.Path(m.IR.Root)), "*.bir"))
		}
		dirty := 0
		for _, file := range files {
			src, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			mod, err := ir.ParseModule(file, string(src))
			if err != nil {
				return err
			}
			formatted := ir.FormatModule(mod)
			if formatted == string(src) {
				continue
			}
			dirty++
			if *check {
				fmt.Printf("%s: not canonical\n", file)
				continue
			}
			if err := os.WriteFile(file, []byte(formatted), 0o644); err != nil {
				return err
			}
			fmt.Printf("%s: formatted\n", file)
		}
		if *check && dirty > 0 {
			return fmt.Errorf("%d file(s) need `boundaries ir fmt`", dirty)
		}
		return nil
	case "explain":
		name, flags := positional(args[1:])
		fs := newFlags("ir explain")
		format := fs.String("format", "summary", "render an artifact as summary, bir, or json")
		command := fs.String("command", "", "inspect a bound CLI action by path, alias or operation ID")
		if err := fs.Parse(flags); err != nil {
			return err
		}
		if (name == "") == (*command == "") || fs.NArg() != 0 {
			return fmt.Errorf("usage: boundaries ir explain SYMBOL|FILE|--command PATH [--format summary|bir|json]")
		}
		if *command != "" {
			return inspectCommand(*command, *format)
		}
		if ext := filepath.Ext(name); ext == ".json" || ext == ".bir" {
			return inspectArtifact(name, *format)
		}
		if *format != "summary" {
			return fmt.Errorf("--format requires an artifact file")
		}
		m, err := project()
		if err != nil {
			return err
		}
		b, diags, err := gate.LoadIR(m, false)
		if err != nil {
			printDiags(diags)
			return err
		}
		text, err := ir.Explain(b, strings.TrimPrefix(name, "@"))
		if err != nil {
			return err
		}
		fmt.Print(text)
		return nil
	}
	return fmt.Errorf("unknown ir command %q", args[0])
}

func printDiags(diags []ir.Diag) {
	for _, d := range diags {
		fmt.Println(d)
	}
}

// ---- compile ----

func runCompile(args []string) error {
	fs := newFlags("compile")
	targets := fs.String("targets", "", "comma-separated subset of targets")
	check := fs.Bool("check", false, "compare a fresh compile with the checked-in packages without writing")
	if err := fs.Parse(args); err != nil {
		return err
	}
	m, err := project()
	if err != nil {
		return err
	}
	list, err := gate.TargetList(m, *targets)
	if err != nil {
		return err
	}
	b, diags, err := gate.LoadIR(m, false)
	if err != nil {
		printDiags(diags)
		return err
	}
	reports, err := gate.Compile(m, b, gate.Options{Targets: list, Check: *check})
	if err != nil {
		return err
	}
	drift := 0
	for _, r := range reports {
		if r.Output != "" {
			fmt.Print(r.Output)
		}
		for _, f := range r.Written {
			fmt.Printf("%s: wrote %s\n", r.Target, f)
		}
		for _, f := range r.Scaffolded {
			fmt.Printf("%s: scaffolded %s (yours to edit; never overwritten)\n", r.Target, f)
		}
		for _, d := range r.Drift {
			fmt.Printf("%s: DRIFT %s\n", r.Target, d)
			drift++
		}
		for _, f := range r.Missing {
			fmt.Printf("%s: %s would be scaffolded\n", r.Target, f)
		}
		if !*check {
			fmt.Printf("%s: %d file(s) written, %d unchanged, %d scaffolded\n", r.Target, len(r.Written), len(r.Unchanged), len(r.Scaffolded))
		}
	}
	if drift > 0 {
		return fmt.Errorf("%d generated file(s) drifted; run `boundaries compile`", drift)
	}
	if *check {
		fmt.Println("checked-in packages match a fresh compile")
	}
	return nil
}

// ---- conformance ----

func runConformance(args []string) error {
	fs := newFlags("conformance")
	targets := fs.String("targets", "", "comma-separated subset of targets")
	validate := fs.Bool("validate", false, "only validate the fixtures against the IR")
	if err := fs.Parse(args); err != nil {
		return err
	}
	m, err := project()
	if err != nil {
		return err
	}
	list, err := gate.TargetList(m, *targets)
	if err != nil {
		return err
	}
	b, diags, err := gate.LoadIR(m, false)
	if err != nil {
		printDiags(diags)
		return err
	}
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return err
	}
	problems, coverage := conformance.Validate(cases, b)
	for _, p := range problems {
		fmt.Println("fixture problem: " + p)
	}
	var names []string
	for name := range coverage {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Printf("@%-30s %d case(s)\n", name, coverage[name])
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d fixture problem(s)", len(problems))
	}
	if *validate {
		return nil
	}
	failed := 0
	for _, t := range list {
		res, output, err := conformance.Run(m, t)
		if err != nil {
			fmt.Printf("%-11s error: %v\n", t, err)
			if output != "" {
				fmt.Println(output)
			}
			failed++
			continue
		}
		fmt.Printf("%-11s %d passed, %d failed, %d error(s), %d skipped\n", t, res.Passed, res.Failed, res.Errors, res.Skipped)
		if !res.OK() {
			for _, line := range conformance.FailureLines(output, 20) {
				fmt.Println("    " + line)
			}
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d target(s) failed conformance", failed)
	}
	return nil
}

// ---- audit ----

func runAudit(args []string) error {
	fs := newFlags("audit")
	targets := fs.String("targets", "", "comma-separated subset of targets")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() == 1 && fs.Arg(0) != "provenance" {
		return fmt.Errorf("usage: boundaries audit [provenance] [--targets a,b]")
	}
	m, err := project()
	if err != nil {
		return err
	}
	list, err := gate.TargetList(m, *targets)
	if err != nil {
		return err
	}
	b, diags, err := gate.LoadIR(m, false)
	if err != nil {
		printDiags(diags)
		return err
	}
	failed := 0
	for _, t := range list {
		r, err := provenance.Audit(m, b, t)
		if err != nil {
			return err
		}
		if r.OK() {
			fmt.Printf("%-11s ok: %d symbol(s) defined once inside the generated region, %d host(s) in the shell\n", t, r.Symbols, r.Hosts)
			continue
		}
		failed++
		fmt.Printf("%-11s FAIL\n", t)
		for _, p := range r.Problems {
			fmt.Println("    " + p)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d target(s) failed the provenance audit", failed)
	}
	return nil
}

// ---- verify ----

func runVerify(args []string) error {
	fs := newFlags("verify")
	jobs := comparisonJobs(fs)
	binaryOnly := fs.Bool("binary-only", false, "only compare installed and oracle executable behavior")
	allHelp := fs.Bool("all-help", false, "also compare --help on all registered CLI paths")
	skipBinary := fs.Bool("skip-binary", false, "check packages before the configured binary has been built")
	artifact := fs.String("artifact", "", "installed binary to compare instead of synthesis.binary.artifact")
	targets := fs.String("targets", "", "comma-separated subset of targets")
	require := fs.Bool("require-toolchains", false, "fail instead of skipping a target whose toolchain is missing")
	skip := fs.Bool("skip-conformance", false, "structure only: no runners")
	if err := fs.Parse(args); err != nil {
		return err
	}
	m, err := project()
	if err != nil {
		return err
	}
	list, err := gate.TargetList(m, *targets)
	if err != nil {
		return err
	}
	if fs.NArg() != 0 || (*binaryOnly && *targets != "") || ((*binaryOnly || *allHelp || *artifact != "") && (*skipBinary || *skip)) {
		return fmt.Errorf("usage: boundaries verify [--binary-only [--artifact PATH] [--all-help] | --skip-binary]")
	}
	check := !*skipBinary && !*skip && (*allHelp || *artifact != "" || m.Synthesis != nil && m.Synthesis.Binary != nil)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if learn.BuiltinExecutable(m) && !*skipBinary && !*skip {
		if _, err := os.Stat(m.Path(synthesis.CLIProgramPath)); err == nil {
			if *allHelp || *artifact != "" {
				return fmt.Errorf("the built-in executable verifies its installed artifact and measured command surface only")
			}
			if err := learn.VerifyExecutable(ctx, m, os.Stdout); err != nil {
				return err
			}
			if *binaryOnly {
				return nil
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	report, err := gate.VerifyContext(synthesis.WithJobs(ctx, *jobs), m, gate.VerifyOptions{Targets: list, RequireToolchains: *require, SkipConformance: *skip, Binary: check, BinaryOnly: *binaryOnly, AllHelp: *allHelp, Artifact: *artifact})
	if err != nil {
		return err
	}
	fmt.Print(report.Render())
	if !report.OK() {
		return fmt.Errorf("verify failed")
	}
	return nil
}

// ---- status ----

func reviewProgress(m *manifest.Manifest, plan *learn.DiscoveryPlan) *learn.ExplorationProgress {
	review, err := learn.ReadExploration(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Ignoring source review:", err)
	}
	if review == nil {
		return nil
	}
	p := review.ProgressFor(plan)
	p.Matches = review.MatchPlan(plan)
	return &p
}

func runStatus(args []string) error {
	fs := newFlags("status")
	milestones := fs.Bool("milestones", false, "show progress against docs/milestones.json")
	commands := fs.Bool("commands", false, "show executable routes and current comparisons (CLI or library)")
	capabilities := fs.Bool("capabilities", false, "group unmapped host operations by affected command")
	missing := fs.Bool("missing", false, "list missing capabilities and pending operations")
	focus := fs.String("focus", "", "filter executable details by operation or alias")
	verify := fs.Bool("verify", false, "run the full project gate when reporting milestones")
	asJSON := fs.Bool("json", false, "print progress as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: boundaries status [--milestones [--verify] | --commands [--missing | --capabilities] [--focus NAME]] [--json]")
	}
	if *capabilities && (!*commands || *missing) {
		return fmt.Errorf("--capabilities requires --commands and cannot be combined with --missing")
	}
	if *commands && *milestones || !*commands && (*missing || *focus != "") {
		return fmt.Errorf("choose --commands [--missing] [--focus NAME] or --milestones")
	}
	if !*milestones && *verify || !*milestones && !*commands && *asJSON {
		return fmt.Errorf("--verify requires --milestones and --json requires --milestones or --commands")
	}
	m, err := project()
	if err != nil {
		return err
	}
	if *commands {
		coverage, err := learn.ReadInterfaceProgress(m)
		if err != nil {
			return err
		}
		if *capabilities {
			if coverage.Commands == nil && coverage.CLIOptions == nil {
				return fmt.Errorf("missing CLI inventory, run boundaries work --phase discovery")
			}
			report := coverage.Capabilities(*focus)
			if *asJSON {
				encoder := json.NewEncoder(os.Stdout)
				encoder.SetIndent("", "  ")
				return encoder.Encode(report)
			}
			fmt.Print(report.Render())
			return nil
		}
		if *asJSON {
			if *focus != "" || *missing {
				coverage.Filter = coverage.Focused(*focus)
				coverage.Operations = coverage.Rows(*focus, *missing)
				// JSON keeps the root separate even in filtered views.
				if app := coverage.Application; app != nil {
					coverage.Operations = slices.DeleteFunc(coverage.Operations, func(op learn.OperationProgress) bool { return op.ID == app.ID })
				}
			}
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			return encoder.Encode(coverage)
		}
		fmt.Print(coverage.Render(*focus, *missing))
		return nil
	}
	if *milestones {
		report, err := displayMilestones(m, *verify)
		if err != nil {
			return err
		}
		plan, planErr := learn.ReadDiscoveryPlan(m, report.Milestones)
		review := reviewProgress(m, plan)
		if planErr != nil {
			fmt.Fprintln(os.Stderr, "Ignoring discovery plan:", planErr)
		}
		var commands *learn.InterfaceProgress
		if m.Synthesis != nil {
			if p, err := learn.ReadInterfaceProgress(m); err == nil {
				commands = p
			} else {
				fmt.Fprintln(os.Stderr, "Coverage unavailable.", err)
			}
		}
		if *asJSON {
			encoder := json.NewEncoder(os.Stdout)
			encoder.SetIndent("", "  ")
			if err := encoder.Encode(struct {
				*gate.MilestoneReport
				Plan     *learn.DiscoveryPlan       `json:"discovery_plan,omitempty"`
				Review   *learn.ExplorationProgress `json:"exploration,omitempty"`
				Commands *learn.InterfaceProgress   `json:"executable_coverage,omitempty"`
			}{report, plan, review, commands}); err != nil {
				return err
			}
		} else {
			fmt.Print(report.Render())
			if plan != nil && plan.Declared && plan.OptionCounts().Total > 0 {
				fmt.Println(plan.ProposalSummary() + ". See docs/DISCOVERY-PLAN.md for sources and pending probes.")
			} else if plan != nil {
				fmt.Print(plan.Render())
			}
			if review != nil {
				fmt.Print(review.Render())
			}
			if commands != nil {
				fmt.Println(strings.Join(commands.Summary(), "\n"))
			}
		}
		if report.Verification == "failed" {
			return fmt.Errorf("milestone verification failed")
		}
		return nil
	}
	fmt.Print(gate.Status(m))
	return nil
}

// ---- target ----

func runTarget(args []string) error {
	if len(args) < 2 || args[0] != "add" {
		return fmt.Errorf("usage: boundaries target add <name> [--module M] [--package DIR] [--ident I]")
	}
	fs := newFlags("target add")
	module := fs.String("module", "", "module path, crate, gem, npm or distribution name")
	pkg := fs.String("package", "", "package directory (default packages/<name>)")
	ident := fs.String("ident", "", "identifier inside the language (default: the project name)")
	if err := fs.Parse(args[2:]); err != nil {
		return err
	}
	name := args[1]
	if !manifest.KnownTarget(name) {
		return fmt.Errorf("unknown target %q (known: %s)", name, strings.Join(manifest.KnownTargets, ", "))
	}
	m, err := project()
	if err != nil {
		return err
	}
	if _, ok := m.Targets[name]; ok {
		return fmt.Errorf("target %s already exists", name)
	}
	t := manifest.DefaultTarget(name, m.Name, "github.com/example")
	if *module != "" {
		t.Module = *module
	}
	if *pkg != "" {
		t.Package = *pkg
	}
	if *ident != "" {
		t.Ident = *ident
	}
	m.Targets[name] = t
	if err := m.Save(); err != nil {
		return err
	}
	fmt.Printf("added target %s (%s, %s); run `boundaries compile` to scaffold and emit it\n", name, t.Package, t.Module)
	if be := backend.Backends[name]; be != nil {
		fmt.Printf("its conformance runner needs %s on PATH\n", be.Toolchain())
	}
	return nil
}

// ---- learn ----

func llmTraceFlag(fs *flag.FlagSet) *string {
	return fs.String("trace-llm", "off", "local LLM trace content capture: off, errors, or all")
}

func contextFlag(fs *flag.FlagSet, opts *learn.Options) {
	fs.Func("context-tokens", fmt.Sprintf("soft input token budget (default %d, -1 disables compaction)", learn.DefaultContextTokens), func(value string) error {
		n, err := strconv.Atoi(value)
		if err != nil || n < -1 || n == 0 || n > 1<<28 {
			return fmt.Errorf("use a positive token count up to %d or -1", 1<<28)
		}
		opts.ContextTokens = n
		return nil
	})
}

func plannerFlags(fs *flag.FlagSet, opts *learn.Options) {
	contextFlag(fs, opts)
	fs.Func("planner", "milestone planner, react (default) or rlm (experimental, requires Deno 2)", opts.SetPlanner)
}

func runLearn(args []string) error {
	fs := newFlags("learn")
	var opts learn.Options
	contextFlag(fs, &opts)
	traceMode := llmTraceFlag(fs)
	var symbols multiFlag
	fs.Var(&symbols, "symbol", "oracle symbol ID or IR function name to learn (repeatable; default: every planned symbol with fixtures)")
	model := fs.String("model", learn.DefaultModel, "dspy provider/model name (anthropic/..., openai/..., or a model an OpenAI-compatible --api-base serves)")
	apiBase := fs.String("api-base", "", "provider endpoint override, e.g. a local OpenAI-compatible server")
	effort := fs.String("effort", "high", "reasoning effort: low, medium, high, xhigh or max")
	attempts := fs.Int("attempts", 4, "repair attempts per symbol")
	targets := fs.String("targets", "", "comma-separated subset of targets to verify against")
	dry := fs.Bool("dry-run", false, "print the prompts or extraction queue without calling the model")
	extract := fs.Int("extract", 0, "discover, measure, and learn up to N planned symbols using oracle.probe")
	fromPlan := fs.Bool("from-plan", false, "use the reviewed symbols and inputs in docs/NEXT-MILESTONE.json")
	instructions := fs.String("ir-instructions", "", "path to revised IR transcription rules")
	if err := fs.Parse(args); err != nil {
		return err
	}
	m, err := project()
	if err != nil {
		return err
	}
	list, err := gate.TargetList(m, *targets)
	if err != nil {
		return err
	}
	opts.Model, opts.APIBase, opts.Effort, opts.Out = *model, *apiBase, *effort, os.Stdout
	opts.MaxAttempts, opts.DryRun, opts.FromPlan, opts.Symbols, opts.Targets = *attempts, *dry, *fromPlan, symbols, list
	if err := opts.EnableLLMTrace(m, *traceMode); err != nil {
		return err
	}
	if *instructions != "" {
		data, err := os.ReadFile(*instructions)
		if err != nil {
			return err
		}
		opts.IRInstructions = strings.TrimSpace(string(data))
		if opts.IRInstructions == "" {
			return fmt.Errorf("IR transcription rules are empty")
		}
	}
	if *fromPlan && *extract == 0 {
		return fmt.Errorf("--from-plan requires --extract N")
	}
	if *extract != 0 {
		if *extract < 0 || len(symbols) > 0 || *targets != "" {
			return fmt.Errorf("--extract requires a positive limit and cannot be combined with --symbol or --targets")
		}
		return learn.Expand(context.Background(), m, opts, *extract)
	}
	results, err := learn.Run(context.Background(), m, opts)
	if err != nil {
		return err
	}
	failed := 0
	for _, r := range results {
		if !r.OK && !*dry {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d symbol(s) not learned", failed)
	}
	return nil
}

func runAdvance(args []string) error {
	fs := newFlags("advance")
	var opts learn.Options
	plannerFlags(fs, &opts)
	traceMode := llmTraceFlag(fs)
	model := fs.String("model", learn.DefaultModel, "DSPi provider/model name")
	apiBase := fs.String("api-base", "", "provider endpoint override")
	effort := fs.String("effort", "medium", "model reasoning effort")
	focus := fs.String("focus", "", "oracle area or CLI behavior to work on")
	rounds := fs.Int("rounds", 3, "maximum planning and extraction rounds")
	steps := fs.Int("steps", 8, "maximum planner iterations per attempt")
	attempts := fs.Int("attempts", 4, "repair attempts per learned symbol")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("usage: boundaries advance [--rounds N] [--focus TOPIC] [--model MODEL]")
	}
	m, err := project()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	opts.Model, opts.APIBase, opts.Effort, opts.Out, opts.MaxAttempts = *model, *apiBase, *effort, os.Stdout, *attempts
	if err := opts.EnableLLMTrace(m, *traceMode); err != nil {
		return err
	}
	return learn.Advance(ctx, m, opts, *focus, *rounds, *steps)
}

func runGoalCommand(command string, args []string) error {
	if command == "work" && len(args) > 0 && args[0] == "steer" {
		return runWorkSteer(args[1:])
	}
	fs := newFlags(command)
	status := fs.Bool("status", false, "print the saved goal without running work")
	settings := goalFlags(fs, command != "goal")
	var baseline, asJSON bool
	var acquire *bool
	if command == "work" {
		fs.BoolVar(&baseline, "baseline", false, "print the current executable, case IDs and authority fingerprints as JSON without starting work")
		fs.BoolVar(&asJSON, "json", false, "print the saved work and autonomy window with --status")
		acquire = fs.Bool("acquire", true, "investigate missing compiler rules (disable for a frozen control)")
		fs.Func("change-author", "reported author of observed external changes (codex, human or other)", func(s string) error {
			if !slices.Contains([]string{"codex", "human", "other"}, s) {
				return fmt.Errorf("expected codex, human or other")
			}
			settings.options.ChangeAuthor = s
			return nil
		})
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if acquire != nil {
		settings.options.DisableAcquisition = !*acquire
	}
	if fs.NArg() != 0 || (*status && (len(settings.milestones) > 0 || settings.options.Handoff != "" || settings.options.DiscoverOnly || settings.options.Explore)) {
		return fmt.Errorf("usage: boundaries %s [--status | --milestone ID] [--rounds N]", command)
	}
	if settings.options.DiscoverOnly && settings.options.Explore {
		return fmt.Errorf("choose --explore or --discover-only")
	}
	m, err := project()
	if err != nil {
		return err
	}
	if command == "work" {
		settings.projectDefaults(m)
	}
	if baseline || asJSON {
		if baseline && (*status || len(settings.milestones) > 0 || settings.focus != "" || settings.options.Phase != "" || settings.options.Handoff != "" || settings.options.DiscoverOnly || settings.options.Explore) || !baseline && !*status {
			return fmt.Errorf("use work --baseline or work --status --json")
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if baseline {
			report, err := learn.ReadWorkBaseline(m)
			if err != nil {
				return err
			}
			return enc.Encode(report)
		}
		report, err := learn.ReadThroughput(m)
		if errors.Is(err, os.ErrNotExist) && learn.CanQueueExecutable(m) {
			// Inventory workers checkpoint their option progress with the
			// roadmap. They do not maintain a command-driver throughput file.
			state, goalErr := learn.ReadGoal(m)
			if goalErr == nil && state.CLIOptions != nil {
				return enc.Encode(state)
			}
			if goalErr != nil && !errors.Is(goalErr, os.ErrNotExist) {
				return goalErr
			}
		}
		if err != nil {
			return err
		}
		return enc.Encode(report)
	}
	if *status {
		active, known := false, false
		hasExecutable := false
		if command == "work" {
			if st, err := learn.ReadExecutable(m); err != nil {
				return err
			} else if st != nil {
				fmt.Print(st.Render())
				hasExecutable = true
			}
			active, known = learn.WorkerActive(m)
			if active {
				fmt.Println("Worker active · a goal or work process holds this project")
			} else if known {
				fmt.Println("Worker stopped · showing the last checkpoint and current project coverage")
			}
			if summary, err := learn.ReadThroughput(m); err == nil {
				fmt.Println("Work throughput")
				for _, line := range summary.Lines() {
					fmt.Println("  " + line)
				}
			}
			if m.Synthesis != nil {
				p, err := learn.ReadInterfaceProgress(m)
				if err != nil {
					return err
				}
				if !learn.UsesInventoryRoadmap(m) || p.Queue.IsLatestStandalone(m) || settings.focus != "" {
					fmt.Print(p.Render(settings.focus, false))
				}
				if p.Queue != nil && p.Queue.IsLatestStandalone(m) {
					goal, err := learn.ReadWorkGoal(m)
					if err != nil {
						return err
					}
					steering, err := learn.WorkSteeringStatus(m, goal)
					if err != nil {
						return err
					}
					fmt.Print(steering)
					if (active || !known) && (p.Queue.Status == "running" || p.Queue.Status == "waiting") {
						prog, err := learn.WorkProgress(m, p.Queue.RunID)
						if err != nil {
							return err
						}
						fmt.Print(prog)
					}
					return nil
				}
			}
			p, planErr := learn.ReadDiscoveryPlan(m, nil)
			if review := reviewProgress(m, p); review != nil {
				fmt.Print(review.Render())
			}
			if planErr != nil {
				fmt.Fprintln(os.Stderr, "Ignoring discovery plan:", planErr)
			} else if p != nil && p.Declared && p.OptionCounts().Total > 0 {
				fmt.Println(p.OptionCounts().Summary())
			} else if p != nil {
				fmt.Print(p.Render())
			}
		}
		state, err := learn.ReadGoal(m)
		if errors.Is(err, os.ErrNotExist) {
			if hasExecutable {
				return nil
			}
			if command == "work" {
				fmt.Println("No saved goal. Run boundaries work to start on the project roadmap.")
			} else {
				fmt.Println("No saved goal. Start one with boundaries goal --milestone ID.")
			}
			fmt.Println("Run boundaries status --milestones to list milestone IDs.")
			return nil
		}
		if err != nil {
			return err
		}
		if command == "work" && m.Synthesis != nil {
			// The executable panel above reconciles the saved queue with
			// the current artifact. Don't repeat an old goal snapshot.
			state.Capabilities = nil
		}
		fmt.Print(state.Render())
		if command == "work" {
			steering, err := learn.WorkSteeringStatus(m, state)
			if err != nil {
				return err
			}
			fmt.Print(steering)
		}
		if command == "work" && (active || !known) && state.RunID != "" && (state.Status == "running" || state.Status == "waiting") {
			progress, err := learn.WorkProgress(m, state.RunID)
			if err != nil {
				return err
			}
			fmt.Print(progress)
		}
		return nil
	}
	if command == "work" && !settings.options.DiscoverOnly {
		config, err := readProjectConfig(m)
		if err != nil {
			return err
		}
		resolved, err := launchDefaults(fs, settings).resolve(m, config)
		if err != nil {
			return err
		}
		settings = &resolved
	}
	if settings.options.DiscoverOnly {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		settings.options.Out = os.Stdout
		return settings.work(ctx, m)
	}
	if settings.pprof != "" && !settings.options.Explore {
		stopProfiling, err := startPprof(settings.pprof, os.Stderr)
		if err != nil {
			return err
		}
		defer stopProfiling()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	settings.options.Out = os.Stdout
	if err := settings.options.EnableLLMTrace(m, settings.traceMode); err != nil {
		return err
	}
	if command == "work" {
		return settings.work(ctx, m)
	}
	return learn.Goal(ctx, m, settings.options, settings.milestones, settings.focus, settings.rounds, settings.steps)
}

type goalSettings struct {
	modelSet   bool
	options    learn.Options
	jobs       *int
	milestones multiFlag
	traceMode  string
	pprof      string
	focus      string
	rounds     int
	steps      int
}

func comparisonJobs(fs *flag.FlagSet) *int {
	jobs := synthesis.DefaultJobs()
	fs.Func("jobs", fmt.Sprintf("maximum concurrent comparison cases, 1 to %d (default %d)", synthesis.MaxJobs, jobs), func(s string) error {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > synthesis.MaxJobs {
			return fmt.Errorf("expected 1 to %d jobs", synthesis.MaxJobs)
		}
		jobs = n
		return nil
	})
	return &jobs
}

func goalFlags(fs *flag.FlagSet, continuous bool) *goalSettings {
	s := new(goalSettings)
	plannerFlags(fs, &s.options)
	selection := "roadmap milestone ID to verify (repeatable)"
	if continuous {
		s.jobs = comparisonJobs(fs)
		selection = "roadmap milestone ID or executable operation ID such as cli:request (repeatable)"
	}
	fs.Var(&s.milestones, "milestone", selection)
	fs.StringVar(&s.traceMode, "trace-llm", "off", "local LLM trace content capture: off, errors, or all")
	fs.StringVar(&s.pprof, "pprof", "", "serve /varz and Go profiles on a loopback address, e.g. 127.0.0.1:6060")
	s.options.Model = learn.DefaultModel
	if continuous {
		fs.Func("model", "DSPi provider/model name (default "+learn.DefaultModel+"). Use --model= for local deterministic work only", func(value string) error {
			s.modelSet = true
			s.options.Model = strings.TrimSpace(value)
			s.options.NoModel = s.options.Model == ""
			return nil
		})
	} else {
		fs.StringVar(&s.options.Model, "model", learn.DefaultModel, "DSPi provider/model name")
	}
	fs.StringVar(&s.options.APIBase, "api-base", "", "provider endpoint override")
	effort := "medium"
	if fs.Name() == "code" {
		effort = learn.AutoEffort
	}
	fs.StringVar(&s.options.Effort, "effort", effort, "model reasoning effort (auto selects by task, or set a fixed level)")
	fs.StringVar(&s.focus, "focus", "", "additional guidance for milestone planning")
	roundLimit, roundHelp := 3, "maximum work rounds before saving the resume point"
	if continuous {
		fs.StringVar(&s.options.ModelScope, "model-scope", "all", "allow provider calls for all modules or acquisition only (all, acquisition)")
		fs.IntVar(&s.options.MaxModelCalls, "max-model-calls", 0, "maximum DSPi requests per worker invocation (0 for no limit)")
		fs.Float64Var(&s.options.StopAfterUSD, "stop-after-usd", 0, "stop new requests after this much provider-reported USD, or on missing price (0 disables)")
		fs.StringVar(&s.options.Handoff, "handoff", "", "queue a durable command milestone or cli: operation and run it if the project is idle")
		fs.StringVar(&s.options.Phase, "phase", "", "synthesis phase (discovery, capabilities, adapters, ir, shell, acceptance, executable or all)")
		fs.Func("review-planner", "interface and capability reviews, react (default) or rlm (experimental, requires Deno 2)", s.options.SetReviewPlanner)
		fs.BoolVar(&s.options.DiscoverOnly, "discover-only", false, "save proposed IR milestones without implementing them")
		fs.BoolVar(&s.options.Explore, "explore", false, "continue read-only DSPi reviews of oracle source, saving proposed tests")
		roundLimit = 0
		roundHelp += " (0 keeps retrying automated work)"
	}
	fs.IntVar(&s.rounds, "rounds", roundLimit, roundHelp)
	fs.IntVar(&s.steps, "steps", 8, "maximum planner iterations per attempt")
	fs.IntVar(&s.options.MaxAttempts, "attempts", 4, "repair attempts per learned symbol")
	return s
}

func (s *goalSettings) projectDefaults(m *manifest.Manifest) {
	if !s.modelSet && m.Synthesis != nil && m.Synthesis.LocalByDefault {
		s.options.Model = ""
		s.options.NoModel = true
	}
}

func (s *goalSettings) work(ctx context.Context, m *manifest.Manifest) error {
	if s.jobs != nil {
		ctx = synthesis.WithJobs(ctx, *s.jobs)
	}
	return learn.Work(ctx, m, s.options, s.milestones, s.focus, s.rounds, s.steps)
}

type multiFlag []string

func (f *multiFlag) String() string     { return strings.Join(*f, ",") }
func (f *multiFlag) Set(v string) error { *f = append(*f, v); return nil }

// ---- handoff ----

func runHandoff(args []string) error {
	fs := newFlags("handoff")
	date := fs.String("date", time.Now().Format("2006-01-02"), "checkpoint date")
	title := fs.String("title", "", "short title for the checkpoint")
	if err := fs.Parse(args); err != nil {
		return err
	}
	m, err := project()
	if err != nil {
		return err
	}
	path, err := scaffold.Handoff(m, *date, *title)
	if err != nil {
		return err
	}
	fmt.Printf("created %s; fill it in, then update the checkpoint section of HANDOFF.md to point at it\n", path)
	p, err := gate.CollectProgress(m, *date, *title)
	if err != nil {
		return err
	}
	record, err := gate.AppendProgress(m, p)
	if err != nil {
		return err
	}
	rel, _ := filepath.Rel(m.Root(), record)
	fmt.Printf("recorded the checkpoint's measurements in %s\n", rel)
	return nil
}

// ---- balance and ownership ----

func runBalance(args []string) error {
	fs := newFlags("balance")
	targets := fs.String("targets", "", "comma-separated subset of targets")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	top := fs.Int("top", 20, "candidates to list (0 lists all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	m, err := project()
	if err != nil {
		return err
	}
	list, err := gate.TargetList(m, *targets)
	if err != nil {
		return err
	}
	b, diags, err := gate.LoadIR(m, false)
	if err != nil {
		for _, d := range diags {
			fmt.Fprintln(os.Stderr, d)
		}
		return err
	}
	rep, _, err := gate.Balance(m, b, list)
	if err != nil {
		return err
	}
	if *asJSON {
		out, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(out))
		return nil
	}
	fmt.Print(rep.Render(*top))
	return nil
}

func runOwnership(args []string) error {
	sub := "show"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs := newFlags("ownership " + sub)
	force := fs.Bool("force", false, "init: replace an existing ledger")
	if err := fs.Parse(args); err != nil {
		return err
	}
	m, err := project()
	if err != nil {
		return err
	}
	b, diags, err := gate.LoadIR(m, false)
	if err != nil {
		for _, d := range diags {
			fmt.Fprintln(os.Stderr, d)
		}
		return err
	}
	path := ownership.Path(m)
	rel, _ := filepath.Rel(m.Root(), path)
	cases, _ := conformance.LoadDir(m.Path(m.IR.Conformance))
	switch sub {
	case "init":
		if _, err := os.Stat(path); err == nil && !*force {
			return fmt.Errorf("%s exists; review it, or pass --force to replace it", rel)
		}
		rep, _, err := gate.Balance(m, b, m.TargetNames())
		if err != nil {
			return err
		}
		l := ownership.Seed(b, cases, rep, m.Oracle.Name)
		if err := l.Save(path); err != nil {
			return err
		}
		fmt.Printf("seeded %s: %d shared and %d remaining decision(s), all marked seeded; review each, group shared functions into decisions, and drop \"seeded\"\n", rel, len(l.Shared), len(l.Remaining))
		return nil
	case "check", "show":
		l, err := ownership.Load(path)
		if err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("no ledger at %s; `boundaries ownership init` seeds one", rel)
			}
			return err
		}
		problems, notes := l.Check(m, b, m.TargetNames(), cases)
		if sub == "show" {
			fmt.Println(l.Scope)
			fmt.Println("\nShared decisions")
			for _, s := range l.Shared {
				fmt.Printf("  - %s\n    IR: %s\n    evidence: %s\n", s.Decision, strings.Join(s.Functions, ", "), s.Evidence)
			}
			fmt.Println("\nRemaining shell decisions")
			for _, r := range l.Remaining {
				fmt.Printf("  - %s\n    sources: %s\n    evidence: %s\n", r.Decision, strings.Join(r.Sources, ", "), r.Evidence)
				if r.Next != "" {
					fmt.Printf("    next: %s\n", r.Next)
				}
			}
			fmt.Println()
		}
		for _, n := range notes {
			fmt.Println("note: " + n)
		}
		for _, p := range problems {
			fmt.Println("problem: " + p)
		}
		if len(problems) > 0 {
			return fmt.Errorf("%d ledger problem(s)", len(problems))
		}
		fmt.Printf("%s: %d shared, %d remaining; consistent with the IR and the packages\n", rel, len(l.Shared), len(l.Remaining))
		return nil
	}
	return fmt.Errorf("usage: boundaries ownership [show|check|init [--force]]")
}

// ---- skills ----

func runSkills(args []string) error {
	if len(args) != 1 || args[0] != "install" {
		return fmt.Errorf("usage: boundaries skills install")
	}
	m, err := project()
	if err != nil {
		return err
	}
	written, err := scaffold.Skills(m)
	if err != nil {
		return err
	}
	for _, f := range written {
		fmt.Println("installed " + f)
	}
	return nil
}
