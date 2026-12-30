# Fixes after the code review

Every change made to the project after the review, why it was made, and the test that covers it. Each new test was also run against the original code. The five tests in `internal/saya/fixes_test.go` that still compile against the original code all fail there and pass here. The rest of the tests rely on things this change adds, such as the new `Unasked` field, so they could not be run against the original code.

New tests live in a `fixes_test.go` file in each package they cover. The whole change is the commit that adds this file, on top of the import of the original archive.

> **Correction, found after this was written:** a later check found that fix 5 (system memory promises) is incomplete. A promise can pass because unloading models *could* free enough memory, but nothing then makes the search unload them, so it can be granted with no model unloaded. It also found that fix 6 broke memory counting on computers with built-in graphics beside a real card. Neither is changed yet; both are listed with the other findings from the five checks in ADVERSARIAL-FINDINGS.md.

## Bugs fixed

### 1. The engine's background loop could freeze during a long load
- **What was wrong:** `housekeeping` waited for the room (`takeRoom`) with no time limit before unloading an idle model. A load keeps the room through its two test questions, which can take up to 26 minutes. While it waited, leases didn't expire, the stall refusals weren't updated, modules weren't checked, and nothing was loaded ahead.
- **What changed:** a new `tryRoom` in `internal/saya/engine.go` takes the room only if it is free right now. `housekeeping` uses it, and when the room is busy the next pass tries again 5 seconds later.
- **Test:** `TestHousekeepingDoesNotWaitForTheRoom` holds the room, then checks that `housekeeping` returns, still ends an expired lease, and leaves the model alone. Once the room is free, the model is unloaded.

### 2. Data race on leases
- **What was wrong:** `lease` returned the same `*lease` kept in `e.leases`. The HTTP handler encodes it after the lock is released (`http.go`), while `RenewLease` writes `Until` under the lock. The race checker flags this.
- **What changed:** `lease` in `engine.go` now returns a copy.
- **Test:** `TestLeaseReturnsACopy` checks that the returned lease is not the kept one, and renews while encoding, under `-race`.

### 3. Wrong gap in build matches
- **What was wrong:** `Match` in `internal/benchmark/match.go` compared the winner with the first build that ran, not the second fastest. With speeds 10, 30 and 20 it reported 200% faster when the answer is 50%, and the test-by-test change compared the wrong reports.
- **What changed:** it now finds the fastest and the second fastest by position, so two races of the same build stay separate.
- **Test:** `TestMatchGapIsAgainstTheRunnerUp`, with three builds.

### 4. The quality check could let a worse change through
- **What was wrong:** `qualityGate` in `internal/saya/eval.go` compared whole-suite percentages that count unanswered questions as failures. If the starting settings ran out of time on some questions, a change that answered worse could still clear the lower bar.
- **What changed:** the new `comparedPercents` counts only questions that both runs answered. Rows now carry an `Unasked` flag, set in `eval.Run` (`internal/eval/eval.go`), so the gate can tell which rows were answered. Results without rows fall back to the old percent. The notes about unasked questions are unchanged.
- **Tests:** `TestQualityGateComparesOnlyAnsweredQuestions` covers a change that looks better overall but is worse on the shared questions, and one that is just as good. `TestRowsTheEngineNeverAnsweredAreMarked` covers the flag.

### 5. System memory promises ignored other programs
- **What was wrong:** `planLeaseLocked` in `internal/saya/scheduling.go` checked a promise only against total memory minus a spare and Saya's own use. It could promise memory that other programs were already using.
- **What changed:** a promise of system memory must also fit what is free now (`Memory.Available`), plus what unloading every loaded model could give back. The old budget check still applies as well.
- **Test:** `TestSystemMemoryPromiseNeedsFreeMemory`: 8 GB with 2 GB free is refused, and 1 GB is granted.

### 6. Unknown card names were charged to card 0
- **What was wrong:** `placeLocked` in `engine.go` turned any card name without a number (such as "CPU") into card 0, and a number past the known cards into the last card. Memory was then charged to the wrong card without any warning.
- **What changed:** such names now give -1, meaning no card. The two callers that could get -1 handle it: `roomToGrowLocked` doesn't match it against RAM-only leases, and `shares` reserves nothing on it.
- **Test:** `TestUnknownCardNamesAreNoCard`.

## Smaller problems fixed

### 7. Fit plan weighed every expert instead of the overflow
- **What was wrong:** `fitPlan` in `internal/saya/planning.go` required all of a model's experts to fit system memory, when only the part beyond the cards goes there.
- **What changed:** the condition is now `need-card <= ram`.
- **Tests:** `TestFitPlanWeighsOnlyTheOverflow`. One case in `TestFitPlan` gave a 20000 MiB model 40000 MiB of experts, which can't happen, so I replaced it with two realistic cases: overflow that doesn't fit (None) and more than the experts spilling over (Slow).

### 8. Moving records to a new computer fingerprint could lose the newer record
- **What was wrong:** `migrateLocked` in `engine.go` added keys to maps it was looping over, which Go may or may not visit. It also overwrote any record already kept under the new fingerprint.
- **What changed:** a small generic `rekey` lists the keys first and moves them after. A record already under the new key is newer, so it stays and the old one is dropped.
- **Test:** `TestMigrationKeepsTheNewerRecord`.

### 9. Card order and power readings
- **What was wrong:** `monitor.Cards` listed cards in name order (card10 before card2), and read only `power1_average`, which newer kernels leave out on some cards.
- **What changed:** cards are sorted by node number (`nodeNumber`), and the power reading falls back to `power1_input`.
- **Test:** `TestCardsInNodeOrderWithEitherPowerFile` in `internal/monitor/fixes_test.go`.

### 10. The metrics count called "completed" included failures
- **What was wrong:** in `/api/metrics`, `requests.completed` counted every request, including failed ones.
- **What changed:** the field is now `Total`, `"total"` in JSON, in `internal/saya/metrics.go`. The window doesn't read `/api/metrics`, so nothing else needed to change. Any outside script that reads `completed` needs the new name.
- **Tests:** the existing metrics tests now use the new name.

## Left as it was, and why

- **A pack's test questions still hold the room (review item 2).** Releasing the room during `sane` would mean deciding how a model that is half loaded counts its memory. Today its card and system memory are only recorded after the check, so leases and other loads would misjudge what is free. Fix 1 removes the worst effect, the frozen background loop. Leases still wait while a check runs, but only for up to `wait_seconds`. A real fix needs that design decision: record the usage before the check, then let go of the room.
- **A retry the engine couldn't answer still counts as unasked (review item 5).** On a closer look, `TestRunCountsAFailedCorrectingAsk` in `internal/eval/eval_test.go` shows this is intended: a retry the engine couldn't answer is treated like a question it couldn't ask. My review was wrong to call it a bug. I kept the behaviour, corrected the comment on `Result.Unasked` to say so, and marked such rows with the new `Unasked` flag.
- **The older second program (`cmd/engine` with `cli`, `gateway` and `state`).** I didn't remove it: it is a separate program, and whether to keep it is your call.
- **Slow tuning tests.** Four tuning tests take about 160 of the saya package's 248 seconds. Speeding them up means making the waits and confirming rounds settable from tests, which touches the tuning code itself, so I left it. To run the race checker anyway, give it a longer limit (`go test -race -timeout 30m ./internal/saya/`), or skip the tuning tests as I did below.
- **The code questions in the quality check only look for keywords.** That is a design choice about the suite, not a bug.

## Checks run on the fixed code

The results are filled in at the end of this file.

- `go build ./...` and `go vet ./...`: clean.
- `go test -race` on every package except `internal/saya`: all pass.
- `go test ./internal/saya/` (no race checker): all pass, 250 seconds.
- `go test -race -skip TestTuning ./internal/saya/`: all pass, 308 seconds. The tuning tests were skipped only to stay under the race checker's time limit; they pass without it.
- `scripts/package.sh` was not run, and nothing was tried on a real graphics card.

# Round 2: five adversarial checks

Five reviewers checked the fixed code at the same time, each from one angle. Their findings are in ADVERSARIAL-FINDINGS.md. **None of the round 2 fixes below has been tested.** At your request they were pushed before any test run; each was only built (`go build ./...` and `go vet`). The failing tests each reviewer wrote are kept, not compiled, in `docs/adversarial-tests/` (rename `.go.txt` to `_test.go` in the right package to run them).

## Check 1: concurrency (untested)
- **Tuning's questions no longer give the room away with their engine running.** `search` in tune.go now calls `pause` before each suite, and `suiteRun` gets no pause.
- **Automatic tuning doesn't start while someone waits for the room or a load ahead runs.** The `housekeeping` condition now also needs `e.wants == 0 && !e.warming`.
- **Unloads that hold the room are bounded to 30 seconds:** `restart` (setup.go), `startServer` (modules.go) and `launch` (engine.go). On a timeout they skip the model or say to try again.
- **A late disconnect ends only the leases it found.** `Disconnect` and the gone path in `checkLinks` collect lease IDs under the lock (`leaseIDsLocked`, `endLeases`), so a Connect made meanwhile keeps its lease.
- **Not changed:** the narrow window in Connect's error path (finding 5, not shown by a test).

## Check 2: memory accounting (untested)
- **Round 1's fix 5 is corrected.** `planLeaseLocked` now works out how much system memory is missing from what is free (`short`), and `searchLeaseLocked` only accepts plans whose unloaded models give back at least that much. Before, a promise could pass on what unloading *could* free, with nothing unloaded.
- **Round 1's fix 6 is partly undone.** `placeLocked` again sends a number past the known cards to the last card, because with built-in graphics beside a real card, llama.cpp's "Vulkan1" is the only card on the list used for packs. A name with no number (such as "CPU") still counts as no card. `TestUnknownCardNamesAreNoCard` was changed to match.
- **A load ahead uses launch's own memory test** (`warmFitsLocked` in predict.go): the weights plus a tenth, the spare on each card, and memory promised to modules. It can no longer pass and then unload other models.
- **Not changed, because each needs a design decision:**
  - Cards that share system memory (DGX Spark, a built-in-only computer) can have the same memory promised twice.
  - A lease keeps its card's position in a list that can change.
  - `launch` ignores system memory promised to modules once a card exists.
  - Unused system-memory promises are not taken off what is free.

## Check 3: failure paths (untested)
- **A failed llama.cpp download carries on next time.** `Install` (internal/llama/install.go) now downloads each piece beside the build's folder (`.download-BUILD-FILE`), not into the temporary folder that is removed when Install fails. So the `.part` file is still there for the next try, as the messages promise.
- **The space check counts what earlier tries already downloaded.** `Get` (saya/setup.go) adds each file's `.part` bytes, up to its size, so after freeing enough space for the rest, Try again works.
- **An engine that stops during the test questions is reported as the engine, not the internet.** `sane` wraps a broken connection as `fault.Engine`, so the right message shows and the pack is marked as failing here.
- **A load that worked is reported as working** even when the state file can't be written. `Load` adds a note instead of returning that error.
- **Strata isn't stopped as stuck while its server answers.** `runStrata` resets its timer whenever the status check answers.
- **Not changed:** Setup failing every second time when the first llama.cpp build can't run but Vulkan can (finding 4). The fix touches how builds are set aside and restored, and it needs its test run first.

## Check 4: HTTP and security (untested)
- **Each window code now gives a fresh session secret** (`door.newSession` in window.go, and `hasSession` reads it under the lock). If someone else catches a code from the browser's command line, their session ends the next time Saya is opened. Any window opened earlier has to be opened again too.
- **The module liveness check no longer follows redirects** (the `local` client in modules.go). A module could otherwise use a redirect to get past the address check in `mayAnswerAt`.
- **Both servers have `IdleTimeout` (2 minutes) and `MaxHeaderBytes` (64 KiB)** (cmd/saya/main.go), so connections can't be held open forever without a key.
- **A module that may not borrow memory is refused before it takes the room.** `lease` calls `mayLease` first, and again once the room is held, so its request no longer stops automatic tuning.
- **`OPENAI_` variables no longer pass to programs Saya starts** (env.go). Modules still get `OPENAI_BASE_URL` and `OPENAI_API_KEY` from `bring`.
- **`/saya/v1/status` shows other modules' ids and states, but not their names or roles.** The caller's own entry is unchanged. Anything that read other modules' names there needs changing.
- **Not changed:** the memory each waiting request keeps before its turn (finding not shown by a test).

## Check 5: test validity (not applied)
This check found tests missing, not code bugs, apart from the round 1 fix 5 problem fixed under check 2. Its suggested tests are kept in `docs/adversarial-tests/test-validity.md` and were not added to the packages, because nothing was run before this push. Running them is the first thing to do next.

## Checks run on round 2
`go build ./...` and `go vet` on the changed packages: clean. No tests were run, at your request. Some existing tests may need updating, for example any that read other modules' names from `/saya/v1/status`, or that expect a second window to keep working after a new one opens.
