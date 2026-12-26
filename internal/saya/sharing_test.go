package saya

// Tests for lending memory, fair turns and tuning, in situations that the
// stand-in engines only meet when their knobs say so.

import (
	"context"
	"strings"
	"testing"
	"time"
)

func waitFor(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

// When the list of cards comes back shorter between two looks, Lease must say
// so, and must not stop with the engine's lock held.
func TestShorterCardListDoesNotLockSaya(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{CardsOnce: true})
	type answer struct {
		err   error
		panic any
	}
	done := make(chan answer, 1)
	go func() {
		var a answer
		defer func() { a.panic = recover(); done <- a }()
		_, a.err = e.Lease(context.Background(), "aria", 4000, 0, time.Minute)
	}()
	select {
	case a := <-done:
		if a.panic != nil {
			t.Fatalf("Lease panicked: %v", a.panic)
		}
		if a.err == nil || !strings.Contains(a.err.Error(), "not seen any more") {
			t.Errorf("memory was promised on a card that is not seen any more: %v", a.err)
		}
		if !e.mu.TryLock() {
			t.Fatal("the engine's lock is still held")
		}
		e.mu.Unlock()
	case <-time.After(5 * time.Second):
		t.Error("Lease did not return and the engine's lock is held")
		e.mu.Unlock() // only so that the test can end
		<-done
	}
}
