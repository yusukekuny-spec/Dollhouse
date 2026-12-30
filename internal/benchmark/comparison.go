package benchmark

import (
	"fmt"
	"strings"
)

// Comparison says how one report differs from another, test by test: what
// was kept from before, what is new, and how much faster or slower each test
// is now. It is what a saved profile is for — today's computer compared with
// last month's.
type Comparison struct {
	Before Report       `json:"before"`
	After  Report       `json:"after"`
	Change []TestChange `json:"change,omitempty"`
}

// TestChange is one test's speed before and after, and the percent it moved.
// A test that exists in only one report keeps zero on the other side, and its
// percent stays zero: a ratio cannot be said about a test that was never run.
type TestChange struct {
	Test    string  `json:"test"`
	Kind    string  `json:"kind"`
	Before  float64 `json:"before"`
	After   float64 `json:"after"`
	Percent float64 `json:"percent"`
}

// Compare puts two reports of the same kind side by side. The tests keep the
// order they first appear in: the older report's, then any the newer one adds.
func Compare(before, after Report) Comparison {
	c := Comparison{Before: before, After: after}
	seen := map[string]bool{}
	for _, s := range before.Summary {
		seen[s.Test] = true
		ch := TestChange{Test: s.Test, Kind: s.Kind, Before: s.TokensPerSec, After: speedOf(after, s.Test)}
		if s.TokensPerSec > 0 && ch.After > 0 {
			ch.Percent = percent(s.TokensPerSec, ch.After)
		}
		c.Change = append(c.Change, ch)
	}
	for _, s := range after.Summary {
		if seen[s.Test] {
			continue
		}
		c.Change = append(c.Change, TestChange{
			Test: s.Test, Kind: s.Kind, After: s.TokensPerSec,
		})
	}
	return c
}

func speedOf(r Report, test string) float64 {
	for _, s := range r.Summary {
		if s.Test == test {
			return s.TokensPerSec
		}
	}
	return 0
}

// percent is how much a number moved, or zero when it cannot be said.
func percent(before, after float64) float64 {
	if before > 0 {
		return (after - before) / before * 100
	}
	return 0
}

// Markdown writes the comparison as a table a person can read: each test,
// both speeds, and the move between them with its sign.
func (c Comparison) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s compared with %s\n\n", where(c.After), where(c.Before))
	if len(c.Change) == 0 {
		b.WriteString("Nothing was measured in either report.\n")
		return b.String()
	}
	b.WriteString("| Test | What | Before | After | Move |\n")
	b.WriteString("|------|------|--------|-------|------|\n")
	for _, ch := range c.Change {
		kind := ch.Kind
		if kind == "" {
			kind = "?"
		}
		move := "—"
		if ch.Before > 0 && ch.After > 0 {
			sign := "+"
			if ch.Percent < 0 {
				sign = ""
			}
			move = fmt.Sprintf("%s%s%%", sign, fixed(ch.Percent, 1))
		} else if ch.Before == 0 && ch.After > 0 {
			move = "new"
		} else if ch.After == 0 {
			move = "gone"
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
			ch.Test, kind, fixed(ch.Before, 1), fixed(ch.After, 1), move)
	}
	return b.String()
}

func where(r Report) string {
	if r.At.IsZero() {
		return "measurement"
	}
	return r.At.UTC().Format("2006-01-02 15:04")
}
