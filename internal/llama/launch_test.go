package llama

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A server that hangs while loading is given up on, with what it last said.
func TestLaunchGivesUpOnAStuckServer(t *testing.T) {
	cmd := exec.Command("sh", "-c", "echo 'loading the model'; exec sleep 30")
	begin := time.Now()
	_, err := Launch(context.Background(), "Caldera", cmd, 9, "key", filepath.Join(t.TempDir(), "log"), Watch{Quiet: 300 * time.Millisecond})
	if !errors.Is(err, ErrStuck) || !strings.Contains(err.Error(), "loading the model") {
		t.Errorf("%v", err)
	}
	if took := time.Since(begin); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
}

// Out of memory in the words of ROCm and Vulkan, and the engine's own log is kept.
func TestLaunchKnowsMoreOutOfMemory(t *testing.T) {
	for _, said := range []string{"hipErrorOutOfMemory", "ggml_vulkan: Device memory allocation of size 123 failed.", "vk::OutOfDeviceMemoryError: ErrorOutOfDeviceMemory"} {
		dir := t.TempDir()
		engineLog := filepath.Join(dir, "engine.log")
		os.WriteFile(engineLog, []byte("the engine's own words\n"), 0o644)
		cmd := exec.Command("sh", "-c", "echo \"$0\"; echo \"[server] engine log: $1\"; exit 1", said, engineLog)
		log := filepath.Join(dir, "saya", "model.log")
		os.MkdirAll(filepath.Dir(log), 0o755)
		_, err := Launch(context.Background(), "Caldera", cmd, 9, "key", log, Watch{})
		if !errors.Is(err, ErrNoMemory) {
			t.Errorf("%s: %v", said, err)
		}
		if b, _ := os.ReadFile(filepath.Join(dir, "saya", "model.engine.log")); string(b) != "the engine's own words\n" {
			t.Errorf("the engine's log was not kept: %q", b)
		}
	}
}
