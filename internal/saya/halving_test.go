package saya

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"dollhouse/engine/internal/llama"
)

// TestHalvePlan says how many candidates go on after each round: the best
// third, rounded up, and never fewer than one.
func TestHalvePlan(t *testing.T) {
	if got := halvePlan(24, halveBudgets); !slices.Equal(got, []int{24, 8, 3}) {
		t.Errorf("24 candidates over three rounds planned %v, want [24 8 3]", got)
	}
	if got := halvePlan(9, halveBudgets); !slices.Equal(got, []int{9, 3, 1}) {
		t.Errorf("9 candidates planned %v, want [9 3 1]", got)
	}
	if got := halvePlan(3, halveBudgets); !slices.Equal(got, []int{3, 1}) {
		t.Errorf("3 candidates planned %v, want [3 1]: the round that narrows to one is the last", got)
	}
	if got := halvePlan(2, halveBudgets); !slices.Equal(got, []int{2, 1}) {
		t.Errorf("2 candidates planned %v, want [2 1]", got)
	}
	if got := halvePlan(1, halveBudgets); !slices.Equal(got, []int{1}) {
		t.Errorf("1 candidate planned %v, want [1]: there is nothing to narrow", got)
	}
	if got := halvePlan(0, halveBudgets); len(got) != 0 {
		t.Errorf("no candidates planned %v, want nothing", got)
	}
	// Fewer budgets than rounds of narrowing: the plan stops with them.
	if got := halvePlan(9, []time.Duration{time.Second, 2 * time.Second}); !slices.Equal(got, []int{9, 3}) {
		t.Errorf("9 candidates over two rounds planned %v, want [9 3]", got)
	}
}

// TestRoundsFor says how many measurement rounds fit in a budget. A very fast
// computer is still capped, and a budget that fits no round at all gets one.
func TestRoundsFor(t *testing.T) {
	size := work{read: 60, write: 12}
	// 60 tokens at 1000/s plus 12 at 100/s is 0.18 s a round: ten seconds
	// would fit 55 of them, but no candidate gets more than halveMaxRounds.
	if got := roundsFor(10*time.Second, llama.Speed{Read: 1000, Write: 100}, size); got != halveMaxRounds {
		t.Errorf("a fast computer measured %d rounds, want the cap of %d", got, halveMaxRounds)
	}
	// 60 tokens at 10/s plus 12 at 1/s is 18 s a round: ten seconds fit none,
	// and a candidate still gets one.
	if got := roundsFor(10*time.Second, llama.Speed{Read: 10, Write: 1}, size); got != 1 {
		t.Errorf("a slow computer measured %d rounds, want 1", got)
	}
	if got := roundsFor(120*time.Second, llama.Speed{Read: 10, Write: 1}, size); got != halveMaxRounds {
		t.Errorf("a slow computer with a long budget measured %d rounds, want the cap of %d", got, halveMaxRounds)
	}
	if got := roundsFor(0, llama.Speed{Read: 1000, Write: 100}, size); got != 1 {
		t.Errorf("no budget measured %d rounds, want 1", got)
	}
	if got := roundsFor(10*time.Second, llama.Speed{Read: 1000, Write: 100}, work{}); got != 1 {
		t.Errorf("no work measured %d rounds, want 1", got)
	}
	if got := roundsFor(10*time.Second, llama.Speed{}, size); got != 1 {
		t.Errorf("no speed measured %d rounds, want 1", got)
	}
}

// TestThinCandidates cuts a list evenly, so no part of it is missed.
func TestThinCandidates(t *testing.T) {
	all := make([]halveCandidate, 10)
	for i := range all {
		all[i] = halveCandidate{Label: string(rune('a' + i))}
	}
	got := thinCandidates(all, 3)
	want := []string{"a", "d", "g"} // every third, spread over the whole list
	if len(got) != 3 || got[0].Label != want[0] || got[1].Label != want[1] || got[2].Label != want[2] {
		t.Errorf("thinning 10 to 3 kept %v, want spread %v", got, want)
	}
	if got := thinCandidates(all, 24); len(got) != 10 {
		t.Errorf("thinning 10 to 24 kept %d, want all 10", len(got))
	}
	if got := thinCandidates(all, 0); len(got) != 0 {
		t.Errorf("thinning to 0 kept %d, want nothing", len(got))
	}
	// Nothing is kept twice.
	seen := make(map[string]bool)
	for _, c := range thinCandidates(all, 5) {
		if seen[c.Label] {
			t.Errorf("thinning kept %q twice", c.Label)
		}
		seen[c.Label] = true
	}
}

// testStep is a change to the settings, named as tuning names them.
func testStep(label string, set func(*llama.Recipe)) step {
	return step{label: label, set: set}
}

// TestCombinations lists the changes of two or more groups together, once per
// set of settings they land on.
func TestCombinations(t *testing.T) {
	base := llama.Recipe{Context: 4096, Slots: 1}
	g1 := []step{testStep("Threads 8", func(r *llama.Recipe) { r.Threads = 8 })}
	g2 := []step{testStep("Batch 2048", func(r *llama.Recipe) { r.Batch = 2048 })}
	got := combinations(base, [][]step{g1, g2})
	if len(got) != 1 {
		t.Fatalf("two groups of one step listed %d combinations, want 1: %v", len(got), got)
	}
	if got[0].Label != "Threads 8, Batch 2048" {
		t.Errorf("the combination is labelled %q, want both changes named", got[0].Label)
	}
	if got[0].Uses.Threads != 8 || got[0].Uses.Batch != 2048 || got[0].Uses.Context != 4096 {
		t.Errorf("the combination changed the wrong things: %+v", got[0].Uses)
	}
	// A group with one step and no other cannot combine with anything.
	if got := combinations(base, [][]step{g1}); len(got) != 0 {
		t.Errorf("one group listed %d combinations, want none", len(got))
	}
	// Empty groups are left out entirely.
	if got := combinations(base, [][]step{{}, g1, g2}); len(got) != 1 {
		t.Errorf("an empty group among two full ones listed %d combinations, want 1", len(got))
	}
	// Two steps that land on the same settings are listed once.
	g3 := []step{testStep("Batch 2048 again", func(r *llama.Recipe) { r.Batch = 2048 })}
	if got := combinations(base, [][]step{g1, g2, g3}); len(got) != 1 {
		t.Errorf("two steps landing together listed %d combinations, want 1", len(got))
	}
	// Steps that change nothing do not make a combination.
	nothing := []step{testStep("nothing", func(*llama.Recipe) {})}
	if got := combinations(base, [][]step{nothing, nothing}); len(got) != 0 {
		t.Errorf("steps that change nothing listed %d combinations, want none", len(got))
	}
}

// TestHalveCandidates puts every single change first, so no step is missed
// when the list is cut, and fills the rest with combinations.
func TestHalveCandidates(t *testing.T) {
	base := llama.Recipe{Context: 4096, Slots: 1}
	groups := [][]step{
		{testStep("Threads 8", func(r *llama.Recipe) { r.Threads = 8 })},
		{testStep("Batch 2048", func(r *llama.Recipe) { r.Batch = 2048 })},
		{testStep("nothing", func(*llama.Recipe) {})},
	}
	got := halveCandidates(base, groups, 0)
	if len(got) != 3 {
		t.Fatalf("listed %d candidates, want 3: %v", len(got), got)
	}
	// The two single changes come first, in the order the groups are given.
	if got[0].Label != "Threads 8" || got[1].Label != "Batch 2048" {
		t.Errorf("the singles are %q then %q, want them first in group order", got[0].Label, got[1].Label)
	}
	if got[2].Label != "Threads 8, Batch 2048" {
		t.Errorf("the last candidate is %q, want the combination", got[2].Label)
	}
	// A cap cuts the singles first, evenly.
	if got := halveCandidates(base, groups, 1); len(got) != 1 || got[0].Label != "Threads 8" {
		t.Errorf("a cap of 1 kept %v, want the first single only", got)
	}
	// No step that changes anything, no candidates.
	if got := halveCandidates(base, [][]step{{testStep("nothing", func(*llama.Recipe) {})}}, 0); len(got) != 0 {
		t.Errorf("only steps that change nothing listed %d candidates, want none", len(got))
	}
	if got := halveCandidates(base, nil, 0); len(got) != 0 {
		t.Errorf("no groups listed %d candidates, want none", len(got))
	}
}

// TestSuccessiveHalving measures every candidate a little, keeps the best
// third for longer, and checks the answers of the last round.
func TestSuccessiveHalving(t *testing.T) {
	var cands []halveCandidate
	for i := range 9 {
		cands = append(cands, halveCandidate{
			Label: string(rune('a' + i)),
			Uses:  llama.Recipe{Context: 4096, Slots: 1, Threads: i + 1},
		})
	}
	// Candidate i reads at 100*(i+1) tokens a second, so the last is fastest.
	speedOf := func(i int) llama.Speed { return llama.Speed{Read: float64(100 * (i + 1)), Write: 100} }
	budgets := []time.Duration{time.Second, 2 * time.Second, 3 * time.Second}
	type halveCall struct {
		label  string
		budget time.Duration
		last   bool
	}
	var calls []halveCall
	var progressCalls [][2]int
	measure := func(_ context.Context, c halveCandidate, budget time.Duration, last bool) (llama.Speed, error) {
		calls = append(calls, halveCall{c.Label, budget, last})
		return speedOf(int(c.Uses.Threads) - 1), nil
	}
	progress := func(round, left int) { progressCalls = append(progressCalls, [2]int{round, left}) }

	trials, found, winSpeed := successiveHalving(context.Background(), cands, budgets, "fast", measure, progress, nil)

	// Every candidate is measured once in the first round, the best three a
	// second time, and the winner a third time: thirteen measurements.
	if len(trials) != 13 {
		t.Errorf("took %d measurements, want 13", len(trials))
	}
	wantLabels := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "i", "h", "g", "i"}
	for i, want := range wantLabels {
		if i >= len(trials) || trials[i].Label != want {
			t.Errorf("measurement %d is %q, want %q (order: %v)", i, trials[i].Label, want, wantLabels)
			break
		}
	}
	// The first round measures all nine for its budget; the second re-measures
	// the best three, fastest first, for its own; the deciding round checks
	// the answers of the winner alone.
	var wantCalls []halveCall
	for _, l := range wantLabels[:9] {
		wantCalls = append(wantCalls, halveCall{l, time.Second, false})
	}
	wantCalls = append(wantCalls,
		halveCall{"i", 2 * time.Second, false},
		halveCall{"h", 2 * time.Second, false},
		halveCall{"g", 2 * time.Second, false},
		halveCall{"i", 3 * time.Second, true})
	if !slices.Equal(calls, wantCalls) {
		t.Errorf("the measurements were %v, want %v", calls, wantCalls)
	}
	// The fastest candidate wins, with its settings and its speed.
	if found.Label != "i" || found.Uses != cands[8].Uses {
		t.Errorf("the winner is %q, want the fastest candidate i with its settings", found.Label)
	}
	if winSpeed != speedOf(8) {
		t.Errorf("the winner's speed is %v, want %v", winSpeed, speedOf(8))
	}
	// Progress is announced once per round, with what is left in it.
	if len(progressCalls) != 3 || progressCalls[0] != [2]int{0, 9} || progressCalls[1] != [2]int{1, 3} || progressCalls[2] != [2]int{2, 1} {
		t.Errorf("progress was announced %v, want 9, then 3, then 1", progressCalls)
	}
	// No trial carries a note when everything worked.
	for _, tr := range trials {
		if tr.Note != "" {
			t.Errorf("trial %q carries the note %q although it worked", tr.Label, tr.Note)
		}
	}
}

// TestSuccessiveHalvingDropsWhatDoesNotWork drops candidates that fail or
// that answer worse, and says so in the record.
func TestSuccessiveHalvingDropsWhatDoesNotWork(t *testing.T) {
	cands := []halveCandidate{
		{Label: "broken", Uses: llama.Recipe{Context: 4096, Slots: 1, Threads: 1}},
		{Label: "worse", Uses: llama.Recipe{Context: 4096, Slots: 1, Threads: 2}},
		{Label: "slow", Uses: llama.Recipe{Context: 4096, Slots: 1, Threads: 3}},
		{Label: "fast", Uses: llama.Recipe{Context: 4096, Slots: 1, Threads: 4}},
	}
	// One budget: every candidate is measured once, with its answers checked.
	measure := func(_ context.Context, c halveCandidate, _ time.Duration, _ bool) (llama.Speed, error) {
		switch c.Label {
		case "broken":
			return llama.Speed{}, errors.New("the card said no")
		case "worse":
			return llama.Speed{Read: 900, Write: 90}, errWrong // fast, but wrong
		case "slow":
			return llama.Speed{Read: 100, Write: 10}, nil // answers, slowly
		default:
			return llama.Speed{Read: 200, Write: 10}, nil // answers, fastest of those that work
		}
	}
	trials, found, _ := successiveHalving(context.Background(), cands, []time.Duration{time.Second}, "fast", measure, nil, nil)
	if len(trials) != 4 {
		t.Fatalf("took %d measurements, want all 4 candidates measured", len(trials))
	}
	byLabel := map[string]Trial{}
	for _, tr := range trials {
		byLabel[tr.Label] = tr
	}
	if byLabel["broken"].Note == "" {
		t.Error("the candidate that did not work carries no note")
	}
	if byLabel["worse"].Note == "" {
		t.Error("the candidate whose answers got worse carries no note")
	}
	if found.Label != "fast" {
		t.Errorf("the winner is %q, want the fastest one that still answers", found.Label)
	}
}

// TestSuccessiveHalvingNothingWorks says so honestly: no winner, no speed.
func TestSuccessiveHalvingNothingWorks(t *testing.T) {
	cands := []halveCandidate{
		{Label: "a", Uses: llama.Recipe{Context: 4096, Slots: 1}},
		{Label: "b", Uses: llama.Recipe{Context: 4096, Slots: 1, Threads: 1}},
	}
	measure := func(context.Context, halveCandidate, time.Duration, bool) (llama.Speed, error) {
		return llama.Speed{}, errors.New("no")
	}
	trials, found, speed := successiveHalving(context.Background(), cands, halveBudgets, "fast", measure, nil, nil)
	if len(trials) != 2 {
		t.Errorf("took %d measurements, want both candidates tried", len(trials))
	}
	if found.Label != "" || speed != (llama.Speed{}) {
		t.Errorf("returned winner %q at %v, want no winner and no speed", found.Label, speed)
	}
}

// TestSuccessiveHalvingStopsWhenAsked keeps nothing half-done when tuning is
// cancelled or the engine is closing: measurements already finished are kept,
// the one in flight when the cancel arrived is not.
func TestSuccessiveHalvingStopsWhenAsked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cands := []halveCandidate{
		{Label: "a", Uses: llama.Recipe{Context: 4096, Slots: 1}},
		{Label: "b", Uses: llama.Recipe{Context: 4096, Slots: 1, Threads: 1}},
		{Label: "c", Uses: llama.Recipe{Context: 4096, Slots: 1, Threads: 2}},
	}
	called := 0
	measure := func(context.Context, halveCandidate, time.Duration, bool) (llama.Speed, error) {
		called++
		if called == 2 {
			cancel() // the wait is over while the second candidate is measured
		}
		return llama.Speed{Read: 100, Write: 10}, nil
	}
	trials, found, speed := successiveHalving(ctx, cands, halveBudgets, "fast", measure, nil, nil)
	if found.Label != "" || speed != (llama.Speed{}) {
		t.Errorf("returned winner %q at %v after cancelling, want nothing kept", found.Label, speed)
	}
	if len(trials) != 1 {
		t.Errorf("kept %d measurements after cancelling, want the one already finished and not the one in flight", len(trials))
	}
}

// TestSuccessiveHalvingOneCandidate checks the answers of the only candidate
// at once: there is nothing to narrow.
func TestSuccessiveHalvingOneCandidate(t *testing.T) {
	cands := []halveCandidate{{Label: "only", Uses: llama.Recipe{Context: 4096, Slots: 1}}}
	var last bool
	measure := func(_ context.Context, _ halveCandidate, _ time.Duration, l bool) (llama.Speed, error) {
		last = l
		return llama.Speed{Read: 100, Write: 10}, nil
	}
	trials, found, _ := successiveHalving(context.Background(), cands, halveBudgets, "fast", measure, nil, nil)
	if !last {
		t.Error("the only candidate was measured without checking its answers")
	}
	if len(trials) != 1 || found.Label != "only" {
		t.Errorf("measured %d times, winner %q, want the candidate itself", len(trials), found.Label)
	}
}

// TestHalveProgress names each round the way tuning announces it.
func TestHalveProgress(t *testing.T) {
	if got := halveProgress(0, 3, 9); got != "Measuring 9 settings for a short while" {
		t.Errorf("the first round is announced %q", got)
	}
	if got := halveProgress(1, 3, 3); got != "Measuring the 3 best settings for longer" {
		t.Errorf("a middle round is announced %q", got)
	}
	if got := halveProgress(2, 3, 1); got != "Measuring the 1 best settings properly" {
		t.Errorf("the deciding round is announced %q", got)
	}
	if got := halveProgress(0, 1, 1); got != "Measuring 1 settings for a short while" {
		t.Errorf("a single round is announced %q", got)
	}
}
