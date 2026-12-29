package benchmark

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sampleReport() Report {
	return Report{
		At:      time.Date(2026, 12, 29, 3, 0, 0, 0, time.UTC),
		Source:  "caldera-bench",
		Model:   "q.caldera",
		Summary: []Summary{{Test: "conv", Kind: Decode, TokensPerSec: 158.2, Repetitions: 2}},
	}
}

func TestStoreSavesAndLoads(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := sampleReport()
	if err := s.Save("first", want); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("first")
	if err != nil {
		t.Fatal(err)
	}
	if !got.At.Equal(want.At) || got.Source != want.Source || got.Model != want.Model ||
		len(got.Summary) != 1 || got.Summary[0].TokensPerSec != 158.2 {
		t.Errorf("the report did not come back whole: %+v", got)
	}
	// Saving again replaces, and leaves no half-written file behind.
	want.Model = "q2.caldera"
	if err := s.Save("first", want); err != nil {
		t.Fatal(err)
	}
	got, err = s.Load("first")
	if err != nil {
		t.Fatal(err)
	}
	if got.Model != "q2.caldera" {
		t.Errorf("the report did not come back whole: %+v", got)
	}
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("only the report should be in the folder, found %d files", len(entries))
	}
}

func TestStoreLists(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := sampleReport()
	old.At = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := s.Save("old", old); err != nil {
		t.Fatal(err)
	}
	if err := s.Save("new", sampleReport()); err != nil {
		t.Fatal(err)
	}
	list, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "new" || list[1].Name != "old" {
		t.Errorf("the list is wrong or not newest first: %+v", list)
	}
	if list[0].Source != "caldera-bench" || list[0].Model != "q.caldera" {
		t.Errorf("the list lost what it should say: %+v", list[0])
	}
	// A file that is not a report does not break the list.
	if err := os.WriteFile(filepath.Join(s.Dir, "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "broken.json"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	list, err = s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("the list should ignore what it cannot read: %+v", list)
	}
}

func TestStoreDeletes(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save("gone", sampleReport()); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("gone"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("gone"); err == nil {
		t.Error("deleting what is not there should say so")
	}
	if _, err := s.Load("gone"); err == nil {
		t.Error("the report should be gone")
	}
}

func TestStoreRefusesBadNames(t *testing.T) {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "../escape", "a/b", ".hidden", "with space", string(make([]byte, 65))} {
		if err := s.Save(name, sampleReport()); err == nil {
			t.Errorf("%q should not be a name a report can be kept under", name)
		}
	}
	// A good name with dots and dashes is fine.
	if err := s.Save("run-2026.12.29", sampleReport()); err != nil {
		t.Errorf("a fine name was refused: %v", err)
	}
}

func TestNewStoreNeedsAFolder(t *testing.T) {
	if _, err := NewStore(""); err == nil {
		t.Error("an empty folder should be refused")
	}
	dir := filepath.Join(t.TempDir(), "deep", "down")
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Save("x", sampleReport()); err != nil {
		t.Errorf("the folder should have been made: %v", err)
	}
}
