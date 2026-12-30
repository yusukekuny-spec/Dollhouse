package eval

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fixedAsker answers every question with the same text, or with an error.
type fixedAsker struct {
	text   string
	err    error
	asks   int
	prompt string // the last prompt asked
}

func (f *fixedAsker) Ask(_ context.Context, prompt string, _ int) (string, error) {
	f.asks++
	f.prompt = prompt
	if f.err != nil {
		return "", f.err
	}
	return f.text, nil
}

func TestChecksWordOnItsOwn(t *testing.T) {
	task := Task{ID: "arithmetic", Want: []string{"43"}}
	if _, ok := check(task, "The answer is 43."); !ok {
		t.Error("43 inside a sentence should pass")
	}
	if _, ok := check(task, "143"); ok {
		t.Error("143 should not pass for 43")
	}
	if _, ok := check(task, "forty-three"); ok {
		t.Error("a different word should not pass")
	}
	if _, ok := check(Task{Want: []string{"lantern", "cloud"}}, "the lantern and the cloud"); !ok {
		t.Error("both wanted words present should pass")
	}
	if _, ok := check(Task{Want: []string{"lantern", "cloud"}}, "the lantern is here"); ok {
		t.Error("a missing wanted word should fail")
	}
}

func TestChecksJSONAndLimits(t *testing.T) {
	task := Task{JSON: []string{"answer", "code"}}
	if _, ok := check(task, `{"answer":"x","code":7}`); !ok {
		t.Error("a JSON object with the keys should pass")
	}
	if _, ok := check(task, "```json\n{\"answer\":\"x\",\"code\":7}\n```"); !ok {
		t.Error("a fenced JSON object should pass")
	}
	if _, ok := check(task, `{"answer":"x"}`); ok {
		t.Error("a missing key should fail")
	}
	if _, ok := check(task, "not json at all"); ok {
		t.Error("non-JSON should fail")
	}
	if _, ok := check(Task{MinWords: 3}, "one two"); ok {
		t.Error("too few words should fail")
	}
	if _, ok := check(Task{MaxWords: 3}, "one two three four"); ok {
		t.Error("too many words should fail")
	}
	if _, ok := check(Task{MinWords: 2, MaxWords: 4}, "one two"); !ok {
		t.Error("a word count in range should pass")
	}
	if _, ok := check(Task{}, "   "); ok {
		t.Error("an empty answer should fail")
	}
}

func TestRunScoresAndCounts(t *testing.T) {
	a := &fixedAsker{text: "43"}
	res, err := Run(context.Background(), a, "m", []Task{
		{ID: "good", Want: []string{"43"}},
		{ID: "bad", Want: []string{"99"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ran || res.Total != 2 || res.Passed != 1 {
		t.Fatalf("ran=%v total=%d passed=%d", res.Ran, res.Total, res.Passed)
	}
	if got := res.Percent(); got != 50 {
		t.Errorf("percent = %v, want 50", got)
	}
	if res.Tasks[1].Note == "" {
		t.Error("a failed question should say why")
	}
	if res.Tasks[0].Excerpt != "43" {
		t.Errorf("excerpt = %q", res.Tasks[0].Excerpt)
	}
}

func TestRunRetriesStructuredBounded(t *testing.T) {
	// A structured answer that misses is asked again, with the miss named,
	// and at most Task.Retries more times.
	a := &fixedAsker{text: "not json"}
	res, err := Run(context.Background(), a, "m", []Task{
		{ID: "shape", JSON: []string{"answer"}, Retries: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.asks != 3 { // the first ask plus two bounded retries
		t.Errorf("asks = %d, want 3", a.asks)
	}
	if res.Retries != 2 || !res.Tasks[0].Retried {
		t.Errorf("retries = %d, retried = %v", res.Retries, res.Tasks[0].Retried)
	}
	if !strings.Contains(a.prompt, "not what was asked for") {
		t.Errorf("the retry should name the miss: %q", a.prompt)
	}
	if res.Tasks[0].Passed {
		t.Error("a task that never answered the shape should fail")
	}
}

func TestRunStopsRetryingWhenFixed(t *testing.T) {
	a := &fixingAsker{first: "not json", rest: `{"answer":"43"}`}
	res, err := Run(context.Background(), a, "m", []Task{
		{ID: "shape", JSON: []string{"answer"}, Retries: 2},
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.asks != 2 {
		t.Errorf("asks = %d, want 2: a fixed answer should end the retries", a.asks)
	}
	if !res.Tasks[0].Passed || res.Passed != 1 {
		t.Errorf("passed = %v", res.Tasks[0].Passed)
	}
}

type fixingAsker struct {
	first, rest string
	asks        int
}

func (f *fixingAsker) Ask(context.Context, string, int) (string, error) {
	f.asks++
	if f.first != "" {
		s := f.first
		f.first = ""
		return s, nil
	}
	return f.rest, nil
}

func TestRunReportsAskFailureHonestly(t *testing.T) {
	a := &fixedAsker{err: errors.New("the engine stopped")}
	res, err := Run(context.Background(), a, "m", []Task{{ID: "one", Want: []string{"x"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ran != true || res.Passed != 0 || res.Tasks[0].Passed {
		t.Fatalf("ran=%v passed=%d", res.Ran, res.Passed)
	}
	if !strings.Contains(res.Tasks[0].Note, "could not be asked") {
		t.Errorf("note = %q", res.Tasks[0].Note)
	}
	if res.Tasks[0].Excerpt != "" {
		t.Error("a question never answered has no excerpt")
	}
	if res.Unasked != 1 {
		t.Errorf("unasked = %d, want 1: a question that could not be asked is counted", res.Unasked)
	}
}

func TestRunNeedsAnAsker(t *testing.T) {
	if _, err := Run(context.Background(), nil, "m", nil); err == nil {
		t.Error("a nil asker should be refused")
	}
}

// retryFailer gives a wrong first answer, then fails the correcting ask.
type retryFailer struct{ asks int }

func (f *retryFailer) Ask(context.Context, string, int) (string, error) {
	f.asks++
	if f.asks == 1 {
		return "not json", nil // the first answer misses the shape
	}
	return "", errors.New("the engine stopped") // the correcting ask never answers
}

// A corrective ask that could not be asked is counted among the questions
// that could not be asked, and the last answer that was taken stays as the
// excerpt: the report says what was measured and what was not.
func TestRunCountsAFailedCorrectingAsk(t *testing.T) {
	a := &retryFailer{}
	res, err := Run(context.Background(), a, "m", []Task{
		{ID: "shape", JSON: []string{"answer"}, Retries: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if a.asks != 2 {
		t.Errorf("asks = %d, want 2: the retry should have been asked", a.asks)
	}
	if res.Unasked != 1 {
		t.Errorf("unasked = %d, want 1: a corrective ask that failed counts", res.Unasked)
	}
	if res.Tasks[0].Passed {
		t.Error("a question whose correcting ask failed should not pass")
	}
	if !strings.Contains(res.Tasks[0].Note, "could not be asked again") {
		t.Errorf("note = %q", res.Tasks[0].Note)
	}
	if res.Tasks[0].Excerpt != "not json" {
		t.Errorf("excerpt = %q, want the last answer that was taken", res.Tasks[0].Excerpt)
	}
}

func TestVerdict(t *testing.T) {
	ok := Result{Ran: true, Total: 10, Passed: 9}
	if pass, why := ok.Verdict(Limits{MinPercent: 80}); !pass || why != "" {
		t.Errorf("90%% of 10 should pass an 80%% limit: %v %q", pass, why)
	}
	if pass, why := ok.Verdict(Limits{MinPercent: 95}); pass || !strings.Contains(why, "below") {
		t.Errorf("90%% should fail a 95%% limit: %v %q", pass, why)
	}
	never, emptySuite := Result{}, Result{Ran: true}
	if pass, why := never.Verdict(Limits{}); pass || !strings.Contains(why, "did not run") {
		t.Errorf("a suite that did not run should say so: %v %q", pass, why)
	}
	if pass, why := emptySuite.Verdict(Limits{}); pass || !strings.Contains(why, "no questions") {
		t.Errorf("an empty suite should say so: %v %q", pass, why)
	}
	if pass, _ := ok.Verdict(Limits{}); !pass {
		t.Error("no limit set means only that it ran matters")
	}
}

func TestPercentOfNothing(t *testing.T) {
	var r *Result
	if r.Percent() != 0 {
		t.Error("a nil result is zero percent")
	}
	empty := Result{}
	if empty.Percent() != 0 {
		t.Error("an empty result is zero percent")
	}
}

func TestParseObjectAroundAFence(t *testing.T) {
	// A fence around prose hides the object; the object is what was asked
	// for, fences are not.
	obj, ok := ParseObject("See ```sh\nls\n``` for the listing. {\"answer\": \"Paris\", \"code\": 7}")
	if !ok || string(obj["answer"]) != `"Paris"` {
		t.Errorf("the object around the fence should be found: ok=%v obj=%v", ok, obj)
	}
	// An object inside a fence is found there first, even when another
	// object follows the fence.
	obj, ok = ParseObject("```json\n{\"answer\": \"Lyon\"}\n```\nand {\"answer\": \"Paris\"} too")
	if !ok || string(obj["answer"]) != `"Lyon"` {
		t.Errorf("the object inside the fence should win: ok=%v obj=%v", ok, obj)
	}
	// An answer with no object in it makes none.
	if _, ok := ParseObject("no object here ```sh\nls\n```"); ok {
		t.Error("an answer with no object should not make one")
	}
	// A fence that never closes leaves the whole answer to read.
	if obj, ok := ParseObject("```json\n{\"answer\": \"Oslo\"}"); !ok || string(obj["answer"]) != `"Oslo"` {
		t.Errorf("an unclosed fence should not hide the object: ok=%v obj=%v", ok, obj)
	}
}

func TestExcerptCutsOnRunes(t *testing.T) {
	long := strings.Repeat("字", 200)
	got := excerpt(long, 10)
	if len([]rune(got)) != 10 {
		t.Errorf("excerpt has %d runes, want 10", len([]rune(got)))
	}
	if excerpt("short", 10) != "short" {
		t.Error("a short answer stays whole")
	}
}
