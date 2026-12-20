// Generic JSON primitives; canonical field policy is emitted from schema IR.
package lm

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type ValidationError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func (e *ValidationError) Error() string { return e.Message }
func rt_require(ok bool, kind, message string) {
	if !ok {
		panic(&ValidationError{kind, message})
	}
}
func rt_materialize(v any) any {
	if raw, ok := v.(json.RawMessage); ok {
		if raw == nil {
			return nil
		}
		var x any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		err := d.Decode(&x)
		rt_require(err == nil, "ValueError", "invalid JSON")
		return x
	}
	return v
}
func rt_as_object(v any) map[string]any {
	// Keep child values raw so opaque JSON retains numbers and insertion order.
	if raw, ok := v.(json.RawMessage); ok {
		var fields map[string]json.RawMessage
		err := json.Unmarshal(raw, &fields)
		rt_require(err == nil && fields != nil, "TypeError", "expected object")
		out := map[string]any{}
		for k, x := range fields {
			out[k] = x
		}
		return out
	}
	m, ok := v.(map[string]any)
	rt_require(ok && m != nil, "TypeError", "expected object")
	return m
}
func rt_read(m map[string]any, k string, fallback any) any {
	if v, ok := m[k]; ok {
		return v
	}
	return fallback
}
func rt_put(m map[string]any, k string, v any) { m[k] = v }
func rt_json_literal(s string) any             { return json.RawMessage(s) }
func rt_is_null(v any) bool                    { return rt_materialize(v) == nil }
func rt_empty(v any) bool {
	switch x := rt_materialize(v).(type) {
	case nil:
		return true
	case string:
		return x == ""
	case *[]any:
		return len(*x) == 0
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}
func rt_checked_string(v any) any {
	s, ok := rt_materialize(v).(string)
	rt_require(ok, "TypeError", "expected string")
	return s
}
func rt_string_value(v any) string { return rt_checked_string(v).(string) }
func rt_checked_object(v any) any  { rt_as_object(v); return v }
func rt_checked_boolean(v any) any {
	b, ok := rt_materialize(v).(bool)
	rt_require(ok, "TypeError", "expected boolean")
	return b
}
func numeric(v any) *big.Rat {
	var s string
	switch x := rt_materialize(v).(type) {
	case json.Number:
		s = string(x)
	case int:
		s = strconv.Itoa(x)
	case int64:
		s = strconv.FormatInt(x, 10)
	case float64:
		rt_require(!math.IsNaN(x) && !math.IsInf(x, 0), "ValueError", "expected finite number")
		s = strconv.FormatFloat(x, 'g', -1, 64)
	default:
		rt_require(false, "TypeError", "expected number")
	}
	n, ok := new(big.Rat).SetString(s)
	rt_require(ok, "ValueError", "invalid number")
	return n
}
func rt_checked_integer(v any) any {
	n := numeric(v)
	rt_require(n.IsInt(), "TypeError", "expected integral number")
	return json.Number(n.Num().String())
}
func rt_is_integral_number(v any) bool { return rt_is_number(v) && numeric(v).IsInt() }
func rt_string_chars(s string) *[]any {
	a := []any{}
	for _, r := range s {
		a = append(a, string(r))
	}
	return &a
}

// Decode an ASCII base64 spelling, discard nonalphabet characters, and re-encode.
func rt_base64_normalize(s string) string {
	var data strings.Builder
	padding := 0
	for _, r := range s {
		rt_require(r < 128, "ValueError", "base64 input must be ASCII")
		if strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/", r) {
			data.WriteRune(r)
			padding = 0
		} else if r == '=' {
			padding++
		}
	}
	n := data.Len() % 4
	rt_require(n != 1 && (n == 0 || padding >= 4-n), "Error", "invalid base64 padding")
	decoded, err := base64.RawStdEncoding.DecodeString(data.String())
	rt_require(err == nil, "Error", "invalid base64")
	return base64.StdEncoding.EncodeToString(decoded)
}

// RFC 3339 plus the reference reader's common naive ISO date/time forms.
// No clock or host timezone is consulted; naive values mean UTC.
func rt_timestamp_utc(s string) string {
	s = strings.TrimSpace(s)
	pattern := regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})(?:[Tt ]([0-9]{2}:[0-9]{2}(?::[0-9]{2}(?:[.,][0-9]+)?)?)([Zz]|[+-][0-9]{2}:[0-9]{2})?)?$`)
	parts := pattern.FindStringSubmatch(s)
	rt_require(parts != nil, "ValueError", "invalid ISO timestamp")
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
		rt_require(regexp.MustCompile(`^24:00:00(?:\.0+)?$`).MatchString(clock), "ValueError", "invalid midnight timestamp")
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
		rt_require(h < 24 && m < 60, "ValueError", "invalid timestamp offset")
	}
	stamp, err := time.Parse(time.RFC3339Nano, parts[1]+"T"+clock+zone)
	rt_require(err == nil && stamp.Year() > 0, "ValueError", "invalid ISO timestamp")
	if nextDay {
		stamp = stamp.AddDate(0, 0, 1)
	}
	stamp = stamp.UTC()
	rt_require(stamp.Year() > 0 && stamp.Year() <= 9999, "ValueError", "timestamp outside supported range")
	return stamp.Format("2006-01-02T15:04:05Z")
}
func rt_checked_float(v any) any {
	n := numeric(v)
	f, _ := n.Float64()
	rt_require(!math.IsInf(f, 0), "ValueError", "expected finite float")
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return json.Number(s)
}
func rt_number_ge(a, b any) bool { return numeric(a).Cmp(numeric(b)) >= 0 }

// Normalize converts supported canonical JSON kinds; RawMessage preserves opaque key order.
func Normalize(kind string, value any) (result map[string]any, err error) {
	if err = strictJSON(value); err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*ValidationError); ok {
				err = e
			} else {
				panic(r)
			}
		}
	}()
	return lm_serde_normalize(kind, value), nil
}
func serdeVet(msg map[string]any) map[string]any {
	out := map[string]any{"id": msg["id"], "ok": false}
	value, err := Normalize(rt_field(msg, "kind"), msg["value"])
	if err != nil {
		out["error"] = err
		return out
	}
	out["ok"] = true
	if msg["op"] == "validate" {
		out["result"] = map[string]any{"ok": true, "normalized": value}
	} else {
		out["result"] = map[string]any{"value": value}
	}
	return out
}

// DecodeMessage keeps the canonical input raw, including opaque payload order.
func DecodeMessage(raw map[string]json.RawMessage) (map[string]any, error) {
	out := map[string]any{}
	for k, v := range raw {
		if k == "value" || k == "pricing" || k == "usage" {
			out[k] = v
			continue
		}
		var x any
		if err := json.Unmarshal(v, &x); err != nil {
			return nil, fmt.Errorf("%s: %w", k, err)
		}
		out[k] = x
	}
	return out, nil
}

func rt_as_array(v any) *[]any {
	if raw, ok := v.(json.RawMessage); ok {
		var values []json.RawMessage
		err := json.Unmarshal(raw, &values)
		rt_require(err == nil && values != nil, "TypeError", "expected array")
		out := []any{}
		for _, x := range values {
			out = append(out, x)
		}
		return &out
	}
	if a, ok := v.(*[]any); ok {
		return a
	}
	a, ok := v.([]any)
	rt_require(ok, "TypeError", "expected array")
	return &a
}
func rt_array_or_string(v any) *[]any {
	if s, ok := rt_materialize(v).(string); ok {
		a := []any{s}
		return &a
	}
	return rt_as_array(v)
}
func rt_is_string(v any) bool { _, ok := rt_materialize(v).(string); return ok }
func rt_is_integer(v any) bool {
	switch n := rt_materialize(v).(type) {
	case int, int64:
		return true
	case json.Number:
		return !strings.ContainsAny(string(n), ".eE")
	}
	return false
}
func rt_integer_add(a, b any) any {
	x, y := numeric(a), numeric(b)
	rt_require(x.IsInt() && y.IsInt(), "TypeError", "integer addition requires integers")
	return json.Number(new(big.Int).Add(x.Num(), y.Num()).String())
}
func rt_integer_subtract(a, b any) any {
	x, y := numeric(a), numeric(b)
	rt_require(x.IsInt() && y.IsInt(), "TypeError", "integer subtraction requires integers")
	return json.Number(new(big.Int).Sub(x.Num(), y.Num()).String())
}
func doubleValue(value any) float64 {
	result, _ := numeric(value).Float64()
	rt_require(!math.IsInf(result, 0), "ValueError", "number exceeds finite float range")
	return result
}
func doubleResult(value float64) any {
	rt_require(!math.IsNaN(value) && !math.IsInf(value, 0), "ValueError", "arithmetic result must be finite")
	// Materialize each double before the next operation, preserving IEEE-754 order.
	text := strconv.FormatFloat(value, 'g', -1, 64)
	if !strings.ContainsAny(text, ".eE") {
		text += ".0"
	}
	return json.Number(text)
}
func rt_float_add(a, b any) any      { return doubleResult(doubleValue(a) + doubleValue(b)) }
func rt_float_multiply(a, b any) any { return doubleResult(doubleValue(a) * doubleValue(b)) }
func rt_float_divide(a, b any) any   { return doubleResult(doubleValue(a) / doubleValue(b)) }
func rt_number_eq(a, b any) bool     { return numeric(a).Cmp(numeric(b)) == 0 }
func rt_copy_object(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}
func rt_remove(m map[string]any, k string) { delete(m, k) }
func rt_is_false(v any) bool               { b, ok := rt_materialize(v).(bool); return ok && !b }
func rt_object_keys(m map[string]any) *[]any {
	a := []any{}
	for k := range m {
		a = append(a, k)
	}
	return &a
}
func rt_is_object(v any) bool { m, ok := rt_materialize(v).(map[string]any); return ok && m != nil }
func rt_checked_json(v any) any {
	if err := strictJSON(v); err != nil {
		panic(err)
	}
	return v
}
func rt_json_equal(a, b any) bool { return reflect.DeepEqual(rt_materialize(a), rt_materialize(b)) }
func rt_strip_whitespace(value string) string {
	return strings.TrimFunc(value, func(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) })
}
func rt_json_parse_result(value string) map[string]any {
	raw := json.RawMessage(value)
	if strictRawJSON(raw) != nil {
		return map[string]any{"ok": false}
	}
	return map[string]any{"ok": true, "value": raw}
}
func rt_join_strings(values *[]any, separator string) string {
	stringsToJoin := make([]string, len(*values))
	for i, v := range *values {
		stringsToJoin[i] = rt_string_value(v)
	}
	return strings.Join(stringsToJoin, separator)
}

// Quote canonical JSON strings without HTML or non-ASCII escaping. This also
// avoids changing literal backslash-u sequences while rendering Unicode.
func compactJSONString(value string) string {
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

func rt_json_encode_compact(value any) string {
	if err := strictJSON(value); err != nil {
		panic(err)
	}
	return compactJSONValue(value)
}
func compactJSONValue(value any) string {
	if rt_is_object(value) {
		object := rt_as_object(value)
		entries := []string{}
		for _, rawKey := range *rt_json_keys(value) {
			key := rt_string_value(rawKey)
			entries = append(entries, compactJSONString(key)+":"+compactJSONValue(object[key]))
		}
		return "{" + strings.Join(entries, ",") + "}"
	}
	if rt_is_array(value) {
		entries := []string{}
		for _, item := range *rt_as_array(value) {
			entries = append(entries, compactJSONValue(item))
		}
		return "[" + strings.Join(entries, ",") + "]"
	}
	scalar := rt_materialize(value)
	if str, ok := scalar.(string); ok {
		return compactJSONString(str)
	}
	wire, err := json.Marshal(scalar)
	rt_require(err == nil, "ValueError", "invalid JSON scalar")
	return string(wire)
}
func rt_string_length(s string) int  { return utf8.RuneCountInString(s) }
func rt_integer_equal(a, b int) bool { return a == b }
func rt_modulo(a, b int) int         { return a % b }
func rt_regex_match(s, p string) bool {
	r, err := regexp.Compile(p)
	rt_require(err == nil, "ValueError", "invalid regex")
	return r.MatchString(s)
}
func rt_without_whitespace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) {
			return -1
		}
		return r
	}, s)
}

func rt_is_array(v any) bool {
	switch rt_materialize(v).(type) {
	case []any, *[]any:
		return true
	}
	return false
}

// json_text supplies legacy scalar/list-to-text reads using Python's value spelling.
func quoteValue(s string) string {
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
func valueText(v any, nested bool) string {
	if raw, ok := v.(json.RawMessage); ok && len(bytes.TrimSpace(raw)) > 0 && bytes.TrimSpace(raw)[0] == '{' {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.Token()
		fields := []string{}
		for d.More() {
			key, _ := d.Token()
			var child json.RawMessage
			d.Decode(&child)
			fields = append(fields, quoteValue(key.(string))+": "+valueText(child, true))
		}
		return "{" + strings.Join(fields, ", ") + "}"
	}
	if rt_is_array(v) {
		a := rt_as_array(v)
		parts := []string{}
		for _, x := range *a {
			parts = append(parts, valueText(x, true))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	switch x := rt_materialize(v).(type) {
	case nil:
		return "None"
	case bool:
		if x {
			return "True"
		}
		return "False"
	case string:
		if nested {
			return quoteValue(x)
		}
		return x
	case json.Number:
		if !strings.ContainsAny(string(x), ".eE") {
			return string(x)
		}
		f, _ := strconv.ParseFloat(string(x), 64)
		format := byte('g')
		if math.Abs(f) >= 1e-4 && math.Abs(f) < 1e16 || f == 0 {
			format = 'f'
		}
		s := strconv.FormatFloat(f, format, -1, 64)
		if !strings.ContainsAny(s, ".eE") {
			s += ".0"
		}
		return s
	case map[string]any:
		parts := []string{}
		for k, v := range x {
			parts = append(parts, quoteValue(k)+": "+valueText(v, true))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	default:
		return fmt.Sprint(x)
	}
}
func rt_json_text(v any) string    { return valueText(v, false) }
func rt_lowercase(s string) string { return strings.ToLower(s) }
func rt_regex_fullmatch(s, p string) bool {
	r, err := regexp.Compile(p)
	rt_require(err == nil, "ValueError", "invalid regex")
	m := r.FindStringIndex(s)
	return m != nil && m[0] == 0 && m[1] == len(s)
}
func rt_is_number(v any) bool {
	switch rt_materialize(v).(type) {
	case int, int64, float64, json.Number:
		return true
	}
	return false
}
func rt_json_keys(v any) *[]any {
	if raw, ok := v.(json.RawMessage); ok {
		rt_as_object(raw)
		d := json.NewDecoder(bytes.NewReader(raw))
		d.Token()
		a := []any{}
		for d.More() {
			key, _ := d.Token()
			var item json.RawMessage
			d.Decode(&item)
			a = append(a, key)
		}
		return &a
	}
	return rt_object_keys(rt_as_object(v))
}
func rt_truthy(v any) bool {
	switch x := rt_materialize(v).(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case *[]any:
		return len(*x) > 0
	case map[string]any:
		return len(x) > 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	case json.Number:
		return numeric(x).Sign() != 0
	}
	return true
}
