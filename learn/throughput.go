package learn

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

// The live summary and per-run archives are derived observations. They
// confer no authority to skip an acceptance gate or restore an artifact.
const ThroughputPath = ".boundaries/throughput.json"

type AcceptedActions struct {
	Receipt    string   `json:"receipt_sha256"`
	Artifact   string   `json:"artifact_sha256"`
	IDs        []string `json:"actions"`
	Cases      int      `json:"comparisons"`
	CaseDigest string   `json:"case_ids_sha256,omitempty"`
	HeldOut    int      `json:"held_out,omitempty"`
}

func actionSnapshot(c *synthesis.Catalog, r *synthesis.Receipt) *AcceptedActions {
	_, digest, held := snapshotCases(r)
	return &AcceptedActions{Receipt: r.Checksum, Artifact: r.SHA, Cases: len(r.Cases), CaseDigest: digest, HeldOut: held, IDs: actionIDs(c)}
}

func actionIDs(c *synthesis.Catalog) []string {
	ids := []string{}
	for _, op := range c.Routes {
		if strings.HasPrefix(op.ID, "cli:") && !op.Group && (op.Runtime == nil || !op.Runtime.ValidationOnly) {
			ids = append(ids, op.ID)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

type WorkUsage struct {
	Model  string   `json:"model,omitempty"`
	Input  *int64   `json:"input_tokens"`
	Output *int64   `json:"output_tokens"`
	USD    *float64 `json:"provider_usd"`
	Failed bool     `json:"failed,omitempty"`
}

func providerCharge(v any) *float64 {
	var n float64
	switch x := v.(type) {
	case float64:
		n = x
	case int:
		n = float64(x)
	case int64:
		n = float64(x)
	case json.Number:
		var err error
		if n, err = x.Float64(); err != nil {
			return nil
		}
	default:
		return nil
	}
	if n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
		return nil
	}
	return &n
}

func tokenCount(v any) *int64 {
	n := providerCharge(v)
	if n == nil || *n >= 1<<53 || math.Trunc(*n) != *n {
		return nil
	}
	x := int64(*n)
	return &x
}

func (c *traceCall) usage() *WorkUsage {
	model, _ := c.ResponseModel.(string)
	if model == "" {
		model = c.Model
	}
	return &WorkUsage{Model: model, Input: tokenCount(c.InputTokens), Output: tokenCount(c.OutputTokens), USD: c.ProviderUSD, Failed: c.Provider == "error"}
}

// A plan earns credit only in the same event as the accepted binary.
// Reuse counts additional callers of the same plan and checked transfers
// of an existing effect sequence to a new typed transport.
type DriverOutcome struct {
	ID       string   `json:"id"`
	Protocol string   `json:"protocol"`
	Commands []string `json:"commands"`
	Reuses   string   `json:"reuses,omitempty"`
}

type WorkPublication struct {
	At time.Time `json:"at"`
	AcceptedActions
	Unlocked   []string `json:"unlocked"`
	Selections []string `json:"selected,omitempty"`
}

type WorkIntervention struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Actions []string  `json:"actions,omitempty"`
}

// Track the session and the continuous observation window separately.
// Stage times partition elapsed wall time. An active model call takes
// precedence over its enclosing stage, including when calls overlap.
type Throughput struct {
	Generated    int              `json:"drivers_generated"`
	Reused       int              `json:"drivers_reused"`
	Rejected     int              `json:"drivers_rejected"`
	Unlocked     []string         `json:"driver_commands_unlocked,omitempty"`
	HumanChanges int              `json:"human_changes"`
	Start        time.Time        `json:"started"`
	Updated      time.Time        `json:"updated"`
	Initial      AcceptedActions  `json:"initial"`
	Latest       AcceptedActions  `json:"latest"`
	Added        []string         `json:"added"`
	Lost         []string         `json:"lost"`
	Imported     []string         `json:"imported,omitempty"`
	Seen         []string         `json:"credited"`
	First        *time.Time       `json:"first_acceptance,omitempty"`
	Last         *time.Time       `json:"last_acceptance,omitempty"`
	FirstMS      *int64           `json:"time_to_first_ms"`
	SinceMS      *int64           `json:"since_last_ms"`
	Elapsed      int64            `json:"elapsed_ms"`
	StageMS      map[string]int64 `json:"stage_ms"`
	Paused       int64            `json:"paused_ms"`
	PerHour      float64          `json:"actions_per_hour"`
	IdleShare    float64          `json:"idle_share"`
	Calls        int              `json:"calls"`
	Errors       int              `json:"provider_failures"`
	Models       map[string]int   `json:"models"`
	Input        int64            `json:"input_tokens"`
	Output       int64            `json:"output_tokens"`
	USD          *float64         `json:"cost_usd"`
	PerAction    *float64         `json:"cost_per_action_usd"`
	Streak       int              `json:"unattended"`
	Longest      int              `json:"longest_unattended"`
	Gaps         []string         `json:"incomplete,omitempty"`
}

type WorkSummary struct {
	Version       int                `json:"version"`
	Pin           string             `json:"oracle_digest"`
	RunID         string             `json:"run_id"`
	Previous      string             `json:"previous_run,omitempty"`
	Model         string             `json:"requested_model"`
	Effort        string             `json:"effort,omitempty"`
	ModelScope    string             `json:"model_scope,omitempty"`
	StopAfterUSD  float64            `json:"stop_after_usd,omitempty"`
	Driver        string             `json:"driver_sha256"`
	Budget        map[string]int     `json:"budget"`
	Focus         string             `json:"focus,omitempty"`
	Phase         string             `json:"phase,omitempty"`
	Closed        bool               `json:"closed"`
	Stage         string             `json:"stage"`
	LastDriver    string             `json:"final_driver_sha256,omitempty"`
	TraceStart    int64              `json:"trace_start,omitempty"`
	TraceEnd      int64              `json:"trace_end,omitempty"`
	TraceMode     string             `json:"trace_mode,omitempty"`
	CallBytes     int64              `json:"call_trace_bytes,omitempty"`
	OpenCalls     int                `json:"open_calls"`
	Run           Throughput         `json:"run"`
	Window        Throughput         `json:"window"`
	Publications  []WorkPublication  `json:"publications"`
	Interventions []WorkIntervention `json:"interventions"`
	Attribution   *WorkAttribution   `json:"autonomy,omitempty"`
}

func measureFrom(at time.Time, base AcceptedActions) Throughput {
	return Throughput{Start: at, Updated: at, Initial: base, Latest: base, StageMS: map[string]int64{}, Models: map[string]int{}, USD: new(float64)}
}
func (s *Throughput) gap(why string) {
	if !slices.Contains(s.Gaps, why) {
		s.Gaps = append(s.Gaps, why)
	}
}

func except(x, y []string) []string {
	out := []string{}
	for _, k := range x {
		if !slices.Contains(y, k) {
			out = append(out, k)
		}
	}
	return out
}

func (s *Throughput) excludeImports(ids []string) {
	external := except(except(ids, s.Initial.IDs), s.Seen)
	s.Imported = append(s.Imported, except(external, s.Imported)...)
}

func (s *Throughput) publish(a AcceptedActions, at time.Time) {
	s.Latest = a
	s.Added = except(except(a.IDs, s.Initial.IDs), s.Imported)
	s.Lost = except(s.Initial.IDs, a.IDs)
	fresh := except(s.Added, s.Seen)
	if len(fresh) > 0 {
		if s.First == nil {
			s.First = &at
			ms := at.Sub(s.Start).Milliseconds()
			s.FirstMS = &ms
		}
		s.Last = &at
		s.Seen = append(s.Seen, fresh...)
		s.Streak += len(fresh)
		s.Longest = max(s.Longest, s.Streak)
	}
}

func (s *Throughput) tick(at time.Time, stage string) {
	if at.Before(s.Updated) {
		at = s.Updated
	}
	delta := at.UnixMilli() - s.Updated.UnixMilli()
	s.Updated = at
	if stage == "paused" {
		s.Paused += delta
	} else {
		s.StageMS[stage] += delta
		s.Elapsed += delta
	}
	s.PerHour, s.IdleShare = 0, 0
	if s.Elapsed > 0 {
		s.PerHour = 3600000 * float64(len(s.Added)) / float64(s.Elapsed)
		s.IdleShare = float64(s.StageMS["waiting"]) / float64(s.Elapsed)
	}
	if s.Last != nil {
		ms := at.Sub(*s.Last).Milliseconds()
		s.SinceMS = &ms
	}
	s.PerAction = nil
	if s.USD != nil && len(s.Added) > 0 {
		v := *s.USD / float64(len(s.Added))
		s.PerAction = &v
	}
}

func (s *Throughput) addUsage(u *WorkUsage) {
	if u.Failed {
		s.Errors++
	}
	if u.Model != "" {
		s.Models[u.Model]++
	}
	if u.Input != nil {
		s.Input += *u.Input
	}
	if u.Output != nil {
		s.Output += *u.Output
	}
	if u.Input == nil || u.Output == nil {
		s.gap("missing token usage")
	}
	if u.USD == nil {
		s.USD = nil
	} else if s.USD != nil {
		*s.USD += *u.USD
	}
}

func workPhase(s string) string {
	switch s {
	case "waiting", "paused":
		return s
	case "compile", "shell", "compiler", "ir", "driver", "driver-inputs", "driver-ir", "driver-repair":
		return "compilation"
	case "driver-check", "driver-staged", "driver-publish", "application", "acceptance", "verify", "verified", "provenance":
		return "verification"
	default:
		return "discovery"
	}
}

type workMeter struct {
	measurements map[DependencyStep]int
	summary      WorkSummary
	project      *manifest.Manifest
	calls        map[string]bool
	selected     []string
	saved        time.Time
	err          error
	changeAuthor string
	scanned      time.Time
}

func (w *workMeter) both() []*Throughput { return []*Throughput{&w.summary.Run, &w.summary.Window} }
func (w *workMeter) gap(reason string) {
	for _, s := range w.both() {
		s.gap(reason)
	}
}
func (w *workMeter) intervene(at time.Time, kind string, ids []string) {
	w.summary.Interventions = append(w.summary.Interventions, WorkIntervention{at, kind, slices.Clone(ids)})
	if a := w.summary.Attribution; a != nil {
		a.intervene(w.summary.RunID, at, kind, ids)
	}
	for _, s := range w.both() {
		s.Streak = 0
		if kind != "restart" && kind != "selected scope" {
			s.HumanChanges++
		}
	}
}

func (w *workMeter) record(e WorkEvent) {
	m := &w.summary
	if m.Closed || e.RunID != m.RunID {
		return
	}
	at := e.Time.UTC()
	if at.Before(m.Run.Updated) {
		at = m.Run.Updated
	}
	for _, s := range w.both() {
		phase := m.Stage
		if len(w.calls) > 0 {
			phase = "model"
		}
		s.tick(at, phase)
	}
	switch e.Kind {
	case "llm":
		if e.CallID == "" || w.calls[e.CallID] {
			w.gap("invalid call identifier")
			break
		}
		w.calls[e.CallID] = true
		for _, s := range w.both() {
			s.Calls++
		}
	case "usage":
		if !w.calls[e.CallID] || e.Usage == nil {
			delete(w.calls, e.CallID)
			for _, s := range w.both() {
				s.USD, s.PerAction = nil, nil
			}
			w.gap("missing call trace")
			break
		}
		delete(w.calls, e.CallID)
		for _, s := range w.both() {
			s.addUsage(e.Usage)
		}
	case "published":
		a := e.Accepted
		if a == nil || a.Receipt == "" || a.Artifact == "" {
			w.gap("missing receipt")
			break
		}
		unlocked := except(except(a.IDs, m.Run.Latest.IDs), m.Run.Imported)
		if w.project != nil {
			if v, err := driverVersion(w.project); err != nil {
				w.gap("driver identity unavailable")
			} else if v != m.LastDriver {
				m.LastDriver = v
				w.intervene(at, "driver or permissions changed", unlocked)
			}
		}
		w.observeAuthority(at, false)
		if a := m.Attribution; a != nil {
			a.publish(m.RunID, at, *e.Accepted, w.linkedRules(e.Rules))
		}
		m.Publications = append(m.Publications, WorkPublication{at, *a, unlocked, slices.Clone(w.selected)})
		w.selected = nil
		for _, s := range w.both() {
			if d := e.Driver; d != nil && d.ID != "" && d.Protocol != "" {
				newly := 0
				for _, id := range d.Commands {
					// Reinstating a previous binding can repair the project, but
					// cannot unlock it twice or count imported work as new.
					if slices.Contains(unlocked, id) && !slices.Contains(s.Initial.IDs, id) &&
						!slices.Contains(s.Imported, id) && !slices.Contains(s.Seen, id) && !slices.Contains(s.Unlocked, id) {
						s.Unlocked = append(s.Unlocked, id)
						newly++
					}
				}
				if newly > 0 {
					if d.Reuses == "" {
						s.Generated++
						newly--
					}
					s.Reused += newly
				}
			}
			s.publish(*a, at)
			s.tick(at, m.Stage)
		}
	case "stage":
		m.Stage = workPhase(e.Phase)
		if e.Phase == "primitive" && e.Measurement != nil {
			w.measured(*e.Measurement)
		}
		if e.Phase == "extension-repaired" && m.Attribution != nil {
			m.Attribution.Repairs++
		}
		if e.Phase == "acquisition" && m.Attribution != nil {
			m.Attribution.Prerequisite = clipTraceText(e.Message, 350)
		}
		if m.Stage == "waiting" && at.Sub(w.scanned) >= 20*time.Second {
			w.observeAuthority(at, false)
		}
		if e.Phase == "driver-repair" && e.Driver != nil {
			for _, s := range w.both() {
				s.Rejected++
			}
		}
		if e.Phase == "steer" {
			w.intervene(at, "steering", w.selected)
		}
		if e.Phase == "shell" || e.Phase == "compiler" {
			for _, id := range append(slices.Clone(e.Symbols), e.Symbol) {
				if strings.HasPrefix(id, "cli:") && !slices.Contains(w.selected, id) {
					w.selected = append(w.selected, id)
				}
			}
		}
	case "intervention":
		w.intervene(at, e.Intervention, e.Symbols)
	}
	m.OpenCalls = len(w.calls)
	if e.Kind == "published" || e.Kind == "usage" || e.Kind == "intervention" || m.Stage == "waiting" || at.Sub(w.saved) >= time.Second {
		w.save(false)
	}
}

// Hash the trusted source separately from the registry, generated command
// rules and IR. A newly measured adapter must not look like a driver edit.
func driverVersion(m *manifest.Manifest) (string, error) {
	h := sha256.New()
	roots := []string{manifest.FileName, "compiler", "go.mod", "go.sum"}
	skip := map[string]bool{}
	if m.Goal != nil && m.Goal.AdapterRepair != nil {
		for _, path := range m.Goal.AdapterRepair.Edit {
			if filepath.Ext(path) == ".json" {
				skip[filepath.Clean(path)] = true
			}
		}
	}
	if shell := m.GoShell(); shell != nil {
		pkg := m.Targets["go"].Package
		generated := filepath.Join(pkg, shell.Generated)
		roots = append(roots, filepath.Dir(generated), filepath.Join(pkg, "internal"), filepath.Join(pkg, "go.mod"), filepath.Join(pkg, "go.sum"))
		// Include the Go hosts used by core.call, including any helper files
		// at package level. Generated code changes with every new IR function.
		entries, err := os.ReadDir(m.Path(pkg))
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		for _, entry := range entries {
			name := entry.Name()
			if !entry.IsDir() && strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") && name != "core_gen.go" {
				roots = append(roots, filepath.Join(pkg, name))
			}
		}
		skip[generated] = true
	}
	for _, root := range roots {
		if !filepath.IsLocal(root) || root == "." {
			return "", fmt.Errorf("invalid driver path")
		}
		dir := m.Path(root)
		if _, err := os.Lstat(dir); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(m.Root(), path)
			if err != nil {
				return err
			}
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") || d.Name() == "__pycache__" {
					return fs.SkipDir
				}
				return nil
			}
			// A worker publishing checked data is not an external change.
			// Still hash the host code, grants and policy files beside it.
			if derivedCompilerData(rel) {
				return nil
			}
			if skip[rel] || !slices.Contains([]string{".go", ".py", ".json", ".mod", ".sum", ".txt", ".rs", ".ts", ".rb"}, filepath.Ext(rel)) {
				return nil
			}
			sha, err := synthesis.HashFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintln(h, filepath.ToSlash(rel), sha)
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func loadSummary(m *manifest.Manifest) (*WorkSummary, error) {
	raw, err := os.ReadFile(m.Path(ThroughputPath))
	if err != nil {
		return nil, err
	}
	var s WorkSummary
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, err
	}
	if s.Version != 1 || s.RunID == "" || s.Run.StageMS == nil || s.Window.StageMS == nil || s.Run.Models == nil || s.Window.Models == nil {
		return nil, fmt.Errorf("invalid work summary")
	}
	if s.TraceEnd > 0 {
		if fi, err := os.Stat(m.Path(WorkLogPath)); err != nil || fi.Size() < s.TraceEnd {
			s.Run.gap("work trace unavailable")
			s.Window.gap("work trace unavailable")
		}
	}
	if s.CallBytes > 0 {
		f, err := openTraceFile(m, s.RunID, "calls.jsonl")
		if err == nil {
			defer f.Close()
		}
		if err != nil || !sameTraceSize(f, s.CallBytes) {
			s.Run.gap("call trace unavailable")
			s.Window.gap("call trace unavailable")
		}
	}
	return &s, nil
}

func sameTraceSize(f *os.File, size int64) bool {
	info, err := f.Stat()
	return err == nil && info.Size() == size
}

// Check the metadata join once, at shutdown. While work is active a
// predictor may still be holding its final trace for validation. Avoid
// retaining a growing table of request IDs for the life of the worker.
func (s *WorkSummary) checkCalls(m *manifest.Manifest) bool {
	if s.Run.Calls == 0 || s.TraceMode == "" || s.TraceMode == "off" || s.TraceMode == "metrics" {
		return true
	}
	work, err := os.Open(m.Path(WorkLogPath))
	if err != nil {
		return false
	}
	defer work.Close()
	trace, err := openTraceFile(m, s.RunID, "calls.jsonl")
	if err != nil {
		return false
	}
	defer trace.Close()
	info, err := trace.Stat()
	if err != nil || s.TraceEnd <= s.TraceStart {
		return false
	}
	s.CallBytes = info.Size()
	ids := map[string]uint8{}
	scan := func(r io.Reader, index bool) bool {
		in := bufio.NewScanner(r)
		in.Buffer(nil, 1<<20)
		for in.Scan() {
			var row struct {
				Run  string `json:"run_id"`
				Call string `json:"call_id"`
				Kind string `json:"kind"`
			}
			if json.Unmarshal(in.Bytes(), &row) != nil || row.Run != s.RunID {
				return false
			}
			var bit uint8
			switch {
			case index:
				bit = 4
			case row.Kind == "llm":
				bit = 1
			case row.Kind == "usage":
				bit = 2
			default:
				continue
			}
			if !traceID(row.Call) || ids[row.Call]&bit != 0 {
				return false
			}
			ids[row.Call] |= bit
			if len(ids) > s.Run.Calls {
				return false
			}
		}
		return in.Err() == nil
	}
	if !scan(io.NewSectionReader(work, s.TraceStart, s.TraceEnd-s.TraceStart), false) || !scan(trace, true) || len(ids) != s.Run.Calls {
		return false
	}
	for _, seen := range ids {
		if seen != 7 {
			return false
		}
	}
	return true
}

func startThroughput(ctx context.Context, m *manifest.Manifest, opts Options, focus string, ids []string, rounds, steps int) *workMeter {
	now := time.Now().UTC()
	pin, err := oracle.ReadPin(m)
	if err != nil || pin == nil {
		return nil
	}
	base := AcceptedActions{IDs: []string{}}
	var uncertain bool
	program, err := synthesis.ReadCatalog(m.Path(synthesis.RoutesPath))
	if err == nil && program.Digest == pin.Digest {
		if r, err := synthesis.LastPublication(m, program); err == nil {
			base = *actionSnapshot(program, r)
		} else {
			uncertain = len(program.Routes) > 0
		}
	} else if err != nil && !os.IsNotExist(err) {
		uncertain = true
	}
	driver, err := driverVersion(m)
	s := WorkSummary{Version: 1, Pin: pin.Digest, RunID: opts.workRunID, Model: opts.Model, Effort: opts.Effort, Driver: driver, LastDriver: driver, Focus: focus, Phase: opts.Phase,
		ModelScope: opts.ModelScope, StopAfterUSD: opts.StopAfterUSD,
		Budget: map[string]int{"max_model_calls": opts.MaxModelCalls, "rounds": rounds, "steps": steps, "max_attempts": opts.MaxAttempts, "context_tokens": opts.ContextTokens, "comparison_jobs": synthesis.Jobs(ctx)},
		Stage:  "discovery", Run: measureFrom(now, base), Window: measureFrom(now, base)}
	if opts.trace != nil {
		s.TraceMode = opts.trace.mode
	}
	if len(ids) > 0 {
		s.Focus = strings.Join(ids, ",")
	}
	if fi, statErr := os.Stat(m.Path(WorkLogPath)); statErr == nil {
		s.TraceStart = fi.Size()
	}
	w := &workMeter{project: m, summary: s, calls: map[string]bool{}, changeAuthor: opts.ChangeAuthor}
	prior, readErr := loadSummary(m)
	w.startAttribution(now, prior, readErr, uncertain)
	if readErr == nil && prior.Pin == s.Pin {
		w.summary.Previous = prior.RunID
		prev := &w.summary.Window
		*prev = prior.Window
		prev.tick(now, "paused")
		if !prior.Closed {
			prev.gap("previous run ended without a checkpoint")
		}
		if prior.OpenCalls > 0 {
			prev.USD = nil
			prev.gap("unfinished model calls")
		}
		if prev.Latest.Receipt != base.Receipt {
			// Imported work never earns autonomous credit.
			w.intervene(now, "external publication", except(base.IDs, prev.Latest.IDs))
			prev.excludeImports(base.IDs)
			prev.publish(base, now)
			prev.tick(now, "paused")
			prev.gap("receipt changed between workers")
		}
		w.intervene(now, "restart", opts.commandIDs)
		if prior.LastDriver == "" {
			prior.LastDriver = prior.Driver
		}
		if prior.LastDriver != driver {
			w.intervene(now, "driver changed", opts.commandIDs)
		}
	} else if readErr != nil && !os.IsNotExist(readErr) {
		w.gap("previous summary unavailable")
	}
	if uncertain {
		w.gap("unverified initial receipt")
		if program != nil {
			// A copied project can have real bindings but no binary or
			// receipt. Keep them out of both the verified baseline and the
			// count of new actions when verification succeeds.
			existing := actionIDs(program)
			for _, s := range w.both() {
				s.excludeImports(existing)
			}
		}
	}
	if err != nil {
		w.gap("driver identity unavailable")
	}
	if s.Focus != "" || opts.Handoff != "" || opts.Phase != "" && opts.Phase != "all" || opts.DiscoverOnly || opts.Explore {
		w.intervene(now, "selected scope", opts.commandIDs)
	}
	w.save(false)
	return w
}

func (w *workMeter) save(archive bool) {
	if w.project == nil {
		return
	}
	if a := w.summary.Attribution; a != nil {
		a.Totals = a.Progress()
	}
	w.saved = w.summary.Run.Updated
	if archive {
		if err := synthesisJSON(w.project, filepath.Join(".boundaries", "throughput", w.summary.RunID+".json"), &w.summary); err != nil {
			w.gap("run archive unavailable")
			w.err = err
		}
	}
	if err := synthesisJSON(w.project, ThroughputPath, &w.summary); err != nil {
		w.err = err
	}
}
func (w *workOutput) finishMetrics() {
	w.mu.Lock()
	defer w.mu.Unlock()
	m := w.metrics
	m.close(time.Now().UTC())
	if m.err != nil {
		fmt.Fprintf(w.out, "Work summary unavailable. %v\n", m.err)
	}
}
func (w *workMeter) close(at time.Time) {
	if w.summary.Closed {
		return
	}
	w.record(WorkEvent{Kind: "close", RunID: w.summary.RunID, Time: at})
	if len(w.calls) > 0 {
		for _, s := range w.both() {
			s.gap("unfinished model calls")
			s.USD, s.PerAction = nil, nil
		}
	}
	if w.project != nil {
		if fi, err := os.Stat(w.project.Path(WorkLogPath)); err == nil {
			w.summary.TraceEnd = fi.Size()
			if fi.Size() <= w.summary.TraceStart {
				w.gap("work trace unavailable")
			} else if !w.summary.checkCalls(w.project) {
				w.gap("incomplete call trace")
			}
		} else {
			w.gap("work trace unavailable")
		}
	}
	w.observeAuthority(at, false)
	w.summary.Closed = true
	w.save(true)
}

func ReadThroughput(m *manifest.Manifest) (*WorkSummary, error) {
	s, err := loadSummary(m)
	if err != nil {
		return nil, err
	}
	if a := s.Attribution; a != nil {
		a.Totals = a.Progress()
	}
	if !s.Closed {
		if active, known := WorkerActive(m); known && !active {
			s.Run.gap("worker stopped before its last checkpoint")
			return s, nil
		}
		phase := s.Stage
		if s.OpenCalls > 0 {
			phase = "model"
		}
		now := time.Now().UTC()
		s.Run.tick(now, phase)
		s.Window.tick(now, phase)
	}
	return s, nil
}

func (s *WorkSummary) Lines() []string {
	if s == nil {
		return nil
	}
	t := &s.Run
	cost, per := "unknown", ""
	if t.USD != nil && s.OpenCalls == 0 {
		cost = fmt.Sprintf("$%.5f", *t.USD)
		if t.PerAction != nil {
			per = fmt.Sprintf(" · $%.5f/action", *t.PerAction)
		}
	}
	dur := func(v int64) string { return (time.Duration(v) * time.Millisecond).Round(time.Second).String() }
	since := "no new acceptance"
	if t.FirstMS != nil && t.SinceMS != nil {
		since = "first in " + dur(*t.FirstMS) + " · last " + dur(*t.SinceMS) + " ago"
	}
	out := []string{
		fmt.Sprintf("%d new · %d lost · %.2f actions/h · %d consecutive · best %d", len(t.Added), len(t.Lost), t.PerHour, t.Streak, t.Longest),
		fmt.Sprintf("%s elapsed · %.1f%% idle · %s", dur(t.Elapsed), 100*t.IdleShare, since),
		fmt.Sprintf("Discovery %s · model %s · compile %s · verify %s · waiting %s", dur(t.StageMS["discovery"]), dur(t.StageMS["model"]), dur(t.StageMS["compilation"]), dur(t.StageMS["verification"]), dur(t.StageMS["waiting"])),
		fmt.Sprintf("%d calls · %d input / %d output tokens · %s%s", t.Calls, t.Input, t.Output, cost, per),
	}
	if t.Generated+t.Reused+t.Rejected > 0 {
		out = append(out, fmt.Sprintf("Drivers · %d generated · %d reused · %d rejected · %d commands unlocked · %d human changes", t.Generated, t.Reused, t.Rejected, len(t.Unlocked), t.HumanChanges))
	}
	if jobs := s.Budget["comparison_jobs"]; jobs > 0 {
		out = append(out, fmt.Sprintf("Comparison concurrency limit · %d", jobs))
	}
	if n := len(s.Interventions); n != 0 {
		last := s.Interventions[n-1]
		out = append(out, fmt.Sprintf("Interventions · %d · last %s at %s", n, last.Kind, last.At.Local().Format(time.TimeOnly)))
	}
	if s.Previous != "" {
		out = append(out, fmt.Sprintf("Window · %d new · %d lost · %d calls · total pause time %s", len(s.Window.Added), len(s.Window.Lost), s.Window.Calls, dur(s.Window.Paused)))
	}
	if s.Attribution != nil {
		out = append(out, s.Attribution.Lines(s)...)
	} else {
		out = append(out, "Attribution unknown · this checkpoint predates compiler fingerprints")
	}
	if len(t.Gaps) > 0 {
		out = append(out, "Incomplete metrics · "+strings.Join(t.Gaps, ", "))
	} else if len(s.Window.Gaps) > 0 {
		out = append(out, "Incomplete window · "+strings.Join(s.Window.Gaps, ", "))
	}
	return out
}
