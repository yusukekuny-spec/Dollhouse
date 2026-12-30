package saya

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// A module with eight requests under way gets 429 for a ninth, before its body
// is read; another module is not held back, and the slots come back.
func TestModuleRequestsInFlightAreLimited(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForModules())
	defer s.Close()
	aria, _ := e.NewKey("aria")
	mira, _ := e.NewKey("mira")
	var wg sync.WaitGroup
	var pipes []*io.PipeWriter
	for range mostInFlight {
		pr, pw := io.Pipe()
		pipes = append(pipes, pw)
		r, _ := http.NewRequest("POST", s.URL+"/v1/chat/completions", pr)
		r.Header.Set("Authorization", "Bearer "+aria)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a, err := http.DefaultClient.Do(r); err == nil {
				a.Body.Close()
			}
		}()
	}
	busy := func(id string) int {
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.inflight[id]
	}
	for end := time.Now().Add(5 * time.Second); busy("aria") < mostInFlight && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if n := busy("aria"); n != mostInFlight {
		t.Fatalf("%d requests under way, want %d", n, mostInFlight)
	}
	r, _ := http.NewRequest("POST", s.URL+"/v1/chat/completions", nil)
	r.Header.Set("Authorization", "Bearer "+aria)
	a, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	a.Body.Close()
	if a.StatusCode != http.StatusTooManyRequests || a.Header.Get("Retry-After") != "1" {
		t.Errorf("the ninth request got %d, Retry-After %q", a.StatusCode, a.Header.Get("Retry-After"))
	}
	if got, body := ask(t, "POST", s.URL+"/v1/chat/completions", `{"model":"none"}`, "Authorization", "Bearer "+mira); got == http.StatusTooManyRequests {
		t.Errorf("another module was held back: %d %s", got, body)
	}
	for _, pw := range pipes {
		pw.Close()
	}
	wg.Wait()
	for end := time.Now().Add(5 * time.Second); busy("aria") > 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if n := busy("aria"); n != 0 {
		t.Errorf("%d slots were not given back", n)
	}
}
