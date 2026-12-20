package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/contract"
	"github.com/wallyqs/boundaries.dev/gate"
	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/synthesis"
	"github.com/wallyqs/boundaries.dev/manifest"
	"github.com/wallyqs/boundaries.dev/oracle"
)

const explorationFileName = "exploration.json"
const explorationCache = "exploration-cache.json"
const anchorsPerReview = 14
const explorationVersion = 2

var errExploring = errors.New("an oracle exploration is already active")

// Exploration tracks source inspection separately from the executable plan.
// It never grants permission to install a probe or execute model output.
type Exploration struct {
	Version      int          `json:"version"`
	OracleDigest string       `json:"oracle_digest"`
	Requirements string       `json:"requirements"`
	Scope        []string     `json:"scope"`
	State        string       `json:"state"`
	Active       string       `json:"active,omitempty"`
	ActiveLines  []int        `json:"active_lines,omitempty"`
	Recent       []string     `json:"recent,omitempty"`
	Files        []FileReview `json:"files"`
}

type FileReview struct {
	Source    string        `json:"source"`
	Total     int           `json:"total"`
	Reviewed  []int         `json:"reviewed,omitempty"`
	Proposals []Observation `json:"proposals,omitempty"`
	Followups int           `json:"followups,omitempty"`
	Focused   []int         `json:"focused_lines,omitempty"`
	// A focused branch can gain a dedicated statement probe later.
	// Remember when we actually reviewed that probe, even on an empty reply.
	Statements []int `json:"statement_reviews,omitempty"`
}

type ExplorationProgress struct {
	State      string         `json:"state"`
	Active     string         `json:"active,omitempty"`
	Files      int            `json:"files"`
	Complete   int            `json:"files_complete"`
	Anchors    int            `json:"locations"`
	Unreviewed int            `json:"unreviewed_proposal_locations,omitempty"`
	Reviewed   int            `json:"locations_reviewed"`
	Proposals  int            `json:"proposed_tests"`
	Followups  int            `json:"followups,omitempty"`
	Focused    int            `json:"followups_reviewed,omitempty"`
	Matches    *ReviewMatches `json:"plan_matches,omitempty"`
}

// ReviewMatches refers to pending, source-backed plan entries only. Test
// locations are useful references, never a record of a passing measurement.
type ReviewMatches struct {
	Behaviors int              `json:"behaviors"`
	Ready     int              `json:"ready"`
	Measured  int              `json:"measured,omitempty"`
	Tests     int              `json:"proposed_tests"`
	Lines     map[string][]int `json:"lines_by_symbol"`
	first     map[string]string
}

func (r *ReviewMatches) Summary() string {
	if r.Measured > 0 {
		return fmt.Sprintf("%d proposed tests match %d behaviors (%d ready to learn)", r.Tests, r.Behaviors, r.Measured)
	}
	return fmt.Sprintf("%d proposed tests match %d pending behaviors (%d ready to measure)", r.Tests, r.Behaviors, r.Ready)
}

func (r *ReviewMatches) Example(symbol string) string {
	if r == nil {
		return ""
	}
	return r.first[symbol]
}

// MatchPlan connects declarations with their own branches. For a statement
// probe the saved plan has only its opening line, so require an exact match.
// An upstream test about a similar command is insufficient.
func (p *Exploration) MatchPlan(plan *DiscoveryPlan) *ReviewMatches {
	if p == nil || plan == nil || p.OracleDigest != plan.OracleDigest {
		return nil
	}
	byFile := make(map[string][]Observation, len(p.Files))
	for _, f := range p.Files {
		byFile[f.Source] = f.Proposals
	}
	r := &ReviewMatches{Lines: map[string][]int{}, first: map[string]string{}}
	// The same question can be useful for both an enclosing method and
	// its newly measurable decision. Count that proposal only once.
	type location struct {
		source string
		line   int
	}
	distinct := map[location]bool{}
	for _, group := range slices.Concat(plan.Milestones, plan.Proposals) {
		for _, b := range group.Behaviors {
			if b.Verified {
				continue
			}
			for _, q := range byFile[group.Source] {
				if q.Line < b.Line || q.Symbol != b.Symbol && !(q.Line == b.Line && strings.HasPrefix(b.Symbol, q.Symbol+".")) {
					continue
				}
				if len(r.Lines[b.Symbol]) == 0 {
					r.first[b.Symbol] = q.Behavior
					r.Behaviors++
					if b.Status == "ready" {
						r.Ready++
						if b.Fixtures > 0 {
							r.Measured++
						}
					}
				}
				distinct[location{group.Source, q.Line}] = true
				r.Lines[b.Symbol] = append(r.Lines[b.Symbol], q.Line)
			}
		}
	}
	r.Tests = len(distinct)
	return r
}

func (p *Exploration) Progress() (c ExplorationProgress) {
	c.State, c.Active = p.State, p.Active
	c.Files = len(p.Files)
	for _, f := range p.Files {
		c.Anchors += f.Total
		c.Reviewed += len(f.Reviewed)
		c.Proposals += len(f.Proposals)
		c.Followups += f.Followups
		c.Focused += len(f.Focused)
		if f.Total == len(f.Reviewed) && f.Followups == len(f.Focused) {
			c.Complete++
		}
	}
	return c
}

// A full review of yesterday's index does not cover new proposal locations.
// The review denominator is historical. A rescan may also drop the branches
// of newly bound functions, so do not add missing locations to that total.
func (p *Exploration) ProgressFor(plan *DiscoveryPlan) ExplorationProgress {
	c := p.Progress()
	if c.State != "complete" || plan == nil || !plan.Declared || p.OracleDigest != plan.OracleDigest || len(plan.Proposals) == 0 {
		return c
	}
	type location struct {
		file string
		line int
	}
	seen := make(map[location]bool, c.Reviewed)
	for _, f := range p.Files {
		for _, line := range f.Reviewed {
			seen[location{f.Source, line}] = true
		}
	}
	for _, g := range plan.Proposals {
		for _, b := range g.Behaviors {
			at := location{g.Source, b.Line}
			if !seen[at] {
				seen[at] = true
				c.Unreviewed++
			}
		}
	}
	if c.Unreviewed > 0 {
		c.State = "pending"
	}
	return c
}

func (p *Exploration) Summary() string {
	return p.Progress().Summary()
}

func (c ExplorationProgress) Summary() string {
	if c.Unreviewed > 0 {
		return fmt.Sprintf("%d proposed location(s) outside the last review, %d proposed tests saved. Use /discover to continue", c.Unreviewed, c.Proposals)
	}
	summary := fmt.Sprintf("%d/%d files complete, %d/%d locations reviewed, %d proposed tests", c.Complete, c.Files, c.Reviewed, c.Anchors, c.Proposals)
	if c.Followups > 0 {
		summary += fmt.Sprintf(", %d/%d focused reviews", c.Focused, c.Followups)
	}
	return summary
}

func (c ExplorationProgress) Render() string {
	line := strings.TrimSpace(fmt.Sprintf("Oracle review (%s) — %s  %s", c.State, c.Summary(), c.Active)) + "\n"
	if c.Matches != nil {
		line += "  " + c.Matches.Summary() + "\n"
	}
	return line
}

// suggestTests annotates only live, eligible choices. Review output cannot
// expand the shortlist, provide expected results or install an adapter.
func (p *Exploration) suggestTests(choices []discoveryChoice) int {
	matched := 0
	for i := range choices[:min(len(choices), discoveryPageSize)] {
		c := &choices[i]
		for _, f := range p.Files {
			if f.Source != c.Source {
				continue
			}
			for _, b := range f.Proposals {
				if c.Statement {
					if !strings.HasPrefix(c.Symbol, b.Symbol+".") || b.Line < c.Line || b.Line > max(c.Line, c.end) {
						continue
					}
				} else if b.Symbol != c.Symbol || b.Line < c.Line {
					continue
				}
				c.hypothesis = clipTraceText(redactTraceText(singleLine(b.Probe)), 240)
				matched++
				break
			}
			break
		}
	}
	return matched
}

func ExplorationPath(m *manifest.Manifest) string {
	return m.Path(".boundaries/" + explorationFileName)
}

func ReadExploration(m *manifest.Manifest) (*Exploration, error) {
	return readReviewFile(m, ExplorationPath(m))
}

func readReviewFile(m *manifest.Manifest, name string) (*Exploration, error) {
	data, err := os.ReadFile(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Exploration
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("read exploration: %w", err)
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if pin == nil || p.Version != explorationVersion || p.OracleDigest != pin.Digest {
		return nil, nil
	}
	return &p, nil
}

// A scoped review replaces the live display, but must not discard the
// other files' progress. The cache is local to this pin and index version.
// Only locations found again in the selected AST can be reused.
func reviewHistory(m *manifest.Manifest) (*Exploration, error) {
	live, err := ReadExploration(m)
	if err != nil {
		return nil, err
	}
	cache, err := readReviewFile(m, m.Path(".boundaries/"+explorationCache))
	if err != nil || live == nil {
		return cache, err
	}
	if cache != nil {
		live.Files = appendMissingFiles(live.Files, cache.Files)
	}
	return live, nil
}

func appendMissingFiles(current, older []FileReview) []FileReview {
	seen := make(map[string]int, len(current))
	for i, file := range current {
		seen[file.Source] = i
	}
	for _, file := range older {
		i, ok := seen[file.Source]
		if !ok {
			current = append(current, file)
			continue
		}
		// A narrower scope may still include the file but omit previously
		// focused declarations. Keep those with the cache for the full plan.
		for _, line := range file.Focused {
			if !slices.Contains(current[i].Focused, line) {
				current[i].Focused = append(current[i].Focused, line)
				current[i].Followups = max(current[i].Followups, len(current[i].Focused))
				for _, q := range file.Proposals {
					if q.Kind == focusedReview && q.Line == line {
						current[i].Proposals = append(current[i].Proposals, q)
						break
					}
				}
			}
		}
		for _, line := range file.Statements {
			if !slices.Contains(current[i].Statements, line) {
				current[i].Statements = append(current[i].Statements, line)
			}
		}
	}
	return current
}

func (p *Exploration) cache(m *manifest.Manifest, previous *Exploration) error {
	saved := Exploration{Version: p.Version, OracleDigest: p.OracleDigest, Files: slices.Clone(p.Files)}
	if previous != nil && previous.OracleDigest == p.OracleDigest {
		saved.Files = appendMissingFiles(saved.Files, previous.Files)
	}
	data, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	return writePlanFile(m.Path(".boundaries"), explorationCache, data)
}

func (p *Exploration) save(m *manifest.Manifest) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := writePlanFile(m.Path(".boundaries"), explorationFileName, append(data, '\n')); err != nil {
		return err
	}
	var doc strings.Builder
	fmt.Fprintf(&doc, "# Oracle exploration\n\n%s.\n\n", p.Summary())
	doc.WriteString("These questions and suggested checks are DSPi hypotheses. Compare both ordinary and boundary inputs against the oracle before making a claim. The implementation queue is in DISCOVERY-PLAN.md.\n")
	fmt.Fprintf(&doc, "\nOracle pin `%s`\n", p.OracleDigest)
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "[", "\\[", "]", "\\]")
	for _, f := range p.Files {
		if len(f.Proposals) == 0 {
			continue
		}
		fmt.Fprintf(&doc, "\n## %s\n", f.Source)
		for _, b := range f.Proposals {
			fmt.Fprintf(&doc, "\n- `%s` (line %d) — %s\n  - %s\n", b.Symbol, b.Line, escape.Replace(b.Behavior), escape.Replace(b.Probe))
		}
	}
	return writePlanFile(m.Path("docs"), "EXPLORATION.md", []byte(doc.String()))
}

// Each round visits a different source file before returning to the next
// slice of a larger file. A restart skips completed locations, even if the
// adapter has learned some siblings since the previous run.
type reviewBatch struct {
	file    int
	anchors []explorationAnchor
}

func (p *Exploration) schedule(files []explorationFile, previous *Exploration) []reviewBatch {
	prior := map[string]FileReview{}
	if previous != nil && previous.OracleDigest == p.OracleDigest {
		p.Recent = slices.Clone(previous.Recent)
		for _, f := range previous.Files {
			prior[f.Source] = f
		}
	}
	var passes [][]reviewBatch
	for i, f := range files {
		old := prior[f.name]
		current := FileReview{Source: f.name, Total: len(f.anchors)}
		remaining := make([]explorationAnchor, 0, len(f.anchors))
		for _, a := range f.anchors {
			if !slices.Contains(old.Reviewed, a.Line) {
				remaining = append(remaining, a)
				continue
			}
			current.Reviewed = append(current.Reviewed, a.Line)
			for _, item := range old.Proposals {
				if a.cites(item.Line) && item.Symbol == a.Symbol && item.Kind == a.Kind {
					current.Proposals = append(current.Proposals, item)
				}
			}
		}
		p.Files = append(p.Files, current)
		for pass := len(current.Reviewed) / anchorsPerReview; len(remaining) > 0; pass++ {
			n := min(anchorsPerReview, len(remaining))
			for len(passes) <= pass {
				passes = append(passes, nil)
			}
			passes[pass] = append(passes[pass], reviewBatch{i, remaining[:n]})
			remaining = remaining[n:]
		}
	}
	return slices.Concat(passes...)
}

func (opts Options) explorationEvent(format string, args ...any) {
	if opts.progress != nil {
		opts.report("explore", format, args...)
	} else if opts.Out != nil {
		fmt.Fprintf(opts.Out, "[explore] "+format+"\n", args...)
	}
}

type reviewRequest struct {
	rows    []gate.MilestoneStatus
	roadmap bool
	focus   string
	limit   int
	changed func() (bool, error)
}

// explore can run alongside an existing worker. It owns a separate lock and
// writes only review checkpoints and a human-readable list of proposed tests.
func explore(ctx context.Context, m *manifest.Manifest, opts Options, req reviewRequest) (p *Exploration, err error) {
	unlock, err := lockProjectFile(m, "explore.lock")
	if errors.Is(err, ErrWorkActive) {
		return nil, errExploring
	}
	if err != nil {
		return nil, err
	}
	defer unlock()
	if m.Oracle.Inventory == nil {
		return nil, fmt.Errorf("exploration requires an oracle contract")
	}
	pin, err := oracle.ReadPin(m)
	if err != nil {
		return nil, err
	}
	if err := checkOraclePin(m, pin); err != nil {
		return nil, err
	}
	c, err := contract.Load(m.Path(m.Oracle.Inventory.Contract))
	if err != nil {
		return nil, err
	}
	if c.Oracle.Digest != pin.Digest {
		return nil, fmt.Errorf("exploration contract needs the pinned oracle digest")
	}
	digest, err := requirementsDigest(req.rows, m.TargetNames())
	if err != nil {
		return nil, err
	}
	index, err := indexOracleSource(m.Path(m.Oracle.Path))
	if err != nil {
		return nil, err
	}
	var extra []string
	if req.roadmap && m.Goal != nil {
		extra = m.Goal.ReviewPaths
	}
	// A consumer observation covers only its projected value. Retain the
	// remaining branches and callbacks of the enclosing oracle helper.
	var projections []synthesis.ConsumerProjection
	if m.Synthesis != nil {
		if catalog, err := synthesis.ReadCatalog(m.Path(synthesis.CatalogPath)); err == nil && catalog.Digest == c.Oracle.Digest {
			projections = catalog.Projections
		}
	}
	files, err := explorationFiles(index, req.rows, c, extra, projections...)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no indexed source files in the selected discovery scopes")
	}
	prev, err := reviewHistory(m)
	if err != nil {
		return nil, err
	}
	p = &Exploration{Version: explorationVersion, OracleDigest: pin.Digest, Requirements: digest, State: "exploring"}
	for _, r := range req.rows {
		p.Scope = append(p.Scope, r.ID)
	}
	batches := p.schedule(files, prev)
	// The first pass samples decisions in batches. Give blocked declarations
	// without a single proposed test their own source context and request.
	plan, planErr := ReadDiscoveryPlan(m, req.rows)
	if planErr != nil || plan != nil && plan.Requirements != digest {
		plan = nil
	}
	for i, f := range p.Files {
		if f.Total == len(f.Reviewed) {
			batches = append(batches, p.followups(index, plan, prev, i, files[i].anchors)...)
		}
	}
	opts.explorationEvent("Indexed %d files. %s", len(files), p.Summary())
	defer func() {
		p.Active, p.ActiveLines = "", nil
		if p.State == "exploring" {
			p.State = "paused"
		}
		err = errors.Join(err, p.save(m), p.cache(m, prev))
	}()
	var failures int
	for i := 0; i < len(batches); i++ {
		batch := batches[i]
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if req.limit > 0 && i >= req.limit {
			break
		}
		if req.changed != nil {
			stop, err := req.changed()
			if err != nil || stop {
				return p, err
			}
		}
		f := &p.Files[batch.file]
		p.Active, p.ActiveLines = f.Source, nil
		for _, a := range batch.anchors {
			p.ActiveLines = append(p.ActiveLines, a.Line)
		}
		if err := p.save(m); err != nil {
			return p, err
		}
		focused := batch.anchors[0].Kind == focusedReview
		if focused {
			a := &batch.anchors[0]
			if a.Decision != "" {
				a.Earlier = f.earlierQuestions(a.Symbol)
				opts.explorationEvent("Reviewing decisions in %s at %s:%d with DSPi (%d/%d batches)", a.Symbol, f.Source, a.Line, i+1, len(batches))
			} else {
				opts.explorationEvent("Looking for a missing test for %s at %s:%d with DSPi (%d/%d batches)", a.Symbol, f.Source, a.Line, i+1, len(batches))
			}
		} else {
			opts.explorationEvent("Reviewing %s, lines %d–%d with DSPi (%d/%d batches)", f.Source, batch.anchors[0].Line, batch.anchors[len(batch.anchors)-1].Line, i+1, len(batches))
		}
		items, reviewErr := reviewAnchors(ctx, opts, f.Source, req.focus, batch.anchors)
		dspi.ClearGlobalHistory()
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if reviewErr != nil {
			if modelConfigurationError(reviewErr) {
				return p, reviewErr
			}
			failures++
			opts.explorationEvent("Keeping %s pending after a review error: %s", f.Source, clipTraceText(redactTraceText(singleLine(reviewErr.Error())), 300))
			if failures >= 3 {
				break
			}
			continue
		}
		failures = 0
		f.Proposals = append(f.Proposals, items...)
		if focused {
			for _, a := range batch.anchors {
				f.Focused = append(f.Focused, a.Line)
				if a.Decision == "statement" {
					f.Statements = append(f.Statements, a.Line)
				}
			}
		} else {
			for _, a := range batch.anchors {
				f.Reviewed = append(f.Reviewed, a.Line)
			}
			if f.Total == len(f.Reviewed) {
				batches = append(batches, p.followups(index, plan, prev, batch.file, files[batch.file].anchors)...)
			}
		}
		if len(items) > 0 {
			p.Recent = slices.DeleteFunc(p.Recent, func(s string) bool { return s == f.Source })
			p.Recent = append([]string{f.Source}, p.Recent...)
			p.Recent = p.Recent[:min(len(p.Recent), 4)]
		}
		opts.explorationEvent("Reviewed %s (+%d). %s", f.Source, len(items), p.Summary())
	}
	if n := p.Progress(); n.Anchors == n.Reviewed && n.Focused == n.Followups {
		p.State = "complete"
	}
	opts.explorationEvent("Saved docs/EXPLORATION.md. %s", p.Summary())
	return p, nil
}

func exploreWork(ctx context.Context, m *manifest.Manifest, opts Options, ids []string, focus string, limit int) error {
	if limit < 0 {
		return fmt.Errorf("--rounds cannot be negative")
	}
	if opts.Out == nil {
		opts.Out = io.Discard
	}
	var rows []gate.MilestoneStatus
	if len(ids) == 0 {
		report, err := gate.Milestones(m, false)
		if err != nil {
			return err
		}
		rows = report.Milestones
	} else {
		var err error
		rows, _, err = goalMilestones(m, ids, false)
		if err != nil {
			return err
		}
	}
	for delay := initialWorkRetryDelay; ; delay = min(2*delay, maxWorkRetryDelay) {
		p, err := explore(ctx, m, opts, reviewRequest{rows: rows, roadmap: len(ids) == 0, focus: focus, limit: limit})
		if errors.Is(err, context.Canceled) {
			return nil
		}
		if err != nil {
			return err
		}
		if p.State == "complete" {
			return nil
		}
		if limit > 0 {
			fmt.Fprintln(opts.Out, "Review remains pending. Rerun work --explore to continue from the saved checkpoint.")
			return nil
		}
		opts.explorationEvent("Retrying pending reviews in %s", delay)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
}
