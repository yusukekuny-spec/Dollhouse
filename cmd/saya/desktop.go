package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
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
	if self, _ := os.Executable(); os.Getenv("SAYA_STAY") != "" || !hasDesktop(os.Getenv) || packaged(self) {
		return
	}
	bin, how, err := install()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Saya could not be added to the applications menu:", err)
		return
	}
	if how == differs { // a build of the same version: run it, but leave the installed one alone
		fmt.Println("This Saya differs from the installed one at " + bin + " but is not newer, so this file runs and the installed one is kept.")
		return
	}
	if how == updated { // an older Saya may still run
		quitRunning(home)
		os.Setenv("SAYA_UPDATED", "1") // so the new one waits for the old one's lock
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

// packaged says whether the program at self came with a package or an
// AppImage, which keep it up to date and own its menu entry. A copy in the
// user's own programs would hide both.
func packaged(self string) bool {
	appdir := os.Getenv("APPDIR")
	return strings.HasPrefix(self, "/usr/") || (appdir != "" && strings.HasPrefix(self, filepath.Clean(appdir)+"/"))
}

// openHint says how to open the window of a Saya that runs without one.
func openHint(self string) string {
	switch {
	case os.Getenv("APPIMAGE") != "":
		return "To open the window, open " + filepath.Base(os.Getenv("APPIMAGE")) + " again."
	case packaged(self):
		return "To open the window, open Saya from your applications menu, or run saya."
	}
	if h, err := os.UserHomeDir(); err == nil && self == filepath.Join(h, ".local", "bin", "saya") {
		return "To open the window, open Saya from your applications menu, or run " + self + "."
	}
	return fmt.Sprintf("To open the window, run %q without arguments.", self)
}

// hasDesktop says whether there is a screen to show a menu on. Over SSH or
// on a server there is none, so Saya is not added to a menu nobody sees.
func hasDesktop(getenv func(string) string) bool {
	return getenv("DISPLAY") != "" || getenv("WAYLAND_DISPLAY") != ""
}

// What install did with the program file.
type installed string

const (
	added   installed = "added"   // there was no Saya in the user's programs
	updated installed = "updated" // an older version was replaced
	kept    installed = "kept"    // the installed copy is the same file or newer, so it stays and runs
	differs installed = "differs" // the installed copy has this version but other bytes, so it stays and this file runs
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
		for end < len(program) && versionByte(program[end]) {
			end++
		}
		if i+j > 0 && program[i+j-1] == 0 && end > start && end+1 < len(program) && program[end] == ';' && program[end+1] == 0 {
			return string(program[start:end])
		}
		i = start
	}
}

// versionByte says whether c may be part of a version, such as 0.10.1-rc.2.
func versionByte(c byte) bool {
	return c == '.' || c == '-' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z'
}

// newer says whether version a comes after version b, comparing each number.
// A release candidate, such as 0.10.1-rc.2, comes before its release 0.10.1.
func newer(a, b string) bool {
	a, ca, _ := strings.Cut(a, "-")
	b, cb, _ := strings.Cut(b, "-")
	if c := compareParts(a, b); c != 0 {
		return c > 0
	}
	switch {
	case ca == cb:
		return false
	case ca == "": // the release itself
		return true
	case cb == "":
		return false
	}
	return compareParts(ca, cb) > 0
}

// compareParts compares two versions part by part: numbers by their value,
// other words, such as "rc", by their letters.
func compareParts(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(x), len(y)); i++ {
		var p, q string
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		m, err1 := strconv.Atoi(cmp.Or(p, "0"))
		n, err2 := strconv.Atoi(cmp.Or(q, "0"))
		switch {
		case err1 == nil && err2 == nil:
			if m != n {
				return cmp.Compare(m, n)
			}
		case p != q:
			return strings.Compare(p, q)
		}
	}
	return 0
}

// install copies the program to the user's own programs and adds a menu entry.
// It replaces an installed copy only with a newer version, so that opening an
// old download never goes back to an older Saya. Another build of the same
// version is not installed either, but it runs from where it is.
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
		old, rerr := os.ReadFile(bin)
		if rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			return "", inPlace, rerr
		}
		if rerr == nil {
			same, err := matchesInstalled(self, old)
			if err != nil {
				return "", inPlace, err
			}
			if same {
				return bin, kept, nil
			}
		}
		switch {
		case rerr != nil:
			how = added
		case newer(versionIn(stamp), versionIn(old)):
			how = updated
		case !newer(versionIn(old), versionIn(stamp)):
			// Another build of the same version, such as one made from changed
			// sources: running the installed copy would hide the change.
			return bin, differs, nil
		default:
			// The same or a newer Saya is installed already: open that one, and
			// leave its menu entry and icon as they are.
			return bin, kept, nil
		}
		b, err := os.ReadFile(self)
		if err != nil {
			return "", inPlace, err
		}
		if err := replace(bin, b, 0o755); err != nil {
			return "", inPlace, err
		}
	}
	icon := filepath.Join(data, "icons", "hicolor", "scalable", "apps", "io.github.yusukekuny_spec.Saya.svg")
	if err := replace(icon, saya.Icon(), 0o644); err != nil {
		return "", inPlace, err
	}
	quoted := strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`, "%", "%%").Replace(bin)
	text := "[Desktop Entry]\nType=Application\nName=Saya\nComment=Run AI models and share them with your modules\nExec=\"" + quoted + "\"\nIcon=" + icon + "\nCategories=Utility;\nKeywords=AI;chat;model;\nTerminal=false\nStartupWMClass=io.github.yusukekuny_spec.Saya\n"
	return bin, how, replace(filepath.Join(data, "applications", "io.github.yusukekuny_spec.Saya.desktop"), []byte(text), 0o644)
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
// window, and its version, and waits until it answers.
func windowOfRunning(home saya.Home, wait time.Duration) (at, version string) {
	for end := time.Now().Add(wait); ; time.Sleep(200 * time.Millisecond) {
		if r, err := saya.FindRunning(home); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			at, err := r.WindowAddress(ctx)
			cancel()
			if err == nil {
				return at, r.Version
			}
		}
		if time.Now().After(end) {
			return "", ""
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

// showProblem opens a page that says what went wrong. After a double click
// there is no terminal that shows the error. Without a desktop the terminal
// is all, so the page is only written.
func showProblem(home saya.Home, problem error) {
	page := problemPage(problem, home.Logs())
	path := filepath.Join(string(home), "problem.html")
	if os.MkdirAll(string(home), 0o700) != nil || os.WriteFile(path, []byte(page), 0o600) != nil {
		return
	}
	if !hasDesktop(os.Getenv) {
		return
	}
	notify("Saya could not start", sentence(problem.Error())+" What to do next is in "+path)
	show(path)
}

// problemPage says in plain words why Saya did not start and what to do, and
// gives the raw text for whoever helps the user.
func problemPage(problem error, logs string) string {
	var what, next string
	var taken portTaken
	var none noFreePort
	switch {
	case errors.As(problem, &taken):
		what = fmt.Sprintf("Another program is using port %d, which Saya was told to use.", taken.port)
		next = "Close that program, or open Saya from your applications menu, which finds a free port by itself."
	case errors.As(problem, &none):
		what = fmt.Sprintf("Other programs are using every port that Saya can choose from (%d to %d).", firstPort, firstPort+90)
		next = "Close programs you do not need, or restart the computer, then open Saya again."
	case errors.Is(problem, errNoAnswer):
		what = "Saya is already running, but it does not answer."
		next = "Wait a minute, then open Saya again. If it still does not answer, stop the old Saya: open a terminal, run the command below, then open Saya again."
	case errors.Is(problem, fs.ErrPermission):
		what = "Saya was not allowed to write to its folder."
		next = "Check that your user owns the folder named below, then open Saya again."
	default:
		what = "Something went wrong while Saya was starting."
		next = "Open Saya again. If this keeps happening, copy the text below and send it to whoever helps you with Saya."
	}
	page := "<!doctype html><meta charset=utf-8><title>Saya could not start</title><style>body{font:18px/1.5 system-ui,sans-serif;max-width:36em;margin:4em auto;padding:0 1em;color-scheme:light dark}" +
		"code,pre{font:15px/1.45 ui-monospace,monospace;background:#8882;padding:2px 6px;border-radius:6px;user-select:all}pre{padding:10px 14px;white-space:pre-wrap;overflow-wrap:anywhere}h2{font-size:18px;margin-top:2em}</style>" +
		"<h1>Saya could not start</h1><p>" + html.EscapeString(what) + "</p><p>" + html.EscapeString(next) + "</p>"
	if errors.Is(problem, errNoAnswer) {
		page += "<pre>pkill -ix saya</pre>"
	}
	return page + "<h2>What happened, for support</h2><pre>" + html.EscapeString(sentence(problem.Error())) + "\nSaya " + saya.Version + "\nLogs: " + html.EscapeString(logs) + "</pre>"
}

// sentence starts a message with a capital letter and ends it with a full stop.
func sentence(s string) string {
	if r := []rune(s); len(r) > 0 {
		s = strings.ToUpper(string(r[0])) + string(r[1:])
	}
	return strings.TrimSuffix(s, ".") + "."
}

// news is what the new window should say about the first start: that Saya is
// in the applications menu now, or that it was updated.
func news() string {
	how := installed(os.Getenv("SAYA_NEWS"))
	os.Unsetenv("SAYA_NEWS") // not for the programs Saya starts
	switch how {
	case added:
		return "&added=1"
	case updated:
		return "&updated=" + url.QueryEscape(saya.Version)
	}
	return ""
}

// Compare the new executable one chunk at a time, including its bundled engine.
func matchesInstalled(path string, old []byte) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	for {
		n, err := f.Read(buf)
		if n > len(old) || !bytes.Equal(buf[:n], old[:n]) {
			return false, nil
		}
		old = old[n:]
		if err == io.EOF {
			return len(old) == 0, nil
		}
		if err != nil {
			return false, err
		}
	}
}
