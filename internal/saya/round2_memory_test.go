package saya

import (
	"testing"

	"dollhouse/engine/internal/gguf"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
)

// On a card that uses system memory (DGX Spark, or an APU whose only card is

// built in), graphics memory and system memory are one pool. A promise of

// one must count against the other.

// Fix 5 says a promise of system memory must fit what is free plus what

// unloading models gives back. The plan it returns must then unload them:

// granting with no victim when the free memory alone is short over-promises.

func TestAdvSystemPromiseNeedsTheEvictionItCountedOn(t *testing.T) {
	e := Engine{running: map[string]*running{
		"a": {id: "a", state: "ready", host: 8192},
	}}
	e.computer.Memory = machine.Memory{Total: 64 << 30, Available: 2 << 30}
	p := e.planLeaseLocked(0, 6144)
	if p != nil && len(p.victims) == 0 {
		t.Errorf("6144 MiB promised with 2048 MiB free and no model unloaded: %+v", p)
	}
}

// A lease keeps its card as a position in Engine.devices. When the list comes

// back shorter, the promise must stay with the card it was made on, and not

// vanish or move to another card.

// With built-in graphics beside a real card, llama.cpp may name the real card

// Vulkan1, while the computer's own list (used for packs) calls it card0.

// Since fix 6, Vulkan1 is "no card" on the shorter list, so a llama.cpp

// model's memory is not counted and promises on the card shrink.

func TestAdvLlamaNamesOnThePackCardList(t *testing.T) {
	m := machine.Machine{Cards: []machine.Card{
		{Name: "Radeon 780M", Integrated: true, Memory: 16 << 30},
		{Name: "RX 7900 XTX", Memory: 24560 << 20},
	}}
	devs := realCards([]llama.Device{
		{ID: "Vulkan0", Name: "Radeon 780M", Total: 16384},
		{ID: "Vulkan1", Name: "RX 7900 XTX", Total: 24560},
	}, m)
	if len(devs) != 1 || devs[0].ID != "Vulkan1" {
		t.Fatalf("realCards kept %+v", devs)
	}
	e := Engine{computer: m, running: map[string]*running{
		"q": {id: "q", state: "ready", cards: map[string]int{"Vulkan1": 15000}},
	}}
	// What refreshCards(pack=true) builds for the same computer.
	e.devices = []llama.Device{{ID: "card0", Name: "RX 7900 XTX", Total: 24560, Free: 24560 - 15000 - 500}}
	if got := e.oursLocked(0); got != 15000 {
		t.Errorf("the llama.cpp model's 15000 MiB on the card count as %d", got)
	}
	e.leases = []*lease{{ID: "l", Card: 0, VRAM: 6000}} // not taken yet
	e.bases = map[int]int{0: 500}
	if owed := e.owedLocked(0); owed != 6000 {
		t.Errorf("the card owes %d MiB, want the 6000 promised", owed)
	}
}

// The check for loading ahead and launch's own test must agree: whenever a

// model passes the warm check, launch has room for it and never unloads idle

// models for a load nobody asked for. With nothing promised both pass; with

// most of the card promised to a module, the warm check must refuse.

func TestAdvWarmLoadFitMatchesLaunch(t *testing.T) {
	for _, owed := range []int{0, 15000} {
		e := Engine{
			models:  []library.Model{{ID: "m", Name: "M", Info: gguf.Info{Size: 10000 << 20}}},
			devices: []llama.Device{{ID: "Vulkan0", Name: "RX", Total: 24560, Free: 23000}},
			bases:   map[int]int{0: 1560},
		}
		if owed > 0 {
			e.leases = []*lease{{ID: "l", Card: 0, VRAM: owed}} // not taken yet
		}
		e.computer.Cards = []machine.Card{{Name: "RX", Memory: 24560 << 20, Free: 23000 << 20}}
		warm := e.warmFitsLocked("m") == ""
		// launch's own test, as in engine.go.
		m, _, _ := e.modelLocked("m")
		need := int(m.Info.Weights()>>20)*11/10 + 1024
		left := -cardSpare
		for i, d := range e.devices {
			left += d.Free - e.owedLocked(i)
		}
		if warm && left < need {
			t.Errorf("owed %d MiB: loading ahead was allowed, but launch has %d MiB for the %d MiB it needs", owed, left, need)
		}
		if owed == 0 && !warm {
			t.Errorf("with nothing promised the warm check refused a model launch has room for (%d MiB of %d)", need, left)
		}
	}
}
