package learn

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"text/scanner"

	"github.com/wallyqs/boundaries.dev/contract"
)

// The callable roadmap is a set of roots, not the public surface. Follow
// direct calls and a second hop to find decisions behind wrappers. These
// hypotheses cannot authorize probing, change the contract or earn credit.
func cProposals(source *sourceIndex, roots []declaredFunction, c *contract.Contract) []DiscoveryMilestone {
	type location struct {
		file string
		def  *sourceDeclaration
	}
	type caller struct {
		location
		depth int
	}
	var queue []caller
	seen := map[location]bool{}
	registered := map[string]bool{}
	for _, root := range roots {
		for i := range source.cDecls[root.Source] {
			d := &source.cDecls[root.Source][i]
			if root.ID == d.Symbol && root.Line == d.Line {
				loc := location{root.Source, d}
				seen[loc] = true
				registered[root.ID] = true
				queue = append(queue, caller{loc, 0})
			}
		}
	}
	if len(queue) == 0 {
		return nil
	}
	defs := map[string][]location{}
	for _, file := range source.paths {
		for i := range source.cDecls[file] {
			d := &source.cDecls[file][i]
			defs[d.Symbol] = append(defs[d.Symbol], location{file, d})
		}
	}
	resolve := func(from, name string) (location, bool) {
		var local, external location
		same, other := 0, 0
		for _, loc := range defs[name] {
			if loc.file == from {
				local = loc
				same++
			} else if !loc.def.fileLocal {
				external = loc
				other++
			}
		}
		if same > 0 {
			return local, same == 1
		}
		return external, other == 1
	}
	var groups []DiscoveryMilestone
	at := map[string]int{}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, call := range cur.def.calls {
			loc, ok := resolve(cur.file, call.name)
			if !ok || seen[loc] {
				continue
			}
			seen[loc] = true
			if cur.depth == 0 {
				queue = append(queue, caller{loc, 1})
			}
			d := loc.def
			if len(d.decisions) == 0 {
				continue
			}
			i, ok := at[loc.file]
			if !ok {
				i = len(groups)
				at[loc.file] = i
				name := strings.TrimSuffix(loc.file, path.Ext(loc.file))
				groups = append(groups, DiscoveryMilestone{ID: "ir-" + strings.NewReplacer("/", "-", "_", "-").Replace(name), Source: loc.file, Kind: "helper"})
			}
			g := &groups[i]
			reason := fmt.Sprintf("called by %s at %s:%d, %d decision locations", cur.def.Symbol, cur.file, call.line, len(d.decisions))
			g.Behaviors = append(g.Behaviors, DiscoveryBehavior{Symbol: d.Symbol, Line: d.Line, Status: "review", Reason: reason})
		}
	}
	// A narrowed selection should not pull in unrelated CLI flags.
	for _, s := range c.Symbols {
		if s.Kind == "func" && cSource(s.Source) && !registered[s.ID] {
			return groups
		}
	}
	return append(groups, cOptionProposals(source, c)...)
}

// Inventory rows identify a help-table entry by its exact option and
// physical source line. Use the first category in source order so an option
// carrying several tags contributes only once. Keep untagged rows together.
func cOptionProposals(source *sourceIndex, c *contract.Contract) []DiscoveryMilestone {
	byID := map[string]int{}
	var groups []DiscoveryMilestone
	for _, s := range c.Symbols {
		if s.Kind != "option" || !cSource(s.Source) {
			continue
		}
		tags, ok := cOptionTags(source.files[s.Source], s.Line, s.ID)
		if !ok {
			continue
		}
		category, reason := "other", "option in the pinned inventory"
		if len(tags) > 0 {
			_, suffix, _ := strings.Cut(tags[0], "_")
			category = strings.ReplaceAll(strings.ToLower(suffix), "_", "-")
			reason = strings.Join(tags, ", ")
		}
		id := "options-" + category
		key := s.Source + "\x00" + id
		i, ok := byID[key]
		if !ok {
			i = len(groups)
			byID[key] = i
			groups = append(groups, DiscoveryMilestone{ID: id, Source: s.Source, Kind: "option"})
		}
		g := &groups[i]
		b := DiscoveryBehavior{Symbol: s.ID, Line: s.Line, Status: "review", Reason: reason}
		if alias, rest, ok := strings.Cut(s.Signature, ", "); ok && len(alias) == 2 && alias[0] == '-' && strings.HasPrefix(rest+" ", s.ID+" ") {
			b.Alias = alias
		}
		g.Behaviors = append(g.Behaviors, b)
	}
	slices.SortFunc(groups, func(a, b DiscoveryMilestone) int { return strings.Compare(a.ID, b.ID) })
	return groups
}

func cOptionTags(lines []string, line int, id string) ([]string, bool) {
	if line <= 0 || line > len(lines) || id == "" {
		return nil, false
	}
	var sc scanner.Scanner
	sc.Init(strings.NewReader(strings.Join(lines[line-1:min(len(lines), line+7)], "\n")))
	sc.Mode = scanner.ScanIdents | scanner.ScanStrings | scanner.ScanChars | scanner.ScanComments | scanner.SkipComments
	sc.Error = func(*scanner.Scanner, string) {}
	found := false
	var tags []string
	for tok := sc.Scan(); tok != scanner.EOF; tok = sc.Scan() {
		switch tok {
		case scanner.String:
			if sc.Line == 1 {
				words := strings.Fields(strings.ReplaceAll(strings.Trim(sc.TokenText(), `"`), ",", " "))
				found = found || slices.Contains(words, id)
			}
		case scanner.Ident:
			word := sc.TokenText()
			prefix, suffix, ok := strings.Cut(word, "_")
			if found && ok && prefix != "" && suffix != "" && strings.ToUpper(word) == word {
				tags = append(tags, word)
			}
		case '}', ';':
			return tags, found
		case '{':
			if sc.Line > 1 {
				return tags, found
			}
		}
	}
	return tags, found
}

func (p *DiscoveryPlan) ProposalSummary() string {
	if p == nil || len(p.Proposals) == 0 {
		return ""
	}
	helpers, options := 0, 0
	for _, group := range p.Proposals {
		switch group.Kind {
		case "helper":
			helpers += len(group.Behaviors)
		case "option":
			options += len(group.Behaviors)
		}
	}
	return fmt.Sprintf("%d discovery groups · %d C helpers · %d options", len(p.Proposals), helpers, options)
}

// Supply physical locations to both reviewers. Rebuild from the pin,
// never from model-authored text or editable entries in a saved plan.
func addCReviews(files []explorationFile, source *sourceIndex, groups []DiscoveryMilestone) []explorationFile {
	for _, g := range groups {
		i := slices.IndexFunc(files, func(f explorationFile) bool { return f.name == g.Source })
		if i < 0 {
			i = len(files)
			files = append(files, explorationFile{name: g.Source})
		}
		lines := source.files[g.Source]
		for _, b := range g.Behaviors {
			end := min(len(lines), b.Line+3)
			if g.Kind == "helper" {
				for _, d := range source.cDecls[g.Source] {
					if d.Symbol == b.Symbol && d.Line == b.Line {
						end = min(d.End, b.Line+22)
						break
					}
				}
			} else {
				for j := b.Line - 1; j < end; j++ {
					if strings.Contains(lines[j], "}") {
						end = j + 1
						break
					}
				}
			}
			body := singleLine(strings.Join(lines[b.Line-1:end], "\n"))
			files[i].anchors = append(files[i].anchors, explorationAnchor{Line: b.Line, Symbol: b.Symbol, Kind: g.Kind, Excerpt: clipTraceText(body, 640)})
		}
	}
	return files
}
