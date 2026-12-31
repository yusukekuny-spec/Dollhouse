//go:build adversarial

// Tests for problems that are known and still open. Each fails on purpose
// until its problem is fixed; run them with: go test -tags adversarial ./internal/saya/
// Once one passes, move it to the round2 test file it came from.

package saya

import (
	"testing"

	"dollhouse/engine/internal/llama"
)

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
