package saya

// Tests for the private suite's wiring: that the questions are settled and
// distinct, that the gate preserves measured successes, and that a
// tuning keeps a report of what the suite said.

import (
	"strings"
	"testing"

	"dollhouse/engine/internal/eval"
	"dollhouse/engine/internal/llama"
)

func TestPrivateQuestionsAreSettled(t *testing.T) {
	seen := map[string]bool{}
	for _, q := range privateQuestions {
		if q.ID == "" || q.Category == "" || q.Prompt == "" {
			t.Errorf("a question lacks a name, a kind or a prompt: %+v", q)
		}
		if seen[q.ID] {
			t.Errorf("two questions share the name %q", q.ID)
		}
		seen[q.ID] = true
		if q.Tokens <= 0 {
			t.Errorf("%q asks for no answer length", q.ID)
		}
		if len(q.Want) == 0 && len(q.JSON) == 0 && q.MinWords == 0 && q.MaxWords == 0 {
			t.Errorf("%q is settled by nothing: it could never fail", q.ID)
		}
		if q.Retries < 0 || (q.Retries > 0 && len(q.JSON) == 0) {
			t.Errorf("%q retries a shape it does not check", q.ID)
		}
	}
	// The suite covers the work the plan asks for.
	for _, cat := range []string{"reasoning", "instruction", "long-context", "structured", "go", "python", "gdscript", "blender", "english", "spanish", "planning", "creative"} {
		if !hasCategory(cat) {
			t.Errorf("no question stands for %q", cat)
		}
	}
}

func hasCategory(cat string) bool {
	for _, q := range privateQuestions {
		if q.Category == cat {
			return true
		}
	}
	return false
}

func TestQualityGateRequiresComparableMeasurements(t *testing.T) {
	base := eval.Result{Ran: true, Total: 10, Passed: 8}
	win := eval.Result{Ran: true, Total: 10, Passed: 6}
	if refuse, note := qualityGate(base, nil, win, nil); !refuse || !strings.Contains(note, "got worse") {
		t.Errorf("a measured worsening should be refused: %v %q", refuse, note)
	}
	if refuse, _ := qualityGate(base, nil, base, nil); refuse {
		t.Error("the same answers are not a worsening")
	}
	better := eval.Result{Ran: true, Total: 10, Passed: 9}
	if refuse, _ := qualityGate(base, nil, better, nil); refuse {
		t.Error("better answers are kept")
	}
	// No measurements cannot justify a change.
	if refuse, _ := qualityGate(eval.Result{}, nil, eval.Result{}, nil); !refuse {
		t.Error("missing evaluation on both sides was accepted")
	}
	if refuse, _ := qualityGate(eval.Result{}, nil, win, nil); !refuse {
		t.Error("missing baseline was accepted")
	}
	if refuse, _ := qualityGate(base, nil, eval.Result{}, nil); !refuse {
		t.Error("missing candidate was accepted")
	}
	if refuse, _ := qualityGate(base, errSomething, win, nil); !refuse {
		t.Error("failed baseline was accepted")
	}
	if refuse, _ := qualityGate(base, nil, win, errSomething); !refuse {
		t.Error("failed candidate was accepted")
	}
	// A refusal counted over questions that could not be asked says so:
	// the time running out mid-suite is not a measured worsening of the
	// answers that were taken.
	part := eval.Result{Ran: true, Total: 10, Passed: 6, Unasked: 2}
	if _, note := qualityGate(base, nil, part, nil); !strings.Contains(note, "2 questions could not be asked") {
		t.Errorf("the refusal should say what it could not ask: %q", note)
	}
	one := eval.Result{Ran: true, Total: 10, Passed: 6, Unasked: 1}
	if _, note := qualityGate(base, nil, one, nil); !strings.Contains(note, "1 question could not be asked") {
		t.Errorf("the refusal should say what it could not ask: %q", note)
	}
}

var errSomething = &fakeError{}

type fakeError struct{}

func (*fakeError) Error() string { return "it could not be asked" }

// Questions that could not be asked are named on the kept path too: the gate
// does not refuse a change whose answers did not get worse, but it says that
// the keeping rests on fewer answers than the suite has.
func TestQualityGateNotesUnaskedOnAccept(t *testing.T) {
	base := eval.Result{Ran: true, Total: 10, Passed: 8}
	win := eval.Result{Ran: true, Total: 11, Passed: 9, Unasked: 2}
	refuse, note := qualityGate(base, nil, win, nil)
	if refuse {
		t.Errorf("better answers are kept, even with questions unasked: %q", note)
	}
	if !strings.Contains(note, "2 questions could not be asked") {
		t.Errorf("the keeping should say what it could not ask: %q", note)
	}
	one := eval.Result{Ran: true, Total: 10, Passed: 9, Unasked: 1}
	if _, note := qualityGate(base, nil, one, nil); !strings.Contains(note, "1 question could not be asked") {
		t.Errorf("one question is named in the singular: %q", note)
	}
	// A whole suite asked needs no heads-up.
	if _, note := qualityGate(base, nil, eval.Result{Ran: true, Total: 10, Passed: 9}, nil); note != "" {
		t.Errorf("a suite that asked every question needs no note: %q", note)
	}
}

func TestQualityLineSaysWhatWasMeasured(t *testing.T) {
	res := eval.Result{Ran: true, Total: 14, Passed: 3}
	if got := qualityLine(res, nil, "the start"); !strings.Contains(got, "3 of 14") {
		t.Errorf("line = %q", got)
	}
	if got := qualityLine(eval.Result{}, errSomething, "the change"); !strings.Contains(got, "not measured") {
		t.Errorf("line = %q", got)
	}
	if got := qualityLine(eval.Result{}, nil, "the change"); !strings.Contains(got, "not measured") {
		t.Errorf("line = %q", got)
	}
	// A suite that could not ask every question says so on its line, so a
	// percentage counted over answers never taken is not read as whole.
	part := eval.Result{Ran: true, Total: 14, Passed: 3, Unasked: 2}
	if got := qualityLine(part, nil, "the start"); !strings.Contains(got, "3 of 14") ||
		!strings.Contains(got, "2 questions could not be asked") {
		t.Errorf("line = %q", got)
	}
	one := eval.Result{Ran: true, Total: 14, Passed: 3, Unasked: 1}
	if got := qualityLine(one, nil, "the start"); !strings.Contains(got, "1 question could not be asked") {
		t.Errorf("line = %q", got)
	}
}

// A tuning that keeps a change also keeps a report of what the private
// suite said about it. The stand-in engine answers the two settled simple
// questions and echoes the codes the retrieval questions hide, and not the
// rest, on both sides, so the change is kept and the report says 11 of 22
// both times.
func TestTuningReportsThePrivateSuite(t *testing.T) {
	e := newEngine(t, rx7900xtx)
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
		t.Fatal("nothing was tuned")
	}
	if !strings.Contains(rec.Quality, "Private suite for the starting settings") ||
		!strings.Contains(rec.Quality, "11 of 22 questions passed") {
		t.Fatalf("the record does not say what the suite measured: %q", rec.Quality)
	}
	if rec.After.Write < 80 || rec.Best.Draft != "dflash2" {
		t.Errorf("the suite should not have refused the faster change: %v %+v", rec.After, rec.Best)
	}
}

// The retrieval family hides a code in a passage at three depths, and in
// each depth at the start, in the middle and at the end; every code is its
// own, every question hides the code it asks for, and every run asks the
// same questions.
func TestRetrievalFamily(t *testing.T) {
	family := retrievalQuestions()
	if len(family) != 9 {
		t.Fatalf("the family has %d questions, want 9", len(family))
	}
	again := retrievalQuestions()
	depths, codes := map[string]bool{}, map[string]bool{}
	for i, q := range family {
		if q.Prompt != again[i].Prompt || q.ID != again[i].ID {
			t.Errorf("%q is not the same question twice: %q then %q", q.ID, q.Prompt, again[i].Prompt)
		}
		if len(q.Want) != 1 || !strings.Contains(q.Prompt, "The code is "+q.Want[0]+".") {
			t.Errorf("%q does not hide the code it asks for: %+v", q.ID, q)
			continue
		}
		codes[q.Want[0]] = true
		parts := strings.Split(strings.TrimPrefix(q.ID, "needle-"), "-")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			t.Errorf("%q does not name its depth and its place", q.ID)
			continue
		}
		depths[parts[0]] = true
	}
	if len(codes) != 9 {
		t.Errorf("the family shares its codes: %d distinct of 9", len(codes))
	}
	if len(depths) != 3 {
		t.Errorf("the family has %d depths, want 3", len(depths))
	}
}

// A question whose prompt and answer are longer than the window the model
// runs with is left out rather than asked to fail for the window's sake,
// and the record says how many were left out.
func TestSuiteFitLeavesOutWhatDoesNotFit(t *testing.T) {
	all := privateQuestions
	narrow := 2048
	want := 0
	for _, q := range all {
		if estimateTokens(q.Prompt)+q.Tokens > narrow {
			want++
		}
	}
	if want == 0 {
		t.Fatal("no question is deep enough to test the guard")
	}
	fit, dropped := suiteFit(llama.Recipe{Context: narrow})
	if dropped != want || len(fit) != len(all)-want {
		t.Errorf("kept %d and dropped %d of %d, want %d dropped", len(fit), dropped, len(all), want)
	}
	for _, q := range fit {
		if estimateTokens(q.Prompt)+q.Tokens > narrow {
			t.Errorf("%q does not fit but was kept", q.ID)
		}
	}
	// A wide window keeps every question, and so does an unset one: the
	// engine then chooses, and the suite asks.
	if whole, dropped := suiteFit(llama.Recipe{Context: 262144}); dropped != 0 || len(whole) != len(all) {
		t.Errorf("a wide window dropped %d questions", dropped)
	}
	if none, dropped := suiteFit(llama.Recipe{}); dropped != 0 || len(none) != len(all) {
		t.Errorf("an unset window dropped %d questions", dropped)
	}
}

// A suite that left questions out because they did not fit says so, apart
// from the questions it could not ask for time.
func TestQualityLineSaysWhatDidNotFit(t *testing.T) {
	res := eval.Result{Ran: true, Total: 19, Passed: 11, Dropped: 3}
	if got := qualityLine(res, nil, "the start"); !strings.Contains(got, "11 of 19") ||
		!strings.Contains(got, "3 questions did not fit the context") {
		t.Errorf("line = %q", got)
	}
	one := eval.Result{Ran: true, Total: 19, Passed: 11, Dropped: 1}
	if got := qualityLine(one, nil, "the start"); !strings.Contains(got, "1 question did not fit the context") {
		t.Errorf("line = %q", got)
	}
}

func TestQualityGatePreservesIndividualAnswers(t *testing.T) {
	base := eval.Result{Ran: true, Tasks: []eval.TaskResult{{ID: "a", Passed: true}, {ID: "b"}}}
	for _, rows := range [][]eval.TaskResult{
		{{ID: "a"}, {ID: "b", Passed: true}},
		{{ID: "a", Unasked: true}, {ID: "b", Passed: true}},
		{{ID: "other", Passed: true}},
	} {
		if refuse, _ := qualityGate(base, nil, eval.Result{Ran: true, Tasks: rows}, nil); !refuse {
			t.Errorf("accepted incomplete or regressed result: %+v", rows)
		}
	}
}

func TestQualityGateExplainsUnconfirmedSuccess(t *testing.T) {
	base := eval.Result{Ran: true, Total: 2, Passed: 1, Tasks: []eval.TaskResult{{ID: "a", Passed: true}, {ID: "b"}}}
	win := eval.Result{Ran: true, Total: 2, Passed: 1, Unasked: 1, Tasks: []eval.TaskResult{{ID: "a", Unasked: true}, {ID: "b", Passed: true}}}
	if refused, note := qualityGate(base, nil, win, nil); !refused || !strings.Contains(note, "1 question could not be asked") {
		t.Errorf("incomplete comparison: %v %q", refused, note)
	}
}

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
