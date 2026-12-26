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
