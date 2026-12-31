package saya

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/adapter/strata/stratatest"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	mt "dollhouse/engine/internal/machine/machinetest"
)

const (
	qwenPack = "a/Qwen4-35B-A3B-NVFP4.basalt"
	qwenSTQ  = "b/Qwen4-35B-A3B-STQ-3.000bpw-16GB.basalt"
	qwenGGUF = "c/Qwen4-35B-A3B-UD-Q4_K_XL.gguf"
	packID   = "qwen4-35b-a3b-nvfp4-pack"
	ggufID   = "qwen4-35b-a3b-ud-q4-k-xl"
)

func give(t *testing.T, e *Engine, files ...string) {
	t.Helper()
	for _, f := range files {
		p := filepath.Join(e.Home.Models(), f)
		if strings.HasSuffix(f, ".basalt") {
			writePack(t, p, "qwen4exp")
		} else {
			writeGGUF(t, p, "qwen4exp")
		}
	}
	e.Rescan()
}

// started lists the options of every model server that was started.
func started(t *testing.T) [][]string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "started"))
	var out [][]string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var a []string
		if json.Unmarshal([]byte(l), &a) == nil {
			out = append(out, a)
		}
	}
	return out
}

func has(args []string, name, value string) bool {
	i := slices.Index(args, name)
	return i >= 0 && i+1 < len(args) && args[i+1] == value
}

// Every engine and size is chosen by the card and the system memory together.
func TestWhatSuitsEachComputer(t *testing.T) {
	amd := func(ram int, device string, gfx, mib int) mt.Computer {
		return mt.Computer{RAMGiB: ram, DiskGB: 900, AMD: []mt.AMD{{Device: device, GFX: gfx, MiB: mib}}}
	}
	nvidia := func(ram int, name, cuda string, mib int) mt.Computer {
		return mt.Computer{RAMGiB: ram, DiskGB: 900, Driver: "595.10", NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce " + name, CUDA: cuda, MiB: mib}}}
	}
	rx6900 := func(ram int) mt.Computer { return amd(ram, "73bf", 100300, 16368) }
	rx7900 := func(ram int) mt.Computer { return amd(ram, "744c", 110000, 24560) }
	const qwen, muse = "qwen4-35b", "muse-glimmer-1.5"
	for _, c := range []struct {
		name     string
		computer mt.Computer
		model    string
		want     string // engine, size and how well it runs
		says     string
	}{
		{"6900 XT, 8 GB", rx6900(8), qwen, "llama UD-IQ2_XXS good", ""},  // Strata would read from the drive
		{"6900 XT, 16 GB", rx6900(16), qwen, "llama UD-IQ4_XS good", ""}, // Strata's word table would not fit
		{"6900 XT, 24 GB", rx6900(24), qwen, "llama UD-Q4_K_XL good", ""},
		{"6900 XT, 28 GB", rx6900(28), qwen, "strata Strata Compact good", "close other large programs"},
		{"6900 XT, 32 GB", rx6900(32), qwen, "strata Strata Compact good", ""},
		{"6900 XT, 64 GB", rx6900(64), qwen, "strata Strata Compact good", ""},
		{"6900 XT, 16 GB", rx6900(16), muse, "caldera STQ 3.0 good", ""},
		{"6900 XT, 32 GB", rx6900(32), muse, "caldera STQ 3.0 good", ""},
		{"6900 XT, 64 GB", rx6900(64), muse, "caldera STQ 3.0 good", ""},
		{"7900 XTX, 8 GB", rx7900(8), qwen, "llama UD-IQ4_XS good", "no size of this model that fits"},
		{"7900 XTX, 16 GB", rx7900(16), qwen, "caldera NVFP4 good", "completely"},
		{"7900 XTX, 64 GB", rx7900(64), qwen, "caldera NVFP4 good", ""},
		{"7900 XTX, 16 GB", rx7900(16), muse, "caldera STQ 3.5 good", ""},
		{"RX 6600, 8 GB", amd(8, "73ff", 100302, 8176), qwen, "llama  none", "Even the smallest"}, // Strata would read from the drive
		{"RX 6600, 32 GB", amd(32, "73ff", 100302, 8176), qwen, "llama UD-IQ3_XXS good", ""},
		{"RX 6600, 64 GB", amd(64, "73ff", 100302, 8176), qwen, "strata Strata Compact good", ""},
		{"RX 6600, 16 GB", amd(16, "73ff", 100302, 8176), qwen, "llama UD-IQ2_XXS good", ""},
		{"RX 6600, 64 GB", amd(64, "73ff", 100302, 8176), muse, "llama UD-IQ2_XXS slow", "replies come slowly"},
		{"5090", nvidia(64, "RTX 5090", "12.0", 32607), qwen, "basalt STQ 4.0 good", ""},
		{"5090", nvidia(64, "RTX 5090", "12.0", 32607), muse, "basalt STQ 3.5 good", ""},
		{"5060, 16 GB", nvidia(16, "RTX 5060", "12.0", 8151), qwen, "llama UD-IQ2_XXS good", ""}, // Basalt keeps the rest in system memory
		{"5060, 32 GB", nvidia(32, "RTX 5060", "12.0", 8151), qwen, "basalt STQ 2.5 good", ""},
		{"4090", nvidia(64, "RTX 4090", "8.9", 24564), qwen, "llama UD-Q6_K_XL good", ""},
		{"4060, 64 GB", nvidia(64, "RTX 4060", "8.9", 8188), qwen, "llama UD-IQ3_XXS good", ""}, // not the 63 GB file
		{"4060, 64 GB", nvidia(64, "RTX 4060", "8.9", 8188), muse, "llama UD-IQ2_XXS slow", "graphics card and this one has 8 GB"},
		{"4060, 8 GB", nvidia(8, "RTX 4060", "8.9", 8188), qwen, "llama  none", "Even the smallest"},
		{"no card, 64 GB", mt.Computer{RAMGiB: 64, DiskGB: 900}, qwen, "llama UD-IQ2_XXS slow", "Without a graphics card"},
		{"no card, 8 GB", mt.Computer{RAMGiB: 8, DiskGB: 900}, qwen, "llama  none", "system memory"},
		{"container on a big computer", mt.Computer{RAMGiB: 64, LimitGiB: 8, DiskGB: 900}, qwen, "llama  none", "has 8 GB"},
	} {
		t.Run(c.name+", "+c.model, func(t *testing.T) {
			e := newEngine(t, c.computer)
			i := slices.IndexFunc(catalog, func(x library.Entry) bool { return x.ID == c.model })
			o := e.offerLocked(catalog[i])
			if got := o.Engine + " " + o.Variant + " " + o.Fit; got != c.want || !strings.Contains(o.Why, c.says) || o.Why == "" {
				t.Errorf("got %s, want %s: %s", got, c.want, o.Why)
			}
		})
	}
}

func TestDoesNotDownloadWhatCannotFit(t *testing.T) {
	e := newEngine(t, mt.Computer{RAMGiB: 16, DiskGB: 900, Driver: "595.10", NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce RTX 5060", CUDA: "12.0", MiB: 8151}}})
	for _, v := range []string{"UD-Q8_K_XL", "STQ 4.0", "STQ 2.5"} {
		if _, err := e.Get("qwen4-35b", v); err == nil || !strings.Contains(err.Error(), "does not fit this computer") {
			t.Errorf("%s: %v", v, err)
		}
	}
}

func TestPackFirstThenLlama(t *testing.T) {
	for _, c := range []struct{ how, says string }{{"", ""}, {"start", "not supported"}, {"nonsense", "startup recall check failed twice"}} {
		t.Run("broken: "+c.how, func(t *testing.T) {
			e := newEngine(t, rx7900xtx)
			give(t, e, qwenPack, qwenGGUF)
			if c.how != "" {
				breakPacks(t, e, c.how)
			}
			id, err := e.Pick("", "")
			if err != nil || id != packID {
				t.Fatalf("picked %q, %v", id, err)
			}
			if err := e.Load(id); err != nil {
				t.Fatal(err)
			}
			want := "caldera"
			if c.how != "" {
				want = "vulkan"
				if n := len(e.events) - 1; !strings.Contains(e.events[n-1].Text+e.events[max(n-2, 0)].Text, c.says) {
					t.Errorf("the reason is missing: %+v", e.events)
				}
			}
			if got := e.running[id].recipe.Build; got != want {
				t.Errorf("runs on %s, want %s", got, want)
			}
		})
	}
}

// An answer counts only when the wanted word stands on its own.
func TestSays(t *testing.T) {
	for _, c := range []struct {
		text, want string
		yes        bool
	}{
		{"43", "43", true},
		{"The answer is 43.", "43", true},
		{"43 lantern 7491", "lantern", true},
		{"Lantern", "lantern", true},
		{"the harbour code is 7491", "7491", true},
		{"143", "43", false},
		{"430", "43", false},
		{"!!!!!!!!", "7491", false},
		{"", "43", false},
	} {
		if got := says(c.text, c.want); got != c.yes {
			t.Errorf("says(%q, %q) = %v, want %v", c.text, c.want, got, c.yes)
		}
	}
}

func TestPackWithoutStandInSaysWhatHelps(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	breakPacks(t, e, "start")
	if err := e.Load(packID); err == nil || !strings.Contains(err.Error(), "GGUF") {
		t.Fatal(err)
	}
}

func TestOldRadeonRefusesQwenPack(t *testing.T) {
	e := newEngine(t, rx6900xt)
	give(t, e, qwenPack, qwenGGUF)
	if id, _ := e.Pick("", ""); id != ggufID {
		t.Errorf("picked %s", id)
	}
	if err := e.Load(packID); err != nil { // asked for by name: the GGUF file stands in
		t.Fatal(err)
	}
	if e.running[packID].recipe.Build != "vulkan" {
		t.Error("it should run on llama.cpp")
	}
}

func TestStrataRunsQwenOnTheOldRadeon(t *testing.T) {
	for _, broken := range []string{"", "fail", "mute"} {
		t.Run("broken: "+broken, func(t *testing.T) {
			e := newEngine(t, rx6900xt)
			base, control := stratatest.New(t)
			e.strataBase = base
			give(t, e, qwenGGUF)
			if broken != "" {
				os.WriteFile(filepath.Join(control, broken), nil, 0o644)
			}
			id, err := e.Get("qwen4-35b", "Strata Compact")
			if err != nil {
				t.Fatal(err)
			}
			r := e.running[id]
			if want := map[bool]string{true: "strata", false: "vulkan"}[broken == ""]; r.recipe.Build != want {
				t.Fatalf("runs on %s, want %s: %+v", r.recipe.Build, want, e.events)
			}
			if broken != "" {
				return
			}
			w := httptest.NewRecorder()
			ask := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"auto","messages":[{"role":"user","content":"hi"}]}`))
			m, _ := e.module("aria")
			if e.pass(w, ask, m); w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if err := e.Unload(id); err != nil {
				t.Fatal(err)
			}
			if st := e.strata().Status(context.Background(), adapter.Endpoint{URL: r.url}); st.Running {
				t.Error("Strata still runs")
			}
			again, err := New(e.Home, rx6900xt.Source(t))
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			if _, _, ok := again.model(id); !ok {
				t.Error("the model is forgotten after a restart")
			}
		})
	}
}

func TestLeaseMakesRoomAndModelComesBackSmaller(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	if err := e.Load(ggufID); err != nil {
		t.Fatal(err)
	}
	l, err := e.Lease(context.Background(), "aria", 12000, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) && len(started(t)) < 2 {
		time.Sleep(50 * time.Millisecond)
	}
	all := started(t)
	if len(all) != 2 || !has(all[1], "--fit-target", "13024") {
		t.Fatalf("it should be loaded again and leave 12000 MiB more alone: %v", all)
	}
	if _, err := e.Lease(context.Background(), "mira", 30000, 0, 0); err == nil {
		t.Error("promised more than the card has")
	}
	if e.EndLease(l.ID, "mira") {
		t.Error("another module ended the promise")
	}
	if !e.EndLease(l.ID, "aria") {
		t.Error("the promise could not be ended")
	}
}

func waitTuned(e *Engine) {
	// Halving screens up to 24 settings and confirms the winner, so one
	// tuning pass starts the model some forty times, and every start pays
	// for the process and the health polling. On a slow computer, or with
	// the race detector on, that takes minutes; the wait is long enough for
	// those, and still short enough to notice a tuning that never ends.
	deadline := time.Now().Add(120 * time.Second)
	for ; time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		e.mu.Lock()
		busy := e.tuning != nil
		e.mu.Unlock()
		if !busy {
			break
		}
	}
	// The tuning is over before the models it unloaded are back: it loads
	// them again afterwards, and each of those loads counts as a request when
	// it lets go of its model. A test that sets the time of the last request
	// waits for those loads too, or one of them can land just after and undo it.
	done := make(chan struct{})
	go func() { e.tunes.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Until(deadline)):
	}
}

func TestTuningIsNotFooledByABusyStart(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	os.WriteFile(filepath.Join(os.Getenv("SAYA_TEST_DIR"), "busy"), nil, 0o644)
	if err := e.Tune(ggufID, false); err != nil {
		t.Fatal(err)
	}
	waitTuned(e)
	m, _, _ := e.model(ggufID)
	plain := e.plain(m)
	e.mu.Lock()
	rec := e.state.Tuned[e.tuneKeyLocked(m)]
	e.mu.Unlock()
	if rec.Best != plain || rec.Before.Write != 40 || rec.After.Write != 40 {
		t.Errorf("a slow first measurement counted as a gain: %+v", rec)
	}
	// Nothing was kept, so what is kept is the start, and the trials say so.
	if len(rec.Trials) == 0 || rec.Trials[0].Label != "Starting settings" || !rec.Trials[0].Kept {
		t.Errorf("the start that was kept is not marked kept: %+v", rec.Trials)
	}
}

func TestTuningKeepsWhatIsFaster(t *testing.T) {
	for id, want := range map[string]string{packID: "dflash2", ggufID: ""} {
		t.Run(id, func(t *testing.T) {
			e := newEngine(t, rx7900xtx)
			give(t, e, qwenPack, qwenGGUF)
			if err := e.Tune(id, false); err != nil {
				t.Fatal(err)
			}
			waitTuned(e)
			m, _, _ := e.model(id)
			e.mu.Lock()
			rec, ok := e.state.Tuned[e.tuneKeyLocked(m)]
			e.mu.Unlock()
			if !ok || rec.After.Write < 80 || rec.Best.Draft != want || (want == "" && rec.Best.Batch != 1024) {
				t.Fatalf("tuned: %v %+v", ok, rec)
			}
			if !strings.Contains(rec.Quality, "22 questions") {
				t.Errorf("the record does not say what the private suite measured: %q", rec.Quality)
			}
			// A faster change won: the start is no longer what is kept, and
			// the trials say what the record keeps.
			if rec.Trials[0].Kept {
				t.Errorf("the start is marked kept although a faster change won: %+v", rec.Trials[0])
			}
			if last := rec.Trials[len(rec.Trials)-1]; !last.Kept {
				t.Errorf("the winning trial does not say it was kept: %+v", last)
			}
			again, err := New(e.Home, rx7900xtx.Source(t)) // it survives a restart
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			read := want // a finished tuning that kept no way to guess ahead is read as the engine's own way
			if read == "" {
				read = llama.DraftOwn
			}
			if r, tuned := again.recipe(m); !tuned || r.Draft != read {
				t.Errorf("after a restart: %v %+v", tuned, r)
			}
		})
	}
}

// A settings change mid-tuning moves neither the goal the rounds were
// weighed by nor the key the record is kept under: tuning that the user
// started is not cancelled, so the record must describe what was measured,
// not what the settings became by the end.
func TestTuningKeepsWhatItsStartDecided(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	m, _, _ := e.model(ggufID)
	e.mu.Lock()
	want := e.tuneKeyLocked(m) // the goal and the mode of the start
	e.mu.Unlock()
	if err := e.Tune(ggufID, false); err != nil {
		t.Fatal(err)
	}
	// The user changes their mind while the tuning runs.
	e.mu.Lock()
	e.state.Settings.Goal, e.state.Settings.Mode = "many", "performance"
	e.mu.Unlock()
	waitTuned(e)
	e.mu.Lock()
	rec, ok := e.state.Tuned[want]
	later := e.state.Tuned[e.tuneKeyLocked(m)]
	e.mu.Unlock()
	if !ok {
		t.Fatal("the record was kept under the key of the end, not of the start")
	}
	if later.Best.Build != "" {
		t.Error("a second record was kept under the new key")
	}
	if rec.Goal != "balanced" {
		t.Errorf("the record says goal %q; every round was weighed by %q", rec.Goal, "balanced")
	}
}

// The goal the mode works toward is the goal the record says and the goal
// the rounds were weighed by, not the user's goal the mode overrides.
func TestTuningScoresTheGoalTheModeWorksToward(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	m, _, _ := e.model(ggufID)
	e.mu.Lock()
	e.state.Settings.Goal, e.state.Settings.Mode = "many", "performance"
	key := e.tuneKeyLocked(m)
	e.mu.Unlock()
	if err := e.Tune(ggufID, false); err != nil {
		t.Fatal(err)
	}
	waitTuned(e)
	e.mu.Lock()
	rec, ok := e.state.Tuned[key]
	e.mu.Unlock()
	if !ok || rec.Best.Build == "" {
		t.Fatalf("nothing was kept from the tuning: %v %+v", ok, rec)
	}
	if rec.Goal != "fast" {
		t.Errorf("the record says goal %q; performance mode works toward %q", rec.Goal, "fast")
	}
}

func TestModulesNeedTheirKey(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	key, err := e.NewKey("aria")
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	cookie, token := windowToken(t, e, s.URL)
	call := func(method, path, key, body string, head ...string) (int, string) {
		r, _ := http.NewRequest(method, s.URL+path, strings.NewReader(body))
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		for i := 0; i+1 < len(head); i += 2 {
			r.Header.Set(head[i], head[i+1])
		}
		a, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer a.Body.Close()
		var b bytes.Buffer
		b.ReadFrom(a.Body)
		return a.StatusCode, b.String()
	}
	const ask = `{"messages":[{"role":"user","content":"hi"}]}`
	for name, c := range map[string]struct {
		method, path, key string
		head              []string
		want              int
	}{
		"no key":               {"POST", "/v1/chat/completions", "", nil, 401},
		"wrong key":            {"POST", "/v1/chat/completions", "saya-x", nil, 401},
		"right key":            {"POST", "/v1/chat/completions", key, nil, 200},
		"no relay to modules":  {"POST", "/saya/v1/modules/mira/connect", key, nil, 404},
		"no raw calls":         {"GET", "/saya/v1/modules/mira/call/x", key, nil, 404},
		"controls, no header":  {"POST", "/api/rescan", "", nil, 403},
		"controls, other site": {"POST", "/api/rescan", "", []string{"X-Saya", "1", "Origin", "https://example.com"}, 403},
		"controls, no cookie":  {"POST", "/api/rescan", "", []string{"X-Saya", "1"}, 403},
		"controls":             {"POST", "/api/rescan", "", []string{"X-Saya", token, "Cookie", cookie}, 200},
		"the page":             {"GET", "/", "", nil, 200},
	} {
		if got, body := call(c.method, c.path, c.key, ask, c.head...); got != c.want {
			t.Errorf("%s: %d %s", name, got, body)
		}
	}
	if e.links["aria"].Requests != 1 || e.links["aria"].Tokens != 20 {
		t.Errorf("not counted: %+v", e.links["aria"])
	}
}

func TestConnectStartsAModule(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	e.Address = s.URL
	m, _ := e.module("aria")
	m.Command, m.VRAM = `curl -s -X POST -H "Authorization: Bearer $SAYA_KEY" -d '{"url":"http://127.0.0.1:9"}' "$SAYA_URL/saya/v1/hello" && sleep 60`, 4096
	if _, err := e.SaveModule(m); err != nil {
		t.Fatal(err)
	}
	if err := e.Connect(context.Background(), "aria"); err != nil {
		t.Fatal(err)
	}
	if len(e.leases) != 1 || e.links["aria"].State != "connected" {
		t.Errorf("%+v %+v", e.leases, e.links["aria"])
	}
	e.Disconnect("aria")
	if len(e.leases) != 0 {
		t.Error("its memory was not given back")
	}
	m.Command = "echo broken; exit 1"
	e.SaveModule(m)
	if err := e.Connect(context.Background(), "aria"); err == nil || !strings.Contains(err.Error(), "broken") || len(e.leases) != 0 {
		t.Errorf("%v %+v", err, e.leases)
	}
}

func TestTurnsAreFair(t *testing.T) {
	g := newGate(&fair{}, 1)
	ctx := context.Background()
	if err := g.enter(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	order := make(chan string, 40)
	for range 20 {
		for who, priority := range map[string]int{"high": 3, "low": 1} {
			go func() {
				g.enter(ctx, who)
				order <- who
				g.leave(who, 1, priority)
			}()
		}
	}
	for deadline := time.Now().Add(5 * time.Second); g.queue() < 40 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	g.leave("first", 1, 2)
	high, low := 0, 0
	for range 20 {
		if <-order == "high" {
			high++
		} else {
			low++
		}
	}
	if high < 15 || low < 1 {
		t.Errorf("of the first 20 turns, high had %d and low %d", high, low)
	}
}

func TestInterruptedSetupCarriesOn(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.Close() // as when the computer is turned off during the setup
	e.Begin("qwen4-35b", "")
	again, err := New(e.Home, rx7900xtx.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if !again.Snapshot().Beginning {
		t.Error("the setup is forgotten")
	}
}

func TestDamagedSettingsDoNotStopSaya(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.Close()
	os.WriteFile(e.Home.file(), []byte(`{"modules":[`), 0o600)
	again, err := New(e.Home, rx7900xtx.Source(t))
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if len(again.Snapshot().Modules) == 0 {
		t.Error("the usual modules are missing")
	}
	if kept, _ := filepath.Glob(e.Home.file() + ".damaged-*"); len(kept) != 1 {
		t.Error("the damaged file was thrown away")
	}
}

// The snapshot says what is known about a model with experts, and nothing
// about a model without them. Which expert answered which word is not
// reported by the engines, so it is not claimed here either.
func TestMoeView(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack, qwenGGUF)
	views := map[string]*moeView{}
	for _, m := range e.Snapshot().Models {
		views[m.ID] = m.MoE
	}
	pack := views[packID]
	if pack == nil {
		t.Fatal("the model with experts has no MoE view")
	}
	if pack.Experts != 256 {
		t.Errorf("Experts = %d, wanted 256", pack.Experts)
	}
	if pack.ExpertMiB != 0 { // the fake pack counts experts but holds no expert bytes
		t.Errorf("ExpertMiB = %d, wanted 0", pack.ExpertMiB)
	}
	if views[ggufID] != nil {
		t.Errorf("a model without experts has an MoE view: %+v", views[ggufID])
	}
}

// flakySMI is a computer whose nvidia-smi fails while fail is set, and which
// counts its runs.
func flakySMI(t *testing.T, e *Engine, c mt.Computer) (fail *atomic.Bool, runs *atomic.Int32) {
	src := c.Source(t)
	run := src.Run
	fail, runs = &atomic.Bool{}, &atomic.Int32{}
	src.Run = func(name string, args ...string) (string, error) {
		if name == "nvidia-smi" {
			runs.Add(1)
			if fail.Load() {
				return "Unable to determine the device handle for GPU0000:01:00.0: Unknown Error\n", errors.New("exit status 255")
			}
		}
		return run(name, args...)
	}
	e.source = src
	return fail, runs
}

// Housekeeping looks at the whole computer once a minute and in between reads
// only what is free, and one failed nvidia-smi does not hide the cards: the
// last good list is kept until a second look agrees (L1-M10).
func TestOneFailedCardReadDoesNotHideTheCards(t *testing.T) {
	rtx := mt.Computer{RAMGiB: 64, DiskGB: 900, Driver: "595.10", NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564}}}
	e := newEngine(t, rtx)
	fail, runs := flakySMI(t, e, rtx)
	working := func() bool {
		e.mu.Lock()
		defer e.mu.Unlock()
		return len(e.computer.Cards) == 1 && e.computer.Cards[0].Problem == ""
	}
	now := time.Now()
	e.glance(now)
	if n := runs.Load(); n != 1 {
		t.Errorf("a glance between whole looks ran nvidia-smi %d times, want once", n)
	}
	fail.Store(true)
	e.glance(now.Add(lookEvery)) // a whole look, and nvidia-smi fails once
	if !working() {
		t.Errorf("one failed nvidia-smi hid the card: %+v", e.computer.Cards)
	}
	fail.Store(false)
	e.glance(now.Add(lookEvery + 5*time.Second))
	if !working() {
		t.Errorf("the card is not back after nvidia-smi answered again: %+v", e.computer.Cards)
	}
	fail.Store(true) // now it keeps failing: the second look is believed
	e.glance(now.Add(3 * lookEvery))
	e.glance(now.Add(3*lookEvery + 5*time.Second))
	if working() {
		t.Error("a card that stays unreadable is still shown as working")
	}
}
