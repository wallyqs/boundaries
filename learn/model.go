package learn

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
	"github.com/wallyqs/boundaries.dev/internal/dspi/dspy"
	"github.com/wallyqs/boundaries.dev/internal/dspi/lmgo"
)

// DefaultModel is the model learn asks when none is given.
const DefaultModel = "anthropic/claude-opus-5-5"

// ConfigureFireworks keeps a terminal's credentials out of the global
// environment, including any oracle processes it starts later.
func (opts *Options) ConfigureFireworks(endpoint, key string) {
	opts.Model, opts.APIBase, opts.providerKey = "openai/firerouter", endpoint, key
}

// SetProviderKey applies a project credential only to this provider client.
func (opts *Options) SetProviderKey(key string) { opts.providerKey = key }

func (opts Options) HasProviderKey() bool { return opts.providerKey != "" }

// transcribeSignature is the DSPy signature of one transcription turn: the
// task (the symbol to transcribe, or the gate's verdict on the previous
// attempt) and the turns so far, answered with the IR declarations. The
// system prompt is the signature's instructions.
const transcribeSignature = "task: str, history: dspy.History -> ir: str"

const transcriptionInstructionsPlaceholder = "BOUNDARIES_TRANSCRIPTION_INSTRUCTIONS"

// maxTokens bounds one reply. A transcription with its helpers fits well
// inside it; a cut-off reply is repaired like any other failure.
const maxTokens = 64000

// transcriber is the dspy program behind learn: a Predict module over
// transcribeSignature, run through the ChatAdapter, with the repair loop's
// earlier turns replayed as a dspy.History.
type transcriber struct {
	lm          *dspi.TrackedLM
	predict     *dspy.Predictor
	turns       []map[string]string
	systemBytes int
	limit       int
	trace       *traceScope
}

// reply is one turn's outcome, read back from the prediction and the LM's
// history entry.
type reply struct {
	ir           string // the ir field of the prediction
	raw          string // the model's text as the adapter received it
	request      string // the LM request, as JSON, for the transcript
	stop         string // the provider's finish reason
	truncated    bool
	outputTokens string
}

// lmFor builds the dspy LM a model name selects.
func lmFor(opts Options) *dspi.TrackedLM {
	return trackedModel(opts, configuredLM(opts))
}

// Local template delimiters are meaningful only in structured replies.
// Preserve ordinary code, tool history and plain text byte for byte.
func structuredLMFor(opts Options) *dspi.TrackedLM {
	lm := configuredLM(opts)
	if u, err := url.Parse(opts.APIBase); err == nil && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()) {
		lm = dspi.NewTrackedLM(localStructuredLM{lm.Inner}, lm.Callbacks...)
	}
	return trackedModel(opts, lm)
}

func trackedModel(opts Options, lm *dspi.TrackedLM) *dspi.TrackedLM {
	if opts.turn != nil {
		return dspi.NewTrackedLM(lm.Inner, append(slices.Clip(lm.Callbacks), opts.turn)...)
	}
	return lm
}

// Guard the common construction boundary as well as the scheduler. An
// explicit local run cannot silently fall back to a default model, even
// when a project wrapper supplied an endpoint or inherited credentials.
type disabledModel struct{}

func (disabledModel) Model() string                 { return "disabled" }
func (disabledModel) ModelType() string             { return "chat" }
func (disabledModel) DefaultConfig() dspi.LMConfig  { return dspi.LMConfig{} }
func (disabledModel) SupportsFunctionCalling() bool { return false }
func (disabledModel) SupportsReasoning() bool       { return false }
func (disabledModel) SupportsResponseSchema() bool  { return false }
func (disabledModel) SupportedParams() []string     { return nil }
func (disabledModel) Forward(dspi.LMRequest) (dspi.LMResponse, error) {
	return dspi.LMResponse{}, fmt.Errorf("DSPi calls disabled by --model=")
}

func configuredLM(opts Options) *dspi.TrackedLM {
	if opts.modelDisabled() {
		return dspi.NewTrackedLM(disabledModel{})
	}
	if opts.turn == nil && opts.spend != nil && opts.spend.stopAfter > 0 && opts.LM == nil {
		// No trace writer or callbacks. Only the HTTP usage reader needs it.
		opts.turn = &traceScope{}
	}
	lm := buildLM(opts)
	if opts.spend != nil {
		return dspi.NewTrackedLM(&meteredLM{LM: lm.Inner, budget: opts.spend, ctx: opts.modelContext, progress: opts.progress, turn: opts.turn}, lm.Callbacks...)
	}
	return lm
}

func buildLM(opts Options) *dspi.TrackedLM {
	if opts.NoModel {
		return dspi.NewTrackedLM(disabledModel{})
	}
	if opts.LM != nil {
		if tracked, ok := opts.LM.(*dspi.TrackedLM); ok {
			return tracked
		}
		return dspi.NewTrackedLM(opts.LM)
	}
	name := opts.Model
	if !strings.Contains(name, "/") && strings.HasPrefix(name, "claude") {
		name = "anthropic/" + name
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	if opts.turn != nil && (name == "openai/firerouter" || name == "firerouter") {
		client.Transport = usageTransport{inner: http.DefaultTransport, turn: opts.turn}
	}
	limit := maxTokens
	if opts.acquisitionModel {
		// These modules only select identifiers and small tool arguments.
		// Never allocate the code transcription budget to one selection.
		limit = 4096
	}
	lmOpts := []dspy.LMOption{
		dspy.WithMaxTokens(limit),
		dspy.WithHTTPClient(client),
		dspy.WithConfig(map[string]any{
			"reasoning":    map[string]any{"effort": opts.modelEffort()},
			"prompt_cache": map[string]any{"enabled": true},
		}),
	}
	if opts.APIBase != "" {
		lmOpts = append(lmOpts, dspy.WithAPIBase(opts.APIBase))
	}
	if opts.providerKey != "" {
		lmOpts = append(lmOpts, dspy.WithAPIKey(opts.providerKey))
	}
	tracked := dspy.LM(name, lmOpts...)
	if backend, ok := tracked.Inner.(*lmgo.LM); ok && opts.modelContext != nil {
		backend.Context = opts.modelContext
	}
	return tracked
}

func newTranscriber(opts Options, system string) (*transcriber, error) {
	lm := lmFor(opts)
	model := transcriptionLM{LM: lm}
	instructions := strings.TrimSpace(system)
	if instructions != "" {
		// DSPi repeatedly cleans signature instructions when it reconstructs
		// the signature. Insert the long rules after it formats the request.
		model.instructions = strings.ReplaceAll(instructions, "\n", "\n        ")
		instructions = transcriptionInstructionsPlaceholder
	}
	predict, err := dspy.Predict(transcribeSignature,
		opts.turn.moduleCallback(),
		dspy.WithInstructions(instructions),
		dspy.WithLM(model),
		dspy.WithAdapter("chat"),
	)
	if err != nil {
		return nil, fmt.Errorf("learn signature: %v", err)
	}
	return &transcriber{lm: lm, predict: predict, systemBytes: len(system), limit: opts.contextBytes(), trace: opts.turn}, nil
}

type transcriptionLM struct {
	dspi.LM
	instructions string
}

func (lm transcriptionLM) Forward(request dspi.LMRequest) (dspi.LMResponse, error) {
	if lm.instructions != "" && !lm.insertInstructions(request) {
		return dspi.LMResponse{}, fmt.Errorf("DSPi did not format transcription instructions in the system message")
	}
	response, err := lm.LM.Forward(request)
	if err == nil && request.Config.ResponseFormat == nil && len(response.Outputs) == 1 {
		if out, ok := frameBareIR(response.Outputs[0]); ok {
			// The tracked LM and the trace retain the original response.
			response.Outputs = []dspi.LMOutput{out}
		}
	}
	return response, err
}

// The signature has exactly one output. Some providers return just its
// requested fenced block. Supply the missing chat envelope locally instead
// of asking the model to repeat the entire draft through the JSON adapter.
func frameBareIR(out dspi.LMOutput) (dspi.LMOutput, bool) {
	if out.Truncated {
		return out, false
	}
	switch out.FinishReason {
	case "stop", "end_turn":
	default:
		return out, false
	}
	// Providers may return a separate thinking part alongside the answer.
	// Frame only a single text part and leave all metadata untouched.
	index := -1
	var text string
	for i, value := range out.Parts {
		part, ok := value.(*dspi.Map)
		if !ok {
			return out, false
		}
		kind, _ := part.Get("type")
		if kind == "thinking" {
			continue
		}
		if kind != "text" || index != -1 {
			return out, false
		}
		index = i
		v, _ := part.Get("text")
		text, _ = v.(string)
	}
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "[[ ## completed ## ]]"))
	header, body, ok := strings.Cut(text, "\n")
	if !ok || strings.TrimSuffix(header, "\r") != "```bir" || !strings.HasSuffix(body, "\n```") ||
		strings.Count(text, "```") != 2 || strings.TrimSpace(strings.TrimSuffix(body, "\n```")) == "" {
		return out, false
	}
	framed := "[[ ## ir ## ]]\n" + text + "\n\n[[ ## completed ## ]]"
	out.Parts = slices.Clone(out.Parts)
	out.Parts[index] = dspi.ValueFromGo(map[string]any{"type": "text", "text": framed})
	return out, true
}

func (lm transcriptionLM) insertInstructions(request dspi.LMRequest) bool {
	for _, message := range request.Messages {
		if message.Role != "system" {
			continue
		}
		for _, value := range message.Parts {
			part, ok := value.(*dspi.Map)
			if !ok {
				continue
			}
			text, _ := part.Get("text")
			content, ok := text.(string)
			if ok && strings.Contains(content, transcriptionInstructionsPlaceholder) {
				part.Set("text", strings.Replace(content, transcriptionInstructionsPlaceholder, lm.instructions, 1))
				return true
			}
		}
	}
	return false
}

// ask runs one turn. An error wrapping *dspi.LMError is a provider failure;
// any other error is a reply the adapter could not parse, which the caller
// feeds back to the model. Either way the turn joins the history, so the
// next task reads as a reply to it.
func (tr *transcriber) ask(task string, config ...dspy.Option) (reply, error) {
	before := len(tr.lm.History())
	prediction, err := tr.predict.Forward(dspy.Inputs{
		"task":    task,
		"history": map[string]any{"messages": tr.history(task)},
	}, config...)
	var r reply
	if entries := tr.lm.History(); len(entries) > before {
		last := entries[len(entries)-1]
		if data, jerr := json.MarshalIndent(dspi.ValueToGo(last.Request.ToValue()), "", "  "); jerr == nil {
			r.request = string(data)
		}
		if len(last.Response.Outputs) > 0 {
			out := last.Response.Outputs[0]
			r.raw = outputText(out)
			r.stop = dspi.ValueString(out.FinishReason)
			r.truncated = out.Truncated
		}
		r.outputTokens = usageTokens(last.Response.Usage)
	}
	if err == nil {
		r.ir = prediction.Text("ir")
	}
	answer := r.ir
	if answer == "" {
		answer = r.raw
	}
	tr.turns = append(tr.turns, map[string]string{"task": task, "ir": answer})
	return r, err
}

func outputText(out dspi.LMOutput) string {
	var sb strings.Builder
	for _, part := range out.Parts {
		m, ok := dspi.ValueToGo(part).(map[string]any)
		if !ok || m["type"] != "text" {
			continue
		}
		if text, ok := m["text"].(string); ok {
			sb.WriteString(text)
		}
	}
	return sb.String()
}

func usageTokens(usage dspi.Value) string {
	m, ok := dspi.ValueToGo(usage).(map[string]any)
	if !ok {
		return "?"
	}
	for _, key := range []string{"output_tokens", "completion_tokens"} {
		if n, ok := m[key].(float64); ok {
			return fmt.Sprintf("%d", int64(n))
		}
		if n, ok := m[key].(int64); ok {
			return fmt.Sprintf("%d", n)
		}
	}
	return "?"
}
