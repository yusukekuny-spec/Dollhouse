package llama

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func touch(t *testing.T, path string, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-age)
	os.Chtimes(path, old, old)
}

// Pieces that no install will carry on from are removed; those that may still
// be carried on from are kept.
func TestTidy(t *testing.T) {
	r := Runtime{Dir: t.TempDir()}
	here := filepath.Join(r.Dir, Version)
	cpu, _ := BuildByID("cpu")
	vulkan, _ := BuildByID("vulkan")
	cuda12, _ := BuildByID("cuda12")
	mine := ".download-cpu-" + fileOf(cpu.Pieces[0]) + ".part"
	recent := ".download-vulkan-" + fileOf(vulkan.Pieces[0]) + ".part"
	stale := ".download-cuda12-" + fileOf(cuda12.Pieces[0]) + ".part"
	touch(t, filepath.Join(here, mine), 30*24*time.Hour)
	touch(t, filepath.Join(here, recent), time.Hour)
	touch(t, filepath.Join(here, stale), 30*24*time.Hour)
	touch(t, filepath.Join(here, ".download-cpu-llama-b00001-bin-ubuntu-x64.tar.gz"), 0) // no build has it now
	touch(t, filepath.Join(r.Dir, "b00001", ".download-cpu-llama-b00001-bin-ubuntu-x64.tar.gz.part"), 0)
	touch(t, filepath.Join(here, ".incoming-1", "tree", "llama-server"), 0)
	touch(t, filepath.Join(here, ".incoming-2", "tree", "llama-server"), 0)
	old := time.Now().Add(-2 * time.Hour)
	os.Chtimes(filepath.Join(here, ".incoming-1"), old, old)

	r.tidy(cpu)

	for name, want := range map[string]bool{
		filepath.Join(here, mine):   true,
		filepath.Join(here, recent): true, // the next setup may carry on with it
		filepath.Join(here, stale):  false,
		filepath.Join(here, ".download-cpu-llama-b00001-bin-ubuntu-x64.tar.gz"):                 false,
		filepath.Join(r.Dir, "b00001", ".download-cpu-llama-b00001-bin-ubuntu-x64.tar.gz.part"): false,
		filepath.Join(here, ".incoming-1"):                                                      false,
		filepath.Join(here, ".incoming-2"):                                                      true, // perhaps still in use
	} {
		if _, err := os.Stat(name); (err == nil) != want {
			t.Errorf("%s: kept is %v, want %v", filepath.Base(name), err == nil, want)
		}
	}
}

// A build that is installed leaves no pieces behind.
func TestInstallLeavesNoPieces(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "llama/llama-server", Mode: 0o755, Size: 3, Typeflag: tar.TypeReg})
	tw.Write([]byte("abc"))
	tw.Close()
	gz.Close()
	from := t.TempDir()
	const file = "llama-test.tar.gz"
	os.WriteFile(filepath.Join(from, file), buf.Bytes(), 0o644)
	sum := sha256.Sum256(buf.Bytes())
	b := Build{ID: "test", Pieces: []Piece{{URL: "https://example.invalid/" + file, Size: uint64(buf.Len()), SHA256: hex.EncodeToString(sum[:])}}}
	r := Runtime{Dir: t.TempDir()}
	touch(t, filepath.Join(r.Dir, Version, ".download-test-"+file+".part"), 0)

	if err := r.Install(context.Background(), b, from, func(uint64) {}); err != nil {
		t.Fatal(err)
	}
	if !r.Installed("test") {
		t.Fatal("not installed")
	}
	if left, _ := filepath.Glob(filepath.Join(r.Dir, Version, ".download-*")); len(left) > 0 {
		t.Errorf("pieces were left behind: %v", left)
	}
}
