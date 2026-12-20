package learn

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync"

	"github.com/wallyqs/boundaries.dev/internal/dspi"
)

// A single meter is shared by queue passes, parallel jobs and all nested
// requests in a DSPi module. Never replenish on a retry or an idle poll.
// A dollar threshold uses reported charges, not an estimate. It serializes
// requests and can be crossed by the final request.
type workBudget struct {
	mu                 sync.Mutex
	serial             chan struct{}
	calls, maxCalls    int
	charged, stopAfter float64
	exhausted          string
}

func (o *Options) configureWorkBudget() error {
	if o.ModelScope != "" && o.ModelScope != "all" && o.ModelScope != "acquisition" {
		return errors.New("--model-scope must be all or acquisition")
	}
	if o.MaxModelCalls < 0 || o.StopAfterUSD < 0 || math.IsInf(o.StopAfterUSD, 0) || math.IsNaN(o.StopAfterUSD) {
		return errors.New("model request and USD limits must be finite and nonnegative")
	}
	if o.MaxModelCalls > 0 || o.StopAfterUSD > 0 {
		o.spend = &workBudget{maxCalls: o.MaxModelCalls, stopAfter: o.StopAfterUSD}
		if o.StopAfterUSD > 0 {
			o.spend.serial = make(chan struct{}, 1)
		}
	}
	return nil
}

func (o Options) forAcquisition() Options {
	o.acquisitionModel = true
	if o.ModelScope == "acquisition" {
		o.ModelScope = ""
	}
	return o
}
func (o Options) modelDisabled() bool {
	if o.NoModel || o.ModelScope != "" && o.ModelScope != "all" {
		return true
	}
	if o.spend == nil {
		return false
	}
	o.spend.mu.Lock()
	defer o.spend.mu.Unlock()
	return o.spend.exhausted != ""
}

type meteredLM struct {
	dspi.LM
	budget   *workBudget
	ctx      context.Context
	progress func(WorkEvent)
	turn     *traceScope
}

func (m *meteredLM) Forward(req dspi.LMRequest) (dspi.LMResponse, error) {
	var none dspi.LMResponse
	b := m.budget
	if req.Config.N != nil && fmt.Sprint(req.Config.N) != "1" {
		return none, errors.New("model budget requires one generation per request")
	}
	ctx := m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if b.serial != nil {
		select {
		case <-ctx.Done():
			return none, ctx.Err()
		case b.serial <- struct{}{}:
		}
		defer func() { <-b.serial }()
	}
	if ctx.Err() != nil {
		return none, ctx.Err()
	}
	b.mu.Lock()
	if b.exhausted != "" {
		err := errors.New(b.exhausted)
		b.mu.Unlock()
		return none, err
	}
	b.calls++
	report := false
	if b.maxCalls > 0 && b.calls >= b.maxCalls {
		b.exhausted = fmt.Sprintf("Reached the %d-request model budget", b.maxCalls)
		report = true
	}
	b.mu.Unlock()
	// DSPi starts its callbacks before the budget can admit the request.
	// Count only calls we actually forward. For an untraced Fireworks
	// request the dollar meter still needs its own transport receipt.
	var receipt *traceCall
	if m.turn != nil {
		receipt = m.turn.pending
		if receipt != nil {
			m.turn.admit()
		} else if b.stopAfter > 0 {
			receipt = &traceCall{TraceCall: TraceCall{Model: m.Model()}}
			m.turn.pending = receipt
			defer func() { m.turn.pending = nil }()
		}
	}
	response, err := m.LM.Forward(req)
	if b.stopAfter > 0 {
		cost := receipt.charge(responseCharge(response, m.Model()))
		b.mu.Lock()
		if cost == nil {
			b.exhausted = "Provider charge unavailable with an active USD limit"
			report = true
		} else {
			b.charged += *cost
			if b.charged >= b.stopAfter {
				b.exhausted = fmt.Sprintf("Provider reported $%.6f against a $%.6f stop threshold", b.charged, b.stopAfter)
				report = true
			}
		}
		b.mu.Unlock()
	}
	if report && m.progress != nil {
		b.mu.Lock()
		msg := b.exhausted
		b.mu.Unlock()
		m.progress(WorkEvent{Kind: "stage", Phase: "budget", Message: msg + ". Continuing eligible local work without new provider requests."})
	}
	return response, err
}
