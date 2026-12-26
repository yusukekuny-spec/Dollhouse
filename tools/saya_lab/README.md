# Saya performance lab

Experimental developer CLI, Python 3.10+ standard library. No automatic launch, settings changes or downloads. Use trusted local JSON files only as they select binaries and HTTP destinations. Reports can include private engine output. Keep them local.

From this directory run

```sh
python3 -m unittest -v
printf '%s\n' '{"action":"telemetry"}' > sensors.json
python3 saya_lab.py sensors.json sensors-report.json
```

Use a fresh report path each time. Missing sensors are omitted. Energy integrates sampled GPU power over the benchmark process including startup. Short runs can be misleading.

For a running local Saya, supply a module key through the SAYA_KEY environment variable. Save this as eval.json and run python3 saya_lab.py eval.json eval-report.json

```json
{"action":"evaluate","profile":{"url":"http://127.0.0.1:8411","key_env":"SAYA_KEY","model":"auto","options":{"temperature":0}}}
```

Replace the port if needed. Default tests use word depths. Inspect prompt_tokens for the actual length. Strict formatting failures require manual diagnosis before attributing them to corruption.

Other example input files, one JSON object per invocation

```json
{"action":"benchmark","engine":"hardware","binary":"/path/to/basalt-bench","args":[]}
{"action":"benchmark","engine":"caldera","binary":"/path/to/basalt-bench","args":["--model","/path/model.basalt"]}
{"action":"benchmark","engine":"llama","binary":"/path/to/llama-bench","args":["-m","/path/model.gguf","-r","5"]}
{"action":"cache","profile":{"url":"http://127.0.0.1:8411","key_env":"SAYA_KEY","model":"auto"},"prefix":"Stable instructions","questions":["First question","Second question"]}
{"action":"optimize","profiles":{"baseline":{"url":"http://127.0.0.1:8411","model":"auto","key_env":"SAYA_KEY"},"alternative":{"url":"http://127.0.0.1:8421","model":"auto","key_env":"ALT_KEY"}}}
{"action":"quality","kind":"caldera","binary":"/path/to/basalt-bench","model":"/path/model.basalt","reference":"/path/matching.kld"}
{"action":"plan","nodes":{"local":{"budget_ram":32,"budget_vram":16,"load_s":{"q":8}}},"jobs":[{"id":"job1","queued":0,"allowed":["local"],"model":"q","vram":16,"ram":12}],"now":10}
```

Use matching model revision, tokenizer and corpus for KLD. Quality captures raw tool output only. Verify flags against the installed version. The optimization comparison uses the first profile as baseline, median total task time, strict correctness and a 3% threshold. It can be expensive. Preconfigure candidates independently, avoid co-resident models competing for memory, and compare equivalent workloads. For a quick check add a top-level cases array such as

```json
[{"messages":[{"role":"user","content":"Return only 2+3 as a number"}],"exact":"5"}]
```

Plan simulates one job per idle worker with reclaimable memory budgets in consistent units. It never dispatches jobs. Benchmark formats and real GPU behavior need hardware validation. Before merging run go vet ./..., go test ./... and go test -race ./internal/saya from the repository root. Verify test doubles respond to both startup codes and strict tuning prompts.
