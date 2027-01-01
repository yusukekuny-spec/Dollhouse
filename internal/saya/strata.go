package saya

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dollhouse/engine/internal/adapter"
	"dollhouse/engine/internal/adapter/strata"
	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/gguf"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/machine"
	"dollhouse/engine/internal/pin"
)

// Strata runs Qwen 4 on the Radeon RX 6000 series, which Caldera cannot. It
// downloads the model and picks its settings itself, so Saya only starts and stops it.

const (
	strataID     = "qwen4-35b-strata"
	strataFamily = "qwen4-35b"
)

func (e *Engine) strata() *strata.Engine {
	s := *e.strataBase // each start gets its own port
	if r := e.pins.Get(pin.Strata); r.Version != pin.BuiltIn(pin.Strata).Version {
		s.Use(r)
	}
	return &s
}

func (e *Engine) strataPaths() adapter.Paths {
	return adapter.Paths{Engines: e.Home.Engines(), Models: filepath.Join(e.Home.Models(), "strata"), State: filepath.Join(string(e.Home), "state")}
}

// strataCard is the card Strata would use, when Strata is the right engine for it.
func strataCard(m machine.Machine) (machine.Card, error) {
	c := basalt.Choose(m)
	if c.Engine != basalt.Caldera || !strings.HasPrefix(c.Chip, "gfx103") {
		return machine.Card{}, errors.New("Saya only uses Strata on the Radeon RX 6000 series")
	}
	card := m.Cards[c.Card]
	if s := strata.New().Supports(m, card); !s.OK() {
		return card, errors.New(s.Blockers[0])
	}
	return card, nil
}

// strataFits asks for the configuration that suits this computer. The caller holds mu.
func (e *Engine) strataFits() (adapter.Config, error) {
	card, err := strataCard(e.computer)
	if err != nil {
		return adapter.Config{}, err
	}
	// As many users as the start will have, because each has a conversation memory of their own.
	_, users := goalSize(e.state.Settings.Goal, card.Memory>>20 >= 7000)
	return e.strata().Configure(e.computer, []machine.Card{card}, adapter.Settings{Goal: e.state.Settings.Goal, Context: e.contextLocked(), Users: users})
}

// strataOfferLocked judges Strata by its own numbers. When the memory is too
// small, Strata would read part of the model from the drive for every word, so
// it is not offered and llama.cpp gets its own version of the model instead.
func (e *Engine) strataOfferLocked() (Offer, bool) {
	cfg, err := e.strataFits()
	if err != nil || cfg.Drive {
		return Offer{}, false
	}
	a := library.Advice{Variant: "Strata " + cfg.Model, Fit: library.Good, Download: cfg.Download, Why: "Caldera cannot run this model on your card, and Strata can."}
	if have := machine.GiB(e.computer.Memory.Usable()); cfg.RAM+2 > have { // Strata's own margin
		a.Why += fmt.Sprintf(" It needs about %.0f of the %.0f GB of system memory, so close other large programs while you use it.", cfg.RAM, have)
	}
	return Offer{"strata", a}, true
}

// strataModel is the list entry for the model that Strata keeps.
func (e *Engine) strataModel() (library.Model, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	cfg, err := e.strataFits()
	if err != nil || !e.state.Strata {
		return library.Model{}, false
	}
	return library.Model{ID: strataID, Name: "Qwen4 35B A3B " + cfg.Model, Path: e.strataPaths().Models, Runner: "strata", Family: strataFamily,
		Info: gguf.Info{Arch: "qwen4exp", Size: cfg.Download, ContextMax: 524288, Experts: 1}}, true
}

// getStrata installs Strata and lets it get the model by starting it once.
func (e *Engine) getStrata() (string, error) {
	e.mu.Lock()
	cfg, err := e.strataFits()
	free := e.computer.Disk.Free
	e.mu.Unlock()
	if err != nil {
		return "", err
	}
	if !e.strataHere() && free > 0 && free < cfg.Disk {
		err := noRoom(free, cfg.Disk)
		e.problem("", err)
		return "", err
	}
	ctx, j, err := e.startJob("get-"+strataFamily, "Getting Strata", 0)
	if err != nil {
		return "", err
	}
	err = e.strata().Install(ctx, e.strataPaths(), "", stepWriter{func(s string) {
		e.mu.Lock()
		j.Step = s
		e.mu.Unlock()
	}})
	if err == nil {
		err = e.change(func(s *State) error { s.Strata = true; return nil })
	}
	e.keepPins()
	e.endJob(j, err, "Strata is here. It gets the model when it starts for the first time.")
	if err != nil {
		return "", err
	}
	e.Rescan()
	return strataID, e.Load(strataID)
}

func (e *Engine) strataHere() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state.Strata
}

// strataLoadLimit is how long Strata's server may answer without having loaded
// the model, once its launch command has ended. By then the model file is on
// the drive (the download is part of the launch), so only reading it onto the
// card is left. llama.QuietFor allows a large file 20 minutes without a word;
// this allows three times that for the whole load. It is a variable for tests.
var strataLoadLimit = time.Hour

// runStrata starts Strata's server. The first time this includes a long download.
func (e *Engine) runStrata(ctx context.Context, recipe llama.Recipe, log string) (*llama.Process, error) {
	look := func() (machine.Machine, machine.Card, error) {
		e.look()
		e.mu.Lock()
		defer e.mu.Unlock()
		c, err := strataCard(e.computer)
		return e.computer, c, err
	}
	m, card, err := look()
	if err != nil {
		return nil, err
	}
	s := e.strata()
	if s.Port, err = llama.FreePort(); err != nil {
		return nil, err
	}
	e.mu.Lock()
	goal, name, reserve := e.state.Settings.Goal, "card", 0
	if len(e.devices) > 0 { // strataCard is the only real card, or the largest
		best := 0
		for i, d := range e.devices {
			if abs(d.Total-int(card.Memory>>20)) < abs(e.devices[best].Total-int(card.Memory>>20)) {
				best = i
			}
		}
		name, reserve = e.devices[best].ID, e.owedLocked(best)
	}
	e.mu.Unlock()
	cfg, err := s.Configure(m, []machine.Card{card}, adapter.Settings{Goal: goal, Context: recipe.Context, Users: recipe.Slots})
	if err != nil {
		return nil, err
	}
	if reserve > 0 {
		s.Extra = append(s.Extra, "--vram-reserve-mib", fmt.Sprint(reserve+700)) // 700 is its own spare
	}
	_, key, err := llama.Address()
	if err != nil {
		return nil, err
	}
	jobCtx, j, err := e.startJob("strata", "Starting Strata", 0)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, j.cancel)
	defer stop()
	out, err := os.Create(log)
	if err != nil {
		e.quietJob(j)
		return nil, err
	}
	defer out.Close()
	// A start that neither answers nor writes for a long while is stuck. While
	// Strata downloads the model it keeps writing, so that does not count.
	jobCtx, stuck := context.WithCancelCause(jobCtx)
	defer stuck(nil)
	limit := llama.QuietFor(cfg.Download)
	timer := time.AfterFunc(limit, func() {
		stuck(fmt.Errorf("%w: Strata neither answered nor wrote anything for %.0f minutes", llama.ErrStuck, limit.Minutes()))
	})
	defer timer.Stop()
	e.stopStrata(s) // a server left from an earlier start would keep the card's memory
	show := stepWriter{func(line string) {
		timer.Reset(limit)
		e.mu.Lock()
		j.Step = line
		e.mu.Unlock()
	}}
	// A newer Saya may have been made with another Strata than the one here.
	if err := s.Install(jobCtx, e.strataPaths(), "", show); err != nil {
		e.quietJob(j)
		return nil, err
	}
	end, err := s.Start(jobCtx, e.strataPaths(), cfg, "", key, io.MultiWriter(out, show))
	halt := func() { e.stopStrata(s) }
	// Its server answers while it loads, and those answers keep the stuck
	// timer from firing, so a load that never ends is stopped here.
	if err == nil {
		loading := time.AfterFunc(strataLoadLimit, func() {
			stuck(fmt.Errorf("%w: Strata's server answered but had not loaded the model after %.0f minutes", llama.ErrStuck, strataLoadLimit.Minutes()))
		})
		defer loading.Stop()
	}
	for err == nil {
		st := s.Status(jobCtx, end)
		if st.Loaded {
			after, card2, _ := look()
			p := llama.Attach("Strata", end.URL, key, halt)
			p.Serves = st.Model
			p.SetUsage(map[string]int{name: max(0, int(card.Free>>20)-int(card2.Free>>20))}, max(2048, int(m.Memory.Available>>20)-int(after.Memory.Available>>20)))
			e.quietJob(j)
			return p, nil
		}
		select {
		case <-jobCtx.Done():
			err = jobCtx.Err()
		case <-time.After(time.Second):
			if !st.Running {
				err = fault.Newf(fault.Engine, "Strata stopped while loading the model")
			} else {
				// Its server answered: once the launch command has ended,
				// the server writes nothing, and its answer has no measure
				// of how far the load has come, so the answer itself is what
				// shows that it is not stuck. strataLoadLimit ends a load
				// that answers but never finishes.
				timer.Reset(limit)
			}
		}
	}
	if cause := context.Cause(jobCtx); errors.Is(cause, llama.ErrStuck) {
		err = cause
	}
	halt()
	e.quietJob(j)
	return nil, err
}

// stopStrata stops every Strata server, also one that an earlier Saya started
// and did not stop. A clean stop can take Strata about a minute for each, and
// it allows itself 180 seconds.
func (e *Engine) stopStrata(s *strata.Engine) {
	quit, cancel := context.WithTimeout(context.Background(), 200*time.Second)
	defer cancel()
	if err := s.Stop(quit, e.strataPaths()); err != nil {
		e.note("problem", "%v.", err)
	}
}

// quietJob ends a job without a line in the activity list.
func (e *Engine) quietJob(j *Job) {
	j.cancel()
	e.mu.Lock()
	delete(e.jobs, j.ID)
	e.mu.Unlock()
}

// stepWriter shows a program's last line as the step of a job.
type stepWriter struct{ show func(string) }

func (w stepWriter) Write(p []byte) (int, error) {
	lines := bytes.FieldsFunc(p, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(string(lines[i])); s != "" {
			w.show(strings.ToValidUTF8(s[:min(len(s), 160)], ""))
			break
		}
	}
	return len(p), nil
}
