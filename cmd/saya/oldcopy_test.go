package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"dollhouse/engine/internal/saya"
)

// The package offers to remove exactly what an older download put in the
// user's folders, and leaves everything that is not clearly that.
func TestOldCopy(t *testing.T) {
	const program = "dollhouse/engine/internal/saya"
	stamped := func(v string) string { return program + "\x00saya-version=" + v + ";\x00" }
	for name, c := range map[string]struct {
		self, bin, unit string
		link, edited    bool
		want            int
	}{
		"before the version stamp":  {bin: program, want: 3},
		"an older version":          {bin: stamped("0.4.3"), want: 3},
		"the same version":          {bin: stamped(saya.Version), want: 3},
		"a newer version":           {bin: stamped("99.0.0")},
		"only entries":              {want: 2},
		"another program":           {bin: "#!/bin/sh\n"},
		"a link":                    {bin: program, link: true},
		"its own service":           {bin: program, unit: "ExecStart=%h/.local/bin/saya serve\n"},
		"not the package":           {self: "/opt/saya", bin: program},
		"an entry the user changed": {bin: program, edited: true, want: 2},
	} {
		t.Run(name, func(t *testing.T) {
			h := t.TempDir()
			t.Setenv("HOME", h)
			t.Setenv("XDG_DATA_HOME", "")
			t.Setenv("XDG_CONFIG_HOME", "")
			write := func(path, text string) string {
				path = filepath.Join(h, path)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
				return path
			}
			bin := filepath.Join(h, ".local/bin/saya")
			entry := "[Desktop Entry]\nType=Application\nName=Saya\nExec=\"" + bin + "\"\nTerminal=false\n"
			write(".local/share/applications/saya.desktop", entry)
			other := entry
			if c.edited {
				other = "[Desktop Entry]\nType=Application\nName=Saya\nExec=env A=1 " + bin + "\n"
			}
			write(".local/share/applications/io.github.yusukekuny_spec.Saya.desktop", other)
			model := write(".local/share/saya/models/a.gguf", "model")
			if c.link {
				to := write("build/saya", c.bin)
				os.MkdirAll(filepath.Dir(bin), 0o755)
				if err := os.Symlink(to, bin); err != nil {
					t.Fatal(err)
				}
			} else if c.bin != "" {
				write(".local/bin/saya", c.bin)
			}
			if c.unit != "" {
				write(".config/systemd/user/saya.service", c.unit)
			}
			self := c.self
			if self == "" {
				self = "/usr/bin/saya"
			}
			found := oldCopy(self)
			if len(found) != c.want {
				t.Fatalf("found %q, want %d files", found, c.want)
			}
			if err := removeOldCopy(self); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{bin, filepath.Join(h, ".local/share/applications/saya.desktop"), filepath.Join(h, ".local/share/applications/io.github.yusukekuny_spec.Saya.desktop")} {
				_, err := os.Lstat(path)
				there := c.bin != "" || path != bin
				if want := there && !slices.Contains(found, path); (err == nil) != want {
					t.Errorf("%s is there: %v, want %v", path, err == nil, want)
				}
			}
			if _, err := os.Stat(model); err != nil {
				t.Error("a model was removed:", err)
			}
		})
	}
}
