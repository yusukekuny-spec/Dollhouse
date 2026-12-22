// Package machinetest describes computers for tests, as the files and command
// answers that Linux and the drivers would give.
//
// These computers are made up from the documented formats. None was captured
// from a real machine, so a real one can still show something unexpected.
package machinetest

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dollhouse/engine/internal/machine"
)

// Computer is a made-up computer.
type Computer struct {
	Arch     string // amd64 when empty
	Glibc    string // 2.39 when empty, "none" for a Linux without it
	RAMGiB   int
	LimitGiB int // a container's limit
	DiskGB   uint64
	NVIDIA   []NVIDIA
	Driver   string // NVIDIA's; when empty nvidia-smi is missing
	OldSMI   bool   // an nvidia-smi that does not know compute_cap and MIG
	AMD      []AMD
	Intel    []Intel
	Files    map[string]string // more files
}

type NVIDIA struct {
	Name, CUDA string
	MiB        int // 0: the chip reports no memory of its own
	MIG        bool
	Kernel     string // kernel driver, "nvidia" when empty
	Hidden     bool   // on the bus but missing from nvidia-smi
}

type AMD struct {
	Device     string // PCI id
	GFX        int    // as the kernel writes it, e.g. 110000
	MiB, GTT   int
	Kernel     string // "amdgpu" when empty
	Accelerate bool   // PCI class of a card without screens
}

type Intel struct {
	Device string
	BARMiB int
}

// Source writes the computer to a temporary folder.
func (c Computer) Source(t testing.TB) machine.Source {
	t.Helper()
	root := t.TempDir()
	write := func(p, text string) {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	slot := 0
	pci := func(vendor, device, class, driver string) string {
		slot++
		addr := fmt.Sprintf("0000:%02x:00.0", slot)
		dir := "/sys/bus/pci/devices/" + addr
		write(dir+"/vendor", "0x"+vendor+"\n")
		write(dir+"/device", "0x"+device+"\n")
		write(dir+"/class", "0x"+class+"\n")
		if driver != "none" {
			if err := os.Symlink("../../../../bus/pci/drivers/"+driver, filepath.Join(root, dir, "driver")); err != nil {
				t.Fatal(err)
			}
		}
		return addr
	}
	or := func(v, normal string) string {
		if v == "" {
			return normal
		}
		return v
	}

	write("/etc/os-release", "NAME=\"Ubuntu\"\nID=ubuntu\nPRETTY_NAME=\"Ubuntu 24.04 LTS\"\n")
	write("/proc/sys/kernel/osrelease", "6.8.0-generic\n")
	write("/proc/cpuinfo", "processor\t: 0\nmodel name\t: Example CPU\nphysical id\t: 0\ncore id\t\t: 0\nflags\t\t: sse avx2\n\n"+
		"processor\t: 1\nmodel name\t: Example CPU\nphysical id\t: 0\ncore id\t\t: 0\nflags\t\t: sse avx2\n\n"+
		"processor\t: 2\nmodel name\t: Example CPU\nphysical id\t: 0\ncore id\t\t: 1\nflags\t\t: sse avx2\n")
	write("/proc/meminfo", fmt.Sprintf("MemTotal: %d kB\nMemFree: 1 kB\nMemAvailable: %d kB\n", c.RAMGiB<<20, c.RAMGiB<<20*9/10))
	if c.LimitGiB > 0 {
		write("/sys/fs/cgroup/memory.max", fmt.Sprintln(c.LimitGiB<<30))
		write("/sys/fs/cgroup/memory.current", "1048576\n")
	}
	pci("1a03", "2000", "030000", "ast") // a server board's own screen chip, never a candidate

	var rows [][]string
	for _, n := range c.NVIDIA {
		addr := pci("10de", "2684", "030000", or(n.Kernel, "nvidia"))
		if n.Hidden {
			continue
		}
		mem := "[N/A]"
		if n.MiB > 0 {
			mem = fmt.Sprint(n.MiB)
		}
		mig := "[N/A]"
		if n.MIG {
			mig = "Enabled"
		}
		rows = append(rows, []string{fmt.Sprint(len(rows)), "0000" + strings.ToUpper(addr), n.Name, mem, mem, c.Driver, n.CUDA, mig})
	}
	for i, a := range c.AMD {
		class := "030000"
		if a.Accelerate {
			class = "120000"
		}
		addr := pci("1002", a.Device, class, or(a.Kernel, "amdgpu"))
		dir := "/sys/bus/pci/devices/" + addr
		write(dir+"/mem_info_vram_total", fmt.Sprintln(a.MiB<<20))
		write(dir+"/mem_info_vram_used", "1048576\n")
		write(dir+"/mem_info_gtt_total", fmt.Sprintln(a.GTT<<20))
		write(dir+"/mem_info_gtt_used", "0\n")
		if a.GFX > 0 {
			write("/sys/class/kfd/kfd/topology/nodes/0/properties", "cpu_cores_count 8\ngfx_target_version 0\n")
			write(fmt.Sprintf("/sys/class/kfd/kfd/topology/nodes/%d/properties", i+1),
				fmt.Sprintf("cpu_cores_count 0\nsimd_count 64\ngfx_target_version %d\nlocation_id %d\ndomain 0\n", a.GFX, slot<<8))
		}
	}
	for _, i := range c.Intel {
		addr := pci("8086", i.Device, "030000", "xe")
		write("/sys/bus/pci/devices/"+addr+"/resource", fmt.Sprintf(
			"0x0000000080000000 0x0000000080ffffff 0x0000000000140204\n0x0000000000000000 0x0000000000000000 0x0000000000000000\n0x%016x 0x%016x 0x000000000014220c\n",
			uint64(0x4000000000), uint64(0x4000000000)+uint64(i.BARMiB)<<20-1))
	}
	for p, text := range c.Files {
		write(p, text)
	}

	columns := map[string]int{"index": 0, "pci.bus_id": 1, "name": 2, "memory.total": 3, "memory.free": 4, "driver_version": 5, "compute_cap": 6, "mig.mode.current": 7}
	return machine.Source{
		Root: root, Arch: or(c.Arch, "amd64"),
		Free: func(string) (uint64, error) { return c.DiskGB * 1e9, nil },
		Run: func(name string, args ...string) (string, error) {
			switch name {
			case "getconf":
				if c.Glibc == "none" {
					return "", errors.New("unknown variable")
				}
				return "glibc " + or(c.Glibc, "2.39") + "\n", nil
			case "nvidia-smi":
				if c.Driver == "" {
					return "", errors.New("executable file not found in $PATH")
				}
				fields := strings.Split(strings.TrimPrefix(args[0], "--query-gpu="), ",")
				var out strings.Builder
				for _, r := range rows {
					var cells []string
					for _, f := range fields {
						i, known := columns[f]
						if !known || c.OldSMI && i > 5 {
							return "Field \"" + f + "\" is not a valid field to query.\n", errors.New("exit status 2")
						}
						cells = append(cells, r[i])
					}
					out.WriteString(strings.Join(cells, ", ") + "\n")
				}
				return out.String(), nil
			}
			return "", errors.New("not found")
		},
	}
}
