package saya

import (
	"context"
	"errors"
	"fmt"

	"dollhouse/engine/internal/benchmark"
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
	for _, b := range builds {
		if e.Runtime.Installed(b) {
			list = append(list, b)
		}
	}
	if len(list) == 0 {
		return benchmark.MatchResult{}, errors.New("none of those builds is installed")
	}
	run := func(ctx context.Context, build, model string) (benchmark.Report, error) {
		l := benchmark.Llama{Bin: benchmark.FindLlamaBench(e.Runtime.Folder(build)), Model: model}
		return l.RunBench(ctx)
	}
	return benchmark.Match(ctx, m.Path, list, run)
}
