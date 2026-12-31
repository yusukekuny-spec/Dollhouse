package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"dollhouse/engine/internal/saya"
)

// realWindow makes open run the real window.py with the stand-in for GTK and
// WebKit in testdata/gi. It gives the file where the stand-in writes what the
// window did. env is added to the window's environment.
func realWindow(t *testing.T, env ...string) (events string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not installed")
	}
	stub, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	events = filepath.Join(t.TempDir(), "events")
	was := windowCommand
	windowCommand = func() *exec.Cmd {
		cmd := exec.Command(python, "-c", windowSource)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Env = append(os.Environ(), append([]string{"PYTHONPATH=" + stub, "PYTHONDONTWRITEBYTECODE=1", "FAKE_GI_LOG=" + events}, env...)...)
		return cmd
	}
	t.Cleanup(func() {
		windowCommand = was
		if pid, err := strconv.Atoi(read(t, events+".pid")); err == nil {
			syscall.Kill(-pid, syscall.SIGKILL)
		}
	})
	return events
}

// The real window tells Saya once it is on the screen, with the address that
// came over stdin.
func TestWindowSaysWhenItIsUp(t *testing.T) {
	events := realWindow(t, "FAKE_GI_STAY=1")
	start := time.Now()
	if err := open(saya.Home(t.TempDir()), code, "desktop"); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("open waited %v for a window that was up", time.Since(start))
	}
	if got := read(t, events); got != "present\nload "+code {
		t.Errorf("the window did %q", got)
	}
}

// Without GTK 4 or WebKitGTK 6, and with an address that is not Saya's own,
// the window ends, and open says that it did not come up.
func TestWindowThatCannotStartIsAnError(t *testing.T) {
	realWindow(t, "FAKE_GI_MISSING=1", "PATH="+t.TempDir()) // no notify-send either
	if err := open(saya.Home(t.TempDir()), code, "desktop"); err == nil || !strings.Contains(err.Error(), "ended at once") {
		t.Errorf("without WebKitGTK 6, open gave %v", err)
	}
	events := realWindow(t)
	if err := open(saya.Home(t.TempDir()), "http://example.com/open?c=1", "desktop"); err == nil {
		t.Error("the window took an address of another computer")
	}
	if got := read(t, events); got != "" {
		t.Errorf("the window did %q", got)
	}
}
