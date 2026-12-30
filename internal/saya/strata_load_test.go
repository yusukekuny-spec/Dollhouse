package saya

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/adapter/strata/stratatest"
)

// A Strata server that answers but never finishes loading is stopped after
// strataLoadLimit, and llama.cpp takes over.
func TestStrataThatNeverLoadsIsStopped(t *testing.T) {
	limit := strataLoadLimit
	t.Cleanup(func() { strataLoadLimit = limit })
	strataLoadLimit = 2 * time.Second

	e := newEngine(t, rx6900xt)
	base, control := stratatest.New(t)
	e.strataBase = base
	give(t, e, qwenGGUF)
	os.WriteFile(filepath.Join(control, "loading"), nil, 0o644)
	began := time.Now()
	id, err := e.Get("qwen4-35b", "Strata Compact")
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took > time.Minute {
		t.Errorf("the start took %v", took)
	}
	if r := e.running[id]; r.recipe.Build != "vulkan" {
		t.Fatalf("runs on %s, want vulkan: %+v", r.recipe.Build, e.events)
	}
	found := false
	for _, ev := range e.events {
		found = found || strings.Contains(strings.ToLower(ev.Text), "had not loaded")
	}
	if !found {
		t.Errorf("no event says why Strata was stopped: %+v", e.events)
	}
}
