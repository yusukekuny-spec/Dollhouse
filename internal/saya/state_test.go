package saya

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// told says whether the activity list has a problem that contains text.
func told(e *Engine, text string) bool {
	for _, ev := range e.Snapshot().Events {
		if ev.Kind == "problem" && strings.Contains(ev.Text, text) {
			return true
		}
	}
	return false
}

// A damaged settings file is set aside and the copy from the last good save is used.
func TestDamagedSettingsComeBackFromBackup(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	for _, goal := range []string{"fast", "long"} {
		if err := e.change(func(s *State) error { s.Settings.Goal = goal; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	e.Close()
	if _, err := os.Stat(e.Home.backup()); err != nil {
		t.Fatal("no backup was kept:", err)
	}
	os.WriteFile(e.Home.file(), []byte(`{"settings":`), 0o600)
	again, err := New(e.Home, rx7900xtx.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if g := again.state.Settings.Goal; g != "fast" {
		t.Errorf("the goal is %q, want the backup's %q", g, "fast")
	}
	if kept, _ := filepath.Glob(e.Home.file() + ".damaged-*"); len(kept) != 1 {
		t.Errorf("the damaged file was not kept: %v", kept)
	}
	if !told(again, "last good save") {
		t.Errorf("the user was not told: %+v", again.Snapshot().Events)
	}
	if _, err := Home(e.Home).load(); err != nil {
		t.Error(err)
	}
	if b, _ := os.ReadFile(e.Home.file()); !strings.Contains(string(b), `"fast"`) {
		t.Error("the backup was not put back as the settings file")
	}
}

// With no good copy either, Saya starts afresh and says so.
func TestDamagedSettingsWithoutBackupStartAfresh(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.Close()
	os.WriteFile(e.Home.file(), []byte(`{"modules":[`), 0o600)
	os.WriteFile(e.Home.backup(), []byte(`not json`), 0o600)
	again, err := New(e.Home, rx7900xtx.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if len(again.Snapshot().Modules) == 0 {
		t.Error("the usual modules are missing")
	}
	if !told(again, "started afresh") {
		t.Errorf("the user was not told: %+v", again.Snapshot().Events)
	}
}

// Each good write leaves the file it replaced as the backup.
func TestBackupIsTheLastGoodFile(t *testing.T) {
	h := Home(t.TempDir())
	for _, goal := range []string{"fast", "long", "many"} {
		s := firstState()
		s.Settings.Goal = goal
		if err := h.save(s); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(h.backup())
	if err != nil {
		t.Fatal(err)
	}
	s, err := parseState(b)
	if err != nil || s.Settings.Goal != "long" {
		t.Errorf("the backup holds %q (%v), want %q", s.Settings.Goal, err, "long")
	}
}

// Half-written files a crash left behind are removed at the start, new ones are not.
func TestStartSweepsTempFiles(t *testing.T) {
	h := Home(t.TempDir())
	old := time.Now().Add(-time.Hour)
	stale := []string{".saya-123", ".control-456", ".saya-backup"}
	for _, n := range stale {
		p := filepath.Join(string(h), n)
		os.WriteFile(p, []byte("x"), 0o600)
		os.Chtimes(p, old, old)
	}
	fresh := filepath.Join(string(h), ".saya-789")
	os.WriteFile(fresh, []byte("x"), 0o600)
	keep := filepath.Join(string(h), "saya.control")
	os.WriteFile(keep, []byte("x"), 0o600)
	os.Chtimes(keep, old, old)
	h.sweep()
	for _, n := range stale {
		if _, err := os.Stat(filepath.Join(string(h), n)); err == nil {
			t.Errorf("%s was left behind", n)
		}
	}
	for _, p := range []string{fresh, keep} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s was removed", filepath.Base(p))
		}
	}
}
