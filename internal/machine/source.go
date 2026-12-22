package machine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Source is where Scan reads from.
type Source struct {
	Root string // "/" on the real computer
	Arch string
	// Run runs a command and returns what it printed.
	Run func(name string, args ...string) (string, error)
	// Free is the free disk space in bytes at a path.
	Free func(path string) (uint64, error)
	// CanOpen says whether this user may open a device. Nil skips the question.
	CanOpen func(path string) error
}

// Live reads the computer this program runs on.
func Live() Source {
	return Source{Root: "/", Arch: runtime.GOARCH, Run: runCommand, Free: diskFree, CanOpen: canOpen}
}

func runCommand(name string, args ...string) (string, error) {
	// nvidia-smi can hang when a card has failed, so nothing waits for ever.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = 2 * time.Second
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("%s did not answer within 20 seconds", name)
	}
	return string(out), err
}

func diskFree(path string) (uint64, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	for {
		var st syscall.Statfs_t
		err := syscall.Statfs(path, &st)
		if err == nil {
			return st.Bavail * uint64(st.Bsize), nil
		}
		parent := filepath.Dir(path)
		if parent == path {
			return 0, err
		}
		path = parent // the folder may not exist yet
	}
}

func canOpen(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

func (s Source) path(p string) string { return filepath.Join(s.Root, p) }

func (s Source) read(p string) string {
	b, err := os.ReadFile(s.path(p))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (s Source) exists(p string) bool {
	_, err := os.Stat(s.path(p))
	return err == nil
}

func (s Source) list(p string) []string {
	entries, err := os.ReadDir(s.path(p))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}
