package saya

// Tests for the saved measurements: the names they are kept under, what a
// tuning's report holds, and the window's controls over them.

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/benchmark"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

// The name a tuning report is kept under is safe for a file name and says
// which model and when.
func TestProfileName(t *testing.T) {
	at := time.Date(2026, 12, 29, 3, 4, 5, 0, time.UTC)
	for _, c := range []struct{ id, want string }{
		{"qwen4-35b-a3b-nvfp4-pack", "tune-qwen4-35b-a3b-nvfp4-pack-20261229-030405"},
		{"a/b name?!", "tune-a-b-name-20261229-030405"},
		{"", "tune-model-20261229-030405"},
		{strings.Repeat("x", 80), "tune-" + strings.Repeat("x", 40) + "-20261229-030405"},
	} {
		if got := profileName(library.Model{ID: c.id}, at); got != c.want {
			t.Errorf("profileName(%q) = %q, want %q", c.id, got, c.want)
		}
	}
}

// A tuning report keeps every trial and the whole record, and reads as a
// report.
func TestTuneReport(t *testing.T) {
	at := time.Date(2026, 12, 29, 3, 4, 5, 0, time.UTC)
	rec := Record{
		At:         at,
		Goal:       "fast",
		Before:     llama.Speed{Read: 100, Write: 40},
		After:      llama.Speed{Read: 110, Write: 90},
		Best:       llama.Recipe{Build: "caldera", Draft: "dflash2"},
		Confidence: "Measured 3 times each",
		Trials: []Trial{
			{Label: "start", Speed: llama.Speed{Read: 100, Write: 40}},
			{Label: "dflash2", Speed: llama.Speed{Read: 110, Write: 90}, Gain: 1.25, Kept: true},
		},
	}
	r := tuneReport(library.Model{ID: "x", Name: "Test"}, rec)
	if r.Source != "tuning" || r.Model != "Test" || r.Engine != "caldera" || !r.At.Equal(at) {
		t.Errorf("the report does not say what was measured: %+v", r)
	}
	if len(r.Summary) != 2 || r.Summary[1].Test != "dflash2" || r.Summary[1].Kind != benchmark.Decode || r.Summary[1].TokensPerSec != 90 {
		t.Errorf("the trials did not become summary rows: %+v", r.Summary)
	}
	var back Record
	if err := json.Unmarshal(r.Detail, &back); err != nil || back.Confidence != rec.Confidence || len(back.Trials) != 2 || back.Trials[0].Label != "start" {
		t.Errorf("the whole record did not stay in Detail: %v %+v", err, back)
	}
	if md := benchmark.Markdown(r); !strings.Contains(md, "dflash2") || !strings.Contains(md, "Test") {
		t.Errorf("the report does not read:\n%s", md)
	}
}

// Profiles are kept in Saya's folder and can be listed, read and removed.
func TestProfilesAreKept(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	r := benchmark.Report{At: time.Now(), Source: "llama-bench", Model: "Test",
		Summary: []benchmark.Summary{{Test: "tg128", Kind: benchmark.Decode, TokensPerSec: 90}}}
	name := profileName(library.Model{ID: "qwen4-35b-a3b"}, r.At)
	if err := e.SaveProfile(name, r); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.Home.Benchmarks(), name+".json")); err != nil {
		t.Fatalf("the report is not kept in %s: %v", e.Home.Benchmarks(), err)
	}
	list, err := e.Profiles()
	if err != nil || len(list) != 1 || list[0].Name != name || list[0].Model != "Test" {
		t.Fatalf("the list is wrong: %v %+v", err, list)
	}
	back, err := e.LoadProfile(name)
	if err != nil || back.Model != "Test" || len(back.Summary) != 1 || back.Summary[0].TokensPerSec != 90 {
		t.Fatalf("the report did not come back: %v %+v", err, back)
	}
	if err := e.DeleteProfile(name); err != nil {
		t.Fatal(err)
	}
	if rest, err := e.Profiles(); err != nil || len(rest) != 0 {
		t.Errorf("the report is still kept: %v %+v", err, rest)
	}
	if err := e.DeleteProfile(name); err == nil {
		t.Error("removing it twice should say there is nothing to remove")
	}
}

// A finished tuning keeps a report of what it measured, by itself.
func TestTuningKeepsAReport(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	if err := e.Tune(ggufID, false); err != nil {
		t.Fatal(err)
	}
	waitTuned(e)
	list, err := e.Profiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !strings.HasPrefix(list[0].Name, "tune-qwen4-35b-a3b-ud-q4-k-xl-") || list[0].Source != "tuning" {
		t.Fatalf("tuning did not keep a report: %+v", list)
	}
	r, err := e.LoadProfile(list[0].Name)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Summary) == 0 {
		t.Errorf("the report has no trials: %+v", r)
	}
}

// The profiles can be listed, read, exported and removed from the window's
// controls.
func TestProfilesHTTP(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	r := benchmark.Report{At: time.Now(), Source: "llama-bench", Model: "Test",
		Summary: []benchmark.Summary{{Test: "tg128", Kind: benchmark.Decode, TokensPerSec: 90}}}
	if err := e.SaveProfile("kept-one", r); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	cookie, token := windowToken(t, e, s.URL)
	head := []string{"X-Saya", token, "Cookie", cookie}
	if code, body := ask(t, "GET", s.URL+"/api/profiles", "", head...); code != 200 || !strings.Contains(body, "kept-one") {
		t.Errorf("the list did not come back: %d %s", code, body)
	}
	if code, body := ask(t, "GET", s.URL+"/api/profiles/kept-one", "", head...); code != 200 || !strings.Contains(body, "llama-bench") {
		t.Errorf("the report did not come back: %d %s", code, body)
	}
	if code, body := ask(t, "GET", s.URL+"/api/profiles/kept-one/markdown", "", head...); code != 200 || !strings.Contains(body, "tg128") {
		t.Errorf("the markdown did not come back: %d %s", code, body)
	}
	if code, body := ask(t, "GET", s.URL+"/api/profiles/missing", "", head...); code != 400 {
		t.Errorf("a report that is not kept should say so: %d %s", code, body)
	}
	if code, body := ask(t, "DELETE", s.URL+"/api/profiles/kept-one", "", head...); code != 200 {
		t.Errorf("the report could not be removed: %d %s", code, body)
	}
}
