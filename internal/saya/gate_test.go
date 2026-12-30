package saya

import (
	"context"
	"sync"
	"testing"
	"time"
)

// share runs modules that each send one request at a time, as a module that
// waits for its reply does, and counts the turns each gets out of total.
func share(t *testing.T, g *gate, total int, priority map[string]int) map[string]int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	turns := map[string]int{}
	n := 0
	var wg sync.WaitGroup
	for who, p := range priority {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for g.enter(ctx, who) == nil {
				mu.Lock()
				stop := n >= total
				if !stop {
					n++
					turns[who]++
				}
				mu.Unlock()
				time.Sleep(200 * time.Microsecond) // the reply being written
				g.leave(who, 1, p)                 // every reply is charged one second
				if stop {
					cancel()
					return
				}
			}
		}()
	}
	wg.Wait()
	return turns
}

// Modules that wait for each reply, as most do, still get turns by priority.
// A module is never waiting at the moment its own turn ends, so without
// holding a place back it can get at most every other turn: hence 45%.
func TestPriorityCountsWithThreeModules(t *testing.T) {
	got := share(t, newGate(&fair{}, 1), 600, map[string]int{"manager": 3, "aria": 1, "mira": 1})
	if got["manager"] < 600*45/100 {
		t.Errorf("priority 3 got %d turns, the two priority 1 modules %d and %d", got["manager"], got["aria"], got["mira"])
	}
}

// A module that arrives while another is answered and nobody waits starts
// level with the present, and does not keep credit for time it never used.
func TestNewcomerCannotSaveUpCredit(t *testing.T) {
	g := newGate(&fair{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for range 1000 { // Mira worked alone all morning: 10,000 seconds
		g.enter(ctx, "mira")
		g.leave("mira", 10, 1)
	}
	g.enter(ctx, "mira") // Mira is being answered and nobody waits
	var mu sync.Mutex
	turns := map[string]int{}
	n := 0
	var wg sync.WaitGroup
	client := func(who string, held bool) {
		defer wg.Done()
		for {
			if !held && g.enter(ctx, who) != nil {
				return
			}
			held = false
			mu.Lock()
			n++
			turns[who]++
			stop := n >= 300
			mu.Unlock()
			time.Sleep(200 * time.Microsecond)
			g.leave(who, 1, 1)
			if stop {
				cancel()
				return
			}
		}
	}
	wg.Add(4)
	for i := range 3 { // Aria has three workers, so one of them always waits
		go client("aria", false)
		for g.queue() < i+1 {
			time.Sleep(time.Millisecond)
		}
	}
	go client("mira", true)
	wg.Wait()
	if turns["mira"] < 30 {
		t.Errorf("of 300 turns, Mira got %d and Aria %d: Aria kept credit it never used", turns["mira"], turns["aria"])
	}
}

// A lead over the others fades by half every hour, and a module that has gone
// is forgotten.
func TestLeadsFade(t *testing.T) {
	g := newGate(&fair{}, 1)
	at := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	g.clock = func() time.Time { return at }
	ctx := context.Background()
	g.enter(ctx, "mira")
	g.leave("mira", 3600, 1)
	g.enter(ctx, "aria")
	g.leave("aria", 0, 1)
	at = at.Add(time.Hour)
	g.fair.mu.Lock()
	g.fadeLocked()
	lead := g.tag["mira"] - g.now
	g.fair.mu.Unlock()
	if lead < 1790 || lead > 1810 {
		t.Errorf("after an hour, Mira's lead of 3600 seconds is %.0f", lead)
	}
	at = at.Add(30 * time.Hour)
	g.fair.mu.Lock()
	g.fadeLocked()
	_, kept := g.tag["mira"]
	g.fair.mu.Unlock()
	if kept {
		t.Error("a module that left long ago is remembered for ever")
	}
}

// While others wait, one module takes at most half of the places, even when
// it has had less time than they have.
func TestOneModuleTakesAtMostHalfThePlaces(t *testing.T) {
	g := newGate(&fair{}, 4)
	ctx := context.Background()
	g.enter(ctx, "mira")
	g.leave("mira", 100, 1) // Mira has had much more time
	for range 4 {           // Aria takes every place while nobody waits
		g.enter(ctx, "aria")
	}
	turns := make(chan string, 8)
	queue := func(who string, n int) {
		for range n {
			go func() {
				g.enter(ctx, who)
				turns <- who
			}()
			for want := g.queue() + 1; g.queue() < want; {
				time.Sleep(time.Millisecond)
			}
		}
	}
	queue("aria", 4)
	queue("mira", 2)
	// Two of Aria's turns end: Aria would go first by time, but holds half already.
	for range 2 {
		g.leave("aria", 1, 1)
	}
	for range 2 {
		if who := <-turns; who != "mira" {
			t.Fatalf("a place went to %s while it held half of them and Mira waited", who)
		}
	}
}

// Turns that are tied exactly — the same start, the same priority — go to the
// module whose beginning the engine most recently remembered, because
// answering it now keeps that cache hot. A mark older than the freshness
// window does not count, and priority still wins over a hot cache.
func TestTiesGoToTheHotCache(t *testing.T) {
	g := newGate(&fair{}, 1)
	at := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	g.clock = func() time.Time { return at }
	// Two modules of the same priority wait, their turns starting at the same
	// virtual time: every turn decision is a tie.
	queue := func() {
		g.busy, g.held, g.waiting = 0, map[string]int{}, nil
		g.now = 100
		g.tag["aria"], g.tag["mira"] = 100, 100
		g.w["aria"], g.w["mira"] = weight(1), weight(1)
		g.hot = map[string]time.Time{}
		g.waiting = []*waiter{{"aria", make(chan struct{})}, {"mira", make(chan struct{})}}
	}
	queue()
	g.next() // nothing is hot: the first in line goes first
	if g.held["aria"] != 1 {
		t.Fatalf("without a hot cache the first in line did not go first: %v", g.held)
	}
	queue()
	g.noteHot("mira", at.Add(-time.Minute))
	g.next()
	if g.held["mira"] != 1 {
		t.Fatalf("the module whose beginning the engine remembered did not go first: %v", g.held)
	}
	queue()
	g.noteHot("mira", at.Add(-10*time.Minute)) // older than the window: forgotten
	g.next()
	if g.held["aria"] != 1 {
		t.Fatalf("a mark older than %v still counted: %v", prefixFresh, g.held)
	}
	queue()
	g.w["aria"] = weight(3) // priority beats a hot cache
	g.noteHot("mira", at)
	g.next()
	if g.held["aria"] != 1 {
		t.Fatalf("priority did not win over the hot cache: %v", g.held)
	}
}

func TestNextPrefersEarlierTurnBeforePriorityOrCache(t *testing.T) {
	g := newGate(&fair{}, 1)
	g.now = 10
	g.tag["recent"], g.tag["waiting"] = 15, 11
	g.w["recent"], g.w["waiting"] = weight(3), weight(1)
	g.noteHot("recent", time.Now())
	g.waiting = []*waiter{{"recent", make(chan struct{})}, {"waiting", make(chan struct{})}}
	g.next()
	if g.held["waiting"] != 1 || g.now != 11 || len(g.waiting) != 1 || g.waiting[0].who != "recent" {
		t.Fatalf("logical turn order lost: %+v", g.held)
	}
}
