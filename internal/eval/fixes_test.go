package eval

import (
	"context"
	"errors"
	"testing"
)

type answersOnce struct{ n int }

func (a *answersOnce) Ask(ctx context.Context, prompt string, tokens int) (string, error) {
	if a.n++; a.n == 1 {
		return "not json", nil
	}
	return "", errors.New("the engine stopped")
}

// A row the engine never answered is marked, so a comparison can leave it out.
func TestRowsTheEngineNeverAnsweredAreMarked(t *testing.T) {
	res, _ := Run(context.Background(), &answersOnce{}, "m", []Task{
		{ID: "retry", Prompt: "x", JSON: []string{"a"}, Retries: 1},
	})
	if r := res.Tasks[0]; !r.Unasked || r.Passed {
		t.Errorf("a retry that could not be asked is not marked: %+v", r)
	}
	res, _ = Run(context.Background(), constAsker{"43"}, "m", []Task{{ID: "a", Prompt: "x", Want: []string{"43"}}})
	if res.Tasks[0].Unasked {
		t.Error("an answered row is marked as never answered")
	}
}

type constAsker struct{ s string }

func (c constAsker) Ask(context.Context, string, int) (string, error) { return c.s, nil }
