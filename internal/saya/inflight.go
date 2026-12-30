package saya

// mostInFlight is how many requests to models one module may have under way at
// once. Each may carry a body of up to largestRequest, read whole, so without a
// limit one module could make Saya hold gigabytes.
const mostInFlight = 8

// takeSlot takes one of a module's request slots, or says no when all are in use.
func (e *Engine) takeSlot(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.inflight == nil {
		e.inflight = map[string]int{}
	}
	if e.inflight[id] >= mostInFlight {
		return false
	}
	e.inflight[id]++
	return true
}

// giveSlot gives back what takeSlot took.
func (e *Engine) giveSlot(id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.inflight[id]--; e.inflight[id] <= 0 {
		delete(e.inflight, id)
	}
}
