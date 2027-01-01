package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"dollhouse/engine/internal/saya"
)

// The page after a failed double click says what happened and what to do, in
// sentences, and keeps the raw text and the logs folder for support.
func TestProblemPageSaysWhatToDo(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	_, _, taken := listen(&port, firstPort)
	cases := []struct {
		name string
		err  error
		want []string
	}{
		{"port taken", taken, []string{fmt.Sprintf("Another program is using port %d", port), "open Saya from your applications menu, which finds a free port by itself."}},
		{"no free port", noFreePort{errors.New("bind: address already in use")}, []string{"every port that Saya can choose from (8411 to 8501)", "No free port was found: bind"}},
		{"not answering", errNoAnswer, []string{"Saya is already running, but it does not answer.", "pkill -ix saya"}},
		{"anything else", errors.New("the disk is <full>"), []string{"Something went wrong", "The disk is &lt;full&gt;."}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			page := problemPage(c.err, "/home/me/.local/share/saya/logs")
			for _, w := range append(c.want, "What happened, for support", "Logs: /home/me/.local/share/saya/logs") {
				if !strings.Contains(page, w) {
					t.Errorf("the page lacks %q:\n%s", w, page)
				}
			}
			if strings.Contains(page, "--port") && c.name != "port taken" {
				t.Errorf("the page tells a double-click user to use --port")
			}
		})
	}
}

// After a failed double click the page is opened, and the notification says
// where it is (review lane 5, H2). Without a desktop it is only written.
func TestProblemPageIsShown(t *testing.T) {
	bin := t.TempDir()
	calls := filepath.Join(bin, "calls")
	for _, name := range []string{"notify-send", "xdg-open"} {
		script := "#!/bin/sh\necho " + name + " \"$@\" >> " + calls + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("DISPLAY", ":0")
	home := saya.Home(t.TempDir())
	page := filepath.Join(string(home), "problem.html")
	showProblem(home, errors.New("the disk is full"))
	if _, err := os.Stat(page); err != nil {
		t.Fatal("no problem page was written")
	}
	want := "notify-send Saya could not start The disk is full. What to do next is in " + page + "\nxdg-open " + page
	if got := read(t, calls); got != want {
		t.Errorf("programs started: %q, want %q", got, want)
	}
	os.Remove(calls)
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	showProblem(home, errors.New("the disk is full"))
	if got := read(t, calls); got != "" {
		t.Errorf("without a desktop, programs started: %q", got)
	}
}
