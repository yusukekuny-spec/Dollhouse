package saya

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/machine"
	"dollhouse/engine/internal/pin"
)

// TestRealModel goes the whole way with the real llama.cpp and a small real
// model: setup, loading, an answer through the module address, an engine
// update with its comparison, and going back. It downloads about 50 MB of
// engines, so it only runs when SAYA_REAL_MODEL names a GGUF file:
//
//	SAYA_REAL_MODEL=small.gguf go test ./internal/saya -run TestRealModel -v
//
// SAYA_REAL_ANSWER, when set, is a word that the answer must hold.
func TestRealModel(t *testing.T) {
	file := os.Getenv("SAYA_REAL_MODEL")
	if file == "" {
		t.Skip("SAYA_REAL_MODEL is not set")
	}
	home := Home(filepath.Join(t.TempDir(), "saya"))
	os.MkdirAll(home.Models(), 0o755)
	if err := os.Symlink(file, filepath.Join(home.Models(), "small.gguf")); err != nil {
		t.Fatal(err)
	}
	// This Saya was made before: an older llama.cpp is in use.
	old := pin.BuiltIn(pin.Llama)
	old.Version, old.Serial = "b13718", old.Serial-1
	files := map[string][]pin.Piece{}
	for k, v := range old.Files {
		files[k] = v
	}
	files["cpu"] = []pin.Piece{{URL: "https://github.com/ggml-org/llama.cpp/releases/download/b13718/llama-b13718-bin-ubuntu-x64.tar.gz", Size: 24831735, SHA256: "0aeb71e7a2227da4e52ce64b9af50a5eb7d232730f846cd3d586392cbd50e0ff"}}
	old.Files = files
	if err := pin.Check(pin.Llama, old); err != nil {
		t.Fatal(err)
	}
	e, err := New(home, machine.Live())
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	e.Address = "http://127.0.0.1:1"
	e.pins.Set(pin.Llama, old)
	begun := time.Now()
	step := func(s string) { t.Logf("%5.1f s  %s", time.Since(begun).Seconds(), s) }
	if err := e.Setup(""); err != nil {
		t.Fatal(err)
	}
	step("the older llama.cpp is set up")
	s := httptest.NewServer(e.ForModules())
	defer s.Close()
	key, err := e.NewKey("fyia")
	if err != nil {
		t.Fatal(err)
	}
	ask := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		r, _ := http.NewRequestWithContext(ctx, "POST", s.URL+"/v1/chat/completions", strings.NewReader(
			`{"model":"local","max_tokens":24,"temperature":0,"messages":[{"role":"user","content":"What is the capital of France? Answer with one word."}]}`))
		r.Header.Set("Authorization", "Bearer "+key)
		a, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Body.Close()
		b, _ := io.ReadAll(a.Body)
		var v struct {
			Choices []struct{ Message struct{ Content string } }
			Usage   struct {
				Completion int `json:"completion_tokens"`
			}
		}
		if json.Unmarshal(b, &v); a.StatusCode != 200 || len(v.Choices) != 1 || v.Usage.Completion == 0 {
			t.Fatalf("answer %d: %s", a.StatusCode, b)
		}
		text := v.Choices[0].Message.Content
		step("it says: " + strings.TrimSpace(text))
		if want := os.Getenv("SAYA_REAL_ANSWER"); !strings.Contains(strings.ToLower(text), strings.ToLower(want)) {
			t.Errorf("there is no %q in the answer", want)
		}
	}
	ask()

	// A newer one is tested beside it. A busy computer can make it look
	// slower, so both results are right, but each must leave a working Saya.
	now := pin.BuiltIn(pin.Llama).Version
	err = e.UpdateEngine(pin.Llama, false)
	use := e.state.Engines[pin.Llama]
	step(use.Result)
	if err != nil {
		if !strings.Contains(err.Error(), "longer") || e.pins.Get(pin.Llama).Version != old.Version {
			t.Fatalf("%v, in use %s", err, e.pins.Get(pin.Llama).Version)
		}
		ask()
		return
	}
	if e.pins.Get(pin.Llama).Version != now || use.Before == nil {
		t.Fatalf("in use: %+v", use.Now.Version)
	}
	ask()
	if err := e.UndoEngine(pin.Llama); err != nil {
		t.Fatal(err)
	}
	if v := e.pins.Get(pin.Llama).Version; v != old.Version {
		t.Fatalf("after going back: %s", v)
	}
	ask()
}
