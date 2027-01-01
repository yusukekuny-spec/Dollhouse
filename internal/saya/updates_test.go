package saya

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/pin"
)

const nextCaldera = "1234567890123456789012345678901234567890"

// offerCaldera puts a newer Caldera beside the one in use, writing at a speed
// and broken in a way, and makes it known.
func offerCaldera(t *testing.T, e *Engine, writes, broken string) string {
	t.Helper()
	dir := e.engineFolder(pin.Caldera, nextCaldera)
	os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	self, _ := os.Executable()
	if err := os.Symlink(self, filepath.Join(dir, "bin", "basalt")); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"saya-ready": "", "bin/writes": writes, "bin/broken": broken} {
		if name == "saya-ready" || text != "" {
			os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
		}
	}
	r := pin.BuiltIn(pin.Caldera)
	r.Version, r.Serial = nextCaldera, r.Serial+1
	e.offered[pin.Caldera] = r
	return dir
}

func withPack(t *testing.T) (*Engine, string) {
	e := newEngine(t, rx7900xtx)
	writePack(t, filepath.Join(e.Home.Models(), "test", "qwen.basalt"), "qwen4exp")
	e.keepPins()
	e.Rescan()
	for _, m := range e.models {
		if m.Error != "" {
			t.Fatal(m.Error)
		}
	}
	return e, e.models[0].ID
}

func TestUpdateAndUndo(t *testing.T) {
	e, id := withPack(t)
	old := e.pins.Get(pin.Caldera)
	folder := offerCaldera(t, e, "60", "")
	if err := e.Load(id); err != nil {
		t.Fatal(err)
	}
	if err := e.UpdateEngine(pin.Caldera, false); err != nil {
		t.Fatal(err)
	}
	use := e.state.Engines[pin.Caldera]
	if e.pins.Get(pin.Caldera).Version != nextCaldera || use.Now.Version != nextCaldera || use.Before == nil || use.Before.Version != old.Version {
		t.Fatalf("in use: %+v", use)
	}
	if !strings.Contains(use.Result, "faster") {
		t.Errorf("result: %s", use.Result)
	}
	if r := e.running[id]; r == nil || r.state != "ready" {
		t.Error("the model was not loaded again")
	}
	if e.Packs.Folder("caldera") != folder {
		t.Error("the new folder is not used")
	}
	// Another start of Saya goes on with it.
	again, err := Look(e.Home, e.source)
	if err != nil || again.pins.Get(pin.Caldera).Version != nextCaldera {
		t.Fatalf("after a restart: %v %v", again.pins.Get(pin.Caldera).Version, err)
	}
	if err := e.UndoEngine(pin.Caldera); err != nil {
		t.Fatal(err)
	}
	if v := e.pins.Get(pin.Caldera).Version; v != old.Version {
		t.Fatalf("after going back: %s", v)
	}
	if r := e.running[id]; r == nil || r.state != "ready" {
		t.Error("the model was not loaded again after going back")
	}
	v := e.Snapshot().Engines[0]
	if v.ID != pin.Caldera || !v.Refused || v.Newer == "" || v.Before != nextCaldera[:7] {
		t.Errorf("view: %+v", v)
	}
}

func TestUpdateRefused(t *testing.T) {
	for name, c := range map[string]struct{ writes, broken, why string }{
		"slow":    {"20", "", "longer"},
		"broken":  {"", "start", "not used"},
		"answers": {"", "nonsense", "worse"},
	} {
		t.Run(name, func(t *testing.T) {
			e, id := withPack(t)
			old := e.pins.Get(pin.Caldera)
			dir := offerCaldera(t, e, c.writes, c.broken)
			if err := e.Load(id); err != nil {
				t.Fatal(err)
			}
			if err := e.UpdateEngine(pin.Caldera, false); err == nil {
				t.Fatal("it was used")
			}
			use := e.state.Engines[pin.Caldera]
			if e.pins.Get(pin.Caldera).Version != old.Version || use.Now.Version != old.Version || use.Refused != nextCaldera || !strings.Contains(use.Result, c.why) {
				t.Fatalf("in use: %+v", use)
			}
			if _, err := os.Stat(dir); err == nil {
				t.Error("the refused version is still on the drive")
			}
			if r := e.running[id]; r == nil || r.state != "ready" || e.packFaultLocked() != "" {
				t.Error("the version before does not go on")
			}
			if e.state.Engines[pin.Caldera].Before != nil {
				t.Error("there is nothing to go back to")
			}
		})
	}
}

// A newer Saya goes on with the engine that is there, and offers its own.
func TestNewSayaKeepsEngine(t *testing.T) {
	e, _ := withPack(t)
	r := pin.BuiltIn(pin.Caldera)
	r.Version, r.Serial = nextCaldera, r.Serial-1
	os.MkdirAll(e.engineFolder(pin.Caldera, nextCaldera), 0o755)
	os.WriteFile(filepath.Join(e.engineFolder(pin.Caldera, nextCaldera), "saya-ready"), nil, 0o644)
	e.change(func(s *State) error { s.Engines[pin.Caldera] = engineUse{Now: r}; return nil })
	again, err := Look(e.Home, e.source)
	if err != nil {
		t.Fatal(err)
	}
	v := again.Snapshot().Engines[0]
	if v.Version != nextCaldera[:7] || v.Newer != pin.BuiltIn(pin.Caldera).Version[:7] {
		t.Errorf("view: %+v", v)
	}
	os.RemoveAll(e.engineFolder(pin.Caldera, nextCaldera)) // gone: back to Saya's own
	if again, _ = Look(e.Home, e.source); again.pins.Get(pin.Caldera).Version != pin.BuiltIn(pin.Caldera).Version {
		t.Error("a version that is not there is in use")
	}
}

func TestEngineList(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	good, err := os.ReadFile("../pin/engines.json")
	if err != nil {
		t.Fatal(err)
	}
	body, code := string(good), 200
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code); w.Write([]byte(body)) }))
	defer s.Close()
	defer func(old string) { engineList = old }(engineList)
	engineList = s.URL
	if err := e.CheckEngines(context.Background()); err != nil || len(e.offered) != 4 {
		t.Fatalf("%v, %d engines", err, len(e.offered))
	}
	if _, ok := e.newerLocked(pin.Caldera); ok {
		t.Error("the same version counts as newer")
	}
	for name, bad := range map[string]string{
		"elsewhere": strings.Replace(body, "https://github.com/Niko1221/", "https://example.com/Niko1221/", 1),
		"folder":    strings.Replace(body, pin.BuiltIn(pin.Caldera).Version, "../../etc", 1),
		"nonsense":  "<html>",
	} {
		body = bad
		if err := e.CheckEngines(context.Background()); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if code = 404; e.CheckEngines(context.Background()) == nil {
		t.Error("a missing list was accepted")
	}
	if !older("0.10.1", "0.11.0") || older("0.11.0", "0.11.0") || older("0.11.0", "") || older("1.0.0", "0.11") {
		t.Error("versions are compared wrongly")
	}
}

// A second download above 20 GB waits for a yes, and the answer is kept or dropped.
func TestAsksBeforeLargeSecondDownload(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	x := entry(t, "qwen4-35b")
	nvfp4 := x.Packs[slices.IndexFunc(x.Packs, func(v library.Variant) bool { return v.Name == "NVFP4" })]
	writeSparsePack(t, e, filepath.Join(e.Home.Models(), nvfp4.Repo, nvfp4.Files[0].Path), "qwen4exp", int64(nvfp4.Files[0].Size))
	breakPacks(t, e, "start")
	if err := e.Begin("qwen4-35b", ""); err != nil {
		t.Fatal(err)
	}
	p := e.Snapshot().Pending
	if p == nil || p.Download < askAbove || p.Engine != "llama.cpp" || p.Variant == "" {
		t.Fatalf("no question: %+v", p)
	}
	if e.Snapshot().Beginning || len(e.jobs) > 0 {
		t.Error("it goes on without an answer")
	}
	if again, err := Look(e.Home, e.source); err != nil || again.Snapshot().Pending == nil {
		t.Error("the question is gone after a restart")
	}
	if err := e.AnswerPending(false); err != nil || e.Snapshot().Pending != nil {
		t.Errorf("no does not drop it: %v", err)
	}
	if e.AnswerPending(true) == nil {
		t.Error("there was nothing to answer")
	}
}

// Programs that insist on a model name of their own still get an answer.
func TestUnknownModelName(t *testing.T) {
	e, id := withPack(t)
	for _, name := range []string{"local", "gpt-4o", "Airi-Local", id, id[:3]} {
		if got, err := e.Pick(name, ""); err != nil || got != id {
			t.Errorf("%s: %s %v", name, got, err)
		}
	}
	notes := 0
	e.Pick("local", "")
	for _, ev := range e.events {
		if strings.Contains(ev.Text, `"local"`) {
			notes++
		}
	}
	if notes != 1 {
		t.Errorf("%d notes", notes)
	}
}
