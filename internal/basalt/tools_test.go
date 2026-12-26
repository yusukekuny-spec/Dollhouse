package basalt

import (
	"errors"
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
