// Package stratatest is a stand-in for Strata. It accepts the options and
// answers the addresses that Strata 0.2.37 documents, without any AI model.
// It shows that the commands fit together, not that the real Strata works.
package stratatest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"dollhouse/engine/internal/adapter/strata"
)

const archiveName = "strata-control-test.tar.gz"

// Main must be called from TestMain. It turns the test program into Strata when
// the program inside the archive asks for it.
func Main(m *testing.M) {
	if role := os.Getenv("FAKE_STRATA_ROLE"); role != "" {
		os.Exit(run(role, os.Args[1:]))
	}
	os.Exit(m.Run())
}

// New serves an archive that holds the stand-in and returns an adapter for it.
// Files named in the returned folder change how it behaves:
// "fail" makes it refuse to start, "mute" makes its answers wrong, "hang"
// makes it wait without a word, "loading" makes its server answer but never
// finish loading the model.
func New(t testing.TB) (engine *strata.Engine, control string) {
	t.Helper()
	control = t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nFAKE_STRATA_ROLE=command FAKE_STRATA_DIR='%s' exec '%s' \"$@\"\n", control, self)
	data := Archive(t, map[string]string{"strata-control/bin/strata": script, "strata-control/README": "stand-in"})
	sum := sha256.Sum256(data)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/"+archiveName {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { stop(control) })
	return strata.NewFor(srv.URL, archiveName, hex.EncodeToString(sum[:]), FreePort(t)), control
}

// Archive packs files, all executable.
func Archive(t testing.TB, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, text := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(text))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func FreePort(t testing.TB) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func run(role string, args []string) int {
	dir := os.Getenv("FAKE_STRATA_DIR")
	if role == "server" {
		return serve(dir, args)
	}
	if len(args) == 0 || args[0] != "launch" {
		fmt.Fprintln(os.Stderr, "strata: unknown command")
		return 2
	}
	f := flag.NewFlagSet("launch", flag.ContinueOnError)
	o := map[string]*string{}
	for _, name := range []string{"family", "model", "context", "data-dir", "access", "port", "api-key-env", "backend", "feed", "parallel", "gpu", "tune", "vram-reserve-mib"} {
		o[name] = f.String(name, "", "")
	}
	stopping := f.Bool("stop", false, "")
	for _, name := range []string{"yes", "no-tui", "restart"} {
		f.Bool(name, false, "")
	}
	if f.Parse(args[1:]) != nil {
		return 2
	}
	log, _ := os.OpenFile(filepath.Join(dir, "calls"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	json.NewEncoder(log).Encode(args)
	log.Close()
	stop(dir)
	if *stopping {
		return 0
	}
	if exists(dir, "fail") {
		fmt.Println("    Loading the model")
		fmt.Fprintln(os.Stderr, "strata: not enough device memory")
		return 5
	}
	if exists(dir, "hang") { // as when a download or a load gets stuck without a word
		time.Sleep(time.Minute)
		return 5
	}
	if exists(dir, "no-engine") {
		fmt.Println("Strata couldn't find an engine for this computer.")
		return 0
	}
	key := os.Getenv(*o["api-key-env"])
	for _, name := range []string{"STRATA_UPDATE_CHECK", "XDG_DATA_HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		if os.Getenv(name) == "" {
			fmt.Fprintln(os.Stderr, "strata:", name, "is not set")
			return 5
		}
	}
	if key == "" {
		fmt.Fprintln(os.Stderr, "strata: no key")
		return 5
	}
	self, _ := os.Executable()
	cmd := exec.Command(self, *o["port"], key, *o["model"], *o["context"])
	cmd.Env = append(os.Environ(), "FAKE_STRATA_ROLE=server")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "strata:", err)
		return 5
	}
	os.WriteFile(filepath.Join(dir, "pid"), []byte(strconv.Itoa(cmd.Process.Pid)), 0o644)
	for range 100 {
		if c, err := net.Dial("tcp", "127.0.0.1:"+*o["port"]); err == nil {
			c.Close()
			fmt.Println("Strata is serving.")
			return 0
		}
		time.Sleep(50 * time.Millisecond)
	}
	return 5
}

func stop(dir string) {
	b, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		return
	}
	if pid, _ := strconv.Atoi(string(b)); pid > 1 {
		syscall.Kill(pid, syscall.SIGKILL)
		for range 100 {
			// Gone, or ended and only waiting to be collected.
			st, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
			if err != nil || bytes.Contains(st, []byte(") Z ")) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	os.Remove(filepath.Join(dir, "pid"))
}

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func serve(dir string, args []string) int {
	port, key, model := args[0], args[1], "qwen4-35b-a3b-"+args[2]
	context, _ := strconv.Atoi(args[3])
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"status": "ok", "service": "strata", "model": model, "max_context": context, "images": true, "loaded": !exists(dir, "loading")})
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Model    string                     `json:"model"`
			Stream   bool                       `json:"stream"`
			Messages []struct{ Content string } `json:"messages"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Model != model { // Strata refuses other names
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			for i := range 3 {
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"%d \"}}]}\n\n", i)
				w.(http.Flusher).Flush()
				time.Sleep(150 * time.Millisecond)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		text := "1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20 21 22 23 24 25 26 27 28 29 30"
		if n := len(req.Messages); n > 0 && strings.Contains(req.Messages[n-1].Content, "harbour code is 7491") {
			text = "7491"
		}
		if exists(dir, "mute") {
			text = "!!!!!!!!"
		}
		json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": text}}},
			"usage":   map[string]int{"completion_tokens": 60},
		})
	})
	http.ListenAndServe("127.0.0.1:"+port, mux)
	return 1
}
