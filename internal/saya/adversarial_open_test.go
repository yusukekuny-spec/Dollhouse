//go:build adversarial

// Tests for problems that are known and still open. Each fails on purpose
// until its problem is fixed; run them with: go test -tags adversarial ./internal/saya/
// Once one passes, move it to the round2 test file it came from.

package saya

import (
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
	mt "dollhouse/engine/internal/machine/machinetest"
	"os"
	"path/filepath"
	"testing"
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

func TestSetupSucceedsWhenOnlyTheSecondBuildRuns(t *testing.T) {
	c := mt.Computer{RAMGiB: 64, DiskGB: 900, Driver: "595.10", NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564}}}
	e := newEngine(t, c)
	if s := e.suitable(); len(s) != 2 || s[1] != "vulkan" {
		t.Fatalf("suitable: %v", s)
	}
	p := e.Runtime.Program(e.suitable()[0])
	os.MkdirAll(filepath.Dir(p), 0o755)
	script := "#!/bin/sh\necho 'llama-server: error while loading shared libraries: libcudart.so.13: cannot open shared object file' >&2\nexit 127\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if !e.Ready() {
		t.Fatal("not ready")
	}
	if err := e.Setup(""); err != nil {
		t.Errorf("setup fails although the Vulkan build runs (build in use: %q): %v", e.build(), err)
	}
	if err := e.Setup(""); err != nil {
		t.Errorf("the next setup fails again: %v", err)
	}
}
