package saya

// Tests for what Saya does while the computer stalls: what the kernel's
// pressure numbers mean, and the responses they turn on.

import (
	"context"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/monitor"
)

// The stall numbers mean what they say: memory stalls make tuning wait, a
// stalling disk is looked at, heavy stalls reduce concurrency, and full
// stalls held long enough are critical.
func TestStallsMeanWhatTheySay(t *testing.T) {
	if st := stallsNow(monitor.Pressure{}); st.Memory || st.Disk || st.Excessive || st.Critical {
		t.Errorf("a calm computer reported stalls: %+v", st)
	}
	if st := stallsNow(monitor.Pressure{Memory: monitor.Resource{SomeAvg10: 15}}); !st.Memory {
		t.Error("memory stalls did not make tuning wait")
	}
	if st := stallsNow(monitor.Pressure{IO: monitor.Resource{FullAvg10: 3}}); !st.Disk {
		t.Error("a stalling disk went unnoticed")
	}
	st := stallsNow(monitor.Pressure{CPU: monitor.Resource{SomeAvg10: 40}})
	if !st.Excessive || st.Critical {
		t.Errorf("heavy CPU stalls should hold tuning back without refusing allocations: %+v", st)
	}
	st = stallsNow(monitor.Pressure{CPU: monitor.Resource{SomeAvg10: 90}, IO: monitor.Resource{SomeAvg10: 90, FullAvg10: 90}})
	if st.Short || st.Critical {
		t.Errorf("a busy disk and processor were taken for a lack of memory: %+v", st)
	}
	st = stallsNow(monitor.Pressure{Memory: monitor.Resource{FullAvg10: 20}})
	if !st.Critical || !st.Excessive {
		t.Errorf("sustained full stalls should be critical: %+v", st)
	}
}

// pinPressure fixes the computer's stall numbers for one test.
func pinPressure(t *testing.T, p monitor.Pressure) {
	t.Helper()
	old := pressureReading
	pressureReading = func() (monitor.Pressure, error) { return p, nil }
	t.Cleanup(func() { pressureReading = old })
}

// While the computer is critically stalled, new models and memory promises
// are refused, and taken again once the calm holds for a while.
func TestCriticalStallsRefuseAllocations(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 50})
	give(t, e, qwenGGUF, qwenPack)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	// Keep the refusal focused: the general limits are raised so that this
	// reading is critical without also being excessive, and without unloading
	// the model that is already loaded.
	old := pressureLimits
	pressureLimits.Some, pressureLimits.Full = 60, 30
	t.Cleanup(func() { pressureLimits = old })
	oldReading := pressureReading
	defer func() { pressureReading = oldReading }()
	stall := func(crit bool) {
		if crit {
			pressureReading = func() (monitor.Pressure, error) {
				return monitor.Pressure{Memory: monitor.Resource{FullAvg10: 20}}, nil
			}
			return
		}
		pressureReading = func() (monitor.Pressure, error) { return monitor.Pressure{}, nil }
	}
	stall(true)
	for i := 0; i < pressureLimits.CritTicks; i++ {
		e.housekeeping()
	}
	e.mu.Lock()
	struggling := e.struggling
	e.mu.Unlock()
	if !struggling {
		t.Fatal("the computer was not marked as struggling after sustained critical stalls")
	}
	if _, err := e.hold(e.ctx, packID); err == nil || !strings.Contains(err.Error(), "stalled") {
		t.Errorf("a model loaded while the computer is critically stalled: %v", err)
	}
	if _, err := e.Lease(context.Background(), "test", 100, 0, time.Minute); err == nil || !strings.Contains(err.Error(), "stalled") {
		t.Errorf("a memory promise was made while the computer is critically stalled: %v", err)
	}
	stall(false)
	for i := 0; i < pressureLimits.CritTicks; i++ {
		e.housekeeping()
	}
	e.mu.Lock()
	struggling = e.struggling
	e.mu.Unlock()
	if struggling {
		t.Error("the engine kept refusing allocations after the computer went calm")
	}
	r, err := e.hold(e.ctx, packID)
	if err != nil {
		t.Fatal("the model would not load once the computer was calm:", err)
	}
	e.release(r)
}

// While the computer stalls badly, concurrency comes down: the idle model
// used longest ago is unloaded, and the user is told why.
func TestStallsReduceConcurrency(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 50})
	give(t, e, qwenGGUF, qwenPack)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	if err := e.Load(packID); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.running[ggufID].used = time.Now().Add(-time.Minute) // the one used longest ago
	e.mu.Unlock()
	pinPressure(t, monitor.Pressure{Memory: monitor.Resource{SomeAvg10: 40}})
	e.housekeeping()
	if !waitFor(10*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.running[ggufID] == nil
	}) {
		t.Fatal("the model used longest ago was not unloaded")
	}
	e.mu.Lock()
	left, said := len(e.running), false
	for _, ev := range e.events {
		if strings.Contains(ev.Text, "waiting for memory") {
			said = true
		}
	}
	e.mu.Unlock()
	if left != 1 {
		t.Errorf("expected one model still loaded, found %d", left)
	}
	if !said {
		t.Error("the user was not told why the model was unloaded")
	}
}

// Loading a model keeps the disk busy, and a large one fills the memory. The
// only model stays through both, whatever the computer reports, so that the
// answer after the next question does not wait for another load.
func TestTheOnlyModelStaysThroughStalls(t *testing.T) {
	for name, p := range map[string]monitor.Pressure{
		"full card": {}, // the model fills the card, and nothing waits
		"disk":      {IO: monitor.Resource{SomeAvg10: 90, FullAvg10: 90}},
		"processor": {CPU: monitor.Resource{SomeAvg10: 90}},
		"memory":    {Memory: monitor.Resource{SomeAvg10: 90, FullAvg10: 90}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t, rx7900xtx)
			useKnobs(t, knobs{ReplyMS: 50})
			give(t, e, qwenGGUF, qwenPack)
			r, err := e.hold(e.ctx, ggufID)
			if err != nil {
				t.Fatal(err)
			}
			pinPressure(t, p)
			e.mu.Lock()
			for i := range e.devices {
				e.devices[i].Free = 100 // the model has the rest
			}
			e.mu.Unlock()
			e.housekeeping()
			e.release(r) // the answer is complete
			for i := 0; i < 2*pressureLimits.CritTicks; i++ {
				e.housekeeping()
			}
			e.mu.Lock()
			still, struggling := e.running[ggufID] == r && r.state == "ready", e.struggling
			e.mu.Unlock()
			if !still {
				t.Error("the only model was unloaded after its answer")
			}
			if struggling != (name == "memory") {
				t.Errorf("new models refused: %v", struggling)
			}
		})
	}
}

// With two models loaded, a busy disk costs neither of them.
func TestABusyDiskKeepsEveryModel(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 50})
	give(t, e, qwenGGUF, qwenPack)
	for _, id := range []string{ggufID, packID} {
		if err := e.Load(id); err != nil {
			t.Fatal(err)
		}
	}
	pinPressure(t, monitor.Pressure{IO: monitor.Resource{SomeAvg10: 90, FullAvg10: 90}})
	e.housekeeping()
	e.housekeeping()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.running) != 2 {
		t.Errorf("expected both models still loaded, found %d", len(e.running))
	}
}

// The disk is busy while Saya loads models, and that is no reason to warn.
// Tuning explains it once. Only a stall that Saya does not cause is a warning.
func TestABusyDiskIsToldOnce(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 50})
	give(t, e, qwenGGUF, qwenPack)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	busy, calm := monitor.Pressure{IO: monitor.Resource{SomeAvg10: 60, FullAvg10: 60}}, monitor.Pressure{}
	now := calm
	old := pressureReading
	pressureReading = func() (monitor.Pressure, error) { return now, nil }
	t.Cleanup(func() { pressureReading = old })
	flap := func() { // the numbers rise and fall with every load
		for range 3 {
			now = busy
			e.housekeeping()
			now = calm
			e.housekeeping()
		}
	}
	said := func(part string) (n int) {
		e.mu.Lock()
		defer e.mu.Unlock()
		for _, ev := range e.events {
			if strings.Contains(ev.Text, part) {
				n++
			}
		}
		return n
	}
	set := func(f func()) { e.mu.Lock(); f(); e.mu.Unlock() }

	flap() // just after the load
	if n := said("The disk is"); n != 0 {
		t.Errorf("%d notes about the disk after an ordinary load", n)
	}
	set(func() { e.tuning = &tuning{model: ggufID, cancel: func() {}} })
	flap()
	set(func() { e.tuning = nil })
	flap() // the numbers fall slowly after the last step
	if n, m := said("This is normal"), said("The disk is"); n != 1 || m != 1 {
		t.Errorf("tuning explained the busy disk %d times, with %d notes in all; want 1", n, m)
	}
	set(func() {
		e.ownDisk = time.Now().Add(-2 * ownDisk)
		e.running[ggufID].loaded = e.ownDisk
	})
	flap()
	if n := said("not because Saya"); n != 1 {
		t.Errorf("a stall of another program was told %d times, want 1", n)
	}
}
