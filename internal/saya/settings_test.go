package saya

import (
	"os"
	"testing"
)

// A new install stops unused models after 20 minutes, because closing the
// window does not stop Saya.
func TestNewInstallStopsUnusedModels(t *testing.T) {
	s, err := Home(t.TempDir()).load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Settings.SleepAfter != 20 {
		t.Fatalf("a new install stops unused models after %d minutes, want 20", s.Settings.SleepAfter)
	}
}

// Someone who already chose "never" keeps it.
func TestExistingSleepSettingIsKept(t *testing.T) {
	h := Home(t.TempDir())
	old := firstState()
	old.Settings.SleepAfter = 0
	if err := h.save(old); err != nil {
		t.Fatal(err)
	}
	s, err := h.load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Settings.SleepAfter != 0 {
		t.Fatalf("an existing saya.json with sleep_after 0 now has %d", s.Settings.SleepAfter)
	}
	if _, err := os.Stat(h.file()); err != nil {
		t.Fatal(err)
	}
}
