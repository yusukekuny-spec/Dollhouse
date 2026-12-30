package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"testing"

	"dollhouse/engine/internal/saya"
)

// stdout runs f and gives what it printed.
func stdout(t *testing.T, f func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	was := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = was }()
	got := make(chan string)
	go func() { b, _ := io.ReadAll(r); got <- string(b) }()
	f()
	w.Close()
	return <-got
}

func TestOptionsBeforeTheCommand(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--port", "8499", "serve"}, `there is no command "serve" here; put the command first: saya serve --port 8499`},
		{[]string{"--network", "check", "--from", "x"}, `there is no command "check" here; put the command first: saya check --network --from x`},
		{[]string{"--port", "8499", "hello"}, `unexpected argument "hello"; try: saya help`},
		{[]string{"serve", "--port", "8499", "extra"}, `unexpected argument "extra"; try: saya help`},
		{[]string{"serve", "check"}, `unexpected argument "check"; try: saya help`},
	}
	for _, c := range cases {
		err := run(c.args)
		if err == nil || err.Error() != c.want {
			t.Errorf("run(%q) = %v, want %s", c.args, err, c.want)
		}
	}
}

func TestVersionCommand(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"--version"}, {"-version"}} {
		var err error
		out := stdout(t, func() { err = run(args) })
		if err != nil || out != "Saya "+saya.Version+"\n" {
			t.Errorf("run(%q) printed %q, %v", args, out, err)
		}
	}
	if !strings.Contains(help, "saya version") {
		t.Error("help does not list saya version")
	}
}

// When Saya's first port is taken, it says which port it uses instead.
func TestListenSaysWhenItTakesAnotherPort(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	first := busy.Addr().(*net.TCPAddr).Port
	if first+100 > 65535 {
		t.Skip("the free port is too near the end")
	}
	port := 0
	l, note, err := listen(&port, first)
	if err != nil {
		t.Skipf("no free port near %d: %v", first, err)
	}
	defer l.Close()
	want := fmt.Sprintf("Port %d is used by another program, so Saya uses %d. Point your modules at http://127.0.0.1:%d/v1.", first, port, port)
	if port == first || note != want {
		t.Fatalf("port %d, note %q; want another port and %q", port, note, want)
	}
	// On its own port, or one that was asked for, there is nothing to say.
	l.Close()
	again := port
	l, note, err = listen(&again, first)
	if err != nil {
		t.Skip(err)
	}
	l.Close()
	if note != "" {
		t.Fatalf("a port that was asked for gave the note %q", note)
	}
	if !strings.Contains(help, "next port (8412 by default)") {
		t.Fatal("help does not say that the network port follows the main one")
	}
}
