package saya

// Tests for the private suite's wiring: that the questions are settled and
// distinct, that the gate refuses only a measured worsening, and that a
// tuning keeps a report of what the suite said.

import (
	"strings"
	"testing"

	"dollhouse/engine/internal/eval"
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

func TestQualityGateRefusesOnlyAMeasuredWorse(t *testing.T) {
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
	// A suite that did not run refuses nothing, and says nothing it cannot
	// back: the record shows it was not measured.
	if refuse, _ := qualityGate(eval.Result{}, nil, win, nil); refuse {
		t.Error("an unmeasured start refuses nothing")
	}
	if refuse, _ := qualityGate(base, nil, eval.Result{}, nil); refuse {
		t.Error("an unmeasured change refuses nothing")
	}
	if refuse, _ := qualityGate(base, errSomething, win, nil); refuse {
		t.Error("a failed start refuses nothing")
	}
	if refuse, _ := qualityGate(base, nil, win, errSomething); refuse {
		t.Error("a failed change refuses nothing")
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
}

// A tuning that keeps a change also keeps a report of what the private
// suite said about it. The stand-in engine answers the three simple
// questions and not the rest, on both sides, so the change is kept and the
// report says 3 of 14 both times.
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
		!strings.Contains(rec.Quality, "3 of 14 questions passed") {
		t.Fatalf("the record does not say what the suite measured: %q", rec.Quality)
	}
	if rec.After.Write < 80 || rec.Best.Draft != "dflash2" {
		t.Errorf("the suite should not have refused the faster change: %v %+v", rec.After, rec.Best)
	}
}
