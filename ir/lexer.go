package ir

import (
	"fmt"
	"strconv"
	"strings"
)

type tokKind int

const (
	tokEOF     tokKind = iota
	tokIdent           // module, func, core.add, nan, inf, true, false
	tokSymbol          // @name
	tokBinding         // %name
	tokString          // "..."
	tokInt             // 42, -7
	tokFloat           // 1.5, -2.0, 1e9
	tokPunct           // { } ( ) , : := = -> < >
	tokComment         // // ...
)

type token struct {
	kind tokKind
	text string // for strings: the decoded value; for comments: the text after //
	pos  Pos
	// newlineBefore reports a line break between the previous token and this
	// one, which is how trailing comments are told from leading ones.
	newlineBefore bool
}

func (t token) String() string {
	switch t.kind {
	case tokEOF:
		return "end of file"
	case tokString:
		return strconv.Quote(t.text)
	case tokComment:
		return "comment"
	}
	return t.text
}

// Error is a parse or check diagnostic with a position and the offending
// line, so an author (or an agent in a repair loop) can go straight to it.
type Error struct {
	Pos  Pos
	Msg  string
	Line string
}

func (e *Error) Error() string {
	if e.Line == "" {
		return fmt.Sprintf("%s: %s", e.Pos, e.Msg)
	}
	return fmt.Sprintf("%s: %s\n    %s", e.Pos, e.Msg, strings.TrimSpace(e.Line))
}

type lexer struct {
	file  string
	src   string
	lines []string
	i     int
	line  int
	col   int
	toks  []token
}

func (l *lexer) errorf(line, col int, format string, args ...any) *Error {
	return &Error{Pos: Pos{l.file, line, col}, Msg: fmt.Sprintf(format, args...), Line: l.lineText(line)}
}

func (l *lexer) lineText(line int) string {
	if line >= 1 && line <= len(l.lines) {
		return l.lines[line-1]
	}
	return ""
}

func lex(file, src string) ([]token, []string, error) {
	l := &lexer{file: file, src: src, line: 1, col: 1, lines: strings.Split(src, "\n")}
	sawNewline := false
	for l.i < len(l.src) {
		c := l.src[l.i]
		switch {
		case c == '\n':
			l.i++
			l.line++
			l.col = 1
			sawNewline = true
			continue
		case c == ' ' || c == '\t' || c == '\r':
			l.i++
			l.col++
			continue
		}
		startLine, startCol := l.line, l.col
		push := func(k tokKind, text string) {
			l.toks = append(l.toks, token{kind: k, text: text, pos: Pos{l.file, startLine, startCol}, newlineBefore: sawNewline})
			sawNewline = false
		}
		switch {
		case c == '/' && l.i+1 < len(l.src) && l.src[l.i+1] == '/':
			j := l.i
			for j < len(l.src) && l.src[j] != '\n' {
				j++
			}
			push(tokComment, strings.TrimRight(l.src[l.i+2:j], " \t\r"))
			l.col += j - l.i
			l.i = j
		case c == '"':
			text, n, err := decodeString(l.src[l.i:])
			if err != nil {
				return nil, nil, l.errorf(startLine, startCol, "%v", err)
			}
			push(tokString, text)
			l.col += n
			l.i += n
		case c == ':' && l.i+1 < len(l.src) && l.src[l.i+1] == '=':
			push(tokPunct, ":=")
			l.i += 2
			l.col += 2
		case c == '-' && l.i+1 < len(l.src) && l.src[l.i+1] == '>':
			push(tokPunct, "->")
			l.i += 2
			l.col += 2
		case strings.IndexByte("{}(),:=<>", c) >= 0:
			push(tokPunct, string(c))
			l.i++
			l.col++
		case c == '@' || c == '%':
			j := l.i + 1
			for j < len(l.src) && isIdentByte(l.src[j]) {
				j++
			}
			if j == l.i+1 {
				return nil, nil, l.errorf(startLine, startCol, "expected a name after %q", string(c))
			}
			k := tokSymbol
			if c == '%' {
				k = tokBinding
			}
			push(k, l.src[l.i+1:j])
			l.col += j - l.i
			l.i = j
		case c == '-' || c >= '0' && c <= '9':
			j := l.i
			if c == '-' {
				j++
				if j < len(l.src) && strings.HasPrefix(l.src[j:], "inf") && (j+3 >= len(l.src) || !isIdentByte(l.src[j+3])) {
					push(tokFloat, "-inf")
					l.i = j + 3
					l.col += 4
					continue
				}
				if j >= len(l.src) || l.src[j] < '0' || l.src[j] > '9' {
					return nil, nil, l.errorf(startLine, startCol, "expected digits after '-'")
				}
			}
			isFloat := false
			for j < len(l.src) && (l.src[j] >= '0' && l.src[j] <= '9') {
				j++
			}
			if j < len(l.src) && l.src[j] == '.' && j+1 < len(l.src) && l.src[j+1] >= '0' && l.src[j+1] <= '9' {
				isFloat = true
				j++
				for j < len(l.src) && (l.src[j] >= '0' && l.src[j] <= '9') {
					j++
				}
			}
			if j < len(l.src) && (l.src[j] == 'e' || l.src[j] == 'E') {
				k := j + 1
				if k < len(l.src) && (l.src[k] == '+' || l.src[k] == '-') {
					k++
				}
				if k < len(l.src) && l.src[k] >= '0' && l.src[k] <= '9' {
					isFloat = true
					for k < len(l.src) && (l.src[k] >= '0' && l.src[k] <= '9') {
						k++
					}
					j = k
				}
			}
			if j < len(l.src) && isIdentByte(l.src[j]) {
				return nil, nil, l.errorf(startLine, startCol, "malformed number %q", l.src[l.i:j+1])
			}
			if isFloat {
				push(tokFloat, l.src[l.i:j])
			} else {
				push(tokInt, l.src[l.i:j])
			}
			l.col += j - l.i
			l.i = j
		case isIdentStart(c):
			j := l.i
			for j < len(l.src) && (isIdentByte(l.src[j]) || l.src[j] == '.') {
				j++
			}
			push(tokIdent, l.src[l.i:j])
			l.col += j - l.i
			l.i = j
		default:
			return nil, nil, l.errorf(startLine, startCol, "unexpected character %q", string(c))
		}
	}
	l.toks = append(l.toks, token{kind: tokEOF, pos: Pos{l.file, l.line, l.col}, newlineBefore: true})
	return l.toks, l.lines, nil
}

func isIdentStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isIdentByte(c byte) bool {
	return isIdentStart(c) || c >= '0' && c <= '9'
}

// decodeString decodes a double-quoted literal starting at src[0] and returns
// the value and the number of source bytes consumed. Escapes are the JSON
// ones plus \xNN for a raw byte (meaningful in bytes literals) and \0.
func decodeString(src string) (string, int, error) {
	var sb strings.Builder
	i := 1
	for i < len(src) {
		c := src[i]
		switch c {
		case '"':
			return sb.String(), i + 1, nil
		case '\n':
			return "", 0, fmt.Errorf("unterminated string literal")
		case '\\':
			if i+1 >= len(src) {
				return "", 0, fmt.Errorf("unterminated escape")
			}
			i++
			switch src[i] {
			case 'n':
				sb.WriteByte('\n')
			case 'r':
				sb.WriteByte('\r')
			case 't':
				sb.WriteByte('\t')
			case '0':
				sb.WriteByte(0)
			case '\\':
				sb.WriteByte('\\')
			case '"':
				sb.WriteByte('"')
			case 'x':
				if i+2 >= len(src) {
					return "", 0, fmt.Errorf("truncated \\x escape")
				}
				v, err := strconv.ParseUint(src[i+1:i+3], 16, 8)
				if err != nil {
					return "", 0, fmt.Errorf("bad \\x escape %q", src[i-1:i+3])
				}
				sb.WriteByte(byte(v))
				i += 2
			case 'u':
				if i+4 >= len(src) {
					return "", 0, fmt.Errorf("truncated \\u escape")
				}
				v, err := strconv.ParseUint(src[i+1:i+5], 16, 32)
				if err != nil {
					return "", 0, fmt.Errorf("bad \\u escape %q", src[i-1:i+5])
				}
				i += 4
				r := rune(v)
				if r >= 0xD800 && r <= 0xDBFF && i+6 < len(src) && src[i+1] == '\\' && src[i+2] == 'u' {
					lo, err := strconv.ParseUint(src[i+3:i+7], 16, 32)
					if err == nil && lo >= 0xDC00 && lo <= 0xDFFF {
						r = 0x10000 + (r-0xD800)<<10 + (rune(lo) - 0xDC00)
						i += 6
					}
				}
				sb.WriteRune(r)
			default:
				return "", 0, fmt.Errorf("unknown escape \\%c", src[i])
			}
			i++
		default:
			sb.WriteByte(c)
			i++
		}
	}
	return "", 0, fmt.Errorf("unterminated string literal")
}

// quoteString renders a literal the way the formatter and the backends spell
// it: printable characters as they are, control characters, the quote, the
// backslash and non-UTF-8 bytes escaped. The result decodes to the same bytes.
func quoteString(s string) string {
	var sb strings.Builder
	sb.WriteByte('"')
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '"':
			sb.WriteString(`\"`)
			i++
		case c == '\\':
			sb.WriteString(`\\`)
			i++
		case c == '\n':
			sb.WriteString(`\n`)
			i++
		case c == '\r':
			sb.WriteString(`\r`)
			i++
		case c == '\t':
			sb.WriteString(`\t`)
			i++
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&sb, `\x%02x`, c)
			i++
		case c < 0x80:
			sb.WriteByte(c)
			i++
		default:
			r, n := decodeRune(s[i:])
			if r < 0 {
				fmt.Fprintf(&sb, `\x%02x`, c)
				i++
				continue
			}
			sb.WriteString(s[i : i+n])
			i += n
		}
	}
	sb.WriteByte('"')
	return sb.String()
}

// decodeRune returns the rune at the start of s and its width, or -1 when the
// bytes are not valid UTF-8.
func decodeRune(s string) (rune, int) {
	for _, r := range s {
		if r == 0xFFFD {
			// Could be a literal U+FFFD or an invalid sequence; check the bytes.
			if strings.HasPrefix(s, "\xef\xbf\xbd") {
				return r, 3
			}
			return -1, 0
		}
		return r, len(string(r))
	}
	return -1, 0
}
