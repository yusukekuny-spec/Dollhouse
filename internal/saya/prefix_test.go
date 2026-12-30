package saya

// Tests for counting how often a conversation's stable beginning is already
// known: what counts as the beginning, how hits and misses are kept apart,
// and what happens when the model that remembered them goes.

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// The stable beginning is every message before the last question.
func TestStablePrefix(t *testing.T) {
	fields := func(messages string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"messages": json.RawMessage(messages)}
	}
	if p := stablePrefix(fields(`[{"role":"user","content":"hi"}]`)); p != nil {
		t.Errorf("a first question has no beginning before it: %s", p)
	}
	if p := stablePrefix(fields(`[{"role":"assistant","content":"hello"}]`)); p != nil {
		t.Errorf("a conversation without a question has no beginning: %s", p)
	}
	if p := stablePrefix(map[string]json.RawMessage{}); p != nil {
		t.Errorf("no messages means no beginning: %s", p)
	}
	if p := stablePrefix(fields(`broken`)); p != nil {
		t.Errorf("broken messages mean no beginning: %s", p)
	}
	p := stablePrefix(fields(`[
		{"role":"system","content":"You are helpful."},
		{"role":"user","content":"What is 2+2?"},
		{"role":"assistant","content":"4."},
		{"role":"user","content":"And 3+3?"}]`))
	if p == nil {
		t.Fatal("a conversation with history has no beginning")
	}
	var msgs []map[string]string
	if err := json.Unmarshal(p, &msgs); err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 3 || msgs[0]["role"] != "system" || msgs[2]["role"] != "assistant" {
		t.Errorf("the beginning is not the messages before the last question: %s", p)
	}
	// The question itself is never part of the beginning.
	if strings.Contains(string(p), "3+3") {
		t.Errorf("the beginning includes the question: %s", p)
	}
	// Multimodal content counts by its words.
	p = stablePrefix(fields(`[{"role":"user","content":[{"type":"text","text":"look at this"}]},{"role":"user","content":"what is it?"}]`))
	if p == nil || !strings.Contains(string(p), "look at this") {
		t.Errorf("a picture question's beginning was lost: %s", p)
	}
}

// Two histories that differ only in a field a stripped struct would have
// dropped are not the same beginning: the tool call counts, so the second is
// a new beginning the engine reads all over again, never a hit on the first.
func TestStablePrefixKeepsEveryField(t *testing.T) {
	fields := func(messages string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"messages": json.RawMessage(messages)}
	}
	withTool := `[{"role":"user","content":"turn on the light"},{"role":"assistant","content":null,"tool_calls":[{"id":"1","function":{"name":"light"}}]},{"role":"user","content":"do it"}]`
	withoutTool := `[{"role":"user","content":"turn on the light"},{"role":"assistant","content":null},{"role":"user","content":"do it"}]`
	a := stablePrefix(fields(withTool))
	b := stablePrefix(fields(withoutTool))
	if a == nil || b == nil {
		t.Fatalf("both histories have a beginning before the last question: %s %s", a, b)
	}
	if string(a) == string(b) {
		t.Errorf("a history with a tool call counts as the one without: %s", a)
	}
	if !strings.Contains(string(a), "tool_calls") {
		t.Errorf("the tool call was dropped from the beginning: %s", a)
	}
	// The same history sent again is byte-identical, so it is still a hit.
	if c := stablePrefix(fields(withTool)); string(a) != string(c) {
		t.Errorf("the same history was not kept the same:\n%s\n%s", a, c)
	}
}

// Hits and misses are told apart per module and model, and the counts are
// kept on the module's link; nothing is counted for a beginning that is not
// there.
func TestNotePrefixCounts(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.mu.Lock()
	e.linkLocked("aria")
	e.linkLocked("mira")
	e.mu.Unlock()
	stable := []byte(`[{"role":"user","content":"hi"}]`)
	e.notePrefix("aria", "m1", stable)
	e.notePrefix("aria", "m1", stable) // the same beginning again
	e.notePrefix("aria", "m1", []byte(`[{"role":"user","content":"other"}]`))
	e.notePrefix("mira", "m1", stable) // another module's beginning
	e.notePrefix("aria", "m2", stable) // another model's beginning
	e.notePrefix("", "m1", stable)     // no module to count for
	e.notePrefix("aria", "m1", nil)    // no beginning to count
	e.mu.Lock()
	a, mir := e.links["aria"], e.links["mira"]
	e.mu.Unlock()
	// The counting lives on the module's link: every beginning aria sent
	// counts for aria, whatever model it went to. The first sight of each
	// different beginning is a miss the engine read all over again, so m2's
	// first beginning counts too.
	if a.PrefixHits != 1 || a.PrefixMisses != 3 {
		t.Errorf("aria's counting is %d hits and %d misses, want 1 and 3", a.PrefixHits, a.PrefixMisses)
	}
	if a.PrefixBytes != int64(len(stable))*3+int64(len(`[{"role":"user","content":"other"}]`)) {
		t.Errorf("aria's bytes are %d", a.PrefixBytes)
	}
	if mir.PrefixHits != 0 || mir.PrefixMisses != 1 {
		t.Errorf("another module counted as a hit: %+v", mir)
	}
}

// Beyond what is tracked, the oldest beginning is forgotten, as the engines
// forget theirs.
func TestPrefixEviction(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.mu.Lock()
	e.linkLocked("aria")
	e.mu.Unlock()
	// One more than is tracked: the oldest goes when the newest arrives.
	for i := 0; i <= maxPrefixes; i++ {
		e.notePrefix("aria", "m1", []byte(`{"n":`+strconv.Itoa(i)+`}`))
	}
	e.mu.Lock()
	hits, misses := e.links["aria"].PrefixHits, e.links["aria"].PrefixMisses
	e.mu.Unlock()
	if hits != 0 || misses != maxPrefixes+1 {
		t.Fatalf("%d different beginnings counted as %d hits and %d misses", maxPrefixes+1, hits, misses)
	}
	// The oldest is gone; the newest still is.
	e.notePrefix("aria", "m1", []byte(`{"n":0}`))
	e.notePrefix("aria", "m1", []byte(`{"n":`+strconv.Itoa(maxPrefixes)+`}`))
	e.mu.Lock()
	hits, misses = e.links["aria"].PrefixHits, e.links["aria"].PrefixMisses
	e.mu.Unlock()
	if hits != 1 || misses != maxPrefixes+2 {
		t.Errorf("eviction forgot the wrong beginnings: %d hits and %d misses", hits, misses)
	}
}

// When a model goes, what its engine remembered goes with it, and only for
// that model.
func TestForgetDropsPrefixes(t *testing.T) {
	e := newEngine(t, rx7900xtx)
	e.mu.Lock()
	e.linkLocked("aria")
	e.mu.Unlock()
	stable := []byte(`[{"role":"user","content":"hi"}]`)
	e.notePrefix("aria", "m1", stable)
	e.notePrefix("aria", "m2", stable)
	e.mu.Lock()
	e.dropPrefixesLocked("m1")
	_, hasM1 := e.prefixes["aria\x00m1"]
	_, hasM2 := e.prefixes["aria\x00m2"]
	e.mu.Unlock()
	if hasM1 || !hasM2 {
		t.Errorf("dropping one model's prefixes touched another: m1 kept %v, m2 kept %v", hasM1, hasM2)
	}
	// m1's beginning is new again; m2's is still known.
	e.notePrefix("aria", "m1", stable)
	e.notePrefix("aria", "m2", stable)
	e.mu.Lock()
	hits, misses := e.links["aria"].PrefixHits, e.links["aria"].PrefixMisses
	e.mu.Unlock()
	// Two misses for the two first sightings, one miss for m1 again, and one
	// hit for m2's still-known beginning.
	if hits != 1 || misses != 3 {
		t.Errorf("after the drop: %d hits and %d misses, want 1 and 3", hits, misses)
	}
}
