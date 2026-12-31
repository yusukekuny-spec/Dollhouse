//go:build adversarial

// Tests for problems that are known and still open. Each fails on purpose
// until its problem is fixed; run them with: go test -tags adversarial ./internal/saya/
// Once one passes, move it to the round2 test file it came from.

package saya

import (
	"testing"

	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
)

func TestAdvSharedCardPromisesOnePoolTwice(t *testing.T) {
	const pool = 120 << 10 // MiB
	e := Engine{
		devices: []llama.Device{{ID: "CUDA0", Name: "GB10", Total: pool, Free: 118000}},
		leases:  []*lease{{ID: "v", Card: 0, VRAM: 100000}}, // not taken yet
		bases:   map[int]int{0: pool - 118000},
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
}

func TestAdvLeaseFollowsItsCardWhenTheListChanges(t *testing.T) {
	a := llama.Device{ID: "Vulkan0", Name: "first", Total: 24560, Free: 24000}
	b := llama.Device{ID: "Vulkan1", Name: "second", Total: 24560, Free: 24000}
	e := Engine{
		devices: []llama.Device{a, b},
		leases:  []*lease{{ID: "l", Card: 1, VRAM: 20000}}, // on b, not taken yet
		bases:   map[int]int{1: b.Total - b.Free},
	}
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
}
