package saya

// Tests for the request metrics: what a request counts when it comes in and
// goes, what the endpoint says, and that the counting belongs to one engine
// alone. See metrics.go.

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/monitor"
)

// The mean is kept as the measures come, a phase a request never reached is
// not counted, and one engine's counting is no other's.
func TestMetricsIsolation(t *testing.T) {
	var a, b Engine
	for i := 1; i <= 1000; i++ {
		a.recordRequest(time.Duration(i)*time.Millisecond, 0, -1, true)
	}
	if a.metrics.Latency != (timing{Count: 1000, Mean: 500.5, Max: 1000}) {
		t.Errorf("latency = %+v", a.metrics.Latency)
	}
	if a.metrics.First.Count != 0 || b.metrics.Total != 0 {
		t.Errorf("a phase never reached was counted, or another engine's counting moved: %+v %+v", a.metrics, b.metrics)
	}
}

// A streamed request counts its whole time, its wait and its first byte; a
// request that never reached the engine counts as a failure and in nothing
// else.
func TestMetricsPass(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	m := Module{ID: "aria", Priority: 1}
	for body, status := range map[string]int{
		`{"stream":true,"messages":[{"role":"user","content":"private-prompt"}]}`: 200,
		`bad`: 400,
	} {
		w := httptest.NewRecorder()
		e.pass(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)), m)
		if w.Code != status {
			t.Fatal(w.Code, w.Body)
		}
	}
	a := e.metrics
	if a.Total != 2 || a.Failures != 1 {
		t.Fatalf("%+v", a)
	}
	if a.Latency.Count != 2 || a.Wait.Count != 1 || a.First.Count != 1 || a.First.Mean <= 0 || a.First.Max > a.Latency.Max {
		t.Fatalf("%+v", a)
	}
}

// The endpoint answers the window with the counts and the cards' own
// numbers, and shows nothing of what was asked. It is no website's and no
// other computer's to read.
func TestMetricsEndpoint(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	pinPower(t, monitor.Card{Name: "card1", GPUBusyPct: 5, VRAMUsedBytes: 1 << 30, VRAMTotalBytes: 24 << 30, PowerW: 100})
	w := httptest.NewRecorder()
	e.pass(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"stream":true,"messages":[{"role":"user","content":"private-prompt"}]}`)), Module{ID: "aria", Priority: 1})
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	cookie, token := windowToken(t, e, s.URL)
	code, body := ask(t, "GET", s.URL+"/api/metrics", "", "Cookie", cookie, "X-Saya", token)
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var res struct {
		Requests requestMetrics
		Cards    []monitor.Card
	}
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatal(err, body)
	}
	if strings.Contains(body, "private-prompt") {
		t.Error("the endpoint showed what was asked")
	}
	if res.Requests.Total != 1 || res.Requests.Latency.Count != 1 || res.Requests.First.Count != 1 {
		t.Errorf("%+v", res.Requests)
	}
	if len(res.Cards) != 1 || res.Cards[0].Name != "card1" || res.Cards[0].VRAMTotalBytes != 24<<30 {
		t.Errorf("the cards did not come through: %+v", res.Cards)
	}
	if got, _ := ask(t, "GET", s.URL+"/api/metrics", ""); got != 403 {
		t.Errorf("without the window's cookie: %d", got)
	}
	if got, _ := ask(t, "GET", s.URL+"/api/metrics", "", "Cookie", cookie, "X-Saya", token, "Origin", "https://example.com"); got != 403 {
		t.Errorf("from another web site: %d", got)
	}
}
