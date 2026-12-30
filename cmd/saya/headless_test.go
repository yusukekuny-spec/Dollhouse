package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Without a browser, as over SSH, the address is printed instead of an error.
func TestShowWindowWithoutBrowserPrintsTheAddress(t *testing.T) {
	var out bytes.Buffer
	var asked string
	showWindow(&out, func(link string) error { asked = link; return errors.New("no display") }, "http://127.0.0.1:8411/w/abc", "http://127.0.0.1:8411/w/abc&added=1")
	if asked != "http://127.0.0.1:8411/w/abc&added=1" {
		t.Fatalf("opened %q", asked)
	}
	want := "Open this address in a browser within 30 seconds: http://127.0.0.1:8411/w/abc\nIt works once. Run saya again for a new one.\n"
	if out.String() != want {
		t.Fatalf("printed %q, want %q", out.String(), want)
	}
	out.Reset()
	showWindow(&out, func(string) error { return nil }, "a", "a")
	if out.Len() != 0 {
		t.Fatalf("printed %q although the window opened", out.String())
	}
	showWindow(&out, func(string) error { return errors.New("other") }, "a", "a")
	if !strings.Contains(out.String(), "within 30 seconds: a") {
		t.Fatalf("printed %q", out.String())
	}
}

func TestHasDesktop(t *testing.T) {
	cases := []struct {
		env  map[string]string
		want bool
	}{
		{map[string]string{}, false},
		{map[string]string{"DISPLAY": ":0"}, true},
		{map[string]string{"WAYLAND_DISPLAY": "wayland-0"}, true},
		{map[string]string{"DISPLAY": "", "WAYLAND_DISPLAY": ""}, false},
	}
	for _, c := range cases {
		if got := hasDesktop(func(k string) string { return c.env[k] }); got != c.want {
			t.Errorf("hasDesktop(%v) = %v, want %v", c.env, got, c.want)
		}
	}
}

// Without a screen, moveIn adds nothing to the menu or to ~/.local/bin.
func TestMoveInNeedsADesktop(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("SAYA_STAY", "")
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	moveIn("", nil)
	for _, p := range []string{filepath.Join(home, ".local", "bin", "saya"), filepath.Join(home, "data", "applications", "saya.desktop")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("%s was made without a desktop", p)
		}
	}
}
