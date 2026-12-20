// Generic checked JSON/integer conversions for typed v2 Core. No field policy.
package lm

import (
	"bytes"
	"crypto"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

func lmJSONBoxInteger(value *big.Int) any { return json.Number(value.String()) }

func lmJSONInteger(value any) lmResult[*big.Int] {
	parsed := lmJSONNumber(value)
	if parsed.Failure != nil {
		return lmResultError[*big.Int](*parsed.Failure)
	}
	if !parsed.Value.IsInt() {
		return lmResultError[*big.Int](lmError{"TypeError", "expected integral number"})
	}
	return lmResult[*big.Int]{Value: new(big.Int).Set(parsed.Value.Num())}
}

func lmJSONNumber(value any) lmResult[*big.Rat] {
	fail := func(kind, message string) lmResult[*big.Rat] { return lmResultError[*big.Rat](lmError{kind, message}) }
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[*big.Rat](*decoded.Failure)
	}
	value = decoded.Value
	var spelling string
	switch v := value.(type) {
	case json.Number:
		spelling = string(v)
	case int:
		spelling = strconv.Itoa(v)
	case int64:
		spelling = strconv.FormatInt(v, 10)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fail("ValueError", "expected finite number")
		}
		spelling = strconv.FormatFloat(v, 'g', -1, 64)
	default:
		return fail("TypeError", "expected number")
	}
	number, ok := new(big.Rat).SetString(spelling)
	if !ok {
		return fail("ValueError", "invalid number")
	}
	return lmResult[*big.Rat]{Value: number}
}

func lmJSONNumberEqual(left, right any) lmResult[bool] {
	a := lmJSONNumber(left)
	if a.Failure != nil {
		return lmResultError[bool](*a.Failure)
	}
	b := lmJSONNumber(right)
	if b.Failure != nil {
		return lmResultError[bool](*b.Failure)
	}
	return lmResult[bool]{Value: a.Value.Cmp(b.Value) == 0}
}
func lmJSONF64(value any) lmResult[float64] {
	number := lmJSONNumber(value)
	if number.Failure != nil {
		return lmResultError[float64](*number.Failure)
	}
	result, _ := number.Value.Float64()
	if math.IsInf(result, 0) {
		return lmResultError[float64](lmError{"ValueError", "number exceeds finite float range"})
	}
	return lmResult[float64]{Value: result}
}
func lmF64Result(value float64) lmResult[float64] {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return lmResultError[float64](lmError{"ValueError", "arithmetic result must be finite"})
	}
	return lmResult[float64]{Value: value}
}
func lmJSONBoxF64(value float64) any {
	return json.Number(lmJSONFloatSpelling(value))
}

// Projection preserves raw children: opaque payloads are never decoded just to
// normalize their containing record.
func lmJSONObject(value any) lmResult[map[string]any] {
	if object, ok := value.(*lmIEEEObject); ok && object != nil {
		return lmResult[map[string]any]{Value: object.values}
	}
	if raw, ok := value.(json.RawMessage); ok {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil || fields == nil {
			return lmResultError[map[string]any](lmError{"TypeError", "expected object"})
		}
		out := map[string]any{}
		for k, v := range fields {
			out[k] = v
		}
		return lmResult[map[string]any]{Value: out}
	}
	if object, ok := value.(map[string]any); ok && object != nil {
		return lmResult[map[string]any]{Value: object}
	}
	return lmResultError[map[string]any](lmError{"TypeError", "expected object"})
}
func lmJSONMaterialize(value any) lmResult[any] {
	if raw, ok := value.(json.RawMessage); ok {
		if raw == nil {
			return lmResult[any]{}
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.UseNumber()
		var parsed, extra any
		if decoder.Decode(&parsed) != nil || decoder.Decode(&extra) != io.EOF {
			return lmResultError[any](lmError{"ValueError", "invalid JSON"})
		}
		return lmResult[any]{Value: parsed}
	}
	return lmResult[any]{Value: value}
}
func lmJSONString(value any) lmResult[string] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[string](*decoded.Failure)
	}
	if text, ok := decoded.Value.(string); ok {
		return lmResult[string]{Value: text}
	}
	return lmResultError[string](lmError{"TypeError", "expected string"})
}
func lmJSONBoolean(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	if flag, ok := decoded.Value.(bool); ok {
		return lmResult[bool]{Value: flag}
	}
	return lmResultError[bool](lmError{"TypeError", "expected boolean"})
}
func lmJSONArray(value any) lmResult[[]any] {
	if raw, ok := value.(json.RawMessage); ok {
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil || items == nil {
			return lmResultError[[]any](lmError{"TypeError", "expected array"})
		}
		out := make([]any, len(items))
		for i, v := range items {
			out[i] = v
		}
		return lmResult[[]any]{Value: out}
	}
	if items, ok := value.([]any); ok {
		return lmResult[[]any]{Value: items}
	}
	// Transitional native callers use pointer-to-slice arrays. This is a storage
	// adaptation, not an alternative policy implementation.
	if items, ok := value.(*[]any); ok && items != nil {
		return lmResult[[]any]{Value: *items}
	}
	return lmResultError[[]any](lmError{"TypeError", "expected array"})
}
func lmJSONArrayOrString(value any) lmResult[[]any] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[[]any](*decoded.Failure)
	}
	if text, ok := decoded.Value.(string); ok {
		return lmResult[[]any]{Value: []any{text}}
	}
	return lmJSONArray(value)
}
func lmJSONIsNull(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	return lmResult[bool]{Value: decoded.Value == nil}
}
func lmJSONIsFalse(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	flag, ok := decoded.Value.(bool)
	return lmResult[bool]{Value: ok && !flag}
}
func lmJSONIsString(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	_, ok := decoded.Value.(string)
	return lmResult[bool]{Value: ok}
}
func lmJSONIsObject(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	if object, ok := decoded.Value.(*lmIEEEObject); ok {
		return lmResult[bool]{Value: object != nil}
	}
	object, ok := decoded.Value.(map[string]any)
	return lmResult[bool]{Value: ok && object != nil}
}
func lmJSONEmpty(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	empty := false
	switch v := decoded.Value.(type) {
	case nil:
		empty = true
	case string:
		empty = v == ""
	case []any:
		empty = len(v) == 0
	case *[]any:
		empty = v != nil && len(*v) == 0
	case map[string]any:
		empty = len(v) == 0
	case *lmIEEEObject:
		empty = v == nil || len(v.values) == 0
	}
	return lmResult[bool]{Value: empty}
}
func lmJSONTruthy(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	truthy := true
	switch v := decoded.Value.(type) {
	case nil:
		truthy = false
	case bool:
		truthy = v
	case string:
		truthy = v != ""
	case []any:
		truthy = len(v) > 0
	case *[]any:
		truthy = v != nil && len(*v) > 0
	case map[string]any:
		truthy = len(v) > 0
	case *lmIEEEObject:
		truthy = v != nil && len(v.values) > 0
	case int:
		truthy = v != 0
	case int64:
		truthy = v != 0
	case float64:
		truthy = v != 0
	case json.Number:
		number, ok := new(big.Rat).SetString(string(v))
		if !ok {
			return lmResultError[bool](lmError{"ValueError", "invalid number"})
		}
		truthy = number.Sign() != 0
	}
	return lmResult[bool]{Value: truthy}
}
func lmObjectCopy(value map[string]any) map[string]any {
	out := make(map[string]any, len(value))
	for k, v := range value {
		out[k] = v
	}
	return out
}
func lmObjectRemove(value map[string]any, key string) map[string]any {
	out := lmObjectCopy(value)
	delete(out, key)
	return out
}

// Map-backed objects have no member order; sort so encoding and key folds are deterministic.
func lmObjectKeys(value map[string]any) []string {
	out := make([]string, 0, len(value))
	for k := range value {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func lmJSONKeys(value any) lmResult[[]string] {
	if object, ok := value.(*lmIEEEObject); ok && object != nil {
		return lmResult[[]string]{Value: append([]string{}, object.keys...)}
	}
	object := lmJSONObject(value)
	if object.Failure != nil {
		return lmResultError[[]string](*object.Failure)
	}
	if raw, ok := value.(json.RawMessage); ok {
		// Object projection above verifies the complete JSON first. Decode only keys
		// here, in wire order, without normalizing the opaque member values.
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.Token()
		keys := []string{}
		for decoder.More() {
			key, _ := decoder.Token()
			var item json.RawMessage
			decoder.Decode(&item)
			keys = append(keys, key.(string))
		}
		return lmResult[[]string]{Value: keys}
	}
	return lmResult[[]string]{Value: lmObjectKeys(object.Value)}
}
func lmStringChars(value string) []string {
	out := []string{}
	for _, r := range value {
		out = append(out, string(r))
	}
	return out
}

// lmStringSplitLines matches Python str.splitlines(): every line boundary
// (\n, \r, \r\n, \v, \f, \x1c-\x1e, \x85, \u2028, \u2029), no trailing empty line.
func lmStringSplitLines(value string) []string {
	out := []string{}
	runes := []rune(value)
	start := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch r {
		case '\n', '\v', '\f', '\x1c', '\x1d', '\x1e', '\u0085', '\u2028', '\u2029', '\r':
			out = append(out, string(runes[start:i]))
			if r == '\r' && i+1 < len(runes) && runes[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(runes) {
		out = append(out, string(runes[start:]))
	}
	return out
}
func lmStringWithoutWhitespace(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) {
			return -1
		}
		return r
	}, value)
}

func lmPathNormalize(s string) string {
	return lmPathNormalizeFlavor(s, runtime.GOOS == "windows")
}

// Native path representation only: lexical, no filesystem access, and no
// parent resolution. The explicit flavor lets both host grammars be tested.
func lmPathNormalizeFlavor(s string, windows bool) string {
	if windows {
		s = strings.ReplaceAll(s, "\\", "/")
		drive, root, tail := "", "", s
		switch {
		case strings.HasPrefix(s, "//"):
			start := 2
			if len(s) >= 8 && strings.EqualFold(s[:8], "//?/UNC/") {
				start = 8
			}
			first := strings.Index(s[start:], "/")
			second := -1
			if first >= 0 {
				first += start
				if i := strings.Index(s[first+1:], "/"); i >= 0 {
					second = first + 1 + i
				}
			}
			if second >= 0 {
				drive, root, tail = s[:second], "/", s[second+1:]
			} else {
				drive, tail = s, ""
				components := strings.Split(drive, "/")
				if !strings.HasSuffix(drive, "/") && ((len(components) == 4 && components[2] != "" && components[2] != "?" && components[2] != ".") || len(components) == 6) {
					root = "/"
				}
			}
		case strings.HasPrefix(s, "/"):
			root, tail = "/", s[1:]
		default:
			runes := []rune(s)
			if len(runes) >= 2 && runes[1] == ':' {
				drive, tail = string(runes[:2]), string(runes[2:])
				if strings.HasPrefix(tail, "/") {
					root, tail = "/", tail[1:]
				}
			}
		}
		parts := []string{}
		for _, part := range strings.Split(tail, "/") {
			if part != "" && part != "." {
				parts = append(parts, part)
			}
		}
		// A relative first component resembling a drive must stay relative.
		if drive == "" && root == "" && len(parts) > 0 {
			first := []rune(parts[0])
			if len(first) >= 2 && first[1] == ':' {
				parts = append([]string{"."}, parts...)
			}
		}
		result := drive + root + strings.Join(parts, "/")
		if result == "" {
			return "."
		}
		return result
	}
	prefix := ""
	if strings.HasPrefix(s, "/") {
		prefix = "/"
	}
	if strings.HasPrefix(s, "//") && !strings.HasPrefix(s, "///") {
		prefix = "//"
	}
	parts := []string{}
	for _, p := range strings.Split(s, "/") {
		if p != "" && p != "." {
			parts = append(parts, p)
		}
	}
	result := prefix + strings.Join(parts, "/")
	if result == "" {
		return "."
	}
	return result
}

func lmQuoteValue(s string) string {
	quote := "'"
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = "\""
	}
	var out strings.Builder
	out.WriteString(quote)
	for _, r := range s {
		switch r {
		case '\\':
			out.WriteString("\\\\")
		case '\n':
			out.WriteString("\\n")
		case '\r':
			out.WriteString("\\r")
		case '\t':
			out.WriteString("\\t")
		default:
			if string(r) == quote {
				out.WriteString("\\" + quote)
			} else if !unicode.IsPrint(r) || (unicode.IsSpace(r) && r != ' ') {
				if r < 256 {
					fmt.Fprintf(&out, "\\x%02x", r)
				} else if r < 65536 {
					fmt.Fprintf(&out, "\\u%04x", r)
				} else {
					fmt.Fprintf(&out, "\\U%08x", r)
				}
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteString(quote)
	return out.String()
}

func lmI64Remainder(a, b int64) lmResult[int64] {
	if b == 0 {
		return lmResultError[int64](lmError{"ValueError", "remainder divisor must be nonzero"})
	}
	return lmResult[int64]{Value: a % b}
}
func lmJSONIsArray(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	switch decoded.Value.(type) {
	case []any, *[]any:
		return lmResult[bool]{Value: true}
	}
	return lmResult[bool]{}
}
func lmJSONIsNumber(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	switch decoded.Value.(type) {
	case int, int64, float64, json.Number:
		return lmResult[bool]{Value: true}
	}
	return lmResult[bool]{}
}
func lmJSONIsInteger(value any) lmResult[bool] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[bool](*decoded.Failure)
	}
	switch v := decoded.Value.(type) {
	case int, int64:
		return lmResult[bool]{Value: true}
	case json.Number:
		return lmResult[bool]{Value: !strings.ContainsAny(string(v), ".eE")}
	}
	return lmResult[bool]{}
}

// Generic legacy value spelling, distinct from JSON serialization. This is a
// pure conversion; selection of fields and text-part construction remain IR.
func lmJSONText(value any) lmResult[string] { return lmValueText(value, false) }
func lmValueText(value any, nested bool) lmResult[string] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[string](*decoded.Failure)
	}
	ok := func(value string) lmResult[string] { return lmResult[string]{Value: value} }
	switch x := decoded.Value.(type) {
	case nil:
		return ok("None")
	case bool:
		if x {
			return ok("True")
		}
		return ok("False")
	case string:
		if nested {
			return ok(lmQuoteValue(x))
		}
		return ok(x)
	case json.Number:
		if !strings.ContainsAny(string(x), ".eE") {
			return ok(string(x))
		}
		f, _ := strconv.ParseFloat(string(x), 64)
		format := byte('g')
		if math.Abs(f) >= 1e-4 && math.Abs(f) < 1e16 || f == 0 {
			format = 'f'
		}
		spelling := strconv.FormatFloat(f, format, -1, 64)
		if !strings.ContainsAny(spelling, ".eE") {
			spelling += ".0"
		}
		return ok(spelling)
	case []any, *[]any:
		array := lmJSONArray(value)
		if array.Failure != nil {
			return lmResultError[string](*array.Failure)
		}
		parts := []string{}
		for _, item := range array.Value {
			text := lmValueText(item, true)
			if text.Failure != nil {
				return text
			}
			parts = append(parts, text.Value)
		}
		return ok("[" + strings.Join(parts, ", ") + "]")
	case map[string]any:
		if x == nil {
			return ok("{}")
		}
		object := lmJSONObject(value)
		if object.Failure != nil {
			return lmResultError[string](*object.Failure)
		}
		keys := lmJSONKeys(value)
		if keys.Failure != nil {
			return lmResultError[string](*keys.Failure)
		}
		parts := []string{}
		for _, key := range keys.Value {
			text := lmValueText(object.Value[key], true)
			if text.Failure != nil {
				return text
			}
			parts = append(parts, lmQuoteValue(key)+": "+text.Value)
		}
		return ok("{" + strings.Join(parts, ", ") + "}")
	default:
		return ok(fmt.Sprint(x))
	}
}

// Pure string conversions. No filesystem, clock or host timezone is consulted.
func lmBase64Normalize(s string) lmResult[string] {
	fail := func(kind, message string) lmResult[string] { return lmResultError[string](lmError{kind, message}) }
	var data strings.Builder
	padding := 0
	for _, r := range s {
		if r >= 128 {
			return fail("ValueError", "base64 input must be ASCII")
		}
		if strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", r) {
			data.WriteRune(r)
			padding = 0
		} else if r == '=' {
			padding++
		}
	}
	n := data.Len() % 4
	if n == 1 || (n != 0 && padding < 4-n) {
		return fail("Error", "invalid base64 padding")
	}
	decoded, err := base64.RawStdEncoding.DecodeString(data.String())
	if err != nil {
		return fail("Error", "invalid base64")
	}
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(decoded)}
}
func lmTimestampUTC(s string) lmResult[string] {
	fail := func(message string) lmResult[string] { return lmResultError[string](lmError{"ValueError", message}) }
	s = strings.TrimSpace(s)
	pattern := regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})(?:[Tt ]([0-9]{2}:[0-9]{2}(?::[0-9]{2}(?:[.,][0-9]+)?)?)([Zz]|[+-][0-9]{2}:[0-9]{2})?)?$`)
	parts := pattern.FindStringSubmatch(s)
	if parts == nil {
		return fail("invalid ISO timestamp")
	}
	clock := parts[2]
	if clock == "" {
		clock = "00:00:00"
	}
	if len(clock) == 5 {
		clock += ":00"
	}
	clock = strings.ReplaceAll(clock, ",", ".")
	nextDay := false
	if strings.HasPrefix(clock, "24:") {
		if !regexp.MustCompile(`^24:00:00(?:\.0+)?$`).MatchString(clock) {
			return fail("invalid midnight timestamp")
		}
		clock = "00" + clock[2:]
		nextDay = true
	}
	zone := parts[3]
	if zone == "" || zone == "z" {
		zone = "Z"
	}
	if zone != "Z" {
		h, _ := strconv.Atoi(zone[1:3])
		m, _ := strconv.Atoi(zone[4:])
		if h >= 24 || m >= 60 {
			return fail("invalid timestamp offset")
		}
	}
	stamp, err := time.Parse(time.RFC3339Nano, parts[1]+"T"+clock+zone)
	if err != nil || stamp.Year() <= 0 {
		return fail("invalid ISO timestamp")
	}
	if nextDay {
		stamp = stamp.AddDate(0, 0, 1)
	}
	stamp = stamp.UTC()
	if stamp.Year() <= 0 || stamp.Year() > 9999 {
		return fail("timestamp outside supported range")
	}
	return lmResult[string]{Value: stamp.Format("2006-01-02T15:04:05Z")}
}

func lmInvalidUnicode(raw []byte, fallback string) *lmError {
	// UTF-8 has no encoding for surrogate code points. Recognize their illegal
	// three-byte spelling only to retain the input diagnostic, never to decode it.
	for i := 0; i+2 < len(raw); i++ {
		if raw[i] == 0xed && raw[i+1] >= 0xa0 && raw[i+1] <= 0xbf && raw[i+2] >= 0x80 && raw[i+2] <= 0xbf {
			point := 0xd000 | int(raw[i+1]&0x3f)<<6 | int(raw[i+2]&0x3f)
			return &lmError{"ValueError", fmt.Sprintf("unpaired surrogate U+%04X", point)}
		}
	}
	return &lmError{"ValueError", fallback}
}

func lmStrictRawJSON(raw json.RawMessage) *lmError {
	if !utf8.Valid(raw) {
		return lmInvalidUnicode(raw, "JSON contains invalid UTF-8")
	}
	if !json.Valid(raw) {
		return &lmError{"ValueError", "invalid JSON"}
	}
	// encoding/json accepts unpaired surrogate escapes by replacing them. Refuse
	// them before decoding; escaped backslashes are not Unicode escape prefixes.
	for i := 0; i < len(raw); i++ {
		if raw[i] != '"' {
			continue
		}
		for i++; raw[i] != '"'; i++ {
			if raw[i] != '\\' {
				continue
			}
			i++
			if raw[i] != 'u' {
				continue
			}
			n, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
			i += 4
			if n >= 0xD800 && n <= 0xDFFF {
				if n <= 0xDBFF && i+6 < len(raw) && raw[i+1] == '\\' && raw[i+2] == 'u' {
					low, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
					if low >= 0xDC00 && low <= 0xDFFF {
						i += 6
						continue
					}
				}
				return &lmError{"ValueError", fmt.Sprintf("unpaired surrogate U+%04X", n)}
			}
		}
	}
	return nil
}

type lmJSONVisit struct {
	kind    reflect.Kind
	pointer uintptr
}
type lmJSONFrame struct {
	value any
	leave *lmJSONVisit
}

func lmStrictJSON(value any) *lmError {
	stack := []lmJSONFrame{{value: value}}
	active := map[lmJSONVisit]bool{}
	for len(stack) > 0 {
		frame := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if frame.leave != nil {
			delete(active, *frame.leave)
			continue
		}
		if frame.value == nil {
			continue
		}
		switch x := frame.value.(type) {
		case *lmIEEEObject:
			if x != nil {
				stack = append(stack, lmJSONFrame{value: x.values})
			}
			continue
		case json.RawMessage:
			if x == nil {
				continue
			}
			if err := lmStrictRawJSON(x); err != nil {
				return err
			}
			continue
		case json.Number:
			if _, err := json.Marshal(x); err != nil {
				return &lmError{"ValueError", "invalid JSON number"}
			}
			continue
		case []byte:
			return &lmError{"TypeError", "bytes require explicit base64 encoding"}
		}
		v := reflect.ValueOf(frame.value)
		switch v.Kind() {
		case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		case reflect.Float32, reflect.Float64:
			if math.IsNaN(v.Float()) || math.IsInf(v.Float(), 0) {
				return &lmError{"ValueError", "JSON numbers must be finite"}
			}
		case reflect.String:
			if !utf8.ValidString(v.String()) {
				return lmInvalidUnicode([]byte(v.String()), "string contains invalid UTF-8")
			}
		case reflect.Ptr, reflect.Map, reflect.Slice:
			if v.IsNil() {
				continue
			}
			visit := lmJSONVisit{v.Kind(), v.Pointer()}
			if active[visit] {
				return &lmError{"ValueError", "cyclic JSON value"}
			}
			active[visit] = true
			stack = append(stack, lmJSONFrame{leave: &visit})
			switch v.Kind() {
			case reflect.Ptr:
				stack = append(stack, lmJSONFrame{value: v.Elem().Interface()})
			case reflect.Map:
				if v.Type().Key().Kind() != reflect.String {
					return &lmError{"TypeError", "JSON object keys must be strings"}
				}
				iter := v.MapRange()
				for iter.Next() {
					stack = append(stack, lmJSONFrame{value: iter.Key().String()}, lmJSONFrame{value: iter.Value().Interface()})
				}
			case reflect.Slice:
				for i := 0; i < v.Len(); i++ {
					stack = append(stack, lmJSONFrame{value: v.Index(i).Interface()})
				}
			}
		case reflect.Array:
			for i := 0; i < v.Len(); i++ {
				stack = append(stack, lmJSONFrame{value: v.Index(i).Interface()})
			}
		default:
			return &lmError{"TypeError", "expected a strict JSON value"}
		}
	}
	return nil
}

func lmCompactJSONString(value string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range value {
		switch r {
		case '"':
			out.WriteString(`\"`)
		case '\\':
			out.WriteString(`\\`)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&out, `\u%04x`, r)
			} else {
				out.WriteRune(r)
			}
		}
	}
	out.WriteByte('"')
	return out.String()
}

func lmJSONValidate(value any) lmResult[any] {
	if failure := lmStrictJSON(value); failure != nil {
		return lmResultError[any](*failure)
	}
	return lmResult[any]{Value: value}
}
func lmJSONParse(value string) lmResult[any] {
	raw := json.RawMessage(value)
	if failure := lmStrictRawJSON(raw); failure != nil {
		return lmResultError[any](*failure)
	}
	return lmResult[any]{Value: raw}
}
func lmStripWhitespace(value string) string {
	return strings.TrimFunc(value, func(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) })
}
func lmJSONEncodeCompact(value any) lmResult[string] {
	if failure := lmStrictJSON(value); failure != nil {
		return lmResultError[string](*failure)
	}
	return lmCompactJSONValue(value)
}
func lmCompactJSONValue(value any) lmResult[string] {
	objectCheck := lmJSONIsObject(value)
	if objectCheck.Failure != nil {
		return lmResultError[string](*objectCheck.Failure)
	}
	if objectCheck.Value {
		object := lmJSONObject(value)
		if object.Failure != nil {
			return lmResultError[string](*object.Failure)
		}
		keys := lmJSONKeys(value)
		if keys.Failure != nil {
			return lmResultError[string](*keys.Failure)
		}
		entries := []string{}
		for _, key := range keys.Value {
			child := lmCompactJSONValue(object.Value[key])
			if child.Failure != nil {
				return child
			}
			entries = append(entries, lmCompactJSONString(key)+":"+child.Value)
		}
		return lmResult[string]{Value: "{" + strings.Join(entries, ",") + "}"}
	}
	arrayCheck := lmJSONIsArray(value)
	if arrayCheck.Failure != nil {
		return lmResultError[string](*arrayCheck.Failure)
	}
	if arrayCheck.Value {
		array := lmJSONArray(value)
		if array.Failure != nil {
			return lmResultError[string](*array.Failure)
		}
		entries := []string{}
		for _, item := range array.Value {
			child := lmCompactJSONValue(item)
			if child.Failure != nil {
				return child
			}
			entries = append(entries, child.Value)
		}
		return lmResult[string]{Value: "[" + strings.Join(entries, ",") + "]"}
	}
	scalar := lmJSONMaterialize(value)
	if scalar.Failure != nil {
		return lmResultError[string](*scalar.Failure)
	}
	if text, ok := scalar.Value.(string); ok {
		return lmResult[string]{Value: lmCompactJSONString(text)}
	}
	wire, err := json.Marshal(scalar.Value)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid JSON scalar"})
	}
	return lmResult[string]{Value: string(wire)}
}

// Unicode 16.0.0 decimal-digit block starts, pinned equally in both targets.
const lmDecimalZeros = "0٠۰߀०০੦૦୦௦౦೦൦෦๐໐༠၀႐០᠐᥆᧐᪀᪐᭐᮰᱀᱐꘠꣐꤀꧐꧰꩐꯰０𐒠𐴰𐵀𑁦𑃰𑄶𑇐𑋰𑑐𑓐𑙐𑛀𑛐𑛚𑜰𑣠𑥐𑯰𑱐𑵐𑶠𑽐𖄰𖩠𖫀𖭐𖵰𜳰𝟎𝟘𝟢𝟬𝟶𞅀𞋰𞓰𞗱𞥐🯰"

var lmDecimalInteger = regexp.MustCompile(`^[+-]?[0-9]+(_[0-9]+)*$`)

func lmStringInteger(value string) lmResult[*big.Int] {
	var ascii strings.Builder
	for _, r := range strings.Trim(value, "\t\n\u000b\f\r                  　") {
		for _, zero := range lmDecimalZeros {
			if r >= zero && r < zero+10 {
				r = '0' + r - zero
				break
			}
		}
		ascii.WriteRune(r)
	}
	spelling := ascii.String()
	if !lmDecimalInteger.MatchString(spelling) {
		return lmResultError[*big.Int](lmError{"ValueError", "expected decimal integer string"})
	}
	number, ok := new(big.Int).SetString(strings.ReplaceAll(spelling, "_", ""), 10)
	if !ok {
		return lmResultError[*big.Int](lmError{"ValueError", "expected decimal integer string"})
	}
	return lmResult[*big.Int]{Value: number}
}

// Sum finite binary64 inputs exactly, then round once to nearest-even binary64.
func lmF64Sum(values []float64) lmResult[float64] {
	total := new(big.Rat)
	for _, value := range values {
		term := new(big.Rat).SetFloat64(value)
		if term == nil {
			return lmResultError[float64](lmError{"ValueError", "expected finite sum input"})
		}
		total.Add(total, term)
	}
	result, _ := total.Float64()
	return lmF64Result(result)
}

// Explicit decimal grammar: no host-specific hex, underscores, NaN or infinity.
func lmStringDecimalF64(s string) lmResult[float64] {
	if !regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`).MatchString(s) {
		return lmResultError[float64](lmError{"ValueError", "invalid decimal number"})
	}
	value, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsInf(value, 0) || math.IsNaN(value) {
		return lmResultError[float64](lmError{"ValueError", "decimal exceeds finite float range"})
	}
	return lmResult[float64]{Value: value}
}

// Pure HTTP-date syntax conversion. No clock read or retry decision lives here.
// RFC 850's two-digit year uses the same fixed 1969–2068 window in both targets.
func lmStringHTTPDateSeconds(s string) lmResult[*big.Int] {
	clock := `(?:[01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]`
	formats := []struct{ pattern, layout string }{
		{`^[A-Z][a-z]{2}, [0-9]{2} [A-Z][a-z]{2} [0-9]{4} ` + clock + ` GMT$`, "Mon, 02 Jan 2006 15:04:05 GMT"},
		{`^[A-Z][a-z]+, [0-9]{2}-[A-Z][a-z]{2}-[0-9]{2} ` + clock + ` GMT$`, "Monday, 02-Jan-06 15:04:05 GMT"},
		{`^[A-Z][a-z]{2} [A-Z][a-z]{2} [ 0-9][0-9] ` + clock + ` [0-9]{4}$`, "Mon Jan _2 15:04:05 2006"},
	}
	for _, format := range formats {
		if !regexp.MustCompile(format.pattern).MatchString(s) {
			continue
		}
		stamp, err := time.Parse(format.layout, s)
		if err == nil && stamp.Year() >= 1 && stamp.Year() <= 9999 {
			return lmResult[*big.Int]{Value: big.NewInt(stamp.Unix())}
		}
	}
	return lmResultError[*big.Int](lmError{"ValueError", "invalid HTTP date"})
}

// Strict unpadded base64url to Unicode text, without domain interpretation.
func lmBase64URLText(s string) lmResult[string] {
	fail := func() lmResult[string] { return lmResultError[string](lmError{"ValueError", "invalid base64url text"}) }
	if strings.ContainsAny(s, "=+ /\r\n\t") {
		return fail()
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || !utf8.Valid(raw) {
		return fail()
	}
	return lmResult[string]{Value: string(raw)}
}

// Six significant digits, trailing zeros removed, exponent form outside
// 1e-4 <= |x| < 1e6: C's (and Python's format(x, "g")) general spelling.
func lmF64FormatG(value float64) lmResult[string] {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return lmResultError[string](lmError{"ValueError", "expected finite float"})
	}
	return lmResult[string]{Value: strconv.FormatFloat(value, 'g', 6, 64)}
}

func lmF64TruncateInteger(value float64) lmResult[*big.Int] {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return lmResultError[*big.Int](lmError{"ValueError", "expected finite float"})
	}
	integer, _ := new(big.Float).SetFloat64(value).Int(nil)
	return lmResult[*big.Int]{Value: integer}
}

// Parse strict JSON with unique decoded object keys at every nesting level.
// Keep the original spelling for exact integers and ordered opaque projections.
func lmJSONParseUnique(value string) lmResult[any] {
	parsed := lmJSONParse(value)
	if parsed.Failure != nil {
		return parsed
	}
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.UseNumber()
	type frame struct {
		object, key bool
		keys        map[string]bool
	}
	stack := []frame{}
	consume := func() {
		if len(stack) > 0 && stack[len(stack)-1].object {
			stack[len(stack)-1].key = true
		}
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return lmResultError[any](lmError{"ValueError", "invalid JSON"})
		}
		if number, ok := token.(json.Number); ok && strings.ContainsAny(number.String(), ".eE") {
			if _, err := strconv.ParseFloat(number.String(), 64); err != nil {
				return lmResultError[any](lmError{"ValueError", "JSON floating number exceeds finite range"})
			}
		}
		if delim, ok := token.(json.Delim); ok {
			switch delim {
			case '{':
				consume()
				stack = append(stack, frame{object: true, key: true, keys: map[string]bool{}})
			case '[':
				consume()
				stack = append(stack, frame{})
			case '}', ']':
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if len(stack) > 0 && stack[len(stack)-1].object && stack[len(stack)-1].key {
			key := token.(string)
			top := &stack[len(stack)-1]
			if top.keys[key] {
				return lmResultError[any](lmError{"ValueError", "JSON contains duplicate object member"})
			}
			top.keys[key] = true
			top.key = false
		} else {
			consume()
		}
	}
	return parsed
}

func lmStringSHA256(value string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(value))) }

func lmJSONFloatSpelling(value float64) string {
	format := byte('g')
	if value == 0 || (math.Abs(value) >= 1e-4 && math.Abs(value) < 1e16) {
		format = 'f'
	}
	spelling := strconv.FormatFloat(value, format, -1, 64)
	if !strings.ContainsAny(spelling, ".eE") {
		spelling += ".0"
	}
	return spelling
}

// Compact ASCII JSON size, saturated at limit+1. No encoded document is built.
// Raw JSON number tokens retain their spelling; boxed f64 values use the shared
// finite float spelling. Object order changes no charge.
func lmJSONASCIISize(value any, limit *big.Int) lmResult[*big.Int] {
	fail := func(kind, message string) lmResult[*big.Int] { return lmResultError[*big.Int](lmError{kind, message}) }
	if limit.Sign() < 0 {
		return fail("ValueError", "JSON byte limit must be nonnegative")
	}
	if failure := lmStrictJSON(value); failure != nil {
		return lmResultError[*big.Int](*failure)
	}
	count := new(big.Int)
	add := func(n int64) bool { count.Add(count, big.NewInt(n)); return count.Cmp(limit) <= 0 }
	quoted := func(text string) bool {
		if !add(2) {
			return false
		}
		for _, cp := range text {
			n := int64(1)
			switch cp {
			case '"', '\\', '\b', '\f', '\n', '\r', '\t':
				n = 2
			default:
				if cp < 0x20 || cp >= 0x7f {
					n = 6
					if cp > 0xffff {
						n = 12
					}
				}
			}
			if !add(n) {
				return false
			}
		}
		return true
	}
	stack := []any{value}
	for len(stack) > 0 && count.Cmp(limit) <= 0 {
		current := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		decoded := lmJSONMaterialize(current)
		if decoded.Failure != nil {
			return lmResultError[*big.Int](*decoded.Failure)
		}
		switch v := decoded.Value.(type) {
		case map[string]any:
			if !add(2) {
				break
			}
			if len(v) > 1 && !add(int64(len(v)-1)) {
				break
			}
			for key, child := range v {
				if !quoted(key) || !add(1) {
					break
				}
				stack = append(stack, child)
			}
		case []any:
			if !add(2) {
				break
			}
			if len(v) > 1 && !add(int64(len(v)-1)) {
				break
			}
			stack = append(stack, v...)
		case *[]any:
			if !add(2) {
				break
			}
			if len(*v) > 1 && !add(int64(len(*v)-1)) {
				break
			}
			stack = append(stack, (*v)...)
		case string:
			quoted(v)
		case float64:
			add(int64(len(lmJSONFloatSpelling(v))))
		case float32:
			add(int64(len(lmJSONFloatSpelling(float64(v)))))
		default:
			scalar, err := json.Marshal(v)
			if err != nil {
				return fail("ValueError", "invalid JSON scalar")
			}
			add(int64(len(scalar)))
		}
	}
	if count.Cmp(limit) > 0 {
		return lmResult[*big.Int]{Value: new(big.Int).Add(limit, big.NewInt(1))}
	}
	return lmResult[*big.Int]{Value: count}
}

// Generic binary codecs. Inputs/outputs are strict standard base64 strings;
// no media selection, sample defaults or chunk-recovery policy lives here.
func lmBase64Concat(chunks []string) lmResult[string] {
	data := []byte{}
	for _, chunk := range chunks {
		decoded, err := base64.StdEncoding.Strict().DecodeString(chunk)
		if err != nil || strings.ContainsAny(chunk, "\r\n") {
			return lmResultError[string](lmError{"ValueError", "invalid strict base64 chunk"})
		}
		data = append(data, decoded...)
	}
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(data)}
}
func lmBase64PCMWav(encoded string, sampleRate, channels, bits int64) lmResult[string] {
	fail := func(message string) lmResult[string] { return lmResultError[string](lmError{"ValueError", message}) }
	if sampleRate <= 0 || sampleRate > 0xffffffff || channels <= 0 || channels > 0xffff || bits <= 0 || bits > 0xffff || bits%8 != 0 {
		return fail("invalid PCM WAV format parameters")
	}
	blockAlign := channels * (bits / 8)
	if blockAlign > 0xffff || sampleRate*blockAlign > 0xffffffff {
		return fail("PCM WAV format exceeds header range")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || strings.ContainsAny(encoded, "\r\n") {
		return fail("invalid strict base64 PCM data")
	}
	if uint64(len(data)) > 0xffffffff-36 {
		return fail("PCM data exceeds RIFF size range")
	}
	header := make([]byte, 44)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], uint32(36+len(data)))
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16)
	binary.LittleEndian.PutUint16(header[20:22], 1)
	binary.LittleEndian.PutUint16(header[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(header[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(header[28:32], uint32(sampleRate*blockAlign))
	binary.LittleEndian.PutUint16(header[32:34], uint16(blockAlign))
	binary.LittleEndian.PutUint16(header[34:36], uint16(bits))
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], uint32(len(data)))
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(append(header, data...))}
}

// Sort a fresh outer sequence using exact integer comparisons.
func lmIntegerSort(values []*big.Int) []*big.Int {
	out := append([]*big.Int{}, values...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Cmp(out[j]) < 0 })
	return out
}

func lmLStripWhitespace(value string) string {
	return strings.TrimLeftFunc(value, func(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) })
}

// Unicode maximal-subpart replacement, matching a UTF-8 decoder's replace
// mode. Invalid leading bytes each replace; a truncated valid prefix replaces
// as one unit. No field grammar or byte-budget policy is interpreted here.
func lmDecodeUTF8Replacing(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	var out strings.Builder
	out.Grow(len(raw))
	for len(raw) > 0 {
		r, n := utf8.DecodeRune(raw)
		if r != utf8.RuneError || n > 1 {
			out.Write(raw[:n])
			raw = raw[n:]
			continue
		}
		consumed := 1
		lead := raw[0]
		expected := 0
		if lead >= 0xc2 && lead <= 0xdf {
			expected = 2
		} else if lead >= 0xe0 && lead <= 0xef {
			expected = 3
		} else if lead >= 0xf0 && lead <= 0xf4 {
			expected = 4
		}
		if expected > 0 && len(raw) > 1 {
			second := raw[1]
			valid := second >= 0x80 && second <= 0xbf
			if lead == 0xe0 {
				valid = second >= 0xa0 && second <= 0xbf
			}
			if lead == 0xed {
				valid = second >= 0x80 && second <= 0x9f
			}
			if lead == 0xf0 {
				valid = second >= 0x90 && second <= 0xbf
			}
			if lead == 0xf4 {
				valid = second >= 0x80 && second <= 0x8f
			}
			if valid {
				consumed = 2
				for consumed < expected && consumed < len(raw) && raw[consumed] >= 0x80 && raw[consumed] <= 0xbf {
					consumed++
				}
			}
		}
		out.WriteRune(utf8.RuneError)
		raw = raw[consumed:]
	}
	return out.String()
}

func lmStringLength(value string) int64 { return int64(utf8.RuneCountInString(value)) }

// Prefix uses Unicode code points; negative counts select the empty prefix.
func lmStringPrefix(value string, count *big.Int) string {
	if count.Sign() <= 0 {
		return ""
	}
	if !count.IsInt64() {
		return value
	}
	remaining := count.Int64()
	for index := range value {
		if remaining == 0 {
			return value[:index]
		}
		remaining--
	}
	return value
}
func lmStringUTF8Bytes(value string) []int64 {
	out := make([]int64, len(value))
	for index := 0; index < len(value); index++ {
		out[index] = int64(value[index])
	}
	return out
}

func lmStringUTF8Base64(value string) string { return base64.StdEncoding.EncodeToString([]byte(value)) }

// Encode a strict JSON array of unsigned byte values. This codec has no token
// placement, truncation or SDK defaults; callers decide how to handle failure.
func lmJSONBytesBase64(value any) lmResult[string] {
	array := lmJSONArray(value)
	if array.Failure != nil {
		return lmResultError[string](lmError{"ValueError", "expected unsigned byte values"})
	}
	data := make([]byte, len(array.Value))
	for index, raw := range array.Value {
		kind := lmJSONIsInteger(raw)
		number := lmJSONInteger(raw)
		if kind.Failure != nil || !kind.Value || number.Failure != nil || !number.Value.IsInt64() || number.Value.Sign() < 0 || number.Value.Int64() > 255 {
			return lmResultError[string](lmError{"ValueError", "expected unsigned byte values"})
		}
		data[index] = byte(number.Value.Int64())
	}
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(data)}
}

// ASCII JSON uses the existing compact codec's order/number spelling and
// escapes non-ASCII code points, including surrogate pairs for astral values.
func lmJSONEncodeASCII(value any) lmResult[string] {
	compact := lmJSONEncodeCompact(value)
	if compact.Failure != nil {
		return compact
	}
	var out strings.Builder
	for _, r := range compact.Value {
		if r < 128 {
			out.WriteRune(r)
		} else if r <= 0xffff {
			fmt.Fprintf(&out, "\\u%04x", r)
		} else {
			n := r - 0x10000
			fmt.Fprintf(&out, "\\u%04x\\u%04x", 0xd800+(n>>10), 0xdc00+(n&1023))
		}
	}
	return lmResult[string]{Value: out.String()}
}

// Compare JSON token streams without discarding member order or duplicate keys.
// Numbers compare by exact mathematical value; strings compare after unescaping.
func lmJSONOrderedTextEqual(left, right string) lmResult[bool] {
	for _, text := range []string{left, right} {
		if failure := lmStrictRawJSON(json.RawMessage(text)); failure != nil {
			return lmResultError[bool](*failure)
		}
	}
	a := json.NewDecoder(strings.NewReader(left))
	a.UseNumber()
	b := json.NewDecoder(strings.NewReader(right))
	b.UseNumber()
	for {
		x, xe := a.Token()
		y, ye := b.Token()
		if xe == io.EOF || ye == io.EOF {
			return lmResult[bool]{Value: xe == io.EOF && ye == io.EOF}
		}
		if xe != nil || ye != nil {
			return lmResultError[bool](lmError{"ValueError", "invalid JSON"})
		}
		if xn, ok := x.(json.Number); ok {
			yn, valid := y.(json.Number)
			if !valid {
				return lmResult[bool]{Value: false}
			}
			same := lmJSONNumberEqual(xn, yn)
			if same.Failure != nil || !same.Value {
				return same
			}
			continue
		}
		if !reflect.DeepEqual(x, y) {
			return lmResult[bool]{Value: false}
		}
	}
}

func lmStringRepeat(text string, count *big.Int) lmResult[string] {
	if count.Sign() < 0 {
		return lmResultError[string](lmError{"ValueError", "repeat count must be nonnegative"})
	}
	if text == "" || count.Sign() == 0 {
		return lmResult[string]{Value: ""}
	}
	maximum := new(big.Int).SetUint64(uint64(^uint(0) >> 1))
	size := new(big.Int).Mul(count, big.NewInt(int64(len(text))))
	if size.Cmp(maximum) > 0 {
		return lmResultError[string](lmError{"ValueError", "repeated string exceeds native size"})
	}
	return lmResult[string]{Value: strings.Repeat(text, int(count.Int64()))}
}

// Update an object without losing raw member order or cloning native children.
func lmJSONWithMember(value any, key string, member any) lmResult[any] {
	if failure := lmStrictJSON(key); failure != nil {
		return lmResultError[any](*failure)
	}
	if failure := lmStrictJSON(value); failure != nil {
		return lmResultError[any](*failure)
	}
	if failure := lmStrictJSON(member); failure != nil {
		return lmResultError[any](*failure)
	}
	checked := lmJSONObject(value)
	if checked.Failure != nil {
		return lmResultError[any](*checked.Failure)
	}
	raw, ordered := value.(json.RawMessage)
	if !ordered {
		next := map[string]any{}
		for k, v := range checked.Value {
			next[k] = v
		}
		next[key] = member
		return lmResult[any]{Value: next}
	}
	encoded := lmJSONEncodeCompact(member)
	if encoded.Failure != nil {
		return lmResultError[any](*encoded.Failure)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.Token()
	var output bytes.Buffer
	output.WriteByte('{')
	first, found := true, false
	write := func(name string, data []byte) {
		if !first {
			output.WriteByte(',')
		}
		first = false
		nameJSON, _ := json.Marshal(name)
		output.Write(nameJSON)
		output.WriteByte(':')
		output.Write(data)
	}
	for decoder.More() {
		name, _ := decoder.Token()
		var child json.RawMessage
		decoder.Decode(&child)
		text := name.(string)
		if text == key {
			found = true
			write(text, []byte(encoded.Value))
		} else {
			write(text, child)
		}
	}
	if !found {
		write(key, []byte(encoded.Value))
	}
	output.WriteByte('}')
	return lmResult[any]{Value: json.RawMessage(output.Bytes())}
}

func lmStringSort(values []string) []string {
	out := append([]string{}, values...)
	sort.Strings(out)
	return out
}

func lmIntegerToI64(value *big.Int) lmResult[int64] {
	if !value.IsInt64() {
		return lmResultError[int64](lmError{"ValueError", "integer exceeds signed 64-bit range"})
	}
	return lmResult[int64]{Value: value.Int64()}
}

// RFC 3986 components are kept encoded. Scheme policy and endpoint joining belong in Core.
var lmURLPattern = regexp.MustCompile(`(?s)^(?:([A-Za-z][A-Za-z0-9+.-]*):)?(?://([^/?#]*))?([^?#]*)(\?([^#]*))?(#(.*))?$`)

func lmURLParts(text string) lmResult[map[string]any] {
	if !utf8.ValidString(text) {
		return lmResultError[map[string]any](lmError{"ValueError", "URL must be valid UTF-8"})
	}
	m := lmURLPattern.FindStringSubmatch(text)
	if m == nil {
		return lmResultError[map[string]any](lmError{"ValueError", "invalid URL syntax"})
	}
	authority := m[2]
	host := authority
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	if strings.HasPrefix(host, "[") {
		end := strings.Index(host, "]")
		if end < 0 || strings.ContainsAny(host[1:end], "[]") || (len(host) > end+1 && host[end+1] != ':') {
			return lmResultError[map[string]any](lmError{"ValueError", "invalid bracketed URL host"})
		}
		host = host[1:end]
	} else {
		if strings.ContainsAny(host, "[]") {
			return lmResultError[map[string]any](lmError{"ValueError", "invalid bracketed URL host"})
		}
		host, _, _ = strings.Cut(host, ":")
	}
	return lmResult[map[string]any]{Value: map[string]any{"scheme": strings.ToLower(m[1]), "authority": authority, "host": host, "path": m[3], "query": m[5], "fragment": m[7], "has_query": m[4] != "", "has_fragment": m[6] != ""}}
}
func lmPercentEncode(text, safe string) lmResult[string] {
	if !utf8.ValidString(text) || !utf8.ValidString(safe) {
		return lmResultError[string](lmError{"ValueError", "percent encoding requires valid UTF-8"})
	}
	const digits = "0123456789ABCDEF"
	var out strings.Builder
	for _, b := range []byte(text) {
		unreserved := b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.ContainsRune("-._~", rune(b))
		if unreserved || b < 128 && strings.ContainsRune(safe, rune(b)) {
			out.WriteByte(b)
		} else {
			out.WriteByte('%')
			out.WriteByte(digits[b>>4])
			out.WriteByte(digits[b&15])
		}
	}
	return lmResult[string]{Value: out.String()}
}

// Byte codecs carry binary material as strict canonical base64 in Core.
func lmCodecBase64(encoded string) ([]byte, error) {
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || base64.StdEncoding.EncodeToString(data) != encoded {
		return nil, fmt.Errorf("invalid canonical base64")
	}
	return data, nil
}
func lmBase64SHA256(encoded string) lmResult[string] {
	data, err := lmCodecBase64(encoded)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid canonical base64"})
	}
	digest := sha256.Sum256(data)
	return lmResult[string]{Value: hex.EncodeToString(digest[:])}
}
func lmBase64HMACSHA256(keyEncoded, dataEncoded string) lmResult[string] {
	key, err := lmCodecBase64(keyEncoded)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid canonical base64"})
	}
	data, err := lmCodecBase64(dataEncoded)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid canonical base64"})
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(mac.Sum(nil))}
}

// lmPEMDERBase64 returns the first PEM block labelled label as canonical
// base64 DER, "" when there is none. Errors retain no input material.
func lmPEMDERBase64(pem, label string) lmResult[string] {
	head, tail := "-----BEGIN "+label+"-----", "-----END "+label+"-----"
	start := strings.Index(pem, head)
	if start < 0 {
		return lmResult[string]{Value: ""}
	}
	end := strings.Index(pem[start:], tail)
	if end < 0 {
		return lmResultError[string](lmError{"ValueError", "PEM block has no END line"})
	}
	body := strings.Join(strings.Fields(pem[start+len(head):start+end]), "")
	data, err := base64.StdEncoding.Strict().DecodeString(body)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid PEM base64"})
	}
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(data)}
}
func lmBase64SHA1(encoded string) lmResult[string] {
	data, err := lmCodecBase64(encoded)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid canonical base64"})
	}
	digest := sha1.Sum(data)
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(digest[:])}
}

// lmBase64RS256 signs message bytes with RSASSA-PKCS1-v1_5 / SHA-256 using a
// PKCS#8 or PKCS#1 DER RSA private key; the signature is canonical base64.
func lmBase64RS256(keyEncoded, dataEncoded string) lmResult[string] {
	der, err := lmCodecBase64(keyEncoded)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid canonical base64"})
	}
	data, err := lmCodecBase64(dataEncoded)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid canonical base64"})
	}
	var key *rsa.PrivateKey
	if parsed, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		rsaKey, ok := parsed.(*rsa.PrivateKey)
		if !ok {
			return lmResultError[string](lmError{"ValueError", "not an RSA private key"})
		}
		key = rsaKey
	} else if parsed, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		key = parsed
	} else {
		return lmResultError[string](lmError{"ValueError", "invalid RSA private key"})
	}
	digest := sha256.Sum256(data)
	signature, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, digest[:])
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "RSA key cannot sign SHA-256 PKCS#1 v1.5"})
	}
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(signature)}
}

// lmHexBase64 converts lowercase hexadecimal to padded base64 bytes.
func lmHexBase64(text string) lmResult[string] {
	if strings.ToLower(text) != text {
		return lmResultError[string](lmError{"ValueError", "invalid lowercase hex"})
	}
	data, err := hex.DecodeString(text)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid lowercase hex"})
	}
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(data)}
}
func lmBase64Hex(encoded string) lmResult[string] {
	data, err := lmCodecBase64(encoded)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid canonical base64"})
	}
	return lmResult[string]{Value: hex.EncodeToString(data)}
}
func lmPercentDecode(text string, plusAsSpace bool) lmResult[string] {
	if !utf8.ValidString(text) {
		return lmResultError[string](lmError{"ValueError", "percent decoding requires valid UTF-8"})
	}
	raw := make([]byte, 0, len(text))
	digit := func(b byte) int {
		switch {
		case b >= '0' && b <= '9':
			return int(b - '0')
		case b >= 'a' && b <= 'f':
			return int(b - 'a' + 10)
		case b >= 'A' && b <= 'F':
			return int(b - 'A' + 10)
		}
		return -1
	}
	for i := 0; i < len(text); i++ {
		b := text[i]
		if b == '%' && i+2 < len(text) {
			a, z := digit(text[i+1]), digit(text[i+2])
			if a >= 0 && z >= 0 {
				raw = append(raw, byte(a*16+z))
				i += 2
				continue
			}
		}
		if b == '+' && plusAsSpace {
			b = ' '
		}
		raw = append(raw, b)
	}
	return lmResult[string]{Value: lmDecodeUTF8Replacing(raw)}
}
func lmIntegerTimestampUTC(seconds *big.Int) lmResult[string] {
	fail := func() lmResult[string] {
		return lmResultError[string](lmError{"ValueError", "timestamp outside UTC years 1 through 9999"})
	}
	if seconds == nil || !seconds.IsInt64() {
		return fail()
	}
	value := time.Unix(seconds.Int64(), 0).UTC()
	if value.Year() < 1 || value.Year() > 9999 {
		return fail()
	}
	return lmResult[string]{Value: value.Format("2006-01-02T15:04:05Z")}
}

func lmJSONWithoutMember(value any, key string) lmResult[any] {
	if failure := lmStrictJSON(key); failure != nil {
		return lmResultError[any](*failure)
	}
	if failure := lmStrictJSON(value); failure != nil {
		return lmResultError[any](*failure)
	}
	checked := lmJSONObject(value)
	if checked.Failure != nil {
		return lmResultError[any](*checked.Failure)
	}
	raw, ordered := value.(json.RawMessage)
	if !ordered {
		next := map[string]any{}
		for k, v := range checked.Value {
			if k != key {
				next[k] = v
			}
		}
		return lmResult[any]{Value: next}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.Token()
	var output bytes.Buffer
	output.WriteByte('{')
	first := true
	for decoder.More() {
		name, _ := decoder.Token()
		var child json.RawMessage
		decoder.Decode(&child)
		text := name.(string)
		if text == key {
			continue
		}
		if !first {
			output.WriteByte(',')
		}
		first = false
		encoded, _ := json.Marshal(text)
		output.Write(encoded)
		output.WriteByte(':')
		output.Write(child)
	}
	output.WriteByte('}')
	return lmResult[any]{Value: json.RawMessage(output.Bytes())}
}

// Byte-prefix and UTF-8 codecs interpret no field, protocol, or excerpt policy.
func lmBase64Prefix(encoded string, count *big.Int) lmResult[string] {
	raw, err := lmCodecBase64(encoded)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid base64 bytes"})
	}
	if count.Sign() <= 0 {
		raw = nil
	} else if count.IsInt64() && count.Int64() < int64(len(raw)) {
		raw = raw[:int(count.Int64())]
	}
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(raw)}
}
func lmBase64UTF8(encoded string, replace bool) lmResult[string] {
	raw, err := lmCodecBase64(encoded)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid base64 bytes"})
	}
	if replace {
		return lmResult[string]{Value: lmDecodeUTF8Replacing(raw)}
	}
	if !utf8.Valid(raw) {
		return lmResultError[string](lmError{"ValueError", "invalid UTF-8 bytes"})
	}
	return lmResult[string]{Value: string(raw)}
}

// Strict fixed-width Unicode byte decoding; BOM/encoding selection belongs to IR.
func lmBase64Unicode(encoded, encoding string) lmResult[string] {
	fail := func() lmResult[string] {
		return lmResultError[string](lmError{"ValueError", "invalid Unicode bytes or encoding"})
	}
	raw, err := lmCodecBase64(encoded)
	if err != nil {
		return fail()
	}
	width, little := 0, false
	switch encoding {
	case "utf16le":
		width = 2
		little = true
	case "utf16be":
		width = 2
	case "utf32le":
		width = 4
		little = true
	case "utf32be":
		width = 4
	default:
		return fail()
	}
	if len(raw)%width != 0 {
		return fail()
	}
	word := func(p []byte) uint32 {
		var n uint32
		if little {
			for i := len(p) - 1; i >= 0; i-- {
				n = n*256 + uint32(p[i])
			}
		} else {
			for _, b := range p {
				n = n*256 + uint32(b)
			}
		}
		return n
	}
	var text strings.Builder
	for index := 0; index < len(raw); index += width {
		n := word(raw[index : index+width])
		if width == 2 && n >= 0xd800 && n <= 0xdbff {
			if index+4 > len(raw) {
				return fail()
			}
			low := word(raw[index+2 : index+4])
			if low < 0xdc00 || low > 0xdfff {
				return fail()
			}
			n = 0x10000 + (n-0xd800)*1024 + low - 0xdc00
			index += 2
		}
		if n > 0x10ffff || (n >= 0xd800 && n <= 0xdfff) {
			return fail()
		}
		text.WriteRune(rune(n))
	}
	return lmResult[string]{Value: text.String()}
}

// Generic IEEE exponential; domain policy remains in authored Core.
func lmF64Exp(value float64) float64 { return math.Exp(value) }

type lmIEEEObject struct {
	values map[string]any
	keys   []string
}

// Explicit extended numeric decoding. Strict JSON codecs never call this.
// The lexical pass replaces only bare IEEE literals, recording their token
// offsets. Decoder.Token reconstructs them by position, never by a user value.
func lmJSONParseIEEE(value string) lmResult[any] {
	var sanitized strings.Builder
	special := map[int64]float64{}
	for i := 0; i < len(value); {
		if value[i] == '"' {
			start := i
			i++
			for i < len(value) {
				c := value[i]
				i++
				if c == '\\' && i < len(value) {
					i++
				} else if c == '"' {
					break
				}
			}
			sanitized.WriteString(value[start:i])
			continue
		}
		if strings.ContainsRune(" \t\r\n{}[]:,", rune(value[i])) {
			sanitized.WriteByte(value[i])
			i++
			continue
		}
		start := i
		for i < len(value) && !strings.ContainsRune(" \t\r\n{}[]:,\"", rune(value[i])) {
			i++
		}
		if i == start {
			sanitized.WriteByte(value[i])
			i++
			continue
		}
		token := value[start:i]
		var number float64
		extended := true
		switch token {
		case "NaN":
			number = math.NaN()
		case "Infinity":
			number = math.Inf(1)
		case "-Infinity":
			number = math.Inf(-1)
		default:
			extended = false
		}
		if extended {
			sanitized.WriteByte('0')
			special[int64(sanitized.Len())] = number
		} else {
			sanitized.WriteString(token)
		}
	}
	raw := sanitized.String()
	if failure := lmStrictRawJSON(json.RawMessage(raw)); failure != nil {
		return lmResultError[any](*failure)
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	var read func() (any, error)
	read = func() (any, error) {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		if _, ok := token.(json.Number); ok {
			if number, found := special[decoder.InputOffset()]; found {
				return number, nil
			}
		}
		if delimiter, ok := token.(json.Delim); ok {
			if delimiter == '{' {
				out := &lmIEEEObject{values: map[string]any{}, keys: []string{}}
				for decoder.More() {
					key, err := decoder.Token()
					if err != nil {
						return nil, err
					}
					child, err := read()
					if err != nil {
						return nil, err
					}
					name := key.(string)
					if _, found := out.values[name]; !found {
						out.keys = append(out.keys, name)
					}
					out.values[name] = child
				}
				_, err := decoder.Token()
				return out, err
			}
			if delimiter == '[' {
				out := []any{}
				for decoder.More() {
					child, err := read()
					if err != nil {
						return nil, err
					}
					out = append(out, child)
				}
				_, err := decoder.Token()
				return out, err
			}
		}
		return token, nil
	}
	parsed, err := read()
	if err != nil {
		return lmResultError[any](lmError{"ValueError", "invalid extended numeric JSON"})
	}
	return lmResult[any]{Value: parsed}
}
func lmJSONIEEEF64(value any) lmResult[float64] {
	decoded := lmJSONMaterialize(value)
	if decoded.Failure != nil {
		return lmResultError[float64](*decoded.Failure)
	}
	switch v := decoded.Value.(type) {
	case float64:
		return lmResult[float64]{Value: v}
	case json.Number:
		if strings.ContainsAny(string(v), ".eE") {
			number, err := strconv.ParseFloat(string(v), 64)
			if err == nil || math.IsInf(number, 0) {
				return lmResult[float64]{Value: number}
			}
		}
	}
	return lmJSONF64(decoded.Value)
}

// Generic ASCII JSON with one space after structural separators. Quoted
// punctuation and escapes remain untouched; raw member order is preserved.
func lmJSONEncodeASCIISpaced(value any) lmResult[string] {
	checked := lmJSONEncodeASCII(value)
	if checked.Failure != nil {
		return checked
	}
	var out strings.Builder
	out.Grow(len(checked.Value))
	quoted, escaped := false, false
	for i := 0; i < len(checked.Value); i++ {
		c := checked.Value[i]
		out.WriteByte(c)
		if quoted {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
		} else if c == '"' {
			quoted = true
		} else if c == ',' || c == ':' {
			out.WriteByte(' ')
		}
	}
	return lmResult[string]{Value: out.String()}
}

// Decode a RIFF/WAVE container without choosing a codec, sample format or SDK
// default. Walk declared chunks (including word padding), never a fixed preamble.
func lmBase64Wave(encoded string) lmResult[map[string]any] {
	fail := func() lmResult[map[string]any] {
		return lmResultError[map[string]any](lmError{"ValueError", "invalid RIFF/WAVE container"})
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || strings.ContainsAny(encoded, "\r\n") || len(raw) < 12 || string(raw[:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return fail()
	}
	if uint64(binary.LittleEndian.Uint32(raw[4:8]))+8 != uint64(len(raw)) {
		return fail()
	}
	var format, data []byte
	for offset := 12; offset < len(raw); {
		if len(raw)-offset < 8 {
			return fail()
		}
		size := uint64(binary.LittleEndian.Uint32(raw[offset+4 : offset+8]))
		start := offset + 8
		if size > uint64(len(raw)-start) {
			return fail()
		}
		end := start + int(size)
		switch string(raw[offset : offset+4]) {
		case "fmt ":
			if format != nil {
				return fail()
			}
			format = raw[start:end]
		case "data":
			if data != nil {
				return fail()
			}
			data = raw[start:end]
		}
		if size%2 != 0 {
			if end == len(raw) {
				return fail()
			}
			end++
		}
		offset = end
	}
	if format == nil || data == nil || len(format) < 16 || len(format) == 17 {
		return fail()
	}
	u16 := func(offset int) int64 { return int64(binary.LittleEndian.Uint16(format[offset : offset+2])) }
	u32 := func(offset int) int64 { return int64(binary.LittleEndian.Uint32(format[offset : offset+4])) }
	tag := u16(0)
	if len(format) >= 18 && tag != 1 && u16(16) > int64(len(format)-18) {
		return fail()
	}
	validBits, mask := int64(0), int64(0)
	subformat := ""
	if tag == 65534 {
		if len(format) < 40 || u16(16) < 22 {
			return fail()
		}
		validBits = u16(18)
		mask = u32(20)
		subformat = hex.EncodeToString(format[24:40])
	}
	return lmResult[map[string]any]{Value: map[string]any{
		"format_tag": tag, "channels": u16(2), "sample_rate": u32(4), "byte_rate": u32(8), "block_align": u16(12), "bits_per_sample": u16(14),
		"valid_bits_per_sample": validBits, "channel_mask": mask, "subformat": subformat, "data": base64.StdEncoding.EncodeToString(data), "data_size": int64(len(data)),
	}}
}

// Nonempty Unicode letters/numbers/underscore, independent of any template syntax.
func lmStringIsWord(value string) bool {
	if value == "" || !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			return false
		}
	}
	return true
}
