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
	for _, tc := range []struct {
		got, required int
		want          bool
	}{
		{0, -1, true}, {0, 0, true}, {3, 3, true}, {7, 3, true},
		{5, 3, false}, {1, 3, false}, {0, 4, false},
	} {
		if keepsAnswers(tc.got, tc.required) != tc.want {
			t.Errorf("got %b, required %b, want %t", tc.got, tc.required, tc.want)
		}
	}
}
