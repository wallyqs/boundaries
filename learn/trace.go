package learn

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/dspi/dspy"
	"github.com/wallyqs/boundaries.dev/manifest"
)

const tracePayloadLimit = 256 << 10

// EnableLLMTrace starts an independent trace for this invocation. Its scopes
// follow individual predictors so nested discovery and repair cannot mix calls.
func (opts *Options) EnableLLMTrace(m *manifest.Manifest, mode string) error {
	switch mode {
	case "", "off":
		opts.trace, opts.turn = nil, nil
		return nil
	case "errors", "all":
	default:
		return fmt.Errorf("--trace-llm must be off, errors, or all")
	}
	id := dspi.NewCallID()
	dir := m.Path(filepath.Join(traceDir, id))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create LLM trace: %w", err)
	}
	opts.trace = &llmTrace{dir: dir, id: id, mode: mode}
	if opts.Out != nil {
		fmt.Fprintf(opts.Out, "LLM trace: %s\n", dir)
	}
	return nil
}

type llmTrace struct {
	dir, id, mode string
}

// A predictor calls its LM serially. Hold only its latest exchange until the
// adapter and the harness have checked it, including on the last attempt.
type traceScope struct {
	run           *llmTrace
	stage, symbol string
	planner       string
	attempt       int
	progress      func(WorkEvent)
	out           io.Writer
	pending       *traceCall
	metered       bool
	context       *contextStats
	module        string
	moduleID      string
	moduleStart   time.Time
	moduleCall    int
}

func (opts *Options) traceScope(stage, symbol string) *traceScope {
	// The module sets its stage even when trace capture is disabled.
	opts.modelStage = stage
	if opts.trace == nil {
		return nil
	}
	opts.turn = &traceScope{run: opts.trace, metered: opts.spend != nil, stage: stage, symbol: symbol, progress: opts.progress, out: opts.Out}
	if stage == "plan" {
		opts.turn.planner = opts.Planner
	}
	return opts.turn
}

func (s *traceScope) start(attempt int) {
	if s != nil {
		s.finish()
		s.attempt = attempt
		s.context = nil
	}
}

func (s *traceScope) contextStats(stats *contextStats) {
	if s != nil {
		s.context = stats
	}
}

// TraceCall is the metadata saved for one model call. ModuleID links the
// calls in a single DSPi invocation, including retries made by the adapter.
type TraceCall struct {
	ProviderUSD     *float64      `json:"provider_usd,omitempty"`
	Version         int           `json:"version"`
	RunID           string        `json:"run_id"`
	ID              string        `json:"call_id"`
	Stage           string        `json:"stage"`
	Module          string        `json:"module,omitempty"`
	ModuleID        string        `json:"module_id,omitempty"`
	ModuleCall      int           `json:"module_call,omitempty"`
	ModuleStatus    string        `json:"module_status,omitempty"`
	ModuleMS        int64         `json:"module_ms,omitempty"`
	Tools           []TraceTool   `json:"tools,omitempty"`
	Planner         string        `json:"planner,omitempty"`
	Symbol          string        `json:"symbol,omitempty"`
	Attempt         int           `json:"attempt"`
	Started         time.Time     `json:"started"`
	DurationMS      int64         `json:"duration_ms"`
	Model           string        `json:"gen_ai.request.model"`
	Effort          string        `json:"reasoning_effort,omitempty"`
	ResponseModel   any           `json:"gen_ai.response.model,omitempty"`
	InputTokens     any           `json:"gen_ai.usage.input_tokens,omitempty"`
	OutputTokens    any           `json:"gen_ai.usage.output_tokens,omitempty"`
	ReasoningTokens any           `json:"gen_ai.usage.reasoning_tokens,omitempty"`
	CacheHit        bool          `json:"cache_hit,omitempty"`
	Context         *contextStats `json:"context_compaction,omitempty"`
	Provider        string        `json:"provider_status"`
	Parse           string        `json:"parse_status,omitempty"`
	Validation      string        `json:"validation_status,omitempty"`
	Error           string        `json:"error,omitempty"`
	Field           string        `json:"field,omitempty"`
	Offset          int64         `json:"json_byte_offset,omitempty"`
	Submitted       *int          `json:"rows_submitted,omitempty"`
	Accepted        *int          `json:"rows_accepted,omitempty"`
	RequestFile     string        `json:"request_file,omitempty"`
	ResponseFile    string        `json:"response_file,omitempty"`
	CaptureError    string        `json:"capture_error,omitempty"`
	FinishReasons   []string      `json:"gen_ai.response.finish_reasons,omitempty"`
}

// TraceTool records an actual tool execution following a model reply.
// Inputs and outputs stay subject to the conversation capture policy.
type TraceTool struct {
	ID         string `json:"call_id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	started    time.Time
}

type traceCall struct {
	exchanges, measured, priced int
	spent                       float64
	sent, received              int64
	TraceCall
	request  []dspi.LMMessage
	response []dspi.LMOutput
}

// Install only instance callbacks. DSPi's settings and CurrentCallID are
// process-wide, while a code session can ask a separate progress question
// concurrently with the worker.
func (s *traceScope) callbacks() []dspi.Callback {
	if s == nil {
		return nil
	}
	return []dspi.Callback{s}
}

func (s *traceScope) moduleCallback() dspy.Option {
	return dspy.WithCallbacks(s.callbacks()...)
}

// RLM is a lower-level DSPi program without a module constructor.
func (s *traceScope) runRLM(session *dspi.PythonInterpreter, inputs dspy.Inputs, run func() (dspi.Prediction, error)) (dspi.Prediction, error) {
	if s == nil {
		return run()
	}
	return dspy.RunModule(session, s.callbacks(), inputs, run)
}

func (s *traceScope) tools(tools []dspi.Tool) []dspi.Tool {
	if s == nil {
		return tools
	}
	tracked := make([]dspi.Tool, len(tools))
	for i, tool := range tools {
		tracked[i] = &dspi.TrackedTool{Inner: tool, Callbacks: s.callbacks()}
	}
	return tracked
}

func (s *traceScope) OnModuleStart(id string, instance any, _ dspi.Value) {
	s.moduleID, s.moduleStart, s.moduleCall = id, time.Now(), 0
	switch instance.(type) {
	case *dspy.Agent:
		s.module = "ReAct"
	case *dspy.Predictor:
		s.module = "Predict"
	case *dspi.PythonInterpreter:
		s.module = "RLM"
	}
}

func (s *traceScope) OnModuleEnd(id string, _ dspi.Value, err error) {
	if c := s.pending; c != nil && c.ModuleID == id {
		c.ModuleMS = time.Since(s.moduleStart).Milliseconds()
		c.ModuleStatus = "ok"
		if err != nil {
			c.ModuleStatus = "error"
		}
	}
	s.module, s.moduleID, s.moduleCall = "", "", 0
}

func (s *traceScope) OnToolStart(id string, tool dspi.Tool, _ dspi.Value) {
	if c := s.pending; c != nil {
		c.Tools = append(c.Tools, TraceTool{ID: id, Name: tool.Name(), Status: "running", started: time.Now()})
	}
}

func (s *traceScope) OnToolEnd(id string, _ dspi.Value, err error) {
	if c := s.pending; c != nil {
		for i := range c.Tools {
			t := &c.Tools[i]
			if t.ID == id {
				t.DurationMS = time.Since(t.started).Milliseconds()
				t.Status = "ok"
				if err != nil {
					t.Status = "error"
				}
				return
			}
		}
	}
}

func (s *traceScope) OnLMStart(id string, lm dspi.LM, inputs dspi.Value) {
	// A transcription uses one Predict call per attempt. A second request
	// within it means DSPi fell back before returning a prediction. Preserve
	// the first reply in errors-only traces so the cause can be inspected.
	if s.stage == "ir" && s.pending != nil && s.pending.Parse == "" {
		s.parsed(errors.New("DSPi retried the IR response with a fallback adapter"))
	}
	s.finish()
	if s.moduleID != "" {
		s.moduleCall++
	}
	call := &traceCall{TraceCall: TraceCall{
		Version: 1, ID: id, RunID: s.run.id, Stage: s.stage, Symbol: s.symbol, Planner: s.planner,
		Attempt: s.attempt, Model: lm.Model(), Provider: "ok", Context: s.context,
		Module: s.module, ModuleID: s.moduleID, ModuleCall: s.moduleCall,
	}}
	if values, ok := inputs.(*dspi.Map); ok {
		if value, ok := values.Get("request"); ok {
			req := dspi.LMRequestFromValue(value)
			call.request, call.Model = req.Messages, req.Model
			call.Effort = requestedEffort(req.Config)
			if call.Effort == "" {
				call.Effort = requestedEffort(lm.DefaultConfig())
			}
		}
	}
	s.pending = call
	if !s.metered {
		s.admit()
	}
}

// A local budget refusal is not a provider request.
func (s *traceScope) admit() {
	call := s.pending
	if !call.Started.IsZero() {
		return
	}
	if s.progress != nil {
		s.progress(WorkEvent{Kind: "llm", Phase: s.stage, Symbol: s.symbol, Attempt: s.attempt, CallID: call.ID, Module: s.module})
	}
	call.Started = time.Now()
}

func (s *traceScope) OnLMEnd(id string, outputs dspi.Value, err error) {
	call := s.pending
	if call == nil || call.ID != id {
		return
	}
	if call.Started.IsZero() {
		s.pending = nil
		return
	}
	call.DurationMS = time.Since(call.Started).Milliseconds()
	defer func() {
		call.reconcileUsage()
		if s.progress != nil {
			s.progress(WorkEvent{Kind: "usage", Phase: call.Stage, Symbol: call.Symbol, CallID: id, Usage: call.usage()})
		}
	}()
	if err != nil {
		// Provider error bodies can echo transport details or credentials.
		call.Provider, call.Error = "error", "model request failed"
		var providerError *dspi.LMError
		if errors.As(err, &providerError) {
			call.Error = providerError.Kind
		}
		call.reconcileUsage()
		s.finish()
		return
	}
	values, ok := outputs.(*dspi.Map)
	if !ok {
		return
	}
	value, ok := values.Get("response")
	if !ok {
		return
	}
	response := dspi.LMResponseFromValue(value)
	call.response = response.Outputs
	call.ProviderUSD = responseCharge(response, call.Model)
	call.ResponseModel, call.CacheHit = response.Model, response.CacheHit
	for _, output := range response.Outputs {
		if reason, ok := output.FinishReason.(string); ok {
			call.FinishReasons = append(call.FinishReasons, reason)
		}
	}
	usage := dspi.LMUsageFromValue(response.Usage)
	call.InputTokens, call.OutputTokens = usage.InputTokens, usage.OutputTokens
	call.ReasoningTokens = usage.ReasoningTokens
	if call.InputTokens == nil {
		call.InputTokens = usage.PromptTokens
	}
	if call.OutputTokens == nil {
		call.OutputTokens = usage.CompletionTokens
	}
}

// lmgo keeps the OpenAI-compatible response in provider_data. Inspect
// only the numeric charge, never persist the raw response or guess a
// price for a routed request. A native DSPi charge takes precedence.
func responseCharge(response dspi.LMResponse, requested string) *float64 {
	if response.Cost != nil {
		return providerCharge(response.Cost)
	}
	data, _ := response.ProviderData.(*dspi.Map)
	if data == nil {
		return nil
	}
	value, _ := data.Get("usage")
	usage, _ := value.(*dspi.Map)
	if usage == nil {
		return nil
	}
	if amount, ok := usage.Get("cost_usd"); ok {
		return providerCharge(amount)
	}
	if currency, ok := usage.Get("currency"); ok && currency != "USD" {
		return nil
	}
	if requested == "openai/firerouter" || requested == "firerouter" {
		amount, _ := usage.Get("cost")
		return providerCharge(amount)
	}
	return nil
}

func (s *traceScope) parsed(err error) {
	if s == nil || s.pending == nil {
		return
	}
	c := s.pending
	c.Parse = "ok"
	if err != nil {
		c.Parse, c.Error = "error", err.Error()
		var field *structuredFieldError
		if errors.As(err, &field) {
			c.Field = field.field
		}
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			c.Offset = syntax.Offset
		}
	}
}

func (s *traceScope) validated(err error) {
	if s == nil || s.pending == nil {
		return
	}
	c := s.pending
	c.Validation = "ok"
	if err != nil {
		c.Validation, c.Error = "error", err.Error()
	}
}

func (s *traceScope) rows(submitted, accepted int) {
	if s != nil && s.pending != nil {
		s.pending.Submitted, s.pending.Accepted = &submitted, &accepted
	}
}

func (s *traceScope) finish() {
	if s == nil || s.pending == nil {
		return
	}
	call := s.pending
	s.pending = nil
	if s.run.mode == "metrics" {
		return
	}
	if err := s.run.write(call); err != nil {
		if s.progress != nil {
			s.progress(WorkEvent{Kind: "usage", Phase: call.Stage, CallID: call.ID})
		}
		if s.out == nil {
			return
		}
		fmt.Fprintf(s.out, "Could not write LLM trace for call %s: %v\n", call.ID, err)
	}
}

func (t *llmTrace) write(c *traceCall) error {
	var captureErr error
	if t.mode == "all" || c.Provider == "error" || c.Parse == "error" || c.Validation == "error" {
		input := make([]traceMessage, 0, len(c.request))
		for _, message := range c.request {
			input = append(input, traceMessage{message.Role, traceParts(message.Parts)})
		}
		output := make([]traceMessage, 0, len(c.response))
		for _, reply := range c.response {
			output = append(output, traceMessage{"assistant", traceParts(reply.Parts)})
		}
		var reqErr, respErr error
		c.RequestFile, reqErr = t.payload(c.ID+"-request", input)
		c.ResponseFile, respErr = t.payload(c.ID+"-response", output)
		captureErr = errors.Join(reqErr, respErr)
		if captureErr != nil {
			c.CaptureError = captureErr.Error()
		}
	}
	c.Error = clipTraceText(redactTraceText(c.Error), 2048)
	file, err := os.OpenFile(filepath.Join(t.dir, "calls.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	writeErr := json.NewEncoder(file).Encode(c)
	return errors.Join(captureErr, writeErr, file.Close())
}

type traceMessage struct {
	Role  string           `json:"role"`
	Parts []map[string]any `json:"parts"`
}

// Capture only conversation text and tool exchanges. Provider metadata,
// thinking blocks, request configuration and HTTP headers are outside the trace.
func traceParts(parts []dspi.Value) []map[string]any {
	result := make([]map[string]any, 0, len(parts))
	for _, part := range parts {
		m, ok := part.(*dspi.Map)
		if !ok {
			continue
		}
		kind, _ := m.Get("type")
		keys := []string{"text"}
		switch kind {
		case "text":
		case "tool_call":
			keys = []string{"name", "args", "id", "call_id"}
		case "tool_result":
			keys = []string{"name", "content", "call_id", "is_error"}
		default:
			continue
		}
		block := map[string]any{"type": kind}
		for _, key := range keys {
			if v, ok := m.Get(key); ok {
				if key == "content" {
					if list, ok := v.(*dspi.List); ok {
						block[key] = traceParts(list.Items)
						continue
					}
				}
				block[key] = redactTraceValue(dspi.ValueToGo(v))
			}
		}
		result = append(result, block)
	}
	return result
}

// ValueToGo creates private maps and slices for tool arguments and results.
func redactTraceValue(value any) any {
	switch v := value.(type) {
	case string:
		return redactTraceText(v)
	case []any:
		for i := range v {
			v[i] = redactTraceValue(v[i])
		}
	case map[string]any:
		for key, item := range v {
			v[key] = redactTraceValue(item)
		}
	}
	return value
}

func redactTraceText(text string) string {
	for _, key := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "FIREWORKS_API_KEY"} {
		if secret := os.Getenv(key); secret != "" {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	return text
}

func clipTraceText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// Oversized payloads are explicitly named previews, never invalid .json files.
func (t *llmTrace) payload(stem string, messages []traceMessage) (string, error) {
	data, err := json.Marshal(messages)
	if err != nil {
		return "", err
	}
	text := string(data)
	name := stem + ".json"
	if len(text) > tracePayloadLimit {
		text = clipTraceText(text, tracePayloadLimit)
		name = stem + ".partial.txt"
	}
	if err := os.WriteFile(filepath.Join(t.dir, name), []byte(text), 0o600); err != nil {
		return "", err
	}
	return name, nil
}
