package saya

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The window's controls (/api/*) need a secret that only the window has.
// Saya opens the window at /open?c=CODE. The code works once and only for a
// short while, because other accounts can read a browser's command line. It
// gives the window a cookie that holds the session secret, which scripts on
// the page cannot read and other web sites cannot send.
//
// Browsers send a cookie of 127.0.0.1 to every port of this computer, so a
// program of another account that the browser visits would get the cookie
// too. Each request must also carry the window's token in the X-Saya header.
// The window gets the token after # in the address it is sent to, which
// browsers never send anywhere, and keeps it for itself.
//
// A second start of saya, and later "saya stop-work", reach the running Saya
// through the control secret, kept in a file that only the user can read.

const codeLife = 30 * time.Second

type door struct {
	mu      sync.Mutex
	session string
	token   string // for the X-Saya header, made with each session
	control string
	codes   map[string]time.Time // one-time codes and when they stop working
}

func randomText() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system has no randomness, nothing here would be safe
	}
	return hex.EncodeToString(b)
}

func newDoor() *door {
	return &door{session: randomText(), token: randomText(), control: randomText(), codes: map[string]time.Time{}}
}

// WindowCode makes a code that opens the window once.
func (e *Engine) WindowCode() string {
	d := e.door
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now()
	for c, until := range d.codes {
		if now.After(until) {
			delete(d.codes, c)
		}
	}
	c := randomText()
	d.codes[c] = now.Add(codeLife)
	return c
}

// WindowAddress is where the window opens, with a fresh one-time code.
func (e *Engine) WindowAddress() string {
	return e.Address + "/open?c=" + e.WindowCode()
}

// useCode spends a code. It is true only once, and only while it is fresh.
func (d *door) useCode(c string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	until, ok := d.codes[c]
	delete(d.codes, c)
	return ok && time.Now().Before(until)
}

func same(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// cookieName holds the port, since browsers share cookies between the ports of one computer.
func cookieName(host string) string {
	_, port, err := net.SplitHostPort(host)
	if err != nil || port == "" {
		port = "80"
	}
	return "saya_" + port
}

func (d *door) hasSession(r *http.Request) bool {
	c, err := r.Cookie(cookieName(r.Host))
	if err != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return same(c.Value, d.session)
}

// hasToken is true when t is the token of the current session.
func (d *door) hasToken(t string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return same(t, d.token)
}

// newSession makes a fresh session secret and token each time a window code
// is spent, so that a code someone else caught first gives them a session
// that ends as soon as Saya is opened again. A window opened before then has
// to be opened again too.
func (d *door) newSession() (session, token string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.session, d.token = randomText(), randomText()
	return d.session, d.token
}

// onThisComputer refuses names other than this computer's own, which stops
// another web site from using a name of its own that leads here.
func onThisComputer(w http.ResponseWriter, r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" && host != "[::1]" {
		fail(w, http.StatusForbidden, "The controls only work on this computer.")
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
		fail(w, http.StatusForbidden, "Another web site may not control Saya.")
		return false
	}
	return true
}

// guard keeps other web sites and other programs from controlling Saya.
// Web sites can neither use this address's name nor set the header, and only
// the window has both the cookie and the token.
func (e *Engine) guard(f http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !onThisComputer(w, r) {
			return
		}
		t := r.Header.Get("X-Saya")
		if t == "" && r.Method == http.MethodGet && r.URL.Path == "/api/live" {
			t = r.URL.Query().Get("t") // the page follows this with EventSource, which cannot set a header
		}
		if t == "" {
			fail(w, http.StatusForbidden, "The X-Saya header is missing.")
			return
		}
		if !e.door.hasSession(r) || !e.door.hasToken(t) {
			fail(w, http.StatusForbidden, "This window is not allowed to control Saya. Open Saya again from the applications menu.")
			return
		}
		f(w, r)
	}
}

// openWindow spends a one-time code and gives the window its cookie.
func (e *Engine) openWindow(w http.ResponseWriter, r *http.Request) {
	if !onThisComputer(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	code := r.URL.Query().Get("c")
	if !e.door.useCode(code) {
		if e.door.hasSession(r) { // the window was opened before and is simply reloaded
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "<!doctype html><meta charset=utf-8><title>Saya</title><p>This address has been used already, or is too old. Open Saya again from the applications menu.</p>")
		return
	}
	e.Home.RemoveLauncher(code)
	session, token := e.door.newSession()
	http.SetCookie(w, &http.Cookie{Name: cookieName(r.Host), Value: session, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/"+news(r.URL.Query())+"#t="+token, http.StatusSeeOther)
}

const controlHeader = "X-Saya-Control"

// control is for another start of saya on this computer, which read the control file.
func (e *Engine) control(f http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !onThisComputer(w, r) {
			return
		}
		if !same(r.Header.Get(controlHeader), e.door.control) {
			fail(w, http.StatusForbidden, "The control secret is missing or wrong.")
			return
		}
		f(w, r)
	}
}

func (h Home) control() string { return filepath.Join(string(h), "saya.control") }

// Launcher is a page in Saya's own folder that leads the browser to the
// window. The browser is started with this file rather than the address,
// because every account on the computer can read a program's command line,
// and the address holds the one-time code. Only the user can read the file.
func (h Home) Launcher() string { return filepath.Join(string(h), "window.html") }

// WriteLauncher writes the launcher for this address and gives its file:// address.
func (h Home) WriteLauncher(address string) (string, error) {
	if err := os.MkdirAll(string(h), 0o700); err != nil {
		return "", err
	}
	a := html.EscapeString(address)
	page := "<!doctype html><meta charset=utf-8><meta name=referrer content=no-referrer>" +
		`<meta http-equiv="refresh" content="0;url=` + a + `"><title>Saya</title>` +
		`<p><a href="` + a + `">Open Saya</a></p>`
	f, err := os.CreateTemp(string(h), ".window-*") // only the user can read it
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(page)
	err = errors.Join(err, f.Chmod(0o600), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), h.Launcher())
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return (&url.URL{Scheme: "file", Path: h.Launcher()}).String(), nil
}

// RemoveLauncher takes the launcher away if it still leads to a page with
// this code, and leaves a newer one alone.
func (h Home) RemoveLauncher(code string) {
	if b, err := os.ReadFile(h.Launcher()); err == nil && code != "" && strings.Contains(string(b), code) {
		os.Remove(h.Launcher())
	}
}

type controlFile struct {
	Address string `json:"address"`
	Secret  string `json:"secret"`
}

// WriteControl writes the control file. Call it once Saya holds its lock and listens.
func (e *Engine) WriteControl() error {
	b, _ := json.Marshal(controlFile{e.Address, e.door.control})
	f, err := os.CreateTemp(string(e.Home), ".control-*") // only the user can read it
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	err = errors.Join(err, f.Chmod(0o600), f.Sync(), f.Close()) // on the disk before it takes the old one's place
	if err == nil {
		err = os.Rename(f.Name(), e.Home.control())
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// RemoveControl takes the control file away when Saya stops.
func (e *Engine) RemoveControl() {
	b, _ := os.ReadFile(e.Home.control())
	var c controlFile
	if json.Unmarshal(b, &c) == nil && same(c.Secret, e.door.control) {
		os.Remove(e.Home.control())
		os.Remove(e.Home.Launcher()) // its code works no more
	}
}

// Running is the Saya that runs on this computer with the same folder.
type Running struct {
	Address string
	Version string // once WindowAddress has asked; "" for a Saya before 0.10.1
	secret  string
}

// FindRunning reads the control file of the Saya that runs.
func FindRunning(home Home) (*Running, error) {
	b, err := os.ReadFile(home.control())
	if err != nil {
		return nil, err
	}
	var c controlFile
	if err := json.Unmarshal(b, &c); err != nil || c.Address == "" || c.Secret == "" {
		return nil, errors.New("the control file is damaged")
	}
	return &Running{Address: c.Address, secret: c.Secret}, nil
}

var controlClient = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}

func (r *Running) ask(ctx context.Context, what string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Address+"/control/"+what, bytes.NewReader(nil))
	if err != nil {
		return nil, err
	}
	req.Header.Set(controlHeader, r.secret)
	a, err := controlClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer a.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(a.Body, 1<<16))
	if a.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Saya answered %d: %s", a.StatusCode, strings.TrimSpace(string(b)))
	}
	return b, nil
}

// WindowAddress asks the running Saya for an address that opens its window once.
func (r *Running) WindowAddress(ctx context.Context) (string, error) {
	b, err := r.ask(ctx, "window")
	if err != nil {
		return "", err
	}
	var v struct{ Address, Version string }
	if json.Unmarshal(b, &v) != nil || !strings.HasPrefix(v.Address, r.Address+"/open?c=") {
		return "", errors.New("Saya gave no address for its window")
	}
	r.Version = v.Version
	return v.Address, nil
}

// Quit asks the running Saya to stop.
func (r *Running) Quit(ctx context.Context) error {
	_, err := r.ask(ctx, "quit")
	return err
}

// news keeps what the start of saya wants the window to say, such as that Saya
// was updated. Only these two notes pass, so the address cannot carry anything else.
func news(q url.Values) string {
	out := url.Values{}
	if q.Has("added") {
		out.Set("added", "1")
	}
	if v := q.Get("updated"); v == Version {
		out.Set("updated", v)
	}
	if len(out) == 0 {
		return ""
	}
	return "?" + out.Encode()
}
