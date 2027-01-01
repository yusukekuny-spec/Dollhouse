package llama

import (
	"bytes"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Stop can be called twice, also at the same time, as Close and an eviction
// may do, and each call returns once the server has ended.
func TestStopTwice(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := StartTied(cmd); err != nil {
		t.Fatal(err)
	}
	p := &Process{cmd: cmd, done: make(chan struct{})}
	go func() { cmd.Wait(); close(p.done) }()
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() { defer wg.Done(); p.Stop() }()
	}
	wg.Wait()
	select {
	case <-p.done:
	default:
		t.Fatal("Stop returned before the server ended")
	}
	p.Stop()
}

// Once a server has ended and been collected, its number may belong to
// another program, which Stop must leave alone (review lane 4, L6).
func TestStopLeavesAnEndedServersNumberAlone(t *testing.T) {
	other := exec.Command("sleep", "30")
	other.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { other.Process.Kill(); other.Wait() }()
	// A server that ended, whose number is now the other program's.
	reused, _ := os.FindProcess(other.Process.Pid)
	p := &Process{cmd: &exec.Cmd{Process: reused}, done: make(chan struct{})}
	close(p.done)
	p.Stop()
	time.Sleep(100 * time.Millisecond)
	if syscall.Kill(other.Process.Pid, 0) != nil {
		t.Fatal("Stop signalled a program that is not the server")
	}
	if st, _ := os.ReadFile("/proc/" + strconv.Itoa(other.Process.Pid) + "/stat"); len(st) == 0 || bytes.Contains(st, []byte(") Z ")) {
		t.Fatal("Stop ended a program that is not the server")
	}
}
