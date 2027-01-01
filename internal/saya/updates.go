package saya

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/eval"
	"dollhouse/engine/internal/fault"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
	"dollhouse/engine/internal/pin"
)

// A newer engine is installed beside the one in use, tested with a model of
// the user's, and used only when its answers are as good and it is not clearly
// slower. The one before stays on the drive, so that going back takes a
// moment. What is in use is written down in one step at the very end: a power
// cut during the test leaves the old engine in use.

// How Settings.EngineUpdates may be set. Empty means ask.
var UpdateChoices = []string{"ask", "auto", "off"}

// engineUse is which version of an engine is used here.
type engineUse struct {
	Now    pin.Release  `json:"now"`
	Before *pin.Release `json:"before,omitempty"` // the version to go back to, still on the drive
	// Refused is the version that failed its test here, or that the user went
	// back from. It is not offered by itself again.
	Refused string    `json:"refused,omitempty"`
	Result  string    `json:"result,omitempty"` // what the last update did, in a sentence
	At      time.Time `json:"at"`
}

// slowest is how much longer a job may take with a new version.
const slowest = 1.15

// listEvery is how often Saya asks for newer versions, and updateEvery how
// often it tries one by itself.
const (
	listEvery   = 24 * time.Hour
	updateEvery = 6 * time.Hour
)

// engineList is where newer versions are named. It is a variable for tests.
var engineList = "https://raw.githubusercontent.com/yusukekuny-spec/Saya/main/internal/pin/engines.json"

func updateName(id string) string {
	switch id {
	case pin.Llama:
		return "llama.cpp"
	case pin.Strata:
		return "Strata"
	}
	return basalt.Name(id)
}

// shortVersion is a version as people read it.
func shortVersion(id, v string) string {
	if id == pin.Caldera && len(v) > 7 {
		return v[:7]
	}
	return strings.TrimPrefix(v, "v")
}

// engineFolder is where a version of an engine is.
func (e *Engine) engineFolder(id, version string) string {
	switch id {
	case pin.Llama:
		return filepath.Join(e.Home.Engines(), version)
	case pin.Strata:
		return filepath.Join(e.Home.Engines(), "strata", version)
	case pin.Caldera:
		version = version[:7]
	}
	return filepath.Join(e.Home.Engines(), id+"-"+version)
}

// onDrive says whether a version of an engine is set up.
func (e *Engine) onDrive(id, version string) bool {
	proof := "saya-ready"
	switch id {
	case pin.Llama:
		proof = filepath.Join("*", "llama-server")
	case pin.Strata:
		proof = filepath.Join("bin", "strata")
	}
	found, _ := filepath.Glob(filepath.Join(e.engineFolder(id, version), proof))
	return slices.ContainsFunc(found, func(p string) bool { return !strings.Contains(p, ".unusable") })
}

// usePins picks the version of each engine when Saya opens: the one in use
// last time while it is still there, else the one this Saya was made with.
func (e *Engine) usePins() {
	for id, use := range e.state.Engines {
		if pin.Check(id, use.Now) == nil && e.onDrive(id, use.Now.Version) {
			e.pins.Set(id, use.Now)
		}
	}
}

// keepPins writes down which versions are set up now, so that a newer Saya,
// made with other versions, goes on with these until the newer ones are tested.
func (e *Engine) keepPins() {
	e.mu.Lock()
	var fresh []string
	for _, id := range pin.Engines {
		if v := e.pins.Get(id).Version; e.state.Engines[id].Now.Version != v && e.onDrive(id, v) {
			fresh = append(fresh, id)
		}
	}
	e.mu.Unlock()
	if len(fresh) == 0 || e.readOnly {
		return
	}
	e.change(func(s *State) error {
		for _, id := range fresh {
			e.useLocked(s, id, engineUse{Now: e.pins.Get(id), At: time.Now()})
		}
		return nil
	})
}

func (e *Engine) useLocked(s *State, id string, u engineUse) {
	if s.Engines == nil {
		s.Engines = map[string]engineUse{}
	}
	s.Engines[id] = u
}

// newerLocked is a newer version of an engine than the one in use, if Saya
// knows of one that it can run.
func (e *Engine) newerLocked(id string) (pin.Release, bool) {
	now := e.pins.Get(id)
	if !e.onDrive(id, now.Version) {
		return pin.Release{}, false // a setup brings the right one
	}
	best := now
	for _, r := range []pin.Release{pin.BuiltIn(id), e.offered[id]} {
		if r.Serial > best.Serial && r.Version != now.Version && !older(Version, r.Needs) {
			best = r
		}
	}
	return best, best.Version != now.Version
}

// older says whether version a comes before b; an empty b comes before all.
func older(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := range y {
		n := 0
		if i < len(x) {
			n, _ = strconv.Atoi(x[i])
		}
		if m, _ := strconv.Atoi(y[i]); n != m {
			return n < m
		}
	}
	return false
}

// CheckEngines asks Saya's own repository for newer engine versions. Nothing
// about this computer is sent.
func (e *Engine) CheckEngines(ctx context.Context) error {
	e.mu.Lock()
	e.checked = time.Now()
	e.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	q, err := http.NewRequestWithContext(ctx, http.MethodGet, engineList, nil)
	if err != nil {
		return err
	}
	a, err := http.DefaultClient.Do(q)
	if err != nil {
		return fault.New(fault.Network, err)
	}
	defer a.Body.Close()
	if a.StatusCode != http.StatusOK {
		return fmt.Errorf("the list of engine versions could not be read (answer %d)", a.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(a.Body, 1<<20))
	if err != nil {
		return fault.New(fault.Network, err)
	}
	l, err := pin.Parse(b)
	if err != nil {
		return fmt.Errorf("the list of engine versions is not usable: %w", err)
	}
	e.mu.Lock()
	e.offered = l.Engines
	e.mu.Unlock()
	return nil
}

// updateTick looks for newer versions once a day and, when the user chose
// that, updates by itself. idle says that nobody is using the computer's models.
func (e *Engine) updateTick(now time.Time, idle bool) {
	e.mu.Lock()
	choice := e.state.Settings.EngineUpdates
	look := choice != "off" && now.Sub(e.checked) > listEvery
	if look {
		e.checked = now
	}
	id := ""
	if choice == "auto" && idle && e.tuning == nil && len(e.jobs) == 0 && now.Sub(e.updated) > updateEvery {
		for _, x := range pin.Engines {
			if r, ok := e.newerLocked(x); ok && r.Version != e.state.Engines[x].Refused {
				id, e.updated = x, now
				break
			}
		}
	}
	e.mu.Unlock()
	if look {
		e.background(func() { e.CheckEngines(e.ctx) }) // no connection is no problem: tomorrow again
	}
	if id != "" {
		e.background(func() { e.UpdateEngine(id, true) })
	}
}

// errRefused is why a new version is not used: it was tested and is not good enough.
type errRefused struct{ why string }

func (r errRefused) Error() string { return r.why }

// UpdateEngine gets the newer version of an engine, tests it beside the one in
// use and then uses the better one. When Saya does it by itself (auto), any
// request stops the test.
func (e *Engine) UpdateEngine(id string, auto bool) error {
	e.mu.Lock()
	next, ok := e.newerLocked(id)
	old, use := e.pins.Get(id), e.state.Engines[id]
	e.mu.Unlock()
	if !ok {
		return errors.New("there is no newer version")
	}
	name := updateName(id)
	title := name + " " + shortVersion(id, next.Version)
	err := e.bringEngine(id, next, title)
	result := ""
	if err == nil {
		result, err = e.testEngine(id, title, old, next, use, auto)
	}
	var refused errRefused
	switch {
	case err == nil:
		e.note("ok", "%s", result)
		return nil
	case errors.Is(err, context.Canceled):
		e.note("note", "The update to %s was stopped. %s %s stays in use.", title, name, shortVersion(id, old.Version))
		return err
	case errors.As(err, &refused) || fault.Of(err) == fault.Engine:
		result = fmt.Sprintf("%s is not used: %v. %s %s stays in use.", title, err, name, shortVersion(id, old.Version))
		e.change(func(s *State) error {
			u := s.Engines[id]
			u.Now, u.Refused, u.Result, u.At = old, next.Version, result, time.Now()
			e.useLocked(s, id, u)
			return nil
		})
		// It will not be used, so it does not keep its place on the drive.
		if use.Before == nil || use.Before.Version != next.Version {
			os.RemoveAll(e.engineFolder(id, next.Version))
		}
		e.note("note", "%s", result)
	default: // a download or the drive: nothing is wrong with the version
		e.problem(fmt.Sprintf("The update to %s did not finish: %v.", title, err), err)
	}
	return err
}

// bringEngine installs a version beside the one in use and checks that it starts.
func (e *Engine) bringEngine(id string, next pin.Release, title string) error {
	pins := e.pins.With(id, next)
	e.mu.Lock()
	computer := e.computer
	e.mu.Unlock()
	choice := basalt.Choose(computer)
	packs, builds := e.Packs, e.Runtime
	packs.Pins, builds.Pins = pins, pins
	var list []llama.Build
	var total uint64
	switch id {
	case pin.Llama: // the same builds as now
		for _, b := range builds.Builds() {
			if e.Runtime.Installed(b.ID) {
				if list = append(list, b); !builds.Installed(b.ID) {
					total += b.Size()
				}
			}
		}
	case pin.Basalt, pin.Caldera:
		if choice.Engine != id {
			return fmt.Errorf("%s does not fit this computer", updateName(id))
		}
		total = packs.Size(id, computer, choice.Card)
	}
	if free := computer.Disk.Free; free > 0 && total*2+(2<<30) > free { // the files and what they unpack to
		return noRoom(free, total*2+(2<<30))
	}
	ctx, j, err := e.startJob("update-"+id, "Getting "+title, total)
	if err != nil {
		return err
	}
	defer e.quietJob(j)
	step := func(s string) {
		e.mu.Lock()
		j.Step = s
		e.mu.Unlock()
	}
	err = func() error {
		switch id {
		case pin.Strata:
			s := *e.strataBase
			s.Use(next)
			return s.Install(ctx, e.strataPaths(), "", stepWriter{step})
		case pin.Llama:
			var before uint64
			for _, b := range list {
				step("Getting llama.cpp for " + b.Name)
				there := builds.Installed(b.ID)
				if err := builds.Install(ctx, b, "", func(n uint64) { e.progress(j, before+n) }); err != nil {
					return err
				}
				if !there {
					before += b.Size()
				}
				if slices.Contains(llama.Suitable(computer), b.ID) {
					if _, err := builds.Devices(ctx, b.ID); err != nil {
						return fault.Or(err, fault.Engine)
					}
				}
			}
			return nil
		}
		log := filepath.Join(e.Home.Logs(), id+".update.log")
		return packs.Install(ctx, id, computer, choice.Card, "", log, func(s string, n uint64) { step(s); e.progress(j, n) })
	}()
	if ctx.Err() != nil {
		return context.Canceled
	}
	return err
}

// testModel is the model an engine is tested with: the one used last or first,
// else the smallest. There may be none.
func (e *Engine) testModel(id string) (library.Model, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	choice := basalt.Choose(e.computer)
	var list []library.Model
	for _, m := range e.models {
		if m.Error != "" || m.Info.Embedding || e.unfitWhyLocked(m) != "" {
			continue
		}
		fits := false
		switch id {
		case pin.Strata:
			fits = m.Runner == pin.Strata
		case pin.Llama:
			fits = m.Runner == "" && !m.Pack
		default:
			fits = m.Pack && choice.Engine == id && choice.Refuses(m) == ""
		}
		if fits {
			list = append(list, m)
		}
	}
	if len(list) == 0 {
		return library.Model{}, false
	}
	first := func(m library.Model) int {
		switch m.ID {
		case e.state.Last:
			return 0
		case e.state.Settings.Default:
			return 1
		}
		return 2
	}
	return slices.MinFunc(list, func(a, b library.Model) int {
		return cmp.Or(cmp.Compare(first(a), first(b)), cmp.Compare(a.Info.Size, b.Info.Size))
	}), true
}

// testEngine compares the new version with the one in use, and uses it when it
// is good enough. It holds the room like tuning does, so that nothing else
// runs on the card.
func (e *Engine) testEngine(id, title string, old, next pin.Release, use engineUse, auto bool) (string, error) {
	ctx, cancel := context.WithCancel(e.ctx)
	defer cancel()
	m, some := e.testModel(id)
	t := &tuning{name: title, update: true, auto: auto, step: "Waiting for replies to finish", cancel: cancel, started: time.Now(), planned: 2}
	e.mu.Lock()
	if e.tuning != nil || e.ctx.Err() != nil {
		e.mu.Unlock()
		if e.ctx.Err() != nil {
			return "", context.Canceled
		}
		return "", errors.New("Saya is tuning a model, so try again when that is done")
	}
	t.goal, t.settings = e.goalLocked(), e.state.Settings
	e.tuning = t
	e.tunes.Add(1)
	e.mu.Unlock()
	defer e.tunes.Done()

	var reload []string
	result := ""
	err := func() error {
		if err := e.takeRoomForTuning(ctx, t); err != nil {
			return err
		}
		defer e.letGo(t)
		if err := e.quiet(ctx, &reload); err != nil {
			return err
		}
		said := "It starts properly. There was no model to compare its answers with"
		var tuned *Record
		if some {
			var err error
			if said, tuned, err = e.compareEngines(ctx, t, id, m, old, next, &reload); err != nil {
				return err
			}
		}
		return e.switchEngine(ctx, id, m, old, next, use, tuned, func() string {
			result = fmt.Sprintf("%s is in use now. %s. You can go back to %s in Settings.", title, said, shortVersion(id, old.Version))
			return result
		})
	}()
	e.mu.Lock()
	e.tuning = nil
	e.last = time.Now()
	e.mu.Unlock()
	if ctx.Err() != nil && err != nil {
		err = context.Canceled
	}
	e.loadAgain(reload, "the update")
	return result, err
}

// compareEngines measures one model on both versions. The old one is in use
// again when it returns.
func (e *Engine) compareEngines(ctx context.Context, t *tuning, id string, m library.Model, old, next pin.Release, reload *[]string) (string, *Record, error) {
	say := func(s string) {
		e.mu.Lock()
		t.step = s
		e.mu.Unlock()
	}
	add := func(label string, s llama.Speed) {
		e.mu.Lock()
		t.trials = append(t.trials, Trial{Label: label, Speed: s})
		e.mu.Unlock()
	}
	defer e.pins.Set(id, old)
	name, recipe := updateName(id), llama.Recipe{}
	recipe, _ = e.recipe(m)
	e.mu.Lock()
	rec, tuned := e.state.Tuned[e.tuneKeyLocked(m)]
	e.mu.Unlock()
	if id != pin.Strata { // Strata says itself what the card has
		if err := e.refreshDevices(ctx); err != nil {
			return "", nil, err
		}
	}

	say(fmt.Sprintf("Measuring %s %s with %s", name, shortVersion(id, old.Version), m.Name))
	size := &work{read: 60, write: 12}
	base, err := e.try(ctx, m, recipe, t.goal, size, 3, true, answerSet{}, true)
	if errors.Is(err, errTiming) { // its answers can still be compared
		size = nil
		base, err = e.try(ctx, m, recipe, t.goal, nil, 0, false, answerSet{}, true)
	}
	if ctx.Err() != nil {
		return "", nil, context.Canceled
	}
	broken := err != nil // then anything that works is better
	var baseEval eval.Result
	var baseErr error
	if !broken {
		baseEval, baseErr = e.suiteRun(ctx, m, recipe)
	}
	add(name+" "+shortVersion(id, old.Version), base.speed)
	if err := e.breathe(ctx, t, reload); err != nil {
		return "", nil, err
	}

	e.pins.Set(id, next)
	say(fmt.Sprintf("Measuring %s with %s", t.name, m.Name))
	rounds := 3
	if broken {
		size, rounds = nil, 0
	}
	got, err := e.try(ctx, m, recipe, t.goal, size, rounds, false, base.answers, true)
	if ctx.Err() != nil {
		return "", nil, context.Canceled
	}
	if err != nil {
		return "", nil, errRefused{fmt.Sprintf("with %s, %v", m.Name, err)}
	}
	add(t.name, got.speed)
	if broken {
		return fmt.Sprintf("It runs %s, which the version before did not", m.Name), nil, nil
	}
	say("Asking both the same questions")
	nextEval, nextErr := e.suiteRun(ctx, m, recipe)
	if ctx.Err() != nil {
		return "", nil, context.Canceled
	}
	if refuse, _ := qualityGate(baseEval, baseErr, nextEval, nextErr); refuse {
		return "", nil, errRefused{fmt.Sprintf("its answers with %s were not as good (%d of %d questions right, before %d of %d)", m.Name, nextEval.Passed, nextEval.Total, baseEval.Passed, baseEval.Total)}
	}
	said := fmt.Sprintf("%s answers as well as before", m.Name)
	if size != nil {
		ratio := seconds(t.goal, got.speed) / seconds(t.goal, base.speed)
		if ratio > slowest {
			// Another program may have slowed this one down, so both are
			// measured again and the better round of each counts.
			say("Measuring both once more")
			var again [2]llama.Speed
			for i, r := range []pin.Release{old, next} {
				e.pins.Set(id, r)
				x, err := e.try(ctx, m, recipe, t.goal, size, rounds, false, answerSet{}, false)
				if ctx.Err() != nil {
					return "", nil, context.Canceled
				}
				if err != nil {
					return "", nil, errRefused{fmt.Sprintf("with %s, %v", m.Name, err)}
				}
				again[i] = x.speed
			}
			faster := func(a, b llama.Speed) llama.Speed {
				if seconds(t.goal, a) < seconds(t.goal, b) {
					return a
				}
				return b
			}
			base.speed, got.speed = faster(base.speed, again[0]), faster(got.speed, again[1])
			ratio = seconds(t.goal, got.speed) / seconds(t.goal, base.speed)
		}
		switch {
		case ratio > slowest:
			return "", nil, errRefused{fmt.Sprintf("%s takes %.0f%% longer with it", m.Name, (ratio-1)*100)}
		case ratio > worthwhile:
			said += fmt.Sprintf(" and takes %.0f%% longer", (ratio-1)*100)
		case ratio < 0.5: // most likely something slowed the first measurement
			said += " and is at least as fast"
		case ratio < 1/worthwhile:
			said += fmt.Sprintf(" and is %.0f%% faster", (1/ratio-1)*100)
		default:
			said += " and is as fast"
		}
	}
	if !tuned || rec.Best.Build == "" {
		return said, nil, nil
	}
	// These settings were just measured on the new version, so they go on.
	if size != nil {
		rec.After = got.speed
	}
	return said, &rec, nil
}

// switchEngine puts a version in use. The state file is replaced in one step,
// so that after a power cut one of the two is in use, and both are there.
func (e *Engine) switchEngine(ctx context.Context, id string, m library.Model, old, next pin.Release, use engineUse, tuned *Record, result func() string) error {
	err := e.change(func(s *State) error {
		if ctx.Err() != nil {
			return context.Canceled
		}
		e.pins.Set(id, next)
		if _, had := s.Tuned[e.tuneKeyLocked(m)]; tuned != nil && !had {
			s.Tuned[e.tuneKeyLocked(m)] = *tuned
		}
		e.useLocked(s, id, engineUse{Now: next, Before: &old, Result: result(), At: time.Now()})
		return nil
	})
	if err != nil { // it was not written down, so it does not count
		e.pins.Set(id, old)
		e.mu.Lock()
		e.useLocked(&e.state, id, use)
		e.mu.Unlock()
		return fault.Sort(err)
	}
	// The version before the one before is of no more use.
	if b := use.Before; b != nil && b.Version != old.Version && b.Version != next.Version && pin.Check(id, *b) == nil {
		os.RemoveAll(e.engineFolder(id, b.Version))
	}
	return nil
}

// UndoEngine goes back to the version of an engine that was used before.
func (e *Engine) UndoEngine(id string) error {
	e.mu.Lock()
	use, old := e.state.Engines[id], e.pins.Get(id)
	busy := e.tuning != nil || e.jobs["update-"+id] != nil
	e.mu.Unlock()
	switch {
	case busy:
		return errors.New("Saya is testing or tuning. Stop that first, or wait until it is done")
	case use.Before == nil || pin.Check(id, *use.Before) != nil || !e.onDrive(id, use.Before.Version):
		return errors.New("there is no earlier version to go back to")
	}
	before := *use.Before
	if err := e.takeRoom(e.ctx); err != nil {
		return err
	}
	var again []string
	err := func() error {
		defer e.giveRoom()
		e.mu.Lock()
		var now []*running
		for _, r := range e.running {
			if r.server == nil && r.state == "ready" && runsOn(r.recipe.Build) == id {
				now = append(now, r)
			}
		}
		e.mu.Unlock()
		for _, r := range now {
			if err := e.evictWithin(e.ctx, r, "to use the other version of "+updateName(id)); err != nil {
				return fmt.Errorf("%s is still answering. Try again in a moment", r.name)
			}
			again = append(again, r.id)
		}
		return e.change(func(s *State) error {
			e.pins.Set(id, before)
			u := engineUse{Now: before, Before: &old, At: time.Now(), Result: fmt.Sprintf("%s %s is in use again.", updateName(id), shortVersion(id, before.Version))}
			if before.Serial < old.Serial {
				u.Refused = old.Version
			}
			e.useLocked(s, id, u)
			return nil
		})
	}()
	if err == nil {
		e.note("ok", "%s %s is in use again.", updateName(id), shortVersion(id, before.Version))
	}
	e.loadAgain(again, "going back")
	return err
}

// runsOn is the engine behind a recipe's build.
func runsOn(build string) string {
	if build == pin.Strata || build == pin.Basalt || build == pin.Caldera {
		return build
	}
	return pin.Llama
}

// loadAgain brings back the models that made room for something.
func (e *Engine) loadAgain(ids []string, after string) {
	for _, id := range ids {
		if e.ctx.Err() != nil {
			return
		}
		if err := e.Load(id); err != nil {
			name := id
			if x, _, ok := e.model(id); ok {
				name = x.Name
			}
			e.note("problem", "%s could not be loaded after %s: %v.", name, after, err)
		}
	}
}

// engineView is one engine as the window shows it.
type engineView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Newer   string `json:"newer,omitempty"`   // a version that can be tested
	Refused bool   `json:"refused,omitempty"` // it was tested and not used, or gone back from
	Before  string `json:"before,omitempty"`  // the version to go back to
	Result  string `json:"result,omitempty"`
}

func (e *Engine) engineViewsLocked() []engineView {
	list := []engineView{}
	for _, id := range pin.Engines {
		now, use := e.pins.Get(id), e.state.Engines[id]
		if e.tuning != nil && e.tuning.update && use.Now.Version != "" {
			now = use.Now // the other one is only being tested
		}
		if !e.onDrive(id, now.Version) {
			continue
		}
		v := engineView{ID: id, Name: updateName(id), Version: shortVersion(id, now.Version), Result: use.Result}
		if r, ok := e.newerLocked(id); ok {
			v.Newer, v.Refused = shortVersion(id, r.Version), r.Version == use.Refused
		}
		if b := use.Before; b != nil && e.onDrive(id, b.Version) {
			v.Before = shortVersion(id, b.Version)
		}
		list = append(list, v)
	}
	return list
}
