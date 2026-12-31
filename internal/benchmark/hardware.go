package benchmark

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Run runs a program and returns what it printed on standard output. Tests
// replace it with one of their own.
type Run func(ctx context.Context, name string, args []string, dir string) (string, error)

func execRun(ctx context.Context, name string, args []string, dir string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(cleanEnv(os.Environ()), "LC_ALL=C")
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	return string(out), err
}

// cleanEnv leaves out the user's own llama.cpp and Vulkan settings, such as
// GGML_VK_VISIBLE_DEVICES, which would silently change what is measured.
func cleanEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, "LLAMA_") && !strings.HasPrefix(kv, "GGML_VK_") {
			out = append(out, kv)
		}
	}
	return out
}

func (r Run) or() Run {
	if r != nil {
		return r
	}
	return execRun
}

// The bench program prints what no system file can say. --hardware prints:
//
//	hardware (measured before the engine starts)
//	  CPU   AMD Ryzen 9 5950X, 16 cores
//	  RAM   read 45.9 GB/s
//	  GPU   AMD Radeon RX 7900 XTX  PCIe 4.0 x16  host-to-device 28.4 GB/s
//
// A card with no link information still gets its name, and a line that says
// "not measured" simply leaves that number at zero.
var (
	hwCPU  = regexp.MustCompile(`(?m)^\s*CPU\s+(.+?)(?:,\s*(\d+)\s+cores?)?\s*$`)
	hwRAM  = regexp.MustCompile(`(?m)^\s*RAM\s+read\s+([\d.]+)\s+GB/s\s*$`)
	hwGPU  = regexp.MustCompile(`(?m)^\s*GPU\s+(.*)$`)
	hwPCIe = regexp.MustCompile(`PCIe\s+([\d.]+)\s+x(\d+)`)
	hwH2D  = regexp.MustCompile(`host-to-device\s+([\d.]+)\s+GB/s`)
)

// ParseHardware reads the output of the bench program's --hardware.
func ParseHardware(text string) Hardware {
	var h Hardware
	if m := hwCPU.FindStringSubmatch(text); m != nil {
		h.CPU = strings.TrimSpace(m[1])
		h.Cores, _ = strconv.Atoi(m[2])
	}
	if m := hwRAM.FindStringSubmatch(text); m != nil {
		h.RAMReadGBs, _ = strconv.ParseFloat(m[1], 64)
	}
	for _, m := range hwGPU.FindAllStringSubmatch(text, -1) {
		rest := m[1]
		var g GPUHardware
		if p := hwPCIe.FindStringSubmatch(rest); p != nil {
			g.PCIe = p[1] + " x" + p[2]
		}
		if d := hwH2D.FindStringSubmatch(rest); d != nil {
			g.H2DGBs, _ = strconv.ParseFloat(d[1], 64)
		}
		// The card's name is what comes before the first part that describes
		// the link or the copy speed.
		cut := len(rest)
		for _, mark := range []string{"integrated", "PCIe", "host-to-device"} {
			if i := strings.Index(rest, mark); i >= 0 && i < cut {
				cut = i
			}
		}
		g.Name = strings.Join(strings.Fields(rest[:cut]), " ")
		h.GPUs = append(h.GPUs, g)
	}
	return h
}

// MeasureHardware runs the bench program's --hardware and reads what it says.
// It measures the memory bandwidth and the PCIe links; the system files alone
// cannot.
func MeasureHardware(ctx context.Context, bin string, run Run) (Hardware, error) {
	if bin == "" {
		return Hardware{}, errors.New("there is no bench program to measure with")
	}
	out, err := run.or()(ctx, bin, []string{"--hardware"}, "")
	if err != nil {
		return Hardware{}, fmt.Errorf("the bench program could not measure the hardware: %w", err)
	}
	h := ParseHardware(out)
	if h.RAMReadGBs == 0 && len(h.GPUs) == 0 {
		return Hardware{}, errors.New("the bench program measured nothing")
	}
	return h, nil
}

// Disk is how fast the drive reads and writes, measured by Saya itself: the
// bench program measures the memory around the cards, not the drive.
type Disk struct {
	WriteMBs float64 `json:"write_mbs"`
	ReadMBs  float64 `json:"read_mbs"`
}

// storageMiB is how much Saya writes when it measures the drive. Big enough
// to outrun the cache, small enough to be quick.
const storageMiB = 64

// MeasureStorage measures how fast the drive writes and reads by writing a
// file of the given size in MiB (zero uses the default), syncing it, and
// reading it back. The file is removed after. dir says which drive to
// measure, by a folder on it: the system's temporary folder is no good,
// because on many computers it is memory pretending to be a drive. The
// numbers are this drive's on this day: a busy drive measures slower, and a
// cold one faster.
func MeasureStorage(dir string, sizeMiB int) (Disk, error) {
	if dir == "" {
		return Disk{}, errors.New("say which drive to measure, by a folder on it")
	}
	if sizeMiB <= 0 {
		sizeMiB = storageMiB
	}
	data := make([]byte, sizeMiB<<20)
	f, err := os.CreateTemp(dir, "saya-storage-*.tmp")
	if err != nil {
		return Disk{}, err
	}
	name := f.Name()
	defer os.Remove(name)
	start := time.Now()
	wrote := 0
	for wrote < len(data) {
		n, werr := f.Write(data[wrote:])
		wrote += n
		if werr != nil {
			f.Close()
			return Disk{}, fmt.Errorf("the drive could not be written: %w", werr)
		}
	}
	if serr := f.Sync(); serr != nil {
		f.Close()
		return Disk{}, fmt.Errorf("the drive could not be synced: %w", serr)
	}
	writeSeconds := time.Since(start).Seconds()
	if cerr := f.Close(); cerr != nil {
		return Disk{}, cerr
	}
	back := make([]byte, len(data))
	rf, err := os.Open(name)
	if err != nil {
		return Disk{}, err
	}
	defer rf.Close()
	start = time.Now()
	if _, rerr := io.ReadFull(rf, back); rerr != nil {
		return Disk{}, fmt.Errorf("the drive could not be read: %w", rerr)
	}
	readSeconds := time.Since(start).Seconds()
	mib := float64(sizeMiB)
	return Disk{WriteMBs: mib / writeSeconds, ReadMBs: mib / readSeconds}, nil
}

// MeasureCPUInference measures how fast the processor alone writes answers,
// with no layer on the card. It needs the bench program and a model; without
// either it says so honestly rather than measuring nothing.
func MeasureCPUInference(ctx context.Context, bin, model string, run Run) (float64, error) {
	if bin == "" {
		return 0, errors.New("there is no bench program to measure with")
	}
	if model == "" {
		return 0, errors.New("there is no model to measure")
	}
	r, err := Llama{Bin: bin, Model: model, Generations: []int{128}, Extra: []string{"-ngl", "0"}, Run: run}.RunBench(ctx)
	if err != nil {
		return 0, err
	}
	return bestDecode(r), nil
}

// MeasureMixed measures what happens when the processor and the card infer at
// the same time: both benches run together and their write speeds are added.
// It needs the bench program and a model. The number says whether the two
// share the computer well or starve each other; compare it with the two
// measured one at a time.
func MeasureMixed(ctx context.Context, bin, model string, run Run) (float64, error) {
	if bin == "" {
		return 0, errors.New("there is no bench program to measure with")
	}
	if model == "" {
		return 0, errors.New("there is no model to measure")
	}
	type outcome struct {
		tok float64
		err error
	}
	done := make(chan outcome, 2)
	go func() { // the card, with the bench program's own layer choice
		r, err := Llama{Bin: bin, Model: model, Generations: []int{128}, Run: run}.RunBench(ctx)
		done <- outcome{bestDecode(r), err}
	}()
	go func() { // the processor alone
		r, err := Llama{Bin: bin, Model: model, Generations: []int{128}, Extra: []string{"-ngl", "0"}, Run: run}.RunBench(ctx)
		done <- outcome{bestDecode(r), err}
	}()
	a, b := <-done, <-done
	if a.err != nil && b.err != nil {
		return 0, errors.Join(a.err, b.err)
	}
	if a.err != nil {
		return 0, a.err
	}
	if b.err != nil {
		return 0, b.err
	}
	return a.tok + b.tok, nil
}

// bestDecode is the fastest write test in a report: the speed the machine
// really reached when it was writing answers.
func bestDecode(r Report) float64 {
	var best float64
	for _, s := range r.Summary {
		if s.Kind == Decode && s.TokensPerSec > best {
			best = s.TokensPerSec
		}
	}
	return best
}

// The system files answer what needs no measurement: the processor's name and
// core count, the memory size, and each card's PCIe link as the kernel sees it
// right now.
var (
	procModel   = regexp.MustCompile(`(?m)^model name\s*:\s*(.+?)\s*$`)
	procCores   = regexp.MustCompile(`(?m)^cpu cores\s*:\s*(\d+)\s*$`)
	procPhysID  = regexp.MustCompile(`(?m)^physical id\s*:\s*(\d+)\s*$`)
	procEntry   = regexp.MustCompile(`(?m)^processor\s*:`)
	memTotalKiB = regexp.MustCompile(`(?m)^MemTotal:\s+(\d+)\s+kB\s*$`)
)

// The kernel prints the link speed as for example "8 GT/s" or "16.0 GT/s
// PCIe"; the generation is what people call the link by.
var linkGTs = regexp.MustCompile(`^([\d.]+)\s*GT/s`)

// linkGeneration maps the link speed the kernel prints to the PCIe generation.
// A speed it does not know is passed through as it was written.
func linkGeneration(gts string) string {
	m := linkGTs.FindStringSubmatch(strings.TrimSpace(gts))
	if m == nil {
		return strings.TrimSpace(gts)
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	switch v {
	case 2.5:
		return "1.0"
	case 5:
		return "2.0"
	case 8:
		return "3.0"
	case 16:
		return "4.0"
	case 32:
		return "5.0"
	case 64:
		return "6.0"
	}
	return strings.TrimSpace(gts)
}

// ReadSystem reads the hardware description from the system files, without
// measuring anything. The bandwidth stays zero: that needs the bench program.
// fsys is os.DirFS("/") on the real computer.
func ReadSystem(fsys fs.FS) Hardware {
	var h Hardware
	if b, err := fs.ReadFile(fsys, "proc/cpuinfo"); err == nil {
		text := string(b)
		if m := procModel.FindStringSubmatch(text); m != nil {
			h.CPU = strings.TrimSpace(m[1])
		}
		// One package can hold many dies; each "physical id" block counts its
		// own cores once, so hyper-thread siblings do not count twice.
		seen := map[string]bool{}
		cores := 0
		ids := procPhysID.FindAllStringSubmatch(text, -1)
		c := procCores.FindAllStringSubmatch(text, -1)
		for i, id := range ids {
			if i < len(c) && !seen[id[1]] {
				seen[id[1]] = true
				n, _ := strconv.Atoi(c[i][1])
				cores += n
			}
		}
		if cores == 0 { // a computer without physical id lines, such as ARM
			cores = len(procEntry.FindAllStringIndex(text, -1))
		}
		h.Cores = cores
	}
	if b, err := fs.ReadFile(fsys, "proc/meminfo"); err == nil {
		if m := memTotalKiB.FindStringSubmatch(string(b)); m != nil {
			kiB, _ := strconv.ParseUint(m[1], 10, 64)
			h.RAMTotalGiB = float64(kiB) / (1024 * 1024)
		}
	}
	for _, addr := range listDir(fsys, "sys/bus/pci/devices") {
		dir := "sys/bus/pci/devices/" + addr
		class := strings.TrimPrefix(readFile(fsys, dir+"/class"), "0x")
		// 03xxxx is graphics, 12xxxx is an accelerator without a screen output.
		if !strings.HasPrefix(class, "03") && !strings.HasPrefix(class, "12") {
			continue
		}
		vendor := readFile(fsys, dir+"/vendor")
		if vendor != "0x10de" && vendor != "0x1002" { // NVIDIA and AMD only
			continue
		}
		var g GPUHardware
		var parts []string
		if speed := linkGeneration(readFile(fsys, dir+"/current_link_speed")); speed != "" {
			parts = append(parts, speed)
		}
		if width := readFile(fsys, dir+"/current_link_width"); width != "" {
			parts = append(parts, "x"+width)
		}
		g.PCIe = strings.Join(parts, " ")
		h.GPUs = append(h.GPUs, g)
	}
	return h
}

func readFile(fsys fs.FS, p string) string {
	b, err := fs.ReadFile(fsys, p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func listDir(fsys fs.FS, p string) []string {
	entries, err := fs.ReadDir(fsys, p)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// FindCaldera looks for the bench program where an installed Basalt or Caldera
// keeps it. Caldera builds its programs into the bin folder of its source.
func FindCaldera(dir string) string {
	for _, p := range []string{
		filepath.Join(dir, "bin", "basalt-bench"),
		filepath.Join(dir, "bin", "caldera-bench"),
		filepath.Join(dir, "basalt-bench"),
		filepath.Join(dir, "caldera-bench"),
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
