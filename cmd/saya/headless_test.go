package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Without a desktop, as over SSH, the address is printed and no window is started.
func TestShowWindowWithoutADesktopPrintsTheAddress(t *testing.T) {
	var out bytes.Buffer
	o := opener{
		window:  func(string) error { t.Fatal("a window was started without a desktop"); return nil },
		browser: func(string) error { t.Fatal("a browser was started without a desktop"); return nil },
		notify:  func(string, string) { t.Fatal("a notification was sent without a desktop") },
	}
	showWindow(&out, o, "http://127.0.0.1:8411/open?c=abc", "http://127.0.0.1:8411/open?c=abc&added=1")
	want := "Open this address in a browser within 30 seconds: http://127.0.0.1:8411/open?c=abc\nIt works once. Run saya again for a new one.\n"
	if out.String() != want {
		t.Fatalf("printed %q, want %q", out.String(), want)
	}
}

// With a desktop, a window that comes up is all; one that does not is
// replaced by the web browser, the address is printed and a notification
// says so, without the address, which other accounts could read.
func TestShowWindowFallsBackToTheBrowser(t *testing.T) {
	const at, link = "http://127.0.0.1:8411/open?c=abc", "http://127.0.0.1:8411/open?c=abc&added=1"
	var out bytes.Buffer
	var opened, browsed string
	var notes []string
	o := opener{desktop: true,
		window:  func(l string) error { opened = l; return nil },
		browser: func(l string) error { browsed = l; return nil },
		notify:  func(title, text string) { notes = append(notes, title+": "+text) },
	}
	showWindow(&out, o, at, link)
	if opened != link || browsed != "" || out.Len() != 0 || len(notes) != 0 {
		t.Fatalf("with a window: opened %q, browsed %q, printed %q, notes %q", opened, browsed, out.String(), notes)
	}
	o.window = func(string) error { return errors.New("the window ended at once (exit status 1)") }
	showWindow(&out, o, at, link)
	if browsed != link {
		t.Fatalf("the browser got %q, want %q", browsed, link)
	}
	for _, w := range []string{"Saya's window did not open: the window ended at once (exit status 1).", "opened in your web browser instead", "within 30 seconds: " + at} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("printed %q, which lacks %q", out.String(), w)
		}
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "web browser") || strings.Contains(notes[0], "c=abc") {
		t.Errorf("notifications %q", notes)
	}
	out.Reset()
	notes = nil
	o.browser = func(string) error { return errors.New("no program that opens files was found") }
	showWindow(&out, o, at, link)
	if !strings.Contains(out.String(), "within 30 seconds: "+at) || len(notes) != 1 || !strings.Contains(notes[0], "Run saya in a terminal") || strings.Contains(notes[0], "c=abc") {
		t.Errorf("without a browser: printed %q, notes %q", out.String(), notes)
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
