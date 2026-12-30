// Package eval is Saya's own suite of questions for a model: the private
// check that a model, or a setting of it, still answers well. Every question
// has a check that can be settled without opinion — a word the answer must
// contain, a JSON object it must be, a number of words it must keep to — so
// the suite says what it measured and never what it merely prefers.
//
// The suite runs over whatever engine Saya runs, through one question-asking
// seam, and it is the companion to the speed measurement: a setting that is
// fast but wrong is refused, and a model that answers well is worth the time
// it takes.
package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Task is one question of the suite. A task passes when every check that is
// set holds: each word in Want appears on its own, the answer is a JSON
// object with each key of JSON, and the answer keeps to the word limits.
// Retries is how many more times a structured answer that missed may be
// asked, with a corrective note; it is bounded, and the report says how many
// retries were used.
type Task struct {
	ID       string   // a stable name, shown in the report
	Category string   // the kind of work the question stands for
	Prompt   string   // the question, asked exactly as it is written
	Tokens   int      // how long the answer may be
	Want     []string // words the answer must contain on their own
	JSON     []string // keys the answer's JSON object must have
	MinWords int      // the answer must have at least this many words
	MaxWords int      // and at most this many; zero leaves it free
	Retries  int      // corrective retries for a structured answer that missed
}

// Asker answers one question. Saya provides one over the engine it runs; the
// suite never cares which engine that is.
type Asker interface {
	Ask(ctx context.Context, prompt string, tokens int) (string, error)
}

// TaskResult is what one question said. Note explains a failure in plain
// words, and Excerpt keeps the start of the last answer, so a person can see
// for themselves what the model actually wrote.
type TaskResult struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Passed   bool   `json:"passed"`
	Tries    int    `json:"tries"`
	Retried  bool   `json:"retried,omitempty"`
	// Unasked says the engine never gave an answer to judge: the question, or
	// its corrective retry, could not be asked. Such a row fails, but it says
	// nothing about the model's answers, so comparisons can leave it out.
	Unasked bool   `json:"unasked,omitempty"`
	Note    string `json:"note,omitempty"`
	Excerpt string `json:"excerpt,omitempty"`
}

// Result is what the suite said about one model. Ran is false when the suite
// never got to ask; a question that could not be asked is a failure of its
// own, never a missing row.
type Result struct {
	Ran    bool         `json:"ran"`
	At     time.Time    `json:"at"`
	Model  string       `json:"model,omitempty"`
	Tasks  []TaskResult `json:"tasks"`
	Passed int          `json:"passed"`
	Total  int          `json:"total"`
	// Unasked is how many questions the engine never answered — the engine
	// stopped, the time ran out — whether on the first ask or on a corrective
	// retry. They fail on their own rows, marked Unasked; the count lets a
	// comparison say when it compared less than the whole suite.
	Unasked int `json:"unasked,omitempty"`
	// Dropped is how many questions were left out before the suite ran,
	// because they did not fit the window the model runs with. They were
	// never asked: they are not failures, and the report says they were
	// left out. See suiteFit in the saya package.
	Dropped int `json:"dropped,omitempty"`
	Retries int `json:"retries,omitempty"`
}

// Percent is the share of questions that passed, 0 when none was asked.
func (r *Result) Percent() float64 {
	if r == nil || r.Total == 0 {
		return 0
	}
	return 100 * float64(r.Passed) / float64(r.Total)
}

// Limits are the numbers the suite must reach for the model to be kept.
// Zero means "do not check this number": only a measured limit can refuse.
type Limits struct {
	MinPercent float64 // at least this percent of the questions must pass
}

// Verdict says whether the suite passes the limits, and why not when it does
// not. A suite that did not run says so honestly instead of passing.
func (r *Result) Verdict(l Limits) (bool, string) {
	if r == nil || !r.Ran {
		return false, "the suite did not run"
	}
	if r.Total == 0 {
		return false, "the suite has no questions"
	}
	if l.MinPercent > 0 && r.Percent() < l.MinPercent {
		return false, fmt.Sprintf("only %d of %d questions passed (%.1f%%), below the %.1f%% asked",
			r.Passed, r.Total, r.Percent(), l.MinPercent)
	}
	return true, ""
}

// Run asks every question and scores the answers. A question that cannot be
// asked — the engine stopped, the context ran out — fails on its own row and
// the suite carries on, so one broken question never hides the others.
func Run(ctx context.Context, a Asker, model string, tasks []Task) (Result, error) {
	if a == nil {
		return Result{}, fmt.Errorf("there is no one to ask")
	}
	res := Result{Ran: true, At: time.Now().UTC(), Model: model, Total: len(tasks)}
	for _, t := range tasks {
		tr := TaskResult{ID: t.ID, Category: t.Category}
		text, err := ask(ctx, a, t.Prompt, t.Tokens)
		tr.Tries = 1
		switch {
		case err != nil:
			tr.Note = "the question could not be asked: " + err.Error()
			tr.Unasked = true
			res.Unasked++
		default:
			note, ok := check(t, text)
			for !ok && len(t.JSON) > 0 && tr.Tries <= t.Retries {
				// A structured answer that missed is asked once more, with
				// the miss named. Bounded: one more try at most per retry.
				res.Retries++
				tr.Retried = true
				tr.Tries++
				corrected := t.Prompt + "\n\nYour last answer was not what was asked for: " + note +
					"\n\nReply again, with only the answer that was asked for."
				retry, rerr := ask(ctx, a, corrected, t.Tokens)
				if rerr != nil {
					// The correcting ask never reached an answer: it counts
					// among the questions that could not be asked, and the
					// last answer that was taken stays as the excerpt.
					note = "the question could not be asked again: " + rerr.Error()
					tr.Unasked = true
					res.Unasked++
					break
				}
				text = retry
				note, ok = check(t, text)
			}
			if !ok {
				tr.Note = note
			}
			tr.Excerpt = excerpt(text, 160)
		}
		tr.Passed = err == nil && tr.Note == ""
		res.Tasks = append(res.Tasks, tr)
		if tr.Passed {
			res.Passed++
		}
	}
	return res, nil
}

func ask(ctx context.Context, a Asker, prompt string, tokens int) (string, error) {
	if tokens <= 0 {
		tokens = 256
	}
	return a.Ask(ctx, prompt, tokens)
}

// check says whether the answer passes every check the task sets, and what
// was missed when it does not.
func check(t Task, text string) (string, bool) {
	for _, w := range t.Want {
		if !says(text, w) {
			return fmt.Sprintf("the answer never said %q on its own", w), false
		}
	}
	if len(t.JSON) > 0 {
		obj, ok := ParseObject(text)
		if !ok {
			return "the answer was not a JSON object", false
		}
		for _, k := range t.JSON {
			if _, has := obj[k]; !has {
				return fmt.Sprintf("the JSON object has no %q", k), false
			}
		}
	}
	if n := len(strings.Fields(text)); n == 0 {
		return "the answer was empty", false
	} else if t.MinWords > 0 && n < t.MinWords {
		return fmt.Sprintf("the answer had %d words, below the %d asked", n, t.MinWords), false
	} else if t.MaxWords > 0 && n > t.MaxWords {
		return fmt.Sprintf("the answer had %d words, above the %d asked", n, t.MaxWords), false
	}
	return "", true
}

// says tells whether the answer contains the wanted word on its own. A model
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

// ParseObject pulls the JSON object out of an answer: the answer itself when
// it is one, or the first object inside a code fence or around it. Models
// wrap their answers in fences more often than they should; the object is
// what was asked for, fences are not. Saya's relay uses it too, to check the
// answers it passes on when a request asked for a JSON shape.
func ParseObject(text string) (map[string]json.RawMessage, bool) {
	if s := strings.Index(text, "```"); s >= 0 {
		if e := strings.Index(text[s+3:], "```"); e >= 0 {
			if obj, ok := objectIn(text[s+3 : s+3+e]); ok {
				return obj, true
			}
			// The fence held no object: a model that fences prose around
			// the answer hides it there, so the whole answer is read for
			// one — the object is inside a fence or around it.
			return objectIn(text)
		}
	}
	return objectIn(text)
}

// objectIn pulls the first JSON object out of text: the whole text when it
// is one, or the start and end braces when prose surrounds it.
func objectIn(text string) (map[string]json.RawMessage, bool) {
	start := strings.IndexByte(text, '{')
	end := strings.LastIndexByte(text, '}')
	if start < 0 || end <= start {
		return nil, false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(text[start:end+1]), &obj) != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

// excerpt keeps the start of an answer, for the report to show.
func excerpt(text string, runes int) string {
	r := []rune(strings.TrimSpace(text))
	if len(r) > runes {
		r = r[:runes]
	}
	return string(r)
}
