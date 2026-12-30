package saya

import (
	"net/http"
	"time"

	"dollhouse/engine/internal/monitor"
)

// What the relay has served, counted while it runs and gone when it closes.
// The counts say how many requests came in, how long each took, how long each
// waited for its turn, and when a streamed answer first had a byte to show.
// Nothing of the requests themselves is kept — not their words, not their
// prompts. What is counted of the beginnings is counted apart, in prefix.go.

// timing is the running count of one measure: how many were taken, the mean
// and the most, in milliseconds. The mean is kept as the measures come, so
// no history is held to work it out later.
type timing struct {
	Count uint64  `json:"count"`
	Mean  float64 `json:"mean_ms"`
	Max   float64 `json:"max_ms"`
}

// add takes one measure. A negative duration says the phase was never
// reached — a request that never waited, an answer that was never streamed —
// and is not counted at all, rather than counted as though it took no time.
func (t *timing) add(d time.Duration) {
	if d < 0 {
		return
	}
	ms := float64(d) / float64(time.Millisecond)
	t.Count++
	t.Mean += (ms - t.Mean) / float64(t.Count)
	t.Max = max(t.Max, ms)
}

// requestMetrics is what the relay has served since Saya opened. Total
// counts every request that came in, finished well or not; Failures are those that did not finish
// well: turned away, broken, or left mid-answer. A measure a request never
// reached is not counted in it, so the counts of the phases differ and say
// how many requests reached each.
type requestMetrics struct {
	Total    uint64 `json:"total"` // every request, failures included; it was "completed", which read as only the good ones
	Failures uint64 `json:"failures"`
	Latency  timing `json:"latency"`           // the whole request, beginning to end
	Wait     timing `json:"wait"`              // held and queued before the engine was reached
	First    timing `json:"stream_first_body"` // a streamed answer's first byte; nothing when none streamed
}

// recordRequest counts one request that pass took in.
func (e *Engine) recordRequest(latency, wait, first time.Duration, success bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m := &e.metrics
	m.Total++
	if !success {
		m.Failures++
	}
	m.Latency.add(latency)
	m.Wait.add(wait)
	m.First.add(first)
}

// serveMetrics answers GET /api/metrics: what the relay has served since
// Saya opened, and what the cards say right now. The card numbers are the
// kernel's own, read through the same seam the energy view reads them
// (powerReading, which is monitor.Cards on the real computer): a number
// that is zero is a number the kernel did not report, not a zero reading.
// Nothing is changed on a card, and no request's words are shown — only
// the counts and the times.
func (e *Engine) serveMetrics(w http.ResponseWriter, _ *http.Request) {
	e.mu.Lock()
	requests := e.metrics
	e.mu.Unlock()
	cards := powerReading()
	if cards == nil {
		cards = []monitor.Card{}
	}
	reply(w, http.StatusOK, map[string]any{"requests": requests, "cards": cards})
}
