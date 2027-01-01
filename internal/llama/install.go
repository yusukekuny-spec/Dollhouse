// Package llama installs and runs llama.cpp, the program that does the actual
// thinking for GGUF models. Saya decides how it is run.
package llama

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/choose"
	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/machine"
)

// Version is fixed, and so is the fingerprint of every file below. It runs both
// Qwen 4 (from b12969) and Muse Glimmer 1.5 (pictures from b13489).
const Version = "b13718"

const releases = "https://github.com/ggml-org/llama.cpp/releases/download/" + Version + "/"

// Piece is one file of an installation.
type Piece struct {
	URL    string
	Size   uint64
	SHA256 string
}

func (p Piece) file() string { return p.URL[strings.LastIndex(p.URL, "/")+1:] }

// Build is llama.cpp made for one kind of hardware.
type Build struct {
	ID     string
	Name   string
	Arch   string
	Pieces []Piece // the program first, then libraries it needs
}

func (b Build) Size() uint64 {
	var n uint64
	for _, p := range b.Pieces {
		n += p.Size
	}
	return n
}

const pypi = "https://files.pythonhosted.org/packages/"

// Builds are all the builds Saya can install. NVIDIA's own libraries are
// not in llama.cpp's Linux files, so they come from NVIDIA's packages on PyPI.
var Builds = []Build{
	{"cuda13", "NVIDIA CUDA 13", "amd64", []Piece{
		{releases + "llama-b13718-bin-ubuntu-cuda-13.5-x64.tar.gz", 227636349, "1bb9605c179a7833c8fb1ae0904bb828df5b2dfb22ac2fd86b1d70c9d63367de"},
		{pypi + "88/50/3e587a53bc63b696945a9d40b61c30d4bf96d811883fd84f0b745a3981ce/nvidia_cuda_runtime-13.5.76-py3-none-manylinux2014_x86_64.manylinux_2_17_x86_64.whl", 2510506, "9b23c3a1cfd00e47ab730c5f74c5ae75521feb803bf4e65b7870e8b6bbff5f13"},
		{pypi + "04/00/2e4c5fea10635a4c722f5d6e6b854ab6846ece521c0f78c6fe873a84e937/nvidia_cublas-13.11.0.59-py3-none-manylinux1_x86_64.manylinux_2_5_x86_64.whl", 401110711, "f174229685d908a1c98313d1ac6c9acb7e5072d6c8c3830c237deb8ea3789ad8"},
	}},
	{"cuda12", "NVIDIA CUDA 12", "amd64", []Piece{
		{releases + "llama-b13718-bin-ubuntu-cuda-12.8-x64.tar.gz", 244412626, "6b957dfd604038f21d3173ef71cf99f723b7f87168b056dab8a62518e65ee7f7"},
		{pypi + "bc/46/a92db19b8309581092a3add7e6fceb4c301a3fd233969856a8cbf042cd3c/nvidia_cuda_runtime_cu12-12.9.79-py3-none-manylinux2014_x86_64.manylinux_2_17_x86_64.whl", 3493179, "25bba2dfb01d48a9b59ca474a1ac43c6ebf7011f1b0b8cc44f54eb6ac48a96c3"},
		{pypi + "7b/ea/9b6c36aef90766eebb4763aded157039e797ae9789c9c216e960d1d3cd47/nvidia_cublas_cu12-12.9.3.13-py3-none-manylinux_2_27_x86_64.whl", 581217458, "d7d51055f161b317c7105ddaae90e71eda059026074ffef93cf7cde2886bfe72"},
	}},
	{"vulkan", "Vulkan", "amd64", []Piece{
		{releases + "llama-b13718-bin-ubuntu-vulkan-x64.tar.gz", 29525458, "9ca5934106f32a8ddaf6d73553c91fae6402bb880bc48e373e087f0de7037a81"},
	}},
	{"cpu", "Processor only", "amd64", []Piece{
		{releases + "llama-b13718-bin-ubuntu-x64.tar.gz", 24831735, "0aeb71e7a2227da4e52ce64b9af50a5eb7d232730f846cd3d586392cbd50e0ff"},
	}},
	{"vulkan-arm", "Vulkan", "arm64", []Piece{
		{releases + "llama-b13718-bin-ubuntu-vulkan-arm64.tar.gz", 24955973, "518447a5f2f35ebe0435269cf0ef2d04dc4113c653fc04afe138370775f4fe18"},
	}},
	{"cpu-arm", "Processor only", "arm64", []Piece{
		{releases + "llama-b13718-bin-ubuntu-arm64.tar.gz", 20265659, "1c5379eb3ff660da4472248c08b17ea96bba4b433c4350ce69fe2aa017d7891b"},
	}},
}

func BuildByID(id string) (Build, bool) {
	i := slices.IndexFunc(Builds, func(b Build) bool { return b.ID == id })
	if i < 0 {
		return Build{}, false
	}
	return Builds[i], true
}

// Suitable lists the builds worth trying on a computer, best guess first. With
// more than one, tuning measures which is really faster.
func Suitable(m machine.Machine) []string {
	suffix := ""
	if m.OS.Arch == "arm64" {
		suffix = "-arm"
	}
	var nvidia, other bool
	cuda := ""
	for _, c := range m.Cards {
		if c.Problem != "" {
			continue
		}
		if c.Vendor != machine.NVIDIA {
			other = true
			continue
		}
		nvidia = true
		// CUDA 13 dropped the GTX 10 and V100 generations and needs a 580 driver.
		major, _ := strconv.Atoi(strings.SplitN(c.Driver, ".", 2)[0])
		switch gen := choose.CUDA(c); {
		case m.OS.Arch != "amd64":
		case major >= 580 && gen >= 7.5 && cuda != "cuda12":
			cuda = "cuda13"
		case major >= 525 || major == 0:
			cuda = "cuda12"
		}
	}
	switch {
	case cuda != "" && !other:
		return []string{cuda, "vulkan"}
	case nvidia || other: // Vulkan can use cards of different makers together
		out := []string{"vulkan" + suffix}
		if cuda != "" {
			out = []string{cuda, "vulkan"}
		}
		return out
	}
	return []string{"cpu" + suffix}
}

// Runtime is the folder with the installed builds.
type Runtime struct{ Dir string }

// Folder is where a build is, or would be.
func (r Runtime) Folder(build string) string { return filepath.Join(r.Dir, Version, build) }

func (r Runtime) Program(build string) string { return filepath.Join(r.Folder(build), "llama-server") }

func (r Runtime) Installed(build string) bool {
	st, err := os.Stat(r.Program(build))
	return err == nil && st.Mode().IsRegular()
}

// aside is where a build that does not run here waits.
func (r Runtime) aside(build string) string { return r.Folder(build) + ".unusable" }

// SetAside moves a build that does not run here out of the way, so that it no
// longer counts as installed. Restore brings it back without a new download.
func (r Runtime) SetAside(build string) error {
	os.RemoveAll(r.aside(build))
	return os.Rename(r.Folder(build), r.aside(build))
}

// Restore puts a build back that was set aside, to be tried again.
func (r Runtime) Restore(build string) bool {
	if r.Installed(build) {
		return false
	}
	if _, err := os.Stat(r.aside(build)); err != nil {
		return false
	}
	os.RemoveAll(r.Folder(build))
	return os.Rename(r.aside(build), r.Folder(build)) == nil
}

// Install puts a build in place. from is a folder that already holds the files,
// or empty to download them. progress gets the bytes done so far.
func (r Runtime) Install(ctx context.Context, b Build, from string, progress func(done uint64)) error {
	if r.Installed(b.ID) {
		return nil
	}
	dest := r.Folder(b.ID)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fault.Sort(err)
	}
	r.tidy(b)
	work, err := os.MkdirTemp(filepath.Dir(dest), ".incoming-")
	if err != nil {
		return fault.Sort(err)
	}
	defer os.RemoveAll(work)
	tree := filepath.Join(work, "tree")
	var before uint64
	for i, p := range b.Pieces {
		// Each piece is downloaded beside the build's folder, not into work:
		// work is removed whenever Install fails, and with it the .part file
		// that the next try would carry on from.
		file := filepath.Join(filepath.Dir(dest), ".download-"+b.ID+"-"+p.file())
		if from != "" {
			err = adapter.CopyVerified(filepath.Join(from, p.file()), file, p.SHA256)
		} else {
			err = Fetch(ctx, p.URL, file, p.Size, p.SHA256, func(n uint64) { progress(before + n) })
		}
		if err != nil {
			return fmt.Errorf("%s: %w", p.file(), err)
		}
		if i == 0 {
			err = adapter.Untar(file, tree)
			if inner, _ := filepath.Glob(filepath.Join(tree, "*", "llama-server")); err == nil && len(inner) == 1 {
				tree = filepath.Dir(inner[0])
			}
		} else {
			err = libraries(file, tree)
		}
		if err != nil {
			return fmt.Errorf("%s could not be unpacked: %w", p.file(), fault.Sort(err))
		}
		os.Remove(file)
		os.Remove(file + ".part")
		before += p.Size
		progress(before)
	}
	if _, err := os.Stat(filepath.Join(tree, "llama-server")); err != nil {
		return errors.New("the download has no llama-server in it")
	}
	return fault.Sort(os.Rename(tree, dest))
}

// Abandoned is how long a piece of another build may lie untouched before it
// counts as given up. A setup installs its builds one after the other, so the
// piece of a build that failed must outlive the install of the next one, or
// the next setup would start that build again from zero. It is a variable for
// tests.
var Abandoned = 7 * 24 * time.Hour

// tidy removes pieces that no install will carry on from: those of another
// version of llama.cpp or of a file no build has now, at once, and those of
// another build once they are Abandoned.
func (r Runtime) tidy(b Build) {
	mine, known := map[string]bool{}, map[string]bool{}
	for _, p := range b.Pieces {
		mine[".download-"+b.ID+"-"+p.file()] = true
	}
	for _, o := range Builds {
		for _, p := range o.Pieces {
			known[".download-"+o.ID+"-"+p.file()] = true
		}
	}
	versions, _ := os.ReadDir(r.Dir)
	for _, v := range versions {
		here := v.Name() == Version
		if !v.IsDir() {
			continue
		}
		Tidy(filepath.Join(r.Dir, v.Name()), func(name string, age time.Duration) bool {
			return here && (mine[name] || known[name] && age < Abandoned)
		})
	}
}

// Tidy removes the leftovers of installs in dir: each piece (.download-*, with
// its .part) that keep does not want, and .incoming-* folders that an install
// which never finished left more than an hour ago. keep gets the piece's name
// without .part and how long it has been untouched.
func Tidy(dir string, keep func(name string, age time.Duration) bool) {
	list, _ := os.ReadDir(dir)
	for _, f := range list {
		info, err := f.Info()
		if err != nil {
			continue
		}
		age := time.Since(info.ModTime())
		switch name := f.Name(); {
		case strings.HasPrefix(name, ".download-") && !f.IsDir():
			if !keep(strings.TrimSuffix(name, ".part"), age) {
				os.Remove(filepath.Join(dir, name))
			}
		case strings.HasPrefix(name, ".incoming-") && f.IsDir() && age > time.Hour:
			os.RemoveAll(filepath.Join(dir, name))
		}
	}
}

// libraries takes the shared libraries out of a Python package.
func libraries(file, dest string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		name := filepath.Base(f.Name)
		if !f.Mode().IsRegular() || !strings.HasPrefix(name, "lib") || !strings.Contains(name, ".so") {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(filepath.Join(dest, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
		if err == nil {
			_, err = io.Copy(out, in)
			err = errors.Join(err, out.Close())
		}
		in.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

// These are variables so that tests need not wait.
var (
	// stallAfter is how long a download may bring nothing before it is tried again.
	stallAfter = time.Minute
	// retryWait is the pause before another try, after tries that brought nothing.
	retryWait = func(idle int) time.Duration { return time.Duration(idle*idle) * time.Second }
)

// mostIdle is how many tries in a row may bring nothing before a download gives up.
const mostIdle = 6

// Fetch downloads a file, carries on where an earlier try stopped, and keeps it
// only if its fingerprint is right. A try that brought more of the file does
// not count against the limit, so a long download over a line that keeps
// dropping still finishes. A size of 0 means that the size is not known; it is
// then taken from the server's answer.
func Fetch(ctx context.Context, url, dest string, size uint64, sha string, progress func(done uint64)) error {
	part := dest + ".part"
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fault.Sort(err)
	}
	var last error
	for idle := 0; idle < mostIdle; {
		if last != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(retryWait(idle + 1)):
			}
		}
		before := partSize(part)
		var again bool
		if again, last = fetchOnce(ctx, url, part, size, progress); last == nil {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !again {
			return last
		}
		if partSize(part) > before {
			idle = 0
		} else {
			idle++
		}
	}
	if last != nil {
		return last
	}
	f, err := os.Open(part)
	if err != nil {
		return fault.Sort(err)
	}
	sum := sha256.New()
	_, err = io.Copy(sum, readerWith(ctx, f))
	f.Close()
	if err != nil {
		return fault.Sort(err)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != sha {
		os.Remove(part)
		return fault.Newf(fault.Fingerprint, "the downloaded file %s is not the expected one, so it was thrown away", filepath.Base(dest))
	}
	return fault.Sort(os.Rename(part, dest))
}

func partSize(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.Size()
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func readerWith(ctx context.Context, r io.Reader) io.Reader { return ctxReader{ctx, r} }

func fetchOnce(ctx context.Context, url, part string, size uint64, progress func(uint64)) (again bool, err error) {
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return false, fault.Sort(err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return false, fault.Sort(err)
	}
	have := uint64(st.Size())
	if size > 0 && have == size {
		progress(have)
		return false, nil
	}
	if size > 0 && have > size {
		if err := f.Truncate(0); err != nil {
			return false, err
		}
		have = 0
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(stallAfter, func() { cancel(fmt.Errorf("no data came for %.0f seconds", stallAfter.Seconds())) })
	defer stalled.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return true, fault.Newf(fault.Network, "the download failed: %w", errors.Join(err, context.Cause(ctx)))
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable && size == 0 && have > 0:
		// Nothing is left to send, so the file is complete. Its fingerprint
		// is checked next, and a wrong one starts it again from the beginning.
		progress(have)
		return false, nil
	case resp.StatusCode == http.StatusOK && !theFile(resp, size):
		// A network's sign-in page or a proxy's error page: what was
		// downloaded so far is kept for the next try.
		return true, fault.Newf(fault.Network, "the download failed: %s answered with something other than the file (%s), as a network that wants a sign-in does", req.URL.Host, cmp.Or(resp.Header.Get("Content-Type"), "of unknown type"))
	case resp.StatusCode == http.StatusOK && have > 0: // the server starts from the beginning
		if err := f.Truncate(0); err != nil {
			return false, err
		}
		have = 0
		fallthrough
	case resp.StatusCode == http.StatusOK, resp.StatusCode == http.StatusPartialContent:
		if size == 0 && resp.ContentLength > 0 {
			size = have + uint64(resp.ContentLength)
		}
	default:
		return resp.StatusCode >= 500 || resp.StatusCode == 429, fault.Newf(fault.Network, "the download failed: %s answered %s", req.URL.Host, resp.Status)
	}
	buf := make([]byte, 1<<20)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			stalled.Reset(stallAfter)
			if _, werr := f.Write(buf[:n]); werr != nil {
				return false, fault.Sort(werr) // for example a full drive
			}
			have += uint64(n)
			progress(have)
		}
		if err == io.EOF {
			if size > 0 && have != size {
				return true, fault.Newf(fault.Network, "the download ended too early")
			}
			return false, nil
		}
		if err != nil {
			return true, fault.Newf(fault.Network, "the download stopped: %w", errors.Join(err, context.Cause(ctx)))
		}
	}
}

// theFile says whether a whole answer may be the file asked for: not a web
// page, and of the file's size where both sizes are known.
func theFile(resp *http.Response, size uint64) bool {
	if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/html") {
		return false
	}
	return size == 0 || resp.ContentLength < 0 || uint64(resp.ContentLength) == size
}

// Device is a graphics card as llama.cpp sees it.
type Device struct {
	ID    string `json:"id"` // "CUDA0"
	Name  string `json:"name"`
	Total int    `json:"total"` // MiB
	Free  int    `json:"free"`
}

var deviceLine = regexp.MustCompile(`^\s+(\w+): (.+) \((\d+) MiB, (\d+) MiB free\)`)

func parseDevices(out string) []Device {
	list := []Device{}
	for _, line := range strings.Split(out, "\n") {
		if m := deviceLine.FindStringSubmatch(line); m != nil {
			total, _ := strconv.Atoi(m[3])
			free, _ := strconv.Atoi(m[4])
			list = append(list, Device{m[1], m[2], total, free})
		}
	}
	return list
}

// Devices asks a build which cards it can use, and how much memory is free now.
func (r Runtime) Devices(ctx context.Context, build string) ([]Device, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.Program(build), "--list-devices")
	cmd.Env = environment()
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		tail := adapter.Tail{Max: 2000}
		tail.Write(out)
		return nil, fault.Newf(fault.Engine, "llama.cpp (%s) does not run here: %s", build, strings.TrimSpace(tail.LastLine()+" "+err.Error()))
	}
	list := parseDevices(string(out))
	if strings.HasPrefix(build, "vulkan") && len(list) == 0 {
		// Without the Vulkan loader or driver, llama.cpp quietly falls back to the processor.
		const say = "The Vulkan driver is missing. Install your card's Vulkan driver and the Vulkan loader (on Arch and CachyOS: vulkan-radeon, vulkan-intel or nvidia-utils, plus vulkan-icd-loader; on Debian, Ubuntu and Fedora: mesa-vulkan-drivers)."
		return nil, fault.Say(fault.Tools, say, fmt.Errorf("llama.cpp (%s) finds no graphics card: %s", build, strings.TrimSuffix(say, ".")))
	}
	return list, nil
}

// environment leaves out the user's own llama.cpp and Vulkan settings, such as
// GGML_VK_VISIBLE_DEVICES, which would silently change what Saya measured.
func environment() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "LLAMA_") && !strings.HasPrefix(kv, "GGML_VK_") {
			env = append(env, kv)
		}
	}
	return append(env, "CUDA_DEVICE_ORDER=PCI_BUS_ID", "LC_ALL=C.UTF-8")
}
