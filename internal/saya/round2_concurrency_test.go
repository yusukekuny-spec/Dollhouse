package saya

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"dollhouse/engine/internal/monitor"
)

// liveStandIns counts the stand-in engine processes that are alive now. Each
// one writes <pid>.use into the test folder while it runs.
func liveStandIns(t *testing.T) int {
	t.Helper()
	uses, _ := filepath.Glob(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "*.use"))
	n := 0
	for _, u := range uses {
		pid, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(u), ".use"))
		if err == nil && syscall.Kill(pid, 0) == nil {
			n++
		}
	}
	return n
}

// ADV-1. While the private suite runs, tuning lets the room go between
// questions (suiteAsker.Ask calls pause -> breathe -> letGo) but the suite's
// own engine process stays up. A request then loads a model while a process
// Saya does not account for still holds the card: the room is supposed to be
// held whenever memory is handed out.
func TestAdvSuitePauseLetsTheRoomGoWithItsProcessUp(t *testing.T) {
	was := pauseQuiet
	pauseQuiet = 300 * time.Millisecond
	t.Cleanup(func() { pauseQuiet = was })
	e := newEngine(t, rx7900xtx)
	t.Cleanup(func() { e.CancelTuning(); waitTuned(e) }) // before pauseQuiet is put back
	useKnobs(t, knobs{ReplyMS: 150})                     // the suite's 22 questions take a few seconds
	give(t, e, qwenGGUF)
	if err := e.Tune(ggufID, false); err != nil {
		t.Fatal(err)
	}
	inSuite := waitFor(60*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.tuning != nil && e.tuning.holds && e.tuning.step == "Asking the private questions"
	})
	if !inSuite {
		t.Fatal("tuning never reached the private suite")
	}
	ask := func() int {
		w := httptest.NewRecorder()
		body := `{"model":"` + ggufID + `","messages":[{"role":"user","content":"Hello"}]}`
		e.pass(w, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)), Module{ID: "aria", Priority: 1})
		return w.Code
	}
	ask() // turned away; asks tuning to let requests through
	most := 0
	through := waitFor(20*time.Second, func() bool {
		if ask() != http.StatusOK {
			return false
		}
		e.mu.Lock()
		suite := e.tuning != nil && !e.tuning.holds
		e.mu.Unlock()
		if suite {
			most = max(most, liveStandIns(t))
		}
		return true
	})
	if !through {
		t.Fatal("no request got through")
	}
	if most > 1 {
		t.Fatalf("a request's model was loaded while the tuning's suite process was still running: %d engine processes alive at once, room let go by tuning", most)
	}
}

// ADV-2. housekeeping starts automatic tuning while a caller is already
// waiting for the room (e.wants > 0). takeRoom only cancels an automatic
// tuning that exists when it is called, so this one is never told to give
// way: it queues for the room, and once it gets it, quiet() unloads every
// model and a whole trial runs before the next pause. warmTick checks
// e.wants; the tuning start does not.
func TestAdvAutoTuneStartsWhileSomeoneWaitsForTheRoom(t *testing.T) {
	old := pressureReading
	pressureReading = func() (monitor.Pressure, error) { return monitor.Pressure{}, nil }
	t.Cleanup(func() { pressureReading = old })
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.state.Settings.AutoTune = true
	e.last, e.asked = time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour)
	e.mu.Unlock()

	e.room <- struct{}{} // someone (a load, a lease) holds the room
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	got := make(chan error, 1)
	go func() { got <- e.takeRoom(ctx) }() // a second caller waits for it
	if !waitFor(2*time.Second, func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.wants == 1 }) {
		t.Fatal("the waiter never queued")
	}
	e.housekeeping()
	e.mu.Lock()
	started := e.tuning != nil && e.tuning.auto
	e.mu.Unlock()
	// Clean up whatever happened.
	e.CancelTuning()
	<-e.room
	if err := <-got; err == nil {
		e.giveRoom()
	}
	waitTuned(e)
	if started {
		t.Fatal("automatic tuning was started while a caller was waiting for the room; nothing tells it to give way")
	}
}

// ADV-3. restart (after a settings change) holds the room and waits for a
// busy model with e.ctx alone, no bound. Unload, grow and housekeeping bound
// the same wait (2 min / 30 s). While one reply runs, every load, lease,
// Unload and grow waits behind it, and new requests to that model wait on
// "leaving".
func TestAdvRestartWaitsUnboundedWhileHoldingTheRoom(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	r, err := e.hold(context.Background(), ggufID) // a reply that is being written
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { e.restart(); close(done) }()
	time.Sleep(3 * time.Second)
	e.mu.Lock()
	state := r.state
	e.mu.Unlock()
	free := e.tryRoom()
	if free {
		e.giveRoom()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	_, lerr := e.Lease(ctx, "", 1000, 0, time.Minute)
	cancel()
	e.release(r)
	<-done
	if !free && state == "leaving" && lerr != nil {
		t.Fatalf("restart held the room for the whole reply with no bound (state %q); a lease meanwhile got: %v", state, lerr)
	}
}

// ADV-4. Disconnect ends the module's leases in a deferred endLeasesOf that
// runs after drop(l), and drop waits for the program to stop (up to 10 s
// with SIGTERM). The link already reads "" by then, so a Connect in that
// window is allowed, gets a fresh lease, and Disconnect's late endLeasesOf
// takes it away: the module is "connected" with no memory held for it.
// checkLinks' gone path (drop then endLeasesOf) has the same shape.
func TestAdvDisconnectEndsTheLeaseOfTheNextConnect(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer up.Close()
	m, _ := e.module("aria")
	m.URL, m.VRAM = up.URL, 4096
	if _, err := e.SaveModule(m); err != nil {
		t.Fatal(err)
	}
	if err := e.Connect(context.Background(), "aria"); err != nil {
		t.Fatal(err)
	}
	unblock := make(chan struct{})
	e.mu.Lock()
	e.links["aria"].stop = func() { <-unblock } // a program that takes a moment to exit
	e.mu.Unlock()
	gone := make(chan struct{})
	go func() { e.Disconnect("aria"); close(gone) }()
	waitFor(2*time.Second, func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.links["aria"].State == "" })
	if err := e.Connect(context.Background(), "aria"); err != nil {
		t.Fatal(err)
	}
	close(unblock)
	<-gone
	e.mu.Lock()
	state, leases := e.links["aria"].State, 0
	for _, l := range e.leases {
		if l.Module == "aria" {
			leases++
		}
	}
	e.mu.Unlock()
	if state == "connected" && leases == 0 {
		t.Fatal("the module reads connected but the earlier Disconnect ended the lease its new Connect got")
	}
}
