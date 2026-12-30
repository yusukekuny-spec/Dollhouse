package saya

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"dollhouse/engine/internal/eval"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

// The engine's own loop never waits for the room. A load can hold it for many
// minutes, and the same loop ends leases and watches memory pressure.
func TestHousekeepingDoesNotWaitForTheRoom(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	stopped := make(chan struct{})
	e.mu.Lock()
	e.state.Settings.SleepAfter = 1 // a model unused for a minute goes
	e.running["sleepy"] = &running{id: "sleepy", name: "Sleepy", state: "ready", used: time.Now().Add(-time.Hour),
		ready: make(chan struct{}), gone: make(chan struct{}), unloaded: make(chan struct{}), stop: func() { close(stopped) }}
	e.leases = append(e.leases, &lease{ID: "old", Module: "aria", Card: -1, RAM: 100, Until: time.Now().Add(-time.Minute)})
	e.mu.Unlock()
	e.room <- struct{}{} // a load holds the room
	done := make(chan struct{})
	go func() { e.housekeeping(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("housekeeping waited for the room")
	}
	e.mu.Lock()
	leases, still := len(e.leases), e.running["sleepy"] != nil
	e.mu.Unlock()
	if leases != 0 {
		t.Error("an old lease was not ended while the room was held")
	}
	if !still {
		t.Error("a model was unloaded without the room")
	}
	e.giveRoom()
	e.housekeeping() // with the room free, the idle model goes
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Error("the idle model was not unloaded once the room was free")
	}
}

// Lease gives back a copy: the kept lease is changed by renewals under the
// lock, and the handler encodes the returned one without it. Run with -race.
func TestLeaseReturnsACopy(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	m, _ := e.module("aria")
	m.VRAM = 8000
	e.SaveModule(m)
	l, err := e.ModuleLease(context.Background(), "aria", 1000, 0, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	same := e.leases[0] == l
	e.mu.Unlock()
	if same {
		t.Fatal("the kept lease itself was returned")
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 100 {
			e.RenewLease(l.ID, "aria", time.Minute)
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			json.Marshal(l)
		}
	}()
	wg.Wait()
}

// A card name that holds no number, such as "CPU", is no card. A number past
// the cards seen goes to the last card, as llama.cpp names a real card
// "Vulkan1" when built-in graphics sit beside it.
func TestCardNamesWithoutANumberAreNoCard(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.devices = []llama.Device{{ID: "Vulkan0", Name: "Radeon", Total: 24000, Free: 20000}}
	for name, want := range map[string]int{"Vulkan0": 0, "ROCm0": 0, "card0": 0, "CPU": -1, "Vulkan3": 0, "": -1} {
		if got := e.placeLocked(name); got != want {
			t.Errorf("placeLocked(%q) = %d, want %d", name, got, want)
		}
	}
}

// Moving records to the new fingerprint keeps a record already kept under
// the new one, because it is the newer, and drops the old one.
func TestMigrationKeepsTheNewerRecord(t *testing.T) {
	c := rx7900xtx
	c.RAMGiB = 63 // the old rule says 63, the new one 64
	e := newEngine(t, c)
	e.mu.Lock()
	defer e.mu.Unlock()
	now, old := e.computer.Fingerprint(), e.computer.OldFingerprints()[0]
	e.state.Tuned["m/1/"+old+"/fast/v"] = Record{Checks: "old"}
	e.state.Tuned["m/1/"+now+"/fast/v"] = Record{Checks: "new"}
	e.state.Tuned["n/1/"+old+"/fast/v"] = Record{Checks: "moves"}
	if !e.migrateLocked() {
		t.Fatal("nothing was moved")
	}
	if got := e.state.Tuned["m/1/"+now+"/fast/v"].Checks; got != "new" {
		t.Errorf("the newer record was overwritten by %q", got)
	}
	if got := e.state.Tuned["n/1/"+now+"/fast/v"].Checks; got != "moves" {
		t.Errorf("a record was not moved: %q", got)
	}
	for k := range e.state.Tuned {
		if strings.Contains(k, old) {
			t.Errorf("an old key is left: %s", k)
		}
	}
}

// Only the part beyond the cards has to fit system memory, not every expert.
func TestFitPlanWeighsOnlyTheOverflow(t *testing.T) {
	// 20000 needed, 8000 on the cards: the 12000 beyond them fit 13000 of
	// system memory, though all 15000 of experts would not.
	if fit, why := fitPlan(20000, 15000, true, 8000, 13000); fit != library.Good {
		t.Errorf("fit = %q: %s", fit, why)
	}
}

// The quality gate compares only questions both runs answered. A start that
// ran out of time on some questions must not lower the bar for the change.
func TestQualityGateComparesOnlyAnsweredQuestions(t *testing.T) {
	row := func(id string, passed, unasked bool) eval.TaskResult {
		return eval.TaskResult{ID: id, Passed: passed, Unasked: unasked}
	}
	base := eval.Result{Ran: true, Total: 4, Passed: 2, Unasked: 2, Tasks: []eval.TaskResult{
		row("a", true, false), row("b", true, false), row("c", false, true), row("d", false, true)}}
	win := eval.Result{Ran: true, Total: 4, Passed: 3, Tasks: []eval.TaskResult{
		row("a", true, false), row("b", false, false), row("c", true, false), row("d", true, false)}}
	// Over the whole suite the change looks better, 75% against 50%; on the
	// two questions both answered it is worse, 50% against 100%.
	if refuse, note := qualityGate(base, nil, win, nil); !refuse {
		t.Errorf("a change that answered worse was kept: %q", note)
	}
	// The same rows with the change as good as the start are kept.
	win.Tasks[1].Passed = true
	if refuse, note := qualityGate(base, nil, win, nil); refuse {
		t.Errorf("a change as good as the start was refused: %q", note)
	}
}

// A promise of system memory must fit what is free now, plus what unloading
// Saya's own models could give back; other programs' memory is not Saya's.
func TestSystemMemoryPromiseNeedsFreeMemory(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.mu.Lock()
	e.computer.Memory.Available = 2 << 30 // other programs hold almost everything
	e.mu.Unlock()
	if _, err := e.Lease(context.Background(), "aria", 0, 8000, time.Minute); err == nil {
		t.Error("8 GB were promised with 2 GB free and nothing to unload")
	}
	if _, err := e.Lease(context.Background(), "aria", 0, 1000, time.Minute); err != nil {
		t.Errorf("1 GB was refused with 2 GB free: %v", err)
	}
}
