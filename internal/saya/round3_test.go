package saya

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Memory promised to a module counts against a load ahead, card by card: the
// model fits the free card, but not once a lease has the card's memory.
func TestWarmLeavesRoomPromisedToModules(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	e.mu.Lock()
	defer e.mu.Unlock()
	if why := e.warmFitsLocked(packID); why != "" {
		t.Fatalf("the model should fit the free card: %s", why)
	}
	card := e.cardPlaceLocked(0)
	free := int(e.computer.Cards[0].Free >> 20)
	e.leases = append(e.leases, &lease{ID: "l1", Module: "aria", Card: card, VRAM: free})
	why := e.warmFitsLocked(packID)
	if why == "" || !strings.Contains(why, "free") {
		t.Fatalf("memory promised to a module was not left for it: %q", why)
	}
}

// A model whose program ends while an unload waits for its reply has freed
// its memory: the unload is a success, not "still answering".
func TestEvictCountsAModelThatEndedAsGone(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	for _, forget := range []bool{false, true} {
		done := make(chan struct{})
		r := &running{id: "m", name: "M", state: "ready", busy: 1, done: done,
			gone: make(chan struct{}), unloaded: make(chan struct{}), stop: func() {}}
		e.mu.Lock()
		e.running["m"] = r
		e.mu.Unlock()
		go func() {
			time.Sleep(50 * time.Millisecond)
			close(done)
			if forget { // something else noticed first and forgot it
				e.mu.Lock()
				e.forgetLocked(r)
				e.mu.Unlock()
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		err := e.evict(ctx, r, "")
		cancel()
		if err != nil {
			t.Fatalf("forgotten elsewhere %v: the unload failed though the model is gone: %v", forget, err)
		}
		e.mu.Lock()
		left, state := e.running["m"], r.state
		e.mu.Unlock()
		if left != nil || state != "gone" {
			t.Fatalf("forgotten elsewhere %v: the model is still listed (%q)", forget, state)
		}
	}
}

// New settings restart the loaded models, but one that is answering is skipped
// at once rather than waited for while the room is held, so a lease asked
// meanwhile is not kept waiting behind the reply.
func TestRestartSkipsABusyModel(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	r, err := e.hold(context.Background(), ggufID) // a reply that is being written
	if err != nil {
		t.Fatal(err)
	}
	defer e.release(r)
	done := make(chan struct{})
	go func() { e.restart(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("restart waited for the busy model while holding the room")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	l, err := e.Lease(ctx, "", 1000, 0, time.Minute)
	if err != nil {
		t.Fatalf("a lease after the restart was refused: %v", err)
	}
	e.EndLease(l.ID, "")
	e.mu.Lock()
	state, noted := r.state, false
	for _, ev := range e.events {
		noted = noted || strings.Contains(ev.Text, "keeps the old settings")
	}
	e.mu.Unlock()
	if state != "ready" || !noted {
		t.Fatalf("the busy model should stay loaded (%q) with a note saying why (noted: %v)", state, noted)
	}
}
