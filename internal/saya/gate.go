package saya

import (
	"context"
	"sync"
)

// fair remembers how much time each module has had. A module with a higher
// priority is charged less for the same time, so it gets more turns, but
// nobody waits for ever.
type fair struct {
	mu   sync.Mutex
	used map[string]float64
}

func weight(priority int) float64 {
	return map[int]float64{1: 1, 2: 3, 3: 9}[min(max(priority, 1), 3)]
}

// gate lets a fixed number of requests through to a model at once.
type gate struct {
	fair    *fair
	slots   int
	busy    int
	waiting []*waiter
}

type waiter struct {
	who  string
	turn chan struct{}
}

func newGate(f *fair, slots int) *gate { return &gate{fair: f, slots: max(slots, 1)} }

func (g *gate) enter(ctx context.Context, who string) error {
	f := g.fair
	f.mu.Lock()
	if _, known := f.used[who]; !known || g.absent(who) {
		// Time spent away is not saved up: a newcomer starts level with those waiting.
		low := -1.0
		for _, w := range g.waiting {
			if u := f.used[w.who]; low < 0 || u < low {
				low = u
			}
		}
		f.used[who] = max(f.used[who], low, 0)
	}
	if g.busy < g.slots && len(g.waiting) == 0 {
		g.busy++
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
		g.next() // the turn came at the same moment; pass it on
		return ctx.Err()
	}
}

func (g *gate) absent(who string) bool {
	for _, w := range g.waiting {
		if w.who == who {
			return false
		}
	}
	return true
}

func (g *gate) leave(who string, seconds float64, priority int) {
	g.fair.mu.Lock()
	defer g.fair.mu.Unlock()
	g.fair.used[who] += seconds / weight(priority)
	g.next()
}

// next hands a free place to whoever has had the least.
func (g *gate) next() {
	g.busy--
	if len(g.waiting) == 0 {
		return
	}
	best := 0
	for i, w := range g.waiting {
		if g.fair.used[w.who] < g.fair.used[g.waiting[best].who] {
			best = i
		}
	}
	w := g.waiting[best]
	g.waiting = append(g.waiting[:best], g.waiting[best+1:]...)
	g.busy++
	close(w.turn)
}

func (g *gate) queue() int {
	g.fair.mu.Lock()
	defer g.fair.mu.Unlock()
	return len(g.waiting)
}
