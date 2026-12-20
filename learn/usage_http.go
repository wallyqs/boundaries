package learn

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
)

// The native streaming client may omit the raw provider object when it
// materializes the normalized DSPi response. Read just the optional USD
// and usage metadata from bounded JSON replies on that same request.
// Never change the request, perform a second read, or retain its content.
type usageTransport struct {
	inner http.RoundTripper
	turn  *traceScope
}

func (t usageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r, err := t.inner.RoundTrip(req)
	if err != nil || r == nil || r.Body == nil || t.turn.pending == nil {
		return r, err
	}
	call := t.turn.pending
	call.exchanges++
	if r.ContentLength <= maxUsageReply {
		r.Body = &usageReader{ReadCloser: r.Body, call: call}
	}
	return r, nil
}

const maxUsageReply = tracePayloadLimit

type usageReader struct {
	io.ReadCloser
	mu   sync.Mutex
	call *traceCall
	data []byte
}

func (r *usageReader) Read(b []byte) (int, error) {
	n, err := r.ReadCloser.Read(b)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.call != nil {
		if n+len(r.data) > maxUsageReply {
			r.call, r.data = nil, nil
		} else {
			r.data = append(r.data, b[:n]...)
			if err == io.EOF {
				r.finish()
			}
		}
	}
	return n, err
}

func (r *usageReader) Close() error {
	r.mu.Lock()
	r.finish()
	r.mu.Unlock()
	return r.ReadCloser.Close()
}

func (r *usageReader) finish() {
	c := r.call
	if c == nil {
		return
	}
	raw := r.data
	r.data, r.call = nil, nil
	var m struct {
		Usage struct {
			USD        *float64 `json:"cost_usd"`
			Cost       *float64 `json:"cost"`
			Currency   string   `json:"currency"`
			Prompt     *int64   `json:"prompt_tokens"`
			Completion *int64   `json:"completion_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	u := m.Usage
	cost := u.USD
	if cost == nil && (u.Currency == "" || u.Currency == "USD") && (c.Model == "firerouter" || c.Model == "openai/firerouter") {
		cost = u.Cost
	}
	if cost != nil && providerCharge(*cost) != nil {
		c.priced++
		c.spent += *cost
	}
	if u.Prompt != nil && u.Completion != nil && *u.Prompt >= 0 && *u.Completion >= 0 {
		c.measured++
		c.sent += *u.Prompt
		c.received += *u.Completion
	}
}

// Both the work budget (before DSPi callbacks) and the final trace must
// see the same price, including when the client dropped raw provider data.
func (c *traceCall) charge(native *float64) *float64 {
	if c == nil || c.exchanges == 0 || c.exchanges == 1 && native != nil {
		return native
	}
	if c.exchanges != c.priced {
		// A normalized final response cannot price preceding attempts.
		return nil
	}
	return providerCharge(c.spent)
}

func (c *traceCall) reconcileUsage() {
	if c.exchanges == 0 {
		return
	}
	c.ProviderUSD = c.charge(c.ProviderUSD)
	if c.exchanges > 1 {
		c.InputTokens, c.OutputTokens = nil, nil
	}
	if c.exchanges == c.measured {
		if c.InputTokens == nil {
			c.InputTokens = c.sent
		}
		if c.OutputTokens == nil {
			c.OutputTokens = c.received
		}
	}
}
