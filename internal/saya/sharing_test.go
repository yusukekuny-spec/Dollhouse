package saya

// Tests for lending memory, fair turns and tuning, in situations that the
// stand-in engines only meet when their knobs say so.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/monitor"
)

// When the list of cards comes back shorter between two looks, Lease must say
// so, and must not stop with the engine's lock held. Lease looks at the cards
// once before its first plan, so the second look comes after it had to
// unload a model to make room.
func TestShorterCardListDoesNotLockSaya(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	useKnobs(t, knobs{CardsOnce: true})
	type answer struct {
		err   error
		panic any
	}
	done := make(chan answer, 1)
	go func() {
		var a answer
		defer func() { a.panic = recover(); done <- a }()
		_, a.err = e.Lease(context.Background(), "aria", 12000, 0, time.Minute)
	}()
	select {
	case a := <-done:
		if a.panic != nil {
			t.Fatalf("Lease panicked: %v", a.panic)
		}
		if a.err == nil || !strings.Contains(a.err.Error(), "not seen any more") {
			t.Errorf("memory was promised on a card that is not seen any more: %v", a.err)
		}
		// When Lease gives up it loads the model it moved out of the way
		// again, in the background, and that load takes the lock for a
		// moment; a lock Lease left held would stay held.
		if !waitFor(5*time.Second, func() bool {
			if !e.mu.TryLock() {
				return false
			}
			e.mu.Unlock()
			return true
		}) {
			t.Fatal("the engine's lock is still held")
		}
	case <-time.After(10 * time.Second):
		t.Error("Lease did not return and the engine's lock is held")
		e.mu.Unlock() // only so that the test can end
		<-done
	}
}

// When an unload gives up waiting for a reply, Saya still notices if the
// model's program later ends by itself, and loads it again when needed.
func TestCrashAfterAbortedUnloadIsNoticed(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	r, err := e.hold(e.ctx, ggufID) // a reply is being written
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	e.takeRoom(ctx)
	if err := e.evict(ctx, r, "test"); err == nil {
		t.Fatal("the unload should give up while the reply is written")
	}
	e.giveRoom()
	e.release(r)
	r.stop() // now the program ends by itself, as after a crash
	gone := waitFor(3*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.running[ggufID] == nil
	})
	if !gone {
		t.Fatal("the model's program has ended, but Saya still lists the model as ready")
	}
	again, err := e.hold(e.ctx, ggufID)
	if err != nil || again == r {
		t.Fatalf("the model was not loaded again: %v", err)
	}
	e.release(again)
}

// A program that ends while an unload waits for its reply is not put back as
// ready when the unload gives up.
func TestCrashWhileUnloadWaitsIsNoticed(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	r, err := e.hold(e.ctx, ggufID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.takeRoom(ctx)
	gaveUp := make(chan error, 1)
	go func() { gaveUp <- e.evict(ctx, r, "test") }()
	r.stop()
	<-r.done
	cancel()
	if err := <-gaveUp; err == nil {
		t.Fatal("the unload should give up while the reply is written")
	}
	e.giveRoom()
	e.release(r)
	e.mu.Lock()
	still := e.running[ggufID] == r
	e.mu.Unlock()
	if still {
		t.Error("the model's program ended during the unload, and the model is still listed")
	}
}

// calm pins the pressure reading, so that a test does not depend on how
// busy the computer running it happens to be.
func calm(t *testing.T) {
	t.Helper()
	old := pressureReading
	pressureReading = func() (monitor.Pressure, error) { return monitor.Pressure{}, nil }
	t.Cleanup(func() { pressureReading = old })
}

// Automatic tuning gives way to a request, and then waits longer before it
// tries again, and not at all while a module asks things.
func TestAutoTuningDoesNotChurn(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	calm(t)
	useKnobs(t, knobs{ReplyMS: 50})
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	quiet := func(d time.Duration, asked time.Time) bool { // says whether tuning started
		e.mu.Lock()
		e.last, e.asked = time.Now().Add(-d), asked
		e.mu.Unlock()
		e.housekeeping()
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.tuning != nil
	}
	if !quiet(2*time.Minute, time.Time{}) {
		t.Fatal("tuning did not start after a quiet minute")
	}
	waitFor(5*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.running[ggufID] == nil
	})
	r, err := e.hold(e.ctx, ggufID) // a module asks something
	if err != nil {
		t.Fatal(err)
	}
	e.release(r)
	waitTuned(e)
	ready := func() bool { // tuning loads the model again when it stops
		e.mu.Lock()
		defer e.mu.Unlock()
		r := e.running[ggufID]
		return r != nil && r.state == "ready" && r.busy == 0
	}
	waitFor(10*time.Second, ready)
	if quiet(2*time.Minute, time.Time{}) {
		t.Fatal("tuning started again after one more quiet minute")
	}
	if quiet(6*time.Minute, time.Now().Add(-time.Minute)) {
		t.Fatal("tuning started a minute after a module asked something")
	}
	if !quiet(6*time.Minute, time.Time{}) {
		t.Fatal("tuning did not try again after five quiet minutes")
	}
	e.CancelTuning()
	waitTuned(e)
	waitFor(10*time.Second, ready)
	if quiet(6*time.Minute, time.Time{}) {
		t.Error("after two tries that gave way, tuning should wait 15 minutes")
	}
	e.CancelTuning()
	waitTuned(e)
}

// When the computer is stalled waiting for memory, automatic tuning waits:
// it does not start, one already running is stopped, and the user is told.
func TestAutoTuningWaitsForACalmComputer(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 50})
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	old := pressureReading
	defer func() { pressureReading = old }()
	stall := func(on bool) { // the kernel's stall numbers, pinned
		if on {
			pressureReading = func() (monitor.Pressure, error) {
				return monitor.Pressure{Memory: monitor.Resource{SomeAvg10: 15}}, nil
			}
			return
		}
		pressureReading = func() (monitor.Pressure, error) { return monitor.Pressure{}, nil }
	}
	ready := func() bool { // the model is back and waiting
		e.mu.Lock()
		defer e.mu.Unlock()
		r := e.running[ggufID]
		return r != nil && r.state == "ready" && r.busy == 0
	}
	quiet := func() bool { // housekeeping looks at a model nobody asked about, and says whether tuning started
		e.mu.Lock()
		e.last, e.asked = time.Now().Add(-10*time.Minute), time.Time{}
		e.mu.Unlock()
		e.housekeeping()
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.tuning != nil
	}
	said := func(what string) bool { // the user was told
		e.mu.Lock()
		defer e.mu.Unlock()
		for _, ev := range e.events {
			if strings.Contains(ev.Text, what) {
				return true
			}
		}
		return false
	}
	stall(false)
	if !quiet() {
		t.Fatal("tuning did not start on a calm computer")
	}
	e.CancelTuning()
	waitTuned(e)
	waitFor(10*time.Second, ready) // tuning loads the model again when it stops

	stall(true)
	if quiet() {
		t.Error("tuning started while the computer is stalled on memory")
	}
	if !said("stalled") {
		t.Error("the user was not told that tuning waits")
	}

	stall(false)
	if !quiet() {
		t.Fatal("tuning did not start again once the computer is calm")
	}
	stall(true)
	e.housekeeping() // a running automatic tuning is stopped
	waitTuned(e)
	e.mu.Lock()
	still := e.tuning != nil
	e.mu.Unlock()
	if still {
		t.Error("a running automatic tuning was not stopped by memory pressure")
	}
	stall(false)
	e.housekeeping()
	if !said("calm again") {
		t.Error("the user was not told that the computer is calm again")
	}
}

// When no setting changes the speed and only the measurement varies, tuning
// keeps the starting settings.
func TestTuningDoesNotKeepNoise(t *testing.T) {
	kept, runs := 0, 5
	for i := range runs {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			e := newEngine(t, rx7900xtx)
			useKnobs(t, knobs{Noise: 0.04})
			give(t, e, qwenPack)
			if err := e.Tune(packID, false); err != nil {
				t.Fatal(err)
			}
			waitTuned(e)
			m, _, _ := e.model(packID)
			e.mu.Lock()
			rec, ok := e.state.Tuned[e.tuneKeyLocked(m)]
			e.mu.Unlock()
			if !ok || rec.Confidence == "" {
				t.Fatalf("tuning did not finish: %+v", rec)
			}
			if rec.Best != e.plain(m) {
				kept++
				t.Logf("kept %+v: %s", rec.Best, rec.Confidence)
			}
		})
	}
	if kept > 0 {
		t.Errorf("in %d of %d runs tuning kept a setting that changes nothing", kept, runs)
	}
}

// When the confirming measurements do not all work, tuning keeps the starting
// settings and says the confirmation did not finish, instead of calling the
// change no gain.
func TestTuningDoesNotKeepAnUnconfirmedChange(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	// Halving screens 24 settings and narrows them in three rounds. Six of
	// the settings guess with DFlash 2 in the first round (the bare change
	// and five combinations), five more reach the second round, and the
	// three that reach the deciding round are the fourteenth dflash2 start.
	// The confirming rounds then measure the DFlash 2 winner three more
	// times, so they meet the refusal from the fifteenth on and cannot
	// finish.
	useKnobs(t, knobs{D2Late: 15})
	give(t, e, qwenPack)
	if err := e.Tune(packID, false); err != nil {
		t.Fatal(err)
	}
	waitTuned(e)
	m, _, _ := e.model(packID)
	e.mu.Lock()
	rec, ok := e.state.Tuned[e.tuneKeyLocked(m)]
	e.mu.Unlock()
	if !ok {
		t.Fatal("tuning left no record")
	}
	if rec.Best != e.plain(m) {
		t.Errorf("a change was kept without a full confirmation: %+v", rec)
	}
	if rec.After.Write != rec.Before.Write {
		t.Errorf("nothing was changed, but after is %v and before is %v", rec.After, rec.Before)
	}
	if !strings.Contains(rec.Confidence, "confirming rounds") {
		t.Errorf("the record does not say the confirmation did not finish: %q", rec.Confidence)
	}
}

// Tuning unloads every model to measure on a quiet computer, and loads every
// one of them again afterwards.
func TestTuningBringsBackEveryModel(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack, qwenGGUF)
	for _, id := range []string{packID, ggufID} {
		if err := e.Load(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Tune(ggufID, false); err != nil {
		t.Fatal(err)
	}
	waitTuned(e)
	ok := waitFor(5*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.running[packID] != nil && e.running[ggufID] != nil
	})
	if !ok {
		e.mu.Lock()
		defer e.mu.Unlock()
		t.Errorf("after tuning, loaded: pack %v, model file %v", e.running[packID] != nil, e.running[ggufID] != nil)
	}
}

// A tuning that finds nothing that works leaves automatic tuning on for the
// other models, tries that model again another day, and gives up on it only
// after three such tunings in a row.
func TestOneFailedTuningKeepsAutoTuneOn(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	m, _, _ := e.model(ggufID)
	broken := filepath.Join(e.Home.Engines(), llama.Version, "vulkan", "broken")
	if err := os.WriteFile(broken, []byte("start"), 0o644); err != nil {
		t.Fatal(err)
	}
	for try := 1; try <= 3; try++ {
		if err := e.Tune(ggufID, true); err != nil {
			t.Fatal(err)
		}
		waitTuned(e)
		e.mu.Lock()
		auto, rec := e.state.Settings.AutoTune, e.state.Tuned[e.tuneKeyLocked(m)]
		now := e.tuneDueLocked(m, time.Now())
		tomorrow := e.tuneDueLocked(m, time.Now().Add(25*time.Hour))
		e.mu.Unlock()
		switch {
		case !auto:
			t.Fatal("one failed start of one model switched automatic tuning off for all models")
		case rec.Failures != try:
			t.Fatalf("after %d failed tunings, %d are counted", try, rec.Failures)
		case now:
			t.Fatal("a model that failed is tuned again at once")
		case tomorrow != (try < 3):
			t.Fatalf("after %d failed tunings, trying again tomorrow is %v", try, tomorrow)
		}
	}
}

// While tuning that the user started holds the room, a module's request is
// answered at once with a reason and a time to try again, and tuning lets
// requests through after its current trial.
func TestRequestsGetThroughDuringManualTuning(t *testing.T) {
	was := pauseQuiet
	pauseQuiet = 300 * time.Millisecond
	t.Cleanup(func() { pauseQuiet = was })
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 20})
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	if err := e.Tune(ggufID, false); err != nil {
		t.Fatal(err)
	}
	waitFor(5*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.running[ggufID] == nil
	})
	ask := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		body := `{"model":"` + ggufID + `","messages":[{"role":"user","content":"Hello"}]}`
		e.pass(w, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)), Module{ID: "aria", Priority: 1})
		return w
	}
	w := ask()
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "tuning") {
		t.Fatalf("while tuning holds the room, a request got %d %q", w.Code, w.Body.String())
	}
	through := waitFor(10*time.Second, func() bool { return ask().Code == http.StatusOK })
	e.mu.Lock()
	tuning := e.tuning != nil
	e.mu.Unlock()
	if !through || !tuning {
		t.Fatalf("a request got through: %v; tuning was still under way: %v", through, tuning)
	}
	resumed := waitFor(10*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.tuning != nil && e.tuning.holds && e.running[ggufID] == nil
	})
	if !resumed {
		t.Fatal("tuning did not go on after the requests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := e.hold(ctx, ggufID) // waiting for the room pauses tuning too
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	tuning = e.tuning != nil
	e.mu.Unlock()
	e.release(r)
	if !tuning {
		t.Error("the request waited for the whole tuning")
	}
	waitTuned(e)
	m, _, _ := e.model(ggufID)
	e.mu.Lock()
	_, tuned := e.state.Tuned[e.tuneKeyLocked(m)]
	e.mu.Unlock()
	if !tuned {
		t.Error("tuning did not finish after the pauses")
	}
}

// A model that got less memory than it could use is grown once it would get
// all it can use, card by card: a promise on another card does not stop it.
func TestSqueezedModelGrowsCardByCard(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.devices = []llama.Device{{ID: "Vulkan0", Name: "one", Total: 24560, Free: 20000}, {ID: "Vulkan1", Name: "two", Total: 24560, Free: 20000}}
	r := &running{id: "x", cards: map[string]int{"Vulkan0": 8000}, squeezed: true}
	if !e.roomToGrowLocked(r) {
		t.Error("with room on its card, the model is not grown")
	}
	e.leases = []*lease{{ID: "a", Card: 1, VRAM: 4000}}
	if !e.roomToGrowLocked(r) {
		t.Error("a promise on another card stops the model from growing")
	}
	e.leases = append(e.leases, &lease{ID: "b", Card: 0, VRAM: 4000})
	if e.roomToGrowLocked(r) {
		t.Error("the model grows into memory promised to a module on its card")
	}
	e.leases = nil
	if !e.cardsHoldLocked(40000) || e.cardsHoldLocked(60000) {
		t.Error("what the cards could hold together is wrong")
	}
}

// Muse Glimmer guesses ahead with its own block and refuses a choice of
// helper, so tuning tries only how far it guesses.
func TestTuningTriesOnlyWhatAPackTakes(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	writePack(t, filepath.Join(e.Home.Models(), "d/MuseGlimmer-NVFP4.basalt"), "museglimmer")
	e.Rescan()
	id := ""
	for _, m := range e.models {
		if m.Info.Arch == "museglimmer" {
			id = m.ID
		}
	}
	if err := e.Tune(id, false); err != nil {
		t.Fatal(err)
	}
	waitTuned(e)
	spec := map[string]bool{}
	for _, args := range started(t) {
		if slices.Contains(args, "--drafter") {
			t.Fatalf("tuning tried a helper that Muse Glimmer refuses: %v", args)
		}
		if i := slices.Index(args, "--spec"); i >= 0 {
			spec[args[i+1]] = true
		}
	}
	for _, n := range []string{"0", "4", "8", "12", "16"} {
		if !spec[n] {
			t.Errorf("guessing %s ahead was not tried: %v", n, spec)
		}
	}
}
