package saya

import (
	"context"
	"errors"
	"fmt"

	"dollhouse/engine/internal/benchmark"
	"dollhouse/engine/internal/llama"
)

// Match measures the same GGUF model file on several llama.cpp builds and
// says which build is fastest on this computer. Builds that are not
// installed, and builds without a bench program, are reported as they are:
// nothing is invented, and a build that cannot be measured is never counted
// as slow, because broken and slow are different things.
func (e *Engine) Match(ctx context.Context, builds []string, modelID string) (benchmark.MatchResult, error) {
	m, _, ok := e.model(modelID)
	if !ok {
		return benchmark.MatchResult{}, fmt.Errorf("there is no model %q", modelID)
	}
	if m.Pack || m.Runner != "" {
		return benchmark.MatchResult{}, errors.New("only GGUF model files can be matched between builds; a pack runs on one engine")
	}
	if m.Path == "" {
		return benchmark.MatchResult{}, errors.New("the model file is not here")
	}
	if len(builds) == 0 {
		builds = e.suitable()
	}
	var list []string
	seen := map[string]bool{}
	for _, b := range builds {
		if seen[b] {
			continue // the same build asked for twice is measured once
		}
		seen[b] = true
		// Only a build Saya knows of is ever looked for: the name decides a
		// path on disk, and a request must not decide where that path leads.
		if _, known := llama.BuildByID(b); !known {
			continue
		}
		if e.Runtime.Installed(b) {
			list = append(list, b)
		}
	}
	if len(list) == 0 {
		return benchmark.MatchResult{}, errors.New("none of those builds is installed")
	}
	// The bench program loads the whole model, so nothing else may load,
	// unload or tune at the same time: Match waits for the room like a load.
	if err := e.takeRoom(ctx); err != nil {
		return benchmark.MatchResult{}, err
	}
	defer e.giveRoom()
	run := func(ctx context.Context, build, model string) (benchmark.Report, error) {
		if err := llama.ValidateLaunchFiles(m, llama.Recipe{}); err != nil {
			return benchmark.Report{}, err
		}
		l := benchmark.Llama{Bin: benchmark.FindLlamaBench(e.Runtime.Folder(build)), Model: model}
		return l.RunBench(ctx)
	}
	return benchmark.Match(ctx, m.Path, list, run)
}
