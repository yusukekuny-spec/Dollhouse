package benchmark

import (
	"strings"
	"testing"
)

func TestQualityVerdict(t *testing.T) {
	good := Quality{Ran: true, Rows: 40, Top1Pct: 98.2, KLDMean: 0.012, KLDP99: 0.05, LNPPLRatio: 0.005}
	limits := Limits{Top1Pct: 95, KLDMean: 0.05, KLDP99: 0.1, LNPPLRatio: 0.02}
	if ok, why := good.Verdict(limits); !ok || why != "" {
		t.Errorf("a good suite should pass: %v %q", ok, why)
	}
	if ok, why := good.Verdict(Limits{}); !ok || why != "" {
		t.Errorf("no limits means nothing to check: %v %q", ok, why)
	}
	notRan := Quality{}
	if ok, why := notRan.Verdict(limits); ok || !strings.Contains(why, "did not run") {
		t.Errorf("a suite that did not run must not pass: %v %q", ok, why)
	}
	broken := Quality{Ran: true, Rows: 40, Error: "the reference file is missing"}
	if ok, why := broken.Verdict(limits); ok || !strings.Contains(why, "did not finish") {
		t.Errorf("a suite that errored must not pass: %v %q", ok, why)
	}
	empty := Quality{Ran: true}
	if ok, why := empty.Verdict(limits); ok || !strings.Contains(why, "no rows") {
		t.Errorf("a suite with no rows must not pass: %v %q", ok, why)
	}
	lower := Quality{Ran: true, Rows: 40, Top1Pct: 90, KLDMean: 0.2, KLDP99: 0.3, LNPPLRatio: 0.1}
	ok, why := lower.Verdict(limits)
	if ok {
		t.Fatal("a suite below every limit should fail")
	}
	for _, want := range []string{"top-1", "mean KL", "p99 KL", "perplexity ratio"} {
		if !strings.Contains(why, want) {
			t.Errorf("the reason should mention %q: %q", want, why)
		}
	}
}

func TestKLDGateVerdict(t *testing.T) {
	good := KLDGate{Ran: true, Rows: 200, Top1Pct: 97.5, KLDMean: 0.021, KLDP99: 0.09, PPL: 4.15, BasePPL: 4.10}
	limits := Limits{Top1Pct: 95, KLDMean: 0.05, KLDP99: 0.1, LNPPLRatio: 0.02}
	if ok, why := good.Verdict(limits); !ok || why != "" {
		t.Errorf("a good gate should pass: %v %q", ok, why)
	}
	notRan := KLDGate{}
	if ok, why := notRan.Verdict(limits); ok || !strings.Contains(why, "did not run") {
		t.Errorf("a gate that did not run must not pass: %v %q", ok, why)
	}
	worse := KLDGate{Ran: true, Rows: 200, Top1Pct: 90, KLDMean: 0.2, KLDP99: 0.3, PPL: 6.0, BasePPL: 4.10, LNPPLRatio: LnRatio(6.0, 4.10)}
	ok, why := worse.Verdict(limits)
	if ok {
		t.Fatal("a gate below every limit should fail")
	}
	if !strings.Contains(why, "perplexity rose") {
		t.Errorf("the reason should say how the perplexity moved: %q", why)
	}
}

func TestLnRatio(t *testing.T) {
	if got := LnRatio(4.31, 4.10); got <= 0 {
		t.Errorf("a worse perplexity should give a positive ratio, got %v", got)
	}
	if got := LnRatio(4.10, 4.10); got != 0 {
		t.Errorf("the same perplexity should give zero, got %v", got)
	}
	if got := LnRatio(0, 4.10); got != 0 {
		t.Errorf("a missing number should give zero, got %v", got)
	}
	if got := LnRatio(4.10, 0); got != 0 {
		t.Errorf("a missing base should give zero, got %v", got)
	}
}
