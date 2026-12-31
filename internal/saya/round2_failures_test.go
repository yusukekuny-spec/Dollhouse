package saya

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	mt "dollhouse/engine/internal/machine/machinetest"
)

// A pack engine that dies while it answers the test questions is an engine

// problem, not the internet: the user must not be told to check the

// connection and that "the download carries on where it stopped".

func TestEngineCrashDuringTheCheckIsNotTheInternet(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	m, _, ok := e.model(packID)
	if !ok {
		t.Fatal("no pack")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, _ := w.(http.Hijacker).Hijack() // the engine dies mid-answer
		c.Close()
	}))
	defer srv.Close()
	p := llama.Attach("Caldera", srv.URL, "k", func() {})
	defer p.Stop()
	err := e.sane(m, p)
	if err == nil {
		t.Fatal("a dead engine passed the check")
	}
	if say := plainText(err); strings.Contains(say, "internet") {
		t.Errorf("the user is told %q for %v (load kind %q)", say, err, loadKind(err))
	}
}

// A computer whose CUDA build of llama.cpp does not run but whose Vulkan

// build does is set up: the CUDA build is set aside and Vulkan is used.

// After "The drive is full ... Nothing is lost: the download carries on where

// it stopped", a drive with room for the rest lets the download carry on: the

// part already on the drive is not counted as still needed.

func TestDownloadThatStoppedForTheDriveCarriesOn(t *testing.T) {
	x := entry(t, "qwen4-35b")
	probe := newEngine(t, rx7900xtx)
	var v library.Variant
	found := false
	for _, c := range x.Variants {
		probe.mu.Lock()
		a := x.Rate(c, probe.roomLocked(-1), probe.contextLocked())
		probe.mu.Unlock()
		if a.Fit != library.None {
			v, found = c, true
			break
		}
	}
	if !found {
		t.Fatal("no variant fits")
	}
	files := append(slices.Clone(x.Extras), v.Files...)
	var total uint64
	for _, f := range files {
		total += f.Size
	}
	c := rx7900xtx
	c.DiskGB = total/1e9 + 1 // room for the rest, not for the whole
	e := newEngine(t, c)
	folder := filepath.Join(e.Home.Models(), x.Repo)
	for _, f := range files { // all but the last MiB of every file came before the drive filled
		part := filepath.Join(folder, f.Path) + ".part"
		os.MkdirAll(filepath.Dir(part), 0o755)
		if err := os.WriteFile(part, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		os.Truncate(part, int64(f.Size)-1<<20) // sparse
	}
	// A job of the same name makes Get stop right after its room check, before any download.
	if _, _, err := e.startJob("get-"+x.ID, "busy", 0); err != nil {
		t.Fatal(err)
	}
	_, err := e.Get(x.ID, v.Name)
	if fault.Of(err) == fault.Disk {
		t.Errorf("%d MiB are left to download and the drive has %d GB free, yet: %v", len(files), c.DiskGB, err)
	}
}

// A model that loaded is reported as loaded, even when remembering it as the

// last model fails (as on a full drive): Load said it failed while the model

// held the card and answered.

func TestLoadThatWorkedIsNotReportedAsFailed(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	var id string
	for _, m := range e.models {
		if !m.Pack {
			id = m.ID
		}
	}
	// The state file cannot be replaced from now on.
	os.Remove(e.Home.file())
	os.MkdirAll(filepath.Join(e.Home.file(), "x"), 0o755)
	err := e.Load(id)
	e.mu.Lock()
	r := e.running[id]
	loaded := r != nil && r.state == "ready"
	e.mu.Unlock()
	if err != nil && loaded {
		t.Errorf("the model is loaded and ready, yet Load says: %v", err)
	}
}

// On a computer whose first suitable llama.cpp build cannot run, the build
// is set aside and the second one is used: setup succeeds, and so does the
// next one (round 2's failure path 4, L1-M7, L4-M7).
func TestSetupSucceedsWhenOnlyTheSecondBuildRuns(t *testing.T) {
	c := mt.Computer{RAMGiB: 64, DiskGB: 900, Driver: "595.10", NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564}}}
	e := newEngine(t, c)
	if s := e.suitable(); len(s) != 2 || s[1] != "vulkan" {
		t.Fatalf("suitable: %v", s)
	}
	p := e.Runtime.Program(e.suitable()[0])
	os.MkdirAll(filepath.Dir(p), 0o755)
	script := "#!/bin/sh\necho 'llama-server: error while loading shared libraries: libcudart.so.13: cannot open shared object file' >&2\nexit 127\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if !e.Ready() {
		t.Fatal("not ready")
	}
	if err := e.Setup(""); err != nil {
		t.Errorf("setup fails although the Vulkan build runs (build in use: %q): %v", e.build(), err)
	}
	if err := e.Setup(""); err != nil {
		t.Errorf("the next setup fails again: %v", err)
	}
}
