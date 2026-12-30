package saya

import (
	"fmt"

	"dollhouse/engine/internal/library"
)

// Module resource planning: for every module, the model it would use and how
// that model fits the memory free right now. The estimate is coarse on
// purpose — the weights against what the cards and system memory have free —
// and says which of the three answers it is: completely on the cards, partly
// in system memory (cheap for a model with experts, where only a fraction of
// the experts is read per word), or not at all, where a smaller build would
// fit. A module with no model of its own is planned on the model it used
// last, and on nothing when it has never used one.
//
// The plan is a moment's look: memory freed or taken changes it, and what a
// load really needs is decided by the load, not by this.

type planView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Priority int    `json:"priority"`
	Model    string `json:"model,omitempty"`    // the model it would use; empty when none is set or known
	SizeMiB  int    `json:"size_mib,omitempty"` // the weights it would need
	Loaded   bool   `json:"loaded"`             // that model is loaded now
	Fit      string `json:"fit"`                // library.Good, library.Slow or library.None; empty when no model is known
	Why      string `json:"why"`
	VRAM     int    `json:"vram"` // what a lease promises it, in MiB
	RAM      int    `json:"ram"`
}

// Plan says, for every module, which model it would use and how that fits
// the memory free right now.
func (e *Engine) Plan() []planView {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []planView{}
	for _, m := range e.state.Modules {
		v := planView{ID: m.ID, Name: m.Name, Priority: m.Priority, VRAM: m.VRAM, RAM: m.RAM}
		id := m.Model
		if id == "" {
			if l := e.links[m.ID]; l != nil {
				id = l.lastModel // what it asked for last, when it has asked
			}
		}
		file, server, ok := e.modelLocked(id)
		if id == "" || !ok {
			if id == "" {
				v.Why = "It has no model of its own and has not used one yet."
			} else {
				v.Why = "Its model " + id + " is not here any more."
			}
			out = append(out, v)
			continue
		}
		v.Model, v.Loaded = id, e.running[id] != nil
		if server != nil {
			// A server program is not a file whose weights fit or do not
			// fit: it asks for what it asks for, and Saya says what it asks.
			v.Why = fmt.Sprintf("%s is a server program Saya does not load; it asks for %d MiB of card memory and %d MiB of system memory.", file.Name, server.VRAM, server.RAM)
			out = append(out, v)
			continue
		}
		need, expert := int(file.Info.Weights()>>20), int(file.Info.ExpertBytes>>20)
		v.SizeMiB = need
		card, ram := 0, int(e.computer.Memory.Available>>20)
		for _, k := range e.computer.Cards {
			if k.Problem == "" && !k.Integrated {
				card += int(k.Free >> 20)
			}
		}
		v.Fit, v.Why = fitPlan(need, expert, file.Info.Experts > 0, card, ram)
		out = append(out, v)
	}
	return out
}

// fitPlan weighs what a model needs against what the cards and system memory
// have free, in MiB, and says which of the three answers it is and why:
// completely on the cards, partly in system memory (cheap for a model with
// experts, where only a fraction of the experts is read per word), or not at
// all, where a smaller build would fit.
func fitPlan(need, expert int, hasExperts bool, card, ram int) (string, string) {
	switch {
	case need <= card:
		return library.Good, fmt.Sprintf("Its %d MiB of weights fit the %d MiB the cards have free, which is fastest.", need, card)
	case hasExperts && need > card && need-card <= expert && need-card <= ram:
		// Only the part beyond the cards goes to system memory, so only that
		// part has to fit there, not every expert.
		return library.Good, fmt.Sprintf("It needs %d MiB and the cards have %d MiB free; the %d MiB of experts beyond that stay in system memory, which costs little for a model with experts.", need, card, need-card)
	case need <= card+ram:
		return library.Slow, fmt.Sprintf("It needs %d MiB and this computer has %d MiB free between the cards and system memory; about %d MiB would run from system memory, so replies come slower.", need, card+ram, need-card)
	default:
		return library.None, fmt.Sprintf("It needs %d MiB and this computer has %d MiB free between the cards and system memory. A smaller build would fit.", need, card+ram)
	}
}
