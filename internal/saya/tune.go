package saya

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

// Trial is one set of settings that was tried.
type Trial struct {
	Label string       `json:"label"`
	Speed llama.Speed  `json:"speed"`
	Gain  float64      `json:"gain"` // compared with the start, 0.25 is a quarter faster
	Kept  bool         `json:"kept"`
	Note  string       `json:"note,omitempty"`
	Uses  llama.Recipe `json:"uses"`
}

type tuning struct {
	model, name string
	auto        bool
	update      bool // it tests a new engine version; see updates.go
	// goal, key and settings are decided when the tuning starts: the goal
	// the mode works toward, where the result is kept, and the settings the
	// start recipe and the offered changes are built from. A settings change
	// mid-tuning moves none of them, so the record describes what was
	// measured. See Tune.
	goal     string
	key      string
	settings Settings
	step     string
	trials   []Trial
	planned  int
	cancel   context.CancelFunc
	started  time.Time
	holds    bool      // it holds the room
	asked    time.Time // a request was turned away while it held the room
	toldDisk bool      // the user was told why the disk is busy
}

// Tune looks for the fastest settings of a model in the background. When Saya started it by
// itself (auto), any other work stops it at once.
func (e *Engine) Tune(id string, auto bool) error {
	m, server, ok := e.model(id)
	switch {
	case !ok:
		return fmt.Errorf("there is no model %q", id)
	case m.Runner != "":
		return errors.New("Strata picks its settings itself, so Saya does not tune it")
	case server != nil || m.Info.Embedding:
		return errors.New("only chat models in files can be tuned")
	case e.plain(m).Build == "":
		return errors.New("there is no engine for this model yet")
	}
	ctx, cancel := context.WithCancel(e.ctx)
	t := &tuning{model: id, name: m.Name, auto: auto, step: "Waiting for replies to finish", cancel: cancel, started: time.Now()}
	e.mu.Lock()
	if e.tuning != nil || e.ctx.Err() != nil {
		e.mu.Unlock()
		cancel()
		if e.ctx.Err() != nil {
			return errors.New("Saya is closing")
		}
		return errors.New("Saya is already tuning")
	}
	// The goal, the key and the settings are decided now: what was measured
	// belongs to the settings of the start, whatever the settings become by
	// the end.
	t.goal, t.key, t.settings = e.goalLocked(), e.tuneKeyLocked(m), e.state.Settings
	e.tuning = t
	e.tunes.Add(1)
	e.mu.Unlock()
	go func() {
		defer e.tunes.Done()
		e.tune(ctx, t, m)
	}()
	return nil
}

// CancelTuning stops tuning. What was measured so far is thrown away.
func (e *Engine) CancelTuning() {
	e.mu.Lock()
	if e.tuning != nil {
		e.tuning.cancel()
	}
	e.mu.Unlock()
}

func (e *Engine) tune(ctx context.Context, t *tuning, m library.Model) {
	var rec Record
	var reload []string
	err := func() error {
		if err := e.takeRoomForTuning(ctx, t); err != nil {
			return err
		}
		defer e.letGo(t)
		if err := e.quiet(ctx, &reload); err != nil {
			return err
		}
		var err error
		rec, err = e.search(ctx, t, m, func() error { return e.breathe(ctx, t, &reload) })
		return err
	}()
	defer t.cancel()
	e.finishTuning(ctx, t, m, rec, err, reload)
}

// finishTuning serializes the decision to publish with CancelTuning.
func (e *Engine) finishTuning(ctx context.Context, t *tuning, m library.Model, rec Record, err error, reload []string) {
	// What is remembered and the first words about it are decided under mu.
	// The disk is written once mu is let go, so the engine carries on while it
	// works; the words the writing earns come after.
	e.mu.Lock()
	// CancelTuning takes this same lock. A stop before publication must
	// discard even a successful final measurement.
	if ctx.Err() != nil {
		err = context.Canceled
	}
	e.tuning = nil
	if !errors.Is(err, context.Canceled) {
		e.tuneMisses = 0
	}
	var (
		first  []Event // words made before the disk is asked
		say    *Event  // the word made after it, when there is one
		saveIt bool
		report bool
	)
	switch {
	case err == nil:
		e.state.Tuned[t.key] = rec
		saveIt, report = true, true
		text := fmt.Sprintf("%s is tuned. It now writes %.1f words per second", m.Name, rec.After.Write*wordsPerToken)
		// The percent the note claims is weighed by the goal the tuning worked
		// toward, the same measure the record's confidence and the keeping
		// decision use, so the two numbers cannot disagree. seconds is always
		// above zero: both of its terms are.
		if gain := seconds(t.goal, rec.Before)/seconds(t.goal, rec.After) - 1; gain > 0.02 {
			text += fmt.Sprintf(", %.0f%% faster than before", gain*100)
		}
		say = &Event{At: time.Now(), Kind: "ok", Text: text + "."}
	case errors.Is(err, context.Canceled):
		e.last = time.Now()
		if t.auto {
			e.tuneMisses++ // wait longer before the next try
		}
		first = append(first, Event{At: time.Now(), Kind: "note", Text: fmt.Sprintf("Tuning of %s stopped. It starts again later if automatic tuning is on.", m.Name)})
	default:
		key := t.key
		prev, had := e.state.Tuned[key]
		switch {
		case rec.Best.Build != "": // the start was measured; keep that
			e.noteLocked("problem", "%s could not be tuned: %v.", m.Name, err)
			e.state.Tuned[key] = Record{At: time.Now(), Goal: t.goal, Best: rec.Best, Checks: err.Error()}
		case had && prev.Best.Build != "": // keep what an earlier tuning found
			e.noteLocked("problem", "%s could not be tuned again: %v. It keeps the settings found before.", m.Name, err)
		default: // nothing worked: try again another day, but not for ever
			n := prev.Failures + 1
			e.state.Tuned[key] = Record{At: time.Now(), Goal: t.goal, Checks: err.Error(), Failures: n}
			if n < tuneTries {
				e.noteLocked("problem", "%s could not be tuned: %v. Saya tries again tomorrow.", m.Name, err)
			} else {
				e.noteLocked("problem", "%s could not be tuned: %v. After %d tries Saya stops tuning it by itself. You can still tune it from the Models tab.", m.Name, err, n)
			}
		}
		saveIt = true
	}
	for _, ev := range first {
		e.addLocked(ev)
	}
	e.mu.Unlock()
	// The disk is written outside mu. persist takes saveMu, so this never
	// interleaves with another write of the state.
	if saveIt {
		if serr := e.persist(); serr != nil {
			e.note("problem", "The tuning result could not be saved: %v.", serr)
		}
	}
	if report {
		if perr := e.exportTuning(m, rec); perr != nil {
			e.note("problem", "The tuning report could not be kept: %v.", perr)
		}
	}
	if say != nil {
		e.note(say.Kind, "%s", say.Text)
	}
	// Bring back every model that was unloaded, the one used last at the end.
	if err == nil && !slices.Contains(reload, m.ID) {
		reload = append(reload, m.ID)
	}
	for _, id := range reload {
		if e.ctx.Err() != nil {
			return
		}
		if err := e.Load(id); err != nil {
			name := id
			if x, _, ok := e.model(id); ok {
				name = x.Name
			}
			e.note("problem", "%s could not be loaded after tuning: %v.", name, err)
		}
	}
}

// tuneTries is how many tunings in a row may find nothing that works before
// automatic tuning leaves that model alone.
const tuneTries = 3

// tuneDueLocked says whether automatic tuning should take a model: it was not
// tuned yet, or the last tunings failed, less than three times and not today.
func (e *Engine) tuneDueLocked(m library.Model, now time.Time) bool {
	rec, ok := e.state.Tuned[e.tuneKeyLocked(m)]
	return !ok || (rec.Best.Build == "" && rec.Failures > 0 && rec.Failures < tuneTries && now.Sub(rec.At) > 24*time.Hour)
}

// takeRoomForTuning takes the room. It is not takeRoom: tuning never
// pushes others aside.
func (e *Engine) takeRoomForTuning(ctx context.Context, t *tuning) error {
	select {
	case e.room <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	e.mu.Lock()
	t.holds = true
	e.mu.Unlock()
	return nil
}

// letGo gives the room back, if tuning holds it.
func (e *Engine) letGo(t *tuning) {
	e.mu.Lock()
	holds := t.holds
	t.holds = false
	e.mu.Unlock()
	if holds {
		e.giveRoom()
	}
}

// quiet unloads every model, so that tuning measures on a quiet computer, and
// adds them to the models to load again afterwards.
func (e *Engine) quiet(ctx context.Context, reload *[]string) error {
	for {
		e.mu.Lock()
		r := e.idleLocked("", -1, true)
		e.mu.Unlock()
		if r == nil {
			return nil
		}
		if err := e.evict(ctx, r, ""); err != nil {
			return err
		}
		if !slices.Contains(*reload, r.id) {
			*reload = append(*reload, r.id)
		}
	}
}

// pauseQuiet is how long requests must have stopped before tuning that paused
// for them goes on. It is longer than retryAfter, so that a module that was
// turned away gets through when it asks again.
var pauseQuiet = 30 * time.Second

// retryAfter is the number of seconds a request turned away by tuning is told to wait.
const retryAfter = 20

// breathe lets requests through between two trials of tuning that the user
// started, when someone waits for the room or a request was turned away. It
// goes on once nobody has asked anything for a while.
func (e *Engine) breathe(ctx context.Context, t *tuning, reload *[]string) error {
	e.mu.Lock()
	asked, step := e.wants > 0 || !t.asked.IsZero(), t.step
	if asked {
		t.step = "Letting requests through"
	}
	e.mu.Unlock()
	if !asked {
		return nil
	}
	e.letGo(t)
	for !e.calm(t) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(pauseQuiet/4, time.Second)):
		}
	}
	if err := e.takeRoomForTuning(ctx, t); err != nil {
		return err
	}
	e.mu.Lock()
	t.asked, t.step = time.Time{}, step
	e.mu.Unlock()
	return e.quiet(ctx, reload)
}

// calm says whether nobody waits for the room or for a model, and nothing was
// asked for a while.
func (e *Engine) calm(t *tuning) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.wants > 0 {
		return false
	}
	for _, r := range e.running {
		if r.busy > 0 || r.state == "loading" {
			return false
		}
	}
	last := e.last
	if t.asked.After(last) {
		last = t.asked
	}
	return time.Since(last) > pauseQuiet
}

// turnAway answers a request while tuning that the user started holds the
// room, and asks the tuning to let requests through after its current trial.
func (e *Engine) turnAway() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.tuning
	if t == nil || t.auto || !t.holds {
		return ""
	}
	t.asked = time.Now()
	if t.update {
		return fmt.Sprintf("Saya is testing %s and answers again when that is done. Try again in %d seconds.", t.name, retryAfter)
	}
	return fmt.Sprintf("Saya is tuning %s and lets requests through between two trials. Try again in %d seconds.", t.name, retryAfter)
}

// wordsPerToken is a rule of thumb for English.
const wordsPerToken = 0.75

// seconds is how long a typical job takes for a goal. Lower is better.
func seconds(goal string, s llama.Speed) float64 {
	read, write := 2000.0, 500.0
	switch goal {
	case "fast":
		read = 500
	case "long":
		read = 16000
	case "many":
		read = 1000
	}
	return read/max(s.Read, 0.01) + write/max(s.Write, 0.01)
}

const worthwhile = 1.03 // smaller gains are noise

func confirmedGain(complete bool, gain, spread float64) bool {
	return complete && gain >= worthwhile-1 && gain > 2*spread && spread >= 0 && !math.IsInf(gain, 0)
}

// confirmRounds is how often the start and the best change are each measured
// in turns before a change is kept.
const confirmRounds = 3

// median is the middle measurement by the goal, or the average of the middle two.
func median(goal string, s []llama.Speed) llama.Speed {
	if len(s) == 0 {
		return llama.Speed{}
	}
	x := slices.Clone(s)
	slices.SortFunc(x, func(a, b llama.Speed) int { return cmp.Compare(seconds(goal, a), seconds(goal, b)) })
	n := len(x)
	if n%2 == 1 {
		return x[n/2]
	}
	a, b := x[n/2-1], x[n/2]
	return llama.Speed{Read: (a.Read + b.Read) / 2, Write: (a.Write + b.Write) / 2}
}

// spreadOf is how much measurements differ, compared with their middle: 0.02 is 2%.
func spreadOf(goal string, s []llama.Speed) float64 {
	if len(s) < 2 {
		return 0
	}
	low, high := seconds(goal, s[0]), seconds(goal, s[0])
	for _, x := range s {
		low, high = min(low, seconds(goal, x)), max(high, seconds(goal, x))
	}
	return (high - low) / seconds(goal, median(goal, s))
}

// search tries one kind of change after another and keeps what helps.
// Between trials it calls pause, which may let requests through first.
func (e *Engine) search(ctx context.Context, t *tuning, m library.Model, pause func() error) (Record, error) {
	if err := e.refreshDevices(ctx); err != nil {
		return Record{}, err
	}
	e.mu.Lock()
	cards, cores, threads := len(e.devices), e.computer.CPU.Cores, e.computer.CPU.Threads
	e.mu.Unlock()
	// The goal is the one decided when the tuning started, and the start
	// recipe is built from the settings of the start: every round is weighed
	// by them, whatever the settings become meanwhile. See Tune.
	goal := t.goal
	best := e.plainWith(m, t.settings)
	rec := Record{Goal: goal}

	say := func(step string, planned int) {
		e.mu.Lock()
		t.step, t.planned = step, planned
		e.mu.Unlock()
	}
	add := func(x Trial) {
		e.mu.Lock()
		t.trials = append(t.trials, x)
		e.mu.Unlock()
	}

	say("Measuring the starting speed", 0)
	size := work{read: 60, write: 12}
	base, err := e.try(ctx, m, best, goal, &size, 2, true, answerSet{}, true)
	if err != nil {
		return rec, err
	}
	rec.Best, rec.Before, rec.After = best, base.speed, base.speed
	rec.Checks = fmt.Sprintf("Passed %d of %d answer checks", base.answers.count(), len(checks))
	add(Trial{Label: "Starting settings", Speed: base.speed, Kept: true, Uses: best})
	// The private suite says what the starting settings answer, so that a
	// change making the answers worse can be refused later. See eval.go.
	say("Asking the private questions", 0)
	// The suite is not handed pause: pausing gives the room back, and the
	// suite's own engine process would keep its memory unseen meanwhile.
	// Requests get their turn before it starts instead.
	if err := pause(); err != nil {
		return rec, err
	}
	baseEval, baseEvalErr := e.suiteRun(ctx, m, best)
	rec.Quality = qualityLine(baseEval, baseEvalErr, "the starting settings")
	bestLabel := ""

	// Part of the model on the processor changes which settings matter.
	onCards := 0
	for _, n := range base.cards {
		onCards += n
	}
	spilled := cards == 0 || onCards < int(m.Info.Weights()>>20)*95/100

	// Within a group the options exclude each other. Only Qwen 4 packs take a
	// choice of helper for guessing ahead.
	var groups [][]step
	if m.Pack && m.Info.Arch == "qwen4exp" {
		groups = append(groups, []step{
			{"Guessing ahead with MTP", func(r *llama.Recipe) { r.Draft = "mtp" }},
			{"Guessing ahead with DFlash 2", func(r *llama.Recipe) { r.Draft = "dflash2" }},
			{"Guessing ahead with DMTP", func(r *llama.Recipe) { r.Draft = "dmtp" }},
			{"Not guessing ahead", func(r *llama.Recipe) { r.Draft = "off" }},
		})
		var guesses []step
		for _, n := range []int{4, 12, 16} {
			guesses = append(guesses, step{fmt.Sprintf("Guessing up to %d ahead", n), func(r *llama.Recipe) {
				if r.Draft != "off" {
					r.DraftN = n
				}
			}})
		}
		groups = append(groups, guesses)
	} else if m.Pack { // other packs guess ahead with their own block, set by how far alone
		guesses := []step{{"Not guessing ahead", func(r *llama.Recipe) { r.Draft = "off" }}}
		for _, n := range []int{4, 8, 12, 16} {
			guesses = append(guesses, step{fmt.Sprintf("Guessing up to %d ahead", n), func(r *llama.Recipe) { r.DraftN = n }})
		}
		groups = append(groups, guesses)
	}
	if m.Pack {
		if spilled { // the engine advises 300 when memory is tight
			groups = append(groups, []step{{"Leaving less spare room on the card", func(r *llama.Recipe) { r.Margin = 300 }}})
		}
	} else {
		groups = e.ggufSteps(m, best, cards, cores, threads, spilled, t.settings.Mode)
	}
	// Successive halving screens the combinations of changes: it measures them
	// all for a short while, keeps the best third, and measures what is left
	// for longer, until the best few have their answers checked and one wins.
	// The starting settings are measured above and are not among them.
	cands := halveCandidates(best, groups, halveMax)
	planned := 0 // measurements in all, with the one of the starting settings; set below
	measure := func(ctx context.Context, c halveCandidate, budget time.Duration, last bool) (llama.Speed, error) {
		rounds := roundsFor(budget, base.speed, size)
		if err := pause(); err != nil {
			return llama.Speed{}, err
		}
		say(c.Label, planned)
		got, err := e.try(ctx, m, c.Uses, goal, &size, rounds, false, base.answers, last)
		return got.speed, err
	}
	plan := halvePlan(len(cands), halveBudgets)
	measured := 1 // the starting settings
	_, found, winSpeed := successiveHalving(ctx, cands, halveBudgets, goal, measure, func(round, left int) {
		// What did not work is not measured again, so each round counts anew.
		planned = measured
		for _, n := range halvePlan(left, halveBudgets[round:]) {
			planned += n
		}
		say(halveProgress(round, len(plan), left), planned)
	}, func(x Trial) {
		// Each result is shown at once: screening takes minutes, and a list
		// that stands still looks stuck.
		if x.Speed.Write > 0 {
			x.Gain = seconds(goal, rec.Before)/seconds(goal, x.Speed) - 1
		}
		measured++
		add(x)
	})
	if ctx.Err() != nil {
		return rec, context.Canceled
	}
	if found.Label != "" {
		best, rec.After, bestLabel = found.Uses, winSpeed, found.Label
	}
	// A trial can look faster by luck, or because another program slowed the
	// first measurement. So the start and the best change are measured again,
	// taking turns, and the change is kept only if it is clearly faster.
	if start := rec.Best; best != start {
		say("Measuring the starting settings and the best change in turns", planned+1)
		var before, after []llama.Speed
		var failed error // the first confirming measurement that did not work
		for range confirmRounds {
			for _, x := range []struct {
				uses llama.Recipe
				to   *[]llama.Speed
			}{{start, &before}, {best, &after}} {
				if err := pause(); err != nil {
					return rec, err
				}
				got, err := e.try(ctx, m, x.uses, goal, &size, 1, false, base.answers, false)
				if ctx.Err() != nil {
					return rec, context.Canceled
				}
				if err == nil {
					*x.to = append(*x.to, got.speed)
				} else if failed == nil {
					failed = err
				}
			}
		}
		// Only a full set of rounds can tell a real gain from a measurement
		// that failed; a change kept on half the rounds would be a guess.
		whole := failed == nil && len(before) == confirmRounds && len(after) == confirmRounds
		gain, spread := 0.0, max(spreadOf(goal, before), spreadOf(goal, after))
		if len(before) > 0 {
			rec.Before = median(goal, before)
		}
		if whole {
			gain = seconds(goal, rec.Before)/seconds(goal, median(goal, after)) - 1
		}
		keep := confirmedGain(whole, gain, spread)
		// Three unusually similar samples can understate noise. Require the
		// slowest candidate to beat the fastest baseline by the same margin.
		if keep {
			for _, x := range before {
				for _, y := range after {
					if seconds(goal, x) < worthwhile*seconds(goal, y) {
						keep = false
					}
				}
			}
		}
		// A change that is faster but answers worse is refused: the private
		// suite asks the best change the questions it asked the start.
		qualityNote := ""
		keptHeadsUp := "" // what the suite could not ask, when the change was kept anyway
		if keep {
			say("Asking the private questions of the best change", planned+1)
			if err := pause(); err != nil {
				return rec, err
			}
			winEval, winErr := e.suiteRun(ctx, m, best)
			rec.Quality += "; " + qualityLine(winEval, winErr, "the best change")
			refuse, note := qualityGate(baseEval, baseEvalErr, winEval, winErr)
			if refuse {
				keep = false
				qualityNote = note
			} else {
				keptHeadsUp = note
			}
		}
		rec.Spread = spread
		again := Trial{Label: "Starting settings, measured in turns", Speed: rec.Before, Uses: start, Kept: !keep}
		winner := Trial{Label: bestLabel + ", measured in turns", Speed: median(goal, after), Uses: best, Kept: keep, Gain: gain}
		switch {
		case !whole:
			// Without every round the gain is unknown, so nothing is kept and
			// the record says what did not work.
			again.Note = fmt.Sprintf("A confirming measurement did not work (%v), so nothing was changed", failed)
			rec.Confidence = fmt.Sprintf("Only %d of %d confirming rounds finished, so nothing was changed", min(len(before), len(after)), confirmRounds)
		case keep:
			rec.After = winner.Speed
			rec.Confidence = fmt.Sprintf("Measured %d times each, in turns with the starting settings: %.0f%% faster, while the rounds differed by at most %.0f%%", len(before), gain*100, spread*100)
		case gain >= worthwhile-1:
			again.Note = "The rounds differed too much to be sure of the gain, so nothing was changed"
			rec.Confidence = fmt.Sprintf("When measured in turns, the best change was %.0f%% faster, but the rounds differed by up to %.0f%%, so nothing was changed", gain*100, spread*100)
		default:
			again.Note = "Measured in turns, the change was not clearly faster, so nothing was changed"
			rec.Confidence = "When measured in turns, no change was at least 3% faster, so nothing was changed"
		}
		if qualityNote != "" {
			again.Note, rec.Confidence = qualityNote, qualityNote
		} else if keep && keptHeadsUp != "" {
			// The change was kept, but the suite could not ask every question;
			// the confidence in what was kept says on how few answers it rests.
			rec.Confidence += "; " + keptHeadsUp
		}
		if !keep {
			best, rec.After = start, rec.Before
		}
		e.mu.Lock()
		for i := 1; i < len(t.trials); i++ {
			if t.trials[i].Speed.Write > 0 {
				t.trials[i].Gain = seconds(goal, rec.Before)/seconds(goal, t.trials[i].Speed) - 1
			}
			t.trials[i].Kept = t.trials[i].Kept && keep
		}
		// The start keeps its flag only when it is what the record keeps:
		// rec.Best is the start when nothing was kept, the change when one was.
		t.trials[0].Kept = !keep
		e.mu.Unlock()
		add(again)
		if whole {
			add(winner)
		}
	} else {
		rec.Confidence = "No change was at least 3% faster"
	}
	e.mu.Lock()
	rec.Trials = append([]Trial{}, t.trials...)
	e.mu.Unlock()
	rec.At, rec.Best = time.Now(), best
	return rec, nil
}

// step is one change that tuning tries.
type step struct {
	label string
	set   func(*llama.Recipe)
}

// ggufSteps are the changes worth trying with llama.cpp. The conversation
// length and the number of conversations are not among them on purpose:
// those follow the user's goal and mode when the model loads (see recipe),
// so a tuned change to them could never be used. What is tried is what
// survives to the load: the build, guessing ahead, the memory the
// conversation keeps, the pieces prompts are read in, the processor threads,
// and flash attention. The mode is the one of the tuning's start, passed in:
// a settings change mid-tuning does not change what is offered. See Tune.
func (e *Engine) ggufSteps(m library.Model, best llama.Recipe, cards, cores, threads int, spilled bool, mode string) [][]step {
	quality := mode == "quality"
	var groups [][]step
	var other []step
	for _, b := range e.suitable() {
		if b != best.Build && e.Runtime.Installed(b) {
			build, _ := e.Runtime.BuildByID(b)
			other = append(other, step{"Using " + build.Name, func(r *llama.Recipe) { r.Build = b }})
		}
	}
	groups = append(groups, other)
	var draft []step
	if m.Info.MTP {
		for _, n := range []int{1, 2, 3} {
			draft = append(draft, step{fmt.Sprintf("Guessing %d ahead", n), func(r *llama.Recipe) { r.Draft, r.DraftN = "mtp", n }})
		}
	} else if m.Draft != "" {
		for _, n := range []int{3, 5, 8} {
			draft = append(draft, step{fmt.Sprintf("Helper model guessing %d ahead", n), func(r *llama.Recipe) { r.Draft, r.DraftN = "dflash2", n }})
		}
	}
	groups = append(groups, draft)
	if spilled && cards > 0 && m.Info.Experts > 0 {
		groups = append(groups, []step{{"Keeping busy experts on the card", func(r *llama.Recipe) { r.MoECache = true }}})
	}
	if cards > 0 {
		groups = append(groups, []step{
			{"Reading prompts in larger pieces", func(r *llama.Recipe) { r.Batch = 1024 }},
			{"Reading prompts in the largest pieces", func(r *llama.Recipe) { r.Batch = 2048 }},
		})
		if !quality {
			// Quality keeps the conversation memory unquantized: its
			// answers matter more than the memory that saving takes.
			groups = append(groups,
				[]step{{"Compact conversation memory", func(r *llama.Recipe) { r.Cache = "q8_0" }}},
				[]step{{"Smallest conversation memory", func(r *llama.Recipe) { r.Cache = "q4_0" }}},
				[]step{{"Flash attention", func(r *llama.Recipe) { r.Flash = true }}},
			)
		}
	}
	if spilled {
		var g []step
		seen := map[int]bool{cores: true, 0: true} // all cores is the start
		for _, n := range []int{cores / 2, cores * 3 / 4, threads} {
			if !seen[n] {
				seen[n] = true
				g = append(g, step{fmt.Sprintf("Using %d processor threads", n), func(r *llama.Recipe) { r.Threads = n }})
			}
		}
		groups = append(groups, g)
		if cards > 0 {
			groups = append(groups, []step{{"Leaving less spare room on the card", func(r *llama.Recipe) { r.Margin = cardSpare }}})
		}
	}
	return groups
}

// leastWritten is how many tokens a round writes at least on a graphics card.
const leastWritten = 512

// work is how much to measure with. It is set from the first look, so that a
// trial takes seconds on a fast card and does not take an hour on a slow processor.
type work struct{ read, write int }

// One entry per startup check. The compiler keeps the array in sync with checks.
type answerSet [len(checks)]bool

func (a answerSet) count() int {
	n := 0
	for _, ok := range a {
		if ok {
			n++
		}
	}
	return n
}

func (a answerSet) retains(required answerSet) bool {
	for i, needed := range required {
		if needed && !a[i] {
			return false
		}
	}
	return true
}

type result struct {
	speed   llama.Speed
	answers answerSet
	cards   map[string]int
}

var errWrong = errors.New("the answers got worse")

// errTiming says a measured speed could not be weighed: a rate that is not a
// real, positive number would make the gain a guess, so the round is refused
// rather than averaged in as though it had been measured.
var errTiming = errors.New("the measured speed is not a real rate")

// validRate says whether a measured rate is a number the tuning can weigh:
// positive, and neither infinite nor not-a-number. An engine that reports a
// speed outside that has mis-measured; the round is refused, not trusted.
func validRate(n float64) bool { return n > 0 && !math.IsNaN(n) && !math.IsInf(n, 0) }

// try starts the model once, measures it in rounds, and can check its
// answers. Its speed is the median of the rounds, weighed by the goal the
// tuning works toward. With size nil it only checks.
func (e *Engine) try(ctx context.Context, m library.Model, rec llama.Recipe, goal string, size *work, rounds int, calibrate bool, required answerSet, check bool) (result, error) {
	var out result
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	p, err := e.run(ctx, m, rec, filepath.Join(e.Home.Logs(), m.ID+".tuning.log"))
	if err != nil {
		return out, err
	}
	defer p.Stop()
	out.cards, _ = p.Usage()
	if size != nil {
		if calibrate {
			first, err := p.Ask(ctx, passage(1, size.read), size.write, true)
			if err != nil {
				return out, err
			}
			e.noteWrote(first.Wrote)
			if !validRate(first.Speed.Read) || !validRate(first.Speed.Write) {
				return out, errTiming // the engine did not measure a real rate to size by
			}
			size.read = min(max(int(first.Speed.Read*4), 100), 2500)
			size.write = min(max(int(first.Speed.Write*4), 16), 192)
			onCard := 0
			for _, n := range out.cards {
				onCard += n
			}
			if onCard > 0 { // short answers on a card vary too much to compare
				size.write = max(size.write, leastWritten)
			}
		}
		var got []llama.Speed
		for round := range rounds {
			s, err := e.measure(ctx, p, rec, goal, *size, round)
			if err != nil {
				return out, err
			}
			got = append(got, s)
		}
		out.speed = median(goal, got)
	}
	if check {
		for i, c := range checks {
			a, err := p.Ask(ctx, c.ask, 256, false)
			if err != nil {
				return out, err
			}
			e.noteWrote(a.Wrote)
			if says(a.Text, c.want) {
				out.answers[i] = true
			}
		}
		if !out.answers.retains(required) {
			return out, errWrong
		}
	}
	return out, nil
}

// measure reads one long text and writes one long answer. With several
// conversations at once it adds up what they write together.
func (e *Engine) measure(ctx context.Context, p *llama.Process, rec llama.Recipe, goal string, w work, round int) (llama.Speed, error) {
	many := 1
	if goal == "many" {
		many = rec.Slots
	}
	long, err := p.Ask(ctx, passage(int64(round+2), w.read), 1, true)
	if err != nil {
		return llama.Speed{}, err
	}
	e.noteWrote(long.Wrote)
	if !validRate(long.Speed.Read) {
		return llama.Speed{}, errTiming // the read rate is not a real one to weigh
	}
	type answer struct {
		llama.Reply
		err error
	}
	replies := make(chan answer, many)
	for i := range many {
		go func() {
			r, err := p.Ask(ctx, writing[(round+i)%len(writing)], w.write, true)
			e.noteWrote(r.Wrote)
			replies <- answer{r, err}
		}()
	}
	s := llama.Speed{Read: long.Speed.Read}
	for range many {
		a := <-replies
		if a.err != nil {
			err = a.err
		}
		if !validRate(a.Speed.Write) && err == nil {
			err = errTiming // a write rate that is not real would poison the sum
		}
		s.Write += a.Speed.Write
	}
	return s, err
}

// writing asks for long answers, because Basalt and Caldera do not take
// ignore_eos and stop where the answer ends.
var writing = []string{
	"Write a Python class for an inventory in a video game. It can add, remove, stack and sort items. Include comments and examples, and explain each method in detail. Write at least 1,000 words.",
	"Write a long scene for a video game in which two old friends meet again at a harbour. Describe the place in detail, then write their conversation. Write at least 1,000 words.",
}

// checks have answers that are easy to test. They catch settings that make a model sloppy.
var checks = [...]struct{ ask, want string }{
	{"What is 17 + 26? Reply with only the number.", "43"},
	{"Here is a list: river, stone, lantern, cloud. Reply with only the third word.", "lantern"},
	{"Remember this: the harbour code is 7491.\n\n" + passage(99, 250) + "\n\nWhat is the harbour code? Reply with only the number.", "7491"},
}

// says tells whether an answer contains the wanted word on its own. A model
// that writes "The answer is 43." says 43, and one that answers "143" does
// not: a word inside a longer word is not the word asked for. The wanted word
// is a single word, without punctuation.
func says(text, want string) bool {
	want = strings.ToLower(want)
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if word == want {
			return true
		}
	}
	return false
}

// passage is plain text of a given length. The same seed gives the same text.
func passage(seed int64, words int) string {
	r := rand.New(rand.NewSource(seed))
	who := strings.Fields("captain gardener child painter traveller neighbour teacher sailor baker musician")
	did := strings.Fields("found carried painted opened followed remembered repaired borrowed counted described")
	what := strings.Fields("lantern bridge letter garden boat window map stone basket clock")
	when := []string{"before the rain", "in the early morning", "near the old wall", "without a word", "after the market closed", "for the second time"}
	var b strings.Builder
	for n := 0; n < words; n += 9 {
		fmt.Fprintf(&b, "The %s %s the %s %s. ", who[r.Intn(len(who))], did[r.Intn(len(did))], what[r.Intn(len(what))], when[r.Intn(len(when))])
	}
	return b.String()
}
