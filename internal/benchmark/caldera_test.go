package benchmark

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// What basalt-bench really writes with -o json, trimmed to one decode test
// and one prefill test with the quality suite off.
const calderaJSONText = `{
  "engine_version": "0.9.0",
  "commit": "abc123",
  "repetitions": 2,
  "driver": "unknown",
  "gpus": [ { "name": "AMD Radeon RX 7900 XTX", "arch": "gfx1100" } ],
  "model": "Qwen4-35B-A3B-NVFP4.caldera",
  "engine_info": {},
  "engine_args": "--model Qwen4-35B-A3B-NVFP4.caldera --threads 16",
  "lossy": [],
  "summary": [
    { "test": "conv", "tok_s_mean": 158.2, "tok_s_stddev": 3.1, "accept_pct_mean": 61.5, "draft_len_mean": 3.0 },
    { "test": "struct", "tok_s_mean": 336.0, "tok_s_stddev": 5.2 }
  ],
  "results": [
    { "repetition": 1, "test": "tg conv", "tok_s": 155.0, "tokens": 256, "decode_ms": 1651.6,
      "drafted": 300, "accepted": 184, "acceptance_pct": 61.3, "sm_mhz_after": 2300 },
    { "repetition": 2, "test": "tg conv", "tok_s": 161.4, "tokens": 256, "decode_ms": 1586.1,
      "drafted": 300, "accepted": 190, "acceptance_pct": 63.3, "sm_mhz_after": 2300 },
    { "repetition": 1, "test": "pp16384", "depth_tokens": 16384, "prompt_tokens": 16384,
      "prompt_ms": 4210.5, "wall_s": 4.3, "first_token_s": 4.3, "wall_tok_s": 3891.2, "engine_tok_s": 3905.0,
      "sm_mhz_after": 2300 }
  ]
}`

func TestCalderaArgs(t *testing.T) {
	c := Caldera{
		Bin: "/bin/basalt-bench", Model: "m.caldera", Engine: "/bin/llama-server",
		Tests: []string{"conv", "struct"}, Depths: []int{16384, 32768}, Reps: 3, Seed: 7,
		Fixtures: "/fx", Quality: "ref.safetensors", Smoke: true, KLD: 20, KLDBase: "base.gguf",
		Extra: []string{"--max-context", "8192"},
	}
	got := strings.Join(c.Args(), " ")
	for _, want := range []string{
		"-o json", "--model m.caldera", "-t conv,struct", "-p 16384,32768",
		"-r 3", "--seed 7", "--fixtures /fx", "--engine /bin/llama-server",
		"--quality ref.safetensors", "--smoke", "--kld 20", "--kld-base base.gguf",
		"-- --max-context 8192",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the command line is missing %q: %s", want, got)
		}
	}
	// An empty run asks for the program's defaults and nothing else.
	if got := strings.Join(Caldera{}.Args(), " "); got != "-o json" {
		t.Errorf("an empty run should ask only for json: %q", got)
	}
}

func TestParseCaldera(t *testing.T) {
	r, err := ParseCaldera(calderaJSONText)
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != "caldera-bench" || r.Model != "Qwen4-35B-A3B-NVFP4.caldera" {
		t.Errorf("the report lost its head: %+v", r)
	}
	if !strings.Contains(r.Engine, "--threads 16") {
		t.Errorf("the engine command line was lost: %q", r.Engine)
	}
	if len(r.Summary) != 2 {
		t.Fatalf("expected two summaries, got %+v", r.Summary)
	}
	s := r.Summary[0]
	if s.Test != "conv" || s.Kind != Decode || s.TokensPerSec != 158.2 || s.StdDev != 3.1 ||
		s.Repetitions != 2 || s.AcceptPct != 61.5 || s.DraftLen != 3.0 {
		t.Errorf("the conv summary was read wrong: %+v", s)
	}
	if r.Summary[1].AcceptPct != 0 || r.Summary[1].DraftLen != 0 {
		t.Errorf("struct has no drafting: %+v", r.Summary[1])
	}
	if len(r.Results) != 3 {
		t.Fatalf("expected three results, got %+v", r.Results)
	}
	conv := r.Results[0]
	if conv.Kind != Decode || conv.Repetition != 1 || conv.TokensPerSec != 155.0 || conv.Tokens != 256 ||
		conv.Millis != 1651.6 || conv.Drafted != 300 || conv.Accepted != 184 || conv.AcceptPct != 61.3 {
		t.Errorf("the decode row was read wrong: %+v", conv)
	}
	pp := r.Results[2]
	if pp.Kind != Prefill || pp.Depth != 16384 || pp.Tokens != 16384 || pp.Millis != 4210.5 ||
		pp.TokensPerSec != 3891.2 || pp.FirstTokenSec != 4.3 {
		t.Errorf("the prefill row was read wrong: %+v", pp)
	}
	if r.Quality != nil {
		t.Errorf("there was no quality suite in this run: %+v", r.Quality)
	}
	if !strings.Contains(string(r.Detail), "engine_version") {
		t.Error("the tool's whole answer should stay in Detail")
	}
}

func TestParseCalderaQuality(t *testing.T) {
	text := `{"repetitions": 1, "summary": [], "results": [],
	  "quality": { "ran": true, "smoke": true, "rows": 40, "conversations": 8,
	    "kld_mean": 0.01234, "kld_median": 0.009, "kld_p99": 0.05, "kld_max": 0.11,
	    "top1_pct": 98.2, "ppl_q": 4.12, "ppl_base": 4.10, "ln_ppl_ratio": 0.0048 } }`
	r, err := ParseCaldera(text)
	if err != nil {
		t.Fatal(err)
	}
	q := r.Quality
	if q == nil {
		t.Fatal("the quality block was lost")
	}
	want := Quality{Ran: true, Smoke: true, Rows: 40, Conversations: 8,
		KLDMean: 0.01234, KLDMedian: 0.009, KLDP99: 0.05, KLDMax: 0.11,
		Top1Pct: 98.2, PPLQuery: 4.12, PPLBase: 4.10, LNPPLRatio: 0.0048}
	if *q != want {
		t.Errorf("quality = %+v, want %+v", *q, want)
	}
}

func TestParseCalderaRejectsJunk(t *testing.T) {
	if _, err := ParseCaldera("this is not json"); err == nil {
		t.Error("junk should be reported, not swallowed")
	}
}

func TestParseCalderaKLD(t *testing.T) {
	// What basalt-bench writes with --kld: the gate's own block, beside the
	// speed summaries.
	text := `{"repetitions": 1, "summary": [], "results": [],
	  "kld": { "ran": true, "chunks": 8, "rows": 200, "t": 1, "ppl": 4.31, "ppl_err": 0.07,
	    "base_ppl": 4.10, "kld_mean": 0.021, "kld_median": 0.014, "kld_p99": 0.09, "kld_max": 0.2,
	    "top1_pct": 97.5, "prompt_ms_per_chunk": 120.0, "decode_ms_per_chunk": 3400.0,
	    "engine_args": "--model q.caldera" } }`
	r, err := ParseCaldera(text)
	if err != nil {
		t.Fatal(err)
	}
	k := r.KLD
	if k == nil {
		t.Fatal("the KLD gate block was lost")
	}
	if !k.Ran || k.Chunks != 8 || k.Rows != 200 || k.T != 1 || k.PPL != 4.31 || k.PLLErr != 0.07 ||
		k.BasePPL != 4.10 || k.KLDMean != 0.021 || k.KLDMedian != 0.014 || k.KLDP99 != 0.09 ||
		k.KLDMax != 0.2 || k.Top1Pct != 97.5 {
		t.Errorf("the KLD gate was read wrong: %+v", k)
	}
	if want := LnRatio(4.31, 4.10); k.LNPPLRatio != want {
		t.Errorf("the perplexity ratio = %v, want %v", k.LNPPLRatio, want)
	}
	if r.Quality != nil {
		t.Errorf("there was no quality suite in this run: %+v", r.Quality)
	}
}

func TestCalderaRunBench(t *testing.T) {
	var gotArgs, gotDir []string
	run := func(ctx context.Context, name string, args []string, dir string) (string, error) {
		gotArgs, gotDir = args, []string{dir}
		return calderaJSONText, nil
	}
	bin := filepath.Join(t.TempDir(), "basalt-bench")
	if err := os.WriteFile(bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	c := Caldera{Bin: bin, Dir: "/where/to/run", Run: run, Tests: []string{"conv"}}
	r, err := c.RunBench(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(gotArgs, "conv") || gotDir[0] != "/where/to/run" || r.At.IsZero() {
		t.Errorf("the run did not happen as asked: %v %v %+v", gotArgs, gotDir, r.At)
	}
	if len(r.Summary) != 2 {
		t.Errorf("the report is missing summaries: %+v", r.Summary)
	}
}

func TestCalderaRunBenchReportsFailure(t *testing.T) {
	run := func(ctx context.Context, name string, args []string, dir string) (string, error) {
		return "", errors.New("the model file is not there")
	}
	c := Caldera{Bin: t.TempDir(), Run: run} // a folder stands in for the program
	if _, err := c.RunBench(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "the model file is not there") {
		t.Errorf("the failure should name itself, got %v", err)
	}
	if _, err := (Caldera{Run: run}).RunBench(context.Background()); err == nil {
		t.Error("a run without a bench program should say so")
	}
	missing := Caldera{Bin: "/nowhere/at/all", Run: run}
	if _, err := missing.RunBench(context.Background()); err == nil {
		t.Error("a missing bench program should be reported")
	}
}

func TestCalderaArgsOrder(t *testing.T) {
	// The fixtures always run in the order given, because draft state carries
	// across requests; the args must keep that order.
	c := Caldera{Tests: []string{"grammar", "conv", "struct"}}
	if got := c.Args(); !reflect.DeepEqual(got[:4], []string{"-o", "json", "-t", "grammar,conv,struct"}) {
		t.Errorf("the test order changed: %v", got)
	}
}
