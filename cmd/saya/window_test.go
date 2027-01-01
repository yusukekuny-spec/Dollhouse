package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
	if got := done(t, events); got != "handler saya\npresent\nload "+code {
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

// done waits until the window of realWindow has done all that the test asked
// for, and gives what it did.
func done(t *testing.T, events string) string {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(events + ".end"); err == nil {
			return read(t, events)
		}
		if time.Now().After(end) {
			t.Fatalf("the window did not finish; it did %q", read(t, events))
		}
	}
}

// controlled writes a control file for a Saya at a test server, which hands
// out fresh window codes to whoever has the secret.
func controlled(t *testing.T, home saya.Home, secret string) (asked func() []string) {
	t.Helper()
	var mu sync.Mutex
	var codes []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/control/window" || r.Header.Get("X-Saya-Control") != "fresh" {
			http.Error(w, "The control secret is missing or wrong.", http.StatusForbidden)
			return
		}
		mu.Lock()
		codes = append(codes, r.Header.Get("X-Saya-Control"))
		mu.Unlock()
		json.NewEncoder(w).Encode(map[string]string{"address": "http://" + r.Host + "/open?c=fresh"})
	}))
	t.Cleanup(srv.Close)
	writeControl(t, home, srv.URL, secret)
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return codes
	}
}

func writeControl(t *testing.T, home saya.Home, address, secret string) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"address": address, "secret": secret})
	path := filepath.Join(string(home), "saya.control")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The window ends when Saya takes its control file away, or when a new Saya
// writes another secret into it after the old one was killed (review lane 5,
// H4). While its own Saya runs, it stays.
func TestWindowEndsWithItsSaya(t *testing.T) {
	cases := []struct {
		name, rewrite string
		ends          bool
	}{
		{"its Saya runs", "", false},
		{"its Saya stopped", "-", true},
		{"another Saya started", `{"address":"http://127.0.0.1:2","secret":"fresh"}`, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := saya.Home(t.TempDir())
			writeControl(t, home, "http://127.0.0.1:1", "old")
			events := realWindow(t, "FAKE_GI_TICKS=1", "FAKE_GI_REWRITE="+c.rewrite, "FAKE_GI_CONTROL="+filepath.Join(string(home), "saya.control"))
			if err := open(home, code, "desktop"); err != nil {
				t.Fatal(err)
			}
			if got := strings.HasSuffix(done(t, events), "\nquit"); got != c.ends {
				t.Errorf("the window ended: %v, want %v; it did %q", got, c.ends, read(t, events))
			}
		})
	}
}

// When Saya is opened again and the open window belongs to a Saya that was
// killed, the window asks the new Saya for a fresh code through the control
// file and shows it, instead of the old page that cannot work.
func TestWindowShowsTheNewSaya(t *testing.T) {
	home := saya.Home(t.TempDir())
	asked := controlled(t, home, "fresh") // the new Saya
	fresh, _ := os.ReadFile(filepath.Join(string(home), "saya.control"))
	var c struct{ Address string }
	json.Unmarshal(fresh, &c)
	writeControl(t, home, "http://127.0.0.1:1", "old") // as it was when the window started
	events := realWindow(t, "FAKE_GI_ACTIVATIONS=2", "FAKE_GI_REWRITE="+string(fresh), "FAKE_GI_CONTROL="+filepath.Join(string(home), "saya.control"))
	if err := open(home, code, "desktop"); err != nil {
		t.Fatal(err)
	}
	want := "handler saya\npresent\nload " + code + "\nload " + c.Address + "/open?c=fresh\npresent"
	if got := done(t, events); got != want {
		t.Errorf("the window did %q, want %q", got, want)
	}
	if len(asked()) != 1 {
		t.Errorf("Saya was asked %d times for a code", len(asked()))
	}
}

// A page that Saya refused asks the window to open again with a fresh code.
// It does so once, and not again at once, so a page that keeps being refused
// shows that it lost Saya instead of reloading for ever. A second start of
// the same Saya only brings the window to the front.
func TestWindowOpensAgainWhenThePageLostSaya(t *testing.T) {
	home := saya.Home(t.TempDir())
	asked := controlled(t, home, "fresh")
	b, _ := os.ReadFile(filepath.Join(string(home), "saya.control"))
	var c struct{ Address string }
	json.Unmarshal(b, &c)
	events := realWindow(t, "FAKE_GI_LOST=2", "FAKE_GI_TICKS=2", "FAKE_GI_ACTIVATIONS=2")
	if err := open(home, c.Address+"/open?c=first", "desktop"); err != nil {
		t.Fatal(err)
	}
	want := "handler saya\npresent\nload " + c.Address + "/open?c=first\npresent\nload " + c.Address + "/open?c=fresh"
	if got := done(t, events); got != want {
		t.Errorf("the window did %q, want %q", got, want)
	}
	if len(asked()) != 1 {
		t.Errorf("Saya was asked %d times for a code", len(asked()))
	}
}
