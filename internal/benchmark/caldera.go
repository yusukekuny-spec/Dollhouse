package benchmark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Caldera is one bench run to make with the bench program that comes with
// Caldera and Basalt. Fill in what to run; the zero value runs the program's
// own defaults (prefill 16384, decode conv,struct,prose, one repetition).
type Caldera struct {
	Bin      string   // the basalt-bench program; FindCaldera can locate one
	Dir      string   // the folder to run in; empty leaves the program's own
	Fixtures string   // where the fixtures live; empty uses the program's default
	Model    string   // the .caldera model file to measure
	Engine   string   // the engine program, passed on as --engine
	Tests    []string // decode fixtures to run, any of conv, struct, prose, grammar
	Depths   []int    // prefill depths in tokens; empty runs the program's default
	Reps     int      // repetitions of the whole set; 0 leaves the default
	Seed     int      // fixed seed for the fixtures' sampling; 0 leaves it free
	Quality  string   // quality-suite reference file; empty skips the suite
	Smoke    bool     // quality suite: the fixed smoke slice instead of the whole
	KLD      int      // wikitext KLD gate on N chunks; 0 skips the gate
	KLDBase  string   // the KL-divergence base for the KLD gate
	Extra    []string // further arguments, passed to the bench program after --
	Run      Run      // tests replace this with one of their own
}

// Args is the command line for this run.
func (c Caldera) Args() []string {
	a := []string{"-o", "json"}
	if c.Model != "" {
		a = append(a, "--model", c.Model)
	}
	if len(c.Tests) > 0 {
		a = append(a, "-t", strings.Join(c.Tests, ","))
	}
	if len(c.Depths) > 0 {
		parts := make([]string, len(c.Depths))
		for i, d := range c.Depths {
			parts[i] = strconv.Itoa(d)
		}
		a = append(a, "-p", strings.Join(parts, ","))
	}
	if c.Reps > 0 {
		a = append(a, "-r", strconv.Itoa(c.Reps))
	}
	if c.Seed != 0 {
		a = append(a, "--seed", strconv.Itoa(c.Seed))
	}
	if c.Fixtures != "" {
		a = append(a, "--fixtures", c.Fixtures)
	}
	if c.Engine != "" {
		a = append(a, "--engine", c.Engine)
	}
	if c.Quality != "" {
		a = append(a, "--quality", c.Quality)
		if c.Smoke {
			a = append(a, "--smoke")
		}
	}
	if c.KLD > 0 {
		a = append(a, "--kld", strconv.Itoa(c.KLD))
		if c.KLDBase != "" {
			a = append(a, "--kld-base", c.KLDBase)
		}
	}
	if len(c.Extra) > 0 {
		a = append(a, "--")
		a = append(a, c.Extra...)
	}
	return a
}

// Run measures and returns the report. The program's own numbers stay whole
// in Detail, so nothing measured is ever thrown away.
func (c Caldera) RunBench(ctx context.Context) (Report, error) {
	if c.Bin == "" {
		return Report{}, errors.New("there is no bench program to run with")
	}
	if _, err := os.Stat(c.Bin); err != nil {
		return Report{}, fmt.Errorf("the bench program is not there: %w", err)
	}
	out, err := c.Run.or()(ctx, c.Bin, c.Args(), c.Dir)
	if err != nil {
		return Report{}, fmt.Errorf("the bench program failed: %w", err)
	}
	r, err := ParseCaldera(out)
	if err != nil {
		return Report{}, err
	}
	r.At = time.Now().UTC()
	return r, nil
}

// The shapes basalt-bench writes with -o json.
type calderaJSON struct {
	EngineVersion string   `json:"engine_version"`
	Repetitions   int      `json:"repetitions"`
	Model         string   `json:"model"`
	EngineArgs    string   `json:"engine_args"`
	Lossy         []string `json:"lossy"`
	Summary       []struct {
		Test       string  `json:"test"`
		TokSMean   float64 `json:"tok_s_mean"`
		TokSStddev float64 `json:"tok_s_stddev"`
		AcceptPct  float64 `json:"accept_pct_mean"`
		DraftLen   float64 `json:"draft_len_mean"`
	} `json:"summary"`
	Results []calderaResult `json:"results"`
	Quality *calderaQuality `json:"quality"`
	KLD     *calderaKLD     `json:"kld"`
}

type calderaResult struct {
	Repetition int    `json:"repetition"`
	Test       string `json:"test"`
	// prefill rows
	DepthTokens  int     `json:"depth_tokens"`
	PromptTokens int     `json:"prompt_tokens"`
	PromptMs     float64 `json:"prompt_ms"`
	FirstTokenS  float64 `json:"first_token_s"`
	WallTokS     float64 `json:"wall_tok_s"`
	EngineTokS   float64 `json:"engine_tok_s"`
	// decode rows
	TokS       float64 `json:"tok_s"`
	Tokens     int     `json:"tokens"`
	DecodeMs   float64 `json:"decode_ms"`
	Drafted    int     `json:"drafted"`
	Accepted   int     `json:"accepted"`
	Acceptance float64 `json:"acceptance_pct"`
}

type calderaQuality struct {
	Ran           bool    `json:"ran"`
	Error         string  `json:"error"`
	Smoke         bool    `json:"smoke"`
	Rows          int     `json:"rows"`
	Conversations int     `json:"conversations"`
	KLDMean       float64 `json:"kld_mean"`
	KLDMedian     float64 `json:"kld_median"`
	KLDP99        float64 `json:"kld_p99"`
	KLDMax        float64 `json:"kld_max"`
	Top1Pct       float64 `json:"top1_pct"`
	PPLQ          float64 `json:"ppl_q"`
	PPLBase       float64 `json:"ppl_base"`
	LNPPLRatio    float64 `json:"ln_ppl_ratio"`
}

// calderaKLD is the wikitext KLD gate's block, as the bench program writes
// it with --kld. The gate's own extra numbers stay in Detail.
type calderaKLD struct {
	Ran     bool    `json:"ran"`
	Error   string  `json:"error"`
	Chunks  int     `json:"chunks"`
	Rows    int     `json:"rows"`
	T       int     `json:"t"`
	PPL     float64 `json:"ppl"`
	PLLErr  float64 `json:"ppl_err"`
	BasePPL float64 `json:"base_ppl"`
	KLDMean float64 `json:"kld_mean"`
	// The gate prints the median, p99 and max under their own names.
	KLDMedian float64 `json:"kld_median"`
	KLDP99    float64 `json:"kld_p99"`
	KLDMax    float64 `json:"kld_max"`
	Top1Pct   float64 `json:"top1_pct"`
}

// ParseCaldera reads what basalt-bench wrote with -o json. A decode row's
// speed counts the tokens it wrote; a prefill row's speed is the whole wall
// time over the prompt it read, and its first-token time says how long the
// wait really was.
func ParseCaldera(text string) (Report, error) {
	var c calderaJSON
	if err := json.Unmarshal([]byte(text), &c); err != nil {
		return Report{}, fmt.Errorf("the bench program's answer could not be read: %w", err)
	}
	r := Report{
		Source: "caldera-bench",
		Model:  c.Model,
		Engine: c.EngineArgs,
		Detail: json.RawMessage(text),
	}
	for _, s := range c.Summary {
		r.Summary = append(r.Summary, Summary{
			Test:         s.Test,
			Kind:         Kind(s.Test),
			TokensPerSec: s.TokSMean,
			StdDev:       s.TokSStddev,
			Repetitions:  c.Repetitions,
			AcceptPct:    s.AcceptPct,
			DraftLen:     s.DraftLen,
		})
	}
	for _, res := range c.Results {
		row := Result{Repetition: res.Repetition, Test: res.Test}
		if strings.HasPrefix(res.Test, "pp") {
			row.Kind = Prefill
			row.Depth = res.DepthTokens
			row.Tokens = res.PromptTokens
			row.Millis = res.PromptMs
			row.FirstTokenSec = res.FirstTokenS
			row.TokensPerSec = res.WallTokS
		} else {
			row.Kind = Decode
			row.TokensPerSec = res.TokS
			row.Tokens = res.Tokens
			row.Millis = res.DecodeMs
			row.Drafted = res.Drafted
			row.Accepted = res.Accepted
			row.AcceptPct = res.Acceptance
		}
		r.Results = append(r.Results, row)
	}
	if q := c.Quality; q != nil {
		r.Quality = &Quality{
			Ran:           q.Ran,
			Error:         q.Error,
			Smoke:         q.Smoke,
			Rows:          q.Rows,
			Conversations: q.Conversations,
			KLDMean:       q.KLDMean,
			KLDMedian:     q.KLDMedian,
			KLDP99:        q.KLDP99,
			KLDMax:        q.KLDMax,
			Top1Pct:       q.Top1Pct,
			PPLQuery:      q.PPLQ,
			PPLBase:       q.PPLBase,
			LNPPLRatio:    q.LNPPLRatio,
		}
	}
	if k := c.KLD; k != nil {
		r.KLD = &KLDGate{
			Ran:        k.Ran,
			Error:      k.Error,
			Chunks:     k.Chunks,
			Rows:       k.Rows,
			T:          k.T,
			PPL:        k.PPL,
			PLLErr:     k.PLLErr,
			BasePPL:    k.BasePPL,
			KLDMean:    k.KLDMean,
			KLDMedian:  k.KLDMedian,
			KLDP99:     k.KLDP99,
			KLDMax:     k.KLDMax,
			Top1Pct:    k.Top1Pct,
			LNPPLRatio: LnRatio(k.PPL, k.BasePPL),
		}
	}
	return r, nil
}
