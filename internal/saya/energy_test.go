package saya

// Tests for the energy modes: what each mode changes, what the cards' own
// draw counts as, and what is never claimed when no sensor answers.

import (
	"testing"
	"time"

	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/monitor"
)

// Each mode changes what it says it changes, and an unknown one changes
// nothing: the user's own choices stand.
func TestPolicyFor(t *testing.T) {
	for mode, want := range map[string]modePolicy{
		"auto":         {},
		"":             {},
		"nonsense":     {},
		"performance":  {goal: "fast"},
		"quality":      {long: true},
		"energy":       {goal: "balanced", sleep: 5},
		"background":   {goal: "balanced", slots: 1, sleep: 2},
		"long-context": {goal: "long"},
	} {
		if got := policyFor(mode); got != want {
			t.Errorf("mode %q gives %+v, want %+v", mode, got, want)
		}
	}
}

// The mode works on the user's goal: what the mode says goes, and what it
// does not say stays the user's.
func TestPlainFollowsMode(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	m := library.Model{} // a model with no limits of its own
	for _, c := range []struct {
		goal, mode     string
		context, slots int
	}{
		{"balanced", "", 8192, 1},
		{"balanced", "auto", 8192, 1},
		{"balanced", "performance", 4096, 1},   // the fast goal
		{"balanced", "long-context", 32768, 1}, // the long goal
		{"balanced", "quality", 65536, 2},      // a small card treated as a big one
		{"balanced", "energy", 8192, 1},
		{"many", "background", 8192, 1}, // the mode's balanced goal, one at a time
		{"fast", "performance", 4096, 1},
	} {
		e.mu.Lock()
		e.state.Settings.Goal, e.state.Settings.Mode = c.goal, c.mode
		e.mu.Unlock()
		r := e.plain(m)
		if r.Context != c.context || r.Slots != c.slots {
			t.Errorf("%s in %s mode: %d tokens and %d slots, want %d and %d", c.goal, c.mode, r.Context, r.Slots, c.context, c.slots)
		}
	}
	// On a big card the background mode still keeps one conversation at a
	// time, where its goal alone would run several.
	e.mu.Lock()
	e.devices = []llama.Device{{ID: "Vulkan0", Name: "one", Total: 24560, Free: 20000}}
	e.state.Settings.Goal, e.state.Settings.Mode = "many", "background"
	e.mu.Unlock()
	if r := e.plain(m); r.Context != 65536 || r.Slots != 1 {
		t.Errorf("background on a big card: %d tokens and %d slots, want 65536 and 1", r.Context, r.Slots)
	}
	// The user's own conversation length stands over any mode.
	e.mu.Lock()
	e.state.Settings.Goal, e.state.Settings.Mode, e.state.Settings.Context = "balanced", "performance", 12345
	e.mu.Unlock()
	if r := e.plain(m); r.Context != 12345 {
		t.Errorf("the user's own conversation length was overridden: %d", r.Context)
	}
}

// pinPower fixes what the cards' sensors say for one test.
func pinPower(t *testing.T, cards ...monitor.Card) {
	t.Helper()
	old := powerReading
	powerReading = func() []monitor.Card { return cards }
	t.Cleanup(func() { powerReading = old })
}

// The joules count from the second reading on: one reading alone cannot say
// what was drawn over any time.
func TestDrewNow(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	now := time.Now()
	e.drewNow(now, 0)
	e.mu.Lock()
	if e.drew.joules != 0 || e.drew.watts != 0 || !e.drew.at.Equal(now) {
		t.Errorf("the first reading: %+v", e.drew)
	}
	e.mu.Unlock()
	e.drewNow(now.Add(time.Second), 50)   // one second at 50 W
	e.drewNow(now.Add(3*time.Second), 50) // two more seconds at 50 W
	e.mu.Lock()
	j := e.drew.joules
	e.mu.Unlock()
	if j != 150 {
		t.Errorf("joules are %v, want 150", j)
	}
	// A gap of an hour or more says nothing about what happened in it.
	e.drewNow(now.Add(48*time.Hour), 50)
	e.mu.Lock()
	j = e.drew.joules
	e.mu.Unlock()
	if j != 150 {
		t.Errorf("a two-day gap was counted as %v joules", j)
	}
}

// A computer whose sensors answer is counted; a computer whose sensors do
// not answer claims nothing at all.
func TestEnergyCountsWhatSensorsSay(t *testing.T) {
	pinPressure(t, monitor.Pressure{})
	pinPower(t, monitor.Card{Name: "card1", PowerW: 100})
	e := newEngine(t, rx7900xtx)
	e.housekeeping() // the first reading sets the moment; no joules yet
	e.mu.Lock()
	v := e.energyViewLocked()
	e.mu.Unlock()
	if !v.Sensored || v.Watts != 100 || v.Joules != 0 || !v.GPUOnly {
		t.Errorf("the first reading claimed %+v", v)
	}
	time.Sleep(60 * time.Millisecond)
	e.housekeeping()
	e.mu.Lock()
	e.drew.tokens = 60
	v = e.energyViewLocked()
	e.mu.Unlock()
	if v.Joules <= 0 || v.Joules > 30 {
		t.Errorf("joules from 100 W over a blink: %v", v.Joules)
	}
	if v.PerJoule <= 0 {
		t.Errorf("no tokens per joule: %+v", v)
	}
	if s := e.Snapshot(); s.Energy.Joules <= 0 || !s.Energy.Sensored {
		t.Errorf("the GUI sees %+v", s.Energy)
	}
}

func TestNoSensorClaimsNothing(t *testing.T) {
	pinPressure(t, monitor.Pressure{})
	pinPower(t) // no card answers
	e := newEngine(t, rx7900xtx)
	e.housekeeping()
	e.housekeeping()
	e.mu.Lock()
	v := e.energyViewLocked()
	e.mu.Unlock()
	if v.Sensored || v.Watts != 0 || v.Joules != 0 || v.PerJoule != 0 {
		t.Errorf("zero watts were claimed as a measurement: %+v", v)
	}
}

// The energy mode stops idle models sooner than the user's own waiting does.
func TestEnergyModeStopsModelsSooner(t *testing.T) {
	pinPressure(t, monitor.Pressure{})
	pinPower(t)
	e := newEngine(t, rx7900xtx)
	e.mu.Lock()
	e.state.Settings.AutoTune = false // this test is about sleeping, not tuning
	e.mu.Unlock()
	useKnobs(t, knobs{ReplyMS: 20})
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.running[ggufID].used = time.Now().Add(-6 * time.Minute)
	e.mu.Unlock()
	e.housekeeping() // six idle minutes are nothing to the 20-minute default
	e.mu.Lock()
	_, still := e.running[ggufID]
	e.mu.Unlock()
	if !still {
		t.Fatal("the model slept before its time")
	}
	e.mu.Lock()
	e.state.Settings.Mode = "energy" // five idle minutes are enough now
	e.mu.Unlock()
	e.housekeeping()
	if !waitFor(10*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.running[ggufID] == nil
	}) {
		t.Error("the energy mode did not stop the idle model")
	}
}

// An unknown mode is refused, and no mode at all stays allowed: files saved
// before modes existed keep loading.
func TestSaveSettingsMode(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	if err := e.SaveSettings(Settings{Goal: "balanced", Mode: "nonsense"}); err == nil || err.Error() != "unknown mode" {
		t.Fatalf("an unknown mode was kept: %v", err)
	}
	if err := e.SaveSettings(Settings{Goal: "balanced"}); err != nil {
		t.Fatalf("no mode was refused: %v", err)
	}
	if err := e.SaveSettings(Settings{Goal: "balanced", Mode: "energy"}); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	mode := e.state.Settings.Mode
	e.mu.Unlock()
	if mode != "energy" {
		t.Errorf("the mode is %q, want energy", mode)
	}
}

// The energy view counts what the tuning wrote too, not only what the
// relay streamed: the joules cover every answer the cards wrote, so the
// tokens must cover the same answers, or the ratio lies.
func TestTuningCountsWhatItWrites(t *testing.T) {
	pinPressure(t, monitor.Pressure{})
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	e.mu.Lock()
	before := e.drew.tokens
	e.mu.Unlock()
	if err := e.Tune(ggufID, false); err != nil {
		t.Fatal(err)
	}
	waitTuned(e)
	e.mu.Lock()
	after := e.drew.tokens
	e.mu.Unlock()
	if after <= before {
		t.Errorf("the tuning wrote answers but the energy view counted none: %d before, %d after", before, after)
	}
}

// A new mode tunes the model again: what was measured for one goal and mode
// does not carry over to another.
func TestTuneKeyChangesWithMode(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	m, _, _ := e.model(ggufID)
	e.mu.Lock()
	before := e.tuneKeyLocked(m)
	e.state.Settings.Mode = "energy"
	after := e.tuneKeyLocked(m)
	e.state.Settings.Mode = ""
	e.mu.Unlock()
	if before == after {
		t.Error("changing the mode did not change the tuning key")
	}
}
