package main

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"dollhouse/engine/internal/saya"
)

// moveIn makes a double click on the downloaded file enough: it copies the
// program to the user's own programs, adds a menu entry and goes on from the
// copy, so the download can be deleted. When that is not possible, Saya simply
// runs from where it is.
func moveIn(home saya.Home, args []string) {
	if os.Getenv("SAYA_STAY") != "" {
		return
	}
	bin, changed, err := install()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Saya could not be added to the applications menu:", err)
		return
	}
	if changed { // an older Saya may still run
		quitRunning(home)
	}
	if self, err := os.Executable(); err == nil && self != bin {
		err = syscall.Exec(bin, append([]string{bin, "open"}, args...), append(os.Environ(), "SAYA_STAY=1"))
		fmt.Fprintln(os.Stderr, "Saya could not start from", bin+":", err)
	}
}

// install copies the program to the user's own programs and adds a menu entry.
// changed is true when it replaced another version.
func install() (bin string, changed bool, err error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return "", false, err
	}
	self, err := os.Executable()
	if err != nil {
		return "", false, err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		data = filepath.Join(h, ".local", "share")
	}
	bin = filepath.Join(h, ".local", "bin", "saya")
	if self != bin {
		b, err := os.ReadFile(self)
		if err != nil {
			return "", false, err
		}
		old, rerr := os.ReadFile(bin)
		if rerr != nil || !bytes.Equal(old, b) {
			changed = rerr == nil
			if err := replace(bin, b, 0o755); err != nil {
				return "", false, err
			}
		}
	}
	icon := filepath.Join(data, "icons", "hicolor", "scalable", "apps", "saya.svg")
	if err := replace(icon, saya.Icon(), 0o644); err != nil {
		return "", false, err
	}
	quoted := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`, "%", "%%").Replace(bin)
	text := "[Desktop Entry]\nType=Application\nName=Saya\nComment=Run AI models and share them with your modules\nExec=\"" + quoted + "\"\nIcon=" + icon + "\nCategories=Utility;\nKeywords=AI;chat;model;\nTerminal=false\n"
	return bin, changed, replace(filepath.Join(data, "applications", "saya.desktop"), []byte(text), 0o644)
}

// replace also works while the old file is a running program.
func replace(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".new", data, mode); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

// windowOfRunning asks the Saya that runs for an address that opens its
// window, and waits until it answers.
func windowOfRunning(home saya.Home, wait time.Duration) string {
	for end := time.Now().Add(wait); ; time.Sleep(200 * time.Millisecond) {
		if r, err := saya.FindRunning(home); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			at, err := r.WindowAddress(ctx)
			cancel()
			if err == nil {
				return at
			}
		}
		if time.Now().After(end) {
			return ""
		}
	}
}

// quitRunning stops an older Saya and waits until its models are unloaded.
func quitRunning(home saya.Home) {
	lock, err := os.OpenFile(home.Lock(), os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	defer lock.Close()
	free := func() bool { return syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil }
	if free() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if r, err := saya.FindRunning(home); err == nil {
		r.Quit(ctx)
	} else if b, _ := os.ReadFile(home.Lock()); strings.HasPrefix(string(b), "http://127.0.0.1:") {
		// Saya 0.4.0 and older have no control file and no window secret.
		r, _ := http.NewRequestWithContext(ctx, "POST", strings.TrimSpace(string(b))+"/api/quit", nil)
		r.Header.Set("X-Saya", "1")
		if a, err := http.DefaultClient.Do(r); err == nil {
			a.Body.Close()
		}
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end) && !free(); {
		time.Sleep(200 * time.Millisecond)
	}
}

// showProblem opens a page that says what went wrong.
func showProblem(home saya.Home, problem error) {
	page := "<!doctype html><meta charset=utf-8><title>Saya</title><style>body{font:18px/1.5 system-ui,sans-serif;max-width:36em;margin:4em auto;padding:0 1em;color-scheme:light dark}</style><h1>Saya could not start</h1><p>" +
		html.EscapeString(problem.Error()) + ".</p>"
	path := filepath.Join(string(home), "problem.html")
	if os.MkdirAll(string(home), 0o700) != nil || os.WriteFile(path, []byte(page), 0o600) != nil {
		return
	}
	start("xdg-open", (&url.URL{Scheme: "file", Path: path}).String())
	time.Sleep(time.Second) // xdg-open must have read its orders before this program ends
}
