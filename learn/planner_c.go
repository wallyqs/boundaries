package learn

import (
	"bytes"
	"fmt"
	"path"
	"strings"
	"text/scanner"
)

func cSource(name string) bool {
	return path.Ext(name) == ".c" || path.Ext(name) == ".h"
}

// Keep C definitions separate from Go's probe capabilities. These locations
// support inspection. Only a registered probe describes the callable API.
func (s *sourceIndex) declarations(name string) []sourceDeclaration {
	if cSource(name) {
		return s.cDecls[name]
	}
	return s.goDecls[name]
}

type cCall struct {
	name string
	line int
}
type cDecision struct {
	line int
	kind string
}

// Index ordinary top-level definitions without preprocessing the checkout or
// executing its build. Require a return type, a name, balanced parameters and
// a body. Ignore prototypes, initializers, comments, literals and directives.
// Conditional compilation can make a body ambiguous. In that case a missing
// or stale inventory location is reported instead of guessing from a call.
func cDeclarations(data []byte) []sourceDeclaration {
	var sc scanner.Scanner
	sc.Init(bytes.NewReader(data))
	sc.Mode = scanner.ScanIdents | scanner.ScanStrings | scanner.ScanChars | scanner.ScanComments | scanner.SkipComments
	sc.Error = func(*scanner.Scanner, string) {} // C escapes differ from Go's.
	var result []sourceDeclaration
	var name string
	var nameLine, words, parens, depth, directive int
	var ignore, local bool
	var call cCall
	var previous rune
	var fn sourceDeclaration
	for tok := sc.Scan(); tok != scanner.EOF; tok = sc.Scan() {
		if sc.Line <= directive {
			continue
		}
		if tok == '#' {
			directive = sc.Line
			for rest := data[sc.Offset:]; ; {
				i := bytes.IndexByte(rest, '\n')
				if i < 0 || !bytes.HasSuffix(bytes.TrimSuffix(rest[:i], []byte("\r")), []byte("\\")) {
					break
				}
				directive++
				rest = rest[i+1:]
			}
			continue
		}
		if depth > 0 {
			if fn.Symbol != "" {
				if tok == '(' && call.name != "" {
					fn.calls = append(fn.calls, call)
				}
				call = cCall{}
				if tok == scanner.Ident && previous != '.' && previous != '>' {
					switch word := sc.TokenText(); word {
					case "if", "for", "while", "switch", "return", "sizeof":
					default:
						call = cCall{word, sc.Line}
					}
				}
				previous = tok
			}
			switch tok {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 && fn.Symbol != "" {
					fn.End = sc.Line
					result = append(result, fn)
					fn = sourceDeclaration{}
					call, previous = cCall{}, 0
				}
			case scanner.Ident:
				if fn.Symbol != "" {
					var kind string
					switch sc.TokenText() {
					case "if", "switch":
						kind = "branch"
					case "case", "default":
						kind = "choice"
					case "for", "while":
						kind = "iteration"
					}
					if kind != "" && (len(fn.decisions) == 0 || fn.decisions[len(fn.decisions)-1].line != sc.Line) {
						fn.decisions = append(fn.decisions, cDecision{sc.Line, kind})
					}
				}
			}
			continue
		}
		switch tok {
		case ';', '}', '{':
			if tok == '{' {
				depth = 1
			}
			if tok != '{' || ignore || parens != 0 {
				fn = sourceDeclaration{}
			}
			name, words, parens, ignore, local = "", 0, 0, false, false
		case '(':
			if parens == 0 {
				if words < 2 || name == "" || fn.Symbol != "" {
					ignore = true
				}
				fn = sourceDeclaration{Symbol: name, Line: nameLine, Arity: -1, fileLocal: local}
			}
			parens++
		case ')':
			parens--
		default:
			if parens != 0 {
				continue
			}
			if fn.Symbol != "" {
				ignore = true
			} else if tok == scanner.Ident {
				name, nameLine = sc.TokenText(), sc.Line
				local = local || name == "static"
				words++
			} else if tok != '*' {
				ignore = true
			}
		}
	}
	return result
}

// Keep the same physical definition the plan resolved, including the end
// of a long function. A fixed window around its name can miss the return
// path and show neighboring functions in place of the helpers it calls.
const cExcerptLimit = 18 << 10

func cExcerpt(source string, data []byte, line int, symbol string) string {
	decls := cDeclarations(data)
	var root *sourceDeclaration
	byName := map[string]*sourceDeclaration{}
	for i := range decls {
		d := &decls[i]
		if d.Symbol == symbol && d.Line == line {
			root = d
		}
		if _, seen := byName[d.Symbol]; seen {
			byName[d.Symbol] = nil // conditional or duplicated definition
		} else {
			byName[d.Symbol] = d
		}
	}
	if root == nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	excerpt := func(d *sourceDeclaration) string {
		return fmt.Sprintf("// %s:%d-%d\n%s", source, d.Line, d.End, strings.Join(lines[d.Line-1:d.End], "\n"))
	}
	body := excerpt(root)
	if len(body) > cExcerptLimit {
		const gap = "\n// ... middle of function omitted ...\n"
		first := clipTraceText(body, (cExcerptLimit-len(gap))*2/3)
		last := body[len(body)-(cExcerptLimit-len(gap)-len(first)):]
		if i := strings.IndexByte(last, '\n'); i >= 0 {
			last = last[i+1:]
		}
		return first + gap + last
	}
	var out strings.Builder
	out.WriteString(body)
	delete(byName, symbol)
	for _, call := range root.calls {
		if helper := byName[call.name]; helper != nil {
			delete(byName, call.name)
			text := excerpt(helper)
			if out.Len()+2+len(text) <= cExcerptLimit {
				out.WriteString("\n\n")
				out.WriteString(text)
			}
		}
	}
	return out.String()
}
