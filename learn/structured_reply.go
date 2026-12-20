package learn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
)

const (
	structuredReplyBytes = 256 << 10
	structuredJSONDepth  = 64
)

// Some local chat templates return a channel terminator immediately
// followed by the final structured reply, with no separating newline.
// Recognize only that boundary. Never search an already framed payload
// for a second answer or weaken the downstream adapter's JSON checks.
type localStructuredLM struct{ dspi.LM }

func (l localStructuredLM) Forward(req dspi.LMRequest) (dspi.LMResponse, error) {
	result, err := l.LM.Forward(req)
	if err != nil {
		return result, err
	}
	for i, out := range result.Outputs {
		if len(out.Parts) != 1 || out.Truncated {
			continue
		}
		text := strings.TrimSpace(outputText(out))
		if len(text) > structuredReplyBytes || strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[[ ## ") || strings.HasPrefix(text, "```") {
			continue
		}
		const boundary = "<channel|>"
		at := strings.LastIndex(text, boundary)
		if at < 0 {
			continue
		}
		final := strings.TrimSpace(text[at+len(boundary):])
		if !strings.HasPrefix(final, "[[ ## ") && !strings.HasPrefix(unfenceJSON(final), "{") {
			continue
		}
		result.Outputs[i].Parts = []dspi.Value{dspi.ValueFromGo(map[string]any{"type": "text", "text": final})}
	}
	return result, nil
}

// structuredChatAdapter uses DSPi's Chat framing and validates structured fields
// before DSPi coerces them. Model text must not reach lenient JSON repair.
type structuredChatAdapter struct {
	ctx   context.Context
	trace *traceScope
}

type structuredFieldError struct {
	field string
	err   error
}

func (e *structuredFieldError) Error() string { return fmt.Sprintf("field %s: %v", e.field, e.err) }
func (e *structuredFieldError) Unwrap() error { return e.err }

func (a structuredChatAdapter) Format(signature dspi.Signature, demos, inputs dspi.Value) (dspi.Value, error) {
	if err := a.ctx.Err(); err != nil {
		return nil, err
	}
	return dspi.Format(signature, demos, inputs, false), nil
}

func (a structuredChatAdapter) Parse(signature dspi.Signature, completion string) (value dspi.Value, parseErr error) {
	defer func() { a.trace.parsed(parseErr) }()
	if err := a.ctx.Err(); err != nil {
		return nil, err
	}
	if len(completion) > structuredReplyBytes {
		return nil, fmt.Errorf("structured reply exceeds %d bytes", structuredReplyBytes)
	}
	textSignature := signature
	textSignature.Fields = slices.Clone(signature.Fields)
	jsonSignature := signature
	jsonSignature.Fields = slices.Clone(signature.Fields)
	plainText := dspi.ValueFromGo(map[string]string{"kind": "name", "name": "str"})
	var structured []dspi.Field
	for i, field := range signature.Fields {
		if field.Kind != "output" {
			continue
		}
		switch namedType(field.Type) {
		case "str":
		case "Reasoning":
			// ReAct can submit tool calls without a separate thought.
			field.Type = plainText
			field.DefaultKind, field.Default = "value", ""
			jsonSignature.Fields[i] = field
			textSignature.Fields[i] = field
		default:
			structured = append(structured, field)
			textSignature.Fields[i].Type = plainText
		}
	}
	// Some providers attach DSPi's final marker to the closing bracket.
	// Strip only an exact terminal marker. Never search inside values or
	// accept extra text after structured JSON.
	completion = strings.TrimSuffix(strings.TrimSpace(completion), "[[ ## completed ## ]]")
	text := unfenceJSON(completion)
	if strings.HasPrefix(text, "{") {
		names := make([]string, 0, len(structured))
		for _, field := range structured {
			names = append(names, field.Name)
		}
		if err := checkJSONReply(text, names); err != nil {
			return nil, err
		}
		return dspi.JsonParse(jsonSignature, text)
	}
	fields, err := dspi.Parse(textSignature, completion)
	if err != nil {
		return nil, err
	}
	result := fields.(*dspi.Map)
	for _, field := range structured {
		value, _ := result.Get(field.Name)
		text, ok := value.(string)
		if !ok {
			// Preserve typed defaults and absent nullable fields.
			continue
		}
		text = unfenceJSON(text)
		if _, err := readStructuredJSON(text); err != nil {
			return nil, &structuredFieldError{field.Name, err}
		}
		parsed, err := dspi.ParseValue(text, field.Type)
		if err != nil {
			return nil, &structuredFieldError{field.Name, err}
		}
		result.Set(field.Name, parsed)
	}
	return result, nil
}

func namedType(annotation dspi.Value) string {
	if record, ok := annotation.(*dspi.Map); ok {
		kind, _ := record.Get("kind")
		if kind == "name" {
			name, _ := record.Get("name")
			value, _ := name.(string)
			return value
		}
	}
	return ""
}

func unfenceJSON(text string) string {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "```") && strings.HasSuffix(text, "```") {
		header, body, _ := strings.Cut(text, "\n")
		if header == "```json" || header == "```" {
			return strings.TrimSpace(strings.TrimSuffix(body, "```"))
		}
	}
	return text
}

// guardedJSONLM keeps the built-in JSONAdapter's schema negotiation while
// checking its replies before DSPi attempts to parse them.
type guardedJSONLM struct {
	dspi.LM
	fields []string
	trace  *traceScope
	format dspi.Value
}

func (lm guardedJSONLM) Forward(request dspi.LMRequest) (dspi.LMResponse, error) {
	if lm.format != nil {
		request.Config.ResponseFormat = lm.format
	}
	response, err := lm.LM.Forward(request)
	// Some OpenAI-compatible endpoints accept json_schema or text but
	// reject json_object. Retrying that same format cannot help. Keep the
	// JSON instructions and strict validation even when transport is text.
	var provider *dspi.LMError
	if request.Config.ResponseFormat != nil && errors.As(err, &provider) && provider.Kind == "invalid_request" {
		msg := strings.ToLower(err.Error())
		if lm.format != nil && (strings.Contains(msg, "response_format") || strings.Contains(msg, "json_schema")) ||
			strings.Contains(msg, "response_format.type") && strings.Contains(msg, "json_schema") && strings.Contains(msg, "text") {
			request.Config.ResponseFormat = nil
			response, err = lm.LM.Forward(request)
		}
	}
	if err != nil {
		return response, err
	}
	for _, output := range response.Outputs {
		if err := checkJSONReply(outputText(output), lm.fields); err != nil {
			lm.trace.parsed(err)
			return dspi.LMResponse{}, fmt.Errorf("adapter reply: %w", err)
		}
	}
	return response, nil
}

func checkJSONReply(text string, fields []string) error {
	if len(text) > structuredReplyBytes {
		return fmt.Errorf("structured reply exceeds %d bytes", structuredReplyBytes)
	}
	decoded, err := readStructuredJSON(unfenceJSON(text))
	if err != nil {
		return err
	}
	values, ok := decoded.(map[string]any)
	if !ok {
		return fmt.Errorf("expected a JSON object")
	}
	// JSONAdapter coerces string-valued fields, including serialized JSON
	// arrays. Validate those strings before handing it the object.
	for _, name := range fields {
		if value, ok := values[name].(string); ok {
			if _, err := readStructuredJSON(unfenceJSON(value)); err != nil {
				return &structuredFieldError{name, err}
			}
		}
	}
	return nil
}

func readStructuredJSON(text string) (any, error) {
	// Keep recursive DSPi coercion shallow as well as checking JSON syntax.
	var depth int
	var quoted, escaped bool
	for _, c := range text {
		if quoted {
			if c == '"' && !escaped {
				quoted = false
			}
			escaped = c == '\\' && !escaped
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '[', '{':
			depth++
			if depth > structuredJSONDepth {
				return nil, fmt.Errorf("JSON nesting exceeds %d levels", structuredJSONDepth)
			}
		case ']', '}':
			depth--
		}
	}
	// Use the same numeric decoding as DSPi's strict path.
	var decoded any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		return nil, fmt.Errorf("expected strict JSON: %w", err)
	}
	return decoded, nil
}
