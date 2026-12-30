package benchmark

// Tests for matching the builds against each other: what ranks, what says
// why it could not be measured, and what is never invented.

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// report makes a report with one write test at the given speed and one read
// test at the given speed.
func report(model string, write, read float64) Report {
	return Report{Model: model, Summary: []Summary{
		{Test: "tg128", Kind: Decode, TokensPerSec: write},
		{Test: "pp512", Kind: Prefill, TokensPerSec: read},
	}}
}

func TestMatchRanksWhatWasMeasured(t *testing.T) {
	runs := map[string]func(context.Context, string, string) (Report, error){
		"slow": func(context.Context, string, string) (Report, error) { return report("m", 100, 4000), nil },
		"fast": func(context.Context, string, string) (Report, error) { return report("m", 200, 4000), nil },
		"gone": func(context.Context, string, string) (Report, error) {
			return Report{}, errors.New("the build does not run")
		},
		"quiet": func(context.Context, string, string) (Report, error) { return Report{Model: "m"}, nil },
	}
	run := func(ctx context.Context, build, model string) (Report, error) { return runs[build](ctx, build, model) }
	res, err := Match(context.Background(), "m.gguf", []string{"slow", "fast", "gone", "quiet"}, run)
	if err != nil {
		t.Fatal(err)
	}
	if res.Model != "m.gguf" || len(res.Races) != 4 {
		t.Fatalf("the match kept the wrong shape: %+v", res)
	}
	if res.Best != "fast" {
		t.Errorf("the fastest is %q, want fast", res.Best)
	}
	// The fastest write test decides, not the read test: 200 against 100.
	if res.Gap != 1.0 {
		t.Errorf("the gap is %v, want 1 (100%% faster)", res.Gap)
	}
	// A build that failed says why and never counts as slow.
	if got := res.Races[2]; got.Speed != 0 || got.Why != "the build does not run" || got.Report != nil {
		t.Errorf("a broken build was counted: %+v", got)
	}
	// A build that measured nothing says so too.
	if got := res.Races[3]; got.Speed != 0 || !strings.Contains(got.Why, "measured nothing") {
		t.Errorf("an empty report was counted: %+v", got)
	}
	// The change is from the next fastest to the fastest, test by test.
	if len(res.Change) != 2 {
		t.Fatalf("the change has %d tests, want 2", len(res.Change))
	}
	if c := res.Change[0]; c.Test != "tg128" || c.Before != 100 || c.After != 200 || c.Percent != 100 {
		t.Errorf("the write test change is %+v", c)
	}
	md := res.Markdown()
	for _, want := range []string{"# Match: m.gguf", "fast: 200.0 tokens/s writing — the fastest here", "slow: 100.0 tokens/s writing", "gone: not measured", "quiet: not measured", "100% faster"} {
		if !strings.Contains(md, want) {
			t.Errorf("the report is missing %q:\n%s", want, md)
		}
	}
}

// Ties keep the order they were run in, and a tie says nothing about a gap.
func TestMatchTies(t *testing.T) {
	run := func(context.Context, string, string) (Report, error) { return report("m", 100, 0), nil }
	res, err := Match(context.Background(), "m", []string{"a", "b"}, run)
	if err != nil {
		t.Fatal(err)
	}
	if res.Best != "a" {
		t.Errorf("the winner of a tie is %q, want the first run", res.Best)
	}
	if res.Gap != 0 {
		t.Errorf("a tie has a gap of %v", res.Gap)
	}
	if strings.Contains(res.Markdown(), "faster than") {
		t.Error("a tie claimed a faster build")
	}
}

// Nothing measured is a match with reasons, not a failure.
func TestMatchNothingMeasured(t *testing.T) {
	run := func(context.Context, string, string) (Report, error) { return Report{}, errors.New("no bench program") }
	res, err := Match(context.Background(), "m", []string{"a", "b"}, run)
	if err != nil {
		t.Fatalf("a match where nothing ran failed: %v", err)
	}
	if res.Best != "" || len(res.Races) != 2 {
		t.Errorf("the shape is wrong: %+v", res)
	}
	if !strings.Contains(res.Markdown(), "Nothing could be measured") {
		t.Errorf("the report claims something:\n%s", res.Markdown())
	}
}

// The match itself fails only when there is nothing to do at all.
func TestMatchRefusals(t *testing.T) {
	run := func(context.Context, string, string) (Report, error) { return report("m", 1, 0), nil }
	if _, err := Match(context.Background(), "", []string{"a"}, run); err == nil {
		t.Error("a match without a model did not refuse")
	}
	if _, err := Match(context.Background(), "m", nil, run); err == nil {
		t.Error("a match without builds did not refuse")
	}
	if _, err := Match(context.Background(), "m", []string{"a"}, nil); err == nil {
		t.Error("a match without a way to measure did not refuse")
	}
}

func TestMatchSameBuildTwiceUsesDistinctResults(t *testing.T) {
	calls := 0
	run := func(_ context.Context, _, model string) (Report, error) {
		calls++
		return report(model, float64(50*calls), 400), nil
	}
	got, err := Match(context.Background(), "m", []string{"cpu", "cpu"}, run)
	if err != nil || len(got.Races) != 2 || got.Best != "cpu" || got.Gap != 1 {
		t.Fatalf("same-build comparison: %+v, %v", got, err)
	}
}
