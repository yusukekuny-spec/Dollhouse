package saya

import (
	"errors"
	"net/http"
	"slices"
	"time"
)

type recallCheck struct {
	At                                      time.Time
	Model, Engine, Expected, Answer, Result string
	Words, Attempt                          int
}

func (e *Engine) recordCheck(id, engine, code, text string, words, attempt int, err error) {
	result := "miss"
	switch {
	case err != nil:
		result = "request failed"
	case text == "":
		result = "empty"
	case says(text, code):
		result = "pass"
	}
	runes := []rune(text)
	a := recallCheck{time.Now(), id, engine, code, string(runes[:min(len(runes), 1000)]), result, words, attempt + 1}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recall = append(e.recall, a)
	if len(e.recall) > 32 {
		e.recall = slices.Clone(e.recall[len(e.recall)-32:])
	}
}

func (e *Engine) checks() []recallCheck {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.recall)
}

func (e *Engine) pinEngine(w http.ResponseWriter, r *http.Request) {
	b, ok := read[struct{ Model, Build string }](w, r)
	if !ok {
		return
	}
	m, server, ok := e.model(b.Model)
	if !ok || server != nil {
		fail(w, 400, "Choose an installed local model.")
		return
	}
	if b.Build != "" {
		valid := false
		switch {
		case m.Pack:
			valid = b.Build == e.packEngine() && e.choice().Refuses(m) == ""
		case m.Runner != "":
			valid = b.Build == m.Runner && e.installed(m.Runner)
		default:
			valid = slices.Contains(e.suitable(), b.Build) && e.Runtime.Installed(b.Build)
		}
		if !valid {
			fail(w, 400, "This build is unavailable for this model format or GPU.")
			return
		}
	}
	done(w, e.change(func(s *State) error {
		if e.running[m.ID] != nil {
			return errors.New("stop this model before changing its engine")
		}
		if s.Pins == nil {
			s.Pins = map[string]string{}
		}
		if b.Build == "" {
			delete(s.Pins, m.ID)
		} else {
			s.Pins[m.ID] = b.Build
		}
		return nil
	}))
}

func (e *Engine) pin(id string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state.Pins[id]
}
