package saya

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func waitFor(d time.Duration, ok func() bool) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return ok()
}

// A module that Saya starts may say hello without an address of its own.
func TestHelloWithoutAddressConnects(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	e.Address = s.URL
	m, _ := e.module("aria")
	m.Command = `curl -s -X POST -H "Authorization: Bearer $SAYA_KEY" -d '{}' "$SAYA_URL/saya/v1/hello" && sleep 60`
	e.SaveModule(m)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := e.Connect(ctx, "aria"); err != nil {
		t.Errorf("the module said hello, but Connect says: %v", err)
	}
	e.Disconnect("aria")
}

// Disconnect while Connect still waits for memory calls the connection off.
func TestDisconnectWhileConnectingSticks(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	e.Address = s.URL
	give(t, e, qwenGGUF)
	r, err := e.hold(e.ctx, ggufID) // a reply is being written, so the lease waits
	if err != nil {
		t.Fatal(err)
	}
	m, _ := e.module("aria")
	m.Command, m.VRAM = `curl -s -X POST -H "Authorization: Bearer $SAYA_KEY" -d '{"url":"http://127.0.0.1:9"}' "$SAYA_URL/saya/v1/hello" && sleep 60`, 20000
	e.SaveModule(m)
	connected := make(chan error, 1)
	go func() { connected <- e.Connect(context.Background(), "aria") }()
	waitFor(3*time.Second, func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.links["aria"] != nil && e.links["aria"].State == "connecting"
	})
	time.Sleep(200 * time.Millisecond)
	e.Disconnect("aria") // the user changes their mind
	e.release(r)         // the reply ends
	<-connected
	time.Sleep(300 * time.Millisecond)
	e.mu.Lock()
	state, leases, running := e.links["aria"].State, len(e.leases), e.links["aria"].stop != nil
	e.mu.Unlock()
	if state != "" || leases != 0 || running {
		t.Errorf("after Disconnect: state %q, %d memory promise(s) held, program running: %v", state, leases, running)
	}
}

// A module that is not heard from any more gives back the memory it asked for.
func TestSilentModuleGivesBackItsMemory(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.Hello("aria", "")
	if _, err := e.Lease(context.Background(), "aria", 8000, 0, 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.links["aria"].Seen = time.Now().Add(-3 * time.Minute)
	e.mu.Unlock()
	e.checkLinks()
	e.mu.Lock()
	state, leases := e.links["aria"].State, len(e.leases)
	e.mu.Unlock()
	if state != "" || leases != 0 {
		t.Errorf("Aria counts as %q, and %d promise(s) of memory are kept", state, leases)
	}
}

// Memory is lent for 15 minutes at most and renewed after that, and the
// memory Saya holds for a connected module cannot be given an end.
func TestLeasesAreShortAndSayasOwnHaveNoEnd(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	m, _ := e.module("aria")
	m.VRAM = 8000
	e.SaveModule(m)
	key, _ := e.NewKey("aria")
	got, body := ask(t, "POST", s.URL+"/saya/v1/lease", `{"vram_mib":4000,"seconds":86400}`, "Authorization", "Bearer "+key)
	var l lease
	if json.Unmarshal([]byte(body), &l); got != 200 || time.Until(l.Until) > 15*time.Minute {
		t.Fatalf("%d %s", got, body)
	}
	if got, body := ask(t, "POST", s.URL+"/saya/v1/lease/"+l.ID+"/renew", `{"seconds":86400}`, "Authorization", "Bearer "+key); got != 200 {
		t.Errorf("renew: %d %s", got, body)
	}
	e.mu.Lock()
	until := e.leases[0].Until
	e.mu.Unlock()
	if time.Until(until) > 15*time.Minute {
		t.Errorf("renewed until %v", until)
	}
	e.EndLease(l.ID, "")
	owned, err := e.Lease(context.Background(), "aria", 4000, 0, 0) // as Connect does
	if err != nil {
		t.Fatal(err)
	}
	if got, body := ask(t, "POST", s.URL+"/saya/v1/lease/"+owned.ID+"/renew", `{"seconds":60}`, "Authorization", "Bearer "+key); got != 400 || !strings.Contains(body, "connected") {
		t.Errorf("renewing Saya's own: %d %s", got, body)
	}
	e.mu.Lock()
	until = e.leases[0].Until
	e.mu.Unlock()
	if !until.IsZero() {
		t.Errorf("Saya's own memory for the module got an end: %v", until)
	}
}

// A module gets the usual settings and its own key, but not the tokens in Saya's environment.
func TestModulesDoNotGetSayasTokens(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	e.Address = s.URL
	t.Setenv("HF_TOKEN", "hf-secret")
	t.Setenv("GITHUB_TOKEN", "gh-secret")
	t.Setenv("LC_ALL", "C.UTF-8")
	seen := filepath.Join(t.TempDir(), "env")
	m, _ := e.module("aria")
	m.Command = `env > ` + seen + `; curl -s -X POST -H "Authorization: Bearer $SAYA_KEY" -d '{}' "$SAYA_URL/saya/v1/hello"; sleep 60`
	m.Env = []string{"GITHUB_TOKEN"}
	if _, err := e.SaveModule(m); err != nil {
		t.Fatal(err)
	}
	if err := e.Connect(context.Background(), "aria"); err != nil {
		t.Fatal(err)
	}
	defer e.Disconnect("aria")
	b, _ := os.ReadFile(seen)
	env := string(b)
	for _, want := range []string{"PATH=", "LC_ALL=C.UTF-8", "SAYA_KEY=saya-", "OPENAI_BASE_URL=" + s.URL, "GITHUB_TOKEN=gh-secret"} {
		if !strings.Contains(env, want) {
			t.Errorf("%s is missing", want)
		}
	}
	if strings.Contains(env, "hf-secret") {
		t.Error("the module got HF_TOKEN")
	}
	m.Env = []string{"NOT A NAME"}
	if _, err := e.SaveModule(m); err == nil {
		t.Error("a bad name was kept")
	}
}
