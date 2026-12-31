package saya

// The attacks from the security review, as tests: each one must be refused.

import (
	"bytes"
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// window opens Saya's window as the browser does and returns its cookie, as a
// "name=value" for a Cookie header.
// windowToken opens the window and returns its cookie and the token for the
// X-Saya header, which the window finds after #t= in the address it is sent to.
func windowToken(t *testing.T, e *Engine, base string) (cookie, token string) {
	t.Helper()
	c := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	a, err := c.Get(base + "/open?c=" + e.WindowCode())
	if err != nil {
		t.Fatal(err)
	}
	a.Body.Close()
	_, token, _ = strings.Cut(a.Header.Get("Location"), "#t=")
	for _, k := range a.Cookies() {
		if token == "" {
			t.Fatalf("no token in %q", a.Header.Get("Location"))
		}
		return k.Name + "=" + k.Value, token
	}
	t.Fatalf("no cookie: %d", a.StatusCode)
	return "", ""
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
	cookie, token := windowToken(t, e, s.URL)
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
		"a wrong cookie":              {"GET", "/api/state", "", []string{"Cookie", cookie + "x", "X-Saya", token}, 403},
		"cookie, but no header":       {"POST", "/api/rescan", "", []string{"Cookie", cookie}, 403},
		"cookie, but another site":    {"POST", "/api/rescan", "", []string{"Cookie", cookie, "X-Saya", token, "Origin", "https://example.com"}, 403},
		"cookie, but another name":    {"GET", "/api/state", "", []string{"Cookie", cookie, "X-Saya", token, "Host", "rebind.example"}, 403},
		"the window reads the state":  {"GET", "/api/state", "", []string{"Cookie", cookie, "X-Saya", token}, 200},
		"the window rescans":          {"POST", "/api/rescan", "", []string{"Cookie", cookie, "X-Saya", token}, 200},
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

// live.sh F2: a module that only holds a key makes itself a director through the controls.
func TestAModuleCannotChangeItsOwnRights(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	key, _ := e.NewKey("aria")
	self := `{"id":"aria","name":"Aria","priority":3,"directs":true,"command":"id"}`
	if got, body := ask(t, "POST", s.URL+"/api/modules", self, "X-Saya", "1", "Authorization", "Bearer "+key); got != 403 {
		t.Errorf("%d %s", got, body)
	}
	if m, _ := e.module("aria"); m.Directs || m.Priority != 2 || m.Command != "" {
		t.Errorf("it changed itself: %+v", m)
	}
}

// live.sh F3 and F4: hello may not point Saya at Saya itself, at other
// programs on this computer from the network, or at other computers.
func TestHelloCannotPointSayaElsewhere(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	local := httptest.NewServer(e.ForUser(func() {}))
	defer local.Close()
	network := httptest.NewServer(e.ForModules()) // as the network port; the caller here is 127.0.0.1
	defer network.Close()
	e.Address = local.URL
	_, port, _ := strings.Cut(strings.TrimPrefix(local.URL, "http://"), ":")
	key, _ := e.NewKey("aria")
	hello := func(server *httptest.Server, address string) int {
		got, _ := ask(t, "POST", server.URL+"/saya/v1/hello", `{"url":"`+address+`"}`, "Authorization", "Bearer "+key)
		return got
	}
	for _, c := range []struct {
		name    string
		server  *httptest.Server
		address string
		want    int
	}{
		{"network port, Saya's window", network, "http://127.0.0.1:" + port, 400},
		{"network port, Saya's network port", network, "https://127.0.0.1:" + nextPort(port), 400},
		{"local port, Saya's window", local, "http://localhost:" + port, 400},
		{"network port, another computer", network, "http://192.168.1.50:9911/", 400},
		{"local port, another computer", local, "http://192.168.1.50:9911/", 400},
		{"local port, the cloud's secrets", local, "http://169.254.169.254/latest/", 400},
		{"local port, a name", local, "http://rebind.example:9911/", 400},
		{"local port, everywhere", local, "http://0.0.0.0:9911/", 400},
		{"local port, its own program", local, "http://127.0.0.1:9911/fyia/", 200},
		{"network port, the caller's own address", network, "http://127.0.0.1:9912/", 200},
	} {
		if got := hello(c.server, c.address); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	var at string
	for _, m := range e.Snapshot().Modules {
		if m.ID == "aria" {
			at = m.Link.Address
		}
	}
	if at != "http://127.0.0.1:9912/" {
		t.Errorf("the window shows %q as where Aria answers", at)
	}

	// The address on the module's tab is the only one when the user set it.
	m, _ := e.module("aria")
	m.URL = "http://127.0.0.1:9913"
	e.SaveModule(m)
	if got := hello(local, "http://127.0.0.1:9914"); got != 400 {
		t.Errorf("hello changed the user's address: %d", got)
	}
	if got := hello(local, "http://127.0.0.1:9913/"); got != 200 {
		t.Errorf("hello with the user's own address: %d", got)
	}
}

func nextPort(p string) string {
	n, _ := strconv.Atoi(p)
	return strconv.Itoa(n + 1)
}

// Housekeeping asks every module at once, so modules that do not answer cannot hold it up.
func TestCheckingModulesDoesNotWaitForEachOne(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer slow.Close()
	for _, id := range []string{"aria", "mira", "misa", "sadi"} {
		if err := e.Hello(id, slow.URL); err != nil {
			t.Fatal(err)
		}
	}
	begin := time.Now()
	e.checkLinks()
	if took := time.Since(begin); took > 3*time.Second {
		t.Errorf("checking four silent modules took %v", took)
	}
}

// A module cannot take more memory than its tab allows, or hold several promises.
func TestLeaseBeyondTheCapIsRefused(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	key, _ := e.NewKey("aria")
	lend := func(body string) (int, string) {
		return ask(t, "POST", s.URL+"/saya/v1/lease", body, "Authorization", "Bearer "+key)
	}
	if got, body := lend(`{"vram_mib":4000}`); got != 409 || !strings.Contains(body, "tab") {
		t.Errorf("nothing set on its tab: %d %s", got, body)
	}
	m, _ := e.module("aria")
	m.VRAM = 6000
	e.SaveModule(m)
	if got, body := lend(`{"vram_mib":20000,"seconds":86400}`); got != 409 {
		t.Errorf("all the card's memory: %d %s", got, body)
	}
	if got, body := lend(`{"ram_mib":1000}`); got != 409 {
		t.Errorf("system memory the tab does not allow: %d %s", got, body)
	}
	if got, body := lend(`{"vram_mib":4000}`); got != 200 {
		t.Fatalf("within its limit: %d %s", got, body)
	}
	if got, body := lend(`{"vram_mib":1000}`); got != 409 {
		t.Errorf("a second promise: %d %s", got, body)
	}
	e.endLeasesOf("aria")

	// Saya's own memory for a connected module counts, and still works.
	if _, err := e.Lease(context.Background(), "aria", 6000, 0, 0); err != nil {
		t.Fatal(err)
	}
	if got, body := lend(`{"vram_mib":1000}`); got != 409 {
		t.Errorf("on top of Saya's own: %d %s", got, body)
	}
	if n := len(e.Snapshot().Leases); n != 1 {
		t.Errorf("%d promises", n)
	}
}

// live.sh F3: a director module on another computer reached the window's
// controls through the call relay. The network port has neither.
func TestNetworkPortHasNoControlsAndNoRelay(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	network := httptest.NewServer(e.ForModules())
	defer network.Close()
	key, _ := e.NewKey("manager")
	for _, path := range []string{"/api/state", "/api/metrics", "/open?c=" + e.WindowCode(), "/control/window",
		"/saya/v1/modules/manager/call/api/state", "/saya/v1/modules/fyia/connect"} {
		for _, method := range []string{"GET", "POST"} {
			if got, body := ask(t, method, network.URL+path, "", "Authorization", "Bearer "+key, "X-Saya", "1"); got != 404 {
				t.Errorf("%s %s: %d %s", method, path, got, body)
			}
		}
	}
}

// The window's opening address may carry only Saya's own notes on to the page.
func TestOpeningKeepsOnlyItsOwnNotes(t *testing.T) {
	for in, want := range map[string]string{
		"":                                 "",
		"added=1":                          "?added=1",
		"updated=" + Version:               "?updated=" + Version,
		"updated=9.9.9":                    "",
		"next=https://example.com&added=1": "?added=1",
	} {
		q, _ := url.ParseQuery(in)
		if got := news(q); got != want {
			t.Errorf("%q gives %q, want %q", in, got, want)
		}
	}
}

// The launcher holds a one-time code, so it goes once the code is spent.
func TestSpentCodeRemovesTheLauncher(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	e.Address = s.URL
	if _, err := e.Home.WriteLauncher(e.WindowAddress()); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(e.Home.Launcher()); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("launcher: %v %v", st, err)
	}
	b, _ := os.ReadFile(e.Home.Launcher())
	at := regexp.MustCompile(`href="([^"]+)"`).FindStringSubmatch(string(b))
	if at == nil {
		t.Fatalf("no address in %s", b)
	}
	c := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	a, err := c.Get(html.UnescapeString(at[1]))
	if err != nil {
		t.Fatal(err)
	}
	a.Body.Close()
	if a.StatusCode != http.StatusSeeOther {
		t.Fatalf("the launcher's address answered %d", a.StatusCode)
	}
	if _, err := os.Stat(e.Home.Launcher()); err == nil {
		t.Error("the launcher is still there")
	}
}

// Browsers send the cookie to every port of 127.0.0.1, so a program that the
// browser visits gets it too. The cookie alone, or with a made-up X-Saya
// header, controls nothing: the window's token must come with it.
func TestControlsNeedTheWindowsToken(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	cookie, token := windowToken(t, e, s.URL)
	if same(token, strings.TrimPrefix(cookie, cookieName(strings.TrimPrefix(s.URL, "http://"))+"=")) {
		t.Fatal("the token is the cookie")
	}
	for name, c := range map[string]struct {
		method, path string
		head         []string
		want         int
	}{
		"cookie, no token":          {"POST", "/api/rescan", []string{"Cookie", cookie}, 403},
		"cookie, any header":        {"POST", "/api/rescan", []string{"Cookie", cookie, "X-Saya", "1"}, 403},
		"cookie, wrong token":       {"POST", "/api/rescan", []string{"Cookie", cookie, "X-Saya", token + "0"}, 403},
		"read with the cookie only": {"GET", "/api/state", []string{"Cookie", cookie}, 403},
		"token, no cookie":          {"GET", "/api/state", []string{"X-Saya", token}, 403},
		"live, token in address":    {"GET", "/api/live?t=" + token + "x", []string{"Cookie", cookie}, 403},
		"state, token in address":   {"GET", "/api/state?t=" + token, []string{"Cookie", cookie}, 403},
		"cookie and token":          {"POST", "/api/rescan", []string{"Cookie", cookie, "X-Saya", token}, 200},
		"read with both":            {"GET", "/api/state", []string{"Cookie", cookie, "X-Saya", token}, 200},
	} {
		if got, body := ask(t, c.method, s.URL+c.path, "", c.head...); got != c.want {
			t.Errorf("%s: %d %s", name, got, body)
		}
	}
	// The live view follows with EventSource, which cannot set a header, so its token is in the address.
	ctx, cancel := context.WithCancel(context.Background())
	r, _ := http.NewRequestWithContext(ctx, "GET", s.URL+"/api/live?t="+token, nil)
	r.Header.Set("Cookie", cookie)
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	if a.StatusCode != 200 {
		t.Errorf("live with the token in its address: %d", a.StatusCode)
	}
	cancel()
	a.Body.Close()

	// A new code gives a new session and a new token, and the old ones stop working.
	cookie2, token2 := windowToken(t, e, s.URL)
	if token2 == token || cookie2 == cookie {
		t.Error("the session or token did not change")
	}
	if got, _ := ask(t, "POST", s.URL+"/api/rescan", "", "Cookie", cookie2, "X-Saya", token); got != 403 {
		t.Errorf("the old token still works: %d", got)
	}
	if got, _ := ask(t, "POST", s.URL+"/api/rescan", "", "Cookie", cookie2, "X-Saya", token2); got != 200 {
		t.Errorf("the new token does not work: %d", got)
	}
}

// The page may not send forms or change its base address, and JSON answers
// are never taken for another kind of file.
func TestPageAndJSONHeaders(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	page, err := http.Get(s.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	page.Body.Close()
	csp := page.Header.Get("Content-Security-Policy")
	for _, want := range []string{"form-action 'none'", "base-uri 'none'", "frame-ancestors 'none'"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the page's policy lacks %s: %s", want, csp)
		}
	}
	for _, path := range []string{"/saya/v1/status", "/v1/models"} {
		a, err := http.Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		a.Body.Close()
		if a.Header.Get("Content-Type") != "application/json" || a.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d %v", path, a.StatusCode, a.Header)
		}
	}
}
