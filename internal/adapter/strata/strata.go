// Package strata runs Strata (https://github.com/Niko1221/Strata) behind the common commands.
//
// The numbers and options here were read from Strata 0.2.37's documents and
// source on 21 December 2026, and compared with 0.2.48 on 1 January 2027. They have not been tried on a real card yet.
package strata

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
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
	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
	"dollhouse/engine/internal/pin"
)

const (
	family = "qwen4-35b-a3b"
	port   = 18080
	keyEnv = "ENGINE_STRATA_KEY"
)

// An archive is Strata's own program for one kind of processor. The fingerprints
// are fixed (see internal/pin), so a changed download is refused.
type archive struct{ file, sha256 string }

// Engine is the Strata adapter.
type Engine struct {
	// Version, Release and Archives belong together; see Use. Tests replace them.
	Version  string
	Release  string
	Archives map[string]archive
	Port     int
	Extra    []string // more options for "strata launch"
}

func New() *Engine {
	e := &Engine{Port: port}
	e.Use(pin.BuiltIn(pin.Strata))
	return e
}

// Use makes it work with a release of Strata.
func (e *Engine) Use(r pin.Release) {
	e.Version, e.Archives = r.Version, map[string]archive{}
	for arch, p := range r.Files {
		i := strings.LastIndex(p[0].URL, "/")
		e.Release, e.Archives[arch] = p[0].URL[:i], archive{p[0].URL[i+1:], p[0].SHA256}
	}
}

func (e *Engine) Info() adapter.Info {
	return adapter.Info{ID: "strata", Name: "Strata", Version: e.Version, Licence: "MIT", Website: "https://github.com/Niko1221/Strata"}
}

// --- which cards

func (*Engine) Supports(m machine.Machine, c machine.Card) adapter.Support {
	var s adapter.Support
	block := func(f string, a ...any) { s.Blockers = append(s.Blockers, fmt.Sprintf(f, a...)) }
	warn := func(f string, a ...any) { s.Warnings = append(s.Warnings, fmt.Sprintf(f, a...)) }

	spark := c.Arch == "cuda12.1"
	switch {
	case m.OS.Arch != "amd64" && m.OS.Arch != "arm64":
		block("Strata has no files for this processor type (%s).", m.OS.Arch)
	case m.OS.Arch == "arm64" && !spark:
		block("On ARM processors, Strata's files are only for the NVIDIA DGX Spark.")
	}
	needGlibc := "2.35"
	if spark {
		needGlibc = "2.39"
	}
	if m.OS.Glibc != "" && older(m.OS.Glibc, needGlibc) {
		block("This Linux is too old for Strata's files: it has glibc %s and they need %s, as in Ubuntu %s.", m.OS.Glibc, needGlibc,
			map[string]string{"2.35": "22.04", "2.39": "24.04"}[needGlibc])
	}
	if m.OS.Arch == "amd64" && !m.CPU.AVX2 {
		warn("The processor has no AVX2. Strata may not start when part of the model runs on the processor.")
	}
	switch c.Vendor {
	case machine.NVIDIA:
		if c.Partitioned {
			block("The card is split into slices (MIG). Turn MIG off to use it here.")
		}
		full, limited := "580.65", "575.51" // Strata's CUDA 13 and CUDA 12 files
		cuda12 := slices.Contains([]string{"cuda6.0", "cuda6.1", "cuda7.0", "cuda8.0", "cuda9.0", "cuda10.0", "cuda10.3"}, c.Arch)
		switch {
		case c.Driver == "":
			warn("The NVIDIA driver version could not be read. Strata needs %s or newer.", limited)
		case spark && older(c.Driver, full):
			block("The NVIDIA driver is %s. Strata needs %s or newer here.", c.Driver, full)
		case older(c.Driver, limited):
			block("The NVIDIA driver is %s. Strata needs %s or newer, and %s is better.", c.Driver, limited, full)
		case older(c.Driver, full) && !cuda12:
			warn("The NVIDIA driver is %s, so Strata will use its files for older drivers. Version %s or newer is better.", c.Driver, full)
		}
	case machine.AMD:
		if c.Arch == "gfx906" {
			block("Strata must be built from source for this card, and this version only installs ready-made files.")
		}
	}
	return s
}

func older(have, need string) bool {
	h, n := strings.Split(have, "."), strings.Split(need, ".")
	for i := range n {
		var a, b int
		if i < len(h) {
			a, _ = strconv.Atoi(h[i])
		}
		b, _ = strconv.Atoi(n[i])
		if a != b {
			return a < b
		}
	}
	return false
}

// --- settings

const gib = 1 << 30

// A build is one file size of Qwen 4 35B.
type build struct {
	name      string
	bytes     uint64
	table     uint64  // the word table that comes with it, or the large one when there is also a small one
	small     uint64  // the word table for computers without the memory for the large one
	extra     uint64  // draft and picture files
	prepared  uint64  // extra disk used while preparing
	fromGiB   float64 // cards with at least this much memory get it
	engineRAM float64 // what the engine itself keeps in system memory
	grows     uint64  // how much more it takes on the card than its file
}

// Sizes and limits are Strata's own (terminal/strata_control/qwen4_fit.py).
var (
	builds = []build{ // smallest first
		{"Compact", 15_262_613_504, 21_760_423_792, 11_520_226_288, 1_268_416_512, 3_600_000_000, 0, 7, 1_183_497_626},
		{"Balanced", 24_869_666_816, 21_760_423_792, 11_520_226_288, 1_268_416_512, 3_600_000_000, 22, 9.5, 1_183_497_626},
		{"Ultra", 28_078_309_376, 21_760_423_792, 11_520_226_288, 1_268_416_512, 5_700_000_000, 30, 9.5, 3_283_497_626},
	}
	// split is the file whose use across several cards Strata documents.
	split = build{"UD-Q4_K_XL", 24_719_106_144, 11_520_258_240, 0, 2_619_822_144, 27 * gib, 0, 22, 0}
)

const (
	bytesPerToken = 11_840     // conversation memory, 8-bit, and its index, for each user
	perUser       = 62_914_560 // the model's running state for each user
	workGiB       = 1.5        // the engine's working space on the card
	systemGiB     = 6.0        // left for Linux
	sharedGiB     = 8.0        // left for Linux when card and system share memory
	tableSpareGiB = 4.0        // Strata's own margin when it chooses a word table
	mostUsers     = 8
	leastContext  = 8192
	mostContext   = 524288
)

// cardGiB is what the model takes on the card when it fits there. Every user
// has a conversation memory of their own.
func (b build) cardGiB(context, users int) float64 {
	return float64(b.bytes+b.grows)/gib + float64(max(users, 1))*(float64(context)*bytesPerToken+perUser)/gib + workGiB
}

// ramGiB is the system memory it needs beside a card that does not share it:
// what does not fit on the card, the engine itself, Linux, and the word table.
func (b build) ramGiB(context, users int, card float64, table uint64) float64 {
	return max(0, b.cardGiB(context, users)-card) + b.engineRAM + systemGiB + float64(table)/gib
}

// tableFor is the word table Strata chooses, by its own rule: the large one
// when the system memory holds it with room to spare.
func (b build) tableFor(context, users int, card, ram float64) uint64 {
	if b.small > 0 && ram < max(0, b.cardGiB(context, users)-card)+systemGiB+float64(b.table)/gib+tableSpareGiB {
		return b.small
	}
	return b.table
}

func (e *Engine) Configure(m machine.Machine, cards []machine.Card, s adapter.Settings) (adapter.Config, error) {
	if len(cards) == 0 {
		return adapter.Config{}, errors.New("no card was given")
	}
	c := adapter.Config{Engine: "strata", Version: e.Version, Vendor: cards[0].Vendor}
	reason := func(f string, a ...any) { c.Reasons = append(c.Reasons, fmt.Sprintf(f, a...)) }
	warn := func(f string, a ...any) { c.Warnings = append(c.Warnings, fmt.Sprintf(f, a...)) }

	goal := cmp.Or(s.Goal, adapter.Balanced)
	c.Context = map[string]int{adapter.Balanced: 131072, adapter.Fast: 32768, adapter.Long: 262144, adapter.Many: 65536}[goal]
	switch goal {
	case adapter.Fast:
		c.Users = 1
	case adapter.Many:
		c.Users = mostUsers
	}
	if s.Context != 0 {
		if s.Context < leastContext || s.Context > mostContext {
			return c, fmt.Errorf("Strata takes conversations of %d to %d tokens", leastContext, mostContext)
		}
		c.Context = s.Context
	}
	if s.Users != 0 {
		if s.Users < 0 {
			return c, errors.New("the number of users must be 1 or more")
		}
		c.Users = min(s.Users, mostUsers)
		if s.Users > mostUsers {
			warn("Strata answers at most %d people at once here, so the others wait their turn. Basalt and Radiance allow more, but they are not part of this version yet.", mostUsers)
		}
	}

	var card float64
	shared := false
	for _, k := range cards {
		card += machine.GiB(k.Memory)
		shared = shared || k.Shared
		c.Cards = append(c.Cards, k.Index)
	}
	ram := machine.GiB(m.Memory.Usable())
	b, err := pick(s.Model, len(cards), shared, card, ram, c.Context, c.Users)
	if err != nil {
		return c, err
	}
	c.Model, c.Title = b.name, "Qwen 4 35B, "+b.name
	table := b.table
	if !shared {
		table = b.tableFor(c.Context, c.Users, card, ram)
		c.RAM = b.ramGiB(c.Context, c.Users, card, table)
	}
	c.Download = b.bytes + table + b.extra
	c.Disk = c.Download + b.prepared + 10*gib // room for the engine's own files

	where := "the card"
	if len(cards) > 1 {
		where = "the cards together"
	}
	switch {
	case card == 0:
		warn("The card's memory is unknown, so the smallest model file was chosen.")
	case shared:
		if need := b.cardGiB(c.Context, c.Users) + float64(b.table)/gib + sharedGiB; need > card {
			c.Drive = true
			warn("The model needs about %.0f GiB and about %.0f GiB is shared here, so part of it will be read from the drive, which is slower.", need, card)
		} else {
			reason("%s fits in the %.0f GiB that the card and the system share.", b.name, card)
		}
	case b.cardGiB(c.Context, c.Users) <= card && c.RAM <= ram:
		reason("%s fits completely in the %.0f GiB of %s.", b.name, card, where)
	default:
		if b.cardGiB(c.Context, c.Users) > card {
			reason("%s has %.0f GiB, so part of %s stays in system memory.", where, card, b.name)
		}
		if need := c.RAM; need > ram {
			c.Drive = true
			warn("That needs about %.0f GiB of system memory and there is %.0f GiB, so part of the model will be read from the drive, which is much slower.", need, ram)
		}
	}
	if len(cards) > 1 {
		warn("Splitting the model adds memory, but it can be slower than one card.")
	}
	if m.Disk.Free > 0 && m.Disk.Free < c.Disk {
		warn("A first install needs up to %.0f GB of free disk space and there is %.0f GB at %s.", float64(c.Disk)/1e9, float64(m.Disk.Free)/1e9, m.Disk.Path)
	}
	return c, nil
}

func pick(model string, cards int, shared bool, card, ram float64, context, users int) (build, error) {
	if model != "" {
		var names []string
		for _, b := range append(slices.Clone(builds), split) {
			if strings.EqualFold(b.name, model) {
				return b, nil
			}
			names = append(names, b.name)
		}
		return build{}, fmt.Errorf("Strata has no model file %q here; choose %s", model, strings.Join(names, ", "))
	}
	if cards > 1 {
		return split, nil
	}
	best := builds[0]
	for _, b := range builds[1:] {
		if shared {
			if b.cardGiB(context, users)+float64(b.table)/gib+sharedGiB <= card {
				best = b
			}
		} else if card >= b.fromGiB && b.ramGiB(context, users, card, b.tableFor(context, users, card, ram)) <= ram {
			best = b
		}
	}
	return best, nil
}

// --- install and run

func (e *Engine) dir(p adapter.Paths) string { return filepath.Join(p.Engines, "strata", e.Version) }

func (e *Engine) program(p adapter.Paths) string { return filepath.Join(e.dir(p), "bin", "strata") }

func (e *Engine) Installed(p adapter.Paths) bool {
	st, err := os.Stat(e.program(p))
	return err == nil && st.Mode().IsRegular()
}

func (e *Engine) Install(ctx context.Context, p adapter.Paths, from string, log io.Writer) error {
	if e.Installed(p) {
		return nil
	}
	a, ok := e.Archives[machineArch()]
	if !ok {
		return fmt.Errorf("Strata has no files for this processor type")
	}
	dest := e.dir(p)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fault.Sort(err)
	}
	// Pieces of other versions are of no more use.
	piece := ".download-" + e.Version + "-" + a.file
	llama.Tidy(filepath.Dir(dest), func(name string, _ time.Duration) bool { return name == piece })
	work, err := os.MkdirTemp(filepath.Dir(dest), ".incoming-")
	if err != nil {
		return fault.Sort(err)
	}
	defer os.RemoveAll(work)

	// The archive is downloaded beside the version's folder, not into work:
	// work is removed whenever Install fails, and with it the .part file that
	// the next try carries on from.
	packed := filepath.Join(filepath.Dir(dest), piece)
	if from != "" {
		fmt.Fprintf(log, "Copying Strata %s from %s\n", e.Version, from)
		err = adapter.CopyVerified(filepath.Join(from, a.file), packed, a.sha256)
	} else {
		fmt.Fprintf(log, "Downloading Strata %s\n", e.Version)
		err = llama.Fetch(ctx, e.Release+"/"+a.file, packed, 0, a.sha256, func(uint64) {})
	}
	if err != nil {
		return err
	}
	tree := filepath.Join(work, "tree")
	if err := adapter.Untar(packed, tree); err != nil {
		return fmt.Errorf("Strata's archive could not be unpacked: %w", fault.Sort(err))
	}
	// The archive holds either the program folder itself or one folder around it.
	if _, err := os.Stat(filepath.Join(tree, "bin", "strata")); err != nil {
		inner, _ := filepath.Glob(filepath.Join(tree, "*", "bin", "strata"))
		if len(inner) != 1 {
			return errors.New("Strata's archive has no bin/strata")
		}
		tree = filepath.Dir(filepath.Dir(inner[0]))
	}
	if err := os.Rename(tree, dest); err != nil {
		return fault.Sort(err)
	}
	os.Remove(packed)
	os.Remove(packed + ".part")
	return nil
}

// arguments are the options of "strata launch" for a configuration.
func (e *Engine) arguments(p adapter.Paths, c adapter.Config, from string) []string {
	feed := e.Release // the fixed version, never "latest"
	if from != "" {
		feed = from
	}
	args := []string{"launch", "--family", family, "--model", c.Model, "--context", strconv.Itoa(c.Context),
		"--data-dir", p.Models, "--access", "local", "--port", strconv.Itoa(e.Port), "--api-key-env", keyEnv,
		"--backend", c.Vendor, "--feed", feed, "--yes", "--no-tui", "--restart"}
	if c.Users > 0 {
		args = append(args, "--parallel", strconv.Itoa(c.Users))
	}
	// NVIDIA's numbers are the same for every program. For one AMD or Intel card
	// Strata's own choice is safer than a number that may not match.
	if c.Vendor == machine.NVIDIA || len(c.Cards) > 1 {
		var n []string
		for _, i := range c.Cards {
			n = append(n, strconv.Itoa(i))
		}
		args = append(args, "--gpu", strings.Join(n, ","))
	}
	return append(args, e.Extra...)
}

func (e *Engine) command(ctx context.Context, p adapter.Paths, key string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, e.program(p), args...)
	for _, kv := range os.Environ() {
		// RustingStrata reads STRATA_ names too, so none is passed on by accident.
		if !strings.HasPrefix(kv, "STRATA_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	home := filepath.Join(p.State, "strata")
	cmd.Env = append(cmd.Env,
		"XDG_DATA_HOME="+filepath.Join(home, "data"), "XDG_CONFIG_HOME="+filepath.Join(home, "config"), "XDG_STATE_HOME="+filepath.Join(home, "state"),
		"STRATA_UPDATE_CHECK=0", "CUDA_DEVICE_ORDER=PCI_BUS_ID")
	if key != "" {
		cmd.Env = append(cmd.Env, keyEnv+"="+key)
	}
	// Ctrl-C asks Strata to stop cleanly, then gives it time to do so. It goes
	// to Strata's whole group, because a download it started runs as a child of
	// its own. The server it leaves running has a session of its own and is not hit.
	// Strata ends with Saya too, when Saya is killed (see llama.StartTied).
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGTERM}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGINT) }
	cmd.WaitDelay = 30 * time.Second
	return cmd
}

func (e *Engine) Start(ctx context.Context, p adapter.Paths, c adapter.Config, from, key string, log io.Writer) (adapter.Endpoint, error) {
	end := adapter.Endpoint{URL: "http://127.0.0.1:" + strconv.Itoa(e.Port), Key: key}
	if err := os.MkdirAll(p.Models, 0o755); err != nil {
		return end, err
	}
	tail := &adapter.Tail{Max: 2000}
	cmd := e.command(ctx, p, key, e.arguments(p, c, from)...)
	both := io.MultiWriter(log, tail)
	cmd.Stdout, cmd.Stderr = both, both // one writer, so the two never write at the same moment
	// From a thread that lasts, so that Pdeathsig waits for Saya itself to end.
	err := llama.StartTied(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	if err != nil {
		if ctx.Err() != nil {
			return end, ctx.Err()
		}
		// Its first start downloads the model, so the cause may be the network or the drive.
		return end, fault.Or(fault.Sort(fmt.Errorf("Strata did not start: %s", cmp.Or(tail.LastLine(), err.Error()))), startCause(tail.String()))
	}
	// Strata also ends without an error when it has no engine for the card, so
	// only its server's own answer counts.
	if st := e.Status(ctx, end); !st.Running {
		return end, fault.Newf(fault.Engine, "Strata finished but its server does not answer. It said: %s", tail.LastLine())
	}
	return end, nil
}

// Strata's first start downloads the model, and it says what went wrong in
// the words of its download code, which fault.FromText mostly does not know.
// Only the shapes of a failed download are read here, so that a program that
// stopped for another reason is still an engine fault.
var (
	brokenDownload = regexp.MustCompile(`(?i)checksum mismatch|hash mismatch|download is corrupt`)
	lostDownload   = regexp.MustCompile(`(?i)read timed out|connect(ion)? timed out|incompleteread|connectionpool|connection (error|aborted|broken)|urlopen error|\[ssl|certificate verify failed|http error 5\d\d|service unavailable|bad gateway|gateway time-?out|download(ing)? (failed|interrupted|error)|could not (download|fetch)`)
)

// startCause sorts what Strata said when it did not start: a download that
// failed or brought a damaged file, or else the engine itself.
func startCause(said string) fault.Cause {
	switch {
	case fault.FromText(said) != "":
		return fault.FromText(said)
	case brokenDownload.MatchString(said):
		return fault.Fingerprint
	case lostDownload.MatchString(said):
		return fault.Network
	}
	return fault.Engine
}

func (e *Engine) Stop(ctx context.Context, p adapter.Paths) error {
	if !e.Installed(p) {
		return nil
	}
	if out, err := e.command(ctx, p, "", "launch", "--stop").CombinedOutput(); err != nil {
		tail := adapter.Tail{Max: 2000}
		tail.Write(out)
		return fmt.Errorf("Strata did not stop: %s", cmp.Or(tail.LastLine(), err.Error()))
	}
	return nil
}

func (e *Engine) Status(ctx context.Context, end adapter.Endpoint) adapter.Status {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, end.URL+"/health", nil)
	if err != nil {
		return adapter.Status{}
	}
	resp, err := llama.LocalClient.Do(req)
	if err != nil {
		return adapter.Status{}
	}
	defer resp.Body.Close()
	var h struct {
		Service string `json:"service"`
		Model   string `json:"model"`
		Context int    `json:"max_context"`
		Images  bool   `json:"images"`
		Loaded  bool   `json:"loaded"`
	}
	// "service" tells Strata from another program that happens to use the port.
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&h) != nil || h.Service != "strata" {
		return adapter.Status{}
	}
	return adapter.Status{Running: true, Loaded: h.Loaded, Model: h.Model, Context: h.Context, Images: h.Images}
}

func machineArch() string { return runtime.GOARCH }
