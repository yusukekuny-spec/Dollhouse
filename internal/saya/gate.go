package saya

import (
	"context"
	"math"
	"sync"
	"time"
)

// fair is the lock that the gates of all models share.
type fair struct {
	mu sync.Mutex
}

func weight(priority int) float64 {
	return map[int]float64{1: 1, 2: 3, 3: 9}[min(max(priority, 1), 3)]
}

// fade is how long it takes for a module's lead over the others to count half.
const fade = time.Hour

// gate lets a fixed number of requests through to a model at once, by
// start-time fair queuing. Each module has a tag: the virtual time at which
// its last turn ended. A turn costs its seconds divided by the weight of the
// module's priority, so priority 3 is charged a ninth of what priority 1 is
// and gets more turns. The waiting module whose next turn starts earliest goes
// next. A start is never before the present, the start of the turn last
// handed out, so time away is not saved up, and leads fade by half every hour.
type gate struct {
	fair    *fair
	slots   int
	busy    int
	waiting []*waiter
	held    map[string]int       // turns being answered now, by module
	tag     map[string]float64   // virtual time at which each module's last turn ended
	w       map[string]float64   // weight of each module's priority, as last seen
	hot     map[string]time.Time // when each module's beginning was last reusable in the engine's cache; see prefix.go
	now     float64              // virtual time: the start of the turn last handed out
	faded   time.Time
	clock   func() time.Time
}

type waiter struct {
	who  string
	turn chan struct{}
}

func newGate(f *fair, slots int) *gate {
	return &gate{fair: f, slots: max(slots, 1), held: map[string]int{}, tag: map[string]float64{}, w: map[string]float64{}, hot: map[string]time.Time{}, clock: time.Now}
}

func (g *gate) enter(ctx context.Context, who string) error {
	f := g.fair
	f.mu.Lock()
	g.fadeLocked()
	g.tag[who] = g.start(who) // time away is not saved up
	if g.busy < g.slots && len(g.waiting) == 0 {
		g.busy++
		g.held[who]++
		g.now = g.tag[who]
		f.mu.Unlock()
		return nil
	}
	w := &waiter{who, make(chan struct{})}
	g.waiting = append(g.waiting, w)
	f.mu.Unlock()
	select {
	case <-w.turn:
		return nil
	case <-ctx.Done():
		f.mu.Lock()
		defer f.mu.Unlock()
		for i, x := range g.waiting {
			if x == w {
				g.waiting = append(g.waiting[:i], g.waiting[i+1:]...)
				return ctx.Err()
			}
		}
		g.done(who) // the turn came at the same moment; pass it on
		return ctx.Err()
	}
}

// start is where a module's next turn starts, in virtual time.
func (g *gate) start(who string) float64 { return max(g.tag[who], g.now) }

func (g *gate) leave(who string, seconds float64, priority int) {
	g.fair.mu.Lock()
	defer g.fair.mu.Unlock()
	g.fadeLocked()
	g.w[who] = weight(priority)
	g.tag[who] = g.start(who) + max(seconds, 0)/g.w[who]
	g.done(who)
}

// done ends one of a module's turns and hands the place on.
func (g *gate) done(who string) {
	if g.held[who]--; g.held[who] <= 0 {
		delete(g.held, who)
	}
	g.busy--
	g.next()
}

// next hands a free place to the module whose next turn starts earliest. While
// others wait, one module holds at most half of the places.
func (g *gate) next() {
	if len(g.waiting) == 0 || g.busy >= g.slots {
		return
	}
	most := max(1, g.slots/2)
	full := func(w *waiter) bool { return g.held[w.who] >= most }
	others := false // someone below the limit is waiting
	for _, w := range g.waiting {
		others = others || !full(w)
	}
	best := -1
	for i, w := range g.waiting {
		if others && full(w) {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		k, b := g.start(w.who), g.start(g.waiting[best].who)
		// On a tie the higher priority goes first, and on equal priority the
		// module whose beginning the engine most recently remembered: answering
		// it now keeps that cache hot. A module's own requests keep their order.
		if k < b-1e-9 || (k < b+1e-9 && (g.w[w.who] > g.w[g.waiting[best].who] ||
			(g.w[w.who] == g.w[g.waiting[best].who] && g.hotter(w.who, g.waiting[best].who)))) {
			best = i
		}
	}
	w := g.waiting[best]
	g.waiting = append(g.waiting[:best], g.waiting[best+1:]...)
	g.busy++
	g.held[w.who]++
	g.now = g.start(w.who)
	close(w.turn)
}

// fadeLocked shrinks every lead over the present by half each hour, and
// forgets modules that have no lead left and nothing waiting or answered.
func (g *gate) fadeLocked() {
	at := g.clock()
	passed := at.Sub(g.faded)
	if g.faded.IsZero() || passed < 0 {
		passed = 0
	}
	g.faded = at
	keep := math.Pow(0.5, passed.Seconds()/fade.Seconds())
	for who, tag := range g.tag {
		lead := (tag - g.now) * keep
		if lead > 1e-3 {
			g.tag[who] = g.now + lead
		} else if g.held[who] == 0 && !g.waits(who) {
			delete(g.tag, who)
		}
	}
}

func (g *gate) waits(who string) bool {
	for _, w := range g.waiting {
		if w.who == who {
			return true
		}
	}
	return false
}

// noteHot says a module's beginning was reusable in the engine's cache just
// now. The caller holds the engine's lock; engine first, then the gate's, as
// in the snapshot. See prefix.go.
func (g *gate) noteHot(who string, at time.Time) {
	g.fair.mu.Lock()
	defer g.fair.mu.Unlock()
	g.hot[who] = at
}

// forget drops what a module left behind — its lead, its weight and its hot
// mark — when the module goes away, so a module added again under the same
// name starts clean instead of inheriting them. Turns being answered and
// places being waited for are left to end on their own. The caller may hold
// the engine's lock: engine first, then the gate's, as everywhere.
func (g *gate) forget(who string) {
	g.fair.mu.Lock()
	delete(g.tag, who)
	delete(g.w, who)
	delete(g.hot, who)
	g.fair.mu.Unlock()
}

// hotter says a's beginning was reused more recently than b's, and still
// recently enough to matter: the engine is likelier to still remember it.
func (g *gate) hotter(a, b string) bool {
	ha, hb := g.hot[a], g.hot[b]
	fresh := g.clock().Add(-prefixFresh)
	if ha.Before(fresh) {
		ha = time.Time{}
	}
	if hb.Before(fresh) {
		hb = time.Time{}
	}
	return ha.After(hb)
}

func (g *gate) queue() int {
	g.fair.mu.Lock()
	defer g.fair.mu.Unlock()
	return len(g.waiting)
}
