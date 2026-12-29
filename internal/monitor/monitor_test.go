package monitor

import (
	"testing"
	"testing/fstest"
)

// The pressure files this computer's kernel really writes.
const (
	cpuPressure = `some avg10=1.23 avg60=0.45 avg300=0.12 total=12345678
full avg10=0.00 avg60=0.00 avg300=0.00 total=0
`
	memPressure = `some avg10=0.00 avg60=0.00 avg300=0.00 total=0
full avg10=0.00 avg60=0.00 avg300=0.00 total=0
`
	ioPressure = `some avg10=4.56 avg60=2.34 avg300=1.00 total=98765
full avg10=0.00 avg60=0.00 avg300=0.00 total=0
`
)

func TestReadPressure(t *testing.T) {
	sys := fstest.MapFS{
		"proc/pressure/cpu":    &fstest.MapFile{Data: []byte(cpuPressure)},
		"proc/pressure/memory": &fstest.MapFile{Data: []byte(memPressure)},
		"proc/pressure/io":     &fstest.MapFile{Data: []byte(ioPressure)},
	}
	p, err := Read(sys)
	if err != nil {
		t.Fatal(err)
	}
	if p.At.IsZero() {
		t.Error("the reading has no time")
	}
	if p.CPU.SomeAvg10 != 1.23 || p.CPU.SomeAvg60 != 0.45 || p.CPU.SomeAvg300 != 0.12 || p.CPU.Total != 12345678 {
		t.Errorf("the CPU pressure was read wrong: %+v", p.CPU)
	}
	if p.CPU.FullAvg10 != 0 {
		t.Errorf("the full line should still be read: %+v", p.CPU)
	}
	if p.IO.SomeAvg10 != 4.56 || p.IO.Total != 98765 {
		t.Errorf("the IO pressure was read wrong: %+v", p.IO)
	}
	if p.Memory.SomeAvg10 != 0 || p.Memory.Total != 0 {
		t.Errorf("a quiet resource should read as zero, not wrong: %+v", p.Memory)
	}
}

func TestReadPressureWithoutKernelSupport(t *testing.T) {
	if _, err := Read(fstest.MapFS{}); err == nil {
		t.Error("a kernel that reports nothing should be reported")
	}
	// One missing file does not lose the other two.
	sys := fstest.MapFS{
		"proc/pressure/cpu": &fstest.MapFile{Data: []byte(cpuPressure)},
	}
	p, err := Read(sys)
	if err != nil {
		t.Fatal(err)
	}
	if p.CPU.SomeAvg10 != 1.23 {
		t.Errorf("the CPU pressure was lost: %+v", p.CPU)
	}
}

func TestCardsReadsWhatTheKernelSays(t *testing.T) {
	// The layout this computer's kernel really keeps: the busy numbers sit
	// under the card's device folder, the sensors under an hwmon folder.
	dir := "sys/class/drm/card1/device/"
	hw := dir + "hwmon/hwmon4/"
	sys := fstest.MapFS{
		dir + "gpu_busy_percent":    &fstest.MapFile{Data: []byte("42\n")},
		dir + "mem_busy_percent":    &fstest.MapFile{Data: []byte("17\n")},
		dir + "mem_info_vram_used":  &fstest.MapFile{Data: []byte("8589934592\n")},
		dir + "mem_info_vram_total": &fstest.MapFile{Data: []byte("25753026560\n")},
		hw + "temp1_input":          &fstest.MapFile{Data: []byte("66000\n")},
		hw + "temp1_label":          &fstest.MapFile{Data: []byte("edge\n")},
		hw + "temp2_input":          &fstest.MapFile{Data: []byte("79000\n")},
		hw + "temp2_label":          &fstest.MapFile{Data: []byte("junction\n")},
		hw + "power1_average":       &fstest.MapFile{Data: []byte("270000000\n")},
		hw + "power1_label":         &fstest.MapFile{Data: []byte("PPT\n")},
		// a connector node is not a card
		"sys/class/drm/card1-DP-1/status": &fstest.MapFile{Data: []byte("connected\n")},
		// a card whose files do not answer is not watched
		"sys/class/drm/card0/device/something": &fstest.MapFile{Data: []byte("x\n")},
	}
	cards := Cards(sys)
	if len(cards) != 1 {
		t.Fatalf("expected one card, got %+v", cards)
	}
	c := cards[0]
	if c.Name != "card1" || c.GPUBusyPct != 42 || c.MemBusyPct != 17 {
		t.Errorf("the card was read wrong: %+v", c)
	}
	if c.VRAMUsedBytes != 8589934592 || c.VRAMTotalBytes != 25753026560 {
		t.Errorf("the memory was read wrong: %+v", c)
	}
	if c.TempC != 66 || c.JunctionC != 79 || c.PowerW != 270 {
		t.Errorf("the temperature and power were read wrong: %+v", c)
	}
}

func TestCardsWithoutFiles(t *testing.T) {
	if cards := Cards(fstest.MapFS{}); cards != nil {
		t.Errorf("an empty system should find no cards, got %+v", cards)
	}
	// A card with only its busy percent still gets read; the rest stays zero.
	sys := fstest.MapFS{
		"sys/class/drm/card0/device/gpu_busy_percent": &fstest.MapFile{Data: []byte("7\n")},
	}
	cards := Cards(sys)
	if len(cards) != 1 || cards[0].GPUBusyPct != 7 || cards[0].TempC != 0 ||
		cards[0].JunctionC != 0 || cards[0].PowerW != 0 {
		t.Errorf("the card was read wrong: %+v", cards)
	}
}

func TestSnapshotNowOnThisComputer(t *testing.T) {
	// On the real computer the pressure files are there; elsewhere the
	// snapshot still comes back with whatever could be read.
	s := SnapshotNow()
	if s.Pressure.CPU.SomeAvg10 < 0 {
		t.Errorf("the snapshot is nonsense: %+v", s)
	}
}

func TestPressureNowOnThisComputer(t *testing.T) {
	// On a kernel with pressure stall information the reading says when it
	// was taken; elsewhere the error says the kernel reports nothing.
	p, err := PressureNow()
	if err != nil {
		t.Skip("this kernel does not report any pressure")
	}
	if p.At.IsZero() {
		t.Error("the reading has no time")
	}
}
