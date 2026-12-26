package adapter

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dollhouse/engine/internal/fault"
)

// LocalClient talks to engines on this computer. It ignores proxy settings.
var LocalClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}

// Download fetches a file and keeps it only if its fingerprint is right.
func Download(ctx context.Context, url, dest, sha string) error {
	// A slow line is fine; a server that stops sending is not.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(time.Minute, func() { cancel(errors.New("no data came for 60 seconds")) })
	defer stalled.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fault.Newf(fault.Network, "the download failed: %w", errors.Join(err, context.Cause(ctx)))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fault.Newf(fault.Network, "the download failed: %s answered %s", req.URL.Host, resp.Status)
	}
	body := readerFunc(func(p []byte) (int, error) {
		n, err := resp.Body.Read(p)
		if n > 0 {
			stalled.Reset(time.Minute)
		}
		if err != nil && err != io.EOF {
			err = fault.Newf(fault.Network, "the download stopped: %w", errors.Join(err, context.Cause(ctx)))
		}
		return n, err
	})
	return writeVerified(body, dest, sha)
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// CopyVerified copies a file from a drive and keeps it only if its fingerprint is right.
func CopyVerified(src, dest, sha string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	return writeVerified(f, dest, sha)
}

func writeVerified(r io.Reader, dest, sha string) error {
	f, err := os.Create(dest)
	if err != nil {
		return fault.Sort(err)
	}
	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, sum), r)
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(dest)
		return fault.Sort(err)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != sha {
		os.Remove(dest)
		return fault.Newf(fault.Fingerprint, "the file is not the expected one (its fingerprint is %s, not %s), so it was not installed", got, sha)
	}
	return nil
}

// Untar unpacks a .tar.gz into a new folder. Nothing can land outside it, and
// no link it makes can point outside it.
func Untar(src, dest string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest) // refuses paths and links that lead out
	if err != nil {
		return err
	}
	defer root.Close()
	links := map[string]bool{} // made by this archive
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(h.Name)
		if name == "." {
			continue
		}
		if !filepath.IsLocal(name) {
			return fmt.Errorf("unsafe path %q", h.Name)
		}
		// The link check below reads names as text, which is only right when
		// no folder on the way is itself a link.
		for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
			if links[dir] {
				return fmt.Errorf("unsafe path %q: it goes through the link %q", h.Name, dir)
			}
		}
		if err := makeDirs(root, filepath.Dir(name)); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = makeDirs(root, name)
		case tar.TypeReg:
			err = writeFile(root, name, tr, os.FileMode(h.Mode)&0o755|0o600)
		case tar.TypeSymlink:
			if filepath.IsAbs(h.Linkname) || !filepath.IsLocal(filepath.Join(filepath.Dir(name), h.Linkname)) {
				return fmt.Errorf("unsafe link %q", h.Name)
			}
			// The parent was made through root, so it is a real place inside dest.
			err = os.Symlink(h.Linkname, filepath.Join(dest, name))
			links[name] = true
		default:
			err = fmt.Errorf("%q is a kind of entry that is not expected", h.Name)
		}
		if err != nil {
			return err
		}
	}
}

func makeDirs(root *os.Root, dir string) error {
	if dir == "." {
		return nil
	}
	done := ""
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
		done = filepath.Join(done, part)
		if err := root.Mkdir(done, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return nil
}

func writeFile(root *os.Root, name string, r io.Reader, mode os.FileMode) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}

// Tail keeps the end of what a program printed, for error messages.
type Tail struct {
	Max int
	buf []byte
}

func (t *Tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.Max {
		t.buf = t.buf[len(t.buf)-t.Max:]
	}
	return len(p), nil
}

// String is all that was kept.
func (t *Tail) String() string { return string(t.buf) }

// LastLine is the last line with text in it.
func (t *Tail) LastLine() string {
	lines := strings.Split(string(t.buf), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}
