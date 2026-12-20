package contract

import (
	"regexp"
	"strings"
)

var repeatedUnderscores = regexp.MustCompile(`_+`)

// FuncNameFor maps an oracle symbol ID to the IR function name: snake_case,
// with receiver dots folded in (Conn.Publish -> conn_publish).
func FuncNameFor(symbol string) string {
	var sb strings.Builder
	prev := ' '
	for i, r := range symbol {
		switch {
		case r == '.' || r == '/' || r == '-':
			sb.WriteByte('_')
		case r >= 'A' && r <= 'Z':
			if i > 0 && prev != '_' && prev != '.' && !(prev >= 'A' && prev <= 'Z') {
				sb.WriteByte('_')
			}
			sb.WriteRune(r + 32)
		default:
			sb.WriteRune(r)
		}
		prev = r
	}
	out := strings.Trim(sb.String(), "_")
	out = regexp.MustCompile(`_+`).ReplaceAllString(out, "_")
	return out
}
