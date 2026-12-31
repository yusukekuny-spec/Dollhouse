# Findings from the round 2 adversarial checks

Run on the fixed code (the 10 fixes in FIXES.md). Most of these were then fixed, untested, in the round 2 commits; FIXES.md says which and lists what was left. The tests each check wrote now live in the packages (`round2_*_test.go`). The three for problems that were still open after round 3 were kept behind an `adversarial` build tag until the second review fixed them; they now run with the others. Round 3 findings are in FIXES.md.

## Concurrency
1. HIGH: the private suite calls `pause` (breathe) while its own engine process runs, so the room is let go and a request can load a second model beside it (saya/eval.go suiteAsker.Ask, tune.go suiteRun call, breathe). Fix: don't pass pause into suiteRun; pause only between trials.
2. MED-HIGH: automatic tuning can start while a caller waits for the room (engine.go housekeeping auto-tune condition lacks `e.wants == 0 && !e.warming`).
3. MED: `restart` (setup.go), `startServer` (modules.go) and `launch` call `evict(e.ctx, ...)` with no time limit while holding the room. Fix: 30 s timeout as in Unload and grow.
4. MED: a late Disconnect's deferred `endLeasesOf(id)` ends the lease of a Connect made meanwhile (modules.go Disconnect, checkLinks). Fix: collect lease IDs under e.mu when the disconnect takes effect and end only those.
5. LOW, unverified: narrow window in Connect's error path (modules.go ~228-236).

## Memory accounting
1. HIGH: on shared-memory cards (DGX Spark, APU-only), graphics and system promises draw on one pool but are checked separately, so the same memory can be promised twice (scheduling.go planLeaseLocked; machine cards.go Shared). Fixed in the second review (F-10).
2. HIGH: fix 5 is wrong. A system-memory promise passes if it fits free memory plus what unloading could give back, but the search is never made to unload, so it is granted with no victims. Also unused RAM promises are not taken off Available (fixed in the second review, F-09). Fix: pass the shortfall to searchLeaseLocked as a host deficit the victims must cover.
3. HIGH: lease.Card and `bases` are positions in e.devices; when the card list changes the lease points at the wrong card. Fix: store the card's identity (ID, Name, Total) and look it up with findCardLocked. Fixed in the second review (F-11).
4. MED: fix 6 broke counting on machines with built-in graphics beside a real card: llama.cpp's "Vulkan1" on the one-card pack list now counts as no card. Fix: map by llama.cpp's own list, or restore the clamp for out-of-range numbers and keep -1 only for names without a number.
5. MED: warmFitsLocked (predict.go) uses a looser formula than launch, so a load ahead can unload idle models. Fix: use launch's need and free-minus-owed-minus-spare.
6. MED, unverified: launch ignores system memory promised to modules when a card exists.

## Failure paths
1. HIGH: llama.Install deletes the temp folder holding `.part` files on any failure, so a failed download restarts from zero though the message says it carries on (llama/install.go; strata.Install the same). Fix: download pieces beside the destination.
2. HIGH: setup's space check ignores `.part` bytes already downloaded, so Try again after freeing space can still refuse (saya/setup.go need/have). Fix: add partSize(dest+".part").
3. MED-HIGH: an engine crash during the answer check is classified as a network problem (fault.Of treats local connection errors as Network), so the user is told the internet is down and the pack isn't marked unfit. Fix: wrap transport errors in sane/Ask as fault.Engine.
4. MED: Setup fails every second time when the first llama.cpp build can't run but Vulkan can (setup.go Restore then first error). Fixed in the second review (F-08).
5. LOW-MED: Load returns an error from saving state.Last after the model loaded. Fix: note it and return nil.
6. LOW, unverified: Strata's stuck timer is only reset by output, so a long healthy load can be killed (strata.go runStrata).

## HTTP and security
1. HIGH: the window session secret never changes, so anyone who catches a one-time code from the browser's command line keeps control (window.go openWindow). Fix: rotate the session on each spent code, or keep the code out of argv.
2. MED: the module liveness check follows redirects, escaping mayAnswerAt (modules.go `local` client). Fix: CheckRedirect returning http.ErrUseLastResponse.
3. MED-LOW, unverified: servers have no IdleTimeout and default MaxHeaderBytes (cmd/saya/main.go).
4. MED-LOW: a module with no allowance takes the room (cancels tuning) before mayLease refuses it (engine.go lease). Fix: call mayLease before takeRoom too.
5. MED-LOW: env.go passes every OPENAI_* variable to child programs, including the user's real keys. Fix: drop the prefix.
6. LOW: /saya/v1/status lists every module's name and role to any key.

## Test validity (surviving mutations)
1. eval.go: removing `tr.Unasked = true` on a first-ask failure is caught by no test.
2. tune.go: removing `keep = false` after a quality refusal is caught by no test; the stand-in engine never answers worse.
3. scheduling.go: making `reclaim` unlimited is caught by no test.
4. gate.go next(): removing `g.now = g.start(w.who)` is caught by no test.
5. tune.go: the 3% threshold is never tested.
6. Fix 6 edges (`n >= len` vs `>`; roomToGrowLocked's `card >= 0`) untested.
7. match.go: no test runs the same build twice.
8. Smaller: Unfit/PackFault rekey untested; comparedPercents edges; structured.go branches; halving_test only checks Note != "".
