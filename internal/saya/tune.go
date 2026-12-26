package saya

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"path/filepath"
	"strings"
	"time"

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
	step        string
	trials      []Trial
	planned     int
	cancel      context.CancelFunc
	started     time.Time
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
	if e.tuning != nil {
		e.mu.Unlock()
		cancel()
		return errors.New("Saya is already tuning")
	}
	e.tuning = t
	e.mu.Unlock()
	go e.tune(ctx, t, m)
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
		select { // not takeRoom: tuning never pushes others aside
		case e.room <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		defer e.giveRoom()
		for { // measure on a quiet computer
			e.mu.Lock()
			r := e.idleLocked("", -1, true)
			e.mu.Unlock()
			if r == nil {
				break
			}
			if err := e.evict(ctx, r, ""); err != nil {
				return err
			}
			reload = append(reload, r.id)
		}
		var err error
		rec, err = e.search(ctx, t, m)
		return err
	}()
	t.cancel()
	e.mu.Lock()
	e.tuning = nil
	if !errors.Is(err, context.Canceled) {
		e.tuneMisses = 0
	}
	switch {
	case err == nil:
		e.state.Tuned[e.tuneKeyLocked(m)] = rec
		if serr := e.Home.save(e.state); serr != nil {
			e.noteLocked("problem", "The tuning result could not be saved: %v.", serr)
		}
		text := fmt.Sprintf("%s is tuned. It now writes %.1f words per second", m.Name, rec.After.Write*wordsPerToken)
		if gain := rec.After.Write/max(rec.Before.Write, 0.01) - 1; gain > 0.02 {
			text += fmt.Sprintf(", %.0f%% faster than before", gain*100)
		}
		e.noteLocked("ok", "%s.", text)
	case errors.Is(err, context.Canceled):
		e.noteLocked("note", "Tuning of %s stopped. It starts again later if automatic tuning is on.", m.Name)
		e.last = time.Now()
		if t.auto {
			e.tuneMisses++ // wait longer before the next try
		}
	default:
		e.noteLocked("problem", "%s could not be tuned: %v.", m.Name, err)
		e.state.Tuned[e.tuneKeyLocked(m)] = Record{At: time.Now(), Goal: e.state.Settings.Goal, Best: rec.Best, Checks: err.Error()}
		if rec.Best.Build == "" { // nothing worked, so there is nothing to remember, but do not try for ever
			e.state.Settings.AutoTune = false
			delete(e.state.Tuned, e.tuneKeyLocked(m))
		}
		e.Home.save(e.state)
	}
	e.mu.Unlock()
	if e.ctx.Err() == nil && (err == nil || len(reload) > 0) {
		if err := e.Load(m.ID); err != nil {
			e.note("problem", "%s could not be loaded after tuning: %v.", m.Name, err)
		}
	}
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

// search tries one kind of change after another and keeps what helps.
func (e *Engine) search(ctx context.Context, t *tuning, m library.Model) (Record, error) {
	if err := e.refreshDevices(ctx); err != nil {
		return Record{}, err
	}
	e.mu.Lock()
	goal := e.state.Settings.Goal
	cards, cores, threads := len(e.devices), e.computer.CPU.Cores, e.computer.CPU.Threads
	e.mu.Unlock()
	best := e.plain(m)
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
	base, err := e.try(ctx, m, best, &size, -1, true)
	if err != nil {
		return rec, err
	}
	rec.Best, rec.Before, rec.After = best, base.speed, base.speed
	rec.Checks = fmt.Sprintf("Passed %d of %d answer checks", base.passed, len(checks))
	add(Trial{Label: "Starting settings", Speed: base.speed, Kept: true, Uses: best})
	fastest := seconds(goal, base.speed)

	// Part of the model on the processor changes which settings matter.
	onCards := 0
	for _, n := range base.cards {
		onCards += n
	}
	spilled := cards == 0 || onCards < int(m.Info.Weights()>>20)*95/100

	var groups [][]step // within a group the options exclude each other
	if m.Pack {
		groups = append(groups, []step{
			{"Guessing ahead with MTP", func(r *llama.Recipe) { r.Draft = "mtp" }},
			{"Guessing ahead with DFlash 2", func(r *llama.Recipe) { r.Draft = "dflash2" }},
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
		if spilled { // the engine advises 300 when memory is tight
			groups = append(groups, []step{{"Leaving less spare room on the card", func(r *llama.Recipe) { r.Margin = 300 }}})
		}
	} else {
		groups = e.ggufSteps(m, best, cards, cores, threads, spilled)
	}
	planned := 1
	for _, g := range groups {
		planned += len(g)
	}

	for _, g := range groups {
		start, winner := best, -1
		for _, s := range g {
			next := start
			if s.set(&next); next == start {
				continue
			}
			say(s.label, planned)
			got, err := e.try(ctx, m, next, &size, base.passed, false)
			if ctx.Err() != nil {
				return rec, context.Canceled
			}
			x := Trial{Label: s.label, Speed: got.speed, Uses: next}
			switch {
			case errors.Is(err, errWrong):
				x.Note = "Faster, but its answers got worse, so it was not kept"
			case err != nil:
				x.Note = "Did not work here"
			default:
				now := seconds(goal, got.speed)
				x.Gain = seconds(goal, rec.Before)/now - 1
				if fastest/now >= worthwhile {
					// Only a likely winner is worth the time of checking its answers.
					say("Checking the answers", planned)
					if _, err := e.try(ctx, m, next, nil, base.passed, true); errors.Is(err, errWrong) {
						x.Note = "Faster, but its answers got worse, so it was not kept"
					} else if err == nil {
						if winner >= 0 {
							e.mu.Lock()
							t.trials[winner].Kept = false
							e.mu.Unlock()
						}
						x.Kept, fastest, best, rec.After = true, now, next, got.speed
						e.mu.Lock()
						winner = len(t.trials)
						e.mu.Unlock()
					} else if ctx.Err() != nil {
						return rec, context.Canceled
					}
				}
			}
			add(x)
		}
	}
	// Another program may have slowed the first measurement, which would make any
	// change look good. So the start is measured again before a change is kept.
	if start := rec.Best; best != start {
		say("Measuring the starting settings again", planned+1)
		again, err := e.try(ctx, m, start, &size, base.passed, false)
		if ctx.Err() != nil {
			return rec, context.Canceled
		}
		if err == nil {
			x := Trial{Label: "Starting settings again", Speed: again.speed, Uses: start}
			now := seconds(goal, again.speed)
			if now < seconds(goal, rec.Before) {
				rec.Before = again.speed
			}
			if now/fastest < worthwhile {
				best, rec.After, x.Kept = start, again.speed, true
				x.Note = "The first measurement was slow for another reason, so nothing was changed"
			}
			e.mu.Lock()
			for i := range t.trials {
				if i > 0 && t.trials[i].Speed.Write > 0 {
					t.trials[i].Gain = seconds(goal, rec.Before)/seconds(goal, t.trials[i].Speed) - 1
				}
				t.trials[i].Kept = t.trials[i].Kept && !x.Kept
			}
			e.mu.Unlock()
			x.Gain = seconds(goal, rec.Before)/now - 1
			add(x)
		}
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

// ggufSteps are the changes worth trying with llama.cpp.
func (e *Engine) ggufSteps(m library.Model, best llama.Recipe, cards, cores, threads int, spilled bool) [][]step {
	var groups [][]step
	var other []step
	for _, b := range e.suitable() {
		if b != best.Build && e.Runtime.Installed(b) {
			build, _ := llama.BuildByID(b)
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
			groups = append(groups,
				[]step{{"Compact conversation memory", func(r *llama.Recipe) { r.Cache = "q8_0" }}},
				[]step{{"Leaving less spare room on the card", func(r *llama.Recipe) { r.Margin = cardSpare }}})
		}
	}
	return groups
}

// work is how much to measure with. It is set from the first look, so that a
// trial takes seconds on a fast card and does not take an hour on a slow processor.
type work struct{ read, write int }

type result struct {
	speed  llama.Speed
	passed int
	cards  map[string]int
}

var errWrong = errors.New("the answers got worse")

// try starts the model once, measures it, and can check its answers.
// With size nil it only checks.
func (e *Engine) try(ctx context.Context, m library.Model, rec llama.Recipe, size *work, mustPass int, check bool) (result, error) {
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
		if mustPass < 0 { // the first look
			first, err := p.Ask(ctx, passage(1, size.read), size.write, true)
			if err != nil {
				return out, err
			}
			size.read = min(max(int(first.Speed.Read*4), 100), 2500)
			size.write = min(max(int(first.Speed.Write*4), 16), 192)
		}
		for round := range 2 {
			got, err := e.measure(ctx, p, rec, *size, round)
			if err != nil {
				return out, err
			}
			if out.speed.Write == 0 || seconds("balanced", got) < seconds("balanced", out.speed) {
				out.speed = got
			}
		}
	}
	if check {
		for _, c := range checks {
			a, err := p.Ask(ctx, c.ask, 256, false)
			if err != nil {
				return out, err
			}
			if strings.Contains(strings.ToLower(a.Text), c.want) {
				out.passed++
			}
		}
		if out.passed < mustPass {
			return out, errWrong
		}
	}
	return out, nil
}

// measure reads one long text and writes one long answer. With several
// conversations at once it adds up what they write together.
func (e *Engine) measure(ctx context.Context, p *llama.Process, rec llama.Recipe, w work, round int) (llama.Speed, error) {
	e.mu.Lock()
	goal := e.state.Settings.Goal
	e.mu.Unlock()
	many := 1
	if goal == "many" {
		many = rec.Slots
	}
	long, err := p.Ask(ctx, passage(int64(round+2), w.read), 1, true)
	if err != nil {
		return llama.Speed{}, err
	}
	type answer struct {
		llama.Reply
		err error
	}
	replies := make(chan answer, many)
	for i := range many {
		go func() {
			r, err := p.Ask(ctx, writing[(round+i)%len(writing)], w.write, true)
			replies <- answer{r, err}
		}()
	}
	s := llama.Speed{Read: long.Speed.Read}
	for range many {
		a := <-replies
		if a.err != nil {
			err = a.err
		}
		s.Write += a.Speed.Write
	}
	return s, err
}

var writing = []string{
	"Write a Python class for an inventory in a video game. It can add, remove, stack and sort items. Include comments and examples.",
	"Write a scene for a video game in which two old friends meet again at a harbour. Describe the place, then write their conversation.",
}

// checks have answers that are easy to test. They catch settings that make a model sloppy.
var checks = []struct{ ask, want string }{
	{"What is 17 + 26? Reply with only the number.", "43"},
	{"Here is a list: river, stone, lantern, cloud. Reply with only the third word.", "lantern"},
	{"Remember this: the harbour code is 7491.\n\n" + passage(99, 250) + "\n\nWhat is the harbour code? Reply with only the number.", "7491"},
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
