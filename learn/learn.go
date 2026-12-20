// Package learn drives a model through the transcription loop for one
// oracle symbol at a time: it hands the model the oracle's source, the
// fixtures measured from it and the IR reference, splices the IR the model
// returns into the module, and repairs with the checker's diagnostics and the
// conformance runners' failures until every target replays the fixtures.
//
// The gate is the judge, not the model: nothing the model writes is kept
// unless `ir check` passes and every target's runner replays the symbol's
// fixtures. Transcripts land under .boundaries/learn/ for review.
package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/dspi"

	"github.com/wallyqs/boundaries.dev/conformance"
	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/ir"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/ownership"
)

// Options configure a learn run.
type Options struct {
	// ConfirmMeasurement connects an interactive session to the first
	// execution of an oracle. No model or steering text can answer it.
	ConfirmMeasurement func(context.Context, MeasurementRequest) (bool, error)
	ReviewMeasurement  bool
	// ChangeAuthor labels detected external edits. It cannot confer credit.
	ChangeAuthor string
	// DisableAcquisition runs existing rules without investigating new ones.
	DisableAcquisition bool
	// ModelScope restricts provider access to designated worker modules.
	// Empty or "all" permits the ordinary configured modules.
	ModelScope    string
	MaxModelCalls int
	StopAfterUSD  float64
	spend         *workBudget
	// Model is a dspy "provider/model" name: "anthropic/claude-opus-5-5",
	// "openai/gpt-4o-mini", or any name an OpenAI-compatible server at
	// APIBase serves. A bare "claude-*" name means the anthropic provider.
	Model string
	// NoModel prevents all provider fallbacks, including after acceptance.
	// It is set by an explicit empty model in work or code.
	NoModel bool
	// APIBase overrides the provider's endpoint (a local OpenAI-compatible
	// server, a proxy). Empty uses the provider's default.
	APIBase string
	// Per-session credentials do not enter manifests, subprocesses, traces
	// or the steering journal.
	providerKey string
	// LM, when set, serves the requests instead of the one Model names.
	LM          dspi.LM
	Effort      string
	MaxAttempts int
	// ContextTokens is a soft input budget. Zero uses the default and -1
	// keeps unabridged prompts for comparisons.
	ContextTokens int
	// Planner selects the milestone planner. Empty uses ReAct.
	Planner string
	// ReviewPlanner selects read-only interface and capability discovery.
	// It never controls executable assembly, verification or repair.
	ReviewPlanner string
	// IRInstructions replaces the transcription rules when supplied.
	IRInstructions string
	DryRun         bool
	FromPlan       bool
	// DiscoverOnly inventories candidates without installing probes or learning IR.
	DiscoverOnly bool
	// Phase selects an explicitly requested synthesis queue.
	Phase string
	// Handoff requests a durable executable milestone by name.
	Handoff string
	// Explore extends discovery with resumable, read-only DSPi reviews.
	Explore bool
	// StartDiscover starts a steerable worker in discovery mode.
	StartDiscover bool
	// Symbols are contract symbol IDs or IR function names; empty means
	// every planned symbol that has fixtures.
	Symbols []string
	Targets []string
	Out     io.Writer
	// goalSymbols constrains planning to the goal's open oracle symbols.
	goalSymbols        []string
	commandIDs         []string // exact operation set from one or more executable milestones
	optionIDs          []string // selected new options in a scoped executable build
	roadmapCommands    []string // extra command leaves requested by an unfiltered roadmap
	discovery          *gate.MilestoneDiscovery
	discoveryMilestone string
	discoveryPlan      *DiscoveryPlan
	plannerNotes       *plannerNotes
	consumePrepared    bool // Process fully prepared milestones in order after roadmap acceptance.
	verifiedProbes     []gate.MilestoneSymbolStatus
	draftCandidates    []*contract.Symbol
	localReplay        *helperReplay
	transcriptRoot     string
	discoveryPrefer    []string
	discoverySkip      map[string]bool
	designPass         bool
	designFailures     map[string]discoveryFailure
	probePreflight     *probePreflightCache
	adapterFeedback    map[string]string
	steeringGuidance   string
	modelContext       context.Context
	modelStage         string
	acquisitionModel   bool
	synthesisQueue     *synthesisQueue
	workRetryDelay     time.Duration
	workRunID          string
	workRun            *WorkRun
	trace              *llmTrace
	turn               *traceScope
	progress           func(WorkEvent)
}

// Task is one symbol to transcribe.
type Task struct {
	SymbolID    string
	FuncName    string
	Signature   string
	Source      string // the oracle source shown to the model
	SourceRef   string
	Cases       []*conformance.Case
	draft       *measuredDraft
	conditional bool
	helpers     *ownership.Ledger
	// A repair is evaluated on a staged copy of a previously verified binding.
	repair          *ir.Func
	transcriptRoot  string
	counterexamples []string
	history         *draftHistory
}

// Result is the outcome of one task.
type Result struct {
	Task       *Task
	Attempts   int
	OK         bool
	Transcript string
	Reason     string
}

// FuncNameFor maps an oracle symbol ID to its default IR function name.
func FuncNameFor(symbol string) string { return contract.FuncNameFor(symbol) }

// Plan lists the tasks: every selected symbol whose fixtures exist.
func Plan(m *manifest.Manifest, b *ir.Bundle, opts Options) ([]*Task, []string, error) {
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return nil, nil, err
	}
	byFunc := map[string][]*conformance.Case{}
	for _, c := range cases {
		byFunc[c.Function] = append(byFunc[c.Function], c)
	}
	var c *contract.Contract
	if m.Oracle.Inventory != nil {
		c, _ = contract.Load(m.Path(m.Oracle.Inventory.Contract))
	}
	helpers := reviewedHelpers(m, b, c, byFunc)
	var tasks []*Task
	var skipped []string
	consider := func(id, signature, source string, line int) {
		fn := FuncNameFor(id)
		if _, exists := b.Funcs[fn]; exists {
			skipped = append(skipped, fmt.Sprintf("%s: @%s already exists in the IR", id, fn))
			return
		}
		fixtures := byFunc[fn]
		if len(fixtures) == 0 {
			skipped = append(skipped, fmt.Sprintf("%s: no fixtures for @%s; measure it first (a function the oracle was never measured on cannot be verified)", id, fn))
			return
		}
		src, ref := oracleSource(m, source, line, id)
		task := &Task{SymbolID: id, FuncName: fn, Signature: signature, Source: src, SourceRef: ref, Cases: fixtures}
		task.helpers = helpers[fn]
		task.transcriptRoot = opts.transcriptRoot
		task.draft = matchingDraft(opts.draftCandidates, b, byFunc, task)
		tasks = append(tasks, task)
	}
	if len(opts.Symbols) > 0 {
		for _, want := range opts.Symbols {
			found := false
			if c != nil {
				for _, s := range c.Symbols {
					if s.ID == want || FuncNameFor(s.ID) == strings.TrimPrefix(want, "@") {
						consider(s.ID, s.Signature, s.Source, s.Line)
						found = true
					}
				}
			}
			if !found {
				consider(strings.TrimPrefix(want, "@"), "", "", 0)
			}
		}
		return tasks, skipped, nil
	}
	if c == nil {
		return nil, nil, fmt.Errorf("no contract; run `boundaries contract inventory`, or name symbols with --symbol")
	}
	for _, s := range c.Symbols {
		planned := false
		for _, claim := range s.Targets {
			if claim.Status == contract.Planned {
				planned = true
			}
		}
		if !planned {
			continue
		}
		if s.Kind != "func" && s.Kind != "method" {
			continue
		}
		consider(s.ID, s.Signature, s.Source, s.Line)
	}
	return tasks, skipped, nil
}

// oracleSource selects the recorded definition and relevant same-file
// helpers where available, falling back to a bounded source window.
func oracleSource(m *manifest.Manifest, source string, line int, id string) (string, string) {
	if source == "" {
		return "(no source recorded in the contract; rely on the fixtures)", ""
	}
	root, err := os.OpenRoot(m.Path(m.Oracle.Path))
	if err != nil {
		return "(oracle checkout is not readable: " + err.Error() + ")", source
	}
	defer root.Close()
	data, err := root.ReadFile(source)
	if err != nil {
		return "(source " + source + " is not readable: " + err.Error() + ")", source
	}
	if cSource(source) && line > 0 {
		if excerpt := cExcerpt(source, data, line, id); excerpt != "" {
			return excerpt, source
		}
	}
	text := string(data)
	if strings.HasSuffix(source, ".py") && line > 0 && m.Synthesis != nil && m.Synthesis.Python {
		lines := strings.Split(text, "\n")
		if line <= len(lines) {
			end := line
			for end < len(lines) && end < line+100 {
				if s := lines[end]; s != "" && s[0] != ' ' && s[0] != '\t' {
					break
				}
				end++
			}
			return fmt.Sprintf("# %s:%d\n%s", source, line, strings.Join(lines[line-1:end], "\n")), source
		}
	}
	if strings.HasSuffix(source, ".go") {
		if m.Goal != nil && m.Goal.AdapterRepair != nil && m.Goal.AdapterRepair.Discover != nil && strings.Contains(id, ".") {
			lines := strings.Split(text, "\n")
			pos := branchLocation(source, lines, line, id)
			if pos.parent != "" && strings.HasPrefix(id, pos.parent+".") {
				if pos.isCondition(id) && pos.condition != "" {
					return fmt.Sprintf("// %s:%d, return only the measured boolean condition inside %s\n%s", source, line, pos.parent, pos.condition), source
				}
				if pos.isSequence(id) && pos.sequenceEnd > 0 {
					return fmt.Sprintf("// %s:%d, measured sequence inside %s, starting with an empty list\n%s", source, line, pos.parent, strings.Join(lines[line-1:pos.sequenceEnd], "\n")), source
				}
				if pos.isChoice(id) && pos.caseHeaders != "" {
					return fmt.Sprintf("// %s:%d, case selection inside %s. Return the receiver field name of the first matching case in source order. An explicit default returns \"default\". No match and no default returns \"\". Case actions are outside the probe.\n%s", source, line, pos.parent, pos.caseHeaders), source
				}
				return fmt.Sprintf("// %s:%d, measured statement inside %s\n%s", source, line, pos.parent, strings.Join(lines[line-1:pos.end], "\n")), source
			}
		}
		if excerpt := goDecl(text, line); excerpt != "" {
			if strings.Count(text, "\n") <= 400 {
				return "// " + source + " (whole file; the symbol is " + id + ")\n" + text, source
			}
			return "// " + source + ", declaration of " + id + " and referenced declarations from this file\n" + excerpt, source
		}
	}
	return sourceWindow(source, text, line), source
}

func sourceWindow(source, text string, line int) string {
	if strings.Count(text, "\n") <= 600 {
		return "// " + source + "\n" + text
	}
	lines := strings.Split(text, "\n")
	line = min(len(lines), max(1, line))
	lo, hi := max(0, line-40), min(len(lines), line+120)
	return fmt.Sprintf("// %s lines %d-%d\n%s", source, lo+1, hi, strings.Join(lines[lo:hi], "\n"))
}

func goDecl(src string, line int) string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "oracle.go", src, parser.ParseComments)
	if err != nil {
		return ""
	}
	lines := strings.Split(src, "\n")
	bounds := func(d ast.Decl) (int, int) {
		start := fset.Position(d.Pos()).Line
		end := fset.Position(d.End()).Line
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Doc != nil {
			start = fset.Position(fd.Doc.Pos()).Line
		}
		return start, end
	}
	var root ast.Decl
	parents := make(map[any]ast.Decl)
	for _, d := range f.Decls {
		start, end := bounds(d)
		if line >= start && line <= end {
			root = d
		}
		switch decl := d.(type) {
		case *ast.FuncDecl:
			parents[decl] = decl
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				parents[spec] = decl
			}
		}
	}
	if root == nil {
		return ""
	}
	var excerpts []string
	seen := make(map[ast.Decl]bool)
	remainingLines := 150
	var visit func(ast.Decl)
	visit = func(d ast.Decl) {
		if seen[d] {
			return
		}
		seen[d] = true
		start, end := bounds(d)
		size := end - start + 1
		if d != root && size > remainingLines {
			return
		}
		excerpts = append(excerpts, strings.Join(lines[start-1:end], "\n"))
		remainingLines -= size
		ast.Inspect(d, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || id.Obj == nil {
				return true
			}
			if dependency := parents[id.Obj.Decl]; dependency != nil {
				visit(dependency)
			}
			return true
		})
	}
	visit(root)
	return strings.Join(excerpts, "\n\n")
}

// Run executes every task and returns the results.
func Run(ctx context.Context, m *manifest.Manifest, opts Options) ([]*Result, error) {
	return runLearn(ctx, m, opts, false)
}

func runLearn(ctx context.Context, m *manifest.Manifest, opts Options, staged bool) ([]*Result, error) {
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	if opts.Model == "" {
		opts.Model = DefaultModel
	}
	if opts.Effort == "" {
		opts.Effort = "high"
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = 4
	}
	b, diags, err := gate.LoadIR(m, false)
	if err != nil {
		for _, d := range diags {
			fmt.Fprintln(opts.Out, d)
		}
		return nil, fmt.Errorf("the IR must check before learning: %v", err)
	}
	tasks, skipped, err := Plan(m, b, opts)
	if err != nil {
		return nil, err
	}
	for _, s := range skipped {
		fmt.Fprintln(opts.Out, "skip: "+s)
	}
	if len(tasks) == 0 {
		return nil, fmt.Errorf("nothing to learn")
	}
	rules := opts.IRInstructions
	if rules == "" {
		rules = transcriptionRules
	}
	if staged && len(skipped) == 0 && len(tasks) == len(opts.Symbols) {
		if results, err := checkProjectionBatch(ctx, m, opts, b, tasks, rules); results != nil || err != nil {
			return results, err
		}
	}
	var results []*Result
	for _, t := range tasks {
		fmt.Fprintf(opts.Out, "\n== %s -> @%s (%d fixture(s))\n", t.SymbolID, t.FuncName, len(t.Cases))
		draft, err := opts.synthesisQueue.conditionalDraft(b, t)
		if err != nil {
			return results, err
		}
		if draft != nil {
			t.draft, t.conditional = draft, true
		}
		r, err := runTask(ctx, m, opts, taskInstructions(m, b, rules, t, opts), t)
		if err != nil {
			return results, err
		}
		results = append(results, r)
		if r.OK && r.Attempts == 0 && t.draft != nil {
			fmt.Fprintf(opts.Out, "ok: @%s replays its fixtures on every target using a draft from %s. Transcript %s\n", t.FuncName, t.draft.origin(), r.Transcript)
		} else if r.OK {
			fmt.Fprintf(opts.Out, "ok: @%s replays its fixtures on every target after %d attempt(s); transcript %s\n", t.FuncName, r.Attempts, r.Transcript)
		} else {
			fmt.Fprintf(opts.Out, "FAILED: @%s after %d attempt(s): %s; transcript %s\n", t.FuncName, r.Attempts, r.Reason, r.Transcript)
		}
		// Later tasks see the functions earlier ones landed.
		if b, _, err = gate.LoadIR(m, false); err != nil {
			return results, err
		}
	}
	return results, nil
}

const primer = `BoundariesIR in one page. A module holds records, hosts and functions:

  record @Name { field: type, ... }
  func @name(%p: type, ...) -> type [throws] attributes { oracle = "<source>:<symbol>" [, public = false] } { ... }

Types: bool, i64, f64, string, bytes, list<T>, optional<T>, @Record. Strings are code-point sequences.
Statements (one per line; operands are %bindings or literals, never nested expressions):
  %x := <op> (operands) [: type]   declare   (ascribe core.list and core.none: %l := core.list : list<i64>)
  %x = <op> (operands)             mutate an existing binding (same type)
  %x = core.copy (%other)          copy an existing binding into %x
  core.if %cond { ... } else { ... }
  core.loop { ... }                exit with core.break; core.continue restarts
  core.for %item in %list { ... }  add ", %index" after %item only if the body reads the index
  core.return %value               (every path must return or fail)
  core.fail %message               (the function declares throws; the message must equal the fixture's expected_error)
  core.push %list, %value          core.set %list, %index, %value
Rules: :=/= are distinct; no shadowing; parameters are read-only (copy a list with core.copy before mutating);
a list can be mutated only while fresh (made by core.list/core.copy/core.concat/core.slice/core.split and not yet passed, stored or returned);
Constructing a record shares its lists even inside a returning branch. Finish all pushes before making the record or use core.copy on the other path.
every declared binding must be read; literals adopt the sibling operand's type ("x" is bytes next to a bytes binding, 1 is f64 next to an f64);
records are constructed positionally: %r := core.record @Name (%a, %b); read with core.field (%r, "name");
calls: %v := core.call @other (%a); a callee that throws makes the caller throw.
Example:
  func @count_dots(%s: string) -> i64 attributes { oracle = "example.go:CountDots" } {
    %n := core.literal 0
    %bytes := core.utf8 (%s)
    %len := core.length (%bytes)
    %i := core.literal 0
    core.loop {
      %done := core.gte (%i, %len)
      core.if %done {
        core.break
      }
      %c := core.byte_at (%bytes, %i)
      %is_dot := core.eq (%c, 46)
      core.if %is_dot {
        %n = core.add (%n, 1)
      }
      %i = core.add (%i, 1)
    }
    core.return %n
  }
`

const transcriptionRules = `1. Preserve the oracle's control flow. Convert its names to snake_case for all bindings, parameters, fields and functions, for example sourceLen becomes %source_len. Use PascalCase for record types.
2. The fixtures are measurements of the oracle and are the truth. Reproduce exactly the values and error messages they show.
3. Use only the operations in the reference below. Operands are bindings or literals, never nested expressions. To bind or assign an existing value, use core.copy (%value) on the right-hand side. To bind or assign a literal, use core.literal followed by the literal.
4. Where the oracle indexes bytes, go through core.utf8 and core.byte_at; where it indexes characters, use core.codepoint_at, core.slice and core.length on the string.
5. A path that fails is core.fail with the exact message the fixture's expected_error shows, and the function declares throws.
6. Every function carries attributes { oracle = "<source>:<symbol>" }. Private helpers add public = false. Reuse records and helpers that already exist rather than redeclaring them. Give records and functions distinct PascalCase spellings. For example, record @Parts can coexist with func @parse_parts.
7. The ir output is exactly one fenced code block tagged bir containing the complete declarations to append to the module: any new records, private helpers, and the function. Put nothing else in it.
8. When the gate rejects a draft, fix it and return complete declarations. Use // patch only when the repair task explicitly offers that format. A patch contains complete functions. A repair explicitly offering // edit may instead replace the designated function's body lines as instructed.`

func taskInstructions(m *manifest.Manifest, b *ir.Bundle, rules string, t *Task, opts Options) irInstructions {
	var sb strings.Builder
	fmt.Fprintf(&sb, "You transcribe the behaviour of %s into BoundariesIR for the %s project. The IR is compiled into native packages for %s, and every package is held to fixtures measured from the oracle.\n\n", m.Oracle.Name, m.Name, strings.Join(m.TargetNames(), ", "))
	sb.WriteString("Rules:\n")
	sb.WriteString(rules)
	sb.WriteString("\n\n")
	sb.WriteString(primer)
	sb.WriteString("\n")
	sb.WriteString(ir.OpReference())
	sb.WriteString("\nExisting declarations in the module (reuse them; do not redeclare):\n")
	p := irInstructions{base: sb.String()}
	for _, r := range b.RecordList() {
		var fields []string
		for _, f := range r.Fields {
			fields = append(fields, f.Name+": "+f.Type.String())
		}
		p.add(r.Name, "", fmt.Sprintf("  record @%s { %s }\n", r.Name, strings.Join(fields, ", ")))
	}
	for _, h := range b.HostList() {
		var sb strings.Builder
		fmt.Fprintf(&sb, "  host @%s(%s) -> %s%s", h.Name, paramList(h.Params), h.Ret, throwsText(h.Throws))
		if doc := h.Attr("doc"); doc != nil {
			fmt.Fprintf(&sb, " — %s", doc.Str)
		}
		sb.WriteByte('\n')
		p.add(h.Name, "", sb.String())
	}
	for _, f := range b.FuncList() {
		vis := ""
		if !f.Public() {
			vis = " (private)"
		}
		p.add(f.Name, f.Oracle(), fmt.Sprintf("  func @%s(%s) -> %s%s%s\n", f.Name, paramList(f.Params), f.Ret, throwsText(f.Throws), vis))
	}
	p.selectDeclarations(t, opts)
	return p
}

func paramList(params []*ir.Param) string {
	parts := make([]string, len(params))
	for i, p := range params {
		parts[i] = "%" + p.Name + ": " + p.Type.String()
	}
	return strings.Join(parts, ", ")
}

func throwsText(t bool) string {
	if t {
		return " throws"
	}
	return ""
}

// taskPrompt is the first user turn for a task.
func taskPrompt(t *Task) string {
	return promptWithExamples(t, representativeCases(t.Cases, 40))
}

func promptWithExamples(t *Task, shown []*conformance.Case) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Transcribe oracle symbol `%s`", t.SymbolID)
	if t.Signature != "" {
		fmt.Fprintf(&sb, " (`%s`)", t.Signature)
	}
	fmt.Fprintf(&sb, " as `func @%s`.\n", t.FuncName)
	if t.SourceRef != "" {
		fmt.Fprintf(&sb, "Use `oracle = %q` for its provenance.\n", t.SourceRef+":"+t.SymbolID)
	}
	if t.helpers != nil {
		for _, group := range t.helpers.Shared {
			fmt.Fprintf(&sb, "The reviewed ownership ledger requires these missing helpers: %s. Include them with public = false and call them directly or transitively from @%s.\n", strings.Join(group.Functions, ", "), t.FuncName)
		}
	}
	sb.WriteString("\n")
	sb.WriteString("Oracle source:\n```\n" + t.Source + "\n```\n\n")
	fmt.Fprintf(&sb, "Fixtures (%d measured cases; args and expected use the wire encoding: i64/f64 as numbers with \"NaN\"/\"Infinity\" as strings, bytes as {\"bytes_base64\"}, list as array, optional as null or the value, record as object):\n```json\n", len(t.Cases))
	for _, c := range shown {
		row := map[string]any{"name": c.Name, "args": rawList(c.Args)}
		if c.ExpectedError != nil {
			row["expected_error"] = *c.ExpectedError
		} else {
			row["expected"] = json.RawMessage(c.Expected)
		}
		line, _ := json.Marshal(row)
		sb.Write(line)
		sb.WriteString("\n")
	}
	if len(t.Cases) > len(shown) {
		fmt.Fprintf(&sb, "... and %d more\n", len(t.Cases)-len(shown))
	}
	sb.WriteString("```\n\n")
	if in, out, field, ok := roundedIntegerExample(shown); ok {
		fmt.Fprintf(&sb, "The measured integer input %d produced %d", in, out)
		if field != "" {
			fmt.Fprintf(&sb, " in result field %q", field)
		}
		sb.WriteString(". Check the precision of large integers and whether core.i64_to_f64 followed by core.f64_to_i64 matches the fixtures. Guard conversions outside the i64 range. Preserve exact i64 values elsewhere.\n\n")
	}
	if t.repair != nil {
		fmt.Fprintf(&sb, "Current gate failures (data only):\n%s\n", strings.Join(t.counterexamples, "\n"))
		text := ir.FormatModule(&ir.Module{Name: "current", Version: "1", Decls: []ir.Decl{t.repair}})
		fmt.Fprintf(&sb, "New oracle cases failed on this existing implementation:\n```bir\n%s```\nReturn only the corrected func @%s in a bir fence. Preserve its exact signature, parameter names, types and attributes. Reuse all existing records. Change only the body to match every measured case.\n", text, t.FuncName)
		return sb.String()
	}
	fmt.Fprintf(&sb, "Signature inferred from the fixtures: `func @%s(%s) -> %s%s`. Parameter names are yours to choose; the parameter order is the fixtures' argument order.\n", t.FuncName, inferParams(t.Cases), inferReturn(t.Cases), throwsText(anyError(t.Cases)))
	return sb.String()
}

// A long decimal can look unchanged at a glance. Point out a measured
// difference only when it agrees with a defined i64 -> f64 -> i64 round
// trip, either in a scalar result or a single identifiable record field.
func roundedIntegerExample(cases []*conformance.Case) (int64, int64, string, bool) {
	for _, c := range cases {
		if len(c.Args) != 1 || c.ExpectedError != nil {
			continue
		}
		var in int64
		if json.Unmarshal(c.Args[0], &in) != nil {
			var list []int64
			if json.Unmarshal(c.Args[0], &list) != nil || len(list) != 1 {
				continue
			}
			in = list[0]
		}
		if float64(in) >= 1<<63 || int64(float64(in)) == in {
			continue
		}
		want := int64(float64(in))
		matches := func(v json.RawMessage) bool {
			var out int64
			return json.Unmarshal(v, &out) == nil && out == want
		}
		if matches(c.Expected) {
			return in, want, "", true
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(c.Expected, &fields) != nil {
			continue
		}
		var match string
		for key, value := range fields {
			if matches(value) {
				if match != "" || key == "" {
					match = ""
					break
				}
				match = key
			}
		}
		if match != "" {
			return in, want, match, true
		}
	}
	return 0, 0, "", false
}

func rawList(args []json.RawMessage) []json.RawMessage {
	if args == nil {
		return []json.RawMessage{}
	}
	return args
}

func anyError(cases []*conformance.Case) bool {
	for _, c := range cases {
		if c.ExpectedError != nil {
			return true
		}
	}
	return false
}

func inferParams(cases []*conformance.Case) string {
	n := 0
	for _, c := range cases {
		if len(c.Args) > n {
			n = len(c.Args)
		}
	}
	var parts []string
	for i := 0; i < n; i++ {
		var values []json.RawMessage
		for _, c := range cases {
			if i < len(c.Args) {
				values = append(values, c.Args[i])
			}
		}
		parts = append(parts, fmt.Sprintf("%%p%d: %s", i, inferType(values)))
	}
	return strings.Join(parts, ", ")
}

func inferReturn(cases []*conformance.Case) string {
	var values []json.RawMessage
	for _, c := range cases {
		if c.Expected != nil {
			values = append(values, c.Expected)
		}
	}
	if len(values) == 0 {
		return "<unknown: every fixture fails>"
	}
	return inferType(values)
}

// inferType guesses an IR type from JSON values.
func inferType(values []json.RawMessage) string {
	optional := false
	var kinds []string
	var elems []json.RawMessage
	fields := map[string]bool{}
	allInts := true
	for _, raw := range values {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			continue
		}
		switch x := v.(type) {
		case nil:
			optional = true
		case bool:
			kinds = append(kinds, "bool")
		case float64:
			kinds = append(kinds, "number")
			if x != float64(int64(x)) {
				allInts = false
			}
		case string:
			if x == "NaN" || x == "Infinity" || x == "-Infinity" {
				kinds = append(kinds, "number")
				allInts = false
			} else {
				kinds = append(kinds, "string")
			}
		case []any:
			kinds = append(kinds, "list")
			var items []any
			json.Unmarshal(raw, &items)
			for _, it := range items {
				enc, _ := json.Marshal(it)
				elems = append(elems, enc)
			}
		case map[string]any:
			if _, ok := x["bytes_base64"]; ok && len(x) == 1 {
				kinds = append(kinds, "bytes")
			} else {
				kinds = append(kinds, "record")
				for k := range x {
					fields[k] = true
				}
			}
		}
	}
	kind := ""
	for _, k := range kinds {
		if kind == "" {
			kind = k
		} else if kind != k {
			kind = "mixed"
		}
	}
	var t string
	switch kind {
	case "bool":
		t = "bool"
	case "number":
		if allInts {
			t = "i64"
		} else {
			t = "f64"
		}
	case "string":
		t = "string"
	case "bytes":
		t = "bytes"
	case "list":
		if len(elems) == 0 {
			t = "list<?>"
		} else {
			t = "list<" + inferType(elems) + ">"
		}
	case "record":
		var names []string
		for k := range fields {
			names = append(names, k)
		}
		sort.Strings(names)
		t = "@<Record with fields " + strings.Join(names, ", ") + ">"
	case "":
		t = "<unknown>"
	default:
		t = "<mixed>"
	}
	if optional && kind != "" {
		return "optional<" + t + ">"
	}
	return t
}

var fenceRe = regexp.MustCompile("(?s)```(?:bir|mlir)?[^\n]*\n(.*?)```")

// extractBlock returns the IR inside the response's fenced block.
func extractBlock(text string) (string, bool) {
	matches := fenceRe.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return "", false
	}
	// Prefer the longest block: a reply may quote a snippet before the answer.
	best := ""
	for _, m := range matches {
		if len(m[1]) > len(best) {
			best = m[1]
		}
	}
	return strings.TrimSpace(best), true
}

func prepareTranscript(m *manifest.Manifest, t *Task, system string) (*Result, string, error) {
	root := t.transcriptRoot
	if root == "" {
		root = m.Root()
	}
	res := &Result{Task: t, Transcript: filepath.Join(".boundaries", "learn", t.FuncName)}
	transcriptDir := filepath.Join(root, res.Transcript)
	if err := os.MkdirAll(transcriptDir, 0o755); err != nil {
		return nil, "", err
	}
	if err := os.WriteFile(filepath.Join(transcriptDir, "system.md"), []byte(system), 0o644); err != nil {
		return nil, "", err
	}
	return res, transcriptDir, nil
}

func recordDraft(dir string, d *measuredDraft) error {
	text := fmt.Sprintf("// Draft from %s\n%s\n", d.origin(), d.block)
	return os.WriteFile(filepath.Join(dir, "draft.bir"), []byte(text), 0o644)
}

func runTask(ctx context.Context, m *manifest.Manifest, opts Options, instructions irInstructions, t *Task) (*Result, error) {
	system := instructions.text
	res, transcriptDir, err := prepareTranscript(m, t, system)
	if err != nil {
		return nil, err
	}
	rootPath := m.Path(m.IR.Root)
	original, err := os.ReadFile(rootPath)
	if err != nil {
		return nil, err
	}
	user := taskPrompt(t)
	if opts.DryRun {
		fmt.Fprintln(opts.Out, "--- system ---")
		fmt.Fprintln(opts.Out, system)
		fmt.Fprintln(opts.Out, "--- user ---")
		fmt.Fprintln(opts.Out, user)
		res.Reason = "dry run"
		return res, nil
	}
	if d := t.draft; d != nil {
		if q := opts.synthesisQueue; q != nil && q.memo != nil {
			if handled, err := q.chooseDriverIR(ctx, m, opts, res, string(original), rootPath, transcriptDir); handled || err != nil {
				return res, err
			}
		}
		if err := ctx.Err(); err != nil {
			return res, err
		}
		opts.reportStep("ir", t.SymbolID, 0, 0, "Checking a draft from %s against new measurements for @%s", d.origin(), t.FuncName)
		if err := recordDraft(transcriptDir, d); err != nil {
			return res, err
		}
		feedback, err := evaluate(ctx, m, opts, t, 0, string(original), d.block, rootPath)
		if err != nil {
			return res, err
		}
		if feedback == "" {
			res.OK = true
			return res, nil
		}
		if t.conditional || opts.NoModel || opts.synthesisQueue.replayingDriver() {
			// Keep measured input/output pairs local. A rejected source
			// projection needs a new trace, not another unconstrained guess.
			res.Reason = "Conditional projection failed verification. " + feedback
			return res, nil
		}
		opts.diagnostic(t.SymbolID, "Draft from %s failed verification. Asking the model for a fresh implementation.\n%s", d.origin(), indent(feedback))
	}
	t.history = newDraftHistory(m, opts, t, string(original), transcriptDir)
	tryHelpers := func(resuming bool) (bool, error) {
		var block string
		if local := opts.localReplay; local != nil {
			if !opts.NoModel || t.SymbolID != local.symbol || t.history == nil || t.history.key != local.inputs {
				return false, fmt.Errorf("inputs for %s changed during helper replay", t.SymbolID)
			}
			block = local.block
		} else {
			var err error
			block, err = t.history.tryHelpers(ctx, m, opts, t, string(original))
			if resuming && err == nil && block == "" {
				block, err = t.history.recoverPatch(ctx, m, opts, t, string(original))
			}
			if err != nil || block == "" {
				return false, err
			}
		}
		feedback, err := evaluate(ctx, m, opts, t, 0, string(original), block, rootPath)
		if err != nil {
			return false, err
		}
		if feedback != "" {
			opts.diagnostic(t.SymbolID, "Full replay rejected the combined draft: %s", clipTraceText(feedback, 320))
			return false, nil
		}
		res.OK = true
		return true, nil
	}
	if saved, err := tryHelpers(true); err != nil || saved {
		return res, err
	}
	if opts.NoModel || opts.synthesisQueue.replayingDriver() {
		return res, fmt.Errorf("no checked local draft for %s", t.SymbolID)
	}
	turn := opts.traceScope("ir", t.SymbolID)
	defer turn.finish()
	if instructions.stats != nil {
		opts.diagnostic(t.SymbolID, "Selected %d of %d IR declarations for @%s (estimated input %d → %d tokens)", instructions.stats.Kept, instructions.stats.Total, t.FuncName, instructions.stats.Before, instructions.stats.After)
	}
	opts.modelContext = ctx
	tr, err := newTranscriber(opts, system)
	if err != nil {
		return res, err
	}
	initial := user
	if h := t.history; h != nil && h.best != nil {
		opts.reportStep("repair", t.SymbolID, 0, 0, "Resuming the best draft for @%s with %d failing fixtures. All targets will be checked again", t.FuncName, h.best.Failed)
		user = h.repairPrompt(opts, tr, t, initial, "")
	}
	rejections := 0
	var lastFailure string
	for attempt := 1; attempt <= opts.MaxAttempts; attempt++ {
		res.Attempts = attempt
		if err := ctx.Err(); err != nil {
			return res, err
		}
		fmt.Fprintf(opts.Out, "attempt %d/%d: asking %s\n", attempt, opts.MaxAttempts, tr.lm.Model())
		opts.reportStep("ir", t.SymbolID, attempt, opts.MaxAttempts, "Drafting @%s, attempt %d of %d", t.FuncName, attempt, opts.MaxAttempts)
		os.WriteFile(filepath.Join(transcriptDir, fmt.Sprintf("attempt-%d-task.md", attempt)), []byte(user), 0o644)
		started := time.Now()
		turn.start(attempt)
		turn.contextStats(instructions.stats)
		reply, err := tr.ask(user, opts.repairEffort(rejections)...)
		turn.parsed(err)
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if reply.request != "" {
			os.WriteFile(filepath.Join(transcriptDir, fmt.Sprintf("attempt-%d-request.json", attempt)), []byte(reply.request), 0o644)
		}
		if reply.raw != "" {
			os.WriteFile(filepath.Join(transcriptDir, fmt.Sprintf("attempt-%d-response.md", attempt)), []byte(reply.raw), 0o644)
		}
		var lmErr *dspi.LMError
		if errors.As(err, &lmErr) {
			return res, fmt.Errorf("model request failed: %w", err)
		}
		fmt.Fprintf(opts.Out, "  %s, %s output token(s), stop %s\n", time.Since(started).Round(time.Second), reply.outputTokens, reply.stop)
		feedback := ""
		switch {
		case reply.stop == "refusal":
			res.Reason = "the model declined the request"
			turn.validated(errors.New(res.Reason))
			return res, nil
		case reply.truncated:
			rejections = 0
			feedback = "The reply was cut off at the token limit. Resend the complete fenced block, more compactly."
		case err != nil:
			// The adapter could not parse the reply into the signature's
			// fields: a format problem the model can repair.
			feedback = fmt.Sprintf("The reply did not follow the output format: %v. Answer with the ir field holding exactly one ```bir block.", err)
		default:
			block, ok := t.history.replyBlock(reply.ir)
			if !ok {
				feedback = "No fenced code block was found in the ir field. Put exactly one ```bir block containing the complete declarations there."
				break
			}
			block, patchErr := t.history.apply(block)
			if patchErr != nil {
				feedback = "The patch was rejected: " + patchErr.Error()
				rejections++
				break
			}
			feedback, err = evaluate(ctx, m, opts, t, attempt, string(original), block, rootPath)
			if err != nil {
				turn.validated(err)
				return res, err
			}
			if feedback != "" {
				rejections++
			}
		}
		if feedback == "" {
			turn.validated(nil)
			res.OK = true
			return res, nil
		}
		if err == nil {
			turn.validated(errors.New(feedback))
		}
		lastFailure = clipTraceText(redactTraceText(singleLine(strings.ReplaceAll(feedback, rootPath, filepath.Base(rootPath)))), 320)
		opts.diagnostic(t.SymbolID, "  not yet:\n%s", indent(feedback))
		if h := t.history; h != nil && h.rotated && !h.improved {
			// Persist the next repair only after receiving an answer. A
			// cancelled request should leave the interrupted scope next.
			h.save(opts, t)
		}
		if attempt == opts.MaxAttempts {
			break
		}
		if h := t.history; h != nil && h.best != nil {
			user = h.repairPrompt(opts, tr, t, initial, feedback) + instructions.related(feedback, reply.ir)
		} else {
			user = "The gate rejected that attempt:\n\n" + feedback + instructions.related(feedback, reply.ir) + "\n\nFix the IR and resend the complete fenced block."
		}
	}
	if saved, err := tryHelpers(false); err != nil || saved {
		return res, err
	}
	res.Reason = "attempt budget exhausted, original IR and packages restored. " + lastFailure
	if h := t.history; h != nil && h.best != nil {
		res.Reason = fmt.Sprintf("attempt budget exhausted. Best saved draft matched %d/%d fixtures, %d still failing. The last attempt reported %s", len(t.Cases)-h.best.Failed, len(t.Cases), h.best.Failed, lastFailure)
	}
	return res, nil
}

func indent(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "    " + l
	}
	return strings.Join(lines, "\n")
}

// Publish only complete modules. Do not overwrite edits made while the
// model was working, or replace a symlink with a regular file.
func replaceLearnedModule(path, expected, next string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	file, err := readProjectFile(resolved, false)
	if err != nil {
		return err
	}
	if string(file.data) != expected {
		return fmt.Errorf("%s changed during learning, retry with the latest module", path)
	}
	return replaceProjectFile(resolved, []byte(next), file.mode)
}

func compileLearnedModule(ctx context.Context, m *manifest.Manifest, b *ir.Bundle, targets []string) error {
	reports, err := gate.CompileContext(ctx, m, b, gate.Options{Targets: targets})
	if err != nil {
		return err
	}
	// A delegated compiler reports its failure through the compile report.
	for _, report := range reports {
		if !report.OK() {
			return errors.New(strings.Join(report.Drift, "\n"))
		}
	}
	return nil
}

// Check the draft in memory so live readers never see a rejected module
// while the model is repairing it. Return gate feedback for another attempt
// and report cancellation or project I/O failures directly to the caller.
func evaluate(ctx context.Context, m *manifest.Manifest, opts Options, t *Task, attempt int, original, block, rootPath string) (feedback string, resultErr error) {
	opts.reportStep("ir", t.SymbolID, attempt, opts.MaxAttempts, "Checking the candidate for @%s", t.FuncName)
	var order *synthesisQueue
	if attempt == 0 && t.conditional {
		order = opts.synthesisQueue
	}
	candidate, err := spliceProjected(original, block, t, order)
	if err != nil {
		return err.Error(), nil
	}
	return evaluateCandidate(ctx, m, opts, []*Task{t}, attempt, original, candidate, rootPath)
}

// evaluateCandidate checks a complete module. A group of staged projections
// shares one build and replay. The ordinary learner evaluates a single task.
func evaluateCandidate(ctx context.Context, m *manifest.Manifest, opts Options, tasks []*Task, attempt int, original, candidate, rootPath string) (feedback string, resultErr error) {
	checks := ir.CheckOptions{KnownTargets: m.TargetNames()}
	b, diags, err := ir.LoadSource(rootPath, []byte(candidate), checks)
	for pass := 0; err != nil && len(tasks) == 1 && attempt > 0 && pass < 4; pass++ {
		if fixed, detail := repairRejectedDraft(original, tasks[0], b, diags); fixed != "" {
			opts.reportStep("repair", tasks[0].SymbolID, attempt, opts.MaxAttempts, "%s in @%s. Rechecking the candidate", detail, tasks[0].FuncName)
			candidate = fixed
			b, diags, err = ir.LoadSource(rootPath, []byte(candidate), checks)
		} else {
			break
		}
	}
	if err != nil {
		var sb strings.Builder
		sb.WriteString("The checker rejected the IR:\n")
		for _, d := range diags {
			if d.Severity == "error" {
				sb.WriteString(d.String() + "\n")
			}
		}
		if len(diags) == 0 {
			sb.WriteString(err.Error() + "\n")
		}
		return sb.String(), nil
	}
	for _, t := range tasks {
		if f := b.Funcs[t.FuncName]; f == nil {
			return fmt.Sprintf("The block does not declare func @%s. Declare it with exactly that name.", t.FuncName), nil
		} else if !f.Public() {
			return fmt.Sprintf("func @%s must be public (drop public = false).", t.FuncName), nil
		}
	}
	cases, err := conformance.LoadDir(m.Path(m.IR.Conformance))
	if err != nil {
		return "", fmt.Errorf("read fixtures: %w", err)
	}
	for _, t := range tasks {
		if t.helpers != nil {
			if problems, _ := t.helpers.Check(m, b, m.TargetNames(), cases); len(problems) > 0 {
				return "The reviewed ownership ledger requires reachable helpers:\n" + strings.Join(problems, "\n"), nil
			}
		}
	}
	t := tasks[0]
	if problems, _ := conformance.Validate(cases, b); len(problems) > 0 {
		if len(tasks) > 1 {
			return problems[0], nil
		}
		var mine []string
		for _, p := range problems {
			if strings.Contains(p, "("+t.FuncName+")") || strings.Contains(p, "@"+t.FuncName) {
				mine = append(mine, p)
			}
		}
		if len(mine) > 0 {
			return "The fixtures do not fit the function's signature:\n" + strings.Join(mine, "\n") + "\nAdjust the parameter and return types so every fixture decodes.", nil
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Built-in backends consume the checked bundle. A delegated compiler
	// requires the checked module at the configured path before compiling.
	published := m.Compiler != nil
	if published {
		if err := replaceLearnedModule(rootPath, original, candidate); err != nil {
			return "", err
		}
	}
	defer func() {
		if feedback == "" && resultErr == nil {
			return
		}
		if published {
			if err := replaceLearnedModule(rootPath, candidate, original); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("restore IR: %w", err))
				return
			}
		}
		// Leave the last good packages available while waiting for a
		// repaired draft, even when the next model request is interrupted.
		saved, _, err := gate.LoadIR(m, false)
		if err == nil {
			restore, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			err = compileLearnedModule(restore, m, saved, opts.Targets)
		}
		if err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("restore packages: %w", err))
		}
	}()
	label := "@" + t.FuncName
	if len(tasks) > 1 {
		label = fmt.Sprintf("%d measured projections", len(tasks))
	}
	opts.reportStep("compile", t.SymbolID, attempt, opts.MaxAttempts, "Generating packages for %s", label)
	if err := compileLearnedModule(ctx, m, b, opts.Targets); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "The compiler could not emit a package (this may be a harness limitation; prefer simpler constructs): " + err.Error(), nil
	}
	targets := opts.Targets
	if len(targets) == 0 {
		targets = m.TargetNames()
	}
	var sb strings.Builder
	var evidence *replayEvidence
	complete := true
	if len(tasks) == 1 && attempt > 0 && !t.conditional && opts.synthesisQueue == nil {
		evidence = newReplayEvidence(t)
	}
	for _, target := range targets {
		opts.reportStep("verify", t.SymbolID, attempt, opts.MaxAttempts, "Replaying fixtures for %s on %s", label, target)
		res, output, err := conformance.RunContext(ctx, m, target)
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			if len(tasks) == 1 && strings.Contains(err.Error(), "not installed") {
				complete = false
				continue
			}
			fmt.Fprintf(&sb, "%s: the package did not build or run: %v\n", target, err)
			for _, line := range tail(output, 25) {
				sb.WriteString("  " + line + "\n")
			}
			continue
		}
		if res.OK() {
			if len(tasks) > 1 && (res.Skipped != 0 || res.Passed != len(cases)) {
				return fmt.Sprintf("%s: incomplete projection replay", target), nil
			}
			continue
		}
		lines := conformance.FailureLines(output, min(2048, max(200, len(t.Cases))))
		if evidence != nil {
			if n := evidence.add(target, lines); n > 0 {
				if n != res.Errors+res.Failed {
					complete = false
				}
				continue
			}
		}
		shown := 0
		for _, line := range lines {
			if strings.Contains(line, "("+t.FuncName+")") || strings.Contains(line, t.FuncName+"#") {
				if shown == 0 {
					fmt.Fprintf(&sb, "%s: fixtures that do not replay:\n", target)
				}
				sb.WriteString("  " + line + "\n")
				shown++
				if shown == 12 {
					break
				}
			}
		}
		if shown == 0 {
			fmt.Fprintf(&sb, "%s: %d failure(s) in other functions (the new code must not break them)\n", target, res.Failed+res.Errors)
			for _, line := range lines[:min(len(lines), 8)] {
				sb.WriteString("  " + line + "\n")
			}
		}
	}
	if detail := evidence.render(); detail != "" {
		if complete && sb.Len() == 0 {
			t.history.remember(opts, t, b.Root, evidence, detail)
		}
		sb.WriteString(detail)
	}
	if sb.Len() != 0 {
		return sb.String(), nil
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !published {
		if err := replaceLearnedModule(rootPath, original, candidate); err != nil {
			return "", err
		}
		published = true
	}
	for _, t := range tasks {
		if t.repair == nil {
			if err := markImplemented(m, t.FuncName, t.SymbolID); err != nil {
				return "", fmt.Errorf("record implementation of %s: %w", t.SymbolID, err)
			}
		}
	}
	return "", nil
}

func tail(s string, n int) []string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// Follow the parser's suggestions only for complete lines of bindings in
// a model response. Never change the grammar, saved IR or literal text.
var draftFixes = []struct {
	hint        string
	line        *regexp.Regexp
	replacement string
}{
	{"use core.copy (", regexp.MustCompile(draftTarget + `:?=[ \t]*)(%\w+)` + draftEnd), "${1}core.copy ($2)$3"},
	{"expected an operation (core.*)", regexp.MustCompile(draftTarget + `:?=[ \t]*)(` + draftLiteral + `)` + draftEnd), "${1}core.literal $2$3"},
	{"core.push is a statement.", regexp.MustCompile(`(?m)^([ \t]*core\.push)[ \t]*\([ \t]*(%\w+[ \t]*,[ \t]*` + draftOperand + `)[ \t]*\)([ \t]*(?://[^\n]*)?\r?)$`), "$1 $2$3"},
	{"core.set is a statement.", regexp.MustCompile(`(?m)^([ \t]*core\.set)[ \t]*\([ \t]*(%\w+[ \t]*,[ \t]*` + draftOperand + `[ \t]*,[ \t]*` + draftOperand + `)[ \t]*\)([ \t]*(?://[^\n]*)?\r?)$`), "$1 $2$3"},
}

// A record constructor is an expression. Only lift a complete constructor
// of bindings on its own return line. Keep the same evaluation order and
// give every new local a name absent from the entire draft.
var returnedRecord = regexp.MustCompile(`(?m)^([ \t]*)core\.return[ \t]+(core\.record[ \t]+@\w+[ \t]*\([ \t]*%\w+(?:[ \t]*,[ \t]*%\w+)*[ \t]*\))([ \t]*(?://[^\n]*)?\r?)$`)

func bindReturnedRecords(src string) string {
	n := 0
	return returnedRecord.ReplaceAllStringFunc(src, func(line string) string {
		var local string
		for {
			n++
			local = fmt.Sprintf("%%returned_record_%d", n)
			if !strings.Contains(src, local) {
				break
			}
		}
		match := returnedRecord.FindStringSubmatch(line)
		return match[1] + local + " := " + match[2] + "\n" + match[1] + "core.return " + local + match[3]
	})
}

func parseDraft(block string) (*ir.Module, error) {
	src := "module @reply version \"1\" {\n" + block + "\n}\n"
	reply, err := ir.ParseModule("reply.bir", src)
	for range len(draftFixes) + 3 {
		diag, ok := err.(*ir.Error)
		if !ok {
			break
		}
		previous := src
		if strings.HasPrefix(diag.Msg, "expected a %binding or a literal, found core.") {
			switch {
			case inlineComparison.MatchString(diag.Line):
				src = liftDraftComparisons(src)
			case nestedOperand.MatchString(diag.Line):
				src = liftNestedOperand(src)
			}
		}
		if strings.HasPrefix(diag.Msg, "bind core.record before returning") && returnedRecord.MatchString(diag.Line) {
			src = bindReturnedRecords(src)
		}
		for _, fix := range draftFixes {
			if strings.Contains(diag.Msg, fix.hint) && fix.line.MatchString(diag.Line) {
				src = fix.line.ReplaceAllString(src, fix.replacement)
				break
			}
		}
		if src == previous {
			break
		}
		reply, err = ir.ParseModule("reply.bir", src)
	}
	return reply, err
}

// splice appends one measured public function and its supporting declarations.
// Use the contract identity before compiling so the generated package and the
// saved IR carry the same source reference, even if the reply omitted a receiver.
func splice(original, block string, task *Task) (string, error) {
	return spliceProjected(original, block, task, nil)
}

func spliceProjected(original, block string, task *Task, q *synthesisQueue) (string, error) {
	reply, err := parseDraft(block)
	if err != nil {
		return "", fmt.Errorf("The IR does not parse:\n%w", err)
	}
	for _, decl := range reply.Decls {
		switch d := decl.(type) {
		case *ir.Import, *ir.Host:
			return "", fmt.Errorf("Return only @%s, its records and private helper functions. Use the existing hosts and imports.", task.FuncName)
		case *ir.Func:
			if d.Name != task.FuncName {
				if d.Public() {
					return "", fmt.Errorf("Only @%s is measured. Mark helper @%s with public = false.", task.FuncName, d.Name)
				}
				continue
			}
			if task.SourceRef != "" {
				attr := d.Attr("oracle")
				if attr == nil {
					attr = &ir.Attr{Name: "oracle"}
					d.Attrs = append(d.Attrs, attr)
				}
				attr.Kind, attr.Str = ir.LitString, task.SourceRef+":"+task.SymbolID
			}
		}
	}
	mod, err := ir.ParseModule("original.bir", original)
	if err != nil {
		return "", fmt.Errorf("The project module does not parse:\n%w", err)
	}
	if task.repair != nil {
		if len(reply.Decls) != 1 {
			return "", fmt.Errorf("Return only the existing function @%s.", task.FuncName)
		}
		replacement, ok := reply.Decls[0].(*ir.Func)
		if !ok || replacement.Name != task.FuncName {
			return "", fmt.Errorf("Expected just func @%s.", task.FuncName)
		}
		for _, decl := range mod.Decls {
			f, ok := decl.(*ir.Func)
			if !ok || f.Name != task.FuncName {
				continue
			}
			if !f.Public() || f.Oracle() != task.SourceRef+":"+task.SymbolID ||
				paramList(f.Params) != paramList(replacement.Params) || f.Ret.String() != replacement.Ret.String() || f.Throws != replacement.Throws {
				return "", fmt.Errorf("Preserve the original signature of @%s, including names and throws.", f.Name)
			}
			// The original declaration owns all attributes, including provenance.
			f.Body = replacement.Body
			return ir.FormatModule(mod), nil
		}
		return "", fmt.Errorf("Missing original @%s in the root module.", task.FuncName)
	}
	mod.Decls = append(mod.Decls, reply.Decls...)
	q.orderAcquiredDecisions(mod, task.SymbolID)
	mod.End = append(mod.End, reply.End...)
	return ir.FormatModule(mod), nil
}

func markImplemented(m *manifest.Manifest, fn, symbol string) error {
	if m.Oracle.Inventory == nil {
		return nil
	}
	path := m.Path(m.Oracle.Inventory.Contract)
	c, err := contract.Load(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, s := range c.Symbols {
		if s.ID != symbol {
			continue
		}
		if s.Targets == nil {
			s.Targets = make(map[string]*contract.Claim)
		}
		for _, target := range m.TargetNames() {
			claim := s.Targets[target]
			if claim == nil {
				claim = &contract.Claim{}
				s.Targets[target] = claim
			}
			if claim.Status == contract.Planned || claim.Status == "" {
				claim.Status = contract.Implemented
				claim.Binding = "@" + fn
				claim.Reason = "learned by boundaries learn; review the transcript"
			}
		}
		return c.Save(path)
	}
	return nil
}
