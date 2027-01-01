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
	e.bases = map[cardID]int{idOf(e.devices[0]): 500}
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
			bases:   map[cardID]int{{"Vulkan0", "RX", 24560}: 1560},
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

// System memory promised to a module but not yet taken is not free: with 40
// GiB free and 30 GiB promised, a second promise of 30 GiB is refused. Once
// the module has taken its 30 GiB, the free memory says so by itself, and it
// is not counted twice (L1-M4, round 2's memory item 2).
func TestUnusedSystemPromisesCountAgainstFreeMemory(t *testing.T) {
	e := Engine{bases: map[cardID]int{}}
	e.computer.Memory = machine.Memory{Total: 64 << 30, Available: 40 << 30}
	p := e.planLeaseLocked(0, 30<<10)
	if p == nil {
		t.Fatal("the first 30 GiB promise is refused")
	}
	e.promiseLocked(&lease{ID: "a", Card: p.card, RAM: 30 << 10}) // granted, not used yet
	if p := e.planLeaseLocked(0, 30<<10); p != nil {
		t.Errorf("a second 30 GiB promise was made with 40 GiB free and 30 GiB already promised: %+v", p)
	}
	if p := e.planLeaseLocked(0, 8<<10); p == nil {
		t.Error("the 10 GiB that are free beside the promise cannot be promised")
	}
	e.computer.Memory.Available = 8 << 30 // the module took its 30 GiB, and 2 GiB more went elsewhere
	if got := e.ramOwedLocked(); got != 0 {
		t.Errorf("after the module took its memory, %d MiB still count as owed", got)
	}
	if p := e.planLeaseLocked(0, 8<<10); p == nil {
		t.Error("the memory the module took is counted twice")
	}
}

// On a card that uses the computer's own memory (DGX Spark, or built-in
// graphics alone), graphics and system promises are checked against one
// pool, so the same memory is never promised twice (L1-M8, L4-M9, round 2's
// memory item 1).
func TestSharedCardPromisesComeFromOnePool(t *testing.T) {
	const pool = 120 << 10 // MiB
	e := Engine{
		devices: []llama.Device{{ID: "CUDA0", Name: "GB10", Total: pool, Free: 118000}},
		leases:  []*lease{{ID: "v", Card: 0, VRAM: 100000}}, // not taken yet
		bases:   map[cardID]int{{"CUDA0", "GB10", pool}: pool - 118000},
		ramBase: pool - 118000, // what other programs used when the promise was made
	}
	e.computer.Memory = machine.Memory{Total: pool << 20, Available: 118000 << 20}
	e.computer.Cards = []machine.Card{{Name: "GB10", Shared: true, Memory: pool << 20, Free: 118000 << 20}}
	if p := e.planLeaseLocked(0, 100000); p != nil {
		t.Errorf("100000 MiB of system memory promised on top of 100000 MiB of graphics memory, from one %d MiB pool: %+v", pool, p)
	}
	e.leases = []*lease{{ID: "r", Card: -1, RAM: 100000}}
	if p := e.planLeaseLocked(100000, 0); p != nil {
		t.Errorf("100000 MiB of graphics memory promised on top of 100000 MiB of system memory, from one %d MiB pool: %+v", pool, p)
	}
	if p := e.planLeaseLocked(10000, 0); p == nil {
		t.Error("10000 MiB of graphics memory are refused, with 18000 MiB of the pool still free")
	}
}

// A promise keeps its card's identity, not its position in the list, so it
// stays with its card when the list changes, for example after a driver
// reset (L1-M9, L4-M8, round 2's memory item 3).
func TestLeaseFollowsItsCardWhenTheListChanges(t *testing.T) {
	a := llama.Device{ID: "Vulkan0", Name: "first", Total: 24560, Free: 24000}
	b := llama.Device{ID: "Vulkan1", Name: "second", Total: 24560, Free: 24000}
	e := Engine{devices: []llama.Device{a, b}, bases: map[cardID]int{}}
	e.promiseLocked(&lease{ID: "l", Card: 1, VRAM: 20000}) // on b, not taken yet
	if p := e.planLeaseLocked(20000, 0); p == nil || p.card != 0 {
		t.Fatalf("with both cards seen, the second promise belongs on a: %+v", p)
	}
	e.devices = []llama.Device{b} // a is not seen any more; b is now position 0
	if owed := e.owedLocked(0); owed != 20000 {
		t.Errorf("b owes %d MiB, want the 20000 promised on it", owed)
	}
	if p := e.planLeaseLocked(20000, 0); p != nil {
		t.Errorf("a second 20000 MiB promise was made on b's 24560 MiB: %+v", p)
	}
	e.devices = []llama.Device{a, b} // a is back in front
	if owedA, owedB := e.owedLocked(0), e.owedLocked(1); owedA != 0 || owedB != 20000 {
		t.Errorf("a owes %d MiB and b %d MiB, want 0 and 20000", owedA, owedB)
	}
	e.devices = []llama.Device{a} // b is gone: nothing is owed on a for it
	if owed := e.owedLocked(0); owed != 0 {
		t.Errorf("a owes %d MiB promised on b", owed)
	}
}
