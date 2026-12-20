// Generated native records. Validation is compiled from shared schema/Core.
package lm

import "encoding/json"
import "time"

type ErrorKind string

const (
	LM15Error               ErrorKind = "LM15Error"
	ConfigurationError      ErrorKind = "ConfigurationError"
	UnknownModelError       ErrorKind = "UnknownModelError"
	AmbiguousModelError     ErrorKind = "AmbiguousModelError"
	NotConfiguredError      ErrorKind = "NotConfiguredError"
	CapabilityError         ErrorKind = "CapabilityError"
	UnsupportedFeatureError ErrorKind = "UnsupportedFeatureError"
	AuthOperationError      ErrorKind = "AuthOperationError"
	TransportError          ErrorKind = "TransportError"
	LockTimeoutError        ErrorKind = "LockTimeoutError"
	StreamAssemblyError     ErrorKind = "StreamAssemblyError"
	CollectionLimitError    ErrorKind = "CollectionLimitError"
	ProviderError           ErrorKind = "ProviderError"
	AuthError               ErrorKind = "AuthError"
	BillingError            ErrorKind = "BillingError"
	RateLimitError          ErrorKind = "RateLimitError"
	InvalidRequestError     ErrorKind = "InvalidRequestError"
	ContextLengthError      ErrorKind = "ContextLengthError"
	UnsupportedModelError   ErrorKind = "UnsupportedModelError"
	TimeoutError            ErrorKind = "TimeoutError"
	ServerError             ErrorKind = "ServerError"
	RequestTimeoutError     ErrorKind = TimeoutError
)

func (kind ErrorKind) DefaultCode() string {
	info := SchemaErrorInfoLmApi(string(kind))
	if info.Failure != nil {
		return ""
	}
	return info.Value["code"].(string)
}
func (kind ErrorKind) Retryable() bool {
	info := SchemaErrorInfoLmApi(string(kind))
	if info.Failure != nil {
		return false
	}
	return info.Value["retryable"].(bool)
}
func (kind ErrorKind) IsA(parent ErrorKind) bool {
	return SchemaErrorIsALmApi(string(kind), string(parent))
}

// EndpointSupport is a native record. Constructors, Validate, and JSON boundaries validate it.
type EndpointSupport struct {
	Complete     *bool    `json:"complete"`
	Stream       *bool    `json:"stream"`
	Live         *bool    `json:"live"`
	Files        *bool    `json:"files"`
	Batches      *bool    `json:"batches"`
	Images       *bool    `json:"images"`
	Speech       *bool    `json:"speech"`
	Video        *bool    `json:"video"`
	ResponsesAPI *bool    `json:"responses_api"`
	Models       *bool    `json:"models"`
	Caches       *bool    `json:"caches"`
	Extra        []string `json:"extra"`
}

func (v EndpointSupport) nativeUnions() []string { return []string{} }
func (v EndpointSupport) nativeInput() any {
	input := map[string]any{}
	if v.Complete != nil {
		input["complete"] = v.Complete
	}
	if v.Stream != nil {
		input["stream"] = v.Stream
	}
	if v.Live != nil {
		input["live"] = v.Live
	}
	if v.Files != nil {
		input["files"] = v.Files
	}
	if v.Batches != nil {
		input["batches"] = v.Batches
	}
	if v.Images != nil {
		input["images"] = v.Images
	}
	if v.Speech != nil {
		input["speech"] = v.Speech
	}
	if v.Video != nil {
		input["video"] = v.Video
	}
	if v.ResponsesAPI != nil {
		input["responses_api"] = v.ResponsesAPI
	}
	if v.Models != nil {
		input["models"] = v.Models
	}
	if v.Caches != nil {
		input["caches"] = v.Caches
	}
	if v.Extra != nil {
		input["extra"] = v.Extra
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v EndpointSupport) Validate() error {
	_, err := normalizeNative(v, lm_construct_endpoint_support)
	return err
}
func (v EndpointSupport) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_endpoint_support)
}
func (v *EndpointSupport) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_endpoint_support)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain EndpointSupport
	var out plain
	if _, present := canonical["complete"]; !present {
		if err := json.Unmarshal([]byte("true"), &out.Complete); err != nil {
			return err
		}
	}
	if _, present := canonical["stream"]; !present {
		if err := json.Unmarshal([]byte("true"), &out.Stream); err != nil {
			return err
		}
	}
	if _, present := canonical["live"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.Live); err != nil {
			return err
		}
	}
	if _, present := canonical["files"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.Files); err != nil {
			return err
		}
	}
	if _, present := canonical["batches"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.Batches); err != nil {
			return err
		}
	}
	if _, present := canonical["images"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.Images); err != nil {
			return err
		}
	}
	if _, present := canonical["speech"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.Speech); err != nil {
			return err
		}
	}
	if _, present := canonical["video"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.Video); err != nil {
			return err
		}
	}
	if _, present := canonical["responses_api"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.ResponsesAPI); err != nil {
			return err
		}
	}
	if _, present := canonical["models"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.Models); err != nil {
			return err
		}
	}
	if _, present := canonical["caches"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.Caches); err != nil {
			return err
		}
	}
	if _, present := canonical["extra"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Extra); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = EndpointSupport(out)
	retainCanonical(v, canonical)
	return nil
}
func NewEndpointSupport(value EndpointSupport) (EndpointSupport, error) {
	return callNative[EndpointSupport](value, lm_construct_endpoint_support)
}

// HostSetting is a native record. Constructors, Validate, and JSON boundaries validate it.
type HostSetting struct {
	Name    string   `json:"name"`
	Env     []string `json:"env"`
	Default *string  `json:"default"`
}

func (v HostSetting) nativeUnions() []string { return []string{} }
func (v HostSetting) nativeInput() any {
	input := map[string]any{}
	input["name"] = v.Name
	if v.Env != nil {
		input["env"] = v.Env
	}
	if v.Default != nil {
		input["default"] = v.Default
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v HostSetting) Validate() error {
	_, err := normalizeNative(v, lm_construct_host_setting)
	return err
}
func (v HostSetting) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_host_setting)
}
func (v *HostSetting) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_host_setting)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain HostSetting
	var out plain
	if _, present := canonical["env"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Env); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = HostSetting(out)
	retainCanonical(v, canonical)
	return nil
}
func NewHostSetting(value HostSetting) (HostSetting, error) {
	return callNative[HostSetting](value, lm_construct_host_setting)
}

type HostSpecModelIn string

const (
	HostSpecModelInBody HostSpecModelIn = "body"
	HostSpecModelInPath HostSpecModelIn = "path"
)

type HostSpecStreamFraming string

const (
	HostSpecStreamFramingSse            HostSpecStreamFraming = "sse"
	HostSpecStreamFramingAwsEventStream HostSpecStreamFraming = "aws-event-stream"
)

// HostSpec is a native record. Constructors, Validate, and JSON boundaries validate it.
type HostSpec struct {
	BaseURL            string                 `json:"base_url"`
	Settings           []*HostSetting         `json:"settings"`
	Paths              json.RawMessage        `json:"paths"`
	ModelIn            *HostSpecModelIn       `json:"model_in"`
	AnthropicVersionIn *string                `json:"anthropic_version_in"`
	StreamFraming      *HostSpecStreamFraming `json:"stream_framing"`
	RequiredHeaders    [][]string             `json:"required_headers"`
	SigV4Service       *string                `json:"sigv4_service"`
	EndpointEnv        []string               `json:"endpoint_env"`
}

func (v HostSpec) nativeUnions() []string { return []string{} }
func (v HostSpec) nativeInput() any {
	input := map[string]any{}
	input["base_url"] = v.BaseURL
	if v.Settings != nil {
		input["settings"] = v.Settings
	}
	if v.Paths != nil {
		input["paths"] = v.Paths
	}
	if v.ModelIn != nil {
		input["model_in"] = v.ModelIn
	}
	if v.AnthropicVersionIn != nil {
		input["anthropic_version_in"] = v.AnthropicVersionIn
	}
	if v.StreamFraming != nil {
		input["stream_framing"] = v.StreamFraming
	}
	if v.RequiredHeaders != nil {
		input["required_headers"] = v.RequiredHeaders
	}
	if v.SigV4Service != nil {
		input["sigv4_service"] = v.SigV4Service
	}
	if v.EndpointEnv != nil {
		input["endpoint_env"] = v.EndpointEnv
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v HostSpec) Validate() error              { _, err := normalizeNative(v, lm_construct_host_spec); return err }
func (v HostSpec) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_host_spec) }
func (v *HostSpec) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_host_spec)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain HostSpec
	var out plain
	if _, present := canonical["settings"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Settings); err != nil {
			return err
		}
	}
	if _, present := canonical["paths"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Paths); err != nil {
			return err
		}
	}
	if _, present := canonical["model_in"]; !present {
		if err := json.Unmarshal([]byte("\"body\""), &out.ModelIn); err != nil {
			return err
		}
	}
	if _, present := canonical["anthropic_version_in"]; !present {
		if err := json.Unmarshal([]byte("\"header\""), &out.AnthropicVersionIn); err != nil {
			return err
		}
	}
	if _, present := canonical["stream_framing"]; !present {
		if err := json.Unmarshal([]byte("\"sse\""), &out.StreamFraming); err != nil {
			return err
		}
	}
	if _, present := canonical["required_headers"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.RequiredHeaders); err != nil {
			return err
		}
	}
	if _, present := canonical["endpoint_env"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.EndpointEnv); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = HostSpec(out)
	retainCanonical(v, canonical)
	return nil
}
func NewHostSpec(value HostSpec) (HostSpec, error) {
	return callNative[HostSpec](value, lm_construct_host_spec)
}

type AccessPolicyCredentialPolicy string

const (
	AccessPolicyCredentialPolicyKey                 AccessPolicyCredentialPolicy = "key"
	AccessPolicyCredentialPolicyOauth               AccessPolicyCredentialPolicy = "oauth"
	AccessPolicyCredentialPolicyOauthUnlessExplicit AccessPolicyCredentialPolicy = "oauth-unless-explicit"
	AccessPolicyCredentialPolicyConnection          AccessPolicyCredentialPolicy = "connection"
	AccessPolicyCredentialPolicyAwsChain            AccessPolicyCredentialPolicy = "aws-chain"
	AccessPolicyCredentialPolicyAzureChain          AccessPolicyCredentialPolicy = "azure-chain"
	AccessPolicyCredentialPolicyGcpChain            AccessPolicyCredentialPolicy = "gcp-chain"
)

// AccessPolicy is a native record. Constructors, Validate, and JSON boundaries validate it.
type AccessPolicy struct {
	Provider           string                        `json:"provider"`
	Supports           *EndpointSupport              `json:"supports"`
	AuthModes          []string                      `json:"auth_modes"`
	EnterpriseVariants []string                      `json:"enterprise_variants"`
	EnvKeys            []string                      `json:"env_keys"`
	CredentialPolicy   *AccessPolicyCredentialPolicy `json:"credential_policy"`
	AuthScheme         []string                      `json:"auth_scheme"`
	LegacyAuthHeader   *string                       `json:"auth_header"`
	Headers            [][]string                    `json:"headers"`
	Host               *HostSpec                     `json:"host"`
	LoginHint          *string                       `json:"login_hint"`
	Backend            *string                       `json:"backend"`
	BackendOptions     json.RawMessage               `json:"backend_options"`
	SystemPrefix       *string                       `json:"system_prefix"`
	BaseURL            *string                       `json:"base_url"`
	BackendSettings    []*HostSetting                `json:"backend_settings"`
}

func (v AccessPolicy) nativeUnions() []string { return []string{} }
func (v AccessPolicy) nativeInput() any {
	input := map[string]any{}
	input["provider"] = v.Provider
	if v.Supports != nil {
		input["supports"] = v.Supports
	}
	if v.AuthModes != nil {
		input["auth_modes"] = v.AuthModes
	}
	if v.EnterpriseVariants != nil {
		input["enterprise_variants"] = v.EnterpriseVariants
	}
	if v.EnvKeys != nil {
		input["env_keys"] = v.EnvKeys
	}
	if v.CredentialPolicy != nil {
		input["credential_policy"] = v.CredentialPolicy
	}
	if v.AuthScheme != nil {
		input["auth_scheme"] = v.AuthScheme
	}
	if v.LegacyAuthHeader != nil {
		input["auth_header"] = v.LegacyAuthHeader
	}
	if v.Headers != nil {
		input["headers"] = v.Headers
	}
	if v.Host != nil {
		input["host"] = v.Host
	}
	if v.LoginHint != nil {
		input["login_hint"] = v.LoginHint
	}
	if v.Backend != nil {
		input["backend"] = v.Backend
	}
	if v.BackendOptions != nil {
		input["backend_options"] = v.BackendOptions
	}
	if v.SystemPrefix != nil {
		input["system_prefix"] = v.SystemPrefix
	}
	if v.BaseURL != nil {
		input["base_url"] = v.BaseURL
	}
	if v.BackendSettings != nil {
		input["backend_settings"] = v.BackendSettings
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v AccessPolicy) Validate() error {
	_, err := normalizeNative(v, lm_construct_access_policy)
	return err
}
func (v AccessPolicy) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_access_policy)
}
func (v *AccessPolicy) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_access_policy)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain AccessPolicy
	var out plain
	if _, present := canonical["auth_modes"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.AuthModes); err != nil {
			return err
		}
	}
	if _, present := canonical["enterprise_variants"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.EnterpriseVariants); err != nil {
			return err
		}
	}
	if _, present := canonical["env_keys"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.EnvKeys); err != nil {
			return err
		}
	}
	if _, present := canonical["credential_policy"]; !present {
		if err := json.Unmarshal([]byte("\"key\""), &out.CredentialPolicy); err != nil {
			return err
		}
	}
	if _, present := canonical["auth_scheme"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.AuthScheme); err != nil {
			return err
		}
	}
	if _, present := canonical["headers"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Headers); err != nil {
			return err
		}
	}
	if _, present := canonical["backend"]; !present {
		if err := json.Unmarshal([]byte("\"api\""), &out.Backend); err != nil {
			return err
		}
	}
	if _, present := canonical["backend_options"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.BackendOptions); err != nil {
			return err
		}
	}
	if _, present := canonical["backend_settings"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.BackendSettings); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = AccessPolicy(out)
	retainCanonical(v, canonical)
	return nil
}
func NewAccessPolicy(value AccessPolicy) (AccessPolicy, error) {
	return callNative[AccessPolicy](value, lm_construct_access_policy)
}

// ContinuationState is a native record. Constructors, Validate, and JSON boundaries validate it.
type ContinuationState struct {
	Provider string          `json:"provider"`
	Kind     string          `json:"kind"`
	Data     json.RawMessage `json:"data"`
}

func (v ContinuationState) nativeUnions() []string { return []string{} }
func (v ContinuationState) nativeInput() any {
	input := map[string]any{}
	input["provider"] = v.Provider
	input["kind"] = v.Kind
	if v.Data != nil {
		input["data"] = v.Data
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ContinuationState) Validate() error {
	_, err := normalizeNative(v, lm_construct_continuation_state)
	return err
}
func (v ContinuationState) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_continuation_state)
}
func (v *ContinuationState) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_continuation_state)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ContinuationState
	var out plain
	if _, present := canonical["data"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Data); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ContinuationState(out)
	retainCanonical(v, canonical)
	return nil
}
func NewContinuationState(value ContinuationState) (ContinuationState, error) {
	return callNative[ContinuationState](value, lm_construct_continuation_state)
}

// FunctionTool is a native record. Constructors, Validate, and JSON boundaries validate it.
type FunctionTool struct {
	Name        string          `json:"name"`
	Description *string         `json:"description"`
	Parameters  json.RawMessage `json:"parameters"`
}

func (v FunctionTool) nativeUnions() []string { return []string{"tool"} }
func (v FunctionTool) nativeInput() any {
	input := map[string]any{}
	input["type"] = "function"
	input["name"] = v.Name
	if v.Description != nil {
		input["description"] = v.Description
	}
	if v.Parameters != nil {
		input["parameters"] = v.Parameters
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v FunctionTool) Validate() error {
	_, err := normalizeNative(v, lm_construct_function_tool)
	return err
}
func (v FunctionTool) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_function_tool)
}
func (v *FunctionTool) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_function_tool)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain FunctionTool
	var out plain
	if _, present := canonical["parameters"]; !present {
		if err := json.Unmarshal([]byte("{\"type\":\"object\",\"properties\":{}}"), &out.Parameters); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = FunctionTool(out)
	retainCanonical(v, canonical)
	return nil
}
func NewFunctionTool(value FunctionTool) (FunctionTool, error) {
	return callNative[FunctionTool](value, lm_construct_function_tool)
}
func (v FunctionTool) Kind() string { return "function" }
func (v FunctionTool) isTool()      {}

// BuiltinTool is a native record. Constructors, Validate, and JSON boundaries validate it.
type BuiltinTool struct {
	Name   string          `json:"name"`
	Config json.RawMessage `json:"config"`
}

func (v BuiltinTool) nativeUnions() []string { return []string{"tool"} }
func (v BuiltinTool) nativeInput() any {
	input := map[string]any{}
	input["type"] = "builtin"
	input["name"] = v.Name
	if v.Config != nil {
		input["config"] = v.Config
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v BuiltinTool) Validate() error {
	_, err := normalizeNative(v, lm_construct_builtin_tool)
	return err
}
func (v BuiltinTool) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_builtin_tool)
}
func (v *BuiltinTool) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_builtin_tool)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain BuiltinTool
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = BuiltinTool(out)
	retainCanonical(v, canonical)
	return nil
}
func NewBuiltinTool(value BuiltinTool) (BuiltinTool, error) {
	return callNative[BuiltinTool](value, lm_construct_builtin_tool)
}
func (v BuiltinTool) Kind() string { return "builtin" }
func (v BuiltinTool) isTool()      {}

type AudioFormatEncoding string

const (
	AudioFormatEncodingPcm16 AudioFormatEncoding = "pcm16"
	AudioFormatEncodingOpus  AudioFormatEncoding = "opus"
	AudioFormatEncodingMp3   AudioFormatEncoding = "mp3"
	AudioFormatEncodingAac   AudioFormatEncoding = "aac"
)

// AudioFormat is a native record. Constructors, Validate, and JSON boundaries validate it.
type AudioFormat struct {
	Encoding   AudioFormatEncoding `json:"encoding"`
	SampleRate json.Number         `json:"sample_rate"`
	Channels   *json.Number        `json:"channels"`
}

func (v AudioFormat) nativeUnions() []string { return []string{} }
func (v AudioFormat) nativeInput() any {
	input := map[string]any{}
	input["encoding"] = v.Encoding
	input["sample_rate"] = v.SampleRate
	if v.Channels != nil {
		input["channels"] = v.Channels
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v AudioFormat) Validate() error {
	_, err := normalizeNative(v, lm_construct_audio_format)
	return err
}
func (v AudioFormat) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_audio_format)
}
func (v *AudioFormat) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_audio_format)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain AudioFormat
	var out plain
	if _, present := canonical["channels"]; !present {
		if err := json.Unmarshal([]byte("1"), &out.Channels); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = AudioFormat(out)
	retainCanonical(v, canonical)
	return nil
}
func NewAudioFormat(value AudioFormat) (AudioFormat, error) {
	return callNative[AudioFormat](value, lm_construct_audio_format)
}

// Usage is a native record. Constructors, Validate, and JSON boundaries validate it.
type Usage struct {
	InputTokens       *json.Number `json:"input_tokens"`
	OutputTokens      *json.Number `json:"output_tokens"`
	TotalTokens       *json.Number `json:"total_tokens"`
	CacheReadTokens   *json.Number `json:"cache_read_tokens"`
	CacheWriteTokens  *json.Number `json:"cache_write_tokens"`
	ReasoningTokens   *json.Number `json:"reasoning_tokens"`
	InputAudioTokens  *json.Number `json:"input_audio_tokens"`
	OutputAudioTokens *json.Number `json:"output_audio_tokens"`
}

func (v Usage) nativeUnions() []string { return []string{} }
func (v Usage) nativeInput() any {
	input := map[string]any{}
	if v.InputTokens != nil {
		input["input_tokens"] = v.InputTokens
	}
	if v.OutputTokens != nil {
		input["output_tokens"] = v.OutputTokens
	}
	if v.TotalTokens != nil {
		input["total_tokens"] = v.TotalTokens
	}
	if v.CacheReadTokens != nil {
		input["cache_read_tokens"] = v.CacheReadTokens
	}
	if v.CacheWriteTokens != nil {
		input["cache_write_tokens"] = v.CacheWriteTokens
	}
	if v.ReasoningTokens != nil {
		input["reasoning_tokens"] = v.ReasoningTokens
	}
	if v.InputAudioTokens != nil {
		input["input_audio_tokens"] = v.InputAudioTokens
	}
	if v.OutputAudioTokens != nil {
		input["output_audio_tokens"] = v.OutputAudioTokens
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v Usage) Validate() error              { _, err := normalizeNative(v, lm_construct_usage); return err }
func (v Usage) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_usage) }
func (v *Usage) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_usage)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain Usage
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = Usage(out)
	retainCanonical(v, canonical)
	return nil
}
func NewUsage(value Usage) (Usage, error) { return callNative[Usage](value, lm_construct_usage) }

type CacheConfigMode string

const (
	CacheConfigModeAuto CacheConfigMode = "auto"
	CacheConfigModeOff  CacheConfigMode = "off"
)

type CacheConfigRetention string

const (
	CacheConfigRetentionShort CacheConfigRetention = "short"
	CacheConfigRetentionLong  CacheConfigRetention = "long"
)

type CacheConfigPrefix string

const (
	CacheConfigPrefixStable  CacheConfigPrefix = "stable"
	CacheConfigPrefixHistory CacheConfigPrefix = "history"
)

// CacheConfig is a native record. Constructors, Validate, and JSON boundaries validate it.
type CacheConfig struct {
	Mode             *CacheConfigMode      `json:"mode"`
	Retention        *CacheConfigRetention `json:"retention"`
	Key              *string               `json:"key"`
	PrefixUntilIndex *json.Number          `json:"prefix_until_index"`
	Prefix           *CacheConfigPrefix    `json:"prefix"`
	Resource         *string               `json:"resource"`
}

func (v CacheConfig) nativeUnions() []string { return []string{} }
func (v CacheConfig) nativeInput() any {
	input := map[string]any{}
	if v.Mode != nil {
		input["mode"] = v.Mode
	}
	if v.Retention != nil {
		input["retention"] = v.Retention
	}
	if v.Key != nil {
		input["key"] = v.Key
	}
	if v.PrefixUntilIndex != nil {
		input["prefix_until_index"] = v.PrefixUntilIndex
	}
	if v.Prefix != nil {
		input["prefix"] = v.Prefix
	}
	if v.Resource != nil {
		input["resource"] = v.Resource
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v CacheConfig) Validate() error {
	_, err := normalizeNative(v, lm_construct_cache_config)
	return err
}
func (v CacheConfig) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_cache_config)
}
func (v *CacheConfig) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_cache_config)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain CacheConfig
	var out plain
	if _, present := canonical["mode"]; !present {
		if err := json.Unmarshal([]byte("\"auto\""), &out.Mode); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = CacheConfig(out)
	retainCanonical(v, canonical)
	return nil
}
func NewCacheConfig(value CacheConfig) (CacheConfig, error) {
	return callNative[CacheConfig](value, lm_construct_cache_config)
}

// CacheInfo is a native record. Constructors, Validate, and JSON boundaries validate it.
type CacheInfo struct {
	ID           string          `json:"id"`
	Model        string          `json:"model"`
	Tokens       *json.Number    `json:"tokens"`
	CreatedAt    *string         `json:"created_at"`
	ExpiresAt    *string         `json:"expires_at"`
	Label        *string         `json:"label"`
	ProviderData json.RawMessage `json:"provider_data"`
}

func (v CacheInfo) nativeUnions() []string { return []string{} }
func (v CacheInfo) nativeInput() any {
	input := map[string]any{}
	input["id"] = v.ID
	input["model"] = v.Model
	if v.Tokens != nil {
		input["tokens"] = v.Tokens
	}
	if v.CreatedAt != nil {
		input["created_at"] = v.CreatedAt
	}
	if v.ExpiresAt != nil {
		input["expires_at"] = v.ExpiresAt
	}
	if v.Label != nil {
		input["label"] = v.Label
	}
	if v.ProviderData != nil {
		input["provider_data"] = v.ProviderData
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v CacheInfo) Validate() error {
	_, err := normalizeNative(v, lm_construct_cache_info)
	return err
}
func (v CacheInfo) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_cache_info) }
func (v *CacheInfo) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_cache_info)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain CacheInfo
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = CacheInfo(out)
	retainCanonical(v, canonical)
	return nil
}
func NewCacheInfo(value CacheInfo) (CacheInfo, error) {
	return callNative[CacheInfo](value, lm_construct_cache_info)
}

// CachePage is a native record. Constructors, Validate, and JSON boundaries validate it.
type CachePage struct {
	Items      []*CacheInfo `json:"items"`
	NextCursor *string      `json:"next_cursor"`
}

func (v CachePage) nativeUnions() []string { return []string{} }
func (v CachePage) nativeInput() any {
	input := map[string]any{}
	if v.Items != nil {
		input["items"] = v.Items
	}
	if v.NextCursor != nil {
		input["next_cursor"] = v.NextCursor
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v CachePage) Validate() error {
	_, err := normalizeNative(v, lm_construct_cache_page)
	return err
}
func (v CachePage) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_cache_page) }
func (v *CachePage) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_cache_page)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain CachePage
	var out plain
	if _, present := canonical["items"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Items); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = CachePage(out)
	retainCanonical(v, canonical)
	return nil
}
func NewCachePage(value CachePage) (CachePage, error) {
	return callNative[CachePage](value, lm_construct_cache_page)
}

type ToolChoiceMode string

const (
	ToolChoiceModeAuto     ToolChoiceMode = "auto"
	ToolChoiceModeRequired ToolChoiceMode = "required"
	ToolChoiceModeNone     ToolChoiceMode = "none"
)

// ToolChoice is a native record. Constructors, Validate, and JSON boundaries validate it.
type ToolChoice struct {
	Mode     *ToolChoiceMode `json:"mode"`
	Allowed  []string        `json:"allowed"`
	Parallel *bool           `json:"parallel"`
}

func (v ToolChoice) nativeUnions() []string { return []string{} }
func (v ToolChoice) nativeInput() any {
	input := map[string]any{}
	if v.Mode != nil {
		input["mode"] = v.Mode
	}
	if v.Allowed != nil {
		input["allowed"] = v.Allowed
	}
	if v.Parallel != nil {
		input["parallel"] = v.Parallel
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ToolChoice) Validate() error {
	_, err := normalizeNative(v, lm_construct_tool_choice)
	return err
}
func (v ToolChoice) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_tool_choice) }
func (v *ToolChoice) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_tool_choice)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ToolChoice
	var out plain
	if _, present := canonical["mode"]; !present {
		if err := json.Unmarshal([]byte("\"auto\""), &out.Mode); err != nil {
			return err
		}
	}
	if _, present := canonical["allowed"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Allowed); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ToolChoice(out)
	retainCanonical(v, canonical)
	return nil
}
func NewToolChoice(value ToolChoice) (ToolChoice, error) {
	return callNative[ToolChoice](value, lm_construct_tool_choice)
}

type ReasoningEffort string

const (
	ReasoningEffortOff     ReasoningEffort = "off"
	ReasoningEffortMinimal ReasoningEffort = "minimal"
	ReasoningEffortLow     ReasoningEffort = "low"
	ReasoningEffortMedium  ReasoningEffort = "medium"
	ReasoningEffortHigh    ReasoningEffort = "high"
	ReasoningEffortXhigh   ReasoningEffort = "xhigh"
	ReasoningEffortMax     ReasoningEffort = "max"
)

type ReasoningSummary string

const (
	ReasoningSummaryAuto     ReasoningSummary = "auto"
	ReasoningSummaryConcise  ReasoningSummary = "concise"
	ReasoningSummaryDetailed ReasoningSummary = "detailed"
)

// Reasoning is a native record. Constructors, Validate, and JSON boundaries validate it.
type Reasoning struct {
	Effort         *ReasoningEffort  `json:"effort"`
	ThinkingBudget *json.Number      `json:"thinking_budget"`
	Summary        *ReasoningSummary `json:"summary"`
}

func (v Reasoning) nativeUnions() []string { return []string{} }
func (v Reasoning) nativeInput() any {
	input := map[string]any{}
	if v.Effort != nil {
		input["effort"] = v.Effort
	}
	if v.ThinkingBudget != nil {
		input["thinking_budget"] = v.ThinkingBudget
	}
	if v.Summary != nil {
		input["summary"] = v.Summary
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v Reasoning) Validate() error              { _, err := normalizeNative(v, lm_construct_reasoning); return err }
func (v Reasoning) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_reasoning) }
func (v *Reasoning) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_reasoning)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain Reasoning
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = Reasoning(out)
	retainCanonical(v, canonical)
	return nil
}
func NewReasoning(value Reasoning) (Reasoning, error) {
	return callNative[Reasoning](value, lm_construct_reasoning)
}

type ConfigProbabilities string

const (
	ConfigProbabilitiesOff         ConfigProbabilities = "off"
	ConfigProbabilitiesIfAvailable ConfigProbabilities = "if_available"
	ConfigProbabilitiesRequired    ConfigProbabilities = "required"
)

// Config is a native record. Constructors, Validate, and JSON boundaries validate it.
type Config struct {
	MaxTokens        *json.Number         `json:"max_tokens"`
	Temperature      *float64             `json:"temperature"`
	TopP             *float64             `json:"top_p"`
	TopK             *json.Number         `json:"top_k"`
	Stop             []string             `json:"stop"`
	ResponseFormat   json.RawMessage      `json:"response_format"`
	ToolChoice       *ToolChoice          `json:"tool_choice"`
	Reasoning        *Reasoning           `json:"reasoning"`
	Cache            *CacheConfig         `json:"cache"`
	Seed             *json.Number         `json:"seed"`
	FrequencyPenalty *float64             `json:"frequency_penalty"`
	PresencePenalty  *float64             `json:"presence_penalty"`
	ServiceTier      *string              `json:"service_tier"`
	UserID           *string              `json:"user_id"`
	Store            *bool                `json:"store"`
	Logprobs         *json.Number         `json:"logprobs"`
	Probabilities    *ConfigProbabilities `json:"probabilities"`
	Extensions       json.RawMessage      `json:"extensions"`
}

func (v Config) nativeUnions() []string { return []string{} }
func (v Config) nativeInput() any {
	input := map[string]any{}
	if v.MaxTokens != nil {
		input["max_tokens"] = v.MaxTokens
	}
	if v.Temperature != nil {
		input["temperature"] = v.Temperature
	}
	if v.TopP != nil {
		input["top_p"] = v.TopP
	}
	if v.TopK != nil {
		input["top_k"] = v.TopK
	}
	if v.Stop != nil {
		input["stop"] = v.Stop
	}
	if v.ResponseFormat != nil {
		input["response_format"] = v.ResponseFormat
	}
	if v.ToolChoice != nil {
		input["tool_choice"] = v.ToolChoice
	}
	if v.Reasoning != nil {
		input["reasoning"] = v.Reasoning
	}
	if v.Cache != nil {
		input["cache"] = v.Cache
	}
	if v.Seed != nil {
		input["seed"] = v.Seed
	}
	if v.FrequencyPenalty != nil {
		input["frequency_penalty"] = v.FrequencyPenalty
	}
	if v.PresencePenalty != nil {
		input["presence_penalty"] = v.PresencePenalty
	}
	if v.ServiceTier != nil {
		input["service_tier"] = v.ServiceTier
	}
	if v.UserID != nil {
		input["user_id"] = v.UserID
	}
	if v.Store != nil {
		input["store"] = v.Store
	}
	if v.Logprobs != nil {
		input["logprobs"] = v.Logprobs
	}
	if v.Probabilities != nil {
		input["probabilities"] = v.Probabilities
	}
	if v.Extensions != nil {
		input["extensions"] = v.Extensions
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v Config) Validate() error              { _, err := normalizeNative(v, lm_construct_config); return err }
func (v Config) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_config) }
func (v *Config) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_config)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain Config
	var out plain
	if _, present := canonical["stop"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Stop); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = Config(out)
	retainCanonical(v, canonical)
	return nil
}
func NewConfig(value Config) (Config, error) { return callNative[Config](value, lm_construct_config) }

// TopLogprob is a native record. Constructors, Validate, and JSON boundaries validate it.
type TopLogprob struct {
	Token   string        `json:"token"`
	Logprob float64       `json:"logprob"`
	Bytes   []json.Number `json:"bytes"`
	TokenID *json.Number  `json:"token_id"`
}

func (v TopLogprob) nativeUnions() []string { return []string{} }
func (v TopLogprob) nativeInput() any {
	input := map[string]any{}
	input["token"] = v.Token
	input["logprob"] = v.Logprob
	if v.Bytes != nil {
		input["bytes"] = v.Bytes
	}
	if v.TokenID != nil {
		input["token_id"] = v.TokenID
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v TopLogprob) Validate() error {
	_, err := normalizeNative(v, lm_construct_top_logprob)
	return err
}
func (v TopLogprob) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_top_logprob) }
func (v *TopLogprob) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_top_logprob)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain TopLogprob
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = TopLogprob(out)
	retainCanonical(v, canonical)
	return nil
}
func NewTopLogprob(value TopLogprob) (TopLogprob, error) {
	return callNative[TopLogprob](value, lm_construct_top_logprob)
}

// TokenLogprob is a native record. Constructors, Validate, and JSON boundaries validate it.
type TokenLogprob struct {
	Token   string        `json:"token"`
	Logprob float64       `json:"logprob"`
	Bytes   []json.Number `json:"bytes"`
	TokenID *json.Number  `json:"token_id"`
	Top     []*TopLogprob `json:"top"`
}

func (v TokenLogprob) nativeUnions() []string { return []string{} }
func (v TokenLogprob) nativeInput() any {
	input := map[string]any{}
	input["token"] = v.Token
	input["logprob"] = v.Logprob
	if v.Bytes != nil {
		input["bytes"] = v.Bytes
	}
	if v.TokenID != nil {
		input["token_id"] = v.TokenID
	}
	if v.Top != nil {
		input["top"] = v.Top
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v TokenLogprob) Validate() error {
	_, err := normalizeNative(v, lm_construct_token_logprob)
	return err
}
func (v TokenLogprob) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_token_logprob)
}
func (v *TokenLogprob) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_token_logprob)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain TokenLogprob
	var out plain
	if _, present := canonical["top"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Top); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = TokenLogprob(out)
	retainCanonical(v, canonical)
	return nil
}
func NewTokenLogprob(value TokenLogprob) (TokenLogprob, error) {
	return callNative[TokenLogprob](value, lm_construct_token_logprob)
}

// TextPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type TextPart struct {
	Text         *string              `json:"text"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v TextPart) nativeUnions() []string { return []string{"part"} }
func (v TextPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "text"
	if v.Text != nil {
		input["text"] = v.Text
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v TextPart) Validate() error              { _, err := normalizeNative(v, lm_construct_text_part); return err }
func (v TextPart) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_text_part) }
func (v *TextPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_text_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain TextPart
	var out plain
	if _, present := canonical["text"]; !present {
		if err := json.Unmarshal([]byte("\"\""), &out.Text); err != nil {
			return err
		}
	}
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = TextPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewTextPart(value TextPart) (TextPart, error) {
	return callNative[TextPart](value, lm_construct_text_part)
}
func (v TextPart) Kind() string      { return "text" }
func (v TextPart) isPart()           {}
func (v TextPart) isStreamablePart() {}

// ThinkingPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type ThinkingPart struct {
	Text         *string              `json:"text"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v ThinkingPart) nativeUnions() []string { return []string{"part"} }
func (v ThinkingPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "thinking"
	if v.Text != nil {
		input["text"] = v.Text
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ThinkingPart) Validate() error {
	_, err := normalizeNative(v, lm_construct_thinking_part)
	return err
}
func (v ThinkingPart) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_thinking_part)
}
func (v *ThinkingPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_thinking_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ThinkingPart
	var out plain
	if _, present := canonical["text"]; !present {
		if err := json.Unmarshal([]byte("\"\""), &out.Text); err != nil {
			return err
		}
	}
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ThinkingPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewThinkingPart(value ThinkingPart) (ThinkingPart, error) {
	return callNative[ThinkingPart](value, lm_construct_thinking_part)
}
func (v ThinkingPart) Kind() string      { return "thinking" }
func (v ThinkingPart) isPart()           {}
func (v ThinkingPart) isStreamablePart() {}

// RefusalPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type RefusalPart struct {
	Text         *string              `json:"text"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v RefusalPart) nativeUnions() []string { return []string{"part"} }
func (v RefusalPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "refusal"
	if v.Text != nil {
		input["text"] = v.Text
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v RefusalPart) Validate() error {
	_, err := normalizeNative(v, lm_construct_refusal_part)
	return err
}
func (v RefusalPart) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_refusal_part)
}
func (v *RefusalPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_refusal_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain RefusalPart
	var out plain
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = RefusalPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewRefusalPart(value RefusalPart) (RefusalPart, error) {
	return callNative[RefusalPart](value, lm_construct_refusal_part)
}
func (v RefusalPart) Kind() string         { return "refusal" }
func (v RefusalPart) isPart()              {}
func (v RefusalPart) isNonStreamablePart() {}

// CitationPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type CitationPart struct {
	Text         *string              `json:"text"`
	URL          *string              `json:"url"`
	Title        *string              `json:"title"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v CitationPart) nativeUnions() []string { return []string{"part"} }
func (v CitationPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "citation"
	if v.Text != nil {
		input["text"] = v.Text
	}
	if v.URL != nil {
		input["url"] = v.URL
	}
	if v.Title != nil {
		input["title"] = v.Title
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v CitationPart) Validate() error {
	_, err := normalizeNative(v, lm_construct_citation_part)
	return err
}
func (v CitationPart) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_citation_part)
}
func (v *CitationPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_citation_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain CitationPart
	var out plain
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = CitationPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewCitationPart(value CitationPart) (CitationPart, error) {
	return callNative[CitationPart](value, lm_construct_citation_part)
}
func (v CitationPart) Kind() string      { return "citation" }
func (v CitationPart) isPart()           {}
func (v CitationPart) isStreamablePart() {}

type ImagePartDetail string

const (
	ImagePartDetailLow  ImagePartDetail = "low"
	ImagePartDetailHigh ImagePartDetail = "high"
	ImagePartDetailAuto ImagePartDetail = "auto"
)

// ImagePart is a native record. Constructors, Validate, and JSON boundaries validate it.
type ImagePart struct {
	MediaType    *string              `json:"media_type"`
	Data         *string              `json:"data"`
	URL          *string              `json:"url"`
	FileID       *string              `json:"file_id"`
	Path         *string              `json:"path"`
	Continuation []*ContinuationState `json:"continuation"`
	Detail       *ImagePartDetail     `json:"detail"`
}

func (v ImagePart) nativeUnions() []string { return []string{"part"} }
func (v ImagePart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "image"
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	if v.Data != nil {
		input["data"] = v.Data
	}
	if v.URL != nil {
		input["url"] = v.URL
	}
	if v.FileID != nil {
		input["file_id"] = v.FileID
	}
	if v.Path != nil {
		input["path"] = v.Path
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	if v.Detail != nil {
		input["detail"] = v.Detail
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ImagePart) Validate() error {
	_, err := normalizeNative(v, lm_construct_image_part)
	return err
}
func (v ImagePart) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_image_part) }
func (v *ImagePart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_image_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ImagePart
	var out plain
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ImagePart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewImagePart(value ImagePart) (ImagePart, error) {
	return callNative[ImagePart](value, lm_construct_image_part)
}
func (v ImagePart) Kind() string      { return "image" }
func (v ImagePart) isPart()           {}
func (v ImagePart) isStreamablePart() {}

// AudioPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type AudioPart struct {
	MediaType    *string              `json:"media_type"`
	Data         *string              `json:"data"`
	URL          *string              `json:"url"`
	FileID       *string              `json:"file_id"`
	Path         *string              `json:"path"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v AudioPart) nativeUnions() []string { return []string{"part"} }
func (v AudioPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "audio"
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	if v.Data != nil {
		input["data"] = v.Data
	}
	if v.URL != nil {
		input["url"] = v.URL
	}
	if v.FileID != nil {
		input["file_id"] = v.FileID
	}
	if v.Path != nil {
		input["path"] = v.Path
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v AudioPart) Validate() error {
	_, err := normalizeNative(v, lm_construct_audio_part)
	return err
}
func (v AudioPart) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_audio_part) }
func (v *AudioPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_audio_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain AudioPart
	var out plain
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = AudioPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewAudioPart(value AudioPart) (AudioPart, error) {
	return callNative[AudioPart](value, lm_construct_audio_part)
}
func (v AudioPart) Kind() string      { return "audio" }
func (v AudioPart) isPart()           {}
func (v AudioPart) isStreamablePart() {}

// VideoPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type VideoPart struct {
	MediaType    *string              `json:"media_type"`
	Data         *string              `json:"data"`
	URL          *string              `json:"url"`
	FileID       *string              `json:"file_id"`
	Path         *string              `json:"path"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v VideoPart) nativeUnions() []string { return []string{"part"} }
func (v VideoPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "video"
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	if v.Data != nil {
		input["data"] = v.Data
	}
	if v.URL != nil {
		input["url"] = v.URL
	}
	if v.FileID != nil {
		input["file_id"] = v.FileID
	}
	if v.Path != nil {
		input["path"] = v.Path
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v VideoPart) Validate() error {
	_, err := normalizeNative(v, lm_construct_video_part)
	return err
}
func (v VideoPart) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_video_part) }
func (v *VideoPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_video_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain VideoPart
	var out plain
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = VideoPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewVideoPart(value VideoPart) (VideoPart, error) {
	return callNative[VideoPart](value, lm_construct_video_part)
}
func (v VideoPart) Kind() string         { return "video" }
func (v VideoPart) isPart()              {}
func (v VideoPart) isNonStreamablePart() {}

// DocumentPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type DocumentPart struct {
	MediaType    *string              `json:"media_type"`
	Data         *string              `json:"data"`
	URL          *string              `json:"url"`
	FileID       *string              `json:"file_id"`
	Path         *string              `json:"path"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v DocumentPart) nativeUnions() []string { return []string{"part"} }
func (v DocumentPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "document"
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	if v.Data != nil {
		input["data"] = v.Data
	}
	if v.URL != nil {
		input["url"] = v.URL
	}
	if v.FileID != nil {
		input["file_id"] = v.FileID
	}
	if v.Path != nil {
		input["path"] = v.Path
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v DocumentPart) Validate() error {
	_, err := normalizeNative(v, lm_construct_document_part)
	return err
}
func (v DocumentPart) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_document_part)
}
func (v *DocumentPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_document_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain DocumentPart
	var out plain
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = DocumentPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewDocumentPart(value DocumentPart) (DocumentPart, error) {
	return callNative[DocumentPart](value, lm_construct_document_part)
}
func (v DocumentPart) Kind() string         { return "document" }
func (v DocumentPart) isPart()              {}
func (v DocumentPart) isNonStreamablePart() {}

// BinaryPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type BinaryPart struct {
	MediaType    *string              `json:"media_type"`
	Data         *string              `json:"data"`
	URL          *string              `json:"url"`
	FileID       *string              `json:"file_id"`
	Path         *string              `json:"path"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v BinaryPart) nativeUnions() []string { return []string{"part"} }
func (v BinaryPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "binary"
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	if v.Data != nil {
		input["data"] = v.Data
	}
	if v.URL != nil {
		input["url"] = v.URL
	}
	if v.FileID != nil {
		input["file_id"] = v.FileID
	}
	if v.Path != nil {
		input["path"] = v.Path
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v BinaryPart) Validate() error {
	_, err := normalizeNative(v, lm_construct_binary_part)
	return err
}
func (v BinaryPart) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_binary_part) }
func (v *BinaryPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_binary_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain BinaryPart
	var out plain
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = BinaryPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewBinaryPart(value BinaryPart) (BinaryPart, error) {
	return callNative[BinaryPart](value, lm_construct_binary_part)
}
func (v BinaryPart) Kind() string         { return "binary" }
func (v BinaryPart) isPart()              {}
func (v BinaryPart) isNonStreamablePart() {}

// ToolCallPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type ToolCallPart struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Input        json.RawMessage      `json:"input"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v ToolCallPart) nativeUnions() []string { return []string{"part"} }
func (v ToolCallPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "tool_call"
	input["id"] = v.ID
	input["name"] = v.Name
	if v.Input != nil {
		input["input"] = v.Input
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ToolCallPart) Validate() error {
	_, err := normalizeNative(v, lm_construct_tool_call_part)
	return err
}
func (v ToolCallPart) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_tool_call_part)
}
func (v *ToolCallPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_tool_call_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ToolCallPart
	var out plain
	if _, present := canonical["input"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Input); err != nil {
			return err
		}
	}
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ToolCallPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewToolCallPart(value ToolCallPart) (ToolCallPart, error) {
	return callNative[ToolCallPart](value, lm_construct_tool_call_part)
}
func (v ToolCallPart) Kind() string      { return "tool_call" }
func (v ToolCallPart) isPart()           {}
func (v ToolCallPart) isStreamablePart() {}

// ToolResultPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type ToolResultPart struct {
	ID           string               `json:"id"`
	Name         *string              `json:"name"`
	Content      []Part               `json:"content"`
	IsError      *bool                `json:"is_error"`
	Continuation []*ContinuationState `json:"continuation"`
}

func (v ToolResultPart) nativeUnions() []string { return []string{"part"} }
func (v ToolResultPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "tool_result"
	input["id"] = v.ID
	if v.Name != nil {
		input["name"] = v.Name
	}
	if v.Content != nil {
		input["content"] = v.Content
	}
	if v.IsError != nil {
		input["is_error"] = v.IsError
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ToolResultPart) Validate() error {
	_, err := normalizeNative(v, lm_construct_tool_result_part)
	return err
}
func (v ToolResultPart) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_tool_result_part)
}
func (v *ToolResultPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_tool_result_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ToolResultPart
	var out plain
	if _, present := canonical["content"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Content); err != nil {
			return err
		}
	}
	if _, present := canonical["is_error"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.IsError); err != nil {
			return err
		}
	}
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ToolResultPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewToolResultPart(value ToolResultPart) (ToolResultPart, error) {
	return callNative[ToolResultPart](value, lm_construct_tool_result_part)
}
func (v ToolResultPart) Kind() string         { return "tool_result" }
func (v ToolResultPart) isPart()              {}
func (v ToolResultPart) isNonStreamablePart() {}

type DataPartMethod string

const (
	DataPartMethodProviderClassification      DataPartMethod = "provider_classification"
	DataPartMethodCandidateSequenceLikelihood DataPartMethod = "candidate_sequence_likelihood"
)

// DataPart is a native record. Constructors, Validate, and JSON boundaries validate it.
type DataPart struct {
	Value         json.RawMessage      `json:"value"`
	Probabilities json.RawMessage      `json:"probabilities"`
	Method        *DataPartMethod      `json:"method"`
	Continuation  []*ContinuationState `json:"continuation"`
}

func (v DataPart) nativeUnions() []string { return []string{"part"} }
func (v DataPart) nativeInput() any {
	input := map[string]any{}
	input["type"] = "data"
	input["value"] = v.Value
	if v.Probabilities != nil {
		input["probabilities"] = v.Probabilities
	}
	if v.Method != nil {
		input["method"] = v.Method
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v DataPart) Validate() error              { _, err := normalizeNative(v, lm_construct_data_part); return err }
func (v DataPart) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_data_part) }
func (v *DataPart) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_data_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain DataPart
	var out plain
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = DataPart(out)
	retainCanonical(v, canonical)
	return nil
}
func NewDataPart(value DataPart) (DataPart, error) {
	return callNative[DataPart](value, lm_construct_data_part)
}
func (v DataPart) Kind() string         { return "data" }
func (v DataPart) isPart()              {}
func (v DataPart) isNonStreamablePart() {}

type MessageRole string

const (
	MessageRoleUser      MessageRole = "user"
	MessageRoleAssistant MessageRole = "assistant"
	MessageRoleTool      MessageRole = "tool"
	MessageRoleDeveloper MessageRole = "developer"
)

// Message is a native record. Constructors, Validate, and JSON boundaries validate it.
type Message struct {
	Parts        []Part               `json:"parts"`
	Continuation []*ContinuationState `json:"continuation"`
	Role         MessageRole          `json:"role"`
}

func (v Message) nativeUnions() []string { return []string{} }
func (v Message) nativeInput() any {
	input := map[string]any{}
	if v.Parts != nil {
		input["parts"] = v.Parts
	}
	if v.Continuation != nil {
		input["continuation"] = v.Continuation
	}
	input["role"] = v.Role
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v Message) Validate() error              { _, err := normalizeNative(v, lm_construct_message); return err }
func (v Message) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_message) }
func (v *Message) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_message)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain Message
	var out plain
	if _, present := canonical["parts"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Parts); err != nil {
			return err
		}
	}
	if _, present := canonical["continuation"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Continuation); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = Message(out)
	retainCanonical(v, canonical)
	return nil
}
func NewMessage(value Message) (Message, error) {
	return callNative[Message](value, lm_construct_message)
}

// Request is a native record. Constructors, Validate, and JSON boundaries validate it.
type Request struct {
	Model    string          `json:"model"`
	Messages []*Message      `json:"messages"`
	System   json.RawMessage `json:"system"`
	Tools    []Tool          `json:"tools"`
	Config   *Config         `json:"config"`
}

func (v Request) nativeUnions() []string { return []string{} }
func (v Request) nativeInput() any {
	input := map[string]any{}
	input["model"] = v.Model
	input["messages"] = v.Messages
	if v.System != nil {
		input["system"] = v.System
	}
	if v.Tools != nil {
		input["tools"] = v.Tools
	}
	if v.Config != nil {
		input["config"] = v.Config
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v Request) Validate() error              { _, err := normalizeNative(v, lm_construct_request); return err }
func (v Request) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_request) }
func (v *Request) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_request)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain Request
	var out plain
	if _, present := canonical["tools"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Tools); err != nil {
			return err
		}
	}
	if _, present := canonical["config"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Config); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = Request(out)
	retainCanonical(v, canonical)
	return nil
}
func NewRequest(value Request) (Request, error) {
	return callNative[Request](value, lm_construct_request)
}

type AdaptationAction string

const (
	AdaptationActionDropped     AdaptationAction = "dropped"
	AdaptationActionClamped     AdaptationAction = "clamped"
	AdaptationActionSubstituted AdaptationAction = "substituted"
	AdaptationActionClientSide  AdaptationAction = "client_side"
	AdaptationActionSatisfied   AdaptationAction = "satisfied"
	AdaptationActionDefaulted   AdaptationAction = "defaulted"
)

// Adaptation is a native record. Constructors, Validate, and JSON boundaries validate it.
type Adaptation struct {
	Field   string           `json:"field"`
	Action  AdaptationAction `json:"action"`
	Reason  string           `json:"reason"`
	Asked   json.RawMessage  `json:"asked"`
	Applied json.RawMessage  `json:"applied"`
}

func (v Adaptation) nativeUnions() []string { return []string{} }
func (v Adaptation) nativeInput() any {
	input := map[string]any{}
	input["field"] = v.Field
	input["action"] = v.Action
	input["reason"] = v.Reason
	if v.Asked != nil {
		input["asked"] = v.Asked
	}
	if v.Applied != nil {
		input["applied"] = v.Applied
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v Adaptation) Validate() error {
	_, err := normalizeNative(v, lm_construct_adaptation)
	return err
}
func (v Adaptation) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_adaptation) }
func (v *Adaptation) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_adaptation)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain Adaptation
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = Adaptation(out)
	retainCanonical(v, canonical)
	return nil
}
func NewAdaptation(value Adaptation) (Adaptation, error) {
	return callNative[Adaptation](value, lm_construct_adaptation)
}

type ResponseFinishReason string

const (
	ResponseFinishReasonStop          ResponseFinishReason = "stop"
	ResponseFinishReasonLength        ResponseFinishReason = "length"
	ResponseFinishReasonToolCall      ResponseFinishReason = "tool_call"
	ResponseFinishReasonContentFilter ResponseFinishReason = "content_filter"
	ResponseFinishReasonError         ResponseFinishReason = "error"
)

// Response is a native record. Constructors, Validate, and JSON boundaries validate it.
type Response struct {
	ID               *string              `json:"id"`
	Model            string               `json:"model"`
	Message          *Message             `json:"message"`
	FinishReason     ResponseFinishReason `json:"finish_reason"`
	Usage            *Usage               `json:"usage"`
	Logprobs         []*TokenLogprob      `json:"logprobs"`
	LogprobsComplete *bool                `json:"logprobs_complete"`
	ProviderData     json.RawMessage      `json:"provider_data"`
	Adaptations      []*Adaptation        `json:"adaptations"`
}

func (v Response) nativeUnions() []string { return []string{} }
func (v Response) nativeInput() any {
	input := map[string]any{}
	if v.ID != nil {
		input["id"] = v.ID
	}
	input["model"] = v.Model
	input["message"] = v.Message
	input["finish_reason"] = v.FinishReason
	if v.Usage != nil {
		input["usage"] = v.Usage
	}
	if v.Logprobs != nil {
		input["logprobs"] = v.Logprobs
	}
	if v.LogprobsComplete != nil {
		input["logprobs_complete"] = v.LogprobsComplete
	}
	if v.ProviderData != nil {
		input["provider_data"] = v.ProviderData
	}
	if v.Adaptations != nil {
		input["adaptations"] = v.Adaptations
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v Response) Validate() error              { _, err := normalizeNative(v, lm_construct_response); return err }
func (v Response) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_response) }
func (v *Response) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_response)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain Response
	var out plain
	if _, present := canonical["usage"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Usage); err != nil {
			return err
		}
	}
	if _, present := canonical["logprobs_complete"]; !present {
		if err := json.Unmarshal([]byte("true"), &out.LogprobsComplete); err != nil {
			return err
		}
	}
	if _, present := canonical["adaptations"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Adaptations); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = Response(out)
	retainCanonical(v, canonical)
	return nil
}
func NewResponse(value Response) (Response, error) {
	return callNative[Response](value, lm_construct_response)
}

type ErrorDetailCode string

const (
	ErrorDetailCodeAmbiguousModel     ErrorDetailCode = "ambiguous_model"
	ErrorDetailCodeAuth               ErrorDetailCode = "auth"
	ErrorDetailCodeAuthOperation      ErrorDetailCode = "auth_operation"
	ErrorDetailCodeBilling            ErrorDetailCode = "billing"
	ErrorDetailCodeCollectionLimit    ErrorDetailCode = "collection_limit"
	ErrorDetailCodeContextLength      ErrorDetailCode = "context_length"
	ErrorDetailCodeInvalidRequest     ErrorDetailCode = "invalid_request"
	ErrorDetailCodeLockTimeout        ErrorDetailCode = "lock_timeout"
	ErrorDetailCodeNotConfigured      ErrorDetailCode = "not_configured"
	ErrorDetailCodeProvider           ErrorDetailCode = "provider"
	ErrorDetailCodeRateLimit          ErrorDetailCode = "rate_limit"
	ErrorDetailCodeServer             ErrorDetailCode = "server"
	ErrorDetailCodeStreamAssembly     ErrorDetailCode = "stream_assembly"
	ErrorDetailCodeTimeout            ErrorDetailCode = "timeout"
	ErrorDetailCodeTransport          ErrorDetailCode = "transport"
	ErrorDetailCodeUnknownModel       ErrorDetailCode = "unknown_model"
	ErrorDetailCodeUnsupportedFeature ErrorDetailCode = "unsupported_feature"
	ErrorDetailCodeUnsupportedModel   ErrorDetailCode = "unsupported_model"
)

// ErrorDetail is a native record. Constructors, Validate, and JSON boundaries validate it.
type ErrorDetail struct {
	Code         ErrorDetailCode `json:"code"`
	Message      *string         `json:"message"`
	ProviderCode *string         `json:"provider_code"`
	HTTPResponse json.RawMessage `json:"http_response"`
}

func (v ErrorDetail) nativeUnions() []string { return []string{} }
func (v ErrorDetail) nativeInput() any {
	input := map[string]any{}
	input["code"] = v.Code
	if v.Message != nil {
		input["message"] = v.Message
	}
	if v.ProviderCode != nil {
		input["provider_code"] = v.ProviderCode
	}
	if v.HTTPResponse != nil {
		input["http_response"] = v.HTTPResponse
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ErrorDetail) Validate() error {
	_, err := normalizeNative(v, lm_construct_error_detail)
	return err
}
func (v ErrorDetail) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_error_detail)
}
func (v *ErrorDetail) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_error_detail)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ErrorDetail
	var out plain
	if _, present := canonical["message"]; !present {
		if err := json.Unmarshal([]byte("\"\""), &out.Message); err != nil {
			return err
		}
	}
	if _, present := canonical["http_response"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.HTTPResponse); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ErrorDetail(out)
	retainCanonical(v, canonical)
	return nil
}
func NewErrorDetail(value ErrorDetail) (ErrorDetail, error) {
	return callNative[ErrorDetail](value, lm_construct_error_detail)
}

// TextDelta is a native record. Constructors, Validate, and JSON boundaries validate it.
type TextDelta struct {
	PartIndex        *json.Number    `json:"part_index"`
	Text             *string         `json:"text"`
	Logprobs         []*TokenLogprob `json:"logprobs"`
	LogprobsComplete *bool           `json:"logprobs_complete"`
}

func (v TextDelta) nativeUnions() []string { return []string{"delta"} }
func (v TextDelta) nativeInput() any {
	input := map[string]any{}
	input["type"] = "text"
	if v.PartIndex != nil {
		input["part_index"] = v.PartIndex
	}
	if v.Text != nil {
		input["text"] = v.Text
	}
	if v.Logprobs != nil {
		input["logprobs"] = v.Logprobs
	}
	if v.LogprobsComplete != nil {
		input["logprobs_complete"] = v.LogprobsComplete
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v TextDelta) Validate() error {
	_, err := normalizeNative(v, lm_construct_text_delta)
	return err
}
func (v TextDelta) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_text_delta) }
func (v *TextDelta) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_text_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain TextDelta
	var out plain
	if _, present := canonical["part_index"]; !present {
		if err := json.Unmarshal([]byte("0"), &out.PartIndex); err != nil {
			return err
		}
	}
	if _, present := canonical["text"]; !present {
		if err := json.Unmarshal([]byte("\"\""), &out.Text); err != nil {
			return err
		}
	}
	if _, present := canonical["logprobs"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Logprobs); err != nil {
			return err
		}
	}
	if _, present := canonical["logprobs_complete"]; !present {
		if err := json.Unmarshal([]byte("true"), &out.LogprobsComplete); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = TextDelta(out)
	retainCanonical(v, canonical)
	return nil
}
func NewTextDelta(value TextDelta) (TextDelta, error) {
	return callNative[TextDelta](value, lm_construct_text_delta)
}
func (v TextDelta) Kind() string { return "text" }
func (v TextDelta) isDelta()     {}

// ThinkingDelta is a native record. Constructors, Validate, and JSON boundaries validate it.
type ThinkingDelta struct {
	PartIndex *json.Number `json:"part_index"`
	Text      *string      `json:"text"`
}

func (v ThinkingDelta) nativeUnions() []string { return []string{"delta"} }
func (v ThinkingDelta) nativeInput() any {
	input := map[string]any{}
	input["type"] = "thinking"
	if v.PartIndex != nil {
		input["part_index"] = v.PartIndex
	}
	if v.Text != nil {
		input["text"] = v.Text
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ThinkingDelta) Validate() error {
	_, err := normalizeNative(v, lm_construct_thinking_delta)
	return err
}
func (v ThinkingDelta) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_thinking_delta)
}
func (v *ThinkingDelta) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_thinking_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ThinkingDelta
	var out plain
	if _, present := canonical["part_index"]; !present {
		if err := json.Unmarshal([]byte("0"), &out.PartIndex); err != nil {
			return err
		}
	}
	if _, present := canonical["text"]; !present {
		if err := json.Unmarshal([]byte("\"\""), &out.Text); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ThinkingDelta(out)
	retainCanonical(v, canonical)
	return nil
}
func NewThinkingDelta(value ThinkingDelta) (ThinkingDelta, error) {
	return callNative[ThinkingDelta](value, lm_construct_thinking_delta)
}
func (v ThinkingDelta) Kind() string { return "thinking" }
func (v ThinkingDelta) isDelta()     {}

// AudioDelta is a native record. Constructors, Validate, and JSON boundaries validate it.
type AudioDelta struct {
	PartIndex *json.Number `json:"part_index"`
	Data      *string      `json:"data"`
	URL       *string      `json:"url"`
	FileID    *string      `json:"file_id"`
	MediaType *string      `json:"media_type"`
}

func (v AudioDelta) nativeUnions() []string { return []string{"delta"} }
func (v AudioDelta) nativeInput() any {
	input := map[string]any{}
	input["type"] = "audio"
	if v.PartIndex != nil {
		input["part_index"] = v.PartIndex
	}
	if v.Data != nil {
		input["data"] = v.Data
	}
	if v.URL != nil {
		input["url"] = v.URL
	}
	if v.FileID != nil {
		input["file_id"] = v.FileID
	}
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v AudioDelta) Validate() error {
	_, err := normalizeNative(v, lm_construct_audio_delta)
	return err
}
func (v AudioDelta) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_audio_delta) }
func (v *AudioDelta) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_audio_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain AudioDelta
	var out plain
	if _, present := canonical["part_index"]; !present {
		if err := json.Unmarshal([]byte("0"), &out.PartIndex); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = AudioDelta(out)
	retainCanonical(v, canonical)
	return nil
}
func NewAudioDelta(value AudioDelta) (AudioDelta, error) {
	return callNative[AudioDelta](value, lm_construct_audio_delta)
}
func (v AudioDelta) Kind() string { return "audio" }
func (v AudioDelta) isDelta()     {}

// ImageDelta is a native record. Constructors, Validate, and JSON boundaries validate it.
type ImageDelta struct {
	PartIndex *json.Number `json:"part_index"`
	Data      *string      `json:"data"`
	URL       *string      `json:"url"`
	FileID    *string      `json:"file_id"`
	MediaType *string      `json:"media_type"`
}

func (v ImageDelta) nativeUnions() []string { return []string{"delta"} }
func (v ImageDelta) nativeInput() any {
	input := map[string]any{}
	input["type"] = "image"
	if v.PartIndex != nil {
		input["part_index"] = v.PartIndex
	}
	if v.Data != nil {
		input["data"] = v.Data
	}
	if v.URL != nil {
		input["url"] = v.URL
	}
	if v.FileID != nil {
		input["file_id"] = v.FileID
	}
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ImageDelta) Validate() error {
	_, err := normalizeNative(v, lm_construct_image_delta)
	return err
}
func (v ImageDelta) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_image_delta) }
func (v *ImageDelta) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_image_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ImageDelta
	var out plain
	if _, present := canonical["part_index"]; !present {
		if err := json.Unmarshal([]byte("0"), &out.PartIndex); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ImageDelta(out)
	retainCanonical(v, canonical)
	return nil
}
func NewImageDelta(value ImageDelta) (ImageDelta, error) {
	return callNative[ImageDelta](value, lm_construct_image_delta)
}
func (v ImageDelta) Kind() string { return "image" }
func (v ImageDelta) isDelta()     {}

// ToolCallDelta is a native record. Constructors, Validate, and JSON boundaries validate it.
type ToolCallDelta struct {
	PartIndex *json.Number `json:"part_index"`
	Input     *string      `json:"input"`
	ID        *string      `json:"id"`
	Name      *string      `json:"name"`
}

func (v ToolCallDelta) nativeUnions() []string { return []string{"delta"} }
func (v ToolCallDelta) nativeInput() any {
	input := map[string]any{}
	input["type"] = "tool_call"
	if v.PartIndex != nil {
		input["part_index"] = v.PartIndex
	}
	if v.Input != nil {
		input["input"] = v.Input
	}
	if v.ID != nil {
		input["id"] = v.ID
	}
	if v.Name != nil {
		input["name"] = v.Name
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ToolCallDelta) Validate() error {
	_, err := normalizeNative(v, lm_construct_tool_call_delta)
	return err
}
func (v ToolCallDelta) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_tool_call_delta)
}
func (v *ToolCallDelta) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_tool_call_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ToolCallDelta
	var out plain
	if _, present := canonical["part_index"]; !present {
		if err := json.Unmarshal([]byte("0"), &out.PartIndex); err != nil {
			return err
		}
	}
	if _, present := canonical["input"]; !present {
		if err := json.Unmarshal([]byte("\"\""), &out.Input); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ToolCallDelta(out)
	retainCanonical(v, canonical)
	return nil
}
func NewToolCallDelta(value ToolCallDelta) (ToolCallDelta, error) {
	return callNative[ToolCallDelta](value, lm_construct_tool_call_delta)
}
func (v ToolCallDelta) Kind() string { return "tool_call" }
func (v ToolCallDelta) isDelta()     {}

// CitationDelta is a native record. Constructors, Validate, and JSON boundaries validate it.
type CitationDelta struct {
	PartIndex *json.Number `json:"part_index"`
	Text      *string      `json:"text"`
	URL       *string      `json:"url"`
	Title     *string      `json:"title"`
}

func (v CitationDelta) nativeUnions() []string { return []string{"delta"} }
func (v CitationDelta) nativeInput() any {
	input := map[string]any{}
	input["type"] = "citation"
	if v.PartIndex != nil {
		input["part_index"] = v.PartIndex
	}
	if v.Text != nil {
		input["text"] = v.Text
	}
	if v.URL != nil {
		input["url"] = v.URL
	}
	if v.Title != nil {
		input["title"] = v.Title
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v CitationDelta) Validate() error {
	_, err := normalizeNative(v, lm_construct_citation_delta)
	return err
}
func (v CitationDelta) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_citation_delta)
}
func (v *CitationDelta) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_citation_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain CitationDelta
	var out plain
	if _, present := canonical["part_index"]; !present {
		if err := json.Unmarshal([]byte("0"), &out.PartIndex); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = CitationDelta(out)
	retainCanonical(v, canonical)
	return nil
}
func NewCitationDelta(value CitationDelta) (CitationDelta, error) {
	return callNative[CitationDelta](value, lm_construct_citation_delta)
}
func (v CitationDelta) Kind() string { return "citation" }
func (v CitationDelta) isDelta()     {}

// ContinuationDelta is a native record. Constructors, Validate, and JSON boundaries validate it.
type ContinuationDelta struct {
	PartIndex        *json.Number    `json:"part_index"`
	Provider         string          `json:"provider"`
	ContinuationKind string          `json:"kind"`
	Data             json.RawMessage `json:"data"`
}

func (v ContinuationDelta) nativeUnions() []string { return []string{"delta"} }
func (v ContinuationDelta) nativeInput() any {
	input := map[string]any{}
	input["type"] = "continuation"
	if v.PartIndex != nil {
		input["part_index"] = v.PartIndex
	}
	input["provider"] = v.Provider
	input["kind"] = v.ContinuationKind
	if v.Data != nil {
		input["data"] = v.Data
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ContinuationDelta) Validate() error {
	_, err := normalizeNative(v, lm_construct_continuation_delta)
	return err
}
func (v ContinuationDelta) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_continuation_delta)
}
func (v *ContinuationDelta) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_continuation_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ContinuationDelta
	var out plain
	if _, present := canonical["data"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Data); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ContinuationDelta(out)
	retainCanonical(v, canonical)
	return nil
}
func NewContinuationDelta(value ContinuationDelta) (ContinuationDelta, error) {
	return callNative[ContinuationDelta](value, lm_construct_continuation_delta)
}
func (v ContinuationDelta) Kind() string { return "continuation" }
func (v ContinuationDelta) isDelta()     {}

// StreamStartEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type StreamStartEvent struct {
	ID          *string       `json:"id"`
	Model       *string       `json:"model"`
	Adaptations []*Adaptation `json:"adaptations"`
}

func (v StreamStartEvent) nativeUnions() []string { return []string{"stream_event"} }
func (v StreamStartEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "start"
	if v.ID != nil {
		input["id"] = v.ID
	}
	if v.Model != nil {
		input["model"] = v.Model
	}
	if v.Adaptations != nil {
		input["adaptations"] = v.Adaptations
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v StreamStartEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_stream_start)
	return err
}
func (v StreamStartEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_stream_start)
}
func (v *StreamStartEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_stream_start)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain StreamStartEvent
	var out plain
	if _, present := canonical["adaptations"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Adaptations); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = StreamStartEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewStreamStartEvent(value StreamStartEvent) (StreamStartEvent, error) {
	return callNative[StreamStartEvent](value, lm_construct_stream_start)
}
func (v StreamStartEvent) Kind() string   { return "start" }
func (v StreamStartEvent) isStreamEvent() {}

// StreamDeltaEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type StreamDeltaEvent struct {
	Delta *Delta `json:"delta"`
}

func (v StreamDeltaEvent) nativeUnions() []string { return []string{"stream_event"} }
func (v StreamDeltaEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "delta"
	input["delta"] = v.Delta
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v StreamDeltaEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_stream_delta)
	return err
}
func (v StreamDeltaEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_stream_delta)
}
func (v *StreamDeltaEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_stream_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain StreamDeltaEvent
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = StreamDeltaEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewStreamDeltaEvent(value StreamDeltaEvent) (StreamDeltaEvent, error) {
	return callNative[StreamDeltaEvent](value, lm_construct_stream_delta)
}
func (v StreamDeltaEvent) Kind() string   { return "delta" }
func (v StreamDeltaEvent) isStreamEvent() {}

type StreamEndEventFinishReason string

const (
	StreamEndEventFinishReasonStop          StreamEndEventFinishReason = "stop"
	StreamEndEventFinishReasonLength        StreamEndEventFinishReason = "length"
	StreamEndEventFinishReasonToolCall      StreamEndEventFinishReason = "tool_call"
	StreamEndEventFinishReasonContentFilter StreamEndEventFinishReason = "content_filter"
	StreamEndEventFinishReasonError         StreamEndEventFinishReason = "error"
)

// StreamEndEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type StreamEndEvent struct {
	FinishReason *StreamEndEventFinishReason `json:"finish_reason"`
	Usage        *Usage                      `json:"usage"`
	ProviderData json.RawMessage             `json:"provider_data"`
}

func (v StreamEndEvent) nativeUnions() []string { return []string{"stream_event"} }
func (v StreamEndEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "end"
	if v.FinishReason != nil {
		input["finish_reason"] = v.FinishReason
	}
	if v.Usage != nil {
		input["usage"] = v.Usage
	}
	if v.ProviderData != nil {
		input["provider_data"] = v.ProviderData
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v StreamEndEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_stream_end)
	return err
}
func (v StreamEndEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_stream_end)
}
func (v *StreamEndEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_stream_end)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain StreamEndEvent
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = StreamEndEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewStreamEndEvent(value StreamEndEvent) (StreamEndEvent, error) {
	return callNative[StreamEndEvent](value, lm_construct_stream_end)
}
func (v StreamEndEvent) Kind() string   { return "end" }
func (v StreamEndEvent) isStreamEvent() {}

// StreamErrorEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type StreamErrorEvent struct {
	Error *ErrorDetail `json:"error"`
}

func (v StreamErrorEvent) nativeUnions() []string { return []string{"stream_event"} }
func (v StreamErrorEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "error"
	input["error"] = v.Error
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v StreamErrorEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_stream_error)
	return err
}
func (v StreamErrorEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_stream_error)
}
func (v *StreamErrorEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_stream_error)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain StreamErrorEvent
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = StreamErrorEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewStreamErrorEvent(value StreamErrorEvent) (StreamErrorEvent, error) {
	return callNative[StreamErrorEvent](value, lm_construct_stream_error)
}
func (v StreamErrorEvent) Kind() string   { return "error" }
func (v StreamErrorEvent) isStreamEvent() {}

// BatchRequest is a native record. Constructors, Validate, and JSON boundaries validate it.
type BatchRequest struct {
	Requests   []*Request      `json:"requests"`
	Model      *string         `json:"model"`
	Label      *string         `json:"label"`
	Extensions json.RawMessage `json:"extensions"`
}

func (v BatchRequest) nativeUnions() []string { return []string{} }
func (v BatchRequest) nativeInput() any {
	input := map[string]any{}
	if v.Requests != nil {
		input["requests"] = v.Requests
	}
	if v.Model != nil {
		input["model"] = v.Model
	}
	if v.Label != nil {
		input["label"] = v.Label
	}
	if v.Extensions != nil {
		input["extensions"] = v.Extensions
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v BatchRequest) Validate() error {
	_, err := normalizeNative(v, lm_construct_batch_request)
	return err
}
func (v BatchRequest) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_batch_request)
}
func (v *BatchRequest) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_batch_request)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain BatchRequest
	var out plain
	if _, present := canonical["requests"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Requests); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = BatchRequest(out)
	retainCanonical(v, canonical)
	return nil
}
func NewBatchRequest(value BatchRequest) (BatchRequest, error) {
	return callNative[BatchRequest](value, lm_construct_batch_request)
}

type BatchJobInfoStatus string

const (
	BatchJobInfoStatusQueued     BatchJobInfoStatus = "queued"
	BatchJobInfoStatusRunning    BatchJobInfoStatus = "running"
	BatchJobInfoStatusCancelling BatchJobInfoStatus = "cancelling"
	BatchJobInfoStatusCompleted  BatchJobInfoStatus = "completed"
	BatchJobInfoStatusFailed     BatchJobInfoStatus = "failed"
	BatchJobInfoStatusCancelled  BatchJobInfoStatus = "cancelled"
	BatchJobInfoStatusExpired    BatchJobInfoStatus = "expired"
)

// BatchJobInfo is a native record. Constructors, Validate, and JSON boundaries validate it.
type BatchJobInfo struct {
	ID           string             `json:"id"`
	Status       BatchJobInfoStatus `json:"status"`
	Label        *string            `json:"label"`
	CreatedAt    *string            `json:"created_at"`
	ProviderData json.RawMessage    `json:"provider_data"`
}

func (v BatchJobInfo) nativeUnions() []string { return []string{} }
func (v BatchJobInfo) nativeInput() any {
	input := map[string]any{}
	input["id"] = v.ID
	input["status"] = v.Status
	if v.Label != nil {
		input["label"] = v.Label
	}
	if v.CreatedAt != nil {
		input["created_at"] = v.CreatedAt
	}
	if v.ProviderData != nil {
		input["provider_data"] = v.ProviderData
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v BatchJobInfo) Validate() error {
	_, err := normalizeNative(v, lm_construct_batch_job)
	return err
}
func (v BatchJobInfo) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_batch_job) }
func (v *BatchJobInfo) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_batch_job)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain BatchJobInfo
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = BatchJobInfo(out)
	retainCanonical(v, canonical)
	return nil
}
func NewBatchJobInfo(value BatchJobInfo) (BatchJobInfo, error) {
	return callNative[BatchJobInfo](value, lm_construct_batch_job)
}

type BatchEntryOutcome string

const (
	BatchEntryOutcomeSucceeded BatchEntryOutcome = "succeeded"
	BatchEntryOutcomeErrored   BatchEntryOutcome = "errored"
	BatchEntryOutcomeCancelled BatchEntryOutcome = "cancelled"
	BatchEntryOutcomeExpired   BatchEntryOutcome = "expired"
)

// BatchEntry is a native record. Constructors, Validate, and JSON boundaries validate it.
type BatchEntry struct {
	Index    json.Number       `json:"index"`
	Outcome  BatchEntryOutcome `json:"outcome"`
	Response *Response         `json:"response"`
	Error    *ErrorDetail      `json:"error"`
}

func (v BatchEntry) nativeUnions() []string { return []string{} }
func (v BatchEntry) nativeInput() any {
	input := map[string]any{}
	input["index"] = v.Index
	input["outcome"] = v.Outcome
	if v.Response != nil {
		input["response"] = v.Response
	}
	if v.Error != nil {
		input["error"] = v.Error
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v BatchEntry) Validate() error {
	_, err := normalizeNative(v, lm_construct_batch_entry)
	return err
}
func (v BatchEntry) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_batch_entry) }
func (v *BatchEntry) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_batch_entry)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain BatchEntry
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = BatchEntry(out)
	retainCanonical(v, canonical)
	return nil
}
func NewBatchEntry(value BatchEntry) (BatchEntry, error) {
	return callNative[BatchEntry](value, lm_construct_batch_entry)
}

// CachedPrefix is a native record. Constructors, Validate, and JSON boundaries validate it.
type CachedPrefix struct {
	Prefix   *Request   `json:"prefix"`
	Resource *CacheInfo `json:"resource"`
	Provider *string    `json:"provider"`
}

func (v CachedPrefix) nativeUnions() []string { return []string{} }
func (v CachedPrefix) nativeInput() any {
	input := map[string]any{}
	input["prefix"] = v.Prefix
	if v.Resource != nil {
		input["resource"] = v.Resource
	}
	if v.Provider != nil {
		input["provider"] = v.Provider
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v CachedPrefix) Validate() error {
	_, err := normalizeNative(v, lm_construct_cached_prefix)
	return err
}
func (v CachedPrefix) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_cached_prefix)
}
func (v *CachedPrefix) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_cached_prefix)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain CachedPrefix
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = CachedPrefix(out)
	retainCanonical(v, canonical)
	return nil
}
func NewCachedPrefix(value CachedPrefix) (CachedPrefix, error) {
	return callNative[CachedPrefix](value, lm_construct_cached_prefix)
}

type FileInfoReadiness string

const (
	FileInfoReadinessPending FileInfoReadiness = "pending"
	FileInfoReadinessReady   FileInfoReadiness = "ready"
	FileInfoReadinessFailed  FileInfoReadiness = "failed"
)

// FileInfo is a native record. Constructors, Validate, and JSON boundaries validate it.
type FileInfo struct {
	ID           string             `json:"id"`
	Filename     *string            `json:"filename"`
	MediaType    *string            `json:"media_type"`
	SizeBytes    *json.Number       `json:"size_bytes"`
	CreatedAt    *string            `json:"created_at"`
	ExpiresAt    *string            `json:"expires_at"`
	Readiness    *FileInfoReadiness `json:"readiness"`
	Downloadable *bool              `json:"downloadable"`
	ProviderData json.RawMessage    `json:"provider_data"`
}

func (v FileInfo) nativeUnions() []string { return []string{} }
func (v FileInfo) nativeInput() any {
	input := map[string]any{}
	input["id"] = v.ID
	if v.Filename != nil {
		input["filename"] = v.Filename
	}
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	if v.SizeBytes != nil {
		input["size_bytes"] = v.SizeBytes
	}
	if v.CreatedAt != nil {
		input["created_at"] = v.CreatedAt
	}
	if v.ExpiresAt != nil {
		input["expires_at"] = v.ExpiresAt
	}
	if v.Readiness != nil {
		input["readiness"] = v.Readiness
	}
	if v.Downloadable != nil {
		input["downloadable"] = v.Downloadable
	}
	if v.ProviderData != nil {
		input["provider_data"] = v.ProviderData
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v FileInfo) Validate() error              { _, err := normalizeNative(v, lm_construct_file_info); return err }
func (v FileInfo) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_file_info) }
func (v *FileInfo) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_file_info)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain FileInfo
	var out plain
	if _, present := canonical["readiness"]; !present {
		if err := json.Unmarshal([]byte("\"ready\""), &out.Readiness); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = FileInfo(out)
	retainCanonical(v, canonical)
	return nil
}
func NewFileInfo(value FileInfo) (FileInfo, error) {
	return callNative[FileInfo](value, lm_construct_file_info)
}

// FilePage is a native record. Constructors, Validate, and JSON boundaries validate it.
type FilePage struct {
	Items      []*FileInfo `json:"items"`
	NextCursor *string     `json:"next_cursor"`
}

func (v FilePage) nativeUnions() []string { return []string{} }
func (v FilePage) nativeInput() any {
	input := map[string]any{}
	if v.Items != nil {
		input["items"] = v.Items
	}
	if v.NextCursor != nil {
		input["next_cursor"] = v.NextCursor
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v FilePage) Validate() error              { _, err := normalizeNative(v, lm_construct_file_page); return err }
func (v FilePage) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_file_page) }
func (v *FilePage) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_file_page)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain FilePage
	var out plain
	if _, present := canonical["items"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Items); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = FilePage(out)
	retainCanonical(v, canonical)
	return nil
}
func NewFilePage(value FilePage) (FilePage, error) {
	return callNative[FilePage](value, lm_construct_file_page)
}

// ImageGenerationRequest is a native record. Constructors, Validate, and JSON boundaries validate it.
type ImageGenerationRequest struct {
	Model      string          `json:"model"`
	Prompt     string          `json:"prompt"`
	Size       *string         `json:"size"`
	Images     []Part          `json:"images"`
	Extensions json.RawMessage `json:"extensions"`
}

func (v ImageGenerationRequest) nativeUnions() []string { return []string{} }
func (v ImageGenerationRequest) nativeInput() any {
	input := map[string]any{}
	input["model"] = v.Model
	input["prompt"] = v.Prompt
	if v.Size != nil {
		input["size"] = v.Size
	}
	if v.Images != nil {
		input["images"] = v.Images
	}
	if v.Extensions != nil {
		input["extensions"] = v.Extensions
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ImageGenerationRequest) Validate() error {
	_, err := normalizeNative(v, lm_construct_image_generation_request)
	return err
}
func (v ImageGenerationRequest) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_image_generation_request)
}
func (v *ImageGenerationRequest) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_image_generation_request)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ImageGenerationRequest
	var out plain
	if _, present := canonical["images"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Images); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ImageGenerationRequest(out)
	retainCanonical(v, canonical)
	return nil
}
func NewImageGenerationRequest(value ImageGenerationRequest) (ImageGenerationRequest, error) {
	return callNative[ImageGenerationRequest](value, lm_construct_image_generation_request)
}

// SpeechGenerationRequest is a native record. Constructors, Validate, and JSON boundaries validate it.
type SpeechGenerationRequest struct {
	Model      string          `json:"model"`
	Prompt     string          `json:"prompt"`
	Voice      *string         `json:"voice"`
	Format     *string         `json:"format"`
	Extensions json.RawMessage `json:"extensions"`
}

func (v SpeechGenerationRequest) nativeUnions() []string { return []string{} }
func (v SpeechGenerationRequest) nativeInput() any {
	input := map[string]any{}
	input["model"] = v.Model
	input["prompt"] = v.Prompt
	if v.Voice != nil {
		input["voice"] = v.Voice
	}
	if v.Format != nil {
		input["format"] = v.Format
	}
	if v.Extensions != nil {
		input["extensions"] = v.Extensions
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v SpeechGenerationRequest) Validate() error {
	_, err := normalizeNative(v, lm_construct_speech_generation_request)
	return err
}
func (v SpeechGenerationRequest) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_speech_generation_request)
}
func (v *SpeechGenerationRequest) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_speech_generation_request)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain SpeechGenerationRequest
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = SpeechGenerationRequest(out)
	retainCanonical(v, canonical)
	return nil
}
func NewSpeechGenerationRequest(value SpeechGenerationRequest) (SpeechGenerationRequest, error) {
	return callNative[SpeechGenerationRequest](value, lm_construct_speech_generation_request)
}

// VideoGenerationRequest is a native record. Constructors, Validate, and JSON boundaries validate it.
type VideoGenerationRequest struct {
	Model      string          `json:"model"`
	Prompt     string          `json:"prompt"`
	Seconds    *json.Number    `json:"seconds"`
	Images     []Part          `json:"images"`
	Extensions json.RawMessage `json:"extensions"`
}

func (v VideoGenerationRequest) nativeUnions() []string { return []string{} }
func (v VideoGenerationRequest) nativeInput() any {
	input := map[string]any{}
	input["model"] = v.Model
	input["prompt"] = v.Prompt
	if v.Seconds != nil {
		input["seconds"] = v.Seconds
	}
	if v.Images != nil {
		input["images"] = v.Images
	}
	if v.Extensions != nil {
		input["extensions"] = v.Extensions
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v VideoGenerationRequest) Validate() error {
	_, err := normalizeNative(v, lm_construct_video_generation_request)
	return err
}
func (v VideoGenerationRequest) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_video_generation_request)
}
func (v *VideoGenerationRequest) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_video_generation_request)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain VideoGenerationRequest
	var out plain
	if _, present := canonical["images"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Images); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = VideoGenerationRequest(out)
	retainCanonical(v, canonical)
	return nil
}
func NewVideoGenerationRequest(value VideoGenerationRequest) (VideoGenerationRequest, error) {
	return callNative[VideoGenerationRequest](value, lm_construct_video_generation_request)
}

// ImageGenerationResponse is a native record. Constructors, Validate, and JSON boundaries validate it.
type ImageGenerationResponse struct {
	Images       []Part          `json:"images"`
	Text         *string         `json:"text"`
	ID           *string         `json:"id"`
	Model        *string         `json:"model"`
	Usage        *Usage          `json:"usage"`
	ProviderData json.RawMessage `json:"provider_data"`
}

func (v ImageGenerationResponse) nativeUnions() []string { return []string{} }
func (v ImageGenerationResponse) nativeInput() any {
	input := map[string]any{}
	if v.Images != nil {
		input["images"] = v.Images
	}
	if v.Text != nil {
		input["text"] = v.Text
	}
	if v.ID != nil {
		input["id"] = v.ID
	}
	if v.Model != nil {
		input["model"] = v.Model
	}
	if v.Usage != nil {
		input["usage"] = v.Usage
	}
	if v.ProviderData != nil {
		input["provider_data"] = v.ProviderData
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ImageGenerationResponse) Validate() error {
	_, err := normalizeNative(v, lm_construct_image_generation_response)
	return err
}
func (v ImageGenerationResponse) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_image_generation_response)
}
func (v *ImageGenerationResponse) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_image_generation_response)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ImageGenerationResponse
	var out plain
	if _, present := canonical["images"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Images); err != nil {
			return err
		}
	}
	if _, present := canonical["usage"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Usage); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ImageGenerationResponse(out)
	retainCanonical(v, canonical)
	return nil
}
func NewImageGenerationResponse(value ImageGenerationResponse) (ImageGenerationResponse, error) {
	return callNative[ImageGenerationResponse](value, lm_construct_image_generation_response)
}

// SpeechGenerationResponse is a native record. Constructors, Validate, and JSON boundaries validate it.
type SpeechGenerationResponse struct {
	Audio        *Part           `json:"audio"`
	ID           *string         `json:"id"`
	Model        *string         `json:"model"`
	Usage        *Usage          `json:"usage"`
	ProviderData json.RawMessage `json:"provider_data"`
}

func (v SpeechGenerationResponse) nativeUnions() []string { return []string{} }
func (v SpeechGenerationResponse) nativeInput() any {
	input := map[string]any{}
	input["audio"] = v.Audio
	if v.ID != nil {
		input["id"] = v.ID
	}
	if v.Model != nil {
		input["model"] = v.Model
	}
	if v.Usage != nil {
		input["usage"] = v.Usage
	}
	if v.ProviderData != nil {
		input["provider_data"] = v.ProviderData
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v SpeechGenerationResponse) Validate() error {
	_, err := normalizeNative(v, lm_construct_speech_generation_response)
	return err
}
func (v SpeechGenerationResponse) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_speech_generation_response)
}
func (v *SpeechGenerationResponse) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_speech_generation_response)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain SpeechGenerationResponse
	var out plain
	if _, present := canonical["usage"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Usage); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = SpeechGenerationResponse(out)
	retainCanonical(v, canonical)
	return nil
}
func NewSpeechGenerationResponse(value SpeechGenerationResponse) (SpeechGenerationResponse, error) {
	return callNative[SpeechGenerationResponse](value, lm_construct_speech_generation_response)
}

type VideoJobInfoStatus string

const (
	VideoJobInfoStatusQueued    VideoJobInfoStatus = "queued"
	VideoJobInfoStatusRunning   VideoJobInfoStatus = "running"
	VideoJobInfoStatusCompleted VideoJobInfoStatus = "completed"
	VideoJobInfoStatusFailed    VideoJobInfoStatus = "failed"
	VideoJobInfoStatusCancelled VideoJobInfoStatus = "cancelled"
)

// VideoJobInfo is a native record. Constructors, Validate, and JSON boundaries validate it.
type VideoJobInfo struct {
	ID           string             `json:"id"`
	Status       VideoJobInfoStatus `json:"status"`
	Progress     *json.Number       `json:"progress"`
	CreatedAt    *string            `json:"created_at"`
	Model        *string            `json:"model"`
	ProviderData json.RawMessage    `json:"provider_data"`
}

func (v VideoJobInfo) nativeUnions() []string { return []string{} }
func (v VideoJobInfo) nativeInput() any {
	input := map[string]any{}
	input["id"] = v.ID
	input["status"] = v.Status
	if v.Progress != nil {
		input["progress"] = v.Progress
	}
	if v.CreatedAt != nil {
		input["created_at"] = v.CreatedAt
	}
	if v.Model != nil {
		input["model"] = v.Model
	}
	if v.ProviderData != nil {
		input["provider_data"] = v.ProviderData
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v VideoJobInfo) Validate() error {
	_, err := normalizeNative(v, lm_construct_video_job)
	return err
}
func (v VideoJobInfo) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_video_job) }
func (v *VideoJobInfo) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_video_job)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain VideoJobInfo
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = VideoJobInfo(out)
	retainCanonical(v, canonical)
	return nil
}
func NewVideoJobInfo(value VideoJobInfo) (VideoJobInfo, error) {
	return callNative[VideoJobInfo](value, lm_construct_video_job)
}

// LiveConfig is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveConfig struct {
	Model        string          `json:"model"`
	System       json.RawMessage `json:"system"`
	Tools        []Tool          `json:"tools"`
	Voice        *string         `json:"voice"`
	InputFormat  *AudioFormat    `json:"input_format"`
	OutputFormat *AudioFormat    `json:"output_format"`
	Extensions   json.RawMessage `json:"extensions"`
}

func (v LiveConfig) nativeUnions() []string { return []string{} }
func (v LiveConfig) nativeInput() any {
	input := map[string]any{}
	input["model"] = v.Model
	if v.System != nil {
		input["system"] = v.System
	}
	if v.Tools != nil {
		input["tools"] = v.Tools
	}
	if v.Voice != nil {
		input["voice"] = v.Voice
	}
	if v.InputFormat != nil {
		input["input_format"] = v.InputFormat
	}
	if v.OutputFormat != nil {
		input["output_format"] = v.OutputFormat
	}
	if v.Extensions != nil {
		input["extensions"] = v.Extensions
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveConfig) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_config)
	return err
}
func (v LiveConfig) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_live_config) }
func (v *LiveConfig) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_config)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveConfig
	var out plain
	if _, present := canonical["tools"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Tools); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveConfig(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveConfig(value LiveConfig) (LiveConfig, error) {
	return callNative[LiveConfig](value, lm_construct_live_config)
}

// LiveClientTurnEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveClientTurnEvent struct {
	Parts        []Part `json:"parts"`
	TurnComplete *bool  `json:"turn_complete"`
}

func (v LiveClientTurnEvent) nativeUnions() []string { return []string{"live_client_event"} }
func (v LiveClientTurnEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "turn"
	if v.Parts != nil {
		input["parts"] = v.Parts
	}
	if v.TurnComplete != nil {
		input["turn_complete"] = v.TurnComplete
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveClientTurnEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_client_turn)
	return err
}
func (v LiveClientTurnEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_client_turn)
}
func (v *LiveClientTurnEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_client_turn)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveClientTurnEvent
	var out plain
	if _, present := canonical["parts"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Parts); err != nil {
			return err
		}
	}
	if _, present := canonical["turn_complete"]; !present {
		if err := json.Unmarshal([]byte("true"), &out.TurnComplete); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveClientTurnEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveClientTurnEvent(value LiveClientTurnEvent) (LiveClientTurnEvent, error) {
	return callNative[LiveClientTurnEvent](value, lm_construct_live_client_turn)
}
func (v LiveClientTurnEvent) Kind() string       { return "turn" }
func (v LiveClientTurnEvent) isLiveClientEvent() {}

// LiveClientAudioEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveClientAudioEvent struct {
	Data      string  `json:"data"`
	MediaType *string `json:"media_type"`
}

func (v LiveClientAudioEvent) nativeUnions() []string { return []string{"live_client_event"} }
func (v LiveClientAudioEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "audio"
	input["data"] = v.Data
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveClientAudioEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_client_audio)
	return err
}
func (v LiveClientAudioEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_client_audio)
}
func (v *LiveClientAudioEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_client_audio)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveClientAudioEvent
	var out plain
	if _, present := canonical["media_type"]; !present {
		if err := json.Unmarshal([]byte("\"audio/pcm;rate=16000\""), &out.MediaType); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveClientAudioEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveClientAudioEvent(value LiveClientAudioEvent) (LiveClientAudioEvent, error) {
	return callNative[LiveClientAudioEvent](value, lm_construct_live_client_audio)
}
func (v LiveClientAudioEvent) Kind() string       { return "audio" }
func (v LiveClientAudioEvent) isLiveClientEvent() {}

// LiveClientImageEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveClientImageEvent struct {
	Data      string  `json:"data"`
	MediaType *string `json:"media_type"`
}

func (v LiveClientImageEvent) nativeUnions() []string { return []string{"live_client_event"} }
func (v LiveClientImageEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "image"
	input["data"] = v.Data
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveClientImageEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_client_image)
	return err
}
func (v LiveClientImageEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_client_image)
}
func (v *LiveClientImageEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_client_image)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveClientImageEvent
	var out plain
	if _, present := canonical["media_type"]; !present {
		if err := json.Unmarshal([]byte("\"image/jpeg\""), &out.MediaType); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveClientImageEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveClientImageEvent(value LiveClientImageEvent) (LiveClientImageEvent, error) {
	return callNative[LiveClientImageEvent](value, lm_construct_live_client_image)
}
func (v LiveClientImageEvent) Kind() string       { return "image" }
func (v LiveClientImageEvent) isLiveClientEvent() {}

// LiveClientTextEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveClientTextEvent struct {
	Text *string `json:"text"`
}

func (v LiveClientTextEvent) nativeUnions() []string { return []string{"live_client_event"} }
func (v LiveClientTextEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "text"
	if v.Text != nil {
		input["text"] = v.Text
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveClientTextEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_client_text)
	return err
}
func (v LiveClientTextEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_client_text)
}
func (v *LiveClientTextEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_client_text)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveClientTextEvent
	var out plain
	if _, present := canonical["text"]; !present {
		if err := json.Unmarshal([]byte("\"\""), &out.Text); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveClientTextEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveClientTextEvent(value LiveClientTextEvent) (LiveClientTextEvent, error) {
	return callNative[LiveClientTextEvent](value, lm_construct_live_client_text)
}
func (v LiveClientTextEvent) Kind() string       { return "text" }
func (v LiveClientTextEvent) isLiveClientEvent() {}

// LiveClientToolResultEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveClientToolResultEvent struct {
	ID      string `json:"id"`
	Content []Part `json:"content"`
}

func (v LiveClientToolResultEvent) nativeUnions() []string { return []string{"live_client_event"} }
func (v LiveClientToolResultEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "tool_result"
	input["id"] = v.ID
	if v.Content != nil {
		input["content"] = v.Content
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveClientToolResultEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_client_tool_result)
	return err
}
func (v LiveClientToolResultEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_client_tool_result)
}
func (v *LiveClientToolResultEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_client_tool_result)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveClientToolResultEvent
	var out plain
	if _, present := canonical["content"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Content); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveClientToolResultEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveClientToolResultEvent(value LiveClientToolResultEvent) (LiveClientToolResultEvent, error) {
	return callNative[LiveClientToolResultEvent](value, lm_construct_live_client_tool_result)
}
func (v LiveClientToolResultEvent) Kind() string       { return "tool_result" }
func (v LiveClientToolResultEvent) isLiveClientEvent() {}

// LiveClientInterruptEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveClientInterruptEvent struct {
}

func (v LiveClientInterruptEvent) nativeUnions() []string { return []string{"live_client_event"} }
func (v LiveClientInterruptEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "interrupt"
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveClientInterruptEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_client_interrupt)
	return err
}
func (v LiveClientInterruptEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_client_interrupt)
}
func (v *LiveClientInterruptEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_client_interrupt)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveClientInterruptEvent
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveClientInterruptEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveClientInterruptEvent(value LiveClientInterruptEvent) (LiveClientInterruptEvent, error) {
	return callNative[LiveClientInterruptEvent](value, lm_construct_live_client_interrupt)
}
func (v LiveClientInterruptEvent) Kind() string       { return "interrupt" }
func (v LiveClientInterruptEvent) isLiveClientEvent() {}

// LiveClientEndAudioEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveClientEndAudioEvent struct {
}

func (v LiveClientEndAudioEvent) nativeUnions() []string { return []string{"live_client_event"} }
func (v LiveClientEndAudioEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "end_audio"
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveClientEndAudioEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_client_end_audio)
	return err
}
func (v LiveClientEndAudioEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_client_end_audio)
}
func (v *LiveClientEndAudioEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_client_end_audio)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveClientEndAudioEvent
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveClientEndAudioEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveClientEndAudioEvent(value LiveClientEndAudioEvent) (LiveClientEndAudioEvent, error) {
	return callNative[LiveClientEndAudioEvent](value, lm_construct_live_client_end_audio)
}
func (v LiveClientEndAudioEvent) Kind() string       { return "end_audio" }
func (v LiveClientEndAudioEvent) isLiveClientEvent() {}

// LiveServerAudioEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveServerAudioEvent struct {
	Data      string  `json:"data"`
	MediaType *string `json:"media_type"`
}

func (v LiveServerAudioEvent) nativeUnions() []string { return []string{"live_server_event"} }
func (v LiveServerAudioEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "audio"
	input["data"] = v.Data
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveServerAudioEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_server_audio)
	return err
}
func (v LiveServerAudioEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_server_audio)
}
func (v *LiveServerAudioEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_server_audio)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveServerAudioEvent
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveServerAudioEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveServerAudioEvent(value LiveServerAudioEvent) (LiveServerAudioEvent, error) {
	return callNative[LiveServerAudioEvent](value, lm_construct_live_server_audio)
}
func (v LiveServerAudioEvent) Kind() string       { return "audio" }
func (v LiveServerAudioEvent) isLiveServerEvent() {}

// LiveServerTextEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveServerTextEvent struct {
	Text *string `json:"text"`
}

func (v LiveServerTextEvent) nativeUnions() []string { return []string{"live_server_event"} }
func (v LiveServerTextEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "text"
	if v.Text != nil {
		input["text"] = v.Text
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveServerTextEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_server_text)
	return err
}
func (v LiveServerTextEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_server_text)
}
func (v *LiveServerTextEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_server_text)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveServerTextEvent
	var out plain
	if _, present := canonical["text"]; !present {
		if err := json.Unmarshal([]byte("\"\""), &out.Text); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveServerTextEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveServerTextEvent(value LiveServerTextEvent) (LiveServerTextEvent, error) {
	return callNative[LiveServerTextEvent](value, lm_construct_live_server_text)
}
func (v LiveServerTextEvent) Kind() string       { return "text" }
func (v LiveServerTextEvent) isLiveServerEvent() {}

// LiveServerToolCallEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveServerToolCallEvent struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

func (v LiveServerToolCallEvent) nativeUnions() []string { return []string{"live_server_event"} }
func (v LiveServerToolCallEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "tool_call"
	input["id"] = v.ID
	input["name"] = v.Name
	if v.Input != nil {
		input["input"] = v.Input
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveServerToolCallEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_server_tool_call)
	return err
}
func (v LiveServerToolCallEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_server_tool_call)
}
func (v *LiveServerToolCallEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_server_tool_call)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveServerToolCallEvent
	var out plain
	if _, present := canonical["input"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Input); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveServerToolCallEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveServerToolCallEvent(value LiveServerToolCallEvent) (LiveServerToolCallEvent, error) {
	return callNative[LiveServerToolCallEvent](value, lm_construct_live_server_tool_call)
}
func (v LiveServerToolCallEvent) Kind() string       { return "tool_call" }
func (v LiveServerToolCallEvent) isLiveServerEvent() {}

// LiveServerToolCallDeltaEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveServerToolCallDeltaEvent struct {
	ID         *string `json:"id"`
	Name       *string `json:"name"`
	InputDelta *string `json:"input_delta"`
}

func (v LiveServerToolCallDeltaEvent) nativeUnions() []string { return []string{"live_server_event"} }
func (v LiveServerToolCallDeltaEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "tool_call_delta"
	if v.ID != nil {
		input["id"] = v.ID
	}
	if v.Name != nil {
		input["name"] = v.Name
	}
	if v.InputDelta != nil {
		input["input_delta"] = v.InputDelta
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveServerToolCallDeltaEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_server_tool_call_delta)
	return err
}
func (v LiveServerToolCallDeltaEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_server_tool_call_delta)
}
func (v *LiveServerToolCallDeltaEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_server_tool_call_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveServerToolCallDeltaEvent
	var out plain
	if _, present := canonical["input_delta"]; !present {
		if err := json.Unmarshal([]byte("\"\""), &out.InputDelta); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveServerToolCallDeltaEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveServerToolCallDeltaEvent(value LiveServerToolCallDeltaEvent) (LiveServerToolCallDeltaEvent, error) {
	return callNative[LiveServerToolCallDeltaEvent](value, lm_construct_live_server_tool_call_delta)
}
func (v LiveServerToolCallDeltaEvent) Kind() string       { return "tool_call_delta" }
func (v LiveServerToolCallDeltaEvent) isLiveServerEvent() {}

// LiveServerInterruptedEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveServerInterruptedEvent struct {
}

func (v LiveServerInterruptedEvent) nativeUnions() []string { return []string{"live_server_event"} }
func (v LiveServerInterruptedEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "interrupted"
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveServerInterruptedEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_server_interrupted)
	return err
}
func (v LiveServerInterruptedEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_server_interrupted)
}
func (v *LiveServerInterruptedEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_server_interrupted)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveServerInterruptedEvent
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveServerInterruptedEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveServerInterruptedEvent(value LiveServerInterruptedEvent) (LiveServerInterruptedEvent, error) {
	return callNative[LiveServerInterruptedEvent](value, lm_construct_live_server_interrupted)
}
func (v LiveServerInterruptedEvent) Kind() string       { return "interrupted" }
func (v LiveServerInterruptedEvent) isLiveServerEvent() {}

// LiveServerTurnEndEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveServerTurnEndEvent struct {
	Usage *Usage `json:"usage"`
}

func (v LiveServerTurnEndEvent) nativeUnions() []string { return []string{"live_server_event"} }
func (v LiveServerTurnEndEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "turn_end"
	if v.Usage != nil {
		input["usage"] = v.Usage
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveServerTurnEndEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_server_turn_end)
	return err
}
func (v LiveServerTurnEndEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_server_turn_end)
}
func (v *LiveServerTurnEndEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_server_turn_end)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveServerTurnEndEvent
	var out plain
	if _, present := canonical["usage"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Usage); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveServerTurnEndEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveServerTurnEndEvent(value LiveServerTurnEndEvent) (LiveServerTurnEndEvent, error) {
	return callNative[LiveServerTurnEndEvent](value, lm_construct_live_server_turn_end)
}
func (v LiveServerTurnEndEvent) Kind() string       { return "turn_end" }
func (v LiveServerTurnEndEvent) isLiveServerEvent() {}

// LiveServerUsageEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveServerUsageEvent struct {
	Usage *Usage `json:"usage"`
}

func (v LiveServerUsageEvent) nativeUnions() []string { return []string{"live_server_event"} }
func (v LiveServerUsageEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "usage"
	if v.Usage != nil {
		input["usage"] = v.Usage
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveServerUsageEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_server_usage)
	return err
}
func (v LiveServerUsageEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_server_usage)
}
func (v *LiveServerUsageEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_server_usage)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveServerUsageEvent
	var out plain
	if _, present := canonical["usage"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Usage); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveServerUsageEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveServerUsageEvent(value LiveServerUsageEvent) (LiveServerUsageEvent, error) {
	return callNative[LiveServerUsageEvent](value, lm_construct_live_server_usage)
}
func (v LiveServerUsageEvent) Kind() string       { return "usage" }
func (v LiveServerUsageEvent) isLiveServerEvent() {}

// LiveServerErrorEvent is a native record. Constructors, Validate, and JSON boundaries validate it.
type LiveServerErrorEvent struct {
	Error *ErrorDetail `json:"error"`
}

func (v LiveServerErrorEvent) nativeUnions() []string { return []string{"live_server_event"} }
func (v LiveServerErrorEvent) nativeInput() any {
	input := map[string]any{}
	input["type"] = "error"
	input["error"] = v.Error
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v LiveServerErrorEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_server_error)
	return err
}
func (v LiveServerErrorEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_server_error)
}
func (v *LiveServerErrorEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_server_error)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain LiveServerErrorEvent
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = LiveServerErrorEvent(out)
	retainCanonical(v, canonical)
	return nil
}
func NewLiveServerErrorEvent(value LiveServerErrorEvent) (LiveServerErrorEvent, error) {
	return callNative[LiveServerErrorEvent](value, lm_construct_live_server_error)
}
func (v LiveServerErrorEvent) Kind() string       { return "error" }
func (v LiveServerErrorEvent) isLiveServerEvent() {}

// PricingTier is a native record. Constructors, Validate, and JSON boundaries validate it.
type PricingTier struct {
	AboveInputTokens     json.Number `json:"above_input_tokens"`
	InputPerMillion      *float64    `json:"input_per_million"`
	OutputPerMillion     *float64    `json:"output_per_million"`
	CacheReadPerMillion  *float64    `json:"cache_read_per_million"`
	CacheWritePerMillion *float64    `json:"cache_write_per_million"`
}

func (v PricingTier) nativeUnions() []string { return []string{} }
func (v PricingTier) nativeInput() any {
	input := map[string]any{}
	input["above_input_tokens"] = v.AboveInputTokens
	if v.InputPerMillion != nil {
		input["input_per_million"] = v.InputPerMillion
	}
	if v.OutputPerMillion != nil {
		input["output_per_million"] = v.OutputPerMillion
	}
	if v.CacheReadPerMillion != nil {
		input["cache_read_per_million"] = v.CacheReadPerMillion
	}
	if v.CacheWritePerMillion != nil {
		input["cache_write_per_million"] = v.CacheWritePerMillion
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v PricingTier) Validate() error {
	_, err := normalizeNative(v, lm_construct_pricing_tier)
	return err
}
func (v PricingTier) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_pricing_tier)
}
func (v *PricingTier) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_pricing_tier)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain PricingTier
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = PricingTier(out)
	retainCanonical(v, canonical)
	return nil
}
func NewPricingTier(value PricingTier) (PricingTier, error) {
	return callNative[PricingTier](value, lm_construct_pricing_tier)
}

// InferencePricing is a native record. Constructors, Validate, and JSON boundaries validate it.
type InferencePricing struct {
	InputPerMillion      *float64        `json:"input_per_million"`
	OutputPerMillion     *float64        `json:"output_per_million"`
	CacheReadPerMillion  *float64        `json:"cache_read_per_million"`
	CacheWritePerMillion *float64        `json:"cache_write_per_million"`
	Currency             *string         `json:"currency"`
	Dimensions           json.RawMessage `json:"dimensions"`
	Tiers                []*PricingTier  `json:"tiers"`
}

func (v InferencePricing) nativeUnions() []string { return []string{} }
func (v InferencePricing) nativeInput() any {
	input := map[string]any{}
	if v.InputPerMillion != nil {
		input["input_per_million"] = v.InputPerMillion
	}
	if v.OutputPerMillion != nil {
		input["output_per_million"] = v.OutputPerMillion
	}
	if v.CacheReadPerMillion != nil {
		input["cache_read_per_million"] = v.CacheReadPerMillion
	}
	if v.CacheWritePerMillion != nil {
		input["cache_write_per_million"] = v.CacheWritePerMillion
	}
	if v.Currency != nil {
		input["currency"] = v.Currency
	}
	if v.Dimensions != nil {
		input["dimensions"] = v.Dimensions
	}
	if v.Tiers != nil {
		input["tiers"] = v.Tiers
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v InferencePricing) Validate() error {
	_, err := normalizeNative(v, lm_construct_inference_pricing)
	return err
}
func (v InferencePricing) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_inference_pricing)
}
func (v *InferencePricing) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_inference_pricing)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain InferencePricing
	var out plain
	if _, present := canonical["currency"]; !present {
		if err := json.Unmarshal([]byte("\"USD\""), &out.Currency); err != nil {
			return err
		}
	}
	if _, present := canonical["tiers"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Tiers); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = InferencePricing(out)
	retainCanonical(v, canonical)
	return nil
}
func NewInferencePricing(value InferencePricing) (InferencePricing, error) {
	return callNative[InferencePricing](value, lm_construct_inference_pricing)
}

// InferenceModelInfo is a native record. Constructors, Validate, and JSON boundaries validate it.
type InferenceModelInfo struct {
	InputModalities   []string          `json:"input_modalities"`
	OutputModalities  []string          `json:"output_modalities"`
	ContextWindow     *json.Number      `json:"context_window"`
	MaxOutputTokens   *json.Number      `json:"max_output_tokens"`
	SupportsReasoning *bool             `json:"supports_reasoning"`
	ReasoningEfforts  []string          `json:"reasoning_efforts"`
	Pricing           *InferencePricing `json:"pricing"`
	Extensions        json.RawMessage   `json:"extensions"`
}

func (v InferenceModelInfo) nativeUnions() []string { return []string{} }
func (v InferenceModelInfo) nativeInput() any {
	input := map[string]any{}
	if v.InputModalities != nil {
		input["input_modalities"] = v.InputModalities
	}
	if v.OutputModalities != nil {
		input["output_modalities"] = v.OutputModalities
	}
	if v.ContextWindow != nil {
		input["context_window"] = v.ContextWindow
	}
	if v.MaxOutputTokens != nil {
		input["max_output_tokens"] = v.MaxOutputTokens
	}
	if v.SupportsReasoning != nil {
		input["supports_reasoning"] = v.SupportsReasoning
	}
	if v.ReasoningEfforts != nil {
		input["reasoning_efforts"] = v.ReasoningEfforts
	}
	if v.Pricing != nil {
		input["pricing"] = v.Pricing
	}
	if v.Extensions != nil {
		input["extensions"] = v.Extensions
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v InferenceModelInfo) Validate() error {
	_, err := normalizeNative(v, lm_construct_inference_model_info)
	return err
}
func (v InferenceModelInfo) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_inference_model_info)
}
func (v *InferenceModelInfo) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_inference_model_info)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain InferenceModelInfo
	var out plain
	if _, present := canonical["input_modalities"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.InputModalities); err != nil {
			return err
		}
	}
	if _, present := canonical["output_modalities"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.OutputModalities); err != nil {
			return err
		}
	}
	if _, present := canonical["supports_reasoning"]; !present {
		if err := json.Unmarshal([]byte("false"), &out.SupportsReasoning); err != nil {
			return err
		}
	}
	if _, present := canonical["reasoning_efforts"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.ReasoningEfforts); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = InferenceModelInfo(out)
	retainCanonical(v, canonical)
	return nil
}
func NewInferenceModelInfo(value InferenceModelInfo) (InferenceModelInfo, error) {
	return callNative[InferenceModelInfo](value, lm_construct_inference_model_info)
}

// ModelOrigin is a native record. Constructors, Validate, and JSON boundaries validate it.
type ModelOrigin struct {
	Type         *string         `json:"type"`
	ID           *string         `json:"id"`
	BaseModel    *string         `json:"base_model"`
	ProviderData json.RawMessage `json:"provider_data"`
}

func (v ModelOrigin) nativeUnions() []string { return []string{} }
func (v ModelOrigin) nativeInput() any {
	input := map[string]any{}
	if v.Type != nil {
		input["type"] = v.Type
	}
	if v.ID != nil {
		input["id"] = v.ID
	}
	if v.BaseModel != nil {
		input["base_model"] = v.BaseModel
	}
	if v.ProviderData != nil {
		input["provider_data"] = v.ProviderData
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ModelOrigin) Validate() error {
	_, err := normalizeNative(v, lm_construct_model_origin)
	return err
}
func (v ModelOrigin) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_model_origin)
}
func (v *ModelOrigin) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_model_origin)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ModelOrigin
	var out plain
	if _, present := canonical["type"]; !present {
		if err := json.Unmarshal([]byte("\"provider\""), &out.Type); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ModelOrigin(out)
	retainCanonical(v, canonical)
	return nil
}
func NewModelOrigin(value ModelOrigin) (ModelOrigin, error) {
	return callNative[ModelOrigin](value, lm_construct_model_origin)
}

// ModelInfo is a native record. Constructors, Validate, and JSON boundaries validate it.
type ModelInfo struct {
	ID         string              `json:"id"`
	Provider   string              `json:"provider"`
	APIFamily  string              `json:"api_family"`
	Aliases    []string            `json:"aliases"`
	Origin     *ModelOrigin        `json:"origin"`
	Inference  *InferenceModelInfo `json:"inference"`
	Extensions json.RawMessage     `json:"extensions"`
	Compat     any                 `json:"-"`
}

func (v ModelInfo) nativeUnions() []string { return []string{} }
func (v ModelInfo) nativeInput() any {
	input := map[string]any{}
	input["id"] = v.ID
	input["provider"] = v.Provider
	input["api_family"] = v.APIFamily
	if v.Aliases != nil {
		input["aliases"] = v.Aliases
	}
	if v.Origin != nil {
		input["origin"] = v.Origin
	}
	if v.Inference != nil {
		input["inference"] = v.Inference
	}
	if v.Extensions != nil {
		input["extensions"] = v.Extensions
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v ModelInfo) Validate() error {
	_, err := normalizeNative(v, lm_construct_model_info)
	return err
}
func (v ModelInfo) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_model_info) }
func (v *ModelInfo) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_model_info)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain ModelInfo
	var out plain
	if _, present := canonical["aliases"]; !present {
		if err := json.Unmarshal([]byte("[]"), &out.Aliases); err != nil {
			return err
		}
	}
	if _, present := canonical["origin"]; !present {
		if err := json.Unmarshal([]byte("{}"), &out.Origin); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = ModelInfo(out)
	retainCanonical(v, canonical)
	return nil
}
func NewModelInfo(value ModelInfo) (ModelInfo, error) {
	out, err := callNative[ModelInfo](value, lm_construct_model_info)
	if err != nil {
		return out, err
	}
	out.Compat = value.Compat
	return out, nil
}

// FileUploadRequest is a native record. Constructors, Validate, and JSON boundaries validate it.
type FileUploadRequest struct {
	Filename   string          `json:"filename"`
	BytesData  []byte          `json:"bytes_data"`
	MediaType  *string         `json:"media_type"`
	Extensions json.RawMessage `json:"extensions"`
	Path       *string         `json:"path"`
}

func (v FileUploadRequest) nativeUnions() []string { return []string{} }
func (v FileUploadRequest) nativeInput() any {
	input := map[string]any{}
	input["filename"] = v.Filename
	if v.BytesData != nil {
		input["bytes_data"] = v.BytesData
	}
	if v.MediaType != nil {
		input["media_type"] = v.MediaType
	}
	if v.Extensions != nil {
		input["extensions"] = v.Extensions
	}
	if v.Path != nil {
		input["path"] = v.Path
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v FileUploadRequest) Validate() error {
	_, err := normalizeNative(v, lm_construct_file_upload_request)
	return err
}
func (v FileUploadRequest) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_file_upload_request)
}
func (v *FileUploadRequest) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_file_upload_request)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain FileUploadRequest
	var out plain
	if _, present := canonical["media_type"]; !present {
		if err := json.Unmarshal([]byte("\"application/octet-stream\""), &out.MediaType); err != nil {
			return err
		}
	}
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = FileUploadRequest(out)
	retainCanonical(v, canonical)
	return nil
}
func NewFileUploadRequest(value FileUploadRequest) (FileUploadRequest, error) {
	return callNative[FileUploadRequest](value, lm_construct_file_upload_request)
}

// APIKey is a native record. Constructors, Validate, and JSON boundaries validate it.
type APIKey struct {
	Value string `json:"value"`
}

func (v APIKey) nativeUnions() []string { return []string{"credential"} }
func (v APIKey) nativeInput() any {
	input := map[string]any{}
	input["kind"] = "api_key"
	input["value"] = v.Value
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v APIKey) Validate() error {
	_, err := normalizeNative(v, lm_construct_api_key_credential)
	return err
}
func (v APIKey) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_api_key_credential)
}
func (v *APIKey) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_api_key_credential)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain APIKey
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = APIKey(out)
	retainCanonical(v, canonical)
	return nil
}
func NewAPIKey(value APIKey) (APIKey, error) {
	return callNative[APIKey](value, lm_construct_api_key_credential)
}
func (v APIKey) Kind() string     { return "api_key" }
func (v APIKey) isCredential()    {}
func (v APIKey) String() string   { return "APIKey(<redacted>)" }
func (v APIKey) GoString() string { return v.String() }

// BearerToken is a native record. Constructors, Validate, and JSON boundaries validate it.
type BearerToken struct {
	Value     string     `json:"value"`
	ExpiresAt *time.Time `json:"expires_at"`
}

func (v BearerToken) nativeUnions() []string { return []string{"credential"} }
func (v BearerToken) nativeInput() any {
	input := map[string]any{}
	input["kind"] = "bearer_token"
	input["value"] = v.Value
	if v.ExpiresAt != nil {
		input["expires_at"] = v.ExpiresAt
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v BearerToken) Validate() error {
	_, err := normalizeNative(v, lm_construct_bearer_credential)
	return err
}
func (v BearerToken) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_bearer_credential)
}
func (v *BearerToken) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_bearer_credential)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain BearerToken
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = BearerToken(out)
	retainCanonical(v, canonical)
	return nil
}
func NewBearerToken(value BearerToken) (BearerToken, error) {
	return callNative[BearerToken](value, lm_construct_bearer_credential)
}
func (v BearerToken) Kind() string     { return "bearer_token" }
func (v BearerToken) isCredential()    {}
func (v BearerToken) String() string   { return "BearerToken(<redacted>)" }
func (v BearerToken) GoString() string { return v.String() }

// AWSCredentials is a native record. Constructors, Validate, and JSON boundaries validate it.
type AWSCredentials struct {
	AccessKeyID     string     `json:"access_key_id"`
	SecretAccessKey string     `json:"secret_access_key"`
	SessionToken    *string    `json:"session_token"`
	ExpiresAt       *time.Time `json:"expires_at"`
}

func (v AWSCredentials) nativeUnions() []string { return []string{"credential"} }
func (v AWSCredentials) nativeInput() any {
	input := map[string]any{}
	input["kind"] = "aws"
	input["access_key_id"] = v.AccessKeyID
	input["secret_access_key"] = v.SecretAccessKey
	if v.SessionToken != nil {
		input["session_token"] = v.SessionToken
	}
	if v.ExpiresAt != nil {
		input["expires_at"] = v.ExpiresAt
	}
	return input
}

// Validate checks constructor invariants without changing the record or hydrating defaults.
func (v AWSCredentials) Validate() error {
	_, err := normalizeNative(v, lm_construct_aws_credential)
	return err
}
func (v AWSCredentials) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_aws_credential)
}
func (v *AWSCredentials) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_aws_credential)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	type plain AWSCredentials
	var out plain
	if err = json.Unmarshal(wire, &out); err != nil {
		return err
	}
	*v = AWSCredentials(out)
	retainCanonical(v, canonical)
	return nil
}
func NewAWSCredentials(value AWSCredentials) (AWSCredentials, error) {
	return callNative[AWSCredentials](value, lm_construct_aws_credential)
}
func (v AWSCredentials) Kind() string     { return "aws" }
func (v AWSCredentials) isCredential()    {}
func (v AWSCredentials) String() string   { return "AWSCredentials(<redacted>)" }
func (v AWSCredentials) GoString() string { return v.String() }
func nativeToolVariants() []nativeVariant {
	return []nativeVariant{
		{"builtin", BuiltinTool{}},
		{"function", FunctionTool{}},
	}
}

// Tool is a closed canonical sum. Value returns its concrete variant.
type ToolValue interface {
	json.Marshaler
	isTool()
	Kind() string
}
type Tool struct{ value ToolValue }

func (v Tool) nativeUnions() []string     { return []string{"tool"} }
func (v Tool) nativeInput() any           { return v.value }
func (v *Tool) retainCanonical(value any) { retainCanonical(v.value, value) }
func (v Tool) Value() ToolValue           { return v.value }
func (v Tool) Kind() string {
	if v.value == nil {
		return ""
	}
	return v.value.Kind()
}

// Validate checks the current variant through shared constructor invariants.
func (v Tool) Validate() error              { _, err := normalizeNative(v, lm_construct_tool); return err }
func (v Tool) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_tool) }
func (v *Tool) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_tool)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	var value ToolValue
	switch rt_field(canonical, "type") {
	case "builtin":
		value = new(BuiltinTool)
	case "function":
		value = new(FunctionTool)
	default:
		return &ValidationError{"ValueError", "unknown normalized variant"}
	}
	if err = json.Unmarshal(wire, value); err != nil {
		return err
	}
	v.value = value
	retainCanonical(value, canonical)
	return nil
}
func NewTool(value ToolValue) (Tool, error) { return callNative[Tool](value, lm_construct_tool) }
func nativePartVariants() []nativeVariant {
	return []nativeVariant{
		{"text", TextPart{}},
		{"thinking", ThinkingPart{}},
		{"refusal", RefusalPart{}},
		{"citation", CitationPart{}},
		{"image", ImagePart{}},
		{"audio", AudioPart{}},
		{"video", VideoPart{}},
		{"document", DocumentPart{}},
		{"binary", BinaryPart{}},
		{"tool_call", ToolCallPart{}},
		{"tool_result", ToolResultPart{}},
		{"data", DataPart{}},
	}
}

// Part is a closed canonical sum. Value returns its concrete variant.
type PartValue interface {
	json.Marshaler
	isPart()
	Kind() string
}
type Part struct{ value PartValue }

func (v Part) nativeUnions() []string     { return []string{"part"} }
func (v Part) nativeInput() any           { return v.value }
func (v *Part) retainCanonical(value any) { retainCanonical(v.value, value) }
func (v Part) Value() PartValue           { return v.value }
func (v Part) Kind() string {
	if v.value == nil {
		return ""
	}
	return v.value.Kind()
}

// Validate checks the current variant through shared constructor invariants.
func (v Part) Validate() error              { _, err := normalizeNative(v, lm_construct_part); return err }
func (v Part) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_part) }
func (v *Part) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_part)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	var value PartValue
	switch rt_field(canonical, "type") {
	case "text":
		value = new(TextPart)
	case "thinking":
		value = new(ThinkingPart)
	case "refusal":
		value = new(RefusalPart)
	case "citation":
		value = new(CitationPart)
	case "image":
		value = new(ImagePart)
	case "audio":
		value = new(AudioPart)
	case "video":
		value = new(VideoPart)
	case "document":
		value = new(DocumentPart)
	case "binary":
		value = new(BinaryPart)
	case "tool_call":
		value = new(ToolCallPart)
	case "tool_result":
		value = new(ToolResultPart)
	case "data":
		value = new(DataPart)
	default:
		return &ValidationError{"ValueError", "unknown normalized variant"}
	}
	if err = json.Unmarshal(wire, value); err != nil {
		return err
	}
	v.value = value
	retainCanonical(value, canonical)
	return nil
}
func NewPart(value PartValue) (Part, error) { return callNative[Part](value, lm_construct_part) }
func nativeDeltaVariants() []nativeVariant {
	return []nativeVariant{
		{"text", TextDelta{}},
		{"thinking", ThinkingDelta{}},
		{"audio", AudioDelta{}},
		{"image", ImageDelta{}},
		{"tool_call", ToolCallDelta{}},
		{"citation", CitationDelta{}},
		{"continuation", ContinuationDelta{}},
	}
}

// Delta is a closed canonical sum. Value returns its concrete variant.
type DeltaValue interface {
	json.Marshaler
	isDelta()
	Kind() string
}
type Delta struct{ value DeltaValue }

func (v Delta) nativeUnions() []string     { return []string{"delta"} }
func (v Delta) nativeInput() any           { return v.value }
func (v *Delta) retainCanonical(value any) { retainCanonical(v.value, value) }
func (v Delta) Value() DeltaValue          { return v.value }
func (v Delta) Kind() string {
	if v.value == nil {
		return ""
	}
	return v.value.Kind()
}

// Validate checks the current variant through shared constructor invariants.
func (v Delta) Validate() error              { _, err := normalizeNative(v, lm_construct_delta); return err }
func (v Delta) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_delta) }
func (v *Delta) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_delta)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	var value DeltaValue
	switch rt_field(canonical, "type") {
	case "text":
		value = new(TextDelta)
	case "thinking":
		value = new(ThinkingDelta)
	case "audio":
		value = new(AudioDelta)
	case "image":
		value = new(ImageDelta)
	case "tool_call":
		value = new(ToolCallDelta)
	case "citation":
		value = new(CitationDelta)
	case "continuation":
		value = new(ContinuationDelta)
	default:
		return &ValidationError{"ValueError", "unknown normalized variant"}
	}
	if err = json.Unmarshal(wire, value); err != nil {
		return err
	}
	v.value = value
	retainCanonical(value, canonical)
	return nil
}
func NewDelta(value DeltaValue) (Delta, error) { return callNative[Delta](value, lm_construct_delta) }
func nativeStreamEventVariants() []nativeVariant {
	return []nativeVariant{
		{"start", StreamStartEvent{}},
		{"delta", StreamDeltaEvent{}},
		{"end", StreamEndEvent{}},
		{"error", StreamErrorEvent{}},
	}
}

// StreamEvent is a closed canonical sum. Value returns its concrete variant.
type StreamEventValue interface {
	json.Marshaler
	isStreamEvent()
	Kind() string
}
type StreamEvent struct{ value StreamEventValue }

func (v StreamEvent) nativeUnions() []string     { return []string{"stream_event"} }
func (v StreamEvent) nativeInput() any           { return v.value }
func (v *StreamEvent) retainCanonical(value any) { retainCanonical(v.value, value) }
func (v StreamEvent) Value() StreamEventValue    { return v.value }
func (v StreamEvent) Kind() string {
	if v.value == nil {
		return ""
	}
	return v.value.Kind()
}

// Validate checks the current variant through shared constructor invariants.
func (v StreamEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_stream_event)
	return err
}
func (v StreamEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_stream_event)
}
func (v *StreamEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_stream_event)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	var value StreamEventValue
	switch rt_field(canonical, "type") {
	case "start":
		value = new(StreamStartEvent)
	case "delta":
		value = new(StreamDeltaEvent)
	case "end":
		value = new(StreamEndEvent)
	case "error":
		value = new(StreamErrorEvent)
	default:
		return &ValidationError{"ValueError", "unknown normalized variant"}
	}
	if err = json.Unmarshal(wire, value); err != nil {
		return err
	}
	v.value = value
	retainCanonical(value, canonical)
	return nil
}
func NewStreamEvent(value StreamEventValue) (StreamEvent, error) {
	return callNative[StreamEvent](value, lm_construct_stream_event)
}
func nativeLiveClientEventVariants() []nativeVariant {
	return []nativeVariant{
		{"turn", LiveClientTurnEvent{}},
		{"audio", LiveClientAudioEvent{}},
		{"image", LiveClientImageEvent{}},
		{"text", LiveClientTextEvent{}},
		{"tool_result", LiveClientToolResultEvent{}},
		{"interrupt", LiveClientInterruptEvent{}},
		{"end_audio", LiveClientEndAudioEvent{}},
	}
}

// LiveClientEvent is a closed canonical sum. Value returns its concrete variant.
type LiveClientEventValue interface {
	json.Marshaler
	isLiveClientEvent()
	Kind() string
}
type LiveClientEvent struct{ value LiveClientEventValue }

func (v LiveClientEvent) nativeUnions() []string      { return []string{"live_client_event"} }
func (v LiveClientEvent) nativeInput() any            { return v.value }
func (v *LiveClientEvent) retainCanonical(value any)  { retainCanonical(v.value, value) }
func (v LiveClientEvent) Value() LiveClientEventValue { return v.value }
func (v LiveClientEvent) Kind() string {
	if v.value == nil {
		return ""
	}
	return v.value.Kind()
}

// Validate checks the current variant through shared constructor invariants.
func (v LiveClientEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_client_event)
	return err
}
func (v LiveClientEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_client_event)
}
func (v *LiveClientEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_client_event)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	var value LiveClientEventValue
	switch rt_field(canonical, "type") {
	case "turn":
		value = new(LiveClientTurnEvent)
	case "audio":
		value = new(LiveClientAudioEvent)
	case "image":
		value = new(LiveClientImageEvent)
	case "text":
		value = new(LiveClientTextEvent)
	case "tool_result":
		value = new(LiveClientToolResultEvent)
	case "interrupt":
		value = new(LiveClientInterruptEvent)
	case "end_audio":
		value = new(LiveClientEndAudioEvent)
	default:
		return &ValidationError{"ValueError", "unknown normalized variant"}
	}
	if err = json.Unmarshal(wire, value); err != nil {
		return err
	}
	v.value = value
	retainCanonical(value, canonical)
	return nil
}
func NewLiveClientEvent(value LiveClientEventValue) (LiveClientEvent, error) {
	return callNative[LiveClientEvent](value, lm_construct_live_client_event)
}
func nativeLiveServerEventVariants() []nativeVariant {
	return []nativeVariant{
		{"audio", LiveServerAudioEvent{}},
		{"text", LiveServerTextEvent{}},
		{"tool_call", LiveServerToolCallEvent{}},
		{"tool_call_delta", LiveServerToolCallDeltaEvent{}},
		{"interrupted", LiveServerInterruptedEvent{}},
		{"turn_end", LiveServerTurnEndEvent{}},
		{"usage", LiveServerUsageEvent{}},
		{"error", LiveServerErrorEvent{}},
	}
}

// LiveServerEvent is a closed canonical sum. Value returns its concrete variant.
type LiveServerEventValue interface {
	json.Marshaler
	isLiveServerEvent()
	Kind() string
}
type LiveServerEvent struct{ value LiveServerEventValue }

func (v LiveServerEvent) nativeUnions() []string      { return []string{"live_server_event"} }
func (v LiveServerEvent) nativeInput() any            { return v.value }
func (v *LiveServerEvent) retainCanonical(value any)  { retainCanonical(v.value, value) }
func (v LiveServerEvent) Value() LiveServerEventValue { return v.value }
func (v LiveServerEvent) Kind() string {
	if v.value == nil {
		return ""
	}
	return v.value.Kind()
}

// Validate checks the current variant through shared constructor invariants.
func (v LiveServerEvent) Validate() error {
	_, err := normalizeNative(v, lm_construct_live_server_event)
	return err
}
func (v LiveServerEvent) MarshalJSON() ([]byte, error) {
	return marshalRecord(v, lm_serialize_live_server_event)
}
func (v *LiveServerEvent) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_live_server_event)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	var value LiveServerEventValue
	switch rt_field(canonical, "type") {
	case "audio":
		value = new(LiveServerAudioEvent)
	case "text":
		value = new(LiveServerTextEvent)
	case "tool_call":
		value = new(LiveServerToolCallEvent)
	case "tool_call_delta":
		value = new(LiveServerToolCallDeltaEvent)
	case "interrupted":
		value = new(LiveServerInterruptedEvent)
	case "turn_end":
		value = new(LiveServerTurnEndEvent)
	case "usage":
		value = new(LiveServerUsageEvent)
	case "error":
		value = new(LiveServerErrorEvent)
	default:
		return &ValidationError{"ValueError", "unknown normalized variant"}
	}
	if err = json.Unmarshal(wire, value); err != nil {
		return err
	}
	v.value = value
	retainCanonical(value, canonical)
	return nil
}
func NewLiveServerEvent(value LiveServerEventValue) (LiveServerEvent, error) {
	return callNative[LiveServerEvent](value, lm_construct_live_server_event)
}
func nativeCredentialVariants() []nativeVariant {
	return []nativeVariant{
		{"api_key", APIKey{}},
		{"bearer_token", BearerToken{}},
		{"aws", AWSCredentials{}},
	}
}

// Credential is a closed canonical sum. Value returns its concrete variant.
type CredentialValue interface {
	json.Marshaler
	isCredential()
	Kind() string
}
type Credential struct{ value CredentialValue }

func (v Credential) nativeUnions() []string     { return []string{"credential"} }
func (v Credential) nativeInput() any           { return v.value }
func (v *Credential) retainCanonical(value any) { retainCanonical(v.value, value) }
func (v Credential) Value() CredentialValue     { return v.value }
func (v Credential) Kind() string {
	if v.value == nil {
		return ""
	}
	return v.value.Kind()
}

// Validate checks the current variant through shared constructor invariants.
func (v Credential) Validate() error {
	_, err := normalizeNative(v, lm_construct_credential)
	return err
}
func (v Credential) MarshalJSON() ([]byte, error) { return marshalRecord(v, lm_serialize_credential) }
func (v *Credential) UnmarshalJSON(data []byte) error {
	canonical, err := normalizeRecord(json.RawMessage(data), lm_read_credential)
	if err != nil {
		return err
	}
	wire, err := json.Marshal(canonical)
	if err != nil {
		return err
	}
	var value CredentialValue
	switch rt_field(canonical, "kind") {
	case "api_key":
		value = new(APIKey)
	case "bearer_token":
		value = new(BearerToken)
	case "aws":
		value = new(AWSCredentials)
	default:
		return &ValidationError{"ValueError", "unknown normalized variant"}
	}
	if err = json.Unmarshal(wire, value); err != nil {
		return err
	}
	v.value = value
	retainCanonical(value, canonical)
	return nil
}
func NewCredential(value CredentialValue) (Credential, error) {
	return callNative[Credential](value, lm_construct_credential)
}
func (v Credential) String() string   { return "Credential(<redacted>)" }
func (v Credential) GoString() string { return v.String() }

type StreamablePart interface {
	PartValue
	isStreamablePart()
}
type NonStreamablePart interface {
	PartValue
	isNonStreamablePart()
}
