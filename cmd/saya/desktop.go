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
	bin, how, err := install()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Saya could not be added to the applications menu:", err)
		return
	}
	if how == updated { // an older Saya may still run
		quitRunning(home)
	}
	if self, err := os.Executable(); err == nil && self != bin {
		env := append(os.Environ(), "SAYA_STAY=1")
		if how == added || how == updated {
			env = append(env, "SAYA_NEWS="+string(how)) // the new window says what happened
		}
		err = syscall.Exec(bin, append([]string{bin, "open"}, args...), env)
		fmt.Fprintln(os.Stderr, "Saya could not start from", bin+":", err)
	}
}

// What install did with the program file.
type installed string

const (
	added   installed = "added"   // there was no Saya in the user's programs
	updated installed = "updated" // an older version was replaced
	kept    installed = "kept"    // the installed copy is the same or newer, so it stays
	inPlace installed = ""        // this is the installed copy
)

// stamp marks the program file with its version, so that a later download can
// tell whether it is newer than the installed copy without running it.
var stamp = []byte("\x00saya-version=" + saya.Version + ";\x00")

// versionIn finds the version stamp in a program file. A Saya from before the
// stamp gives "", which counts as older than any version.
func versionIn(program []byte) string {
	const mark = "saya-version="
	for i := 0; ; {
		j := bytes.Index(program[i:], []byte(mark))
		if j < 0 {
			return ""
		}
		start := i + j + len(mark)
		end := start
		for end < len(program) && (program[end] == '.' || program[end] >= '0' && program[end] <= '9') {
			end++
		}
		if i+j > 0 && program[i+j-1] == 0 && end > start && end+1 < len(program) && program[end] == ';' && program[end+1] == 0 {
			return string(program[start:end])
		}
		i = start
	}
}

// newer says whether version a comes after version b, comparing each number.
func newer(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(x), len(y)); i++ {
		var m, n int
		if i < len(x) {
			fmt.Sscan(x[i], &m)
		}
		if i < len(y) {
			fmt.Sscan(y[i], &n)
		}
		if m != n {
			return m > n
		}
	}
	return false
}

// install copies the program to the user's own programs and adds a menu entry.
// It replaces an installed copy only with a newer version, so that opening an
// old download never goes back to an older Saya.
func install() (bin string, how installed, err error) {
	h, err := os.UserHomeDir()
	if err != nil {
		return "", inPlace, err
	}
	self, err := os.Executable()
	if err != nil {
		return "", inPlace, err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		data = filepath.Join(h, ".local", "share")
	}
	bin = filepath.Join(h, ".local", "bin", "saya")
	if self != bin {
		b, err := os.ReadFile(self)
		if err != nil {
			return "", inPlace, err
		}
		old, rerr := os.ReadFile(bin)
		switch {
		case rerr != nil:
			how = added
		case !bytes.Equal(old, b) && newer(versionIn(stamp), versionIn(old)):
			how = updated
		default:
			// The same or a newer Saya is installed already: open that one, and
			// leave its menu entry and icon as they are.
			return bin, kept, nil
		}
		if err := replace(bin, b, 0o755); err != nil {
			return "", inPlace, err
		}
	}
	icon := filepath.Join(data, "icons", "hicolor", "scalable", "apps", "saya.svg")
	if err := replace(icon, saya.Icon(), 0o644); err != nil {
		return "", inPlace, err
	}
	quoted := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`, "%", "%%").Replace(bin)
	text := "[Desktop Entry]\nType=Application\nName=Saya\nComment=Run AI models and share them with your modules\nExec=\"" + quoted + "\"\nIcon=" + icon + "\nCategories=Utility;\nKeywords=AI;chat;model;\nTerminal=false\nStartupWMClass=saya\n"
	return bin, how, replace(filepath.Join(data, "applications", "saya.desktop"), []byte(text), 0o644)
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

// answering is the address of the Saya that runs, once it answers.
func answering(home saya.Home, wait time.Duration) string {
	for end := time.Now().Add(wait); ; time.Sleep(200 * time.Millisecond) {
		b, _ := os.ReadFile(home.Lock())
		if at := strings.TrimSpace(string(b)); at != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			r, _ := http.NewRequestWithContext(ctx, "GET", at+"/api/state", nil)
			a, err := http.DefaultClient.Do(r)
			cancel()
			if err == nil {
				a.Body.Close()
				if a.StatusCode == http.StatusOK {
					return at
				}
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
	at := answering(home, 0)
	if at == "" {
		return
	}
	r, _ := http.NewRequest("POST", at+"/api/quit", nil)
	r.Header.Set("X-Saya", "1")
	if a, err := http.DefaultClient.Do(r); err == nil {
		a.Body.Close()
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

// news is what the new window should say about the first start: that Saya is
// in the applications menu now, or that it was updated.
func news() string {
	how := installed(os.Getenv("SAYA_NEWS"))
	os.Unsetenv("SAYA_NEWS") // not for the programs Saya starts
	switch how {
	case added:
		return "/?added=1"
	case updated:
		return "/?updated=" + url.QueryEscape(saya.Version)
	}
	return ""
}
