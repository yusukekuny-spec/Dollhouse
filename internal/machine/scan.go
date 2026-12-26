package machine

import (
	"regexp"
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
