package saya

// Tests for what tuning tries with llama.cpp: which changes are offered for
// which model and computer, and which are never offered at all.

import (
	"strconv"
	"strings"
	"testing"

	"dollhouse/engine/internal/gguf"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

// flat lists every step of every group, and finds one by its words.
func flat(groups [][]step) []step {
	var all []step
	for _, g := range groups {
		all = append(all, g...)
	}
	return all
}

func findStep(all []step, label string) (step, bool) {
	for _, s := range all {
		if s.label == label {
			return s, true
		}
	}
	return step{}, false
}

// hasStep says whether a step with these exact words is offered.
func hasStep(all []step, label string) bool {
	_, ok := findStep(all, label)
	return ok
}

// countStep counts the steps whose words start with a prefix.
func countStep(all []step, prefix string) int {
	var n int
	for _, s := range all {
		if strings.HasPrefix(s.label, prefix) {
			n++
		}
	}
	return n
}

// The changes worth trying are offered when they can matter, and never
// offered when they cannot.
func TestGGUFSteps(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	plain := library.Model{ID: "g", Info: gguf.Info{Arch: "qwen4exp", ContextMax: 262144}}
	moe := plain
	moe.Info.Experts = 256

	// A card, a spill, a busy model: everything is on the table.
	all := flat(e.ggufSteps(plain, llama.Recipe{}, 1, 16, 8, true, ""))
	for _, c := range []struct {
		label string
		check func(llama.Recipe) bool
	}{
		{"Reading prompts in larger pieces", func(r llama.Recipe) bool { return r.Batch == 1024 }},
		{"Reading prompts in the largest pieces", func(r llama.Recipe) bool { return r.Batch == 2048 }},
		{"Compact conversation memory", func(r llama.Recipe) bool { return r.Cache == "q8_0" }},
		{"Smallest conversation memory", func(r llama.Recipe) bool { return r.Cache == "q4_0" }},
		{"Flash attention", func(r llama.Recipe) bool { return r.Flash }},
		{"Leaving less spare room on the card", func(r llama.Recipe) bool { return r.Margin == cardSpare }},
		{"Using 8 processor threads", func(r llama.Recipe) bool { return r.Threads == 8 }},
		{"Using 12 processor threads", func(r llama.Recipe) bool { return r.Threads == 12 }},
	} {
		s, ok := findStep(all, c.label)
		if !ok {
			t.Errorf("%q was not offered", c.label)
			continue
		}
		var r llama.Recipe
		s.set(&r)
		if !c.check(r) {
			t.Errorf("%q changed the recipe to %+v", c.label, r)
		}
	}
	// The threads already tried are not tried twice: 8 is both half the cores
	// and the thread count, so it appears once.
	if n := countStep(all, "Using ") - 1; n != 2 { // minus the build step "Using Vulkan"
		t.Errorf("thread steps number %d, want 2: %v", n, all)
	}
	// A dense model has no experts to keep on the card.
	if hasStep(all, "Keeping busy experts on the card") {
		t.Error("a dense model was offered the expert cache")
	}
	// A busy model that spills does.
	moeAll := flat(e.ggufSteps(moe, llama.Recipe{}, 1, 16, 8, true, ""))
	if !hasStep(moeAll, "Keeping busy experts on the card") {
		t.Error("a spilling expert model was not offered the expert cache")
	}

	// Quality keeps the conversation memory whole: no memory-saving steps,
	// but the reading steps still stand. The mode is the tuning's, passed
	// in: a settings change mid-tuning does not change what is offered.
	q := flat(e.ggufSteps(plain, llama.Recipe{}, 1, 16, 8, true, "quality"))
	for _, label := range []string{"Compact conversation memory", "Smallest conversation memory", "Flash attention"} {
		if hasStep(q, label) {
			t.Errorf("quality mode was offered %q", label)
		}
	}
	if !hasStep(q, "Reading prompts in larger pieces") {
		t.Error("quality mode lost the reading steps")
	}

	// Without a card there is nothing about a card to change.
	noCard := flat(e.ggufSteps(plain, llama.Recipe{}, 0, 16, 8, true, ""))
	for _, label := range []string{"Reading prompts in larger pieces", "Compact conversation memory", "Flash attention", "Leaving less spare room on the card"} {
		if hasStep(noCard, label) {
			t.Errorf("a cardless model was offered %q", label)
		}
	}
	// A spilling model with no card still tries the processor threads.
	if !hasStep(noCard, "Using 8 processor threads") {
		t.Error("a spilling cardless model was not offered thread changes")
	}

	// Nothing spills: nothing about memory or threads is tried.
	calm := flat(e.ggufSteps(plain, llama.Recipe{}, 1, 16, 8, false, ""))
	for _, label := range []string{"Leaving less spare room on the card", "Using 8 processor threads"} {
		if hasStep(calm, label) {
			t.Errorf("a model that does not spill was offered %q", label)
		}
	}
	if !hasStep(calm, "Reading prompts in larger pieces") {
		t.Error("a model on a card lost the reading steps")
	}

	// When half the cores equals the thread count, it is tried once.
	same := flat(e.ggufSteps(plain, llama.Recipe{}, 1, 8, 8, true, ""))
	if hasStep(same, "Using 8 processor threads") {
		t.Error("the thread count equal to the cores was tried twice")
	}
	if !hasStep(same, "Using 4 processor threads") || !hasStep(same, "Using 6 processor threads") {
		t.Error("the other thread counts were lost")
	}
}

// A model with a way to guess ahead offers it at its own depths, and a model
// without one offers nothing.
func TestGGUFStepsDraft(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	mtp := library.Model{ID: "m", Info: gguf.Info{Arch: "qwen4exp", ContextMax: 262144, MTP: true}}
	helper := library.Model{ID: "h", Draft: "/models/dflash.gguf", Info: gguf.Info{Arch: "qwen4exp", ContextMax: 262144}}
	both := mtp
	both.Draft = "/models/dflash.gguf" // the model's own head wins when both exist

	all := flat(e.ggufSteps(mtp, llama.Recipe{}, 1, 16, 8, false, ""))
	for n := 1; n <= 3; n++ {
		label := "Guessing " + strconv.Itoa(n) + " ahead"
		s, ok := findStep(all, label)
		if !ok {
			t.Errorf("%q was not offered for a model with its own head", label)
			continue
		}
		var r llama.Recipe
		s.set(&r)
		if r.Draft != "mtp" || r.DraftN != n {
			t.Errorf("%q changed the recipe to %+v", label, r)
		}
	}
	if hasStep(all, "Helper model guessing 3 ahead") {
		t.Error("a model with its own head was offered the helper file instead")
	}
	// With both a head of its own and a helper file, its own head is tried.
	bothAll := flat(e.ggufSteps(both, llama.Recipe{}, 1, 16, 8, false, ""))
	if !hasStep(bothAll, "Guessing 1 ahead") || hasStep(bothAll, "Helper model guessing 3 ahead") {
		t.Error("the model's own head did not win when both ways exist")
	}

	h := flat(e.ggufSteps(helper, llama.Recipe{}, 1, 16, 8, false, ""))
	for _, n := range []int{3, 5, 8} {
		label := "Helper model guessing " + strconv.Itoa(n) + " ahead"
		s, ok := findStep(h, label)
		if !ok {
			t.Errorf("%q was not offered for a model with a helper file", label)
			continue
		}
		var r llama.Recipe
		s.set(&r)
		if r.Draft != "dflash2" || r.DraftN != n {
			t.Errorf("%q changed the recipe to %+v", label, r)
		}
	}

	none := flat(e.ggufSteps(library.Model{ID: "g", Info: gguf.Info{Arch: "qwen4exp", ContextMax: 262144}}, llama.Recipe{}, 1, 16, 8, false, ""))
	if countStep(none, "Guessing ") != 0 || countStep(none, "Helper model guessing ") != 0 {
		t.Error("a model that cannot guess ahead was offered guessing steps")
	}
}
