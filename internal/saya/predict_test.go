package saya

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// warmAsk sends one request through the relay, which is what leaves the
// module's last model behind for the predictive load to find.
func warmAsk(t *testing.T, e *Engine) {
	t.Helper()
	w := relay(t, e, `{"model":"`+packID+`","messages":[{"role":"user","content":"Hello"}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("the request was answered with %d: %s", w.Code, w.Body.String())
	}
}

// warmQuietNow makes the computer look as quiet as the predictive load asks
// for: no request for longer than warmQuiet.
func warmQuietNow(t *testing.T, e *Engine) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.last = time.Now().Add(-6 * time.Minute)
}

func warmState(t *testing.T, e *Engine) (*warmNote, bool) {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.warm, e.running[packID] != nil
}

// When the computer has been quiet, the model the module used last is loaded
// ahead, so the next request starts at an answer.
func TestWarmLoadsWhatWasUsedLast(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	if _, err := e.SaveModule(Module{ID: "aria", Name: "Aria", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	warmAsk(t, e)
	if err := e.Unload(packID); err != nil { // the model goes to sleep; the memory of who asked stays
		t.Fatal(err)
	}
	warmQuietNow(t, e)
	e.warmTick(time.Now())
	if !waitFor(5*time.Second, func() bool {
		note, loaded := warmState(t, e)
		return note != nil && note.OK && loaded
	}) {
		note, loaded := warmState(t, e)
		t.Fatalf("the model used last was not loaded ahead (loaded: %v): %+v", loaded, note)
	}
	note, _ := warmState(t, e)
	if note.ID != packID {
		t.Fatalf("warmed %q, wanted %q", note.ID, packID)
	}
}

// A request came in recently: the computer is not quiet, so nothing is loaded
// ahead.
func TestWarmSkipsWhileTheComputerIsUsed(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	if _, err := e.SaveModule(Module{ID: "aria", Name: "Aria", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	warmAsk(t, e)
	if err := e.Unload(packID); err != nil {
		t.Fatal(err)
	}
	e.warmTick(time.Now()) // e.last is the request just now
	note, loaded := warmState(t, e)
	if note != nil || loaded {
		t.Fatalf("something was loaded ahead while the computer was busy: %+v (loaded: %v)", note, loaded)
	}
}

// The mode unloads idle models quickly (energy): a warm model would only
// churn, so nothing is loaded ahead.
func TestWarmSkipsWhenModelsGoSoon(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	if _, err := e.SaveModule(Module{ID: "aria", Name: "Aria", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	warmAsk(t, e)
	if err := e.Unload(packID); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.state.Settings.Mode = "energy"
	e.mu.Unlock()
	warmQuietNow(t, e)
	e.warmTick(time.Now())
	note, loaded := warmState(t, e)
	if note != nil || loaded {
		t.Fatalf("the energy mode still loaded ahead: %+v (loaded: %v)", note, loaded)
	}
}

// The model does not fit the memory the cards have free: the try is passed
// over and the snapshot says why.
func TestWarmSaysWhyWhenItDoesNotFit(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	if _, err := e.SaveModule(Module{ID: "aria", Name: "Aria", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	warmAsk(t, e)
	if err := e.Unload(packID); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	for i := range e.computer.Cards {
		e.computer.Cards[i].Free = 0
	}
	e.mu.Unlock()
	warmQuietNow(t, e)
	e.warmTick(time.Now())
	time.Sleep(50 * time.Millisecond) // any load would have started by now
	note, loaded := warmState(t, e)
	if loaded {
		t.Fatal("a model that does not fit was loaded ahead")
	}
	if note == nil || note.OK || !strings.Contains(note.Why, "free") {
		t.Fatalf("the skipped try was not explained: %+v", note)
	}
}

// The model is already loaded: there is nothing to load ahead, and the
// snapshot says so.
func TestWarmSaysWhyWhenAlreadyLoaded(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	if _, err := e.SaveModule(Module{ID: "aria", Name: "Aria", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	warmAsk(t, e) // the model stays loaded
	warmQuietNow(t, e)
	e.warmTick(time.Now())
	time.Sleep(50 * time.Millisecond)
	note, loaded := warmState(t, e)
	if !loaded {
		t.Fatal("the model that was loaded went away")
	}
	if note == nil || note.OK || !strings.Contains(note.Why, "already") {
		t.Fatalf("the skipped try was not explained: %+v", note)
	}
}

// The module's last request is too old to guess from: nothing is loaded
// ahead, and nothing is said, because there was nothing to try.
func TestWarmSkipsStaleRequests(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	if _, err := e.SaveModule(Module{ID: "aria", Name: "Aria", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	warmAsk(t, e)
	if err := e.Unload(packID); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.links["aria"].Seen = time.Now().Add(-40 * time.Minute)
	e.mu.Unlock()
	warmQuietNow(t, e)
	e.warmTick(time.Now())
	time.Sleep(50 * time.Millisecond)
	note, loaded := warmState(t, e)
	if note != nil || loaded {
		t.Fatalf("a stale request was still guessed from: %+v (loaded: %v)", note, loaded)
	}
}
