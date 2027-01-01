# Saya technical guide

[Back to Saya](../README.md)

## Already have model files?

In **Models → Use your own files**, choose **Open the folder**, copy your `.gguf` or `.basalt` files there, then choose **Look again**. To leave large files where they are, add their directories under **Settings → Advanced → More folders with models**, one per line.

Saya re-reads GGUF metadata before launching llama.cpp or comparing builds. If a model's recorded description has changed, choose **Look again** before retrying. Selected draft and vision helpers must also contain readable GGUF metadata. These checks do not verify the origin or the contents of the weights. Use model files from sources you trust.

## Models and hardware

Saya considers the GPU, driver, available graphics memory and system RAM when recommending a download. The table shows which engine Saya tries first on common configurations when the model fits. An available fallback may be used if setup, loading or answer checks fail. Once Caldera or Basalt has loaded a model on this computer, a later model that makes it stop while starting is set aside on its own, and the engine stays in use for the others. Before that first load, such a stop means the engine does not run here, and llama.cpp takes over.

| Hardware | Qwen 4 35B | Muse Glimmer 1.5 |
| --- | --- | --- |
| Radeon RX 7900 XTX | Caldera | Caldera |
| Radeon RX 6900 XT | Strata | Caldera |
| Other supported Radeon RX 7000 and 9000 cards | Caldera | Caldera |
| Supported NVIDIA RTX 50 cards | Basalt | Basalt |
| CPU or hardware without a compatible specialized engine | llama.cpp | llama.cpp |

**File formats.** Caldera and Basalt use `.basalt` packs. llama.cpp uses GGUF. Strata manages its own downloads. When the model download of Strata's first start fails, Saya tries again next time rather than deciding that Strata does not run on the computer.

**AMD setup.** The published downloads, the AppImage and the CachyOS package, carry a ready Caldera for `gfx1100` (RX 7900 series) and `gfx1030` (RX 6800 and 6900 series), made by the release workflow with `scripts/build-caldera.sh`. For other Radeon chips, and after an update to a newer Caldera, Saya builds it on the computer, which needs Git and a C++ compiler and can take up to an hour. Runtime libraries and model weights still need large downloads. Caldera and AMD's libraries are set up for one graphics chip. After a card with another chip goes in, Saya sets them up again for the new card. On a Ryzen AI Max, memory set aside for graphics in the BIOS (8 GB or more, and more than the driver may borrow from Linux) counts as the graphics chip's own memory.

**Engine versions.** [internal/pin/engines.json](../internal/pin/engines.json) names the version, size and SHA-256 fingerprint of every engine file. A copy is part of the program, and once a day Saya reads the one on `main`, unless **Newer engines** is set to *Do not look for them*. A list can only name files in the places fixed in [pin.go](../internal/pin/pin.go). `serial` says which of two versions is newer, and `needs` the oldest Saya that can run it. An update is installed beside the version in use, compared with it on one of your models (speed, the answer checks and the private questions) and recorded in `saya.json` in one write at the end, so a power cut leaves a working engine. The version before stays for **Go back**; older ones are removed. A version that fails is not offered again, but can be tested again in Settings. A new Saya goes on with the engines that are there and offers its own as an update.

**A second large download.** When the first choice of a model does not work on a computer and the next one would download 20 GB or more, Saya asks first. Smaller ones follow by themselves.

**NVIDIA setup.** Basalt uses NVIDIA's cuBLAS 13 libraries from llama.cpp's CUDA 13 build, so setup gets that build first (about 630 MB), also when llama.cpp itself uses another build on the computer. If that download fails, Basalt waits for it and the next setup tries again; Saya does not decide that Basalt cannot run there.

**Memory.** A model that fits with a short conversation may need more memory as the conversation grows or more modules connect. Start with **Balanced** and check memory use on **Home** before increasing context or concurrency.

Saya leaves drivers, GPU clocks and voltages unchanged. See the [hardware notes](../docs/hardware.md) for the two Radeon configurations and sensor availability.

## Tuning and resource sharing

Choose a goal under **Settings → What matters most**.

| Goal | Use it for |
| --- | --- |
| **Balanced** | Everyday chat and light multitasking |
| **Fastest single answer** | One conversation at a time |
| **Long texts** | Larger documents and longer conversations |
| **Many at once** | Several modules making requests concurrently |

When **Tune new models by itself** is enabled, Saya uses idle time to compare settings for supported engines. It narrows the candidate list over several rounds, then alternates between the original settings and the leading candidate. A change must improve the selected goal by at least 3% and clear a threshold based on measurement variation. Answer checks can reject a faster configuration. Strata manages its own settings.

Saya keeps each previously passed check. A failed evaluation, no comparable answers or a timeout on a previously correct question keeps the original settings. A timeout is reported separately from a wrong answer. Other unasked questions are counted on both accepted and rejected changes.

Tuning compares settings for a selected engine. It does not benchmark every engine and model combination during setup.

A module's requests can make a model guess ahead, sometimes with a small draft helper model loaded beside it. When tuning tried the draft helpers on a model and kept none, a request does not add one later. The helper's memory counts toward what the model needs, and a model that fails to start while guessing ahead is started once more without it.

When applications compete for memory, Saya can unload a model or reload it with a smaller memory budget. This can delay the next reply. A module can reserve memory for its own work using a time-limited lease.

## Connect an application

Open the module's tab, choose **Make a key**, and save the key immediately. Saya displays it once. Use the **Address** shown on that tab and set the model to `auto` to use Saya's default. Programs that insist on a name of their own, such as `local` or `gpt-4o`, work too: a name that Saya does not have means the default, and **What happened** says so once.

| Client setting | Value |
| --- | --- |
| Base URL | `http://127.0.0.1:8411/v1` by default |
| API key | The key from the module's tab |
| Model | `auto` or an ID from `GET /v1/models` |

If port 8411 is busy, Saya tries 8421, then 8431, and so on. Use the actual address displayed by Saya.

<details>
<summary>Send a chat request from Bash</summary>

With a model loaded, run the following in Bash. Change the first line if Saya is listening on a different port.

```bash
SAYA_URL=http://127.0.0.1:8411
read -rsp "Module key: " SAYA_KEY
printf '\n'
curl -sS "$SAYA_URL/v1/chat/completions" \
  -H "Authorization: Bearer $SAYA_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"auto","messages":[{"role":"user","content":"Explain a spring tide in one sentence."}]}'
unset SAYA_KEY
```

</details>

<details>
<summary>Module API and memory leases</summary>

Send the module key as `Authorization: Bearer KEY` or `X-Api-Key: KEY`. Paths below start at the server root. Only the OpenAI-compatible routes use the `/v1` prefix directly.

| Method and path | Purpose |
| --- | --- |
| `GET /v1/models` | List models |
| `POST /v1/chat/completions` | Request a reply. Set `"stream": true` for streaming |
| `GET /saya/v1/status` | Inspect models, modules and memory |
| `POST /saya/v1/hello` | Register a module address, for example `{"url":"http://127.0.0.1:8188"}` |
| `POST /saya/v1/lease` | Request memory, for example `{"vram_mib":4096,"seconds":600}` |
| `POST /saya/v1/lease/{id}/renew` | Extend a lease |
| `DELETE /saya/v1/lease/{id}` | Release a lease |

For non-streaming structured chat, Saya checks every choice, including required or named function calls. Object checks cover required keys and nested objects up to 32 levels. They do not implement all of JSON Schema. A failed check may trigger one corrective retry. Validate the returned data in your client, including when `X-Saya-Shape` is missing or reports a miss.

Lease example: `{"vram_mib":4096,"ram_mib":2048,"seconds":600,"wait_seconds":30}`. The default duration is 600 seconds. The default wait for memory is 120 seconds, capped at 300. Choose a client timeout longer than that wait. While a lease waits for a model to finish a reply, other models still load and the model keeps answering; when the reply is not done within the wait, the answer is HTTP 409. On HTTP 409, inspect the error and honor `Retry-After: 10` before retrying a temporary conflict.

Each module can hold one lease within its configured memory limits. Renew leases before expiry, up to 15 minutes per grant. Reconnect and request a new lease after a restart. Modules cannot start, stop or relay requests to other modules through Saya.

</details>

## Manager projects

See the [module onboarding guide](MODULES.md) for worker registration, approvals and delivery. Back up `work.json` with the project files. Piya's interview has 14 essentials and 90 further questions in 20 topics; [INTERVIEW.md](INTERVIEW.md) says where the split comes from. Words written for an essential are in the project's `brief`, words for the other questions in `interview.answers` under the question's number, and picked options in `interview.choices`. A topic that is not in the game stays saved and is left out of the generated prompt. When a project of Saya 0.11.0 or older is opened, an answer to a question that is now an essential moves there, unless that field already has text.

Pictures and documents are copied to `projects/<project ID>/` and listed in the project's `sources`. Saya accepts PNG, JPEG, WebP, GIF, PDF, `.txt` and `.md` up to 25 MB each, decided by the file's content, and up to 200 sources for each project. Removing a source deletes Saya's copy. The brief names the files with their use and note. Local models do not read the pictures yet.

Developer’s optional local planner receives the saved brief and target names. It accepts a list of up to 12 proposed tasks. Every item must have a known module and capability, a description and acceptance criteria. Saving creates sequential drafts. For parallel work add individual tasks and explicitly choose prerequisites. Registration is required before dispatch. The planner never runs generated shell commands.


The built-in Manager is available before engine setup. The Manager API example under Modules is a separate integration slot. Projects are JSON files under `projects/` in the Saya data directory. Back up that folder before moving to another machine. Archive keeps the project and its decision history. Saya saves at every step and a few seconds after the last change. Concurrent edits are rejected if the saved revision has changed.

A review uses the chosen local chat model. It includes unsaved brief fields, the decision history and milestone descriptions. Suggestions are not saved. Copy useful comments into Notes for next time. Assigning a milestone records intent only. Each milestone gets an ID when the project is saved, and a task drafted from it keeps that ID.

## Module messaging

In the receiver’s module tab, open **Capabilities and permissions**. Enter capability names and check the senders allowed to use them. A sender gets access to all capabilities listed for that receiver. No delivery is enabled by default. Both sides need their own module keys. The registry records owner declarations and does not verify the implementation.

| Authenticated route | Behavior |
| --- | --- |
| `GET /saya/v1/capabilities` | Lists the caller’s own entry and approved destinations by module ID |
| `POST /saya/v1/messages` | Queues text and returns HTTP 202 with the assigned ID, authenticated sender and expiry |
| `GET /saya/v1/messages` | Lists the caller’s pending messages without consuming them |
| `DELETE /saya/v1/messages/{id}` | Acknowledges a message in the recipient’s own inbox |

For a sender allowed to contact a receiver with ID `fyia` and capability `godot.scene`, the POST body could be

```json
{"to":"fyia","capability":"godot.scene","text":"Request a scene plan for a small harbor."}
```

The receiver must poll, deduplicate by ID, validate the content and acknowledge it. Treat all messages as untrusted text. A queued message does not confirm execution. Replies require a separate route in the other direction. Messages expire in 15 minutes and disappear on restart or permission removal. Limits are 16 KiB of text, 32 pending messages per sender and 256 overall.

## Diagnostic reports and startup checks

**Save report** creates a private ZIP under `reports/`. The log entries summarize recent event categories and current resource use. They omit raw log lines, model responses, user labels, module commands, API keys, project text and chats. Review the hardware identifiers and timestamps before sharing. **Open logs** opens the original local logs, which may contain private information.

The local startup viewer keeps the last 32 recall attempts in memory. It shows up to 1,000 characters of each final answer. Successful checks may be cached. Engine choices are stored by file ID. Stop the model to change its selection. A pin blocks substitution on startup failure and does not bypass validation or convert model formats.

## Build from source

To build both Linux packages from the repository root, run `bash scripts/release-linux.sh both` with Bash, Git, curl and Go 1.24+. Choose `appimage` or `cachyos` instead of `both` for a single format. The native package requires makepkg as a regular user or Docker with Arch base-devel. Find packages and SHA256SUMS in `dist/`.

The Go application requires **Go 1.24 or newer**. Run the following from a terminal with Git installed.

```sh
git clone https://github.com/yusukekuny-spec/Saya.git
cd Saya
CGO_ENABLED=0 go build -o saya ./cmd/saya
./saya check
SAYA_STAY=1 ./saya
```

`SAYA_STAY=1` opens the interface without installing the executable. It still uses the normal data directory. For an isolated session, set `SAYA_HOME` to a separate directory as well. A Saya that runs from `/usr/` or from inside an AppImage never installs a copy of itself, because the package or the AppImage keeps it up to date.

| Command | What it does |
| --- | --- |
| `./saya` | Install for the current user and open the interface |
| `./saya install` | Install without launching |
| `./saya serve` | Run without opening a window or installing |
| `./saya check` | Print detected hardware and engine information |
| `./saya version` | Print the application version |
| `./saya serve --port 8455` | Listen on a specified port |
| `./saya --from FOLDER` | Use locally staged llama.cpp downloads with their original filenames |

For a distributable build, follow the prerequisites in [scripts/package.sh](../scripts/package.sh). With Caldera built at the pinned commit for both GPU targets, run `scripts/package.sh /path/to/caldera "gfx1030 gfx1100" dist`. The script writes `Saya.tar.gz` and its SHA-256 checksum to `dist/`. No release publishes this archive at present: releases ship the AppImage and the CachyOS package. To put a ready Caldera into those two, run `scripts/build-caldera.sh WORK "gfx1030 gfx1100"`, then `scripts/caldera-zip.sh WORK/src "gfx1030 gfx1100" caldera.zip`, and set `CALDERA_ZIP=caldera.zip` for `scripts/release-linux.sh`.

## Run without a desktop

Use `saya serve` for headless operation. To create module keys, open the interface once. On a remote host, first forward the listening port with `ssh -L 8411:127.0.0.1:8411 user@host`. Ensure the service is already active if it should own the server. Otherwise the server runs inside your SSH session and stops cleanly when the session ends. Then run `saya` in that SSH session (`~/.local/bin/saya` for a user installation). Without a desktop it starts no window and prints a one-time address instead. Open that address locally within 30 seconds.

<details>
<summary>Start Saya as a systemd user service</summary>

Install Saya first, then save this unit as `~/.config/systemd/user/saya.service`.

```ini
[Unit]
Description=Saya local AI engine

[Service]
ExecStart=%h/.local/bin/saya serve
Restart=on-failure
TimeoutStopSec=240
UMask=0077
LockPersonality=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
SystemCallArchitectures=native
KeyringMode=private

[Install]
WantedBy=default.target
```

The last six lines keep Saya's files private and take away abilities Saya does not use; they leave graphics cards and module commands working. `NoNewPrivileges` and `ProtectSystem` are left out on purpose: the first stops `sudo` inside module commands, and the second needs testing on your system first.

For a server that should run at boot and after logout, enable lingering for your account with `loginctl enable-linger "$USER"` if your administrator allows it. This affects all your user services.

Run `systemctl --user daemon-reload` followed by `systemctl --user enable --now saya.service`. To change the data directory, add `Environment=SAYA_HOME=/absolute/path` under `[Service]` before enabling it.

**Updating a service installation:** run the new build with `install`, for example `./Saya-VERSION-x86_64.AppImage install`, then `systemctl --user restart saya.service`. Avoid double-clicking an update on a service host. A clean exit from **Quit Saya** will leave this service stopped until you start it again.

</details>

**Remote modules.** Saya listens locally by default. Enable `saya serve --network` to accept encrypted module connections on the next port, normally 8412. Configure clients to check the printed server key fingerprint (the key pin), or to trust Saya's `tls/authority.pem`. The pin is the simpler choice: it stays the same when the certificate is renewed and when the authority is made anew. Each computer runs its own model.

By default `--network` listens on all interfaces. To restrict the TLS listener to one local interface address, use `saya serve --network --listen 192.168.1.25` with your own IP. The local API remains on loopback. Both ports must be available before Saya reports success. The network port holds at most 256 connections at once, and at most 64 from one address; a connection past that is closed straight away.

**Existing network clients:** The authority may vouch only for this computer's names (`localhost` and its host name) and for private addresses (loopback, `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10` and `fc00::/7`), never for public web sites or addresses. Because it covers whole private ranges, a new address from Wi-Fi, a VPN or a bridge does not change it. Saya makes a new authority only when the stored one has no limits, allows more than that, does not cover the host name or one of this computer's private addresses (an authority from an earlier version, which listed single addresses, is replaced once this way), or is about to end. Each time, the activity list and `logs/saya.log` say why and which file the other computers must trust again. Remove old trust from clients and copy the new authority over a trusted channel. The server key is reused when readable, so a key pin keeps working. Keep private keys on the server.

## Troubleshooting

| Symptom | First step |
| --- | --- |
| Saya opens in a web browser instead of its own window | Saya's window needs Python 3, PyGObject, GTK 4 and WebKitGTK 6.0. Install them, quit Saya and open it again. Run `saya` from a terminal to see why the window did not open. |
| A page says that Saya could not start | Follow its steps. Saya opens this page and shows a notification when it cannot start after a double click. The page stays in `~/.local/share/saya/problem.html` until Saya starts again. |
| Double-clicking does nothing | Check that the file may run (**Properties → Permissions** in the file manager), then run it from a terminal, for example `./Saya-VERSION-x86_64.AppImage`, to see errors. |
| `saya` is missing from the terminal | Use `~/.local/bin/saya` or add `~/.local/bin` to your `PATH`. |
| An AMD card is missing | Run `saya check` and check your account's access to `/dev/kfd` and `/dev/dri`. Group requirements vary by distribution. |
| A download or model load fails | Open **Home → What happened**, check disk space and review the engine log. |
| A client gets HTTP 401 | Verify the module key and the address on its tab. |
| A client gets HTTP 429 | Reduce concurrent requests and retry after the indicated delay. Each module may have eight model requests under way, and Saya holds at most 128 MiB of request bodies for one module and 512 MiB for all of them together; a single request may be up to 64 MiB. |

### Engine logs

While a model starts, Saya keeps what llama.cpp writes in the model's log under `~/.local/share/saya/logs/`. Once the model runs, Saya keeps nothing that an engine writes about requests, except the reason when one fails. To find a fault that needs llama.cpp's debug messages, start Saya with `SAYA_DEBUG=1`. Those messages hold the text of answers, so delete the logs when you are done.

### Local engine connection checks

Before sending model requests over a new connection to a managed engine, Saya checks the Linux account that owns the connected loopback socket. The check needs access to the TCP socket information under `/proc/self/net`. If that information is unavailable, Saya declines the request. This check cannot distinguish processes running under the same account. Other AI programs that Saya starts get the same check, once before Saya counts them as ready and on every connection after that, in a separate connection pool.

### Files and removal

| Default location | Contents |
| --- | --- |
| `~/.local/bin/saya` | Installed executable |
| `~/.local/share/applications/io.github.yusukekuny_spec.Saya.desktop` | Applications-menu entry (`saya.desktop` before 0.4.5) |
| `~/.local/share/icons/hicolor/scalable/apps/io.github.yusukekuny_spec.Saya.svg` | Icon (`saya.svg` before 0.4.5) |
| `~/.local/share/saya/` | Settings, backups, downloaded models, engines, logs and TLS files |
| `~/.local/share/saya/logs/saya.log` | Application log. Saya keys, tokens, passwords and the usual service tokens (such as `hf_`, `sk-` and GitHub tokens) are hidden here and in **Copy details**. |
| `~/.local/share/saya/logs/ID.program.log` | Output of a module or other AI program that Saya started, written afresh at each start. Past 5 MiB it becomes `ID.program.log.1`, replacing the copy before. |
| `~/.local/share/saya/run/` | A note for each module program that Saya started and that still runs. If Saya is killed, the next Saya uses them to stop those programs, and says so under **Home → What happened**. |

An absolute `XDG_DATA_HOME` replaces `~/.local/share` for user data, menu entries and icons. `SAYA_HOME` takes precedence for the Saya data directory only. To uninstall, stop the service if enabled, quit Saya and remove the executable, menu entry, icon and any user service file. **Keep the data directory if you want to retain your models and settings.**

## Developer references

The live tuning path is [tune.go](../internal/saya/tune.go) with [private evaluation](../internal/saya/eval.go) and [successive halving](../internal/saya/halving.go). The certification helpers in `quality.go`, standalone benchmark utilities and Python lab are separate from automatic tuning.

For a local development check, run `go vet ./...` and `go test ./...`. Allow several minutes for the engine suite. The readiness workflow also runs the engine suite under the race checker: `go test -race ./internal/saya/...`. The chat stream regressions use `node --test tools/chat-stream.test.mjs` with Node.js 20 or newer, and `node --test tools/saya-window.test.mjs` tests the main window on a small stand-in page: escaping, confirmations and the lost-session message. The optional Python suite runs from `tools/saya_lab` with `python3 -m unittest`.

- [Application entry point](../cmd/saya) and [runtime and browser interface](../internal/saya)
- [Engine adapters](../internal/adapter), [Basalt and Caldera](../internal/basalt), [llama.cpp](../internal/llama) and [model catalog](../internal/library/catalog.json)
- [Hardware detection](../internal/machine), [monitoring](../internal/monitor), [benchmarks](../internal/benchmark) and [answer evaluation](../internal/eval)
- [Performance lab](../tools/saya_lab), [review findings](../ADVERSARIAL-FINDINGS.md) and [fix history](../FIXES.md)

The Go module retains the original name `dollhouse/engine`. Use [cmd/saya](../cmd/saya) for current development. The [earlier engine](../docs/old-engine.md) remains in `cmd/engine`.
