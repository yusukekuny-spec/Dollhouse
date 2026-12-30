package benchmark

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What llama-bench really writes with -o json: one read test and one write
// test, each with two repetitions.
const llamaJSONText = `[
  {
    "build_commit": "13718",
    "build_number": 13718,
    "cpu_info": "AMD Ryzen 9 5950X",
    "gpu_info": " gfx1100",
    "backends": "Vulkan",
    "model_filename": "/models/q.gguf",
    "model_type": "qwen3m",
    "model_size": 20600000000,
    "model_n_params": 35000000000,
    "n_batch": 2048,
    "n_ubatch": 512,
    "n_gpu_layers": -1,
    "n_threads": 16,
    "main_gpu": 0,
    "type": "pp",
    "n_prompt": 512,
    "n_gen": 0,
    "n_depth": 0,
    "test_time": "2026-12-29T00:00:00Z",
    "avg_ns": 125000000,
    "stddev_ns": 3000000,
    "avg_ts": 4096.0,
    "stddev_ts": 98.3,
    "samples_ns": [ 124000000, 126000000 ],
    "samples_ts": [ 4129.0, 4063.5 ]
  },
  {
    "build_commit": "13718",
    "build_number": 13718,
    "cpu_info": "AMD Ryzen 9 5950X",
    "gpu_info": " gfx1100",
    "backends": "Vulkan",
    "model_filename": "/models/q.gguf",
    "model_type": "qwen3m",
    "model_size": 20600000000,
    "model_n_params": 35000000000,
    "n_batch": 2048,
    "n_ubatch": 512,
    "n_gpu_layers": -1,
    "n_threads": 16,
    "main_gpu": 0,
    "type": "tg",
    "n_prompt": 0,
    "n_gen": 128,
    "n_depth": 4096,
    "test_time": "2026-12-29T00:00:02Z",
    "avg_ns": 810000000,
    "stddev_ns": 9000000,
    "avg_ts": 158.0,
    "stddev_ts": 1.8,
    "samples_ns": [ 805000000, 815000000 ],
    "samples_ts": [ 159.0, 157.0 ]
  }
]`

func TestLlamaArgs(t *testing.T) {
	l := Llama{Bin: "/x/llama-bench", Model: "/models/q.gguf",
		Prompts: []int{512, 2048}, Generations: []int{128}, Depth: 4096, Reps: 3, Threads: 16}
	got := strings.Join(l.Args(), " ")
	for _, want := range []string{"-m /models/q.gguf", "-o json", "-p 512,2048", "-n 128", "-d 4096", "-r 3", "-t 16"} {
		if !strings.Contains(got, want) {
			t.Errorf("the command line is missing %q: %s", want, got)
		}
	}
	if got := strings.Join(Llama{Model: "m"}.Args(), " "); got != "-m m -o json" {
		t.Errorf("unset parts should be left to the program: %q", got)
	}
}

func TestParseLlama(t *testing.T) {
	r, err := ParseLlama(llamaJSONText)
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != "llama-bench" || r.Model != "/models/q.gguf" {
		t.Errorf("the report lost its head: %+v", r)
	}
	if r.Hardware == nil || r.Hardware.CPU != "AMD Ryzen 9 5950X" {
		t.Errorf("the processor description was lost: %+v", r.Hardware)
	}
	if len(r.Summary) != 2 {
		t.Fatalf("expected two summaries, got %+v", r.Summary)
	}
	pp, tg := r.Summary[0], r.Summary[1]
	if pp.Test != "pp512" || pp.Kind != Prefill || pp.TokensPerSec != 4096.0 || pp.StdDev != 98.3 || pp.Repetitions != 2 {
		t.Errorf("the read test was read wrong: %+v", pp)
	}
	if tg.Test != "tg128 @4096" || tg.Kind != Decode || tg.TokensPerSec != 158.0 || tg.Repetitions != 2 {
		t.Errorf("the write test was read wrong: %+v", tg)
	}
	if len(r.Results) != 4 {
		t.Fatalf("expected four results, got %+v", r.Results)
	}
	first := r.Results[0]
	if first.Repetition != 1 || first.Test != "pp512" || first.TokensPerSec != 4129.0 || first.Tokens != 512 {
		t.Errorf("the first repetition was read wrong: %+v", first)
	}
	last := r.Results[3]
	if last.Repetition != 2 || last.Test != "tg128 @4096" || last.TokensPerSec != 157.0 || last.Tokens != 128 ||
		last.Depth != 4096 || last.Millis != 810.0 {
		t.Errorf("the last repetition was read wrong: %+v", last)
	}
}

func TestParseLlamaNamesCombinedTests(t *testing.T) {
	text := `[{"type": "pp", "n_prompt": 512, "n_gen": 128, "n_depth": 0,
	  "avg_ts": 100.0, "stddev_ts": 0.0, "samples_ts": [100.0]}]`
	r, err := ParseLlama(text)
	if err != nil {
		t.Fatal(err)
	}
	if r.Summary[0].Test != "pp512+tg128" {
		t.Errorf("the combined test was named wrong: %+v", r.Summary[0])
	}
}

func TestParseLlamaRejectsJunk(t *testing.T) {
	if _, err := ParseLlama("not json"); err == nil {
		t.Error("junk should be reported, not swallowed")
	}
}

func TestLlamaRunBench(t *testing.T) {
	var gotArgs []string
	run := func(ctx context.Context, name string, args []string, dir string) (string, error) {
		gotArgs = args
		return llamaJSONText, nil
	}
	l := Llama{Bin: filepath.Join(t.TempDir(), "llama-bench"), Model: "/models/q.gguf", Run: run, Reps: 2}
	if err := os.WriteFile(l.Bin, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	r, err := l.RunBench(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(gotArgs, " "), "-r 2") || r.At.IsZero() {
		t.Errorf("the run did not happen as asked: %v %+v", gotArgs, r.At)
	}
	if len(r.Results) != 4 {
		t.Errorf("the results are missing: %+v", r.Results)
	}
	// A run without a model has nothing to measure.
	if _, err := (Llama{Bin: "/x/llama-bench", Run: run}).RunBench(context.Background()); err == nil {
		t.Error("a run without a model should say so")
	}
	failing := func(ctx context.Context, name string, args []string, dir string) (string, error) {
		return "", errors.New("the model has no memory")
	}
	if _, err := (Llama{Bin: t.TempDir(), Model: "m", Run: failing}).RunBench(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "the model has no memory") {
		t.Errorf("the failure should name itself, got %v", err)
	}
}

func TestFindLlamaBench(t *testing.T) {
	dir := t.TempDir()
	if got := FindLlamaBench(dir); got != "" {
		t.Errorf("an empty folder should find nothing, got %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "llama-bench"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindLlamaBench(dir); got != filepath.Join(dir, "llama-bench") {
		t.Errorf("FindLlamaBench = %q", got)
	}
}
