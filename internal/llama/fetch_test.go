package llama

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/fault"
)

func quickRetries(t *testing.T) {
	wait, stall := retryWait, stallAfter
	retryWait, stallAfter = func(int) time.Duration { return time.Millisecond }, 2*time.Second
	t.Cleanup(func() { retryWait, stallAfter = wait, stall })
}

// dropping serves body in pieces of chunk bytes and drops the connection after each.
func dropping(body []byte, chunk int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from := 0
		if rg := r.Header.Get("Range"); rg != "" {
			from, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)-from))
			w.WriteHeader(http.StatusPartialContent)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		}
		w.Write(body[from:min(from+chunk, len(body))]) // then the connection drops
		w.(http.Flusher).Flush()
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	}))
}

// A download over a line that keeps dropping finishes, as long as each try brings more of the file.
func TestFetchKeepsGoingWhileItProgresses(t *testing.T) {
	quickRetries(t)
	const chunk, parts = 64 << 10, 8
	body := make([]byte, chunk*parts)
	for i := range body {
		body[i] = byte(i * 7)
	}
	sum := sha256.Sum256(body)
	srv := dropping(body, chunk)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "model.gguf")
	err := Fetch(context.Background(), srv.URL+"/model.gguf", dest, uint64(len(body)), hex.EncodeToString(sum[:]), func(uint64) {})
	if err != nil {
		t.Errorf("each of the %d tries brought more of the file, yet the download failed: %v", parts, err)
	}
}

// Tries that bring nothing still end the download, as a network problem.
func TestFetchGivesUpWhenNothingComes(t *testing.T) {
	quickRetries(t)
	srv := dropping(make([]byte, 1000), 0)
	defer srv.Close()
	err := Fetch(context.Background(), srv.URL+"/model.gguf", filepath.Join(t.TempDir(), "model.gguf"), 1000, "x", func(uint64) {})
	if err == nil || fault.Of(err) != fault.Network {
		t.Errorf("%v (%q)", err, fault.Of(err))
	}
}

// A file that is not the expected one says so.
func TestFetchRefusesAnotherFile(t *testing.T) {
	quickRetries(t)
	srv := dropping(make([]byte, 1000), 1000)
	defer srv.Close()
	err := Fetch(context.Background(), srv.URL+"/model.gguf", filepath.Join(t.TempDir(), "model.gguf"), 1000, "x", func(uint64) {})
	if fault.Of(err) != fault.Fingerprint || !strings.Contains(err.Error(), "model.gguf") {
		t.Errorf("%v (%q)", err, fault.Of(err))
	}
}

// Without a known size, the size comes from the server's answer, and a
// dropped line is still carried on from where it stopped.
func TestFetchWithoutASize(t *testing.T) {
	quickRetries(t)
	body := make([]byte, 300<<10)
	for i := range body {
		body[i] = byte(i * 13)
	}
	sum := sha256.Sum256(body)
	srv := dropping(body, 100<<10)
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "archive.tar.gz")
	if err := Fetch(context.Background(), srv.URL+"/archive.tar.gz", dest, 0, hex.EncodeToString(sum[:]), func(uint64) {}); err != nil {
		t.Fatal(err)
	}
}
