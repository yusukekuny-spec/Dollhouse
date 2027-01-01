# Fixes after the code review

## Current status

| Area | Change | Verification |
| --- | --- | --- |
| Memory accounting | Round 2 revisited fixes 5 and 6. See the historical notes below. | Earlier suite reported passing in the merged review |
| Tuning and chat | `7e4ed55` retained individual checks and accepted CRLF and final partial stream lines. | Reviewed baseline |
| Validation | `9cd535a` checked every structured choice, tool selection, private task results, cancellation and oversized replies. | Reviewed baseline |
| Follow-up | Explicit check sets, timeout reasons, bounded nested schemas, listener binding, log redaction, narrower TLS authorities and service guidance | Built and tested later: the full Go suite passed in the Readiness run at `8e97541` (30 Dec 2026), as review 2 checked |
| Engine updates, real-model test, Fyia scene editing (0.11.0) | Engines moved to `internal/pin`; an update is tested beside the old version and can be undone; unknown model names get the default; a second download of 20 GB or more asks first; the packages carry a ready Caldera for gfx1100 and gfx1030 | Go, worker and window tests, a real llama.cpp run, and Fyia in a real headless Godot 4.8. No graphics card was used |
| Window, start-up and shutdown (review 2, 0.10.1) | The window says when it is up, and Saya prints its address or opens the browser when it is not; the "could not start" page opens; Escape on a confirmation means no; SIGHUP, stale windows and leftover module programs are handled; shutdown stops the engines first; `-lv 4` only with `SAYA_DEBUG`; Readiness on every push and pull request | Go and Node tests in `cmd/saya`, `internal/saya`, `internal/llama`, `internal/adapter/strata` and `tools/saya-window.test.mjs` |

The supplied review reports a passing baseline at `9cd535a`. GPU inference, the GTK window on a real desktop, systemd and packaged builds remain unverified. The rounds below are historical snapshots; notes marked *Since then* say where a later change made them out of date.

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
- **The older second program (`cmd/engine` with `cli`).** I didn't remove it, and whether to keep it is your call. *Correction (round 3):* only `cmd/engine` and `internal/cli` are separate. Saya itself imports `internal/gateway`, and `gateway` uses `internal/state`, so those two must stay.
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

Five reviewers checked the code in parallel. See ADVERSARIAL-FINDINGS.md. Round 3 moved reviewer tests into Go packages under the adversarial build tag.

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
- **A failed llama.cpp download carries on next time.** *(Round 3: `strata.Install` had the same problem and was not fixed here; it is fixed in round 3.)* `Install` (internal/llama/install.go) now downloads each piece beside the build's folder (`.download-BUILD-FILE`), not into the temporary folder that is removed when Install fails. So the `.part` file is still there for the next try, as the messages promise.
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

# Round 3: five-persona review and fixes

Five reviewers read the branch at `ad0d5b0` as an administrator, a quality checker, a first-time user, an attacker and a future maintainer. Their merged, ranked report and the fix plan built from it are kept outside the repository. Before any change, `go test ./internal/saya/` failed `TestWarmSaysWhyWhenItDoesNotFit`, a regression from round 2. Every fix below has a test unless it says otherwise, and the results of the full run are at the end of this section.

## High
- **The window's one-time code no longer appears on the browser's command line.** Any account on the computer could read it from `/proc`, spend it first and run commands as you through a module. Saya now writes a 0600 launcher page, `window.html`, in its own 0700 folder and opens that file; the page sends the browser on to the one-time address. The file is removed when the code is spent and when Saya stops. (`cmd/saya/main.go` `open`, `internal/saya/window.go` `WriteLauncher`.) Tests: `TestOpenKeepsTheCodeOffTheCommandLine`, `TestLauncherEscapesTheAddress`, `TestSpentCodeRemovesTheLauncher`. *Watch for:* browsers installed as snaps or some Flatpaks may not be allowed to read files in `~/.local/share/saya`. If the window does not open with such a browser, say so; the address is still printed when no browser opens. *Since then:* the browser was replaced by Saya's own GTK window (`f1976c7`), which gets the address over stdin, never on its command line; `TestOpenKeepsTheCodeOffTheCommandLine` went with the browser launcher. From 0.10.1 the launcher page is used again, only when the GTK window does not come up; `TestOpenWaitsUntilTheWindowIsUp` and `TestBrokenWindowOpensTheBrowserAndPrintsTheAddress` cover both.
- **The load-ahead check works again.** `warmFitsLocked` (predict.go) reads each card's live free memory, minus what is promised to modules on that card and the spare, instead of llama.cpp's list from the last load. `TestWarmSaysWhyWhenItDoesNotFit` passes again; new `TestWarmLeavesRoomPromisedToModules`.
- **Version 0.4.2, and a rebuilt Saya runs itself.** The version was still 0.4.1, the same as the imported archive, so a newer build never replaced an installed 0.4.1, and a rebuilt `./saya` quietly ran the installed copy. Now a build that differs from the installed one but is not newer runs from where it is and says so (`cmd/saya/desktop.go` `install`, result `differs`). Test: the install table in `desktop_test.go`.
- **Without a browser, Saya prints the window's address,** also when Saya is already running, and it is not added to the menu when there is no `DISPLAY` or `WAYLAND_DISPLAY`. Tests: `headless_test.go`. *Since then:* with the GTK window this stopped being true, because Saya no longer learned that the window had failed (review 2, L5-H1). From 0.10.1 it holds again: without a desktop Saya starts no window and prints the address, and when the window does not come up it opens the browser and prints the address too.
- **Saya keeps a log of its own:** `logs/saya.log`, 0600, with every event and problem and both servers' errors. It rotates at 5 MiB with one old copy, and hides keys, tokens and codes. Tests: `TestEventsReachTheLog`, `TestLogRotates`, `TestScrub`.
- **Tuning's dead `pause` parameter is gone** and the comment now says what happens: the private suite keeps the room for its whole run, so requests wait. No change in behaviour; whether to change it is listed below as your decision.
- **Docs:** README brought up to date (see its new sections), this file's intro and round 1's note on `cmd/engine` corrected, ADVERSARIAL-FINDINGS' title fixed, `TestUnknownCardNamesAreNoCard` renamed `TestCardNamesWithoutANumberAreNoCard`.

## Medium
- **The window's `X-Saya` header now carries a secret.** Browsers send Saya's cookie to every program on any port of 127.0.0.1, and any `X-Saya` value was accepted, so the cookie alone gave control. `/open` now hands the page a per-session token in the address fragment; the page keeps it in `sessionStorage` and sends it on every `/api` call, and `guard` compares it in constant time. `/api/live` (an EventSource, which cannot set headers) also takes it as `?t=`. A new code changes both cookie and token. Test: `TestControlsNeedTheWindowsToken`.
- **`restart` no longer waits on a busy model** while holding the room; it skips it with a note, and that model takes the new settings on its next load. Test: `TestRestartSkipsABusyModel`; the round 2 `TestAdvRestartWaitsUnboundedWhileHoldingTheRoom` passes now.
- **A damaged `saya.json` comes back from `saya.json.bak`,** the last good file, kept as a hard link on each write. The damaged copy gets the date in its name, so older ones survive, and a problem in the activity list says what happened. Tests: `TestDamagedSettingsComeBackFromBackup`, `TestDamagedSettingsWithoutBackupStartAfresh`, `TestBackupIsTheLastGoodFile`.
- **After an update, the new Saya waits up to 2 minutes** for the old one to let go of its lock, saying so, instead of opening the old window. Test: `lock_test.go`.
- **A command after the options is refused with a hint:** `saya --port 8499 serve` says to put the command first. Test: `run_test.go`.
- **`saya check` changes nothing.** It reads the computer directly instead of starting an engine, and says so if Saya is running. `saya.Look` builds an engine that never writes, for any future read-only caller. Tests: in `run_test.go`/`lock_test.go`, and `TestLookLeavesTheFileAlone`.
- **Strata is stopped when it answers but never loads,** after an hour (`strataLoadLimit`), and Saya falls back to llama.cpp. Test: `strata_load_test.go`.
- **`strata.Install` keeps partial downloads** beside the version folder and carries on with a Range request. Test: `internal/adapter/strata/install_test.go`.
- **Programs Saya starts get proxy and CA settings.** `OPENAI_` variables still don't pass. Test: `TestChildEnvKeepsProxies`.
- **The reviewer tests run.** The 16 round 2 tests that pass moved into their packages (`round2_*_test.go`). The 3 for problems still open are in `internal/saya/adversarial_open_test.go` behind the `adversarial` build tag, so they keep compiling: `go test -tags adversarial ./internal/saya/`. (The second review fixed all three; they now run with the other tests, and the file and its build tag are gone.) `TestAdvWarmLoadFitMatchesLaunch` was rewritten to check that the two tests agree; as written it relied on the old bug.
- **One 30-second unload limit:** `evictWait` and `evictWithin` replace five copies with one message. The unload in `lease` keeps no limit of its own, because the request's own time limit bounds it.
- **When 8411 is taken, Saya says which port it uses,** and the help and README say the network port is the next one. Test: `run_test.go`.

## Low
- `evict` no longer puts a model that was forgotten meanwhile back as ready, which closed its channel a second time. A model whose program ended during a reply still makes the unload give up, as `TestCrashWhileUnloadWaitsIsNoticed` expects; the reviewer's suggestion to count it as a success was tried and dropped for that reason. Test: `TestEvictCountsAModelThatEndedAsGone`.
- `sane` calls an error an engine fault only for a broken connection; other errors keep their kind. Test: `TestLostEngineKnowsABrokenConnection`.
- Each module may have 8 model requests in flight; more get 429 with `Retry-After: 1`, before the body is read. Test: `TestModuleRequestsInFlightAreLimited`.
- The GGUF reader keeps only the keys Saya uses, caps what it keeps at 64 MiB, and refuses offsets past the end of the file. Tests: `internal/gguf/gguf_test.go` (the package's first).
- `.download-*` pieces of other llama.cpp versions are removed at the start of Install; pieces of another current build are removed after a week untouched, because setup installs builds one after another. Tests: `TestTidy`, `TestInstallLeavesNoPieces`.
- Saya's folder is set to 0700 even when it existed already; state writes sync the folder; stale `.saya-*` and `.control-*` temp files are removed at start. Tests: in `cmd/saya` and `TestStartSweepsTempFiles`.
- `saya version` and `--version`; `scripts/package.sh` prints a usage line.
- `Close` waits for a running tuning and for the log's last lines, which removes the temp-folder cleanup flake seen in the tuning tests.

## Left for your decision
1. **Tuning while requests wait.** A user-started tuning refuses requests for the whole 22-question suite, twice. Keep that for clean measurements, or let requests through between questions, which means counting the suite's model as using memory while it gives the room away.
2. **The restored `internal/saya/quality.go`** is reached only by its tests. Delete it, or wire it in as a second gate.
3. **`Archive.zip` at the root** is an older copy than the one imported in `569f5a6`. Delete it from the branch, or rename it with its date.
4. **Memory counting left from round 2:** a lease keeps its card's position in a list that can change; cards that share system memory can have it promised twice; `launch` ignores system memory promised to modules once a card exists; unused system promises are not taken off what is free. The second review fixed the first, the second and the last of these (F-11, F-10, F-09).
5. **Engine port race:** another account could bind an engine's port between Saya choosing it and the engine starting. A real fix is Unix sockets for engines.
6. **Caldera's Python packages** are installed by version, not by hash. Pinning them needs a lock file built against Caldera's repository.
7. **An old certificate authority without name limits** is reused so other computers keep trusting it. Replacing it means trusting Saya again on each of them.
8. **A bind address for `--network`, and failing instead of moving when 8411 is taken in `serve` mode.** Both change the command line.
9. **Setup failing every second time** when only the second llama.cpp build runs. Fixed in the second review (F-08): `TestSetupSucceedsWhenOnlyTheSecondBuildRuns` now passes and runs with the other tests in `round2_failures_test.go`.
10. **Clean-up:** unused exported functions (`Engine.Hello`, `Engine.SaveProfile`, `Engine.Check`, much of `internal/benchmark/hardware.go` and `caldera.go`), splitting `engine.go` and writing down its lock order, reading two whole programs into memory on each double click, and the authorship of the import commit.

Not done in round 3: the three extra tests suggested in `docs/adversarial-tests/test-validity.md` (the quality reviewer checked that they pass); fsync of the control file in window.go. *Since then:* the second of those tests was added as `TestTuningRefusesAFasterChangeThatAnswersWorse`.

## Checks run on round 3
- `go build ./...`, `go vet ./...` and `go vet -tags adversarial ./...`: clean.
- `go test -race` on every package except `internal/saya`: all pass, including the new tests in `cmd/saya`, `internal/adapter/strata`, `internal/gguf` and `internal/llama`.
- `go test ./internal/saya/` (no race checker, about 260 seconds), two full runs. The first found one failure, `TestCrashWhileUnloadWaitsIsNoticed`, caused by a round 3 change to `evict`; that change was narrowed (see Low above) and the test passes. The second run failed `TestAutoTuningDoesNotChurn` once ("tuning did not try again after five quiet minutes"); it passed 8 of 8 runs alone and 40 of 40 with four copies running at once, so it looks timing-dependent rather than broken. Keep an eye on it. A third full run on the pushed code passed with no failures.
- `go test -tags adversarial ./internal/saya/`: the three tests for open problems fail, as they should. (They pass since the second review, which moved them to the round 2 test files.)
- Not run: `scripts/package.sh` end to end, a real browser opening the launcher page, anything on a real graphics card.
