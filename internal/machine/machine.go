// Package machine describes the computer: cards, driver, processor, memory, disk.
//
// Scan only reads. Everything it reads goes through a Source, so tests can hand it
// a saved description of a computer instead of the real one.
package machine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// Schema is the version of the saved machine report.
const Schema = 1

const (
	NVIDIA = "nvidia"
	AMD    = "amd"
	Intel  = "intel"
)

// Machine is what the check found.
type Machine struct {
	Schema    int      `json:"schema"`
	OS        OS       `json:"os"`
	CPU       CPU      `json:"cpu"`
	Memory    Memory   `json:"memory"`
	Disk      Disk     `json:"disk"`
	Container bool     `json:"container"`
	NUMANodes int      `json:"numa_nodes"`
	Cards     []Card   `json:"cards"`
	Warnings  []string `json:"warnings,omitempty"`
}

type OS struct {
	Name   string `json:"name"`
	ID     string `json:"id"`
	Like   string `json:"like,omitempty"` // the systems it is built on, "arch" for CachyOS
	Kernel string `json:"kernel"`
	Arch   string `json:"arch"`  // Go's names: amd64, arm64
	Glibc  string `json:"glibc"` // "2.39"; empty when this Linux has no glibc or it could not be read
}

type CPU struct {
	Model   string `json:"model"`
	Sockets int    `json:"sockets"`
	Cores   int    `json:"cores"`
	Threads int    `json:"threads"`
	AVX2    bool   `json:"avx2"`
	AVX512  bool   `json:"avx512"`
}

// Memory is system memory in bytes. Limit is a container's limit, 0 when there is none.
type Memory struct {
	Total     uint64 `json:"total"`
	Available uint64 `json:"available"`
	Limit     uint64 `json:"limit,omitempty"`
}

// Usable is the memory a program here can really have.
func (m Memory) Usable() uint64 {
	if m.Limit > 0 && m.Limit < m.Total {
		return m.Limit
	}
	return m.Total
}

type Disk struct {
	Path string `json:"path"`
	Free uint64 `json:"free"`
}

// Card is one graphics card or accelerator.
type Card struct {
	Vendor string `json:"vendor"`
	Name   string `json:"name"`
	// Index is the number the maker's own tools give this card, -1 when unknown.
	Index int `json:"index"`
	// ROCm is the number ROCm gives an AMD card: its place among the kernel's
	// computing cards, built-in graphics included. -1 when unknown.
	ROCm       int    `json:"rocm"`
	PCIAddress string `json:"pci_address,omitempty"`
	PCIID      string `json:"pci_id,omitempty"` // "10de:2684"
	// Arch is "cuda8.9" for NVIDIA and "gfx1100" for AMD; empty when unknown.
	Arch   string `json:"arch,omitempty"`
	Memory uint64 `json:"memory"` // bytes, 0 when unknown
	Free   uint64 `json:"free"`
	// Shared: the card uses the computer's own memory instead of its own.
	Shared bool `json:"shared,omitempty"`
	// Integrated: graphics built into the processor.
	Integrated bool   `json:"integrated,omitempty"`
	Driver     string `json:"driver,omitempty"`
	// Partitioned: NVIDIA MIG is on, so the card is cut into slices.
	Partitioned bool `json:"partitioned,omitempty"`
	// Problem says in plain words why the card cannot be used now.
	Problem string `json:"problem,omitempty"`
}

// ID names the card in a way that survives a reboot.
func (c Card) ID() string {
	if c.PCIAddress != "" {
		return c.PCIAddress
	}
	return fmt.Sprintf("%s:%d", c.Vendor, c.Index)
}

// Fingerprint changes when something changes that makes old settings doubtful:
// a card, a driver, or the amount of memory. Free memory does not count, and
// memory counts to the nearest 2 GiB, because kernels report it a little
// differently. A card that uses the computer's own memory counts it the same
// way, since it is that same memory.
func (m Machine) Fingerprint() string {
	return m.fingerprint(fmt.Sprint(roundGiB(m.Memory.Usable())), true)
}

// OldFingerprints are the fingerprints that earlier versions gave this
// computer, so that what was kept under them can be found again.
func (m Machine) OldFingerprints() []string {
	old := []string{
		m.fingerprint(fmt.Sprint(m.Memory.Usable()>>30), false),       // whole GiB, before memory was rounded
		m.fingerprint(fmt.Sprint(roundGiB(m.Memory.Usable())), false), // shared cards to the MiB, before 0.10.1
	}
	if old[1] == m.Fingerprint() { // no card shares memory: only the first one was ever different
		return old[:1]
	}
	return old
}

// roundGiB is memory to the nearest 2 GiB, in GiB.
func roundGiB(b uint64) uint64 { return (b + 1<<30) >> 31 << 1 }

func (m Machine) fingerprint(memory string, roundShared bool) string {
	var parts []string
	for _, c := range m.Cards {
		card := fmt.Sprint(c.Memory >> 20)
		if c.Shared && roundShared {
			card = fmt.Sprint(roundGiB(c.Memory)) + "G"
		}
		parts = append(parts, strings.Join([]string{c.ID(), c.PCIID, c.Name, c.Arch, c.Driver, card}, "|"))
	}
	sort.Strings(parts)
	parts = append(parts, m.CPU.Model, memory, m.OS.Arch)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:8])
}

// GiB is bytes as GiB.
func GiB(b uint64) float64 { return float64(b) / (1 << 30) }
