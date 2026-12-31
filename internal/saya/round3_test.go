package saya

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"dollhouse/engine/internal/fault"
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

// A model that something else forgot while an unload waited for its reply is
// gone: the unload is a success, and the model is not put back as ready
// (which closed its gone channel a second time).
func TestEvictCountsAModelThatEndedAsGone(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	// A model whose program ended but was not forgotten elsewhere still makes
	// the unload give up (TestCrashWhileUnloadWaitsIsNoticed); one already
	// forgotten is gone, and must not be put back as ready.
	for _, forget := range []bool{true} {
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

// Only a broken connection to the engine on this computer is called the
// engine stopping; other errors keep the kind they had.
func TestLostEngineKnowsABrokenConnection(t *testing.T) {
	loop := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8080}
	far := &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 8080}
	for _, c := range []struct {
		err  error
		lost bool
	}{
		{&net.OpError{Op: "dial", Net: "tcp", Addr: loop, Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, true},
		{&net.OpError{Op: "read", Net: "tcp", Addr: loop, Err: os.NewSyscallError("read", syscall.ECONNRESET)}, true},
		{fmt.Errorf("reading the reply: %w", io.EOF), true},
		{fmt.Errorf("reading the reply: %w", io.ErrUnexpectedEOF), true},
		{&net.OpError{Op: "dial", Net: "tcp", Addr: loop, Err: errors.New("no route")}, true},
		{&net.OpError{Op: "dial", Net: "tcp", Addr: far, Err: errors.New("no route")}, false},
		{errors.New("the engine said: bad request"), false},
		{fault.Newf(fault.Network, "the download failed"), false},
	} {
		if got := lostEngine(c.err); got != c.lost {
			t.Errorf("lostEngine(%v) = %v, want %v", c.err, got, c.lost)
		}
	}
}

// A lease that needs a model which is writing a reply waits for the reply
// with the room given back, so other loads go on meanwhile, and without
// marking the model as leaving, so it keeps answering. Once the reply is
// done, the lease gets its memory (L2-L1, L4-M5).
func TestLeaseWaitsForABusyModelOutsideTheRoom(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	r, err := e.hold(context.Background(), ggufID) // a reply that is being written
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		l   *lease
		err error
	}
	got := make(chan result, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		l, err := e.Lease(ctx, "", 12000, 0, time.Minute)
		got <- result{l, err}
	}()
	time.Sleep(time.Second)
	free := e.tryRoom()
	if free {
		e.giveRoom()
	}
	e.mu.Lock()
	state := r.state
	e.mu.Unlock()
	if !free {
		t.Error("the lease holds the room while it waits for the reply")
	}
	if state != "ready" {
		t.Errorf("the model is %q while the lease waits, so new requests to it wait too", state)
	}
	e.release(r)
	select {
	case res := <-got:
		if res.err != nil {
			t.Fatalf("the lease was refused once the reply was done: %v", res.err)
		}
		e.EndLease(res.l.ID, "")
	case <-time.After(15 * time.Second):
		t.Fatal("the lease did not get its memory after the reply was done")
	}
}

// A module that asks for memory held by a model that stays busy is told so
// with 409 and when to ask again, within the time it said it would wait.
func TestLeaseForABusyModelAnswersConflict(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	r, err := e.hold(context.Background(), ggufID)
	if err != nil {
		t.Fatal(err)
	}
	defer e.release(r)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	m, _ := e.module("aria")
	m.VRAM = 20000
	e.SaveModule(m)
	key, _ := e.NewKey("aria")
	begin := time.Now()
	code, body, header := askWithHeader(t, s.URL+"/saya/v1/lease", `{"vram_mib":12000,"wait_seconds":2}`, key)
	if took := time.Since(begin); code != 409 || header.Get("Retry-After") == "" || took > 10*time.Second {
		t.Errorf("after %v: %d %s (Retry-After %q)", took, code, strings.TrimSpace(body), header.Get("Retry-After"))
	}
}

// askWithHeader posts a module's request and also gives the answer's header.
func askWithHeader(t *testing.T, address, body, key string) (int, string, http.Header) {
	t.Helper()
	r, _ := http.NewRequest(http.MethodPost, address, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Body.Close()
	b, _ := io.ReadAll(a.Body)
	return a.StatusCode, string(b), a.Header
}
