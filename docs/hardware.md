# Hardware notes

These are example hardware profiles and intended strategies. Actual fit and speed need measurements on your machine. Routes under `/api/` belong to the browser interface and require its authenticated session. Modules should use `/saya/v1/status` instead.

## What Saya never does

Saya never touches GPU voltages, clocks or driver settings. Monitoring is
read-only: pressure from the kernel (PSI) and power counters from the AMD
driver when it exposes them. When a sensor is missing, Saya says the number
is unavailable instead of estimating it. Nothing in Saya can overclock,
undervolt or change how a card is driven.

## Radeon RX 7900 XTX, 24 GB (gfx1100)

- **24 GB of card memory** holds the larger, higher-quality builds that a
  16 GB card cannot: `GET /api/plan` says per module whether a model's
  weights fit the memory the cards have free, and tuning measures before it
  keeps a change. When a build does not fit, Saya falls back to a smaller
  one on its own; the plan says which.
- **Caldera is preferred here.** Saya builds Caldera for gfx1100 on this
  computer the first time, which can take up to an hour; the published
  downloads do not contain it. It runs both Qwen 4 — the target is a 24 GB GPU
  with host memory available — and Muse Glimmer. Basalt needs an NVIDIA
  Blackwell card and is not an option.
- **128 GB of system memory** is room enough for a model's expert tables to
  sit in system memory while the cards hold the rest, which can affect throughput for
  a model with experts: the plan counts this, and the model view reports
  what lives on the cards and what lives in system memory (`moe` block).
- **16 cores, 32 threads** (Ryzen 9 5950X): the CPU does real work here —
  prompt processing when a model spills, packing, and the engines themselves.
  When a llama.cpp file spills, tuning tries thread counts and spare room on
  the card and keeps what measures faster. A Caldera pack gets fewer tuning
  steps: how far to guess ahead, and less spare room on the card when it
  spills. Its threads and batch sizes are Caldera's own.
- **Long context** is worth trying here first: the long-context energy mode
  exists for it, and for llama.cpp files the batch sizes tuning measures
  (1024 and 2048) are tried on this machine, not assumed. Context sizes are deliberately not
  tuned — they trade memory and quality for speed that timing alone cannot
  see.
- **Watch the host transfers.** A model that runs partly from system memory
  shows it in the model view (`host_mib`, and `card_mib` beside it). If the
  numbers say most of a model lives in system memory, a smaller build on the
  card will usually answer faster; `/api/match` races the installed builds
  to say so with measurements.

## Radeon RX 6900 XT, 16 GB (gfx1030)

*These notes are not measured on that machine. Verify them there with
`/api/plan` and `/api/match` before trusting them.*

- **Caldera cannot run Qwen 4 on the RX 6000 series** — the code says so
  (`basalt.Refuses`), and Saya reports it instead of trying. Qwen 4's first
  choice there is Strata, whose word table needs system memory: it fits
  from 28 GB up (Saya advises closing other large programs there) and does
  not below that, where the plan says a llama.cpp build fits instead.
  With this machine's 32 GB it fits. Strata's RX 6000 package is unproven —
  its makers did not test it on a real card — so Saya tries it and falls
  back to the llama.cpp Vulkan build when it does not work. Muse Glimmer
  runs on Caldera: gfx1030 is a supported chip and only Qwen 4 is refused.
- **16 GB is the constraint that shapes everything.** The plan says what
  fits; the fallback to smaller builds is what keeps replies coming when
  memory is tight. Excess transfers between card and system memory are the
  thing to avoid here: prefer builds that fit the card whole.
- **32 GB of system memory, and the desktop lives on it.** Keep the system
  responsive: the energy and background modes unload idle models sooner,
  and the pressure readings (PSI) pause background tuning during memory
  stalls and refuse new model loads while critical stalls persist, so a busy
  desktop is never traded for a benchmark.
- **6 cores, 12 threads** (Ryzen 5 5500): fewer threads than this machine;
  for llama.cpp files that spill, tuning measures the thread counts that
  suit it.

## Between the two computers

Cross-computer routing is **not implemented**: there is no discovery and no
remote-engine plumbing, and Saya does not pretend there is. Each machine
runs its own Saya with its own models and its own measurements. A module
that wants the other machine is given its address and connects to it; which
machine answers is the module's choice, made with the plan and match views
of each.

## What gets claimed, and how

- Speed and quality claims come from measurements on the actual machine:
  the benchmark tooling the engines ship (Caldera's `basalt-bench`,
  llama.cpp's `llama-bench`, both found through the installed engines), the
  private quality suite, and `/api/match` for races between installed
  builds. A build that is missing or broken is reported as such, never as
  slow.
- Energy numbers come from the driver's counters when they are there
  (`energy` in the snapshot); with no counters, Saya says watts are
  unavailable rather than showing a zero that means nothing.
- Hardware faults (a card with a problem, a missing Vulkan driver) are
  reported in the snapshot's warnings and cards list, with the fix when
  there is one to say.
