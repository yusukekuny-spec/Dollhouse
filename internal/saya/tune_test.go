package saya

// Tests for weighing the measured speeds: a rate the engine reports that is
// not a real one must be refused where it is taken in, not averaged in as
// though it had been measured. See validRate and the guards in try and
// measure.

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

func TestValidRate(t *testing.T) {
	for _, c := range []struct {
		name  string
		rate  float64
		valid bool
	}{
		{"a real rate", 40, true},
		{"a very small one", 1e-9, true},
		{"zero", 0, false},
		{"a negative one", -5, false},
		{"not a number", math.NaN(), false},
		{"infinite", math.Inf(1), false},
		{"minus infinite", math.Inf(-1), false},
	} {
		if got := validRate(c.rate); got != c.valid {
			t.Errorf("%s: validRate(%v) = %v, want %v", c.name, c.rate, got, c.valid)
		}
	}
}

// A measured speed that is not a real rate is refused where it is taken in:
// the round is not weighed, and the tuning hears that it could not be
// measured rather than a number built from nonsense.
func TestMeasureRefusesARateThatIsNotReal(t *testing.T) {
	server := func(rate string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"choices":[{"message":{"content":"ok"}}],"timings":{"prompt_per_second":%s,"predicted_per_second":%s},"usage":{"completion_tokens":20}}`, rate, rate)
		}))
	}
	e := newEngine(t, rx7900xtx)
	ctx := context.Background()
	w := work{read: 200, write: 32}

	bad := server("-5")
	defer bad.Close()
	if _, err := e.measure(ctx, &llama.Process{URL: bad.URL, Key: "k"}, llama.Recipe{}, "quick", w, 0); err != errTiming {
		t.Errorf("a negative rate was weighed: err = %v, want errTiming", err)
	}

	// A real rate is measured and weighed as it came.
	good := server("40")
	defer good.Close()
	s, err := e.measure(ctx, &llama.Process{URL: good.URL, Key: "k"}, llama.Recipe{}, "quick", w, 0)
	if err != nil {
		t.Fatalf("a real rate was refused: %v", err)
	}
	if s.Read != 40 || s.Write != 40 {
		t.Errorf("speed = %+v, want the measured rates", s)
	}
}

func TestKeepEachBaselineAnswer(t *testing.T) {
	required := answerSet{0: true, 2: true}
	if !(answerSet{0: true, 1: true, 2: true}).retains(required) {
		t.Fatal("a superset must pass")
	}
	if (answerSet{0: true, 1: true}).retains(required) {
		t.Fatal("an equal count cannot replace a missing answer")
	}
}

func TestCancelBeforePublishingTuning(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	trial := &tuning{key: "cancel-before-save", cancel: cancel}
	e.mu.Lock()
	e.tuning = trial
	e.mu.Unlock()
	e.CancelTuning()
	e.finishTuning(ctx, trial, library.Model{Name: "sample"}, Record{}, nil, nil)
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, saved := e.state.Tuned[trial.key]; saved || e.tuning != nil {
		t.Fatal("cancelled search published or remained active")
	}
}

func TestConfirmedGainBoundary(t *testing.T) {
	for _, tc := range []struct {
		complete     bool
		gain, spread float64
		want         bool
	}{
		{true, 0.02999, 0, false},
		{true, 0.03, 0, true},
		{true, 0.04, 0.02, false},
		{true, 0.04, 0.019, true},
		{false, 0.25, 0, false},
		{true, math.Inf(1), 0, false},
		{true, math.NaN(), 0, false},
	} {
		if confirmedGain(tc.complete, tc.gain, tc.spread) != tc.want {
			t.Errorf("unexpected tuning decision: %+v", tc)
		}
	}
}
