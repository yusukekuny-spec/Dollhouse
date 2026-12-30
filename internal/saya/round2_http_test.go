package saya

// Adversarial review of the HTTP API: each test states a property the code
// should have, and fails where it does not.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A module's hello may not point Saya at Saya itself or at other programs.
// mayAnswerAt checks the address it is given, but the liveness check follows
// redirects, so a module's own address can send Saya anywhere.
func TestAdvHelloRedirectEscapesTheAddressCheck(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	var hits atomic.Int32
	var path atomic.Value
	own := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		path.Store(r.URL.RequestURI())
	}))
	defer own.Close()
	e.Address = own.URL // stands for Saya's own port, or any program hello must not reach
	if err := e.Hello("aria", own.URL); err == nil {
		t.Fatal("precondition: a direct hello at Saya's own address should be refused")
	}
	jump := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, own.URL+"/api/anything?x=1", http.StatusFound)
	}))
	defer jump.Close()
	if err := e.Hello("aria", jump.URL); err != nil { // a loopback port that is not Saya's: allowed
		t.Fatal(err)
	}
	e.checkLinks()
	if n := hits.Load(); n != 0 {
		t.Errorf("Saya followed the module's redirect to a refused address %d time(s), path %v", n, path.Load())
	}
}

// A module that may borrow no memory is refused only after it has taken a
// place in the queue for the room: it stops automatic tuning and waits up to
// wait_seconds before it learns it may not borrow at all.
func TestAdvLeaseWithoutAllowanceIsRefusedBeforeTheRoom(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	key, _ := e.NewKey("aria") // aria's tab allows no memory
	var cancelled atomic.Bool
	e.mu.Lock()
	e.tuning = &tuning{model: "x", auto: true, cancel: func() { cancelled.Store(true) }}
	e.mu.Unlock()
	defer func() { e.mu.Lock(); e.tuning = nil; e.mu.Unlock() }()
	e.room <- struct{}{} // a load holds the room
	defer e.giveRoom()
	begin := time.Now()
	got, body := ask(t, "POST", s.URL+"/saya/v1/lease", `{"vram_mib":1,"wait_seconds":2}`, "Authorization", "Bearer "+key)
	took := time.Since(begin)
	if cancelled.Load() {
		t.Error("a module with no allowance cancelled automatic tuning")
	}
	if took > time.Second {
		t.Errorf("a module with no allowance waited %v for the room before being refused: %d %s", took, got, strings.TrimSpace(body))
	}
	if !strings.Contains(body, "tab") {
		t.Errorf("refused for the wrong reason: %d %s", got, strings.TrimSpace(body))
	}
}

// The one-time code is visible on the browser's command line to other
// accounts for a moment. Whoever spends it first gets the session secret,
// and it is the same secret for every window, forever: a code stolen once
// is a lasting, unrevocable session (and so a module command, run as the user).
func TestAdvEachWindowGetsItsOwnSession(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	e.Address = s.URL
	stolen, token := windowToken(t, e, s.URL) // another account read the code from /proc and used it first
	mine, _ := windowToken(t, e, s.URL)       // the user opens Saya again
	if stolen == mine {
		t.Errorf("two windows got the same session cookie; the stolen one keeps working: %.20s...", stolen)
	}
	if got, _ := ask(t, "GET", s.URL+"/api/state", "", "Cookie", stolen, "X-Saya", token); got == 200 {
		t.Error("the first window's session still works after a new window was opened")
	}
}

// env.go promises that keys in Saya's own environment do not reach the
// programs it starts, but the OPENAI_ prefix passes the user's real key to
// every other AI program (and OPENAI_ORG_ID, OPENAI_ADMIN_KEY... to modules).
func TestAdvChildrenDoNotGetTheUsersOpenAIKeys(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-real-user-key")
	t.Setenv("OPENAI_ADMIN_KEY", "sk-admin-real")
	server := strings.Join(childEnv(nil, "PORT=1234"), "\n") // as startServer
	if strings.Contains(server, "sk-real-user-key") || strings.Contains(server, "sk-admin-real") {
		t.Error("an AI program Saya starts gets the user's own OpenAI keys")
	}
	module := strings.Join(childEnv(nil, "OPENAI_API_KEY=saya-x"), "\n") // as bring
	if strings.Contains(module, "sk-admin-real") {
		t.Error("a module Saya starts gets the user's OpenAI admin key")
	}
}

// One module's key shows every other module's name, role and state.
func TestAdvStatusDoesNotListOtherModules(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForModules())
	defer s.Close()
	if _, err := e.SaveModule(Module{Name: "Secret Payroll Bot", Role: "reads the payroll"}); err != nil {
		t.Fatal(err)
	}
	key, _ := e.NewKey("aria")
	_, body := ask(t, "GET", s.URL+"/saya/v1/status", "", "Authorization", "Bearer "+key)
	if strings.Contains(body, "Secret Payroll Bot") || strings.Contains(body, "reads the payroll") {
		t.Errorf("aria's key reads other modules: %s", strings.TrimSpace(body))
	}
}
