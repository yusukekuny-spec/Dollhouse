package saya

import (
	"cmp"
	"math"
	"slices"
	"time"
)

func addMemory(a, b int) int {
	return a + min(max(0, b), math.MaxInt-a)
}

type leasePlan struct {
	card, busy, extraGPU, extraRAM int
	reload                         time.Duration
	victims                        []*running
}

func victimOrder(a, b *running) int {
	return cmp.Or(cmp.Compare(a.busy, b.busy), cmp.Compare(a.reload, b.reload), a.used.Compare(b.used), cmp.Compare(a.id, b.id))
}

func (p *leasePlan) better(q *leasePlan) bool {
	if q == nil {
		return true
	}
	return cmp.Or(cmp.Compare(p.busy, q.busy), cmp.Compare(p.reload, q.reload),
		cmp.Compare(len(p.victims), len(q.victims)), cmp.Compare(p.extraGPU, q.extraGPU),
		cmp.Compare(p.extraRAM, q.extraRAM), slices.CompareFunc(p.victims, q.victims, victimOrder), cmp.Compare(p.card, q.card)) < 0
}

// planLeaseLocked compares whole sets so one eviction can cover both deficits.
// Only the first eviction is acted on before refreshing the measurements.
func (e *Engine) planLeaseLocked(vram, ram int) *leasePlan {
	total := int(e.computer.Memory.Usable() >> 20)
	budget := total - min(systemSpare, total/4)
	if ram > 0 {
		for _, l := range e.leases {
			budget = max(0, budget-l.RAM)
		}
		if ram > budget {
			return nil
		}
	}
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
	slices.SortFunc(models, victimOrder)
	var best *leasePlan
	if vram == 0 {
		e.searchLeaseLocked(-1, 0, budget-ram, ram > 0, models, &best)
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
		e.searchLeaseLocked(i, need+owed-max(0, min(d.Free, d.Total)), budget-ram, ram > 0, models, &best)
	}
	return best
}

// gpu is the remaining deficit. host is how much RAM retained models may use.
func (e *Engine) searchLeaseLocked(card, gpu, host int, checkRAM bool, models []*running, best **leasePlan) {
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
	var visit func(int, int, int, leasePlan)
	visit = func(i, need, left int, p leasePlan) {
		if remaining == 0 {
			return
		}
		remaining--
		if i == len(choices) {
			if need > 0 {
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
				visit(i+1, need-min(c.gpu, math.MaxInt+min(0, need)), left, next)
			}
		}
		if c.host <= left {
			visit(i+1, need, left-c.host, p)
		}
	}
	visit(0, gpu, host, leasePlan{card: card})
}
