package saya

import (
	"bytes"
	"context"
	"encoding/json"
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
	"dollhouse/engine/internal/library"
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

func TestWhatSuitsEachComputer(t *testing.T) {
	rtx := mt.Computer{RAMGiB: 64, DiskGB: 900, Driver: "595.10", NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce RTX 5090", CUDA: "12.0", MiB: 32607}}}
	older := mt.Computer{RAMGiB: 64, DiskGB: 900, Driver: "595.10", NVIDIA: []mt.NVIDIA{{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564}}}
	for name, c := range map[string]struct {
		computer mt.Computer
		model    string
		engine   string
		variant  string
	}{
		"7900 XTX, Qwen": {rx7900xtx, "qwen4-35b", "caldera", "NVFP4"},
		"7900 XTX, Muse": {rx7900xtx, "muse-glimmer-1.5", "caldera", "STQ 3.5"},
		"6900 XT, Qwen":  {rx6900xt, "qwen4-35b", "strata", "Strata Compact"}, // Caldera has no kernels for it there
		"6900 XT, Muse":  {rx6900xt, "muse-glimmer-1.5", "caldera", "STQ 3.0"},
		"5090, Qwen":     {rtx, "qwen4-35b", "basalt", "STQ 4.0"},
		"5090, Muse":     {rtx, "muse-glimmer-1.5", "basalt", "STQ 3.5"},
		"4090, Qwen":     {older, "qwen4-35b", "llama", ""},
		"no card":        {mt.Computer{RAMGiB: 64, DiskGB: 900}, "qwen4-35b", "llama", ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEngine(t, c.computer)
			i := slices.IndexFunc(catalog, func(x library.Entry) bool { return x.ID == c.model })
			o := e.offerLocked(catalog[i])
			if o.Engine != c.engine || o.Variant == "" || (c.variant != "" && o.Variant != c.variant) {
				t.Errorf("got %+v", o)
			}
		})
	}
}

func TestPackFirstThenLlama(t *testing.T) {
	for _, c := range []struct{ how, says string }{{"", ""}, {"start", "not supported"}, {"nonsense", "nonsense"}} {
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
	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		e.mu.Lock()
		busy := e.tuning != nil
		e.mu.Unlock()
		if !busy {
			return
		}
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
			again, err := New(e.Home, rx7900xtx.Source(t)) // it survives a restart
			if err != nil {
				t.Fatal(err)
			}
			defer again.Close()
			if r, tuned := again.recipe(m); !tuned || r.Draft != want {
				t.Errorf("after a restart: %v %+v", tuned, r)
			}
		})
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
		"not a director":       {"POST", "/saya/v1/modules/mira/connect", key, nil, 403},
		"controls, no header":  {"POST", "/api/rescan", "", nil, 403},
		"controls, other site": {"POST", "/api/rescan", "", []string{"X-Saya", "1", "Origin", "https://example.com"}, 403},
		"controls":             {"POST", "/api/rescan", "", []string{"X-Saya", "1"}, 200},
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
	g := newGate(&fair{used: map[string]float64{}}, 1)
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
	if _, err := os.Stat(e.Home.file() + ".damaged"); err != nil {
		t.Error("the damaged file was thrown away")
	}
}
