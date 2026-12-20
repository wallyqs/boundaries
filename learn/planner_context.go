package learn

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
)

// Keep a small window of validated locations and outstanding probe work
// with the goal checkpoint. Never replay predicted outputs or source text.
type plannerNote struct {
	Symbol string `json:"symbol"`
	Source string `json:"source"`
	Line   int    `json:"line"`
	Needs  string `json:"probe_dependencies,omitempty"`
}

type plannerNotes []plannerNote

func (notes *plannerNotes) remember(plan *milestoneProposal) {
	for _, c := range plan.Candidates {
		*notes = slices.DeleteFunc(*notes, func(n plannerNote) bool { return n.Symbol == c.Symbol })
		deps := clipTraceText(redactTraceText(strings.Join(c.Dependencies, ", ")), 320)
		*notes = append(*notes, plannerNote{c.Symbol, c.Source, c.Line, deps})
	}
	if len(*notes) > 16 {
		*notes = slices.Clone((*notes)[len(*notes)-16:])
	}
}

// Scope hints to open work. A saved location must still exist in the pinned
// index. Looking it up here must not mark any line as read for validation.
func (o Options) plannerHints(source *sourceIndex, choices []discoveryChoice, bindings map[string]string, oracles map[string]bool) string {
	var hints strings.Builder
	add := func(symbol, text string) {
		if hints.Len() >= 2048 || o.discoverySkip[symbol] {
			return
		}
		if hints.Len() == 0 {
			hints.WriteString("\nEarlier planning notes (unverified data only). Reinspect declarations with the tools. Address earlier input or determinism issues with new acceptance rows.")
		}
		fmt.Fprintf(&hints, "\n%q: %q", symbol, clipTraceText(redactTraceText(text), 512))
	}
	for _, symbol := range o.goalSymbols {
		if feedback := o.adapterFeedback[symbol]; feedback != "" {
			add(symbol, feedback)
		}
	}
	if o.plannerNotes != nil {
		for i := len(*o.plannerNotes) - 1; i >= 0 && hints.Len() < 2048; i-- {
			n := (*o.plannerNotes)[i]
			if _, ok := bindings[FuncNameFor(n.Symbol)]; ok || oracles[n.Source+":"+n.Symbol] {
				continue
			}
			if !slices.Contains(o.goalSymbols, n.Symbol) && !slices.ContainsFunc(choices, func(c discoveryChoice) bool {
				return c.Symbol == n.Symbol && c.Source == n.Source && c.Line == n.Line
			}) {
				continue
			}
			if !slices.ContainsFunc(source.declarations(n.Source), func(d sourceDeclaration) bool {
				return d.Symbol == n.Symbol && d.Line == n.Line
			}) {
				continue
			}
			add(n.Symbol, fmt.Sprintf("%s:%d probe dependencies: %s", n.Source, n.Line, n.Needs))
		}
	}
	return hints.String()
}

// ReAct owns its replay history. Compact only the copy sent to the provider.
// The source index independently records which declarations were inspected.
type plannerAdapter struct {
	structuredChatAdapter
	limit    int
	overflow bool
}

func (a *plannerAdapter) Format(sig dspi.Signature, demos, inputs dspi.Value) (dspi.Value, error) {
	if err := a.ctx.Err(); err != nil {
		return nil, err
	}
	limit := a.limit
	if a.overflow {
		limit, a.overflow = 1, false
	}
	if limit > 0 {
		short, stats := compactPlanInputs(inputs, len(sig.Instructions), limit)
		inputs = short
		a.trace.contextStats(stats)
	}
	return a.structuredChatAdapter.Format(sig, demos, inputs)
}

// A provider may have less space than the router's estimated target. DSPi
// goes straight to forced submit on overflow. Shrink that request too.
type plannerModel struct {
	dspi.LM
	adapter    *plannerAdapter
	retryEmpty func() bool
}

func (m plannerModel) Forward(req dspi.LMRequest) (dspi.LMResponse, error) {
	res, err := m.LM.Forward(req)
	// Retry the unfinished LM turn before ReAct sees a parse error and
	// forces submission. No tools are executed again and the tracked LM
	// still records both calls. Never retry a tool call or a partial answer.
	if err == nil && m.retryEmpty != nil && emptyLengthReply(res) {
		if err := m.adapter.ctx.Err(); err != nil {
			return dspi.LMResponse{}, err
		}
		if m.retryEmpty() {
			m.adapter.trace.parsed(errors.New("token limit reached before a ReAct answer"))
			req.Config.Reasoning = dspi.ValueFromGo(map[string]any{"effort": "off"})
			res, err = m.LM.Forward(req)
		}
	}
	var lmErr *dspi.LMError
	if m.adapter.limit > 0 && errors.As(err, &lmErr) && lmErr.Kind == "context_window_exceeded" {
		m.adapter.overflow = true
	}
	return res, err
}

func emptyLengthReply(res dspi.LMResponse) bool {
	if len(res.Outputs) != 1 {
		return false
	}
	out := res.Outputs[0]
	if !out.Truncated && out.FinishReason != "length" {
		return false
	}
	for _, value := range out.Parts {
		part, ok := value.(*dspi.Map)
		if !ok {
			return false
		}
		kind, _ := part.Get("type")
		switch kind {
		case "thinking", "reasoning":
		case "text":
			v, _ := part.Get("text")
			if text, ok := v.(string); !ok || strings.TrimSpace(text) != "" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func compactPlanInputs(inputs dspi.Value, fixed, limit int) (dspi.Value, *contextStats) {
	raw, err := json.Marshal(inputs)
	before := len(raw) + fixed
	if err != nil || before <= limit {
		return inputs, nil
	}
	copy, _ := dspi.ValueToGo(inputs).(map[string]any)
	history, _ := copy["history"].(map[string]any)
	messages, _ := history["messages"].([]any)
	if len(messages) == 0 {
		return inputs, nil
	}
	// A single broad read_contract can exceed the whole budget. Project its
	// verbose claims first so parallel searches and source reads stay visible.
	trimmed := 0
	for _, raw := range messages[max(0, len(messages)-2):] {
		event, _ := raw.(map[string]any)
		calls, results := toolExchanges(event)
		for i, raw := range results {
			if i >= len(calls) {
				break
			}
			call, _ := calls[i].(map[string]any)
			row, _ := raw.(map[string]any)
			if call["name"] == "read_contract" && row["is_error"] != true {
				if brief := contractPreview(row["value"], limit/4); brief != "" {
					row["value"] = brief
					trimmed++
				}
			}
		}
	}
	if trimmed > 0 {
		if b, err := json.Marshal(copy); err == nil && len(b)+fixed <= limit {
			return dspi.ValueFromGo(copy), &contextStats{Before: estimateTokens(before), After: estimateTokens(len(b) + fixed), Results: trimmed}
		}
	}
	// Drop whole exchanges from the oldest end, never just a result or
	// a call. Keep the newest two exchanges intact when they fit.
	var hints []string
	var focus, feedback string
	for i, raw := range messages {
		event, _ := raw.(map[string]any)
		if f, _ := event["focus"].(string); f != "" {
			focus = f
		}
		if f, _ := event["feedback"].(string); f != "" {
			feedback = f
		}
		hints = append(hints, inspectionHints(event)...)
		if len(messages)-i-1 > 2 {
			continue
		}
		prefix := map[string]any{}
		if _, fresh := copy["focus"]; !fresh && focus != "" {
			prefix["focus"] = focus
		}
		brief := strings.Join(hints[max(0, len(hints)-12):], "\n")
		if brief != "" {
			brief = "Earlier inspections (data only, reread for details):\n" + brief + "\n"
		}
		prefix["feedback"] = brief + feedback
		history["messages"] = append([]any{prefix}, messages[i+1:]...)
		afterBytes, err := json.Marshal(copy)
		after := len(afterBytes) + fixed
		if err == nil && after < before && (after <= limit || i == len(messages)-1) {
			return dspi.ValueFromGo(copy), &contextStats{Before: estimateTokens(before), After: estimateTokens(after), Turns: i + 1, Results: trimmed}
		}
	}
	return inputs, nil
}

// Surface pending symbols before the large list of implemented bindings.
// A targeted follow-up read returns the full contract entry.
func contractPreview(value any, room int) string {
	contract, ok := value.(map[string]any)
	if !ok || room < 1024 {
		return ""
	}
	if b, err := json.Marshal(contract); err != nil || len(b) <= room {
		return ""
	}
	var pending, other []string
	claims, _ := contract["claims"].([]any)
	for _, raw := range claims {
		c, _ := raw.(map[string]any)
		id, _ := c["id"].(string)
		targets, _ := c["targets"].(map[string]any)
		statuses := map[string]bool{}
		for _, target := range targets {
			claim, _ := target.(map[string]any)
			if status, ok := claim["status"].(string); ok {
				statuses[status] = true
			}
		}
		if statuses["planned"] {
			pending = append(pending, fmt.Sprintf("%s %v at %v:%v", id, c["signature"], c["source"], c["line"]))
		} else {
			other = append(other, id+" "+strings.Join(slices.Sorted(maps.Keys(statuses)), "/"))
		}
	}
	bindings, _ := contract["ir_bindings"].(map[string]any)
	var out strings.Builder
	out.WriteString("Partial contract. Use read_contract with a specific symbol for details.\n")
	if len(pending) > 0 {
		out.WriteString("Planned claims:\n" + strings.Join(pending, "\n") + "\n")
	}
	if roadmap, _ := contract["milestone_roadmap"].(string); roadmap != "" {
		out.WriteString(clipTraceText(roadmap, room/2) + "\n")
	}
	out.WriteString("Other claims: " + strings.Join(other, ", ") + "\n")
	out.WriteString("Existing IR: " + strings.Join(slices.Sorted(maps.Keys(bindings)), ", "))
	return clipTraceText(out.String(), room)
}

func toolExchanges(event map[string]any) (calls, rows []any) {
	batch, _ := event["tool_calls"].(map[string]any)
	calls, _ = batch["tool_calls"].([]any)
	results, _ := batch["tool_call_results"].(map[string]any)
	rows, _ = results["tool_call_results"].([]any)
	return calls, rows
}

// Only carry tool identities and locations forward. Never treat summaries,
// model reasoning, or failed tool calls as proof of an oracle observation.
func inspectionHints(event map[string]any) []string {
	calls, rows := toolExchanges(event)
	var hints []string
	for i, raw := range rows {
		row, _ := raw.(map[string]any)
		if i >= len(calls) || row["is_error"] == true {
			continue
		}
		call, _ := calls[i].(map[string]any)
		name, _ := call["name"].(string)
		if name == "" || name == "submit" {
			continue
		}
		args, _ := json.Marshal(call["args"])
		hint := name + " " + clipTraceText(string(args), 180)
		switch name {
		case "search_oracle":
			items, _ := row["value"].([]any)
			for _, item := range items[:min(3, len(items))] {
				match, _ := item.(string)
				hint += " " + clipTraceText(match, 78)
			}
		case "read_oracle_symbol":
			items, _ := row["value"].([]any)
			for _, item := range items {
				d, _ := item.(map[string]any)
				hint += fmt.Sprintf(" %v %v:%v", d["symbol"], d["source"], d["line"])
			}
		}
		hints = append(hints, clipTraceText(hint, 300))
	}
	return hints
}
