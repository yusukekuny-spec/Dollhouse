package llama

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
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

// A resumed download that gets a 200 answer which is not the file (a
// captive portal, a proxy's error page) keeps what was downloaded so far.
// Here 30 MiB of a 64 MiB file are on the drive (L1-M5).
func TestResumeKeepsWhatWasDownloadedWhenAnswerIsNotTheFile(t *testing.T) {
	quickRetries(t)
	const size, have = 64 << 20, 30 << 20
	for name, page := range map[string]func(http.ResponseWriter){
		"a web page": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>Please sign in to the hotel network</html>"))
		},
		"another size": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte("Service unavailable"))
		},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { page(w) })) // ignores Range
		dest := filepath.Join(t.TempDir(), "model.gguf")
		if err := os.WriteFile(dest+".part", make([]byte, have), 0o644); err != nil {
			t.Fatal(err)
		}
		err := Fetch(context.Background(), srv.URL+"/model.gguf", dest, size, strings.Repeat("0", 64), func(uint64) {})
		srv.Close()
		if err == nil || fault.Of(err) != fault.Network {
			t.Errorf("%s: the download ends with %v (%s), not a network problem", name, err, fault.Of(err))
		}
		if st, serr := os.Stat(dest + ".part"); serr != nil || st.Size() != have {
			t.Errorf("%s: an answer that was not the file cut the %d MiB already downloaded: %v %v", name, have>>20, st, serr)
		}
	}
}

// A server that ignores the range and sends the whole file from the start
// is still taken, as before.
func TestResumeFromTheStartWhenTheServerSendsTheWholeFile(t *testing.T) {
	quickRetries(t)
	body := []byte(strings.Repeat("model weights ", 1000))
	sum := sha256.Sum256(body)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "model.gguf")
	os.WriteFile(dest+".part", body[:100], 0o644)
	if err := Fetch(context.Background(), srv.URL+"/model.gguf", dest, uint64(len(body)), hex.EncodeToString(sum[:]), func(uint64) {}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); string(got) != string(body) {
		t.Error("the file is not what the server sent")
	}
}
