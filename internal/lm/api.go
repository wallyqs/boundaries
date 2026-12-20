// Native argument and result adaptation only. All content/role policy is Core.
package lm

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// Version identifies this generated SDK release.
const Version = "0.1.0"

// Clock is an explicit wall-clock capability. Policy never reads time itself.
type Clock interface{ Now() time.Time }
type ClockFunc func() time.Time

func (f ClockFunc) Now() time.Time { return f() }

type nativeClockSource struct{ clock Clock }

func nativeInstant(value time.Time) ClockInstant {
	return ClockInstant{Seconds: big.NewInt(value.Unix()), Nanoseconds: int64(value.Nanosecond())}
}
func nativeExpiry(value *time.Time) ClockInstant {
	if value == nil {
		return ClockInstant{Seconds: big.NewInt(0)}
	}
	return nativeInstant(*value)
}
func (source nativeClockSource) ClockNow() lmResult[ClockInstant] {
	value := reflect.ValueOf(source.clock)
	missing := !value.IsValid()
	if !missing {
		switch value.Kind() {
		case reflect.Ptr, reflect.Func, reflect.Interface, reflect.Map, reflect.Slice:
			missing = value.IsNil()
		}
	}
	if missing {
		return lmResultError[ClockInstant](lmError{"TypeError", "clock must be non-nil"})
	}
	return lmResult[ClockInstant]{Value: nativeInstant(source.clock.Now())}
}

// ClockLocalTimestamp adapts the platform's local civil time without reading Now.
// Callers in Core decide when local-time interpretation is appropriate.
func (source nativeClockSource) ClockLocalTimestamp(value string) lmResult[string] {
	checked := lmTimestampUTC(value)
	if checked.Failure != nil {
		return checked
	}
	if regexp.MustCompile(`(?:[Zz]|[+-][0-9]{2}:[0-9]{2})$`).MatchString(strings.TrimSpace(value)) {
		return checked
	}
	parsed, err := time.ParseInLocation("2006-01-02T15:04:05", strings.TrimSuffix(checked.Value, "Z"), time.Local)
	if err != nil {
		return lmResultError[string](lmError{"ValueError", "invalid local timestamp"})
	}
	utc := parsed.UTC()
	if utc.Year() < 1 || utc.Year() > 9999 {
		return lmResultError[string](lmError{"ValueError", "local timestamp outside supported range"})
	}
	return lmResult[string]{Value: utc.Format("2006-01-02T15:04:05Z")}
}
func credentialExpiredAt(value any, expiry *time.Time, now time.Time) (bool, error) {
	return callNativeResult(value, func(input any) lmResult[bool] {
		return PublicCredentialIsExpiredAt(input, nativeExpiry(expiry), nativeInstant(now))
	})
}
func credentialExpiredWithClock(value any, expiry *time.Time, clock Clock) (bool, error) {
	return callNativeResult(value, func(input any) lmResult[bool] {
		return PublicCredentialIsExpired(input, nativeExpiry(expiry), nativeClockSource{clock})
	})
}
func (v APIKey) IsExpiredAt(now time.Time) (bool, error) { return credentialExpiredAt(v, nil, now) }
func (v BearerToken) IsExpiredAt(now time.Time) (bool, error) {
	return credentialExpiredAt(v, v.ExpiresAt, now)
}
func (v AWSCredentials) IsExpiredAt(now time.Time) (bool, error) {
	return credentialExpiredAt(v, v.ExpiresAt, now)
}
func (v APIKey) IsExpiredWithClock(clock Clock) (bool, error) {
	return credentialExpiredWithClock(v, nil, clock)
}
func (v BearerToken) IsExpiredWithClock(clock Clock) (bool, error) {
	return credentialExpiredWithClock(v, v.ExpiresAt, clock)
}
func (v AWSCredentials) IsExpiredWithClock(clock Clock) (bool, error) {
	return credentialExpiredWithClock(v, v.ExpiresAt, clock)
}
func (v APIKey) IsExpired() (bool, error)         { return v.IsExpiredWithClock(ClockFunc(time.Now)) }
func (v BearerToken) IsExpired() (bool, error)    { return v.IsExpiredWithClock(ClockFunc(time.Now)) }
func (v AWSCredentials) IsExpired() (bool, error) { return v.IsExpiredWithClock(ClockFunc(time.Now)) }

func (v ContinuationDelta) ToState() (ContinuationState, error) {
	return callNative[ContinuationState](v, lm_api_continuation_to_state)
}
func (v CachedPrefix) ID() (*string, error) {
	return projectNative[*string](v, lm_api_cached_prefix_id)
}
func (v CachedPrefix) ExpiresAt() (*string, error) {
	return projectNative[*string](v, lm_api_cached_prefix_expires_at)
}
func (v CachedPrefix) CacheConfig() (CacheConfig, error) {
	return callNative[CacheConfig](v, lm_api_cached_prefix_cache_config)
}
func (v CachedPrefix) Request(messages any, config ...*Config) (Request, error) {
	boxed, err := boxNative(messages, map[nativeVisit]bool{})
	if err != nil {
		return Request{}, err
	}
	var selected *Config
	if len(config) > 0 {
		selected = config[0]
	}
	return callNative[Request](map[string]any{"cached": v, "messages": boxed, "config": selected, "config_count": len(config)}, lm_api_cached_prefix_request)
}
func (v Reasoning) IsOff() (bool, error)   { return projectNative[bool](v, lm_api_reasoning_is_off) }
func (v FileInfo) Ready() (bool, error)    { return projectNative[bool](v, lm_api_file_ready) }
func (v BatchEntry) OK() (bool, error)     { return projectNative[bool](v, lm_api_batch_entry_ok) }
func (v BatchJobInfo) Done() (bool, error) { return projectNative[bool](v, lm_api_batch_job_done) }
func (v VideoJobInfo) Done() (bool, error) { return projectNative[bool](v, lm_api_video_job_done) }

// PartOptions supplies the keyword-only fields shared by simple part factories.
type PartOptions struct{ Continuation []*ContinuationState }

func nativePartOptions(options []PartOptions) []map[string]any {
	out := make([]map[string]any, len(options))
	for i, option := range options {
		out[i] = map[string]any{"continuation": option.Continuation}
	}
	return out
}
func Text(content string, options ...PartOptions) (TextPart, error) {
	return callNative[TextPart](map[string]any{"fields": map[string]any{"text": content}, "options": nativePartOptions(options)}, lm_api_text)
}
func Thinking(content string, options ...PartOptions) (ThinkingPart, error) {
	return callNative[ThinkingPart](map[string]any{"fields": map[string]any{"text": content}, "options": nativePartOptions(options)}, lm_api_thinking)
}
func Refusal(content string, options ...PartOptions) (RefusalPart, error) {
	return callNative[RefusalPart](map[string]any{"fields": map[string]any{"text": content}, "options": nativePartOptions(options)}, lm_api_refusal)
}

type CitationOptions struct {
	URL, Title, Text *string
	Continuation     []*ContinuationState
}

func Citation(options ...CitationOptions) (CitationPart, error) {
	out := make([]map[string]any, len(options))
	for i, option := range options {
		out[i] = map[string]any{"url": option.URL, "title": option.Title, "text": option.Text, "continuation": option.Continuation}
	}
	return callNative[CitationPart](map[string]any{"options": out}, lm_api_citation)
}

type DataOptions struct {
	Probabilities json.RawMessage
	Method        *DataPartMethod
	Continuation  []*ContinuationState
}

func Data(value json.RawMessage, options ...DataOptions) (DataPart, error) {
	out := make([]map[string]any, len(options))
	for i, option := range options {
		out[i] = map[string]any{"probabilities": option.Probabilities, "method": option.Method, "continuation": option.Continuation}
	}
	return callNative[DataPart](map[string]any{"fields": map[string]any{"value": value}, "options": out}, lm_api_data)
}
func ToolCall(id, name string, input json.RawMessage, options ...PartOptions) (ToolCallPart, error) {
	return callNative[ToolCallPart](map[string]any{"fields": map[string]any{"id": id, "name": name, "input": input}, "options": nativePartOptions(options)}, lm_api_tool_call)
}

// ToolCallInfo is an in-memory callback view, not a canonical JSON record.
type ToolCallInfo struct {
	ID, Name string
	Input    json.RawMessage
}
type toolCallInfoFields struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func (v ToolCallInfo) fields() map[string]any {
	fields := map[string]any{"id": v.ID, "name": v.Name}
	if v.Input != nil {
		fields["input"] = v.Input
	}
	return fields
}
func nativeToolCallInfo(value any, normalize func(any) map[string]any) (ToolCallInfo, error) {
	fields, err := callNative[toolCallInfoFields](value, normalize)
	return ToolCallInfo{ID: fields.ID, Name: fields.Name, Input: fields.Input}, err
}
func NewToolCallInfo(value ToolCallInfo) (ToolCallInfo, error) {
	return nativeToolCallInfo(value.fields(), lm_api_tool_call_info)
}
func ToolCallInfoFromPart(value ToolCallPart) (ToolCallInfo, error) {
	boxed, err := boxNative(value, map[nativeVisit]bool{})
	if err != nil {
		return ToolCallInfo{}, err
	}
	return nativeToolCallInfo(boxed, lm_api_tool_call_info_from_part)
}
func (v ToolCallInfo) Validate() error {
	_, err := normalizeNative(v.fields(), lm_api_tool_call_info)
	return err
}
func (v ToolCallInfo) ToPart() (ToolCallPart, error) {
	return callNative[ToolCallPart](v.fields(), lm_api_tool_call_info_to_part)
}
func (v ToolCallInfo) MarshalJSON() ([]byte, error) {
	_, err := normalizeRecord(nil, lm_api_tool_call_info_no_serialization)
	return nil, err
}
func (v *ToolCallInfo) UnmarshalJSON([]byte) error {
	_, err := normalizeRecord(nil, lm_api_tool_call_info_no_serialization)
	return err
}
func (v ToolCallInfo) String() string   { return "ToolCallInfo(<redacted>)" }
func (v ToolCallInfo) GoString() string { return v.String() }

type ToolChoiceOptions struct {
	Mode     *ToolChoiceMode
	Parallel *bool
}

// ToolChoiceFromTools accepts a name, native Tool/ToolValue, or a slice of those.
func ToolChoiceFromTools(allowed any, options ...ToolChoiceOptions) (ToolChoice, error) {
	boxed, err := boxNative(allowed, map[nativeVisit]bool{})
	if err != nil {
		return ToolChoice{}, err
	}
	out := make([]map[string]any, len(options))
	for i, option := range options {
		out[i] = map[string]any{"parallel": option.Parallel}
		if option.Mode != nil {
			out[i]["mode"] = option.Mode
		}
	}
	return callNative[ToolChoice](map[string]any{"allowed": boxed, "options": out}, lm_api_tool_choice_from_tools)
}

// Estimate returns (cost, known), as specified by the canonical API. Invalid
// mutable records panic with ValidationError; EstimateChecked reports the error.
func (v InferencePricing) Estimate(usage Usage) (float64, bool) {
	cost, known, err := v.EstimateChecked(usage)
	if err != nil {
		panic(err)
	}
	return cost, known
}
func (v InferencePricing) EstimateChecked(usage Usage) (float64, bool, error) {
	estimate, err := callNativeResult(map[string]any{"pricing": v, "usage": usage}, PublicEstimateCost)
	return estimate.Cost, estimate.Known, err
}

func estimateVet(msg map[string]any) map[string]any {
	result, err := normalizeRecord(msg, lm_api_estimate_cost)
	out := map[string]any{"id": msg["id"], "ok": err == nil}
	if err != nil {
		e := err.(*ValidationError)
		out["error"] = map[string]any{"type": e.Type, "message": e.Message}
	} else {
		out["result"] = map[string]any{"cost": result["value"]}
	}
	return out
}

// Content helpers accept a string, a native Part/PartValue, or a slice of those.
func UserMessage(content any) (Message, error) {
	return callBoxed[Message](content, lm_api_user_message)
}
func AssistantMessage(content any) (Message, error) {
	return callBoxed[Message](content, lm_api_assistant_message)
}
func DeveloperMessage(content any) (Message, error) {
	return callBoxed[Message](content, lm_api_developer_message)
}

type ToolResultOptions struct {
	Name         *string
	IsError      bool
	Continuation []*ContinuationState
}

func ToolResult(id string, content any, options ...ToolResultOptions) (ToolResultPart, error) {
	boxed, err := boxNative(content, map[nativeVisit]bool{})
	if err != nil {
		return ToolResultPart{}, err
	}
	opts := make([]any, len(options))
	for i, v := range options {
		opts[i] = map[string]any{"name": v.Name, "is_error": v.IsError, "continuation": v.Continuation}
	}
	return callNative[ToolResultPart](map[string]any{"id": id, "content": boxed, "options": opts}, lm_api_tool_result)
}

// ToolMessage answers one call. Use ToolResultsMessage for multiple results or
// ToolResult options such as IsError; the ordered slice preserves call order.
func ToolMessage(id string, output any) (Message, error) {
	results, err := boxNative(id, map[nativeVisit]bool{})
	if err != nil {
		return Message{}, err
	}
	boxed, err := boxNative(output, map[nativeVisit]bool{})
	if err != nil {
		return Message{}, err
	}
	return callNative[Message](map[string]any{"results": results, "output": boxed}, lm_api_tool_message)
}
func ToolResultsMessage(results ...ToolResultPart) (Message, error) {
	boxed, err := boxNative(results, map[nativeVisit]bool{})
	if err != nil {
		return Message{}, err
	}
	return callNative[Message](map[string]any{"results": boxed, "output": map[string]any{"kind": "null"}}, lm_api_tool_message)
}

// System produces the canonical string/parts representation for Request.System.
func System(content any) (json.RawMessage, error) {
	out, err := callBoxed[struct {
		Value json.RawMessage `json:"value"`
	}](content, lm_api_system)
	return out.Value, err
}

// PartsOf returns matching original variants in message order. Pointer selectors
// retain record identity; value selectors copy the struct and retain its payloads.
func PartsOf[T PartValue](message Message) ([]T, error) {
	positions, err := projectNative[[]int](map[string]any{"message": message, "tags": nativeSelectorTags[T](nativePartVariants())}, lm_api_message_parts_of)
	if err != nil {
		return nil, err
	}
	out := make([]T, 0, len(positions))
	for _, position := range positions {
		part, err := nativeSelected[T](message.Parts[position].Value())
		if err != nil {
			return nil, err
		}
		out = append(out, part)
	}
	return out, nil
}

// First returns the first matching variant and whether one was present.
func First[T PartValue](message Message) (out T, found bool, err error) {
	position, err := projectNative[*int](map[string]any{"message": message, "tags": nativeSelectorTags[T](nativePartVariants())}, lm_api_message_first)
	if err != nil || position == nil {
		return out, false, err
	}
	out, err = nativeSelected[T](message.Parts[*position].Value())
	return out, err == nil, err
}

// Text distinguishes absent text (nil) from an explicitly empty text part.
// Projections revalidate records because Go callers can mutate native fields.
func (v Message) Text() (*string, error) {
	return projectNative[*string](v, lm_api_message_text)
}
func (v Response) Text() (*string, error) {
	return projectNative[*string](v, lm_api_response_text)
}
func (v Response) ToolCalls() ([]*ToolCallPart, error) {
	return projectNative[[]*ToolCallPart](v, lm_api_response_tool_calls)
}
func (v Response) Citations() ([]*CitationPart, error) {
	return projectNative[[]*CitationPart](v, lm_api_response_citations)
}

// ParseJSON returns exact JSON; a valid null is the bytes "null", not an error.
// An optional default is returned as supplied if the response is not JSON.
func (v Response) ParseJSON(defaultValue ...json.RawMessage) (json.RawMessage, error) {
	out, err := callNative[map[string]json.RawMessage](map[string]any{"response": v, "default_count": len(defaultValue)}, lm_api_response_parse_json)
	if err != nil {
		return nil, err
	}
	return nativeResultOr(out, "value", defaultValue), nil
}
func (v Response) JSON() (json.RawMessage, error) {
	return projectNative[json.RawMessage](v, lm_api_response_json)
}
func (v Response) Data() (json.RawMessage, error) {
	return projectNative[json.RawMessage](v, lm_api_response_data)
}
func (v Response) Probabilities() (json.RawMessage, error) {
	return projectNative[json.RawMessage](v, lm_api_response_probabilities)
}
func (v Response) Method() (*DataPartMethod, error) {
	return projectNative[*DataPartMethod](v, lm_api_response_method)
}

// Expected returns the measured weighted level, or known=false for a missing
// distribution or nonnumeric labels. Invalid mutable records return an error.
func (v Response) Expected(field string) (float64, bool, error) {
	value, err := projectNative[*float64](map[string]any{"response": v, "field": field}, lm_api_response_expected)
	if err != nil || value == nil {
		return 0, false, err
	}
	return *value, true, nil
}

// MediaOptions selects one media address. Data accepts a base64/data-URI string
// or []byte, which is encoded at the native boundary. Path is never opened.
type MediaOptions struct {
	URL, FileID, Path, MediaType *string
	Data                         any
	Continuation                 []*ContinuationState
}
type ImageOptions struct {
	URL, FileID, Path, MediaType *string
	Data                         any
	Detail                       *ImagePartDetail
	Continuation                 []*ContinuationState
}

func mediaOptionsInput(options []MediaOptions) map[string]any {
	out := make([]map[string]any, len(options))
	for i, option := range options {
		out[i] = map[string]any{"url": option.URL, "file_id": option.FileID, "path": option.Path, "media_type": option.MediaType, "data": option.Data, "continuation": option.Continuation}
	}
	return map[string]any{"options": out}
}
func Image(options ...ImageOptions) (ImagePart, error) {
	out := make([]map[string]any, len(options))
	for i, option := range options {
		out[i] = map[string]any{"url": option.URL, "file_id": option.FileID, "path": option.Path, "media_type": option.MediaType, "data": option.Data, "detail": option.Detail, "continuation": option.Continuation}
	}
	return callNative[ImagePart](map[string]any{"options": out}, lm_api_image)
}
func Audio(options ...MediaOptions) (AudioPart, error) {
	return callNative[AudioPart](mediaOptionsInput(options), lm_api_audio)
}
func Video(options ...MediaOptions) (VideoPart, error) {
	return callNative[VideoPart](mediaOptionsInput(options), lm_api_video)
}
func Document(options ...MediaOptions) (DocumentPart, error) {
	return callNative[DocumentPart](mediaOptionsInput(options), lm_api_document)
}
func Binary(options ...MediaOptions) (BinaryPart, error) {
	return callNative[BinaryPart](mediaOptionsInput(options), lm_api_binary)
}

// CredentialProvider supplies a fresh native credential or string on each call.
// Errors are sanitized at the capability boundary; providers own their caching.
type CredentialProvider interface{ ProvideCredential() (any, error) }
type CredentialProviderFunc func() (any, error)

func (f CredentialProviderFunc) ProvideCredential() (any, error) { return f() }

// ContextCredentialProvider is a CredentialProvider that can also take the
// request's context: a request resolving its credential calls it with that
// context, so a renewal it starts ends with the request (a managed
// connection's renewal does). ProvideCredential remains the context-free call.
type ContextCredentialProvider interface {
	CredentialProvider
	ProvideCredentialContext(ctx context.Context) (any, error)
}

// credentialContextError is a credential failure that happened after the
// request's context ended: errors.Is matches the context's error, errors.As
// still finds the SDK error.
type credentialContextError struct{ failure, done error }

func (e *credentialContextError) Error() string   { return e.failure.Error() }
func (e *credentialContextError) Unwrap() []error { return []error{e.failure, e.done} }

// requestCredential is one request's view of a credential provider. The build
// invokes it where it always has (after every refusal, once per request,
// AUTH-2), with the request's context when the provider takes one. The build
// still sanitizes the failure it sees; the SDK's own error is kept here (a
// cloud chain's AuthError with its provenance, a managed renewal's
// AuthOperationError) so the request can report it as raised.
type requestCredential struct {
	ctx     context.Context
	inner   CredentialProvider
	failure error
}

func newRequestCredential(ctx context.Context, credential any) *requestCredential {
	provider, ok := credential.(CredentialProvider)
	if !ok {
		return nil
	}
	if value := reflect.ValueOf(provider); !value.IsValid() || ((value.Kind() == reflect.Ptr || value.Kind() == reflect.Func || value.Kind() == reflect.Interface) && value.IsNil()) {
		return nil
	}
	return &requestCredential{ctx: ctx, inner: provider}
}
func (r *requestCredential) ProvideCredential() (any, error) {
	var raw any
	var err error
	if aware, ok := r.inner.(ContextCredentialProvider); ok {
		raw, err = aware.ProvideCredentialContext(r.ctx)
	} else {
		raw, err = r.inner.ProvideCredential()
	}
	if err != nil {
		var native *Error
		var validation *ValidationError
		if errors.As(err, &native) {
			r.failure = native
		} else if errors.As(err, &validation) {
			r.failure = validation
		}
		if r.failure != nil && r.ctx.Err() != nil {
			r.failure = &credentialContextError{failure: r.failure, done: r.ctx.Err()}
		}
	}
	return raw, err
}

// reported is the build's error, or the provider's own SDK error when the
// build failed because the provider did.
func (r *requestCredential) reported(err error) error {
	if err != nil && r != nil && r.failure != nil {
		return r.failure
	}
	return err
}

type nativeCredentialSource struct{ provider CredentialProvider }

func (source nativeCredentialSource) CredentialProvide() (result lmResult[any]) {
	failure := func() lmResult[any] { return lmResultError[any](lmError{"ValueError", "credential provider failed"}) }
	defer func() {
		if recover() != nil {
			result = failure()
		}
	}()
	value := reflect.ValueOf(source.provider)
	if !value.IsValid() {
		return failure()
	}
	switch value.Kind() {
	case reflect.Ptr, reflect.Func, reflect.Interface:
		if value.IsNil() {
			return failure()
		}
	}
	raw, err := source.provider.ProvideCredential()
	if err != nil {
		return failure()
	}
	input, err := nativeJSONInput(raw, map[nativeVisit]bool{})
	if err != nil {
		return failure()
	}
	if strictJSON(input) != nil {
		return failure()
	}
	return lmResult[any]{Value: input}
}
func credentialResult(result lmResult[map[string]any]) (Credential, error) {
	if result.Failure != nil {
		return Credential{}, &ValidationError{Type: result.Failure.Type, Message: result.Failure.Message}
	}
	wire, err := json.Marshal(result.Value)
	if err != nil {
		return Credential{}, err
	}
	var credential Credential
	err = json.Unmarshal(wire, &credential)
	return credential, err
}

// CoerceCredential accepts a string, native credential, or canonical credential object.
func CoerceCredential(value any) (Credential, error) {
	canonical, err := callNativeResult(value, PublicCoerceCredential)
	if err != nil {
		return Credential{}, err
	}
	return credentialResult(lmResult[map[string]any]{Value: canonical})
}

// ResolveCredential invokes the provider exactly once and never caches its result.
func ResolveCredential(provider CredentialProvider) (Credential, error) {
	return credentialResult(PublicResolveCredential(nativeCredentialSource{provider}))
}

func SelectAuthScheme(value any, schemes []string) (string, error) {
	input, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err != nil {
		return "", err
	}
	if err = strictJSON(input); err != nil {
		return "", err
	}
	offered := make([]any, 0, len(schemes))
	for _, scheme := range schemes {
		offered = append(offered, scheme)
	}
	selected, err := callNativeResult(offered, func(raw any) lmResult[string] { return PublicSelectAuthScheme(input, raw) })
	if failure, ok := err.(*ValidationError); ok && failure.Type == "NotConfiguredError" {
		e, _ := NewError(NotConfiguredError, failure.Message, ErrorOptions{})
		return "", e
	}
	return selected, err
}

// AuthFields is a secret-bearing projection. Inspectors redact its values;
// Headers/Query are explicit access for request builders. SigV4 still needs signing.
type AuthFields struct {
	Scheme          string            `json:"scheme"`
	Headers         map[string]string `json:"headers"`
	Query           map[string]string `json:"query"`
	RequiresSigning bool              `json:"requires_signing"`
}

func (v AuthFields) String() string   { return "AuthFields(<redacted>)" }
func (v AuthFields) GoString() string { return v.String() }
func BuildAuthFields(value any, schemes []string, apiKeyHeader string) (AuthFields, error) {
	input, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err != nil {
		return AuthFields{}, err
	}
	if err = strictJSON(input); err != nil {
		return AuthFields{}, err
	}
	offered := make([]any, 0, len(schemes))
	for _, scheme := range schemes {
		offered = append(offered, scheme)
	}
	raw := map[string]any{"schemes": offered, "header": apiKeyHeader}
	canonical, err := callNativeResult(raw, func(raw any) lmResult[map[string]any] { return PublicAuthFields(input, offered, apiKeyHeader) })
	if failure, ok := err.(*ValidationError); ok && failure.Type == "NotConfiguredError" {
		e, _ := NewError(NotConfiguredError, failure.Message, ErrorOptions{})
		return AuthFields{}, e
	}
	if err != nil {
		return AuthFields{}, err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return AuthFields{}, err
	}
	var fields AuthFields
	err = json.Unmarshal(wire, &fields)
	return fields, err
}

var providerAuthSchemes = rt_table("provider_auth_schemes")

func authFieldsResult(result lmResult[map[string]any]) (AuthFields, error) {
	if result.Failure != nil {
		if result.Failure.Type == "NotConfiguredError" {
			e, _ := NewError(NotConfiguredError, result.Failure.Message, ErrorOptions{})
			return AuthFields{}, e
		}
		return AuthFields{}, &ValidationError{Type: result.Failure.Type, Message: result.Failure.Message}
	}
	wire, err := json.Marshal(result.Value)
	if err != nil {
		return AuthFields{}, err
	}
	var fields AuthFields
	err = json.Unmarshal(wire, &fields)
	return fields, err
}
func BuildProviderAuthFields(provider string, value any) (AuthFields, error) {
	input, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err != nil {
		return AuthFields{}, err
	}
	if err = strictJSON(input); err != nil {
		return AuthFields{}, err
	}
	if err = strictJSON(provider); err != nil {
		return AuthFields{}, err
	}
	return authFieldsResult(PublicProviderAuthFields(provider, input, providerAuthSchemes, errorDialects, routingTables.Aliases))
}
func ResolveProviderAuthFields(provider string, source CredentialProvider) (AuthFields, error) {
	if err := strictJSON(provider); err != nil {
		return AuthFields{}, err
	}
	return authFieldsResult(PublicResolveProviderAuthFields(provider, nativeCredentialSource{source}, providerAuthSchemes, errorDialects, routingTables.Aliases))
}

// SelectExplicitCredentialSource inspects configuration names only, never values.
func SelectExplicitCredentialSource(provider string, configured []string) (string, bool, error) {
	names := make([]any, 0, len(configured))
	for _, name := range configured {
		names = append(names, name)
	}
	input := map[string]any{"provider": provider, "names": names}
	result, err := callNativeResult(input, func(raw any) lmResult[map[string]any] {
		return PublicSelectExplicitCredentialSource(provider, names, rt_table("provider_env_keys"), routingTables.Aliases)
	})
	if failure, ok := err.(*ValidationError); ok && failure.Type == "NotConfiguredError" {
		e, _ := NewError(NotConfiguredError, failure.Message, ErrorOptions{})
		return "", false, e
	}
	if err != nil {
		return "", false, err
	}
	source, found := result["source"].(string)
	return source, found, nil
}

// KeyCredentialResolution carries a secret credential and nonsecret source labels.
type KeyCredentialResolution struct {
	Credential Credential `json:"credential"`
	Source     string     `json:"source"`
	SourceKind string     `json:"source_kind"`
}

func (v KeyCredentialResolution) String() string   { return "KeyCredentialResolution(<redacted>)" }
func (v KeyCredentialResolution) GoString() string { return v.String() }

type nativeConfiguredCredentialSource struct{ values map[string]any }

func (source nativeConfiguredCredentialSource) ConfiguredCredential(name string) lmResult[any] {
	raw, ok := source.values[name]
	if !ok {
		return lmResultError[any](lmError{"NotConfiguredError", "selected credential entry is unavailable"})
	}
	if provider, ok := raw.(CredentialProvider); ok {
		return nativeCredentialSource{provider}.CredentialProvide()
	}
	input, err := nativeJSONInput(raw, map[nativeVisit]bool{})
	if err != nil || strictJSON(input) != nil {
		return lmResultError[any](lmError{"NotConfiguredError", "selected credential is invalid"})
	}
	return lmResult[any]{Value: input}
}

// ResolveKeyCredential uses only the supplied environment snapshot; it never reads os.Environ.
func ResolveKeyCredential(provider string, configured map[string]any, environment map[string]string) (KeyCredentialResolution, error) {
	names := make([]any, 0, len(configured))
	snapshot := make(map[string]any, len(configured))
	for name, value := range configured {
		names = append(names, name)
		snapshot[name] = value
	}
	env := make(map[string]any, len(environment))
	for name, value := range environment {
		env[name] = value
	}
	input := map[string]any{"provider": provider, "names": names, "environment": env}
	canonical, err := callNativeResult(input, func(raw any) lmResult[map[string]any] {
		return PublicResolveKeyCredential(provider, names, env, nativeConfiguredCredentialSource{snapshot}, rt_table("provider_env_keys"), rt_table("provider_key_policies"), routingTables.Aliases)
	})
	if failure, ok := err.(*ValidationError); ok && failure.Type == "NotConfiguredError" {
		e, _ := NewError(NotConfiguredError, failure.Message, ErrorOptions{})
		return KeyCredentialResolution{}, e
	}
	if err != nil {
		return KeyCredentialResolution{}, err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return KeyCredentialResolution{}, err
	}
	var result KeyCredentialResolution
	err = json.Unmarshal(wire, &result)
	return result, err
}

// KeyRequestAuth is secret-bearing request data; inspection always redacts it.
type KeyRequestAuth struct {
	AuthFields
	Source     string `json:"source"`
	SourceKind string `json:"source_kind"`
}

func (v KeyRequestAuth) String() string   { return "KeyRequestAuth(<redacted>)" }
func (v KeyRequestAuth) GoString() string { return v.String() }
func PrepareKeyRequestAuth(provider string, configured map[string]any, environment, headers, query map[string]string) (KeyRequestAuth, error) {
	names := make([]any, 0, len(configured))
	snapshot := make(map[string]any, len(configured))
	for name, value := range configured {
		names = append(names, name)
		snapshot[name] = value
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hdr, params := copyMap(environment), copyMap(headers), copyMap(query)
	input := map[string]any{"provider": provider, "names": names, "environment": env, "headers": hdr, "query": params}
	canonical, err := callNativeResult(input, func(raw any) lmResult[map[string]any] {
		return PublicPrepareKeyRequestAuth(provider, names, env, nativeConfiguredCredentialSource{snapshot}, hdr, params, rt_table("provider_env_keys"), rt_table("provider_key_policies"), providerAuthSchemes, errorDialects, routingTables.Aliases)
	})
	if failure, ok := err.(*ValidationError); ok && failure.Type == "NotConfiguredError" {
		e, _ := NewError(NotConfiguredError, failure.Message, ErrorOptions{})
		return KeyRequestAuth{}, e
	}
	if err != nil {
		return KeyRequestAuth{}, err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return KeyRequestAuth{}, err
	}
	var result KeyRequestAuth
	err = json.Unmarshal(wire, &result)
	return result, err
}

func explainKeyAuthInput(input any) (map[string]any, error) {
	return callNativeResult(input, func(raw any) lmResult[map[string]any] {
		return PublicExplainKeyAuth(raw, rt_table("provider_env_keys"), rt_table("provider_key_policies"), routingTables.Aliases)
	})
}
func ExplainKeyAuth(provider string, configuredNames []string, environment map[string]string) (map[string]any, error) {
	names := make([]any, 0, len(configuredNames))
	for _, name := range configuredNames {
		names = append(names, name)
	}
	env := map[string]any{}
	for name, value := range environment {
		env[name] = value
	}
	result, err := explainKeyAuthInput(map[string]any{"provider": provider, "api_keys_providers": names, "env": env})
	if failure, ok := err.(*ValidationError); ok && failure.Type == "NotConfiguredError" {
		e, _ := NewError(NotConfiguredError, failure.Message, ErrorOptions{})
		return nil, e
	}
	return result, err
}
func explainAuthVet(msg map[string]any) map[string]any {
	result, err := callNativeResult(msg, func(raw any) lmResult[map[string]any] {
		return PublicExplainAuth(raw, nativeTextFileSource{localTextFileReader{}}, nativeClockSource{ClockFunc(time.Now)}, rt_table("provider_env_keys"), rt_table("provider_key_policies"), routingTables.Aliases, rt_table("provider_backend_settings"), rt_table("provider_hosts"))
	})
	out := map[string]any{"id": msg["id"], "ok": err == nil}
	if err != nil {
		failure := err.(*ValidationError)
		out["error"] = map[string]any{"type": failure.Type, "message": failure.Message}
	} else {
		out["result"] = result
	}
	return out
}

// InspectSubscriptionSnapshot classifies supplied store JSON only. Nil means
// proven absence; unreadable/malformed stores must not be represented as nil.
func InspectSubscriptionSnapshot(provider string, snapshot any, nowMilliseconds json.Number) (string, error) {
	now := lmJSONInteger(nowMilliseconds)
	if now.Failure != nil {
		return "", &ValidationError{Type: now.Failure.Type, Message: now.Failure.Message}
	}
	if err := strictJSON(provider); err != nil {
		return "", err
	}
	return callNativeResult(snapshot, func(raw any) lmResult[string] { return PublicInspectSubscriptionSnapshot(provider, raw, now.Value) })
}

func SelectSubscriptionRoute(provider string, configuredNames []string, state string) (string, error) {
	names := make([]any, 0, len(configuredNames))
	for _, name := range configuredNames {
		names = append(names, name)
	}
	return callNativeResult([]any{provider, names, state}, func(raw any) lmResult[string] {
		return PublicSelectSubscriptionRoute(provider, names, state, rt_table("provider_env_keys"), rt_table("provider_key_policies"), routingTables.Aliases)
	})
}

// TextFileReader is an explicit capability: missing files return exists=false.
// Other failures return an error; original error text is never retained.
type TextFileReader interface {
	ReadTextFile(path string) (text string, exists bool, err error)
}
type TextFileReaderFunc func(string) (string, bool, error)

func (f TextFileReaderFunc) ReadTextFile(path string) (string, bool, error) { return f(path) }

type nativeTextFileSource struct{ reader TextFileReader }

func (source nativeTextFileSource) ReadTextFile(path string) (result lmResult[TextFileSnapshot]) {
	fail := func() lmResult[TextFileSnapshot] {
		return lmResultError[TextFileSnapshot](lmError{"IOError", "file read unavailable"})
	}
	defer func() {
		if recover() != nil {
			result = fail()
		}
	}()
	if source.reader == nil {
		return fail()
	}
	text, exists, err := source.reader.ReadTextFile(path)
	if err != nil {
		return fail()
	}
	return lmResult[TextFileSnapshot]{Value: TextFileSnapshot{Exists: exists, Text: text}}
}

type localTextFileReader struct{}

func (localTextFileReader) ReadTextFile(path string) (string, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(data), true, nil
}
func InspectSubscriptionFileWithReader(provider, path string, nowMilliseconds json.Number, reader TextFileReader) (string, error) {
	now := lmJSONInteger(nowMilliseconds)
	if now.Failure != nil {
		return "", &ValidationError{Type: now.Failure.Type, Message: now.Failure.Message}
	}
	return callNativeResult([]any{provider, path}, func(raw any) lmResult[string] {
		return PublicInspectSubscriptionFile(provider, path, now.Value, nativeTextFileSource{reader})
	})
}
func InspectSubscriptionFile(provider, path string, nowMilliseconds json.Number) (string, error) {
	return InspectSubscriptionFileWithReader(provider, path, nowMilliseconds, localTextFileReader{})
}

func (source nativeClockSource) ClockNowMilliseconds() lmResult[*big.Int] {
	instant := source.ClockNow()
	if instant.Failure != nil {
		return lmResultError[*big.Int](*instant.Failure)
	}
	value := new(big.Int).Mul(instant.Value.Seconds, big.NewInt(1000))
	value.Add(value, big.NewInt(instant.Value.Nanoseconds/1000000))
	return lmResult[*big.Int]{Value: value}
}
func ExplainSubscriptionAuthAt(input map[string]any, nowMilliseconds json.Number, reader TextFileReader) (map[string]any, error) {
	now := lmJSONInteger(nowMilliseconds)
	if now.Failure != nil {
		return nil, &ValidationError{Type: now.Failure.Type, Message: now.Failure.Message}
	}
	return callNativeResult(input, func(raw any) lmResult[map[string]any] {
		return PublicExplainSubscriptionAuth(raw, now.Value, nativeTextFileSource{reader}, rt_table("provider_env_keys"), rt_table("provider_key_policies"), routingTables.Aliases, rt_table("provider_backend_settings"))
	})
}

func ExplainAuthWithCapabilities(input map[string]any, reader TextFileReader, clock Clock) (map[string]any, error) {
	return callNativeResult(input, func(raw any) lmResult[map[string]any] {
		return PublicExplainAuth(raw, nativeTextFileSource{reader}, nativeClockSource{clock}, rt_table("provider_env_keys"), rt_table("provider_key_policies"), routingTables.Aliases, rt_table("provider_backend_settings"), rt_table("provider_hosts"))
	})
}

// ResolveCredentialPaths uses only the supplied environment snapshot. HOME must
// be supplied when a default or override requires home expansion. No IO occurs.
func ResolveCredentialPaths(kind, override string, environment map[string]string) ([]string, error) {
	env := make(map[string]any, len(environment))
	for key, value := range environment {
		env[key] = value
	}
	return callNativeResult([]any{kind, override, env}, func(raw any) lmResult[[]string] { return PublicResolveCredentialPaths(kind, override, env) })
}

func subscriptionAuthFieldsResult(result lmResult[map[string]any]) (AuthFields, error) {
	if result.Failure != nil && result.Failure.Type == "AuthError" {
		e, _ := NewError(AuthError, result.Failure.Message, ErrorOptions{})
		return AuthFields{}, e
	}
	return authFieldsResult(result)
}

// BuildSubscriptionAuthFieldsAt projects only a fresh supplied store snapshot.
// Refreshable expired tokens still require renewal before request emission.
func BuildSubscriptionAuthFieldsAt(provider string, snapshot any, nowMilliseconds json.Number) (AuthFields, error) {
	now := lmJSONInteger(nowMilliseconds)
	if now.Failure != nil {
		return AuthFields{}, &ValidationError{Type: now.Failure.Type, Message: now.Failure.Message}
	}
	if err := strictJSON([]any{provider, snapshot}); err != nil {
		return AuthFields{}, err
	}
	return subscriptionAuthFieldsResult(PublicSubscriptionAuthFieldsAt(provider, snapshot, now.Value, providerAuthSchemes, errorDialects, routingTables.Aliases))
}

// LoadSubscriptionAuthFieldsAt reads ordered locations through an explicit reader.
// It never refreshes or falls through a present, unusable store.
func LoadSubscriptionAuthFieldsAt(provider, override string, environment map[string]string, nowMilliseconds json.Number, reader TextFileReader) (AuthFields, error) {
	now := lmJSONInteger(nowMilliseconds)
	if now.Failure != nil {
		return AuthFields{}, &ValidationError{Type: now.Failure.Type, Message: now.Failure.Message}
	}
	env := make(map[string]any, len(environment))
	for key, value := range environment {
		env[key] = value
	}
	if err := strictJSON([]any{provider, override, env}); err != nil {
		return AuthFields{}, err
	}
	return subscriptionAuthFieldsResult(PublicLoadSubscriptionAuthFieldsAt(provider, override, env, now.Value, nativeTextFileSource{reader}, providerAuthSchemes, errorDialects, routingTables.Aliases))
}

// SubscriptionRenewalRequest contains unencoded POST fields for a token endpoint.
// Construction is pure; transmission requires a serialized, journaled transaction.
type SubscriptionRenewalRequest struct {
	Method   string            `json:"method"`
	URL      string            `json:"url"`
	Encoding string            `json:"encoding"`
	Fields   map[string]string `json:"fields"`
}

func (v SubscriptionRenewalRequest) String() string   { return "SubscriptionRenewalRequest(<redacted>)" }
func (v SubscriptionRenewalRequest) GoString() string { return v.String() }

// SubscriptionRenewalResult contains uncommitted response material. Expiry is
// actual provider expiry, without a renewal buffer; nil means unrecorded expiry.
type SubscriptionRenewalResult struct {
	AccessToken           string       `json:"access_token"`
	RefreshToken          string       `json:"refresh_token"`
	ExpiresAtMilliseconds *json.Number `json:"expires_at_ms"`
	AccountID             string       `json:"account_id"`
	IssuedAtMilliseconds  *json.Number `json:"issued_at_ms"`
	LifetimeSeconds       *json.Number `json:"lifetime_s"`
}

func (v SubscriptionRenewalResult) String() string   { return "SubscriptionRenewalResult(<redacted>)" }
func (v SubscriptionRenewalResult) GoString() string { return v.String() }
func subscriptionRenewalObject(input any, fn func(any) lmResult[map[string]any]) (map[string]any, error) {
	value, err := callNativeResult(input, fn)
	if err == nil {
		if metadata, ok := value["error"].(map[string]any); ok {
			native, decodeErr := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
			if decodeErr != nil {
				return nil, decodeErr
			}
			return nil, native
		}
	}
	if failure, ok := err.(*ValidationError); ok && failure.Type == "AuthError" {
		native, _ := NewError(AuthError, failure.Message, ErrorOptions{})
		return nil, native
	}
	return value, err
}
func BuildSubscriptionRenewalRequestAt(provider string, snapshot any, nowMilliseconds json.Number) (SubscriptionRenewalRequest, error) {
	now := lmJSONInteger(nowMilliseconds)
	if now.Failure != nil {
		return SubscriptionRenewalRequest{}, &ValidationError{Type: now.Failure.Type, Message: now.Failure.Message}
	}
	input := map[string]any{"provider": provider, "snapshot": snapshot}
	value, err := subscriptionRenewalObject(input, func(raw any) lmResult[map[string]any] {
		object := raw.(map[string]any)
		return PublicSubscriptionRenewalRequestAt(object["provider"].(string), object["snapshot"], now.Value, routingTables.Aliases)
	})
	if err != nil {
		return SubscriptionRenewalRequest{}, err
	}
	wire, err := json.Marshal(value)
	if err != nil {
		return SubscriptionRenewalRequest{}, err
	}
	var request SubscriptionRenewalRequest
	err = json.Unmarshal(wire, &request)
	return request, err
}
func ReadSubscriptionRenewalResponseAt(provider string, snapshot, response any, nowMilliseconds json.Number) (SubscriptionRenewalResult, error) {
	now := lmJSONInteger(nowMilliseconds)
	if now.Failure != nil {
		return SubscriptionRenewalResult{}, &ValidationError{Type: now.Failure.Type, Message: now.Failure.Message}
	}
	input := map[string]any{"provider": provider, "snapshot": snapshot, "response": response}
	value, err := subscriptionRenewalObject(input, func(raw any) lmResult[map[string]any] {
		object := raw.(map[string]any)
		return PublicReadSubscriptionRenewalResponseAt(object["provider"].(string), object["snapshot"], object["response"], now.Value, routingTables.Aliases, canonicalRateLimitHeaders)
	})
	if err != nil {
		return SubscriptionRenewalResult{}, err
	}
	wire, err := json.Marshal(value)
	if err != nil {
		return SubscriptionRenewalResult{}, err
	}
	var renewal SubscriptionRenewalResult
	err = json.Unmarshal(wire, &renewal)
	return renewal, err
}

// RenewalStore must acquire an exclusive, bounded lease for one selected binding.
// The returned session must keep that lease until Release, including exchanges.
type SubscriptionRenewalStore interface {
	AcquireRenewal(timeoutMilliseconds int64) (SubscriptionRenewalSession, error)
}

// ReadRenewalState returns {generation, revision, journal_state, snapshot}.
// Mark must durably record renewal_in_flight before returning success. Commit
// atomically persists material, advances revision and clears the journal without
// changing generation. Settle("ready") retains credentials; Settle("needs_login")
// clears renewal secrets. All mutations compare the supplied revision.
type SubscriptionRenewalSession interface {
	ReadRenewalState() (any, error)
	MarkRenewalInFlight(revision string) error
	CommitRenewal(revision string, credential SubscriptionRenewalResult) error
	SettleRenewal(revision, state string) error
	ReleaseRenewal() error
}
type SubscriptionRenewalExchangeResult struct {
	Kind    string
	Payload any
}

func (v SubscriptionRenewalExchangeResult) String() string {
	return "SubscriptionRenewalExchangeResult(<redacted>)"
}
func (v SubscriptionRenewalExchangeResult) GoString() string { return v.String() }

type SubscriptionRenewalExchange interface {
	ExchangeRenewal(request SubscriptionRenewalRequest, timeoutMilliseconds int64) (SubscriptionRenewalExchangeResult, error)
}
type SubscriptionRenewalExchangeFunc func(SubscriptionRenewalRequest, int64) (SubscriptionRenewalExchangeResult, error)

func (f SubscriptionRenewalExchangeFunc) ExchangeRenewal(r SubscriptionRenewalRequest, t int64) (SubscriptionRenewalExchangeResult, error) {
	return f(r, t)
}

type SubscriptionRenewalOptions struct{ LockTimeoutMilliseconds, ExchangeTimeoutMilliseconds int64 }
type SubscriptionRenewalTransactionResult struct {
	Outcome     string                     `json:"outcome"`
	CommitState string                     `json:"commit_state"`
	Credential  *SubscriptionRenewalResult `json:"credential"`
	AuthFields  *AuthFields                `json:"auth_fields"`
}

func (v SubscriptionRenewalTransactionResult) String() string {
	return "SubscriptionRenewalTransactionResult(<redacted>)"
}
func (v SubscriptionRenewalTransactionResult) GoString() string { return v.String() }
func renewalCapabilityFailure[T any]() lmResult[T] {
	return lmResultError[T](lmError{"IOError", "renewal capability unavailable"})
}
func renewalSafeUnit(call func() error) (result lmResult[struct{}]) {
	defer func() {
		if recover() != nil {
			result = renewalCapabilityFailure[struct{}]()
		}
	}()
	if err := call(); err != nil {
		return renewalCapabilityFailure[struct{}]()
	}
	return lmResult[struct{}]{}
}
func renewalSafeJSON(call func() (any, error)) (result lmResult[any]) {
	defer func() {
		if recover() != nil {
			result = renewalCapabilityFailure[any]()
		}
	}()
	value, err := call()
	if err != nil {
		return renewalCapabilityFailure[any]()
	}
	raw, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err != nil {
		return renewalCapabilityFailure[any]()
	}
	if err = strictJSON(raw); err != nil {
		return renewalCapabilityFailure[any]()
	}
	return lmResult[any]{Value: raw}
}

type nativeRenewalStore struct {
	store   SubscriptionRenewalStore
	session SubscriptionRenewalSession
}

func (s *nativeRenewalStore) RenewalAcquire(timeout int64) lmResult[struct{}] {
	return renewalSafeUnit(func() error { session, err := s.store.AcquireRenewal(timeout); s.session = session; return err })
}
func (s *nativeRenewalStore) RenewalRead() lmResult[any] {
	return renewalSafeJSON(func() (any, error) { return s.session.ReadRenewalState() })
}
func (s *nativeRenewalStore) RenewalMark(revision string) lmResult[struct{}] {
	return renewalSafeUnit(func() error { return s.session.MarkRenewalInFlight(revision) })
}
func (s *nativeRenewalStore) RenewalCommit(revision string, value map[string]any) lmResult[struct{}] {
	return renewalSafeUnit(func() error {
		wire, err := json.Marshal(value)
		if err != nil {
			return err
		}
		var credential SubscriptionRenewalResult
		if err = json.Unmarshal(wire, &credential); err != nil {
			return err
		}
		return s.session.CommitRenewal(revision, credential)
	})
}
func (s *nativeRenewalStore) RenewalSettle(revision, state string) lmResult[struct{}] {
	return renewalSafeUnit(func() error { return s.session.SettleRenewal(revision, state) })
}
func (s *nativeRenewalStore) RenewalRelease() lmResult[struct{}] {
	return renewalSafeUnit(func() error { session := s.session; s.session = nil; return session.ReleaseRenewal() })
}
func (s *nativeRenewalStore) cleanup() {
	if s.session != nil {
		s.RenewalRelease()
	}
}

type nativeRenewalExchange struct{ exchange SubscriptionRenewalExchange }

func (s nativeRenewalExchange) RenewalExchange(value map[string]any, timeout int64) lmResult[any] {
	return renewalSafeJSON(func() (any, error) {
		wire, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		var request SubscriptionRenewalRequest
		if err = json.Unmarshal(wire, &request); err != nil {
			return nil, err
		}
		reply, err := s.exchange.ExchangeRenewal(request, timeout)
		return map[string]any{"kind": reply.Kind, "payload": reply.Payload}, err
	})
}

// RunSubscriptionRenewal is a low-level coordinator for trusted capabilities,
// not the managed Auth API. Non-success outcomes contain no usable material.
// Capabilities must honor finite budgets; there is no built-in filesystem/HTTP.
func RunSubscriptionRenewal(provider, generation string, store SubscriptionRenewalStore, exchange SubscriptionRenewalExchange, clock Clock, options SubscriptionRenewalOptions) (SubscriptionRenewalTransactionResult, error) {
	source := &nativeRenewalStore{store: store}
	defer source.cleanup()
	input := map[string]any{"provider": provider, "generation": generation}
	value, err := subscriptionRenewalObject(input, func(raw any) lmResult[map[string]any] {
		object := raw.(map[string]any)
		return PublicRunSubscriptionRenewal(object["provider"].(string), object["generation"].(string), options.LockTimeoutMilliseconds, options.ExchangeTimeoutMilliseconds, source, nativeRenewalExchange{exchange}, nativeRenewalClock{nativeClockSource{clock}}, providerAuthSchemes, errorDialects, routingTables.Aliases, canonicalRateLimitHeaders)
	})
	if err != nil {
		return SubscriptionRenewalTransactionResult{}, err
	}
	wire, err := json.Marshal(value)
	if err != nil {
		return SubscriptionRenewalTransactionResult{}, err
	}
	var result SubscriptionRenewalTransactionResult
	err = json.Unmarshal(wire, &result)
	return result, err
}

// Isolate clock callback failures at the transaction's host boundary so Core can
// retain uncertainty after an exchange and still execute its release path.
type nativeRenewalClock struct{ clock nativeClockSource }

func (s nativeRenewalClock) ClockLocalTimestamp(value string) (result lmResult[string]) {
	defer func() {
		if recover() != nil {
			result = renewalCapabilityFailure[string]()
		}
	}()
	parsed := s.clock.ClockLocalTimestamp(value)
	if parsed.Failure != nil {
		return renewalCapabilityFailure[string]()
	}
	return parsed
}
func (s nativeRenewalClock) ClockNowMilliseconds() (result lmResult[*big.Int]) {
	defer func() {
		if recover() != nil {
			result = renewalCapabilityFailure[*big.Int]()
		}
	}()
	value := s.clock.ClockNowMilliseconds()
	if value.Failure != nil {
		return renewalCapabilityFailure[*big.Int]()
	}
	return value
}
func (s nativeRenewalClock) ClockNow() (result lmResult[ClockInstant]) {
	defer func() {
		if recover() != nil {
			result = renewalCapabilityFailure[ClockInstant]()
		}
	}()
	value := s.clock.ClockNow()
	if value.Failure != nil {
		return renewalCapabilityFailure[ClockInstant]()
	}
	return value
}

// HTTPTextRequest/Response are generic bounded wire values, not provider policy.
type HTTPTextRequest struct {
	Method        string            `json:"method"`
	URL           string            `json:"url"`
	Encoding      string            `json:"encoding"`
	Headers       map[string]string `json:"headers"`
	Fields        map[string]string `json:"fields"`
	ResponseLimit int64             `json:"response_limit"`
}

func (v HTTPTextRequest) String() string   { return "HTTPTextRequest(<redacted>)" }
func (v HTTPTextRequest) GoString() string { return v.String() }

type HTTPTextResponse struct {
	Status int64
	Body   string
}

func (v HTTPTextResponse) String() string   { return "HTTPTextResponse(<redacted>)" }
func (v HTTPTextResponse) GoString() string { return v.String() }

type HTTPTextTransport interface {
	SendText(request HTTPTextRequest, timeoutMilliseconds int64) (HTTPTextResponse, error)
}
type HTTPTextTransportFunc func(HTTPTextRequest, int64) (HTTPTextResponse, error)

func (f HTTPTextTransportFunc) SendText(r HTTPTextRequest, b int64) (HTTPTextResponse, error) {
	return f(r, b)
}

// NetHTTPTextTransport performs IO with an operation context. A supplied
// RoundTripper is caller-owned and must honor request context and TLS verification.
// The default has no environment proxy, redirects, replay body or cookie jar.
type NetHTTPTextTransport struct {
	Context      context.Context
	RoundTripper http.RoundTripper
}

func (s NetHTTPTextTransport) SendText(value HTTPTextRequest, timeoutMilliseconds int64) (reply HTTPTextResponse, failure error) {
	unavailable := func() error { return errors.New("HTTP text transport unavailable") }
	defer func() {
		if recover() != nil {
			reply = HTTPTextResponse{}
			failure = unavailable()
		}
	}()
	if timeoutMilliseconds <= 0 || value.ResponseLimit <= 0 || value.ResponseLimit == int64(^uint64(0)>>1) {
		return HTTPTextResponse{}, unavailable()
	}
	var body []byte
	if value.Encoding == "json" {
		var err error
		body, err = json.Marshal(value.Fields)
		if err != nil {
			return HTTPTextResponse{}, unavailable()
		}
	} else if value.Encoding == "form" {
		fields := url.Values{}
		for key, v := range value.Fields {
			fields.Set(key, v)
		}
		body = []byte(fields.Encode())
	} else {
		return HTTPTextResponse{}, unavailable()
	}
	base := s.Context
	if base == nil {
		base = context.Background()
	}
	duration := time.Duration(1<<63 - 1)
	if timeoutMilliseconds <= int64(duration/time.Millisecond) {
		duration = time.Duration(timeoutMilliseconds) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(base, duration)
	defer cancel()
	fail := func() (HTTPTextResponse, error) {
		if err := ctx.Err(); err != nil {
			return HTTPTextResponse{}, err
		}
		return HTTPTextResponse{}, unavailable()
	}
	request, err := http.NewRequestWithContext(ctx, value.Method, value.URL, bytes.NewReader(body))
	if err != nil {
		return fail()
	}
	request.GetBody = nil
	request.Close = true
	for key, v := range value.Headers {
		request.Header.Set(key, v)
	}
	transport := s.RoundTripper
	if transport == nil {
		owned := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
		transport = owned
		defer owned.CloseIdleConnections()
	}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return fail()
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, value.ResponseLimit+1))
	if err != nil || int64(len(raw)) > value.ResponseLimit {
		return fail()
	}
	return HTTPTextResponse{Status: int64(response.StatusCode), Body: string(raw)}, nil
}

type SubscriptionRenewalHTTPExchange struct{ transport HTTPTextTransport }

func NewSubscriptionRenewalHTTPExchange(transport HTTPTextTransport) *SubscriptionRenewalHTTPExchange {
	if transport == nil {
		transport = NetHTTPTextTransport{}
	}
	return &SubscriptionRenewalHTTPExchange{transport: transport}
}
func (s *SubscriptionRenewalHTTPExchange) ExchangeRenewal(request SubscriptionRenewalRequest, timeoutMilliseconds int64) (reply SubscriptionRenewalExchangeResult, failure error) {
	unavailable := func() error { return errors.New("subscription HTTP exchange unavailable") }
	defer func() {
		if recover() != nil {
			reply = SubscriptionRenewalExchangeResult{}
			failure = unavailable()
		}
	}()
	input := map[string]any{"method": request.Method, "url": request.URL, "encoding": request.Encoding, "fields": request.Fields}
	prepared, err := callNativeResult(input, func(raw any) lmResult[map[string]any] {
		return PublicPrepareSubscriptionRenewalHttp(raw.(map[string]any), timeoutMilliseconds, Version)
	})
	if err != nil {
		return SubscriptionRenewalExchangeResult{}, err
	}
	wire, err := json.Marshal(prepared)
	if err != nil {
		return SubscriptionRenewalExchangeResult{}, unavailable()
	}
	var httpRequest HTTPTextRequest
	if err = json.Unmarshal(wire, &httpRequest); err != nil {
		return SubscriptionRenewalExchangeResult{}, unavailable()
	}
	response, err := s.transport.SendText(httpRequest, timeoutMilliseconds)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return SubscriptionRenewalExchangeResult{}, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return SubscriptionRenewalExchangeResult{}, context.DeadlineExceeded
		}
		return SubscriptionRenewalExchangeResult{}, unavailable()
	}
	if int64(len(response.Body)) > httpRequest.ResponseLimit {
		return SubscriptionRenewalExchangeResult{}, unavailable()
	}
	packet, err := callNativeResult(response.Body, func(raw any) lmResult[map[string]any] {
		return PublicClassifySubscriptionRenewalHttp(response.Status, raw.(string))
	})
	if err != nil {
		return SubscriptionRenewalExchangeResult{}, unavailable()
	}
	return SubscriptionRenewalExchangeResult{Kind: packet["kind"].(string), Payload: packet["payload"]}, nil
}
func (v NetHTTPTextTransport) String() string   { return "NetHTTPTextTransport(<redacted>)" }
func (v NetHTTPTextTransport) GoString() string { return v.String() }
func (v *SubscriptionRenewalHTTPExchange) String() string {
	return "SubscriptionRenewalHTTPExchange(<redacted>)"
}
func (v *SubscriptionRenewalHTTPExchange) GoString() string { return v.String() }

// Platform hooks implement generic IO only. Unsupported hosts cannot enable
// private file writes merely by supplying Unix permission bits.
var privateFileBackendSupported = false
var privateFileTryLock = func(uintptr) (bool, error) { return false, errors.New("private locking unavailable") }
var privateFileOpen = os.OpenFile

func privateStoreUnavailable() error {
	result := ManagedStoreError("storage_unavailable", canonicalRateLimitHeaders)
	if result.Failure != nil {
		return &ValidationError{Type: result.Failure.Type, Message: result.Failure.Message}
	}
	native, err := errorFromMetadata(AuthOperationError, result.Value["error"].(map[string]any))
	if err != nil {
		return err
	}
	return native
}
func privateFileCanonical(path string) (string, error) {
	fail := func() (string, error) { return "", privateStoreUnavailable() }
	if path == "" || strings.ContainsRune(path, 0) || !utf8.ValidString(path) {
		return fail()
	}
	base, err := os.Getwd()
	if err != nil {
		return fail()
	}
	base, err = filepath.EvalSymlinks(base)
	if err != nil || !utf8.ValidString(base) {
		return fail()
	}
	if filepath.IsAbs(path) {
		base = string(filepath.Separator)
	}
	pending := strings.Split(path, string(filepath.Separator))
	links := 0
	for len(pending) > 0 {
		name := pending[0]
		pending = pending[1:]
		if name == "" || name == "." {
			continue
		}
		if name == ".." {
			base = filepath.Dir(base)
			continue
		}
		candidate := filepath.Join(base, name)
		info, err := os.Lstat(candidate)
		if os.IsNotExist(err) {
			base = candidate
			continue
		}
		if err != nil {
			return fail()
		}
		if info.Mode()&os.ModeSymlink != 0 {
			links++
			if links > 40 {
				return fail()
			}
			target, err := os.Readlink(candidate)
			if err != nil || !utf8.ValidString(target) {
				return fail()
			}
			if filepath.IsAbs(target) {
				base = string(filepath.Separator)
			}
			pending = append(strings.Split(target, string(filepath.Separator)), pending...)
			continue
		}
		if len(pending) > 0 && !info.IsDir() {
			return fail()
		}
		base = candidate
	}
	return base, nil
}

type privateFileSource struct {
	path string
	ctx  context.Context
}

func (s privateFileSource) ReadPrivateFile(limit int64) (result lmResult[TextFileSnapshot]) {
	fail := func() lmResult[TextFileSnapshot] { return renewalCapabilityFailure[TextFileSnapshot]() }
	defer func() {
		if recover() != nil {
			result = fail()
		}
	}()
	if s.ctx.Err() != nil || limit <= 0 || limit == int64(^uint64(0)>>1) {
		return fail()
	}
	info, err := os.Lstat(s.path)
	if os.IsNotExist(err) {
		return lmResult[TextFileSnapshot]{Value: TextFileSnapshot{Exists: false}}
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return fail()
	}
	file, err := privateFileOpen(s.path, os.O_RDONLY, 0)
	if err != nil {
		return fail()
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return fail()
	}
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) > limit || s.ctx.Err() != nil {
		return fail()
	}
	return lmResult[TextFileSnapshot]{Value: TextFileSnapshot{Exists: true, Text: string(raw)}}
}
func (s privateFileSource) WritePrivateFile(text string, limit int64) (result lmResult[struct{}]) {
	fail := func() lmResult[struct{}] { return renewalCapabilityFailure[struct{}]() }
	defer func() {
		if recover() != nil {
			result = fail()
		}
	}()
	if s.ctx.Err() != nil || limit <= 0 || int64(len(text)) > limit {
		return fail()
	}
	parent := filepath.Dir(s.path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return fail()
	}
	file, err := os.CreateTemp(parent, "."+filepath.Base(s.path)+".*.tmp")
	if err != nil {
		return fail()
	}
	name := file.Name()
	defer os.Remove(name)
	defer file.Close()
	if err = file.Chmod(0600); err != nil {
		return fail()
	}
	if _, err = io.WriteString(file, text); err != nil {
		return fail()
	}
	if err = file.Sync(); err != nil {
		return fail()
	}
	if err = file.Close(); err != nil {
		return fail()
	}
	if s.ctx.Err() != nil {
		return fail()
	}
	if err = os.Rename(name, s.path); err != nil {
		return fail()
	}
	dir, err := os.Open(parent)
	if err != nil {
		return fail()
	}
	defer dir.Close()
	if err = dir.Sync(); err != nil {
		return fail()
	}
	return lmResult[struct{}]{}
}

// ManagedCredentialDocument exposes explicit private data only; inspection redacts.
type ManagedCredentialDocument struct{ Data map[string]any }

func (v ManagedCredentialDocument) String() string   { return "ManagedCredentialDocument(<redacted>)" }
func (v ManagedCredentialDocument) GoString() string { return v.String() }

type ManagedXAIFileStore struct {
	path, lockDirectory string
	ctx                 context.Context
	clock               Clock
}

func privateFileAnchor(path string) (string, error) {
	if path == "" || strings.ContainsRune(path, 0) || !utf8.ValidString(path) {
		return "", privateStoreUnavailable()
	}
	if filepath.IsAbs(path) {
		return path, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", privateStoreUnavailable()
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", privateStoreUnavailable()
	}
	return cwd + string(filepath.Separator) + path, nil
}
func (s *ManagedXAIFileStore) String() string   { return "ManagedXAIFileStore(<redacted>)" }
func (s *ManagedXAIFileStore) GoString() string { return s.String() }
func NewManagedXAIFileStore(ctx context.Context, path, lockDirectory string, clock Clock) (store *ManagedXAIFileStore, failure error) {
	defer func() {
		if recover() != nil {
			store = nil
			failure = privateStoreUnavailable()
		}
	}()
	if err := strictJSON([]any{path, lockDirectory}); err != nil {
		return nil, err
	}
	if path == "" || lockDirectory == "" || clock == nil {
		return nil, &ValidationError{Type: "ValueError", Message: "private store requires paths and a clock"}
	}
	if !privateFileBackendSupported {
		e, _ := NewError(UnsupportedFeatureError, "private file storage is unavailable on this platform", ErrorOptions{Feature: Ptr("private_file_store")})
		return nil, e
	}
	// Home expansion is policy-owned and must use supplied environment upstream.
	paths, err := ResolveCredentialPaths("credentials", path, nil)
	if err != nil {
		return nil, err
	}
	locks, err := ResolveCredentialPaths("locks", lockDirectory, nil)
	if err != nil {
		return nil, err
	}
	canonical, err := privateFileAnchor(paths[0])
	if err != nil {
		return nil, err
	}
	directory, err := privateFileAnchor(locks[0])
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return &ManagedXAIFileStore{path: canonical, lockDirectory: directory, ctx: ctx, clock: clock}, nil
}
func (s *ManagedXAIFileStore) ReadDocument() (ManagedCredentialDocument, error) {
	canonical, err := privateFileCanonical(s.path)
	if err != nil {
		return ManagedCredentialDocument{}, err
	}
	return readManagedPrivateDocument(privateFileSource{canonical, s.ctx})
}
func readManagedPrivateDocument(source privateFileSource) (ManagedCredentialDocument, error) {
	envelope, err := subscriptionRenewalObject(nil, func(any) lmResult[map[string]any] { return PublicReadManagedFile(source, canonicalRateLimitHeaders) })
	if err != nil {
		return ManagedCredentialDocument{}, err
	}
	wire, err := json.Marshal(envelope["document"])
	if err != nil {
		return ManagedCredentialDocument{}, privateStoreUnavailable()
	}
	decoder := json.NewDecoder(bytes.NewReader(wire))
	decoder.UseNumber()
	var data map[string]any
	if err = decoder.Decode(&data); err != nil {
		return ManagedCredentialDocument{}, privateStoreUnavailable()
	}
	return ManagedCredentialDocument{Data: data}, nil
}
func (s *ManagedXAIFileStore) AcquireRenewal(timeoutMilliseconds int64) (lease SubscriptionRenewalSession, failure error) {
	defer func() {
		if recover() != nil {
			lease = nil
			failure = privateStoreUnavailable()
		}
	}()
	if timeoutMilliseconds <= 0 {
		return nil, privateStoreUnavailable()
	}
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	budget := time.Duration(1<<63 - 1)
	if timeoutMilliseconds <= int64(budget/time.Millisecond) {
		budget = time.Duration(timeoutMilliseconds) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(s.ctx, budget)
	defer cancel()
	waitFailure := func() error {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		native, err := NewError(LockTimeoutError, "credential file lock deadline exceeded", ErrorOptions{})
		if err != nil {
			return err
		}
		return native
	}
	canonical, err := privateFileCanonical(s.path)
	if err != nil {
		return nil, err
	}
	parent, err := privateFileCanonical(s.lockDirectory)
	if err != nil {
		return nil, err
	}
	lockPath := filepath.Join(parent, CredentialLockFilename(canonical))
	if err := os.MkdirAll(parent, 0700); err != nil {
		return nil, privateStoreUnavailable()
	}
	info, err := os.Stat(parent)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return nil, privateStoreUnavailable()
	}
	file, err := privateFileOpen(lockPath, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, privateStoreUnavailable()
	}
	acquired := false
	defer func() {
		if !acquired {
			file.Close()
		}
	}()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, privateStoreUnavailable()
	}
	if err = file.Chmod(0600); err != nil {
		return nil, privateStoreUnavailable()
	}
	for {
		if ctx.Err() != nil {
			return nil, waitFailure()
		}
		ok, err := privateFileTryLock(file.Fd())
		if err != nil {
			return nil, privateStoreUnavailable()
		}
		if ok {
			if ctx.Err() != nil {
				return nil, waitFailure()
			}
			current, resolveErr := privateFileCanonical(s.path)
			directory, dirErr := privateFileCanonical(s.lockDirectory)
			if resolveErr != nil || dirErr != nil || current != canonical || directory != parent {
				return nil, privateStoreUnavailable()
			}
			acquired = true
			return &managedXAIFileSession{store: s, source: privateFileSource{canonical, s.ctx}, lock: file}, nil
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return nil, waitFailure()
		case <-timer.C:
		}
	}
}

type managedXAIFileSession struct {
	store  *ManagedXAIFileStore
	source privateFileSource
	lock   *os.File
	closed bool
}

func (s *managedXAIFileSession) ReadRenewalState() (any, error) {
	if s.closed {
		return nil, privateStoreUnavailable()
	}
	document, err := readManagedPrivateDocument(s.source)
	if err != nil {
		return nil, err
	}
	return callNativeResult(document.Data, func(raw any) lmResult[map[string]any] { return ManagedXaiView(raw.(map[string]any)) })
}
func (s *managedXAIFileSession) update(revision, action string, material map[string]any, stamp string) (failure error) {
	defer func() {
		if recover() != nil {
			failure = privateStoreUnavailable()
		}
	}()
	if s.closed {
		return privateStoreUnavailable()
	}
	_, err := subscriptionRenewalObject(material, func(raw any) lmResult[map[string]any] {
		return PublicUpdateManagedXaiFile(s.source, revision, action, raw.(map[string]any), stamp, canonicalRateLimitHeaders)
	})
	return err
}
func (s *managedXAIFileSession) MarkRenewalInFlight(revision string) (failure error) {
	defer func() {
		if recover() != nil {
			failure = privateStoreUnavailable()
		}
	}()
	return s.update(revision, "mark", map[string]any{}, s.store.clock.Now().UTC().Format(time.RFC3339Nano))
}
func (s *managedXAIFileSession) CommitRenewal(revision string, value SubscriptionRenewalResult) error {
	wire, err := json.Marshal(value)
	if err != nil {
		return privateStoreUnavailable()
	}
	decoder := json.NewDecoder(bytes.NewReader(wire))
	decoder.UseNumber()
	var material map[string]any
	if err = decoder.Decode(&material); err != nil {
		return privateStoreUnavailable()
	}
	return s.update(revision, "commit", material, "")
}
func (s *managedXAIFileSession) SettleRenewal(revision, state string) error {
	return s.update(revision, state, map[string]any{}, "")
}
func (s *managedXAIFileSession) ReleaseRenewal() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if err := s.lock.Close(); err != nil {
		return privateStoreUnavailable()
	}
	return nil
}

func (s *managedXAIFileSession) String() string   { return "ManagedXAIFileSession(<redacted>)" }
func (s *managedXAIFileSession) GoString() string { return s.String() }

// CollectionLimitInfo keeps native event references outside JSON and Core until
// Partial is requested. Only metadata and envelope lengths enter error policy.
type CollectionLimitInfo struct {
	Limit                  *string
	Maximum, RetainedBytes *json.Number
	RetainedEvents         json.Number
	PartialEvents          []LiveServerEvent
	RejectedEvent          *LiveServerEvent
}

func (v CollectionLimitInfo) String() string   { return "CollectionLimitInfo(<runtime events>)" }
func (v CollectionLimitInfo) GoString() string { return v.String() }
func captureCollectionInfo(source *CollectionLimitInfo) (*CollectionLimitInfo, error) {
	out := &CollectionLimitInfo{PartialEvents: []LiveServerEvent{}}
	if source == nil {
		return out, nil
	}
	*out = *source
	out.PartialEvents = append([]LiveServerEvent{}, source.PartialEvents...)
	for _, event := range out.PartialEvents {
		if event.Value() == nil {
			return nil, &ValidationError{Type: "TypeError", Message: "partial_events must contain native live-server events"}
		}
	}
	if source.RejectedEvent != nil {
		if source.RejectedEvent.Value() == nil {
			return nil, &ValidationError{Type: "TypeError", Message: "rejected_event must be a native live-server event"}
		}
		event := *source.RejectedEvent
		out.RejectedEvent = &event
	}
	return out, nil
}

// Turn is an in-memory materialized result. Collection-error partials always
// carry Core's incomplete/false outcome, even after a retained tool call.
type Turn struct {
	EndedBy        string
	Text           string
	Audio          []byte
	AudioMediaType *string
	ToolCalls      []ToolCallInfo
	Usage          *Usage
	Error          *ErrorDetail
	Events         []LiveServerEvent
	ok             bool
}

func (v Turn) OK() bool         { return v.ok }
func (v Turn) String() string   { return "Turn(<materialized>)" }
func (v Turn) GoString() string { return v.String() }
func (v CollectionLimitInfo) Partial() (Turn, error) {
	events := append([]LiveServerEvent{}, v.PartialEvents...)
	return materializeNativeTurn(events, PublicCollectionPartial)
}
func materializeNativeTurn(events []LiveServerEvent, project func(any, map[string]string) lmResult[LivePartialProjection]) (Turn, error) {
	projection, err := callNativeResult(events, func(raw any) lmResult[LivePartialProjection] { return project(raw, canonicalRateLimitHeaders) })
	if err != nil {
		return Turn{}, err
	}
	turn := Turn{EndedBy: projection.EndedBy, Text: projection.Text, Events: events, Audio: []byte{}, ToolCalls: []ToolCallInfo{}, ok: projection.Ok}
	if projection.AudioMediaType != nil {
		media := projection.AudioMediaType.(string)
		turn.AudioMediaType = &media
	}
	for _, chunk := range projection.AudioChunks {
		decoded, err := base64.StdEncoding.DecodeString(chunk)
		if err != nil {
			return Turn{}, &ValidationError{Type: "ValueError", Message: "invalid checked base64 audio"}
		}
		turn.Audio = append(turn.Audio, decoded...)
	}
	for _, index := range projection.ToolIndices {
		event := events[int(index.Int64())].Value().(*LiveServerToolCallEvent)
		turn.ToolCalls = append(turn.ToolCalls, ToolCallInfo{ID: event.ID, Name: event.Name, Input: event.Input})
	}
	if projection.Usage != nil {
		turn.Usage, err = callNative[*Usage](projection.Usage, lm_read_usage)
		if err != nil {
			return Turn{}, err
		}
	}
	if projection.Error != nil {
		turn.Error, err = callNative[*ErrorDetail](projection.Error, lm_read_error_detail)
		if err != nil {
			return Turn{}, err
		}
	}
	return turn, nil
}

// LiveEventSource supplies canonical events. A TurnView never closes its source.
// io.EOF means the source closed before a turn boundary. Context cancellation
// propagates without sealing the view; other source errors retain their identity.
type LiveEventSource interface {
	Recv(context.Context) (LiveServerEvent, error)
}
type LiveEventSourceFunc func(context.Context) (LiveServerEvent, error)

func (f LiveEventSourceFunc) Recv(ctx context.Context) (LiveServerEvent, error) { return f(ctx) }

type TurnViewOptions struct{ MaxBytes, MaxEvents *json.Number }

// TurnView owns one bounded event history; Next and Result allow one active
// reader. Context cancellation stops that read, never the underlying session.
type TurnView struct {
	mu                sync.Mutex
	reading           bool
	source            LiveEventSource
	limits            LiveCollectionLimits
	events            []LiveServerEvent
	retained          *big.Int
	done, lastTool    bool
	failure           error
	collectionFailure *Error
	result            *Turn
}

func NewTurnView(source LiveEventSource, options TurnViewOptions) (*TurnView, error) {
	if source == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "turn view requires an event source"}
	}
	raw := map[string]any{}
	if options.MaxBytes != nil {
		raw["max_bytes"] = *options.MaxBytes
	}
	if options.MaxEvents != nil {
		raw["max_events"] = *options.MaxEvents
	}
	result := PublicLiveCollectionConfigure(raw)
	if result.Failure != nil {
		return nil, &ValidationError{Type: result.Failure.Type, Message: result.Failure.Message}
	}
	return &TurnView{source: source, limits: result.Value, events: []LiveServerEvent{}, retained: new(big.Int)}, nil
}
func (v *TurnView) String() string   { return "TurnView(<runtime events>)" }
func (v *TurnView) GoString() string { return v.String() }
func (v *TurnView) beginRead(ctx context.Context) error {
	if ctx == nil {
		return &ValidationError{Type: "TypeError", Message: "turn reader requires a context"}
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.reading {
		return &ValidationError{Type: "RuntimeError", Message: "turn view already has an active reader"}
	}
	v.reading = true
	return nil
}
func (v *TurnView) endRead() { v.mu.Lock(); v.reading = false; v.mu.Unlock() }
func (v *TurnView) RetainedBytes() json.Number {
	v.mu.Lock()
	defer v.mu.Unlock()
	return json.Number(v.retained.String())
}
func (v *TurnView) RetainedEvents() int { v.mu.Lock(); defer v.mu.Unlock(); return len(v.events) }
func (v *TurnView) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	checked := PublicTurnClose(v.reading)
	if checked.Failure != nil {
		return &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	v.done = checked.Value
	return nil
}
func (v *TurnView) Snapshot() (Turn, error) {
	v.mu.Lock()
	events := append([]LiveServerEvent{}, v.events...)
	partial := v.collectionFailure != nil
	v.mu.Unlock()
	if partial {
		return materializeNativeTurn(events, PublicCollectionPartial)
	}
	return materializeNativeTurn(events, PublicTurnSnapshot)
}

// failOwned is called with the envelope mutex held. Payloads never enter Core.
func (v *TurnView) failOwned(reason string, maximum *big.Int, rejected *LiveServerEvent) error {
	descriptor := LiveTurnBuildFailure(reason)
	options := ErrorOptions{}
	if descriptor.Limit != "" {
		max := json.Number(maximum.String())
		bytes := json.Number(v.retained.String())
		limit := descriptor.Limit
		options.CollectionLimit = &CollectionLimitInfo{Limit: &limit, Maximum: &max, RetainedBytes: &bytes, PartialEvents: v.events, RejectedEvent: rejected}
	}
	failure, err := NewError(ErrorKind(descriptor.Kind), descriptor.Message, options)
	if err != nil {
		v.failure = err
		return err
	}
	v.failure = failure
	v.done = true
	if options.CollectionLimit != nil {
		v.collectionFailure = failure
	}
	return failure
}
func (v *TurnView) nextOwned(ctx context.Context) (LiveServerEvent, error) {
	v.mu.Lock()
	action := PublicTurnNextAction(v.failure != nil, v.done, LiveCollectionCountFull(v.limits, big.NewInt(int64(len(v.events)))))
	switch action {
	case "failure":
		failure := v.failure
		v.mu.Unlock()
		return LiveServerEvent{}, failure
	case "stop":
		v.mu.Unlock()
		return LiveServerEvent{}, io.EOF
	case "max_events":
		failure := v.failOwned(action, v.limits.MaxEvents, nil)
		v.mu.Unlock()
		return LiveServerEvent{}, failure
	}
	v.mu.Unlock()
	event, err := v.source.Recv(ctx)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return LiveServerEvent{}, err
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		if err == io.EOF {
			return LiveServerEvent{}, v.failOwned("source_closed", nil, nil)
		}
		v.failure = err
		return LiveServerEvent{}, err
	}
	admission, err := callNativeResult(event, func(raw any) lmResult[LiveCollectionAdmission] {
		return LiveCollectionAdmit(v.limits, v.retained, raw, canonicalRateLimitHeaders)
	})
	v.mu.Lock()
	defer v.mu.Unlock()
	if err != nil {
		v.failure = err
		return LiveServerEvent{}, err
	}
	if !admission.Fits {
		return LiveServerEvent{}, v.failOwned("max_bytes", v.limits.MaxBytes, &event)
	}
	v.events = append(v.events, event)
	v.retained = admission.RetainedBytes
	v.done = admission.Terminal
	v.lastTool = admission.ToolCall
	return event, nil
}
func (v *TurnView) Next(ctx context.Context) (LiveServerEvent, error) {
	if err := v.beginRead(ctx); err != nil {
		return LiveServerEvent{}, err
	}
	defer v.endRead()
	return v.nextOwned(ctx)
}
func (v *TurnView) Result(ctx context.Context) (*Turn, error) {
	if err := v.beginRead(ctx); err != nil {
		return nil, err
	}
	defer v.endRead()
	for {
		v.mu.Lock()
		action := PublicTurnResultAction(v.result != nil, v.failure != nil, v.done, v.lastTool)
		switch action {
		case "cached":
			cached := v.result
			v.mu.Unlock()
			return cached, nil
		case "failure":
			failure := v.failure
			v.mu.Unlock()
			return nil, failure
		case "seal":
			v.mu.Unlock()
			turn, err := v.Snapshot()
			if err != nil {
				return nil, err
			}
			checked := LiveTurnRequireComplete(turn.EndedBy)
			if checked.Failure != nil {
				failure, err := NewError(ErrorKind(checked.Failure.Type), checked.Failure.Message, ErrorOptions{})
				if err != nil {
					return nil, err
				}
				return nil, failure
			}
			v.mu.Lock()
			v.done = true
			v.result = &turn
			v.mu.Unlock()
			return &turn, nil
		default:
			v.mu.Unlock()
			if _, err := v.nextOwned(ctx); err != nil {
				return nil, err
			}
		}
	}
}

// StreamCoalescer merges adapter terminal frames through shared Core. Call
// Finish only on proven input exhaustion, never merely on a finish frame.
// It performs no source IO and does not assemble a Response.
type StreamCoalescerOptions struct {
	Model       *string
	Adaptations []*Adaptation
}
type StreamCoalescer struct {
	mu    sync.Mutex
	state StreamCoalesceState
}

func NewStreamCoalescer(options StreamCoalescerOptions) (*StreamCoalescer, error) {
	raw := map[string]any{}
	if options.Model != nil {
		raw["model"] = *options.Model
	}
	if options.Adaptations != nil {
		raw["adaptations"] = options.Adaptations
	}
	state, err := callNativeResult(raw, func(input any) lmResult[StreamCoalesceState] {
		object := lmJSONObject(input)
		if object.Failure != nil {
			return lmResultError[StreamCoalesceState](*object.Failure)
		}
		return PublicStreamCoalescerInit(object.Value)
	})
	if err != nil {
		return nil, err
	}
	return &StreamCoalescer{state: state}, nil
}
func (c *StreamCoalescer) String() string   { return "StreamCoalescer(<runtime metadata>)" }
func (c *StreamCoalescer) GoString() string { return c.String() }
func streamCoalesceOutputs(step StreamCoalesceStep, input *StreamEvent) ([]StreamEvent, error) {
	outputs := []StreamEvent{}
	if step.Before != nil {
		event, err := callNative[StreamEvent](step.Before, lm_read_stream_event)
		if err != nil {
			return nil, err
		}
		outputs = append(outputs, event)
	}
	if step.EmitInput {
		outputs = append(outputs, *input)
	}
	if step.End != nil {
		event, err := callNative[StreamEvent](step.End, lm_read_stream_event)
		if err != nil {
			return nil, err
		}
		outputs = append(outputs, event)
	}
	return outputs, nil
}
func (c *StreamCoalescer) Push(event StreamEvent) ([]StreamEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	step, err := callNativeResult(event, func(raw any) lmResult[StreamCoalesceStep] {
		return PublicStreamCoalescerPush(c.state, raw, canonicalRateLimitHeaders)
	})
	if err != nil {
		return nil, err
	}
	outputs, err := streamCoalesceOutputs(step, &event)
	if err != nil {
		return nil, err
	}
	c.state = step.State
	return outputs, nil
}
func (c *StreamCoalescer) Finish() ([]StreamEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	result := PublicStreamCoalescerFinish(c.state)
	if result.Failure != nil {
		return nil, &ValidationError{Type: result.Failure.Type, Message: result.Failure.Message}
	}
	outputs, err := streamCoalesceOutputs(result.Value, nil)
	if err != nil {
		return nil, err
	}
	c.state = result.Value.State
	return outputs, nil
}

// StreamEventSource provides adapter events. CoalescedStream owns closing its
// source when it implements io.Closer. EOF alone proves input exhaustion.
type StreamEventSource interface {
	Recv(context.Context) (StreamEvent, error)
}
type StreamEventSourceFunc func(context.Context) (StreamEvent, error)

func (f StreamEventSourceFunc) Recv(ctx context.Context) (StreamEvent, error) { return f(ctx) }

type CoalescedStream struct {
	mu            sync.Mutex
	reading       bool
	source        StreamEventSource
	engine        *StreamCoalescer
	state         CoalescedSourceState
	pending       []StreamEvent
	failure       error
	cleanupErrors []error
}

func NewCoalescedStream(source StreamEventSource, options StreamCoalescerOptions) (*CoalescedStream, error) {
	if source == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "coalesced stream requires an event source"}
	}
	engine, err := NewStreamCoalescer(options)
	if err != nil {
		return nil, err
	}
	return &CoalescedStream{source: source, engine: engine, state: PublicCoalescedSourceInit(), pending: []StreamEvent{}, cleanupErrors: []error{}}, nil
}
func (s *CoalescedStream) String() string   { return "CoalescedStream(<runtime events>)" }
func (s *CoalescedStream) GoString() string { return s.String() }
func (s *CoalescedStream) CleanupErrors() []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]error{}, s.cleanupErrors...)
}
func (s *CoalescedStream) endRead() { s.mu.Lock(); s.reading = false; s.mu.Unlock() }

// closeOwned marks the effect consumed before calling foreign Close code. Its
// caller owns the active-reader slot; no envelope lock crosses foreign IO.
func (s *CoalescedStream) closeOwned() error {
	s.mu.Lock()
	checked := PublicCoalescedSourceClose(s.state, false)
	if checked.Failure != nil {
		s.mu.Unlock()
		return &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	decision := checked.Value
	s.state = decision.State
	s.pending = nil
	s.mu.Unlock()
	if !decision.CloseSource {
		return nil
	}
	closer, ok := s.source.(io.Closer)
	if !ok {
		return nil
	}
	cleanup := closer.Close()
	if cleanup == nil {
		return nil
	}
	s.mu.Lock()
	s.cleanupErrors = append(s.cleanupErrors, cleanup)
	action := StreamCleanupAction(s.failure != nil, s.state.YieldedEnd)
	if action == "raise" {
		s.failure = cleanup
	}
	s.mu.Unlock()
	switch action {
	case "warn":
		slog.Warn("stream cleanup failed after merged end; the stream remains complete", "error_type", fmt.Sprintf("%T", cleanup))
	case "raise":
		return cleanup
	}
	return nil
}
func (s *CoalescedStream) Close() error {
	s.mu.Lock()
	checked := PublicCoalescedSourceClose(s.state, s.reading)
	if checked.Failure != nil {
		s.mu.Unlock()
		return &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	// closeOwned performs the checked state transition while this slot protects IO.
	s.reading = true
	s.mu.Unlock()
	defer s.endRead()
	return s.closeOwned()
}
func (s *CoalescedStream) failOwned(failure error) (StreamEvent, error) {
	s.mu.Lock()
	s.failure = failure
	s.mu.Unlock()
	if cleanup := s.closeOwned(); cleanup != nil {
		return StreamEvent{}, cleanup
	}
	return StreamEvent{}, failure
}
func (s *CoalescedStream) Next(ctx context.Context) (StreamEvent, error) {
	if ctx == nil {
		return StreamEvent{}, &ValidationError{Type: "TypeError", Message: "stream reader requires a context"}
	}
	s.mu.Lock()
	if s.reading {
		s.mu.Unlock()
		return StreamEvent{}, &ValidationError{Type: "RuntimeError", Message: "coalesced stream already has an active reader"}
	}
	s.reading = true
	s.mu.Unlock()
	defer s.endRead()
	for {
		s.mu.Lock()
		action := PublicCoalescedSourceAction(s.state, len(s.pending) > 0, s.failure != nil)
		switch action {
		case "failure":
			failure := s.failure
			s.mu.Unlock()
			return StreamEvent{}, failure
		case "emit":
			event := s.pending[0]
			s.pending[0] = StreamEvent{}
			s.pending = s.pending[1:]
			s.state = CoalescedSourceYield(s.state, event.Kind())
			s.mu.Unlock()
			return event, nil
		case "stop":
			s.mu.Unlock()
			return StreamEvent{}, io.EOF
		case "cleanup":
			s.mu.Unlock()
			if err := s.closeOwned(); err != nil {
				return StreamEvent{}, err
			}
			return StreamEvent{}, io.EOF
		default:
			s.mu.Unlock()
		}
		event, err := s.source.Recv(ctx)
		if err != nil {
			if err != io.EOF {
				return s.failOwned(err)
			}
			terminal, err := s.engine.Finish()
			if err != nil {
				return s.failOwned(err)
			}
			s.mu.Lock()
			s.pending = terminal
			s.state = CoalescedSourceExhausted(s.state)
			s.mu.Unlock()
			continue
		}
		events, err := s.engine.Push(event)
		if err != nil {
			return s.failOwned(err)
		}
		s.mu.Lock()
		s.pending = events
		s.mu.Unlock()
	}
}
func (s *CoalescedStream) Recv(ctx context.Context) (StreamEvent, error) { return s.Next(ctx) }

// StreamAccumulator is a push-based canonical event engine. Response projects
// the current state without asserting source completion; strict stream wrappers
// must separately require the end event and reject any trailing event.
type StreamAccumulator struct {
	mu    sync.Mutex
	state StreamAssemblyState
}

func NewStreamAccumulator(request Request) (*StreamAccumulator, error) {
	state, err := callNativeResult(request, func(raw any) lmResult[StreamAssemblyState] {
		return PublicStreamAccumulatorInit(raw, canonicalEffortBudgets)
	})
	if err != nil {
		return nil, err
	}
	return &StreamAccumulator{state: state}, nil
}
func (a *StreamAccumulator) String() string   { return "StreamAccumulator(<runtime state>)" }
func (a *StreamAccumulator) GoString() string { return a.String() }
func (a *StreamAccumulator) Push(event StreamEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	state, err := callNativeResult(event, func(raw any) lmResult[StreamAssemblyState] {
		return PublicStreamAccumulatorPush(a.state, raw, canonicalRateLimitHeaders)
	})
	if err != nil {
		return err
	}
	a.state = state
	return nil
}
func (a *StreamAccumulator) Response() (*Response, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	checked := PublicStreamAccumulatorResponse(a.state)
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	projection := checked.Value
	response, err := callNative[*Response](projection.Response, lm_read_response)
	if err != nil {
		return nil, err
	}
	if projection.ErrorKind != "" {
		index := lmJSONInteger(projection.PartIndex)
		if index.Failure != nil {
			return nil, &ValidationError{Type: index.Failure.Type, Message: index.Failure.Message}
		}
		number := json.Number(index.Value.String())
		failure, err := NewError(ErrorKind(projection.ErrorKind), projection.ErrorMessage, ErrorOptions{StreamAssembly: &StreamAssemblyInfo{Partial: response, PartIndex: &number}})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return response, nil
}

// ResponseStream consumes an already-canonical source. It deliberately does
// not coalesce it: an event after end is a source defect, not another frame.
// Next yields text; NextEvent/Recv yield canonical events. Response drains the
// source, validates completion, and returns one cached Response.
type ResponseStream struct {
	mu            sync.Mutex
	reading       bool
	source        StreamEventSource
	accumulator   *StreamAccumulator
	state         ResponseStreamState
	response      *Response
	failure       error
	cleanupErrors []error
}

func NewResponseStream(source StreamEventSource, request Request) (*ResponseStream, error) {
	if source == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "response stream requires an event source"}
	}
	accumulator, err := NewStreamAccumulator(request)
	if err != nil {
		return nil, err
	}
	return &ResponseStream{source: source, accumulator: accumulator, state: PublicResponseStreamInit(), cleanupErrors: []error{}}, nil
}
func (s *ResponseStream) String() string   { return "ResponseStream(<runtime events>)" }
func (s *ResponseStream) GoString() string { return s.String() }
func (s *ResponseStream) CleanupErrors() []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]error{}, s.cleanupErrors...)
}
func (s *ResponseStream) beginRead(ctx context.Context) error {
	if ctx == nil {
		return &ValidationError{Type: "TypeError", Message: "response reader requires a context"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reading {
		return &ValidationError{Type: "RuntimeError", Message: "response stream already has an active reader"}
	}
	s.reading = true
	return nil
}
func (s *ResponseStream) endRead() { s.mu.Lock(); s.reading = false; s.mu.Unlock() }
func (s *ResponseStream) assemblyFailure(reason string, partial *Response) error {
	descriptor := ResponseStreamAssemblyFailure(reason)
	failure, err := NewError(ErrorKind(descriptor.Kind), descriptor.Message, ErrorOptions{StreamAssembly: &StreamAssemblyInfo{Partial: partial}})
	if err != nil {
		return err
	}
	return failure
}
func (s *ResponseStream) partialResponse() *Response {
	response, err := s.accumulator.Response()
	if err == nil {
		return response
	}
	var native *Error
	if errors.As(err, &native) && native.StreamAssembly != nil {
		return native.StreamAssembly.Partial
	}
	return nil
}
func (s *ResponseStream) warnCleanup(failure error) {
	s.mu.Lock()
	s.cleanupErrors = append(s.cleanupErrors, failure)
	s.mu.Unlock()
	slog.Warn("stream source failed after completed response; the Response is returned unchanged", "error_type", fmt.Sprintf("%T", failure))
}
func (s *ResponseStream) closeOwned(explicit bool) error {
	s.mu.Lock()
	checked := PublicResponseStreamClose(s.state, false)
	if checked.Failure != nil {
		s.mu.Unlock()
		return &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	decision := checked.Value
	s.state = decision.State
	s.mu.Unlock()
	if !decision.CloseSource {
		return nil
	}
	closer, ok := s.source.(io.Closer)
	if !ok {
		return nil
	}
	cleanup := closer.Close()
	if cleanup == nil {
		return nil
	}
	s.mu.Lock()
	action := ResponseStreamCleanupAction(s.failure != nil, s.response != nil, explicit)
	if action == "raise" {
		s.failure = cleanup
	}
	if action != "warn" {
		s.cleanupErrors = append(s.cleanupErrors, cleanup)
	}
	s.mu.Unlock()
	switch action {
	case "warn":
		s.warnCleanup(cleanup)
	case "raise", "raise_keep":
		return cleanup
	}
	return nil
}
func (s *ResponseStream) failOwned(failure error) (StreamEvent, error) {
	s.mu.Lock()
	s.failure = failure
	s.mu.Unlock()
	if cleanup := s.closeOwned(false); cleanup != nil {
		return StreamEvent{}, cleanup
	}
	return StreamEvent{}, failure
}
func (s *ResponseStream) Close() error {
	s.mu.Lock()
	checked := PublicResponseStreamClose(s.state, s.reading)
	if checked.Failure != nil {
		s.mu.Unlock()
		return &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	recordIncomplete := ResponseStreamCloseIncomplete(s.state, s.failure != nil, s.response != nil)
	s.reading = true
	s.mu.Unlock()
	defer s.endRead()
	if recordIncomplete {
		failure := s.assemblyFailure("closed", s.partialResponse())
		s.mu.Lock()
		s.failure = failure
		s.mu.Unlock()
	}
	return s.closeOwned(true)
}
func (s *ResponseStream) nextEventOwned(ctx context.Context) (StreamEvent, error) {
	s.mu.Lock()
	action := PublicResponseStreamAction(s.state, s.failure != nil, s.response != nil, false)
	switch action {
	case "failure":
		failure := s.failure
		s.mu.Unlock()
		return StreamEvent{}, failure
	case "stop":
		s.mu.Unlock()
		return StreamEvent{}, io.EOF
	}
	s.mu.Unlock()
	event, err := s.source.Recv(ctx)
	if err != nil {
		s.mu.Lock()
		response := s.response
		s.mu.Unlock()
		if err == io.EOF {
			if response == nil {
				return s.failOwned(s.assemblyFailure("missing", s.partialResponse()))
			}
			if cleanup := s.closeOwned(false); cleanup != nil {
				return StreamEvent{}, cleanup
			}
			return StreamEvent{}, io.EOF
		}
		nativeKind := ""
		var native *Error
		if errors.As(err, &native) {
			nativeKind = string(native.Kind)
		}
		if ResponseStreamReadFailureAction(response != nil, nativeKind) == "warn" {
			s.warnCleanup(err)
			if cleanup := s.closeOwned(false); cleanup != nil {
				return StreamEvent{}, cleanup
			}
			return StreamEvent{}, io.EOF
		}
		return s.failOwned(err)
	}
	s.mu.Lock()
	response := s.response
	s.mu.Unlock()
	verdict := ResponseStreamEventAction(response != nil, event.Kind())
	switch verdict {
	case "trailing":
		return s.failOwned(s.assemblyFailure("trailing", response))
	case "error":
		detail, err := callNativeResult(event, func(raw any) lmResult[StreamEventFailure] {
			return ResponseStreamEventError(raw, canonicalRateLimitHeaders)
		})
		if err != nil {
			return s.failOwned(err)
		}
		failure, err := errorFromMetadata(ErrorKind(detail.Kind), detail.Metadata)
		if err != nil {
			return s.failOwned(err)
		}
		return s.failOwned(nativeStreamContext(s.source).enrich(failure))
	}
	if err = s.accumulator.Push(event); err != nil {
		return s.failOwned(err)
	}
	if verdict == "end" {
		response, err = s.accumulator.Response()
		if err != nil {
			return s.failOwned(err)
		}
		s.mu.Lock()
		s.response = response
		s.mu.Unlock()
	}
	return event, nil
}
func (s *ResponseStream) NextEvent(ctx context.Context) (StreamEvent, error) {
	if err := s.beginRead(ctx); err != nil {
		return StreamEvent{}, err
	}
	defer s.endRead()
	return s.nextEventOwned(ctx)
}
func (s *ResponseStream) Recv(ctx context.Context) (StreamEvent, error) { return s.NextEvent(ctx) }
func (s *ResponseStream) Next(ctx context.Context) (string, error) {
	if err := s.beginRead(ctx); err != nil {
		return "", err
	}
	defer s.endRead()
	for {
		event, err := s.nextEventOwned(ctx)
		if err != nil {
			return "", err
		}
		// Project only physical tag/text fields of an already-checked event. Opaque
		// payloads and the cached Response never cross a JSON boundary to yield text.
		deltaTag := ""
		var rawText any
		if variant, ok := event.Value().(*StreamDeltaEvent); ok && variant.Delta != nil {
			deltaTag = variant.Delta.Kind()
			switch value := variant.Delta.Value().(type) {
			case *TextDelta:
				if value.Text != nil {
					rawText = *value.Text
				}
			case *ThinkingDelta:
				if value.Text != nil {
					rawText = *value.Text
				}
			}
		}
		checked := PublicResponseStreamText(event.Kind(), deltaTag, rawText)
		if checked.Failure != nil {
			_, failure := s.failOwned(&ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message})
			return "", failure
		}
		if checked.Value.Emit {
			return checked.Value.Text, nil
		}
	}
}
func (s *ResponseStream) Response(ctx context.Context) (*Response, error) {
	if err := s.beginRead(ctx); err != nil {
		return nil, err
	}
	defer s.endRead()
	for {
		s.mu.Lock()
		action := PublicResponseStreamAction(s.state, s.failure != nil, s.response != nil, true)
		switch action {
		case "failure":
			failure := s.failure
			s.mu.Unlock()
			return nil, failure
		case "cached":
			response := s.response
			s.mu.Unlock()
			return response, nil
		case "incomplete":
			s.mu.Unlock()
			_, err := s.failOwned(s.assemblyFailure("missing", s.partialResponse()))
			return nil, err
		default:
			s.mu.Unlock()
		}
		if _, err := s.nextEventOwned(ctx); err != nil && err != io.EOF {
			return nil, err
		}
	}
}

// MaterializeResponse consumes a canonical source through the same strict
// reader as ResponseStream. Use the diagnostic form when cleanup evidence is
// needed programmatically without wrapping a native primary error.
func MaterializeResponse(ctx context.Context, source StreamEventSource, request Request) (*Response, error) {
	response, _, err := MaterializeResponseWithDiagnostics(ctx, source, request)
	return response, err
}
func MaterializeResponseWithDiagnostics(ctx context.Context, source StreamEventSource, request Request) (*Response, []error, error) {
	if ctx == nil {
		return nil, []error{}, &ValidationError{Type: "TypeError", Message: "response reader requires a context"}
	}
	stream, err := NewResponseStream(source, request)
	if err != nil {
		return nil, []error{}, err
	}
	response, err := stream.Response(ctx)
	return response, stream.CleanupErrors(), err
}

// SSEEvent is a decoded protocol frame, not a canonical model event.
// Event distinguishes an absent name (nil) from an explicitly empty name.
type SSEEvent struct {
	Event *string
	Data  string
}

func (e SSEEvent) String() string   { return "SSEEvent(<protocol data>)" }
func (e SSEEvent) GoString() string { return e.String() }

// SSEOptions has no default caps. Limits are exact integers or nil.
type SSEOptions struct {
	MaxLineBytes  any
	MaxEventBytes any
}
type SSEParser struct {
	mu      sync.Mutex
	state   SSEState
	failure error
}

func NewSSEParser(options SSEOptions) (*SSEParser, error) {
	state, err := callNativeResult(map[string]any{"max_line_bytes": options.MaxLineBytes, "max_event_bytes": options.MaxEventBytes}, func(raw any) lmResult[SSEState] { return PublicSseInit(raw.(map[string]any)) })
	if err != nil {
		return nil, err
	}
	return &SSEParser{state: state}, nil
}
func (p *SSEParser) String() string   { return "SSEParser(<runtime state>)" }
func (p *SSEParser) GoString() string { return p.String() }
func coreNativeFailure(failure *lmError) error {
	if info := SchemaErrorInfoLmApi(failure.Type); info.Failure == nil {
		native, err := NewError(ErrorKind(failure.Type), failure.Message, ErrorOptions{})
		if err != nil {
			return err
		}
		return native
	}
	return &ValidationError{Type: failure.Type, Message: failure.Message}
}
func sseEvent(step SSEStep) *SSEEvent {
	if !step.Emit {
		return nil
	}
	event := &SSEEvent{Data: step.Data}
	if step.Event != nil {
		name := step.Event.(string)
		event.Event = &name
	}
	return event
}
func (p *SSEParser) checkBytes(n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failure != nil {
		return p.failure
	}
	result := PublicSseBudget(p.state, big.NewInt(int64(n)))
	if result.Failure != nil {
		p.failure = coreNativeFailure(result.Failure)
	}
	return p.failure
}

// PushLine accepts one complete raw byte line, including its delimiter if any.
// It returns nil when that line does not dispatch a frame.
func (p *SSEParser) PushLine(raw []byte) (*SSEEvent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failure != nil {
		return nil, p.failure
	}
	count := PublicSseBudget(p.state, big.NewInt(int64(len(raw))))
	if count.Failure != nil {
		p.failure = coreNativeFailure(count.Failure)
		return nil, p.failure
	}
	step := SseLine(p.state, lmDecodeUTF8Replacing(raw), count.Value)
	p.state = step.State
	return sseEvent(step), nil
}

// Finish asserts proven exhaustion and dispatches pending data once.
func (p *SSEParser) Finish() (*SSEEvent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failure != nil {
		return nil, p.failure
	}
	step := PublicSseFinish(p.state)
	p.state = step.State
	return sseEvent(step), nil
}

// Close drops pending data without asserting exhaustion.
func (p *SSEParser) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state = PublicSseAbort(p.state)
	return nil
}

// SSEByteSource writes bytes into the reader-owned buffer. As with io.Reader,
// bytes returned with an error are consumed before that error is reported.
type SSEByteSource interface {
	Read(context.Context, []byte) (int, error)
}
type SSEByteSourceFunc func(context.Context, []byte) (int, error)

func (f SSEByteSourceFunc) Read(ctx context.Context, buffer []byte) (int, error) {
	return f(ctx, buffer)
}

// SSEReader frames LF-delimited raw byte lines in linear time. It does not own
// source lifetime implicitly: EOF/errors do not close it; explicit Close does.
type SSEReader struct {
	mu        sync.Mutex
	reading   bool
	closed    bool
	closeErr  error
	source    SSEByteSource
	parser    *SSEParser
	chunk     []byte
	offset    int
	fragments [][]byte
	pending   int
	readErr   error
	exhausted bool
	failure   error
}

func NewSSEReader(source SSEByteSource, options SSEOptions) (*SSEReader, error) {
	if source == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "SSE reader requires a byte source"}
	}
	parser, err := NewSSEParser(options)
	if err != nil {
		return nil, err
	}
	return &SSEReader{source: source, parser: parser}, nil
}
func (r *SSEReader) String() string   { return "SSEReader(<runtime state>)" }
func (r *SSEReader) GoString() string { return r.String() }
func (r *SSEReader) Next(ctx context.Context) (*SSEEvent, error) {
	r.mu.Lock()
	if r.reading {
		r.mu.Unlock()
		return nil, &ValidationError{Type: "RuntimeError", Message: "SSE reader already has an active reader"}
	}
	if r.closed {
		r.mu.Unlock()
		return nil, io.EOF
	}
	r.reading = true
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.reading = false; r.mu.Unlock() }()
	if r.failure != nil {
		return nil, r.failure
	}
	if r.exhausted {
		return nil, io.EOF
	}
	event, err := r.next(ctx)
	if err != nil && err != io.EOF {
		r.failure = err
	}
	return event, err
}
func (r *SSEReader) next(ctx context.Context) (*SSEEvent, error) {
	emptyReads := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if r.offset < len(r.chunk) {
			rest := r.chunk[r.offset:]
			end := bytes.IndexByte(rest, '\n')
			if end >= 0 {
				piece := rest[:end+1]
				r.offset += end + 1
				if err := r.parser.checkBytes(r.pending + len(piece)); err != nil {
					return nil, err
				}
				raw := piece
				if len(r.fragments) > 0 {
					raw = make([]byte, r.pending+len(piece))
					at := 0
					for _, fragment := range r.fragments {
						at += copy(raw[at:], fragment)
					}
					copy(raw[at:], piece)
				}
				r.fragments = nil
				r.pending = 0
				event, err := r.parser.PushLine(raw)
				if err != nil || event != nil {
					return event, err
				}
				continue
			}
			r.pending += len(rest)
			if err := r.parser.checkBytes(r.pending); err != nil {
				return nil, err
			}
			r.fragments = append(r.fragments, rest)
			r.offset = len(r.chunk)
		}
		if r.readErr != nil {
			err := r.readErr
			r.readErr = nil
			if err != io.EOF {
				return nil, err
			}
			r.exhausted = true
			if r.pending > 0 {
				raw := make([]byte, r.pending)
				at := 0
				for _, fragment := range r.fragments {
					at += copy(raw[at:], fragment)
				}
				r.fragments = nil
				r.pending = 0
				event, failure := r.parser.PushLine(raw)
				if failure != nil {
					return nil, failure
				}
				if event != nil {
					r.exhausted = false
					r.readErr = io.EOF
					return event, nil
				}
			}
			event, failure := r.parser.Finish()
			if failure != nil {
				return nil, failure
			}
			if event != nil {
				return event, nil
			}
			return nil, io.EOF
		}
		buffer := make([]byte, 32*1024)
		n, err := r.source.Read(ctx, buffer)
		if n < 0 || n > len(buffer) {
			return nil, &ValidationError{Type: "ValueError", Message: "SSE source returned an invalid byte count"}
		}
		r.chunk = buffer[:n]
		r.offset = 0
		r.readErr = err
		if n == 0 && err == nil {
			emptyReads++
			if emptyReads >= 100 {
				return nil, io.ErrNoProgress
			}
		} else {
			emptyReads = 0
		}
	}
}
func (r *SSEReader) Close() error {
	r.mu.Lock()
	if r.reading {
		r.mu.Unlock()
		return &ValidationError{Type: "RuntimeError", Message: "cannot close SSE reader during a read"}
	}
	if r.closed {
		err := r.closeErr
		r.mu.Unlock()
		return err
	}
	r.closed = true
	r.reading = true
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.reading = false; r.mu.Unlock() }()
	r.parser.Close()
	r.chunk = nil
	r.fragments = nil
	var err error
	if closer, ok := r.source.(io.Closer); ok {
		err = closer.Close()
	}
	r.mu.Lock()
	r.closeErr = err
	r.mu.Unlock()
	return err
}

// OpenAIChatStreamOptions supplies the resolved wire preset's usage convention.
// Empty selects the Chat dialect's in_completion rule; xAI uses separate.
type OpenAIChatStreamOptions struct{ ReasoningUsage string }

// ParseOpenAIChatUsage maps wire counters with MAP-19 settlement. It does not
// infer a provider/preset or read a model registry.
func ParseOpenAIChatUsage(value any, reasoningUsage string) (*Usage, error) {
	mapped, err := callNativeResult(value, func(raw any) lmResult[map[string]any] { return PublicChatUsage(raw, reasoningUsage) })
	if err != nil {
		return nil, err
	}
	return callNative[*Usage](mapped, lm_read_usage)
}

// ParseOpenAIChatStreamEvent decodes one raw SSE frame into adapter events.
// These may contain multiple end frames; use StreamCoalescer before ResponseStream.
func ParseOpenAIChatStreamEvent(frame SSEEvent, options OpenAIChatStreamOptions) ([]StreamEvent, error) {
	checked := PublicChatStreamEvents(frame.Data, options.ReasoningUsage, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	output := make([]StreamEvent, 0, len(checked.Value))
	for _, raw := range checked.Value {
		event, err := callNative[StreamEvent](raw, lm_read_stream_event)
		if err != nil {
			return nil, err
		}
		output = append(output, event)
	}
	return output, nil
}

// nativeSSEStream adapts protocol IO to a checked frame decoder. It contains
// no provider dispatch, field mapping or completion inference.
type nativeSSEStream struct {
	mu        sync.Mutex
	reading   bool
	closed    bool
	closeErr  error
	frames    *SSEReader
	decode    func(SSEEvent) ([]StreamEvent, error)
	finish    func() error
	abort     func()
	pending   []StreamEvent
	failure   error
	exhausted bool
}

func (s *nativeSSEStream) Recv(ctx context.Context) (StreamEvent, error) {
	s.mu.Lock()
	if s.reading {
		s.mu.Unlock()
		return StreamEvent{}, &ValidationError{Type: "RuntimeError", Message: "SSE adapter already has an active reader"}
	}
	if s.closed {
		s.mu.Unlock()
		return StreamEvent{}, io.EOF
	}
	s.reading = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.reading = false; s.mu.Unlock() }()
	if s.failure != nil {
		return StreamEvent{}, s.failure
	}
	for len(s.pending) == 0 {
		if s.exhausted {
			return StreamEvent{}, io.EOF
		}
		frame, err := s.frames.Next(ctx)
		if err == io.EOF {
			s.exhausted = true
			if s.finish != nil {
				err = s.finish()
			} else {
				err = nil
			}
		} else if err == nil {
			s.pending, err = s.decode(*frame)
		}
		if err != nil {
			s.failure = err
			return StreamEvent{}, err
		}
	}
	event := s.pending[0]
	s.pending[0] = StreamEvent{}
	s.pending = s.pending[1:]
	return event, nil
}
func (s *nativeSSEStream) Close() error {
	s.mu.Lock()
	if s.reading {
		s.mu.Unlock()
		return &ValidationError{Type: "RuntimeError", Message: "cannot close SSE adapter during a read"}
	}
	if s.closed {
		err := s.closeErr
		s.mu.Unlock()
		return err
	}
	s.closed = true
	s.reading = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.reading = false; s.mu.Unlock() }()
	s.pending = nil
	if s.abort != nil {
		s.abort()
	}
	err := s.frames.Close()
	s.mu.Lock()
	s.closeErr = err
	s.mu.Unlock()
	return err
}

// OpenAIChatStream lazily adapts decoded SSE frames to canonical adapter events.
// Compose it with CoalescedStream for the public single-final-end trace.
type OpenAIChatStream struct{ *nativeSSEStream }

func NewOpenAIChatStream(frames *SSEReader, options OpenAIChatStreamOptions) (*OpenAIChatStream, error) {
	if frames == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "Chat stream requires an SSE reader"}
	}
	checked := WireReasoningUsage(options.ReasoningUsage)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	source := &nativeSSEStream{frames: frames, decode: func(frame SSEEvent) ([]StreamEvent, error) { return ParseOpenAIChatStreamEvent(frame, options) }}
	return &OpenAIChatStream{nativeSSEStream: source}, nil
}
func (s *OpenAIChatStream) String() string   { return "OpenAIChatStream(<runtime events>)" }
func (s *OpenAIChatStream) GoString() string { return s.String() }

// AnthropicStreamDecoder stores checked protocol state, including hidden replay
// data held until content_block_stop. It performs no source IO or coalescing.
type AnthropicStreamDecoder struct {
	mu      sync.Mutex
	state   AnthropicDecodeState
	failure error
}

func NewAnthropicStreamDecoder(model string) (*AnthropicStreamDecoder, error) {
	state, err := callNativeResult(model, func(raw any) lmResult[AnthropicDecodeState] { return PublicAnthropicDecoderInit(raw.(string)) })
	if err != nil {
		return nil, err
	}
	return &AnthropicStreamDecoder{state: state}, nil
}
func (d *AnthropicStreamDecoder) String() string   { return "AnthropicStreamDecoder(<runtime state>)" }
func (d *AnthropicStreamDecoder) GoString() string { return d.String() }
func (d *AnthropicStreamDecoder) Push(frame SSEEvent) ([]StreamEvent, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failure != nil {
		return nil, d.failure
	}
	checked := PublicAnthropicDecoderPush(d.state, frame.Data, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		d.failure = coreNativeFailure(checked.Failure)
		return nil, d.failure
	}
	events := make([]StreamEvent, 0, len(checked.Value.Events))
	for _, raw := range checked.Value.Events {
		event, err := callNative[StreamEvent](raw, lm_read_stream_event)
		if err != nil {
			d.failure = err
			return nil, err
		}
		events = append(events, event)
	}
	d.state = checked.Value.State
	return events, nil
}

// Finish asserts exhaustion and refuses an unclosed hidden-thinking block. It
// never fabricates an end event; strict ResponseStream supplies finality checks.
func (d *AnthropicStreamDecoder) Finish() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failure != nil {
		return d.failure
	}
	checked := PublicAnthropicDecoderFinish(d.state)
	if checked.Failure != nil {
		d.failure = coreNativeFailure(checked.Failure)
		return d.failure
	}
	d.state = checked.Value
	return nil
}
func (d *AnthropicStreamDecoder) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state = PublicAnthropicDecoderAbort(d.state)
	return nil
}

type AnthropicStreamOptions struct{ Model string }
type AnthropicStream struct{ *nativeSSEStream }

func NewAnthropicStream(frames *SSEReader, options AnthropicStreamOptions) (*AnthropicStream, error) {
	if frames == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "Anthropic stream requires an SSE reader"}
	}
	decoder, err := NewAnthropicStreamDecoder(options.Model)
	if err != nil {
		return nil, err
	}
	source := &nativeSSEStream{frames: frames, decode: decoder.Push, finish: decoder.Finish, abort: func() { decoder.Close() }}
	return &AnthropicStream{nativeSSEStream: source}, nil
}
func (s *AnthropicStream) String() string   { return "AnthropicStream(<runtime events>)" }
func (s *AnthropicStream) GoString() string { return s.String() }
func ParseAnthropicUsage(value any) (*Usage, error) {
	mapped, err := callNativeResult(value, PublicAnthropicUsage)
	if err != nil {
		return nil, err
	}
	return callNative[*Usage](mapped, lm_read_usage)
}

// ReturnedStopOptions supplies the resolved preset and request stop sequences.
// Empty StopInText means excluded. This reader continues consuming non-text
// events after a match; it does not implement early client-side cancellation.
type ReturnedStopOptions struct {
	StopInText string
	Stop       []string
}
type ReturnedStopStream struct {
	mu                       sync.Mutex
	reading                  bool
	closed                   bool
	closeErr                 error
	source                   StreamEventSource
	state                    ReturnedStopState
	references               map[string]StreamEvent
	pending                  []StreamEvent
	failure                  error
	exhausted                bool
	clientSide, sourceClosed bool
}

func NewReturnedStopStream(source StreamEventSource, options ReturnedStopOptions) (*ReturnedStopStream, error) {
	if source == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "returned-stop stream requires an event source"}
	}
	input := map[string]any{}
	if options.StopInText != "" {
		input["stop_in_text"] = options.StopInText
	}
	if options.Stop != nil {
		input["stop"] = options.Stop
	}
	state, err := callNativeResult(input, func(raw any) lmResult[ReturnedStopState] { return PublicReturnedStopInit(raw.(map[string]any)) })
	if err != nil {
		return nil, err
	}
	return &ReturnedStopStream{source: source, state: state, references: map[string]StreamEvent{}}, nil
}
func (s *ReturnedStopStream) String() string   { return "ReturnedStopStream(<runtime events>)" }
func (s *ReturnedStopStream) GoString() string { return s.String() }

// Project only text/score layout. Unrelated events and opaque data never enter
// Core; untouched output descriptors recover their original native references.
func returnedStopProjection(event StreamEvent) map[string]any {
	input := map[string]any{"type": event.Kind(), "textual": false}
	envelope, ok := event.Value().(*StreamDeltaEvent)
	if !ok || envelope.Delta == nil {
		return input
	}
	delta, ok := envelope.Delta.Value().(*TextDelta)
	if !ok {
		return input
	}
	input["textual"] = true
	input["text"] = delta.Text
	if delta.LogprobsComplete != nil {
		input["coverage"] = *delta.LogprobsComplete
	}
	scores := make([]any, 0, len(delta.Logprobs))
	for _, score := range delta.Logprobs {
		if score == nil {
			scores = append(scores, nil)
			continue
		}
		item := map[string]any{"token": score.Token}
		if score.Bytes != nil {
			item["bytes"] = score.Bytes
		}
		scores = append(scores, item)
	}
	input["scores"] = scores
	return input
}
func (s *ReturnedStopStream) adopt(step ReturnedStopStep) error {
	outputs := make([]StreamEvent, 0, len(step.Outputs))
	for _, output := range step.Outputs {
		original, ok := s.references[output.Id.String()]
		if !ok {
			return &ValidationError{Type: "RuntimeError", Message: "returned-stop event reference is unavailable"}
		}
		if output.Replace {
			envelope := *original.Value().(*StreamDeltaEvent)
			delta := *envelope.Delta.Value().(*TextDelta)
			if output.Scores < 0 || output.Scores > int64(len(delta.Logprobs)) {
				return &ValidationError{Type: "RuntimeError", Message: "returned-stop token prefix is unavailable"}
			}
			text := output.Text
			coverage := output.Coverage
			delta.Text = &text
			delta.Logprobs = append([]*TokenLogprob{}, delta.Logprobs[:int(output.Scores)]...)
			delta.LogprobsComplete = &coverage
			union := Delta{value: &delta}
			envelope.Delta = &union
			original = StreamEvent{value: &envelope}
		}
		outputs = append(outputs, original)
	}
	retained := make(map[string]StreamEvent, len(step.State.Segments))
	for _, segment := range step.State.Segments {
		key := segment.Id.String()
		retained[key] = s.references[key]
	}
	s.references = retained
	s.state = step.State
	s.pending = outputs
	return nil
}
func (s *ReturnedStopStream) Recv(ctx context.Context) (StreamEvent, error) {
	s.mu.Lock()
	if s.reading {
		s.mu.Unlock()
		return StreamEvent{}, &ValidationError{Type: "RuntimeError", Message: "returned-stop stream already has an active reader"}
	}
	if s.closed {
		s.mu.Unlock()
		return StreamEvent{}, io.EOF
	}
	s.reading = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.reading = false; s.mu.Unlock() }()
	if s.failure != nil {
		return StreamEvent{}, s.failure
	}
	for len(s.pending) == 0 {
		if s.exhausted {
			return StreamEvent{}, io.EOF
		}
		event, err := s.source.Recv(ctx)
		if err == io.EOF {
			s.exhausted = true
			err = s.adopt(PublicReturnedStopFinish(s.state))
		} else if err == nil {
			s.references[s.state.NextId.String()] = event
			if s.clientSide {
				step, failure := callNativeResult(returnedStopProjection(event), func(raw any) lmResult[ClientStopStep] { return PublicClientStopPush(s.state, raw.(map[string]any)) })
				err = failure
				if err == nil {
					err = s.adopt(step.Step)
					if err == nil && step.End != nil {
						terminal, decodeErr := callNative[StreamEvent](step.End, lm_read_stream_event)
						err = decodeErr
						if err == nil {
							s.pending = append(s.pending, terminal)
						}
					}
					if step.CloseSource {
						s.exhausted = true
						if !s.sourceClosed {
							s.sourceClosed = true
							if closer, ok := s.source.(io.Closer); ok {
								cleanup := closer.Close()
								s.mu.Lock()
								s.closeErr = cleanup
								s.mu.Unlock()
							}
						}
					}
				}
			} else {
				step, failure := callNativeResult(returnedStopProjection(event), func(raw any) lmResult[ReturnedStopStep] { return PublicReturnedStopPush(s.state, raw.(map[string]any)) })
				err = failure
				if err == nil {
					err = s.adopt(step)
				}
			}
		}
		if err != nil {
			s.failure = err
			return StreamEvent{}, err
		}
	}
	event := s.pending[0]
	s.pending[0] = StreamEvent{}
	s.pending = s.pending[1:]
	return event, nil
}
func (s *ReturnedStopStream) Close() error {
	s.mu.Lock()
	if s.reading {
		s.mu.Unlock()
		return &ValidationError{Type: "RuntimeError", Message: "cannot close returned-stop stream during a read"}
	}
	if s.closed {
		err := s.closeErr
		s.mu.Unlock()
		return err
	}
	s.closed = true
	s.reading = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.reading = false; s.mu.Unlock() }()
	s.state = PublicReturnedStopAbort(s.state)
	s.pending = nil
	s.references = nil
	s.mu.Lock()
	err := s.closeErr
	s.mu.Unlock()
	if !s.sourceClosed {
		s.sourceClosed = true
		if closer, ok := s.source.(io.Closer); ok {
			err = closer.Close()
		}
	}
	s.mu.Lock()
	s.closeErr = err
	s.mu.Unlock()
	return err
}

// GeminiStreamOptions supplies a resolved diagnostic provider label only.
// It performs no provider, model, auth or transport discovery.
type GeminiStreamOptions struct{ Provider string }
type GeminiStreamDecoder struct {
	mu      sync.Mutex
	state   GeminiDecodeState
	failure error
}

func NewGeminiStreamDecoder(options GeminiStreamOptions) (*GeminiStreamDecoder, error) {
	state, err := callNativeResult(options.Provider, func(raw any) lmResult[GeminiDecodeState] { return PublicGeminiDecoderInit(raw.(string)) })
	if err != nil {
		return nil, err
	}
	return &GeminiStreamDecoder{state: state}, nil
}
func (d *GeminiStreamDecoder) String() string   { return "GeminiStreamDecoder(<runtime state>)" }
func (d *GeminiStreamDecoder) GoString() string { return d.String() }
func (d *GeminiStreamDecoder) Push(frame SSEEvent) ([]StreamEvent, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failure != nil {
		return nil, d.failure
	}
	checked := PublicGeminiDecoderPush(d.state, frame.Data, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		d.failure = coreNativeFailure(checked.Failure)
		return nil, d.failure
	}
	events := make([]StreamEvent, 0, len(checked.Value.Events))
	for _, raw := range checked.Value.Events {
		event, err := callNative[StreamEvent](raw, lm_read_stream_event)
		if err != nil {
			d.failure = err
			return nil, err
		}
		events = append(events, event)
	}
	d.state = checked.Value.State
	return events, nil
}
func (d *GeminiStreamDecoder) Finish() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failure != nil {
		return d.failure
	}
	d.state = PublicGeminiDecoderFinish(d.state)
	return nil
}
func (d *GeminiStreamDecoder) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state = PublicGeminiDecoderFinish(d.state)
	return nil
}

type GeminiStream struct{ *nativeSSEStream }

func NewGeminiStream(frames *SSEReader, options GeminiStreamOptions) (*GeminiStream, error) {
	if frames == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "Gemini stream requires an SSE reader"}
	}
	decoder, err := NewGeminiStreamDecoder(options)
	if err != nil {
		return nil, err
	}
	source := &nativeSSEStream{frames: frames, decode: decoder.Push, finish: decoder.Finish, abort: func() { decoder.Close() }}
	return &GeminiStream{nativeSSEStream: source}, nil
}
func (s *GeminiStream) String() string   { return "GeminiStream(<runtime events>)" }
func (s *GeminiStream) GoString() string { return s.String() }
func ParseGeminiUsage(value any) (*Usage, error) {
	mapped, err := callNativeResult(value, PublicGeminiUsage)
	if err != nil {
		return nil, err
	}
	return callNative[*Usage](mapped, lm_read_usage)
}

func ParseOpenAIResponsesUsage(value any) (*Usage, error) {
	mapped, err := callNativeResult(value, PublicResponsesUsage)
	if err != nil {
		return nil, err
	}
	return callNative[*Usage](mapped, lm_read_usage)
}

// OpenAIResponsesStreamOptions supplies the explicit fallback model; it performs no discovery.
type OpenAIResponsesStreamOptions struct{ Model string }
type OpenAIResponsesStreamDecoder struct {
	mu      sync.Mutex
	state   ResponsesDecodeState
	failure error
}

func NewOpenAIResponsesStreamDecoder(model string) (*OpenAIResponsesStreamDecoder, error) {
	state, err := callNativeResult(model, func(raw any) lmResult[ResponsesDecodeState] { return PublicResponsesDecoderInit(raw.(string)) })
	if err != nil {
		return nil, err
	}
	return &OpenAIResponsesStreamDecoder{state: state}, nil
}
func (d *OpenAIResponsesStreamDecoder) String() string {
	return "OpenAIResponsesStreamDecoder(<runtime state>)"
}
func (d *OpenAIResponsesStreamDecoder) GoString() string { return d.String() }
func (d *OpenAIResponsesStreamDecoder) Push(frame SSEEvent) ([]StreamEvent, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failure != nil {
		return nil, d.failure
	}
	checked := PublicResponsesDecoderPush(d.state, frame.Data, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		d.failure = coreNativeFailure(checked.Failure)
		return nil, d.failure
	}
	if checked.Value.Conflict {
		number := json.Number(checked.Value.PartIndex.String())
		failure, err := NewError(ErrorKind(checked.Value.ErrorKind), checked.Value.ErrorMessage, ErrorOptions{StreamAssembly: &StreamAssemblyInfo{PartIndex: &number}})
		if err != nil {
			d.failure = err
		} else {
			d.failure = failure
		}
		return nil, d.failure
	}
	events := make([]StreamEvent, 0, len(checked.Value.Events))
	for _, raw := range checked.Value.Events {
		event, err := callNative[StreamEvent](raw, lm_read_stream_event)
		if err != nil {
			d.failure = err
			return nil, err
		}
		events = append(events, event)
	}
	d.state = checked.Value.State
	return events, nil
}
func (d *OpenAIResponsesStreamDecoder) Finish() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.failure != nil {
		return d.failure
	}
	d.state = PublicResponsesDecoderFinish(d.state)
	return nil
}
func (d *OpenAIResponsesStreamDecoder) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state = PublicResponsesDecoderFinish(d.state)
	return nil
}

type OpenAIResponsesStream struct{ *nativeSSEStream }

func NewOpenAIResponsesStream(frames *SSEReader, options OpenAIResponsesStreamOptions) (*OpenAIResponsesStream, error) {
	if frames == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "OpenAIResponses stream requires an SSE reader"}
	}
	decoder, err := NewOpenAIResponsesStreamDecoder(options.Model)
	if err != nil {
		return nil, err
	}
	source := &nativeSSEStream{frames: frames, decode: decoder.Push, finish: decoder.Finish, abort: func() { decoder.Close() }}
	return &OpenAIResponsesStream{nativeSSEStream: source}, nil
}
func (s *OpenAIResponsesStream) String() string   { return "OpenAIResponsesStream(<runtime events>)" }
func (s *OpenAIResponsesStream) GoString() string { return s.String() }

// ParseOpenAIResponsesResponse maps an already decoded Responses wire body.
// Provider discovery, request building and transport execution are separate APIs.
func ParseOpenAIResponsesResponse(value any, request Request) (*Response, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	if err := strictJSON(value); err != nil {
		return nil, err
	}
	checked := PublicResponsesResponse(value, canonical, errorModelForms, errorAuthForms)
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		provider := "openai"
		var providerCode *string
		if mapped.ProviderCode != "" {
			providerCode = &mapped.ProviderCode
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: &provider, ProviderCode: providerCode})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return callNative[*Response](mapped.Response, lm_read_response)
}

// OpenAIChatResponseOptions contains resolved wire policy and an optional choice.
// The reader performs no preset, transport or returned-stop discovery.
type OpenAIChatResponseOptions struct {
	ReasoningUsage string
	Choice         *json.Number
	StopInText     string
}

func ParseOpenAIChatResponse(value any, request Request, options OpenAIChatResponseOptions) (*Response, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	if err := strictJSON(value); err != nil {
		return nil, err
	}
	var choice any
	if options.Choice != nil {
		choice = *options.Choice
	}
	settings := map[string]any{"reasoning_usage": options.ReasoningUsage, "choice": choice, "stop_in_text": options.StopInText}
	if err := strictJSON(settings); err != nil {
		return nil, err
	}
	checked := PublicChatResponse(value, canonical, settings, errorModelForms, errorAuthForms)
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		provider := "openai-chat"
		var code, feature *string
		if mapped.ProviderCode != "" {
			code = &mapped.ProviderCode
		}
		if mapped.Feature != "" {
			feature = &mapped.Feature
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: &provider, ProviderCode: code, Feature: feature})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return callNative[*Response](mapped.Response, lm_read_response)
}

// AnthropicResponseOptions supplies the explicit returned-stop convention.
type AnthropicResponseOptions struct{ StopInText string }

func ParseAnthropicResponse(value any, request Request, options AnthropicResponseOptions) (*Response, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	if err := strictJSON(value); err != nil {
		return nil, err
	}
	checked := PublicAnthropicResponse(value, canonical, map[string]any{"stop_in_text": options.StopInText})
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		provider := "anthropic"
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: &provider})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return callNative[*Response](mapped.Response, lm_read_response)
}

// GeminiResponseOptions supplies an explicit diagnostic provider label only.
type GeminiResponseOptions struct{ Provider string }

func ParseGeminiResponse(value any, request Request, options GeminiResponseOptions) (*Response, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	if err := strictJSON(value); err != nil {
		return nil, err
	}
	if err := strictJSON(options.Provider); err != nil {
		return nil, err
	}
	checked := PublicGeminiResponse(value, canonical, options.Provider)
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		var code *string
		if mapped.ProviderCode != "" {
			code = &mapped.ProviderCode
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: &mapped.Provider, ProviderCode: code})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return callNative[*Response](mapped.Response, lm_read_response)
}

// MediaFileReader is the explicit byte-source capability used by wire builders.
// It is called only when compiled policy selects a path-addressed media part.
type MediaFileReader interface {
	ReadMediaFile(path string) ([]byte, error)
}
type MediaFileReaderFunc func(string) ([]byte, error)

func (f MediaFileReaderFunc) ReadMediaFile(path string) ([]byte, error) { return f(path) }

type nativeMediaBytesSource struct {
	reader  MediaFileReader
	failure error
}

func (s *nativeMediaBytesSource) ReadMediaBase64(path string) lmResult[string] {
	var data []byte
	var err error
	if s.reader == nil {
		data, err = os.ReadFile(path)
		if err != nil {
			err = mediaPathError(path, err)
		}
	} else {
		data, err = s.reader.ReadMediaFile(path)
	}
	if err != nil {
		s.failure = err
		return lmResultError[string](lmError{"IOError", "media file read failed"})
	}
	return lmResult[string]{Value: base64.StdEncoding.EncodeToString(data)}
}

// OpenAIChatMessageOptions supplies resolved message policy, independently of
// provider presets, cache selection, request authentication and transport.
// Planning skips path reads; its placeholder bytes are for discarded previews.
type OpenAIChatMessageOptions struct {
	Provider, InstructionRole, ThinkingReplay, AssistantReasoningContent, ToolResultMedia, ToolResultName string
	StablePrefix, Planning                                                                                bool
	BreakpointIndex                                                                                       *json.Number
	MediaReader                                                                                           MediaFileReader
}

func BuildOpenAIChatMessages(request Request, options OpenAIChatMessageOptions) (json.RawMessage, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	var index any
	if options.BreakpointIndex != nil {
		index = *options.BreakpointIndex
	}
	settings := map[string]any{"provider": options.Provider, "instruction_role": options.InstructionRole, "thinking_replay": options.ThinkingReplay, "assistant_reasoning_content": options.AssistantReasoningContent, "tool_result_media": options.ToolResultMedia, "tool_result_name": options.ToolResultName, "stable_prefix": options.StablePrefix, "planning": options.Planning, "breakpoint_index": index}
	if err := strictJSON(settings); err != nil {
		return nil, err
	}
	source := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicChatMessages(canonical, settings, source)
	if source.failure != nil {
		return nil, source.failure
	}
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		var feature *string
		if mapped.Feature != "" {
			feature = &mapped.Feature
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: &mapped.Provider, Feature: feature})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	encoded := lmJSONEncodeCompact(mapped.Value)
	if encoded.Failure != nil {
		return nil, &ValidationError{Type: encoded.Failure.Type, Message: encoded.Failure.Message}
	}
	return json.RawMessage(encoded.Value), nil
}

// OpenAIChatPayloadOptions supplies resolved compatibility policy for the Chat
// wire. Provider is diagnostic/binding context; it performs no discovery.
// Planning skips media path reads and returns full adaptation records; its
// payload bytes are discarded previews, not a request to send.
type OpenAIChatPayloadOptions struct {
	Provider, Adaptations string
	Stream, Planning      bool
	Compat                map[string]any
	MediaReader           MediaFileReader
}
type OpenAIChatPayloadBuild struct {
	Payload     json.RawMessage
	Adaptations []*Adaptation
}

var chatPayloadEffortLadder = func() []string {
	out := []string{}
	for _, v := range *rt_rows("effort_ladder") {
		out = append(out, v.(string))
	}
	return out
}()

func BuildOpenAIChatPayload(request Request, options OpenAIChatPayloadOptions) (OpenAIChatPayloadBuild, error) {
	var out OpenAIChatPayloadBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	compat := options.Compat
	if compat == nil {
		compat = map[string]any{}
	}
	settings := map[string]any{"provider": options.Provider, "adaptations": options.Adaptations, "stream": options.Stream, "planning": options.Planning}
	if err := strictJSON(compat); err != nil {
		return out, err
	}
	if err := strictJSON(settings); err != nil {
		return out, err
	}
	source := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicChatPayload(canonical, settings, compat, rt_table("groq_builtin_types"), chatPayloadEffortLadder, source)
	return nativeChatPayloadBuild(checked, source.failure)
}
func nativeWireBuildValue(checked lmResult[WireBuildResult]) (any, error) {
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	wire := checked.Value
	if wire.ErrorKind != "" {
		feature, provider := wire.Feature, wire.Provider
		failure, err := NewError(ErrorKind(wire.ErrorKind), wire.ErrorMessage, ErrorOptions{Provider: &provider, Feature: &feature})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return wire.Value, nil
}
func nativeChatScopeRecords(scope AdaptationBuildState) ([]*Adaptation, error) {
	if scope.ErrorKind != "" {
		var feature *string
		if scope.Feature != "" {
			feature = &scope.Feature
		}
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, Feature: feature})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	visible := AdaptationScopeOutput(scope)
	if visible.Failure != nil {
		return nil, &ValidationError{Type: visible.Failure.Type, Message: visible.Failure.Message}
	}
	records := make([]*Adaptation, len(visible.Value))
	for i, v := range visible.Value {
		record, err := callNative[*Adaptation](v, lm_read_adaptation)
		if err != nil {
			return nil, err
		}
		records[i] = record
	}
	return records, nil
}
func nativeChatPayloadBuild(checked lmResult[WirePayloadState], sourceFailure error) (OpenAIChatPayloadBuild, error) {
	var out OpenAIChatPayloadBuild
	if sourceFailure != nil {
		return out, sourceFailure
	}
	if checked.Failure != nil {
		return out, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	records, err := nativeChatScopeRecords(checked.Value.Scope)
	if err != nil {
		return out, err
	}
	encoded := lmJSONEncodeCompact(checked.Value.Payload)
	if encoded.Failure != nil {
		return out, &ValidationError{Type: encoded.Failure.Type, Message: encoded.Failure.Message}
	}
	out.Payload = json.RawMessage(encoded.Value)
	out.Adaptations = records
	return out, nil
}

// OpenAIChatCompatOptions layers a partial override and supplies the model/base
// model names for literal prefix selection. A nil Override means no layer;
// an explicit empty override has OpenAIChatCompat's empty model_overrides list.
type OpenAIChatCompatOptions struct {
	Override         map[string]any
	Model, BaseModel string
}

func ResolveOpenAIChatCompat(compat any, options OpenAIChatCompatOptions) (map[string]any, error) {
	var override any
	if options.Override != nil {
		override = options.Override
	}
	if err := strictJSON(compat); err != nil {
		return nil, err
	}
	if err := strictJSON(override); err != nil {
		return nil, err
	}
	if err := strictJSON(options.Model); err != nil {
		return nil, err
	}
	if err := strictJSON(options.BaseModel); err != nil {
		return nil, err
	}
	checked := PublicResolveChatCompat(compat, override, options.Model, options.BaseModel, tables)
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	return checked.Value, nil
}

// OpenAIChatPresetBaseURL looks up a named preset's explicit address. A missing
// address is NotConfiguredError; it never falls back to another server.
func OpenAIChatPresetBaseURL(name string) (string, error) {
	if err := strictJSON(name); err != nil {
		return "", err
	}
	checked := PublicChatPresetBaseUrl(name, tables)
	if checked.Failure != nil {
		return "", &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{})
		if err != nil {
			return "", err
		}
		return "", failure
	}
	decoded := lmJSONString(mapped.Value)
	if decoded.Failure != nil {
		return "", &ValidationError{Type: decoded.Failure.Type, Message: decoded.Failure.Message}
	}
	return decoded.Value, nil
}

// OpenAIChatPresetPayloadOptions binds explicit preset/partial compatibility to
// the body builder. It does not choose a provider, credentials or HTTP address.
type OpenAIChatPresetPayloadOptions struct {
	Provider, Adaptations string
	Stream, Planning      bool
	Override              map[string]any
	BaseModels            map[string]string
	MediaReader           MediaFileReader
}

func BuildOpenAIChatPresetPayload(request Request, compat any, options OpenAIChatPresetPayloadOptions) (OpenAIChatPayloadBuild, error) {
	var out OpenAIChatPayloadBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	var override any
	if options.Override != nil {
		override = options.Override
	}
	settings := map[string]any{"provider": options.Provider, "adaptations": options.Adaptations, "stream": options.Stream, "planning": options.Planning}
	bases := map[string]any{}
	for k, v := range options.BaseModels {
		bases[k] = v
	}
	for _, value := range []any{compat, override, settings, bases} {
		if err := strictJSON(value); err != nil {
			return out, err
		}
	}
	source := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicChatPresetPayload(canonical, settings, compat, override, bases, tables, source)
	return nativeChatPayloadBuild(checked, source.failure)
}

// OpenAIChatProviderBinding is a detached snapshot of a declared Chat provider.
// Hosted bindings retain Host and a nil BaseURL until host settings are resolved.
// Headers are protocol/static fields only; no credential is resolved here.
type OpenAIChatProviderBinding struct {
	Provider         string            `json:"provider"`
	Kind             string            `json:"kind"`
	Behavior         string            `json:"behavior"`
	Compat           any               `json:"compat"`
	BaseURL          *string           `json:"base_url"`
	Host             json.RawMessage   `json:"host"`
	Headers          map[string]string `json:"headers"`
	CredentialPolicy string            `json:"credential_policy"`
	Supports         json.RawMessage   `json:"supports"`
	Definition       json.RawMessage   `json:"definition"`
}

func GetOpenAIChatProviderBinding(provider string) (OpenAIChatProviderBinding, error) {
	var out OpenAIChatProviderBinding
	if err := strictJSON(provider); err != nil {
		return out, err
	}
	checked := PublicChatProviderBinding(provider, tables)
	if checked.Failure != nil {
		return out, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		var name, feature *string
		if mapped.Provider != "" {
			name = &mapped.Provider
		}
		if mapped.Feature != "" {
			feature = &mapped.Feature
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: name, Feature: feature})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	raw, err := json.Marshal(mapped.Value)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(raw, &out)
	return out, err
}

type OpenAIChatProviderPayloadOptions struct {
	Compat           any
	Override         map[string]any
	BaseModels       map[string]string
	Adaptations      string
	Stream, Planning bool
	MediaReader      MediaFileReader
}

// BuildOpenAIChatProviderPayload binds declared compatibility and adapter-specific
// policy to body construction. It does not resolve hosts, credentials or HTTP.
func BuildOpenAIChatProviderPayload(provider string, request Request, options OpenAIChatProviderPayloadOptions) (OpenAIChatPayloadBuild, error) {
	var out OpenAIChatPayloadBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	var override any
	if options.Override != nil {
		override = options.Override
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream, "planning": options.Planning}
	bases := map[string]any{}
	for k, v := range options.BaseModels {
		bases[k] = v
	}
	for _, value := range []any{provider, options.Compat, override, settings, bases} {
		if err := strictJSON(value); err != nil {
			return out, err
		}
	}
	source := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicChatProviderPayload(provider, canonical, settings, options.Compat, override, bases, tables, source)
	return nativeChatPayloadBuild(checked, source.failure)
}

// HostSettingValue is explicit cloud configuration evidence, never a credential.
type HostSettingValue struct{ Value, Origin string }
type HostSettingProvider interface {
	LookupHostSetting(name string) (HostSettingValue, error)
}
type HostSettingProviderFunc func(string) (HostSettingValue, error)

func (f HostSettingProviderFunc) LookupHostSetting(name string) (HostSettingValue, error) {
	return f(name)
}

type nativeHostSettingsSource struct {
	provider HostSettingProvider
	failure  error
}

func (s *nativeHostSettingsSource) LookupHostSetting(name string) lmResult[ResolvedHostSetting] {
	if s.provider == nil {
		return lmResult[ResolvedHostSetting]{Value: ResolvedHostSetting{}}
	}
	value, err := s.provider.LookupHostSetting(name)
	if err == nil {
		err = strictJSON([]string{value.Value, value.Origin})
	}
	if err != nil {
		s.failure = err
		return lmResultError[ResolvedHostSetting](lmError{"IOError", "host setting source failed"})
	}
	return lmResult[ResolvedHostSetting]{Value: ResolvedHostSetting{Value: value.Value, Origin: value.Origin}}
}

// ProviderHostOptions supplies configuration snapshots and an optional explicit
// profile/project capability. It does not read process environment or cloud stores.
type ProviderHostOptions struct {
	Settings, Env map[string]string
	Endpoint      string
	Profile       HostSettingProvider
}
type ProviderHostResolution struct {
	Provider string            `json:"provider"`
	Settings map[string]string `json:"settings"`
	Sources  map[string]string `json:"sources"`
	Endpoint string            `json:"endpoint"`
	BaseURL  string            `json:"base_url"`
}

func ResolveProviderHost(provider string, options ProviderHostOptions) (ProviderHostResolution, error) {
	var out ProviderHostResolution
	given, env := map[string]any{}, map[string]any{}
	for k, v := range options.Settings {
		given[k] = v
	}
	for k, v := range options.Env {
		env[k] = v
	}
	if err := strictJSON([]any{provider, given, env, options.Endpoint}); err != nil {
		return out, err
	}
	source := &nativeHostSettingsSource{provider: options.Profile}
	checked := PublicResolveProviderHost(provider, given, env, options.Endpoint, tables, source)
	if source.failure != nil {
		return out, source.failure
	}
	if checked.Failure != nil {
		return out, coreNativeFailure(checked.Failure)
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		var name, hint *string
		if mapped.Provider != "" {
			name = &mapped.Provider
		}
		if mapped.CredentialHint != "" {
			hint = &mapped.CredentialHint
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: name, CredentialHint: hint})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	out.Provider, out.Endpoint, out.BaseURL = mapped.Provider, mapped.Endpoint, mapped.BaseUrl
	out.Settings, out.Sources = map[string]string{}, map[string]string{}
	for k, v := range mapped.Settings {
		out.Settings[k] = v.(string)
	}
	for k, v := range mapped.Sources {
		out.Sources[k] = v.(string)
	}
	return out, nil
}

// JoinHostEndpoint applies the AUTH-10 path overlap rule without IO.
func JoinHostEndpoint(endpoint, path string) (string, error) {
	if err := strictJSON([]string{endpoint, path}); err != nil {
		return "", err
	}
	checked := PublicJoinHostEndpoint(endpoint, path, "")
	if checked.Failure != nil {
		return "", coreNativeFailure(checked.Failure)
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{})
		if err != nil {
			return "", err
		}
		return "", failure
	}
	return mapped.Value.(string), nil
}

// TransportRequest contains the actual bytes and authentication fields to send.
// Inspection redacts its contents; explicit field access is secret-bearing.
type TransportRequest struct {
	Method, URL string
	Headers     map[string]string
	Body        []byte
}

func (v TransportRequest) String() string   { return "TransportRequest(<redacted>)" }
func (v TransportRequest) GoString() string { return v.String() }

type OpenAIChatRequestBuild struct {
	Request            TransportRequest
	Adaptations        []*Adaptation
	Source, SourceKind string
}

func (v OpenAIChatRequestBuild) String() string   { return "OpenAIChatRequestBuild(<redacted>)" }
func (v OpenAIChatRequestBuild) GoString() string { return v.String() }

type OpenAIChatRequestOptions struct {
	Compat       any
	Override     map[string]any
	BaseModels   map[string]string
	Adaptations  string
	Stream       bool
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	MediaReader  MediaFileReader
	Clock        Clock
}
type nativeValueCredentialSource struct{ value any }

func (s nativeValueCredentialSource) CredentialProvide() lmResult[any] {
	return (nativeConfiguredCredentialSource{values: map[string]any{"value": s.value}}).ConfiguredCredential("value")
}
func nativeChatRequestFailure(failure *lmError, provider string) error {
	if info := SchemaErrorInfoLmApi(failure.Type); info.Failure == nil {
		canonical := CredentialSourceCanonical(provider, routingTables.Aliases)
		var name *string
		if canonical != "" {
			name = &canonical
		}
		native, err := NewError(ErrorKind(failure.Type), failure.Message, ErrorOptions{Provider: name})
		if err != nil {
			return err
		}
		return native
	}
	return coreNativeFailure(failure)
}

// BuildOpenAIChatRequest composes mapped body, endpoint and request authentication.
// Environment/profile evidence is explicit. This function performs no HTTP IO.
// AWS signing reads the supplied clock (or the system clock) once, after validation.
func BuildOpenAIChatRequest(provider string, request Request, options OpenAIChatRequestOptions) (OpenAIChatRequestBuild, error) {
	var out OpenAIChatRequestBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	bases, env, hostSettings := copyMap(options.BaseModels), copyMap(options.Env), copyMap(options.HostSettings)
	var override any
	if options.Override != nil {
		override = options.Override
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream, "base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, options.Compat, override, bases, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicChatTransportRequest(provider, canonical, settings, options.Compat, override, bases, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, media, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, provider)
	}
	mapped := checked.Value
	if mapped.CredentialHint != "" {
		scope := mapped.Payload.Scope
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: &mapped.CredentialHint})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	records, err := nativeChatScopeRecords(mapped.Payload.Scope)
	if err != nil {
		return out, err
	}
	headers := map[string]string{}
	for k, v := range mapped.Headers {
		headers[k] = v.(string)
	}
	out.Request = TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: []byte(mapped.Body)}
	out.Adaptations, out.Source, out.SourceKind = records, mapped.Source, mapped.SourceKind
	return out, nil
}

// PlanOpenAIChatRequest evaluates mapping policy only. It discards preview bytes
// and never resolves hosts, credentials, profiles, media paths or HTTP.
func PlanOpenAIChatRequest(provider string, request Request, options OpenAIChatRequestOptions) ([]*Adaptation, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	var override any
	if options.Override != nil {
		override = options.Override
	}
	bases := map[string]any{}
	for k, v := range options.BaseModels {
		bases[k] = v
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream}
	if err := strictJSON([]any{provider, settings, options.Compat, override, bases}); err != nil {
		return nil, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicChatRequestPlan(provider, canonical, settings, options.Compat, override, bases, tables, media)
	build, err := nativeChatPayloadBuild(checked, media.failure)
	if err != nil {
		return nil, err
	}
	return build.Adaptations, nil
}

// HeaderField preserves wire order and repeated header names for signing.
type HeaderField struct{ Name, Value string }

func (v HeaderField) String() string   { return "HeaderField(<redacted>)" }
func (v HeaderField) GoString() string { return v.String() }

type SigV4SigningRequest struct {
	Method, URL string
	Headers     []HeaderField
	Body        []byte
}

func (v SigV4SigningRequest) String() string   { return "SigV4SigningRequest(<redacted>)" }
func (v SigV4SigningRequest) GoString() string { return v.String() }

type SigV4SigningOptions struct{ Region, Service string }
type SigV4Signature struct {
	CanonicalRequest, StringToSign, Authorization string
	Headers                                       map[string]string
}

func (v SigV4Signature) String() string   { return "SigV4Signature(<redacted>)" }
func (v SigV4Signature) GoString() string { return v.String() }

// SignAWSSigV4At is deterministic over an explicit instant and exact body bytes.
// Canonicalization/signing policy is compiled Core; native codecs perform crypto.
func SignAWSSigV4At(request SigV4SigningRequest, credential AWSCredentials, options SigV4SigningOptions, now time.Time) (SigV4Signature, error) {
	var out SigV4Signature
	canonical, err := normalizeNative(credential, lm_construct_credential)
	if err != nil {
		return out, err
	}
	pairs := make([]any, len(request.Headers))
	for i, v := range request.Headers {
		pairs[i] = []any{v.Name, v.Value}
	}
	if err := strictJSON([]any{request.Method, request.URL, pairs, options.Region, options.Service}); err != nil {
		return out, err
	}
	checked := PublicSignSigv4At(request.Method, request.URL, pairs, base64.StdEncoding.EncodeToString(request.Body), canonical, options.Region, options.Service, big.NewInt(now.Unix()))
	if checked.Failure != nil {
		return out, coreNativeFailure(checked.Failure)
	}
	mapped := checked.Value
	out.CanonicalRequest, out.StringToSign, out.Authorization = mapped.CanonicalRequest, mapped.StringToSign, mapped.Authorization
	out.Headers = map[string]string{}
	for k, v := range mapped.Headers {
		out.Headers[k] = v.(string)
	}
	return out, nil
}

// HTTPProtocolError reports malformed HTTP content separately from provider errors.
type HTTPProtocolError struct{ Message string }

func (e *HTTPProtocolError) Error() string { return e.Message }

type HTTPBodyLimitError struct{ Limit, Received *big.Int }

func (e *HTTPBodyLimitError) Error() string {
	return "HTTP response exceeds configured decoded byte limit"
}

type HTTPResponseOptions struct {
	MaxResponseBytes *json.Number
	KnownEmpty       bool
}

// HTTPResponse owns its framed body. Decoding is lazy and Close never drains.
type HTTPResponse struct {
	Status       int64
	Headers      []HeaderField
	Body         io.ReadCloser
	owned        *nativeHTTPBody
	closeMu      sync.Mutex
	closeStarted bool
	closeErr     error
}

func (r *HTTPResponse) String() string   { return "HTTPResponse(<body and headers redacted>)" }
func (r *HTTPResponse) GoString() string { return r.String() }
func (r *HTTPResponse) HeadersAll(name string) []string {
	pairs := make([]any, len(r.Headers))
	for i, h := range r.Headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	checked := PublicHttpHeaderValues(pairs, name)
	if checked.Failure != nil {
		return nil
	}
	return append([]string{}, checked.Value...)
}
func (r *HTTPResponse) Header(name string) (string, bool) {
	pairs := make([]any, len(r.Headers))
	for i, h := range r.Headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	value := PublicHttpHeaderFirst(pairs, name)
	if value.Failure != nil || value.Value == nil {
		return "", false
	}
	return value.Value.(string), true
}

// Read adapts the body to SSEByteSource with native context cancellation.
func (r *HTTPResponse) Read(ctx context.Context, p []byte) (int, error) {
	if ctx == nil {
		return 0, &ValidationError{Type: "TypeError", Message: "HTTP body read requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	stop := context.AfterFunc(ctx, func() { r.Close() })
	n, err := r.Body.Read(p)
	stop()
	if failure := ctx.Err(); failure != nil {
		r.Close()
		return 0, failure
	}
	return n, err
}

// Claim release before IO. Reentrant/in-flight closes return the known snapshot;
// completed closes return the original result, without re-entering the body.
func (r *HTTPResponse) Close() error {
	r.closeMu.Lock()
	if r.closeStarted {
		err := r.closeErr
		r.closeMu.Unlock()
		return err
	}
	r.closeStarted = true
	r.closeMu.Unlock()
	var err error
	if r.Body != nil {
		err = r.Body.Close()
	}
	r.closeMu.Lock()
	r.closeErr = err
	r.closeMu.Unlock()
	return err
}
func (r *HTTPResponse) CleanupError() error {
	if r.owned == nil {
		r.closeMu.Lock()
		defer r.closeMu.Unlock()
		return r.closeErr
	}
	r.owned.mu.Lock()
	defer r.owned.mu.Unlock()
	return r.owned.cleanup
}

// ReadAll consumes to proven EOF and releases once; cleanup stays separate.
func (r *HTTPResponse) ReadAll() ([]byte, error) { defer r.Close(); return io.ReadAll(r.Body) }
func nativeHTTPFailure(failure *lmError) error {
	if failure.Type == "ProtocolError" {
		return &HTTPProtocolError{failure.Message}
	}
	return coreNativeFailure(failure)
}
func NewHTTPResponse(method string, status int64, headers []HeaderField, source io.ReadCloser, options HTTPResponseOptions) (*HTTPResponse, error) {
	value := reflect.ValueOf(source)
	missing := !value.IsValid()
	if !missing {
		switch value.Kind() {
		case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func:
			missing = value.IsNil()
		}
	}
	if missing {
		return nil, &ValidationError{Type: "TypeError", Message: "HTTP response requires a body reader"}
	}
	pairs := make([]any, len(headers))
	snapshot := append([]HeaderField{}, headers...)
	for i, h := range snapshot {
		pairs[i] = []any{h.Name, h.Value}
	}
	var limit any
	if options.MaxResponseBytes != nil {
		limit = *options.MaxResponseBytes
	}
	if err := strictJSON([]any{method, pairs, limit}); err != nil {
		return nil, err
	}
	checked := PublicHttpBodyPrepare(method, status, pairs, limit, options.KnownEmpty)
	if checked.Failure != nil {
		err := nativeHTTPFailure(checked.Failure)
		if checked.Failure.Type == "ProtocolError" {
			source.Close()
		}
		return nil, err
	}
	policy := checked.Value
	body := &nativeHTTPBody{source: source, reader: source, state: policy.State}
	for _, coding := range policy.Codings {
		format := HttpContentFormat(coding)
		if format.Failure != nil {
			source.Close()
			return nil, coreNativeFailure(format.Failure)
		}
		decoder := &nativeHTTPContentReader{source: body.reader, coding: coding, format: format.Value}
		body.decoders = append(body.decoders, decoder)
		body.reader = decoder
	}
	return &HTTPResponse{Status: status, Headers: snapshot, Body: body, owned: body}, nil
}

type nativeHTTPBody struct {
	mu               sync.Mutex
	source           io.ReadCloser
	reader           io.Reader
	decoders         []*nativeHTTPContentReader
	state            HTTPBodyState
	failure, cleanup error
	decodersClosed   bool
}

var errHTTPBodyClosed = errors.New("HTTP response body is closed")

func (b *nativeHTTPBody) Read(p []byte) (n int, failure error) {
	if len(p) == 0 {
		return 0, nil
	}
	b.mu.Lock()
	step := PublicHttpBodyBegin(b.state, b.failure != nil)
	if step.Failure != nil {
		b.mu.Unlock()
		return 0, coreNativeFailure(step.Failure)
	}
	b.state = step.Value.State
	action := step.Value.Action
	prior := b.failure
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		done := HttpBodyEnd(b.state)
		if done.Failure == nil {
			b.state = done.Value
		}
		b.mu.Unlock()
		b.closeDecoders()
	}()
	switch action {
	case "failure":
		return 0, prior
	case "eof":
		b.Close()
		return 0, io.EOF
	case "closed":
		return 0, errHTTPBodyClosed
	}
	n, failure = b.reader.Read(p)
	if n < 0 || n > len(p) {
		n = 0
		failure = &HTTPProtocolError{"invalid HTTP body read count"}
	}
	b.mu.Lock()
	received := HttpBodyReceive(b.state, big.NewInt(int64(n)), failure == io.EOF, failure != nil && failure != io.EOF)
	if received.Failure != nil {
		b.failure = coreNativeFailure(received.Failure)
		failure = b.failure
		n = 0
	} else {
		b.state = received.Value.State
		switch received.Value.Action {
		case "limit":
			failure = &HTTPBodyLimitError{Limit: new(big.Int).Set(b.state.Limit), Received: new(big.Int).Set(b.state.Count)}
			b.failure = failure
			n = 0
		case "failure":
			b.failure = failure
		case "closed":
			if failure == nil || failure == io.EOF {
				failure = errHTTPBodyClosed
				n = 0
			}
		}
	}
	b.mu.Unlock()
	if failure != nil {
		b.Close()
	}
	return n, failure
}
func (b *nativeHTTPBody) closeDecoders() {
	b.mu.Lock()
	if !b.state.Closed || b.state.Reading || b.decodersClosed {
		b.mu.Unlock()
		return
	}
	b.decodersClosed = true
	decoders := append([]*nativeHTTPContentReader{}, b.decoders...)
	b.mu.Unlock()
	for i := len(decoders) - 1; i >= 0; i-- {
		if err := decoders[i].Close(); err != nil {
			b.mu.Lock()
			if b.cleanup == nil {
				b.cleanup = err
			}
			b.mu.Unlock()
		}
	}
}
func (b *nativeHTTPBody) Close() error {
	b.mu.Lock()
	decision := PublicHttpBodyClose(b.state)
	if decision.Failure != nil {
		b.mu.Unlock()
		return coreNativeFailure(decision.Failure)
	}
	b.state = decision.Value.State
	closeSource := decision.Value.CloseSource
	b.mu.Unlock()
	if closeSource {
		if err := b.source.Close(); err != nil {
			b.mu.Lock()
			b.cleanup = err
			b.mu.Unlock()
		}
	}
	b.closeDecoders()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cleanup
}

// Generic pull codecs: HTTP policy selects coding and deflate framing in Core.
type nativeHTTPContentReader struct {
	source         io.Reader
	coding, format string
	reader         io.Reader
	closer         io.Closer
	failure        error
}

func (r *nativeHTTPContentReader) Read(p []byte) (int, error) {
	if r.failure != nil {
		return 0, r.failure
	}
	if r.reader == nil {
		raw := bufio.NewReader(r.source)
		if _, err := raw.Peek(1); err != nil {
			if err == io.EOF {
				r.reader = bytes.NewReader(nil)
			} else {
				r.failure = err
				return 0, err
			}
		} else {
			switch r.format {
			case "gzip":
				codec := &nativeHTTPGzipMembers{raw: raw}
				r.reader = codec
				r.closer = codec
			case "deflate":
				prefix, _ := raw.Peek(2)
				a, z := int64(prefix[0]), int64(0)
				if len(prefix) > 1 {
					z = int64(prefix[1])
				}
				format := HttpDeflateFormat(a, z, len(prefix) > 1)
				if format.Failure != nil {
					return 0, coreNativeFailure(format.Failure)
				}
				if format.Value == "zlib" {
					codec, err := zlib.NewReader(raw)
					if err != nil {
						r.failure = r.codecError(err)
						return 0, r.failure
					}
					r.reader = codec
					r.closer = codec
				} else {
					codec := flate.NewReader(raw)
					r.reader = codec
					r.closer = codec
				}
				r.reader = &nativeHTTPDeflateEnd{reader: r.reader, raw: raw}
			default:
				return 0, &HTTPProtocolError{"unknown native content codec"}
			}
		}
	}
	n, err := r.reader.Read(p)
	if err != nil && err != io.EOF {
		r.failure = r.codecError(err)
		return n, r.failure
	}
	return n, err
}
func (r *nativeHTTPContentReader) codecError(err error) error {
	var protocol *HTTPProtocolError
	if errors.As(err, &protocol) {
		return err
	}
	event := "malformed"
	if errors.Is(err, io.ErrUnexpectedEOF) {
		event = "truncated"
	} else {
		var corrupt flate.CorruptInputError
		var internal flate.InternalError
		if !errors.Is(err, gzip.ErrHeader) && !errors.Is(err, gzip.ErrChecksum) && !errors.Is(err, zlib.ErrHeader) && !errors.Is(err, zlib.ErrChecksum) && !errors.Is(err, zlib.ErrDictionary) && !errors.As(err, &corrupt) && !errors.As(err, &internal) {
			return err
		}
	}
	message := HttpContentError(r.coding, event)
	if message.Failure != nil {
		return coreNativeFailure(message.Failure)
	}
	return &HTTPProtocolError{message.Value}
}
func (r *nativeHTTPContentReader) Close() error {
	if r.closer != nil {
		err := r.closer.Close()
		if r.failure != nil {
			return nil
		}
		return err
	}
	return nil
}

type nativeHTTPDeflateEnd struct {
	reader  io.Reader
	raw     *bufio.Reader
	ended   bool
	failure error
}

func (r *nativeHTTPDeflateEnd) Read(p []byte) (int, error) {
	if r.failure != nil {
		return 0, r.failure
	}
	if r.ended {
		return 0, io.EOF
	}
	n, err := r.reader.Read(p)
	if err == io.EOF {
		extra, next := r.raw.Peek(1)
		if len(extra) > 0 {
			message := HttpContentError("deflate", "trailing")
			r.failure = &HTTPProtocolError{message.Value}
			return n, r.failure
		}
		if next != nil && next != io.EOF {
			return n, next
		}
		r.ended = true
	}
	return n, err
}

type nativeHTTPGzipMembers struct {
	raw           *bufio.Reader
	codec         *gzip.Reader
	started, done bool
}

func (r *nativeHTTPGzipMembers) Read(p []byte) (int, error) {
	for {
		if r.done {
			return 0, io.EOF
		}
		if r.codec == nil {
			for {
				prefix, err := r.raw.Peek(1)
				if err != nil {
					if err == io.EOF {
						r.done = true
					}
					return 0, err
				}
				if !r.started || prefix[0] != 0 {
					break
				}
				r.raw.Discard(1)
			}
			codec, err := gzip.NewReader(r.raw)
			if err != nil {
				return 0, err
			}
			codec.Multistream(false)
			r.codec = codec
			r.started = true
		}
		n, err := r.codec.Read(p)
		if err == io.EOF {
			r.codec.Close()
			r.codec = nil
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}
func (r *nativeHTTPGzipMembers) Close() error {
	if r.codec != nil {
		return r.codec.Close()
	}
	return nil
}

// HTTPTransport opens a framed, decoded response; callers own each returned body.
type HTTPTransport interface {
	Stream(context.Context, TransportRequest) (*HTTPResponse, error)
}
type HTTPTransportFunc func(context.Context, TransportRequest) (*HTTPResponse, error)

func (f HTTPTransportFunc) Stream(ctx context.Context, r TransportRequest) (*HTTPResponse, error) {
	return f(ctx, r)
}

// Zero duration/count options select the compiled defaults. A supplied
// RoundTripper is caller-owned and controls its own network timeouts/proxies/TLS.
type HTTPTransportOptions struct {
	ConnectTimeout, ReadTimeout, WriteTimeout, PoolTimeout time.Duration
	MaxConnections                                         int
	MaxResponseBytes                                       *json.Number
	RoundTripper                                           http.RoundTripper
	// Proxy is an explicit plain-HTTP proxy URL; it wins over the environment.
	Proxy *string
	// TrustEnv (nil = true) consults <scheme>_proxy, all_proxy and no_proxy for
	// each request, as the reference does; false is hermetic.
	TrustEnv *bool
	// Env is the environment those variables come from (nil = this process's,
	// read at each request).
	Env map[string]string
	// VerifyTLS (nil = true) checks server certificates; CABundle adds PEM
	// roots to the system's.
	VerifyTLS *bool
	CABundle  string
}

// ProxyRoute is the compiled proxy decision for one request URL: an explicit
// proxy, else (with trustEnv) the environment's for its scheme or all_proxy
// unless no_proxy matches the host, else direct. Only plain-HTTP proxies are
// accepted; userinfo becomes the Basic Proxy-Authorization value.
func ProxyRoute(target string, proxy *string, trustEnv bool, env map[string]string) (map[string]any, error) {
	var explicit any
	if proxy != nil {
		explicit = *proxy
	}
	values := map[string]any{}
	for k, v := range env {
		values[k] = v
	}
	result := PublicProxyRoute(target, explicit, trustEnv, values)
	if result.Failure != nil {
		return nil, coreNativeFailure(result.Failure)
	}
	plain, err := managedPlain(result.Value)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

type nativeProxyPolicy struct {
	proxy    *string
	trustEnv bool
	env      map[string]string
}

func (p nativeProxyPolicy) route(target string) (map[string]any, error) {
	env := p.env
	if env == nil {
		env = map[string]string{}
		for _, pair := range os.Environ() {
			if k, v, ok := strings.Cut(pair, "="); ok {
				env[k] = v
			}
		}
	}
	return ProxyRoute(target, p.proxy, p.trustEnv, env)
}
func (p nativeProxyPolicy) proxyURL(target string) (*url.URL, string, error) {
	route, err := p.route(target)
	if err != nil {
		return nil, "", err
	}
	if direct, _ := route["direct"].(bool); direct {
		return nil, "", nil
	}
	host, _ := route["host"].(string)
	port, _ := route["port"].(json.Number)
	auth, _ := route["basic_auth"].(string)
	return &url.URL{Scheme: "http", Host: net.JoinHostPort(host, port.String())}, auth, nil
}

type NetHTTPTransport struct {
	mu           sync.Mutex
	roundTripper http.RoundTripper
	owned        *http.Transport
	slots        chan struct{}
	done         chan struct{}
	active       map[*nativeHTTPOperation]struct{}
	policy       HTTPTransportPolicy
	bodyOptions  HTTPResponseOptions
	closed       bool
	proxy        *nativeProxyPolicy
}
type nativeHTTPOperation struct {
	owner  *NetHTTPTransport
	cancel context.CancelFunc
	once   sync.Once
}

func (o *nativeHTTPOperation) release() {
	o.once.Do(func() { o.cancel(); o.owner.mu.Lock(); delete(o.owner.active, o); o.owner.mu.Unlock(); <-o.owner.slots })
}
func NewNetHTTPTransport(options HTTPTransportOptions) (*NetHTTPTransport, error) {
	input := map[string]any{}
	for _, v := range []struct {
		name     string
		duration time.Duration
	}{{"connect_timeout", options.ConnectTimeout}, {"read_timeout", options.ReadTimeout}, {"write_timeout", options.WriteTimeout}, {"pool_timeout", options.PoolTimeout}} {
		if v.duration != 0 {
			input[v.name] = v.duration.Seconds()
		}
	}
	if options.MaxConnections != 0 {
		input["max_connections"] = options.MaxConnections
	}
	checked := PublicHttpTransportPolicy(input)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	var limit any
	if options.MaxResponseBytes != nil {
		limit = *options.MaxResponseBytes
	}
	if err := strictJSON(limit); err != nil {
		return nil, err
	}
	body := PublicHttpBodyPrepare("GET", 200, []any{}, limit, false)
	if body.Failure != nil {
		return nil, nativeHTTPFailure(body.Failure)
	}
	policy := checked.Value
	transport := &NetHTTPTransport{roundTripper: options.RoundTripper, slots: make(chan struct{}, int(policy.MaxConnections)), done: make(chan struct{}), active: map[*nativeHTTPOperation]struct{}{}, policy: policy}
	if options.MaxResponseBytes != nil {
		snapshot := *options.MaxResponseBytes
		transport.bodyOptions.MaxResponseBytes = &snapshot
	}
	if transport.roundTripper == nil {
		dialer := &net.Dialer{Timeout: time.Duration(policy.Connect * float64(time.Second)), KeepAlive: 30 * time.Second}
		native := &http.Transport{DisableCompression: true, MaxConnsPerHost: int(policy.MaxConnections), MaxIdleConns: 100, IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: time.Duration(policy.Connect * float64(time.Second)), ResponseHeaderTimeout: time.Duration(policy.Read * float64(time.Second)), TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
		native.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			connection, err := dialer.DialContext(ctx, network, address)
			if err != nil {
				return nil, err
			}
			return &nativeHTTPDeadlineConn{Conn: connection, read: time.Duration(policy.Read * float64(time.Second)), write: time.Duration(policy.Write * float64(time.Second))}, nil
		}
		trust := options.TrustEnv == nil || *options.TrustEnv
		policy := nativeProxyPolicy{proxy: options.Proxy, trustEnv: trust, env: options.Env}
		transport.proxy = &policy
		native.Proxy = func(r *http.Request) (*url.URL, error) {
			proxy, _, err := policy.proxyURL(r.URL.String())
			return proxy, err
		}
		native.GetProxyConnectHeader = func(_ context.Context, _ *url.URL, target string) (http.Header, error) {
			_, auth, err := policy.proxyURL("https://" + target)
			if err != nil || auth == "" {
				return nil, err
			}
			return http.Header{"Proxy-Authorization": {auth}}, nil
		}
		if options.VerifyTLS != nil && !*options.VerifyTLS {
			native.TLSClientConfig.InsecureSkipVerify = true
		}
		if options.CABundle != "" {
			pem, err := os.ReadFile(options.CABundle)
			if err != nil {
				return nil, &ValidationError{Type: "ValueError", Message: "could not read CA bundle " + options.CABundle}
			}
			roots, err := x509.SystemCertPool()
			if err != nil || roots == nil {
				roots = x509.NewCertPool()
			}
			if !roots.AppendCertsFromPEM(pem) {
				return nil, &ValidationError{Type: "ValueError", Message: "no certificates in CA bundle " + options.CABundle}
			}
			native.TLSClientConfig.RootCAs = roots
		}
		transport.roundTripper = native
		transport.owned = native
	}
	return transport, nil
}
func (t *NetHTTPTransport) String() string   { return "NetHTTPTransport(<redacted>)" }
func (t *NetHTTPTransport) GoString() string { return t.String() }
func (t *NetHTTPTransport) Close() error {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	t.closed = true
	close(t.done)
	operations := make([]*nativeHTTPOperation, 0, len(t.active))
	for op := range t.active {
		operations = append(operations, op)
	}
	t.mu.Unlock()
	for _, op := range operations {
		op.release()
	}
	if t.owned != nil {
		t.owned.CloseIdleConnections()
	}
	return nil
}
func (t *NetHTTPTransport) Stream(ctx context.Context, value TransportRequest) (reply *HTTPResponse, failure error) {
	if ctx == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "HTTP transport requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	headers := map[string]any{}
	for key, v := range value.Headers {
		headers[key] = v
	}
	if err := strictJSON([]any{value.Method, value.URL, headers}); err != nil {
		return nil, err
	}
	prepared := PublicPrepareHttpTransportRequest(value.Method, value.URL, headers, big.NewInt(int64(len(value.Body))), Version)
	if prepared.Failure != nil {
		return nil, coreNativeFailure(prepared.Failure)
	}
	// Snapshot caller bytes before network execution; the transport never installs GetBody.
	body := append([]byte{}, value.Body...)
	request, err := http.NewRequestWithContext(ctx, prepared.Value.Method, value.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.GetBody = nil
	for key, raw := range prepared.Value.Headers {
		v := raw.(string)
		switch key {
		case "host":
			request.Host = v
		case "content-length":
		default:
			request.Header.Set(key, v)
		}
	}
	if t.proxy != nil && request.URL.Scheme == "http" {
		// A plain request through a proxy carries the proxy's Basic credentials itself;
		// a tunnel sends them on CONNECT (GetProxyConnectHeader).
		_, auth, err := t.proxy.proxyURL(value.URL)
		if err != nil {
			return nil, err
		}
		if auth != "" {
			request.Header.Set("Proxy-Authorization", auth)
		}
	}
	budget := time.NewTimer(time.Duration(t.policy.Pool * float64(time.Second)))
	defer budget.Stop()
	select {
	case t.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.done:
		return nil, errors.New("HTTP transport is closed")
	case <-budget.C:
		return nil, context.DeadlineExceeded
	}
	ownedContext, cancel := context.WithCancel(ctx)
	operation := &nativeHTTPOperation{owner: t, cancel: cancel}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		cancel()
		<-t.slots
		return nil, errors.New("HTTP transport is closed")
	}
	t.active[operation] = struct{}{}
	t.mu.Unlock()
	transferred := false
	defer func() {
		if !transferred {
			operation.release()
		}
	}()
	response, err := t.roundTripper.RoundTrip(request.WithContext(ownedContext))
	if err != nil {
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		if ownedContext.Err() != nil {
			return nil, ownedContext.Err()
		}
		return nil, err
	}
	if response == nil || response.Body == nil {
		return nil, &HTTPProtocolError{"HTTP transport returned no body reader"}
	}
	raw := &nativeHTTPTransportBody{source: response.Body, context: ownedContext, operation: operation}
	context.AfterFunc(ownedContext, func() { raw.Close() })
	pairs := make([]HeaderField, 0, len(response.Header))
	for key, values := range response.Header {
		for _, v := range values {
			pairs = append(pairs, HeaderField{Name: key, Value: v})
		}
	}
	options := t.bodyOptions
	options.KnownEmpty = response.Body == http.NoBody
	reply, err = NewHTTPResponse(prepared.Value.Method, int64(response.StatusCode), pairs, raw, options)
	if err != nil {
		raw.Close()
		return nil, err
	}
	transferred = true
	return reply, nil
}

type nativeHTTPTransportBody struct {
	source    io.ReadCloser
	context   context.Context
	operation *nativeHTTPOperation
	once      sync.Once
	failure   error
}

func (b *nativeHTTPTransportBody) Read(p []byte) (int, error) {
	n, err := b.source.Read(p)
	if failure := b.context.Err(); failure != nil {
		return 0, failure
	}
	return n, err
}
func (b *nativeHTTPTransportBody) Close() error {
	b.once.Do(func() { b.failure = b.source.Close(); b.operation.release() })
	return b.failure
}

type nativeHTTPDeadlineConn struct {
	net.Conn
	read, write time.Duration
}

func (c *nativeHTTPDeadlineConn) Read(p []byte) (int, error) {
	if err := c.Conn.SetReadDeadline(time.Now().Add(c.read)); err != nil {
		return 0, err
	}
	return c.Conn.Read(p)
}
func (c *nativeHTTPDeadlineConn) Write(p []byte) (int, error) {
	if err := c.Conn.SetWriteDeadline(time.Now().Add(c.write)); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

// ParseHTTPJSONReply accepts already decoded body bytes. HTTP failures reuse
// the provider taxonomy; invalid JSON successes are non-retryable reply faults.
type HTTPJSONReplyOptions struct{ Clock Clock }

func ParseHTTPJSONReply(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (any, error) {
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	if err := strictJSON([]any{provider, pairs}); err != nil {
		return nil, err
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicHttpJsonReply(provider, status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	if len(checked.Value.Error) > 0 {
		metadata := checked.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return checked.Value.Value, nil
}

// ClientStopStream cuts and closes at a locally enforced stop, with unknown final usage.
type ClientStopStream struct{ *ReturnedStopStream }

func NewClientStopStream(source StreamEventSource, stop []string) (*ClientStopStream, error) {
	value, err := NewReturnedStopStream(source, ReturnedStopOptions{StopInText: "included", Stop: stop})
	if err != nil {
		return nil, err
	}
	value.clientSide = true
	return &ClientStopStream{value}, nil
}
func (s *ClientStopStream) CleanupErrors() []error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closeErr == nil {
		return nil
	}
	return []error{s.closeErr}
}

// OpenAIChatLMOptions configures a declared Chat provider. Request contains
// explicit request/auth policy. Nil Env snapshots the native process environment.
// Injected transports are caller-owned; the default transport belongs to this client.
type OpenAIChatLMOptions struct {
	Provider  string
	Request   OpenAIChatRequestOptions
	Transport HTTPTransport
	HTTP      HTTPTransportOptions
	SSE       SSEOptions
}
type OpenAIChatLM struct {
	origin    map[string]any
	mu        sync.Mutex
	provider  string
	options   OpenAIChatRequestOptions
	sse       SSEOptions
	transport HTTPTransport
	owned     io.Closer
	closed    bool
	active    map[*nativeChatOperation]struct{}
}
type nativeOperationOwner interface{ forget(*nativeChatOperation) }
type nativeChatOperation struct {
	client  nativeOperationOwner
	context context.Context
	cancel  context.CancelFunc
	once    sync.Once
}

func (o *nativeChatOperation) release() { o.once.Do(func() { o.cancel(); o.client.forget(o) }) }
func (c *OpenAIChatLM) forget(op *nativeChatOperation) {
	c.mu.Lock()
	delete(c.active, op)
	c.mu.Unlock()
}
func NewOpenAIChatLM(options OpenAIChatLMOptions) (*OpenAIChatLM, error) {
	request := options.Request
	parser, parseErr := NewSSEParser(options.SSE)
	if parseErr != nil {
		return nil, parseErr
	}
	options.SSE = SSEOptions{MaxLineBytes: parser.state.MaxLine, MaxEventBytes: parser.state.MaxEvent}
	var override any
	if request.Override != nil {
		override = request.Override
	}
	if err := strictJSON([]any{options.Provider, request.Compat, override}); err != nil {
		return nil, err
	}
	config := ChatClientConfig(options.Provider, request.Compat, override, tables)
	if config.Failure != nil {
		return nil, coreNativeFailure(config.Failure)
	}
	request.Compat = config.Value["compat"]
	if raw := config.Value["override"]; raw != nil {
		converted := lmJSONObject(raw)
		if converted.Failure != nil {
			return nil, coreNativeFailure(converted.Failure)
		}
		request.Override = converted.Value
	}
	clone := func(input map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range input {
			out[k] = v
		}
		return out
	}
	request.BaseModels = clone(request.BaseModels)
	request.HostSettings = clone(request.HostSettings)
	if request.Env == nil {
		request.Env = map[string]string{}
		for _, entry := range os.Environ() {
			name, value, ok := strings.Cut(entry, "=")
			if ok {
				request.Env[name] = value
			}
		}
	} else {
		request.Env = clone(request.Env)
	}
	configured := map[string]any{}
	for k, v := range request.Configured {
		configured[k] = v
	}
	request.Configured = configured
	client := &OpenAIChatLM{provider: config.Value["provider"].(string), options: request, sse: options.SSE, transport: options.Transport, active: map[*nativeChatOperation]struct{}{}}
	if client.transport == nil {
		native, err := NewNetHTTPTransport(options.HTTP)
		if err != nil {
			return nil, err
		}
		client.transport = native
		client.owned = native
	}
	return client, nil
}
func (c *OpenAIChatLM) String() string   { return "OpenAIChatLM(<configuration redacted>)" }
func (c *OpenAIChatLM) GoString() string { return c.String() }
func (c *OpenAIChatLM) begin(ctx context.Context) (*nativeChatOperation, error) {
	if ctx == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "Chat client requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "Chat client is closed"}
	}
	owned, cancel := context.WithCancel(ctx)
	op := &nativeChatOperation{client: c, context: owned, cancel: cancel}
	c.active[op] = struct{}{}
	return op, nil
}
func (c *OpenAIChatLM) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	operations := make([]*nativeChatOperation, 0, len(c.active))
	for op := range c.active {
		operations = append(operations, op)
	}
	c.mu.Unlock()
	for _, op := range operations {
		op.release()
	}
	if c.owned != nil {
		return c.owned.Close()
	}
	return nil
}
func (c *OpenAIChatLM) Plan(request Request) ([]*Adaptation, error) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "Chat client is closed"}
	}
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	options := c.options
	var override any
	if options.Override != nil {
		override = options.Override
	}
	bases := map[string]any{}
	for k, v := range options.BaseModels {
		bases[k] = v
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": false}
	if err := strictJSON([]any{options.Compat, override, bases, settings}); err != nil {
		return nil, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	result := PublicChatClientPlan(c.provider, canonical, settings, options.Compat, override, bases, tables, media, canonicalEffortBudgets)
	if media.failure != nil {
		return nil, media.failure
	}
	if result.Failure != nil {
		return nil, nativeChatRequestFailure(result.Failure, c.provider)
	}
	return nativeChatScopeRecords(result.Value.Scope)
}
func (c *OpenAIChatLM) prepare(ctx context.Context, request Request, stream bool) (out ChatClientBuild, err error) {
	options := c.options
	credential := newRequestCredential(ctx, options.Credential)
	if credential != nil {
		options.Credential = credential
	}
	defer func() { err = credential.reported(err) }()
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	bases, env, hosts := copyMap(options.BaseModels), copyMap(options.Env), copyMap(options.HostSettings)
	var override any
	if options.Override != nil {
		override = options.Override
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": stream, "base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	for k := range options.Configured {
		names = append(names, k)
	}
	if err := strictJSON([]any{c.provider, options.Compat, override, bases, env, hosts, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicChatClientPrepare(c.provider, canonical, settings, options.Compat, override, bases, env, hosts, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{options.Configured}, profile, media, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, c.provider)
	}
	out = checked.Value
	scope := out.Wire.Payload.Scope
	if scope.ErrorKind != "" {
		if out.Wire.CredentialHint != "" {
			failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: &out.Wire.CredentialHint})
			if err != nil {
				return out, err
			}
			return out, failure
		}
		_, err := nativeChatScopeRecords(scope)
		return out, err
	}
	return out, nil
}
func nativeChatWire(build ChatClientBuild) TransportRequest {
	wire := build.Wire
	headers := map[string]string{}
	for k, v := range wire.Headers {
		if text, ok := v.(string); ok {
			headers[k] = text
		} else {
			parsed := lmJSONString(v)
			headers[k] = parsed.Value
		}
	}
	return TransportRequest{Method: wire.Method, URL: wire.Url, Headers: headers, Body: []byte(wire.Body)}
}
func (c *OpenAIChatLM) open(op *nativeChatOperation, build ChatClientBuild) (*HTTPResponse, error) {
	return nativeClientOpen(c.transport, op, build)
}
func nativeClientOpen(transport HTTPTransport, op *nativeChatOperation, build ChatClientBuild) (*HTTPResponse, error) {
	if err := op.context.Err(); err != nil {
		return nil, err
	}
	reply, err := transport.Stream(op.context, nativeChatWire(build))
	if err != nil {
		if canceled := op.context.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, nativeChatIOFailure(err)
	}
	if reply == nil || reply.Body == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "HTTP transport returned no response body"}
	}
	context.AfterFunc(op.context, func() { reply.Close() })
	return reply, nil
}

type nativeChatTransportFailure struct {
	failure *Error
	cause   error
}

func (e *nativeChatTransportFailure) Error() string   { return e.failure.Error() }
func (e *nativeChatTransportFailure) Unwrap() []error { return []error{e.failure, e.cause} }
func nativeChatIOFailure(err error) error {
	if err == nil || err == io.EOF || errors.Is(err, context.Canceled) {
		return err
	}
	var sdk *Error
	var validation *ValidationError
	if errors.As(err, &sdk) || errors.As(err, &validation) {
		return err
	}
	failure, buildErr := NewError(TransportError, err.Error(), ErrorOptions{})
	if buildErr != nil {
		return buildErr
	}
	return &nativeChatTransportFailure{failure: failure, cause: err}
}
func (c *OpenAIChatLM) Complete(ctx context.Context, request Request) (*Response, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer op.release()
	scoring, active, err := c.scoringContext(request)
	if err != nil {
		return nil, err
	}
	if active {
		return c.completeScoring(op, scoring)
	}
	build, err := c.prepare(op.context, request, false)
	if err != nil {
		return nil, err
	}
	if build.Stream {
		source, err := c.openStream(op, build)
		if err != nil {
			return nil, err
		}
		return MaterializeResponse(op.context, source, request)
	}
	errorContext := nativeHTTPErrorContext(build, c.options.Credential, c.options.Configured, c.origin, c.options.Clock)
	reply, err := c.open(op, build)
	if err != nil {
		return nil, err
	}
	defer reply.Close()
	body, err := reply.ReadAll()
	if err != nil {
		if canceled := op.context.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, nativeChatIOFailure(err)
	}
	pairs := make([]any, len(reply.Headers))
	for i, h := range reply.Headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	clock := c.options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	result := PublicChatClientReply(build, reply.Status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if result.Failure != nil {
		return nil, coreNativeFailure(result.Failure)
	}
	if len(result.Value.Error) > 0 {
		metadata := result.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, errorContext.enrich(failure)
	}
	return callNative[*Response](result.Value.Value, lm_read_response)
}
func (c *OpenAIChatLM) Stream(ctx context.Context, request Request) (*OpenAIChatClientStream, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	build, err := c.prepare(op.context, request, true)
	if err != nil {
		op.release()
		return nil, err
	}
	source, err := c.openStream(op, build)
	if err != nil {
		op.release()
	}
	return source, err
}
func (c *OpenAIChatLM) openStream(op *nativeChatOperation, build ChatClientBuild) (*OpenAIChatClientStream, error) {
	errorContext := nativeHTTPErrorContext(build, c.options.Credential, c.options.Configured, c.origin, c.options.Clock)
	reply, err := c.open(op, build)
	if err != nil {
		return nil, err
	}
	failed := ChatClientHttpFailure(reply.Status)
	if failed.Failure != nil {
		reply.Close()
		return nil, coreNativeFailure(failed.Failure)
	}
	if failed.Value {
		defer reply.Close()
		body, err := reply.ReadAll()
		if err != nil {
			if canceled := op.context.Err(); canceled != nil {
				return nil, canceled
			}
			return nil, nativeChatIOFailure(err)
		}
		_, err = ParseHTTPJSONReply(c.provider, reply.Status, reply.Headers, body, HTTPJSONReplyOptions{Clock: c.options.Clock})
		return nil, errorContext.enrich(err)
	}
	good := false
	defer func() {
		if !good {
			reply.Close()
		}
	}()
	request, err := callNative[Request](build.Request, lm_read_request)
	if err != nil {
		return nil, err
	}
	frames, err := NewSSEReader(reply, c.sse)
	if err != nil {
		return nil, err
	}
	raw, err := NewOpenAIChatStream(frames, OpenAIChatStreamOptions{ReasoningUsage: build.ReplyOptions["reasoning_usage"].(string)})
	if err != nil {
		return nil, err
	}
	decode := raw.decode
	raw.decode = func(frame SSEEvent) ([]StreamEvent, error) {
		events, err := decode(frame)
		if local, ok := err.(*ValidationError); ok {
			pairs := make([]any, len(reply.Headers))
			for i, h := range reply.Headers {
				pairs[i] = []any{h.Name, h.Value}
			}
			clock := c.options.Clock
			if clock == nil {
				clock = ClockFunc(time.Now)
			}
			metadata := ChatClientStreamDecodeFault(c.provider, reply.Status, pairs, local.Message, nativeClockSource{clock}, canonicalRateLimitHeaders)
			if metadata.Failure != nil {
				return nil, coreNativeFailure(metadata.Failure)
			}
			native, buildErr := errorFromMetadata(ErrorKind(metadata.Value["class"].(string)), metadata.Value)
			if buildErr != nil {
				return nil, buildErr
			}
			return nil, native
		}
		return events, err
	}
	headers := &nativeChatHTTPEvents{source: raw.nativeSSEStream, headers: reply.Headers, clock: c.options.Clock}
	returned, err := NewReturnedStopStream(headers, ReturnedStopOptions{StopInText: build.ReplyOptions["stop_in_text"].(string), Stop: request.Config.Stop})
	if err != nil {
		return nil, err
	}
	records, err := nativeChatScopeRecords(build.Wire.Payload.Scope)
	if err != nil {
		return nil, err
	}
	coalesced, err := NewCoalescedStream(returned, StreamCoalescerOptions{Model: &request.Model, Adaptations: records})
	if err != nil {
		return nil, err
	}
	var source StreamEventSource = coalesced
	if build.ClientStop {
		cut, err := NewClientStopStream(coalesced, request.Config.Stop)
		if err != nil {
			return nil, err
		}
		source = cut
	}
	good = true
	return &OpenAIChatClientStream{source: source, raw: reply, operation: op, errorContext: errorContext}, nil
}

type nativeChatHTTPEvents struct {
	source  *nativeSSEStream
	headers []HeaderField
	clock   Clock
}

func (s *nativeChatHTTPEvents) Recv(ctx context.Context) (StreamEvent, error) {
	event, err := s.source.Recv(ctx)
	if err != nil {
		return event, err
	}
	original, ok := event.Value().(*StreamErrorEvent)
	if !ok || original.Error == nil {
		return event, nil
	}
	raw := any(map[string]any{})
	if len(original.Error.HTTPResponse) > 0 {
		raw = original.Error.HTTPResponse
	}
	http := lmJSONObject(raw)
	if http.Failure != nil {
		return StreamEvent{}, coreNativeFailure(http.Failure)
	}
	pairs := make([]any, len(s.headers))
	for i, h := range s.headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	clock := s.clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	metadata := ChatClientStreamHttp(http.Value, pairs, nativeClockSource{clock}, canonicalRateLimitHeaders)
	if metadata.Failure != nil {
		return StreamEvent{}, coreNativeFailure(metadata.Failure)
	}
	encoded := lmJSONEncodeCompact(metadata.Value)
	if encoded.Failure != nil {
		return StreamEvent{}, coreNativeFailure(encoded.Failure)
	}
	detail := *original.Error
	detail.HTTPResponse = json.RawMessage(encoded.Value)
	envelope := *original
	envelope.Error = &detail
	return StreamEvent{value: &envelope}, nil
}
func (s *nativeChatHTTPEvents) Close() error { return s.source.Close() }

type nativeClientLifetime interface {
	Close() error
	CleanupError() error
}
type OpenAIChatClientStream struct {
	errorContext             *nativeLiveErrorContext
	mu                       sync.Mutex
	source                   StreamEventSource
	raw                      nativeClientLifetime
	operation                *nativeChatOperation
	reading, closed, cleaned bool
	cleanup, failure         error
}

func (s *OpenAIChatClientStream) String() string   { return "OpenAIChatClientStream(<runtime events>)" }
func (s *OpenAIChatClientStream) GoString() string { return s.String() }
func (s *OpenAIChatClientStream) cleanupSource() error {
	s.mu.Lock()
	if s.cleaned {
		err := s.cleanup
		s.mu.Unlock()
		return err
	}
	s.cleaned = true
	s.mu.Unlock()
	var err error
	if closer, ok := s.source.(io.Closer); ok {
		err = closer.Close()
	}
	s.raw.Close()
	s.operation.release()
	s.mu.Lock()
	s.cleanup = err
	s.mu.Unlock()
	return err
}
func (s *OpenAIChatClientStream) Recv(ctx context.Context) (event StreamEvent, failure error) {
	if ctx == nil {
		return event, &ValidationError{Type: "TypeError", Message: "Chat stream requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return event, err
	}
	s.mu.Lock()
	if s.reading {
		s.mu.Unlock()
		return event, &ValidationError{Type: "RuntimeError", Message: "Chat stream already has an active reader"}
	}
	if s.failure != nil {
		prior := s.failure
		s.mu.Unlock()
		return event, prior
	}
	if s.closed {
		s.mu.Unlock()
		return event, io.EOF
	}
	// An open stream whose operation was cancelled (client Close) yields nothing further, even buffered events.
	if canceled := s.operation.context.Err(); canceled != nil {
		s.failure, s.closed = canceled, true
		s.mu.Unlock()
		s.cleanupSource()
		return event, canceled
	}
	s.reading = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.reading = false
		closed := s.closed
		s.mu.Unlock()
		if closed || failure != nil {
			s.cleanupSource()
		}
	}()
	event, failure = s.source.Recv(ctx)
	if failure != nil {
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		if failure != io.EOF {
			if canceled := s.operation.context.Err(); canceled != nil {
				failure = canceled
			} else if canceled := ctx.Err(); canceled != nil {
				failure = canceled
			}
		}
		failure = nativeChatIOFailure(failure)
		if failure != io.EOF {
			s.mu.Lock()
			s.failure = failure
			s.mu.Unlock()
		}
	}
	return event, failure
}
func (s *OpenAIChatClientStream) Close() error {
	s.mu.Lock()
	s.closed = true
	reading := s.reading
	s.mu.Unlock()
	s.operation.cancel()
	if reading {
		return nil
	}
	return s.cleanupSource()
}
func (s *OpenAIChatClientStream) CleanupErrors() []error {
	s.mu.Lock()
	cleanup := s.cleanup
	s.mu.Unlock()
	out := []error{}
	if cleanup != nil {
		out = append(out, cleanup)
	}
	if raw, ok := s.raw.(interface{ CleanupErrors() []error }); ok {
		out = append(out, raw.CleanupErrors()...)
	} else if failure := s.raw.CleanupError(); failure != nil {
		out = append(out, failure)
	}
	return out
}

// Candidate-token primitives are pure. Their row order is the emitted trie-node
// order; callers must not treat missing token measurements as zero likelihood.
type CandidateTokenization struct {
	Key          string
	Open, Closed []json.Number
}

func (v CandidateTokenization) String() string   { return "CandidateTokenization(<tokens redacted>)" }
func (v CandidateTokenization) GoString() string { return v.String() }

type CandidateTokenPath struct {
	Key    string
	Tokens []json.Number
}
type CandidateTokenNode struct{ Prefix, Children []json.Number }
type CandidateTokenPlan struct {
	Paths    []CandidateTokenPath
	Nodes    []CandidateTokenNode
	Prompts  [][]json.Number
	TokenIDs []json.Number
}

func (v CandidateTokenPlan) String() string   { return "CandidateTokenPlan(<tokens redacted>)" }
func (v CandidateTokenPlan) GoString() string { return v.String() }

type CandidateTokenScore struct {
	Token   json.Number
	Logprob float64
}
type CandidateTokenEvaluation struct {
	Measured        bool
	Probabilities   map[string]float64
	Coverage        *float64
	Best            *string
	MissingTokenIDs []json.Number
}

func nativeScoringNumbers(values []*big.Int) []json.Number {
	out := make([]json.Number, len(values))
	for i, value := range values {
		out[i] = json.Number(value.String())
	}
	return out
}
func nativeScoringInteger(value json.Number) (*big.Int, error) {
	kind := lmJSONIsInteger(value)
	parsed := lmJSONInteger(value)
	if kind.Failure != nil || !kind.Value || parsed.Failure != nil {
		return nil, &ValidationError{Type: "ValueError", Message: "token ID must be an integer"}
	}
	return parsed.Value, nil
}
func PlanCandidateTokens(prefix []json.Number, candidates []CandidateTokenization) (CandidateTokenPlan, error) {
	var out CandidateTokenPlan
	rows := make([]any, len(candidates))
	for i, row := range candidates {
		rows[i] = map[string]any{"key": row.Key, "open": row.Open, "closed": row.Closed}
	}
	result, err := callNativeResult([]any{prefix, rows}, func(raw any) lmResult[ScoringPlan] {
		parts := raw.([]any)
		return PublicCandidateTokenPlan(parts[0], parts[1].([]any))
	})
	if err != nil {
		if failure, ok := err.(*ValidationError); ok {
			return out, coreNativeFailure(&lmError{Type: failure.Type, Message: failure.Message})
		}
		return out, err
	}
	out.Paths = make([]CandidateTokenPath, len(result.Paths))
	for i, path := range result.Paths {
		out.Paths[i] = CandidateTokenPath{Key: path.Key, Tokens: nativeScoringNumbers(path.Tokens)}
	}
	out.Nodes = make([]CandidateTokenNode, len(result.Nodes))
	for i, node := range result.Nodes {
		out.Nodes[i] = CandidateTokenNode{Prefix: nativeScoringNumbers(node.Prefix), Children: nativeScoringNumbers(node.Children)}
	}
	out.Prompts = make([][]json.Number, len(result.Prompts))
	for i, prompt := range result.Prompts {
		out.Prompts[i] = nativeScoringNumbers(prompt)
	}
	out.TokenIDs = nativeScoringNumbers(result.TokenIds)
	return out, nil
}
func EvaluateCandidateTokens(paths []CandidateTokenPath, rows [][]CandidateTokenScore) (CandidateTokenEvaluation, error) {
	var out CandidateTokenEvaluation
	nativePaths := make([]ScoringPath, len(paths))
	for i, path := range paths {
		if err := strictJSON(path.Key); err != nil {
			return out, err
		}
		seq := make([]*big.Int, len(path.Tokens))
		for j, value := range path.Tokens {
			n, err := nativeScoringInteger(value)
			if err != nil {
				return out, err
			}
			seq[j] = n
		}
		nativePaths[i] = ScoringPath{Key: path.Key, Tokens: seq}
	}
	nativeRows := make([][]ScoringLogProb, len(rows))
	for i, row := range rows {
		nativeRows[i] = make([]ScoringLogProb, len(row))
		for j, score := range row {
			n, err := nativeScoringInteger(score.Token)
			if err != nil {
				return out, err
			}
			nativeRows[i][j] = ScoringLogProb{Token: n, Logprob: score.Logprob}
		}
	}
	result := PublicCandidateTokenEvaluate(nativePaths, nativeRows)
	if result.Failure != nil {
		return out, coreNativeFailure(result.Failure)
	}
	value := result.Value
	out.Measured = value.Measured
	out.Probabilities = map[string]float64{}
	for key, p := range value.Probabilities {
		converted := lmJSONF64(p)
		if converted.Failure != nil {
			return out, coreNativeFailure(converted.Failure)
		}
		out.Probabilities[key] = converted.Value
	}
	if value.Measured {
		coverage, best := value.Coverage, value.Best
		out.Coverage = &coverage
		out.Best = &best
	}
	out.MissingTokenIDs = nativeScoringNumbers(value.Missing)
	return out, nil
}

// CandidateScoreReply retains native IEEE scores without JSON serialization.
// Rows are in prompt-index order; a missing token stays absent from its row.
type CandidateScoreReply struct {
	Rows  [][]CandidateTokenScore
	Usage *Usage
	Model *string
}
type CandidateScoreReplyOptions struct {
	Clock          Clock
	ReasoningUsage string
}

func ParseCandidateTokenizeReply(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) ([]json.Number, error) {
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	if err := strictJSON([]any{provider, pairs}); err != nil {
		return nil, err
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	result := PublicCandidateTokenizeReply(provider, status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if result.Failure != nil {
		return nil, coreNativeFailure(result.Failure)
	}
	if len(result.Value.Error) > 0 {
		metadata := result.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return nativeScoringNumbers(result.Value.Tokens), nil
}
func ParseCandidateScoreReply(provider string, status int64, headers []HeaderField, body []byte, nPrompts int64, options CandidateScoreReplyOptions) (CandidateScoreReply, error) {
	var out CandidateScoreReply
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	if err := strictJSON([]any{provider, pairs, options.ReasoningUsage}); err != nil {
		return out, err
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	result := PublicCandidateScoreReply(provider, status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders, nPrompts, options.ReasoningUsage)
	if result.Failure != nil {
		return out, coreNativeFailure(result.Failure)
	}
	value := result.Value
	if len(value.Error) > 0 {
		metadata := value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return out, err
		}
		return out, failure
	}
	usage, err := callNative[*Usage](value.Usage, lm_read_usage)
	if err != nil {
		return out, err
	}
	out.Usage = usage
	if value.Model != nil {
		model := lmJSONString(value.Model)
		if model.Failure != nil {
			return out, coreNativeFailure(model.Failure)
		}
		out.Model = &model.Value
	}
	out.Rows = make([][]CandidateTokenScore, len(value.Rows))
	for i, row := range value.Rows {
		out.Rows[i] = make([]CandidateTokenScore, len(row))
		for j, score := range row {
			out.Rows[i][j] = CandidateTokenScore{Token: json.Number(score.Token.String()), Logprob: score.Logprob}
		}
	}
	return out, nil
}

// JudgmentInfo describes one declared MAP-14 judgment; boxes have no keys.
type JudgmentInfo struct {
	Name, Kind           string
	Keys                 []string
	Instruction          *string
	Descriptions, Titles map[string]*string
}
type CandidateKeyPrompt struct {
	Key      string
	Messages json.RawMessage
}
type CandidateJudgmentPrompt struct {
	Judgment   JudgmentInfo
	Question   string
	Prefill    json.RawMessage
	Candidates []CandidateKeyPrompt
}
type OpenAIChatScoringPlan struct {
	Model       string
	Entries     []CandidateJudgmentPrompt
	NonScored   []string
	Adaptations []*Adaptation
}

func (v OpenAIChatScoringPlan) String() string   { return "OpenAIChatScoringPlan(<redacted>)" }
func (v OpenAIChatScoringPlan) GoString() string { return v.String() }

type OpenAIChatScoringOptions struct {
	Provider, Adaptations string
	Compat                map[string]any
	MediaReader           MediaFileReader
}

func nativeJudgmentInfo(value JudgmentShape) (JudgmentInfo, error) {
	out := JudgmentInfo{Name: value.Name, Kind: value.Kind, Keys: append([]string{}, value.Keys...), Descriptions: map[string]*string{}, Titles: map[string]*string{}}
	text := func(raw any) (*string, error) {
		if raw == nil {
			return nil, nil
		}
		converted := lmJSONString(raw)
		if converted.Failure != nil {
			return nil, coreNativeFailure(converted.Failure)
		}
		return &converted.Value, nil
	}
	var err error
	out.Instruction, err = text(value.Instruction)
	if err != nil {
		return out, err
	}
	for key, raw := range value.Descriptions {
		out.Descriptions[key], err = text(raw)
		if err != nil {
			return out, err
		}
	}
	for key, raw := range value.Titles {
		out.Titles[key], err = text(raw)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}
func RequestJudgments(request Request) ([]JudgmentInfo, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	checked := PublicRequestJudgments(canonical)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	out := make([]JudgmentInfo, len(checked.Value))
	for i, value := range checked.Value {
		out[i], err = nativeJudgmentInfo(value)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// PlanOpenAIChatScoring uses explicitly resolved compatibility. Its message
// previews are discarded planning data: no media, credential or HTTP IO occurs.
func PlanOpenAIChatScoring(request Request, options OpenAIChatScoringOptions) (OpenAIChatScoringPlan, error) {
	var out OpenAIChatScoringPlan
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	compat := options.Compat
	if compat == nil {
		compat = map[string]any{}
	}
	settings := map[string]any{"provider": options.Provider, "adaptations": options.Adaptations}
	if err := strictJSON([]any{compat, settings}); err != nil {
		return out, err
	}
	source := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicPlanChatScoring(canonical, settings, compat, rt_table("groq_builtin_types"), chatPayloadEffortLadder, canonicalEffortBudgets, source)
	if source.failure != nil {
		return out, source.failure
	}
	if checked.Failure != nil {
		return out, coreNativeFailure(checked.Failure)
	}
	value := checked.Value
	records, err := nativeChatScopeRecords(value.State.Scope)
	if err != nil {
		return out, err
	}
	out.Model = value.Model
	out.NonScored = append([]string{}, value.NonScored...)
	out.Adaptations = records
	out.Entries = make([]CandidateJudgmentPrompt, len(value.Entries))
	encode := func(raw any) (json.RawMessage, error) {
		converted := lmJSONEncodeCompact(raw)
		if converted.Failure != nil {
			return nil, coreNativeFailure(converted.Failure)
		}
		return json.RawMessage(converted.Value), nil
	}
	for i, entry := range value.Entries {
		native := CandidateJudgmentPrompt{Question: entry.Question, Candidates: make([]CandidateKeyPrompt, len(entry.Candidates))}
		native.Judgment, err = nativeJudgmentInfo(entry.Judgment)
		if err != nil {
			return out, err
		}
		native.Prefill, err = encode(entry.Prefill)
		if err != nil {
			return out, err
		}
		for j, key := range entry.Candidates {
			messages, e := encode(key.Messages)
			if e != nil {
				return out, e
			}
			native.Candidates[j] = CandidateKeyPrompt{Key: key.Key, Messages: messages}
		}
		out.Entries[i] = native
	}
	return out, nil
}

// GeneratedJudgmentOptions labels provider faults and selects missing-score
// fallback validation. Response must be parsed without automatic judgment folding.
type GeneratedJudgmentOptions struct {
	Provider   string
	Unmeasured bool
}

func NormalizeGeneratedJudgmentResponse(request Request, response *Response, options GeneratedJudgmentOptions) (*Response, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	raw, err := normalizeNative(response, lm_construct_response_with_data)
	if err != nil {
		return nil, err
	}
	if err := strictJSON(options.Provider); err != nil {
		return nil, err
	}
	checked := PublicGeneratedJudgmentValue(canonical, raw, options.Unmeasured)
	if checked.Failure != nil {
		provider := ScoringResultProvider(options.Provider)
		if provider.Failure != nil {
			return nil, coreNativeFailure(provider.Failure)
		}
		failure := coreNativeFailure(checked.Failure)
		if native, ok := failure.(*Error); ok {
			native.Provider = &provider.Value
		}
		return nil, failure
	}
	return callNative[*Response](checked.Value, lm_read_response_with_data)
}
func MergeCandidateScoringResponses(measured, generated *Response) (*Response, error) {
	left, err := normalizeNative(measured, lm_construct_response_with_data)
	if err != nil {
		return nil, err
	}
	right, err := normalizeNative(generated, lm_construct_response_with_data)
	if err != nil {
		return nil, err
	}
	checked := PublicMergeCandidateResponses(left, right)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	return callNative[*Response](checked.Value, lm_read_response_with_data)
}
func AddCandidateScoringFallbackUsage(generated *Response, scoring Usage) (*Response, error) {
	raw, err := normalizeNative(generated, lm_construct_response_with_data)
	if err != nil {
		return nil, err
	}
	usage, err := normalizeNative(scoring, lm_construct_usage)
	if err != nil {
		return nil, err
	}
	checked := PublicCandidateFallbackUsage(raw, usage)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	return callNative[*Response](checked.Value, lm_read_response_with_data)
}

func (c *OpenAIChatLM) scoringContext(request Request) (ChatScoringContext, bool, error) {
	var out ChatScoringContext
	options := c.options
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, false, err
	}
	object := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	bases, env, hosts := object(options.BaseModels), object(options.Env), object(options.HostSettings)
	var override any
	if options.Override != nil {
		override = options.Override
	}
	selected := SelectChatScoring(c.provider, canonical, options.Compat, override, bases, tables)
	if selected.Failure != nil {
		return out, false, nativeChatRequestFailure(selected.Failure, c.provider)
	}
	if !selected.Value.Active {
		return out, false, nil
	}
	settings := map[string]any{"adaptations": options.Adaptations, "base_url": options.BaseURL, "stream": false}
	names := make([]any, 0, len(options.Configured))
	for k := range options.Configured {
		names = append(names, k)
	}
	if err := strictJSON([]any{settings, env, hosts, names}); err != nil {
		return out, false, err
	}
	out = ChatScoringContext{Provider: selected.Value.Provider, Request: canonical, Options: settings, Resolved: selected.Value.Compat, Compat: options.Compat, Override: override, BaseModels: bases, Env: env, HostSettings: hosts, Explicit: options.Credential != nil, Names: names, Data: tables, Dialects: errorDialects, Aliases: routingTables.Aliases, Rules: canonicalEffortBudgets, Allowed: canonicalRateLimitHeaders}
	return out, true, nil
}

type nativeChatScoringIO struct {
	client    *OpenAIChatLM
	operation *nativeChatOperation
	failure   error
}

func (s *nativeChatScoringIO) ChatScoringExchange(wire ChatRequestState) lmResult[ChatScoringHTTPReply] {
	reply, err := s.client.open(s.operation, ChatClientBuild{Wire: wire})
	if err != nil {
		s.failure = err
		return lmResultError[ChatScoringHTTPReply](lmError{"TransportError", "HTTP exchange failed"})
	}
	defer reply.Close()
	body, err := reply.ReadAll()
	if err != nil {
		if canceled := s.operation.context.Err(); canceled != nil {
			err = canceled
		} else {
			err = nativeChatIOFailure(err)
		}
		s.failure = err
		return lmResultError[ChatScoringHTTPReply](lmError{"TransportError", "HTTP body read failed"})
	}
	headers := make([]any, len(reply.Headers))
	for i, h := range reply.Headers {
		headers[i] = []any{h.Name, h.Value}
	}
	return lmResult[ChatScoringHTTPReply]{Value: ChatScoringHTTPReply{Status: reply.Status, Headers: headers, Body: base64.StdEncoding.EncodeToString(body), BodySize: big.NewInt(int64(len(body)))}}
}
func (s *nativeChatScoringIO) ChatScoringMaterialize(build ChatClientBuild) lmResult[map[string]any] {
	source, err := s.client.openStream(s.operation, build)
	if err != nil {
		s.failure = err
		return lmResultError[map[string]any](lmError{"TransportError", "stream exchange failed"})
	}
	request, err := callNative[Request](build.Request, lm_read_request)
	if err != nil {
		source.Close()
		s.failure = err
		return lmResultError[map[string]any](lmError{"TypeError", "invalid prepared request"})
	}
	response, err := MaterializeResponse(s.operation.context, source, request)
	if err != nil {
		s.failure = err
		return lmResultError[map[string]any](lmError{"TransportError", "stream materialization failed"})
	}
	canonical, err := normalizeNative(response, lm_construct_response_with_data)
	if err != nil {
		s.failure = err
		return lmResultError[map[string]any](lmError{"TypeError", "invalid materialized response"})
	}
	return lmResult[map[string]any]{Value: canonical}
}
func (c *OpenAIChatLM) completeScoring(op *nativeChatOperation, context ChatScoringContext) (*Response, error) {
	options := c.options
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	source := &nativeChatScoringIO{client: c, operation: op}
	checked := PublicChatScoringComplete(context, nativeValueCredentialSource{options.Credential}, nativeConfiguredCredentialSource{options.Configured}, profile, media, nativeClockSource{clock}, source, canonicalRateLimitHeaders)
	if source.failure != nil {
		return nil, source.failure
	}
	if media.failure != nil {
		return nil, media.failure
	}
	if profile.failure != nil {
		return nil, profile.failure
	}
	if checked.Failure != nil {
		return nil, nativeChatRequestFailure(checked.Failure, c.provider)
	}
	value := checked.Value
	if len(value.Error) > 0 {
		failure, err := errorFromMetadata(ErrorKind(value.Error["class"].(string)), value.Error)
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return callNative[*Response](value.Value, lm_read_response_with_data)
}

// AnthropicMessageOptions supplies resolved message/cache placement policy.
// Planning skips media reads; previews must be discarded before real builds.
// Provider selection, payload configuration, authentication and IO are separate.
type AnthropicMessageOptions struct {
	Provider, ThinkingReplay, ToolResultMedia string
	Planning, CacheHistory, CacheLong         bool
	BreakpointIndex                           *json.Number
	MediaReader                               MediaFileReader
}

func BuildAnthropicMessages(request Request, options AnthropicMessageOptions) (json.RawMessage, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	var index any
	if options.BreakpointIndex != nil {
		index = *options.BreakpointIndex
	}
	settings := map[string]any{"provider": options.Provider, "thinking_replay": options.ThinkingReplay, "tool_result_media": options.ToolResultMedia, "planning": options.Planning, "cache_history": options.CacheHistory, "cache_long": options.CacheLong, "breakpoint_index": index}
	if err := strictJSON(settings); err != nil {
		return nil, err
	}
	source := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicAnthropicMessages(canonical, settings, source)
	if source.failure != nil {
		return nil, source.failure
	}
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		var feature *string
		if mapped.Feature != "" {
			feature = &mapped.Feature
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: &mapped.Provider, Feature: feature})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	encoded := lmJSONEncodeCompact(mapped.Value)
	if encoded.Failure != nil {
		return nil, coreNativeFailure(encoded.Failure)
	}
	return json.RawMessage(encoded.Value), nil
}

// AnthropicPayloadOptions supplies resolved compatibility and explicit build policy.
// Provider discovery, authentication and HTTP execution are separate layers.
// Planning skips file reads and returns discarded preview bytes with full records.
type AnthropicPayloadOptions struct {
	Provider, Adaptations, SystemPrefix string
	Stream, Planning                    bool
	Compat                              map[string]any
	MediaReader                         MediaFileReader
}
type AnthropicPayloadBuild struct {
	Payload     json.RawMessage
	Adaptations []*Adaptation
}

func BuildAnthropicPayload(request Request, options AnthropicPayloadOptions) (AnthropicPayloadBuild, error) {
	var out AnthropicPayloadBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	compat := options.Compat
	if compat == nil {
		compat = map[string]any{}
	}
	settings := map[string]any{"provider": options.Provider, "adaptations": options.Adaptations, "stream": options.Stream, "planning": options.Planning, "system_prefix": options.SystemPrefix}
	if err := strictJSON([]any{compat, settings}); err != nil {
		return out, err
	}
	source := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicAnthropicPayload(canonical, settings, compat, tables, canonicalEffortBudgets, source)
	result, err := nativeChatPayloadBuild(checked, source.failure)
	if err != nil {
		return out, err
	}
	return AnthropicPayloadBuild{result.Payload, result.Adaptations}, nil
}

// ResolveAnthropicCompat resolves a named preset or an explicit partial object.
// An explicit object replaces a binding's preset; nil selects dialect defaults.
func ResolveAnthropicCompat(compat any) (map[string]any, error) {
	if err := strictJSON(compat); err != nil {
		return nil, err
	}
	checked := PublicResolveAnthropicCompat(compat, tables)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	return checked.Value, nil
}
func AnthropicPresetBaseURL(name string) (string, error) {
	if err := strictJSON(name); err != nil {
		return "", err
	}
	checked := PublicAnthropicPresetBaseUrl(name, tables)
	if checked.Failure != nil {
		return "", coreNativeFailure(checked.Failure)
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{})
		if err != nil {
			return "", err
		}
		return "", failure
	}
	value := lmJSONString(mapped.Value)
	if value.Failure != nil {
		return "", coreNativeFailure(value.Failure)
	}
	return value.Value, nil
}

type AnthropicPresetPayloadOptions struct {
	Provider, Adaptations, SystemPrefix string
	Stream, Planning                    bool
	MediaReader                         MediaFileReader
}

func BuildAnthropicPresetPayload(request Request, compat any, options AnthropicPresetPayloadOptions) (AnthropicPayloadBuild, error) {
	var out AnthropicPayloadBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	settings := map[string]any{"provider": options.Provider, "adaptations": options.Adaptations, "stream": options.Stream, "planning": options.Planning, "system_prefix": options.SystemPrefix}
	if err := strictJSON([]any{compat, settings}); err != nil {
		return out, err
	}
	source := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicAnthropicPresetPayload(canonical, settings, compat, tables, canonicalEffortBudgets, source)
	result, err := nativeChatPayloadBuild(checked, source.failure)
	if err != nil {
		return out, err
	}
	return AnthropicPayloadBuild{result.Payload, result.Adaptations}, nil
}

// AnthropicProviderBinding contains detached declared policy, with no credentials.
// Headers are static protocol/access fields; request-specific beta/version fields
// belong to request construction. Hosted bindings retain an unresolved Host.
type AnthropicProviderBinding struct {
	Provider         string            `json:"provider"`
	Kind             string            `json:"kind"`
	Compat           any               `json:"compat"`
	BaseURL          *string           `json:"base_url"`
	Host             json.RawMessage   `json:"host"`
	Headers          map[string]string `json:"headers"`
	SystemPrefix     *string           `json:"system_prefix"`
	CredentialPolicy string            `json:"credential_policy"`
	Supports         json.RawMessage   `json:"supports"`
	Definition       json.RawMessage   `json:"definition"`
}

func GetAnthropicProviderBinding(provider string) (AnthropicProviderBinding, error) {
	var out AnthropicProviderBinding
	if err := strictJSON(provider); err != nil {
		return out, err
	}
	checked := PublicAnthropicProviderBinding(provider, tables)
	if checked.Failure != nil {
		return out, coreNativeFailure(checked.Failure)
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		var name, feature *string
		if mapped.Provider != "" {
			name = &mapped.Provider
		}
		if mapped.Feature != "" {
			feature = &mapped.Feature
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: name, Feature: feature})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	raw, err := json.Marshal(mapped.Value)
	if err != nil {
		return out, err
	}
	err = json.Unmarshal(raw, &out)
	return out, err
}

type AnthropicProviderPayloadOptions struct {
	Compat           any
	Adaptations      string
	Stream, Planning bool
	MediaReader      MediaFileReader
}

func BuildAnthropicProviderPayload(provider string, request Request, options AnthropicProviderPayloadOptions) (AnthropicPayloadBuild, error) {
	var out AnthropicPayloadBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream, "planning": options.Planning}
	if err := strictJSON([]any{provider, options.Compat, settings}); err != nil {
		return out, err
	}
	source := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicAnthropicProviderPayload(provider, canonical, settings, options.Compat, tables, canonicalEffortBudgets, source)
	result, err := nativeChatPayloadBuild(checked, source.failure)
	if err != nil {
		return out, err
	}
	return AnthropicPayloadBuild{result.Payload, result.Adaptations}, nil
}

// AnthropicHeaderOptions supplies a protocol version. Nil selects the default;
// an explicit empty version is preserved. These headers contain no credentials.
type AnthropicHeaderOptions struct{ APIVersion *string }

func BuildAnthropicRequestHeaders(provider string, request Request, options AnthropicHeaderOptions) (map[string]string, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	var version any
	if options.APIVersion != nil {
		version = *options.APIVersion
	}
	if err := strictJSON([]any{provider, version}); err != nil {
		return nil, err
	}
	checked := PublicAnthropicRequestHeaders(provider, canonical, version, tables)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		var name, feature *string
		if mapped.Provider != "" {
			name = &mapped.Provider
		}
		if mapped.Feature != "" {
			feature = &mapped.Feature
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: name, Feature: feature})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	raw := lmJSONObject(mapped.Value)
	if raw.Failure != nil {
		return nil, coreNativeFailure(raw.Failure)
	}
	out := map[string]string{}
	for k, v := range raw.Value {
		parsed := lmJSONString(v)
		if parsed.Failure != nil {
			return nil, coreNativeFailure(parsed.Failure)
		}
		out[k] = parsed.Value
	}
	return out, nil
}

// AnthropicRequestBuild is a finished Messages request; inspection redacts it.
type AnthropicRequestBuild struct {
	Request            TransportRequest
	Adaptations        []*Adaptation
	Source, SourceKind string
}

func (v AnthropicRequestBuild) String() string   { return "AnthropicRequestBuild(<redacted>)" }
func (v AnthropicRequestBuild) GoString() string { return v.String() }

// AnthropicRequestOptions supplies explicit compatibility, protocol version,
// endpoint/host evidence and credential sources. Nil APIVersion selects the
// default; an explicit empty version is preserved.
type AnthropicRequestOptions struct {
	Compat       any
	APIVersion   *string
	Adaptations  string
	Stream       bool
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	MediaReader  MediaFileReader
	Clock        Clock
}

// BuildAnthropicRequest composes the Messages body, protocol headers, endpoint
// and request authentication. Environment/profile evidence is explicit. This
// function performs no HTTP IO; AWS signing reads the clock once, after validation.
func BuildAnthropicRequest(provider string, request Request, options AnthropicRequestOptions) (AnthropicRequestBuild, error) {
	var out AnthropicRequestBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	var version any
	if options.APIVersion != nil {
		version = *options.APIVersion
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream, "base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, options.Compat, version, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicAnthropicTransportRequest(provider, canonical, settings, options.Compat, version, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, media, nativeClockSource{clock}, tables, canonicalEffortBudgets, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, provider)
	}
	mapped := checked.Value
	if mapped.CredentialHint != "" {
		scope := mapped.Payload.Scope
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: &mapped.CredentialHint})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	records, err := nativeChatScopeRecords(mapped.Payload.Scope)
	if err != nil {
		return out, err
	}
	headers := map[string]string{}
	for k, v := range mapped.Headers {
		parsed := lmJSONString(v)
		if parsed.Failure != nil {
			return out, coreNativeFailure(parsed.Failure)
		}
		headers[k] = parsed.Value
	}
	out.Request = TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: []byte(mapped.Body)}
	out.Adaptations, out.Source, out.SourceKind = records, mapped.Source, mapped.SourceKind
	return out, nil
}

// PlanAnthropicRequest evaluates mapping policy only. It discards preview bytes
// and never resolves hosts, credentials, profiles, media paths or HTTP.
func PlanAnthropicRequest(provider string, request Request, options AnthropicRequestOptions) ([]*Adaptation, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream}
	if err := strictJSON([]any{provider, settings, options.Compat}); err != nil {
		return nil, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicAnthropicRequestPlan(provider, canonical, settings, options.Compat, tables, canonicalEffortBudgets, media)
	build, err := nativeChatPayloadBuild(checked, media.failure)
	if err != nil {
		return nil, err
	}
	return build.Adaptations, nil
}

// AnthropicLMOptions configures a Messages client. Provider defaults to
// "anthropic"; a nil Transport selects an owned net/http transport, while an
// injected transport is borrowed and never closed. A nil Request.Env snapshots
// the process environment once at construction.
type AnthropicLMOptions struct {
	Provider  string
	Request   AnthropicRequestOptions
	Transport HTTPTransport
	HTTP      HTTPTransportOptions
	SSE       SSEOptions
}

// AnthropicLM executes complete and streaming Messages requests over the
// compiled request builder, reply reader and stream decoder. Close is terminal.
type AnthropicLM struct {
	origin    map[string]any
	mu        sync.Mutex
	provider  string
	options   AnthropicRequestOptions
	sse       SSEOptions
	transport HTTPTransport
	owned     io.Closer
	closed    bool
	active    map[*nativeChatOperation]struct{}
}

func NewAnthropicLM(options AnthropicLMOptions) (*AnthropicLM, error) {
	request := options.Request
	parser, parseErr := NewSSEParser(options.SSE)
	if parseErr != nil {
		return nil, parseErr
	}
	options.SSE = SSEOptions{MaxLineBytes: parser.state.MaxLine, MaxEventBytes: parser.state.MaxEvent}
	if err := strictJSON([]any{options.Provider, request.Compat}); err != nil {
		return nil, err
	}
	config := PublicAnthropicClientConfig(options.Provider, request.Compat, tables)
	if config.Failure != nil {
		return nil, nativeChatRequestFailure(config.Failure, options.Provider)
	}
	request.Compat = config.Value["compat"]
	clone := func(input map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range input {
			out[k] = v
		}
		return out
	}
	request.HostSettings = clone(request.HostSettings)
	if request.APIVersion != nil {
		version := *request.APIVersion
		request.APIVersion = &version
	}
	if request.Env == nil {
		request.Env = map[string]string{}
		for _, entry := range os.Environ() {
			name, value, ok := strings.Cut(entry, "=")
			if ok {
				request.Env[name] = value
			}
		}
	} else {
		request.Env = clone(request.Env)
	}
	configured := map[string]any{}
	for k, v := range request.Configured {
		configured[k] = v
	}
	request.Configured = configured
	client := &AnthropicLM{provider: config.Value["provider"].(string), options: request, sse: options.SSE, transport: options.Transport, active: map[*nativeChatOperation]struct{}{}}
	if client.transport == nil {
		native, err := NewNetHTTPTransport(options.HTTP)
		if err != nil {
			return nil, err
		}
		client.transport = native
		client.owned = native
	}
	return client, nil
}
func (c *AnthropicLM) String() string   { return "AnthropicLM(<configuration redacted>)" }
func (c *AnthropicLM) GoString() string { return c.String() }
func (c *AnthropicLM) forget(op *nativeChatOperation) {
	c.mu.Lock()
	delete(c.active, op)
	c.mu.Unlock()
}
func (c *AnthropicLM) begin(ctx context.Context) (*nativeChatOperation, error) {
	if ctx == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "Anthropic client requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "Anthropic client is closed"}
	}
	owned, cancel := context.WithCancel(ctx)
	op := &nativeChatOperation{client: c, context: owned, cancel: cancel}
	c.active[op] = struct{}{}
	return op, nil
}
func (c *AnthropicLM) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	operations := make([]*nativeChatOperation, 0, len(c.active))
	for op := range c.active {
		operations = append(operations, op)
	}
	c.mu.Unlock()
	for _, op := range operations {
		op.release()
	}
	if c.owned != nil {
		return c.owned.Close()
	}
	return nil
}

// Plan returns what a complete call would adapt, with no host, credential,
// media-path or HTTP effect, and the full record under every policy.
func (c *AnthropicLM) Plan(request Request) ([]*Adaptation, error) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "Anthropic client is closed"}
	}
	return PlanAnthropicRequest(c.provider, request, c.options)
}
func (c *AnthropicLM) prepare(ctx context.Context, request Request, stream bool) (out ChatClientBuild, err error) {
	options := c.options
	credential := newRequestCredential(ctx, options.Credential)
	if credential != nil {
		options.Credential = credential
	}
	defer func() { err = credential.reported(err) }()
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hosts := copyMap(options.Env), copyMap(options.HostSettings)
	var version any
	if options.APIVersion != nil {
		version = *options.APIVersion
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": stream, "base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	for k := range options.Configured {
		names = append(names, k)
	}
	if err := strictJSON([]any{c.provider, options.Compat, version, env, hosts, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicAnthropicClientPrepare(c.provider, canonical, settings, options.Compat, version, env, hosts, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{options.Configured}, profile, media, nativeClockSource{clock}, tables, canonicalEffortBudgets, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, c.provider)
	}
	out = checked.Value
	scope := out.Wire.Payload.Scope
	if scope.ErrorKind != "" {
		if out.Wire.CredentialHint != "" {
			failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: &out.Wire.CredentialHint})
			if err != nil {
				return out, err
			}
			return out, failure
		}
		_, err := nativeChatScopeRecords(scope)
		return out, err
	}
	return out, nil
}
func (c *AnthropicLM) Complete(ctx context.Context, request Request) (*Response, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer op.release()
	build, err := c.prepare(op.context, request, false)
	if err != nil {
		return nil, err
	}
	if build.Stream {
		source, err := c.openStream(op, build)
		if err != nil {
			return nil, err
		}
		return MaterializeResponse(op.context, source, request)
	}
	errorContext := nativeHTTPErrorContext(build, c.options.Credential, c.options.Configured, c.origin, c.options.Clock)
	reply, err := nativeClientOpen(c.transport, op, build)
	if err != nil {
		return nil, err
	}
	defer reply.Close()
	body, err := reply.ReadAll()
	if err != nil {
		if canceled := op.context.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, nativeChatIOFailure(err)
	}
	pairs := make([]any, len(reply.Headers))
	for i, h := range reply.Headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	clock := c.options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	result := PublicAnthropicClientReply(build, reply.Status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if result.Failure != nil {
		return nil, coreNativeFailure(result.Failure)
	}
	if len(result.Value.Error) > 0 {
		metadata := result.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, errorContext.enrich(failure)
	}
	return callNative[*Response](result.Value.Value, lm_read_response)
}

// Stream opens a Messages stream. The returned stream owns the HTTP response
// until EOF, failure or Close; closing the client cancels it.
func (c *AnthropicLM) Stream(ctx context.Context, request Request) (*AnthropicClientStream, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	build, err := c.prepare(op.context, request, true)
	if err != nil {
		op.release()
		return nil, err
	}
	source, err := c.openStream(op, build)
	if err != nil {
		op.release()
		return nil, err
	}
	return &AnthropicClientStream{inner: source}, nil
}
func (c *AnthropicLM) openStream(op *nativeChatOperation, build ChatClientBuild) (*OpenAIChatClientStream, error) {
	errorContext := nativeHTTPErrorContext(build, c.options.Credential, c.options.Configured, c.origin, c.options.Clock)
	reply, err := nativeClientOpen(c.transport, op, build)
	if err != nil {
		return nil, err
	}
	failed := ChatClientHttpFailure(reply.Status)
	if failed.Failure != nil {
		reply.Close()
		return nil, coreNativeFailure(failed.Failure)
	}
	if failed.Value {
		defer reply.Close()
		body, err := reply.ReadAll()
		if err != nil {
			if canceled := op.context.Err(); canceled != nil {
				return nil, canceled
			}
			return nil, nativeChatIOFailure(err)
		}
		_, err = ParseHTTPJSONReply(c.provider, reply.Status, reply.Headers, body, HTTPJSONReplyOptions{Clock: c.options.Clock})
		return nil, errorContext.enrich(err)
	}
	good := false
	defer func() {
		if !good {
			reply.Close()
		}
	}()
	request, err := callNative[Request](build.Request, lm_read_request)
	if err != nil {
		return nil, err
	}
	frames, err := NewSSEReader(reply, c.sse)
	if err != nil {
		return nil, err
	}
	raw, err := NewAnthropicStream(frames, AnthropicStreamOptions{Model: request.Model})
	if err != nil {
		return nil, err
	}
	decode := raw.decode
	raw.decode = func(frame SSEEvent) ([]StreamEvent, error) {
		events, err := decode(frame)
		if local, ok := err.(*ValidationError); ok {
			pairs := make([]any, len(reply.Headers))
			for i, h := range reply.Headers {
				pairs[i] = []any{h.Name, h.Value}
			}
			clock := c.options.Clock
			if clock == nil {
				clock = ClockFunc(time.Now)
			}
			metadata := ChatClientStreamDecodeFault(c.provider, reply.Status, pairs, local.Message, nativeClockSource{clock}, canonicalRateLimitHeaders)
			if metadata.Failure != nil {
				return nil, coreNativeFailure(metadata.Failure)
			}
			native, buildErr := errorFromMetadata(ErrorKind(metadata.Value["class"].(string)), metadata.Value)
			if buildErr != nil {
				return nil, buildErr
			}
			return nil, native
		}
		return events, err
	}
	headers := &nativeChatHTTPEvents{source: raw.nativeSSEStream, headers: reply.Headers, clock: c.options.Clock}
	returned, err := NewReturnedStopStream(headers, ReturnedStopOptions{StopInText: build.ReplyOptions["stop_in_text"].(string), Stop: request.Config.Stop})
	if err != nil {
		return nil, err
	}
	records, err := nativeChatScopeRecords(build.Wire.Payload.Scope)
	if err != nil {
		return nil, err
	}
	coalesced, err := NewCoalescedStream(returned, StreamCoalescerOptions{Model: &request.Model, Adaptations: records})
	if err != nil {
		return nil, err
	}
	var source StreamEventSource = coalesced
	if build.ClientStop {
		cut, err := NewClientStopStream(coalesced, request.Config.Stop)
		if err != nil {
			return nil, err
		}
		source = cut
	}
	good = true
	return &OpenAIChatClientStream{source: source, raw: reply, operation: op, errorContext: errorContext}, nil
}

// AnthropicClientStream yields coalesced canonical events from one Messages
// stream. One reader at a time; Close never drains and is idempotent.
type AnthropicClientStream struct{ inner *OpenAIChatClientStream }

func (s *AnthropicClientStream) String() string   { return "AnthropicClientStream(<runtime events>)" }
func (s *AnthropicClientStream) GoString() string { return s.String() }
func (s *AnthropicClientStream) Recv(ctx context.Context) (StreamEvent, error) {
	return s.inner.Recv(ctx)
}
func (s *AnthropicClientStream) Close() error           { return s.inner.Close() }
func (s *AnthropicClientStream) CleanupErrors() []error { return s.inner.CleanupErrors() }

// GeminiRequestBuild is a finished GenerateContent request; inspection redacts it.
type GeminiRequestBuild struct {
	Request            TransportRequest
	Adaptations        []*Adaptation
	Source, SourceKind string
}

func (v GeminiRequestBuild) String() string   { return "GeminiRequestBuild(<redacted>)" }
func (v GeminiRequestBuild) GoString() string { return v.String() }

// GeminiRequestOptions supplies endpoint/host evidence and credential sources.
type GeminiRequestOptions struct {
	Adaptations  string
	Stream       bool
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	MediaReader  MediaFileReader
	Clock        Clock
}

// BuildGeminiRequest composes the GenerateContent body, model path endpoint,
// host rewrites and request authentication. It performs no HTTP IO.
func BuildGeminiRequest(provider string, request Request, options GeminiRequestOptions) (GeminiRequestBuild, error) {
	var out GeminiRequestBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream, "base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicGeminiTransportRequest(provider, canonical, settings, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, media, nativeClockSource{clock}, tables, canonicalEffortBudgets, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, provider)
	}
	mapped := checked.Value
	if mapped.CredentialHint != "" {
		scope := mapped.Payload.Scope
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: &mapped.CredentialHint})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	records, err := nativeChatScopeRecords(mapped.Payload.Scope)
	if err != nil {
		return out, err
	}
	headers := map[string]string{}
	for k, v := range mapped.Headers {
		parsed := lmJSONString(v)
		if parsed.Failure != nil {
			return out, coreNativeFailure(parsed.Failure)
		}
		headers[k] = parsed.Value
	}
	out.Request = TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: []byte(mapped.Body)}
	out.Adaptations, out.Source, out.SourceKind = records, mapped.Source, mapped.SourceKind
	return out, nil
}

// PlanGeminiRequest evaluates mapping policy only; no host, credential, media or HTTP effect.
func PlanGeminiRequest(provider string, request Request, options GeminiRequestOptions) ([]*Adaptation, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream}
	if err := strictJSON([]any{provider, settings}); err != nil {
		return nil, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicGeminiRequestPlan(provider, canonical, settings, tables, canonicalEffortBudgets, media)
	build, err := nativeChatPayloadBuild(checked, media.failure)
	if err != nil {
		return nil, err
	}
	return build.Adaptations, nil
}

// GeminiLMOptions configures a GenerateContent client. Provider defaults to
// "gemini"; a nil Transport selects an owned net/http transport, while an
// injected transport is borrowed and never closed. A nil Request.Env snapshots
// the process environment once at construction.
type GeminiLMOptions struct {
	Provider  string
	Request   GeminiRequestOptions
	Transport HTTPTransport
	HTTP      HTTPTransportOptions
	SSE       SSEOptions
}

// GeminiLM executes complete and streaming GenerateContent requests over the
// compiled request builder, reply reader and stream decoder. Close is terminal.
type GeminiLM struct {
	origin    map[string]any
	mu        sync.Mutex
	provider  string
	options   GeminiRequestOptions
	sse       SSEOptions
	transport HTTPTransport
	owned     io.Closer
	closed    bool
	active    map[*nativeChatOperation]struct{}
}

func NewGeminiLM(options GeminiLMOptions) (*GeminiLM, error) {
	request := options.Request
	parser, parseErr := NewSSEParser(options.SSE)
	if parseErr != nil {
		return nil, parseErr
	}
	options.SSE = SSEOptions{MaxLineBytes: parser.state.MaxLine, MaxEventBytes: parser.state.MaxEvent}
	if err := strictJSON(options.Provider); err != nil {
		return nil, err
	}
	config := PublicGeminiClientConfig(options.Provider, tables)
	if config.Failure != nil {
		return nil, nativeChatRequestFailure(config.Failure, options.Provider)
	}
	clone := func(input map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range input {
			out[k] = v
		}
		return out
	}
	request.HostSettings = clone(request.HostSettings)
	if request.Env == nil {
		request.Env = map[string]string{}
		for _, entry := range os.Environ() {
			name, value, ok := strings.Cut(entry, "=")
			if ok {
				request.Env[name] = value
			}
		}
	} else {
		request.Env = clone(request.Env)
	}
	configured := map[string]any{}
	for k, v := range request.Configured {
		configured[k] = v
	}
	request.Configured = configured
	client := &GeminiLM{provider: config.Value["provider"].(string), options: request, sse: options.SSE, transport: options.Transport, active: map[*nativeChatOperation]struct{}{}}
	if client.transport == nil {
		native, err := NewNetHTTPTransport(options.HTTP)
		if err != nil {
			return nil, err
		}
		client.transport = native
		client.owned = native
	}
	return client, nil
}
func (c *GeminiLM) String() string                 { return "GeminiLM(<configuration redacted>)" }
func (c *GeminiLM) GoString() string               { return c.String() }
func (c *GeminiLM) forget(op *nativeChatOperation) { c.mu.Lock(); delete(c.active, op); c.mu.Unlock() }
func (c *GeminiLM) begin(ctx context.Context) (*nativeChatOperation, error) {
	if ctx == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "Gemini client requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "Gemini client is closed"}
	}
	owned, cancel := context.WithCancel(ctx)
	op := &nativeChatOperation{client: c, context: owned, cancel: cancel}
	c.active[op] = struct{}{}
	return op, nil
}
func (c *GeminiLM) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	operations := make([]*nativeChatOperation, 0, len(c.active))
	for op := range c.active {
		operations = append(operations, op)
	}
	c.mu.Unlock()
	for _, op := range operations {
		op.release()
	}
	if c.owned != nil {
		return c.owned.Close()
	}
	return nil
}

// Plan returns what a complete call would adapt, with no host, credential,
// media-path or HTTP effect, and the full record under every policy.
func (c *GeminiLM) Plan(request Request) ([]*Adaptation, error) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "Gemini client is closed"}
	}
	return PlanGeminiRequest(c.provider, request, c.options)
}
func (c *GeminiLM) prepare(ctx context.Context, request Request, stream bool) (out ChatClientBuild, err error) {
	options := c.options
	credential := newRequestCredential(ctx, options.Credential)
	if credential != nil {
		options.Credential = credential
	}
	defer func() { err = credential.reported(err) }()
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hosts := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"adaptations": options.Adaptations, "stream": stream, "base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	for k := range options.Configured {
		names = append(names, k)
	}
	if err := strictJSON([]any{c.provider, env, hosts, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicGeminiClientPrepare(c.provider, canonical, settings, env, hosts, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{options.Configured}, profile, media, nativeClockSource{clock}, tables, canonicalEffortBudgets, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, c.provider)
	}
	out = checked.Value
	scope := out.Wire.Payload.Scope
	if scope.ErrorKind != "" {
		if out.Wire.CredentialHint != "" {
			failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: &out.Wire.CredentialHint})
			if err != nil {
				return out, err
			}
			return out, failure
		}
		_, err := nativeChatScopeRecords(scope)
		return out, err
	}
	return out, nil
}
func (c *GeminiLM) Complete(ctx context.Context, request Request) (*Response, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer op.release()
	build, err := c.prepare(op.context, request, false)
	if err != nil {
		return nil, err
	}
	if build.Stream {
		source, err := c.openStream(op, build)
		if err != nil {
			return nil, err
		}
		return MaterializeResponse(op.context, source, request)
	}
	errorContext := nativeHTTPErrorContext(build, c.options.Credential, c.options.Configured, c.origin, c.options.Clock)
	reply, err := nativeClientOpen(c.transport, op, build)
	if err != nil {
		return nil, err
	}
	defer reply.Close()
	body, err := reply.ReadAll()
	if err != nil {
		if canceled := op.context.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, nativeChatIOFailure(err)
	}
	pairs := make([]any, len(reply.Headers))
	for i, h := range reply.Headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	clock := c.options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	result := PublicGeminiClientReply(build, reply.Status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if result.Failure != nil {
		return nil, coreNativeFailure(result.Failure)
	}
	if len(result.Value.Error) > 0 {
		metadata := result.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, errorContext.enrich(failure)
	}
	return callNative[*Response](result.Value.Value, lm_read_response)
}

// Stream opens a GenerateContent stream. The returned stream owns the HTTP response
// until EOF, failure or Close; closing the client cancels it.
func (c *GeminiLM) Stream(ctx context.Context, request Request) (*GeminiClientStream, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	build, err := c.prepare(op.context, request, true)
	if err != nil {
		op.release()
		return nil, err
	}
	source, err := c.openStream(op, build)
	if err != nil {
		op.release()
		return nil, err
	}
	return &GeminiClientStream{inner: source}, nil
}
func (c *GeminiLM) openStream(op *nativeChatOperation, build ChatClientBuild) (*OpenAIChatClientStream, error) {
	errorContext := nativeHTTPErrorContext(build, c.options.Credential, c.options.Configured, c.origin, c.options.Clock)
	reply, err := nativeClientOpen(c.transport, op, build)
	if err != nil {
		return nil, err
	}
	failed := ChatClientHttpFailure(reply.Status)
	if failed.Failure != nil {
		reply.Close()
		return nil, coreNativeFailure(failed.Failure)
	}
	if failed.Value {
		defer reply.Close()
		body, err := reply.ReadAll()
		if err != nil {
			if canceled := op.context.Err(); canceled != nil {
				return nil, canceled
			}
			return nil, nativeChatIOFailure(err)
		}
		_, err = ParseHTTPJSONReply(c.provider, reply.Status, reply.Headers, body, HTTPJSONReplyOptions{Clock: c.options.Clock})
		return nil, errorContext.enrich(err)
	}
	good := false
	defer func() {
		if !good {
			reply.Close()
		}
	}()
	request, err := callNative[Request](build.Request, lm_read_request)
	if err != nil {
		return nil, err
	}
	frames, err := NewSSEReader(reply, c.sse)
	if err != nil {
		return nil, err
	}
	raw, err := NewGeminiStream(frames, GeminiStreamOptions{Provider: c.provider})
	if err != nil {
		return nil, err
	}
	decode := raw.decode
	raw.decode = func(frame SSEEvent) ([]StreamEvent, error) {
		events, err := decode(frame)
		if local, ok := err.(*ValidationError); ok {
			pairs := make([]any, len(reply.Headers))
			for i, h := range reply.Headers {
				pairs[i] = []any{h.Name, h.Value}
			}
			clock := c.options.Clock
			if clock == nil {
				clock = ClockFunc(time.Now)
			}
			metadata := ChatClientStreamDecodeFault(c.provider, reply.Status, pairs, local.Message, nativeClockSource{clock}, canonicalRateLimitHeaders)
			if metadata.Failure != nil {
				return nil, coreNativeFailure(metadata.Failure)
			}
			native, buildErr := errorFromMetadata(ErrorKind(metadata.Value["class"].(string)), metadata.Value)
			if buildErr != nil {
				return nil, buildErr
			}
			return nil, native
		}
		return events, err
	}
	headers := &nativeChatHTTPEvents{source: raw.nativeSSEStream, headers: reply.Headers, clock: c.options.Clock}
	records, err := nativeChatScopeRecords(build.Wire.Payload.Scope)
	if err != nil {
		return nil, err
	}
	coalesced, err := NewCoalescedStream(headers, StreamCoalescerOptions{Model: &request.Model, Adaptations: records})
	if err != nil {
		return nil, err
	}
	var source StreamEventSource = coalesced
	if build.ClientStop {
		cut, err := NewClientStopStream(coalesced, request.Config.Stop)
		if err != nil {
			return nil, err
		}
		source = cut
	}
	good = true
	return &OpenAIChatClientStream{source: source, raw: reply, operation: op, errorContext: errorContext}, nil
}

// GeminiClientStream yields coalesced canonical events from one GenerateContent
// stream. One reader at a time; Close never drains and is idempotent.
type GeminiClientStream struct{ inner *OpenAIChatClientStream }

func (s *GeminiClientStream) String() string                                { return "GeminiClientStream(<runtime events>)" }
func (s *GeminiClientStream) GoString() string                              { return s.String() }
func (s *GeminiClientStream) Recv(ctx context.Context) (StreamEvent, error) { return s.inner.Recv(ctx) }
func (s *GeminiClientStream) Close() error                                  { return s.inner.Close() }
func (s *GeminiClientStream) CleanupErrors() []error                        { return s.inner.CleanupErrors() }

// ResponsesRequestBuild is a finished Responses request; inspection redacts it.
type ResponsesRequestBuild struct {
	Request            TransportRequest
	Adaptations        []*Adaptation
	Source, SourceKind string
}

func (v ResponsesRequestBuild) String() string   { return "ResponsesRequestBuild(<redacted>)" }
func (v ResponsesRequestBuild) GoString() string { return v.String() }

// ResponsesRequestOptions supplies explicit compatibility (a preset name or a
// partial policy object), endpoint/host evidence, credential sources and, for
// the Codex door, the ChatGPT account id (derived from the token when empty).
type ResponsesRequestOptions struct {
	Compat       any
	AccountID    string
	Adaptations  string
	Stream       bool
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	MediaReader  MediaFileReader
	Clock        Clock
}

// BuildResponsesRequest composes the Responses body, endpoint, static and
// account headers, host rewrites and request authentication. No HTTP IO.
func BuildResponsesRequest(provider string, request Request, options ResponsesRequestOptions) (ResponsesRequestBuild, error) {
	var out ResponsesRequestBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream, "base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, options.Compat, options.AccountID, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicResponsesTransportRequest(provider, canonical, settings, options.Compat, options.AccountID, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, media, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, provider)
	}
	mapped := checked.Value
	if mapped.CredentialHint != "" {
		scope := mapped.Payload.Scope
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: &mapped.CredentialHint})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	records, err := nativeChatScopeRecords(mapped.Payload.Scope)
	if err != nil {
		return out, err
	}
	headers := map[string]string{}
	for k, v := range mapped.Headers {
		parsed := lmJSONString(v)
		if parsed.Failure != nil {
			return out, coreNativeFailure(parsed.Failure)
		}
		headers[k] = parsed.Value
	}
	out.Request = TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: []byte(mapped.Body)}
	out.Adaptations, out.Source, out.SourceKind = records, mapped.Source, mapped.SourceKind
	return out, nil
}

// PlanResponsesRequest evaluates mapping policy only; no host, credential, media or HTTP effect.
func PlanResponsesRequest(provider string, request Request, options ResponsesRequestOptions) ([]*Adaptation, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream, "base_url": options.BaseURL}
	if err := strictJSON([]any{provider, settings, options.Compat}); err != nil {
		return nil, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicResponsesRequestPlan(provider, canonical, settings, options.Compat, tables, media)
	if checked.Failure != nil && SchemaErrorInfoLmApi(checked.Failure.Type).Failure == nil {
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	build, err := nativeChatPayloadBuild(checked, media.failure)
	if err != nil {
		return nil, err
	}
	return build.Adaptations, nil
}

// ResponsesLMOptions configures a OpenAI Responses client. Provider defaults to
// "openai"; a nil Transport selects an owned net/http transport, while an
// injected transport is borrowed and never closed. A nil Request.Env snapshots
// the process environment once at construction.
// LiveCloseTimeout, when supplied, bounds automatic Realtime socket cleanup;
// the operation's cancellation/deadline still wins. No close timeout is added
// when nil. A custom socket must implement LiveSocketContextCloser to opt in.
type ResponsesLMOptions struct {
	LiveCloseTimeout *time.Duration
	LiveDial         func(context.Context, string, map[string]string) (LiveSocket, error)
	Provider         string
	Request          ResponsesRequestOptions
	Transport        HTTPTransport
	HTTP             HTTPTransportOptions
	SSE              SSEOptions
}

// ResponsesLM executes complete and streaming Responses requests over the
// compiled request builder, reply reader and stream decoder. Close is terminal.
type ResponsesLM struct {
	liveCloseTimeout *time.Duration
	origin           map[string]any
	liveDial         func(context.Context, string, map[string]string) (LiveSocket, error)
	mu               sync.Mutex
	provider         string
	options          ResponsesRequestOptions
	sse              SSEOptions
	transport        HTTPTransport
	owned            io.Closer
	closed           bool
	active           map[*nativeChatOperation]struct{}
}

func nativeRealtimeCloseTimeout(value *time.Duration) (*time.Duration, error) {
	var raw any
	if value != nil {
		raw = value.Seconds()
	}
	checked := PublicRealtimeCloseTimeout(raw)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	if value == nil {
		return nil, nil
	}
	copy := *value
	return &copy, nil
}
func NewResponsesLM(options ResponsesLMOptions) (*ResponsesLM, error) {
	timeout, timeoutErr := nativeRealtimeCloseTimeout(options.LiveCloseTimeout)
	if timeoutErr != nil {
		return nil, timeoutErr
	}
	request := options.Request
	parser, parseErr := NewSSEParser(options.SSE)
	if parseErr != nil {
		return nil, parseErr
	}
	options.SSE = SSEOptions{MaxLineBytes: parser.state.MaxLine, MaxEventBytes: parser.state.MaxEvent}
	if err := strictJSON([]any{options.Provider, request.Compat, request.AccountID}); err != nil {
		return nil, err
	}
	config := PublicResponsesClientConfig(options.Provider, request.Compat, tables)
	if config.Failure != nil {
		if SchemaErrorInfoLmApi(config.Failure.Type).Failure != nil {
			return nil, coreNativeFailure(config.Failure)
		}
		return nil, nativeChatRequestFailure(config.Failure, options.Provider)
	}
	clone := func(input map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range input {
			out[k] = v
		}
		return out
	}
	request.HostSettings = clone(request.HostSettings)
	if request.Env == nil {
		request.Env = map[string]string{}
		for _, entry := range os.Environ() {
			name, value, ok := strings.Cut(entry, "=")
			if ok {
				request.Env[name] = value
			}
		}
	} else {
		request.Env = clone(request.Env)
	}
	configured := map[string]any{}
	for k, v := range request.Configured {
		configured[k] = v
	}
	request.Configured = configured
	client := &ResponsesLM{liveCloseTimeout: timeout, liveDial: options.LiveDial, provider: config.Value["provider"].(string), options: request, sse: options.SSE, transport: options.Transport, active: map[*nativeChatOperation]struct{}{}}
	if client.transport == nil {
		native, err := NewNetHTTPTransport(options.HTTP)
		if err != nil {
			return nil, err
		}
		client.transport = native
		client.owned = native
	}
	return client, nil
}
func (c *ResponsesLM) String() string   { return "ResponsesLM(<configuration redacted>)" }
func (c *ResponsesLM) GoString() string { return c.String() }
func (c *ResponsesLM) forget(op *nativeChatOperation) {
	c.mu.Lock()
	delete(c.active, op)
	c.mu.Unlock()
}
func (c *ResponsesLM) begin(ctx context.Context) (*nativeChatOperation, error) {
	if ctx == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "Responses client requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "Responses client is closed"}
	}
	owned, cancel := context.WithCancel(ctx)
	op := &nativeChatOperation{client: c, context: owned, cancel: cancel}
	c.active[op] = struct{}{}
	return op, nil
}
func (c *ResponsesLM) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	operations := make([]*nativeChatOperation, 0, len(c.active))
	for op := range c.active {
		operations = append(operations, op)
	}
	c.mu.Unlock()
	for _, op := range operations {
		op.release()
	}
	if c.owned != nil {
		return c.owned.Close()
	}
	return nil
}

// Plan returns what a complete call would adapt, with no host, credential,
// media-path or HTTP effect, and the full record under every policy.
func (c *ResponsesLM) Plan(request Request) ([]*Adaptation, error) {
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "Responses client is closed"}
	}
	return PlanResponsesRequest(c.provider, request, c.options)
}
func (c *ResponsesLM) prepare(ctx context.Context, request Request, stream bool) (out ChatClientBuild, err error) {
	options := c.options
	credential := newRequestCredential(ctx, options.Credential)
	if credential != nil {
		options.Credential = credential
	}
	defer func() { err = credential.reported(err) }()
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hosts := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"adaptations": options.Adaptations, "stream": stream, "base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	for k := range options.Configured {
		names = append(names, k)
	}
	if err := strictJSON([]any{c.provider, options.Compat, options.AccountID, env, hosts, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicResponsesClientPrepare(c.provider, canonical, settings, options.Compat, options.AccountID, env, hosts, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{options.Configured}, profile, media, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		if SchemaErrorInfoLmApi(checked.Failure.Type).Failure != nil {
			return out, coreNativeFailure(checked.Failure)
		}
		return out, nativeChatRequestFailure(checked.Failure, c.provider)
	}
	out = checked.Value
	scope := out.Wire.Payload.Scope
	if scope.ErrorKind != "" {
		if out.Wire.CredentialHint != "" {
			failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: &out.Wire.CredentialHint})
			if err != nil {
				return out, err
			}
			return out, failure
		}
		_, err := nativeChatScopeRecords(scope)
		return out, err
	}
	return out, nil
}
func (c *ResponsesLM) Complete(ctx context.Context, request Request) (*Response, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer op.release()
	canonical, live, err := c.liveRequest(request)
	if err != nil {
		return nil, err
	}
	if live {
		// Completion assembly must use the prepared request, even if a host callback
		// subsequently changes the caller's opaque children.
		encoded := lmJSONEncodeCompact(canonical)
		if encoded.Failure != nil {
			return nil, coreNativeFailure(encoded.Failure)
		}
		snapshot := lmJSONParse(encoded.Value)
		if snapshot.Failure != nil {
			return nil, coreNativeFailure(snapshot.Failure)
		}
		request, err = callNative[Request](snapshot.Value, lm_read_request)
		if err != nil {
			return nil, err
		}
		source, err := c.openRealtime(op, canonical)
		if err != nil {
			return nil, err
		}
		return MaterializeResponse(op.context, source, request)
	}
	build, err := c.prepare(op.context, request, false)
	if err != nil {
		return nil, err
	}
	if build.Stream {
		canonical, live, err := c.liveRequest(request)
		if err != nil {
			return nil, err
		}
		var source *OpenAIChatClientStream
		if live {
			source, err = c.openRealtime(op, canonical)
		} else {
			source, err = c.openStream(op, build)
		}
		if err != nil {
			return nil, err
		}
		return MaterializeResponse(op.context, source, request)
	}
	errorContext := nativeHTTPErrorContext(build, c.options.Credential, c.options.Configured, c.origin, c.options.Clock)
	reply, err := nativeClientOpen(c.transport, op, build)
	if err != nil {
		return nil, err
	}
	defer reply.Close()
	body, err := reply.ReadAll()
	if err != nil {
		if canceled := op.context.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, nativeChatIOFailure(err)
	}
	pairs := make([]any, len(reply.Headers))
	for i, h := range reply.Headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	clock := c.options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	result := PublicResponsesClientReply(build, reply.Status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if result.Failure != nil {
		return nil, coreNativeFailure(result.Failure)
	}
	if len(result.Value.Error) > 0 {
		metadata := result.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, errorContext.enrich(failure)
	}
	return callNative[*Response](result.Value.Value, lm_read_response)
}

// Stream opens a Responses stream. The returned stream owns the HTTP response
// until EOF, failure or Close; closing the client cancels it.
func (c *ResponsesLM) Stream(ctx context.Context, request Request) (*ResponsesClientStream, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	canonical, live, err := c.liveRequest(request)
	if err != nil {
		op.release()
		return nil, err
	}
	if live {
		source, err := c.openRealtime(op, canonical)
		if err != nil {
			op.release()
			return nil, err
		}
		return &ResponsesClientStream{inner: source}, nil
	}
	build, err := c.prepare(op.context, request, true)
	if err != nil {
		op.release()
		return nil, err
	}
	source, err := c.openStream(op, build)
	if err != nil {
		op.release()
		return nil, err
	}
	return &ResponsesClientStream{inner: source}, nil
}
func (c *ResponsesLM) openStream(op *nativeChatOperation, build ChatClientBuild) (*OpenAIChatClientStream, error) {
	errorContext := nativeHTTPErrorContext(build, c.options.Credential, c.options.Configured, c.origin, c.options.Clock)
	reply, err := nativeClientOpen(c.transport, op, build)
	if err != nil {
		return nil, err
	}
	failed := ChatClientHttpFailure(reply.Status)
	if failed.Failure != nil {
		reply.Close()
		return nil, coreNativeFailure(failed.Failure)
	}
	if failed.Value {
		defer reply.Close()
		body, err := reply.ReadAll()
		if err != nil {
			if canceled := op.context.Err(); canceled != nil {
				return nil, canceled
			}
			return nil, nativeChatIOFailure(err)
		}
		_, err = ParseHTTPJSONReply(c.provider, reply.Status, reply.Headers, body, HTTPJSONReplyOptions{Clock: c.options.Clock})
		return nil, errorContext.enrich(err)
	}
	good := false
	defer func() {
		if !good {
			reply.Close()
		}
	}()
	request, err := callNative[Request](build.Request, lm_read_request)
	if err != nil {
		return nil, err
	}
	frames, err := NewSSEReader(reply, c.sse)
	if err != nil {
		return nil, err
	}
	raw, err := NewOpenAIResponsesStream(frames, OpenAIResponsesStreamOptions{Model: request.Model})
	if err != nil {
		return nil, err
	}
	decode := raw.decode
	raw.decode = func(frame SSEEvent) ([]StreamEvent, error) {
		events, err := decode(frame)
		if local, ok := err.(*ValidationError); ok {
			pairs := make([]any, len(reply.Headers))
			for i, h := range reply.Headers {
				pairs[i] = []any{h.Name, h.Value}
			}
			clock := c.options.Clock
			if clock == nil {
				clock = ClockFunc(time.Now)
			}
			metadata := ChatClientStreamDecodeFault(c.provider, reply.Status, pairs, local.Message, nativeClockSource{clock}, canonicalRateLimitHeaders)
			if metadata.Failure != nil {
				return nil, coreNativeFailure(metadata.Failure)
			}
			native, buildErr := errorFromMetadata(ErrorKind(metadata.Value["class"].(string)), metadata.Value)
			if buildErr != nil {
				return nil, buildErr
			}
			return nil, native
		}
		return events, err
	}
	headers := &nativeChatHTTPEvents{source: raw.nativeSSEStream, headers: reply.Headers, clock: c.options.Clock}
	records, err := nativeChatScopeRecords(build.Wire.Payload.Scope)
	if err != nil {
		return nil, err
	}
	coalesced, err := NewCoalescedStream(headers, StreamCoalescerOptions{Model: &request.Model, Adaptations: records})
	if err != nil {
		return nil, err
	}
	var source StreamEventSource = coalesced
	if build.ClientStop {
		cut, err := NewClientStopStream(coalesced, request.Config.Stop)
		if err != nil {
			return nil, err
		}
		source = cut
	}
	good = true
	return &OpenAIChatClientStream{source: source, raw: reply, operation: op, errorContext: errorContext}, nil
}

// ResponsesClientStream yields coalesced canonical events from one Responses
// stream. One reader at a time; Close never drains and is idempotent.
type ResponsesClientStream struct{ inner *OpenAIChatClientStream }

func (s *ResponsesClientStream) String() string   { return "ResponsesClientStream(<runtime events>)" }
func (s *ResponsesClientStream) GoString() string { return s.String() }
func (s *ResponsesClientStream) Recv(ctx context.Context) (StreamEvent, error) {
	return s.inner.Recv(ctx)
}
func (s *ResponsesClientStream) Close() error           { return s.inner.Close() }
func (s *ResponsesClientStream) CleanupErrors() []error { return s.inner.CleanupErrors() }

// Native lifetime and frame IO only; transport selection and all event policy
// are supplied by checked realtime_completion.lmir.
// Claim release before entering a native callback. Reentrant/in-flight closes
// return without waiting; snapshots include later native release evidence.
type nativeRealtimeLease struct {
	socket                                     LiveSocket
	context                                    context.Context
	timeout                                    *time.Duration
	mu                                         sync.Mutex
	closed                                     bool
	failure                                    error
	operationCancellation, closeBudgetDeadline bool
	stop                                       func() bool
}

func nativeSameError(a, b error) bool {
	return a != nil && b != nil && reflect.ValueOf(a).Comparable() && reflect.ValueOf(b).Comparable() && a == b
}
func nativeLiveCancellation(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}
func (s *nativeRealtimeLease) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	parent := s.context
	if parent == nil {
		parent = context.Background()
	}
	ctx := parent
	ownDeadline := false
	if s.timeout != nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(parent, *s.timeout)
		defer cancel()
		child, hasChild := ctx.Deadline()
		outer, hasOuter := parent.Deadline()
		ownDeadline = hasChild && (!hasOuter || child.Before(outer))
	}
	var failure error
	if closer, ok := s.socket.(LiveSocketContextCloser); ok {
		failure = closer.CloseContext(ctx)
	} else {
		failure = s.socket.Close()
	}
	canceled := nativeSameError(failure, nativeLiveCancellation(parent))
	s.mu.Lock()
	s.failure = failure
	s.operationCancellation = canceled
	s.closeBudgetDeadline = ownDeadline && nativeSameError(failure, context.DeadlineExceeded)
	s.mu.Unlock()
	return nil
}
func (s *nativeRealtimeLease) CleanupErrors() []error {
	s.mu.Lock()
	failure, canceled, budgetDeadline := s.failure, s.operationCancellation, s.closeBudgetDeadline
	s.mu.Unlock()
	var physical error
	if source, ok := s.socket.(interface{ nativeCloseFailure() error }); ok {
		physical = source.nativeCloseFailure()
	}
	plan := PublicRealtimeCloseEvidence(failure != nil, canceled, physical != nil, nativeSameError(failure, physical), budgetDeadline)
	evidence := []error{}
	if plan.KeepClose {
		evidence = append(evidence, failure)
	}
	if plan.KeepTransport {
		evidence = append(evidence, physical)
	}
	return evidence
}
func (s *nativeRealtimeLease) CleanupError() error {
	failures := s.CleanupErrors()
	if len(failures) > 0 {
		return failures[0]
	}
	return nil
}
func (c *ResponsesLM) liveRequest(request Request) (map[string]any, bool, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, false, err
	}
	decision := PublicResponsesClientLive(c.provider, canonical, tables)
	if decision.Failure != nil {
		return nil, false, coreNativeFailure(decision.Failure)
	}
	return canonical, decision.Value, nil
}
func (c *ResponsesLM) openRealtime(op *nativeChatOperation, canonical map[string]any) (stream *OpenAIChatClientStream, err error) {
	captured := PublicRealtimeCaptureRequest(canonical)
	if captured.Failure != nil {
		return nil, coreNativeFailure(captured.Failure)
	}
	canonical = captured.Value
	policy := PublicRealtimePolicy(c.provider, canonical, c.options.Adaptations, false, tables)
	if policy.Failure != nil {
		return nil, coreNativeFailure(policy.Failure)
	}
	_, err = nativeChatScopeRecords(policy.Value.Scope)
	if err != nil {
		return nil, err
	}
	canonical = policy.Value.Payload
	visible := AdaptationScopeOutput(policy.Value.Scope)
	if visible.Failure != nil {
		return nil, coreNativeFailure(visible.Failure)
	}
	cut := PublicRealtimeClientStop(canonical)
	if cut.Failure != nil {
		return nil, coreNativeFailure(cut.Failure)
	}
	checked := PublicRealtimeRequest(c.provider, canonical)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	request := checked.Value
	model := request["model"].(string)
	options := c.options
	roots := PublicRealtimeOptions(c.provider, map[string]any{"base_url": options.BaseURL}, options.Compat, tables)
	if roots.Failure != nil {
		return nil, coreNativeFailure(roots.Failure)
	}
	options.BaseURL = roots.Value["base_url"].(string)
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	preflight := PublicRealtimePreflight(c.provider, policy.Value, tables, media)
	if media.failure != nil {
		return nil, media.failure
	}
	if preflight.Failure != nil {
		return nil, coreNativeFailure(preflight.Failure)
	}
	if _, err = nativeChatScopeRecords(preflight.Value.Scope); err != nil {
		return nil, err
	}
	outputRaw, err := nativeWireBuildValue(PublicRealtimeOutputAudio(c.provider, request))
	if err != nil {
		return nil, err
	}
	outputMedia := lmJSONString(outputRaw)
	if outputMedia.Failure != nil {
		return nil, coreNativeFailure(outputMedia.Failure)
	}
	initial := PublicRealtimeInit(model, visible.Value, outputMedia.Value)
	if initial.Failure != nil {
		return nil, coreNativeFailure(initial.Failure)
	}
	if canceled := op.context.Err(); canceled != nil {
		return nil, canceled
	}
	setup := PublicRealtimeSetup(c.provider, request, tables, canonicalEffortBudgets, media)
	if media.failure != nil {
		return nil, media.failure
	}
	if setup.Failure != nil {
		return nil, coreNativeFailure(setup.Failure)
	}
	setupFrames := PublicRealtimeEncodeFrames(setup.Value)
	if setupFrames.Failure != nil {
		return nil, coreNativeFailure(setupFrames.Failure)
	}
	messages := PublicRealtimeMessages(c.provider, request, tables, media)
	if media.failure != nil {
		return nil, media.failure
	}
	if messages.Failure != nil {
		return nil, coreNativeFailure(messages.Failure)
	}
	wire := messages.Value
	if wire.ErrorKind != "" {
		feature, provider := wire.Feature, wire.Provider
		failure, failureErr := NewError(ErrorKind(wire.ErrorKind), wire.ErrorMessage, ErrorOptions{Provider: &provider, Feature: &feature})
		if failureErr != nil {
			return nil, failureErr
		}
		return nil, failure
	}
	frames := lmJSONArray(wire.Value)
	if frames.Failure != nil {
		return nil, coreNativeFailure(frames.Failure)
	}
	messageFrames := PublicRealtimeEncodeFrames(frames.Value)
	if messageFrames.Failure != nil {
		return nil, coreNativeFailure(messageFrames.Failure)
	}
	if canceled := op.context.Err(); canceled != nil {
		return nil, canceled
	}
	credential := newRequestCredential(op.context, options.Credential)
	if credential != nil {
		options.Credential = credential
	}
	defer func() { err = credential.reported(err) }()
	connection, err := buildLiveConnection(c.provider, model, ModelsRequestOptions{BaseURL: options.BaseURL, HostSettings: options.HostSettings, HostProfile: options.HostProfile, Credential: options.Credential, Configured: options.Configured, Env: options.Env, AccountID: options.AccountID, Clock: options.Clock, origin: c.origin}, true)
	if err != nil {
		return nil, err
	}
	defer func() { err = connection.errorContext.enrich(err) }()
	headerInput := map[string]any{}
	for name, value := range connection.Headers {
		headerInput[name] = value
	}
	composed := PublicRealtimeHeaders(request, headerInput)
	if composed.Failure != nil {
		return nil, coreNativeFailure(composed.Failure)
	}
	headers := map[string]string{}
	for name, value := range composed.Value {
		parsed := lmJSONString(value)
		if parsed.Failure != nil {
			return nil, coreNativeFailure(parsed.Failure)
		}
		headers[name] = parsed.Value
	}
	dial := c.liveDial
	if dial == nil {
		dial = func(ctx context.Context, url string, headers map[string]string) (LiveSocket, error) {
			return dialProviderWebSocket(ctx, url, headers, c.options.Clock, connection.Provider)
		}
	}
	socket, err := dial(op.context, connection.URL, headers)
	if err != nil {
		if canceled := op.context.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, nativeChatIOFailure(err)
	}
	lease := &nativeRealtimeLease{socket: socket, context: op.context, timeout: c.liveCloseTimeout}
	stop := context.AfterFunc(op.context, func() { lease.Close() })
	lease.stop = stop
	ready := false
	defer func() {
		if !ready {
			stop()
			lease.Close()
		}
	}()
	_, bounded := socket.(LiveSocketContextCloser)
	capability := PublicLiveCloseSupport(c.liveCloseTimeout != nil, bounded)
	if capability.Failure != nil {
		return nil, coreNativeFailure(capability.Failure)
	}
	write := func(frames []string) error {
		for _, frame := range frames {
			if err := socket.WriteText(op.context, []byte(frame)); err != nil {
				return err
			}
		}
		return nil
	}
	if err = write(setupFrames.Value); err != nil {
		if canceled := op.context.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, nativeChatIOFailure(err)
	}
	if err = write(messageFrames.Value); err != nil {
		if canceled := op.context.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, nativeChatIOFailure(err)
	}
	source := &nativeRealtimeEvents{context: op.context, provider: c.provider, lease: lease, closeLease: cut.Value}
	if err = source.adopt(initial.Value); err != nil {
		return nil, err
	}
	var events StreamEventSource = source
	if cut.Value {
		request, err := callNative[Request](canonical, lm_read_request)
		if err != nil {
			return nil, err
		}
		events, err = NewClientStopStream(source, request.Config.Stop)
		if err != nil {
			return nil, err
		}
	}
	ready = true
	return &OpenAIChatClientStream{source: events, raw: lease, operation: op, errorContext: connection.errorContext}, nil
}

type nativeRealtimeEvents struct {
	closeLease bool
	context    context.Context
	provider   string
	lease      *nativeRealtimeLease
	state      RealtimeDecodeState
	pending    []StreamEvent
}

func (s *nativeRealtimeEvents) adopt(step RealtimeDecodeStep) error {
	if step.Step.Conflict {
		number := json.Number(step.Step.PartIndex.String())
		failure, err := NewError(ErrorKind(step.Step.ErrorKind), step.Step.ErrorMessage, ErrorOptions{StreamAssembly: &StreamAssemblyInfo{PartIndex: &number}})
		if err != nil {
			return err
		}
		return failure
	}
	events := make([]StreamEvent, 0, len(step.Step.Events))
	for _, raw := range step.Step.Events {
		event, err := callNative[StreamEvent](raw, lm_read_stream_event)
		if err != nil {
			return err
		}
		events = append(events, event)
	}
	s.state = step.State
	s.pending = events
	return nil
}
func (s *nativeRealtimeEvents) Recv(ctx context.Context) (StreamEvent, error) {
	for len(s.pending) == 0 {
		if s.state.Finished {
			return StreamEvent{}, io.EOF
		}
		raw, err := s.lease.socket.ReadMessage(ctx)
		if err != nil {
			if canceled := s.context.Err(); canceled != nil {
				return StreamEvent{}, canceled
			}
			if canceled := ctx.Err(); canceled != nil {
				return StreamEvent{}, canceled
			}
			return StreamEvent{}, err
		}
		checked := PublicRealtimePush(s.state, string(raw), s.provider, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
		if checked.Failure != nil {
			return StreamEvent{}, coreNativeFailure(checked.Failure)
		}
		if err = s.adopt(checked.Value); err != nil {
			return StreamEvent{}, err
		}
	}
	event := s.pending[0]
	s.pending[0] = StreamEvent{}
	s.pending = s.pending[1:]
	return event, nil
}
func (s *nativeRealtimeEvents) Close() error {
	if s.lease.stop != nil {
		s.lease.stop()
	}
	if s.closeLease {
		return s.lease.Close()
	}
	return nil
}

// ModelsRequestOptions supplies endpoint/host evidence, credential sources and,
// for the Codex door, the ChatGPT account id (derived from the token when empty).
type ModelsRequestOptions struct {
	origin       map[string]any
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	AccountID    string
	Clock        Clock
}

// BuildModelsRequest composes one door's authenticated catalog GET request,
// including host rewrites and SigV4 where the door signs. It performs no HTTP IO.
func BuildModelsRequest(provider string, options ModelsRequestOptions) (TransportRequest, error) {
	var out TransportRequest
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, options.AccountID, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicModelsRequest(provider, settings, options.AccountID, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases)
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, provider)
	}
	mapped := checked.Value
	scope := mapped.Payload.Scope
	if scope.ErrorKind != "" {
		var hint *string
		if mapped.CredentialHint != "" {
			hint = &mapped.CredentialHint
		}
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: hint})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	headers := map[string]string{}
	for k, v := range mapped.Headers {
		parsed := lmJSONString(v)
		if parsed.Failure != nil {
			return out, coreNativeFailure(parsed.Failure)
		}
		headers[k] = parsed.Value
	}
	return TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers}, nil
}

// ParseModelsResponse reads one door's catalog reply into ModelInfo values;
// each wire entry is kept verbatim in origin.provider_data (MAP-23 fine-tunes).
func ParseModelsResponse(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) ([]*ModelInfo, error) {
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	if err := strictJSON([]any{provider, pairs}); err != nil {
		return nil, err
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicModelsResponse(provider, status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, tables, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		if SchemaErrorInfoLmApi(checked.Failure.Type).Failure != nil {
			return nil, coreNativeFailure(checked.Failure)
		}
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	if len(checked.Value.Error) > 0 {
		metadata := checked.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	rows := lmJSONArray(checked.Value.Value)
	if rows.Failure != nil {
		return nil, coreNativeFailure(rows.Failure)
	}
	out := make([]*ModelInfo, len(rows.Value))
	for i, row := range rows.Value {
		info, err := callNative[*ModelInfo](row, lm_read_model_info)
		if err != nil {
			return nil, err
		}
		out[i] = info
	}
	return out, nil
}

// FileRequestOptions configures one files-lifecycle request. Upload is
// required for "upload"; FileID for "get", "delete" and "download"; Limit
// (0 means 20) and Cursor shape "list". MediaReader reads a path-backed upload.
type FileRequestOptions struct {
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	FileID       string
	Limit        int
	Cursor       *string
	Upload       *FileUploadRequest
	MediaReader  MediaFileReader
	Clock        Clock
	// Boundary fixes the multipart boundary; empty draws lm15-<32 random hex>.
	Boundary string
}

// BuildFileRequest composes one door's authenticated files request (op is
// upload, get, list, delete or download), including the multipart upload
// body. Doors without files refuse before credential effects. No HTTP IO.
func BuildFileRequest(provider string, op string, options FileRequestOptions) (TransportRequest, error) {
	var out TransportRequest
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"base_url": options.BaseURL}
	limit := options.Limit
	if limit == 0 {
		limit = 20
	}
	args := map[string]any{"file_id": options.FileID, "limit": int64(limit)}
	if options.Cursor != nil {
		args["cursor"] = *options.Cursor
	}
	var upload any
	if op == "upload" {
		if options.Upload == nil {
			return out, &ValidationError{"TypeError", "an upload needs a FileUploadRequest"}
		}
		canonical, err := normalizeNative(*options.Upload, lm_construct_file_upload_request)
		if err != nil {
			return out, err
		}
		upload = canonical
	}
	boundary := options.Boundary
	if boundary == "" {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return out, err
		}
		boundary = "lm15-" + hex.EncodeToString(raw)
	}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, op, args, boundary, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicFileRequest(provider, op, args, upload, boundary, settings, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, media, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, provider)
	}
	mapped := checked.Value
	scope := mapped.Payload.Scope
	if scope.ErrorKind != "" {
		var hint *string
		if mapped.CredentialHint != "" {
			hint = &mapped.CredentialHint
		}
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: hint})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	headers := map[string]string{}
	for k, v := range mapped.Headers {
		parsed := lmJSONString(v)
		if parsed.Failure != nil {
			return out, coreNativeFailure(parsed.Failure)
		}
		headers[k] = parsed.Value
	}
	var body []byte
	if mapped.Body != "" {
		decoded, err := base64.StdEncoding.DecodeString(mapped.Body)
		if err != nil {
			return out, err
		}
		body = decoded
	}
	return TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: body}, nil
}
func parseFileReply(provider, kind string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (any, error) {
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	if err := strictJSON([]any{provider, pairs}); err != nil {
		return nil, err
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicFileResponse(provider, kind, status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, tables, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		if SchemaErrorInfoLmApi(checked.Failure.Type).Failure != nil {
			return nil, coreNativeFailure(checked.Failure)
		}
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	if len(checked.Value.Error) > 0 {
		metadata := checked.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return checked.Value.Value, nil
}

// ParseFileInfoResponse reads an upload/get reply into FileInfo, keeping the
// wire object verbatim in provider_data.
func ParseFileInfoResponse(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (*FileInfo, error) {
	value, err := parseFileReply(provider, "info", status, headers, body, options)
	if err != nil {
		return nil, err
	}
	return callNative[*FileInfo](value, lm_read_file_info)
}

// ParseFilePageResponse reads a list reply into FilePage with its next cursor.
func ParseFilePageResponse(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (*FilePage, error) {
	value, err := parseFileReply(provider, "page", status, headers, body, options)
	if err != nil {
		return nil, err
	}
	return callNative[*FilePage](value, lm_read_file_page)
}

// CacheRequestOptions configures one stored-cache request (MAP-6). Prefix is
// required for "create" (its Config must be the default); CacheID for "get",
// "update" and "delete"; TTLSeconds for "update" (optional on create); Limit
// (0 means 20) and Cursor shape "list". MediaReader reads path-backed media.
type CacheRequestOptions struct {
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	CacheID      string
	Limit        int
	Cursor       *string
	TTLSeconds   *int64
	Label        *string
	Prefix       *Request
	MediaReader  MediaFileReader
	Clock        Clock
}

// BuildCacheRequest composes one door's authenticated stored-cache request
// (op is create, get, list, update or delete). No HTTP IO.
func BuildCacheRequest(provider string, op string, options CacheRequestOptions) (TransportRequest, error) {
	var out TransportRequest
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"base_url": options.BaseURL}
	limit := options.Limit
	if limit == 0 {
		limit = 20
	}
	args := map[string]any{"cache_id": options.CacheID, "limit": int64(limit)}
	if options.Cursor != nil {
		args["cursor"] = *options.Cursor
	}
	if options.TTLSeconds != nil {
		args["ttl_seconds"] = *options.TTLSeconds
	}
	if options.Label != nil {
		args["label"] = *options.Label
	}
	var prefix any
	if op == "create" {
		if options.Prefix == nil {
			return out, &ValidationError{"TypeError", "cache_create needs a prefix Request"}
		}
		canonical, err := normalizeNative(*options.Prefix, lm_construct_request)
		if err != nil {
			return out, err
		}
		prefix = canonical
	}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, op, args, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicCacheRequest(provider, op, args, prefix, settings, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, media, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases, canonicalEffortBudgets)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, provider)
	}
	mapped := checked.Value
	scope := mapped.Payload.Scope
	if scope.ErrorKind != "" {
		var hint *string
		if mapped.CredentialHint != "" {
			hint = &mapped.CredentialHint
		}
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: hint})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	headers := map[string]string{}
	for k, v := range mapped.Headers {
		parsed := lmJSONString(v)
		if parsed.Failure != nil {
			return out, coreNativeFailure(parsed.Failure)
		}
		headers[k] = parsed.Value
	}
	var body []byte
	if mapped.Body != "" {
		body = []byte(mapped.Body)
	}
	return TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: body}, nil
}
func parseCacheReply(provider, kind string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (any, error) {
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	if err := strictJSON([]any{provider, pairs}); err != nil {
		return nil, err
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicCacheResponse(provider, kind, status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, tables, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		if SchemaErrorInfoLmApi(checked.Failure.Type).Failure != nil {
			return nil, coreNativeFailure(checked.Failure)
		}
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	if len(checked.Value.Error) > 0 {
		metadata := checked.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return checked.Value.Value, nil
}

// ParseCacheInfoResponse reads a create/get/update reply into CacheInfo,
// keeping the wire object verbatim in provider_data.
func ParseCacheInfoResponse(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (*CacheInfo, error) {
	value, err := parseCacheReply(provider, "info", status, headers, body, options)
	if err != nil {
		return nil, err
	}
	return callNative[*CacheInfo](value, lm_read_cache_info)
}

// ParseCachePageResponse reads a list reply into CachePage with its next cursor.
func ParseCachePageResponse(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (*CachePage, error) {
	value, err := parseCacheReply(provider, "page", status, headers, body, options)
	if err != nil {
		return nil, err
	}
	return callNative[*CachePage](value, lm_read_cache_page)
}

// BatchRequestOptions configures one batch-lifecycle step. Batch is required
// for "upload" and "submit" (OpenAI's submit also needs UploadBody, the decoded
// file-upload reply); BatchID for "status" and "cancel"; Limit (0 means 20)
// for "list"; StatusBody (the decoded job status) for "result_fetches".
// Adaptations is the MAP-13 policy ("note" or "refuse"; empty means note).
type BatchRequestOptions struct {
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	BatchID      string
	Limit        int
	Batch        *BatchRequest
	UploadBody   any
	StatusBody   any
	Adaptations  string
	MediaReader  MediaFileReader
	Clock        Clock
	// Boundary fixes the OpenAI JSONL upload boundary; empty draws a random one.
	Boundary string
}

// BuildBatchRequests composes the wire request(s) for one batch step: upload
// (zero requests for single-step providers), submit, status, cancel, list or
// result_fetches (one per result file). Every nested request is planned
// before credentials are read. No HTTP IO.
func BuildBatchRequests(provider string, action string, options BatchRequestOptions) ([]TransportRequest, error) {
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"base_url": options.BaseURL, "adaptations": options.Adaptations}
	limit := options.Limit
	if limit == 0 {
		limit = 20
	}
	args := map[string]any{"batch_id": options.BatchID, "limit": int64(limit)}
	var batch any
	if options.Batch != nil {
		canonical, err := normalizeNative(*options.Batch, lm_construct_batch_request)
		if err != nil {
			return nil, err
		}
		batch = canonical
	}
	upload, err := nativeJSONInput(options.UploadBody, map[nativeVisit]bool{})
	if err != nil {
		return nil, err
	}
	status, err := nativeJSONInput(options.StatusBody, map[nativeVisit]bool{})
	if err != nil {
		return nil, err
	}
	boundary := options.Boundary
	if boundary == "" {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		boundary = "lm15-" + hex.EncodeToString(raw)
	}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, action, args, upload, status, boundary, env, hostSettings, settings, names}); err != nil {
		return nil, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicBatchRequests(provider, action, args, batch, upload, status, boundary, settings, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, media, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases, canonicalEffortBudgets)
	if media.failure != nil {
		return nil, media.failure
	}
	if profile.failure != nil {
		return nil, profile.failure
	}
	if checked.Failure != nil {
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	out := make([]TransportRequest, 0, len(checked.Value))
	for _, mapped := range checked.Value {
		scope := mapped.Payload.Scope
		if scope.ErrorKind != "" {
			var hint *string
			if mapped.CredentialHint != "" {
				hint = &mapped.CredentialHint
			}
			var feature *string
			if scope.Feature != "" {
				feature = &scope.Feature
			}
			failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: hint, Feature: feature})
			if err != nil {
				return nil, err
			}
			return nil, failure
		}
		headers := map[string]string{}
		for k, v := range mapped.Headers {
			parsed := lmJSONString(v)
			if parsed.Failure != nil {
				return nil, coreNativeFailure(parsed.Failure)
			}
			headers[k] = parsed.Value
		}
		var body []byte
		if mapped.Body != "" {
			decoded, err := base64.StdEncoding.DecodeString(mapped.Body)
			if err != nil {
				return nil, err
			}
			body = decoded
		}
		out = append(out, TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: body})
	}
	return out, nil
}
func parseBatchReply(provider, kind string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (any, error) {
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	if err := strictJSON([]any{provider, pairs}); err != nil {
		return nil, err
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicBatchResponse(provider, kind, status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, tables, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	return batchReplyValue(checked, provider)
}
func batchReplyValue(checked lmResult[HTTPJSONReply], provider string) (any, error) {
	if checked.Failure != nil {
		if SchemaErrorInfoLmApi(checked.Failure.Type).Failure != nil {
			return nil, coreNativeFailure(checked.Failure)
		}
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	if len(checked.Value.Error) > 0 {
		metadata := checked.Value.Error
		failure, err := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return checked.Value.Value, nil
}

// ParseBatchJobResponse reads a submit/status/cancel reply into BatchJobInfo,
// keeping the wire object verbatim in provider_data.
func ParseBatchJobResponse(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (*BatchJobInfo, error) {
	value, err := parseBatchReply(provider, "job", status, headers, body, options)
	if err != nil {
		return nil, err
	}
	return callNative[*BatchJobInfo](value, lm_read_batch_job)
}

// ParseBatchListResponse reads a list reply into BatchJobInfo values.
func ParseBatchListResponse(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) ([]*BatchJobInfo, error) {
	value, err := parseBatchReply(provider, "list", status, headers, body, options)
	if err != nil {
		return nil, err
	}
	rows := lmJSONArray(value)
	if rows.Failure != nil {
		return nil, coreNativeFailure(rows.Failure)
	}
	out := make([]*BatchJobInfo, len(rows.Value))
	for i, row := range rows.Value {
		job, err := callNative[*BatchJobInfo](row, lm_read_batch_job)
		if err != nil {
			return nil, err
		}
		out[i] = job
	}
	return out, nil
}

// ParseBatchEntries assembles a finished job's entries in submission order
// from its status object and the fetched result files (MAP-13 partial
// failure: succeeded entries carry a Response, errored ones an ErrorDetail).
func ParseBatchEntries(provider string, statusBody any, fetched [][]byte, options HTTPJSONReplyOptions) ([]*BatchEntry, error) {
	status, err := nativeJSONInput(statusBody, map[nativeVisit]bool{})
	if err != nil {
		return nil, err
	}
	texts := make([]string, len(fetched))
	for i, f := range fetched {
		if !utf8.Valid(f) {
			return nil, &ValidationError{"ValueError", "batch result file is not UTF-8"}
		}
		texts[i] = string(f)
	}
	if err := strictJSON([]any{provider, status}); err != nil {
		return nil, err
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicBatchEntries(provider, status, texts, nativeClockSource{clock}, tables, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders, canonicalEffortBudgets)
	value, err := batchReplyValue(checked, provider)
	if err != nil {
		return nil, err
	}
	rows := lmJSONArray(value)
	if rows.Failure != nil {
		return nil, coreNativeFailure(rows.Failure)
	}
	out := make([]*BatchEntry, len(rows.Value))
	for i, row := range rows.Value {
		entry, err := callNative[*BatchEntry](row, lm_read_batch_entry)
		if err != nil {
			return nil, err
		}
		out[i] = entry
	}
	return out, nil
}

// GenerationRequestOptions configures one image or speech generation request.
// MediaReader reads path-backed input images; Boundary fixes the multipart
// boundary of an image edit (empty draws lm15-<32 random hex>).
type GenerationRequestOptions struct {
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	MediaReader  MediaFileReader
	Clock        Clock
	Boundary     string
}

func buildGeneration(provider, kind string, canonical map[string]any, options GenerationRequestOptions) (TransportRequest, error) {
	var out TransportRequest
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"base_url": options.BaseURL}
	boundary := options.Boundary
	if boundary == "" {
		raw := make([]byte, 16)
		if _, err := rand.Read(raw); err != nil {
			return out, err
		}
		boundary = "lm15-" + hex.EncodeToString(raw)
	}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, boundary, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicGenerationRequest(provider, kind, canonical, boundary, settings, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, media, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases, canonicalEffortBudgets)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, provider)
	}
	mapped := checked.Value
	scope := mapped.Payload.Scope
	if scope.ErrorKind != "" {
		var hint *string
		if mapped.CredentialHint != "" {
			hint = &mapped.CredentialHint
		}
		var feature *string
		if scope.Feature != "" {
			feature = &scope.Feature
		}
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: hint, Feature: feature})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	headers := map[string]string{}
	for k, v := range mapped.Headers {
		parsed := lmJSONString(v)
		if parsed.Failure != nil {
			return out, coreNativeFailure(parsed.Failure)
		}
		headers[k] = parsed.Value
	}
	var body []byte
	if mapped.Body != "" {
		decoded, err := base64.StdEncoding.DecodeString(mapped.Body)
		if err != nil {
			return out, err
		}
		body = decoded
	}
	return TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: body}, nil
}

// BuildImageGenerationRequest composes one door's image generation request
// (input images route to the provider's edit door, or refuse where the wire
// has none). No HTTP IO.
func BuildImageGenerationRequest(provider string, request ImageGenerationRequest, options GenerationRequestOptions) (TransportRequest, error) {
	canonical, err := normalizeNative(request, lm_construct_image_generation_request)
	if err != nil {
		return TransportRequest{}, err
	}
	return buildGeneration(provider, "image", canonical, options)
}

// BuildSpeechGenerationRequest composes one door's text-to-speech request; an
// omitted voice or format means the server decides. No HTTP IO.
func BuildSpeechGenerationRequest(provider string, request SpeechGenerationRequest, options GenerationRequestOptions) (TransportRequest, error) {
	canonical, err := normalizeNative(request, lm_construct_speech_generation_request)
	if err != nil {
		return TransportRequest{}, err
	}
	return buildGeneration(provider, "speech", canonical, options)
}
func parseGeneration(provider, kind string, canonical map[string]any, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (any, error) {
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	if err := strictJSON([]any{provider, pairs}); err != nil {
		return nil, err
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicGenerationResponse(provider, kind, canonical, status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, tables, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders, canonicalEffortBudgets)
	return batchReplyValue(checked, provider)
}

// ParseImageGenerationResponse reads a generation reply into images, any
// narration text, usage and the verbatim provider data.
func ParseImageGenerationResponse(provider string, request ImageGenerationRequest, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (*ImageGenerationResponse, error) {
	canonical, err := normalizeNative(request, lm_construct_image_generation_request)
	if err != nil {
		return nil, err
	}
	value, err := parseGeneration(provider, "image", canonical, status, headers, body, options)
	if err != nil {
		return nil, err
	}
	return callNative[*ImageGenerationResponse](value, lm_read_image_generation_response)
}

// ParseSpeechGenerationResponse reads a speech reply; raw-audio wires are
// typed by their content-type header.
func ParseSpeechGenerationResponse(provider string, request SpeechGenerationRequest, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (*SpeechGenerationResponse, error) {
	canonical, err := normalizeNative(request, lm_construct_speech_generation_request)
	if err != nil {
		return nil, err
	}
	value, err := parseGeneration(provider, "speech", canonical, status, headers, body, options)
	if err != nil {
		return nil, err
	}
	return callNative[*SpeechGenerationResponse](value, lm_read_speech_generation_response)
}

// VideoRequestOptions configures one video-job step. Request is required for
// "submit"; VideoID for "status"; StatusBody (the decoded terminal job) for
// "result_fetch"; Limit (0 means 20) and Model (Gemini lists per model) for
// "list".
type VideoRequestOptions struct {
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	Request      *VideoGenerationRequest
	VideoID      string
	StatusBody   any
	Limit        int
	Model        string
	Clock        Clock
}

// BuildVideoRequests composes the wire request(s) for one video step: submit,
// status, result_fetch (none where the terminal body carries a public URL) or
// list. No HTTP IO.
func BuildVideoRequests(provider string, action string, options VideoRequestOptions) ([]TransportRequest, error) {
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"base_url": options.BaseURL}
	limit := options.Limit
	if limit == 0 {
		limit = 20
	}
	args := map[string]any{"video_id": options.VideoID, "limit": int64(limit)}
	if options.Model != "" {
		args["model"] = options.Model
	}
	var request any
	if options.Request != nil {
		canonical, err := normalizeNative(*options.Request, lm_construct_video_generation_request)
		if err != nil {
			return nil, err
		}
		request = canonical
	}
	status, err := nativeJSONInput(options.StatusBody, map[nativeVisit]bool{})
	if err != nil {
		return nil, err
	}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, action, args, status, env, hostSettings, settings, names}); err != nil {
		return nil, err
	}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicVideoRequests(provider, action, args, request, status, settings, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names, nativeConfiguredCredentialSource{configured}, profile, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases)
	if profile.failure != nil {
		return nil, profile.failure
	}
	if checked.Failure != nil {
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	out := make([]TransportRequest, 0, len(checked.Value))
	for _, mapped := range checked.Value {
		scope := mapped.Payload.Scope
		if scope.ErrorKind != "" {
			var hint *string
			if mapped.CredentialHint != "" {
				hint = &mapped.CredentialHint
			}
			failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: hint})
			if err != nil {
				return nil, err
			}
			return nil, failure
		}
		headers := map[string]string{}
		for k, v := range mapped.Headers {
			parsed := lmJSONString(v)
			if parsed.Failure != nil {
				return nil, coreNativeFailure(parsed.Failure)
			}
			headers[k] = parsed.Value
		}
		var body []byte
		if mapped.Body != "" {
			decoded, err := base64.StdEncoding.DecodeString(mapped.Body)
			if err != nil {
				return nil, err
			}
			body = decoded
		}
		out = append(out, TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: body})
	}
	return out, nil
}
func parseVideoReply(provider, kind string, videoID *string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (any, error) {
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	if err := strictJSON([]any{provider, pairs}); err != nil {
		return nil, err
	}
	var id any
	if videoID != nil {
		id = *videoID
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicVideoResponse(provider, kind, id, status, pairs, base64.StdEncoding.EncodeToString(body), big.NewInt(int64(len(body))), nativeClockSource{clock}, tables, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	return batchReplyValue(checked, provider)
}

// ParseVideoJobResponse reads a submit or status reply into VideoJobInfo.
// videoID names the polled job on wires whose status body omits it (xAI).
func ParseVideoJobResponse(provider string, videoID *string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) (*VideoJobInfo, error) {
	value, err := parseVideoReply(provider, "job", videoID, status, headers, body, options)
	if err != nil {
		return nil, err
	}
	return callNative[*VideoJobInfo](value, lm_read_video_job)
}

// ParseVideoListResponse reads a list reply into VideoJobInfo values.
func ParseVideoListResponse(provider string, status int64, headers []HeaderField, body []byte, options HTTPJSONReplyOptions) ([]*VideoJobInfo, error) {
	value, err := parseVideoReply(provider, "list", nil, status, headers, body, options)
	if err != nil {
		return nil, err
	}
	rows := lmJSONArray(value)
	if rows.Failure != nil {
		return nil, coreNativeFailure(rows.Failure)
	}
	out := make([]*VideoJobInfo, len(rows.Value))
	for i, row := range rows.Value {
		job, err := callNative[*VideoJobInfo](row, lm_read_video_job)
		if err != nil {
			return nil, err
		}
		out[i] = job
	}
	return out, nil
}

// ParseVideoPart reads the finished video from the terminal status body and,
// where the wire needs one, the fetched content (nil when there was no fetch).
func ParseVideoPart(provider string, statusBody any, fetched []byte, fetchedHeaders []HeaderField) (*VideoPart, error) {
	status, err := nativeJSONInput(statusBody, map[nativeVisit]bool{})
	if err != nil {
		return nil, err
	}
	pairs := make([]any, len(fetchedHeaders))
	for i, h := range fetchedHeaders {
		pairs[i] = []any{h.Name, h.Value}
	}
	var data any
	if fetched != nil {
		data = base64.StdEncoding.EncodeToString(fetched)
	}
	if err := strictJSON([]any{provider, status, pairs}); err != nil {
		return nil, err
	}
	checked := PublicVideoPart(provider, status, data, pairs, tables)
	if checked.Failure != nil {
		if SchemaErrorInfoLmApi(checked.Failure.Type).Failure != nil {
			return nil, coreNativeFailure(checked.Failure)
		}
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	return callNative[*VideoPart](checked.Value, lm_read_video_part)
}

// LiveCodecOptions configures the live websocket codec; MediaReader reads
// path-backed parts a client turn carries.
type LiveCodecOptions struct {
	MediaReader MediaFileReader
}

func liveFrames(value []any) ([]json.RawMessage, error) {
	out := make([]json.RawMessage, len(value))
	for i, frame := range value {
		wire, err := json.Marshal(frame)
		if err != nil {
			return nil, err
		}
		out[i] = wire
	}
	return out, nil
}

// BuildLiveSetupFrames returns the frames a live session sends on connect
// for this door's wire (OpenAI Realtime session.update or Gemini setup).
func BuildLiveSetupFrames(provider string, config LiveConfig, options LiveCodecOptions) ([]json.RawMessage, error) {
	canonical, err := normalizeNative(config, lm_construct_live_config)
	if err != nil {
		return nil, err
	}
	if err := strictJSON(provider); err != nil {
		return nil, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicLiveSetupFrames(provider, canonical, tables, canonicalEffortBudgets, media)
	if media.failure != nil {
		return nil, media.failure
	}
	if checked.Failure != nil {
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	return liveFrames(checked.Value)
}

// EncodeLiveClientEvent returns the wire frame bundle for one canonical
// client event; the bundle per event is contract.
func EncodeLiveClientEvent(provider string, config LiveConfig, event LiveClientEvent, options LiveCodecOptions) ([]json.RawMessage, error) {
	canonicalConfig, err := normalizeNative(config, lm_construct_live_config)
	if err != nil {
		return nil, err
	}
	canonicalEvent, err := normalizeNative(event, lm_construct_live_client_event)
	if err != nil {
		return nil, err
	}
	if err := strictJSON(provider); err != nil {
		return nil, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	checked := PublicLiveEncode(provider, canonicalConfig, canonicalEvent, tables, media)
	if media.failure != nil {
		return nil, media.failure
	}
	if checked.Failure != nil {
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	return liveFrames(checked.Value)
}

// DecodeLiveServerFrame maps one verbatim server frame to canonical events;
// an empty list means the frame is housekeeping and deliberately ignored.
func DecodeLiveServerFrame(provider string, frame []byte) ([]LiveServerEvent, error) {
	if err := strictJSON(provider); err != nil {
		return nil, err
	}
	checked := PublicLiveDecode(provider, base64.StdEncoding.EncodeToString(frame), tables, errorModelForms, errorAuthForms, errorDialects, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		if SchemaErrorInfoLmApi(checked.Failure.Type).Failure != nil {
			return nil, coreNativeFailure(checked.Failure)
		}
		return nil, nativeChatRequestFailure(checked.Failure, provider)
	}
	out := make([]LiveServerEvent, len(checked.Value))
	for i, row := range checked.Value {
		event, err := callNative[LiveServerEvent](row, lm_read_live_server_event)
		if err != nil {
			return nil, err
		}
		out[i] = event
	}
	return out, nil
}

// IngestOpenAIChatRequest reads a Chat Completions request body back into the
// canonical Request under the compat the provider's door binds (MAP-12). Every
// key maps, passes through config.extensions, or is refused; stream and
// stream_options are call-mode keys and are dropped. Pure: no credential,
// host, media path or HTTP is read. Pass the body as json.RawMessage (or
// []byte) to keep its numbers exact.
func IngestOpenAIChatRequest(provider string, body any) (Request, error) {
	var out Request
	if raw, ok := body.([]byte); ok {
		body = json.RawMessage(raw)
	}
	input, err := nativeJSONInput(body, map[nativeVisit]bool{})
	if err != nil {
		return out, err
	}
	if err = strictJSON([]any{provider, input}); err != nil {
		return out, err
	}
	checked := PublicIngestOpenaiChat(provider, input, tables, mediaMIMETables, canonicalEffortBudgets)
	if checked.Failure != nil {
		return out, nativeChatRequestFailure(checked.Failure, provider)
	}
	wire, err := json.Marshal(checked.Value)
	if err != nil {
		return out, err
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return out, err
	}
	retainCanonical(&out, checked.Value)
	return out, nil
}

// TokenExchangeRequest is the exact request a cloud chain rung sends to its
// token endpoint (AUTH-11): Body holds the form or JSON members in wire order,
// BodyEncoding says which ("form" or "json").
type TokenExchangeRequest struct {
	Method, URL, BodyEncoding string
	Headers                   map[string]string
	Body                      json.RawMessage
}

func (v TokenExchangeRequest) String() string   { return "TokenExchangeRequest(<redacted>)" }
func (v TokenExchangeRequest) GoString() string { return v.String() }

func tokenExchangeInput(value any) (any, error) {
	input, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err != nil {
		return nil, err
	}
	return input, strictJSON(input)
}

// BuildTokenExchangeRequest composes a rung's token request under an explicit
// instant: a Google service-account RS256 assertion, an Entra client secret or
// certificate assertion, or a Google external account whose subject token is
// a SigV4-signed AWS GetCallerIdentity. input carries credential_file, scope,
// env, certificate_pem, private_key_pem and jti as the token vectors do; a
// missing jti is filled with a random UUID. No file, network or clock is read.
func BuildTokenExchangeRequest(provider, rung string, input map[string]any, settings map[string]string, now time.Time) (TokenExchangeRequest, error) {
	var out TokenExchangeRequest
	copied := map[string]any{}
	for k, v := range input {
		copied[k] = v
	}
	if _, ok := copied["jti"]; !ok {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return out, err
		}
		id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
		h := hex.EncodeToString(id[:])
		copied["jti"] = h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
	}
	given := map[string]any{}
	for k, v := range settings {
		given[k] = v
	}
	raw, err := tokenExchangeInput(copied)
	if err != nil {
		return out, err
	}
	if err := strictJSON([]any{provider, rung, given}); err != nil {
		return out, err
	}
	checked := PublicTokenExchangeBuild(provider, rung, raw, big.NewInt(now.Unix()), given, rt_table("provider_key_policies"), routingTables.Aliases)
	if checked.Failure != nil {
		return out, coreNativeFailure(checked.Failure)
	}
	encoded, err := json.Marshal(checked.Value)
	if err != nil {
		return out, err
	}
	var shape struct {
		Method, URL string
		Encoding    string            `json:"body_encoding"`
		Headers     map[string]string `json:"headers"`
		Body        json.RawMessage   `json:"body"`
	}
	if err := json.Unmarshal(encoded, &shape); err != nil {
		return out, err
	}
	return TokenExchangeRequest{Method: shape.Method, URL: shape.URL, BodyEncoding: shape.Encoding, Headers: shape.Headers, Body: shape.Body}, nil
}

// ParseTokenExchangeResponse reads the credential a token endpoint, the
// credential_process helper (status 0) or a metadata service returned, in
// the canonical credential JSON (AUTH-2). A refused exchange is an AuthError
// naming only the rung and status.
func ParseTokenExchangeResponse(provider, rung string, status int64, body any, now time.Time) (map[string]any, error) {
	raw, err := tokenExchangeInput(body)
	if err != nil {
		return nil, err
	}
	if err := strictJSON([]any{provider, rung}); err != nil {
		return nil, err
	}
	checked := PublicTokenExchangeParse(provider, rung, big.NewInt(status), raw, big.NewInt(now.Unix()), rt_table("provider_key_policies"), routingTables.Aliases)
	if checked.Failure != nil {
		return nil, coreNativeFailure(checked.Failure)
	}
	encoded, err := json.Marshal(checked.Value)
	if err != nil {
		return nil, err
	}
	var credential map[string]any
	if err := json.Unmarshal(encoded, &credential); err != nil {
		return nil, err
	}
	return credential, nil
}

// ManagedAuth is a scope's managed connections (AUTH-12–26) over one private
// credential store file. Behavior is compiled IR; this type only performs the
// effects it asks for: reading and atomically writing the store under the
// AUTH-4 cross-process lock, the wall and monotonic clocks, waits, and random
// identifiers. Construction reads nothing.
type ManagedAuth struct {
	path, lockDirectory string
	wall                func() time.Time
	monotonic           func() time.Duration
	sleep               func(time.Duration)
	random              io.Reader
	transport           ManagedAuthTransport
	mu                  sync.Mutex
	lock                *os.File
	externalPaths       map[string]string
	externalLocks       map[string]*os.File
	externalMu          sync.Mutex
	realSleep           bool
	loginsMu            sync.Mutex
	logins              map[string]*managedCancel
	// memory holds the document of a process-lifetime scope (NewMemoryManagedAuth).
	memory *managedMemory
}

type managedMemory struct {
	exists bool
	text   string
	held   bool
}

// managedTx is one call's view of the store: the scope's lock (and the
// AUTH-4 file lock) is held only between ManagedStoreBegin and End, so a long
// login's waits never block another call on the same scope, as in the
// reference; a call that fails mid-transaction releases it in finish.
type managedTx struct {
	a    *ManagedAuth
	held bool
	// ctx bounds the waits for the store's locks (nil: wait as budgeted).
	ctx context.Context
}

func (t *managedTx) ManagedStoreRead() lmResult[TextFileSnapshot] { return t.a.ManagedStoreRead() }
func (t *managedTx) ManagedStoreBegin() lmResult[TextFileSnapshot] {
	if !t.held {
		if !managedLockWithin(t.ctx, &t.a.mu) {
			return managedStorageFailure[TextFileSnapshot]("Could not lock credential store at " + t.a.path)
		}
		t.held = true
	}
	if t.ctx != nil && t.a.memory == nil {
		if err := t.a.acquireWithin(t.ctx); err != nil {
			t.finish()
			return managedStorageFailure[TextFileSnapshot]("Could not lock credential store at " + t.a.path)
		}
	}
	result := t.a.ManagedStoreBegin()
	if result.Failure != nil {
		t.finish()
	}
	return result
}
func (t *managedTx) ManagedStoreWrite(text string) lmResult[struct{}] {
	if !t.held {
		return managedStorageFailure[struct{}]("Could not write credential store at " + t.a.path)
	}
	return t.a.ManagedStoreWrite(text)
}
func (t *managedTx) ManagedStoreEnd() lmResult[struct{}] {
	result := t.a.ManagedStoreEnd()
	t.finish()
	return result
}
func (t *managedTx) ManagedStoreReserve() lmResult[struct{}] {
	if t.held {
		return t.a.ManagedStoreReserve()
	}
	t.a.mu.Lock()
	defer t.a.mu.Unlock()
	return t.a.ManagedStoreReserve()
}
func (t *managedTx) ManagedExternalRead(source string) lmResult[ManagedForeignFile] {
	return t.a.ManagedExternalRead(source)
}
func (t *managedTx) ManagedExternalLock(source string) lmResult[struct{}] {
	return t.a.ManagedExternalLock(source)
}
func (t *managedTx) ManagedExternalWrite(source, text string) lmResult[struct{}] {
	return t.a.ManagedExternalWrite(source, text)
}
func (t *managedTx) ManagedExternalUnlock(source string) lmResult[struct{}] {
	return t.a.ManagedExternalUnlock(source)
}
func (t *managedTx) finish() {
	if t.held {
		t.a.release()
		t.held = false
		t.a.mu.Unlock()
	}
}

// managedCancel is one running login's in-process cancellation (the
// reference's per-provider cancel event): CancelLogin sets it, the compiled
// attempt check reads it, and a wait wakes on it.
type managedCancel struct {
	mu   sync.Mutex
	set  bool
	wake chan struct{}
}

func (c *managedCancel) signal() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.set {
		c.set = true
		close(c.wake)
	}
}

func (c *managedCancel) cancelled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.set
}

// ManagedCancelled: work outside a login (renewal, setup) is never cancelled
// through this path.
func (a *ManagedAuth) ManagedCancelled() lmResult[bool] { return lmResult[bool]{Value: false} }

func (a *ManagedAuth) canonicalProvider(provider string) string {
	if canonical, ok := routingTables.Aliases[provider]; ok {
		return canonical
	}
	return provider
}

// ManagedAuthOptions injects the clocks, waits and randomness; nil fields use
// the system ones.
type ManagedAuthOptions struct {
	Wall      func() time.Time
	Monotonic func() time.Duration
	Sleep     func(time.Duration)
	Random    io.Reader
	// Transport performs renewal exchanges (DefaultManagedAuthTransport when nil).
	Transport ManagedAuthTransport
	// ExternalPaths overrides where another tool's login lives, by source
	// ("claude-code-cli", "codex-cli", "pi-xai"); unset sources use that tool's
	// own file under the home directory.
	ExternalPaths map[string]string
}

func (a *ManagedAuth) String() string   { return "ManagedAuth(<redacted>)" }
func (a *ManagedAuth) GoString() string { return a.String() }

// NewManagedAuth anchors the store path (and the lock directory) now, so a
// later working-directory change cannot move them.
func NewManagedAuth(path, lockDirectory string, options ManagedAuthOptions) (*ManagedAuth, error) {
	if err := strictJSON([]any{path, lockDirectory}); err != nil {
		return nil, err
	}
	// A file store needs private files and no-follow locks; a platform without
	// that backend (Windows: no ACL implementation) refuses before any file is
	// created. NewMemoryManagedAuth works everywhere.
	if !privateFileBackendSupported {
		e, _ := NewError(UnsupportedFeatureError, "private file storage is unavailable on this platform", ErrorOptions{Feature: Ptr("private_file_store")})
		return nil, e
	}
	anchored, err := privateFileAnchor(path)
	if err != nil {
		return nil, err
	}
	locks, err := privateFileAnchor(lockDirectory)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	a := &ManagedAuth{path: anchored, lockDirectory: locks, wall: options.Wall, monotonic: options.Monotonic, sleep: options.Sleep, random: options.Random, transport: options.Transport}
	if a.transport == nil {
		a.transport = DefaultManagedAuthTransport
	}
	if a.wall == nil {
		a.wall = time.Now
	}
	if a.monotonic == nil {
		a.monotonic = func() time.Duration { return time.Since(started) }
	}
	if a.sleep == nil {
		a.sleep = time.Sleep
		a.realSleep = true
	}
	a.logins = map[string]*managedCancel{}
	if a.random == nil {
		a.random = rand.Reader
	}
	home, _ := os.UserHomeDir()
	a.externalPaths = map[string]string{
		"claude-code-cli": filepath.Join(home, ".claude", ".credentials.json"),
		"codex-cli":       filepath.Join(home, ".codex", "auth.json"),
		"pi-xai":          filepath.Join(home, ".pi", "agent", "auth.json"),
	}
	for source, path := range options.ExternalPaths {
		if _, known := a.externalPaths[source]; known && path != "" {
			a.externalPaths[source] = path
		}
	}
	a.externalLocks = map[string]*os.File{}
	return a, nil
}

// ManagedExternalRead reads another tool's credential file in place; the
// compiled loaders decide what its absence or contents mean.
func (a *ManagedAuth) ManagedExternalRead(source string) lmResult[ManagedForeignFile] {
	path := a.externalPaths[source]
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return lmResult[ManagedForeignFile]{Value: ManagedForeignFile{Path: path}}
	}
	if err != nil {
		return lmResult[ManagedForeignFile]{Value: ManagedForeignFile{Exists: true, Path: path, Problem: err.Error()}}
	}
	if !utf8.Valid(raw) {
		return lmResult[ManagedForeignFile]{Value: ManagedForeignFile{Exists: true, Path: path, Problem: "the file is not UTF-8 text"}}
	}
	return lmResult[ManagedForeignFile]{Value: ManagedForeignFile{Exists: true, Text: string(raw), Path: path}}
}

// ManagedExternalLock holds that file's AUTH-4 lock (the identity every
// lm15 process derives from its canonical path), polling for up to 30 s.
func (a *ManagedAuth) ManagedExternalLock(source string) lmResult[struct{}] {
	path := a.externalPaths[source]
	timeout := func() lmResult[struct{}] {
		wire, _ := json.Marshal(map[string]any{"message": "Could not lock credential file " + path + " within 30s. Another process may be refreshing the same credential; retry after it finishes or stop the holder. Never delete a lock file while processes may be using it."})
		return lmResultError[struct{}](lmError{"LockTimeoutError", string(wire)})
	}
	canonical, err := privateFileCanonical(path)
	if err != nil {
		return timeout()
	}
	if err := os.MkdirAll(a.lockDirectory, 0700); err != nil {
		return timeout()
	}
	file, err := privateFileOpen(filepath.Join(a.lockDirectory, CredentialLockFilename(canonical)), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return timeout()
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		ok, err := privateFileTryLock(file.Fd())
		if err == nil && ok {
			a.externalMu.Lock()
			a.externalLocks[source] = file
			a.externalMu.Unlock()
			return lmResult[struct{}]{}
		}
		if err != nil || time.Now().After(deadline) {
			file.Close()
			return timeout()
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ManagedExternalWrite replaces the file atomically as private JSON in the
// owning tool's layout (two-space indent), under the lock held above.
func (a *ManagedAuth) ManagedExternalWrite(source, text string) lmResult[struct{}] {
	path := a.externalPaths[source]
	fail := func() lmResult[struct{}] {
		return managedStorageFailure[struct{}]("Could not write credential file at " + path)
	}
	a.externalMu.Lock()
	held := a.externalLocks[source] != nil
	a.externalMu.Unlock()
	if !held {
		return fail()
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(text), "", "  "); err != nil {
		return fail()
	}
	parent := filepath.Dir(path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return fail()
	}
	file, err := os.CreateTemp(parent, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fail()
	}
	name := file.Name()
	defer os.Remove(name)
	defer file.Close()
	if file.Chmod(0600) != nil {
		return fail()
	}
	if _, err = file.Write(append(pretty.Bytes(), '\n')); err != nil || file.Sync() != nil || file.Close() != nil {
		return fail()
	}
	if os.Rename(name, path) != nil {
		return fail()
	}
	return lmResult[struct{}]{}
}

func (a *ManagedAuth) ManagedExternalUnlock(source string) lmResult[struct{}] {
	a.externalMu.Lock()
	file := a.externalLocks[source]
	delete(a.externalLocks, source)
	a.externalMu.Unlock()
	if file != nil {
		file.Close()
	}
	return lmResult[struct{}]{}
}

func managedStorageFailure[T any](message string) lmResult[T] {
	wire, _ := json.Marshal(map[string]any{"reason": "storage_unavailable", "stage": "persistence", "commit_state": "not_committed",
		"recovery": "repair_storage", "message": message, "operation": "store"})
	return lmResultError[T](lmError{"AuthOperationError", string(wire)})
}

func (a *ManagedAuth) ManagedStoreRead() lmResult[TextFileSnapshot] {
	if a.memory != nil {
		return lmResult[TextFileSnapshot]{Value: TextFileSnapshot{Exists: a.memory.exists, Text: a.memory.text}}
	}
	raw, err := os.ReadFile(a.path)
	if os.IsNotExist(err) {
		return lmResult[TextFileSnapshot]{Value: TextFileSnapshot{Exists: false}}
	}
	if err != nil || !utf8.Valid(raw) {
		return managedStorageFailure[TextFileSnapshot]("Could not read credential store at " + a.path)
	}
	return lmResult[TextFileSnapshot]{Value: TextFileSnapshot{Exists: true, Text: string(raw)}}
}

// managedLockWithin takes mu, giving up when ctx ends first (nil ctx: Lock).
func managedLockWithin(ctx context.Context, mu *sync.Mutex) bool {
	if ctx == nil || ctx.Done() == nil {
		mu.Lock()
		return true
	}
	for !mu.TryLock() {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(5 * time.Millisecond):
		}
	}
	return true
}

func (a *ManagedAuth) acquire() error { return a.acquireWithin(nil) }

// acquireWithin takes the cross-process store lock within its 30 s budget,
// or until ctx ends, whichever is first.
func (a *ManagedAuth) acquireWithin(ctx context.Context) error {
	if a.lock != nil {
		return nil
	}
	if err := os.MkdirAll(a.lockDirectory, 0700); err != nil {
		return errors.New("lock directory")
	}
	file, err := privateFileOpen(filepath.Join(a.lockDirectory, CredentialLockFilename(a.path)), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		ok, err := privateFileTryLock(file.Fd())
		if err != nil {
			file.Close()
			return err
		}
		if ok {
			a.lock = file
			return nil
		}
		if time.Now().After(deadline) {
			file.Close()
			return errors.New("lock timeout")
		}
		if ctx != nil && ctx.Done() != nil {
			select {
			case <-ctx.Done():
				file.Close()
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
			continue
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (a *ManagedAuth) ManagedStoreBegin() lmResult[TextFileSnapshot] {
	if a.memory != nil {
		a.memory.held = true
		return a.ManagedStoreRead()
	}
	if err := a.acquire(); err != nil {
		return managedStorageFailure[TextFileSnapshot]("Could not lock credential store at " + a.path)
	}
	return a.ManagedStoreRead()
}

func (a *ManagedAuth) ManagedStoreWrite(text string) lmResult[struct{}] {
	fail := func() lmResult[struct{}] {
		return managedStorageFailure[struct{}]("Could not write credential store at " + a.path)
	}
	if a.memory != nil {
		var pretty bytes.Buffer
		if !a.memory.held || json.Indent(&pretty, []byte(text), "", "  ") != nil {
			return fail()
		}
		a.memory.exists, a.memory.text = true, pretty.String()+"\n"
		return lmResult[struct{}]{}
	}
	if a.lock == nil {
		return fail()
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, []byte(text), "", "  "); err != nil {
		return fail()
	}
	parent := filepath.Dir(a.path)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return fail()
	}
	file, err := os.CreateTemp(parent, "."+filepath.Base(a.path)+".*.tmp")
	if err != nil {
		return fail()
	}
	name := file.Name()
	defer os.Remove(name)
	defer file.Close()
	if file.Chmod(0600) != nil {
		return fail()
	}
	if _, err = file.Write(append(pretty.Bytes(), '\n')); err != nil || file.Sync() != nil || file.Close() != nil {
		return fail()
	}
	if os.Rename(name, a.path) != nil {
		return fail()
	}
	return lmResult[struct{}]{}
}

func (a *ManagedAuth) ManagedStoreEnd() lmResult[struct{}] {
	if a.memory != nil {
		a.memory.held = false
		return lmResult[struct{}]{}
	}
	a.release()
	return lmResult[struct{}]{}
}

func (a *ManagedAuth) release() {
	if a.lock != nil {
		a.lock.Close()
		a.lock = nil
	}
}

// ManagedStoreReserve proves the store can be written before any external
// authorization starts (AUTH-17): the directory exists, the file is
// writable, and the lock can be taken.
func (a *ManagedAuth) ManagedStoreReserve() lmResult[struct{}] {
	fail := func() lmResult[struct{}] {
		wire, _ := json.Marshal(map[string]any{"reason": "storage_unavailable", "stage": "reservation", "commit_state": "not_committed",
			"recovery": "repair_storage", "message": "the credential store is not writable", "operation": "store"})
		return lmResultError[struct{}](lmError{"AuthOperationError", string(wire)})
	}
	if a.memory != nil {
		return lmResult[struct{}]{}
	}
	if os.MkdirAll(filepath.Dir(a.path), 0700) != nil {
		return fail()
	}
	if info, err := os.Stat(a.path); err == nil && info.Mode().Perm()&0200 == 0 {
		return fail()
	}
	if a.acquire() != nil {
		return fail()
	}
	a.release()
	return lmResult[struct{}]{}
}

func (a *ManagedAuth) ManagedWallMs() lmResult[*big.Int] {
	return lmResult[*big.Int]{Value: big.NewInt(a.wall().UnixMilli())}
}
func (a *ManagedAuth) ManagedMonotonicMs() lmResult[*big.Int] {
	return lmResult[*big.Int]{Value: big.NewInt(a.monotonic().Milliseconds())}
}
func (a *ManagedAuth) ManagedSleep(ms *big.Int) lmResult[struct{}] {
	if ms != nil && ms.IsInt64() && ms.Int64() > 0 {
		a.sleep(time.Duration(ms.Int64()) * time.Millisecond)
	}
	return lmResult[struct{}]{}
}

// ManagedRandomToken is secrets.token_urlsafe(n): n random bytes, unpadded base64url.
func (a *ManagedAuth) ManagedRandomToken(n int64) lmResult[string] {
	if n <= 0 || n > 1024 {
		return lmResultError[string](lmError{"ValueError", "random token size"})
	}
	buffer := make([]byte, n)
	if _, err := io.ReadFull(a.random, buffer); err != nil {
		return lmResultError[string](lmError{"ValueError", "random source failed"})
	}
	return lmResult[string]{Value: base64.RawURLEncoding.EncodeToString(buffer)}
}

// managedFailure turns a compiled failure into the native error: an
// AuthOperationError carries its AUTH-24 fields as JSON in the message.
func managedFailure(failure *lmError) error {
	switch failure.Type {
	case "LoginCancelled":
		return &LoginCancelledError{}
	case "TransportError", "ServerError", "AuthError", "NotConfiguredError":
		var fields map[string]any
		if json.Unmarshal([]byte(failure.Message), &fields) != nil {
			return coreNativeFailure(failure)
		}
		message, _ := fields["message"].(string)
		options := ErrorOptions{}
		if provider, ok := fields["provider"].(string); ok {
			options.Provider = &provider
		}
		if hint, ok := fields["credential_hint"].(string); ok {
			options.CredentialHint = &hint
		}
		if status, ok := fields["status"].(float64); ok {
			number := json.Number(strconv.FormatInt(int64(status), 10))
			options.Status = &number
		}
		native, err := NewError(ErrorKind(failure.Type), message, options)
		if err != nil {
			return err
		}
		return native
	}
	if failure.Type != "AuthOperationError" {
		return coreNativeFailure(failure)
	}
	var fields map[string]any
	if json.Unmarshal([]byte(failure.Message), &fields) != nil {
		return coreNativeFailure(failure)
	}
	text := func(key string) *string {
		if value, ok := fields[key].(string); ok {
			return &value
		}
		return nil
	}
	message, _ := fields["message"].(string)
	native, err := NewError(AuthOperationError, message, ErrorOptions{Reason: text("reason"), Stage: text("stage"), CommitState: text("commit_state"),
		Recovery: text("recovery"), Operation: text("operation"), Provider: text("provider"), ConnectionID: text("connection_id"),
		AttemptID: text("attempt_id"), MethodID: text("method_id")})
	if err != nil {
		return err
	}
	return native
}

func managedCall[T any](a *ManagedAuth, call func(tx *managedTx) lmResult[T]) (out T, err error) {
	return managedCallWithin(nil, a, call)
}

// managedCallWithin is managedCall whose store-lock waits end with ctx.
func managedCallWithin[T any](ctx context.Context, a *ManagedAuth, call func(tx *managedTx) lmResult[T]) (out T, err error) {
	tx := &managedTx{a: a, ctx: ctx}
	defer tx.finish()
	result := call(tx)
	if result.Failure != nil {
		return out, managedFailure(result.Failure)
	}
	return result.Value, nil
}

func managedTables() map[string]any {
	return map[string]any{"model_listing_doors": pristineModelListingDoors, "managed_account_flows": rt_table("managed_account_flows"),
		"managed_unavailable_providers": rt_table("managed_unavailable_providers"), "managed_external_sources": rt_table("managed_external_sources"),
		"managed_service_labels": rt_table("managed_service_labels"), "managed_named_credentials": tables["managed_named_credentials"]}
}

func managedJSON(value any) (any, error) {
	input, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err != nil {
		return nil, err
	}
	return input, strictJSON(input)
}

func managedPlain(value any) (any, error) {
	wire, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(wire))
	decoder.UseNumber()
	var out any
	return out, decoder.Decode(&out)
}

// Providers lists every provider id a connection can be made for (AUTH-13).
func (a *ManagedAuth) Providers() ([]string, error) {
	return managedCall(a, func(tx *managedTx) lmResult[[]string] { return PublicManagedProviders(managedTables()) })
}

// Methods describes a provider's login and setup methods.
func (a *ManagedAuth) Methods(provider string) ([]any, error) {
	out, err := managedCall(a, func(tx *managedTx) lmResult[[]any] {
		return PublicManagedMethods(provider, managedTables(), routingTables.Aliases)
	})
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.([]any), nil
}

// Status reports a provider's saved connection without contacting it.
func (a *ManagedAuth) Status(provider string) (map[string]any, error) {
	out, err := managedCall(a, func(tx *managedTx) lmResult[map[string]any] {
		return PublicManagedStatus(provider, tx, a, managedTables(), routingTables.Aliases, a.path)
	})
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

// Connections lists the saved connections in this scope.
func (a *ManagedAuth) Connections() ([]any, error) {
	out, err := managedCall(a, func(tx *managedTx) lmResult[[]any] {
		return PublicManagedConnections(tx, managedTables(), routingTables.Aliases, a.path)
	})
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.([]any), nil
}

// Configure saves a recipe connection (api_key, env, cloud, local); nothing is verified.
func (a *ManagedAuth) Configure(provider, method string, answers, settings map[string]string, replace *string) (map[string]any, error) {
	given := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	var swap any
	if replace != nil {
		swap = *replace
	}
	out, err := managedCall(a, func(tx *managedTx) lmResult[any] {
		return PublicManagedConfigure(provider, method, given(answers), given(settings), swap, tx, a, a, managedTables(), routingTables.Aliases, a.path)
	})
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

// SetAPIKey saves a literal key (no interpolation, no verification).
func (a *ManagedAuth) SetAPIKey(provider, key string, replace *string) (map[string]any, error) {
	var swap any
	if replace != nil {
		swap = *replace
	}
	out, err := managedCall(a, func(tx *managedTx) lmResult[any] {
		return PublicManagedSetApiKey(provider, key, swap, tx, a, a, managedTables(), routingTables.Aliases, a.path)
	})
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

// Logout forgets a connection locally (by provider or connection id); it never
// calls a provider and keeps a marker so no ambient key is used instead.
func (a *ManagedAuth) Logout(target string) (map[string]any, error) {
	out, err := managedCall(a, func(tx *managedTx) lmResult[map[string]any] {
		return PublicManagedLogout(target, tx, managedTables(), routingTables.Aliases, a.path)
	})
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

// CancelLogin durably cancels the slot's pending attempt: "cancelled",
// "complete" (a commit already won) or "none".
func (a *ManagedAuth) CancelLogin(provider string) (string, error) {
	// The running attempt in this process is signalled at once (a login holds
	// this scope's call lock until it returns); the durable record follows.
	a.loginsMu.Lock()
	running := a.logins[a.canonicalProvider(provider)]
	a.loginsMu.Unlock()
	if running != nil {
		running.signal()
	}
	result, err := managedCall(a, func(tx *managedTx) lmResult[string] {
		return PublicManagedCancelLogin(provider, tx, managedTables(), routingTables.Aliases, a.path)
	})
	if err == nil && running != nil && result == "none" {
		// The signalled attempt released its own reservation before the
		// durable step ran: it was cancelled all the same.
		result = "cancelled"
	}
	return result, err
}

// RequestAuth is what a request on provider sends now, renewed under the
// lock when due (AUTH-20). pinned is a bound client's [connection id,
// generation]; env is the environment snapshot env recipes read.
func (a *ManagedAuth) RequestAuth(provider string, pinned []string, env map[string]string) (map[string]any, error) {
	return a.RequestAuthContext(context.Background(), provider, pinned, env)
}

// RequestAuthContext is RequestAuth for one request's context. A context that
// has ended before a renewal exchange is sent leaves the credential untouched
// (nothing was sent); one that ends while the exchange is in flight is the
// exchange's timeout, which the renewal records as indeterminate (MA-037)
// because the provider may already have rotated the refresh token.
func (a *ManagedAuth) RequestAuthContext(ctx context.Context, provider string, pinned []string, env map[string]string) (map[string]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var pin any
	if pinned != nil {
		pin = []any{pinned[0], pinned[1]}
	}
	snapshot := map[string]any{}
	for k, v := range env {
		snapshot[k] = v
	}
	out, err := managedCallWithin(ctx, a, func(tx *managedTx) lmResult[map[string]any] {
		effects := managedLoginEffects{transport: managedContextTransport(ctx, a.transport)}
		return PublicManagedRequestAuth(provider, pin, snapshot, tx, a, a, effects, effects, managedTables(), routingTables.Aliases, a.path)
	})
	if err != nil && ctx.Err() != nil {
		return nil, &credentialContextError{failure: err, done: ctx.Err()}
	}
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

// LoginCancelledError: the caller or the UI stopped a login (AUTH-24
// "cancelled"); nothing was saved.
type LoginCancelledError struct{}

func (e *LoginCancelledError) Error() string { return "login cancelled" }

// ManagedLoginUI shows notices (a device code, an authorization URL) and asks
// prompts (fields, the method picker). Prompt returns ok=false to cancel.
type ManagedLoginUI interface {
	Notify(notice map[string]any) error
	Prompt(prompt map[string]any) (answer string, ok bool, err error)
}

// ManagedAuthTransport performs one auth-server exchange. A failure that
// never reached the server reports network "refused"; one that may have
// (a timeout, a dropped connection) reports "timeout".
type ManagedAuthTransport func(method, url string, headers map[string]string, body []byte) (status int, contentType string, reply []byte, network string)

// ManagedLoginOptions: a nil Method lets the UI pick when more than one
// method is selectable; Replace names the connection being replaced.
type ManagedLoginOptions struct {
	Method          *string
	Answers         map[string]string
	Settings        map[string]string
	Replace         *string
	AllowUnverified bool
	Lifetime        time.Duration
	UI              ManagedLoginUI
	Transport       ManagedAuthTransport
}

type managedLoginEffects struct {
	ui        ManagedLoginUI
	transport ManagedAuthTransport
	callback  *managedCallback
	auth      *ManagedAuth
	cancel    *managedCancel
}

// As a login's clock the effects add its cancellation: the compiled check
// asks it first, and a real wait ends early when the login is cancelled.
func (e managedLoginEffects) ManagedWallMs() lmResult[*big.Int] { return e.auth.ManagedWallMs() }
func (e managedLoginEffects) ManagedMonotonicMs() lmResult[*big.Int] {
	return e.auth.ManagedMonotonicMs()
}
func (e managedLoginEffects) ManagedSleep(ms *big.Int) lmResult[struct{}] {
	if e.cancel == nil || !e.auth.realSleep || ms == nil || !ms.IsInt64() || ms.Int64() <= 0 {
		return e.auth.ManagedSleep(ms)
	}
	timer := time.NewTimer(time.Duration(ms.Int64()) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-e.cancel.wake:
	}
	return lmResult[struct{}]{}
}
func (e managedLoginEffects) ManagedCancelled() lmResult[bool] {
	return lmResult[bool]{Value: e.cancel != nil && e.cancel.cancelled()}
}

// ManagedLoginDismisser is optional on a ManagedLoginUI: when the browser's
// return reaches the loopback listener first, the pending prompt is dismissed
// and its late answer ignored (AUTH-16).
type ManagedLoginDismisser interface {
	Dismiss(prompt map[string]any)
}

// managedCallback is one sign-in attempt's loopback listener (AUTH-18): bound
// to 127.0.0.1 only, one-shot, and every verdict on a browser request is the
// compiled ManagedCallbackVerdict; this type only serves the page it returns.
type managedCallback struct {
	monotonic func() time.Duration
	mu        sync.Mutex
	server    *http.Server
	path      string
	state     string
	used      bool
	denied    bool
	code      string
	done      chan struct{}
	pending   chan managedPromptAnswer
}

type managedPromptAnswer struct {
	text string
	ok   bool
	err  error
}

// ManagedCallbackVerdict is the listener's verdict on one browser request:
// target is the raw request target, lineBytes the request line's length and
// headerBytes the sum of header name and value lengths.
func ManagedCallbackVerdict(expectedPath, target string, lineBytes, headerBytes int, expectedState string, used bool) (map[string]any, error) {
	result := PublicManagedCallbackVerdict(expectedPath, target, big.NewInt(int64(lineBytes)), big.NewInt(int64(headerBytes)), expectedState, used)
	if result.Failure != nil {
		return nil, fmt.Errorf("%s: %s", result.Failure.Type, result.Failure.Message)
	}
	plain, err := managedPlain(result.Value)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

func (c *managedCallback) open(path string, port int, redirectHost, state string) (string, bool) {
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return "", false
	}
	c.path, c.state, c.done = path, state, make(chan struct{})
	c.server = &http.Server{Handler: http.HandlerFunc(c.serve), ReadHeaderTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	go c.server.Serve(listener)
	host := redirectHost
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		host = "[" + host + "]"
	}
	return fmt.Sprintf("http://%s:%d%s", host, listener.Addr().(*net.TCPAddr).Port, path), true
}

func (c *managedCallback) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		managedCallbackPage(w, http.StatusNotImplemented, "<!doctype html><title>Unsupported method</title>")
		return
	}
	headerBytes := len("Host") + len(r.Host)
	for name, values := range r.Header {
		for _, value := range values {
			headerBytes += len(name) + len(value)
		}
	}
	lineBytes := len(r.Method) + 1 + len(r.RequestURI) + 1 + len(r.Proto)
	c.mu.Lock()
	defer c.mu.Unlock()
	verdict, err := ManagedCallbackVerdict(c.path, r.RequestURI, lineBytes, headerBytes, c.state, c.used)
	if err != nil {
		managedCallbackPage(w, http.StatusInternalServerError, "<!doctype html><title>Error</title>")
		return
	}
	switch verdict["outcome"] {
	case "code":
		c.code, _ = verdict["code"].(string)
		c.used = true
		close(c.done)
	case "denied":
		c.denied, c.used = true, true
		close(c.done)
	}
	number, _ := verdict["status"].(json.Number)
	status, _ := number.Int64()
	body, _ := verdict["body"].(string)
	managedCallbackPage(w, int(status), body)
}

func managedCallbackPage(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	io.WriteString(w, body)
	// The serving callback holds the completion lock while flushing; a fast
	// failed exchange must not close the listener before its page is written.
	_ = http.NewResponseController(w).Flush()
}

func (c *managedCallback) close() {
	if c == nil || c.server == nil {
		return
	}
	c.server.Close()
	c.server = nil
}

func (e managedLoginEffects) ManagedCallbackOpen(path string, port *big.Int, redirectHost, state string) lmResult[ManagedListenerOpen] {
	if e.callback == nil || e.ui == nil || port == nil || !port.IsInt64() {
		return lmResult[ManagedListenerOpen]{Value: ManagedListenerOpen{}}
	}
	uri, ok := e.callback.open(path, int(port.Int64()), redirectHost, state)
	return lmResult[ManagedListenerOpen]{Value: ManagedListenerOpen{Opened: ok, RedirectUri: uri}}
}

// ManagedCallbackRace waits for whichever comes first: the listener's verdict
// ending the wait, the person's answer to the prompt, or the deadline. A
// prompt still open after an earlier round keeps its place.
func (e managedLoginEffects) ManagedCallbackRace(prompt map[string]any, deadline *big.Int) lmResult[ManagedRace] {
	c := e.callback
	if c == nil || c.done == nil {
		return lmResult[ManagedRace]{Value: ManagedRace{Kind: "expired"}}
	}
	plain, err := managedPlain(prompt)
	if err != nil {
		return lmResult[ManagedRace]{Value: ManagedRace{Kind: "ui_error", Text: "TypeError"}}
	}
	won := func() lmResult[ManagedRace] {
		if dismisser, ok := e.ui.(ManagedLoginDismisser); ok && c.pending != nil {
			dismisser.Dismiss(plain.(map[string]any))
		}
		c.pending = nil
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.denied {
			return lmResult[ManagedRace]{Value: ManagedRace{Kind: "denied"}}
		}
		return lmResult[ManagedRace]{Value: ManagedRace{Kind: "callback", Code: c.code}}
	}
	select {
	case <-c.done:
		return won()
	default:
	}
	if c.pending == nil {
		answers := make(chan managedPromptAnswer, 1)
		c.pending = answers
		go func() {
			text, ok, err := e.ui.Prompt(plain.(map[string]any))
			answers <- managedPromptAnswer{text, ok, err}
		}()
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-c.done:
			return won()
		case answer := <-c.pending:
			c.pending = nil
			switch {
			case answer.err != nil:
				return lmResult[ManagedRace]{Value: ManagedRace{Kind: "ui_error", Text: fmt.Sprintf("%T", answer.err)}}
			case !answer.ok:
				return lmResult[ManagedRace]{Value: ManagedRace{Kind: "cancelled"}}
			}
			return lmResult[ManagedRace]{Value: ManagedRace{Kind: "manual", Text: answer.text}}
		case <-tick.C:
			if deadline != nil && deadline.IsInt64() && c.monotonic().Milliseconds() >= deadline.Int64() {
				return lmResult[ManagedRace]{Value: ManagedRace{Kind: "expired"}}
			}
		}
	}
}

func (e managedLoginEffects) ManagedCallbackClose() lmResult[struct{}] {
	e.callback.close()
	return lmResult[struct{}]{}
}

func (e managedLoginEffects) ManagedHttpExchange(method, url string, headers map[string]any, contentType, body string) lmResult[ManagedHTTPReply] {
	plain := map[string]string{}
	for k, v := range headers {
		plain[k], _ = v.(string)
	}
	var data []byte
	if body != "" || method != "GET" {
		data = []byte(body)
	}
	status, replyType, reply, network := e.transport(method, url, plain, data)
	return lmResult[ManagedHTTPReply]{Value: ManagedHTTPReply{Network: network, Status: big.NewInt(int64(status)), ContentType: replyType, Body: string(reply)}}
}

func (e managedLoginEffects) ManagedUiNotify(notice map[string]any) lmResult[struct{}] {
	if e.ui == nil {
		return lmResult[struct{}]{} // renewal runs without a UI: notices are dropped
	}
	plain, err := managedPlain(notice)
	if err == nil {
		err = e.ui.Notify(plain.(map[string]any))
	}
	if err != nil {
		return lmResultError[struct{}](lmError{"LoginCancelled", "{}"})
	}
	return lmResult[struct{}]{}
}

func (e managedLoginEffects) ManagedUiPrompt(prompt map[string]any) lmResult[ManagedAnswer] {
	if e.ui == nil {
		return lmResult[ManagedAnswer]{Value: ManagedAnswer{}}
	}
	plain, err := managedPlain(prompt)
	if err != nil {
		return lmResultError[ManagedAnswer](lmError{"LoginCancelled", "{}"})
	}
	answer, ok, err := e.ui.Prompt(plain.(map[string]any))
	if err != nil {
		return lmResultError[ManagedAnswer](lmError{"LoginCancelled", "{}"})
	}
	return lmResult[ManagedAnswer]{Value: ManagedAnswer{Answered: ok, Text: answer}}
}

// managedContextTransport ends an auth exchange with ctx: refused when ctx
// has ended before sending, a timeout when it ends while the exchange runs.
func managedContextTransport(ctx context.Context, inner ManagedAuthTransport) ManagedAuthTransport {
	if inner == nil {
		inner = DefaultManagedAuthTransport
	}
	if ctx.Done() == nil {
		return inner
	}
	return func(method, url string, headers map[string]string, body []byte) (int, string, []byte, string) {
		if ctx.Err() != nil {
			return 0, "", nil, "refused"
		}
		type reply struct {
			status      int
			contentType string
			body        []byte
			network     string
		}
		done := make(chan reply, 1)
		go func() {
			status, contentType, data, network := inner(method, url, headers, body)
			done <- reply{status, contentType, data, network}
		}()
		select {
		case r := <-done:
			return r.status, r.contentType, r.body, r.network
		case <-ctx.Done():
			return 0, "", nil, "timeout"
		}
	}
}

// DefaultManagedAuthTransport sends over HTTPS with a 30 s budget and no
// redirects, reading at most 1 MiB + 1 bytes.
func DefaultManagedAuthTransport(method, target string, headers map[string]string, body []byte) (int, string, []byte, string) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequest(method, target, reader)
	if err != nil {
		return 0, "", nil, "refused"
	}
	for k, v := range headers {
		request.Header.Set(k, v)
	}
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		var dns *net.DNSError
		var op *net.OpError
		if errors.As(err, &dns) || (errors.As(err, &op) && op.Op == "dial") {
			return 0, "", nil, "refused"
		}
		return 0, "", nil, "timeout"
	}
	defer response.Body.Close()
	reply, err := io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
	if err != nil {
		return 0, "", nil, "timeout"
	}
	return response.StatusCode, response.Header.Get("Content-Type"), reply, ""
}

// Login runs one sign-in to completion and saves the connection before it
// returns (AUTH-16–19): method choice, field prompts, the provider's flow,
// then a commit by identity generation. Any failure releases the reservation.
func (a *ManagedAuth) Login(provider string, options ManagedLoginOptions) (map[string]any, error) {
	if options.UI == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "Login needs a ManagedLoginUI"}
	}
	transport := options.Transport
	if transport == nil {
		transport = DefaultManagedAuthTransport
	}
	lifetime := options.Lifetime
	if lifetime <= 0 {
		lifetime = 15 * time.Minute
	}
	var method, swap any
	if options.Method != nil {
		method = *options.Method
	}
	if options.Replace != nil {
		swap = *options.Replace
	}
	given := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	cancel := &managedCancel{wake: make(chan struct{})}
	canonical := a.canonicalProvider(provider)
	a.loginsMu.Lock()
	a.logins[canonical] = cancel
	a.loginsMu.Unlock()
	defer func() {
		a.loginsMu.Lock()
		if a.logins[canonical] == cancel {
			delete(a.logins, canonical)
		}
		a.loginsMu.Unlock()
	}()
	effects := managedLoginEffects{ui: options.UI, transport: transport, callback: &managedCallback{monotonic: a.monotonic}, auth: a, cancel: cancel}
	defer effects.callback.close()
	out, err := managedCall(a, func(tx *managedTx) lmResult[any] {
		return PublicManagedLogin(provider, method, given(options.Answers), given(options.Settings), swap, options.AllowUnverified, big.NewInt(lifetime.Milliseconds()),
			tx, effects, a, effects, effects, managedTables(), routingTables.Aliases, a.path)
	})
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

func managedNames(apiKeys []string) []any {
	out := []any{}
	for _, name := range apiKeys {
		out = append(out, name)
	}
	return out
}

func managedEnv(env map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range env {
		out[k] = v
	}
	return out
}

// ExplainAuth is explain_auth under this managed scope (AUTH-15 mode B, AUTH-7):
// the explicit api_keys entry, the saved connection, then environment keys
// shown as not consulted, then a keyless server's placeholder. Store reads only.
func (a *ManagedAuth) ExplainAuth(provider string, apiKeys []string, env map[string]string) (map[string]any, error) {
	out, err := managedCall(a, func(tx *managedTx) lmResult[map[string]any] {
		return PublicManagedExplain(provider, managedNames(apiKeys), managedEnv(env), rt_table("provider_env_keys"), tx, a, managedTables(), routingTables.Aliases, a.path)
	})
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

// RouteSettings are the host settings a managed router gives model's provider:
// the saved connection's settings unless an explicit key is used, then the
// router's settings entry, the environment, the cloud profile and defaults.
func (a *ManagedAuth) RouteSettings(model string, apiKeys []string, settings map[string]map[string]string, env map[string]string, reader TextFileReader) (map[string]any, error) {
	resolution, err := ResolveModel(model, nil)
	if err != nil {
		return nil, err
	}
	entries := map[string]any{}
	for provider, values := range settings {
		entries[provider] = managedEnv(values)
	}
	if reader == nil {
		reader = localTextFileReader{}
	}
	effects := managedLoginEffects{transport: a.transport}
	out, err := managedCall(a, func(tx *managedTx) lmResult[map[string]any] {
		return PublicManagedRouteSettings(resolution.Provider, managedNames(apiKeys), entries, managedEnv(env), rt_table("provider_env_keys"), rt_table("provider_key_policies"),
			rt_table("provider_hosts"), nativeTextFileSource{reader}, tx, a, a, effects, effects, managedTables(), routingTables.Aliases, a.path)
	})
	if err != nil {
		return nil, err
	}
	plain, err := managedPlain(out)
	if err != nil {
		return nil, err
	}
	return plain.(map[string]any), nil
}

// TypeSafeRequestBuild is the authenticated systemone request and the
// adaptations recorded while building it.
type TypeSafeRequestBuild struct {
	Request            TransportRequest
	Adaptations        []*Adaptation
	Source, SourceKind string
}

func (v TypeSafeRequestBuild) String() string   { return "TypeSafeRequestBuild(<redacted>)" }
func (v TypeSafeRequestBuild) GoString() string { return v.String() }

// TypeSafeRequestOptions supplies endpoint/host evidence and credential sources.
type TypeSafeRequestOptions struct {
	Adaptations  string
	Stream       bool
	BaseURL      string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Credential   any
	Configured   map[string]any
	Env          map[string]string
	MediaReader  MediaFileReader
	Clock        Clock
}

// typeSafeFailure maps a compiled refusal whose message carries JSON fields.
func typeSafeFailure(failure *lmError, provider string) error {
	var fields map[string]any
	if json.Unmarshal([]byte(failure.Message), &fields) != nil {
		return nativeChatRequestFailure(failure, provider)
	}
	message, _ := fields["message"].(string)
	options := ErrorOptions{Provider: &provider}
	if feature, ok := fields["feature"].(string); ok && feature != "" {
		options.Feature = &feature
	}
	if name, ok := fields["provider"].(string); ok {
		options.Provider = &name
	}
	if status, ok := fields["status"].(float64); ok {
		number := json.Number(strconv.FormatInt(int64(status), 10))
		options.Status = &number
	}
	if id, ok := fields["request_id"].(string); ok {
		options.RequestID = &id
	}
	native, err := NewError(ErrorKind(failure.Type), message, options)
	if err != nil {
		return err
	}
	return native
}

// BuildTypeSafeRequest composes the one POST /v1/systemone a judgments
// Request becomes (MAP-14): the user part as Jev's state, images as assets,
// the json_schema judgments as questions. Requests Jev cannot answer are
// refused before the wire (UnsupportedFeatureError naming the field).
func BuildTypeSafeRequest(provider string, request Request, options TypeSafeRequestOptions) (TypeSafeRequestBuild, error) {
	var out TypeSafeRequestBuild
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return out, err
	}
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"adaptations": options.Adaptations, "stream": options.Stream, "base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	media := &nativeMediaBytesSource{reader: options.MediaReader}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicTypesafeRequest(provider, canonical, settings, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names,
		nativeConfiguredCredentialSource{configured}, profile, media, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases)
	if media.failure != nil {
		return out, media.failure
	}
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, typeSafeFailure(checked.Failure, provider)
	}
	mapped := checked.Value
	if mapped.CredentialHint != "" || mapped.Payload.Scope.ErrorKind != "" {
		scope := mapped.Payload.Scope
		var hint *string
		if mapped.CredentialHint != "" {
			hint = &mapped.CredentialHint
		}
		failure, err := NewError(ErrorKind(scope.ErrorKind), scope.ErrorMessage, ErrorOptions{Provider: &scope.Provider, CredentialHint: hint})
		if err != nil {
			return out, err
		}
		return out, failure
	}
	records, err := nativeChatScopeRecords(mapped.Payload.Scope)
	if err != nil {
		return out, err
	}
	headers := map[string]string{}
	for k, v := range mapped.Headers {
		parsed := lmJSONString(v)
		if parsed.Failure != nil {
			return out, coreNativeFailure(parsed.Failure)
		}
		headers[k] = parsed.Value
	}
	out.Request = TransportRequest{Method: mapped.Method, URL: mapped.Url, Headers: headers, Body: []byte(mapped.Body)}
	out.Adaptations, out.Source, out.SourceKind = records, mapped.Source, mapped.SourceKind
	return out, nil
}

// ParseTypeSafeResponse reads a systemone reply into one DataPart: the answer
// per judgment, its distribution and method provider_classification. A reply
// that does not answer exactly the declared judgments is a ProviderError.
func ParseTypeSafeResponse(value any, request Request, status int64, headers []HeaderField) (*Response, error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	if err := strictJSON(value); err != nil {
		return nil, err
	}
	var requestID any
	for _, header := range headers {
		if strings.EqualFold(header.Name, "x-typesafe-request-id") && header.Value != "" {
			requestID = header.Value
			break
		}
	}
	checked := PublicTypesafeResponse(value, canonical, big.NewInt(status), requestID)
	if checked.Failure != nil {
		return nil, typeSafeFailure(checked.Failure, "typesafe")
	}
	return callNative[*Response](checked.Value, lm_read_response)
}

// ProviderLMOptions configures the adapter a provider string names. Fields
// mirror the per-dialect request options; each dialect reads the ones it has.
type ProviderLMOptions struct {
	// LiveCloseTimeout is forwarded to the Responses/Realtime client only.
	LiveCloseTimeout *time.Duration
	LiveDial         func(context.Context, string, map[string]string) (LiveSocket, error)
	Compat           any
	BaseModels       map[string]string
	AccountID        string
	Adaptations      string
	BaseURL          string
	HostSettings     map[string]string
	HostProfile      HostSettingProvider
	Credential       any
	Configured       map[string]any
	Env              map[string]string
	MediaReader      MediaFileReader
	Clock            Clock
	// Complete and Stream only: the HTTP transport (nil: a native one built
	// from HTTP) and the SSE limits.
	Transport HTTPTransport
	HTTP      HTTPTransportOptions
	SSE       SSEOptions
	// declared: built by a router carrying managed auth, the only owner a
	// declared connection-only provider may have.
	declared bool
	// origin: where a router's credential came from when the value alone
	// cannot say (a managed connection, a local placeholder); AUTH-1.
	origin map[string]any
}

// ProviderRequestBuild is one authenticated wire request and the MAP-13
// adaptations made building it.
type ProviderRequestBuild struct {
	Request     TransportRequest
	Adaptations []*Adaptation
}

func (v ProviderRequestBuild) String() string   { return "ProviderRequestBuild(<redacted>)" }
func (v ProviderRequestBuild) GoString() string { return v.String() }

// ProviderLM is the adapter a provider string names (the reference's
// adapter_for_provider): one value that builds requests, reads replies and
// replays streams in that provider's dialect under its declared compatibility.
// The dialect and reply bindings come from compiled tables; this type only
// dispatches to the per-dialect public functions.
type ProviderLM struct {
	provider, dialect string
	cloud             bool
	options           ProviderLMOptions
	mu                sync.Mutex
	client            any
	owned             io.Closer
	closed            bool
	access            map[string]any
}

func (p *ProviderLM) String() string   { return "ProviderLM(" + p.provider + ")" }
func (p *ProviderLM) GoString() string { return p.String() }

// Provider is the canonical provider name; Dialect is chat, anthropic,
// gemini, responses or typesafe.
func (p *ProviderLM) Provider() string { return p.provider }
func (p *ProviderLM) Dialect() string  { return p.dialect }

// Cloud reports whether the door authenticates through a cloud credential chain.
func (p *ProviderLM) Cloud() bool { return p.cloud }

func NewProviderLM(provider string, options ProviderLMOptions) (*ProviderLM, error) {
	timeout, timeoutErr := nativeRealtimeCloseTimeout(options.LiveCloseTimeout)
	if timeoutErr != nil {
		return nil, timeoutErr
	}
	options.LiveCloseTimeout = timeout
	if err := strictJSON(provider); err != nil {
		return nil, err
	}
	route := PublicProviderLmRoute(provider, tables)
	if declaredProviders()[provider] && !options.declared {
		// Only a router carrying managed auth may build a declared provider.
		route = PublicProviderLmRoute("", tables)
	}
	if route.Failure != nil {
		return nil, coreNativeFailure(route.Failure)
	}
	cloud, _ := route.Value["cloud"].(bool)
	access, _ := route.Value["access"].(map[string]any)
	return &ProviderLM{provider: route.Value["provider"].(string), dialect: route.Value["dialect"].(string), cloud: cloud, options: options, access: access}, nil
}

// Host representation classification only; no provider/callback is invoked.
func nativeDirectWireOrigin(input any) map[string]any {
	if wrapped, ok := input.(*requestCredential); ok {
		input = wrapped.inner
	}
	switch credential := input.(type) {
	case *CloudCredentialProvider:
		source := credential.Source()
		if source == nil {
			return map[string]any{"source": "callable", "sent": "token"}
		}
		cloud := map[string]any{"label": source.Label}
		if source.Named != nil {
			cloud["named"] = *source.Named
		}
		out := map[string]any{"source": "cloud", "cloud": cloud, "sent": "token"}
		if source.ExpiresAt != nil {
			out["expires"] = *source.ExpiresAt
		}
		return out
	case CredentialProvider, func() (any, error):
		return map[string]any{"source": "callable"}
	case BearerToken, *BearerToken:
		return map[string]any{"source": "explicit", "sent": "token"}
	case string:
		if credential == "" {
			break
		}
		return map[string]any{"source": "explicit", "sent": sentCredentialKind(credential)}
	case APIKey:
		return map[string]any{"source": "explicit", "sent": sentCredentialKind(credential.Value)}
	case *APIKey:
		return map[string]any{"source": "explicit", "sent": sentCredentialKind(credential.Value)}
	case nil:
	default:
		return map[string]any{"source": "explicit"}
	}
	return nil
}

// credentialOrigin describes where this adapter's credential comes from for
// AUTH-1 provenance; the compiled wire_auth rules turn it into the sentence.
// Never a value: a callable is not inspected, a key is only classified.
func (p *ProviderLM) credentialOrigin() map[string]any {
	if p.options.origin != nil {
		out := map[string]any{}
		for k, v := range p.options.origin {
			out[k] = v
		}
		return out
	}
	if origin := nativeDirectWireOrigin(p.options.Credential); origin != nil {
		return origin
	}
	// Use the immutable snapshots that prepared the request, never re-read
	// process environment or invoke a configured provider to format a failure.
	env, configured := p.options.Env, p.options.Configured
	p.mu.Lock()
	client := p.client
	p.mu.Unlock()
	switch c := client.(type) {
	case *OpenAIChatLM:
		env, configured = c.options.Env, c.options.Configured
	case *AnthropicLM:
		env, configured = c.options.Env, c.options.Configured
	case *GeminiLM:
		env, configured = c.options.Env, c.options.Configured
	case *ResponsesLM:
		env, configured = c.options.Env, c.options.Configured
	}
	names := make([]any, 0, len(configured))
	for name := range configured {
		names = append(names, name)
	}
	environment := map[string]any{}
	for name, value := range env {
		environment[name] = value
	}
	planned := PublicWireOriginPlan(p.provider, names, environment, p.access, tables, routingTables.Aliases)
	if planned.Failure != nil {
		return map[string]any{"source": "none"}
	}
	if entry, ok := planned.Value.Entry.(string); ok {
		value := configured[entry]
		_, provider := value.(CredentialProvider)
		_, function := value.(func() (any, error))
		selected := PublicWireConfiguredOrigin(provider || function)
		if selected.Failure == nil {
			return selected.Value
		}
		return map[string]any{"source": "none"}
	}
	return planned.Value.Origin
}

// sentCredentialKind classifies a key string the way the request sends it.
func sentCredentialKind(value string) string {
	if result := PublicWireSentKind(value); result.Failure == nil {
		return result.Value
	}
	return "key"
}

// wireError gives an AuthError this adapter raised from the wire its door's
// key variables, any re-login hint and where its credential came from
// (AUTH-1). Every other error, and any failure to enrich, passes through.
func (p *ProviderLM) wireError(err error) error {
	native, ok := err.(*Error)
	if !ok || native == nil || !native.IsA(ErrorKind("AuthError")) {
		return err
	}
	metadata, failure := errorMetadata(native.Kind, native.Message, native.nativeOptions())
	if failure != nil {
		return err
	}
	now := time.Now()
	if p.options.Clock != nil {
		now = p.options.Clock.Now()
	}
	access := p.access
	if access == nil {
		access = map[string]any{}
	}
	updated := PublicWireAuthError(string(native.Kind), metadata, access, p.credentialOrigin(), big.NewInt(now.Unix()))
	if updated.Failure != nil {
		return err
	}
	enriched, failure := errorFromMetadataAttached(native.Kind, updated.Value, native.StreamAssembly, native.CollectionLimit)
	if failure != nil {
		return err
	}
	return enriched
}

// BuildRequest builds the authenticated wire request for one canonical Request.
func (p *ProviderLM) BuildRequest(request Request, stream bool) (ProviderRequestBuild, error) {
	o := p.options
	var out ProviderRequestBuild
	var err error
	switch p.dialect {
	case "chat":
		var built OpenAIChatRequestBuild
		built, err = BuildOpenAIChatRequest(p.provider, request, OpenAIChatRequestOptions{Compat: o.Compat, BaseModels: o.BaseModels, Adaptations: o.Adaptations, Stream: stream, BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock})
		out = ProviderRequestBuild{built.Request, built.Adaptations}
	case "anthropic":
		var built AnthropicRequestBuild
		built, err = BuildAnthropicRequest(p.provider, request, AnthropicRequestOptions{Compat: o.Compat, Adaptations: o.Adaptations, Stream: stream, BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock})
		out = ProviderRequestBuild{built.Request, built.Adaptations}
	case "gemini":
		var built GeminiRequestBuild
		built, err = BuildGeminiRequest(p.provider, request, GeminiRequestOptions{Adaptations: o.Adaptations, Stream: stream, BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock})
		out = ProviderRequestBuild{built.Request, built.Adaptations}
	case "responses":
		var built ResponsesRequestBuild
		built, err = BuildResponsesRequest(p.provider, request, ResponsesRequestOptions{Compat: o.Compat, AccountID: o.AccountID, Adaptations: o.Adaptations, Stream: stream, BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock})
		out = ProviderRequestBuild{built.Request, built.Adaptations}
	default:
		var built TypeSafeRequestBuild
		built, err = BuildTypeSafeRequest(p.provider, request, TypeSafeRequestOptions{Adaptations: o.Adaptations, Stream: stream, BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock})
		out = ProviderRequestBuild{built.Request, built.Adaptations}
	}
	if err != nil {
		return ProviderRequestBuild{}, err
	}
	return out, nil
}

func (p *ProviderLM) replyBinding(request Request) (reasoningUsage, stopInText string, err error) {
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return "", "", err
	}
	binding := PublicProviderLmBinding(p.provider, canonical, tables)
	if binding.Failure != nil {
		return "", "", coreNativeFailure(binding.Failure)
	}
	reasoningUsage, _ = binding.Value["reasoning_usage"].(string)
	stopInText, _ = binding.Value["stop_in_text"].(string)
	return reasoningUsage, stopInText, nil
}

// ParseResponse reads one complete HTTP reply. A non-2xx status becomes the
// provider's typed error, as the transport-level reader classifies it.
func (p *ProviderLM) ParseResponse(request Request, status int64, headers []HeaderField, body []byte) (*Response, error) {
	if status < 200 || status > 299 {
		if p.dialect != "typesafe" {
			if _, err := ParseHTTPJSONReply(p.provider, status, headers, body, HTTPJSONReplyOptions{Clock: p.options.Clock}); err != nil {
				return nil, err
			}
		}
	}
	reasoningUsage, stopInText, err := p.replyBinding(request)
	if err != nil {
		return nil, err
	}
	raw := json.RawMessage(body)
	switch p.dialect {
	case "chat":
		return ParseOpenAIChatResponse(raw, request, OpenAIChatResponseOptions{ReasoningUsage: reasoningUsage, StopInText: stopInText})
	case "anthropic":
		return ParseAnthropicResponse(raw, request, AnthropicResponseOptions{StopInText: stopInText})
	case "gemini":
		return ParseGeminiResponse(raw, request, GeminiResponseOptions{Provider: p.provider})
	case "responses":
		return ParseOpenAIResponsesResponse(raw, request)
	default:
		return ParseTypeSafeResponse(raw, request, status, headers)
	}
}

// ReplayStream decodes one recorded SSE body into canonical events (MAP-3
// coalesced, MAP-22 returned stops normalized) and assembles the Response.
// On an assembly refusal the events read so far are returned with the error.
func (p *ProviderLM) ReplayStream(ctx context.Context, request Request, body []byte) ([]StreamEvent, *Response, error) {
	events := []StreamEvent{}
	reasoningUsage, stopInText, err := p.replyBinding(request)
	if err != nil {
		return events, nil, err
	}
	input := bytes.NewReader(body)
	frames, err := NewSSEReader(SSEByteSourceFunc(func(_ context.Context, b []byte) (int, error) { return input.Read(b) }), SSEOptions{})
	if err != nil {
		return events, nil, err
	}
	var adapter StreamEventSource
	switch p.dialect {
	case "chat":
		adapter, err = NewOpenAIChatStream(frames, OpenAIChatStreamOptions{ReasoningUsage: reasoningUsage})
	case "anthropic":
		adapter, err = NewAnthropicStream(frames, AnthropicStreamOptions{Model: request.Model})
	case "gemini":
		adapter, err = NewGeminiStream(frames, GeminiStreamOptions{Provider: p.provider})
	case "responses":
		adapter, err = NewOpenAIResponsesStream(frames, OpenAIResponsesStreamOptions{Model: request.Model})
	default:
		feature := "stream"
		err, _ = NewError(ErrorKind("UnsupportedFeatureError"), "the "+p.dialect+" dialect has no stream to replay", ErrorOptions{Provider: &p.provider, Feature: &feature})
	}
	if err != nil {
		return events, nil, err
	}
	var stop []string
	if request.Config != nil {
		stop = request.Config.Stop
	}
	stopped, err := NewReturnedStopStream(adapter, ReturnedStopOptions{StopInText: stopInText, Stop: stop})
	if err != nil {
		return events, nil, err
	}
	model := request.Model
	source, err := NewCoalescedStream(stopped, StreamCoalescerOptions{Model: &model})
	if err != nil {
		return events, nil, err
	}
	for {
		event, err := source.Recv(ctx)
		if err == io.EOF {
			break
		}
		if err != nil {
			return events, nil, err
		}
		events = append(events, event)
	}
	at := 0
	recorded := StreamEventSourceFunc(func(context.Context) (StreamEvent, error) {
		if at == len(events) {
			return StreamEvent{}, io.EOF
		}
		at++
		return events[at-1], nil
	})
	response, err := MaterializeResponse(ctx, recorded, request)
	return events, response, err
}

// ProviderStream is a live canonical event stream from Stream; Close is
// terminal and CleanupErrors reports failures releasing the connection.
type ProviderStream interface {
	Recv(ctx context.Context) (StreamEvent, error)
	Close() error
	CleanupErrors() []error
}

// dialectClient builds the provider's dialect client on first use; TypeSafe
// has none and sends through the transport directly.
func (p *ProviderLM) dialectClient() (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "ProviderLM is closed"}
	}
	if p.client != nil {
		return p.client, nil
	}
	o := p.options
	switch p.dialect {
	case "chat":
		client, err := NewOpenAIChatLM(OpenAIChatLMOptions{Provider: p.provider, Transport: o.Transport, HTTP: o.HTTP, SSE: o.SSE, Request: OpenAIChatRequestOptions{Compat: o.Compat, BaseModels: o.BaseModels, Adaptations: o.Adaptations, BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock}})
		if err != nil {
			return nil, err
		}
		client.origin = o.origin
		p.client = client
	case "anthropic":
		client, err := NewAnthropicLM(AnthropicLMOptions{Provider: p.provider, Transport: o.Transport, HTTP: o.HTTP, SSE: o.SSE, Request: AnthropicRequestOptions{Compat: o.Compat, Adaptations: o.Adaptations, BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock}})
		if err != nil {
			return nil, err
		}
		client.origin = o.origin
		p.client = client
	case "gemini":
		client, err := NewGeminiLM(GeminiLMOptions{Provider: p.provider, Transport: o.Transport, HTTP: o.HTTP, SSE: o.SSE, Request: GeminiRequestOptions{Adaptations: o.Adaptations, BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock}})
		if err != nil {
			return nil, err
		}
		client.origin = o.origin
		p.client = client
	case "responses":
		client, err := NewResponsesLM(ResponsesLMOptions{LiveCloseTimeout: o.LiveCloseTimeout, LiveDial: o.LiveDial, Provider: p.provider, Transport: o.Transport, HTTP: o.HTTP, SSE: o.SSE, Request: ResponsesRequestOptions{Compat: o.Compat, AccountID: o.AccountID, Adaptations: o.Adaptations, BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock}})
		if err != nil {
			return nil, err
		}
		client.origin = o.origin
		p.client = client
	default:
		transport := o.Transport
		if transport == nil {
			native, err := NewNetHTTPTransport(o.HTTP)
			if err != nil {
				return nil, err
			}
			transport, p.owned = native, native
		}
		p.client = transport
	}
	return p.client, nil
}

// Complete sends one request and returns the assembled Response.
func (p *ProviderLM) Complete(ctx context.Context, request Request) (*Response, error) {
	response, err := p.complete(ctx, request)
	if err != nil {
		return nil, p.wireError(err)
	}
	return response, nil
}

func (p *ProviderLM) complete(ctx context.Context, request Request) (*Response, error) {
	client, err := p.dialectClient()
	if err != nil {
		return nil, err
	}
	switch c := client.(type) {
	case *OpenAIChatLM:
		return c.Complete(ctx, request)
	case *AnthropicLM:
		return c.Complete(ctx, request)
	case *GeminiLM:
		return c.Complete(ctx, request)
	case *ResponsesLM:
		return c.Complete(ctx, request)
	}
	build, err := p.BuildRequest(request, false)
	if err != nil {
		return nil, err
	}
	reply, err := client.(HTTPTransport).Stream(ctx, build.Request)
	if err != nil {
		return nil, err
	}
	defer reply.Close()
	body, err := reply.ReadAll()
	if err != nil {
		return nil, err
	}
	return p.ParseResponse(request, reply.Status, reply.Headers, body)
}

// Stream sends one streaming request; a dialect without a stream is refused
// where its request builder refuses it.
func (p *ProviderLM) Stream(ctx context.Context, request Request) (ProviderStream, error) {
	stream, err := p.stream(ctx, request)
	if err != nil {
		return nil, p.wireError(err)
	}
	return stream, nil
}

func (p *ProviderLM) stream(ctx context.Context, request Request) (ProviderStream, error) {
	client, err := p.dialectClient()
	if err != nil {
		return nil, err
	}
	// A failed open returns a nil interface, never a typed nil stream.
	switch c := client.(type) {
	case *OpenAIChatLM:
		stream, err := c.Stream(ctx, request)
		if err != nil {
			return nil, err
		}
		return stream, nil
	case *AnthropicLM:
		stream, err := c.Stream(ctx, request)
		if err != nil {
			return nil, err
		}
		return stream, nil
	case *GeminiLM:
		stream, err := c.Stream(ctx, request)
		if err != nil {
			return nil, err
		}
		return stream, nil
	case *ResponsesLM:
		stream, err := c.Stream(ctx, request)
		if err != nil {
			return nil, err
		}
		return stream, nil
	}
	if _, err = p.BuildRequest(request, true); err != nil {
		return nil, err
	}
	feature := "stream"
	failure, _ := NewError(ErrorKind("UnsupportedFeatureError"), "the "+p.dialect+" dialect has no stream", ErrorOptions{Provider: &p.provider, Feature: &feature})
	return nil, failure
}

// Close releases the dialect client and any transport this adapter built.
// It is terminal and idempotent.
func (p *ProviderLM) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	// Dialect clients own what they built; a caller's transport is never closed.
	if closer, ok := p.client.(interface{ Close() error }); ok && p.dialect != "typesafe" {
		return closer.Close()
	}
	if p.owned != nil {
		return p.owned.Close()
	}
	return nil
}

// RouterOptions configures a Router. Credentials maps a canonical provider
// name to its credential (a string, credential value or CredentialProvider);
// providers without one resolve credentials from Env and Configured as
// their adapters do.
type RouterOptions struct {
	// LiveCloseTimeout is snapshotted here and validated by the selected adapter.
	LiveCloseTimeout *time.Duration
	LiveDial         func(context.Context, string, map[string]string) (LiveSocket, error)
	// Catalog (or Registry, which replaces it) is searched for model ids and
	// aliases before the built-in rules; nil means none was supplied.
	Catalog      []ModelInfo
	Registry     *ModelRegistry
	Credentials  map[string]any
	BaseModels   map[string]string
	Adaptations  string
	HostSettings map[string]string
	HostProfile  HostSettingProvider
	Configured   map[string]any
	Env          map[string]string
	MediaReader  MediaFileReader
	Clock        Clock
	Transport    HTTPTransport
	HTTP         HTTPTransportOptions
	SSE          SSEOptions
	// Managed attaches a scope's saved connections (AUTH-15 mode B): a
	// provider without a Credentials entry takes the saved connection's
	// credential, renewed per request, or a keyless local server's
	// placeholder. Environment keys are then never consulted.
	Managed *ManagedAuth
}

// Router is the core loop's entry point (api-family "The core loop"): a
// model string resolves through the compiled router to a provider and model,
// and the call runs through that provider's ProviderLM.
type Router struct {
	options  RouterOptions
	mu       sync.Mutex
	adapters map[string]*ProviderLM
	closed   bool
	// pin is a bound client's [connection id, identity generation]: every
	// request-time resolution is checked against it (AUTH-20.1, AUTH-23).
	pin []string
}

func NewRouter(options RouterOptions) *Router {
	if options.LiveCloseTimeout != nil {
		copy := *options.LiveCloseTimeout
		options.LiveCloseTimeout = &copy
	}
	return &Router{options: options, adapters: map[string]*ProviderLM{}}
}

func (r *Router) String() string   { return "Router(<redacted>)" }
func (r *Router) GoString() string { return r.String() }

// Resolve names the provider and provider-side model a model string routes to.
func (r *Router) Resolve(model string) (Resolution, error) {
	models := r.options.Catalog
	if r.options.Registry != nil {
		models = r.options.Registry.List("")
	}
	if r.options.Managed == nil {
		return ResolveModel(model, models)
	}
	// A router carrying managed auth also routes the declared connection-only
	// providers (login/declared.py), by prefix, object or catalog, never by rule.
	catalog := []any{}
	for _, m := range models {
		aliases := []any{}
		for _, v := range m.Aliases {
			aliases = append(aliases, v)
		}
		catalog = append(catalog, map[string]any{"id": m.ID, "provider": m.Provider, "aliases": aliases})
	}
	return decodeResult(lm_resolve_model_explained(model, &catalog, models != nil, managedRoutingTables()))
}

// declaredProviders are the connection-only providers with no lm15 wire
// receipt (AUTH-26). Their rows are kept apart in the table data and merged
// at load so a managed router's adapters can read them; routing, adapters
// and managed discovery still exclude them unless the router carries managed auth.
func declaredProviders() map[string]bool {
	out := map[string]bool{}
	if declared, ok := tables["declared_providers"].(map[string]any); ok {
		for id := range declared {
			out[id] = true
		}
	}
	return out
}

// pristineModelListingDoors is the receipted door table, read before the
// declared rows are merged: managed discovery derives methods from it.
var pristineModelListingDoors = rt_table("model_listing_doors")

func init() {
	declared, _ := tables["declared_providers"].(map[string]any)
	for provider, raw := range declared {
		rows, _ := raw.(map[string]any)
		for table, row := range rows {
			old, _ := tables[table].(map[string]any)
			merged := make(map[string]any, len(old)+1)
			for k, v := range old {
				merged[k] = v
			}
			if strings.HasSuffix(table, "_presets") || strings.HasSuffix(table, "_preset_base_urls") {
				for name, preset := range row.(map[string]any) {
					merged[name] = preset
				}
			} else {
				merged[provider] = row
			}
			tables[table] = merged
		}
		if dialect, ok := rows["provider_error_dialects"].(string); ok {
			errorDialects[provider] = dialect
		}
	}
}

func managedRoutingTables() RoutingTables {
	routed := RoutingTables{Aliases: routingTables.Aliases, Providers: map[string]string{}, Litellm: routingTables.Litellm, Rules: routingTables.Rules}
	for k, v := range routingTables.Providers {
		routed.Providers[k] = v
	}
	for id := range declaredProviders() {
		routed.Providers[id] = id
	}
	return routed
}

// Adapter returns the router's ProviderLM for a provider, building it once.
func (r *Router) Adapter(provider string) (*ProviderLM, error) {
	return r.adapter(context.Background(), provider)
}

// adapter builds with ctx: a saved connection's first request-time resolution
// (a renewal, when due) ends with the request that asked for it.
func (r *Router) adapter(ctx context.Context, provider string) (*ProviderLM, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, &ValidationError{Type: "RuntimeError", Message: "Router is closed"}
	}
	if adapter, ok := r.adapters[provider]; ok {
		return adapter, nil
	}
	o := r.options
	timeout, timeoutErr := nativeRealtimeCloseTimeout(o.LiveCloseTimeout)
	if timeoutErr != nil {
		return nil, timeoutErr
	}
	options := ProviderLMOptions{LiveCloseTimeout: timeout, LiveDial: o.LiveDial, Credential: o.Credentials[provider], BaseModels: o.BaseModels, Adaptations: o.Adaptations, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock, Transport: o.Transport, HTTP: o.HTTP, SSE: o.SSE}
	_, explicit := o.Credentials[provider]
	if o.Managed != nil && !explicit {
		if err := r.managedSource(ctx, provider, &options); err != nil {
			return nil, err
		}
	}
	if o.Managed == nil && !explicit {
		route := PublicProviderLmRoute(provider, tables)
		if route.Failure == nil && route.Value["cloud"] == true {
			options.Credential = NewCloudCredentialProvider(route.Value["provider"].(string), CloudResolveOptions{Env: o.Env, Settings: o.HostSettings, Clock: o.Clock})
		}
	}
	options.declared = o.Managed != nil
	adapter, err := NewProviderLM(provider, options)
	if err != nil {
		return nil, err
	}
	r.adapters[provider] = adapter
	return adapter, nil
}

func (r *Router) route(ctx context.Context, request Request) (*ProviderLM, Request, error) {
	resolution, err := r.Resolve(request.Model)
	if err != nil {
		return nil, request, err
	}
	adapter, err := r.adapter(ctx, resolution.Provider)
	if err != nil {
		return nil, request, err
	}
	request.Model = resolution.Model
	return adapter, request, nil
}

// Complete resolves request.Model and completes through the resolved provider.
func (r *Router) Complete(ctx context.Context, request Request) (*Response, error) {
	adapter, routed, err := r.route(ctx, request)
	if err != nil {
		return nil, err
	}
	return adapter.Complete(ctx, routed)
}

// Stream resolves request.Model and streams through the resolved provider.
func (r *Router) Stream(ctx context.Context, request Request) (ProviderStream, error) {
	adapter, routed, err := r.route(ctx, request)
	if err != nil {
		return nil, err
	}
	return adapter.Stream(ctx, routed)
}

// Close closes every adapter the router built. It is terminal.
func (r *Router) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	var failures []error
	for _, adapter := range r.adapters {
		if err := adapter.Close(); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// managedSource binds a managed router's credential for provider (AUTH-15
// mode B). The compiled policy decides; this only performs the effects.
func (r *Router) managedSource(ctx context.Context, provider string, options *ProviderLMOptions) error {
	managed := r.options.Managed
	env := r.options.Env
	if env == nil {
		env = map[string]string{}
		for _, entry := range os.Environ() {
			if name, value, ok := strings.Cut(entry, "="); ok {
				env[name] = value
			}
		}
	}
	saved, failure := managed.RequestAuthContext(ctx, provider, r.pin, env)
	outcome := map[string]any{"ok": failure == nil}
	loggedOut := false
	if failure == nil {
		outcome["value"] = saved
	} else {
		var native *Error
		if !errors.As(failure, &native) || ctx.Err() != nil {
			return failure
		}
		fields := map[string]any{"type": string(native.Kind)}
		if native.Reason != nil {
			fields["reason"] = *native.Reason
		}
		outcome["error"] = fields
		if status, err := managed.Status(provider); err == nil {
			loggedOut, _ = status["logged_out"].(bool)
		}
	}
	plan := PublicRouterManagedSource(provider, outcome, loggedOut, tables)
	if plan.Failure != nil {
		return managedFailure(plan.Failure)
	}
	// Environment keys are never a credential source under a managed Auth.
	options.Env = map[string]string{}
	switch plan.Value["source"] {
	case "placeholder":
		options.Credential, _ = plan.Value["credential"].(string)
		options.origin = map[string]any{"source": "placeholder"}
	case "cloud":
		named, _ := plan.Value["named"].(string)
		options.Credential = NewCloudCredentialProvider(provider, CloudResolveOptions{Named: named, Env: env, Settings: options.HostSettings, Clock: options.Clock})
	case "connection":
		options.origin = map[string]any{"source": "connection"}
		if status, err := managed.Status(provider); err == nil {
			if connection, ok := status["connection"].(map[string]any); ok {
				options.origin["id"], _ = connection["id"].(string)
				options.origin["label"], _ = connection["label"].(string)
			}
		}
		options.Credential = &managedConnectionCredential{auth: managed, provider: provider, pin: r.pin, env: env}
		if account, ok := plan.Value["account_id"].(string); ok {
			options.AccountID = account
		}
		if base, ok := plan.Value["base_url"].(string); ok && options.BaseURL == "" {
			options.BaseURL = base
		}
	default:
		return failure
	}
	return nil
}

// managedConnectionCredential is a router's saved-connection credential: each
// request asks the ManagedAuth for what to send now, renewing under the lock
// when due, and a request's context reaches that renewal.
type managedConnectionCredential struct {
	auth     *ManagedAuth
	provider string
	pin      []string
	env      map[string]string
}

func (c *managedConnectionCredential) ProvideCredential() (any, error) {
	return c.ProvideCredentialContext(context.Background())
}

func (c *managedConnectionCredential) ProvideCredentialContext(ctx context.Context) (any, error) {
	current, err := c.auth.RequestAuthContext(ctx, c.provider, c.pin, c.env)
	if err != nil {
		return nil, err
	}
	return managedCredentialValue(current)
}

// managedCredentialValue adapts request_auth's credential to a native value.
func managedCredentialValue(saved map[string]any) (any, error) {
	credential, _ := saved["credential"].(map[string]any)
	value, _ := credential["value"].(string)
	switch credential["kind"] {
	case "api_key":
		return value, nil
	case "bearer":
		return BearerToken{Value: value}, nil
	}
	return nil, &ValidationError{Type: "ValueError", Message: "the saved connection has no request credential"}
}

// listModelsOver lists a provider's catalog through one transport: the
// compiled models request, one HTTP exchange, the compiled catalog reader.
func listModelsOver(ctx context.Context, transport HTTPTransport, provider string, options ModelsRequestOptions) ([]*ModelInfo, error) {
	wire, err := BuildModelsRequest(provider, options)
	if err != nil {
		return nil, err
	}
	reply, err := transport.Stream(ctx, wire)
	if err != nil {
		return nil, err
	}
	defer reply.Close()
	body, err := reply.ReadAll()
	if err != nil {
		return nil, err
	}
	return ParseModelsResponse(provider, reply.Status, reply.Headers, body, HTTPJSONReplyOptions{Clock: options.Clock})
}

// ListModels lists the provider's catalog (api-family "List models").
func (c *OpenAIChatLM) ListModels(ctx context.Context) ([]*ModelInfo, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer op.release()
	o := c.options
	return listModelsOver(op.context, c.transport, c.provider, ModelsRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, Clock: o.Clock})
}

// ListModels lists the provider's catalog (api-family "List models").
func (c *AnthropicLM) ListModels(ctx context.Context) ([]*ModelInfo, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer op.release()
	o := c.options
	return listModelsOver(op.context, c.transport, c.provider, ModelsRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, Clock: o.Clock})
}

// ListModels lists the provider's catalog (api-family "List models").
func (c *GeminiLM) ListModels(ctx context.Context) ([]*ModelInfo, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer op.release()
	o := c.options
	return listModelsOver(op.context, c.transport, c.provider, ModelsRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, Clock: o.Clock})
}

// ListModels lists the provider's catalog (api-family "List models").
func (c *ResponsesLM) ListModels(ctx context.Context) ([]*ModelInfo, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer op.release()
	o := c.options
	return listModelsOver(op.context, c.transport, c.provider, ModelsRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, AccountID: o.AccountID, Clock: o.Clock})
}

// ListModels lists the provider's catalog through its dialect client (or,
// for TypeSafe, the adapter's transport).
func (p *ProviderLM) ListModels(ctx context.Context) ([]*ModelInfo, error) {
	models, err := p.listModels(ctx)
	if err != nil {
		return nil, p.wireError(err)
	}
	return models, nil
}

func (p *ProviderLM) listModels(ctx context.Context) ([]*ModelInfo, error) {
	client, err := p.dialectClient()
	if err != nil {
		return nil, err
	}
	if lister, ok := client.(interface {
		ListModels(context.Context) ([]*ModelInfo, error)
	}); ok {
		return lister.ListModels(ctx)
	}
	o := p.options
	return listModelsOver(ctx, client.(HTTPTransport), p.provider, ModelsRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, AccountID: o.AccountID, Clock: o.Clock})
}

// ListModels lists one provider's catalog through the router's adapter for it.
func (r *Router) ListModels(ctx context.Context, provider string) ([]*ModelInfo, error) {
	adapter, err := r.adapter(ctx, provider)
	if err != nil {
		return nil, err
	}
	return adapter.ListModels(ctx)
}

// The api-family provider objects: each binds its dialect client to one
// provider (any Provider in the options is replaced).
func NewOpenAILM(options ResponsesLMOptions) (*ResponsesLM, error) {
	options.Provider = "openai"
	return NewResponsesLM(options)
}
func NewOpenAICodexLM(options ResponsesLMOptions) (*ResponsesLM, error) {
	options.Provider = "openai-codex"
	return NewResponsesLM(options)
}
func NewXaiLM(options OpenAIChatLMOptions) (*OpenAIChatLM, error) {
	options.Provider = "xai"
	return NewOpenAIChatLM(options)
}
func NewClaudeCodeLM(options AnthropicLMOptions) (*AnthropicLM, error) {
	options.Provider = "claude-code"
	return NewAnthropicLM(options)
}

// CloudResolveOptions are the effects one online cloud credential walk may
// use (AUTH-1). Nil effects default to the local filesystem, net/http without
// redirects, os/exec with Env as the child environment, crypto/rand and the
// wall clock.
type CloudResolveOptions struct {
	Named    string
	Env      map[string]string
	Settings map[string]string
	Files    TextFileReader
	HTTP     func(method, url string, headers map[string]string, body string, timeout time.Duration) (status int, replyHeaders map[string]string, reply string, err error)
	Run      func(argv []string, timeout time.Duration) (stdout string, exitCode int, err error)
	Random   func(chars int) string
	Clock    Clock
}

// CloudCredentialSource names where a resolved credential came from (AUTH-1
// provenance); never the value.
type CloudCredentialSource struct {
	Rung, Label string
	Named       *string
	ExpiresAt   *string
}

// CloudCredential is a resolved credential value (AUTH-2 JSON) and its source.
type CloudCredential struct {
	Credential map[string]any
	Source     CloudCredentialSource
}

func (v CloudCredential) String() string   { return "CloudCredential(<redacted>)" }
func (v CloudCredential) GoString() string { return v.String() }

type cloudEffects struct{ options CloudResolveOptions }

func (e cloudEffects) CloudHttpExchange(method, target string, headers map[string]any, body string, timeout *big.Int) (out lmResult[CloudHTTPReply]) {
	plain := map[string]string{}
	for k, v := range headers {
		plain[k], _ = v.(string)
	}
	wait := time.Duration(timeout.Int64()) * time.Millisecond
	exchange := e.options.HTTP
	if exchange == nil {
		exchange = cloudDefaultHTTP
	}
	status, replyHeaders, reply, err := exchange(method, target, plain, body, wait)
	if err != nil {
		out.Value = CloudHTTPReply{Network: "unreachable", Status: big.NewInt(0), Headers: map[string]any{}}
		return out
	}
	lowered := map[string]any{}
	for k, v := range replyHeaders {
		lowered[strings.ToLower(k)] = v
	}
	out.Value = CloudHTTPReply{Status: big.NewInt(int64(status)), Body: reply, Headers: lowered}
	return out
}

func (e cloudEffects) CloudRunCommand(argv []string, timeout *big.Int) (out lmResult[CloudRunReply]) {
	run := e.options.Run
	if run == nil {
		run = func(argv []string, wait time.Duration) (string, int, error) {
			return cloudDefaultRun(argv, wait, e.options.Env)
		}
	}
	stdout, code, err := run(argv, time.Duration(timeout.Int64())*time.Millisecond)
	if err != nil {
		out.Value = CloudRunReply{Code: big.NewInt(0)}
		return out
	}
	out.Value = CloudRunReply{Started: true, Code: big.NewInt(int64(code)), Stdout: stdout}
	return out
}

func (e cloudEffects) CloudRandomHex(chars *big.Int) (out lmResult[string]) {
	n := int(chars.Int64())
	if e.options.Random != nil {
		out.Value = e.options.Random(n)
		return out
	}
	raw := make([]byte, (n+1)/2)
	if _, err := rand.Read(raw); err != nil {
		out.Failure = &lmError{Type: "AuthError", Message: "no randomness for an STS session name"}
		return out
	}
	out.Value = hex.EncodeToString(raw)[:n]
	return out
}

func cloudDefaultHTTP(method, target string, headers map[string]string, body string, timeout time.Duration) (int, map[string]string, string, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request, err := http.NewRequest(method, target, reader)
	if err != nil {
		return 0, nil, "", err
	}
	for k, v := range headers {
		request.Header.Set(k, v)
	}
	client := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	reply, err := client.Do(request)
	if err != nil {
		return 0, nil, "", err
	}
	defer reply.Body.Close()
	data, err := io.ReadAll(io.LimitReader(reply.Body, 1<<20))
	if err != nil {
		return 0, nil, "", err
	}
	replyHeaders := map[string]string{}
	for k := range reply.Header {
		replyHeaders[strings.ToLower(k)] = reply.Header.Get(k)
	}
	return reply.StatusCode, replyHeaders, string(data), nil
}

func cloudDefaultRun(argv []string, timeout time.Duration, env map[string]string) (string, int, error) {
	if len(argv) == 0 {
		return "", 0, errors.New("empty command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if env != nil {
		command.Env = []string{}
		for k, v := range env {
			command.Env = append(command.Env, k+"="+v)
		}
	}
	output, err := command.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(output), exit.ExitCode(), nil
	}
	if err != nil {
		return "", 0, err
	}
	return string(output), 0, nil
}

// cloudFailure types a compiled cloud refusal; provider, hint and env keys
// travel in its JSON message.
func cloudFailure(failure *lmError) error {
	var fields struct {
		Message        string   `json:"message"`
		Provider       *string  `json:"provider"`
		CredentialHint *string  `json:"credential_hint"`
		EnvKeys        []string `json:"env_keys"`
	}
	if json.Unmarshal([]byte(failure.Message), &fields) != nil || fields.Message == "" {
		return coreNativeFailure(failure)
	}
	native, err := NewError(ErrorKind(failure.Type), fields.Message, ErrorOptions{Provider: fields.Provider, CredentialHint: fields.CredentialHint, EnvKeys: fields.EnvKeys})
	if err != nil {
		return err
	}
	return native
}

// ResolveCloudCredential walks a cloud door's credential chain online
// (AUTH-1): the first rung that yields wins and names itself.
func ResolveCloudCredential(provider string, options CloudResolveOptions) (CloudCredential, error) {
	var out CloudCredential
	env := options.Env
	if env == nil {
		env = map[string]string{}
		for _, entry := range os.Environ() {
			if name, value, ok := strings.Cut(entry, "="); ok {
				env[name] = value
			}
		}
	}
	options.Env = env
	plain := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	var named any
	if options.Named != "" {
		named = options.Named
	}
	files := options.Files
	if files == nil {
		files = localTextFileReader{}
	}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	effects := cloudEffects{options}
	checked := PublicCloudResolve(provider, named, plain(env), plain(options.Settings), nativeTextFileSource{files}, effects, effects, effects, nativeClockSource{clock}, rt_table("provider_key_policies"), routingTables.Aliases, rt_table("provider_env_keys"))
	if checked.Failure != nil {
		return out, cloudFailure(checked.Failure)
	}
	raw, err := json.Marshal(checked.Value)
	if err != nil {
		return out, err
	}
	var decoded struct {
		Credential map[string]any `json:"credential"`
		Source     struct {
			Rung      string  `json:"rung"`
			Label     string  `json:"label"`
			Named     *string `json:"named"`
			ExpiresAt *string `json:"expires_at"`
		} `json:"source"`
	}
	if err = json.Unmarshal(raw, &decoded); err != nil {
		return out, err
	}
	out.Credential = decoded.Credential
	out.Source = CloudCredentialSource{Rung: decoded.Source.Rung, Label: decoded.Source.Label, Named: decoded.Source.Named, ExpiresAt: decoded.Source.ExpiresAt}
	return out, nil
}

// CloudCredentialProvider resolves a cloud door's credential online and
// reuses it until the AUTH-3 skew window (AUTH-2/AUTH-3): in memory only,
// never written anywhere. Source is where the last resolution came from.
type CloudCredentialProvider struct {
	mu       sync.Mutex
	provider string
	options  CloudResolveOptions
	cached   map[string]any
	value    any
	source   *CloudCredentialSource
}

func NewCloudCredentialProvider(provider string, options CloudResolveOptions) *CloudCredentialProvider {
	return &CloudCredentialProvider{provider: provider, options: options}
}

func (p *CloudCredentialProvider) String() string {
	return "CloudCredentialProvider(" + p.provider + ")"
}
func (p *CloudCredentialProvider) GoString() string { return p.String() }

// Source is the last resolution's provenance, or nil before the first request.
func (p *CloudCredentialProvider) Source() *CloudCredentialSource {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.source == nil {
		return nil
	}
	copied := *p.source
	return &copied
}

func (p *CloudCredentialProvider) nowSeconds() *big.Int {
	clock := p.options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	return big.NewInt(clock.Now().Unix())
}

func (p *CloudCredentialProvider) ProvideCredential() (any, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cached != nil {
		fresh := PublicCloudCredentialFresh(p.cached, p.nowSeconds())
		if fresh.Failure == nil && fresh.Value {
			return p.value, nil
		}
	}
	resolved, err := ResolveCloudCredential(p.provider, p.options)
	if err != nil {
		return nil, err
	}
	p.source = &resolved.Source
	source := map[string]any{"label": resolved.Source.Label}
	if resolved.Source.Named != nil {
		source["named"] = *resolved.Source.Named
	}
	check := PublicCloudCredentialCheck(p.provider, resolved.Credential, source, p.nowSeconds())
	if check.Failure != nil {
		return nil, cloudFailure(check.Failure)
	}
	value, err := cloudCredentialValue(resolved.Credential)
	if err != nil {
		return nil, err
	}
	p.cached, p.value = nil, nil
	if check.Value {
		p.cached, p.value = resolved.Credential, value
	}
	return value, nil
}

// cloudCredentialValue adapts an AUTH-2 credential document to its native value.
func cloudCredentialValue(credential map[string]any) (any, error) {
	text := func(key string) string { value, _ := credential[key].(string); return value }
	var expires *time.Time
	if raw := text("expires_at"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil, err
		}
		expires = &parsed
	}
	switch text("kind") {
	case "api_key":
		return APIKey{Value: text("value")}, nil
	case "bearer_token":
		return BearerToken{Value: text("value"), ExpiresAt: expires}, nil
	case "aws":
		var token *string
		if raw := text("session_token"); raw != "" {
			token = &raw
		}
		return AWSCredentials{AccessKeyID: text("access_key_id"), SecretAccessKey: text("secret_access_key"), SessionToken: token, ExpiresAt: expires}, nil
	}
	return nil, &ValidationError{Type: "ValueError", Message: "unknown cloud credential kind"}
}

// LiveConnection is where a live session connects and how it authenticates;
// its headers carry the credential, so it never prints them.
type LiveConnection struct {
	URL, Dialect, Provider string
	Headers                map[string]string
	AwaitSetup             bool
	errorContext           *nativeLiveErrorContext
}

func (v LiveConnection) String() string   { return "LiveConnection(<redacted>)" }
func (v LiveConnection) GoString() string { return v.String() }

// Private, value-free operation context. Its policy comes from checked Core;
// only SDK failures are copied, retaining native runtime attachments.
type nativeLiveErrorContext struct {
	value, origin map[string]any
	clock         Clock
}

func (c *nativeLiveErrorContext) enrich(err error) error {
	native, ok := err.(*Error)
	if c == nil || !ok || native == nil {
		return err
	}
	metadata, failure := errorMetadata(native.Kind, native.Message, native.nativeOptions())
	if failure != nil {
		return err
	}
	checked := PublicLiveWireError(string(native.Kind), metadata, c.value, c.origin, nativeClockSource{c.clock})
	if checked.Failure != nil || !checked.Value.Changed {
		return err
	}
	enriched, failure := errorFromMetadataAttached(native.Kind, checked.Value.Metadata, native.StreamAssembly, native.CollectionLimit)
	if failure != nil {
		return err
	}
	return enriched
}

func nativeRequestErrorContext(context map[string]any, credential any, configured, bound map[string]any, clock Clock) (*nativeLiveErrorContext, error) {
	direct := nativeDirectWireOrigin(credential)
	if direct == nil {
		direct = map[string]any{"source": "none"}
	}
	source, _ := context["source"].(string)
	selected := configured[source]
	_, providerSource := selected.(CredentialProvider)
	_, functionSource := selected.(func() (any, error))
	selectedOrigin := PublicWireConfiguredOrigin(providerSource || functionSource)
	if selectedOrigin.Failure != nil {
		return nil, coreNativeFailure(selectedOrigin.Failure)
	}
	if bound == nil {
		bound = map[string]any{}
	}
	origin := PublicLiveCredentialOrigin(context, direct, selectedOrigin.Value, bound)
	if origin.Failure != nil {
		return nil, coreNativeFailure(origin.Failure)
	}
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	return &nativeLiveErrorContext{value: context, origin: origin.Value, clock: clock}, nil
}
func nativeHTTPErrorContext(build ChatClientBuild, credential any, configured, bound map[string]any, clock Clock) *nativeLiveErrorContext {
	checked := PublicHttpErrorContext(build, tables)
	if checked.Failure != nil {
		return nil
	}
	context, _ := nativeRequestErrorContext(checked.Value, credential, configured, bound, clock)
	return context
}

// Internal stream protocol: forward only a private, value-free context. Raw
// canonical events and source-raised native failures remain untouched.
func nativeStreamContext(source StreamEventSource) *nativeLiveErrorContext {
	if contextual, ok := source.(interface {
		nativeStreamErrorContext() *nativeLiveErrorContext
	}); ok {
		return contextual.nativeStreamErrorContext()
	}
	return nil
}
func (s *OpenAIChatClientStream) nativeStreamErrorContext() *nativeLiveErrorContext {
	return s.errorContext
}
func (s *AnthropicClientStream) nativeStreamErrorContext() *nativeLiveErrorContext {
	return nativeStreamContext(s.inner)
}
func (s *GeminiClientStream) nativeStreamErrorContext() *nativeLiveErrorContext {
	return nativeStreamContext(s.inner)
}
func (s *ResponsesClientStream) nativeStreamErrorContext() *nativeLiveErrorContext {
	return nativeStreamContext(s.inner)
}
func (s *CoalescedStream) nativeStreamErrorContext() *nativeLiveErrorContext {
	return nativeStreamContext(s.source)
}
func (s *ReturnedStopStream) nativeStreamErrorContext() *nativeLiveErrorContext {
	return nativeStreamContext(s.source)
}

// BuildLiveConnection resolves a live door's websocket endpoint and auth from
// the same compiled host and credential policy its HTTP requests use.
func BuildLiveConnection(provider, model string, options ModelsRequestOptions) (LiveConnection, error) {
	return buildLiveConnection(provider, model, options, false)
}
func buildLiveConnection(provider, model string, options ModelsRequestOptions, completion bool) (LiveConnection, error) {
	var out LiveConnection
	copyMap := func(values map[string]string) map[string]any {
		out := map[string]any{}
		for k, v := range values {
			out[k] = v
		}
		return out
	}
	env, hostSettings := copyMap(options.Env), copyMap(options.HostSettings)
	settings := map[string]any{"base_url": options.BaseURL}
	names := make([]any, 0, len(options.Configured))
	configured := map[string]any{}
	for k, v := range options.Configured {
		names = append(names, k)
		configured[k] = v
	}
	if err := strictJSON([]any{provider, model, options.AccountID, env, hostSettings, settings, names}); err != nil {
		return out, err
	}
	profile := &nativeHostSettingsSource{provider: options.HostProfile}
	clock := options.Clock
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	call := PublicLiveConnection
	if completion {
		call = PublicRealtimeConnection
	}
	checked := call(provider, model, settings, options.AccountID, env, hostSettings, options.Credential != nil, nativeValueCredentialSource{options.Credential}, names,
		nativeConfiguredCredentialSource{configured}, profile, nativeClockSource{clock}, tables, errorDialects, routingTables.Aliases)
	if profile.failure != nil {
		return out, profile.failure
	}
	if checked.Failure != nil {
		return out, liveSetupFailure(checked.Failure)
	}
	context := checked.Value["error_context"].(map[string]any)
	errorContext, err := nativeRequestErrorContext(context, options.Credential, configured, options.origin, clock)
	if err != nil {
		return out, err
	}
	raw, err := json.Marshal(checked.Value)
	if err != nil {
		return out, err
	}
	var decoded struct {
		URL        string            `json:"url"`
		Headers    map[string]string `json:"headers"`
		AwaitSetup bool              `json:"await_setup"`
		Dialect    string            `json:"dialect"`
		Provider   string            `json:"provider"`
	}
	if err = json.Unmarshal(raw, &decoded); err != nil {
		return out, err
	}
	return LiveConnection{URL: decoded.URL, Headers: decoded.Headers, AwaitSetup: decoded.AwaitSetup, Dialect: decoded.Dialect, Provider: decoded.Provider, errorContext: errorContext}, nil
}

// LiveSocket is one websocket connection carrying text messages.
type LiveSocket interface {
	WriteText(ctx context.Context, data []byte) error
	ReadMessage(ctx context.Context) ([]byte, error)
	Close() error
}

// LiveSocketContextCloser is the optional cancellation-aware close extension.
// The built-in socket implements it. Custom sockets retain their Close ABI;
// implement this extension to make a graceful close honor the supplied context.
type LiveSocketContextCloser interface{ CloseContext(context.Context) error }

const liveMaxMessage = 16 << 20

// webSocket is a dependency-free RFC 6455 client connection.
type webSocket struct {
	conn                                net.Conn
	reader                              *bufio.Reader
	init                                sync.Once
	readGate, writeGate                 chan struct{}
	stopped                             chan struct{}
	mu                                  sync.Mutex
	closed, transportClosed, peerClosed bool
	transportFailure                    error
	// Only the admitted writer owns closeSent; only the reader owns messageOpcode.
	closeSent     bool
	messageOpcode byte
	// Only the admitted reader owns byte framing state, including across calls.
	frame     nativeWebSocketFrame
	message   []byte
	readEnded bool
}

type nativeWebSocketFrame struct {
	head                                [2]byte
	extended                            [8]byte
	headRead, extendedRead, payloadRead int
	stage                               byte
	size                                uint64
	payload                             []byte
}

func (w *webSocket) initIO() {
	w.init.Do(func() {
		w.readGate = make(chan struct{}, 1)
		w.writeGate = make(chan struct{}, 1)
		w.stopped = make(chan struct{})
	})
}
func (w *webSocket) claimClose() bool {
	w.initIO()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return false
	}
	w.closed = true
	close(w.stopped)
	return true
}
func (w *webSocket) abortTransport() error { return w.releaseTransport(true) }
func (w *webSocket) nativeCloseFailure() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.transportFailure
}
func (w *webSocket) releaseTransport(abort bool) error {
	w.claimClose()
	w.mu.Lock()
	if w.transportClosed {
		err := w.transportFailure
		w.mu.Unlock()
		return err
	}
	w.transportClosed = true
	w.mu.Unlock()
	var err error
	if secured, ok := w.conn.(*tls.Conn); ok && abort {
		err = secured.NetConn().Close()
	} else {
		err = w.conn.Close()
	}
	w.mu.Lock()
	w.transportFailure = err
	w.mu.Unlock()
	return err
}
func (w *webSocket) acquireIO(ctx context.Context, gate chan struct{}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	case <-w.stopped:
		return net.ErrClosed
	}
	if err := ctx.Err(); err != nil {
		<-gate
		return err
	}
	w.mu.Lock()
	closed := w.closed
	w.mu.Unlock()
	if closed {
		<-gate
		return net.ErrClosed
	}
	return nil
}

// DialWebSocket opens a ws:// or wss:// connection with extra request headers.
func DialWebSocket(ctx context.Context, target string, headers map[string]string) (LiveSocket, error) {
	return dialWebSocket(ctx, target, headers, nil)
}
func dialWebSocket(ctx context.Context, target string, headers map[string]string, clock Clock) (LiveSocket, error) {
	return dialProviderWebSocket(ctx, target, headers, clock, "")
}
func dialProviderWebSocket(ctx context.Context, target string, headers map[string]string, clock Clock, provider string) (LiveSocket, error) {
	if ctx == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "websocket dial requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	secure := parsed.Scheme == "wss"
	if !secure && parsed.Scheme != "ws" {
		return nil, &ValidationError{Type: "ValueError", Message: "websocket URL must be ws:// or wss://"}
	}
	host := parsed.Host
	if parsed.Port() == "" {
		if secure {
			host = net.JoinHostPort(parsed.Hostname(), "443")
		} else {
			host = net.JoinHostPort(parsed.Hostname(), "80")
		}
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", host)
	if err != nil {
		return nil, nativeLiveContextFailure(ctx, err)
	}
	if secure {
		client := tls.Client(conn, &tls.Config{ServerName: parsed.Hostname(), MinVersion: tls.VersionTLS12})
		if err = client.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, nativeLiveContextFailure(ctx, err)
		}
		conn = client
	}
	release := nativeLiveOpeningDeadline(ctx, conn)
	defer release()
	nonce := make([]byte, 16)
	if _, err = rand.Read(nonce); err != nil {
		conn.Close()
		return nil, err
	}
	key := base64.StdEncoding.EncodeToString(nonce)
	path := parsed.RequestURI()
	var request strings.Builder
	request.WriteString("GET " + path + " HTTP/1.1\r\nHost: " + parsed.Host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: " + key + "\r\nSec-WebSocket-Version: 13\r\n")
	for k, v := range headers {
		if strings.ContainsAny(k+v, "\r\n") {
			conn.Close()
			return nil, &ValidationError{Type: "ValueError", Message: "websocket header contains a line break"}
		}
		request.WriteString(k + ": " + v + "\r\n")
	}
	request.WriteString("\r\n")
	if _, err = io.WriteString(conn, request.String()); err != nil {
		conn.Close()
		return nil, nativeLiveContextFailure(ctx, err)
	}
	reader := bufio.NewReader(conn)
	reply, err := http.ReadResponse(reader, &http.Request{Method: "GET"})
	if err != nil {
		conn.Close()
		return nil, nativeLiveContextFailure(ctx, err)
	}
	// Protocol validation stays in the native framing layer. SDK classification
	// and diagnostic selection are compiled, over parsed header evidence only.
	hasToken := func(values []string, want string) bool {
		for _, value := range values {
			for _, token := range strings.Split(value, ",") {
				if strings.EqualFold(strings.Trim(token, " \t"), want) {
					return true
				}
			}
		}
		return false
	}
	digest := base64.StdEncoding.EncodeToString(sha1Sum(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	accepts := reply.Header.Values("Sec-WebSocket-Accept")
	protocols := reply.Header.Values("Sec-WebSocket-Protocol")
	protocolOK := len(protocols) == 0
	if len(protocols) == 1 {
		for name, value := range headers {
			if strings.EqualFold(name, "Sec-WebSocket-Protocol") {
				for _, offered := range strings.Split(value, ",") {
					if protocols[0] == strings.Trim(offered, " \t") {
						protocolOK = true
					}
				}
			}
		}
	}
	upgraded := hasToken(reply.Header.Values("Upgrade"), "websocket") && hasToken(reply.Header.Values("Connection"), "Upgrade") && len(accepts) == 1 && accepts[0] == digest && protocolOK && len(reply.Header.Values("Sec-WebSocket-Extensions")) == 0
	var body []byte
	complete := false
	if reply.StatusCode != http.StatusSwitchingProtocols || !upgraded {
		framing := "close"
		if reply.ContentLength >= 0 {
			framing = "length"
		}
		if len(reply.TransferEncoding) > 0 {
			framing = "unsupported"
			if len(reply.TransferEncoding) == 1 && reply.TransferEncoding[0] == "chunked" {
				framing = "chunked"
			}
		}
		encoded := false
		for _, value := range reply.Header.Values("Content-Encoding") {
			if !strings.EqualFold(strings.TrimSpace(value), "identity") {
				encoded = true
			}
		}
		plan := PublicLiveHandshakeCapture(provider, int64(reply.StatusCode), framing, big.NewInt(reply.ContentLength), encoded)
		if plan.Read {
			bodyContext, cancelBody := context.WithTimeout(ctx, time.Duration(plan.TimeoutMs)*time.Millisecond)
			releaseBody := nativeLiveOpeningDeadline(bodyContext, conn)
			bounded := &io.LimitedReader{R: reader, N: plan.MaxBytes + 1}
			var source io.Reader = bounded
			if framing == "length" {
				source = io.LimitReader(bounded, reply.ContentLength)
			} else if framing == "chunked" {
				source = httputil.NewChunkedReader(bounded)
			}
			var captureErr error
			body, captureErr = io.ReadAll(source)
			complete = captureErr == nil && bounded.N > 0
			if framing == "length" && int64(len(body)) != reply.ContentLength {
				complete = false
			}
			conn.Close()
			releaseBody()
			cancelBody()
		}
		// Never drain a refusal to reuse the connection. Close before body cleanup.
		conn.Close()
		if reply.Body != nil {
			reply.Body.Close()
		}
		if canceled := nativeLiveCancellation(ctx); canceled != nil {
			return nil, canceled
		}
	}
	pairs := []any{}
	for name, values := range reply.Header {
		for _, value := range values {
			pairs = append(pairs, []any{name, lmDecodeUTF8Replacing([]byte(value))})
		}
	}
	if clock == nil {
		clock = ClockFunc(time.Now)
	}
	checked := PublicLiveProviderHandshake(provider, int64(reply.StatusCode), upgraded, pairs, base64.StdEncoding.EncodeToString(body), complete, nativeClockSource{clock}, errorDialects, errorModelForms, errorAuthForms, canonicalRateLimitHeaders)
	if checked.Failure != nil {
		conn.Close()
		return nil, coreNativeFailure(checked.Failure)
	}
	if !checked.Value.Accepted {
		conn.Close()
		metadata := checked.Value.Metadata
		failure, buildErr := errorFromMetadata(ErrorKind(metadata["class"].(string)), metadata)
		if buildErr != nil {
			return nil, buildErr
		}
		return nil, failure
	}
	return &webSocket{conn: conn, reader: reader}, nil
}

// Native IO binding: stop and join a cancellation callback before clearing the
// temporary handshake deadline, so cancellation cannot poison a ready socket.
func nativeLiveOpeningDeadline(ctx context.Context, conn net.Conn) func() {
	if deadline, ok := ctx.Deadline(); ok {
		conn.SetDeadline(deadline)
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()); close(done) })
	return func() {
		if !stop() {
			<-done
		}
		conn.SetDeadline(time.Time{})
	}
}
func nativeLiveContextFailure(ctx context.Context, err error) error {
	if canceled := nativeLiveCancellation(ctx); canceled != nil {
		return canceled
	}
	return liveTransportError(err)
}

func liveTransportError(err error) error {
	failure, _ := NewError(ErrorKind("TransportError"), "live websocket connection failed: "+err.Error(), ErrorOptions{})
	return failure
}

// A direction's deadline belongs only to its admitted operation. Join the
// callback before clearing it, so a late cancellation cannot poison the next IO.
func nativeLiveIODeadline(ctx context.Context, set func(time.Time) error) func() {
	if deadline, ok := ctx.Deadline(); ok {
		set(deadline)
	}
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { set(time.Now()); close(done) })
	return func() {
		if !stop() {
			<-done
		}
		set(time.Time{})
	}
}

// writeFrameLocked owns writeGate. A partially emitted frame cannot be replayed
// or followed by another frame: release the failed transport instead.
func (w *webSocket) writeFrameLocked(ctx context.Context, opcode byte, payload []byte) error {
	w.mu.Lock()
	peerClosed := w.peerClosed
	w.mu.Unlock()
	if opcode == 0x8 && w.closeSent {
		return nil
	}
	if opcode != 0x8 && (peerClosed || w.closeSent) {
		return net.ErrClosed
	}
	header := []byte{0x80 | opcode}
	switch size := len(payload); {
	case size < 126:
		header = append(header, 0x80|byte(size))
	case size <= 0xffff:
		header = append(header, 0x80|126, byte(size>>8), byte(size))
	default:
		header = append(header, 0x80|127)
		for shift := 56; shift >= 0; shift -= 8 {
			header = append(header, byte(uint64(size)>>uint(shift)))
		}
	}
	var mask [4]byte
	if _, err := rand.Read(mask[:]); err != nil {
		return err
	}
	frame := make([]byte, len(header)+4+len(payload))
	copy(frame, header)
	copy(frame[len(header):], mask[:])
	for i, b := range payload {
		frame[len(header)+4+i] = b ^ mask[i%4]
	}
	release := nativeLiveIODeadline(ctx, w.conn.SetWriteDeadline)
	defer release()
	written := 0
	for written < len(frame) {
		if err := ctx.Err(); err != nil {
			if written > 0 {
				w.abortTransport()
			}
			return err
		}
		n, err := w.conn.Write(frame[written:])
		written += n
		if err == nil && n == 0 {
			err = io.ErrShortWrite
		}
		if err != nil {
			_, secured := w.conn.(*tls.Conn)
			if written > 0 || secured {
				w.abortTransport()
			}
			return err
		}
	}
	if opcode == 0x8 {
		w.closeSent = true
	}
	return nil
}
func (w *webSocket) writeFrame(ctx context.Context, opcode byte, payload []byte) error {
	w.initIO()
	if err := w.acquireIO(ctx, w.writeGate); err != nil {
		return err
	}
	defer func() { <-w.writeGate }()
	return w.writeFrameLocked(ctx, opcode, payload)
}
func (w *webSocket) WriteText(ctx context.Context, data []byte) error {
	if ctx == nil {
		return &ValidationError{Type: "TypeError", Message: "websocket write requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !utf8.Valid(data) {
		return liveTransportError(errors.New("websocket text must be valid UTF-8"))
	}
	if err := w.writeFrame(ctx, 0x1, data); err != nil {
		return nativeLiveContextFailure(ctx, err)
	}
	return nil
}

func nativeLiveReadFull(reader io.Reader, data []byte, offset *int) error {
	n, err := io.ReadFull(reader, data[*offset:])
	*offset += n
	return err
}

// Protocol failures abort without a blocking close exchange. No untrusted wire
// bytes enter diagnostics; a failed connection is never reused.
func (w *webSocket) protocolFailure(message string) error {
	w.abortTransport()
	failure, _ := NewError(TransportError, "invalid websocket protocol: "+message, ErrorOptions{})
	return failure
}
func nativeWebSocketCloseCode(code uint16) bool {
	return (code >= 1000 && code <= 1014 && code != 1004 && code != 1005 && code != 1006) || (code >= 3000 && code <= 4999)
}

// readFrame retains successful bytes across interrupted header/length/payload
// reads. Header checks precede payload allocation, and never rescan prefixes.
func (w *webSocket) readFrame() error {
	f := &w.frame
	if f.stage == 0 {
		if err := nativeLiveReadFull(w.reader, f.head[:], &f.headRead); err != nil {
			return err
		}
		opcode := f.head[0] & 0x0f
		if f.head[0]&0x70 != 0 || f.head[1]&0x80 != 0 {
			return w.protocolFailure("reserved bits or masked server frame")
		}
		switch opcode {
		case 0, 1, 2, 8, 9, 10:
		default:
			return w.protocolFailure("reserved opcode")
		}
		if opcode >= 8 && (f.head[0]&0x80 == 0 || f.head[1]&0x7f > 125) {
			return w.protocolFailure("invalid control frame")
		}
		if opcode == 0 && w.messageOpcode == 0 {
			return w.protocolFailure("unexpected continuation")
		}
		if (opcode == 1 || opcode == 2) && w.messageOpcode != 0 {
			return w.protocolFailure("interleaved messages")
		}
		f.size = uint64(f.head[1] & 0x7f)
		f.stage = 1
	}
	if f.stage == 1 {
		size := 0
		if f.head[1]&0x7f == 126 {
			size = 2
		} else if f.head[1]&0x7f == 127 {
			size = 8
		}
		if size > 0 {
			if err := nativeLiveReadFull(w.reader, f.extended[:size], &f.extendedRead); err != nil {
				return err
			}
			f.size = 0
			for _, b := range f.extended[:size] {
				f.size = f.size<<8 | uint64(b)
			}
			if (size == 2 && f.size < 126) || (size == 8 && (f.size < 65536 || f.extended[0]&0x80 != 0)) {
				return w.protocolFailure("invalid payload length")
			}
		}
		f.stage = 2
	}
	if f.stage == 2 {
		if f.head[0]&0x0f < 8 && (f.size > liveMaxMessage || uint64(len(w.message))+f.size > liveMaxMessage) {
			return w.protocolFailure("message exceeds 16 MiB")
		}
		f.payload = make([]byte, int(f.size))
		f.stage = 3
	}
	if f.stage == 3 {
		if err := nativeLiveReadFull(w.reader, f.payload, &f.payloadRead); err != nil {
			return err
		}
		f.stage = 4
	}
	return nil
}
func (w *webSocket) ReadMessage(ctx context.Context) ([]byte, error) {
	if ctx == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "websocket read requires a context"}
	}
	w.initIO()
	if err := w.acquireIO(ctx, w.readGate); err != nil {
		return nil, nativeLiveContextFailure(ctx, err)
	}
	defer func() { <-w.readGate }()
	release := nativeLiveIODeadline(ctx, w.conn.SetReadDeadline)
	defer release()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if w.readEnded {
			return nil, io.EOF
		}
		if err := w.readFrame(); err != nil {
			if _, ok := err.(*Error); ok {
				return nil, err
			}
			return nil, nativeLiveContextFailure(ctx, err)
		}
		f := &w.frame
		fin, opcode, payload := f.head[0]&0x80 != 0, f.head[0]&0x0f, f.payload
		switch opcode {
		case 0x8:
			if len(payload) == 1 {
				return nil, w.protocolFailure("invalid close payload")
			}
			if len(payload) >= 2 && (!nativeWebSocketCloseCode(uint16(payload[0])<<8|uint16(payload[1])) || !utf8.Valid(payload[2:])) {
				return nil, w.protocolFailure("invalid close status or reason")
			}
			w.mu.Lock()
			w.peerClosed = true
			w.mu.Unlock()
			w.readEnded = true
			w.writeFrame(ctx, 0x8, payload[:min(len(payload), 2)])
			w.frame = nativeWebSocketFrame{}
			w.message = nil
			w.messageOpcode = 0
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, io.EOF
		case 0x9:
			// Keep the completed ping if cancellation happens before the pong is sent.
			if err := w.writeFrame(ctx, 0xA, payload); err != nil {
				return nil, nativeLiveContextFailure(ctx, err)
			}
			w.frame = nativeWebSocketFrame{}
			continue
		case 0xA:
			w.frame = nativeWebSocketFrame{}
			continue
		}
		if opcode != 0 {
			w.messageOpcode = opcode
		}
		w.message = append(w.message, payload...)
		w.frame = nativeWebSocketFrame{}
		if fin {
			message := w.message
			text := w.messageOpcode == 1
			w.message = nil
			w.messageOpcode = 0
			if text && !utf8.Valid(message) {
				return nil, w.protocolFailure("invalid text UTF-8")
			}
			return message, nil
		}
	}
}
func (w *webSocket) Close() error {
	return w.CloseContext(context.Background())
}
func (w *webSocket) CloseContext(ctx context.Context) error {
	if ctx == nil {
		return &ValidationError{Type: "TypeError", Message: "websocket close requires a context"}
	}
	if !w.claimClose() {
		return nil
	}
	finish := func(err error) error {
		if canceled := nativeLiveCancellation(ctx); canceled != nil {
			return canceled
		}
		return err
	}
	if ctx.Err() != nil {
		w.abortTransport()
		return ctx.Err()
	}
	// A blocked writer must not prevent explicit release. Never append a close
	// frame into its incomplete bytes. An idle writer retains the normal close.
	select {
	case w.writeGate <- struct{}{}:
		err := w.writeFrameLocked(ctx, 0x8, []byte{0x03, 0xe8})
		<-w.writeGate
		if err != nil {
			return finish(w.abortTransport())
		}
	default:
		return finish(w.abortTransport())
	}
	if ctx.Err() != nil {
		w.abortTransport()
		return ctx.Err()
	}
	// Reinstall the whole-connection deadline after the frame writer clears its
	// private write deadline. The same budget also covers TLS close_notify.
	release := nativeLiveIODeadline(ctx, w.conn.SetDeadline)
	defer release()
	return finish(w.releaseTransport(false))
}

func sha1Sum(text string) []byte {
	digest := sha1.Sum([]byte(text))
	return digest[:]
}

// LiveSessionOptions configure NewLiveSession: the door's credential and host
// settings (as ModelsRequestOptions), the codec's media reader, and Dial to
// replace the websocket connection (tests, proxies).
type LiveSessionOptions struct {
	Request     ModelsRequestOptions
	MediaReader MediaFileReader
	Dial        func(ctx context.Context, url string, headers map[string]string) (LiveSocket, error)
}

// LiveSession is one realtime session (api-family live): setup frames on
// connect, client events encoded and server frames decoded by the compiled
// live codec. Send is safe from several goroutines; Recv has one reader.
type LiveSession struct {
	provider string
	config   LiveConfig
	codec    LiveCodecOptions
	socket   LiveSocket
	sendGate chan struct{}
	mu       sync.Mutex
	pending  []LiveServerEvent
	state    LiveSessionState
}

func (s *LiveSession) String() string   { return "LiveSession(" + s.provider + ")" }
func (s *LiveSession) GoString() string { return s.String() }

// NewLiveSession connects, sends the setup frames and, where the dialect
// requires it, waits for the server to confirm setup.
func NewLiveSession(ctx context.Context, provider string, config LiveConfig, options LiveSessionOptions) (session *LiveSession, err error) {
	if ctx == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "live opening requires a context"}
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	config, err = NewLiveConfig(config)
	if err != nil {
		return nil, err
	}
	if err = strictJSON(provider); err != nil {
		return nil, err
	}
	canonical, err := normalizeNative(config, lm_construct_live_config)
	if err != nil {
		return nil, err
	}
	preflight := PublicLiveConfigPreflight(provider, canonical, tables)
	if preflight.Failure != nil {
		return nil, nativeChatRequestFailure(preflight.Failure, provider)
	}
	credential := newRequestCredential(ctx, options.Request.Credential)
	if credential != nil {
		options.Request.Credential = credential
	}
	defer func() { err = credential.reported(err) }()
	connection, err := BuildLiveConnection(provider, config.Model, options.Request)
	if err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return nil, canceled
		}
		return nil, err
	}
	defer func() { err = connection.errorContext.enrich(err) }()
	codec := LiveCodecOptions{MediaReader: options.MediaReader}
	frames, err := BuildLiveSetupFrames(connection.Provider, config, codec)
	if err != nil {
		return nil, err
	}
	frameText := make([]string, len(frames))
	for i, frame := range frames {
		frameText[i] = string(frame)
	}
	contextConfig := PublicLiveEncodingConfig(connection.Provider, config.Model, frameText, tables)
	if contextConfig.Failure != nil {
		return nil, nativeChatRequestFailure(contextConfig.Failure, provider)
	}
	encodingConfig, err := callNative[LiveConfig](contextConfig.Value, lm_read_live_config)
	if err != nil {
		return nil, err
	}
	initial := PublicLiveOpeningInit(int64(len(frames)), connection.AwaitSetup)
	if initial.Failure != nil {
		return nil, coreNativeFailure(initial.Failure)
	}
	state := initial.Value
	var socket LiveSocket
	var lease *nativeLiveOpeningSocket
	var stop func() bool
	defer func() {
		if stop != nil {
			stop()
		}
		cleanup := PublicLiveOpeningCleanup(state, err != nil)
		if cleanup.CloseSocket && lease != nil {
			failure := lease.Close()
			if failure != nil && !cleanup.SuppressFailure {
				err = failure
			}
		}
	}()
	advance := func(operation string) error {
		next := PublicLiveOpeningAdvance(state, operation)
		if next.Failure != nil {
			return coreNativeFailure(next.Failure)
		}
		state = next.Value
		return nil
	}
	ioFailure := func(failure error) error {
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		return failure
	}
	for {
		if canceled := ctx.Err(); canceled != nil {
			return nil, canceled
		}
		switch PublicLiveOpeningAction(state) {
		case "dial":
			dial := options.Dial
			if dial == nil {
				dial = func(ctx context.Context, url string, headers map[string]string) (LiveSocket, error) {
					return dialProviderWebSocket(ctx, url, headers, options.Request.Clock, connection.Provider)
				}
			}
			raw, failure := dial(ctx, connection.URL, connection.Headers)
			missing := raw == nil
			if !missing {
				value := reflect.ValueOf(raw)
				switch value.Kind() {
				case reflect.Ptr, reflect.Func, reflect.Interface, reflect.Map, reflect.Slice:
					missing = value.IsNil()
				}
			}
			if !missing {
				socket = raw
				lease = &nativeLiveOpeningSocket{socket: raw}
				if err = advance("acquire"); err != nil {
					return nil, err
				}
			}
			if failure != nil {
				return nil, ioFailure(failure)
			}
			if missing {
				return nil, &ValidationError{Type: "TypeError", Message: "live dial returned no socket"}
			}
			stop = context.AfterFunc(ctx, func() { lease.Close() })
		case "write":
			if err = lease.socket.WriteText(ctx, frames[state.Sent]); err != nil {
				return nil, ioFailure(err)
			}
			if err = advance("write"); err != nil {
				return nil, err
			}
		case "read":
			raw, failure := lease.socket.ReadMessage(ctx)
			if failure != nil && failure != io.EOF {
				return nil, ioFailure(failure)
			}
			if canceled := ctx.Err(); canceled != nil {
				return nil, canceled
			}
			reply := PublicLiveOpeningReply(state, connection.Provider, failure != io.EOF, string(raw))
			if reply.Failure != nil {
				return nil, liveSetupFailure(reply.Failure)
			}
			state = reply.Value
		case "commit":
			if stop != nil {
				stop()
			}
			if canceled := ctx.Err(); canceled != nil {
				return nil, canceled
			}
			if err = advance("commit"); err != nil {
				return nil, err
			}
			return &LiveSession{provider: connection.Provider, config: encodingConfig, codec: codec, socket: socket, sendGate: make(chan struct{}, 1), state: PublicLiveSessionInit()}, nil
		case "ready":
			return &LiveSession{provider: connection.Provider, config: encodingConfig, codec: codec, socket: socket, sendGate: make(chan struct{}, 1), state: PublicLiveSessionInit()}, nil
		}
	}
}

// Failed openings own this lease only until commit. Claim before IO, permitting
// a cancellation close and failure cleanup to converge without duplicate release.
type nativeLiveOpeningSocket struct {
	socket  LiveSocket
	mu      sync.Mutex
	closed  bool
	failure error
}

func (s *nativeLiveOpeningSocket) Close() error {
	s.mu.Lock()
	if s.closed {
		err := s.failure
		s.mu.Unlock()
		return err
	}
	s.closed = true
	s.mu.Unlock()
	var err error
	if abort, ok := s.socket.(interface{ abortLiveOpening() error }); ok {
		err = abort.abortLiveOpening()
	} else {
		err = s.socket.Close()
	}
	s.mu.Lock()
	s.failure = err
	s.mu.Unlock()
	return err
}
func (w *webSocket) abortLiveOpening() error { return w.abortTransport() }

func liveSetupFailure(failure *lmError) error {
	var fields struct {
		Message        string  `json:"message"`
		Provider       *string `json:"provider"`
		ProviderCode   *string `json:"provider_code"`
		CredentialHint *string `json:"credential_hint"`
	}
	if json.Unmarshal([]byte(failure.Message), &fields) != nil || fields.Message == "" {
		return coreNativeFailure(failure)
	}
	native, err := NewError(ErrorKind(failure.Type), fields.Message, ErrorOptions{Provider: fields.Provider, ProviderCode: fields.ProviderCode, CredentialHint: fields.CredentialHint})
	if err != nil {
		return err
	}
	return native
}

// Send encodes one client event and writes its frames.
func (s *LiveSession) Send(ctx context.Context, event LiveClientEvent) error {
	return s.sendEvents(ctx, []LiveClientEvent{event})
}

func (s *LiveSession) sendEvents(ctx context.Context, events []LiveClientEvent) error {
	if ctx == nil {
		return &ValidationError{Type: "TypeError", Message: "live send requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.sendGate <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-s.sendGate }()
	if err := s.ensureOpen(); err != nil {
		return err
	}
	for _, event := range events {
		frames, err := EncodeLiveClientEvent(s.provider, s.config, event, s.codec)
		if err != nil {
			return err
		}
		for _, frame := range frames {
			if err = s.socket.WriteText(ctx, frame); err != nil {
				return err
			}
		}
	}
	return nil
}

// LiveTurnOptions preserves the schema's default true when TurnComplete is nil.
type LiveTurnOptions struct{ TurnComplete *bool }

// LiveMediaOptions preserves the event's declared media default when unset.
type LiveMediaOptions struct{ MediaType *string }

// LiveToolResult is one ordered result. Content may be text, a Part, a slice of
// Parts, or a native value formatted as text. A map is not a Part constructor.
type LiveToolResult struct {
	ID      string
	Content any
}

type nativeLiveText struct{ value any }

func (s nativeLiveText) LiveTextValue() lmResult[string] {
	return lmResult[string]{Value: nativeDisplayValue(reflect.ValueOf(s.value), map[nativeVisit]bool{})}
}
func (s nativeLiveText) LivePartValue(index *big.Int) lmResult[any] {
	value := s.value
	if index.Sign() >= 0 {
		v := reflect.ValueOf(value)
		if !index.IsInt64() || index.Int64() >= int64(v.Len()) {
			return lmResultError[any](lmError{"ValueError", "native value index outside sequence"})
		}
		value = v.Index(int(index.Int64())).Interface()
	}
	input, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err == nil {
		err = strictJSON(input)
	}
	if err != nil {
		if validation, ok := err.(*ValidationError); ok {
			return lmResultError[any](lmError{validation.Type, validation.Message})
		}
		return lmResultError[any](lmError{"TypeError", "invalid native value"})
	}
	return lmResult[any]{Value: input}
}

// Generic native display for explicitly requested text: retain native scalar
// spelling and custom Stringers, with cycle-safe composite traversal.
func nativeDisplayValue(value reflect.Value, active map[nativeVisit]bool) string {
	if !value.IsValid() {
		return "<nil>"
	}
	if value.Kind() == reflect.Interface {
		if value.IsNil() {
			return "<nil>"
		}
		return nativeDisplayValue(value.Elem(), active)
	}
	if value.CanInterface() {
		if _, ok := value.Interface().(fmt.Stringer); ok {
			return fmt.Sprint(value.Interface())
		}
		if _, ok := value.Interface().(error); ok {
			return fmt.Sprint(value.Interface())
		}
		if _, ok := value.Interface().(fmt.Formatter); ok {
			return fmt.Sprint(value.Interface())
		}
	}
	if value.Kind() == reflect.Map || value.Kind() == reflect.Slice || value.Kind() == reflect.Ptr {
		if value.IsNil() {
			if value.Kind() == reflect.Ptr {
				return "<nil>"
			}
		}
		key := nativeVisit{value.Kind(), value.Pointer()}
		if active[key] {
			return "<cycle>"
		}
		active[key] = true
		defer delete(active, key)
	}
	switch value.Kind() {
	case reflect.Slice, reflect.Array:
		parts := make([]string, value.Len())
		for i := range parts {
			parts[i] = nativeDisplayValue(value.Index(i), active)
		}
		return "[" + strings.Join(parts, " ") + "]"
	case reflect.Map:
		keys := value.MapKeys()
		sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
		parts := make([]string, len(keys))
		for i, key := range keys {
			parts[i] = nativeDisplayValue(key, active) + ":" + nativeDisplayValue(value.MapIndex(key), active)
		}
		return "map[" + strings.Join(parts, " ") + "]"
	case reflect.Struct:
		parts := make([]string, value.NumField())
		for i := range parts {
			parts[i] = nativeDisplayValue(value.Field(i), active)
		}
		return "{" + strings.Join(parts, " ") + "}"
	case reflect.Ptr:
		return "&" + nativeDisplayValue(value.Elem(), active)
	default:
		return fmt.Sprint(value)
	}
}

// Describe host categories without visiting opaque payloads or formatting values.
func nativeLiveShape(value any, index int, sequence bool) map[string]any {
	out := map[string]any{"kind": "invalid", "index": index}
	if value == nil {
		return out
	}
	if record, ok := value.(nativeRecord); ok {
		out["kind"] = "record"
		unions := []any{}
		for _, name := range record.nativeUnions() {
			unions = append(unions, name)
		}
		out["unions"] = unions
		return out
	}
	if _, ok := value.(string); ok {
		out["kind"] = "string"
		return out
	}
	v := reflect.ValueOf(value)
	if sequence && (v.Kind() == reflect.Slice || v.Kind() == reflect.Array) {
		items := make([]any, v.Len())
		for i := range items {
			items[i] = nativeLiveShape(v.Index(i).Interface(), i, false)
		}
		out["kind"] = "sequence"
		out["value"] = items
	}
	return out
}

func (s *LiveSession) sendHelper(ctx context.Context, kind string, fields map[string]any) error {
	input, err := nativeJSONInput(fields, map[nativeVisit]bool{})
	if err != nil {
		return err
	}
	if err = strictJSON(input); err != nil {
		return err
	}
	result := PublicLiveHelper(kind, input.(map[string]any))
	if result.Failure != nil {
		return coreNativeFailure(result.Failure)
	}
	event, err := callNative[LiveClientEvent](result.Value, lm_construct_live_client_event)
	if err != nil {
		return err
	}
	return s.Send(ctx, event)
}
func (s *LiveSession) SendText(ctx context.Context, text string) error {
	return s.sendHelper(ctx, "text", map[string]any{"text": text})
}
func (s *LiveSession) SendTurn(ctx context.Context, content any, options LiveTurnOptions) error {
	boxed, err := boxNative(content, map[nativeVisit]bool{})
	if err != nil {
		return err
	}
	fields := map[string]any{"parts": boxed}
	if options.TurnComplete != nil {
		fields["turn_complete"] = *options.TurnComplete
	}
	return s.sendHelper(ctx, "turn", fields)
}
func (s *LiveSession) sendMedia(ctx context.Context, kind string, data any, options LiveMediaOptions) error {
	if bytes, ok := data.([]byte); ok {
		data = base64.StdEncoding.EncodeToString(bytes)
	}
	fields := map[string]any{"data": data}
	if options.MediaType != nil {
		fields["media_type"] = *options.MediaType
	}
	return s.sendHelper(ctx, kind, fields)
}
func (s *LiveSession) SendAudio(ctx context.Context, data any, options LiveMediaOptions) error {
	return s.sendMedia(ctx, "audio", data, options)
}
func (s *LiveSession) SendImage(ctx context.Context, data any, options LiveMediaOptions) error {
	return s.sendMedia(ctx, "image", data, options)
}
func (s *LiveSession) Interrupt(ctx context.Context) error {
	return s.sendHelper(ctx, "interrupt", map[string]any{})
}
func (s *LiveSession) EndAudio(ctx context.Context) error {
	return s.sendHelper(ctx, "end_audio", map[string]any{})
}
func (s *LiveSession) SendToolResult(ctx context.Context, results ...LiveToolResult) error {
	if err := s.ensureOpen(); err != nil {
		return err
	}
	check := PublicLiveSendCount(int64(len(results)))
	if check.Failure != nil {
		return coreNativeFailure(check.Failure)
	}
	events := make([]LiveClientEvent, 0, len(results))
	for _, item := range results {
		boxed := nativeLiveShape(item.Content, -1, true)
		checked := PublicLiveToolResult(item.ID, boxed, nativeLiveText{item.Content})
		if checked.Failure != nil {
			return coreNativeFailure(checked.Failure)
		}
		event, err := callNative[LiveClientEvent](checked.Value, lm_construct_live_client_event)
		if err != nil {
			return err
		}
		events = append(events, event)
	}
	return s.sendEvents(ctx, events)
}

// Recv returns the next server event; io.EOF after the server closes.
func (s *LiveSession) Recv(ctx context.Context) (LiveServerEvent, error) {
	if ctx == nil {
		return LiveServerEvent{}, &ValidationError{Type: "TypeError", Message: "live receive requires a context"}
	}
	if err := ctx.Err(); err != nil {
		return LiveServerEvent{}, err
	}
	s.mu.Lock()
	begin := PublicLiveSessionBeginRead(s.state)
	if begin.Failure != nil {
		s.mu.Unlock()
		return LiveServerEvent{}, coreNativeFailure(begin.Failure)
	}
	s.state = begin.Value
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.state = PublicLiveSessionEndRead(s.state); s.mu.Unlock() }()
	for {
		if err := ctx.Err(); err != nil {
			return LiveServerEvent{}, err
		}
		s.mu.Lock()
		action := PublicLiveSessionAction(s.state, len(s.pending) > 0)
		if action.Failure != nil {
			s.mu.Unlock()
			return LiveServerEvent{}, coreNativeFailure(action.Failure)
		}
		switch action.Value {
		case "yield":
			event := s.pending[0]
			s.pending[0] = LiveServerEvent{}
			s.pending = s.pending[1:]
			s.mu.Unlock()
			return event, nil
		case "eof":
			s.mu.Unlock()
			return LiveServerEvent{}, io.EOF
		}
		s.mu.Unlock()
		raw, err := s.socket.ReadMessage(ctx)
		if err != nil {
			if err == io.EOF {
				s.mu.Lock()
				s.state = PublicLiveSessionEof(s.state)
				s.mu.Unlock()
			}
			return LiveServerEvent{}, err
		}
		if err = s.ensureOpen(); err != nil {
			return LiveServerEvent{}, err
		}
		events, err := DecodeLiveServerFrame(s.provider, raw)
		if err != nil {
			return LiveServerEvent{}, err
		}
		s.mu.Lock()
		s.pending = append(s.pending, events...)
		s.mu.Unlock()
	}
}

// Turn collects one bounded turn from this session.
func (s *LiveSession) Turn(options TurnViewOptions) (*TurnView, error) {
	return NewTurnView(s, options)
}

// Close ends the session; it is idempotent.
func (s *LiveSession) Close() error {
	return s.CloseContext(context.Background())
}

// CloseContext ends the session once. Built-in sockets honor cancellation
// across both the close frame and TLS shutdown. Custom sockets can implement
// LiveSocketContextCloser to accept a cancellable context. Their legacy Close
// remains available with a noncancellable context.
func (s *LiveSession) CloseContext(ctx context.Context) error {
	if ctx == nil {
		return &ValidationError{Type: "TypeError", Message: "live close requires a context"}
	}
	closer, supported := s.socket.(LiveSocketContextCloser)
	checked := PublicLiveCloseSupport(ctx.Done() != nil, supported)
	if checked.Failure != nil {
		return coreNativeFailure(checked.Failure)
	}
	s.mu.Lock()
	plan := PublicLiveSessionClose(s.state)
	s.state = plan.State
	s.mu.Unlock()
	if !plan.CloseSocket {
		return nil
	}
	if supported {
		return closer.CloseContext(ctx)
	}
	return s.socket.Close()
}

func (s *LiveSession) ensureOpen() error {
	s.mu.Lock()
	check := PublicLiveSessionRequireOpen(s.state)
	s.mu.Unlock()
	if check.Failure != nil {
		return coreNativeFailure(check.Failure)
	}
	return nil
}

// Judgment builders (lm15.judgments): response_format schemas a judging
// model answers. The order of options, levels and properties is kept: it is
// the order the model sees and the wire carries.

// ChoiceOption is one choice: its key and an optional description.
type ChoiceOption struct {
	Key         string
	Description *string
}

// ScoreLevel is one ordered level, low to high: an optional name and an
// optional description.
type ScoreLevel struct {
	Name        *string
	Description *string
}

// JudgmentProperty is one named judgment inside Judgments.
type JudgmentProperty struct {
	Name   string
	Schema json.RawMessage
}

func judgmentJSON(result lmResult[any]) (json.RawMessage, error) {
	if result.Failure != nil {
		return nil, coreNativeFailure(result.Failure)
	}
	encoded := lmJSONEncodeCompact(result.Value)
	if encoded.Failure != nil {
		return nil, coreNativeFailure(encoded.Failure)
	}
	return json.RawMessage(encoded.Value), nil
}

func optionalText(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// JudgmentYesNo is a yes/no judgment property.
func JudgmentYesNo(instruction string) (json.RawMessage, error) {
	return judgmentJSON(PublicJudgmentYesNo(instruction))
}

// JudgmentChoice is a choice among keys; undescribed keys make an enum.
func JudgmentChoice(instruction string, options []ChoiceOption) (json.RawMessage, error) {
	pairs := []any{}
	for _, o := range options {
		pairs = append(pairs, []any{o.Key, optionalText(o.Description)})
	}
	return judgmentJSON(PublicJudgmentChoice(instruction, pairs))
}

// JudgmentScore is an ordered judgment of 2 to 10 levels, low to high.
func JudgmentScore(instruction string, levels []ScoreLevel) (json.RawMessage, error) {
	pairs := []any{}
	for _, l := range levels {
		pairs = append(pairs, []any{optionalText(l.Name), optionalText(l.Description)})
	}
	return judgmentJSON(PublicJudgmentScore(instruction, pairs))
}

// JudgmentBoundingBox asks where in the request's image the instruction's
// subject is: top, bottom, left and right as fractions from the top-left.
func JudgmentBoundingBox(instruction string) (json.RawMessage, error) {
	return judgmentJSON(PublicJudgmentBoundingBox(instruction))
}

// Judgments is the response_format declaring properties, in order (name
// "judgments" and strict when unset by the caller).
func Judgments(name string, strict bool, properties ...JudgmentProperty) (json.RawMessage, error) {
	pairs := []any{}
	for _, p := range properties {
		schema := lmJSONParse(string(p.Schema))
		if schema.Failure != nil {
			return nil, &ValidationError{Type: "TypeError", Message: "judgment property " + p.Name + " is not JSON"}
		}
		pairs = append(pairs, []any{p.Name, schema.Value})
	}
	return judgmentJSON(PublicJudgments(name, strict, pairs))
}

// ResponseFromOpenAIChatOptions: Model fills Response.model when the body has
// none; Choice names the choice to read (unset refuses several); a json_schema
// ResponseFormat folds a judgment answer into a data part (MAP-14).
type ResponseFromOpenAIChatOptions struct {
	Model          string
	Choice         *json.Number
	ResponseFormat json.RawMessage
}

// ResponseFromOpenAIChat reads a Chat Completions response body (from a
// server or a client library that imitates one) into the canonical Response:
// the reading-side twin of IngestOpenAIChatRequest, under OpenAI's own usage
// counting. An error envelope raises the typed provider error.
func ResponseFromOpenAIChat(body any, options ResponseFromOpenAIChatOptions) (*Response, error) {
	if err := strictJSON(body); err != nil {
		return nil, err
	}
	model := options.Model
	if model == "" {
		model = "openai-chat"
	}
	shape := map[string]any{"model": model, "messages": []any{map[string]any{"role": "user", "parts": []any{map[string]any{"type": "text", "text": "."}}}}}
	if len(options.ResponseFormat) > 0 {
		shape["config"] = map[string]any{"response_format": options.ResponseFormat}
	}
	wire, err := json.Marshal(shape)
	if err != nil {
		return nil, err
	}
	var request Request
	if err := json.Unmarshal(wire, &request); err != nil {
		return nil, err
	}
	canonical, err := normalizeNative(request, lm_construct_request)
	if err != nil {
		return nil, err
	}
	var choice any
	if options.Choice != nil {
		choice = *options.Choice
	}
	settings := map[string]any{"reasoning_usage": "in_completion", "choice": choice, "stop_in_text": "excluded"}
	if err := strictJSON(settings); err != nil {
		return nil, err
	}
	checked := PublicResponseFromOpenaiChat(body, options.Model, canonical, settings, errorModelForms, errorAuthForms, rt_table("openai_response_error_classes"))
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	mapped := checked.Value
	if mapped.ErrorKind != "" {
		provider := "openai-chat"
		var code, feature *string
		if mapped.ProviderCode != "" {
			code = &mapped.ProviderCode
		}
		if mapped.Feature != "" {
			feature = &mapped.Feature
		}
		failure, err := NewError(ErrorKind(mapped.ErrorKind), mapped.ErrorMessage, ErrorOptions{Provider: &provider, ProviderCode: code, Feature: feature})
		if err != nil {
			return nil, err
		}
		return nil, failure
	}
	return callNative[*Response](mapped.Response, lm_read_response)
}

// ResponseToEvents is a complete Response as the stream events that would
// have built it: start, one delta per part (and per continuation state), the
// message's continuation, end. The first text delta carries the message's
// log probabilities; a part with no delta form is a TypeError, never dropped.
func ResponseToEvents(response Response) ([]StreamEvent, error) {
	canonical, err := normalizeNative(response, lm_construct_response)
	if err != nil {
		return nil, err
	}
	checked := PublicResponseToEvents(canonical)
	if checked.Failure != nil {
		return nil, &ValidationError{Type: checked.Failure.Type, Message: checked.Failure.Message}
	}
	events := make([]StreamEvent, 0, len(checked.Value))
	for _, raw := range checked.Value {
		event, err := callNative[StreamEvent](raw, lm_read_stream_event)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

// ModelSelection is an exact route and model bound to one connection and its
// identity generation (AUTH-23). It confers no access.
type ModelSelection struct {
	Provider           string
	Model              string
	ConnectionID       string
	IdentityGeneration string
}

// Routed is the provider:model string the selection routes as.
func (s ModelSelection) Routed() string { return s.Provider + ":" + s.Model }

// ConnectOptions: Provider and Model skip their pickers; UI asks the person
// (nil: a TerminalUI on an interactive terminal, else a refusal); Capability filters the model
// picker to models known to support it; AllowUnverified offers methods with
// no live receipt, labelled; Router is the base for the bound client's
// router; Env is the environment env-key methods are offered from (nil:
// this process's).
type ConnectOptions struct {
	Provider        *string
	Model           *string
	UI              ManagedLoginUI
	Capability      string
	AllowUnverified bool
	Router          RouterOptions
	Env             map[string]string
	Transport       ManagedAuthTransport
	// OpenBrowser lets the default terminal UI open https sign-in links.
	OpenBrowser bool
}

func interactiveTerminal() bool {
	for _, file := range []*os.File{os.Stdin, os.Stderr} {
		info, err := file.Stat()
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			return false
		}
	}
	return true
}

// BoundClient is one connection and one model (AUTH-23): ordinary canonical
// requests and responses through a router pinned to that connection.
// Closing it is not a logout.
type BoundClient struct {
	auth      *ManagedAuth
	selection ModelSelection
	router    *Router
}

func (b *BoundClient) String() string   { return "BoundClient(" + b.selection.Routed() + ")" }
func (b *BoundClient) GoString() string { return b.String() }

// Selection is the bound route, model and connection.
func (b *BoundClient) Selection() ModelSelection { return b.selection }

// Request is an ordinary canonical Request for the selected model.
func (b *BoundClient) Request(messages []*Message) Request {
	return Request{Model: b.selection.Routed(), Messages: messages}
}

func (b *BoundClient) coerce(request Request) (Request, error) {
	var named any
	if request.Model != "" {
		named = request.Model
	}
	routed := PublicBoundRequestModel(b.selection.Provider, b.selection.Model, named, false, len(request.Messages) > 0)
	if routed.Failure != nil {
		return request, managedFailure(routed.Failure)
	}
	request.Model = routed.Value
	return request, nil
}

// Complete sends a Request whose model is empty or exactly this selection.
func (b *BoundClient) Complete(ctx context.Context, request Request) (*Response, error) {
	request, err := b.coerce(request)
	if err != nil {
		return nil, err
	}
	return b.router.Complete(ctx, request)
}

// Stream is Complete's streamed form.
func (b *BoundClient) Stream(ctx context.Context, request Request) (ProviderStream, error) {
	request, err := b.coerce(request)
	if err != nil {
		return nil, err
	}
	return b.router.Stream(ctx, request)
}

// Close releases this client's own transport; the Auth stays the caller's.
func (b *BoundClient) Close() error { return b.router.Close() }

// Plan is the MAP-13 pre-flight of a request for this selection.
func (b *BoundClient) Plan(request Request) ([]*Adaptation, error) {
	request, err := b.coerce(request)
	if err != nil {
		return nil, err
	}
	return b.router.Plan(request)
}

func connectRefusal(kind, provider string) error {
	result := PublicConnectRefusal(kind, provider)
	if result.Failure != nil {
		return managedFailure(result.Failure)
	}
	return nil
}

func connectAsk(ui ManagedLoginUI, prompt any) (string, error) {
	plain, err := managedPlain(prompt)
	if err != nil {
		return "", err
	}
	answer, ok, err := ui.Prompt(plain.(map[string]any))
	if err != nil || !ok {
		return "", connectRefusal("cancelled", "")
	}
	return answer, nil
}

func connectNotify(ui ManagedLoginUI, message string) error {
	return ui.Notify(map[string]any{"type": "info", "message": message})
}

// Connect chooses (or makes) a connection and a model and returns a client
// bound to them (AUTH-23): saved connections first (subscriptions before
// keys), else the chosen login or setup, then the account's model list or a
// typed model id. A completed login stays saved even if the model choice is
// then cancelled. It never sends a prompt or changes another router.
func Connect(ctx context.Context, auth *ManagedAuth, options ConnectOptions) (*BoundClient, error) {
	ui := options.UI
	if ui == nil {
		// As the reference: a terminal adapter when a person is at an
		// interactive terminal, otherwise a refusal before any secret is read.
		if !interactiveTerminal() {
			return nil, connectRefusal("no_ui", "")
		}
		ui = &TerminalUI{OpenBrowser: options.OpenBrowser}
	}
	if auth == nil {
		// As the reference: the person's own store (Auth.local).
		local, err := NewLocalManagedAuth("", ManagedAuthOptions{})
		if err != nil {
			return nil, err
		}
		auth = local
	}
	call := func(f func(tx *managedTx) lmResult[map[string]any]) (map[string]any, error) {
		out, err := managedCall(auth, f)
		if err != nil {
			return nil, err
		}
		plain, err := managedPlain(out)
		if err != nil {
			return nil, err
		}
		return plain.(map[string]any), nil
	}
	notices := func(provider, model, label string) map[string]any {
		plain, _ := managedPlain(PublicConnectNotices(auth.path, provider, model, label).Value)
		return plain.(map[string]any)
	}
	if err := connectNotify(ui, notices("", "", "")["store"].(string)); err != nil {
		return nil, err
	}
	var provider any
	if options.Provider != nil {
		provider = *options.Provider
	}
	menu, err := call(func(tx *managedTx) lmResult[map[string]any] {
		return PublicConnectConnections(provider, tx, auth, managedTables(), routingTables.Aliases, auth.path)
	})
	if err != nil {
		return nil, err
	}
	var connection map[string]any
	newOne := func() (map[string]any, error) { return connectNew(auth, ui, options) }
	switch {
	case menu["auto"] != nil:
		connection = menu["auto"].(map[string]any)
	case menu["new"] == true:
		if connection, err = newOne(); err != nil {
			return nil, err
		}
	default:
		answer, err := connectAsk(ui, menu["prompt"])
		if err != nil {
			return nil, err
		}
		if answer == "__new__" {
			if connection, err = newOne(); err != nil {
				return nil, err
			}
		} else {
			listed, _ := menu["connections"].([]any)
			for _, raw := range listed {
				if c, _ := raw.(map[string]any); c != nil && c["id"] == answer {
					connection = c
				}
			}
			if connection == nil {
				return nil, connectRefusal("unknown", "")
			}
		}
	}
	chosenProvider, _ := connection["provider"].(string)
	selection := ModelSelection{Provider: chosenProvider, ConnectionID: fmt.Sprint(connection["id"]), IdentityGeneration: fmt.Sprint(connection["identity_generation"])}
	base := options.Router
	base.Managed = auth
	if options.Model != nil {
		selection.Model = *options.Model
	} else {
		failure := PublicConnectCapabilityFailure(options.Capability).Value
		models := []any{}
		if failure == "" {
			lister := NewRouter(base)
			infos, listErr := lister.ListModels(ctx, chosenProvider)
			lister.Close()
			var native *Error
			switch {
			case listErr == nil:
				for _, info := range infos {
					wire, _ := json.Marshal(info)
					var plain any
					json.Unmarshal(wire, &plain)
					models = append(models, plain)
				}
			case errors.As(listErr, &native) && native.Kind == AuthOperationError:
				return nil, listErr
			case errors.As(listErr, &native):
				failure = string(native.Kind)
			default:
				failure = "Exception"
			}
		}
		menuResult := PublicConnectModels(chosenProvider, models, failure, options.Capability)
		if menuResult.Failure != nil {
			return nil, managedFailure(menuResult.Failure)
		}
		plain, err := managedPlain(menuResult.Value)
		if err != nil {
			return nil, err
		}
		picker := plain.(map[string]any)
		for _, notice := range picker["notices"].([]any) {
			if err := connectNotify(ui, notice.(string)); err != nil {
				return nil, err
			}
		}
		answer, err := connectAsk(ui, picker["prompt"])
		if err != nil {
			return nil, err
		}
		if answer == "__manual__" {
			typed, err := connectAsk(ui, picker["manual_prompt"])
			if err != nil {
				return nil, err
			}
			checked := PublicConnectManualModel(chosenProvider, typed)
			if checked.Failure != nil {
				return nil, managedFailure(checked.Failure)
			}
			answer = checked.Value
		}
		selection.Model = answer
	}
	label, _ := connection["label"].(string)
	if err := connectNotify(ui, notices(selection.Provider, selection.Model, label)["ready"].(string)); err != nil {
		return nil, err
	}
	router := NewRouter(base)
	router.pin = []string{selection.ConnectionID, selection.IdentityGeneration}
	return &BoundClient{auth: auth, selection: selection, router: router}, nil
}

// connectNew: a provider (asked if not given), a method, consent to replace
// an existing connection, then the setup or the login.
func connectNew(auth *ManagedAuth, ui ManagedLoginUI, options ConnectOptions) (map[string]any, error) {
	provider := ""
	if options.Provider != nil {
		provider = *options.Provider
	} else {
		menu, err := managedPlain(PublicConnectProviders(managedTables(), routingTables.Aliases, auth.path).Value)
		if err != nil {
			return nil, err
		}
		if provider, err = connectAsk(ui, menu.(map[string]any)["prompt"]); err != nil {
			return nil, err
		}
	}
	env := options.Env
	if env == nil {
		env = map[string]string{}
		for _, pair := range os.Environ() {
			if k, v, ok := strings.Cut(pair, "="); ok {
				env[k] = v
			}
		}
	}
	envObject := map[string]any{}
	for k, v := range env {
		envObject[k] = v
	}
	methodMenu := PublicConnectMethods(provider, options.AllowUnverified, envObject, managedTables(), routingTables.Aliases, auth.path)
	if methodMenu.Failure != nil {
		return nil, managedFailure(methodMenu.Failure)
	}
	plainMenu, err := managedPlain(methodMenu.Value)
	if err != nil {
		return nil, err
	}
	methodChoice := plainMenu.(map[string]any)
	methodID, _ := methodChoice["auto"].(string)
	if methodID == "" {
		if methodID, err = connectAsk(ui, methodChoice["prompt"]); err != nil {
			return nil, err
		}
	}
	replaceMenu, err := managedCall(auth, func(tx *managedTx) lmResult[map[string]any] {
		return PublicConnectReplace(provider, tx, auth, managedTables(), routingTables.Aliases, auth.path)
	})
	if err != nil {
		return nil, err
	}
	plainReplace, _ := managedPlain(replaceMenu)
	replace := plainReplace.(map[string]any)
	var replaceID *string
	if replace["prompt"] != nil {
		answer, err := connectAsk(ui, replace["prompt"])
		if err != nil {
			return nil, err
		}
		existing := replace["existing"].(map[string]any)
		if answer == "keep" {
			return existing, nil
		}
		id := fmt.Sprint(existing["id"])
		replaceID = &id
	}
	methods, err := auth.Methods(provider)
	if err != nil {
		return nil, err
	}
	flow := ""
	for _, raw := range methods {
		if m, _ := raw.(map[string]any); m != nil && m["id"] == methodID {
			flow, _ = m["flow"].(string)
		}
	}
	if flow == "form" || flow == "source_recipe" {
		stepsResult := PublicConnectFields(provider, methodID, managedTables(), routingTables.Aliases, auth.path)
		if stepsResult.Failure != nil {
			return nil, managedFailure(stepsResult.Failure)
		}
		plainSteps, _ := managedPlain(stepsResult.Value)
		answers := map[string]string{}
		for _, raw := range plainSteps.([]any) {
			step := raw.(map[string]any)
			field, _ := step["field_id"].(string)
			if answer, ok := step["answer"].(string); ok {
				answers[field] = answer
				continue
			}
			answer, err := connectAsk(ui, step["prompt"])
			if err != nil {
				return nil, err
			}
			answers[field] = answer
		}
		return auth.Configure(provider, methodID, answers, nil, replaceID)
	}
	connection, err := auth.Login(provider, ManagedLoginOptions{Method: &methodID, Replace: replaceID, AllowUnverified: options.AllowUnverified, UI: ui, Transport: options.Transport})
	var cancelled *LoginCancelledError
	if errors.As(err, &cancelled) {
		return nil, connectRefusal("sign_in_cancelled", provider)
	}
	if err != nil {
		return nil, err
	}
	if inner, ok := connection["connection"].(map[string]any); ok {
		return inner, nil
	}
	return connection, nil
}

// ─── Provider resources: files, caches, batches, generation, video ──────
//
// The reference's shared ProviderLM drivers (providers/base.py): each
// operation builds its compiled request(s), sends them over this provider's
// transport, turns an HTTP failure into the provider's typed error and reads
// the reply with the compiled parser. Nothing here names a provider.

type resourceReply struct {
	status  int64
	headers []HeaderField
	body    []byte
}

type resourceAccess struct {
	ctx       context.Context
	transport HTTPTransport
	release   func()
}

func (c *OpenAIChatLM) resourceAccess(ctx context.Context) (resourceAccess, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return resourceAccess{}, err
	}
	return resourceAccess{op.context, c.transport, op.release}, nil
}

func (c *AnthropicLM) resourceAccess(ctx context.Context) (resourceAccess, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return resourceAccess{}, err
	}
	return resourceAccess{op.context, c.transport, op.release}, nil
}

func (c *GeminiLM) resourceAccess(ctx context.Context) (resourceAccess, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return resourceAccess{}, err
	}
	return resourceAccess{op.context, c.transport, op.release}, nil
}

func (c *ResponsesLM) resourceAccess(ctx context.Context) (resourceAccess, error) {
	op, err := c.begin(ctx)
	if err != nil {
		return resourceAccess{}, err
	}
	return resourceAccess{op.context, c.transport, op.release}, nil
}

// send performs one exchange and reads the whole reply.
func (p *ProviderLM) send(ctx context.Context, wire TransportRequest) (*resourceReply, error) {
	client, err := p.dialectClient()
	if err != nil {
		return nil, err
	}
	access := resourceAccess{ctx: ctx, release: func() {}}
	if owner, ok := client.(interface {
		resourceAccess(context.Context) (resourceAccess, error)
	}); ok {
		if access, err = owner.resourceAccess(ctx); err != nil {
			return nil, err
		}
	} else {
		access.transport = client.(HTTPTransport)
	}
	defer access.release()
	reply, err := access.transport.Stream(access.ctx, wire)
	if err != nil {
		return nil, err
	}
	defer reply.Close()
	body, err := reply.ReadAll()
	if err != nil {
		return nil, err
	}
	return &resourceReply{reply.Status, reply.Headers, body}, nil
}

func (p *ProviderLM) replyOptions() HTTPJSONReplyOptions {
	return HTTPJSONReplyOptions{Clock: p.options.Clock}
}

// httpFailure is the provider's typed error for a failed reply (nil below 400).
func (p *ProviderLM) httpFailure(reply *resourceReply) error {
	if reply.status < 400 {
		return nil
	}
	_, err := ParseHTTPJSONReply(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
	return p.wireError(err)
}

// replyObject is a successful reply's JSON object (base.py _reply_object).
func (p *ProviderLM) replyObject(reply *resourceReply) (any, error) {
	if _, err := ParseHTTPJSONReply(p.provider, reply.status, reply.headers, reply.body, p.replyOptions()); err != nil {
		return nil, p.wireError(err)
	}
	var object map[string]any
	if json.Unmarshal(reply.body, &object) != nil || object == nil {
		return nil, &ValidationError{Type: "TypeError", Message: "expected a JSON object"}
	}
	return json.RawMessage(reply.body), nil
}

func (p *ProviderLM) exchange(ctx context.Context, wire TransportRequest, build error) (*resourceReply, error) {
	if build != nil {
		return nil, build
	}
	reply, err := p.send(ctx, wire)
	if err != nil {
		return nil, err
	}
	return reply, p.httpFailure(reply)
}

func (p *ProviderLM) fileOptions() FileRequestOptions {
	o := p.options
	return FileRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock}
}

func (p *ProviderLM) fileExchange(ctx context.Context, op string, set func(*FileRequestOptions)) (*resourceReply, error) {
	options := p.fileOptions()
	set(&options)
	wire, err := BuildFileRequest(p.provider, op, options)
	return p.exchange(ctx, wire, err)
}

// FileUpload stores a file with the provider; FileInfo.ID is what a media
// Part's file_id names. It may come back pending (FileWaitReady).
func (p *ProviderLM) FileUpload(ctx context.Context, request FileUploadRequest) (*FileInfo, error) {
	reply, err := p.fileExchange(ctx, "upload", func(o *FileRequestOptions) { o.Upload = &request })
	if err != nil {
		return nil, err
	}
	return ParseFileInfoResponse(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
}

// FileGet is one stored file's snapshot.
func (p *ProviderLM) FileGet(ctx context.Context, fileID string) (*FileInfo, error) {
	reply, err := p.fileExchange(ctx, "get", func(o *FileRequestOptions) { o.FileID = fileID })
	if err != nil {
		return nil, err
	}
	return ParseFileInfoResponse(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
}

// FileList is one page of this credential's files; cursor is the previous
// page's NextCursor.
func (p *ProviderLM) FileList(ctx context.Context, limit int, cursor *string) (*FilePage, error) {
	reply, err := p.fileExchange(ctx, "list", func(o *FileRequestOptions) { o.Limit, o.Cursor = limit, cursor })
	if err != nil {
		return nil, err
	}
	return ParseFilePageResponse(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
}

// FileDelete deletes a stored file; a nil error is the confirmation.
func (p *ProviderLM) FileDelete(ctx context.Context, fileID string) error {
	_, err := p.fileExchange(ctx, "delete", func(o *FileRequestOptions) { o.FileID = fileID })
	return err
}

// FileDownload is a file's content where the provider allows downloading
// that file; its refusal is forwarded typed.
func (p *ProviderLM) FileDownload(ctx context.Context, fileID string) ([]byte, error) {
	reply, err := p.fileExchange(ctx, "download", func(o *FileRequestOptions) { o.FileID = fileID })
	if err != nil {
		return nil, err
	}
	return reply.body, nil
}

// FileWaitReady polls until the file leaves pending and returns that
// snapshot (ready or failed); a negative timeout waits indefinitely.
func (p *ProviderLM) FileWaitReady(ctx context.Context, fileID string, pollEvery, timeout time.Duration) (*FileInfo, error) {
	deadline := time.Time{}
	if timeout >= 0 {
		deadline = time.Now().Add(timeout)
	}
	info, err := p.FileGet(ctx, fileID)
	for err == nil && info.Readiness != nil && *info.Readiness == "pending" {
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return nil, jobWaitExpired("file", fileID, "pending", timeout)
		}
		if err := sleepContext(ctx, pollEvery); err != nil {
			return nil, err
		}
		info, err = p.FileGet(ctx, fileID)
	}
	return info, err
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func jobWaitExpired(kind, id, status string, timeout time.Duration) error {
	text := strconv.FormatFloat(timeout.Seconds(), 'f', -1, 64)
	// The reference's builtin TimeoutError (VideoWaitTimeout for video), not
	// the transport TimeoutError kind; Go callers test it as the family says,
	// with errors.Is(err, context.DeadlineExceeded).
	if result := PublicJobWaitExpired(kind, id, status, text); result.Failure != nil {
		return &waitExpiredError{ValidationError{Type: result.Failure.Type, Message: result.Failure.Message}}
	}
	return nil
}

func jobRequireDone(kind, id, status string) error {
	if result := PublicJobRequireDone(kind, id, status); result.Failure != nil {
		return coreNativeFailure(result.Failure)
	}
	return nil
}

func (p *ProviderLM) cacheOptions() CacheRequestOptions {
	o := p.options
	return CacheRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock}
}

func (p *ProviderLM) cacheExchange(ctx context.Context, op string, set func(*CacheRequestOptions)) (*resourceReply, error) {
	options := p.cacheOptions()
	set(&options)
	wire, err := BuildCacheRequest(p.provider, op, options)
	return p.exchange(ctx, wire, err)
}

func (p *ProviderLM) cacheInfo(reply *resourceReply, err error) (*CacheInfo, error) {
	if err != nil {
		return nil, err
	}
	return ParseCacheInfoResponse(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
}

// CacheCreate stores a prefix (model, system, tools, messages) as a cache
// object; ttlSeconds and label may be nil.
func (p *ProviderLM) CacheCreate(ctx context.Context, prefix Request, ttlSeconds *int64, label *string) (*CacheInfo, error) {
	return p.cacheInfo(p.cacheExchange(ctx, "create", func(o *CacheRequestOptions) { o.Prefix, o.TTLSeconds, o.Label = &prefix, ttlSeconds, label }))
}

// CacheGet is one stored cache's snapshot.
func (p *ProviderLM) CacheGet(ctx context.Context, cacheID string) (*CacheInfo, error) {
	return p.cacheInfo(p.cacheExchange(ctx, "get", func(o *CacheRequestOptions) { o.CacheID = cacheID }))
}

// CacheUpdate sets a stored cache's time to live.
func (p *ProviderLM) CacheUpdate(ctx context.Context, cacheID string, ttlSeconds int64) (*CacheInfo, error) {
	return p.cacheInfo(p.cacheExchange(ctx, "update", func(o *CacheRequestOptions) { o.CacheID, o.TTLSeconds = cacheID, &ttlSeconds }))
}

// CacheList is one page of this credential's caches.
func (p *ProviderLM) CacheList(ctx context.Context, limit int, cursor *string) (*CachePage, error) {
	reply, err := p.cacheExchange(ctx, "list", func(o *CacheRequestOptions) { o.Limit, o.Cursor = limit, cursor })
	if err != nil {
		return nil, err
	}
	return ParseCachePageResponse(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
}

// CacheDelete deletes a stored cache; a nil error is the confirmation.
func (p *ProviderLM) CacheDelete(ctx context.Context, cacheID string) error {
	_, err := p.cacheExchange(ctx, "delete", func(o *CacheRequestOptions) { o.CacheID = cacheID })
	return err
}

func (p *ProviderLM) generationOptions() GenerationRequestOptions {
	o := p.options
	return GenerationRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, MediaReader: o.MediaReader, Clock: o.Clock}
}

// ImageGenerate generates images, or edits the request's input images on
// the provider's own edit door.
func (p *ProviderLM) ImageGenerate(ctx context.Context, request ImageGenerationRequest) (*ImageGenerationResponse, error) {
	wire, err := BuildImageGenerationRequest(p.provider, request, p.generationOptions())
	reply, err := p.exchange(ctx, wire, err)
	if err != nil {
		return nil, err
	}
	return ParseImageGenerationResponse(p.provider, request, reply.status, reply.headers, reply.body, p.replyOptions())
}

// SpeechGenerate is text-to-speech; omitted voice and format are the
// server's defaults, reported in the returned part's media type.
func (p *ProviderLM) SpeechGenerate(ctx context.Context, request SpeechGenerationRequest) (*SpeechGenerationResponse, error) {
	wire, err := BuildSpeechGenerationRequest(p.provider, request, p.generationOptions())
	reply, err := p.exchange(ctx, wire, err)
	if err != nil {
		return nil, err
	}
	return ParseSpeechGenerationResponse(p.provider, request, reply.status, reply.headers, reply.body, p.replyOptions())
}

func (p *ProviderLM) batchOptions() BatchRequestOptions {
	o := p.options
	return BatchRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, Adaptations: o.Adaptations, MediaReader: o.MediaReader, Clock: o.Clock}
}

func (p *ProviderLM) batchRequests(action string, set func(*BatchRequestOptions)) ([]TransportRequest, error) {
	options := p.batchOptions()
	set(&options)
	return BuildBatchRequests(p.provider, action, options)
}

func (p *ProviderLM) batchJob(ctx context.Context, action, batchID string) (*BatchJobInfo, *resourceReply, error) {
	wires, err := p.batchRequests(action, func(o *BatchRequestOptions) { o.BatchID = batchID })
	if err != nil {
		return nil, nil, err
	}
	reply, err := p.exchange(ctx, wires[0], nil)
	if err != nil {
		return nil, nil, err
	}
	job, err := ParseBatchJobResponse(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
	return job, reply, err
}

// BatchSubmit queues a batch with the provider (after OpenAI's JSONL
// upload) and returns the ticket snapshot. Every nested request is planned
// first; there is no local fan-out fallback.
func (p *ProviderLM) BatchSubmit(ctx context.Context, request BatchRequest) (*BatchJobInfo, error) {
	uploads, err := p.batchRequests("upload", func(o *BatchRequestOptions) { o.Batch = &request })
	if err != nil {
		return nil, err
	}
	var uploadBody any
	if len(uploads) > 0 {
		reply, err := p.exchange(ctx, uploads[0], nil)
		if err != nil {
			return nil, err
		}
		if uploadBody, err = p.replyObject(reply); err != nil {
			return nil, err
		}
	}
	wires, err := p.batchRequests("submit", func(o *BatchRequestOptions) { o.Batch, o.UploadBody = &request, uploadBody })
	if err != nil {
		return nil, err
	}
	reply, err := p.exchange(ctx, wires[0], nil)
	if err != nil {
		return nil, err
	}
	return ParseBatchJobResponse(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
}

// BatchStatus is a batch's current snapshot.
func (p *ProviderLM) BatchStatus(ctx context.Context, batchID string) (*BatchJobInfo, error) {
	job, _, err := p.batchJob(ctx, "status", batchID)
	return job, err
}

// BatchCancel requests cancellation (a request, not a guarantee).
func (p *ProviderLM) BatchCancel(ctx context.Context, batchID string) (*BatchJobInfo, error) {
	job, _, err := p.batchJob(ctx, "cancel", batchID)
	return job, err
}

// BatchList enumerates this credential's batch jobs, newest first.
func (p *ProviderLM) BatchList(ctx context.Context, limit int) ([]*BatchJobInfo, error) {
	wires, err := p.batchRequests("list", func(o *BatchRequestOptions) { o.Limit = limit })
	if err != nil {
		return nil, err
	}
	reply, err := p.exchange(ctx, wires[0], nil)
	if err != nil {
		return nil, err
	}
	return ParseBatchListResponse(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
}

// BatchResults is a finished batch's entries in submission order; a running
// batch is a ValueError.
func (p *ProviderLM) BatchResults(ctx context.Context, batchID string) ([]*BatchEntry, error) {
	job, reply, err := p.batchJob(ctx, "status", batchID)
	if err != nil {
		return nil, err
	}
	if err := jobRequireDone("batch", batchID, string(job.Status)); err != nil {
		return nil, err
	}
	statusBody, err := p.replyObject(reply)
	if err != nil {
		return nil, err
	}
	fetches, err := p.batchRequests("result_fetches", func(o *BatchRequestOptions) { o.StatusBody = statusBody })
	if err != nil {
		return nil, err
	}
	texts := make([][]byte, 0, len(fetches))
	for _, fetch := range fetches {
		fetched, err := p.exchange(ctx, fetch, nil)
		if err != nil {
			return nil, err
		}
		// Each file is read on its own first, so a fault names its own reply.
		if _, err := ParseBatchEntries(p.provider, statusBody, [][]byte{fetched.body}, p.replyOptions()); err != nil {
			return nil, err
		}
		texts = append(texts, fetched.body)
	}
	return ParseBatchEntries(p.provider, statusBody, texts, p.replyOptions())
}

// BatchJob is a live handle on one provider-side batch: its id is the
// ticket, and Refresh, Wait and Cancel update the snapshot in place.
type BatchJob struct {
	lm   *ProviderLM
	info *BatchJobInfo
}

func (j *BatchJob) String() string {
	return fmt.Sprintf("BatchJob(id=%q, status=%q)", j.info.ID, j.info.Status)
}

// Info is the snapshot from the last provider contact.
func (j *BatchJob) Info() *BatchJobInfo { return j.info }
func (j *BatchJob) ID() string          { return j.info.ID }
func (j *BatchJob) Status() string      { return string(j.info.Status) }

// Done reports a terminal status (completed, failed, cancelled, expired).
func (j *BatchJob) Done() bool { return PublicJobDone("batch", string(j.info.Status)).Value }

func (j *BatchJob) Refresh(ctx context.Context) error {
	info, err := j.lm.BatchStatus(ctx, j.info.ID)
	if err == nil {
		j.info = info
	}
	return err
}

// Wait polls until the job is terminal; a negative timeout waits
// indefinitely.
func (j *BatchJob) Wait(ctx context.Context, pollEvery, timeout time.Duration) error {
	deadline := time.Time{}
	if timeout >= 0 {
		deadline = time.Now().Add(timeout)
	}
	for !j.Done() {
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return jobWaitExpired("batch", j.info.ID, string(j.info.Status), timeout)
		}
		if err := sleepContext(ctx, pollEvery); err != nil {
			return err
		}
		if err := j.Refresh(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (j *BatchJob) Results(ctx context.Context) ([]*BatchEntry, error) {
	return j.lm.BatchResults(ctx, j.info.ID)
}

func (j *BatchJob) Cancel(ctx context.Context) error {
	info, err := j.lm.BatchCancel(ctx, j.info.ID)
	if err == nil {
		j.info = info
	}
	return err
}

// Batch submits and wraps the ticket in a handle.
func (p *ProviderLM) Batch(ctx context.Context, request BatchRequest) (*BatchJob, error) {
	info, err := p.BatchSubmit(ctx, request)
	if err != nil {
		return nil, err
	}
	return &BatchJob{p, info}, nil
}

// BatchJob re-attaches to a submitted batch (one status round trip).
func (p *ProviderLM) BatchJob(ctx context.Context, batchID string) (*BatchJob, error) {
	info, err := p.BatchStatus(ctx, batchID)
	if err != nil {
		return nil, err
	}
	return &BatchJob{p, info}, nil
}

// Batches lists this credential's batches as handles.
func (p *ProviderLM) Batches(ctx context.Context, limit int) ([]*BatchJob, error) {
	infos, err := p.BatchList(ctx, limit)
	if err != nil {
		return nil, err
	}
	jobs := make([]*BatchJob, len(infos))
	for i, info := range infos {
		jobs[i] = &BatchJob{p, info}
	}
	return jobs, nil
}

func (p *ProviderLM) videoRequests(action string, set func(*VideoRequestOptions)) ([]TransportRequest, error) {
	o := p.options
	options := VideoRequestOptions{BaseURL: o.BaseURL, HostSettings: o.HostSettings, HostProfile: o.HostProfile, Credential: o.Credential, Configured: o.Configured, Env: o.Env, Clock: o.Clock}
	set(&options)
	return BuildVideoRequests(p.provider, action, options)
}

func (p *ProviderLM) videoStatus(ctx context.Context, videoID string) (*VideoJobInfo, *resourceReply, error) {
	wires, err := p.videoRequests("status", func(o *VideoRequestOptions) { o.VideoID = videoID })
	if err != nil {
		return nil, nil, err
	}
	reply, err := p.exchange(ctx, wires[0], nil)
	if err != nil {
		return nil, nil, err
	}
	job, err := ParseVideoJobResponse(p.provider, &videoID, reply.status, reply.headers, reply.body, p.replyOptions())
	return job, reply, err
}

// VideoSubmit submits a video job and returns the ticket snapshot.
func (p *ProviderLM) VideoSubmit(ctx context.Context, request VideoGenerationRequest) (*VideoJobInfo, error) {
	wires, err := p.videoRequests("submit", func(o *VideoRequestOptions) { o.Request = &request })
	if err != nil {
		return nil, err
	}
	reply, err := p.exchange(ctx, wires[0], nil)
	if err != nil {
		return nil, err
	}
	return ParseVideoJobResponse(p.provider, nil, reply.status, reply.headers, reply.body, p.replyOptions())
}

// VideoStatus is a video job's current snapshot.
func (p *ProviderLM) VideoStatus(ctx context.Context, videoID string) (*VideoJobInfo, error) {
	job, _, err := p.videoStatus(ctx, videoID)
	return job, err
}

// VideoResult is the finished video in the provider's own delivery mode
// (a URL, or bytes from a content endpoint); a running job is a ValueError.
func (p *ProviderLM) VideoResult(ctx context.Context, videoID string) (*VideoPart, error) {
	job, reply, err := p.videoStatus(ctx, videoID)
	if err != nil {
		return nil, err
	}
	if err := jobRequireDone("video", videoID, string(job.Status)); err != nil {
		return nil, err
	}
	statusBody, err := p.replyObject(reply)
	if err != nil {
		return nil, err
	}
	fetches, err := p.videoRequests("result_fetch", func(o *VideoRequestOptions) { o.StatusBody = statusBody })
	if err != nil {
		return nil, err
	}
	if len(fetches) == 0 {
		return ParseVideoPart(p.provider, statusBody, nil, nil)
	}
	fetched, err := p.exchange(ctx, fetches[0], nil)
	if err != nil {
		return nil, err
	}
	return ParseVideoPart(p.provider, statusBody, fetched.body, fetched.headers)
}

// VideoList is one page of this credential's video jobs where the wire
// lists them (Gemini: per model).
func (p *ProviderLM) VideoList(ctx context.Context, limit int, model string) ([]*VideoJobInfo, error) {
	wires, err := p.videoRequests("list", func(o *VideoRequestOptions) { o.Limit, o.Model = limit, model })
	if err != nil {
		return nil, err
	}
	reply, err := p.exchange(ctx, wires[0], nil)
	if err != nil {
		return nil, err
	}
	return ParseVideoListResponse(p.provider, reply.status, reply.headers, reply.body, p.replyOptions())
}

// VideoJob is a handle on one video job; Refresh and Wait update its
// snapshot in place, Result never waits.
type VideoJob struct {
	lm   *ProviderLM
	info *VideoJobInfo
}

func (j *VideoJob) String() string {
	return fmt.Sprintf("VideoJob(id=%q, status=%q)", j.info.ID, j.info.Status)
}

func (j *VideoJob) Info() *VideoJobInfo { return j.info }
func (j *VideoJob) ID() string          { return j.info.ID }
func (j *VideoJob) Status() string      { return string(j.info.Status) }

// Done reports a terminal status (completed, failed, cancelled).
func (j *VideoJob) Done() bool { return PublicJobDone("video", string(j.info.Status)).Value }

func (j *VideoJob) Refresh(ctx context.Context) error {
	info, err := j.lm.VideoStatus(ctx, j.info.ID)
	if err == nil {
		j.info = info
	}
	return err
}

// Wait polls until a terminal status (failure included); a negative timeout
// waits indefinitely. Expiry is a VideoWaitTimeout; the job is not cancelled.
func (j *VideoJob) Wait(ctx context.Context, pollEvery, timeout time.Duration) error {
	if check := PublicJobWaitArguments("video", pollEvery.Milliseconds(), timeout >= 0, timeout.Milliseconds()); check.Failure != nil {
		return coreNativeFailure(check.Failure)
	}
	deadline := time.Time{}
	if timeout >= 0 {
		deadline = time.Now().Add(timeout)
	}
	for !j.Done() {
		wait := pollEvery
		if !deadline.IsZero() {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return jobWaitExpired("video", j.info.ID, string(j.info.Status), timeout)
			}
			if remaining < wait {
				wait = remaining
			}
		}
		if err := sleepContext(ctx, wait); err != nil {
			return err
		}
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return jobWaitExpired("video", j.info.ID, string(j.info.Status), timeout)
		}
		if err := j.Refresh(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (j *VideoJob) Result(ctx context.Context) (*VideoPart, error) {
	return j.lm.VideoResult(ctx, j.info.ID)
}

// VideoGenerate submits and wraps the ticket in a handle.
func (p *ProviderLM) VideoGenerate(ctx context.Context, request VideoGenerationRequest) (*VideoJob, error) {
	info, err := p.VideoSubmit(ctx, request)
	if err != nil {
		return nil, err
	}
	return &VideoJob{p, info}, nil
}

// VideoJob re-attaches to an existing job by id alone.
func (p *ProviderLM) VideoJob(ctx context.Context, videoID string) (*VideoJob, error) {
	info, err := p.VideoStatus(ctx, videoID)
	if err != nil {
		return nil, err
	}
	return &VideoJob{p, info}, nil
}

// VideoJobs lists this credential's video jobs as handles.
func (p *ProviderLM) VideoJobs(ctx context.Context, limit int, model string) ([]*VideoJob, error) {
	infos, err := p.VideoList(ctx, limit, model)
	if err != nil {
		return nil, err
	}
	jobs := make([]*VideoJob, len(infos))
	for i, info := range infos {
		jobs[i] = &VideoJob{p, info}
	}
	return jobs, nil
}

// ─── plan(), cache() and the OpenAI-shaped door ─────────────────────────

// Plan is the MAP-13 pre-flight: what this request would adapt on this
// provider, with no network and no credential. It refuses what the call
// would refuse and returns the full record under every policy.
func (p *ProviderLM) Plan(request Request) ([]*Adaptation, error) {
	o := p.options
	switch p.dialect {
	case "chat":
		return PlanOpenAIChatRequest(p.provider, request, OpenAIChatRequestOptions{Compat: o.Compat, BaseModels: o.BaseModels, Adaptations: o.Adaptations})
	case "anthropic":
		return PlanAnthropicRequest(p.provider, request, AnthropicRequestOptions{Compat: o.Compat, Adaptations: o.Adaptations})
	case "gemini":
		return PlanGeminiRequest(p.provider, request, GeminiRequestOptions{Adaptations: o.Adaptations})
	case "responses":
		return PlanResponsesRequest(p.provider, request, ResponsesRequestOptions{Compat: o.Compat, AccountID: o.AccountID, Adaptations: o.Adaptations, BaseURL: o.BaseURL})
	}
	// TypeSafe has no separate planner: its build under a placeholder key
	// (the bytes are discarded) carries the record.
	built, err := BuildTypeSafeRequest(p.provider, request, TypeSafeRequestOptions{Adaptations: o.Adaptations, BaseURL: o.BaseURL, HostSettings: o.HostSettings, Credential: planningKey, Env: map[string]string{}, Clock: o.Clock})
	if err != nil {
		return nil, err
	}
	return built.Adaptations, nil
}

// planningKey is the placeholder credential a planning build carries.
const planningKey = "lm15-planning"

// Cache makes a prompt beginning reusable with the best tier the provider
// has (MAP-6): where the door stores caches it creates the object (one
// network call, billed while it lives) and returns it inside the
// CachedPrefix; otherwise the CachedPrefix only records the boundary.
func (p *ProviderLM) Cache(ctx context.Context, prefix Request, ttlSeconds *int64, label *string) (*CachedPrefix, error) {
	canonical, err := normalizeNative(prefix, lm_construct_request)
	if err != nil {
		return nil, err
	}
	var ttl any
	if ttlSeconds != nil {
		ttl = *ttlSeconds
	}
	door := PublicCacheDoor(p.provider, canonical, ttl, tables)
	if door.Failure != nil {
		return nil, coreNativeFailure(door.Failure)
	}
	wire, err := json.Marshal(door.Value["prefix"])
	if err != nil {
		return nil, err
	}
	var routed Request
	if err := json.Unmarshal(wire, &routed); err != nil {
		return nil, err
	}
	retainCanonical(&routed, door.Value["prefix"])
	out := &CachedPrefix{Prefix: &routed}
	var tag *string
	var resource bool
	if raw, err := json.Marshal(door.Value["provider"]); err == nil {
		json.Unmarshal(raw, &tag)
	}
	if raw, err := json.Marshal(door.Value["resource"]); err == nil {
		json.Unmarshal(raw, &resource)
	}
	out.Provider = tag
	if resource {
		if out.Resource, err = p.CacheCreate(ctx, routed, ttlSeconds, label); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Plan is the router's MAP-13 pre-flight for request.Model's route. A route
// whose adapter is not built yet is planned on a throwaway adapter carrying a
// placeholder key: no stored login is read, no cloud chain walked.
func (r *Router) Plan(request Request) ([]*Adaptation, error) {
	resolution, err := r.Resolve(request.Model)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	adapter, built := r.adapters[resolution.Provider]
	r.mu.Unlock()
	if !built {
		o := r.options
		if adapter, err = NewProviderLM(resolution.Provider, ProviderLMOptions{Credential: planningKey, BaseModels: o.BaseModels, Adaptations: o.Adaptations, HostSettings: o.HostSettings, Env: map[string]string{}, Clock: o.Clock, declared: o.Managed != nil}); err != nil {
			return nil, err
		}
	}
	request.Model = resolution.Model
	return adapter.Plan(request)
}

// Cache is the router's MAP-6 door, routed by the prefix's model; the
// result keeps the route's provider.
func (r *Router) Cache(ctx context.Context, prefix Request, ttlSeconds *int64, label *string) (*CachedPrefix, error) {
	adapter, routed, err := r.route(ctx, prefix)
	if err != nil {
		return nil, err
	}
	resolution, _ := r.Resolve(prefix.Model)
	cached, err := adapter.Cache(ctx, routed, ttlSeconds, label)
	if err != nil {
		return nil, err
	}
	cached.Provider = &resolution.Provider
	return cached, nil
}

// ResolveOpenAIChat is Resolve for the OpenAI-shaped door: the model may be
// written for the OpenAI SDK, litellm (provider/model) or lm15, and a bare
// OpenAI name goes to Chat Completions (openai-chat). No network, no secret.
func (r *Router) ResolveOpenAIChat(model string) (Resolution, error) {
	resolution, _, err := r.resolveOpenAIChat(model)
	return resolution, err
}

// resolveOpenAIChat also returns the model string the route was read from.
func (r *Router) resolveOpenAIChat(model string) (Resolution, string, error) {
	_, rest, slashed := strings.Cut(model, "/")
	if !strings.Contains(model, ":") && slashed && rest != "" {
		resolution, err := ResolveOpenAIChatModel(model)
		if err != nil {
			return resolution, "", err
		}
		return resolution, resolution.Provider + ":" + resolution.Model, nil
	}
	resolution, err := r.Resolve(model)
	if err != nil {
		return resolution, "", err
	}
	if resolution.Source == "rule" && resolution.Provider == "openai" {
		requested := "openai-chat:" + resolution.Model
		resolution, err = r.Resolve(requested)
		return resolution, requested, err
	}
	return resolution, model, nil
}

// RequestFromOpenAIChat is the canonical Request behind
// CompleteFromOpenAIChat and the adapter it routes to: client keywords are
// refused by name, and the body is read with the destination door's own
// spellings when it speaks the Chat Completions wire, else with OpenAI's
// (MAP-12). messages and kwargs are JSON values (json.RawMessage keeps
// numbers exact).
func (r *Router) RequestFromOpenAIChat(model string, messages any, kwargs map[string]any) (Request, *ProviderLM, error) {
	resolution, requested, err := r.resolveOpenAIChat(model)
	if err != nil {
		return Request{}, nil, err
	}
	messageInput, err := nativeJSONInput(messages, map[nativeVisit]bool{})
	if err != nil {
		return Request{}, nil, err
	}
	keywords := map[string]any{}
	if kwargs != nil {
		input, err := nativeJSONInput(kwargs, map[nativeVisit]bool{})
		if err != nil {
			return Request{}, nil, err
		}
		keywords = input.(map[string]any)
	}
	if err := strictJSON([]any{model, messageInput, keywords}); err != nil {
		return Request{}, nil, err
	}
	body := PublicOpenaiChatCall(requested, messageInput, keywords, tables)
	if body.Failure != nil {
		return Request{}, nil, coreNativeFailure(body.Failure)
	}
	adapter, err := r.Adapter(resolution.Provider)
	if err != nil {
		return Request{}, nil, err
	}
	reader := "openai-chat"
	if adapter.Dialect() == "chat" {
		reader = resolution.Provider
	}
	request, err := IngestOpenAIChatRequest(reader, body.Value)
	if err != nil {
		return Request{}, nil, err
	}
	request.Model = resolution.Model
	return request, adapter, nil
}

// CompleteFromOpenAIChat answers chat.completions.create(model=, messages=,
// ...) or litellm.completion(...) with a canonical Response.
func (r *Router) CompleteFromOpenAIChat(ctx context.Context, model string, messages any, kwargs map[string]any) (*Response, error) {
	request, adapter, err := r.RequestFromOpenAIChat(model, messages, kwargs)
	if err != nil {
		return nil, err
	}
	return adapter.Complete(ctx, request)
}

// ResponseStreamFromOpenAIChat is complete_from_openai_chat(stream=True): a
// lazy ResponseStream over the call's events and its assembled Response.
func (r *Router) ResponseStreamFromOpenAIChat(ctx context.Context, model string, messages any, kwargs map[string]any) (*ResponseStream, error) {
	request, adapter, err := r.RequestFromOpenAIChat(model, messages, kwargs)
	if err != nil {
		return nil, err
	}
	stream, err := adapter.Stream(ctx, request)
	if err != nil {
		return nil, err
	}
	return NewResponseStream(stream, request)
}

// StreamFromOpenAIChat is CompleteFromOpenAIChat's streaming twin: typed
// lm15 stream events, not OpenAI-shaped chunks.
func (r *Router) StreamFromOpenAIChat(ctx context.Context, model string, messages any, kwargs map[string]any) (ProviderStream, error) {
	request, adapter, err := r.RequestFromOpenAIChat(model, messages, kwargs)
	if err != nil {
		return nil, err
	}
	return adapter.Stream(ctx, request)
}

// TerminalUI is the terminal adapter for managed logins and Connect
// (login/terminal.py, AUTH-16): notices go to Out (stderr by default),
// questions are asked with Ask and AskSecret, and a sign-in link is opened
// in a browser only when OpenBrowser is set, and only for https links
// (AUTH-18); otherwise it is printed for the person to open, which is what a
// machine reached over SSH needs. End of input cancels.
type TerminalUI struct {
	Out io.Writer
	// Ask writes the question and reads one line (default: stdout, stdin).
	Ask func(question string) (string, error)
	// AskSecret is Ask without echo (default: stty -echo on a terminal).
	AskSecret   func(question string) (string, error)
	OpenBrowser bool
	// Open opens an https link (default: the platform's opener).
	Open func(url string) error
	mu   sync.Mutex
	in   *bufio.Reader
}

func (t *TerminalUI) String() string { return "TerminalUI" }

func (t *TerminalUI) say(text string) {
	out := t.Out
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintln(out, text)
}

func (t *TerminalUI) readLine(question string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.in == nil {
		t.in = bufio.NewReader(os.Stdin)
	}
	fmt.Fprint(os.Stdout, question)
	line, err := t.in.ReadString('\n')
	if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (t *TerminalUI) ask(question string) (string, error) {
	if t.Ask != nil {
		return t.Ask(question)
	}
	return t.readLine(question)
}

func (t *TerminalUI) askSecret(question string) (string, error) {
	if t.AskSecret != nil {
		return t.AskSecret(question)
	}
	if info, err := os.Stdin.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
		quiet := exec.Command("stty", "-echo")
		quiet.Stdin = os.Stdin
		if quiet.Run() == nil {
			defer func() {
				restore := exec.Command("stty", "echo")
				restore.Stdin = os.Stdin
				restore.Run()
				fmt.Fprintln(os.Stdout)
			}()
		}
	}
	return t.readLine(question)
}

func (t *TerminalUI) open(url string) {
	if t.Open != nil {
		t.Open(url)
		return
	}
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", url)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		command = exec.Command("xdg-open", url)
	}
	if command.Start() == nil {
		go command.Wait()
	}
}

func terminalPlain(value map[string]any) (map[string]any, error) {
	input, err := nativeJSONInput(value, map[nativeVisit]bool{})
	if err != nil {
		return nil, err
	}
	plain, _ := input.(map[string]any)
	return plain, strictJSON([]any{plain})
}

func terminalText(raw any) string {
	data, _ := json.Marshal(raw)
	var out string
	json.Unmarshal(data, &out)
	return out
}

// Notify prints a notice; an https sign-in link is also opened when
// OpenBrowser is set.
func (t *TerminalUI) Notify(notice map[string]any) error {
	plain, err := terminalPlain(notice)
	if err != nil {
		return err
	}
	shown := PublicTerminalNotice(plain)
	if shown.Failure != nil {
		return coreNativeFailure(shown.Failure)
	}
	if text := terminalText(shown.Value["text"]); text != "" {
		t.say(text)
	}
	if link := terminalText(shown.Value["open"]); link != "" && t.OpenBrowser {
		t.open(link)
	}
	return nil
}

// Prompt asks one question; a select is answered by number or id and asked
// again until it is one of the choices. End of input cancels (ok false).
func (t *TerminalUI) Prompt(prompt map[string]any) (string, bool, error) {
	plain, err := terminalPlain(prompt)
	if err != nil {
		return "", false, err
	}
	shown := PublicTerminalPrompt(plain)
	if shown.Failure != nil {
		return "", false, coreNativeFailure(shown.Failure)
	}
	if text := terminalText(shown.Value["text"]); text != "" {
		t.say(text)
	}
	question := terminalText(shown.Value["question"])
	read := t.ask
	if secret, _ := json.Marshal(shown.Value["secret"]); string(secret) == "true" {
		read = t.askSecret
	}
	for {
		answer, err := read(question)
		if errors.Is(err, io.EOF) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		if plain["type"] != "select" {
			return answer, true, nil
		}
		choice := PublicTerminalChoice(plain, answer)
		if choice.Failure != nil {
			return "", false, coreNativeFailure(choice.Failure)
		}
		if choice.Value != "" {
			return choice.Value, true, nil
		}
		t.say(terminalText(shown.Value["retry"]))
	}
}

// Dismiss tells the person the browser finished while a prompt waited.
func (t *TerminalUI) Dismiss(map[string]any) {
	t.say(PublicTerminalDismiss().Value)
}

// ModelRegistry holds ModelInfo by (provider, id) in insertion order, with
// aliases (lm15 models.py). A router given one as its Registry routes by it
// as its catalog. Hydrated data is advisory metadata only: it never changes
// what a request builds. Safe for concurrent use.
type ModelRegistry struct {
	mu    sync.Mutex
	state RegistryState
}

func (r *ModelRegistry) String() string { return "ModelRegistry" }

// NewModelRegistry is an empty registry.
func NewModelRegistry() *ModelRegistry {
	return &ModelRegistry{state: PublicModelRegistryEmpty().Value}
}

// ModelRegistryFromModels adds each model in order (a later entry for the
// same provider and id replaces an earlier one).
func ModelRegistryFromModels(models []ModelInfo) (*ModelRegistry, error) {
	registry := NewModelRegistry()
	for _, model := range models {
		if err := registry.Add(model, true); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

// ModelRegistryFromDicts reads canonical ModelInfo objects (json.RawMessage
// or bytes keep numbers exact); a malformed one is refused.
func ModelRegistryFromDicts(dicts []json.RawMessage) (*ModelRegistry, error) {
	models := make([]ModelInfo, len(dicts))
	for i, raw := range dicts {
		if err := json.Unmarshal(raw, &models[i]); err != nil {
			return nil, err
		}
	}
	return ModelRegistryFromModels(models)
}

func registryModel(value any) (*ModelInfo, bool) {
	data, err := json.Marshal(value)
	if err != nil || string(data) == "null" {
		return nil, false
	}
	var info ModelInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, false
	}
	return &info, true
}

// Add registers model; with replace false an existing (provider, id) is a
// ValueError. Re-adding keeps the model's place.
func (r *ModelRegistry) Add(model ModelInfo, replace bool) error {
	canonical, err := normalizeNative(model, lm_construct_model_info)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	next := PublicModelRegistryAdd(r.state, canonical, replace)
	if next.Failure != nil {
		return coreNativeFailure(next.Failure)
	}
	r.state = next.Value
	return nil
}

// Get is the model registered under provider by id or alias.
func (r *ModelRegistry) Get(provider, model string) (*ModelInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return registryModel(PublicModelRegistryGet(r.state, provider, model).Value)
}

// Resolve is Get when provider is non-empty; otherwise the one model whose
// id or listed alias is model (none when no model or several match).
func (r *ModelRegistry) Resolve(model, provider string) (*ModelInfo, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return registryModel(PublicModelRegistryResolve(r.state, model, provider).Value)
}

// List is every model in insertion order, or one provider's ("" = all).
func (r *ModelRegistry) List(provider string) []ModelInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []ModelInfo{}
	for _, value := range PublicModelRegistryList(r.state, provider).Value {
		if info, ok := registryModel(value); ok {
			out = append(out, *info)
		}
	}
	return out
}

// Providers are the registered providers, sorted.
func (r *ModelRegistry) Providers() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return PublicModelRegistryProviders(r.state).Value
}

// ─── Test doubles (lm15.testing) ─────────────────────────────────────────

// FakeLM is a canonical-level provider double for testing code built on
// this package: scripted with *Response or Response values, plain strings
// (a text response) or errors (returned in order), it answers Complete and
// Stream (the scripted response replayed as ResponseToEvents) and records
// every request. It has ProviderLM's Complete/Stream/Close method set and
// performs no I/O.
type FakeLM struct {
	mu       sync.Mutex
	provider string
	script   []any
	requests []Request
}

// NewFakeLM scripts a FakeLM; provider "" is "fake".
func NewFakeLM(responses []any, provider string) *FakeLM {
	if provider == "" {
		provider = "fake"
	}
	return &FakeLM{provider: provider, script: append([]any(nil), responses...)}
}

func (f *FakeLM) String() string   { return "FakeLM(" + f.provider + ")" }
func (f *FakeLM) Provider() string { return f.provider }

// Requests are the requests served so far, in order.
func (f *FakeLM) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request(nil), f.requests...)
}

func fakeExhausted(double string, served int) error {
	result := PublicFakeExhausted(double, int64(served))
	return &ValidationError{Type: result.Failure.Type, Message: result.Failure.Message}
}

func (f *FakeLM) next(request Request) (*Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, request)
	if len(f.script) == 0 {
		return nil, fakeExhausted("FakeLM", len(f.requests)-1)
	}
	item := f.script[0]
	f.script = f.script[1:]
	switch value := item.(type) {
	case error:
		return nil, value
	case *Response:
		copied := *value
		return &copied, nil
	case Response:
		return &value, nil
	case string:
		shorthand := PublicFakeTextResponse(value)
		if shorthand.Failure != nil {
			return nil, coreNativeFailure(shorthand.Failure)
		}
		data, err := json.Marshal(shorthand.Value)
		if err != nil {
			return nil, err
		}
		var response Response
		if err := json.Unmarshal(data, &response); err != nil {
			return nil, err
		}
		return &response, nil
	}
	return nil, &ValidationError{Type: "TypeError", Message: fmt.Sprintf("FakeLM cannot replay a scripted %T", item)}
}

// Complete returns the next scripted response (or error).
func (f *FakeLM) Complete(_ context.Context, request Request) (*Response, error) {
	return f.next(request)
}

// Stream replays the next scripted response as the events a real adapter
// would emit for it.
func (f *FakeLM) Stream(_ context.Context, request Request) (ProviderStream, error) {
	response, err := f.next(request)
	if err != nil {
		return nil, err
	}
	events, err := ResponseToEvents(*response)
	if err != nil {
		return nil, err
	}
	return &fakeEventStream{events: events}, nil
}

// Close is symmetric with real adapters.
func (f *FakeLM) Close() error { return nil }

type fakeEventStream struct {
	mu     sync.Mutex
	events []StreamEvent
}

func (s *fakeEventStream) Recv(ctx context.Context) (StreamEvent, error) {
	if err := ctx.Err(); err != nil {
		return StreamEvent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) == 0 {
		return StreamEvent{}, io.EOF
	}
	event := s.events[0]
	s.events = s.events[1:]
	return event, nil
}

func (s *fakeEventStream) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = nil
	return nil
}

func (s *fakeEventStream) CleanupErrors() []error { return nil }

// FakeReply is a scripted wire reply a FakeTransport serves: Body is the
// exact bytes the adapter reads; Chunks, when set, are what a streaming read
// gets instead. Headers default to content-type: application/json.
type FakeReply struct {
	Status  int64
	Body    []byte
	Headers []HeaderField
	Chunks  [][]byte
}

// FakeTransport is a wire-level double: give it as any adapter's or
// router's Transport and the real request builders and readers run against
// scripted replies (FakeReply values, or errors returned at request time),
// served in order; every TransportRequest is recorded.
type FakeTransport struct {
	mu       sync.Mutex
	replies  []any
	requests []TransportRequest
}

// NewFakeTransport scripts a FakeTransport.
func NewFakeTransport(replies ...any) *FakeTransport {
	return &FakeTransport{replies: append([]any(nil), replies...)}
}

func (t *FakeTransport) String() string { return "FakeTransport" }

// Requests are the requests sent so far, in order.
func (t *FakeTransport) Requests() []TransportRequest {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]TransportRequest(nil), t.requests...)
}

// Stream serves the next scripted reply.
func (t *FakeTransport) Stream(_ context.Context, request TransportRequest) (*HTTPResponse, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.requests = append(t.requests, request)
	if len(t.replies) == 0 {
		return nil, fakeExhausted("FakeTransport", len(t.requests)-1)
	}
	item := t.replies[0]
	t.replies = t.replies[1:]
	var reply FakeReply
	switch value := item.(type) {
	case error:
		return nil, value
	case FakeReply:
		reply = value
	case *FakeReply:
		reply = *value
	default:
		return nil, &ValidationError{Type: "TypeError", Message: fmt.Sprintf("FakeTransport cannot serve a scripted %T", item)}
	}
	headers := reply.Headers
	if headers == nil {
		headers = []HeaderField{{Name: "content-type", Value: "application/json"}}
	}
	body := reply.Body
	if reply.Chunks != nil {
		body = bytes.Join(reply.Chunks, nil)
	}
	return NewHTTPResponse(request.Method, reply.Status, headers, io.NopCloser(bytes.NewReader(body)), HTTPResponseOptions{})
}

// ProviderSupports is the EndpointSupport of a provider's door; an unknown
// provider is refused as the door lookup refuses it.
func ProviderSupports(provider string) (EndpointSupport, error) {
	var out EndpointSupport
	if err := strictJSON([]any{provider}); err != nil {
		return out, err
	}
	result := PublicProviderSupports(provider, tables)
	if result.Failure != nil {
		return out, coreNativeFailure(result.Failure)
	}
	return callNative[EndpointSupport](result.Value, lm_read_endpoint_support)
}

// Supports is what this provider's door carries (ProviderLM.supports).
func (p *ProviderLM) Supports() EndpointSupport {
	out, _ := ProviderSupports(p.provider)
	return out
}

// NewLocalManagedAuth is a scope over the person's own store (Auth.local):
// path, or $LM15_CREDENTIALS_PATH, else $XDG_CONFIG_HOME/lm15/credentials.json
// (~/.config when unset), locked under $LM15_LOCK_DIR, else
// $XDG_CACHE_HOME/lm15/locks (~/.cache) (AUTH-8).
func NewLocalManagedAuth(path string, options ManagedAuthOptions) (*ManagedAuth, error) {
	env := map[string]string{}
	for _, entry := range os.Environ() {
		if name, value, ok := strings.Cut(entry, "="); ok {
			env[name] = value
		}
	}
	if home, err := os.UserHomeDir(); err == nil && env["HOME"] == "" {
		env["HOME"] = home
	}
	if path == "" {
		paths, err := ResolveCredentialPaths("credentials", "", env)
		if err != nil {
			return nil, err
		}
		path = paths[0]
	}
	locks, err := ResolveCredentialPaths("locks", "", env)
	if err != nil {
		return nil, err
	}
	return NewManagedAuth(path, locks[0], options)
}

// NewMemoryManagedAuth is a process-lifetime scope (Auth.memory): the same
// discovery, logins, renewal and request auth over a document that lives
// only in this value; nothing touches the filesystem.
func NewMemoryManagedAuth(options ManagedAuthOptions) (*ManagedAuth, error) {
	started := time.Now()
	a := &ManagedAuth{path: "memory", wall: options.Wall, monotonic: options.Monotonic, sleep: options.Sleep, random: options.Random,
		transport: options.Transport, memory: &managedMemory{}, logins: map[string]*managedCancel{}, externalPaths: options.ExternalPaths}
	if a.transport == nil {
		a.transport = DefaultManagedAuthTransport
	}
	if a.wall == nil {
		a.wall = time.Now
	}
	if a.monotonic == nil {
		a.monotonic = func() time.Duration { return time.Since(started) }
	}
	if a.sleep == nil {
		a.sleep = time.Sleep
		a.realSleep = true
	}
	if a.random == nil {
		a.random = rand.Reader
	}
	return a, nil
}

// ModelChoice is one model a saved connection can select (AUTH-23): where
// it came from ("provider": the account's list fetched now; "application": a
// registry the caller supplied) and, for a requested capability, whether it
// is "supported", "unsupported" or "unknown".
type ModelChoice struct {
	Provider     string            `json:"provider"`
	Model        string            `json:"model"`
	ConnectionID string            `json:"connection_id"`
	Source       string            `json:"source"`
	Label        *string           `json:"label"`
	FetchedAt    *string           `json:"fetched_at"`
	Capabilities map[string]string `json:"capabilities"`
}

// Routed is the provider:model string the choice routes as.
func (c ModelChoice) Routed() string { return c.Provider + ":" + c.Model }

// ModelChoiceOptions: Refresh fetches the account's own list with the saved
// credential (renewing if due; no inference); otherwise only Registry is
// read. Capability (reasoning, vision, structured-output) keeps supported
// models, and unknown ones too with IncludeUnknown. Router is the base of the
// listing router.
type ModelChoiceOptions struct {
	Refresh        bool
	Capability     string
	IncludeUnknown bool
	Registry       *ModelRegistry
	Router         RouterOptions
}

// ModelChoices are the models the saved connection on provider can select.
func ModelChoices(ctx context.Context, auth *ManagedAuth, provider string, options ModelChoiceOptions) ([]ModelChoice, error) {
	if check := PublicModelChoicesCheck(provider, options.Capability, map[string]any{}); check.Failure != nil {
		return nil, managedFailure(check.Failure)
	}
	status, err := auth.Status(provider)
	if err != nil {
		return nil, err
	}
	plainStatus, err := managedPlain(status)
	if err != nil {
		return nil, err
	}
	connection, _ := plainStatus.(map[string]any)["connection"].(map[string]any)
	var raw any
	if connection != nil {
		raw = connection
	}
	if check := PublicModelChoicesCheck(provider, "", raw); check.Failure != nil {
		return nil, managedFailure(check.Failure)
	}
	owner, _ := connection["provider"].(string)
	infos := []any{}
	source, fetched := "application", int64(-1)
	toPlain := func(models []ModelInfo) {
		for _, info := range models {
			data, _ := json.Marshal(info)
			infos = append(infos, json.RawMessage(data))
		}
	}
	switch {
	case options.Refresh:
		base := options.Router
		base.Managed = auth
		router := NewRouter(base)
		listed, err := router.ListModels(ctx, owner)
		router.Close()
		if err != nil {
			return nil, err
		}
		for _, info := range listed {
			data, _ := json.Marshal(info)
			infos = append(infos, json.RawMessage(data))
		}
		source, fetched = "provider", auth.wall().Unix()
	case options.Registry != nil:
		toPlain(options.Registry.List(owner))
	}
	plainConnection, err := managedPlain(connection)
	if err != nil {
		return nil, err
	}
	result := PublicModelChoices(plainConnection.(map[string]any), infos, source, fetched, options.Capability, options.IncludeUnknown)
	if result.Failure != nil {
		return nil, coreNativeFailure(result.Failure)
	}
	out := make([]ModelChoice, 0, len(result.Value))
	for _, value := range result.Value {
		data, _ := json.Marshal(value)
		var choice ModelChoice
		if err := json.Unmarshal(data, &choice); err != nil {
			return nil, err
		}
		out = append(out, choice)
	}
	return out, nil
}

// waitExpiredError is a wait that passed its deadline: a ValidationError
// carrying the reference's text that is also context.DeadlineExceeded.
type waitExpiredError struct{ ValidationError }

func (e *waitExpiredError) Error() string { return e.ValidationError.Error() }

func (e *waitExpiredError) Is(target error) bool { return target == context.DeadlineExceeded }

func (e *waitExpiredError) As(target any) bool {
	if out, ok := target.(**ValidationError); ok {
		*out = &e.ValidationError
		return true
	}
	return false
}

// OpenAIChatModelString is the lm15 model string for one written for the
// OpenAI SDK or litellm: provider:model unchanged, litellm's provider/model
// through its prefix table (an unknown prefix is refused by name), a bare
// name unchanged.
func OpenAIChatModelString(model string) (string, error) {
	if err := strictJSON([]any{model}); err != nil {
		return "", err
	}
	result := PublicOpenaiChatModelString(model, tables, routingTables)
	if result.Failure != nil {
		return "", coreNativeFailure(result.Failure)
	}
	return result.Value, nil
}

// mediaPathError is how the reference reports a path-addressed media file it
// cannot read: Python's OSError subclass and message, e.g.
// FileNotFoundError "[Errno 2] No such file or directory: 'a.png'".
func mediaPathError(path string, err error) error {
	quoted := "'" + strings.ReplaceAll(path, "'", "\\'") + "'"
	if strings.Contains(path, "'") && !strings.Contains(path, "\"") {
		quoted = "\"" + path + "\""
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &ValidationError{Type: "FileNotFoundError", Message: "[Errno 2] No such file or directory: " + quoted}
	case errors.Is(err, fs.ErrPermission):
		return &ValidationError{Type: "PermissionError", Message: "[Errno 13] Permission denied: " + quoted}
	case errors.Is(err, syscall.EISDIR):
		return &ValidationError{Type: "IsADirectoryError", Message: "[Errno 21] Is a directory: " + quoted}
	}
	return err
}

func (v EndpointSupport) SupportsEndpoint(name string) (bool, error) {
	return callNativeResult(v, func(raw any) lmResult[bool] { return PublicEndpointSupports(raw, name) })
}

// AccessPolicyForProvider returns owned data, never a mutable view of driver tables.
func AccessPolicyForProvider(provider string) (AccessPolicy, error) {
	var out AccessPolicy
	if err := strictJSON(provider); err != nil {
		return out, err
	}
	checked := PublicAccessPolicyFor(provider, tables)
	if checked.Failure != nil {
		return out, coreNativeFailure(checked.Failure)
	}
	return callNative[AccessPolicy](checked.Value, lm_read_access_policy)
}
func (p *ProviderLM) AccessPolicy() (AccessPolicy, error) { return AccessPolicyForProvider(p.provider) }
func (v AccessPolicy) AuthHeader() (string, error) {
	return callNativeResult(v, PublicAccessPolicyAuthHeader)
}
func (v AccessPolicy) CloudChain() (bool, error) { return callNativeResult(v, PublicAccessPolicyCloud) }
func (v AccessPolicy) WithHeaders(headers []HeaderField) (AccessPolicy, error) {
	pairs := make([]any, len(headers))
	for i, h := range headers {
		pairs[i] = []any{h.Name, h.Value}
	}
	checked, err := callNativeResult(v, func(raw any) lmResult[map[string]any] { return PublicAccessPolicyWithHeaders(raw, pairs) })
	if err != nil {
		return AccessPolicy{}, err
	}
	return callNative[AccessPolicy](checked, lm_read_access_policy)
}
func (v HostSpec) projection() (AccessHostProjection, error) {
	return callNativeResult(v, PublicAccessHostProjection)
}
func (v HostSpec) SettingNames() ([]string, error) {
	result, err := v.projection()
	return result.SettingNames, err
}
func (v HostSpec) RootTemplate() (string, error) {
	result, err := v.projection()
	return result.RootTemplate, err
}
func (v HostSpec) PathTemplate() (string, error) {
	result, err := v.projection()
	return result.PathTemplate, err
}
func (v HostSpec) URLOnlySettings() ([]string, error) {
	result, err := v.projection()
	return result.UrlOnlySettings, err
}
