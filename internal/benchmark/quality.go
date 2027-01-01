package benchmark

import (
	"fmt"
	"math"
	"strings"
)

// Quality is what the answer-quality suite said about the engine's answers,
// measured against a stored BF16 reference. The whole measurement stays in
// Detail; these are the numbers a person reads first.
type Quality struct {
	Ran           bool    `json:"ran"`
	Error         string  `json:"error,omitempty"`
	Smoke         bool    `json:"smoke,omitempty"`
	Rows          int     `json:"rows,omitempty"`
	Conversations int     `json:"conversations,omitempty"`
	KLDMean       float64 `json:"kld_mean,omitempty"`
	KLDMedian     float64 `json:"kld_median,omitempty"`
	KLDP99        float64 `json:"kld_p99,omitempty"`
	KLDMax        float64 `json:"kld_max,omitempty"`
	Top1Pct       float64 `json:"top1_pct,omitempty"`
	PPLQuery      float64 `json:"ppl_query,omitempty"`
	PPLBase       float64 `json:"ppl_base,omitempty"`
	LNPPLRatio    float64 `json:"ln_ppl_ratio,omitempty"`
}

// KLDGate is what the wikitext KLD gate said: the divergence and perplexity
// of the engine's answers against a llama.cpp KL-divergence base file.
type KLDGate struct {
	Ran       bool    `json:"ran"`
	Error     string  `json:"error,omitempty"`
	Chunks    int     `json:"chunks,omitempty"`
	Rows      int     `json:"rows,omitempty"`
	T         int     `json:"t,omitempty"`
	PPL       float64 `json:"ppl,omitempty"`
	PLLErr    float64 `json:"ppl_err,omitempty"`
	BasePPL   float64 `json:"base_ppl,omitempty"`
	KLDMean   float64 `json:"kld_mean,omitempty"`
	KLDMedian float64 `json:"kld_median,omitempty"`
	KLDP99    float64 `json:"kld_p99,omitempty"`
	KLDMax    float64 `json:"kld_max,omitempty"`
	Top1Pct   float64 `json:"top1_pct,omitempty"`
	// LNPPLRatio is ln(PPL / base PPL): 0 when the answers are as good as
	// the base, positive when worse. The gate does not print it; the two
	// perplexities give it.
	LNPPLRatio float64 `json:"ln_ppl_ratio,omitempty"`
}

// Limits are the numbers a measurement must not fall below or exceed for the
// answers to be kept. Zero means "do not check this number": only a measured
// limit can refuse a configuration.
type Limits struct {
	Top1Pct    float64 // same top-1 answer as the reference: at least this percent
	KLDMean    float64 // mean KL divergence: at most this
	KLDP99     float64 // 99th-percentile KL divergence: at most this
	LNPPLRatio float64 // ln(PPL over the reference's PPL): at most this
}

// Verdict says whether the quality suite passes the limits, and why not when
// it does not. A suite that did not run says so honestly instead of passing.
func (q *Quality) Verdict(l Limits) (bool, string) {
	if q == nil || !q.Ran {
		return false, "the quality suite did not run"
	}
	if q.Error != "" {
		return false, "the quality suite did not finish: " + q.Error
	}
	if q.Rows == 0 {
		return false, "the quality suite scored no rows"
	}
	var bad []string
	if l.Top1Pct > 0 && q.Top1Pct < l.Top1Pct { // rows were scored, so 0 is a measured 0%
		bad = append(bad, fmt.Sprintf("the same top-1 answer fell to %s%%, below %s%%", fixed(q.Top1Pct, 2), fixed(l.Top1Pct, 2)))
	}
	if l.KLDMean > 0 && q.KLDMean > l.KLDMean {
		bad = append(bad, fmt.Sprintf("the mean KL divergence rose to %s, above %s", fixed(q.KLDMean, 5), fixed(l.KLDMean, 5)))
	}
	if l.KLDP99 > 0 && q.KLDP99 > l.KLDP99 {
		bad = append(bad, fmt.Sprintf("the p99 KL divergence rose to %s, above %s", fixed(q.KLDP99, 4), fixed(l.KLDP99, 4)))
	}
	if l.LNPPLRatio > 0 && q.LNPPLRatio > l.LNPPLRatio {
		bad = append(bad, fmt.Sprintf("the perplexity ratio rose to %s, above %s", fixed(q.LNPPLRatio, 4), fixed(l.LNPPLRatio, 4)))
	}
	if len(bad) > 0 {
		return false, strings.Join(bad, "; ")
	}
	return true, ""
}

// Verdict says whether the KLD gate passes the limits, and why not when it
// does not. The gate compares against the base file's perplexity, so the
// perplexity ratio is checked as ln(PPL / base PPL).
func (k *KLDGate) Verdict(l Limits) (bool, string) {
	if k == nil || !k.Ran {
		return false, "the KLD gate did not run"
	}
	if k.Error != "" {
		return false, "the KLD gate did not finish: " + k.Error
	}
	if k.Rows == 0 {
		return false, "the KLD gate scored no rows"
	}
	var bad []string
	if l.Top1Pct > 0 && k.Top1Pct < l.Top1Pct { // rows were scored, so 0 is a measured 0%
		bad = append(bad, fmt.Sprintf("the same top-1 answer fell to %s%%, below %s%%", fixed(k.Top1Pct, 2), fixed(l.Top1Pct, 2)))
	}
	if l.KLDMean > 0 && k.KLDMean > l.KLDMean {
		bad = append(bad, fmt.Sprintf("the mean KL divergence rose to %s, above %s", fixed(k.KLDMean, 5), fixed(l.KLDMean, 5)))
	}
	if l.KLDP99 > 0 && k.KLDP99 > l.KLDP99 {
		bad = append(bad, fmt.Sprintf("the p99 KL divergence rose to %s, above %s", fixed(k.KLDP99, 4), fixed(l.KLDP99, 4)))
	}
	if l.LNPPLRatio > 0 && k.LNPPLRatio > l.LNPPLRatio {
		bad = append(bad, fmt.Sprintf("the perplexity rose to %s against the base %s (ln ratio %s), above %s",
			fixed(k.PPL, 3), fixed(k.BasePPL, 3), fixed(k.LNPPLRatio, 4), fixed(l.LNPPLRatio, 4)))
	}
	if len(bad) > 0 {
		return false, strings.Join(bad, "; ")
	}
	return true, ""
}

// LnRatio is ln(a over b), or 0 when either number is missing: a ratio can
// only be said about two measured perplexities.
func LnRatio(a, b float64) float64 {
	if a > 0 && b > 0 {
		return math.Log(a / b)
	}
	return 0
}
