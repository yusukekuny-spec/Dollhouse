package saya

import (
	"strings"
	"testing"

	"dollhouse/engine/internal/library"
)

// The three answers a model can get, weighed against the memory free now.
func TestFitPlan(t *testing.T) {
	cases := []struct {
		name      string
		need      int
		expert    int
		experts   bool
		card, ram int
		want      string
	}{
		{"all on the cards", 20000, 0, false, 24000, 30000, library.Good},
		{"exactly what the cards have free", 24000, 0, false, 24000, 30000, library.Good},
		{"experts beyond the cards stay in system memory", 20000, 15000, true, 8000, 30000, library.Good},
		// Only the 12000 MiB beyond the cards go to system memory, so that is
		// what must fit there; the old case gave 40000 MiB of experts to a
		// 20000 MiB model, which cannot happen. See TestFitPlanWeighsOnlyTheOverflow.
		{"experts beyond the cards do not fit system memory", 20000, 15000, true, 8000, 10000, library.None},
		{"more than the experts spills over", 20000, 5000, true, 8000, 30000, library.Slow},
		{"partly in system memory", 20000, 0, false, 8000, 30000, library.Slow},
		{"nowhere to put it", 20000, 0, false, 100, 100, library.None},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fit, why := fitPlan(c.need, c.expert, c.experts, c.card, c.ram)
			if fit != c.want {
				t.Errorf("fit = %q, wanted %q; the answer said: %s", fit, c.want, why)
			}
			if !strings.Contains(why, "MiB") {
				t.Errorf("the answer does not say what the memory looks like: %q", why)
			}
		})
	}
}

// The plan says, for every module, which model it would use and how that fits
// the memory free right now.
func TestPlanPerModule(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	give(t, e, qwenPack)
	if _, err := e.SaveModule(Module{ID: "aria", Name: "Aria", Priority: 2, Model: packID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SaveModule(Module{ID: "mira", Name: "Mira", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	byID := map[string]planView{}
	for _, v := range e.Plan() {
		byID[v.ID] = v
	}
	aria := byID["aria"]
	if aria.Name != "Aria" || aria.Priority != 2 {
		t.Errorf("Aria's row is %+v", aria)
	}
	if aria.Model != packID || aria.Fit != library.Good || aria.Loaded {
		t.Errorf("Aria's plan is %+v", aria)
	}
	if aria.SizeMiB <= 0 {
		t.Errorf("Aria's model size is not said: %+v", aria)
	}
	mira := byID["mira"]
	if mira.Model != "" || mira.Fit != "" || !strings.Contains(mira.Why, "no model") {
		t.Errorf("Mira's row is %+v", mira)
	}
}

// A module that asked recently is planned on the model it asked for, and a
// model that is not here any more is said so.
func TestPlanUsesWhatWasAskedLast(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	useKnobs(t, knobs{ReplyMS: 5})
	give(t, e, qwenPack)
	if _, err := e.SaveModule(Module{ID: "aria", Name: "Aria", Priority: 2}); err != nil {
		t.Fatal(err)
	}
	warmAsk(t, e)
	ariaRow := func() planView {
		for _, v := range e.Plan() {
			if v.ID == "aria" {
				return v
			}
		}
		return planView{}
	}
	aria := ariaRow()
	if aria.Model != packID {
		t.Fatalf("the plan did not use what Aria asked for last: %+v", aria)
	}
	// The model goes away: the plan says so, rather than planning on nothing.
	e.mu.Lock()
	e.models = nil
	e.mu.Unlock()
	if v := ariaRow(); !strings.Contains(v.Why, "not here any more") {
		t.Fatalf("a missing model was not said so: %+v", v)
	}
}
