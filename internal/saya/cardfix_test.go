package saya

import (
	"os"
	"testing"

	mt "dollhouse/engine/internal/machine/machinetest"
)

// A card with a problem the user can fix is named in the window's snapshot,
// so the welcome page can show the fix instead of a slow setup on the processor.
func TestCardProblemsWithAKnownFix(t *testing.T) {
	cases := []struct {
		name    string
		c       mt.Computer
		blocked bool // the user may not open /dev/kfd
		fix     string
	}{
		{"working card", rx7900xtx, false, ""},
		{"no permission for /dev/kfd", rx7900xtx, true, fixGroups},
		{"amdgpu not loaded", mt.Computer{RAMGiB: 64, DiskGB: 900, AMD: []mt.AMD{{Device: "744c", GFX: 110000, MiB: 24560, Kernel: "none"}}}, false, fixAMD},
		{"set aside for a virtual machine", mt.Computer{RAMGiB: 64, DiskGB: 900, AMD: []mt.AMD{{Device: "744c", GFX: 110000, MiB: 24560, Kernel: "vfio-pci"}}}, false, ""},
		{"nouveau", mt.Computer{RAMGiB: 64, DiskGB: 900, NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564, Kernel: "nouveau"}}}, false, fixNVIDIA},
		{"NVIDIA driver missing", mt.Computer{RAMGiB: 64, DiskGB: 900, NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564, Kernel: "none"}}}, false, fixNVIDIA},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			src := c.c.Source(t)
			if c.blocked {
				src.CanOpen = func(string) error { return os.ErrPermission }
			}
			e, err := New(Home(t.TempDir()), src)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(e.Close)
			cards := e.Snapshot().Computer.Cards
			if len(cards) != 1 {
				t.Fatalf("%d cards, want 1", len(cards))
			}
			if cards[0].Fix != c.fix {
				t.Fatalf("fix %q for %q, want %q", cards[0].Fix, cards[0].Problem, c.fix)
			}
		})
	}
}
