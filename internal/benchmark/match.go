package benchmark

import (
	"context"
	"errors"
	"fmt"
)

// A match measures the same model on several builds, one after another, and
// says which build was fastest on this computer. It is how the engines Saya
// can run are compared with each other instead of guessed at: every build
// gets the same model and the same measurement, and a build that cannot be
// measured says why rather than quietly counting as slow.

// Runner measures one build on one model and returns its report. Tests
// replace it with a stand-in; the real one runs the bench programs.
type Runner func(ctx context.Context, build, model string) (Report, error)

// Race is one build's part of a match. Speed is the fastest write test of
// its report, in tokens per second; zero means nothing was measured, and
// Why says why.
type Race struct {
	Build  string  `json:"build"`
	Report *Report `json:"report,omitempty"`
	Speed  float64 `json:"speed"`
	Why    string  `json:"why,omitempty"`
}

// MatchResult is a whole match: every build's race, the fastest build, how
// much faster it was than the next one, and the test-by-test change from
// the next to the fastest.
type MatchResult struct {
	Model  string       `json:"model"`
	Races  []Race       `json:"races"`
	Best   string       `json:"best,omitempty"`
	Gap    float64      `json:"gap,omitempty"`
	Change []TestChange `json:"change,omitempty"`
}

// Match measures each build on the model, in the order given, and ranks
// what was measured. A build that fails is kept in the list with its reason;
// it never counts as slow, because slow and broken are different things.
// The match itself fails only when there is nothing to run or no way to run it.
func Match(ctx context.Context, model string, builds []string, run Runner) (MatchResult, error) {
	if model == "" {
		return MatchResult{}, errors.New("there is no model to measure")
	}
	if len(builds) == 0 {
		return MatchResult{}, errors.New("there are no builds to measure")
	}
	if run == nil {
		return MatchResult{}, errors.New("there is no way to measure with")
	}
	out := MatchResult{Model: model}
	for _, b := range builds {
		race := Race{Build: b}
		r, err := run(ctx, b, model)
		switch {
		case err != nil:
			race.Why = err.Error()
		case len(r.Summary) == 0:
			race.Why = "the bench program measured nothing"
		default:
			race.Report, race.Speed = &r, bestDecode(r)
		}
		out.Races = append(out.Races, race)
	}
	// Rank what was measured; ties keep the order they were run in.
	var measured []Race
	for _, x := range out.Races {
		if x.Speed > 0 {
			measured = append(measured, x)
		}
	}
	if len(measured) == 0 {
		return out, nil // nothing could be measured; the reasons say why
	}
	// The fastest and the next fastest, by position so that two races of the
	// same build are still two races. Ties keep the order they were run in.
	bi := 0
	for i, x := range measured {
		if x.Speed > measured[bi].Speed {
			bi = i
		}
	}
	best := measured[bi]
	out.Best = best.Build
	if len(measured) > 1 {
		ni := -1
		for i, x := range measured {
			if i != bi && (ni < 0 || x.Speed > measured[ni].Speed) {
				ni = i
			}
		}
		next := measured[ni]
		if next.Speed > 0 {
			out.Gap = best.Speed/next.Speed - 1
			out.Change = Compare(*next.Report, *best.Report).Change
		}
	}
	return out, nil
}

// Markdown is the match as a short report a person can read.
func (m MatchResult) Markdown() string {
	s := "# Match: " + m.Model + "\n\n"
	for _, x := range m.Races {
		switch {
		case x.Why != "":
			s += fmt.Sprintf("- %s: not measured (%s)\n", x.Build, x.Why)
		case x.Build == m.Best:
			s += fmt.Sprintf("- %s: %.1f tokens/s writing — the fastest here\n", x.Build, x.Speed)
		default:
			s += fmt.Sprintf("- %s: %.1f tokens/s writing\n", x.Build, x.Speed)
		}
	}
	if m.Best == "" {
		s += "\nNothing could be measured on this computer.\n"
	} else if m.Gap > 0 {
		s += fmt.Sprintf("\nThe fastest was %.0f%% faster than the next.\n", m.Gap*100)
	}
	return s
}
