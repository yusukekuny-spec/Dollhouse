package basalt

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestReadyCaldera(t *testing.T) {
	carrier := func(comment string, names ...string) string {
		var b bytes.Buffer
		b.WriteString("the program itself")
		z := zip.NewWriter(&b)
		for _, n := range names {
			h := &zip.FileHeader{Name: n, Method: zip.Deflate}
			h.SetMode(0o755)
			w, _ := z.CreateHeader(h)
			w.Write([]byte("#!/bin/sh\n"))
		}
		z.SetComment(comment)
		z.Close()
		p := filepath.Join(t.TempDir(), "saya")
		os.WriteFile(p, b.Bytes(), 0o755)
		return p
	}
	good := "caldera " + (Runtime{}).commit() + " gfx1030 gfx1100\n"
	for name, c := range map[string]struct {
		program, chip string
		found, fails  bool
	}{
		"for this card":  {carrier(good, "bin/basalt", "serve/a.py"), "gfx1100", true, false},
		"other card":     {carrier(good, "bin/basalt"), "gfx1200", false, false},
		"other version":  {carrier("caldera 0123 gfx1100", "bin/basalt"), "gfx1100", false, false},
		"nothing inside": {os.Args[0], "gfx1100", false, false},
		"unsafe name":    {carrier(good, "../evil"), "gfx1100", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "caldera")
			r := Runtime{Program: c.program}
			found, err := r.bundled(dir, c.chip)
			if found != c.found || (err != nil) != c.fails {
				t.Fatalf("found %v, %v", found, err)
			}
			st, err := os.Stat(filepath.Join(dir, "bin", "basalt"))
			if c.found && (err != nil || st.Mode()&0o100 == 0) {
				t.Errorf("not in place: %v %v", st, err)
			}
			if !c.found && err == nil {
				t.Error("something was put in place")
			}
		})
	}
}
