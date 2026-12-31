package main

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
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
