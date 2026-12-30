package main

import (
	"os"
	"strings"
	"testing"

	"dollhouse/engine/internal/saya"
)

func TestDesktopUsesPrivateWindow(t *testing.T) {
	cmd := windowCommand()
	if cmd.Path != "/usr/bin/python3" || !strings.Contains(windowSource, "Gtk.ApplicationWindow") || !strings.Contains(windowSource, "sys.stdin.read()") {
		t.Fatal("expected private GTK window with login over stdin")
	}
}

func TestLauncherEscapesTheAddress(t *testing.T) {
	h := saya.Home(t.TempDir())
	if _, err := h.WriteLauncher(`http://127.0.0.1:1/open?c=x"><script>`); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(h.Launcher())
	if strings.Contains(string(b), "<script>") || strings.Contains(string(b), `x">`) {
		t.Errorf("not escaped: %s", b)
	}
	h.RemoveLauncher("0f1e2d3c")
	if _, err := os.Stat(h.Launcher()); err != nil {
		t.Error("a launcher for another code was removed")
	}
	h.RemoveLauncher("c=x")
	if _, err := os.Stat(h.Launcher()); err == nil {
		t.Error("the launcher was not removed")
	}
}
