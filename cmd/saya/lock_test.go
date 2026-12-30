package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"dollhouse/engine/internal/saya"
)

func TestWaitForLock(t *testing.T) {
	// A lock that is free after a number of tries.
	fake := func(after int, tries *int) func() bool {
		return func() bool { *tries++; return *tries > after }
	}
	cases := []struct {
		name    string
		after   int
		wait    time.Duration
		took    bool
		said    int
		atLeast int
	}{
		{"free at once", 0, time.Minute, true, 0, 1},
		{"taken, no wait", 5, 0, false, 0, 1},
		{"freed while waiting", 3, time.Minute, true, 1, 4},
		{"never freed", 1 << 30, 20 * time.Millisecond, false, 1, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tries, said := 0, 0
			took := waitForLock(fake(c.after, &tries), c.wait, time.Millisecond, func() { said++ })
			if took != c.took || said != c.said || tries < c.atLeast {
				t.Fatalf("took %v, said %d times, tried %d times; want %v, %d, at least %d", took, said, tries, c.took, c.said, c.atLeast)
			}
		})
	}
}

func TestAfterUpdateIsReadOnce(t *testing.T) {
	t.Setenv("SAYA_UPDATED", "1")
	if !afterUpdate() {
		t.Fatal("the marker was not seen")
	}
	if afterUpdate() {
		t.Fatal("the marker stays for the programs Saya starts")
	}
}

// A folder that is there already, open to others, is closed to them.
func TestMakeHomeTightensAnOpenFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "saya")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	os.Chmod(dir, 0o755) // whatever the umask
	if err := makeHome(saya.Home(dir)); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o700 {
		t.Fatalf("the folder is %v, want 0700", st.Mode().Perm())
	}
	fresh := filepath.Join(t.TempDir(), "a", "b")
	if err := makeHome(saya.Home(fresh)); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(fresh); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("a new folder is %v, %v", st, err)
	}
}
