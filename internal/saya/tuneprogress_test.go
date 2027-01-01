package saya

import (
	"testing"
	"time"
)

// Tuning screens many settings before it decides. Each result shows as soon
// as it is measured, and the step count follows, so that tuning which works
// does not look stuck.
func TestTuningShowsEachResultAtOnce(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 20})
	give(t, e, qwenGGUF, qwenPack)
	if err := e.Tune(packID, false); err != nil {
		t.Fatal(err)
	}
	steps, most := 0, 0 // how often the list grew while tuning ran
	if !waitFor(2*time.Minute, func() bool {
		s := e.Snapshot()
		if s.Tuning == nil {
			return true
		}
		n := len(s.Tuning.Trials)
		if n > most {
			steps, most = steps+1, n
		}
		if n > 1 && n > s.Tuning.Planned {
			t.Errorf("%d results of %d planned", n, s.Tuning.Planned)
		}
		return false
	}) {
		t.Fatal("tuning did not end")
	}
	// 16 settings, then the best 6, then the best 2, after the start.
	if most < 25 || steps < 10 {
		t.Errorf("the list grew %d times to %d results, want one by one to at least 25", steps, most)
	}
}
