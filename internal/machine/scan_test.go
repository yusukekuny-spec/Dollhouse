package machine_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dollhouse/engine/internal/machine"
	"dollhouse/engine/internal/machine/machinetest"
)

func scan(t *testing.T, c machinetest.Computer) machine.Machine {
	t.Helper()
	return machine.Scan(c.Source(t), "/data")
}

func TestScanBasics(t *testing.T) {
	m := scan(t, machinetest.Computer{RAMGiB: 64, LimitGiB: 32, DiskGB: 500, Driver: "580.95.05",
		NVIDIA: []machinetest.NVIDIA{{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564}}})
	if m.CPU.Threads != 3 || m.CPU.Cores != 2 || m.CPU.Sockets != 1 || !m.CPU.AVX2 || m.CPU.AVX512 {
		t.Errorf("processor: %+v", m.CPU)
	}
	if m.Memory.Total != 64<<30 || m.Memory.Usable() != 32<<30 || m.Memory.Available >= 32<<30 {
		t.Errorf("memory: %+v", m.Memory)
	}
	if m.OS.Name != "Ubuntu 24.04 LTS" || m.OS.Glibc != "2.39" || m.Disk.Free != 500e9 {
		t.Errorf("system: %+v %+v", m.OS, m.Disk)
	}
	if len(m.Cards) != 1 {
		t.Fatalf("cards: %+v", m.Cards)
	}
	c := m.Cards[0]
	if c.Arch != "cuda8.9" || c.Memory != 24564<<20 || c.PCIAddress != "0000:02:00.0" || c.PCIID != "10de:2684" || c.Index != 0 || c.Problem != "" {
		t.Errorf("card: %+v", c)
	}
}

func TestAMDArchitectures(t *testing.T) {
	for version, want := range map[int]string{110000: "gfx1100", 120001: "gfx1201", 100300: "gfx1030", 90010: "gfx90a", 90402: "gfx942", 90006: "gfx906", 110501: "gfx1151"} {
		m := scan(t, machinetest.Computer{RAMGiB: 64, AMD: []machinetest.AMD{{Device: "744c", GFX: version, MiB: 24560}}})
		if got := m.Cards[0].Arch; got != want {
			t.Errorf("%d gave %s, want %s", version, got, want)
		}
	}
}

func TestSharedMemory(t *testing.T) {
	m := scan(t, machinetest.Computer{RAMGiB: 96, AMD: []machinetest.AMD{{Device: "1586", GFX: 110501, MiB: 512, GTT: 90000}}})
	if c := m.Cards[0]; !c.Shared || !c.Integrated || c.Memory != 90512<<20 {
		t.Errorf("AMD: %+v", c)
	}
	m = scan(t, machinetest.Computer{Arch: "arm64", RAMGiB: 119, Driver: "580.95.05", NVIDIA: []machinetest.NVIDIA{{Name: "NVIDIA GB10", CUDA: "12.1"}}})
	if c := m.Cards[0]; !c.Shared || c.Memory != 119<<30 {
		t.Errorf("NVIDIA: %+v", c)
	}
}

func TestProblems(t *testing.T) {
	card := machinetest.NVIDIA{Name: "NVIDIA GeForce RTX 3060", CUDA: "8.6", MiB: 12288}
	with := func(change func(*machinetest.NVIDIA)) []machinetest.NVIDIA {
		c := card
		change(&c)
		return []machinetest.NVIDIA{c}
	}
	for name, tc := range map[string]struct {
		c    machinetest.Computer
		want string
	}{
		"no driver":      {machinetest.Computer{NVIDIA: with(func(n *machinetest.NVIDIA) { n.Kernel = "none" })}, "not installed"},
		"nouveau":        {machinetest.Computer{NVIDIA: with(func(n *machinetest.NVIDIA) { n.Kernel = "nouveau" })}, "nouveau"},
		"virtual":        {machinetest.Computer{NVIDIA: with(func(n *machinetest.NVIDIA) { n.Kernel = "vfio-pci" })}, "virtual machine"},
		"smi broken":     {machinetest.Computer{NVIDIA: []machinetest.NVIDIA{card}}, "does not answer"},
		"card dropped":   {machinetest.Computer{Driver: "580.95.05", NVIDIA: with(func(n *machinetest.NVIDIA) { n.Hidden = true })}, "does not list"},
		"amd no driver":  {machinetest.Computer{AMD: []machinetest.AMD{{Device: "744c", Kernel: "none"}}}, "amdgpu driver is not loaded"},
		"amd no compute": {machinetest.Computer{AMD: []machinetest.AMD{{Device: "744c"}}}, "computing"},
	} {
		tc.c.RAMGiB = 32
		m := scan(t, tc.c)
		if len(m.Cards) != 1 || !strings.Contains(m.Cards[0].Problem, tc.want) || m.Cards[0].Index != -1 {
			t.Errorf("%s: %+v", name, m.Cards)
		}
	}
}

func TestOldSMIStillGivesCards(t *testing.T) {
	m := scan(t, machinetest.Computer{RAMGiB: 32, Driver: "580.95.05", OldSMI: true, NVIDIA: []machinetest.NVIDIA{{Name: "NVIDIA GeForce RTX 3090", CUDA: "8.6", MiB: 24576}}})
	if len(m.Cards) != 1 || m.Cards[0].Arch != "" || m.Cards[0].Memory == 0 {
		t.Errorf("%+v", m.Cards)
	}
}

func TestIntelMemory(t *testing.T) {
	m := scan(t, machinetest.Computer{RAMGiB: 32, Intel: []machinetest.Intel{
		{Device: "e20b", BARMiB: 12288}, {Device: "56a0", BARMiB: 256}, {Device: "a780", BARMiB: 256}}})
	if c := m.Cards; c[0].Memory != 12<<30 || c[1].Memory != 0 || c[1].Integrated || !c[2].Integrated {
		t.Errorf("%+v", c)
	}
	if len(m.Warnings) != 1 {
		t.Errorf("one card has unreadable memory, warnings: %q", m.Warnings)
	}
}

func TestFingerprint(t *testing.T) {
	c := machinetest.Computer{RAMGiB: 64, Driver: "580.95.05", NVIDIA: []machinetest.NVIDIA{{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564}}}
	a := scan(t, c)
	b := a
	b.Cards = []machine.Card{a.Cards[0]}
	b.Cards[0].Free = 5
	b.Disk.Free = 7
	if a.Fingerprint() != b.Fingerprint() {
		t.Error("free memory and disk must not count")
	}
	b.Cards[0].Driver = "590.10"
	if a.Fingerprint() == b.Fingerprint() {
		t.Error("a new driver must count")
	}
}

// A Ryzen AI Max with 96 GiB set aside for graphics in the BIOS: Linux sees
// about 31 GiB, and the 96 GiB are the card's own, not shared (L1-M3).
func TestMemorySetAsideForBuiltInGraphicsIsTheCards(t *testing.T) {
	m := scan(t, machinetest.Computer{RAMGiB: 31, AMD: []machinetest.AMD{{Device: "1586", GFX: 110501, MiB: 96 << 10, GTT: 15 << 10}}})
	if c := m.Cards[0]; c.Shared || !c.Integrated || c.Memory != 96<<30 {
		t.Errorf("AMD with memory set aside: %+v", c)
	}
}

// Refresh reads again only what is free, keeps the rest, and keeps a card's
// last free memory when nvidia-smi does not answer.
func TestRefreshReadsWhatIsFree(t *testing.T) {
	c := machinetest.Computer{RAMGiB: 64, DiskGB: 500, Driver: "580.95.05",
		NVIDIA: []machinetest.NVIDIA{{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564}},
		AMD:    []machinetest.AMD{{Device: "744c", GFX: 110000, MiB: 24560}}}
	s := c.Source(t)
	m := machine.Scan(s, "/data")
	amd := m.Cards[1]
	os.WriteFile(filepath.Join(s.Root, "/sys/bus/pci/devices/"+amd.PCIAddress+"/mem_info_vram_used"), []byte(fmt.Sprintln(8000<<20)), 0o644)
	r, ok := machine.Refresh(s, m)
	if !ok || r.Cards[1].Free != (24560-8000)<<20 || r.Cards[1].Memory != amd.Memory || r.Cards[0].Free != m.Cards[0].Free || r.CPU != m.CPU {
		t.Errorf("refresh: ok %v, %+v", ok, r.Cards)
	}
	run := s.Run
	s.Run = func(name string, args ...string) (string, error) {
		if name == "nvidia-smi" {
			return "", errors.New("exit status 255")
		}
		return run(name, args...)
	}
	if r, ok := machine.Refresh(s, m); ok || r.Cards[0].Free != m.Cards[0].Free || r.Cards[0].Problem != "" {
		t.Errorf("with nvidia-smi failing: ok %v, %+v", ok, r.Cards[0])
	}
}
