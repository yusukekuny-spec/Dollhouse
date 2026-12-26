package saya

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

func entry(t *testing.T, id string) library.Entry {
	t.Helper()
	i := slices.IndexFunc(catalog, func(x library.Entry) bool { return x.ID == id })
	if i < 0 {
		t.Fatalf("no %s in the catalog", id)
	}
	return catalog[i]
}

func offer(e *Engine, x library.Entry) Offer {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.offerLocked(x)
}

// breakLlama turns the installed llama.cpp build into one that cannot start,
// as when libvulkan.so.1 is missing.
func breakLlama(t *testing.T, e *Engine) {
	t.Helper()
	p := filepath.Join(e.Home.Engines(), llama.Version, "vulkan", "llama-server")
	os.Remove(p)
	script := "#!/bin/sh\necho 'llama-server: error while loading shared libraries: libvulkan.so.1: cannot open shared object file' >&2\nexit 127\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// basaltStarts counts the starts of Basalt or Caldera.
func basaltStarts(t *testing.T) int {
	n := 0
	for _, a := range started(t) {
		if len(a) > 0 && a[0] == "serve" { // Basalt's options start with "serve", llama-server's do not
			n++
		}
	}
	return n
}

// writeSparsePack makes a pack of a catalog size without using the disk space.
func writeSparsePack(t *testing.T, path, arch string, size int64) {
	t.Helper()
	meta, _ := json.Marshal(map[string]any{"name": "Test", "gguf_kv": map[string]any{"general.architecture": arch, arch + ".block_count": 4, arch + ".context_length": 262144, arch + ".expert_count": 256}})
	const at = 2 << 20
	head := make([]byte, at+len(meta))
	copy(head, "BASALTMF")
	binary.LittleEndian.PutUint32(head[8:], 2)
	binary.LittleEndian.PutUint32(head[12:], 1)
	binary.LittleEndian.PutUint64(head[16:], uint64(size))
	copy(head[64:], "meta")
	binary.LittleEndian.PutUint64(head[64+64:], at)
	binary.LittleEndian.PutUint64(head[64+72:], uint64(len(meta)))
	copy(head[at:], meta)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, head, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
}

// A llama.cpp build that cannot start must not stop Caldera, and setup sets it aside.
func TestBrokenLlamaDoesNotBlockCaldera(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	breakLlama(t, e)
	if err := e.Load(packID); err != nil {
		t.Errorf("Caldera is ready but the pack does not load: %v", err)
	} else if b := e.running[packID].recipe.Build; b != "caldera" {
		t.Errorf("runs on %s", b)
	}
	if err := e.Setup(""); err != nil {
		t.Errorf("setup fails although Caldera is ready: %v", err)
	}
	if b := e.build(); b != "" {
		t.Errorf("the broken llama.cpp build %s is still used", b)
	}
}

// A failed download while Caldera is set up is no reason to give up on Caldera:
// setup stops with the error and Caldera stays the plan.
func TestFailedDownloadKeepsCaldera(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	os.Remove(filepath.Join(e.Packs.Folder("caldera"), "saya-ready")) // Caldera is not set up yet
	if err := e.Setup(t.TempDir()); err == nil {                      // the files for uv and ROCm are missing
		t.Error("setup says it finished")
	}
	if o := offer(e, entry(t, "qwen4-35b")); o.Engine != "caldera" {
		t.Errorf("after one failed download Saya offers %s %s (%.0f GB): %+v", o.Engine, o.Variant, float64(o.Download)/1e9, e.events)
	}
}

// A setup that stopped for a reason the user can fix carries on at the next start.
func TestSetupThatStoppedForTheDriveCarriesOn(t *testing.T) {
	c := rx7900xtx
	c.DiskGB = 20
	e := newEngine(t, c)
	err := e.Begin("qwen4-35b", "")
	if fault.Of(err) != fault.Disk {
		t.Fatalf("%v", err)
	}
	if !e.Snapshot().Beginning {
		t.Error("the setup is forgotten")
	}
	ev := e.events[len(e.events)-1]
	if ev.Cause != "disk" || !strings.HasPrefix(ev.Text, "The drive has 20 GB free") {
		t.Errorf("%+v", ev)
	}
}

// A problem with a known cause is shown as one plain sentence, with the error in the details.
func TestProblemsSayWhatToDo(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	_, j, err := e.startJob("setup", "Setting up the engine", 0)
	if err != nil {
		t.Fatal(err)
	}
	e.endJob(j, fmt.Errorf("uv.tar.gz: %w", fault.Newf(fault.Network, "the download failed: connection refused")), "")
	ev := e.events[len(e.events)-1]
	if ev.Cause != "network" || !strings.HasPrefix(ev.Text, "Saya could not reach the internet.") || !strings.Contains(ev.Detail, "connection refused") {
		t.Errorf("%+v", ev)
	}
}
