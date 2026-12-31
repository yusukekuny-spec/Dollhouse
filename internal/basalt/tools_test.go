package basalt

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/machine"
)

// Missing build tools are found before anything is downloaded, with the command that installs them.
func TestBuildToolsBeforeTheDownload(t *testing.T) {
	look := lookPath
	t.Cleanup(func() { lookPath = look })
	lookPath = func(string) (string, error) { return "", errors.New("not found") }
	dir := t.TempDir()
	r := Runtime{Dir: dir, Program: filepath.Join(dir, "no-program")}
	for id, want := range map[string]string{"cachyos": "sudo pacman -S --needed git base-devel", "ubuntu": "sudo apt install git build-essential", "fedora": "package manager"} {
		m := machine.Machine{OS: machine.OS{ID: id, Like: map[string]string{"cachyos": "arch"}[id], Arch: "amd64"}, CPU: machine.CPU{AVX2: true},
			Cards: []machine.Card{{Vendor: machine.AMD, Arch: "gfx1101", Memory: 16 << 30}}}
		err := r.Install(t.Context(), Caldera, m, 0, "", filepath.Join(dir, "log"), func(string, uint64) { t.Error("it started downloading") })
		if fault.Of(err) != fault.Tools || !strings.Contains(fault.PlainOf(err), want) || !strings.Contains(fault.PlainOf(err), "git and a C++ compiler") {
			t.Errorf("%s: %v / %s", id, err, fault.PlainOf(err))
		}
	}
}

// A check that cannot open the card points at the user's groups.
func TestCheckSaysWhenTheCardMayNotBeUsed(t *testing.T) {
	r := Runtime{Dir: t.TempDir()}
	p := filepath.Join(r.Folder(Caldera), "bin", "basalt-device")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("#!/bin/sh\necho 'hip error: hipErrorNoDevice' >&2\nexit 1\n"), 0o755)
	err := r.check(t.Context(), Caldera, 0)
	if fault.Of(err) != fault.Permission || !strings.Contains(fault.PlainOf(err), "render and video groups") {
		t.Errorf("%v (%s)", err, fault.Of(err))
	}
	os.WriteFile(p, []byte("#!/bin/sh\necho 'segmentation fault' >&2\nexit 139\n"), 0o755)
	if err := r.check(t.Context(), Caldera, 0); fault.Of(err) != fault.Engine {
		t.Errorf("%v (%s)", err, fault.Of(err))
	}
}

// Basalt waits for NVIDIA's libraries before anything is downloaded: their
// absence is a download still to come, not an engine that does not run here.
func TestBasaltWaitsForNVIDIALibraries(t *testing.T) {
	dir := t.TempDir()
	libs := filepath.Join(dir, "cuda13")
	r := Runtime{Dir: dir, Libraries: libs}
	m := machine.Machine{OS: machine.OS{Arch: "amd64", Glibc: "2.41"}, CPU: machine.CPU{AVX2: true},
		Cards: []machine.Card{{Vendor: machine.NVIDIA, Name: "NVIDIA GeForce RTX 5090", Memory: 32 << 30}}}
	err := r.Install(t.Context(), Basalt, m, 0, "", filepath.Join(dir, "log"), func(string, uint64) { t.Error("it started downloading") })
	if fault.Of(err) == fault.Engine || fault.Of(err) == "" || !strings.Contains(fault.PlainOf(err), "CUDA 13") {
		t.Errorf("without cuBLAS 13 Basalt's setup ends with %v (%s): %s", err, fault.Of(err), fault.PlainOf(err))
	}
	os.MkdirAll(libs, 0o755)
	os.WriteFile(filepath.Join(libs, "libcublas.so.13"), nil, 0o644)
	if err := r.libraries("amd64"); err != nil {
		t.Errorf("with cuBLAS 13 in place: %v", err)
	}
	if err := (Runtime{Dir: dir}).libraries("arm64"); err != nil {
		t.Errorf("on ARM the system's CUDA brings the libraries: %v", err)
	}
}

// What an install for an RX 6800 XT left: uv, gfx103X ROCm, a Caldera built for gfx1030.
func earlierCaldera(t *testing.T, r Runtime, rocmChips, chip string) {
	t.Helper()
	os.MkdirAll(r.uv(), 0o755)
	os.MkdirAll(filepath.Join(r.rocm(), "lib"), 0o755)
	if rocmChips != "" {
		os.WriteFile(r.rocmStamp(), []byte(rocmChips+"\n"), 0o644)
	}
	os.MkdirAll(filepath.Join(r.Folder(Caldera), "scripts"), 0o755)
	os.WriteFile(filepath.Join(r.Folder(Caldera), "scripts", "install.sh"), []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(r.marker(Caldera), []byte(chip), 0o644)
}

// Caldera and AMD's libraries are kept for the chip they were set up for.
// After a card change from an RX 6000 (gfx1030) to an RX 7000 (gfx1100),
// Caldera no longer counts as installed, and a new install gets the gfx110X
// libraries instead of taking the gfx103X ones that are there (L1-M1).
func TestCalderaIsKeptPerChip(t *testing.T) {
	look := lookPath
	t.Cleanup(func() { lookPath = look })
	lookPath = func(p string) (string, error) { return "/usr/bin/" + p, nil }
	dir := t.TempDir()
	r := Runtime{Dir: dir, Program: filepath.Join(dir, "no-program")}
	earlierCaldera(t, r, "gfx103", "gfx1030")
	rx7900 := machine.Machine{OS: machine.OS{Arch: "amd64"}, CPU: machine.CPU{AVX2: true},
		Cards: []machine.Card{{Vendor: machine.AMD, Arch: "gfx1100", Memory: 24 << 30, ROCm: 0, Index: 0}}}
	if !r.Installed(Caldera, "gfx1030") {
		t.Error("Caldera does not count as installed for the chip it was built for")
	}
	if r.Installed(Caldera, "gfx1100") {
		t.Error("Caldera built for gfx1030 counts as installed on a gfx1100 card")
	}
	var steps []string
	err := r.Install(t.Context(), Caldera, rx7900, 0, t.TempDir(), filepath.Join(dir, "log"), func(s string, _ uint64) { steps = append(steps, s) })
	if err == nil || !strings.Contains(err.Error(), "gfx110X") {
		t.Errorf("the gfx110X libraries were not fetched for a gfx1100 card (the gfx103X folder was taken as is); install ended with: %v (steps %v)", err, steps)
	}
}

// An install from before Saya noted the chip is taken to be for the card
// it runs on now, and noted, so that a later card change is seen.
func TestAnEarlierCalderaIsAdopted(t *testing.T) {
	dir := t.TempDir()
	r := Runtime{Dir: dir}
	earlierCaldera(t, r, "", "")
	if !r.Installed(Caldera, "gfx1100") {
		t.Fatal("a Caldera set up before chips were noted is not used")
	}
	r.Adopt(Caldera, "gfx1100")
	if b, _ := os.ReadFile(r.marker(Caldera)); strings.TrimSpace(string(b)) != "gfx1100" {
		t.Errorf("the chip was not noted: %q", b)
	}
	if f := r.rocmFamily(); f != "gfx110" {
		t.Errorf("AMD's libraries are noted for %q", f)
	}
	if r.Installed(Caldera, "gfx1030") {
		t.Error("after the chip was noted, another card still counts as installed")
	}
	r.Adopt(Caldera, "gfx1030") // a stamp that is there is never changed
	if r.Installed(Caldera, "gfx1030") {
		t.Error("Adopt overwrote the chip that was noted")
	}
}
