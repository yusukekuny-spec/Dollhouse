package saya

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"dollhouse/engine/internal/llama"
)

// Successive halving is how tuning spends its measurement time. Instead of
// giving every candidate the same long measurement, it measures them all a
// little, throws away the slowest two thirds, measures what is left a little
// longer, and so on, until one is left. The winner is measured longest of all,
// so a setting that is only sometimes fast does not win by luck.
//
// The plan's budget was: screen 24 candidates for 10 s each, keep 8 for 30 s,
// confirm 3 for 120 s, then measure the one that survived for 600 s — about
// 24 minutes — and refine around it. Saya maps those budgets onto whole
// measurement rounds (a round reads one passage and writes one answer), so the
// exact seconds depend on how fast the computer is; the shape is the same.

// halveBudgets are the time each round of halving gives every candidate left.
// The last round also checks the answers, so a setting that is fast but wrong
// is dropped before it can win.
var halveBudgets = []time.Duration{10 * time.Second, 30 * time.Second, 120 * time.Second}

// halveMaxRounds is the most measurement rounds one candidate gets in a round,
// however long the budget is: a very fast computer should not measure one
// setting for ten minutes while slower ones wait.
const halveMaxRounds = 4

// halveMax is how many candidates halving screens at once. More than this and
// the screening round alone would take longer than the whole plan allows.
const halveMax = 24

// halveCandidate is one set of settings that halving considers.
type halveCandidate struct {
	Label string
	Uses  llama.Recipe
}

// halveMeasurement is one candidate measured in one round.
type halveMeasurement struct {
	cand  halveCandidate
	speed llama.Speed
}

// halveMeasure measures one candidate for one round's budget. When last is
// true the answers are checked too, so a fast but wrong setting is reported as
// errWrong rather than winning.
type halveMeasure func(ctx context.Context, c halveCandidate, budget time.Duration, last bool) (llama.Speed, error)

// halvePlan says how many of n candidates go on after each round, for the
// given budgets. A round keeps the best third, and never fewer than one. It
// stops early when only one is left, so the plan is the numbers of candidates
// measured in each round.
func halvePlan(n int, budgets []time.Duration) []int {
	var plan []int
	left := n
	for range budgets {
		if left <= 0 {
			break
		}
		plan = append(plan, left)
		keep := max(1, (left+2)/3) // the best third, rounded up
		if keep >= left {
			break // halving cannot narrow further; this was the last round that matters
		}
		left = keep
	}
	return plan
}

// successiveHalving measures the candidates round by round and returns every
// measurement taken, in order, and the winner. A candidate that does not work
// is dropped with a note and never goes on. When the round that narrows to one
// is reached, its candidates are measured with their answers checked, and the
// fastest one that still answers properly wins. If nothing works, the winner
// is the zero candidate and the speed is zero. Progress, when given, is
// announced at the start of each round with its round number and the number
// of candidates left in it, and done, when given, gets every measurement as
// soon as it is taken.
func successiveHalving(ctx context.Context, cands []halveCandidate, budgets []time.Duration, goal string, measure halveMeasure, progress func(round, left int), done func(Trial)) ([]Trial, halveCandidate, llama.Speed) {
	var trials []Trial
	left := cands
	for round := 0; round < len(budgets) && len(left) > 0; round++ {
		if progress != nil {
			progress(round, len(left))
		}
		budget := budgets[round]
		// This is the deciding round when it is the last, when only one
		// candidate is left, or when this round's best third would be one.
		keep := max(1, (len(left)+2)/3)
		last := round == len(budgets)-1 || len(left) == 1 || keep >= len(left)
		var measured []halveMeasurement
		for _, c := range left {
			if ctx.Err() != nil {
				return trials, halveCandidate{}, llama.Speed{}
			}
			speed, err := measure(ctx, c, budget, last)
			if ctx.Err() != nil { // stopped while measuring: keep nothing half-done
				return trials, halveCandidate{}, llama.Speed{}
			}
			x := Trial{Label: c.Label, Speed: speed, Uses: c.Uses}
			switch {
			case errors.Is(err, errWrong):
				x.Note = "Faster or slower, but its answers got worse, so it was not kept"
			case err != nil:
				x.Note = "Did not work here"
			}
			trials = append(trials, x)
			if done != nil {
				done(x)
			}
			if err == nil {
				measured = append(measured, halveMeasurement{cand: c, speed: speed})
			}
		}
		if len(measured) == 0 {
			return trials, halveCandidate{}, llama.Speed{} // nothing worked at all
		}
		slices.SortStableFunc(measured, func(a, b halveMeasurement) int {
			return cmp.Compare(seconds(goal, a.speed), seconds(goal, b.speed))
		})
		if last {
			return trials, measured[0].cand, measured[0].speed
		}
		next := make([]halveCandidate, 0, keep)
		for _, m := range measured[:keep] {
			next = append(next, m.cand)
		}
		left = next
	}
	return trials, halveCandidate{}, llama.Speed{}
}

// halveCandidates lists the settings to screen. Every single change gets a
// slot first, in the order the groups are given, so that no step is missed
// when the list is cut. Combinations of two or more groups fill the rest,
// thinned evenly so the cut is spread across them. The starting settings
// themselves are not included; they are measured separately as the baseline.
func halveCandidates(base llama.Recipe, groups [][]step, cap int) []halveCandidate {
	if cap <= 0 {
		cap = halveMax
	}
	// One change at a time.
	var singles []halveCandidate
	for _, g := range groups {
		for _, s := range g {
			uses := base
			s.set(&uses)
			if uses != base { // a step that changes nothing is not a candidate
				singles = append(singles, halveCandidate{Label: s.label, Uses: uses})
			}
		}
	}
	if len(singles) == 0 {
		return nil
	}
	if len(singles) >= cap {
		return thinCandidates(singles, cap)
	}
	// Changes of two or more groups together.
	combos := combinations(base, groups)
	if room := cap - len(singles); len(combos) > room {
		combos = thinCandidates(combos, room)
	}
	return append(singles, combos...)
}

// combinations lists every choice with a step from two or more groups, in a
// fixed order. Choices that change nothing, and single changes (listed
// separately), are not included.
func combinations(base llama.Recipe, groups [][]step) []halveCandidate {
	// Each group offers its steps and the chance to leave it alone.
	options := make([][]step, 0, len(groups))
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		opts := make([]step, 0, len(g)+1)
		opts = append(opts, step{"", func(r *llama.Recipe) {}}) // leave alone
		opts = append(opts, g...)
		options = append(options, opts)
	}
	if len(options) < 2 {
		return nil
	}
	var all []halveCandidate
	seen := make(map[llama.Recipe]bool) // two choices can land on the same settings
	index := make([]int, len(options))
	for {
		uses := base
		var label []string
		changed := 0
		for g, opts := range options {
			s := opts[index[g]]
			if s.label == "" {
				continue // this group is left alone
			}
			before := uses
			s.set(&uses)
			if uses != before { // the step did something here; a step that does
				label = append(label, s.label) // nothing is not a change
				changed++
			}
		}
		if changed >= 2 && !seen[uses] { // two groups or more changed together
			seen[uses] = true
			all = append(all, halveCandidate{Label: strings.Join(label, ", "), Uses: uses})
		}
		// Advance the choice like counting in mixed radix.
		i := len(options) - 1
		for i >= 0 {
			index[i]++
			if index[i] < len(options[i]) {
				break
			}
			index[i] = 0
			i--
		}
		if i < 0 {
			break // every combination has been listed
		}
	}
	return all
}

// thinCandidates cuts a list down to n, spread evenly over the whole list, so
// that no part of it is missed by the cut.
func thinCandidates(all []halveCandidate, n int) []halveCandidate {
	if n <= 0 {
		return nil
	}
	if len(all) <= n {
		return all
	}
	stepEvery := float64(len(all)) / float64(n)
	thinned := make([]halveCandidate, 0, n)
	for k := 0; len(thinned) < n; k++ {
		thinned = append(thinned, all[int(float64(k)*stepEvery)])
	}
	return thinned
}

// roundsFor says how many measurement rounds fit in a budget, given how long a
// round takes at the measured speed. At least one, at most halveMaxRounds.
func roundsFor(budget time.Duration, speed llama.Speed, size work) int {
	if budget <= 0 || size.read <= 0 || size.write <= 0 {
		return 1
	}
	perRound := float64(size.read)/max(speed.Read, 0.01) + float64(size.write)/max(speed.Write, 0.01)
	if perRound <= 0 {
		return 1
	}
	n := int(budget.Seconds() / perRound)
	return max(1, min(n, halveMaxRounds))
}

// halveProgress is the step name shown while halving runs.
func halveProgress(round, of int, left int) string {
	switch {
	case round == 0:
		return fmt.Sprintf("Measuring %d settings for a short while", left)
	case round == of-1:
		return fmt.Sprintf("Measuring the %d best settings properly", left)
	default:
		return fmt.Sprintf("Measuring the %d best settings for longer", left)
	}
}
