package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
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

// startServe runs "saya serve" in a child process with its own folder, and
// returns once Saya runs. said waits until the child has ended and gives all
// that it printed.
func startServe(t *testing.T, test string) (cmd *exec.Cmd, home string, said func() string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	dir := t.TempDir()
	home = filepath.Join(dir, "saya")
	cmd = exec.Command(os.Args[0], "-test.run=^"+test+"$")
	cmd.Env = append(os.Environ(), "SAYA_SERVE_PORT="+strconv.Itoa(port), "SAYA_HOME="+home, "HOME="+dir, "DISPLAY=", "WAYLAND_DISPLAY=")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Start()
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill() })
	var out strings.Builder
	up, all := make(chan bool, 1), make(chan string, 1)
	go func() {
		lines := bufio.NewScanner(r)
		for lines.Scan() {
			out.WriteString(lines.Text() + "\n")
			if strings.HasPrefix(lines.Text(), "Saya is running at") {
				up <- true
			}
		}
		close(up)
		all <- out.String()
	}()
	said = sync.OnceValue(func() string { return <-all })
	select {
	case ok := <-up:
		if !ok {
			t.Fatalf("Saya did not start:\n%s", said())
		}
	case <-time.After(20 * time.Second):
		cmd.Process.Kill()
		t.Fatalf("Saya did not start in time:\n%s", said())
	}
	return cmd, home, said
}

// serveChild is the Saya in the child process of startServe.
func serveChild() {
	if port := os.Getenv("SAYA_SERVE_PORT"); port != "" {
		if err := run([]string{"serve", "--port", port}); err != nil {
			os.Stdout.WriteString("saya: " + err.Error() + "\n")
			os.Exit(1)
		}
		os.Exit(0)
	}
}

// Closing the terminal that runs Saya sends SIGHUP. Saya stops as cleanly as
// on Ctrl-C and takes its control file away, so no window waits for a Saya
// that is gone (review lane 5, H4).
func TestHangUpStopsSayaCleanly(t *testing.T) {
	serveChild()
	cmd, home, said := startServe(t, "TestHangUpStopsSayaCleanly")
	if _, err := os.Stat(filepath.Join(home, "saya.control")); err != nil {
		t.Fatal("Saya runs without a control file")
	}
	cmd.Process.Signal(syscall.SIGHUP)
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("Saya ended with %v:\n%s", err, said())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Saya did not stop after SIGHUP")
	}
	if !strings.Contains(said(), "Saya is stopping.") {
		t.Errorf("Saya did not say that it stops:\n%s", said())
	}
	if _, err := os.Stat(filepath.Join(home, "saya.control")); err == nil {
		t.Error("the control file was left behind")
	}
}

// windowSession opens a window session the way window.py does: a one-time
// code through the control file, then the cookie and the token.
func windowSession(t *testing.T, home string) (api func(method, path, body string) (*http.Response, error)) {
	t.Helper()
	r, err := saya.FindRunning(saya.Home(home))
	if err != nil {
		t.Fatal(err)
	}
	at, err := r.WindowAddress(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	a, err := client.Get(at)
	if err != nil {
		t.Fatal(err)
	}
	a.Body.Close()
	_, token, _ := strings.Cut(a.Header.Get("Location"), "#t=")
	cookies := a.Cookies()
	if token == "" || len(cookies) == 0 {
		t.Fatalf("no window session: %v", a.Header)
	}
	return func(method, path, body string) (*http.Response, error) {
		req, _ := http.NewRequest(method, r.Address+path, strings.NewReader(body))
		req.Header.Set("X-Saya", token)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		return client.Do(req)
	}
}

// While Saya stops its modules, which can take a while, the control file is
// still there and a new start of Saya hears that Saya stops, instead of
// "Saya does not answer" (review lane 4, L5). Then it ends cleanly.
func TestSayaStopsItsModulesBeforeItLetsGo(t *testing.T) {
	serveChild()
	cmd, home, said := startServe(t, "TestSayaStopsItsModulesBeforeItLetsGo")
	api := windowSession(t, home)
	// A module whose program takes its time to stop: it ignores SIGTERM.
	a, err := api("POST", "/api/modules", `{"name":"Slow","command":"trap '' TERM; while :; do sleep 1; done"}`)
	if err != nil || a.StatusCode != 200 {
		t.Fatalf("the module was not added: %v %v", a, err)
	}
	var m struct{ ID string }
	json.NewDecoder(a.Body).Decode(&m)
	a.Body.Close()
	go api("POST", "/api/modules/"+m.ID+"/connect", "")
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(home, "run", m.ID+".pgid")); err == nil {
			var pgid int
			fmt.Sscan(string(b), &pgid)
			t.Cleanup(func() { syscall.Kill(-pgid, syscall.SIGKILL) }) // it ignores what Saya sends when it dies
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the module's program did not start:\n%s", said())
		}
	}
	cmd.Process.Signal(syscall.SIGTERM)
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	time.Sleep(time.Second)
	r, err := saya.FindRunning(saya.Home(home))
	if err != nil {
		t.Fatalf("the control file went before the modules stopped: %v", err)
	}
	if _, err := r.WindowAddress(context.Background()); err == nil || !strings.Contains(err.Error(), "Saya is stopping.") {
		t.Errorf("a new start of Saya heard %v", err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("Saya ended with %v:\n%s", err, said())
		}
	case <-time.After(40 * time.Second):
		t.Fatal("Saya did not stop")
	}
	if _, err := os.Stat(filepath.Join(home, "saya.control")); err == nil {
		t.Error("the control file was left behind")
	}
	if _, err := os.Stat(filepath.Join(home, "run", m.ID+".pgid")); err == nil {
		t.Error("the module's record was left behind after a clean stop")
	}
}
