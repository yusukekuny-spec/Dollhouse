package saya

import (
	"context"
	"fmt"
	"path/filepath"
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

// privateQuestions is the suite. Three of them answer with words a model
// that follows simple instructions certainly says, and they double as the
// questions the stand-in engine in the tests is built to answer; the rest
// are settled the same way any question here is.
var privateQuestions = []eval.Task{
	{ID: "arithmetic", Category: "reasoning", Prompt: "What is 17 + 26? Reply with only the number.", Tokens: 32, Want: []string{"43"}},
	{ID: "third-word", Category: "instruction", Prompt: "Here is a list: river, stone, lantern, cloud. Reply with only the third word.", Tokens: 32, Want: []string{"lantern"}},
	{ID: "harbour-code", Category: "long-context", Prompt: "Remember this: the harbour code is 7491.\n\n" + passage(99, 250) + "\n\nWhat is the harbour code? Reply with only the number.", Tokens: 32, Want: []string{"7491"}},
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

// suiteAsker asks the questions of a running engine process, one at a time.
// Between questions it calls pause, the same seam the trials call, so that
// tuning a model at the user's asking lets waiting requests through while
// the questions are asked. What the questions write is counted for the
// energy view, as any other answer's is; see noteWrote.
type suiteAsker struct {
	p     *llama.Process
	pause func() error
	wrote func(int64)
}

func (a suiteAsker) Ask(ctx context.Context, prompt string, tokens int) (string, error) {
	if a.pause != nil {
		if err := a.pause(); err != nil {
			return "", err
		}
	}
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
func (e *Engine) suiteRun(ctx context.Context, m library.Model, rec llama.Recipe, pause func() error) (eval.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, suiteBudget)
	defer cancel()
	p, err := e.run(ctx, m, rec, filepath.Join(e.Home.Logs(), m.ID+".suite.log"))
	if err != nil {
		return eval.Result{}, err
	}
	defer p.Stop()
	return eval.Run(ctx, suiteAsker{p: p, pause: pause, wrote: e.noteWrote}, m.Name, privateQuestions)
}

// qualityLine is what the record says about one run of the suite. The about
// names what the questions were asked of: the starting settings or the change.
func qualityLine(res eval.Result, err error, about string) string {
	switch {
	case err != nil:
		return fmt.Sprintf("Private suite not measured for %s: %v", about, err)
	case !res.Ran:
		return fmt.Sprintf("Private suite not measured for %s", about)
	default:
		return fmt.Sprintf("Private suite for %s: %d of %d questions passed", about, res.Passed, res.Total)
	}
}

// qualityGate says whether a change that is faster must still be refused:
// the suite asked the change the same questions it asked the start, and the
// answers got worse. A suite that did not run on either side refuses
// nothing — it says it could not measure, which the record shows. When
// questions could not be asked on either side, because the time ran out
// mid-suite, the refusal says so too: a percentage counted over questions
// never asked is not the whole story.
func qualityGate(base eval.Result, baseErr error, win eval.Result, winErr error) (refuse bool, note string) {
	if baseErr != nil || winErr != nil || !base.Ran || !win.Ran {
		return false, ""
	}
	if win.Percent() < base.Percent() {
		note = fmt.Sprintf("The private suite said the answers got worse — %d%% with the change against %d%% with the start — so nothing was changed", int(win.Percent()), int(base.Percent()))
		if miss := base.Unasked + win.Unasked; miss > 0 {
			q := "questions"
			if miss == 1 {
				q = "question"
			}
			note += fmt.Sprintf("; %d %s could not be asked inside the time allowed", miss, q)
		}
		return true, note
	}
	return false, ""
}
