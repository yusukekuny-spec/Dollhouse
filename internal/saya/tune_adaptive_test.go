package saya

import (
	"errors"
	"math"
	"testing"
	"time"

	"dollhouse/engine/internal/llama"
)

func TestTuningMedianByGoal(t *testing.T) {
	samples := [3]llama.Speed{{Read: 100, Write: 100}, {Read: 500, Write: 20}, {Read: 200, Write: 15}}
	// Fast times are 10, 26, 35.83 seconds. Long times are 165, 57, 113.33.
	for goal, index := range map[string]int{"fast": 1, "long": 2} {
		got, spread, err := medianSpeed(goal, samples)
		if err != nil || got != samples[index] || spread <= 0 {
			t.Fatalf("%s: %v spread %v err %v", goal, got, spread, err)
		}
	}
	for _, bad := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		for _, speed := range []llama.Speed{{Read: bad, Write: 1}, {Read: 1, Write: bad}} {
			samples[1] = speed
			if _, _, err := medianSpeed("fast", samples); !errors.Is(err, errTiming) {
				t.Errorf("accepted %v", speed)
			}
		}
	}
}

func TestTuningNoise(t *testing.T) {
	rate := func(v float64) llama.Speed { return llama.Speed{Read: v, Write: v} }
	mid, spread, err := medianSpeed("fast", [3]llama.Speed{rate(95), rate(100), rate(105)})
	if err != nil {
		t.Fatal(err)
	}
	noisy := result{speed: mid, spread: spread}
	if improves("fast", noisy, result{speed: rate(106)}) || improves("fast", result{speed: rate(95)}, noisy) || improves("fast", result{speed: mid}, result{speed: rate(102)}) || !improves("fast", noisy, result{speed: rate(120)}) {
		t.Fatalf("unexpected threshold for spread %v", spread)
	}
}

func TestTuningVerification(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rates   [4]float64
		want    bool
		failure error
	}{
		{"gain", [4]float64{100, 125, 120, 105}, true, nil},
		{"drift", [4]float64{100, 125, 120, 119}, false, nil},
		{"lost gain", [4]float64{100, 125, 99, 100}, false, nil},
		{"invalid", [4]float64{100, 125, 0, 100}, false, errTiming},
		{"failed check", [4]float64{100, 125, 120, 100}, false, errWrong},
	} {
		t.Run(tc.name, func(t *testing.T) {
			i := 0
			base, after, keep, err := verifyPair("fast", func(candidate bool) (result, error) {
				if candidate != (i == 1 || i == 2) {
					t.Fatalf("order at %d", i)
				}
				v := tc.rates[i]
				i++
				if i == 4 && tc.failure == errWrong {
					return result{}, errWrong
				}
				return result{speed: llama.Speed{Read: v, Write: v}, passed: len(checks)}, nil
			})
			if keep != tc.want || !errors.Is(err, tc.failure) || (err == nil && i != 4) || (keep && (base.speed.Write != 105 || after.speed.Write != 120)) {
				t.Fatalf("%v %v keep %v err %v", base, after, keep, err)
			}
		})
	}
}

func TestTuningFailurePreservesRecord(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	m, _, _ := e.model(packID)
	recipe := e.plain(m)
	recipe.Draft = "dflash2"
	e.mu.Lock()
	key := e.tuneKeyLocked(m)
	old := Record{At: time.Now(), Goal: e.state.Settings.Goal, Best: recipe, Before: llama.Speed{Read: 1000, Write: 40}, After: llama.Speed{Read: 1000, Write: 90}}
	e.state.Tuned[key] = old
	err := e.Home.save(e.state)
	e.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	breakPacks(t, e, "combined")
	if err := e.Tune(packID, false); err != nil {
		t.Fatal(err)
	}
	waitTuned(e)
	e.mu.Lock()
	live := e.state.Tuned[key]
	busy := e.tuning != nil
	e.mu.Unlock()
	saved, err := e.Home.load()
	if err != nil || busy {
		t.Fatalf("busy %v load %v", busy, err)
	}
	for _, r := range []Record{live, saved.Tuned[key]} {
		if !r.At.Equal(old.At) || r.Best != recipe || r.After != old.After {
			t.Fatalf("lost record: %+v", r)
		}
	}
}
