package benchmark

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// FindLlamaBench looks for llama.cpp's bench program in a build folder. The
// build comes in one download with llama-server, so the bench program sits
// beside it once the build is installed.
func FindLlamaBench(folder string) string {
	p := filepath.Join(folder, "llama-bench")
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// Llama is one bench run to make with llama.cpp's llama-bench. An empty list
// or zero leaves that part to the program's own defaults (prompt 512,
// generation 128, one test each).
type Llama struct {
	Bin         string   // the llama-bench program; FindLlamaBench can locate one
	Model       string   // the GGUF file to measure
	Prompts     []int    // prompt sizes in tokens for the read tests
	Generations []int    // answer lengths in tokens for the write tests
	Depth       int      // context read before each test; 0 leaves it free
	Reps        int      // repetitions of each test; 0 leaves the default
	Threads     int      // CPU threads; 0 leaves the default
	Extra       []string // further arguments, passed on as they are
	Run         Run      // tests replace this with one of their own
}

// Args is the command line for this run.
func (l Llama) Args() []string {
	a := []string{"-m", l.Model, "-o", "json"}
	if len(l.Prompts) > 0 {
		a = append(a, "-p", joinInts(l.Prompts))
	}
	if len(l.Generations) > 0 {
		a = append(a, "-n", joinInts(l.Generations))
	}
	if l.Depth > 0 {
		a = append(a, "-d", strconv.Itoa(l.Depth))
	}
	if l.Reps > 0 {
		a = append(a, "-r", strconv.Itoa(l.Reps))
	}
	if l.Threads > 0 {
		a = append(a, "-t", strconv.Itoa(l.Threads))
	}
	return append(a, l.Extra...)
}

func joinInts(xs []int) string {
	parts := make([]string, len(xs))
	for i, x := range xs {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ",")
}

// Run measures and returns the report. The program's own numbers stay whole
// in Detail.
func (l Llama) RunBench(ctx context.Context) (Report, error) {
	if l.Bin == "" {
		return Report{}, errors.New("there is no bench program to run with")
	}
	if l.Model == "" {
		return Report{}, errors.New("there is no model to measure")
	}
	if _, err := os.Stat(l.Bin); err != nil {
		return Report{}, fmt.Errorf("the bench program is not there: %w", err)
	}
	out, err := l.Run.or()(ctx, l.Bin, l.Args(), "")
	if err != nil {
		return Report{}, fmt.Errorf("the bench program failed: %w", err)
	}
	r, err := ParseLlama(out)
	if err != nil {
		return Report{}, err
	}
	r.At = time.Now().UTC()
	return r, nil
}

// One row of what llama-bench writes with -o json: one test setup with all
// of its repetitions. A read test (type "pp") has prompts and no generation;
// a write test (type "tg") has generation and no prompt.
type llamaRow struct {
	Type      string    `json:"type"`
	NPrompt   int       `json:"n_prompt"`
	NGen      int       `json:"n_gen"`
	NDepth    int       `json:"n_depth"`
	AvgNS     uint64    `json:"avg_ns"`
	StddevNS  uint64    `json:"stddev_ns"`
	AvgTS     float64   `json:"avg_ts"`
	StddevTS  float64   `json:"stddev_ts"`
	TestTime  string    `json:"test_time"`
	CPUInfo   string    `json:"cpu_info"`
	GPUInfo   string    `json:"gpu_info"`
	ModelFile string    `json:"model_filename"`
	SamplesTS []float64 `json:"samples_ts"`
}

// ParseLlama reads what llama-bench wrote with -o json. The speed it prints
// is the tokens of that test over the time the test took, repetitions
// included; each repetition also becomes a Result of its own.
func ParseLlama(text string) (Report, error) {
	var rows []llamaRow
	if err := json.Unmarshal([]byte(text), &rows); err != nil {
		return Report{}, fmt.Errorf("the bench program's answer could not be read: %w", err)
	}
	r := Report{Source: "llama-bench", Detail: json.RawMessage(text)}
	for _, row := range rows {
		name := llamaTestName(row)
		if r.Model == "" {
			r.Model = row.ModelFile
		}
		if r.Hardware == nil && row.CPUInfo != "" {
			r.Hardware = &Hardware{CPU: row.CPUInfo}
		}
		r.Summary = append(r.Summary, Summary{
			Test:         name,
			Kind:         Kind(name),
			TokensPerSec: row.AvgTS,
			StdDev:       row.StddevTS,
			Repetitions:  len(row.SamplesTS),
		})
		for i, ts := range row.SamplesTS {
			r.Results = append(r.Results, Result{
				Repetition:   i + 1,
				Test:         name,
				Kind:         Kind(name),
				TokensPerSec: ts,
				Tokens:       row.NPrompt + row.NGen,
				Millis:       float64(row.AvgNS) / 1e6,
				Depth:        row.NDepth,
			})
		}
	}
	return r, nil
}

// llamaTestName names a test the way llama-bench itself names it in its
// tables: pp512, tg128, or both together, with the depth when there is one.
func llamaTestName(row llamaRow) string {
	var name string
	switch {
	case row.NPrompt > 0 && row.NGen == 0:
		name = "pp" + strconv.Itoa(row.NPrompt)
	case row.NGen > 0 && row.NPrompt == 0:
		name = "tg" + strconv.Itoa(row.NGen)
	default:
		name = "pp" + strconv.Itoa(row.NPrompt) + "+tg" + strconv.Itoa(row.NGen)
	}
	if row.NDepth > 0 {
		name += " @" + strconv.Itoa(row.NDepth)
	}
	return name
}
