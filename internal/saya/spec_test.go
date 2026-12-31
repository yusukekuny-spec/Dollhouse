package saya

// Tests for guessing ahead: what kind of request this is, what Saya does
// with what it learned about each kind, and how the learning survives a
// restart.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"dollhouse/engine/internal/basalt"
	"dollhouse/engine/internal/gguf"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

// The kind of a request comes from its own words and shape.
func TestClassifyWorkload(t *testing.T) {
	msgs := func(contents ...string) json.RawMessage {
		var b strings.Builder
		b.WriteByte('[')
		for i, c := range contents {
			if i > 0 {
				b.WriteByte(',')
			}
			m, _ := json.Marshal(map[string]any{"role": "user", "content": c})
			b.Write(m)
		}
		b.WriteByte(']')
		return json.RawMessage(b.String())
	}
	fields := func(extra map[string]json.RawMessage, contents ...string) map[string]json.RawMessage {
		f := map[string]json.RawMessage{"messages": msgs(contents...)}
		for k, v := range extra {
			f[k] = v
		}
		return f
	}
	for _, c := range []struct {
		name   string
		fields map[string]json.RawMessage
		want   string
	}{
		{"a plain question", fields(nil, "Hello, how are you today?"), ClassChat},
		{"greeting alone", fields(nil, "hi"), ClassChat},
		{"tools to call", fields(map[string]json.RawMessage{"tools": json.RawMessage(`[{"type":"function"}]`)}, "what is the weather?"), ClassStructured},
		{"the older functions key", fields(map[string]json.RawMessage{"functions": json.RawMessage(`[{"name":"x"}]`)}, "hi"), ClassStructured},
		{"a JSON shape asked for", fields(map[string]json.RawMessage{"response_format": json.RawMessage(`{"type":"json_object"}`)}, "hi"), ClassStructured},
		{"plain text asked for", fields(map[string]json.RawMessage{"response_format": json.RawMessage(`{"type":"text"}`)}, "hi"), ClassChat},
		{"no tools worth the name", fields(map[string]json.RawMessage{"tools": json.RawMessage(`[]`)}, "hi"), ClassChat},
		{"an edit", fields(nil, "Please fix this typo in the README."), ClassEditing},
		{"a diff", fields(nil, "@@ -1,2 +1,2 @@\n-old\n+new"), ClassEditing},
		{"a refactor", fields(nil, "Refactor this class into two."), ClassEditing},
		{"code in a fence", fields(nil, "What does ```python\nprint(1)\n``` do?"), ClassCode},
		{"code asked for", fields(nil, "Write code that reverses a list."), ClassCode},
		{"a compile error", fields(nil, "This code has a syntax error I cannot see."), ClassCode},
		{"a story", fields(nil, "Write me a story about a lighthouse."), ClassCreative},
		{"a poem", fields(nil, "Do you know any poem about the sea?"), ClassCreative},
		{"a proof", fields(nil, "Prove that there are infinitely many primes, step by step."), ClassReasoning},
		{"a calculation", fields(nil, "How many hours until Friday?"), ClassReasoning},
		{"multimodal parts", map[string]json.RawMessage{"messages": json.RawMessage(`[{"role":"user","content":[{"type":"text","text":"Draw me a dragon."}]}]`)}, ClassCreative},
		{"only the last messages count", fields(nil, "explain the compile flags in detail", "unrelated chat", "unrelated chat 2", "unrelated chat 3", "hello there"), ClassChat},
		{"nothing at all", map[string]json.RawMessage{}, ClassChat},
		{"broken messages", map[string]json.RawMessage{"messages": json.RawMessage(`not json`)}, ClassChat},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := classifyWorkload(c.fields); got != c.want {
				t.Fatalf("%s: classified %q, want %q", c.name, got, c.want)
			}
		})
	}
}

// Each kind starts at its own depth: repetitive work guesses far, varied
// work guesses little.
func TestSpecDepth(t *testing.T) {
	for class, want := range map[string]int{
		ClassCode:       8,
		ClassStructured: 8,
		ClassCreative:   2,
		ClassEditing:    4,
		ClassReasoning:  4,
		ClassChat:       4,
		"something-new": 4,
	} {
		if got := specDepth(class); got != want {
			t.Errorf("depth of %q is %d, want %d", class, got, want)
		}
	}
}

// applySpec only changes guessing ahead, and never overrides a choice that
// was measured.
func TestApplySpec(t *testing.T) {
	pack := library.Model{ID: "p", Pack: true, Info: ggInfo("qwen4exp")}
	other := library.Model{ID: "o", Pack: true, Info: ggInfo("museglimmer")}
	mtp := library.Model{ID: "m", Info: ggInfo("qwen4exp")}
	mtp.Info.MTP = true
	helper := library.Model{ID: "h", Draft: "/models/dflash.gguf", Info: ggInfo("qwen4exp")}
	plainGGUF := library.Model{ID: "g", Info: ggInfo("qwen4exp")}
	for _, c := range []struct {
		name   string
		m      library.Model
		class  string
		learn  SpecChoice
		before llama.Recipe
		want   llama.Recipe // only Draft and DraftN are compared
	}{
		{"a pack guesses with its drafter", pack, ClassChat, SpecChoice{}, llama.Recipe{}, llama.Recipe{Draft: "dflash2", DraftN: 4}},
		{"code guesses further", pack, ClassCode, SpecChoice{}, llama.Recipe{}, llama.Recipe{Draft: "dflash2", DraftN: 8}},
		{"creative guesses little", pack, ClassCreative, SpecChoice{}, llama.Recipe{}, llama.Recipe{Draft: "dflash2", DraftN: 2}},
		{"what the requests showed wins over the kind", pack, ClassCreative, SpecChoice{DraftN: 6}, llama.Recipe{}, llama.Recipe{Draft: "dflash2", DraftN: 6}},
		{"never further than the engines accept", pack, ClassCode, SpecChoice{DraftN: 100}, llama.Recipe{}, llama.Recipe{Draft: "dflash2", DraftN: 16}},
		{"learned off stays off", pack, ClassCode, SpecChoice{Draft: "off"}, llama.Recipe{}, llama.Recipe{Draft: "off", DraftN: 0}},
		{"a tuned off is not turned back on", pack, ClassCode, SpecChoice{}, llama.Recipe{Draft: "off"}, llama.Recipe{Draft: "off", DraftN: 0}},
		{"a tuned method and depth stand", pack, ClassCode, SpecChoice{}, llama.Recipe{Draft: "dflash2", DraftN: 3}, llama.Recipe{Draft: "dflash2", DraftN: 3}},
		{"a tuned method takes the kind's depth when none was measured", pack, ClassCode, SpecChoice{}, llama.Recipe{Draft: "dflash2"}, llama.Recipe{Draft: "dflash2", DraftN: 8}},
		{"another recipe's method stands", other, ClassChat, SpecChoice{}, llama.Recipe{Draft: "mtp"}, llama.Recipe{Draft: "mtp", DraftN: 4}},
		{"a pack with its own block only takes the depth", other, ClassCode, SpecChoice{DraftN: 5}, llama.Recipe{}, llama.Recipe{DraftN: 5}},
		{"a pack with its own block is never forced to guess", other, ClassCode, SpecChoice{}, llama.Recipe{}, llama.Recipe{}},
		{"the model's own head", mtp, ClassChat, SpecChoice{}, llama.Recipe{}, llama.Recipe{Draft: "mtp", DraftN: 4}},
		{"a helper file", helper, ClassChat, SpecChoice{}, llama.Recipe{}, llama.Recipe{Draft: "dflash2", DraftN: 4}},
		{"a file that cannot guess is left alone", plainGGUF, ClassCode, SpecChoice{}, llama.Recipe{}, llama.Recipe{}},
		{"learned off is kept for every file", plainGGUF, ClassCode, SpecChoice{Draft: "off"}, llama.Recipe{}, llama.Recipe{Draft: "off"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := c.before
			applySpec(&r, c.m, c.class, c.learn)
			if r.Draft != c.want.Draft || r.DraftN != c.want.DraftN {
				t.Fatalf("recipe is %+v, want Draft %q DraftN %d", r, c.want.Draft, c.want.DraftN)
			}
			// Everything else must stay as it was.
			if c.before.Context != 0 || r.Context != 0 || r.Slots != 0 {
				t.Error("applySpec changed something beyond guessing ahead")
			}
		})
	}
}

// specAdjust turns the learned share into a decision, and only once enough
// answers were seen.
func TestSpecAdjust(t *testing.T) {
	keep := func(c SpecChoice) SpecChoice {
		specAdjust(&c, ClassCode)
		return c
	}
	few := keep(SpecChoice{Samples: specSamples - 1, Accept: 0.9, DraftN: 8})
	if few.Draft == "off" || few.DraftN != 8 {
		t.Errorf("too few answers already changed the choice: %+v", few)
	}
	off := keep(SpecChoice{Samples: specSamples, Accept: 0.1, DraftN: 8})
	if off.Draft != "off" {
		t.Errorf("poor acceptance did not turn guessing off: %+v", off)
	}
	half := keep(SpecChoice{Samples: specSamples, Accept: 0.4, DraftN: 8})
	if half.DraftN != 4 || half.Draft == "off" {
		t.Errorf("middling acceptance should halve the depth, got %+v", half)
	}
	one := keep(SpecChoice{Samples: specSamples, Accept: 0.4, DraftN: 1})
	if one.DraftN != 1 {
		t.Errorf("a depth of one cannot go lower: %+v", one)
	}
	grow := keep(SpecChoice{Samples: specSamples, Accept: 0.8, DraftN: 2})
	if grow.DraftN != 4 {
		t.Errorf("good acceptance should let it guess as far as the kind allows, got %+v", grow)
	}
	cap := keep(SpecChoice{Samples: specSamples, Accept: 0.8, DraftN: 8})
	if cap.DraftN != 8 {
		t.Errorf("good acceptance never goes past the kind's depth: %+v", cap)
	}
	stays := keep(SpecChoice{Samples: specSamples, Accept: 0.9, Draft: "off", DraftN: 0})
	if stays.Draft != "off" {
		t.Errorf("a learned off flickers back on: %+v", stays)
	}
}

// What was learned is kept, by model and kind, and survives a restart.
func TestRememberSpecSurvivesARestart(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	for i := 0; i < specSamples; i++ {
		e.rememberSpec("m1", ClassChat, 0.1)
		e.rememberSpec("m2", ClassChat, 0.9)
		e.rememberSpec("m1", ClassCode, 0.9)
	}
	e.mu.Lock()
	chat1, code1, chat2 := e.state.Spec[specKey("m1", ClassChat)], e.state.Spec[specKey("m1", ClassCode)], e.state.Spec[specKey("m2", ClassChat)]
	e.mu.Unlock()
	if chat1.Draft != "off" || chat1.Samples != specSamples {
		t.Errorf("poor answers did not turn m1's chat guessing off: %+v", chat1)
	}
	if chat2.Draft == "off" || chat2.DraftN != specDepth(ClassChat) {
		t.Errorf("good answers changed m2's chat learning wrongly: %+v", chat2)
	}
	if code1.Draft == "off" {
		t.Errorf("what one kind learned bled into another: %+v", code1)
	}
	if chat1.At.IsZero() {
		t.Error("the learning has no time")
	}
	e.saveSpec(time.Now(), true) // as Close does
	s, err := e.Home.load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Spec[specKey("m1", ClassChat)].Draft != "off" {
		t.Errorf("the learning did not survive the restart: %+v", s.Spec)
	}
}

// A pack loaded for a kind of request guesses ahead with the file's own way,
// at the kind's depth.
func TestPackLoadsGuessingAhead(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 20})
	give(t, e, qwenPack)
	ask := func(msg string) {
		t.Helper()
		w := httptest.NewRecorder()
		body := `{"model":"` + packID + `","messages":[{"role":"user","content":"` + msg + `"}]}`
		e.pass(w, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)), Module{ID: "aria", Priority: 1})
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	ask("hello there") // chat: depth 4
	all := started(t)
	if len(all) == 0 {
		t.Fatal("the pack never started")
	}
	if !has(all[len(all)-1], "--drafter", "dflash2") || !has(all[len(all)-1], "--spec", "4") {
		t.Fatalf("the pack did not load guessing ahead: %v", all[len(all)-1])
	}
}

// What was learned that guessing does not pay for is kept across loads.
func TestLearnedOffStaysOffOnLoad(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 20})
	give(t, e, qwenPack)
	// Put what was learned the way learning would have: the map starts nil
	// until the first answer is counted. The lock is released before the
	// request below, which takes it itself.
	e.mu.Lock()
	if e.state.Spec == nil {
		e.state.Spec = map[string]SpecChoice{}
	}
	e.state.Spec[specKey(packID, ClassChat)] = SpecChoice{Draft: "off"}
	e.mu.Unlock()
	w := httptest.NewRecorder()
	body := `{"model":"` + packID + `","messages":[{"role":"user","content":"hello there"}]}`
	e.pass(w, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)), Module{ID: "aria", Priority: 1})
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	all := started(t)
	last := all[len(all)-1]
	if !has(last, "--spec", "0") || has(last, "--drafter", "dflash2") {
		t.Fatalf("learned off did not keep the pack from guessing: %v", last)
	}
}

// When the engine counts its guesses, Saya learns from the share that comes
// back, and the learning changes the next load.
func TestSpecLearnedFromAnswers(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5, SpecDraft: 10, SpecAccept: 4}) // 0.4: middling
	give(t, e, qwenPack)
	ask := func() {
		t.Helper()
		w := httptest.NewRecorder()
		body := `{"model":"` + packID + `","messages":[{"role":"user","content":"explain the syntax error in this code"}]}`
		e.pass(w, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)), Module{ID: "aria", Priority: 1})
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	for i := 0; i < specSamples; i++ {
		ask()
	}
	e.mu.Lock()
	c := e.state.Spec[specKey(packID, ClassCode)]
	e.mu.Unlock()
	// Code starts at depth 8; a middling share halves it.
	if c.Samples != specSamples {
		t.Fatalf("the answers were not counted: %+v", c)
	}
	if c.Accept < 0.39 || c.Accept > 0.41 {
		t.Errorf("the share is %v, want 0.4", c.Accept)
	}
	if c.DraftN != specDepth(ClassCode)/2 {
		t.Errorf("a middling share did not halve the depth: %+v", c)
	}
	if c.Draft == "off" {
		t.Error("a middling share turned guessing off")
	}
	// The next load of the model guesses the learned distance.
	if err := e.Unload(packID); err != nil {
		t.Fatal(err)
	}
	ask()
	all := started(t)
	last := all[len(all)-1]
	if !has(last, "--drafter", "dflash2") || !has(last, "--spec", "4") {
		t.Fatalf("the next load did not use what was learned: %v", last)
	}
}

// An engine that says nothing about its guesses teaches nothing.
func TestSilentEngineTeachesNothing(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	for i := 0; i < specSamples+2; i++ {
		w := httptest.NewRecorder()
		body := `{"model":"` + packID + `","messages":[{"role":"user","content":"hello there"}]}`
		e.pass(w, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)), Module{ID: "aria", Priority: 1})
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	e.mu.Lock()
	n := len(e.state.Spec)
	e.mu.Unlock()
	if n != 0 {
		t.Errorf("learning happened without the engine counting its guesses: %+v", e.state.Spec)
	}
}

// An engine that says how many guesses it made but not how many were
// accepted has not said the guesses were poor. Saya must not read the
// missing counter as zero and learn that guessing never pays.
func TestLearnDoesNotReadMissingCountersAsZero(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	r := &running{id: "m1", class: ClassChat}
	l := &link{}

	// Guesses were made, acceptance unknown, many answers over.
	for range specSamples {
		e.learn(r, l, []byte(`{"n_draft":10}`))
	}
	e.mu.Lock()
	n := len(e.state.Spec)
	e.mu.Unlock()
	if n != 0 {
		t.Fatalf("an engine that named only its guesses was learned from: %+v", e.state.Spec)
	}

	// An answer that names neither counter teaches nothing either.
	e.learn(r, l, []byte(`{"text":"done"}`))
	e.mu.Lock()
	n = len(e.state.Spec)
	e.mu.Unlock()
	if n != 0 {
		t.Errorf("an answer with no counters at all was learned from: %+v", e.state.Spec)
	}

	// When the engine says both, the share is learned.
	e.learn(r, l, []byte(`{"n_draft":10,"n_accept":2}`))
	e.mu.Lock()
	c := e.state.Spec[specKey("m1", ClassChat)]
	e.mu.Unlock()
	if c.Samples != 1 || c.Accept != 0.2 {
		t.Errorf("the share was not learned from what the engine said: %+v", c)
	}
}

// The hold path without a kind is untouched: a model loaded by name or by a
// module that does not say keeps its plain recipe.
func TestHoldWithoutKindDoesNotGuess(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 20})
	give(t, e, qwenPack)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := e.hold(ctx, packID)
	if err != nil {
		t.Fatal(err)
	}
	defer e.release(r)
	if r.recipe.Draft != "" || r.recipe.DraftN != 0 {
		t.Errorf("a load with no kind started guessing: %+v", r.recipe)
	}
}

func ggInfo(arch string) gguf.Info {
	return gguf.Info{Arch: arch, ContextMax: 262144}
}

// tunedWithoutHelper keeps a tuning that tried DFlash 2 on the pack and kept
// the starting settings, as a finished tuning does when its answers got worse.
func tunedWithoutHelper(e *Engine, m library.Model, trials bool) {
	start := e.plain(m)
	rec := Record{At: time.Now(), Goal: "balanced", Best: start,
		Confidence: "When measured in turns, no change was at least 3% faster, so nothing was changed"}
	if trials {
		rec.Trials = []Trial{{Label: "Starting settings", Kept: true, Uses: start},
			{Label: "Guessing ahead with DFlash 2", Note: "Faster or slower, but its answers got worse, so it was not kept"}}
	}
	e.mu.Lock()
	e.state.Tuned[e.tuneKeyLocked(m)] = rec
	e.mu.Unlock()
}

func askAsModule(t *testing.T, e *Engine) {
	t.Helper()
	w := httptest.NewRecorder()
	body := `{"model":"` + packID + `","messages":[{"role":"user","content":"hello there"}]}`
	e.pass(w, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)), Module{ID: "aria", Priority: 1})
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// Tuning measured DFlash 2 on this pack and kept none of the helpers. A
// module's request that loads the pack does not add --drafter dflash2,
// although the kept recipe, as saved by every Saya so far, leaves the
// choice empty (L1-H2).
func TestRequestKeepsTheHelperThatTuningRefusedOff(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	m, _, ok := e.model(packID)
	if !ok {
		t.Fatal("no pack")
	}
	tunedWithoutHelper(e, m, true)
	askAsModule(t, e)
	all := started(t)
	if len(all) == 0 {
		t.Fatal("the pack never started")
	}
	if last := all[len(all)-1]; slices.Contains(last, "--drafter") {
		t.Errorf("tuning refused every helper for this pack, yet a module's request loads it with one: %v", last)
	}
}

// A tuning that stopped before it compared the helpers decided nothing, so
// the request's kind still chooses how the pack guesses ahead.
func TestUnfinishedTuningLeavesTheHelperToTheRequest(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	m, _, _ := e.model(packID)
	tunedWithoutHelper(e, m, false)
	askAsModule(t, e)
	all := started(t)
	if len(all) == 0 || !has(all[len(all)-1], "--drafter", "dflash2") {
		t.Errorf("with nothing decided by tuning, the request's kind does not choose DFlash 2: %v", all)
	}
}

// A load that fails with a helper for guessing ahead is tried once without it.
func TestLoadThatFailsWithAHelperIsTriedWithoutIt(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5, D2Late: 1}) // every start with dflash2 refuses
	give(t, e, qwenPack)
	askAsModule(t, e)
	all := started(t)
	if len(all) == 0 || slices.Contains(all[len(all)-1], "--drafter") {
		t.Errorf("the pack was not started again without its helper: %v", all)
	}
	e.mu.Lock()
	broken := e.packFaultLocked()
	e.mu.Unlock()
	if broken != "" {
		t.Errorf("a start that failed only with the helper made Caldera count as not working: %s", broken)
	}
}

// The memory a GGUF file needs counts its helper model when the recipe loads it.
func TestNeedCountsTheHelperModel(t *testing.T) {
	helper := filepath.Join(t.TempDir(), "dflash2-helper.gguf")
	if err := os.WriteFile(helper, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(helper, 1900<<20); err != nil {
		t.Fatal(err)
	}
	m := library.Model{ID: "x", Draft: helper, Info: gguf.Info{Size: 20 << 30}}
	plain, with := needMiB(m, llama.Recipe{}), needMiB(m, llama.Recipe{Draft: "dflash2", DraftN: 4})
	if with-plain != 1900 {
		t.Errorf("the helper adds %d MiB, want its 1900", with-plain)
	}
	if own := needMiB(m, llama.Recipe{Draft: llama.DraftOwn}); own != plain {
		t.Errorf("a recipe without the helper counts %d MiB, want %d", own, plain)
	}
}

// Basalt and Caldera are given no drafter for a recipe that keeps their own way.
func TestOwnWayGivesTheEngineNoDrafter(t *testing.T) {
	for _, d := range []string{"", llama.DraftOwn} {
		a := basalt.Arguments(llama.Recipe{Draft: d, Context: 8192}, library.Model{Path: "/m.basalt", ID: "m"}, 1, 0, 0, "/k")
		if slices.Contains(a, "--drafter") || slices.Contains(a, "--spec") {
			t.Errorf("Draft %q gives %v", d, a)
		}
	}
}

// specOnDisk is what saya.json holds about one model and kind of request.
func specOnDisk(t *testing.T, e *Engine, model, class string) SpecChoice {
	t.Helper()
	b, err := os.ReadFile(e.Home.file())
	if os.IsNotExist(err) {
		return SpecChoice{} // nothing was written yet
	}
	if err != nil {
		t.Fatal(err)
	}
	s, err := parseState(b)
	if err != nil {
		t.Fatal(err)
	}
	return s.Spec[specKey(model, class)]
}

// What the answers teach about guessing ahead is kept in memory and written
// by housekeeping at most every 30 seconds, and when Saya closes, never while
// an answer holds its turn (L4-M4).
func TestLearnedAnswersAreWrittenByHousekeeping(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	for range 5 {
		e.rememberSpec("some-model", "chat", 0.7) // what learn does after one answer
		if n := specOnDisk(t, e, "some-model", "chat").Samples; n > 0 {
			t.Fatalf("saya.json was written inside the request: it holds %d answers", n)
		}
	}
	e.saveSpec(time.Now(), false)
	if n := specOnDisk(t, e, "some-model", "chat").Samples; n != 5 {
		t.Errorf("housekeeping wrote %d of the 5 answers", n)
	}
	e.rememberSpec("some-model", "chat", 0.7)
	e.saveSpec(time.Now(), false) // less than 30 seconds later
	if n := specOnDisk(t, e, "some-model", "chat").Samples; n != 5 {
		t.Errorf("housekeeping wrote again within 30 seconds: %d answers", n)
	}
	e.Close()
	if n := specOnDisk(t, e, "some-model", "chat").Samples; n != 6 {
		t.Errorf("after Close saya.json holds %d answers, want 6", n)
	}
}
