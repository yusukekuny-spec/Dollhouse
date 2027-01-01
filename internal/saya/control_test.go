package saya

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A later start of Saya learns which version runs, so that a newer one can
// say that the older one is still running (review lane 5, L5).
func TestControlWindowSaysWhichSayaRuns(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	e.Address = s.URL
	if err := e.WriteControl(); err != nil {
		t.Fatal(err)
	}
	r, err := FindRunning(e.Home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.WindowAddress(context.Background()); err != nil || r.Version != Version {
		t.Fatalf("version %q, error %v", r.Version, err)
	}
}

// The saved report's files carry the time it was made, not 1980.
func TestReportEntriesCarryTheirDate(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	e.Address = s.URL
	cookie, token := windowToken(t, e, s.URL)
	code, out := ask(t, "POST", s.URL+"/api/report?save=1", "{}", "Cookie", cookie, "X-Saya", token, "Content-Type", "application/json")
	var saved struct{ File string }
	if code != 200 || json.Unmarshal([]byte(out), &saved) != nil {
		t.Fatalf("%d %s", code, out)
	}
	z, err := zip.OpenReader(saved.File)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	for _, f := range z.File {
		if since := time.Since(f.Modified); since < -time.Minute || since > time.Minute || strings.HasPrefix(f.Modified.String(), "1980") {
			t.Errorf("%s is dated %v", f.Name, f.Modified)
		}
	}
}
