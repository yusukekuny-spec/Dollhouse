package saya

import (
	"context"
	"fmt"
	"time"
)

// Predictive model loading, kept small and honest.
//
// A module that asked recently will likely ask again. When the computer has
// been quiet for a while, Saya loads the model that module used last, so the
// next request starts at an answer instead of at a load. The load goes
// through the same path a request takes — the same memory checks, the same
// fallback — and is not tried when:
//
//   - the computer is stalled or Saya is struggling;
//   - tuning, a lease, a job or a reply is under way;
//   - a request came in recently;
//   - the mode unloads idle models quickly (energy, background), where a warm
//     model would only churn;
//   - the model is already loaded, or its weights do not fit the memory the
//     cards have free right now with room to spare;
//   - what was used last is a server program: Saya does not start one on its
//     own, and a warm try is for the models it loads itself.
//
// A warm model is ordinary: the sleep policy unloads it like any other, and a
// request that arrives while it is still loading simply waits for it. It is
// loaded with the settings tuning found, not with a guess about the kind of
// the next request; the kind counts when a request loads the model cold.
//
// What was tried, and how it went, is in the snapshot as "warm". A model
// unloaded by sleep can be warmed once more while its module is still fresh;
// that is one extra load per quiet stretch, not a cycle, because freshness
// runs out.

const (
	warmQuiet   = 5 * time.Minute  // no request at all before a warm is tried
	warmFresh   = 30 * time.Minute // how long ago a module's last request may be
	warmTimeout = 2 * time.Minute  // a load longer than this is left to the next request
	warmSleep   = 10 * time.Minute // the least idle time before unloading that a warm is worth trying for
	warmSlack   = 1024             // MiB kept free beside the weights, for conversations and the engine's own use
)

// warmNote is the last predictive load try: what was loaded, when, and how it
// went. It is kept only until Saya closes.
type warmNote struct {
	ID  string    `json:"id"`
	At  time.Time `json:"at"`
	OK  bool      `json:"ok"`
	Why string    `json:"why,omitempty"`
}

// warmTick tries one predictive load. Housekeeping calls it when the computer
// is calm; the checks that matter are made again here under the lock, because
// the conditions around housekeeping may have gone stale by the time it runs.
func (e *Engine) warmTick(now time.Time) {
	e.mu.Lock()
	if e.warming || e.wants > 0 || e.struggling || e.tuning != nil || len(e.leases) > 0 || len(e.jobs) > 0 || now.Sub(e.last) < warmQuiet {
		e.mu.Unlock()
		return
	}
	for _, r := range e.running {
		if r.busy > 0 {
			e.mu.Unlock() // a reply is being written; this pass is not the quiet moment
			return
		}
	}
	sleep := time.Duration(e.state.Settings.SleepAfter) * time.Minute
	if p := policyFor(e.state.Settings.Mode); p.sleep > 0 {
		sleep = time.Duration(p.sleep) * time.Minute
	}
	if sleep > 0 && sleep < warmSleep {
		e.mu.Unlock() // idle models go soon; a warm model would only churn
		return
	}
	id, why := e.warmPickLocked(now)
	if id == "" {
		if why != "" {
			e.warm = &warmNote{At: now, Why: why}
		}
		e.mu.Unlock()
		return
	}
	e.warming = true
	e.mu.Unlock()
	go e.warmLoad(id)
}

// warmLoad does one predictive load off the engine's own loop, so that
// housekeeping is never held by it. The load itself is bounded: a model that
// is still loading when the bound runs out stays loaded for whoever asks
// next, and the sleep policy still decides when it goes.
func (e *Engine) warmLoad(id string) {
	defer func() {
		e.mu.Lock()
		e.warming = false
		e.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(e.ctx, warmTimeout)
	defer cancel()
	r, err := e.holdWith(ctx, id, "")
	note := warmNote{ID: id, At: time.Now()}
	if err != nil {
		note.Why = err.Error()
	} else {
		note.OK, note.Why = true, "loaded ahead of the next request"
		e.release(r) // warm means loaded, not held
	}
	e.mu.Lock()
	e.warm = &note
	e.mu.Unlock()
}

// warmPickLocked chooses the model worth loading ahead: the most recent
// request among the modules that are still fresh, whose model is not loaded
// and would fit the memory the cards have free. When nothing can be warmed it
// says why the freshest try was passed over. The caller holds the lock.
func (e *Engine) warmPickLocked(now time.Time) (string, string) {
	best, bestAt, why := "", time.Time{}, ""
	for _, m := range e.state.Modules {
		l := e.links[m.ID]
		if l == nil || l.lastModel == "" || l.Seen.IsZero() || now.Sub(l.Seen) > warmFresh {
			continue
		}
		if best != "" && !l.Seen.After(bestAt) {
			continue // an older request cannot beat the one already found
		}
		if e.running[l.lastModel] != nil {
			if why == "" {
				why = fmt.Sprintf("%s already has %s loaded", m.Name, l.lastModel)
			}
			continue
		}
		if w := e.warmFitsLocked(l.lastModel); w != "" {
			if why == "" {
				why = w
			}
			continue
		}
		best, bestAt, why = l.lastModel, l.Seen, ""
	}
	return best, why
}

// warmFitsLocked says in plain words why a model cannot be loaded ahead now,
// or "" when it can: its weights, with room for the conversation memory and
// the engine's own use, must fit the memory the cards have free. A model that
// would need system memory is left to the request that asks for it, which can
// weigh the slower answer against the wait. A server program is never warmed:
// Saya does not start one on its own, and its declared memory is not what a
// file's weights need. The caller holds the lock.
func (e *Engine) warmFitsLocked(id string) string {
	m, server, ok := e.modelLocked(id)
	if !ok {
		return fmt.Sprintf("the model %s is not here any more", id)
	}
	if server != nil {
		return fmt.Sprintf("%s is a server program, and Saya only loads its own models ahead", m.Name)
	}
	// Nearly the test launch makes, so that a load ahead never ends up
	// unloading models to make its own room: the weights and a tenth more,
	// and the engine's own room. Free memory is read per card from the
	// computer's last look, which housekeeping makes every few seconds,
	// because the list llama.cpp gave is only refreshed when a model loads.
	// Each card keeps its spare and the memory promised to modules on it,
	// and a card with less than that adds nothing rather than taking from
	// the others.
	need := int(m.Info.Weights()>>20)*11/10 + warmSlack
	free := 0
	for i, k := range e.computer.Cards {
		place := e.cardPlaceLocked(i)
		if place < 0 {
			continue
		}
		free += max(0, int(k.Free>>20)-e.owedLocked(place)-cardSpare)
	}
	if need <= free {
		return ""
	}
	return fmt.Sprintf("%s needs about %d MiB and the cards have %d MiB free", m.Name, need, free)
}
