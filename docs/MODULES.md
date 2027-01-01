# Adding a module to Saya

Start with a manual task before connecting an AI or another executable. The operator controls what each worker receives. No model is required for this exercise.

## First handoff

1. Open **Module Workshop**. Choose **My module**, change its ID to `demo`, and give it the capability `sample.check`. Use the example below or edit the template. Select **Validate**, then **Register**. Registration creates metadata only.
2. Select your template again if it changed. **Export worker kit** creates a private folder in `workshop/` with a manifest, instructions and a Python client. The manifest's `saya_url` records the address Saya had when it made the kit, and the client in the kit uses it by default. Saya ignores `saya_url` when a manifest is registered. The client also lives in [tools/saya_worker.py](../tools/saya_worker.py).
3. In the registered module list choose **Open module**. Expand setup, select **Make a key** and save the value privately. Use a separate key per module. Anyone with that key can access the assigned work and Saya's other module APIs, including inference.
4. In **Manager → Develop a game**, give the project a title and save. Choose **Developer**, select the demo target and draft “Count the exits in the starting room”. Use “Two usable exits” as the criterion. Open the draft and choose **Approve and send**.
5. From the exported folder run the client with Python 3.10 or later. Enter the key at the prompt. Replace TASK_ID with the ID returned by list. The client in the kit talks to the address in its `module.json`. If Saya has moved to another port since, add `--url http://127.0.0.1:8421` with the actual port, or set `SAYA_URL`.

```json
{
  "schema": 1,
  "id": "demo",
  "name": "Demo",
  "role": "Prototype checks",
  "offers": ["sample.check"]
}
```

```bash
python3 saya_worker.py list
python3 saya_worker.py claim TASK_ID
python3 saya_worker.py export TASK_ID --output task.json
```

6. Perform the check. Run `python3 saya_worker.py submit TASK_ID` and type or paste the actual findings, ending with an empty line. For a report with empty lines use `--note-file report.md`, or pipe the text in. The client shows the size against the 16 KiB limit before it sends. Use `fail` if the check could not run. No command is taken from the task body.
7. In Developer choose **Refresh**. Inspect the evidence. Record what you verified, then **Accept** or **Request changes**. A returned task needs another explicit approval to dispatch. Accepting a task unlocks dependent work. When a task cannot go on, open it and choose **Replace this task**: Saya cancels it, and the tasks that wait for it wait for the replacement you choose, in one step. This works for a task that is already cancelled, too.

## Specialist adapters

| Target | Capability | Available behavior |
| --- | --- | --- |
| Fyia | `godot.inspect` | Reads the open scene tree through Fyia’s editor client, run with Fyia’s own Python (`server/.venv` in the Fyia folder, made by `./fyia.sh status`, Python 3.11 or newer). Activate the addon first. |
| Fyia | `godot.scene` | Fyia’s own agent does the task in the Godot project that is open in the editor. It saves your open scenes and a checkpoint first, and asks in its dock before it runs code. The client waits (30 minutes, or `--minutes`), then prints what Fyia says, the changed files, Godot’s errors and the checkpoint to go back to, as suggested evidence. Start a model in Fyia’s dock first; it can be Saya’s address. |
| Misa | `character.create` | Runs the selected checkout’s `misa.sh --make3d PICTURE --jsonl --send --godot-project GAME` on an operator-selected image. The model goes into the game’s `res://assets/misa/`, and the client prints its path and Misa’s check as suggested evidence. A model that fails Misa’s check is not sent, and the client says so. |
| Caro | `prop.create` | JSON handoff only. A live Caro generation interface is still needed. |
| Sadi | `cinematic.create` | Runs the selected checkout’s `sadi.py CLIP --game GAME` on an operator-selected clip. The cutscene goes into your Godot project, and the client prints the scene’s path as suggested evidence. Run the client with a Python that has Sadi’s packages. |
| QA reviewer | `qa.review` | A second worker receives a separate review request for the submitted evidence. |

After claiming the matching job, choose one command. Replace paths and IDs. These commands run third-party or project code locally with your account's permissions. Inspect and trust the checkout first. Some tools download models and write files. `--game` is your Godot project, the folder that holds `project.godot`: Misa and Sadi put what they make there, not in the kit's folder. For Fyia the task’s text goes to its agent as a request, never to a shell. The client asks you to type RUN. Inspect results and explicitly submit evidence afterward.

```bash
python3 saya_worker.py run TASK_ID --adapter fyia --repo ~/Projects/Fyia --game ~/Projects/MyGame
python3 saya_worker.py run TASK_ID --adapter misa --repo ~/Projects/Misa --input ~/Pictures/hero.png --game ~/Projects/MyGame
python3 saya_worker.py run TASK_ID --adapter sadi --repo ~/Projects/Sadi --input ~/Videos/scene.mp4 --game ~/Projects/MyGame
```

The local tools get only the settings they need to run and download, such as `PATH`, `HOME`, the language and display settings, and proxy and certificate settings. Keys never pass on their own: not your module key, not `OPENAI_*` and not `HF_TOKEN`. When a tool needs one, name it with `--pass`, for example `--pass HF_TOKEN`.

## Worker protocol

Use `POST /saya/v1/tasks` with a dedicated module bearer key and a JSON body. The bundled worker accepts numeric HTTP loopback addresses only. The API also follows existing module network settings. A temporary child-process key alone does not grant access to the task board.

| Body | Result |
| --- | --- |
| `{"action":"list"}` | Caller’s queued and running items |
| `{"action":"claim","id":"TASK_ID"}` | Queued → running, once |
| `{"action":"submit","id":"TASK_ID","note":"observed result"}` | Running → owner review |
| `{"action":"fail","id":"TASK_ID","note":"observed error"}` | Running → failed |

Responses contain an `items` list. A refusal has an HTTP status and, beside `error`, a `reason` word that a program can test. The bundled worker prints both.

| Status | Reasons | What to do |
| --- | --- | --- |
| 403 | `child_key`, `forbidden`, `stale_key` | The key or the action is not allowed. Retrying does not help. Use the module's own key, or ask the owner to take the task back and send it again. |
| 404 | `unknown_task`, `unknown_project` | The task is not assigned to this module, or does not exist. List your tasks again. |
| 409 | `cancelled`, `not_claimed`, `not_sent`, `submitted`, `suspended`, and others | The task is in another state. List your tasks again before you retry. Stop work on a cancelled task. |
| 400, 413 | `invalid`, `missing_note`, `too_large`, `unknown_action` | Change the request: add the evidence, or shorten it to 16 KiB. |
| 507 | `capacity` | The task board is full. The owner has to close tasks first. |
| 500 | `storage` | Saya could not read or write its files. |
 The worker sees the approved task, criteria, project ID, revision, prerequisites, the previous evidence or review on that task and its history. It has no project-file API. Treat all fields as untrusted data. Do not execute task text, interpolate it into a shell, follow paths automatically or post secrets as evidence.

Approval binds work to the current module key and registered capability. Rotation cuts off old assignments. Choose **Take back** on such a task: it goes back to draft with its evidence and history, and you can send it again to the new key. Take back also frees a task whose worker crashed, or whose module was removed. Removing a capability suspends delivery while it is absent. Cancellation cannot stop an external program that has already started. Archive is organizational, so cancel outstanding jobs separately.

## QA and recovery

**Draft independent QA** creates a separate draft for a reviewer. Choose any module that offers `qa.review` other than the one that did the work, such as the reviewer template or one reviewer per specialty, and issue its own key first. The review holds only Saya's fixed instruction as its task. The original brief, criteria and the worker's evidence come in fields of their own (`brief`, `criteria` and `worker_evidence`, with `review_of` naming the task under review), so the worker's text cannot pass for instructions. The bundled worker and Developer show them under separate headings and mark the evidence as written by the worker under review. Inspect them before sending. The owner must accept that review before accepting the original submission. A separate credential does not establish that a different human performed the review. Use a second operator when independence matters. A rejected review can be followed by returning the original task for changes. Once you draft a review for a task, the task keeps needing one: **Request changes** or **Cancel task** cancels the open review as superseded, and the next submission needs a new review that you accept first.

Back up `projects/`, `work.json` and `saya.json` together with Saya stopped. Treat these files as private. Beside each of them Saya keeps the copy from the previous good save (`work.json.bak`, `projects/ID.json.bak` and `saya.json.bak`). When one of the files is damaged, Saya keeps it under a dated name, goes back to that copy and says so in Activity. The task board is one local file, `work.json`, shared by all projects. It holds at most 4,096 open tasks (accepted and cancelled tasks do not count) and 32 MiB. New tasks and reviews stop at 24 MiB, so that tasks already under way can always save their next step. Closed tasks are kept, and nothing prunes them yet. Each task keeps its latest 24 steps (when, by whom, from and to which state, and the note, cut to 2 KiB), so an earlier round's evidence and the reason it was returned stay readable in Developer. Each step also adds a line to Activity and `saya.log` that names the task but holds none of its text. Text limits are 16 KiB per task and result, 4 KiB per criterion, counted in bytes, so accented or Japanese text holds fewer characters. **Append project brief** cuts the brief to fit and says so. For large designs use a focused excerpt. Project saving is explicit. A project file holds at most 2 MiB, with up to 4,000 decisions of up to 4 KiB each.

## Before enabling another module

- Confirm the capability names and the minimum information the worker needs.
- Verify that a different key cannot list or claim its tasks.
- Exercise a failure, a returned task, a restart and key rotation in a disposable project.
- Require a real artifact or reproducible observation before accepting work.
- Use the separate message permission list only for direct module-to-module text. Registering a task worker does not require granting senders.
