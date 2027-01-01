# Test validity check: suggested tests

The fifth check broke the code on purpose about 60 times and listed the breaks no test noticed. These are the tests it suggested. Each was written to fail on the break and pass on the code it reviewed (before the round 2 fixes). Test 2 was added later, as `TestTuningRefusesAFasterChangeThatAnswersWorse` in `internal/saya/eval_test.go`. Tests 1 and 3 have not been added.

## 1. First-ask failures are marked unasked (internal/eval)
```go
type failsAll struct{}

func (failsAll) Ask(context.Context, string, int) (string, error) { return "", errors.New("the engine stopped") }

func TestRowsUnaskedOnTheFirstAskAreMarked(t *testing.T) {
	res, _ := Run(context.Background(), failsAll{}, "m", []Task{{ID: "a", Prompt: "x", Want: []string{"43"}}})
	if r := res.Tasks[0]; !r.Unasked || r.Passed || res.Unasked != 1 {
		t.Errorf("a question that could not be asked is not marked: %+v (count %d)", r, res.Unasked)
	}
}
```

## 2. Tuning refuses a faster change that answers worse (internal/saya)
Needs a new stand-in knob in fake_test.go: add `D2Forgets bool` to `knobs`, and just before the settled-shape block add
`if k.D2Forgets && option("--drafter") == "dflash2" && strings.Contains(ask, "The code is ") { text = "I do not remember" }`.
```go
func TestTuningRefusesAFasterChangeThatAnswersWorse(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{D2Forgets: true})
	give(t, e, qwenPack)
	if err := e.Tune(packID, false); err != nil {
		t.Fatal(err)
	}
	waitTuned(e)
	m, _, _ := e.model(packID)
	e.mu.Lock()
	rec, ok := e.state.Tuned[e.tuneKeyLocked(m)]
	e.mu.Unlock()
	if !ok {
		t.Fatal("tuning left no record")
	}
	if rec.Best.Draft == "dflash2" {
		t.Errorf("a change that answered worse was kept: %+v", rec.Best)
	}
	if !strings.Contains(rec.Confidence, "got worse") {
		t.Errorf("record: %q", rec.Confidence)
	}
}
```

## 3. System memory promises count only what unloading gives back, and unload it (internal/saya)
```go
func TestSystemMemoryPromiseCountsOnlyWhatUnloadingGivesBack(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.computer.Memory.Available = 2 << 30
	e.running["m"] = &running{id: "m", name: "M", state: "ready", host: 3000, used: time.Now()}
	if p := e.planLeaseLocked(0, 8000); p != nil {
		t.Errorf("8000 planned with 2048 free + 3000 back: %+v", p)
	}
	if p := e.planLeaseLocked(0, 4500); p != nil && len(p.victims) == 0 {
		t.Errorf("granted with nothing unloaded: %+v", p)
	}
}
```

## Other gaps it found
- gate.go `next()`: removing `g.now = g.start(w.who)` goes unnoticed. Test idea: alternate two modules for 100 turns of 10 seconds with one always waiting, then require `g.start("zed") >= 400`.
- tune.go: the 3% threshold (`gain >= worthwhile-1`) is never tested. Test idea: a knob that makes one change 1 to 2% faster with no noise; the start must be kept.
- placeLocked's edge cases and roomToGrowLocked's `card >= 0` guard are untested.
- benchmark Match: no test runs the same build twice.
- Migration is tested only on Tuned, not on Unfit or PackFault.
- comparedPercents: the change's unasked rows and the nothing-in-common case are untested.
- structured.go: "every described key when none required" and the copy of answers over 32 MiB are untested.
- halving_test.go:277 only checks that Note is not empty.
