package saya

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

// Unfit is a model file that did not work on this computer.
type Unfit struct {
	File   string    `json:"file"`  // the file's fingerprint, or "strata" for Strata itself
	Model  string    `json:"model"` // the model's id, for the window
	Name   string    `json:"name"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

// unfitView is one thing that failed here, as the window shows it with a Try again button.
type unfitView struct {
	Model  string    `json:"model"` // what POST /api/unfit/clear takes; an engine's id for the engine itself
	Name   string    `json:"name"`
	Engine string    `json:"engine"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// Lasting is false for what is forgotten when Saya closes, such as a file
	// that did not fit in the memory that was free.
	Lasting bool `json:"lasting"`
}

// engineVersion is part of what a failure depends on: a new version gets a fresh try.
func (e *Engine) engineVersion(engine string) string {
	if engine == "strata" {
		return e.strata().Info().Version
	}
	if v := e.Packs.Version(engine); v != "" {
		return v
	}
	return e.Runtime.Version()
}

// faultKeyLocked names this computer and an engine's version, so that a new
// card, driver or engine forgets what failed before.
func (e *Engine) faultKeyLocked(engine string) string {
	return e.computer.Fingerprint() + "/" + engine + "-" + e.engineVersion(engine)
}

// packFaultLocked is why Basalt or Caldera does not work here, or empty.
func (e *Engine) packFaultLocked() string {
	c := basalt.Choose(e.computer)
	if c.Engine == "" {
		return ""
	}
	return e.state.PackFault[e.faultKeyLocked(c.Engine)]
}

// setPackFault remembers that Basalt or Caldera does not work here, so llama.cpp takes over.
func (e *Engine) setPackFault(err error) {
	e.change(func(s *State) error {
		if c := basalt.Choose(e.computer); c.Engine != "" {
			if s.PackFault == nil {
				s.PackFault = map[string]string{}
			}
			s.PackFault[e.faultKeyLocked(c.Engine)] = err.Error()
		}
		return nil
	})
}

func (e *Engine) clearPackFault() {
	e.change(func(s *State) error {
		if c := basalt.Choose(e.computer); c.Engine != "" {
			delete(s.PackFault, e.faultKeyLocked(c.Engine))
		}
		return nil
	})
}

// fileOfLocked names a model file by its fingerprint where the catalog knows
// it, by its folder and name first, then by its name alone, and by its id and
// place where the catalog does not know it.
func (e *Engine) fileOfLocked(m library.Model) string {
	if m.Runner != "" {
		return m.Runner
	}
	c := basalt.Choose(e.computer)
	byName := ""
	for _, x := range catalog {
		for i, v := range append(slices.Clone(x.Packs), x.Variants...) {
			pack := i < len(x.Packs)
			repo := v.Repo
			if !pack {
				repo = x.Repo
			}
			if len(v.Files) == 0 || pack != m.Pack || (pack && !v.RunsOn(c.Engine, c.Chip)) {
				continue
			}
			if strings.HasSuffix(m.Path, "/"+repo+"/"+v.Files[0].Path) {
				return v.Files[0].SHA256
			}
			if byName == "" && filepath.Base(m.Path) == filepath.Base(v.Files[0].Path) {
				byName = v.Files[0].SHA256
			}
		}
	}
	if byName != "" {
		return byName
	}
	return m.ID + ":" + m.Path
}

// engineOfLocked is the engine whose failures count for a model file.
func (e *Engine) engineOfLocked(m library.Model) string {
	switch {
	case m.Runner != "":
		return m.Runner
	case m.Pack:
		return basalt.Choose(e.computer).Engine
	}
	return ""
}

// unfitLocked lists the fingerprints of the files that failed here on an engine.
func (e *Engine) unfitLocked(engine string) []string {
	key := e.faultKeyLocked(engine)
	var out []string
	for _, u := range append(slices.Clone(e.state.Unfit[key]), e.unfit[key]...) {
		out = append(out, u.File)
	}
	return out
}

// unfitWhyLocked says why a model file is not tried again here, or nothing.
func (e *Engine) unfitWhyLocked(m library.Model) string {
	engine := e.engineOfLocked(m)
	if engine == "" {
		return ""
	}
	key, file := e.faultKeyLocked(engine), e.fileOfLocked(m)
	for _, u := range append(slices.Clone(e.state.Unfit[key]), e.unfit[key]...) {
		if u.File == file {
			return u.Reason
		}
	}
	return ""
}

// lastingFailure says whether a failed load is kept after Saya closes. A file
// that only lacked memory, or missed the startup recall check, is tried again
// next time: the memory may be free then, and one unlucky pair of answers says
// little. Setup and plain loads both go by this one rule.
func lastingFailure(err error) bool {
	return !errors.Is(err, llama.ErrNoMemory) && !errors.Is(err, errNonsense)
}

// markUnfit keeps a model file from being tried again here, for good or until
// Saya closes, as lastingFailure says.
func (e *Engine) markUnfit(m library.Model, err error) {
	e.mu.Lock()
	engine := e.engineOfLocked(m)
	u := Unfit{File: e.fileOfLocked(m), Model: m.ID, Name: m.Name, Reason: err.Error(), At: time.Now()}
	e.mu.Unlock()
	if engine == "" {
		return
	}
	e.addUnfit(engine, u, lastingFailure(err))
}

func (e *Engine) addUnfit(engine string, u Unfit, lasting bool) {
	e.change(func(s *State) error {
		key := e.faultKeyLocked(engine)
		list := e.unfit
		if lasting {
			if s.Unfit == nil {
				s.Unfit = map[string][]Unfit{}
			}
			list = s.Unfit
		}
		list[key] = append(slices.DeleteFunc(list[key], func(x Unfit) bool { return x.File == u.File }), u)
		return nil
	})
}

// ClearUnfit lets a failed file, engine or Strata be tried again: by its model
// id, by the engine's id, or "all" for everything that failed on this computer.
func (e *Engine) ClearUnfit(model string) error {
	if model == "" {
		return errors.New("say which model to try again, or all")
	}
	err := e.change(func(s *State) error {
		here := e.computer.Fingerprint() + "/"
		for key := range s.PackFault {
			if strings.HasPrefix(key, here) && (model == "all" || strings.HasPrefix(key, here+model+"-")) {
				delete(s.PackFault, key)
			}
		}
		drop := func(list map[string][]Unfit) {
			for key := range list {
				if !strings.HasPrefix(key, here) {
					continue
				}
				list[key] = slices.DeleteFunc(list[key], func(u Unfit) bool {
					return model == "all" || u.Model == model || u.File == model || (model == strataID && u.File == "strata")
				})
				if len(list[key]) == 0 {
					delete(list, key)
				}
			}
		}
		drop(s.Unfit)
		drop(e.unfit)
		return nil
	})
	if err == nil {
		e.note("note", "Saya tries it again the next time it is needed.")
	}
	return err
}

// unfitViewsLocked lists what failed on this computer, for the window.
func (e *Engine) unfitViewsLocked() []unfitView {
	out := []unfitView{}
	c := basalt.Choose(e.computer)
	if why := e.packFaultLocked(); why != "" {
		out = append(out, unfitView{Model: c.Engine, Name: basalt.Name(c.Engine), Engine: c.Engine, Reason: why, Lasting: true})
	}
	for _, engine := range []string{c.Engine, "strata"} {
		if engine == "" {
			continue
		}
		key := e.faultKeyLocked(engine)
		for i, list := range [][]Unfit{e.state.Unfit[key], e.unfit[key]} {
			for _, u := range list {
				out = append(out, unfitView{Model: u.Model, Name: u.Name, Engine: engine, Reason: u.Reason, At: u.At, Lasting: i == 0})
			}
		}
	}
	return out
}
