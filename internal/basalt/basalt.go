// Package basalt installs and runs Basalt (NVIDIA) and its sister Caldera (AMD
// Radeon). They are much faster than llama.cpp for the models they know, but
// only run on newer cards and need the model as a .basalt pack.
package basalt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/choose"
	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
	"dollhouse/engine/internal/pin"
)

const (
	Basalt  = "basalt"
	Caldera = "caldera"

	rocmVersion = "10.2.0"
	uvVersion   = "0.11.32"
)

// Name is how the engine is called on screen.
func Name(id string) string {
	return map[string]string{Basalt: "Basalt", Caldera: "Caldera"}[id]
}

// Version is the version in use, which is part of what a tuning result
// depends on. Caldera has no releases, so its version is a commit.
func (r Runtime) Version(id string) string {
	switch id {
	case Basalt:
		return r.Pins.Get(pin.Basalt).Version
	case Caldera:
		return r.commit()[:7]
	}
	return ""
}

func (r Runtime) commit() string { return r.Pins.Get(pin.Caldera).Version }

// archive is Basalt's file for a kind of processor.
func (r Runtime) archive(arch string) llama.Piece {
	if p := r.Pins.Get(pin.Basalt).Files[arch]; len(p) > 0 {
		return p[0]
	}
	return llama.Piece{}
}

const (
	uvs   = "https://github.com/astral-sh/uv/releases/download/" + uvVersion + "/uv-"
	rocms = "https://stable.repo.amd.com/rocm/core/tarball/therock-dist-linux-"
)

// uv brings the Python that both servers are written in, without touching the system's own.
var uv = map[string]llama.Piece{
	"amd64": {URL: uvs + "x86_64-unknown-linux-gnu.tar.gz", Size: 26296576, SHA256: "aab924fd522efd06f1c5f3b93a243864fc453132c94b2dc49f1371b528a4b967"},
	"arm64": {URL: uvs + "aarch64-unknown-linux-gnu.tar.gz", Size: 24555223, SHA256: "4d4fa08d95b06642e5800df6a22bd71455f23f988269e18da2847971d8c0bf31"},
}

// rocm is AMD's compiler and libraries, which Caldera is built with.
var rocm = map[string]llama.Piece{
	"gfx103": {URL: rocms + "gfx103X-all-" + rocmVersion + ".tar.gz", Size: 2906702786, SHA256: "e4464ed2161ff9e506fca5b090e93d0602b488866c94f292858aace34d9ba6ee"},
	"gfx110": {URL: rocms + "gfx110X-all-" + rocmVersion + ".tar.gz", Size: 2845535074, SHA256: "b44d68543cd33d4fa85ecbb386c1ef56177508f7fb3e9feb63857db37e4f4fca"},
	"gfx115": {URL: rocms + "gfx1151-" + rocmVersion + ".tar.gz", Size: 2161040469, SHA256: "3bc04f04dd07a1efe06ede8f52432000f3558b02f5195d980392d2c44bfc8572"},
	"gfx120": {URL: rocms + "gfx120X-all-" + rocmVersion + ".tar.gz", Size: 2786162881, SHA256: "cf75ca37886dcd9004fa6b37da41cff34e1b0c865a477ccb76a35c553c48f31d"},
}

// calderaArchs are the chips Caldera is made for. Of the graphics built into
// processors only the Ryzen AI Max is fast enough to be worth it.
var calderaArchs = []string{"gfx1030", "gfx1031", "gfx1032", "gfx1100", "gfx1101", "gfx1102", "gfx1151", "gfx1200", "gfx1201"}

// Choice is the engine that fits a computer.
type Choice struct {
	Engine string // "" when neither fits
	Card   int    // position in Machine.Cards
	Chip   string // "gfx1100"
	Why    string // why neither fits
}

// Choose finds the card that Basalt or Caldera can use: a real card before
// graphics built into the processor, whose memory includes system memory, and
// then the largest.
func Choose(m machine.Machine) Choice {
	best := Choice{Card: -1, Why: "Basalt and Caldera need a graphics card."}
	for i, c := range m.Cards {
		engine, why := fits(m, c)
		if engine == "" {
			if best.Engine == "" && (!c.Integrated || best.Card < 0) {
				best.Why = why
			}
			continue
		}
		if best.Engine == "" {
			best = Choice{Engine: engine, Card: i, Chip: c.Arch}
			continue
		}
		if b := m.Cards[best.Card]; (b.Integrated && !c.Integrated) || (b.Integrated == c.Integrated && c.Memory > b.Memory) {
			best = Choice{Engine: engine, Card: i, Chip: c.Arch}
		}
	}
	return best
}

func fits(m machine.Machine, c machine.Card) (engine, why string) {
	if c.Problem != "" {
		return "", c.Problem
	}
	switch c.Vendor {
	case machine.NVIDIA:
		major, _ := strconv.Atoi(strings.SplitN(c.Driver, ".", 2)[0])
		switch gen := choose.CUDA(c); {
		case gen != 12 && gen != 12.1:
			return "", "Basalt needs an NVIDIA card of the Blackwell generation, such as the RTX 50 series."
		case c.Partitioned:
			return "", "Basalt cannot use a card that is split into parts (MIG)."
		case major < 580:
			return "", "Basalt needs NVIDIA driver 580 or newer. This computer has " + c.Driver + "."
		case m.OS.Arch == "amd64" && !m.CPU.AVX2:
			return "", "Basalt needs a processor with AVX2."
		case !atLeast(m.OS.Glibc, 2, 38):
			return "", "Basalt needs a newer Linux (glibc 2.38)."
		}
		return Basalt, ""
	case machine.AMD:
		switch {
		case !slices.Contains(calderaArchs, c.Arch):
			return "", "Caldera needs a Radeon RX 6000, 7000 or 9000 card, or a Ryzen AI Max."
		case m.OS.Arch != "amd64" || !m.CPU.AVX2:
			return "", "Caldera needs an Intel or AMD processor with AVX2."
		}
		return Caldera, ""
	}
	return "", "Basalt and Caldera only run on NVIDIA and AMD cards."
}

// Refuses says why an engine cannot run a kind of model on a chip, or nothing.
func (c Choice) Refuses(m library.Model) string {
	switch {
	case c.Engine == "":
		return c.Why
	case c.Engine == Caldera && strings.HasPrefix(c.Chip, "gfx103") && m.Info.Arch == "qwen4exp":
		return "Caldera cannot run Qwen 4 on the Radeon RX 6000 series"
	case c.Engine == Caldera && m.Info.Arch != "qwen4exp" && m.Info.Arch != "museglimmer":
		return "Saya builds Caldera for Qwen 4 and Muse Glimmer only"
	}
	return ""
}

func atLeast(version string, major, minor int) bool {
	var a, b int
	fmt.Sscanf(version, "%d.%d", &a, &b)
	return a > major || (a == major && b >= minor)
}

// Runtime is the folder with the installed engines.
type Runtime struct {
	Dir string
	// Libraries holds NVIDIA's cuBLAS 13, which llama.cpp's CUDA 13 build brings.
	Libraries string
	// LibrariesFrom, when set, says where they are now instead: the folder
	// changes when llama.cpp is updated.
	LibrariesFrom func() string
	// Pins says which versions are in use, nil for those Saya was made with.
	Pins *pin.Active
	// Program is the file that may carry a ready Caldera, by default this program.
	Program string
}

// Folder is where an engine is, or would be.
func (r Runtime) Folder(id string) string {
	return filepath.Join(r.Dir, id+"-"+r.Version(id))
}
func (r Runtime) cublas() string {
	if r.LibrariesFrom != nil {
		return r.LibrariesFrom()
	}
	return r.Libraries
}
func (r Runtime) rocm() string            { return filepath.Join(r.Dir, "rocm-"+rocmVersion) }
func (r Runtime) uv() string              { return filepath.Join(r.Dir, "uv-"+uvVersion) }
func (r Runtime) marker(id string) string { return filepath.Join(r.Folder(id), "saya-ready") }

// Installed is true once the engine has proven that it runs here, on this
// chip: Caldera is built for one chip, so another card needs it again. A
// Caldera set up before Saya noted the chip counts as made for this one;
// Adopt notes it then.
func (r Runtime) Installed(id, chip string) bool {
	b, err := os.ReadFile(r.marker(id))
	if id == "" || err != nil {
		return false
	}
	made := strings.TrimSpace(string(b))
	return id != Caldera || made == "" || made == chip
}

// Adopt notes the chip that an install from before Saya noted it is for:
// until then Saya only set up Caldera and AMD's libraries for the card it
// used, so they are taken to be for the chip it runs on now. Later card
// changes are then seen.
func (r Runtime) Adopt(id, chip string) {
	if id != Caldera || chip == "" {
		return
	}
	if b, err := os.ReadFile(r.marker(id)); err == nil && len(bytes.TrimSpace(b)) == 0 {
		os.WriteFile(r.marker(id), []byte(chip+"\n"), 0o644)
	}
	if _, err := os.Stat(r.rocm()); err == nil && r.rocmFamily() == "" {
		os.WriteFile(r.rocmStamp(), []byte(family(chip)+"\n"), 0o644)
	}
}

// rocmStamp is the file that says for which chips AMD's libraries are.
func (r Runtime) rocmStamp() string { return filepath.Join(r.rocm(), "saya-chips") }

// rocmFamily is the family of chips AMD's libraries in place are for, or
// empty when there are none, or none noted.
func (r Runtime) rocmFamily() string {
	b, _ := os.ReadFile(r.rocmStamp())
	return strings.TrimSpace(string(b))
}

// Size is how much Install downloads.
func (r Runtime) Size(id string, m machine.Machine, card int) uint64 {
	n := uv[m.OS.Arch].Size
	if id == Basalt {
		return n + r.archive(m.OS.Arch).Size
	}
	return n + rocm[family(m.Cards[card].Arch)].Size
}

func family(arch string) string { return arch[:min(6, len(arch))] }

// Install puts an engine in place and checks that it runs. say gets the step
// and the bytes downloaded so far.
func (r Runtime) Install(ctx context.Context, id string, m machine.Machine, card int, from, logFile string, say func(step string, done uint64)) error {
	if r.Installed(id, m.Cards[card].Arch) {
		return nil
	}
	os.MkdirAll(filepath.Dir(logFile), 0o755)
	log, err := os.Create(logFile)
	if err != nil {
		return fault.Sort(err)
	}
	defer log.Close()
	var before uint64
	bring := func(p llama.Piece, inner, dest, step string) error {
		defer func() { before += p.Size; say(step, before) }()
		if _, err := os.Stat(dest); err == nil {
			return nil
		}
		return unpack(ctx, p, from, inner, dest, func(n uint64) { say(step, before+n) })
	}
	if id == Caldera && !r.Carries(m.Cards[card].Arch) {
		// It is built here, so the tools must be there before anything is downloaded.
		if err := buildTools(m.OS, r.Folder(id)); err != nil {
			return err
		}
	}
	if id == Basalt {
		// Without NVIDIA's libraries its check would fail, and Basalt would
		// count as not running here when only a download is missing.
		if err := r.libraries(m.OS.Arch); err != nil {
			return err
		}
	}
	if err := bring(uv[m.OS.Arch], "uv", r.uv(), "Getting Python"); err != nil {
		return err
	}
	dir := r.Folder(id)
	switch id {
	case Basalt:
		if err := bring(r.archive(m.OS.Arch), "bin", dir, "Getting Basalt"); err != nil {
			return err
		}
		say("Setting up Basalt", before)
		if err := r.run(ctx, log, dir, nil, "uv", "sync", "--frozen", "--python", "3.13"); err != nil {
			return fault.Or(err, fault.Network) // it gets Basalt's Python packages
		}
	case Caldera:
		arch := m.Cards[card].Arch
		if had := r.rocmFamily(); had != "" && had != family(arch) {
			os.RemoveAll(r.rocm()) // AMD's libraries for the chips of another card
		}
		if err := bring(rocm[family(arch)], "lib", r.rocm(), "Getting AMD's libraries"); err != nil {
			return err
		}
		if err := os.WriteFile(r.rocmStamp(), []byte(family(arch)+"\n"), 0o644); err != nil {
			return fault.Sort(err)
		}
		found, err := r.bundled(dir, arch)
		if err != nil {
			return fault.Sort(err)
		}
		if found {
			say("Setting up Caldera", before)
			err = r.python(ctx, log, dir)
		} else {
			err = r.build(ctx, log, dir, arch, func(step string) { say(step, before) })
		}
		if err != nil {
			return err
		}
	}
	say("Checking "+Name(id), before)
	if err := r.check(ctx, id, device(id, m.Cards[card])); err != nil {
		return err
	}
	return fault.Sort(os.WriteFile(r.marker(id), []byte(m.Cards[card].Arch+"\n"), 0o644))
}

// libraries says whether NVIDIA's cuBLAS 13, which Basalt needs, is in place.
// On Intel and AMD processors it comes with llama.cpp's CUDA 13 build, which
// setup installs first; on ARM the system's own CUDA brings it.
func (r Runtime) libraries(arch string) error {
	if arch != "amd64" {
		return nil
	}
	list, _ := os.ReadDir(r.cublas())
	if r.cublas() != "" && slices.ContainsFunc(list, func(f os.DirEntry) bool { return strings.HasPrefix(f.Name(), "libcublas.so.13") }) {
		return nil
	}
	return fault.Say(fault.Network, "Basalt is waiting for NVIDIA's libraries, which come with llama.cpp's CUDA 13 build. Check the internet connection, then press Try again. Saya also tries again at the next setup.",
		errors.New("Basalt is waiting for NVIDIA's cuBLAS 13, which comes with llama.cpp's CUDA 13 build and is not downloaded yet"))
}

// unpack puts the folder that holds "inner" at dest.
func unpack(ctx context.Context, p llama.Piece, from, inner, dest string, progress func(uint64)) error {
	base := p.URL[strings.LastIndex(p.URL, "/")+1:]
	file := filepath.Join(filepath.Dir(dest), base)
	os.MkdirAll(filepath.Dir(dest), 0o755)
	var err error
	if from != "" {
		err = adapter.CopyVerified(filepath.Join(from, base), file, p.SHA256)
	} else {
		err = llama.Fetch(ctx, p.URL, file, p.Size, p.SHA256, progress)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", base, err)
	}
	defer os.Remove(file)
	work := dest + ".incoming"
	os.RemoveAll(work)
	defer os.RemoveAll(work)
	os.MkdirAll(work, 0o755)
	// The system's tar, because AMD's archive holds links that a strict unpacker refuses.
	if out, err := exec.CommandContext(ctx, "tar", "-xzf", file, "-C", work, "--no-same-owner").CombinedOutput(); err != nil {
		return fault.Sort(fmt.Errorf("%s could not be unpacked: %s", base, bytes.TrimSpace(out)))
	}
	if _, err := os.Stat(filepath.Join(work, inner)); err == nil {
		return fault.Sort(os.Rename(work, dest))
	}
	if found, _ := filepath.Glob(filepath.Join(work, "*", inner)); len(found) == 1 {
		return fault.Sort(os.Rename(filepath.Dir(found[0]), dest))
	}
	return fmt.Errorf("%s does not hold what was expected", base)
}

var ninja = regexp.MustCompile(`^\[(\d+)/(\d+)\]`)

// lookPath finds a program. It is a variable for tests.
var lookPath = exec.LookPath

// buildTools checks for the programs that building Caldera needs from the
// system: git, unless the source is already there, and a C++ compiler.
func buildTools(o machine.OS, dir string) error {
	var missing []string
	if _, err := os.Stat(filepath.Join(dir, "scripts", "install.sh")); err != nil {
		if _, err := lookPath("git"); err != nil {
			missing = append(missing, "git")
		}
	}
	if !slices.ContainsFunc([]string{"c++", "g++", "clang++"}, func(p string) bool { _, err := lookPath(p); return err == nil }) {
		missing = append(missing, "a C++ compiler")
	}
	if len(missing) == 0 {
		return nil
	}
	what := strings.Join(missing, " and ")
	plain := "Saya has to build Caldera for your card, and that needs " + what + ". Install them with your system's package manager, then press Try again."
	if c := installCommand(o); c != "" {
		plain = "Saya has to build Caldera for your card, and that needs " + what + ". Install them with this command, then press Try again: " + c
	}
	return fault.Say(fault.Tools, plain, fmt.Errorf("building Caldera needs %s, and this computer does not have it", what))
}

// installCommand is how this Linux installs git and a compiler, from /etc/os-release.
func installCommand(o machine.OS) string {
	kind := " " + o.ID + " " + o.Like + " "
	switch {
	case strings.Contains(kind, " arch "):
		return "sudo pacman -S --needed git base-devel"
	case strings.Contains(kind, " ubuntu "), strings.Contains(kind, " debian "):
		return "sudo apt install git build-essential"
	}
	return ""
}

// build compiles Caldera for one chip, because its makers only publish the source.
func (r Runtime) build(ctx context.Context, log *os.File, dir, arch string, say func(string)) error {
	if _, err := exec.LookPath("git"); err != nil {
		return errors.New("git is needed to get Caldera. Install it with your system's package manager and try again")
	}
	say("Getting Caldera")
	if _, err := os.Stat(filepath.Join(dir, "scripts", "install.sh")); err != nil {
		os.RemoveAll(dir)
		os.MkdirAll(dir, 0o755)
		// A commit's name is the fingerprint of everything in it, so git itself checks the source.
		for _, a := range [][]string{{"init", "-q"}, {"fetch", "-q", "--depth", "1", "https://github.com/yassinsolim/caldera", r.commit()}, {"checkout", "-q", "FETCH_HEAD"}} {
			if err := r.run(ctx, log, dir, nil, "git", a...); err != nil {
				return fault.Or(err, fault.Network)
			}
		}
	}
	say("Getting the build tools")
	tools := filepath.Join(r.Dir, "build-tools")
	for _, a := range [][]string{
		{"venv", "-q", "--allow-existing", "--python", "3.13", tools},
		{"pip", "install", "-q", "--python", filepath.Join(tools, "bin", "python"), "cmake==4.5.1", "ninja==1.13.2"},
	} {
		if err := r.run(ctx, log, dir, nil, "uv", a...); err != nil {
			return fault.Or(err, fault.Network)
		}
	}
	if err := r.python(ctx, log, dir); err != nil {
		return err
	}
	say("Building Caldera for your card")
	// The tools are there, so a failed build means that Caldera does not build for this card.
	return fault.Or(r.run(ctx, log, dir, func(line string) {
		if m := ninja.FindStringSubmatch(line); m != nil {
			say("Building Caldera for your card, " + m[1] + " of " + m[2])
		}
	}, "./scripts/install.sh", "--arch", arch, "--models", "qwen4exp;museglimmer", "--skip-doctor"), fault.Engine)
}

// python gives Caldera's server the Python packages it needs.
func (r Runtime) python(ctx context.Context, log *os.File, dir string) error {
	// Both steps download: Python itself, then the packages.
	if err := r.run(ctx, log, dir, nil, "uv", "venv", "-q", "--allow-existing", "--python", "3.13", filepath.Join(dir, ".venv")); err != nil {
		return fault.Or(err, fault.Network)
	}
	return fault.Or(r.run(ctx, log, dir, nil, "uv", "pip", "install", "-q", "--python", filepath.Join(dir, ".venv", "bin", "python"), "-r", "requirements.txt"), fault.Network)
}

// run runs one installation step and keeps what it says in the log.
func (r Runtime) run(ctx context.Context, log *os.File, dir string, watch func(string), program string, args ...string) error {
	name := program
	if program == "uv" {
		program = filepath.Join(r.uv(), "uv")
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir, cmd.WaitDelay = dir, 5*time.Second
	cmd.Env = append(os.Environ(), "UV_CACHE_DIR="+filepath.Join(r.Dir, "uv-cache"), "UV_PYTHON_INSTALL_DIR="+filepath.Join(r.Dir, "python"),
		"UV_PYTHON_PREFERENCE=only-managed", "UV_NO_CONFIG=1", "GIT_TERMINAL_PROMPT=0", "ROCM_PATH="+r.rocm(), "NINJA_STATUS=[%f/%t] ",
		"CMAKE_BUILD_PARALLEL_LEVEL="+strconv.Itoa(max(1, min(runtime.NumCPU(), spareGiB()/2))),
		"PATH="+filepath.Join(r.Dir, "build-tools", "bin")+":"+r.uv()+":"+os.Getenv("PATH"))
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) } // with everything it started
	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	err = llama.StartTied(cmd)
	pw.Close()
	if err != nil {
		pr.Close()
		return err
	}
	tail := adapter.Tail{Max: 4000}
	s := bufio.NewScanner(pr)
	s.Buffer(make([]byte, 64<<10), 4<<20)
	for s.Scan() {
		fmt.Fprintln(log, s.Text())
		tail.Write(append(bytes.Clone(s.Bytes()), '\n'))
		if watch != nil {
			watch(s.Text())
		}
	}
	pr.Close()
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := fmt.Errorf("%s failed: %s (details in %s)", filepath.Base(name), strings.TrimSpace(tail.LastLine()), log.Name())
		if c := fault.FromText(tail.String()); c != "" {
			return fault.New(c, err)
		}
		return err
	}
	return nil
}

// spareGiB keeps the build from using more memory than there is.
func spareGiB() int {
	b, _ := os.ReadFile("/proc/meminfo")
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "MemAvailable:" {
			n, _ := strconv.Atoi(f[1])
			return n >> 20
		}
	}
	return 8
}

// device is the number of the card that the engine is started with: for
// Caldera, ROCm's number, because ROCm is then shown only that card.
func device(id string, c machine.Card) int {
	if id == Caldera && c.ROCm >= 0 {
		return c.ROCm
	}
	return max(c.Index, 0)
}

// environment is the engine's own. For Caldera, ROCm sees only the chosen card,
// so that graphics built into the processor cannot be picked by mistake, and
// that card is then number 0.
func (r Runtime) environment(id string, device int) []string {
	var env []string
	for _, kv := range os.Environ() {
		pick := strings.HasPrefix(kv, "ROCR_VISIBLE_DEVICES=") || strings.HasPrefix(kv, "HIP_VISIBLE_DEVICES=") || strings.HasPrefix(kv, "GPU_DEVICE_ORDINAL=")
		if !strings.HasPrefix(kv, "BASALT_") && !strings.HasPrefix(kv, "LD_LIBRARY_PATH=") && !strings.HasPrefix(kv, "PYTHON") && !(id == Caldera && pick) {
			env = append(env, kv)
		}
	}
	if id == Caldera && device >= 0 {
		env = append(env, "ROCR_VISIBLE_DEVICES="+strconv.Itoa(device))
	}
	lib := r.cublas()
	if id == Caldera {
		lib = filepath.Join(r.rocm(), "lib")
	}
	if old := os.Getenv("LD_LIBRARY_PATH"); old != "" {
		lib += ":" + old
	}
	return append(env, "LD_LIBRARY_PATH="+lib, "CUDA_DEVICE_ORDER=PCI_BUS_ID", "LC_ALL=C.UTF-8")
}

// check asks the engine itself whether it can work here, before a large model is downloaded for it.
func (r Runtime) check(ctx context.Context, id string, device int) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	args := []string{"bin/basalt", "doctor", "--json"}
	if id == Caldera {
		args = []string{"bin/basalt-device"}
	}
	cmd := exec.CommandContext(ctx, filepath.Join(r.Folder(id), args[0]), args[1:]...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = r.Folder(id), r.environment(id, device), time.Second
	var errs bytes.Buffer
	cmd.Stderr = &errs
	out, err := cmd.Output()
	if id == Caldera {
		if err != nil {
			tail := adapter.Tail{Max: 2000}
			tail.Write(append(out, errs.Bytes()...))
			err = fmt.Errorf("Caldera does not run here: %s", strings.TrimSpace(tail.LastLine()+" "+err.Error()))
			if said := strings.ToLower(tail.String()); strings.Contains(said, "permission") || strings.Contains(said, "no devices") || strings.Contains(said, "nodevice") {
				// Most often the user may not open /dev/kfd or /dev/dri/renderD*.
				return fault.Say(fault.Permission, "This user may not use the graphics card. Add the user to the render and video groups with sudo usermod -aG render,video $USER, log out and back in, then press Try again.", err)
			}
			return fault.New(fault.Engine, err)
		}
		return nil
	}
	return fault.Or(verdict(out, err), fault.Engine)
}

// verdict reads Basalt's own report. Only what a model needs counts.
func verdict(out []byte, err error) error {
	var report struct {
		Checks []struct{ ID, Status, Message string }
	}
	if json.Unmarshal(out, &report) != nil || len(report.Checks) == 0 {
		return fmt.Errorf("Basalt does not run here: %v", err)
	}
	for _, c := range report.Checks {
		if c.Status == "fail" && c.ID != "port" && c.ID != "video" && c.ID != "ram" && c.ID != "disk" {
			return fmt.Errorf("Basalt does not run here: %s", c.Message)
		}
	}
	return nil
}

// Arguments are the server's options. reserve is memory promised to others, in MiB.
func Arguments(rec llama.Recipe, m library.Model, port, gpu, reserve int, keyFile string) []string {
	a := []string{"serve", "--model", m.Path, "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--alias", m.ID, "--api-key-file", keyFile,
		"--health-loading", "503", "--gpu", strconv.Itoa(gpu), "--max-context", strconv.Itoa(rec.Context)}
	add := func(s ...string) { a = append(a, s...) }
	if rec.Slots > 1 {
		add("--max-running", strconv.Itoa(rec.Slots))
	}
	switch {
	case rec.Cache != "":
		add("--kv", rec.Cache)
	case slices.Contains([]string{"qwen4exp", "museglimmer", "qwen35", "qwen35moe"}, m.Info.Arch):
		add("--kv", "int8") // half the memory of the default for the same answers
	}
	switch rec.Draft {
	case "", llama.DraftOwn:
	case "off":
		add("--spec", "0")
	default:
		add("--drafter", rec.Draft)
	}
	if rec.DraftN > 0 {
		add("--spec", strconv.Itoa(rec.DraftN))
	}
	if margin := rec.Margin; margin > 0 || reserve > 0 {
		if margin == 0 {
			margin = 1024
		}
		add("--vram-reserve-mib", strconv.Itoa(margin+reserve))
	}
	if rec.Images && m.Images != "" {
		add("--vision", "dynamic")
	}
	return a
}

// Start loads a pack and returns once it can answer. card is the card that
// Choose picked; reserve is memory promised to others, in MiB.
func (r Runtime) Start(ctx context.Context, m library.Model, rec llama.Recipe, card machine.Card, reserve int, logFile string) (*llama.Process, error) {
	if !r.Installed(rec.Build, card.Arch) {
		return nil, fmt.Errorf("%s is not installed", Name(rec.Build))
	}
	port, key, err := llama.Address()
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(r.Dir, ".key-*") // only the owner can read it
	if err != nil {
		return nil, err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(key + "\n"); err != nil {
		f.Close()
		return nil, err
	}
	f.Close()
	dir, gpu := r.Folder(rec.Build), device(rec.Build, card)
	env := r.environment(rec.Build, gpu)
	if rec.Build == Caldera {
		gpu = 0 // the only card it sees
	}
	cmd := exec.Command(filepath.Join(dir, "bin", "basalt"), Arguments(rec, m, port, gpu, reserve, f.Name())...)
	cmd.Dir, cmd.Env = dir, env
	return llama.Launch(ctx, Name(rec.Build), cmd, port, key, logFile, llama.Watch{Health: health(), Quiet: llama.QuietFor(m.Info.Size)})
}

// health reads Basalt's and Caldera's /health. They answer 200 before the load
// starts and for a few seconds after it failed, so only "loaded" counts.
func health() llama.Health {
	seen := false // a load was under way
	return func(code int, body []byte) (bool, error) {
		var h struct {
			Service string `json:"service"`
			Status  string `json:"status"`
			Loaded  bool   `json:"loaded"`
			Loading bool   `json:"loading"`
		}
		json.Unmarshal(body, &h)
		switch {
		case h.Service != "" && h.Service != "basalt": // another program on the port
			return false, nil
		case code == 503:
			seen = seen || h.Loading || h.Status == "loading"
			return false, nil
		case code != 200:
			return false, nil
		case h.Loaded:
			return true, nil
		case h.Loading:
			seen = true
			return false, nil
		case seen:
			return false, errors.New("the model was being loaded and then was not")
		}
		return false, nil
	}
}
