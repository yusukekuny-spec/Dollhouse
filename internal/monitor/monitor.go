// Package monitor watches the computer while it works, without ever changing
// it: the pressure the kernel feels on its CPU, memory and IO, and what each
// AMD card is doing. Nothing here writes, and nothing here touches a voltage,
// a clock or a driver setting; every number is read from a system file.
package monitor

import (
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// rootFS is the real computer's file tree.
func rootFS() fs.FS { return os.DirFS("/") }

// Pressure is one reading of the kernel's pressure stall information: how
// much time tasks spent stalled waiting for each kind of resource.
type Pressure struct {
	At     time.Time
	CPU    Resource
	Memory Resource
	IO     Resource
}

// Resource is what one kind of resource feels. The "some" numbers are the
// percent of time at least one task was stalled waiting; the "full" numbers
// are the percent of time every runnable task was stalled. Zero means the
// kernel saw no stall, and a resource the kernel does not report stays zero.
type Resource struct {
	SomeAvg10  float64
	SomeAvg60  float64
	SomeAvg300 float64
	FullAvg10  float64
	FullAvg60  float64
	FullAvg300 float64
	Total      uint64 // stall time in microseconds since boot
}

// Read reads the pressure files from fsys, which is "/" on the real
// computer. A kind of resource the kernel does not report stays empty; if
// none of them can be read, the error says so.
func Read(fsys fs.FS) (Pressure, error) {
	p := Pressure{At: time.Now()}
	any := false
	for name, into := range map[string]*Resource{
		"proc/pressure/cpu":    &p.CPU,
		"proc/pressure/memory": &p.Memory,
		"proc/pressure/io":     &p.IO,
	} {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			continue
		}
		if parsePressure(string(b), into) {
			any = true
		}
	}
	if !any {
		return Pressure{}, fmt.Errorf("the kernel does not report any pressure")
	}
	return p, nil
}

var pressureLine = regexp.MustCompile(`(?m)^(some|full)\s+(.*)$`)
var pressurePair = regexp.MustCompile(`(avg10|avg60|avg300|total)=([\d.]+)`)

// parsePressure reads one pressure file. It says whether anything was read.
func parsePressure(text string, r *Resource) bool {
	any := false
	for _, m := range pressureLine.FindAllStringSubmatch(text, -1) {
		full := m[1] == "full"
		for _, kv := range pressurePair.FindAllStringSubmatch(m[2], -1) {
			v, _ := strconv.ParseFloat(kv[2], 64)
			switch kv[1] {
			case "avg10":
				if full {
					r.FullAvg10 = v
				} else {
					r.SomeAvg10 = v
				}
			case "avg60":
				if full {
					r.FullAvg60 = v
				} else {
					r.SomeAvg60 = v
				}
			case "avg300":
				if full {
					r.FullAvg300 = v
				} else {
					r.SomeAvg300 = v
				}
			case "total":
				if !full {
					r.Total, _ = strconv.ParseUint(kv[2], 10, 64)
				}
			}
			any = true
		}
	}
	return any
}

// Card is what one AMD card says about itself, read from the kernel's files.
// Every number is zero when the file that holds it is not there.
type Card struct {
	Name           string // the drm node, for example "card1"
	GPUBusyPct     float64
	MemBusyPct     float64
	VRAMUsedBytes  uint64
	VRAMTotalBytes uint64
	TempC          float64 // the edge sensor
	JunctionC      float64 // the hottest spot on the chip, when the kernel names one
	PowerW         float64 // the board's average draw, or its draw now where the kernel gives only that
}

var cardNode = regexp.MustCompile(`^card\d+$`)

// Cards reads every card whose kernel files answer, which today means every
// AMD card. fsys is "/" on the real computer. Cards are in node order.
func Cards(fsys fs.FS) []Card {
	entries, err := fs.ReadDir(fsys, "sys/class/drm")
	if err != nil {
		return nil
	}
	// ReadDir sorts by name, which puts card10 before card2; node order is
	// by number.
	slices.SortStableFunc(entries, func(a, b fs.DirEntry) int { return cmp.Compare(nodeNumber(a.Name()), nodeNumber(b.Name())) })
	var out []Card
	for _, e := range entries {
		name := e.Name()
		// The node names are cards; connector names like card1-DP-1 hang
		// off the same folder. A node is a link to the device, so its type
		// cannot be trusted; whether its files answer decides.
		if !cardNode.MatchString(name) {
			continue
		}
		dir := "sys/class/drm/" + name + "/device"
		c := Card{Name: name}
		b, err := fs.ReadFile(fsys, dir+"/gpu_busy_percent")
		if err != nil {
			continue // a card that does not answer is not an AMD card to watch
		}
		c.GPUBusyPct, _ = strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		if b, err := fs.ReadFile(fsys, dir+"/mem_busy_percent"); err == nil {
			c.MemBusyPct, _ = strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		}
		if b, err := fs.ReadFile(fsys, dir+"/mem_info_vram_used"); err == nil {
			c.VRAMUsedBytes, _ = strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
		}
		if b, err := fs.ReadFile(fsys, dir+"/mem_info_vram_total"); err == nil {
			c.VRAMTotalBytes, _ = strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
		}
		c.TempC, c.JunctionC, c.PowerW = cardSensors(fsys, dir)
		out = append(out, c)
	}
	return out
}

// nodeNumber is the number in a node name such as "card12", or -1.
func nodeNumber(name string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(name, "card"))
	if err != nil || !cardNode.MatchString(name) {
		return -1
	}
	return n
}

// cardSensors reads the card's temperature and power, which the kernel keeps
// under an hwmon folder of its own. Temperatures are in millidegrees and
// power in microwatts; junk reads as zero.
func cardSensors(fsys fs.FS, dir string) (tempC, junctionC, powerW float64) {
	hmons, err := fs.ReadDir(fsys, dir+"/hwmon")
	if err != nil {
		return
	}
	for _, h := range hmons {
		if !strings.HasPrefix(h.Name(), "hwmon") {
			continue
		}
		base := dir + "/hwmon/" + h.Name() + "/"
		if tempC == 0 {
			if b, err := fs.ReadFile(fsys, base+"temp1_input"); err == nil {
				m, _ := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
				tempC = m / 1000
			}
		}
		if junctionC == 0 {
			junctionC = labelledTemp(fsys, base, "junction")
		}
		if powerW == 0 {
			// Newer kernels drop power1_average on some cards and keep only
			// power1_input, the reading of the moment.
			for _, f := range []string{"power1_average", "power1_input"} {
				if b, err := fs.ReadFile(fsys, base+f); err == nil {
					u, _ := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
					if powerW = u / 1e6; powerW > 0 {
						break
					}
				}
			}
		}
	}
	return
}

// labelledTemp finds the temperature sensor the kernel labels, for example
// "junction", and reads it.
func labelledTemp(fsys fs.FS, base, label string) float64 {
	entries, err := fs.ReadDir(fsys, strings.TrimSuffix(base, "/"))
	if err != nil {
		return 0
	}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, "temp") || !strings.HasSuffix(name, "_label") {
			continue
		}
		if b, err := fs.ReadFile(fsys, base+name); err == nil && strings.TrimSpace(string(b)) == label {
			if tb, err := fs.ReadFile(fsys, base+strings.TrimSuffix(name, "_label")+"_input"); err == nil {
				m, _ := strconv.ParseFloat(strings.TrimSpace(string(tb)), 64)
				return m / 1000
			}
		}
	}
	return 0
}

// Snapshot is one reading of the whole computer.
type Snapshot struct {
	Pressure Pressure
	Cards    []Card
}

// SnapshotNow reads the real computer once.
func SnapshotNow() Snapshot {
	p, err := Read(rootFS())
	if err != nil {
		p = Pressure{At: time.Now()}
	}
	return Snapshot{Pressure: p, Cards: Cards(rootFS())}
}

// PressureNow reads the real computer's pressure files once, without the
// cards. An error says the kernel reports no pressure at all.
func PressureNow() (Pressure, error) { return Read(rootFS()) }
