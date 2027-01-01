package machine

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Scan reads the computer. dataDir is where models would be stored.
// It always returns a report; what could not be read becomes a warning.
func Scan(s Source, dataDir string) Machine {
	m := Machine{Schema: Schema, Cards: []Card{}}
	m.OS = scanOS(s)
	m.CPU = scanCPU(s)
	m.Memory = scanMemory(s)
	m.Container = s.exists("/.dockerenv") || s.exists("/run/.containerenv")
	m.NUMANodes = countNUMA(s)
	m.Disk.Path = dataDir
	if free, err := s.Free(dataDir); err == nil {
		m.Disk.Free = free
	} else {
		m.warn("The free disk space at " + dataDir + " could not be read.")
	}
	if m.Memory.Total == 0 {
		m.warn("The amount of system memory could not be read.")
	}
	if m.OS.Glibc == "" {
		m.warn("No glibc was found. The engines' ready-made files need a Linux built on glibc, such as Ubuntu, Debian or Fedora.")
	}
	pci := scanPCI(s)
	m.scanNVIDIA(s, pci)
	m.scanAMD(s, pci)
	m.scanIntel(s, pci)
	return m
}

// Refresh reads again what changes from moment to moment: free system
// memory, free disk space and each card's free memory. The rest, which only
// changes with the computer, is kept from m, so that a look every few seconds
// need not ask nvidia-smi three times. ok is false when the cards' free
// memory could not be read; their last reading is kept then.
func Refresh(s Source, m Machine) (out Machine, ok bool) {
	out, ok = m, true
	out.Memory = scanMemory(s)
	if free, err := s.Free(m.Disk.Path); err == nil {
		out.Disk.Free = free
	}
	out.Cards = slices.Clone(m.Cards)
	var nvidia map[int]uint64
	for i, c := range out.Cards {
		switch {
		case c.Problem != "" || c.Index < 0:
		case c.Vendor == NVIDIA && c.Shared:
			out.Cards[i].Memory, out.Cards[i].Free = out.Memory.Usable(), out.Memory.Available
		case c.Vendor == NVIDIA:
			if nvidia == nil {
				rows, err := smi(s, "index,memory.free")
				if err != nil {
					ok = false
					continue
				}
				nvidia = map[int]uint64{}
				for _, r := range rows {
					if len(r) != 2 {
						continue
					}
					if n, err := strconv.Atoi(r[0]); err == nil {
						nvidia[n] = mib(r[1])
					}
				}
			}
			if free, seen := nvidia[c.Index]; seen {
				out.Cards[i].Free = free
			} else {
				ok = false
			}
		case c.Vendor == AMD:
			out.Cards[i].Memory, out.Cards[i].Free, out.Cards[i].Shared = amdMemory(s, "/sys/bus/pci/devices/"+c.PCIAddress, c.Integrated, out.Memory.Available)
		}
	}
	return out, ok
}

func (m *Machine) warn(text string) { m.Warnings = append(m.Warnings, text) }

func scanOS(s Source) OS {
	o := OS{Arch: s.Arch, Kernel: s.read("/proc/sys/kernel/osrelease")}
	text := s.read("/etc/os-release")
	if text == "" {
		text = s.read("/usr/lib/os-release")
	}
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		value = strings.Trim(value, `"'`)
		switch key {
		case "PRETTY_NAME":
			o.Name = value
		case "ID":
			o.ID = value
		case "ID_LIKE":
			o.Like = value
		}
	}
	if out, err := s.Run("getconf", "GNU_LIBC_VERSION"); err == nil {
		if v, ok := strings.CutPrefix(strings.TrimSpace(out), "glibc "); ok {
			o.Glibc = v
		}
	}
	return o
}

func scanCPU(s Source) CPU {
	var c CPU
	sockets, cores := map[string]bool{}, map[string]bool{}
	for _, block := range strings.Split(s.read("/proc/cpuinfo"), "\n\n") {
		f := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(line, ":"); ok {
				f[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		if _, ok := f["processor"]; !ok {
			continue
		}
		c.Threads++
		if c.Model == "" {
			c.Model = f["model name"]
		}
		if id, ok := f["physical id"]; ok {
			sockets[id] = true
			cores[id+"/"+f["core id"]] = true
		}
		for _, flag := range strings.Fields(f["flags"]) {
			switch flag {
			case "avx2":
				c.AVX2 = true
			case "avx512f":
				c.AVX512 = true
			}
		}
	}
	c.Sockets, c.Cores = len(sockets), len(cores)
	if c.Cores == 0 { // ARM does not list cores
		c.Sockets, c.Cores = 1, c.Threads
	}
	return c
}

func scanMemory(s Source) Memory {
	var m Memory
	for _, line := range strings.Split(s.read("/proc/meminfo"), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			m.Total = kb << 10
		case "MemAvailable:":
			m.Available = kb << 10
		}
	}
	for _, p := range [][2]string{
		{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory.current"},
		{"/sys/fs/cgroup/memory/memory.limit_in_bytes", "/sys/fs/cgroup/memory/memory.usage_in_bytes"},
	} {
		limit, err := strconv.ParseUint(s.read(p[0]), 10, 64)
		if err != nil || limit == 0 || limit >= m.Total { // "max", or v1's huge number for no limit
			continue
		}
		m.Limit = limit
		if used, err := strconv.ParseUint(s.read(p[1]), 10, 64); err == nil && used < limit {
			m.Available = min(m.Available, limit-used)
		}
		break
	}
	return m
}

var numaNode = regexp.MustCompile(`^node\d+$`)

func countNUMA(s Source) int {
	n := 0
	for _, name := range s.list("/sys/devices/system/node") {
		if numaNode.MatchString(name) {
			n++
		}
	}
	return max(n, 1)
}
