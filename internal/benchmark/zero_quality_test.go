package benchmark

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A suite that scored rows and kept none of the reference's top answers
// fails a top-1 limit: 0% is a measurement, not a missing number (L1-L8).
func TestZeroTopOneFailsTheLimit(t *testing.T) {
	l := Limits{Top1Pct: 90}
	if ok, _ := (&Quality{Ran: true, Rows: 50}).Verdict(l); ok {
		t.Error("the quality suite passed with a 0% top-1 score")
	}
	if ok, _ := (&KLDGate{Ran: true, Rows: 50}).Verdict(l); ok {
		t.Error("the KLD gate passed with a 0% top-1 score")
	}
	if ok, why := (&Quality{Ran: true, Rows: 50, Top1Pct: 95}).Verdict(l); !ok {
		t.Errorf("95%% against a 90%% limit was refused: %s", why)
	}
}

// The bench program does not see the user's own llama.cpp and Vulkan
// settings, which would change what it measures (L1-L3).
func TestBenchLeavesOutTheUsersSettings(t *testing.T) {
	script := filepath.Join(t.TempDir(), "env.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nenv\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GGML_VK_VISIBLE_DEVICES", "1")
	t.Setenv("LLAMA_ARG_THREADS", "3")
	out, err := execRun(t.Context(), script, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "GGML_VK_") || strings.Contains(out, "LLAMA_ARG") {
		t.Errorf("the bench program saw the user's settings:\n%s", out)
	}
}
