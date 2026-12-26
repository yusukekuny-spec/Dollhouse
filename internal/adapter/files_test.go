package adapter

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func pack(t *testing.T, headers ...tar.Header) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, h := range headers {
		h.Mode = 0o755
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	f.Close()
	return p
}

func TestUntarStaysInside(t *testing.T) {
	for name, hs := range map[string][]tar.Header{
		"parent":        {{Name: "../evil", Typeflag: tar.TypeReg}},
		"absolute":      {{Name: "/tmp/evil", Typeflag: tar.TypeReg}},
		"link out":      {{Name: "l", Linkname: "../..", Typeflag: tar.TypeSymlink}},
		"absolute link": {{Name: "l", Linkname: "/etc", Typeflag: tar.TypeSymlink}},
		"device":        {{Name: "d", Typeflag: tar.TypeChar}},
		"written twice": {{Name: "a", Typeflag: tar.TypeReg}, {Name: "a", Typeflag: tar.TypeReg}},
	} {
		if err := Untar(pack(t, hs...), filepath.Join(t.TempDir(), "out")); err == nil {
			t.Errorf("%s was unpacked", name)
		}
	}
	out := filepath.Join(t.TempDir(), "out")
	err := Untar(pack(t, tar.Header{Name: "./", Typeflag: tar.TypeDir}, tar.Header{Name: "./lib/x.so.1", Typeflag: tar.TypeReg},
		tar.Header{Name: "./lib/x.so", Linkname: "x.so.1", Typeflag: tar.TypeSymlink}), out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(out, "lib/x.so")); err != nil {
		t.Error(err)
	}
}

func TestWrongFileIsNotKept(t *testing.T) {
	dir := t.TempDir()
	src, dest := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	os.WriteFile(src, []byte("changed"), 0o644)
	if err := CopyVerified(src, dest, "00"); err == nil {
		t.Error("a file with the wrong fingerprint was accepted")
	}
	if _, err := os.Stat(dest); err == nil {
		t.Error("the wrong file was left behind")
	}
}

// A link inside the folder cannot be used to make another link point outside
// it: "s" leads to ".", so "s/s/s/out" really sits at the top, and "../../.."
// from there would leave the folder.
func TestUntarLinkCannotLeaveTheFolder(t *testing.T) {
	src := pack(t,
		tar.Header{Name: "s", Typeflag: tar.TypeSymlink, Linkname: "."},
		tar.Header{Name: "s/s/s/out", Typeflag: tar.TypeSymlink, Linkname: "../../.."})
	dest := filepath.Join(t.TempDir(), "a", "b", "c", "tree")
	if err := Untar(src, dest); err == nil {
		t.Error("the archive was unpacked")
	}
	if _, err := os.Lstat(filepath.Join(dest, "out")); err == nil {
		t.Error("the link that points outside was made")
	}
	ok := pack(t,
		tar.Header{Name: "lib/libx.so.1", Typeflag: tar.TypeReg},
		tar.Header{Name: "lib/libx.so", Typeflag: tar.TypeSymlink, Linkname: "libx.so.1"})
	if err := Untar(ok, t.TempDir()); err != nil {
		t.Errorf("an ordinary link: %v", err)
	}
}
