package strata

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"dollhouse/engine/internal/adapter"
)

// packed is a Strata archive large enough to be cut off halfway.
func packed(t *testing.T) []byte {
	t.Helper()
	noise := make([]byte, 256<<10)
	r := rand.NewChaCha8([32]byte{1})
	r.Read(noise)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, data := range map[string][]byte{"strata-control/bin/strata": []byte("#!/bin/sh\n"), "strata-control/noise": noise} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(data)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// A failed download keeps what it got, and the next install carries on from there.
func TestInstallCarriesOnAfterAFailure(t *testing.T) {
	body := packed(t)
	half := len(body) / 2
	var mu sync.Mutex
	var ranges []string
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ranges = append(ranges, r.Header.Get("Range"))
		failing := fail
		mu.Unlock()
		rg := r.Header.Get("Range")
		switch {
		case failing && rg == "": // half of the file, then the line drops
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.Write(body[:half])
			w.(http.Flusher).Flush()
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
		case failing: // the server is gone for now
			http.NotFound(w, r)
		default:
			from, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rg, "bytes="), "-"))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, len(body)-1, len(body)))
			w.Header().Set("Content-Length", strconv.Itoa(len(body)-from))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(body[from:])
		}
	}))
	defer srv.Close()
	sum := sha256.Sum256(body)
	e := NewFor(srv.URL, "strata.tar.gz", hex.EncodeToString(sum[:]), 1)
	p := adapter.Paths{Engines: t.TempDir()}
	piece := filepath.Join(p.Engines, "strata", ".download-"+e.Version+"-strata.tar.gz")
	older := filepath.Join(p.Engines, "strata", ".download-0.2.1-strata.tar.gz.part") // a version replaced since
	os.MkdirAll(filepath.Dir(older), 0o755)
	os.WriteFile(older, []byte("x"), 0o644)

	if err := e.Install(context.Background(), p, "", io.Discard); err == nil {
		t.Fatal("the install worked although the server failed")
	}
	if st, err := os.Stat(piece + ".part"); err != nil || st.Size() != int64(half) {
		t.Fatalf("the part already downloaded was not kept: %v", err)
	}
	if _, err := os.Stat(older); err == nil {
		t.Error("the piece of an older version was not removed")
	}

	mu.Lock()
	fail = false
	mu.Unlock()
	if err := e.Install(context.Background(), p, "", io.Discard); err != nil {
		t.Fatal(err)
	}
	if !e.Installed(p) {
		t.Error("Strata is not installed")
	}
	if want := fmt.Sprintf("bytes=%d-", half); ranges[len(ranges)-1] != want {
		t.Errorf("the second install asked for %q, not %q", ranges[len(ranges)-1], want)
	}
	if left, _ := filepath.Glob(filepath.Join(p.Engines, "strata", ".download-*")); len(left) > 0 {
		t.Errorf("pieces were left behind: %v", left)
	}
}
