// Package balance measures how a project's behaviour divides between the IR
// and the hand-written shells: decisions compiled from the IR on one side,
// decisions written natively in each target's shell on the other. It finds
// shell functions, counts their decisions, and ranks the ones worth moving
// into the IR. It reports measurements, not ownership: the reviewed ledger
// (package ownership) says which decisions are shared and why the rest stay.
package balance

import (
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"sort"
	"strings"
)

// Func is one function found in a shell source file.
type Func struct {
	Name      string `json:"name"`
	File      string `json:"file"` // relative to the package directory
	Line      int    `json:"line"`
	Lines     int    `json:"lines"`
	Decisions int    `json:"decisions"`
	// Kind is host (implements an IR host capability), wrapper (calls the
	// generated core), logic (decides without calling the core), glue (no
	// decisions), or file (decisions at the top level of the file).
	Kind  string   `json:"kind"`
	Calls []string `json:"calls_core,omitempty"`

	body string // the stripped source of the function, for call detection
}

// Extract finds the functions of one source file and counts their
// decisions. language is a backend name: go, python, ruby, rust or
// typescript. The count is a ranking signal, not a proof: for every
// language but Go it comes from a lexical scan of the source with its
// comments and strings blanked out.
func Extract(language, file, src string) []*Func {
	if language == "go" {
		if fns, ok := extractGo(file, src); ok {
			return fns
		}
	}
	clean := strip(language, src)
	lines := strings.Split(clean, "\n")
	spans := spansFor(language, lines)
	// Each line's decisions belong to the innermost function containing it,
	// so a nested function is not counted twice.
	owner := make([]int, len(lines))
	for i := range owner {
		owner[i] = -1
	}
	for k, sp := range spans {
		for l := sp.start; l < sp.end && l < len(lines); l++ {
			if owner[l] < 0 || spans[owner[l]].end-spans[owner[l]].start > sp.end-sp.start {
				owner[l] = k
			}
		}
	}
	re := decisionRe[language]
	fns := make([]*Func, len(spans))
	for k, sp := range spans {
		end := sp.end
		if end > len(lines) {
			end = len(lines)
		}
		fns[k] = &Func{Name: sp.name, File: file, Line: sp.start + 1, Lines: sp.end - sp.start, body: strings.Join(lines[sp.start:end], "\n")}
	}
	top := &Func{Name: "<top level>", File: file, Line: 1, Kind: "file"}
	for l, text := range lines {
		n := 0
		if re != nil {
			n = len(re.FindAllStringIndex(text, -1))
		}
		if n == 0 {
			continue
		}
		if owner[l] >= 0 {
			fns[owner[l]].Decisions += n
		} else {
			top.Decisions += n
		}
	}
	if top.Decisions > 0 {
		fns = append(fns, top)
	}
	return fns
}

// decisionRe matches one decision point per match, on stripped source: a
// branch, a loop, a case, or a short-circuit operator. Every language counts
// the same notions so the targets compare, and so they compare with the
// IR's core.if, core.loop, core.for, core.select, core.and and core.or.
var decisionRe = map[string]*regexp.Regexp{
	"python":     regexp.MustCompile(`\b(if|elif|for|while|except|case)\b|\band\b|\bor\b`),
	"ruby":       regexp.MustCompile(`\b(if|elsif|unless|while|until|for|when|rescue)\b|&&|\|\||\band\b|\bor\b|\s\?\s`),
	"rust":       regexp.MustCompile(`\b(if|for|while|loop)\b|=>|&&|\|\|`),
	"typescript": regexp.MustCompile(`\b(if|for|while|case|catch)\b|&&|\|\||\?\?|\s\?\s`),
}

type span struct {
	name       string
	start, end int // line indexes, end exclusive
}

var (
	pyDef   = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+([A-Za-z_]\w*)\s*\(`)
	rbDef   = regexp.MustCompile(`^(\s*)def\s+(?:self\.)?([A-Za-z_]\w*[?!=]?)`)
	rsFn    = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:const\s+)?(?:async\s+)?(?:unsafe\s+)?(?:extern\s+\S+\s+)?fn\s+([A-Za-z_]\w*)`)
	tsFn    = regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)`)
	tsArrow = regexp.MustCompile(`^\s*(?:export\s+)?(?:const|let)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:\([^)]*\)|[A-Za-z_$][\w$]*)\s*(?::[^=]+)?=>`)
	tsMeth  = regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|async|readonly|override)\s+)*([A-Za-z_$][\w$]*)\s*\([^)]*\)\s*(?::\s*[^{;]+)?\{`)
)

var tsNotMethods = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "catch": true, "function": true, "return": true, "constructor": false}

func spansFor(language string, lines []string) []span {
	var out []span
	switch language {
	case "python":
		for i, l := range lines {
			m := pyDef.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			indent := len(m[1])
			end := len(lines)
			for j := i + 1; j < len(lines); j++ {
				t := lines[j]
				if strings.TrimSpace(t) == "" {
					continue
				}
				if leading(t) <= indent {
					end = j
					break
				}
			}
			out = append(out, span{m[2], i, trimBlank(lines, i, end)})
		}
	case "ruby":
		for i, l := range lines {
			m := rbDef.FindStringSubmatch(l)
			if m == nil {
				continue
			}
			end := i + 1
			if !regexp.MustCompile(`\)\s*=|^\s*def\s+\S+\s*=`).MatchString(l) { // not an endless def
				end = len(lines)
				closer := regexp.MustCompile(`^` + regexp.QuoteMeta(m[1]) + `end\b`)
				for j := i + 1; j < len(lines); j++ {
					if closer.MatchString(lines[j]) {
						end = j + 1
						break
					}
				}
			}
			out = append(out, span{m[2], i, end})
		}
	case "rust":
		for i, l := range lines {
			if m := rsFn.FindStringSubmatch(l); m != nil {
				if end, ok := braceEnd(lines, i); ok {
					out = append(out, span{m[1], i, end})
				}
			}
		}
	case "typescript":
		for i, l := range lines {
			name := ""
			if m := tsFn.FindStringSubmatch(l); m != nil {
				name = m[1]
			} else if m := tsArrow.FindStringSubmatch(l); m != nil {
				name = m[1]
			} else if m := tsMeth.FindStringSubmatch(l); m != nil && !tsNotMethods[m[1]] {
				name = m[1]
			}
			if name == "" {
				continue
			}
			if end, ok := braceEnd(lines, i); ok {
				out = append(out, span{name, i, end})
			} else {
				out = append(out, span{name, i, i + 1}) // expression-bodied arrow
			}
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].start < out[b].start })
	return out
}

func leading(s string) int { return len(s) - len(strings.TrimLeft(s, " \t")) }

func trimBlank(lines []string, start, end int) int {
	for end > start+1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return end
}

// braceEnd finds the line after the brace that closes the first '{' at or
// after line i; a ';' before any '{' means a declaration without a body.
func braceEnd(lines []string, i int) (int, bool) {
	depth := 0
	opened := false
	for j := i; j < len(lines) && j < i+5000; j++ {
		for _, c := range lines[j] {
			switch c {
			case '{':
				depth++
				opened = true
			case '}':
				depth--
				if opened && depth == 0 {
					return j + 1, true
				}
			case ';':
				if !opened {
					return 0, false
				}
			}
		}
		if !opened && j > i+3 {
			return 0, false
		}
	}
	return 0, false
}

// strip blanks out comments and string literals, keeping every newline so
// line numbers survive. It is a lexer for counting, not for compiling.
func strip(language, src string) string {
	b := []byte(src)
	out := make([]byte, len(b))
	copy(out, b)
	blank := func(from, to int) {
		for k := from; k < to && k < len(out); k++ {
			if out[k] != '\n' {
				out[k] = ' '
			}
		}
	}
	hash := language == "python" || language == "ruby"
	i := 0
	for i < len(b) {
		c := b[i]
		switch {
		case hash && c == '#':
			j := i
			for j < len(b) && b[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case !hash && c == '/' && i+1 < len(b) && b[i+1] == '/':
			j := i
			for j < len(b) && b[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j
		case !hash && c == '/' && i+1 < len(b) && b[i+1] == '*':
			j := strings.Index(src[i+2:], "*/")
			end := len(b)
			if j >= 0 {
				end = i + 2 + j + 2
			}
			blank(i, end)
			i = end
		case language == "python" && (strings.HasPrefix(src[i:], `"""`) || strings.HasPrefix(src[i:], `'''`)):
			q := src[i : i+3]
			j := strings.Index(src[i+3:], q)
			end := len(b)
			if j >= 0 {
				end = i + 3 + j + 3
			}
			blank(i+3, end-3)
			i = end
		case language == "rust" && c == 'r' && i+1 < len(b) && (b[i+1] == '"' || b[i+1] == '#') && (i == 0 || !isWord(b[i-1])):
			j := i + 1
			hashes := 0
			for j < len(b) && b[j] == '#' {
				hashes++
				j++
			}
			if j >= len(b) || b[j] != '"' {
				i++
				continue
			}
			closer := "\"" + strings.Repeat("#", hashes)
			k := strings.Index(src[j+1:], closer)
			end := len(b)
			if k >= 0 {
				end = j + 1 + k + len(closer)
			}
			blank(j+1, end-len(closer))
			i = end
		case c == '"' || c == '`' || (c == '\'' && language != "rust"):
			end := closeQuote(b, i, c)
			blank(i+1, end-1)
			i = end
		case c == '\'' && language == "rust":
			// A char literal ('a', '\n', '\u{1F600}'), not a lifetime ('a).
			if m := rustChar.Find(b[i:]); m != nil {
				blank(i+1, i+len(m)-1)
				i += len(m)
			} else {
				i++
			}
		default:
			i++
		}
	}
	return string(out)
}

var rustChar = regexp.MustCompile(`^'(?:\\u\{[0-9a-fA-F]+\}|\\.|[^\\'\n])'`)

func isWord(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func closeQuote(b []byte, i int, q byte) int {
	for j := i + 1; j < len(b); j++ {
		switch b[j] {
		case '\\':
			j++ // skip the escaped character
		case q:
			return j + 1
		case '\n':
			if q != '`' {
				return j // unterminated on this line: stop here
			}
		}
	}
	return len(b)
}

// extractGo parses Go exactly: functions and methods, with decisions counted
// from the syntax tree.
func extractGo(file, src string) ([]*Func, bool) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	var out []*Func
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		start := fset.Position(fd.Pos()).Line
		end := fset.Position(fd.End()).Line
		fn := &Func{Name: fd.Name.Name, File: file, Line: start, Lines: end - start + 1, body: src[fset.Position(fd.Body.Pos()).Offset:fset.Position(fd.Body.End()).Offset]}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
				fn.Decisions++
			case *ast.CaseClause:
				if n.List != nil { // default is not a decision of its own
					fn.Decisions++
				}
			case *ast.CommClause:
				if n.Comm != nil {
					fn.Decisions++
				}
			case *ast.BinaryExpr:
				if n.Op == token.LAND || n.Op == token.LOR {
					fn.Decisions++
				}
			case *ast.FuncLit:
				// Counted with the enclosing function: a closure's decisions
				// are the function's.
			}
			return true
		})
		out = append(out, fn)
	}
	return out, true
}
