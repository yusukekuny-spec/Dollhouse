package benchmark

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"
)

// The text this computer's bench program really printed, measured before any
// engine started.
const realHardware = `hardware (measured before the engine starts)
  CPU   AMD Ryzen 9 5950X, 16 cores
  RAM   read 45.9 GB/s
  GPU   AMD Radeon RX 7900 XTX  PCIe 4.0 x16  host-to-device 28.4 GB/s
`

func TestParseHardwareReadsWhatWasMeasured(t *testing.T) {
	h := ParseHardware(realHardware)
	if h.CPU != "AMD Ryzen 9 5950X" || h.Cores != 16 {
		t.Errorf("the processor was read wrong: %+v", h)
	}
	if h.RAMReadGBs != 45.9 {
		t.Errorf("the memory speed was read wrong: %+v", h)
	}
	if len(h.GPUs) != 1 {
		t.Fatalf("expected one card, got %+v", h.GPUs)
	}
	g := h.GPUs[0]
	if g.Name != "AMD Radeon RX 7900 XTX" || g.PCIe != "4.0 x16" || g.H2DGBs != 28.4 {
		t.Errorf("the card was read wrong: %+v", g)
	}
}

func TestParseHardwareHandlesWhatWasNotMeasured(t *testing.T) {
	h := ParseHardware("hardware (measured before the engine starts)\n" +
		"  CPU   unknown\n" +
		"  RAM   read speed not measured\n" +
		"  GPU   Some Card  integrated  host-to-device not measured\n")
	if h.CPU != "unknown" || h.Cores != 0 || h.RAMReadGBs != 0 {
		t.Errorf("the unread parts should stay empty: %+v", h)
	}
	if len(h.GPUs) != 1 || h.GPUs[0].Name != "Some Card" || h.GPUs[0].PCIe != "" || h.GPUs[0].H2DGBs != 0 {
		t.Errorf("the integrated card was read wrong: %+v", h.GPUs)
	}
}

func TestParseHardwareKeepsSeveralCards(t *testing.T) {
	h := ParseHardware("  GPU   Card One  PCIe 4.0 x16  host-to-device 28.4 GB/s\n" +
		"  GPU   Card Two  PCIe 3.0 x4\n")
	if len(h.GPUs) != 2 {
		t.Fatalf("expected two cards, got %+v", h.GPUs)
	}
	if h.GPUs[1].PCIe != "3.0 x4" || h.GPUs[1].H2DGBs != 0 {
		t.Errorf("the second card was read wrong: %+v", h.GPUs[1])
	}
}

func TestMeasureHardwareRunsTheBenchProgram(t *testing.T) {
	var gotArgs []string
	run := func(ctx context.Context, name string, args []string, dir string) (string, error) {
		gotArgs = args
		return realHardware, nil
	}
	h, err := MeasureHardware(context.Background(), "/some/basalt-bench", run)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotArgs) != 1 || gotArgs[0] != "--hardware" {
		t.Errorf("the bench program was asked for %v, not --hardware", gotArgs)
	}
	if h.RAMReadGBs != 45.9 {
		t.Errorf("the measurement was lost: %+v", h)
	}
	if _, err := MeasureHardware(context.Background(), "", nil); err == nil {
		t.Error("measuring without a bench program should say so")
	}
	failing := func(ctx context.Context, name string, args []string, dir string) (string, error) {
		return "", errors.New("no permission")
	}
	if _, err := MeasureHardware(context.Background(), "/some/basalt-bench", failing); err == nil {
		t.Error("a failing bench program should be reported")
	}
}

func TestReadSystemReadsTheFiles(t *testing.T) {
	sys := fstest.MapFS{
		"proc/cpuinfo": &fstest.MapFile{Data: []byte(
			"processor\t: 0\nphysical id\t: 0\ncore id\t: 0\ncpu cores\t: 2\nmodel name\t: Test Processor\n" +
				"processor\t: 1\nphysical id\t: 0\ncore id\t: 1\ncpu cores\t: 2\nmodel name\t: Test Processor\n" +
				"processor\t: 2\nphysical id\t: 0\ncore id\t: 0\ncpu cores\t: 2\nmodel name\t: Test Processor\n" +
				"processor\t: 3\nphysical id\t: 0\ncore id\t: 1\ncpu cores\t: 2\nmodel name\t: Test Processor\n")},
		"proc/meminfo":                                        &fstest.MapFile{Data: []byte("MemTotal:       132123456 kB\n")},
		"sys/bus/pci/devices/0000:01:00.0/class":              &fstest.MapFile{Data: []byte("0x030000\n")},
		"sys/bus/pci/devices/0000:01:00.0/vendor":             &fstest.MapFile{Data: []byte("0x1002\n")},
		"sys/bus/pci/devices/0000:01:00.0/current_link_speed": &fstest.MapFile{Data: []byte("16.0 GT/s PCIe\n")},
		"sys/bus/pci/devices/0000:01:00.0/current_link_width": &fstest.MapFile{Data: []byte("16\n")},
		// a disk the class says is not a card
		"sys/bus/pci/devices/0000:02:00.0/class":  &fstest.MapFile{Data: []byte("0x010802\n")},
		"sys/bus/pci/devices/0000:02:00.0/vendor": &fstest.MapFile{Data: []byte("0x1002\n")},
	}
	h := ReadSystem(sys)
	if h.CPU != "Test Processor" {
		t.Errorf("the processor name was read wrong: %q", h.CPU)
	}
	if h.Cores != 2 {
		t.Errorf("expected 2 cores counted once per package, got %d", h.Cores)
	}
	if h.RAMTotalGiB < 125 || h.RAMTotalGiB > 127 {
		t.Errorf("the memory size was read wrong: %f GiB", h.RAMTotalGiB)
	}
	if len(h.GPUs) != 1 || h.GPUs[0].PCIe != "4.0 x16" {
		t.Errorf("the card's link was read wrong: %+v", h.GPUs)
	}
}

func TestReadSystemWithoutFiles(t *testing.T) {
	h := ReadSystem(fstest.MapFS{})
	if h.CPU != "" || h.Cores != 0 || h.RAMTotalGiB != 0 || len(h.GPUs) != 0 {
		t.Errorf("an empty system should read as nothing measured: %+v", h)
	}
}

func TestLinkGeneration(t *testing.T) {
	for in, want := range map[string]string{
		"2.5 GT/s":       "1.0",
		"5.0 GT/s":       "2.0",
		"8 GT/s":         "3.0",
		"16.0 GT/s PCIe": "4.0",
		"32 GT/s":        "5.0",
		"64 GT/s":        "6.0",
		"some new link":  "some new link",
	} {
		if got := linkGeneration(in); got != want {
			t.Errorf("linkGeneration(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindCalderaLooksWhereCalderaKeepsIt(t *testing.T) {
	dir := t.TempDir()
	if got := FindCaldera(dir); got != "" {
		t.Errorf("an empty folder should find nothing, got %q", got)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "basalt-bench"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindCaldera(dir); got != filepath.Join(bin, "basalt-bench") {
		t.Errorf("FindCaldera = %q", got)
	}
}

func TestKind(t *testing.T) {
	for test, want := range map[string]string{
		"conv":           Decode,
		"struct":         Decode,
		"prose":          Decode,
		"grammar":        Decode,
		"tg conv":        Decode,
		"tg128":          Decode,
		"tg128 @4096":    Decode,
		"pp16384":        Prefill,
		"pp512":          Prefill,
		"something else": "",
		"":               "",
	} {
		if got := Kind(test); got != want {
			t.Errorf("Kind(%q) = %q, want %q", test, got, want)
		}
	}
}

func TestMeasureStorage(t *testing.T) {
	dir := t.TempDir()
	d, err := MeasureStorage(dir, 1)
	if err != nil {
		t.Fatal(err)
	}
	if d.WriteMBs <= 0 || d.ReadMBs <= 0 {
		t.Errorf("the drive measured %v write and %v read", d.WriteMBs, d.ReadMBs)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "saya-storage-*"))
	if len(left) != 0 {
		t.Errorf("the measured file was left behind: %v", left)
	}
	if _, err := MeasureStorage("", 1); err == nil {
		t.Error("measuring without saying which drive should say so")
	}
}

func TestMeasureCPUInference(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "llama-bench")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	var gotArgs []string
	run := func(ctx context.Context, name string, args []string, dir string) (string, error) {
		gotArgs = args
		return llamaJSONText, nil
	}
	tok, err := MeasureCPUInference(context.Background(), bin, "/models/q.gguf", run)
	if err != nil {
		t.Fatal(err)
	}
	if tok != 158.0 {
		t.Errorf("CPU inference = %v, want the write test's 158", tok)
	}
	if !slices.Contains(gotArgs, "-ngl") {
		t.Errorf("the CPU run should ask for no layers on the card: %v", gotArgs)
	}
	if _, err := MeasureCPUInference(context.Background(), "", "/models/q.gguf", run); err == nil {
		t.Error("measuring without a bench program should say so")
	}
	if _, err := MeasureCPUInference(context.Background(), bin, "", run); err == nil {
		t.Error("measuring without a model should say so")
	}
}

func TestMeasureMixed(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "llama-bench")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(ctx context.Context, name string, args []string, dir string) (string, error) {
		return llamaJSONText, nil
	}
	tok, err := MeasureMixed(context.Background(), bin, "/models/q.gguf", run)
	if err != nil {
		t.Fatal(err)
	}
	if tok != 316.0 {
		t.Errorf("the two runs together measured %v, want 316", tok)
	}
	failing := func(ctx context.Context, name string, args []string, dir string) (string, error) {
		return "", errors.New("no")
	}
	if _, err := MeasureMixed(context.Background(), bin, "/models/q.gguf", failing); err == nil {
		t.Error("a failing run should be reported")
	}
}
