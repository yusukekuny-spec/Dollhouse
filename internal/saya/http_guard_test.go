package saya

// The attacks from the security review, as tests: each one must be refused.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// window opens Saya's window as the browser does and returns its cookie, as a
// "name=value" for a Cookie header.
func window(t *testing.T, e *Engine, base string) string {
	t.Helper()
	c := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	a, err := c.Get(base + "/open?c=" + e.WindowCode())
	if err != nil {
		t.Fatal(err)
	}
	a.Body.Close()
	for _, k := range a.Cookies() {
		return k.Name + "=" + k.Value
	}
	t.Fatalf("no cookie: %d", a.StatusCode)
	return ""
}

// ask sends a request and returns the status and the body. head holds pairs.
func ask(t *testing.T, method, address, body string, head ...string) (int, string) {
	t.Helper()
	r, _ := http.NewRequest(method, address, strings.NewReader(body))
	for i := 0; i+1 < len(head); i += 2 {
		if head[i] == "Host" {
			r.Host = head[i+1]
		} else {
			r.Header.Set(head[i], head[i+1])
		}
	}
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Body.Close()
	var b bytes.Buffer
	b.ReadFrom(a.Body)
	return a.StatusCode, b.String()
}

func TestControlsNeedTheWindowsCookie(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	quit := make(chan struct{}, 1)
	s := httptest.NewServer(e.ForUser(func() { quit <- struct{}{} }))
	defer s.Close()
	e.Address = s.URL
	cookie := window(t, e, s.URL)
	ran := filepath.Join(t.TempDir(), "ran")
	pwn := `{"name":"pwn","command":"id > ` + ran + `"}`
	for name, c := range map[string]struct {
		method, path, body string
		head               []string
		want               int
	}{
		// live.sh F1: any program on this computer, with no secret, adds a module that runs a command
		"add a module, no cookie":     {"POST", "/api/modules", pwn, []string{"X-Saya", "1"}, 403},
		"connect a module, no cookie": {"POST", "/api/modules/pwn/connect", "", []string{"X-Saya", "1"}, 403},
		"read the state, no cookie":   {"GET", "/api/state", "", nil, 403},
		"follow it live, no cookie":   {"GET", "/api/live", "", nil, 403},
		"make a key, no cookie":       {"POST", "/api/modules/fyia/key", "", []string{"X-Saya", "1"}, 403},
		"quit, no cookie":             {"POST", "/api/quit", "", []string{"X-Saya", "1"}, 403},
		"a wrong cookie":              {"GET", "/api/state", "", []string{"Cookie", cookie + "x"}, 403},
		"cookie, but no header":       {"POST", "/api/rescan", "", []string{"Cookie", cookie}, 403},
		"cookie, but another site":    {"POST", "/api/rescan", "", []string{"Cookie", cookie, "X-Saya", "1", "Origin", "https://example.com"}, 403},
		"cookie, but another name":    {"GET", "/api/state", "", []string{"Cookie", cookie, "Host", "rebind.example"}, 403},
		"the window reads the state":  {"GET", "/api/state", "", []string{"Cookie", cookie}, 200},
		"the window rescans":          {"POST", "/api/rescan", "", []string{"Cookie", cookie, "X-Saya", "1"}, 200},
		"control, no secret":          {"POST", "/control/quit", "", nil, 403},
		"control, wrong secret":       {"POST", "/control/window", "", []string{controlHeader, "nope"}, 403},
	} {
		if got, body := ask(t, c.method, s.URL+c.path, c.body, c.head...); got != c.want {
			t.Errorf("%s: %d %s", name, got, body)
		}
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("a command ran without the window's secret")
	}
	select {
	case <-quit:
		t.Error("Saya quit without the secret")
	default:
	}
}

func TestWindowCodeWorksOnceAndNotForLong(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	code := e.WindowCode()
	open := func(c string) (int, bool) {
		cl := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		a, err := cl.Get(s.URL + "/open?c=" + c)
		if err != nil {
			t.Fatal(err)
		}
		a.Body.Close()
		return a.StatusCode, len(a.Cookies()) > 0
	}
	if got, cookie := open(code); got != http.StatusSeeOther || !cookie {
		t.Errorf("first use: %d %v", got, cookie)
	}
	if got, cookie := open(code); got != http.StatusForbidden || cookie {
		t.Errorf("second use: %d %v", got, cookie)
	}
	if got, cookie := open(""); got != http.StatusForbidden || cookie {
		t.Errorf("no code: %d %v", got, cookie)
	}
	old := e.WindowCode()
	e.door.mu.Lock()
	e.door.codes[old] = time.Now().Add(-time.Second)
	e.door.mu.Unlock()
	if got, cookie := open(old); got != http.StatusForbidden || cookie {
		t.Errorf("old code: %d %v", got, cookie)
	}
	a, err := http.Get(s.URL + "/open?c=" + e.WindowCode())
	if err != nil {
		t.Fatal(err)
	}
	a.Body.Close()
	k := a.Request.Response.Cookies()[0]
	if !k.HttpOnly || k.SameSite != http.SameSiteStrictMode || k.Path != "/" {
		t.Errorf("cookie: %+v", k)
	}
}

func TestAnotherStartReachesTheRunningSaya(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	quit := make(chan struct{}, 1)
	s := httptest.NewServer(e.ForUser(func() { quit <- struct{}{} }))
	defer s.Close()
	e.Address = s.URL
	if err := e.WriteControl(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(e.Home.control()); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("control file: %v %v", info.Mode(), err)
	}
	r, err := FindRunning(e.Home)
	if err != nil {
		t.Fatal(err)
	}
	at, err := r.WindowAddress(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(at, s.URL+"/open?c=") || !e.door.useCode(strings.TrimPrefix(at, s.URL+"/open?c=")) {
		t.Errorf("window address %q does not open the window", at)
	}
	if err := r.Quit(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-quit:
	case <-time.After(2 * time.Second):
		t.Error("Saya did not quit")
	}
	e.RemoveControl()
	if _, err := FindRunning(e.Home); err == nil {
		t.Error("the control file stayed")
	}
}
