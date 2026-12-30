package llama

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"dollhouse/engine/internal/fault"
)

// A llama.cpp download that fails half way is kept, as the user is told
// ("Nothing is lost: the download carries on where it stopped"), so the next
// Install asks only for the rest.
func TestInstallKeepsWhatWasDownloaded(t *testing.T) {
	quickRetries(t)
	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	junk := bytes.Repeat([]byte("x"), 256<<10)
	tw.WriteHeader(&tar.Header{Name: "llama-server", Mode: 0o755, Size: int64(len(junk)), Typeflag: tar.TypeReg})
	tw.Write(junk)
	tw.Close()
	gz.Close()
	body := tgz.Bytes()
	sum := sha256.Sum256(body)

	var mu sync.Mutex
	broken := true
	var ranges []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		down := broken
		mu.Unlock()
		if down {
			if r.Header.Get("Range") != "" { // the line is down after the first half
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:len(body)/2])
			w.(http.Flusher).Flush()
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
			return
		}
		from := 0
		if rg := r.Header.Get("Range"); rg != "" {
			from, _ = strconv.Atoi(rg[len("bytes=") : len(rg)-1])
			w.WriteHeader(http.StatusPartialContent)
		}
		w.Write(body[from:])
	}))
	defer srv.Close()
	b := Build{ID: "cpu", Name: "test", Pieces: []Piece{{URL: srv.URL + "/llama.tar.gz", Size: uint64(len(body)), SHA256: hex.EncodeToString(sum[:])}}}
	r := Runtime{Dir: t.TempDir()}
	err := r.Install(context.Background(), b, "", func(uint64) {})
	if fault.Of(err) != fault.Network {
		t.Fatalf("the first install should fail as a network problem: %v", err)
	}
	mu.Lock()
	broken, ranges = false, nil
	mu.Unlock()
	if err := r.Install(context.Background(), b, "", func(uint64) {}); err != nil {
		t.Fatal(err)
	}
	if len(ranges) == 0 || ranges[0] == "" {
		t.Errorf("after the line came back, the download started again from the beginning (Range %q): the half that came was thrown away", ranges)
	}
}
