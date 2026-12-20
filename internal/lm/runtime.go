// Generic LMIR intrinsics and public facade. No routing decisions here.
package lm

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"time"
)

func rt_replace(s, a, b string) string { return strings.ReplaceAll(s, a, b) }
func rt_lookup(m map[string]any, k, fallback string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return fallback
}
func rt_field(v any, k string) string {
	if m, ok := v.(map[string]any); ok {
		s, _ := rt_materialize(m[k]).(string)
		return s
	}
	return ""
}
func rt_items(v any, k string) *[]any {
	if m, ok := v.(map[string]any); ok {
		if a, ok := m[k].([]any); ok {
			return &a
		}
	}
	return rt_arr()
}
func rt_before(s, sep string) string         { h, _, _ := strings.Cut(s, sep); return h }
func rt_after(s, sep string) string          { _, t, _ := strings.Cut(s, sep); return t }
func rt_contains(s, sub string) bool         { return strings.Contains(s, sub) }
func rt_starts(s, sub string) bool           { return strings.HasPrefix(s, sub) }
func rt_has(m map[string]any, k string) bool { _, ok := m[k]; return ok }
func rt_eq(a, b string) bool                 { return a == b }
func rt_both(a, b bool) bool                 { return a && b }
func rt_either(a, b bool) bool               { return a || b }
func rt_negate(a bool) bool                  { return !a }
func rt_member(a *[]any, v any) bool {
	for _, x := range *a {
		if reflect.DeepEqual(x, v) {
			return true
		}
	}
	return false
}
func rt_append(a *[]any, v any) { *a = append(*a, v) }
func rt_length(a *[]any) int    { return len(*a) }
func rt_nonempty(a *[]any) bool { return len(*a) > 0 }
func rt_gt(a, b int) bool       { return a > b }
func rt_choose(c bool, a, b *[]any) *[]any {
	if c {
		return a
	}
	return b
}
func rt_at(a *[]any, i int) any { return (*a)[i] }
func rt_obj(args ...any) map[string]any {
	out := map[string]any{}
	for i := 0; i < len(args); i += 2 {
		out[args[i].(string)] = args[i+1]
	}
	return out
}
func rt_arr() *[]any                      { a := []any{}; return &a }
func rt_concat(args ...string) string     { return strings.Join(args, "") }
func rt_table(name string) map[string]any { return tables[name].(map[string]any) }
func rt_rows(name string) *[]any          { a := tables[name].([]any); return &a }
func decodeTables(s string) map[string]any {
	var t map[string]any
	if err := json.Unmarshal([]byte(s), &t); err != nil {
		panic(err)
	}
	return t
}

type Resolution struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Source   string `json:"source"`
}
type Error struct {
	Kind             ErrorKind            `json:"type"`
	Type             string               `json:"-"`
	Code             string               `json:"code"`
	Message          string               `json:"message"`
	Provider         *string              `json:"provider,omitempty"`
	ProviderCode     *string              `json:"provider_code,omitempty"`
	Status           *json.Number         `json:"status,omitempty"`
	RequestID        *string              `json:"request_id,omitempty"`
	RetryAfter       *float64             `json:"retry_after,omitempty"`
	Model            string               `json:"model"`
	Providers        []string             `json:"providers,omitempty"`
	Feature          *string              `json:"feature,omitempty"`
	Path             string               `json:"path,omitempty"`
	LockPath         string               `json:"lock_path,omitempty"`
	EnvKeys          []string             `json:"env_keys,omitempty"`
	CredentialHint   *string              `json:"credential_hint,omitempty"`
	CredentialOrigin *string              `json:"credential_origin,omitempty"`
	Reason           *string              `json:"reason,omitempty"`
	Stage            *string              `json:"stage,omitempty"`
	CommitState      *string              `json:"commit_state,omitempty"`
	Recovery         *string              `json:"recovery,omitempty"`
	Operation        *string              `json:"operation,omitempty"`
	InstanceID       *string              `json:"instance_id,omitempty"`
	MethodID         *string              `json:"method_id,omitempty"`
	AttemptID        *string              `json:"attempt_id,omitempty"`
	ConnectionID     *string              `json:"connection_id,omitempty"`
	StreamAssembly   *StreamAssemblyInfo  `json:"-"`
	CollectionLimit  *CollectionLimitInfo `json:"-"`
	rateLimitHeaders map[string][]string
}

// StreamAssemblyInfo retains the already assembled native response. It is a
// runtime attachment, excluded from error JSON and incidental diagnostics.
type StreamAssemblyInfo struct {
	Partial   *Response
	PartIndex *json.Number
}

func (v StreamAssemblyInfo) String() string   { return "StreamAssemblyInfo(<runtime attachment>)" }
func (v StreamAssemblyInfo) GoString() string { return v.String() }

// ErrorOptions is native metadata adaptation. Shared IR owns defaults,
// validation, retry-hint acceptance, and diagnostic filtering.
type ErrorOptions struct {
	Code, Provider, ProviderCode, RequestID, Feature                                               *string
	Status                                                                                         *json.Number
	RetryAfter                                                                                     *float64
	RateLimitHeaders                                                                               map[string][]string
	Model                                                                                          string
	Providers                                                                                      []string
	Path, LockPath                                                                                 string
	EnvKeys                                                                                        []string
	CredentialHint, CredentialOrigin                                                               *string
	Reason, Stage, CommitState, Recovery, Operation, InstanceID, MethodID, AttemptID, ConnectionID *string
	StreamAssembly                                                                                 *StreamAssemblyInfo
	CollectionLimit                                                                                *CollectionLimitInfo
}

func errorMetadata(kind ErrorKind, message string, options ErrorOptions) (map[string]any, error) {
	var partIndex *json.Number
	if options.StreamAssembly != nil {
		partIndex = options.StreamAssembly.PartIndex
	}
	input := map[string]any{"message": message, "code": options.Code, "provider": options.Provider,
		"provider_code": options.ProviderCode, "status": options.Status, "request_id": options.RequestID,
		"rate_limit_headers": options.RateLimitHeaders, "model": options.Model, "providers": options.Providers,
		"feature": options.Feature, "path": options.Path, "lock_path": options.LockPath, "env_keys": options.EnvKeys, "credential_hint": options.CredentialHint, "credential_origin": options.CredentialOrigin, "reason": options.Reason, "stage": options.Stage, "commit_state": options.CommitState, "recovery": options.Recovery, "operation": options.Operation, "instance_id": options.InstanceID, "method_id": options.MethodID, "attempt_id": options.AttemptID, "connection_id": options.ConnectionID, "stream_attachment": options.StreamAssembly != nil, "part_index": partIndex}
	input["collection_attachment"] = options.CollectionLimit != nil
	if info := options.CollectionLimit; info != nil {
		input["limit"] = info.Limit
		input["maximum"] = info.Maximum
		if info.RetainedBytes != nil {
			input["retained_bytes"] = info.RetainedBytes
		}
		input["retained_events"] = len(info.PartialEvents)
		input["has_rejected_event"] = info.RejectedEvent != nil
	}
	var retry any
	if options.RetryAfter != nil {
		retry = *options.RetryAfter
	}
	return callNativeResult(input, func(value any) lmResult[map[string]any] {
		return PublicErrorMetadata(string(kind), value, lmJSONF64(retry), canonicalRateLimitHeaders)
	})
}
func NewError(kind ErrorKind, message string, options ErrorOptions) (*Error, error) {
	metadata, err := errorMetadata(kind, message, options)
	if err != nil {
		return nil, err
	}
	return errorFromMetadataAttached(kind, metadata, options.StreamAssembly, options.CollectionLimit)
}
func errorFromMetadata(kind ErrorKind, metadata map[string]any) (*Error, error) {
	return errorFromMetadataAttached(kind, metadata, nil, nil)
}
func errorFromMetadataAttached(kind ErrorKind, metadata map[string]any, stream *StreamAssemblyInfo, collection *CollectionLimitInfo) (*Error, error) {
	wire, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	result := &Error{Kind: kind, Type: string(kind)}
	decoded := struct {
		*Error
		Headers        map[string][]string `json:"rate_limit_headers"`
		PartIndex      *json.Number        `json:"part_index"`
		Limit          *string             `json:"limit"`
		Maximum        *json.Number        `json:"maximum"`
		RetainedBytes  *json.Number        `json:"retained_bytes"`
		RetainedEvents json.Number         `json:"retained_events"`
	}{Error: result}
	if err = json.Unmarshal(wire, &decoded); err != nil {
		return nil, err
	}
	result.rateLimitHeaders = decoded.Headers
	if stream != nil || decoded.PartIndex != nil {
		info := StreamAssemblyInfo{}
		if stream != nil {
			info = *stream
		}
		info.PartIndex = decoded.PartIndex
		result.StreamAssembly = &info
	}
	if collection != nil || decoded.RetainedBytes != nil {
		info, err := captureCollectionInfo(collection)
		if err != nil {
			return nil, err
		}
		info.Limit = decoded.Limit
		info.Maximum = decoded.Maximum
		info.RetainedBytes = decoded.RetainedBytes
		info.RetainedEvents = decoded.RetainedEvents
		result.CollectionLimit = info
	}
	return result, nil
}

// Ordered pairs preserve duplicates and arrival order across header name casing.
// These methods return a new error; the original and its body metadata stay intact.
func (e *Error) WithHTTPResponseAt(headers [][2]string, now time.Time) (*Error, error) {
	return e.withHTTPResponse(headers, func(metadata map[string]any, raw any) lmResult[map[string]any] {
		return PublicErrorHttpAt(string(e.Kind), metadata, lmJSONF64(metadata["retry_after"]), raw, nativeInstant(now), canonicalRateLimitHeaders)
	})
}
func (e *Error) WithHTTPResponseWithClock(headers [][2]string, clock Clock) (*Error, error) {
	return e.withHTTPResponse(headers, func(metadata map[string]any, raw any) lmResult[map[string]any] {
		return PublicErrorHttp(string(e.Kind), metadata, lmJSONF64(metadata["retry_after"]), raw, nativeClockSource{clock}, canonicalRateLimitHeaders)
	})
}
func (e *Error) WithHTTPResponse(headers [][2]string) (*Error, error) {
	return e.WithHTTPResponseWithClock(headers, ClockFunc(time.Now))
}
func (e *Error) withHTTPResponse(headers [][2]string, call func(map[string]any, any) lmResult[map[string]any]) (*Error, error) {
	if e == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "error must be non-nil"}
	}
	metadata, err := errorMetadata(e.Kind, e.Message, e.nativeOptions())
	if err != nil {
		return nil, err
	}
	pairs := make([]any, 0, len(headers))
	for _, header := range headers {
		pairs = append(pairs, []any{header[0], header[1]})
	}
	updated, err := callNativeResult(pairs, func(raw any) lmResult[map[string]any] { return call(metadata, raw) })
	if err != nil {
		return nil, err
	}
	return errorFromMetadataAttached(e.Kind, updated, e.StreamAssembly, e.CollectionLimit)
}
func (e *Error) nativeOptions() ErrorOptions {
	return ErrorOptions{Code: &e.Code, Provider: e.Provider, ProviderCode: e.ProviderCode, Status: e.Status, RequestID: e.RequestID, RetryAfter: e.RetryAfter, RateLimitHeaders: e.rateLimitHeaders, Model: e.Model, Providers: e.Providers, Feature: e.Feature, Path: e.Path, LockPath: e.LockPath, EnvKeys: e.EnvKeys, CredentialHint: e.CredentialHint, CredentialOrigin: e.CredentialOrigin, Reason: e.Reason, Stage: e.Stage, CommitState: e.CommitState, Recovery: e.Recovery, Operation: e.Operation, InstanceID: e.InstanceID, MethodID: e.MethodID, AttemptID: e.AttemptID, ConnectionID: e.ConnectionID, StreamAssembly: e.StreamAssembly, CollectionLimit: e.CollectionLimit}
}
func (e *Error) WithCredentialHint(hint string) (*Error, error) {
	return e.withCredentialContext(hint, "", true)
}
func (e *Error) WithCredentialOrigin(origin string) (*Error, error) {
	return e.withCredentialContext("", origin, false)
}
func (e *Error) withCredentialContext(hint, origin string, replace bool) (*Error, error) {
	if e == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "error must be non-nil"}
	}
	metadata, err := errorMetadata(e.Kind, e.Message, e.nativeOptions())
	if err != nil {
		return nil, err
	}
	updated, err := callNativeResult([]any{hint, origin}, func(raw any) lmResult[map[string]any] {
		return PublicErrorCredentialContext(string(e.Kind), metadata, hint, origin, replace)
	})
	if err != nil {
		return nil, err
	}
	return errorFromMetadataAttached(e.Kind, updated, e.StreamAssembly, e.CollectionLimit)
}

var errorDialects = routingStringMap(rt_table("provider_error_dialects"))
var errorModelForms = *rt_rows("model_not_found_forms")
var errorAuthForms = *rt_rows("auth_failed_forms")

func normalizeProviderError(input any) (map[string]any, error) {
	return callNativeResult(input, func(value any) lmResult[map[string]any] {
		return PublicNormalizeError(value, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	})
}

// NormalizeError parses an HTTP error body without sending a request or reading a clock.
func NormalizeError(provider string, status int, body string) (*Error, error) {
	metadata, err := normalizeProviderError(map[string]any{"provider": provider, "status": status, "body_text": body})
	if err != nil {
		return nil, err
	}
	return errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
}
func normalizeErrorVet(msg map[string]any) map[string]any {
	result, err := normalizeProviderError(msg)
	out := map[string]any{"id": msg["id"], "ok": err == nil}
	if err != nil {
		failure := err.(*ValidationError)
		out["error"] = map[string]any{"type": failure.Type, "message": failure.Message}
	} else {
		out["result"] = result
	}
	return out
}

// Return a defensive copy: callers cannot rewrite retained HTTP evidence.
func (e *Error) RateLimitHeaders() map[string][]string {
	out := map[string][]string{}
	if e != nil {
		for name, values := range e.rateLimitHeaders {
			out[name] = append([]string(nil), values...)
		}
	}
	return out
}
func (e *Error) Error() string {
	if e == nil {
		return "<nil>"
	}
	metadata, err := errorMetadata(e.Kind, e.Message, e.nativeOptions())
	if err != nil {
		return e.Message
	}
	display := PublicErrorDisplay(string(e.Kind), metadata)
	if display.Failure != nil {
		return e.Message
	}
	return display.Value
}
func (e *Error) Retryable() bool         { return e != nil && e.Kind.Retryable() }
func (e *Error) IsA(kind ErrorKind) bool { return e != nil && e.Kind.IsA(kind) }

// RoutingError and Type retain the experimental routing API's source spelling.
// New code uses errors.As into *Error and its checked ErrorKind.
type RoutingError = Error

func decodeResult(raw map[string]any) (Resolution, error) {
	if e, ok := raw["error"]; ok {
		data, _ := json.Marshal(e)
		var result Error
		if err := json.Unmarshal(data, &result); err != nil {
			return Resolution{}, err
		}
		failure, err := NewError(result.Kind, result.Message, ErrorOptions{Code: &result.Code, Model: result.Model, Providers: result.Providers})
		if err != nil {
			return Resolution{}, err
		}
		return Resolution{}, failure
	}
	return Resolution{rt_field(raw, "provider"), rt_field(raw, "model"), rt_field(raw, "source")}, nil
}
func ResolveModel(model string, catalog []ModelInfo) (Resolution, error) {
	a := []any{}
	for _, m := range catalog {
		aliases := []any{}
		for _, v := range m.Aliases {
			aliases = append(aliases, v)
		}
		a = append(a, map[string]any{"id": m.ID, "provider": m.Provider, "aliases": aliases})
	}
	// A nil catalog is none supplied; an empty one is searched and matches nothing.
	return decodeResult(lm_resolve_model_explained(model, &a, catalog != nil, routingTables))
}
func ResolveOpenAIChatModel(model string) (Resolution, error) {
	return decodeResult(lm_resolve_openai_chat_model(model))
}

// Vet serves the contract JSONL protocol; unsupported operations fail explicitly.
func Vet(msg map[string]any) map[string]any {
	if msg["op"] == "explain_auth" {
		return explainAuthVet(msg)
	}
	if msg["op"] == "normalize_error" {
		return normalizeErrorVet(msg)
	}
	if msg["op"] == "estimate_cost" {
		return estimateVet(msg)
	}
	if msg["op"] == "serde_roundtrip" || msg["op"] == "validate" {
		return serdeVet(msg)
	}
	out := map[string]any{"id": msg["id"], "ok": false}
	var result map[string]any
	if msg["op"] != "resolve_model" && msg["op"] != "resolve_openai_chat_model" {
		out["error"] = map[string]any{"type": "UnsupportedFeatureError", "code": "unsupported_feature", "message": fmt.Sprint("unsupported operation: ", msg["op"])}
		return out
	}
	model, valid := msg["model"].(string)
	if !valid {
		out["error"] = map[string]any{"type": "TypeError", "message": "model must be a string"}
		return out
	}
	switch msg["op"] {
	case "resolve_model":
		result = lm_resolve_model(model, rt_items(msg, "catalog"))
	case "resolve_openai_chat_model":
		result = lm_resolve_openai_chat_model(model)
	default:
		out["error"] = map[string]any{"type": "UnsupportedFeatureError", "code": "unsupported_feature", "message": fmt.Sprint("unsupported operation: ", msg["op"])}
		return out
	}
	if e, ok := result["error"]; ok {
		out["error"] = e
	} else {
		out["ok"] = true
		out["result"] = result
	}
	return out
}
