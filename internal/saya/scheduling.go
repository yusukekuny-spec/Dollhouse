package saya

import (
	"cmp"
	"math"
	"slices"
	"time"
)

// addMemory adds two amounts of memory without overflowing.
func addMemory(a, b int) int {
	return a + min(max(0, b), math.MaxInt-a)
}

// leasePlan is one way a promise of memory can be kept: the card it lands
// on, and the loaded models that must go so the card and system memory both
// cover it. The models are listed in the order they would be unloaded; only
// the first is acted on before the measurements are taken again.
type leasePlan struct {
	card, busy, extraGPU, extraRAM int
	reload                         time.Duration
	victims                        []*running
}

// victimOrder puts the models that cost least to unload first: not in the
// middle of a reply, quick to load again, unused for longest, then by name.
func victimOrder(a, b *running) int {
	return cmp.Or(cmp.Compare(a.busy, b.busy), cmp.Compare(a.reload, b.reload), a.used.Compare(b.used), cmp.Compare(a.id, b.id))
}

// better says whether this plan would disturb less than q: fewer replies
// interrupted, less time lost loading models again, fewer models unloaded,
// a tighter fit of what is left.
func (p *leasePlan) better(q *leasePlan) bool {
	if q == nil {
		return true
	}
	return cmp.Or(cmp.Compare(p.busy, q.busy), cmp.Compare(p.reload, q.reload),
		cmp.Compare(len(p.victims), len(q.victims)), cmp.Compare(p.extraGPU, q.extraGPU),
		cmp.Compare(p.extraRAM, q.extraRAM), slices.CompareFunc(p.victims, q.victims, victimOrder), cmp.Compare(p.card, q.card)) < 0
}

// planLeaseLocked compares whole sets of evictions, so that one eviction can
// cover a shortage of graphics memory and of system memory together, and a
// card other than the one with the most free memory can be chosen. It is the
// plan the lease loop in engine.go acts on, one model at a time.
func (e *Engine) planLeaseLocked(vram, ram int) *leasePlan {
	total := int(e.computer.Memory.Usable() >> 20)
	budget := total - min(systemSpare, total/4)
	if ram > 0 {
		for _, l := range e.leases {
			budget = max(0, budget-l.RAM)
			if e.sharedLocked(e.leaseCardLocked(l)) { // graphics memory that is the computer's own
				budget = max(0, budget-l.VRAM)
			}
		}
		if ram > budget {
			return nil
		}
	}
	// Models that are loading cannot be unloaded, and what they hold in
	// system memory is not free while they load.
	var models []*running
	for _, r := range e.running {
		if r.state == "ready" {
			models = append(models, r)
		} else if ram > 0 {
			budget = max(0, budget-r.host)
		}
	}
	if ram > budget {
		return nil
	}
	// The budget above counts only Saya's own promises and models, not what
	// other programs use. So the promise must also fit what the system has
	// free now: short is what is missing from it, and the models unloaded
	// must give back at least that much. When even unloading every loaded
	// model would not cover it, there is no plan.
	short := 0
	if ram > 0 {
		// What is promised and not yet taken is not free either.
		short = max(0, ram+e.ramOwedLocked()-int(e.computer.Memory.Available>>20))
		reclaim := 0
		for _, r := range models {
			reclaim = addMemory(reclaim, r.host)
		}
		if short > reclaim {
			return nil
		}
	}
	slices.SortFunc(models, victimOrder)
	var best *leasePlan
	if vram == 0 {
		e.searchLeaseLocked(-1, 0, budget-ram, short, ram > 0, models, &best)
		return best
	}
	for i, d := range e.devices {
		// Check against physical capacity before adding the spare and unspent promises.
		if vram > d.Total-cardSpare {
			continue
		}
		need := vram + cardSpare
		owed := e.owedLocked(i)
		if owed > d.Total-need {
			continue
		}
		e.searchLeaseLocked(i, need+owed-max(0, min(d.Free, d.Total)), budget-ram, short, ram > 0, models, &best)
	}
	return best
}

// searchLeaseLocked tries the sets of models that could be unloaded until
// the deficits are covered: gpu is the graphics memory still needed on the
// card, host is how much system memory the models that are kept may use, and
// short is system memory that the models unloaded must give back.
func (e *Engine) searchLeaseLocked(card, gpu, host, short int, checkRAM bool, models []*running, best **leasePlan) {
	type candidate struct {
		r         *running
		gpu, host int
	}
	var choices []candidate
	for _, r := range models {
		c := candidate{r: r}
		if checkRAM {
			c.host = max(0, r.host)
		}
		if gpu > 0 {
			for id, n := range r.cards {
				if e.placeLocked(id) == card {
					c.gpu = addMemory(c.gpu, n)
				}
			}
		}
		if c.gpu > 0 || c.host > 0 {
			choices = append(choices, c)
		}
	}
	// Bound time under the mutex. Taking useful victims first visits a feasible
	// plan on the first path whenever one exists, even with many loaded models.
	remaining := max(16384, len(choices)+1)
	var visit func(int, int, int, int, leasePlan)
	visit = func(i, need, left, ramNeeded int, p leasePlan) {
		if remaining == 0 {
			return
		}
		remaining--
		if i == len(choices) {
			if need > 0 || ramNeeded > 0 {
				return
			}
			p.extraGPU, p.extraRAM = -need, left
			if p.better(*best) {
				p.victims = slices.Clone(p.victims)
				*best = &p
			}
			return
		}
		c := choices[i]
		if need > 0 && c.gpu > 0 || c.host > 0 {
			next := p
			next.victims = append(p.victims, c.r)
			next.busy = addMemory(p.busy, c.r.busy)
			next.reload += min(c.r.reload, time.Duration(math.MaxInt64)-p.reload)
			if *best == nil || next.busy < (*best).busy || next.busy == (*best).busy && next.reload <= (*best).reload {
				visit(i+1, need-min(c.gpu, math.MaxInt+min(0, need)), left, ramNeeded-min(c.host, math.MaxInt+min(0, ramNeeded)), next)
			}
		}
		if c.host <= left {
			visit(i+1, need, left-c.host, ramNeeded, p)
		}
	}
	visit(0, gpu, host, short, leasePlan{card: card})
}
