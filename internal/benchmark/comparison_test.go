package benchmark

import (
	"strings"
	"testing"
	"time"
)

func TestCompare(t *testing.T) {
	before := Report{At: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Summary: []Summary{
		{Test: "conv", Kind: Decode, TokensPerSec: 100},
		{Test: "struct", Kind: Decode, TokensPerSec: 200},
	}}
	after := Report{At: time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC), Summary: []Summary{
		{Test: "conv", Kind: Decode, TokensPerSec: 150},
		{Test: "grammar", Kind: Decode, TokensPerSec: 50},
	}}
	c := Compare(before, after)
	if len(c.Change) != 3 {
		t.Fatalf("expected three changes, got %+v", c.Change)
	}
	conv := c.Change[0]
	if conv.Test != "conv" || conv.Before != 100 || conv.After != 150 || conv.Percent != 50 {
		t.Errorf("the conv change was read wrong: %+v", conv)
	}
	structChange := c.Change[1]
	if structChange.Test != "struct" || structChange.After != 0 || structChange.Percent != 0 {
		t.Errorf("a gone test should stay at zero percent: %+v", structChange)
	}
	grammar := c.Change[2]
	if grammar.Test != "grammar" || grammar.Before != 0 || grammar.After != 50 || grammar.Percent != 0 {
		t.Errorf("a new test should stay at zero percent: %+v", grammar)
	}
	md := c.Markdown()
	for _, want := range []string{"2026-12-29", "| conv | decode | 100 | 150 | +50%", "| struct | decode | 200 | 0 | gone |", "| grammar | decode | 0 | 50 | new |"} {
		if !strings.Contains(md, want) {
			t.Errorf("the comparison is missing %q:\n%s", want, md)
		}
	}
}

func TestCompareNothing(t *testing.T) {
	c := Compare(Report{}, Report{})
	if len(c.Change) != 0 {
		t.Fatalf("nothing was measured, but changes were invented: %+v", c.Change)
	}
	if md := c.Markdown(); !strings.Contains(md, "Nothing was measured") {
		t.Errorf("the comparison should say so:\n%s", md)
	}
}
