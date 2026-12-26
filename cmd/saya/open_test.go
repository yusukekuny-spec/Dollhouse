package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
		file:  isProgram,
		start: note,
		run:   func(string, ...string) error { return errors.New("no browser") },
		home:  home,
	}
}

func TestOpenFindsMoreBrowsers(t *testing.T) {
	var got []opened
	if err := fakeOpener(t, []string{"chromium-browser"}, nil, &got).open("http://127.0.0.1:8411"); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].name != "/usr/bin/chromium-browser" || got[0].args != "--app=http://127.0.0.1:8411 --class=saya" {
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
	err := fakeOpener(t, []string{"zenity"}, nil, &got).open("http://127.0.0.1:8411")
	if !errors.Is(err, errNoBrowser) {
		t.Fatalf("got %v, want errNoBrowser", err)
	}
	if len(got) != 1 || got[0].name != "/usr/bin/zenity" || !strings.Contains(got[0].args, "http://127.0.0.1:8411") {
		t.Fatalf("opened %v", got)
	}
}
