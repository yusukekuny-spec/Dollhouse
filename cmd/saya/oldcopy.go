package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"dollhouse/engine/internal/saya"
)

// oldCopy finds what a downloaded Saya left when it added itself to the menu:
// its program and its menu entries. The package manager does not know them,
// so next to the package's own entry the menu shows Saya twice, or only the
// older one. Without a menu entry, or when anything does not look like
// Saya's own work, there is nothing to offer and it gives nil.
func oldCopy(self string) []string {
	h, err := os.UserHomeDir()
	if err != nil || !strings.HasPrefix(self, "/usr/") {
		return nil // only the package can take the copy's place
	}
	bin := filepath.Join(h, ".local", "bin", "saya")
	config := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(config) {
		config = filepath.Join(h, ".config")
	}
	unit, err := os.ReadFile(filepath.Join(config, "systemd", "user", "saya.service"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) || bytes.Contains(unit, []byte(".local/bin/saya")) {
		return nil // the user's own service starts the copy
	}
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		data = filepath.Join(h, ".local", "share")
	}
	var found []string
	for _, name := range []string{"io.github.yusukekuny_spec.Saya.desktop", "saya.desktop"} {
		path := filepath.Join(data, "applications", name)
		b, ok := plainFile(path)
		if ok && bytes.Contains(b, []byte("\nName=Saya\n")) && bytes.Contains(b, []byte("\nExec=\""+bin+"\"\n")) {
			found = append(found, path)
		}
	}
	if len(found) == 0 {
		return nil
	}
	if _, err := os.Lstat(bin); errors.Is(err, fs.ErrNotExist) {
		return found // entries that open nothing
	}
	b, ok := plainFile(bin)
	if !ok || !bytes.Contains(b, []byte("dollhouse/engine/internal/saya")) || newer(versionIn(b), saya.Version) {
		return nil // another program, a link of the user's own, or a newer Saya
	}
	return append(found, bin)
}

// plainFile reads a file that is not a link.
func plainFile(path string) ([]byte, bool) {
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	b, err := os.ReadFile(path)
	return b, err == nil
}

// removeOldCopy deletes what oldCopy finds now, which may be less than what
// it found when Saya started. Models and settings are elsewhere and stay.
func removeOldCopy(self string) error {
	for _, path := range oldCopy(self) {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
