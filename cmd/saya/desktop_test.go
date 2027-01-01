package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"dollhouse/engine/internal/saya"
)

func TestNewerComparesEachNumber(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"0.5.0", "0.4.0", true},
		{"0.4.0", "0.4.0", false},
		{"0.3.0", "0.4.0", false},
		{"0.10.0", "0.9.9", true},
		{"1.0", "0.99.99", true},
		{"0.4.1", "", true}, // a Saya from before the stamp is older than any
		{"", "0.4.0", false},
		{"0.10.1", "0.10.1-rc.1", true}, // the release comes after its candidates
		{"0.10.1-rc.1", "0.10.1", false},
		{"0.10.1-rc.2", "0.10.1-rc.1", true},
		{"0.10.1-rc.10", "0.10.1-rc.9", true},
		{"0.10.1-rc.1", "0.10.0", true},
		{"0.10.1-rc.1", "0.10.1-rc.1", false},
	}
	for _, c := range cases {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestVersionStamp(t *testing.T) {
	if v := versionIn([]byte("abc\x00saya-version=1.2.3;\x00def")); v != "1.2.3" {
		t.Fatalf("found %q, want 1.2.3", v)
	}
	if v := versionIn([]byte("the word saya-version=1.2.3 alone is no stamp")); v != "" {
		t.Fatalf("found %q in a file without a stamp", v)
	}
	if v := versionIn([]byte("abc\x00saya-version=0.10.1-rc.2;\x00def")); v != "0.10.1-rc.2" {
		t.Fatalf("found %q, want 0.10.1-rc.2", v)
	}
	if v := versionIn(stamp); v != saya.Version {
		t.Fatalf("the stamp says %q, want %q", v, saya.Version)
	}
}

// The real program file carries its stamp, so that a later download can read it.
func TestProgramCarriesItsVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the program")
	}
	out := filepath.Join(t.TempDir(), "saya")
	if b, err := exec.Command("go", "build", "-o", out, ".").CombinedOutput(); err != nil {
		t.Skipf("go build is not available here: %v %s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if v := versionIn(b); v != saya.Version {
		t.Fatalf("the program's stamp says %q, want %q", v, saya.Version)
	}
}

// Opening an older download must not replace a newer Saya that is installed.
func TestInstallNeverGoesBack(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	mine, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		installed []byte // nil: nothing installed
		how       installed
		replaced  bool
	}{
		{"nothing installed", nil, added, true},
		{"a newer one installed", []byte("program\x00saya-version=99.0.0;\x00"), kept, false},
		{"the same version, another build", []byte("other build\x00saya-version=" + saya.Version + ";\x00"), differs, false},
		{"the very same file installed", mine, kept, false},
		{"an older one installed", []byte("program\x00saya-version=0.1.0;\x00"), updated, true},
		{"one from before the stamp", []byte("an old Saya"), updated, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
			bin := filepath.Join(home, ".local", "bin", "saya")
			if c.installed != nil {
				os.MkdirAll(filepath.Dir(bin), 0o755)
				if err := os.WriteFile(bin, c.installed, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			got, how, err := install()
			if err != nil {
				t.Fatal(err)
			}
			if got != bin || how != c.how {
				t.Fatalf("install gave %s, %q; want %s, %q", got, how, bin, c.how)
			}
			now, _ := os.ReadFile(bin)
			if replaced := bytes.Equal(now, mine); replaced != c.replaced && !bytes.Equal(c.installed, mine) {
				t.Fatalf("replaced is %v, want %v", replaced, c.replaced)
			}
		})
	}
}
