package main

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"dollhouse/engine/internal/saya"
)

type opened struct{ name, args string }

// fakeOpener has only the given commands and Flatpak programs.
func fakeOpener(t *testing.T, commands []string, flatpaks []string, got *[]opened) opener {
	home := t.TempDir()
	for _, id := range flatpaks {
		p := filepath.Join(home, ".local", "share", "flatpak", "exports", "bin", id)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755)
	}
	note := func(name string, args ...string) error {
		*got = append(*got, opened{name, strings.Join(args, " ")})
		return nil
	}
	return opener{
		look: func(c string) (string, error) {
			if slices.Contains(commands, c) {
				return "/usr/bin/" + c, nil
			}
			return "", errors.New("not found")
		},
		file:   isProgram,
		start:  note,
		run:    func(string, ...string) error { return errors.New("no browser") },
		home:   home,
		launch: saya.Home(filepath.Join(home, "saya")).WriteLauncher,
	}
}

// launcherOf is the file:// address the browser is given in the fake home.
func launcherOf(o opener) string {
	return (&url.URL{Scheme: "file", Path: filepath.Join(o.home, "saya", "window.html")}).String()
}

func TestOpenFindsMoreBrowsers(t *testing.T) {
	var got []opened
	o := fakeOpener(t, []string{"chromium-browser"}, nil, &got)
	if err := o.open("http://127.0.0.1:8411"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].name != "/usr/bin/chromium-browser" || got[0].args != "--app="+launcherOf(o)+" --class=saya" {
		t.Fatalf("opened %v", got)
	}
}

func TestOpenUsesAFlatpakBrowser(t *testing.T) {
	var got []opened
	if err := fakeOpener(t, nil, []string{"com.brave.Browser"}, &got).open("http://127.0.0.1:8411"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !strings.HasSuffix(got[0].name, "/com.brave.Browser") || !strings.HasPrefix(got[0].args, "--app=") {
		t.Fatalf("opened %v", got)
	}
}

// Without any browser, a double click has no terminal, so a message gives the address.
func TestOpenWithoutBrowserSaysWhereSayaIs(t *testing.T) {
	var got []opened
	o := fakeOpener(t, []string{"zenity"}, nil, &got)
	err := o.open("http://127.0.0.1:8411")
	if !errors.Is(err, errNoBrowser) {
		t.Fatalf("got %v, want errNoBrowser", err)
	}
	if len(got) != 1 || got[0].name != "/usr/bin/zenity" || !strings.Contains(got[0].args, launcherOf(o)) {
		t.Fatalf("opened %v", got)
	}
}

// Every account can read a program's command line, so the one-time code must
// never be on the browser's: it gets a file only the user can read instead.
func TestOpenKeepsTheCodeOffTheCommandLine(t *testing.T) {
	const code = "0123456789abcdef0123456789abcdef"
	address := "http://127.0.0.1:8411/open?c=" + code + "&added=1"
	for name, c := range map[string]struct{ commands, flatpaks []string }{
		"app window": {[]string{"google-chrome"}, nil},
		"flatpak":    {nil, []string{"com.google.Chrome"}},
		"tab":        {nil, nil},
		"message":    {[]string{"notify-send"}, nil},
	} {
		var got []opened
		o := fakeOpener(t, c.commands, c.flatpaks, &got)
		var ran []opened
		if name == "tab" {
			o.run = func(n string, args ...string) error {
				ran = append(ran, opened{n, strings.Join(args, " ")})
				return nil
			}
		}
		o.open(address)
		all := append(got, ran...)
		if len(all) == 0 {
			t.Fatalf("%s: nothing was started", name)
		}
		for _, g := range all {
			if strings.Contains(g.args, code) || strings.Contains(g.args, "127.0.0.1") {
				t.Errorf("%s: %s was given %q", name, g.name, g.args)
			}
			if !strings.Contains(g.args, launcherOf(o)) {
				t.Errorf("%s: %s was not given the launcher: %q", name, g.name, g.args)
			}
		}
		path := filepath.Join(o.home, "saya", "window.html")
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s: the launcher is %v", name, st.Mode().Perm())
		}
		b, _ := os.ReadFile(path)
		want := `url=http://127.0.0.1:8411/open?c=` + code + `&amp;added=1"`
		if !strings.Contains(string(b), want) || !strings.Contains(string(b), `href="http://127.0.0.1:8411/open?c=`+code) {
			t.Errorf("%s: the launcher does not lead to the window: %s", name, b)
		}
	}
}

// The launcher escapes the address, so it cannot break out of the page.
func TestLauncherEscapesTheAddress(t *testing.T) {
	h := saya.Home(t.TempDir())
	if _, err := h.WriteLauncher(`http://127.0.0.1:1/open?c=x"><script>`); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(h.Launcher())
	if strings.Contains(string(b), "<script>") || strings.Contains(string(b), `x">`) {
		t.Errorf("not escaped: %s", b)
	}
	h.RemoveLauncher("0f1e2d3c")
	if _, err := os.Stat(h.Launcher()); err != nil {
		t.Error("a launcher for another code was removed")
	}
	h.RemoveLauncher("c=x")
	if _, err := os.Stat(h.Launcher()); err == nil {
		t.Error("the launcher was not removed")
	}
}
