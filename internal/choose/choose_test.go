package choose_test

import (
	"strings"
	"testing"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/adapter/strata"
	"dollhouse/engine/internal/choose"
	"dollhouse/engine/internal/machine"
	mt "dollhouse/engine/internal/machine/machinetest"
)

var engines = adapter.Registry{strata.New()}

func decide(t *testing.T, c mt.Computer, s adapter.Settings) (choose.Decision, error) {
	t.Helper()
	return choose.Decide(machine.Scan(c.Source(t), "/data"), engines, s)
}

func nv(driver string, ram int, cards ...mt.NVIDIA) mt.Computer {
	return mt.Computer{RAMGiB: ram, DiskGB: 2000, Driver: driver, NVIDIA: cards}
}

func amd(ram int, cards ...mt.AMD) mt.Computer {
	return mt.Computer{RAMGiB: ram, DiskGB: 2000, AMD: cards}
}

const current = "580.95.05"

var (
	rtx4090 = mt.NVIDIA{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564}
	rtx3060 = mt.NVIDIA{Name: "NVIDIA GeForce RTX 3060", CUDA: "8.6", MiB: 12288}
	rtx5090 = mt.NVIDIA{Name: "NVIDIA GeForce RTX 5090", CUDA: "12.0", MiB: 32607}
	v100    = mt.NVIDIA{Name: "Tesla V100-PCIE-16GB", CUDA: "7.0", MiB: 16384}
	h100    = mt.NVIDIA{Name: "NVIDIA H100 PCIe", CUDA: "9.0", MiB: 81559}
	b200    = mt.NVIDIA{Name: "NVIDIA B200", CUDA: "10.0", MiB: 183359}
)

// Home and enterprise computers, and what each should get.
func TestComputers(t *testing.T) {
	for name, tc := range map[string]struct {
		c            mt.Computer
		family       string
		model        string // empty: nothing can run
		experimental bool
		says         string // must appear in the reasons or warnings
	}{
		"home, 24 GB NVIDIA":        {nv(current, 64, rtx4090), "nvidia-rtx", "Balanced", false, "Strata is the first choice"},
		"home, 12 GB NVIDIA":        {nv(current, 32, rtx3060), "nvidia-rtx", "Compact", false, "stays in system memory"},
		"home, little memory":       {nv(current, 16, mt.NVIDIA{Name: "NVIDIA GeForce RTX 4050 Laptop GPU", CUDA: "8.9", MiB: 6141}), "nvidia-rtx", "Compact", false, "read from the drive"},
		"home, newest NVIDIA":       {nv(current, 64, rtx5090), "nvidia-blackwell", "Ultra", false, "Basalt would be tried first"},
		"home, GTX 10":              {nv(current, 32, mt.NVIDIA{Name: "NVIDIA GeForce GTX 1080 Ti", CUDA: "6.1", MiB: 11264}), "nvidia-pascal", "Compact", true, "experimental"},
		"home, GTX 900":             {nv(current, 32, mt.NVIDIA{Name: "NVIDIA GeForce GTX 980", CUDA: "5.2", MiB: 4096}), "nvidia-old", "", false, "None of the planned engines"},
		"home, old driver":          {nv("550.120", 64, rtx4090), "nvidia-rtx", "", false, "driver is 550.120"},
		"home, older driver":        {nv("575.64.03", 64, rtx4090), "nvidia-rtx", "Balanced", false, "files for older drivers"},
		"home, old smi":             {mt.Computer{RAMGiB: 64, DiskGB: 2000, Driver: current, OldSMI: true, NVIDIA: []mt.NVIDIA{rtx4090}}, "nvidia-rtx", "Balanced", false, ""},
		"home, RX 9070 XT":          {amd(64, mt.AMD{Device: "7550", GFX: 120001, MiB: 16304}), "amd-rx9000", "Compact", false, "Radiance would be tried first"},
		"home, RX 7900 XTX":         {amd(64, mt.AMD{Device: "744c", GFX: 110000, MiB: 24560}), "amd-rx7000", "Balanced", false, "Avalon and Radiance would"},
		"home, RX 6800":             {amd(64, mt.AMD{Device: "73bf", GFX: 100300, MiB: 16368}), "amd-rx6000", "Compact", true, "not tested its RX 6000"},
		"home, Ryzen AI Max":        {amd(128, mt.AMD{Device: "1586", GFX: 110501, MiB: 512, GTT: 110000}), "amd-ryzen-ai-max", "Ultra", false, "share"},
		"home, Arc":                 {mt.Computer{RAMGiB: 64, DiskGB: 2000, Intel: []mt.Intel{{Device: "e20b", BARMiB: 12288}}}, "intel-arc", "Compact", false, ""},
		"home, no card":             {mt.Computer{RAMGiB: 32, DiskGB: 2000}, "", "", false, "No graphics card"},
		"DGX Spark":                 {mt.Computer{Arch: "arm64", RAMGiB: 119, DiskGB: 2000, Driver: current, NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GB10", CUDA: "12.1"}}}, "nvidia-spark", "Ultra", false, "Basalt"},
		"server, three V100":        {nv(current, 256, v100, v100, v100), "nvidia-volta", "Compact", false, "2 more usable card(s)"},
		"server, H100":              {nv(current, 512, h100, h100), "nvidia-datacenter", "Ultra", true, "RustingStrata would be tried first"},
		"server, B200":              {nv(current, 1024, b200), "nvidia-datacenter-new", "Ultra", true, "None of the five"},
		"server, MIG":               {nv(current, 512, mt.NVIDIA{Name: "NVIDIA H100 PCIe", CUDA: "9.0", MiB: 81559, MIG: true}), "nvidia-datacenter", "", false, "MIG"},
		"server, MI300X":            {amd(1024, mt.AMD{Device: "74a1", GFX: 90402, MiB: 196592, Accelerate: true}), "amd-datacenter-new", "", false, "None of the planned engines"},
		"server, MI50":              {amd(256, mt.AMD{Device: "66a1", GFX: 90006, MiB: 32752, Accelerate: true}), "amd-mi50", "", false, "built from source"},
		"server, MI100":             {amd(256, mt.AMD{Device: "738c", GFX: 90008, MiB: 32752, Accelerate: true}), "amd-mi100", "", false, "not part of this version"},
		"ARM server, H100":          {mt.Computer{Arch: "arm64", RAMGiB: 480, DiskGB: 2000, Driver: current, NVIDIA: []mt.NVIDIA{h100}}, "nvidia-datacenter", "", false, "DGX Spark"},
		"old Linux":                 {mt.Computer{Glibc: "2.31", RAMGiB: 64, DiskGB: 2000, Driver: current, NVIDIA: []mt.NVIDIA{rtx4090}}, "nvidia-rtx", "", false, "too old"},
		"Linux without glibc":       {mt.Computer{Glibc: "none", RAMGiB: 64, DiskGB: 2000, Driver: current, NVIDIA: []mt.NVIDIA{rtx4090}}, "nvidia-rtx", "Balanced", false, "No glibc"},
		"container, limited memory": {mt.Computer{RAMGiB: 256, LimitGiB: 16, DiskGB: 2000, Driver: current, NVIDIA: []mt.NVIDIA{rtx3060}}, "nvidia-rtx", "Compact", false, "read from the drive"},
		"full disk":                 {mt.Computer{RAMGiB: 64, DiskGB: 20, Driver: current, NVIDIA: []mt.NVIDIA{rtx4090}}, "nvidia-rtx", "Balanced", false, "free disk space"},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := decide(t, tc.c, adapter.Settings{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.family != "" && d.Cards[0].Family != tc.family {
				t.Errorf("family %s, want %s", d.Cards[0].Family, tc.family)
			}
			model := ""
			if d.Config != nil {
				model = d.Config.Model
			}
			if model != tc.model || d.Experimental != tc.experimental {
				t.Errorf("got %q experimental=%v, want %q %v", model, d.Experimental, tc.model, tc.experimental)
			}
			if text := strings.Join(append(d.Why, d.Warnings...), "\n"); !strings.Contains(text, tc.says) {
				t.Errorf("%q is missing from:\n%s", tc.says, text)
			}
		})
	}
}

func TestBestOfSeveralCards(t *testing.T) {
	// A smaller card with reported runs is preferred over a bigger one without.
	d, _ := decide(t, nv(current, 256, h100, rtx4090), adapter.Settings{})
	if d.Config.Cards[0] != 1 || d.Experimental {
		t.Errorf("%+v", d.Config)
	}
	d, _ = decide(t, nv(current, 64, rtx3060, rtx4090), adapter.Settings{})
	if d.Config.Cards[0] != 1 {
		t.Errorf("the bigger card should win: %+v", d.Config)
	}
	// A broken card does not stop the others.
	broken := rtx4090
	broken.Hidden = true
	d, _ = decide(t, nv(current, 64, broken, rtx3060), adapter.Settings{})
	if d.Engine != "strata" || d.Config.Cards[0] != 0 || d.Config.Model != "Compact" {
		t.Errorf("%+v", d)
	}
}

func TestSettings(t *testing.T) {
	c := nv(current, 128, v100, v100, v100)
	d, err := decide(t, c, adapter.Settings{Cards: []string{"nvidia:0", "nvidia:2"}, Goal: adapter.Many})
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Config; got.Model != "UD-Q4_K_XL" || len(got.Cards) != 2 || got.Cards[1] != 2 || got.Users != 8 || got.Context != 65536 {
		t.Errorf("%+v", got)
	}
	d, err = decide(t, c, adapter.Settings{Users: 40, Context: 100000, Model: "balanced"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Config.Users != 8 || d.Config.Context != 100000 || d.Config.Model != "Balanced" || !strings.Contains(strings.Join(d.Warnings, " "), "at most 8") {
		t.Errorf("%+v %q", d.Config, d.Warnings)
	}
	for name, s := range map[string]adapter.Settings{
		"goal": {Goal: "best"}, "engine": {Engine: "nope"}, "later engine": {Engine: "basalt"}, "model": {Model: "huge"},
		"short": {Context: 100}, "long": {Context: 9999999}, "users": {Users: -1}, "card": {Cards: []string{"nvidia:7"}}, "twice": {Cards: []string{"nvidia:0", "nvidia:0"}},
	} {
		if _, err := decide(t, c, s); err == nil {
			t.Errorf("%s: a wrong setting was accepted", name)
		}
	}
}
