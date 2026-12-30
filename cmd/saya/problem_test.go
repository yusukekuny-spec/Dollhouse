package main

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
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
