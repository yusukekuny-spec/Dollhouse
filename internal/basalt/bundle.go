package basalt

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The released program carries a ready Caldera, as a zip archive behind the
// program itself (see scripts/package.sh). Its comment names the version and
// the chips: "caldera COMMIT gfx1030 gfx1100". Without it, or for another chip,
// Caldera is built on the user's computer.

// Carries says whether this program has a ready Caldera for a chip.
func (r Runtime) Carries(chip string) bool {
	z, err := zip.OpenReader(r.program())
	if err != nil {
		return false
	}
	defer z.Close()
	return r.suits(&z.Reader, chip)
}

func (r Runtime) program() string {
	if r.Program != "" {
		return r.Program
	}
	self, _ := os.Executable()
	return self
}

func (r Runtime) suits(z *zip.Reader, chip string) bool {
	f := strings.Fields(z.Comment)
	return len(f) > 2 && f[0] == "caldera" && f[1] == r.commit() && slices.Contains(f[2:], chip)
}

// bundled puts the ready Caldera at dir, if the program carries one for the chip.
func (r Runtime) bundled(dir, chip string) (bool, error) {
	z, err := zip.OpenReader(r.program())
	if err != nil {
		return false, nil // nothing behind the program
	}
	defer z.Close()
	if !r.suits(&z.Reader, chip) {
		return false, nil
	}
	work := dir + ".incoming"
	os.RemoveAll(work)
	defer os.RemoveAll(work)
	for _, f := range z.File {
		if !filepath.IsLocal(f.Name) {
			return false, fmt.Errorf("the ready Caldera holds an unsafe name: %s", f.Name)
		}
		if err := extract(f, filepath.Join(work, f.Name)); err != nil {
			return false, fmt.Errorf("Caldera could not be put in place: %w", err)
		}
	}
	os.RemoveAll(dir)
	return true, os.Rename(work, dir)
}

func extract(f *zip.File, to string) error {
	if f.FileInfo().IsDir() {
		return os.MkdirAll(to, 0o755)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, f.Mode().Perm()|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil { // also checks the CRC
		out.Close()
		return err
	}
	return out.Close()
}
