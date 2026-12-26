package llama

import (
	"context"
	"errors"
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
