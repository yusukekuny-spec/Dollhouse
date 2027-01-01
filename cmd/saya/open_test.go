package main

import (
	"bytes"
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

// fakeWindow makes open start a shell script in place of window.py. The
// script gets the same arguments and pipes; it writes what it was given into
// dir, and its process id into dir/pid.
func fakeWindow(t *testing.T, script string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	was := windowCommand
	windowCommand = func() *exec.Cmd {
		cmd := exec.Command("/bin/sh", "-c", `echo $$ > "$WIN/pid"; echo "$@" > "$WIN/args"; cat > "$WIN/address"; `+script, "window")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		cmd.Env = append(os.Environ(), "WIN="+dir)
		return cmd
	}
	t.Cleanup(func() {
		windowCommand = was
		if b, err := os.ReadFile(filepath.Join(dir, "pid")); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
				syscall.Kill(-pid, syscall.SIGKILL)
			}
		}
	})
	return dir
}

func read(t *testing.T, path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

const code = "http://127.0.0.1:8411/open?c=0f1e2d3c"

// open returns once the window says that it is on the screen. The address
// reaches it over stdin, never on the command line.
func TestOpenWaitsUntilTheWindowIsUp(t *testing.T) {
	dir := fakeWindow(t, `printf 1 >&"$SAYA_READY_FD"; sleep 30`)
	home := saya.Home(t.TempDir())
	start := time.Now()
	if err := open(home, code, "desktop"); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 3*time.Second {
		t.Errorf("open took %v for a window that came up at once", time.Since(start))
	}
	if got := read(t, filepath.Join(dir, "address")); got != code {
		t.Errorf("the window got %q over stdin, want %q", got, code)
	}
	args := read(t, filepath.Join(dir, "args"))
	if strings.Contains(args, "c=") || !strings.HasSuffix(args, filepath.Join(string(home), "saya.control")+" desktop") {
		t.Errorf("the window's arguments are %q", args)
	}
}

// A window that cannot start, as without WebKitGTK 6 or a display, is an error.
func TestOpenFailsWhenTheWindowEnds(t *testing.T) {
	fakeWindow(t, `exit 1`)
	err := open(saya.Home(t.TempDir()), code, "desktop")
	if err == nil || !strings.Contains(err.Error(), "ended at once") {
		t.Fatalf("open gave %v", err)
	}
}

// A second window hands over to the window that is open already and ends
// without a word. That one comes to the front, so this is no error.
func TestOpenAcceptsAWindowThatHandsOver(t *testing.T) {
	fakeWindow(t, `exit 0`)
	if err := open(saya.Home(t.TempDir()), code, "attached"); err != nil {
		t.Fatal(err)
	}
}

// A window that neither comes up nor ends is stopped, so that it cannot take
// the code later, after the browser was opened in its place.
func TestOpenStopsAWindowThatHangs(t *testing.T) {
	was := windowWait
	windowWait = 300 * time.Millisecond
	defer func() { windowWait = was }()
	dir := fakeWindow(t, `sleep 30`)
	err := open(saya.Home(t.TempDir()), code, "desktop")
	if err == nil || !strings.Contains(err.Error(), "did not come up") {
		t.Fatalf("open gave %v", err)
	}
	pid, _ := strconv.Atoi(read(t, filepath.Join(dir, "pid")))
	for end := time.Now().Add(2 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the window that hung still runs")
		}
	}
}

// When the window cannot start, the address opens in the browser through the
// private launcher page and is printed too (review lane 5, H1).
func TestBrokenWindowOpensTheBrowserAndPrintsTheAddress(t *testing.T) {
	fakeWindow(t, `exit 1`)
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	for _, name := range []string{"xdg-open", "notify-send"} {
		script := "#!/bin/sh\necho " + name + " \"$@\" >> " + calls + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("DISPLAY", ":0")
	home := saya.Home(t.TempDir())
	var out bytes.Buffer
	showWindow(&out, desktopOpener(home, "desktop"), code, code)
	if !strings.Contains(out.String(), "Open this address in a browser within 30 seconds: "+code) {
		t.Errorf("printed %q", out.String())
	}
	called := read(t, calls)
	if !strings.Contains(called, "xdg-open file://"+home.Launcher()) || !strings.Contains(called, "notify-send") || strings.Contains(called, "c=") {
		t.Errorf("programs started: %q", called)
	}
	if st, err := os.Stat(home.Launcher()); err != nil || st.Mode().Perm() != 0o600 || !strings.Contains(read(t, home.Launcher()), "c=0f1e2d3c") {
		t.Errorf("the launcher page is missing or open to others: %v", err)
	}
	// Without a browser either, the printed address is what is left.
	os.Remove(filepath.Join(bin, "xdg-open"))
	out.Reset()
	showWindow(&out, desktopOpener(home, "desktop"), code, code)
	if !strings.Contains(out.String(), "within 30 seconds: "+code) {
		t.Errorf("printed %q", out.String())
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
