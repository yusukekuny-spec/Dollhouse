package machine

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// pciDevice is a graphics card or accelerator on the PCI bus. It is seen even
// when its driver is missing, which is how setup can say what to fix.
type pciDevice struct {
	address, vendor, device, driver string
}

var pciVendors = map[string]string{"10de": NVIDIA, "1002": AMD, "8086": Intel}

func scanPCI(s Source) []pciDevice {
	const base = "/sys/bus/pci/devices"
	var out []pciDevice
	for _, addr := range s.list(base) {
		dir := base + "/" + addr
		class := hexID(s.read(dir + "/class"))
		// 03xxxx is graphics, 12xxxx is an accelerator without a screen output.
		if !strings.HasPrefix(class, "03") && !strings.HasPrefix(class, "12") {
			continue
		}
		vendor := hexID(s.read(dir + "/vendor"))
		if pciVendors[vendor] == "" { // for example a server board's own screen chip
			continue
		}
		d := pciDevice{address: strings.ToLower(addr), vendor: vendor, device: hexID(s.read(dir + "/device"))}
		if target, err := os.Readlink(s.path(dir + "/driver")); err == nil {
			d.driver = filepath.Base(target)
		}
		out = append(out, d)
	}
	return out
}

func hexID(v string) string { return strings.ToLower(strings.TrimPrefix(v, "0x")) }

func (d pciDevice) id() string { return d.vendor + ":" + d.device }

// pciName looks the card up in the system's PCI list, when it has one.
func pciName(s Source, d pciDevice) string {
	for _, p := range []string{"/usr/share/misc/pci.ids", "/usr/share/hwdata/pci.ids"} {
		in := false
		for _, line := range strings.Split(s.read(p), "\n") {
			switch {
			case strings.HasPrefix(line, "\t\t"), strings.HasPrefix(line, "#"):
			case strings.HasPrefix(line, "\t"):
				if name, ok := strings.CutPrefix(line, "\t"+d.device+"  "); in && ok {
					// "Navi 31 [Radeon RX 7900 XT]": people know the name in brackets.
					if i := strings.LastIndex(name, "["); i >= 0 {
						name = strings.TrimSuffix(name[i+1:], "]")
					}
					return name
				}
			default:
				in = strings.HasPrefix(line, d.vendor+"  ")
			}
		}
	}
	return ""
}

// --- NVIDIA

func (m *Machine) scanNVIDIA(s Source, pci []pciDevice) {
	seen := map[string]bool{}
	rows, err := smi(s, "index,pci.bus_id,name,memory.total,memory.free,driver_version")
	// These two are asked separately: an older driver that does not know a
	// question refuses the whole list.
	arch, mig := smiColumn(s, "compute_cap"), smiColumn(s, "mig.mode.current")
	for _, r := range rows {
		if len(r) != 6 {
			continue
		}
		index, convErr := strconv.Atoi(r[0])
		if convErr != nil {
			continue
		}
		c := Card{Vendor: NVIDIA, Index: index, ROCm: -1, PCIAddress: shortPCI(r[1]), Name: withMaker("NVIDIA", r[2]), Driver: r[5]}
		c.Memory, c.Free = mib(r[3]), mib(r[4])
		if c.Memory == 0 && s.Arch == "arm64" {
			// DGX Spark: the chip has no memory of its own and reports none.
			c.Shared, c.Memory, c.Free = true, m.Memory.Usable(), m.Memory.Available
		}
		if v := arch[index]; versionLike.MatchString(v) {
			c.Arch = "cuda" + v
		}
		c.Partitioned = mig[index] == "Enabled"
		for _, d := range pci {
			if d.address == c.PCIAddress {
				c.PCIID = d.id()
			}
		}
		seen[c.PCIAddress] = true
		m.Cards = append(m.Cards, c)
	}
	for _, d := range pci {
		if pciVendors[d.vendor] != NVIDIA || seen[d.address] {
			continue
		}
		c := Card{Vendor: NVIDIA, Index: -1, ROCm: -1, PCIAddress: d.address, PCIID: d.id(), Name: withMaker("NVIDIA", pciName(s, d))}
		switch {
		case d.driver == "nouveau":
			c.Problem = "It is using the open nouveau driver. AI engines need NVIDIA's own driver."
		case d.driver == "vfio-pci":
			c.Problem = "It is set aside for a virtual machine (vfio-pci)."
		case err != nil && d.driver == "nvidia":
			c.Problem = "NVIDIA's driver is loaded but nvidia-smi does not answer. Restart the computer, then check that the driver and nvidia-smi are the same version."
		case d.driver == "nvidia":
			c.Problem = "NVIDIA's driver is loaded but does not list this card. It may have failed or lack power."
		default:
			c.Problem = "NVIDIA's driver is not installed or not loaded."
		}
		m.Cards = append(m.Cards, c)
	}
}

var versionLike = regexp.MustCompile(`^\d+\.\d+$`)

func smi(s Source, fields string) ([][]string, error) {
	out, err := s.Run("nvidia-smi", "--query-gpu="+fields, "--format=csv,noheader,nounits")
	if err != nil {
		return nil, err // a failed nvidia-smi prints its error where the table would be
	}
	var rows [][]string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		cells := strings.Split(line, ",")
		for i := range cells {
			cells[i] = strings.TrimSpace(cells[i])
		}
		rows = append(rows, cells)
	}
	return rows, nil
}

func smiColumn(s Source, field string) map[int]string {
	out := map[int]string{}
	rows, _ := smi(s, "index,"+field)
	for _, r := range rows {
		if len(r) == 2 {
			if i, err := strconv.Atoi(r[0]); err == nil {
				out[i] = r[1]
			}
		}
	}
	return out
}

func mib(v string) uint64 {
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return 0
	}
	return n << 20
}

// shortPCI turns nvidia-smi's "00000000:01:00.0" into the kernel's "0000:01:00.0".
func shortPCI(v string) string {
	v = strings.ToLower(v)
	domain, rest, ok := strings.Cut(v, ":")
	if ok && len(domain) == 8 && strings.HasPrefix(domain, "0000") {
		return domain[4:] + ":" + rest
	}
	return v
}

func withMaker(maker, name string) string {
	switch {
	case name == "":
		return maker + " card"
	case strings.HasPrefix(strings.ToUpper(name), strings.ToUpper(maker)):
		return name
	}
	return maker + " " + name
}

// --- AMD

// amdIntegrated are graphics built into a processor.
var amdIntegrated = map[string]bool{
	"gfx902": true, "gfx909": true, "gfx90c": true, "gfx1033": true, "gfx1035": true, "gfx1036": true, "gfx1037": true,
	"gfx1103": true, "gfx1150": true, "gfx1151": true, "gfx1152": true, "gfx1153": true,
}

func (m *Machine) scanAMD(s Source, pci []pciDevice) {
	archs, rocm := kfdArchs(s)
	index := 0
	for _, d := range pci {
		if pciVendors[d.vendor] != AMD {
			continue
		}
		dir := "/sys/bus/pci/devices/" + d.address
		c := Card{
			Vendor: AMD, Index: -1, ROCm: -1, PCIAddress: d.address, PCIID: d.id(), Arch: archs[d.address],
			Name: withMaker("AMD", pciName(s, d)), Driver: s.read("/sys/module/amdgpu/version"),
		}
		c.Integrated = amdIntegrated[c.Arch]
		c.Memory, c.Free, c.Shared = amdMemory(s, dir, c.Integrated, m.Memory.Available)
		switch {
		case d.driver == "vfio-pci":
			c.Problem = "It is set aside for a virtual machine (vfio-pci)."
		case d.driver != "amdgpu":
			c.Problem = "The amdgpu driver is not loaded for this card."
		case c.Arch == "":
			c.Problem = "The amdgpu driver does not offer this card for computing (it is missing from /sys/class/kfd)."
		default:
			c.Index, c.ROCm = index, rocm[d.address]
			index++
			if s.CanOpen != nil {
				if err := s.CanOpen(s.path("/dev/kfd")); err != nil {
					c.Problem = "This user may not use the card (/dev/kfd). Add the user to the render group, then log in again."
				}
			}
		}
		m.Cards = append(m.Cards, c)
	}
}

// amdMemory reads an AMD card's memory and what of it is free. Built-in
// graphics can also use the part of system memory the driver allows, unless
// memory was set aside for them; shared says so.
func amdMemory(s Source, dir string, integrated bool, available uint64) (memory, free uint64, shared bool) {
	total, _ := strconv.ParseUint(s.read(dir+"/mem_info_vram_total"), 10, 64)
	used, _ := strconv.ParseUint(s.read(dir+"/mem_info_vram_used"), 10, 64)
	memory, free = total, total-min(used, total)
	gtt, _ := strconv.ParseUint(s.read(dir+"/mem_info_gtt_total"), 10, 64)
	if integrated && !setAside(total, gtt) {
		gttUsed, _ := strconv.ParseUint(s.read(dir+"/mem_info_gtt_used"), 10, 64)
		memory += gtt
		free += min(gtt-min(gttUsed, gtt), available)
		shared = true
	}
	return memory, free, shared
}

// setAside says whether the BIOS set memory aside for built-in graphics, as
// is usual on a Ryzen AI Max that runs models: more than the driver may
// borrow from Linux, and at least 8 GiB. Linux does not see that memory at
// all, so it is the card's own and not shared with the system.
func setAside(vram, gtt uint64) bool { return vram >= 8<<30 && vram > gtt }

// kfdArchs reads each AMD card's architecture from the kernel, by PCI address,
// and its place among the kernel's computing cards, which is how ROCm counts them.
func kfdArchs(s Source) (map[string]string, map[string]int) {
	const base = "/sys/class/kfd/kfd/topology/nodes"
	out, place := map[string]string{}, map[string]int{}
	nodes := s.list(base)
	slices.SortFunc(nodes, func(a, b string) int {
		x, _ := strconv.Atoi(a)
		y, _ := strconv.Atoi(b)
		return cmp.Compare(x, y)
	})
	for _, node := range nodes {
		p := map[string]uint64{}
		for _, line := range strings.Split(s.read(base+"/"+node+"/properties"), "\n") {
			if f := strings.Fields(line); len(f) == 2 {
				if v, err := strconv.ParseUint(f[1], 10, 64); err == nil {
					p[f[0]] = v
				}
			}
		}
		v := p["gfx_target_version"]
		if v == 0 { // a processor
			continue
		}
		loc := p["location_id"]
		addr := fmt.Sprintf("%04x:%02x:%02x.%x", p["domain"], loc>>8&0xff, loc>>3&0x1f, loc&7)
		// 110000 is gfx1100 and 90010 is gfx90a: the last part is one hex digit.
		out[addr] = fmt.Sprintf("gfx%d%d%x", v/10000, v/100%100, v%100)
		place[addr] = len(place)
	}
	return out, place
}

// --- Intel

func (m *Machine) scanIntel(s Source, pci []pciDevice) {
	index := 0
	for _, d := range pci {
		if pciVendors[d.vendor] != Intel {
			continue
		}
		c := Card{Vendor: Intel, Index: -1, ROCm: -1, PCIAddress: d.address, PCIID: d.id(), Name: withMaker("Intel", pciName(s, d))}
		switch {
		case strings.HasPrefix(d.device, "56"):
			c.Arch = "alchemist"
		case strings.HasPrefix(d.device, "e2"):
			c.Arch = "battlemage"
		default:
			c.Integrated, c.Shared = true, true
		}
		if !c.Integrated {
			c.Memory = largestBAR(s.read("/sys/bus/pci/devices/" + d.address + "/resource"))
			c.Free = c.Memory
			if c.Memory == 0 {
				m.warn("The memory of " + c.Name + " could not be read. Turning on Resizable BAR in the BIOS usually fixes this.")
			}
		}
		switch d.driver {
		case "xe", "i915":
			c.Index = index
			index++
		case "vfio-pci":
			c.Problem = "It is set aside for a virtual machine (vfio-pci)."
		default:
			c.Problem = "Intel's graphics driver (xe or i915) is not loaded for this card."
		}
		m.Cards = append(m.Cards, c)
	}
}

// largestBAR is the size of the card's biggest memory window. With Resizable
// BAR on, that is the card's memory. A small window says nothing, so it gives 0.
func largestBAR(resource string) uint64 {
	var best uint64
	for _, line := range strings.Split(resource, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		start, err1 := strconv.ParseUint(hexID(f[0]), 16, 64)
		end, err2 := strconv.ParseUint(hexID(f[1]), 16, 64)
		if err1 == nil && err2 == nil && end > start {
			best = max(best, end-start+1)
		}
	}
	if best < 2<<30 {
		return 0
	}
	return best
}
