package saya

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/adapter/strata/stratatest"
	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
	mt "dollhouse/engine/internal/machine/machinetest"
)

func entry(t *testing.T, id string) library.Entry {
	t.Helper()
	i := slices.IndexFunc(catalog, func(x library.Entry) bool { return x.ID == id })
	if i < 0 {
		t.Fatalf("no %s in the catalog", id)
	}
	return catalog[i]
}

func offer(e *Engine, x library.Entry) Offer {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.offerLocked(x)
}

// breakLlama turns the installed llama.cpp build into one that cannot start,
// as when libvulkan.so.1 is missing.
func breakLlama(t *testing.T, e *Engine) {
	t.Helper()
	p := filepath.Join(e.Home.Engines(), llama.Version, "vulkan", "llama-server")
	os.Remove(p)
	script := "#!/bin/sh\necho 'llama-server: error while loading shared libraries: libvulkan.so.1: cannot open shared object file' >&2\nexit 127\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// basaltStarts counts the starts of Basalt or Caldera.
func basaltStarts(t *testing.T) int {
	n := 0
	for _, a := range started(t) {
		if len(a) > 0 && a[0] == "serve" { // Basalt's options start with "serve", llama-server's do not
			n++
		}
	}
	return n
}

// writeSparsePack makes a pack of a catalog size without using the disk space.
// It counts as checked, because its fingerprint cannot be right.
func writeSparsePack(t *testing.T, e *Engine, path, arch string, size int64) {
	t.Helper()
	meta, _ := json.Marshal(map[string]any{"name": "Test", "gguf_kv": map[string]any{"general.architecture": arch, arch + ".block_count": 4, arch + ".context_length": 262144, arch + ".expert_count": 256}})
	const at = 2 << 20
	head := make([]byte, at+len(meta))
	copy(head, "BASALTMF")
	binary.LittleEndian.PutUint32(head[8:], 2)
	binary.LittleEndian.PutUint32(head[12:], 1)
	binary.LittleEndian.PutUint64(head[16:], uint64(size))
	copy(head[64:], "meta")
	binary.LittleEndian.PutUint64(head[64+64:], at)
	binary.LittleEndian.PutUint64(head[64+72:], uint64(len(meta)))
	copy(head[at:], meta)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, head, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	e.markVerified(path)
}

// A llama.cpp build that cannot start must not stop Caldera, and setup sets it aside.
func TestBrokenLlamaDoesNotBlockCaldera(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	breakLlama(t, e)
	if err := e.Load(packID); err != nil {
		t.Errorf("Caldera is ready but the pack does not load: %v", err)
	} else if b := e.running[packID].recipe.Build; b != "caldera" {
		t.Errorf("runs on %s", b)
	}
	if err := e.Setup(""); err != nil {
		t.Errorf("setup fails although Caldera is ready: %v", err)
	}
	if b := e.build(); b != "" {
		t.Errorf("the broken llama.cpp build %s is still used", b)
	}
}

// A failed download while Caldera is set up is no reason to give up on Caldera:
// setup stops with the error and Caldera stays the plan.
func TestFailedDownloadKeepsCaldera(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	os.Remove(filepath.Join(e.Packs.Folder("caldera"), "saya-ready")) // Caldera is not set up yet
	if err := e.Setup(t.TempDir()); err == nil {                      // the files for uv and ROCm are missing
		t.Error("setup says it finished")
	}
	if o := offer(e, entry(t, "qwen4-35b")); o.Engine != "caldera" {
		t.Errorf("after one failed download Saya offers %s %s (%.0f GB): %+v", o.Engine, o.Variant, float64(o.Download)/1e9, e.events)
	}
}

// A setup that stopped for a reason the user can fix carries on at the next start.
func TestSetupThatStoppedForTheDriveCarriesOn(t *testing.T) {
	c := rx7900xtx
	c.DiskGB = 20
	e := newEngine(t, c)
	err := e.Begin("qwen4-35b", "")
	if fault.Of(err) != fault.Disk {
		t.Fatalf("%v", err)
	}
	if !e.Snapshot().Beginning {
		t.Error("the setup is forgotten")
	}
	ev := e.events[len(e.events)-1]
	if ev.Cause != "disk" || !strings.HasPrefix(ev.Text, "The drive has 20 GB free") {
		t.Errorf("%+v", ev)
	}
}

// A problem with a known cause is shown as one plain sentence, with the error in the details.
func TestProblemsSayWhatToDo(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	_, j, err := e.startJob("setup", "Setting up the engine", 0)
	if err != nil {
		t.Fatal(err)
	}
	e.endJob(j, fmt.Errorf("uv.tar.gz: %w", fault.Newf(fault.Network, "the download failed: connection refused")), "")
	ev := e.events[len(e.events)-1]
	if ev.Cause != "network" || !strings.HasPrefix(ev.Text, "Saya could not reach the internet.") || !strings.Contains(ev.Detail, "connection refused") {
		t.Errorf("%+v", ev)
	}
}

// When Caldera itself does not start, no other Caldera pack is worth a download:
// llama.cpp comes next.
func TestEngineFailureSkipsTheOtherPacks(t *testing.T) {
	c := rx7900xtx
	c.DiskGB = 20 // so the next download is refused instead of made
	e := newEngine(t, c)
	nvfp4 := entry(t, "qwen4-35b").Packs[slices.IndexFunc(entry(t, "qwen4-35b").Packs, func(v library.Variant) bool { return v.Name == "NVFP4" })]
	writeSparsePack(t, e, filepath.Join(e.Home.Models(), nvfp4.Repo, nvfp4.Files[0].Path), "qwen4exp", int64(nvfp4.Files[0].Size))
	breakPacks(t, e, "start") // "error: this card is not supported"
	err := e.Begin("qwen4-35b", "")
	if err != nil && strings.Contains(err.Error(), "needs 29 GB") {
		t.Errorf("after Caldera itself failed to start, Saya went for another Caldera pack: %v", err)
	}
	if fault.Of(err) != fault.Disk {
		t.Errorf("the drive check before the llama.cpp download is missing: %v", err)
	}
	said := false
	for _, ev := range e.events {
		said = said || strings.Contains(ev.Text, "did not work here") && strings.Contains(ev.Text, "not supported")
	}
	if !said {
		t.Errorf("Saya does not say what failed before the next download: %+v", e.events)
	}
}

// Wrong answers make another pack worth a try.
func TestWrongAnswersTryAnotherPack(t *testing.T) {
	c := rx7900xtx
	c.DiskGB = 20
	e := newEngine(t, c)
	nvfp4 := entry(t, "qwen4-35b").Packs[slices.IndexFunc(entry(t, "qwen4-35b").Packs, func(v library.Variant) bool { return v.Name == "NVFP4" })]
	writeSparsePack(t, e, filepath.Join(e.Home.Models(), nvfp4.Repo, nvfp4.Files[0].Path), "qwen4exp", int64(nvfp4.Files[0].Size))
	breakPacks(t, e, "nonsense")
	if err := e.Begin("qwen4-35b", ""); err == nil || !strings.Contains(err.Error(), "needs 29 GB") {
		t.Errorf("Saya should go for the STQ 3.0 pack next: %v", err)
	}
}

// Recall misses suppress retries for the session. Engine faults remain persistent.
func TestRecallFailureResetsAfterRestart(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack, qwenGGUF)
	breakPacks(t, e, "nonsense")
	if err := e.Load(packID); err != nil {
		t.Fatal(err)
	}
	if b := e.running[packID].recipe.Build; b != "vulkan" {
		t.Fatalf("runs on %s", b)
	}
	if o := offer(e, entry(t, "qwen4-35b")); o.Variant == "NVFP4" {
		t.Errorf("in the same run, the failed NVFP4 pack is still the recommended size")
	}
	before := basaltStarts(t)
	e.Close()
	again, err := New(e.Home, rx7900xtx.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if err := again.Load(packID); err != nil {
		t.Fatal(err)
	}
	if n := basaltStarts(t) - before; n != 1 {
		t.Errorf("expected one fresh Caldera attempt after a restart, got %d", n)
	}
	if u := again.Snapshot().Unfit; len(u) != 1 || u[0].Model != packID || u[0].Lasting || !strings.Contains(u[0].Reason, "startup recall check failed twice") {
		t.Errorf("the window does not show what failed: %+v", u)
	}
	if err := again.ClearUnfit(packID); err != nil {
		t.Fatal(err)
	}
	if u := again.Snapshot().Unfit; len(u) != 0 {
		t.Errorf("still unfit after Try again: %+v", u)
	}
	if o := offer(again, entry(t, "qwen4-35b")); o.Variant != "NVFP4" {
		t.Errorf("after Try again Saya offers %s", o.Variant)
	}
}

// An engine that does not run here is remembered after a restart, and Try again clears it.
func TestEngineFaultIsRemembered(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack, qwenGGUF)
	breakPacks(t, e, "start")
	if err := e.Load(packID); err != nil {
		t.Fatal(err)
	}
	e.Close()
	again, err := New(e.Home, rx7900xtx.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if o := offer(again, entry(t, "qwen4-35b")); o.Engine != "llama" {
		t.Errorf("after a restart Saya offers %s again", o.Engine)
	}
	s := httptest.NewServer(again.ForUser(func() {}))
	defer s.Close()
	r, _ := http.NewRequest("POST", s.URL+"/api/unfit/clear", strings.NewReader(`{"model":"all"}`))
	cookie, token := windowToken(t, again, s.URL)
	r.Header.Set("X-Saya", token)
	r.Header.Set("Cookie", cookie)
	if a, err := http.DefaultClient.Do(r); err != nil || a.StatusCode != 200 {
		t.Fatalf("%v %v", a, err)
	}
	if o := offer(again, entry(t, "qwen4-35b")); o.Engine != "caldera" {
		t.Errorf("after Try again Saya offers %s", o.Engine)
	}
}

// Once Caldera is ready, a llama.cpp download that fails is only a note, as in the first setup.
func TestSetupWithCalderaReadyDoesNotNeedLlama(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	os.Remove(filepath.Join(e.Home.Engines(), llama.Version, "vulkan", "llama-server")) // the first llama.cpp download had failed
	if err := e.Setup(t.TempDir()); err != nil {                                        // the folder stands in for a failing download
		t.Errorf("Caldera is ready, yet setup fails: %v", err)
	}
}

// Strata is only offered where its files fit in the card and the system memory
// together, word table included; otherwise llama.cpp is.
func TestStrataNeedsTheMemoryForItsFiles(t *testing.T) {
	for name, c := range map[string]mt.Computer{
		"6900 XT, 16 GB RAM": {RAMGiB: 16, DiskGB: 900, AMD: []mt.AMD{{Device: "73bf", GFX: 100300, MiB: 16368}}},
		"6600, 32 GB RAM":    {RAMGiB: 32, DiskGB: 900, AMD: []mt.AMD{{Device: "73ff", GFX: 100302, MiB: 8176}}},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t, c)
			e.mu.Lock()
			cfg, err := e.strataFits()
			e.mu.Unlock()
			if o := offer(e, entry(t, "qwen4-35b")); o.Engine == "strata" {
				t.Errorf("Strata %s is picked with %v warnings %q", cfg.Model, err, cfg.Warnings)
			}
		})
	}
}

// More users need more memory, as Strata counts it.
func TestStrataCountsEveryUser(t *testing.T) {
	e := newEngine(t, mt.Computer{RAMGiB: 128, DiskGB: 900, AMD: []mt.AMD{{Device: "73bf", GFX: 100300, MiB: 16368}}})
	e.mu.Lock()
	m, card := e.computer, e.computer.Cards[0]
	e.mu.Unlock()
	one, _ := e.strata().Configure(m, []machine.Card{card}, adapter.Settings{Context: 65536, Users: 1})
	eight, _ := e.strata().Configure(m, []machine.Card{card}, adapter.Settings{Context: 65536, Users: 8})
	if d := eight.RAM - one.RAM; d < 5 || d > 6.5 {
		t.Errorf("seven more users need %.1f GiB more", d)
	}
}

// Caldera answers 200 before its load starts and after it failed. Only a
// loaded model counts as ready, and the reason it gives is kept.
func TestCalderaIsReadyOnlyWhenLoaded(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack, qwenGGUF)
	breakPacks(t, e, "load")
	if err := e.Load(packID); err != nil {
		t.Fatal(err)
	}
	if b := e.running[packID].recipe.Build; b != "vulkan" {
		t.Errorf("a pack that never loaded runs on %s", b)
	}
	said := false
	for _, ev := range e.events {
		said = said || strings.Contains(ev.Text, "invalid device function")
	}
	if !said {
		t.Errorf("the engine's own reason is missing: %+v", e.events)
	}
}

// A Strata start that says nothing for a long while is given up on.
func TestStuckStrataIsGivenUpOn(t *testing.T) {
	quiet := llama.QuietLimit
	llama.QuietLimit = 500 * time.Millisecond
	t.Cleanup(func() { llama.QuietLimit = quiet })
	e := newEngine(t, rx6900xt)
	base, control := stratatest.New(t)
	e.strataBase = base
	give(t, e, qwenGGUF)
	os.WriteFile(filepath.Join(control, "hang"), nil, 0o644)
	id, err := e.Get("qwen4-35b", "Strata Compact")
	if err != nil {
		t.Fatal(err)
	}
	if b := e.running[id].recipe.Build; b != "vulkan" {
		t.Errorf("runs on %s", b)
	}
	said := false
	for _, ev := range e.events {
		said = said || strings.Contains(ev.Text, "neither answered nor wrote")
	}
	if !said {
		t.Errorf("%+v", e.events)
	}
}

// A slow first answer is asked again with more time. An engine that stays too
// slow is not counted as broken.
func TestSlowAnswersAreNotNonsense(t *testing.T) {
	limit, longer := answerLimit, answerLonger
	t.Cleanup(func() { answerLimit, answerLonger = limit, longer })
	answerLimit, answerLonger = 200*time.Millisecond, 2*time.Second
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack, qwenGGUF)
	breakPacks(t, e, "slowfirst")
	if err := e.Load(packID); err != nil {
		t.Fatal(err)
	}
	if b := e.running[packID].recipe.Build; b != "caldera" {
		t.Errorf("a slow first answer made Saya give up on the pack: it runs on %s", b)
	}

	answerLonger = 300 * time.Millisecond
	e = newEngine(t, rx7900xtx)
	give(t, e, qwenPack, qwenGGUF)
	breakPacks(t, e, "slow")
	if err := e.Load(packID); err != nil {
		t.Fatal(err)
	}
	if u := e.Snapshot().Unfit; len(u) != 0 {
		t.Errorf("a slow pack counts as broken: %+v", u)
	}
}

// With a Ryzen AI Max and a real card, Caldera uses the real card, although the
// built-in graphics count system memory as theirs.
func TestBuiltInGraphicsDoNotBeatTheCard(t *testing.T) {
	c := mt.Computer{RAMGiB: 128, DiskGB: 900, AMD: []mt.AMD{
		{Device: "1586", GFX: 110501, MiB: 512, GTT: 96 << 10}, // Radeon 8060S, gfx1151
		{Device: "744c", GFX: 110000, MiB: 24560},              // RX 7900 XTX
	}}
	e := newEngine(t, c)
	if ch := e.choice(); ch.Chip != "gfx1100" {
		t.Errorf("Caldera would run on %s (%s), not on the RX 7900 XTX", e.computer.Cards[ch.Card].Name, ch.Chip)
	}
}

// ROCm is shown only the chosen card, so the processor's own graphics cannot be used by mistake.
func TestCalderaSeesOnlyItsCard(t *testing.T) {
	c := mt.Computer{RAMGiB: 64, DiskGB: 900, AMD: []mt.AMD{
		{Device: "164e", GFX: 100306, MiB: 512, GTT: 16 << 10}, // a Ryzen 7000's graphics, gfx1036
		{Device: "744c", GFX: 110000, MiB: 24560},
	}}
	e := newEngine(t, c)
	give(t, e, qwenPack)
	if err := e.Load(packID); err != nil {
		t.Fatal(err)
	}
	all := started(t)
	rocr, _ := os.ReadFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "rocr"))
	if len(all) == 0 || !has(all[len(all)-1], "--gpu", "0") || string(rocr) != "1" {
		t.Errorf("ROCm sees %q and Caldera got %v", rocr, all)
	}
}

// A file that is already in place is compared with its fingerprint once.
func TestFilesInPlaceAreCheckedOnce(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	path := filepath.Join(t.TempDir(), "model.gguf")
	os.WriteFile(path, []byte("the expected model"), 0o644)
	if err := checkFile(context.Background(), path, "0000", func(uint64) {}); fault.Of(err) != fault.Fingerprint || !strings.Contains(err.Error(), "model.gguf") {
		t.Errorf("another file passes: %v", err)
	}
	sum := sha256.Sum256([]byte("the expected model"))
	if err := checkFile(context.Background(), path, hex.EncodeToString(sum[:]), func(uint64) {}); err != nil {
		t.Fatal(err)
	}
	e.markVerified(path)
	st, _ := os.Stat(path)
	if !e.verified(path, st) {
		t.Error("the check is not remembered")
	}
	os.WriteFile(path, []byte("the expected modeX"), 0o644)
	os.Chtimes(path, time.Now(), time.Now().Add(time.Hour))
	if st, _ := os.Stat(path); e.verified(path, st) {
		t.Error("a changed file still counts as checked")
	}
}

// The answer check is kept for the file, engine, card and kernel, whatever the goal.
func TestAnswerCheckIsKeptAcrossGoals(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	m, _, _ := e.model(packID)
	e.mu.Lock()
	before, tuned := e.provenKeyLocked(m), e.tuneKeyLocked(m)
	e.state.Settings.Goal = "long"
	after, retuned := e.provenKeyLocked(m), e.tuneKeyLocked(m)
	e.computer.OS.Kernel = "6.18.2-cachyos"
	kernel := e.provenKeyLocked(m)
	e.mu.Unlock()
	if before != after || tuned == retuned {
		t.Errorf("the goal changes the answer check (%s, %s)", before, after)
	}
	if kernel == after {
		t.Error("a new kernel keeps the old answer check")
	}
}

// Tuning kept under the fingerprint of an earlier version is found again.
func TestTuningSurvivesTheNewFingerprint(t *testing.T) {
	c := rx7900xtx
	c.RAMGiB = 63 // the old rule says 63, the new one 64
	e := newEngine(t, c)
	give(t, e, qwenGGUF)
	m, _, _ := e.model(ggufID)
	e.mu.Lock()
	now, old := e.computer.Fingerprint(), e.computer.OldFingerprints()[0]
	key := strings.Replace(e.tuneKeyLocked(m), now, old, 1)
	e.mu.Unlock()
	if now == old {
		t.Fatal("the fingerprints are the same")
	}
	best := e.plain(m)
	e.change(func(s *State) error { s.Tuned[key] = Record{Best: best}; return nil })
	e.Close()
	again, err := New(e.Home, c.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if _, tuned := again.recipe(m); !tuned {
		t.Error("the tuning was thrown away")
	}
}

// Every Strata start first stops any Strata server that is left over.
func TestStrataStopsLeftoversFirst(t *testing.T) {
	e := newEngine(t, rx6900xt)
	base, control := stratatest.New(t)
	e.strataBase = base
	if _, err := e.Get("qwen4-35b", "Strata Compact"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(control, "calls"))
	var calls [][]string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var a []string
		json.Unmarshal([]byte(l), &a)
		calls = append(calls, a)
	}
	for i, a := range calls {
		if !slices.Contains(a, "--stop") && (i == 0 || !slices.Contains(calls[i-1], "--stop")) {
			t.Errorf("launch %d came without a stop first: %v", i, calls)
		}
	}
}

// A pack that misses the startup recall check during the first setup is
// tried again after a restart, the same as when it fails on a plain Load:
// one rule, lastingFailure, decides what is kept (L1-M6, L4-M2).
func TestSetupRecallMissIsNotLasting(t *testing.T) {
	c := rx7900xtx
	c.DiskGB = 20
	e := newEngine(t, c)
	nvfp4 := entry(t, "qwen4-35b").Packs[slices.IndexFunc(entry(t, "qwen4-35b").Packs, func(v library.Variant) bool { return v.Name == "NVFP4" })]
	writeSparsePack(t, e, filepath.Join(e.Home.Models(), nvfp4.Repo, nvfp4.Files[0].Path), "qwen4exp", int64(nvfp4.Files[0].Size))
	breakPacks(t, e, "nonsense")
	e.Begin("qwen4-35b", "")
	e.mu.Lock()
	defer e.mu.Unlock()
	for key, list := range e.state.Unfit {
		for _, u := range list {
			if strings.Contains(u.Reason, "startup recall check failed twice") {
				t.Errorf("a recall miss in the first setup was saved for good under %s: %+v", key, u)
			}
		}
	}
	if len(e.unfit) == 0 {
		t.Error("the recall miss is not remembered at all until Saya closes")
	}
}

func TestLastingFailure(t *testing.T) {
	for err, want := range map[error]bool{
		fmt.Errorf("x: %w", errNonsense):                     false,
		fmt.Errorf("x: %w", llama.ErrNoMemory):               false,
		errors.Join(errNonsense, errors.New("and more")):     false,
		fault.Newf(fault.Engine, "it stopped while loading"): true,
		errors.New("something else"):                         true,
	} {
		if got := lastingFailure(err); got != want {
			t.Errorf("lastingFailure(%v) = %v, want %v", err, got, want)
		}
	}
}

// Qwen 4 has loaded on Caldera here. When a Muse Glimmer pack then makes
// Caldera stop at start, only that pack is set aside: Caldera ran here, so
// the working Qwen 4 pack is still offered on it (L1-H1).
func TestOneModelsStartFailureLeavesCalderaForTheOthers(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	writePack(t, filepath.Join(e.Home.Models(), "d/Muse-Glimmer-1.5-30B-STQ-3.50bpw-Attn4.00.basalt"), "museglimmer")
	e.Rescan()
	if err := e.Load(packID); err != nil {
		t.Fatalf("Qwen 4 does not load on Caldera: %v", err)
	}
	if err := e.Unload(packID); err != nil {
		t.Fatal(err)
	}
	museID := ""
	for _, m := range e.models {
		if m.Info.Arch == "museglimmer" {
			museID = m.ID
		}
	}
	breakPacks(t, e, "start") // Caldera stops at start, for Muse Glimmer only in this story
	if err := e.Load(museID); err == nil {
		t.Fatal("the broken Muse Glimmer start loaded")
	}
	os.Remove(filepath.Join(e.Packs.Folder("caldera"), "bin", "broken"))
	e.mu.Lock()
	broken, why := e.packFaultLocked(), e.unfitWhyLocked(e.models[slices.IndexFunc(e.models, func(m library.Model) bool { return m.ID == museID })])
	e.mu.Unlock()
	if broken != "" {
		t.Errorf("Caldera is kept as not working here after one model failed to start: %s", broken)
	}
	if why == "" {
		t.Error("the Muse Glimmer pack that failed is not set aside")
	}
	if o := offer(e, entry(t, "qwen4-35b")); o.Engine != "caldera" {
		t.Errorf("after Muse Glimmer failed once, Qwen 4 (which ran on Caldera here) is offered on %s %s (%.0f GB): %s",
			o.Engine, o.Variant, float64(o.Download)/1e9, o.Why)
	}
}

// An engine that has never loaded a model here, and stops at start, is
// still taken as not running on this computer.
func TestStartFailureOfANewEngineIsTheEngines(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	breakPacks(t, e, "start")
	if err := e.Load(packID); err == nil {
		t.Fatal("the broken start loaded")
	}
	e.mu.Lock()
	broken := e.packFaultLocked()
	e.mu.Unlock()
	if broken == "" {
		t.Error("Caldera, which never loaded a model here, is not kept as not working after it stopped at start")
	}
}

// Basalt takes NVIDIA's cuBLAS 13 from llama.cpp's CUDA 13 build. When that
// build could not be had, Basalt waits for the download: it is not kept as
// not running here, and the next setup tries again (L1-H3). The check below
// is a stand-in for Basalt's own, since no card is present.
func TestFailedCUDADownloadLeavesBasaltWaiting(t *testing.T) {
	rtx5090 := mt.Computer{RAMGiB: 64, DiskGB: 900, Driver: "595.10", NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce RTX 5090", CUDA: "12.0", MiB: 32607}}}
	e := newEngine(t, rtx5090)
	if c := e.choice(); c.Engine != "basalt" {
		t.Fatalf("Basalt is not chosen: %+v", c)
	}
	if s := e.suitable(); s[0] != "cuda13" {
		t.Fatalf("suitable: %v", s)
	}
	dir := e.Packs.Folder("basalt")
	os.Remove(filepath.Join(dir, "saya-ready")) // Basalt is not set up yet; its files are in place
	os.Remove(filepath.Join(dir, "bin", "basalt"))
	// Basalt's doctor, as the real one behaves: cuBLAS 13 must be in the library folder.
	doctor := "#!/bin/sh\nif [ -e \"${LD_LIBRARY_PATH%%:*}/libcublas.so.13\" ]; then echo '{\"checks\":[{\"id\":\"cublas\",\"status\":\"ok\"}]}'; else echo '{\"checks\":[{\"id\":\"cublas\",\"status\":\"fail\",\"message\":\"cuBLAS 13 did not load\"}]}'; exit 1; fi\n"
	os.WriteFile(filepath.Join(dir, "bin", "basalt"), []byte(doctor), 0o755)
	uv := filepath.Join(e.Home.Engines(), "uv-0.11.32")
	os.MkdirAll(uv, 0o755)
	os.WriteFile(filepath.Join(uv, "uv"), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	// The CUDA 13 build cannot be had: the folder given holds no files, as a download that failed.
	err := e.Setup(t.TempDir())
	if err == nil || !carriesOn(err) {
		t.Errorf("setup ends with %v (%s), which is not carried on with next time", err, fault.Of(err))
	}
	e.mu.Lock()
	why := e.packFaultLocked()
	e.mu.Unlock()
	if why != "" {
		t.Errorf("after the CUDA 13 build could not be had, Basalt is kept as not working here: %s", why)
	}
	// Once the libraries are there, the next setup finishes Basalt.
	libs := e.Runtime.Folder("cuda13")
	os.MkdirAll(libs, 0o755)
	os.WriteFile(filepath.Join(libs, "libcublas.so.13"), nil, 0o644)
	os.Symlink(filepath.Join(e.Home.Engines(), llama.Version, "vulkan", "llama-server"), filepath.Join(libs, "llama-server"))
	if err := e.Setup(""); err != nil {
		t.Errorf("the next setup, with the libraries in place: %v", err)
	}
	if !e.Packs.Installed("basalt", e.choice().Chip) {
		t.Error("Basalt is not set up once its libraries are there")
	}
}

// With an older NVIDIA card beside it, llama.cpp uses its CUDA 12 build, and
// setup still gets the CUDA 13 build for Basalt's libraries.
func TestBasaltGetsItsLibrariesBesideCUDA12(t *testing.T) {
	c := mt.Computer{RAMGiB: 64, DiskGB: 900, Driver: "595.10", NVIDIA: []mt.NVIDIA{
		{Name: "NVIDIA GeForce RTX 5090", CUDA: "12.0", MiB: 32607}, {Name: "NVIDIA GeForce GTX 1080", CUDA: "6.1", MiB: 8192}}}
	e := newEngine(t, c)
	if s := e.suitable(); s[0] != "cuda12" || e.choice().Engine != "basalt" {
		t.Fatalf("suitable %v, choice %+v", e.suitable(), e.choice())
	}
	os.Remove(filepath.Join(e.Packs.Folder("basalt"), "saya-ready"))
	from := t.TempDir() // no files: the downloads fail, and setup says which
	e.Setup(from)
	e.mu.Lock()
	var said []string
	for _, ev := range e.events {
		said = append(said, ev.Text)
	}
	e.mu.Unlock()
	if !slices.ContainsFunc(said, func(s string) bool { return strings.Contains(s, "NVIDIA CUDA 13 is left out") }) {
		t.Errorf("setup did not try to get the CUDA 13 build for Basalt: %q", said)
	}
}

// A Ryzen AI Max (gfx1151) with 96 GB set aside for graphics in the BIOS, as
// is usual for running models on it, leaves about 31 GiB to Linux. The 96 GB
// count as the card's own memory, for packs and for llama.cpp (L1-M3).
func TestRyzenAIMaxWithMemorySetAside(t *testing.T) {
	strix := mt.Computer{RAMGiB: 31, DiskGB: 900, AMD: []mt.AMD{{Device: "1586", GFX: 110501, MiB: 96 << 10, GTT: 15 << 10}}}
	e := newEngine(t, strix)
	if c := e.choice(); c.Engine != "caldera" {
		t.Fatalf("Caldera is not chosen: %+v", c)
	}
	o := offer(e, entry(t, "qwen4-35b"))
	if o.Engine != "caldera" || o.Variant != "NVFP4" {
		t.Errorf("with 96 GB of graphics memory, Qwen 4 is offered as %s %s, not Caldera NVFP4: %s", o.Engine, o.Variant, o.Why)
	}
	nv := entry(t, "qwen4-35b").Packs[len(entry(t, "qwen4-35b").Packs)-1]
	card := e.choice().Card
	e.mu.Lock()
	a := entry(t, "qwen4-35b").RatePack(nv, e.roomLocked(card), e.contextLocked())
	r := e.roomLocked(-1)
	e.mu.Unlock()
	if a.Fit != "good" {
		t.Errorf("NVFP4 (21.4 GiB) is refused on 96 GiB of graphics memory: %s", a.Why)
	}
	if r.Card == 0 {
		t.Errorf("llama.cpp's room leaves out the 96 GB of built-in graphics memory: %+v", r)
	}
}

// Built-in graphics that share the system's memory stay out of llama.cpp's
// room, as before.
func TestSharedBuiltInGraphicsStayOutOfLlamasRoom(t *testing.T) {
	apu := mt.Computer{RAMGiB: 96, DiskGB: 900, AMD: []mt.AMD{{Device: "1586", GFX: 110501, MiB: 512, GTT: 90000}}}
	e := newEngine(t, apu)
	e.mu.Lock()
	r := e.roomLocked(-1)
	e.mu.Unlock()
	if r.Card != 0 {
		t.Errorf("shared built-in graphics count for llama.cpp: %+v", r)
	}
}
