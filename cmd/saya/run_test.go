package main

import (
	"io"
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
