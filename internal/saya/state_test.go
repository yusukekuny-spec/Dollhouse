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

// Look sees the state but never writes it: not to migrate an old file, not on
// a change, and not to set a damaged one aside.
func TestLookLeavesTheFileAlone(t *testing.T) {
	c := rx7900xtx
	c.RAMGiB = 63 // the old fingerprint rule says 63, the new one 64, so New would migrate
	e := newEngine(t, c)
	e.mu.Lock()
	now, old := e.computer.Fingerprint(), e.computer.OldFingerprints()[0]
	e.mu.Unlock()
	if now == old {
		t.Fatal("the fingerprints are the same")
	}
	key := "model/" + old + "/balanced"
	e.change(func(s *State) error { s.Tuned[key] = Record{Goal: "balanced"}; return nil })
	e.Close()
	before, _ := os.ReadFile(e.Home.file())
	files, _ := os.ReadDir(string(e.Home))
	l, err := Look(e.Home, c.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.state.Tuned[strings.Replace(key, old, now, 1)]; !ok {
		t.Error("Look did not see the migrated tuning")
	}
	if err := l.change(func(s *State) error { s.Settings.Goal = "fast"; return nil }); err != nil {
		t.Error(err)
	}
	l.Close()
	after, _ := os.ReadFile(e.Home.file())
	if string(before) != string(after) {
		t.Error("Look changed saya.json")
	}
	if again, _ := os.ReadDir(string(e.Home)); len(again) != len(files) {
		t.Errorf("Look made or removed files: %d then %d", len(files), len(again))
	}

	// A damaged file stays where it is.
	os.WriteFile(e.Home.file(), []byte(`{"settings":`), 0o600)
	l, err = Look(e.Home, c.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if b, _ := os.ReadFile(e.Home.file()); string(b) != `{"settings":` {
		t.Error("Look moved the damaged file")
	}
	if kept, _ := filepath.Glob(e.Home.file() + ".damaged-*"); len(kept) != 0 {
		t.Error("Look set the damaged file aside")
	}
}
