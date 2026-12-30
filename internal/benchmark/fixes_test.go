package benchmark

import (
	"context"
	"testing"
)

// The gap is measured against the second fastest build, not against
// whichever build happened to run first.
func TestMatchGapIsAgainstTheRunnerUp(t *testing.T) {
	speeds := map[string]float64{"slow": 10, "fast": 30, "middle": 20}
	run := func(ctx context.Context, build, model string) (Report, error) {
		return Report{Summary: []Summary{{Test: "tg", Kind: Decode, TokensPerSec: speeds[build]}}}, nil
	}
	res, err := Match(context.Background(), "m", []string{"slow", "fast", "middle"}, run)
	if err != nil {
		t.Fatal(err)
	}
	if res.Best != "fast" {
		t.Errorf("best = %q, want fast", res.Best)
	}
	if res.Gap < 0.499 || res.Gap > 0.501 {
		t.Errorf("gap = %.3f, want 0.5: 30 against the runner-up 20", res.Gap)
	}
	if len(res.Change) != 1 || res.Change[0].Before != 20 || res.Change[0].After != 30 {
		t.Errorf("the change compares the wrong reports: %+v", res.Change)
	}
}
