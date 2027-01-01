# Saya 0.11.1 · Module readiness

## Decision

Start with a trusted worker on the same machine and small, inspectable tasks. Keep approval and evidence review enabled. Do not use the release for unattended installation, automatic execution of generated code or untrusted multi-user hosting.

## What the review changed

| Finding | Resolution |
| --- | --- |
| Existing registration could return an empty module ID | Return the assigned ID after the state change. |
| Adding capabilities could expand a sender’s permission silently | Require removing existing sender grants before expansion. |
| A model-generated plan could request arbitrary actions | Parse a strict list of allowed target and capability pairs. Store drafts, require separate approval. |
| An unmatched milestone owner could silently become the selected target | Reject unknown owners and leave personal milestones out of automatic drafting. |
| Workers need to survive a restart with only their own assignments | Persist work separately, bind assignment to the current dedicated key, check capability on each operation. |
| A submitted result could be confused with verified work | Check dependencies on dispatch and reserve acceptance for the owner. Once the owner drafts an independent review for a task, the task keeps needing one: returning or cancelling it cancels the open review as superseded, and the next submission needs a new accepted review. No setting makes a review mandatory before the owner asks for the first one. |
| Old recall tests asserted permanent rejection | Check session-only rejection, fresh attempts after restart and useful diagnostics. |
| Tuning could retain noise or start a model while shutdown was in progress | Compare the slowest candidate with the fastest baseline and wait for outstanding model starts during shutdown. |

## Verification

- [Readiness run](https://github.com/yusukekuny-spec/Saya/actions/runs/52717542297) covers Go vet, the Go suite, Python worker tests, JavaScript checks, chat streaming and a WebKit walkthrough using a simulated server.
- Readiness runs on every push to `main` and on every pull request, whatever files change, so the window, start-up and packaging code in `cmd/`, `scripts/` and `packaging/` is tested too.
- [Worker integration](https://github.com/yusukekuny-spec/Saya/actions/runs/52717150320) launched the actual Go server in a disposable home, exercised the Python client, then restarted the server and checked persistence. The same job ran the focused Go tests with the race detector.
- The `real-model` job of Readiness sets up the real llama.cpp, runs a small real model on the processor, asks it a question through the module address, updates the engine with its comparison and goes back.
- The [first module guide](MODULES.md) explains how to repeat the handoff with a real worker.

## Open limits

- Specialist tools run only with explicit operator input. Their dependencies, GPU outputs, real Godot projects, live model plans and Plasma behavior require local validation. A successful worker exchange says nothing about asset quality.
- Fyia scene editing was tried with the real addon in a headless Godot 4.8 and a scripted model. How good the scenes are depends on the model that Fyia uses. Caro generation is a manual handoff. Templates describe intended work and do not certify an installed adapter.
- The independent review gate checks identity, evidence and acceptance state. It does not inspect a 3D file, grade gameplay or prove that two different humans participated.
- A task has no automatic lease expiry. Take back an abandoned assignment and send it again, or replace it with another task. Revocation cannot stop an external process. Projects and task history are private files, not encrypted storage.
- The worker kit does not isolate a third-party executable. Use a trusted checkout and an account with only the permissions it needs. Keep private content out of submitted evidence.
- A module key also provides the standard Saya module API. Separate task-only credentials, retention controls and per-process isolation should precede any untrusted marketplace.
