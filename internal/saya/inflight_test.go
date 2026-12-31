package saya

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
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

// A large request is held once: read straight into one buffer and looked at
// in place, not copied into a map and encoded again.
func TestRequestBodyIsHeldOnce(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	key, _ := e.NewKey("aria")
	h := e.ForModules()
	const size = 32 << 20
	body := []byte(`{"model":"none-such","messages":[{"role":"user","content":"` + strings.Repeat("A", size) + `"}]}`)
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	runtime.ReadMemStats(&b)
	if w.Code != http.StatusNotFound {
		t.Errorf("status %d: %s", w.Code, w.Body)
	}
	if got := b.TotalAlloc - a.TotalAlloc; got > size+size/4 {
		t.Errorf("a %d MiB body cost %d MiB", size>>20, got>>20)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.bodies["aria"] != 0 || e.allBodies != 0 {
		t.Errorf("bytes were not given back: %d, %d", e.bodies["aria"], e.allBodies)
	}
}

// Bodies in flight have a budget per module and in total; past it a request
// gets 429 with a plain message, and other modules are not held back by one.
func TestRequestBodiesHaveAByteBudget(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForModules())
	defer s.Close()
	aria, _ := e.NewKey("aria")
	mira, _ := e.NewKey("mira")
	body := `{"model":"none","messages":[{"role":"user","content":"` + strings.Repeat("A", 2<<20) + `"}]}`
	if !e.takeBytes("aria", keyBodies-(1<<20)) {
		t.Fatal("the budget refused its first bytes")
	}
	got, text := ask(t, "POST", s.URL+"/v1/chat/completions", body, "Authorization", "Bearer "+aria)
	if got != http.StatusTooManyRequests || !strings.Contains(text, "this module") {
		t.Errorf("over the module's budget: %d %s", got, text)
	}
	if got, text := ask(t, "POST", s.URL+"/v1/chat/completions", body, "Authorization", "Bearer "+mira); got != http.StatusNotFound {
		t.Errorf("another module was held back: %d %s", got, text)
	}
	e.giveBytes("aria", keyBodies-(1<<20))
	for _, id := range []string{"a", "b", "c", "d"} { // allBodies in all
		if !e.takeBytes(id, keyBodies) {
			t.Fatal("the budget refused", id)
		}
	}
	got, text = ask(t, "POST", s.URL+"/v1/chat/completions", body, "Authorization", "Bearer "+mira)
	if got != http.StatusTooManyRequests || !strings.Contains(text, "right now") {
		t.Errorf("over the total budget: %d %s", got, text)
	}
	for _, id := range []string{"a", "b", "c", "d"} {
		e.giveBytes(id, keyBodies)
	}
	if got, text := ask(t, "POST", s.URL+"/v1/chat/completions", body, "Authorization", "Bearer "+aria); got != http.StatusNotFound {
		t.Errorf("the budget did not come back: %d %s", got, text)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.bodies) != 0 || e.allBodies != 0 {
		t.Errorf("bytes were not given back: %v, %d", e.bodies, e.allBodies)
	}
}

// The model's name is put in place: every top-level "model" becomes it, or
// it is added when there is none, nothing else changes, and the body's own
// room is used when it has enough.
func TestModelIsPutInPlace(t *testing.T) {
	for in, want := range map[string]string{
		`{"model":"auto","messages":[{"role":"user","content":"model"}]}`: `{"model":"qwen-4","messages":[{"role":"user","content":"model"}]}`,
		` { "stream" : true , "model" : "a-very-long-name-indeed" } `:     ` { "stream" : true , "model" : "qwen-4" } `,
		`{"messages":[{"model":"inner"}],"model":"x","model":"y"}`:        `{"messages":[{"model":"inner"}],"model":"qwen-4","model":"qwen-4"}`,
		`{"messages":[]}`:          `{"model":"qwen-4","messages":[]}`,
		` {}`:                      ` {"model":"qwen-4"}`,
		`{"mod\u0065l":"x","n":1}`: `{"mod\u0065l":"qwen-4","n":1}`,
		`{"text":"a \"quoted\" word, and } and ]","model":null}`: `{"text":"a \"quoted\" word, and } and ]","model":"qwen-4"}`,
	} {
		room := make([]byte, len(in), len(in)+bodyRoom)
		copy(room, in)
		fields, models := topFields(room)
		if fields == nil {
			t.Errorf("%s: not read", in)
			continue
		}
		out := withModel(room, models, "qwen-4")
		if string(out) != want {
			t.Errorf("withModel(%s) = %s, want %s", in, out, want)
		}
		if &out[0] != &room[0] {
			t.Errorf("%s: a new buffer was made although there was room", in)
		}
		again, _ := topFields(out)
		var name string
		if json.Unmarshal(again["model"], &name); name != "qwen-4" || !json.Valid(out) {
			t.Errorf("%s: model %q, valid %v", out, name, json.Valid(out))
		}
	}
	for _, bad := range []string{``, `null`, `[]`, `"x"`, `{"a":}`, `{"a":1}{}`} {
		if fields, _ := topFields([]byte(bad)); fields != nil {
			t.Errorf("%q was taken as an object", bad)
		}
	}
	// Without room, the name still goes in, in a new buffer.
	in := []byte(`{"model":"a"}`)
	if out := withModel(in[:len(in):len(in)], [][2]int{{9, 12}}, "longer-name"); string(out) != `{"model":"longer-name"}` || string(in) != `{"model":"a"}` {
		t.Errorf("without room: %s, and the original is now %s", out, in)
	}
	// Arrays are split in place too, for the messages Saya reads.
	if parts := elements(json.RawMessage(` [ {"role":"user"} , "x", [1,2] ] `)); len(parts) != 3 || string(parts[0]) != `{"role":"user"}` || string(parts[2]) != `[1,2]` {
		t.Errorf("elements: %q", parts)
	}
	if parts := elements(json.RawMessage(`broken`)); parts != nil {
		t.Errorf("elements of broken JSON: %q", parts)
	}
}
