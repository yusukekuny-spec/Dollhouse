package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/adapter/strata/stratatest"
	"dollhouse/engine/internal/gateway"
	mt "dollhouse/engine/internal/machine/machinetest"
	"dollhouse/engine/internal/state"
)

func TestMain(m *testing.M) { stratatest.Main(m) }

type fakeAddress struct{ running bool }

func (f *fakeAddress) Start(state.Store, state.State) error { f.running = true; return nil }
func (f *fakeAddress) Stop(state.Store) error               { f.running = false; return nil }
func (f *fakeAddress) Running(state.Store) bool             { return f.running }

type server struct {
	*App
	t       *testing.T
	control string
	out     *bytes.Buffer
}

var card = mt.NVIDIA{Name: "NVIDIA GeForce RTX 4090", CUDA: "8.9", MiB: 24564}

func newServer(t *testing.T, c mt.Computer) *server {
	engine, control := stratatest.New(t)
	out := &bytes.Buffer{}
	return &server{t: t, control: control, out: out, App: &App{
		In: strings.NewReader(""), Out: out, Err: out, Source: c.Source(t), Engines: adapter.Registry{engine},
		Store: state.Store{Home: filepath.Join(t.TempDir(), "home")}, Address: &fakeAddress{},
	}}
}

func home(t *testing.T) *server {
	return newServer(t, mt.Computer{RAMGiB: 64, DiskGB: 500, Driver: "580.95.05", NVIDIA: []mt.NVIDIA{card}})
}

// run runs a command, checks its exit code and returns what it printed.
func (s *server) run(want int, args ...string) string {
	s.t.Helper()
	s.out.Reset()
	if got := s.Run(context.Background(), args); got != want {
		s.t.Fatalf("engine %s: exit code %d, want %d\n%s", strings.Join(args, " "), got, want, s.out)
	}
	return s.out.String()
}

func (s *server) report() Report {
	s.t.Helper()
	var r Report
	if err := json.Unmarshal([]byte(s.run(0, "status", "--json")), &r); err != nil {
		s.t.Fatal(err)
	}
	return r
}

func (s *server) set(name string, on bool) {
	p := filepath.Join(s.control, name)
	if on {
		os.WriteFile(p, nil, 0o644)
	} else {
		os.Remove(p)
	}
}

func contains(t *testing.T, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("%q is missing from:\n%s", w, text)
		}
	}
}

func TestWholeLife(t *testing.T) {
	s := home(t)
	contains(t, s.run(0, "status"), "Nothing is set up yet")
	contains(t, s.run(0, "check"), "Best match: Strata", "Balanced")
	if _, err := os.Stat(s.Store.Home); err == nil {
		t.Error("check changed something")
	}
	contains(t, s.run(0, "setup", "--plan"), "only the plan")
	contains(t, s.run(1, "setup"), "--yes")
	contains(t, s.run(0, "setup", "--yes"), "Ready.", "tokens per second")

	r := s.report()
	if !r.Running || r.Current.Config.Context != 131072 || r.Engine.Context != 131072 || len(r.Problems) != 0 || r.Address != "http://127.0.0.1:8411" {
		t.Fatalf("%+v", r)
	}
	contains(t, s.run(0, "status", "--test"), "is running", "none found")

	s.run(0, "use", "--goal", "fast")
	s.run(0, "use", "--users", "3") // keeps the goal
	if c := s.report().Current; c.Config.Context != 32768 || c.Config.Users != 3 || c.Asked.Goal != "fast" {
		t.Errorf("%+v", c)
	}
	s.run(0, "undo")
	if c := s.report().Current.Config; c.Users != 1 {
		t.Errorf("undo: %+v", c)
	}
	s.run(0, "use", "auto")
	if c := s.report().Current; c.Config.Context != 131072 || c.Asked.Goal != "" {
		t.Errorf("auto: %+v", c)
	}

	s.run(0, "stop")
	if r := s.report(); r.Running || r.Engine.Running {
		t.Error("still running after stop")
	}
	s.run(0, "start")
	contains(t, s.run(0, "start"), "already running")
	if !s.report().Running {
		t.Error("not running after start")
	}
}

func TestStrataGetsTheRightOptions(t *testing.T) {
	s := home(t)
	s.run(0, "setup", "--yes", "--context", "64k", "--users", "2")
	b, _ := os.ReadFile(filepath.Join(s.control, "calls"))
	var args []string
	json.Unmarshal(bytes.SplitN(b, []byte("\n"), 2)[0], &args)
	line := strings.Join(args, " ")
	contains(t, line, "launch --family qwen4-35b-a3b --model Balanced --context 65536", "--access local", "--parallel 2", "--gpu 0", "--backend nvidia", "--no-tui")
	if strings.Contains(line, "eng_") {
		t.Error("the key is visible in the list of running programs")
	}
}

func TestFailedChangeGoesBack(t *testing.T) {
	for _, fault := range []string{"mute", "fail", "no-engine"} {
		t.Run(fault, func(t *testing.T) {
			s := home(t)
			s.run(0, "setup", "--yes")
			before := s.report().Current
			// The fault ends when the old setup is started again.
			s.set(fault, true)
			s.Out = writerFunc(func(p []byte) {
				if strings.Contains(string(p), "Going back") {
					s.set(fault, false)
				}
				s.out.Write(p)
			})
			contains(t, s.run(1, "use", "--goal", "long"), "running again")
			r := s.report()
			if !r.Running || r.Current.Config.Context != before.Config.Context {
				t.Errorf("%+v", r)
			}
			contains(t, s.run(1, "undo"), "no earlier setup")
		})
	}
}

type writerFunc func([]byte)

func (f writerFunc) Write(p []byte) (int, error) { f(p); return len(p), nil }

func TestFailedFirstSetupKeepsNothing(t *testing.T) {
	s := home(t)
	s.set("fail", true)
	contains(t, s.run(1, "setup", "--yes"), "not enough device memory", "not kept")
	contains(t, s.run(0, "status"), "Nothing is set up yet")
}

func TestStatusSaysWhatIsWrong(t *testing.T) {
	s := home(t)
	s.run(0, "setup", "--yes")
	s.set("mute", true)
	contains(t, s.run(0, "status", "--test"), "something else than it was asked")
	stopped := s.Engines[0].Stop(context.Background(), s.Store.Paths(state.State{})) // as after a crash
	if stopped != nil {
		t.Fatal(stopped)
	}
	contains(t, s.run(0, "status"), "should be running but does not answer")
	s.set("mute", false)
	s.run(0, "start")
	other := card
	other.Name = "NVIDIA GeForce RTX 3090"
	s.Source = mt.Computer{RAMGiB: 64, Driver: "580.95.05", NVIDIA: []mt.NVIDIA{other}}.Source(t)
	contains(t, s.run(0, "status"), "changed since this was set up")
}

func TestSetupStopsInTime(t *testing.T) {
	h100 := mt.NVIDIA{Name: "NVIDIA H100 PCIe", CUDA: "9.0", MiB: 81559}
	s := newServer(t, mt.Computer{RAMGiB: 512, DiskGB: 500, Driver: "580.95.05", NVIDIA: []mt.NVIDIA{h100}})
	contains(t, s.run(1, "setup", "--yes"), "--experimental")
	s.run(0, "setup", "--yes", "--experimental")

	s = newServer(t, mt.Computer{RAMGiB: 64, DiskGB: 20, Driver: "580.95.05", NVIDIA: []mt.NVIDIA{card}})
	contains(t, s.run(1, "setup", "--yes"), "too little free disk space")
	s = newServer(t, mt.Computer{RAMGiB: 64, DiskGB: 500})
	contains(t, s.run(1, "setup", "--yes"), "no engine can run here")

	s = home(t)
	s.Interactive = true
	s.In = strings.NewReader("n\n")
	contains(t, s.run(0, "setup"), "Nothing was changed")
	s.In = strings.NewReader("y\n")
	contains(t, s.run(0, "setup"), "Ready.")
}

func TestWrongCommands(t *testing.T) {
	s := home(t)
	for _, args := range [][]string{{"dance"}, {"check", "extra"}, {"check", "--nope"}, {"check", "--context", "many"}} {
		s.run(2, args...)
	}
	for _, args := range [][]string{{"tune"}, {"update"}, {"use", "auto"}, {"use"}, {"undo"}, {"start"}, {"stop"}, {"connect"}, {"connect", "bad/name"}, {"check", "--goal", "x"}} {
		s.run(1, args...)
	}
	s.run(0, "check", "--help")
	s.run(0)
}

func TestSavedComputer(t *testing.T) {
	s := home(t)
	file := filepath.Join(t.TempDir(), "pc.json")
	s.run(0, "check", "--save", file)
	s.Source = mt.Computer{RAMGiB: 8}.Source(t)
	contains(t, s.run(0, "check", "--from", file), "RTX 4090", "Best match: Strata")
	os.WriteFile(file, []byte("{}"), 0o644)
	s.run(1, "check", "--from", file)
}

func TestOneCommandAtATime(t *testing.T) {
	s := home(t)
	unlock, err := s.Store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	contains(t, s.run(1, "setup", "--yes"), "another engine command")
	unlock()
	s.run(0, "setup", "--yes")
}

func TestAppsConnect(t *testing.T) {
	s := home(t)
	s.run(0, "setup", "--yes")
	out := s.run(0, "connect", "laptop")
	key := regexp.MustCompile(`eng_\w+`).FindString(out)
	if b, _ := os.ReadFile(s.Store.Path("keys.json")); key == "" || bytes.Contains(b, []byte(key)) {
		t.Fatal("no key was shown, or it was stored as it is")
	}
	contains(t, s.run(1, "connect", "Laptop"), "already has a key")

	var logged bytes.Buffer
	srv := httptest.NewServer(gateway.New(s.Store, log.New(&logged, "", 0)))
	defer srv.Close()
	ask := func(method, path, key, body string) (int, string, []time.Duration) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		begin := time.Now()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var text strings.Builder
		var at []time.Duration
		buf := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				text.Write(buf[:n])
				at = append(at, time.Since(begin))
			}
			if err == io.EOF {
				return resp.StatusCode, text.String(), at
			}
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	const chat = "/v1/chat/completions"
	code, text, _ := ask("POST", chat, key, `{"model":"local","messages":[{"role":"user","content":"my secret"}]}`)
	if code != 200 || !strings.Contains(text, "29 30") {
		t.Errorf("chat: %d %s", code, text)
	}
	code, text, at := ask("POST", chat, key, `{"model":"airi-local","stream":true}`)
	if code != 200 || !strings.Contains(text, "[DONE]") || at[0] > at[len(at)-1]-200*time.Millisecond {
		t.Errorf("words should arrive one by one: %d %v", code, at)
	}
	_, text, _ = ask("GET", "/v1/models", key, "")
	contains(t, text, `"context_length":131072`, `"images":true`)
	for _, tc := range []struct {
		method, path, key, body string
		want                    int
	}{
		{"POST", chat, "wrong", "{}", 401}, {"POST", chat, "", "{}", 401}, {"POST", chat, key, "hello", 400}, {"POST", chat, key, "null", 400},
		{"GET", chat, key, "", 405}, {"POST", "/v1/unload", key, "{}", 404}, {"POST", "/v1/chat/../unload", key, "{}", 404}, {"GET", "/metrics", key, "", 404}, {"GET", "/health", "", "", 200},
	} {
		if code, text, _ := ask(tc.method, tc.path, tc.key, tc.body); code != tc.want {
			t.Errorf("%s %s: %d, want %d: %s", tc.method, tc.path, code, tc.want, text)
		}
	}
	if strings.Contains(logged.String(), "secret") || !strings.Contains(logged.String(), `"laptop" POST `+chat+" 200") {
		t.Errorf("log: %s", &logged)
	}
	// The address and the key stay the same when the setup changes.
	s.run(0, "use", "--goal", "fast")
	_, text, _ = ask("GET", "/v1/models", key, "")
	contains(t, text, `"context_length":32768`)
	s.run(0, "stop")
	if code, _, _ := ask("POST", chat, key, "{}"); code != 503 {
		t.Errorf("stopped engine: %d", code)
	}
	s.run(0, "connect", "--remove", "laptop")
	if code, _, _ := ask("GET", "/v1/models", key, ""); code != 401 {
		t.Errorf("removed key: %d", code)
	}
}
