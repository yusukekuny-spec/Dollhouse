package saya

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Events and problems reach logs/saya.log, with their time, and keys do not.
func TestEventsReachTheLog(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	key, _ := newKey()
	e.note("ok", "Fyia connected.")
	e.problem("A module failed with key "+key+".", errors.New("token=abc123 refused"))
	path := filepath.Join(e.Home.Logs(), "saya.log")
	var text string
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		b, _ := os.ReadFile(path)
		if text = string(b); strings.Contains(text, "A module failed") {
			break
		}
	}
	for _, want := range []string{"ok: Fyia connected.", "problem: A module failed", time.Now().Format("2006/01/02")} {
		if !strings.Contains(text, want) {
			t.Errorf("the log lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, key) || strings.Contains(text, "abc123") {
		t.Errorf("a secret reached the log:\n%s", text)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the log can be read by others: %v %v", fi.Mode(), err)
	}
	fmt.Fprintln(e.Log(), "http: TLS handshake error")
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "http: TLS handshake error") {
		t.Error("the servers' lines do not reach the log")
	}
}

// Past the limit the log becomes saya.log.1, and only one old copy is kept.
func TestLogRotates(t *testing.T) {
	dir := t.TempDir()
	j := newJournal(dir)
	j.limit = 1000
	line := strings.Repeat("x", 99) // 100 bytes with the newline
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				j.Write([]byte(line))
			}
		}()
	}
	wg.Wait()
	cur, _ := os.ReadFile(filepath.Join(dir, "saya.log"))
	old, err := os.ReadFile(filepath.Join(dir, "saya.log.1"))
	if err != nil {
		t.Fatal("no old copy:", err)
	}
	if len(cur) > 1000 || len(old) > 1000 {
		t.Errorf("a file passed the limit: %d and %d bytes", len(cur), len(old))
	}
	if len(old) != 1000 {
		t.Errorf("the old copy has %d bytes, want 1000", len(old))
	}
	for _, l := range strings.Split(strings.TrimSpace(string(cur)+string(old)), "\n") {
		if l != line {
			t.Fatalf("a line was torn: %q", l)
		}
	}
	names, _ := filepath.Glob(filepath.Join(dir, "saya.log*"))
	if len(names) != 2 {
		t.Errorf("want two files, have %v", names)
	}
}

// The scrub blanks keys and codes but leaves plain words.
func TestScrub(t *testing.T) {
	key, _ := newKey()
	for in, want := range map[string]string{
		"key " + key:                     "key saya-[hidden]",
		"Authorization: Bearer abc.def":  "Authorization: Bearer [hidden]",
		"GET /x?code=123456&next=1":      "GET /x?code=[hidden]&next=1",
		"the keyboard and the tokenizer": "the keyboard and the tokenizer",
		"session=deadbeef; Path=/":       "session=[hidden]; Path=/",
	} {
		if got := scrub(in); got != want {
			t.Errorf("scrub(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScrubSessionQuery(t *testing.T) {
	for _, path := range []string{"/api/live?t=private&v=1", "/open?a=1&c=private"} {
		if strings.Contains(scrub(path), "private") {
			t.Fatal("sensitive query remained in log")
		}
	}
}

// News from outside the engine, such as a new network authority, reaches the
// activity list as a note.
func TestNoticeReachesTheActivityList(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.Notice("Saya made a new network authority.")
	e.mu.Lock()
	defer e.mu.Unlock()
	if n := len(e.events); n == 0 || e.events[n-1].Kind != "note" || e.events[n-1].Text != "Saya made a new network authority." {
		t.Errorf("the notice is not the last event: %+v", e.events)
	}
}

// Bare tokens of the usual services are hidden too, in the log and in the
// activity list that "Copy details" copies, and ordinary words stay.
func TestScrubHidesBareTokens(t *testing.T) {
	for in, want := range map[string]string{
		"Using hf_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789 for downloads":                                      "Using [hidden] for downloads",
		"OpenAI key sk-proj-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789":                                          "OpenAI key [hidden]",
		"GitHub ghp_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789":                                                  "GitHub [hidden]",
		"github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz":                                        "[hidden]",
		"Slack xoxb-1234567890-abcdefghijkl":                                                               "Slack [hidden]",
		"AWS AKIAIOSFODNN7EXAMPLE used":                                                                    "AWS [hidden] used",
		"Authorization: Basic dXNlcjpwYXNzd29yZA==":                                                        "Authorization: Basic [hidden]",
		"fetch https://me:hunter2@example.com/x failed":                                                    "fetch https://me:[hidden]@example.com/x failed",
		"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U": "jwt [hidden]",
		"The disk-space check and basic setup passed":                                                      "The disk-space check and basic setup passed",
		"Ask Bob: Basic training starts at nine":                                                           "Ask Bob: Basic training starts at nine",
	} {
		if got := scrub(in); got != want {
			t.Errorf("scrub(%q) = %q, want %q", in, got, want)
		}
	}
	e := newEngine(t, rx7900xtx)
	e.problem("Fyia ended: using hf_AbCdEfGhIjKlMnOpQrStUvWxYz0123456789", errors.New("sk-proj-AbCdEfGhIjKlMnOpQrStUvWxYz0123456789 refused"))
	e.mu.Lock()
	defer e.mu.Unlock()
	if ev := e.events[len(e.events)-1]; strings.Contains(ev.Text+ev.Detail, "AbCdEf") {
		t.Errorf("a token reached the activity list: %+v", ev)
	}
}
