package strata

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"dollhouse/engine/internal/adapter"
)

// Strata's launcher ends when Saya is killed, instead of carrying on with a
// download or a load for a Saya that is gone (review lane 5, H4).
func TestStrataEndsWithSaya(t *testing.T) {
	if dir := os.Getenv("STRATA_TIED_DIR"); dir != "" {
		// The Saya that is killed: it starts Strata and waits for it.
		e := &Engine{Port: 1}
		e.Start(context.Background(), adapter.Paths{Engines: dir, Models: filepath.Join(dir, "models"), State: dir}, adapter.Config{Model: "m", Context: 1}, "", "", io.Discard)
		os.Exit(0)
	}
	dir := t.TempDir()
	program := (&Engine{}).program(adapter.Paths{Engines: dir})
	os.MkdirAll(filepath.Dir(program), 0o755)
	pidFile := filepath.Join(dir, "pid")
	if err := os.WriteFile(program, []byte("#!/bin/sh\necho $$ > "+pidFile+"\nexec sleep 300\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	saya := exec.Command(os.Args[0], "-test.run=^TestStrataEndsWithSaya$")
	saya.Env = append(os.Environ(), "STRATA_TIED_DIR="+dir)
	if err := saya.Start(); err != nil {
		t.Fatal(err)
	}
	var pid int
	for end := time.Now().Add(5 * time.Second); pid == 0; time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		if time.Now().After(end) {
			saya.Process.Kill()
			t.Fatal("Strata did not start")
		}
	}
	defer syscall.Kill(pid, syscall.SIGKILL)
	saya.Process.Kill()
	saya.Wait()
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		st, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil || strings.Contains(string(st), ") Z ") {
			return
		}
		if time.Now().After(end) {
			t.Fatal("Strata kept running after Saya was killed")
		}
	}
}
