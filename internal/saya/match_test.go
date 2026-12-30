package saya

// Tests for matching the installed builds against each other on one model:
// what is measured, what says why it was not, and what is refused outright.

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMatchRefusesWhatItCannotMeasure(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack, qwenGGUF)
	if _, err := e.Match(context.Background(), nil, "no-such-model"); err == nil || !strings.Contains(err.Error(), "no-such-model") {
		t.Errorf("a model that is not here: %v", err)
	}
	if _, err := e.Match(context.Background(), nil, packID); err == nil || !strings.Contains(err.Error(), "GGUF") {
		t.Errorf("a pack was matched between builds: %v", err)
	}
	if _, err := e.Match(context.Background(), []string{"cuda12"}, ggufID); err == nil || !strings.Contains(err.Error(), "installed") {
		t.Errorf("a build that is not installed: %v", err)
	}
}

// The build that is installed here has no bench program beside it, so the
// match says it could not measure and invents nothing.
func TestMatchSaysWhatItCouldNotMeasure(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	res, err := e.Match(context.Background(), nil, ggufID) // no builds named: the suitable ones
	if err != nil {
		t.Fatalf("the match failed instead of reporting: %v", err)
	}
	if len(res.Races) == 0 {
		t.Fatal("no build was raced")
	}
	for _, r := range res.Races {
		if r.Speed != 0 || r.Why == "" {
			t.Errorf("build %q claimed a measurement: %+v", r.Build, r)
		}
	}
	if res.Best != "" {
		t.Errorf("a winner was named without any measurement: %q", res.Best)
	}
	if !strings.Contains(res.Markdown(), "not measured") {
		t.Errorf("the report claims something:\n%s", res.Markdown())
	}
}

// The window's controls can ask for a match, and refusals come back as
// errors, not as empty answers.
func TestMatchHTTP(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenGGUF)
	s := httptest.NewServer(e.ForUser(func() {}))
	defer s.Close()
	cookie, token := windowToken(t, e, s.URL)
	head := []string{"X-Saya", token, "Cookie", cookie}
	if code, body := ask(t, "POST", s.URL+"/api/match", `{"model":"nope"}`, head...); code != 400 {
		t.Errorf("a model that is not here: %d %s", code, body)
	}
	if code, body := ask(t, "POST", s.URL+"/api/match", `{"model":"`+ggufID+`"}`, head...); code != 200 || !strings.Contains(body, "races") {
		t.Errorf("the match did not come back: %d %s", code, body)
	}
}
