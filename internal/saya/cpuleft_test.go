package saya

import (
	"testing"

	mt "dollhouse/engine/internal/machine/machinetest"
)

// On the processor, memory that other programs use counts against a load,
// so Saya unloads its idle models instead of pushing the computer into swap
// (L1-L5). What is spoken for still counts too.
func TestProcessorLoadsCountOtherProgramsMemory(t *testing.T) {
	e := newEngine(t, mt.Computer{RAMGiB: 64, DiskGB: 500})
	e.mu.Lock()
	defer e.mu.Unlock()
	e.computer.Memory.Available = e.computer.Memory.Total // nothing else runs
	if got, want := e.cpuLeftLocked(), e.ramLeftLocked(); got != want {
		t.Errorf("with nothing else running %d MiB are left, want %d", got, want)
	}
	e.computer.Memory.Available = 20 << 30 // other programs took 44 GiB
	if got := e.cpuLeftLocked(); got > 20<<10-4096 {
		t.Errorf("%d MiB counted as left when other programs leave only 20 GiB free", got)
	}
}
