package saya

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"dollhouse/engine/internal/eval"
	"dollhouse/engine/internal/library"
	"dollhouse/engine/internal/llama"
)

// The private suite is Saya's own check on what a model answers: the same
// questions every time, settled without opinion, so that a fast setting can
// be kept only while the answers stay as good as they were. It is the
// companion to the speed measurement in tune.go: halving and the checks pick
// the fast settings, the suite refuses a change that made the answers worse.
//
// The questions cover the work a model is asked for here — code, reasoning,
// instruction following, structured answers, long documents, two languages,
// planning and a little writing. Each one has a check that can be settled
// for sure; nothing is scored on taste. A question that cannot be answered
// fails on its own row and the suite carries on, so the report always says
// what was measured.

// suiteBudget is how long one run of the suite may take, however slow the
// model is. A question that does not finish inside its own limit fails on
// its own row; the budget only stops the suite from eating a whole tuning.
const suiteBudget = 20 * time.Minute

// privateQuestions is the suite: the settled questions below, then the
// retrieval family that hides a code in passages of three depths. Two of the
// settled ones answer with words a model that follows simple instructions
// certainly says, and they double as the questions the stand-in engine in the
// tests is built to answer; the family's questions are answered by a model
// that says the code it was given. The rest are settled the same way any
// question here is.
var privateQuestions = append(basicQuestions, retrievalQuestions()...)

var basicQuestions = []eval.Task{
	{ID: "arithmetic", Category: "reasoning", Prompt: "What is 17 + 26? Reply with only the number.", Tokens: 32, Want: []string{"43"}},
	{ID: "third-word", Category: "instruction", Prompt: "Here is a list: river, stone, lantern, cloud. Reply with only the third word.", Tokens: 32, Want: []string{"lantern"}},
	{ID: "rate", Category: "reasoning", Prompt: "A machine writes 12 pages in 3 hours. At the same rate, how many pages does it write in 5 hours? Reply with only the number.", Tokens: 32, Want: []string{"20"}},
	{ID: "past-tense", Category: "english", Prompt: "What is the past tense of the verb \"go\"? Reply with only that word.", Tokens: 32, Want: []string{"went"}},
	{ID: "spanish", Category: "spanish", Prompt: "Responde en español: ¿qué animal hace \"mu\"? Responde con solo el nombre del animal.", Tokens: 32, Want: []string{"vaca"}},
	{ID: "plan", Category: "planning", Prompt: "List exactly three steps, numbered 1, 2 and 3, for planning a birthday party. Reply with only the list.", Tokens: 128, Want: []string{"1", "2", "3"}},
	{ID: "json-shape", Category: "structured", Prompt: `Reply with only a JSON object with the keys "answer" and "code". "answer" is the capital of France and "code" is 7.`, Tokens: 128, JSON: []string{"answer", "code"}, Retries: 1},
	{ID: "tool-call", Category: "structured", Prompt: `A tool exists named get_weather that takes a city. Reply with only the JSON of one call to it for Madrid: an object with the keys "tool" and "arguments".`, Tokens: 128, JSON: []string{"tool", "arguments"}, Retries: 1},
	{ID: "go", Category: "go", Prompt: "Write a Go function named Reverse that takes a string and returns it backwards. Reply with only the code.", Tokens: 256, Want: []string{"func", "reverse"}},
	{ID: "python", Category: "python", Prompt: "Write a Python function named is_palindrome that says whether a string reads the same backwards. Reply with only the code.", Tokens: 256, Want: []string{"def", "return"}},
	{ID: "gdscript", Category: "gdscript", Prompt: "Write a GDScript function named shout that prints HELLO. Reply with only the code.", Tokens: 256, Want: []string{"func", "print"}},
	{ID: "blender", Category: "blender", Prompt: "Write a bpy script that adds a cube to the scene. Reply with only the code.", Tokens: 256, Want: []string{"bpy", "cube"}},
	{ID: "creative", Category: "creative", Prompt: "Write one sentence about the sea.", Tokens: 128, MinWords: 5, MaxWords: 80},
}

// retrievalQuestions is the family that hides a code in a passage: three
// depths of passage, and in each depth the code at the start, in the middle
// and at the end. It stands for the work asked with long documents — finding
// one fact in a great deal of text, wherever it sits. The depths and the
// codes are fixed, so every run asks the same questions; the questions that
// do not fit the window the model runs with are left out — see suiteFit.
func retrievalQuestions() []eval.Task {
	depths := []struct {
		depth int
		codes [3]string
	}{
		{250, [3]string{"418205", "730964", "152873"}},
		{800, [3]string{"604127", "928350", "371649"}},
		{2000, [3]string{"850416", "219783", "764058"}},
	}
	places := []string{"start", "middle", "end"}
	var out []eval.Task
	for g, group := range depths {
		for pos, code := range group.codes {
			at := []int{0, group.depth / 2, group.depth}[pos]
			out = append(out, eval.Task{
				ID:       fmt.Sprintf("needle-%d-%s", group.depth, places[pos]),
				Category: "long-context",
				Prompt:   needlePrompt(int64(g*3+pos), group.depth, at, code),
				Tokens:   32,
				Want:     []string{code},
			})
		}
	}
	return out
}

// needlePrompt is one question of the family: a passage of the given depth
// with the code as its sentence at the given word, and the question after
// the passage. The same seed gives the same passage, so the suite asks the
// same questions every run.
func needlePrompt(seed int64, depth, at int, code string) string {
	sentences := strings.Split(strings.TrimSuffix(strings.TrimSpace(passage(seed, depth)), "."), ". ")
	i := at * len(sentences) / depth
	out := make([]string, 0, len(sentences)+1)
	out = append(out, sentences[:i]...)
	out = append(out, fmt.Sprintf("The code is %s", code))
	out = append(out, sentences[i:]...)
	return "Read this passage, then answer from it.\n\n" + strings.Join(out, ". ") + ".\n\nWhat is the code? Reply with only the number."
}

// suiteAsker asks the questions of a running engine process, one at a time.
// The suite keeps the room for its whole run, so that nothing else loads
// beside its engine process and its measurement is clean; requests that come
// meanwhile wait until it is done. What the questions write is counted for
// the energy view, as any other answer's is; see noteWrote.
type suiteAsker struct {
	p     *llama.Process
	wrote func(int64)
}

func (a suiteAsker) Ask(ctx context.Context, prompt string, tokens int) (string, error) {
	q, cancel := context.WithTimeout(ctx, answerLimit)
	defer cancel()
	r, err := a.p.Ask(q, prompt, tokens, false)
	if err == nil && a.wrote != nil {
		a.wrote(r.Wrote)
	}
	return r.Text, err
}

// suiteRun asks the private questions of one model file with one set of
// settings, and says what the answers were. The model is started for the
// questions alone and stopped after; nothing of the run is kept but the
// report. An error means the suite did not run at all, which the record
// must say instead of passing.
func (e *Engine) suiteRun(ctx context.Context, m library.Model, rec llama.Recipe) (eval.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, suiteBudget)
	defer cancel()
	p, err := e.run(ctx, m, rec, filepath.Join(e.Home.Logs(), m.ID+".suite.log"))
	if err != nil {
		return eval.Result{}, err
	}
	defer p.Stop()
	questions, dropped := suiteFit(rec)
	res, err := eval.Run(ctx, suiteAsker{p: p, wrote: e.noteWrote}, m.Name, questions)
	res.Dropped = dropped
	return res, err
}

// suiteFit is the questions that fit the window the model runs with: a
// question whose prompt and answer are longer than the context would fail
// for the window's sake rather than the model's, so it is left out and the
// record says how many were left out. An unset window leaves every question
// in: the engine then chooses, and the suite asks.
func suiteFit(rec llama.Recipe) (fit []eval.Task, dropped int) {
	for _, q := range privateQuestions {
		if rec.Context > 0 && estimateTokens(q.Prompt)+q.Tokens > rec.Context {
			dropped++
			continue
		}
		fit = append(fit, q)
	}
	return fit, dropped
}

// estimateTokens counts the tokens of a prompt generously: plain text runs
// near one and a half tokens a word, and the count errs toward too many, so
// a question that might not fit the window is the one left out.
func estimateTokens(prompt string) int {
	words := len(strings.Fields(prompt))
	return words + words/2 + 16
}

// comparedPercents is the share of questions each run passed, counted only
// over the questions both runs answered. A question one side never answered
// (the engine stopped, the time ran out) says nothing about that side's
// answers; counted as a failure, a start that ran out of time would lower the
// bar a worse change has to clear. Results without rows, as some callers
// build, fall back to the whole suite's percent.
func comparedPercents(base, win eval.Result) (float64, float64) {
	if len(base.Tasks) == 0 || len(win.Tasks) == 0 {
		return base.Percent(), win.Percent()
	}
	answered := map[string]bool{} // passed, by ID, on the start's answered rows
	for _, t := range base.Tasks {
		if !t.Unasked {
			answered[t.ID] = t.Passed
		}
	}
	both, basePassed, winPassed := 0, 0, 0
	for _, t := range win.Tasks {
		passed, ok := answered[t.ID]
		if !ok || t.Unasked {
			continue
		}
		both++
		if passed {
			basePassed++
		}
		if t.Passed {
			winPassed++
		}
	}
	if both == 0 {
		return 0, 0 // nothing in common to compare: the gate handles this separately
	}
	return 100 * float64(basePassed) / float64(both), 100 * float64(winPassed) / float64(both)
}

// unaskedClause names how many questions the suite could not ask, in the one
// wording the record line and the gate's note share, so the two cannot drift.
func unaskedClause(n int) string {
	q := "questions"
	if n == 1 {
		q = "question"
	}
	return fmt.Sprintf("%d %s could not be asked", n, q)
}

// qualityLine is what the record says about one run of the suite. The about
// names what the questions were asked of: the starting settings or the change.
// Questions that could not be asked, and questions left out because they did
// not fit the window, are named too, so a percentage counted over answers
// never taken is not read as a whole suite.
func qualityLine(res eval.Result, err error, about string) string {
	switch {
	case err != nil:
		return fmt.Sprintf("Private suite not measured for %s: %v", about, err)
	case !res.Ran:
		return fmt.Sprintf("Private suite not measured for %s", about)
	default:
		line := fmt.Sprintf("Private suite for %s: %d of %d questions passed", about, res.Passed, res.Total)
		if res.Unasked > 0 {
			line += "; " + unaskedClause(res.Unasked)
		}
		if res.Dropped > 0 {
			line += "; " + fitClause(res.Dropped)
		}
		return line
	}
}

// fitClause names how many questions were left out because they did not fit
// the window the model runs with. They were never asked, so they are not
// among the failures, and the line says so apart from the questions that
// could not be asked for time.
func fitClause(n int) string {
	q := "questions"
	if n == 1 {
		q = "question"
	}
	return fmt.Sprintf("%d %s did not fit the context", n, q)
}

// qualityGate compares common answers and preserves individual successes.
// A failed run or no overlap cannot justify a change. A previously passed
// question that timed out remains unconfirmed. Other missed questions are
// reported even if the change is accepted.
func qualityGate(base eval.Result, baseErr error, win eval.Result, winErr error) (refuse bool, note string) {
	miss := base.Unasked + win.Unasked
	defer func() {
		if refuse && miss > 0 {
			note += "; " + unaskedClause(miss) + " inside the time allowed"
		}
	}()
	if baseErr != nil || winErr != nil || !base.Ran || !win.Ran {
		return true, "The private suite could not be compared, so nothing was changed"
	}
	basePct, winPct := comparedPercents(base, win)
	if winPct < basePct {
		note = fmt.Sprintf("The private suite said the answers got worse — %d%% with the change against %d%% with the start — so nothing was changed", int(winPct), int(basePct))
		return true, note
	}
	if len(base.Tasks) > 0 || len(win.Tasks) > 0 {
		answers := make(map[string]bool)
		for _, row := range win.Tasks {
			if !row.Unasked {
				answers[row.ID] = row.Passed
			}
		}
		common := false
		for _, row := range base.Tasks {
			if row.Unasked {
				continue
			}
			passed, ok := answers[row.ID]
			common = common || ok
			if row.Passed && !ok {
				return true, "A previously correct answer was not measured again, so the original settings were kept"
			}
			if row.Passed && !passed {
				return true, "The change did not confirm every previously correct answer, so nothing was changed"
			}
		}
		if !common {
			return true, "The private suite had no answers in common, so nothing was changed"
		}
	}
	if miss > 0 {
		note = "the change was kept although " + unaskedClause(miss) + " inside the time allowed"
	}
	return false, note
}
