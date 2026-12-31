package main

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"dollhouse/engine/internal/machine"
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

func TestLockTaken(t *testing.T) {
	home := saya.Home(t.TempDir())
	if lockTaken(home) {
		t.Fatal("no lock file, yet taken")
	}
	lock, err := os.OpenFile(home.Lock(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if lockTaken(home) {
		t.Fatal("a free lock counts as taken")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if !lockTaken(home) {
		t.Fatal("a taken lock counts as free")
	}
	// Asking must not keep the lock from the Saya that starts next.
	syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	lockTaken(home)
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("the lock stays taken after asking: %v", err)
	}
}

// saya check writes nothing into Saya's folder, so it is safe while Saya runs.
func TestCheckChangesNothing(t *testing.T) {
	home := filepath.Join(t.TempDir(), "saya")
	fake := machine.Source{Root: t.TempDir(), Arch: "amd64",
		Run:  func(string, ...string) (string, error) { return "", errors.New("not here") },
		Free: func(string) (uint64, error) { return 50e9, nil }}
	var err error
	out := stdout(t, func() { err = check(saya.Home(home), fake) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Drive      50 GB free") || !strings.Contains(out, "Card       none found") || strings.Contains(out, "GiB") {
		t.Fatalf("check printed:\n%s", out)
	}
	if _, err := os.Stat(home); err == nil {
		t.Fatal("check made Saya's folder")
	}
}

// "saya quit" with no Saya running says so in a sentence, also when a Saya
// that was killed left its control file behind (review lane 5, L4).
func TestQuitWhenSayaIsNotRunning(t *testing.T) {
	home := saya.Home(t.TempDir())
	var err error
	if out := stdout(t, func() { err = quit(home) }); err != nil || out != "Saya is not running.\n" {
		t.Errorf("without a control file: printed %q, error %v", out, err)
	}
	gone, _ := net.Listen("tcp", "127.0.0.1:0")
	gone.Close()
	b, _ := json.Marshal(map[string]string{"address": "http://" + gone.Addr().String(), "secret": "old"})
	os.WriteFile(filepath.Join(string(home), "saya.control"), b, 0o600)
	if out := stdout(t, func() { err = quit(home) }); err != nil || out != "Saya is not running.\n" {
		t.Errorf("with a control file left behind: printed %q, error %v", out, err)
	}
}

// Opening a newer Saya while an older one runs opens the older one's window,
// and says that the older one is still running (review lane 5, L5).
func TestNewerSayaSaysThatAnOlderOneRuns(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	home := saya.Home(t.TempDir())
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Saya 0.10.0 and older name no version.
		json.NewEncoder(w).Encode(map[string]string{"address": "http://" + r.Host + "/open?c=old"})
	}))
	defer old.Close()
	b, _ := json.Marshal(map[string]string{"address": old.URL, "secret": "s"})
	os.WriteFile(filepath.Join(string(home), "saya.control"), b, 0o600)
	lock, err := os.OpenFile(home.Lock(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	out := stdout(t, func() { err = serveBound(home, 0, false, "", "", true) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "An older Saya is still running, so it opens. Quit it and open Saya again to use Saya "+saya.Version+".") || !strings.Contains(out, "within 30 seconds: "+old.URL+"/open?c=old") {
		t.Errorf("printed %q", out)
	}
}
