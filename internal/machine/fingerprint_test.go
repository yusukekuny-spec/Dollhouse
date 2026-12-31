package machine_test

import (
	"fmt"
	"testing"

	"dollhouse/engine/internal/machine"
	mt "dollhouse/engine/internal/machine/machinetest"
)

// L1-L4: the fingerprint rounds system memory to 2 GiB so that a kernel that
// reports a little more or less does not reset every tuning result and every
// saved failure. For cards that use system memory (DGX Spark, built-in
// graphics) the card's memory is that same system memory, and it goes into
// the fingerprint to the MiB, so the rounding does not help there: 100 MiB
// less reported after a kernel update makes a new computer.
func TestSharedCardFingerprintSurvivesASmallMemoryChange(t *testing.T) {
	spark := func(kib int) machine.Machine {
		c := mt.Computer{Arch: "arm64", RAMGiB: 120, DiskGB: 900, Driver: "580.95",
			NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GB10", CUDA: "12.1"}},
			Files:  map[string]string{"/proc/meminfo": fmt.Sprintf("MemTotal: %d kB\nMemAvailable: %d kB\n", kib, kib*9/10)}}
		return machine.Scan(c.Source(t), "/models")
	}
	a, b := spark(125_000_000), spark(124_900_000) // about 100 MiB apart
	if a.Fingerprint() == b.Fingerprint() {
		return
	}
	t.Errorf("a DGX Spark whose kernel reports 100 MiB less memory is a new computer: %d vs %d MiB on the card", a.Cards[0].Memory>>20, b.Cards[0].Memory>>20)
}

// A computer whose shared card was fingerprinted to the MiB by an earlier
// version still finds what was kept under that fingerprint.
func TestSharedCardOldFingerprintIsFound(t *testing.T) {
	c := mt.Computer{Arch: "arm64", RAMGiB: 120, DiskGB: 900, Driver: "580.95",
		NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GB10", CUDA: "12.1"}}}
	m := machine.Scan(c.Source(t), "/models")
	olds := m.OldFingerprints()
	if len(olds) != 2 || olds[1] == m.Fingerprint() {
		t.Fatalf("old fingerprints %v, current %s", olds, m.Fingerprint())
	}
}
