# Saya

**Run local AI models on Linux and share them across applications.**

Saya checks your hardware, recommends a model and inference engine, and opens a browser interface for chat and settings. Other applications can use the same running model through an OpenAI-compatible chat API. Saya calls these applications **modules**.

[Get started](#get-started) · [Choose a model](#models-and-hardware) · [Connect an application](#connect-an-application) · [Troubleshoot](#troubleshooting) · [Build from source](#build-from-source)

> **Development status**  
> Earlier builds ran a small model on CPU with llama.cpp. The Radeon configurations below are intended defaults. End-to-end performance with Qwen 4 35B and Muse Glimmer 1.5 on physical GPUs remains unverified. The latest tuning and response-handling changes also await testing.

## Get started

**Starting from this repository?** [Build from source](#build-from-source). The historical ZIP under `docs/archive/` contains source only. It is not an installer.

### Linux x86-64 packages

See [Releases](https://github.com/yusukekuny-spec/Saya/releases) for available assets and SHA256SUMS. If the release is unavailable, build the packages from the checkout with `bash scripts/release-linux.sh both`. Select `cachyos` or `appimage` to build one. Use Go 1.24+, Bash, Git and curl. The CachyOS build uses makepkg as a regular user, or Docker with Arch base-devel on non-Arch hosts.

- **AppImage** · Mark the file executable with `chmod +x Saya-0.4.3-x86_64.AppImage`, then double-click it. If FUSE is unavailable, use `./Saya-0.4.3-x86_64.AppImage --appimage-extract-and-run`.
- **CachyOS** · Run `sudo pacman -U ./saya-cachyos-0.4.3-1-x86_64.pkg.tar.zst`. Launch Saya from the menu or run `/usr/bin/saya`. The optional service starts with `systemctl --user enable --now saya.service` after you quit the desktop instance. On a previous source install check for a user unit or a copy in `~/.local/bin` overriding the system package. Use pacman for removal.

Choose one format. Both launchers skip self-installation and share the default user data directory. Quit any running Saya before switching. These packages download engines and weights during setup. Caldera builds locally where required, so AMD users need Git and a C++ compiler.

### If you already have a packaged build

1. Extract **`Saya.tar.gz`** into a folder and double-click **`Saya`**. If you have the GitHub source archive instead, [build from source](#build-from-source).
2. Review the recommended model, engine and download size. Choose **Set everything up** to download the required files. Reopen Saya to resume an interrupted setup.
3. Once the model is ready, open **Chat** and send a message.

The first normal launch installs Saya for your user account and adds an applications-menu entry. Closing the browser leaves the engine running for connected applications. Choose **Quit Saya** to stop it and the modules it launched.

### Already have model files?

In **Models → Use your own files**, choose **Open the folder**, copy your `.gguf` or `.basalt` files there, then choose **Look again**. To leave large files where they are, add their directories under **Settings → More folders with models**, one per line.

Saya re-reads GGUF metadata before launching llama.cpp or comparing builds. If a model's recorded description has changed, choose **Look again** before retrying. Selected draft and vision helpers must also contain readable GGUF metadata. These checks do not verify the origin or the contents of the weights. Use model files from sources you trust.

## Models and hardware

Saya considers the GPU, driver, available graphics memory and system RAM when recommending a download. The table shows which engine Saya tries first on common configurations when the model fits. An available fallback may be used if setup, loading or answer checks fail.

| Hardware | Qwen 4 35B | Muse Glimmer 1.5 |
| --- | --- | --- |
| Radeon RX 7900 XTX | Caldera | Caldera |
| Radeon RX 6900 XT | Strata | Caldera |
| Other supported Radeon RX 7000 and 9000 cards | Caldera | Caldera |
| Supported NVIDIA RTX 50 cards | Basalt | Basalt |
| CPU or hardware without a compatible specialized engine | llama.cpp | llama.cpp |

**File formats.** Caldera and Basalt use `.basalt` packs. llama.cpp uses GGUF. Strata manages its own downloads.

**AMD setup.** Packages built for `gfx1100` and `gfx1030` include Caldera for the RX 7900 XTX and RX 6900 XT respectively. A plain Go build or another GPU target may require a local Caldera build with Git and a C++ compiler. Runtime libraries and model weights can still require large downloads.

**Memory.** A model that fits with a short conversation may need more memory as the conversation grows or more modules connect. Start with **Balanced** and check memory use on **Home** before increasing context or concurrency.

Saya leaves drivers, GPU clocks and voltages unchanged. See the [hardware notes](docs/hardware.md) for the two Radeon configurations and sensor availability.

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

When applications compete for memory, Saya can unload a model or reload it with a smaller memory budget. This can delay the next reply. A module can reserve memory for its own work using a time-limited lease.

## Connect an application

Open the module's tab, choose **Make a key**, and save the key immediately. Saya displays it once. Use the **Address** shown on that tab and set the model to `auto` to use Saya's default.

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

Lease example: `{"vram_mib":4096,"ram_mib":2048,"seconds":600,"wait_seconds":30}`. The default duration is 600 seconds. The default wait for memory is 120 seconds, capped at 3600. Choose a client timeout longer than that wait. On HTTP 409, inspect the error and honor `Retry-After: 10` before retrying a temporary conflict.

Each module can hold one lease within its configured memory limits. Renew leases before expiry, up to 15 minutes per grant. Reconnect and request a new lease after a restart. Modules cannot start, stop or relay requests to other modules through Saya.

</details>

## Build from source

The Go application requires **Go 1.24 or newer**. Run the following from a terminal with Git installed.

```sh
git clone https://github.com/yusukekuny-spec/Saya.git
cd Saya
CGO_ENABLED=0 go build -o saya ./cmd/saya
./saya check
SAYA_STAY=1 ./saya
```

`SAYA_STAY=1` opens the interface without installing the executable. It still uses the normal data directory. For an isolated session, set `SAYA_HOME` to a separate directory as well.

| Command | What it does |
| --- | --- |
| `./saya` | Install for the current user and open the interface |
| `./saya install` | Install without launching |
| `./saya serve` | Run without opening a window or installing |
| `./saya check` | Print detected hardware and engine information |
| `./saya version` | Print the application version |
| `./saya serve --port 8455` | Listen on a specified port |
| `./saya --from FOLDER` | Use locally staged llama.cpp downloads with their original filenames |

For a distributable build, follow the prerequisites in [scripts/package.sh](scripts/package.sh). With Caldera built at the pinned commit for both GPU targets, run `scripts/package.sh /path/to/caldera "gfx1030 gfx1100" dist`. The script writes `Saya.tar.gz` and its SHA-256 checksum to `dist/`.

## Run without a desktop

Use `saya serve` for headless operation. To create module keys, open the interface once. On a remote host, first forward the listening port with `ssh -L 8411:127.0.0.1:8411 user@host`. Ensure the service is already active if it should own the server. Otherwise the server runs inside your SSH session. Run `~/.local/bin/saya` in that SSH session and open the printed one-time address locally within 30 seconds.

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

[Install]
WantedBy=default.target
```

For a server that should run at boot and after logout, enable lingering for your account with `loginctl enable-linger "$USER"` if your administrator allows it. This affects all your user services.

Run `systemctl --user daemon-reload` followed by `systemctl --user enable --now saya.service`. To change the data directory, add `Environment=SAYA_HOME=/absolute/path` under `[Service]` before enabling it.

**Updating a service installation:** run `./Saya install` from the extracted package, then `systemctl --user restart saya.service`. Avoid double-clicking an update on a service host. A clean exit from **Quit Saya** will leave this service stopped until you start it again.

</details>

**Remote modules.** Saya listens locally by default. Enable `saya serve --network` to accept encrypted module connections on the next port, normally 8412. Configure clients to trust Saya's `tls/authority.pem` or verify the printed server key fingerprint. Each computer runs its own model.

By default `--network` listens on all interfaces. To restrict the TLS listener to one local interface address, use `saya serve --network --listen 192.168.1.25` with your own IP. The local API remains on loopback. Both ports must be available before Saya reports success.

**Existing network clients:** Older broad authorities are replaced. Changes to the host name or set of local addresses can also regenerate the authority. Remove old trust from clients and verify the new authority over a trusted channel. Prefer application-specific trust or a verified server key pin. The server key is reused when readable. Keep private keys on the server.

## Troubleshooting

| Symptom | First step |
| --- | --- |
| Double-clicking does nothing | Extract the archive, check the file's execute permission, then run `./Saya` from its folder to see errors. |
| `saya` is missing from the terminal | Use `~/.local/bin/saya` or add `~/.local/bin` to your `PATH`. |
| An AMD card is missing | Run `saya check` and check your account's access to `/dev/kfd` and `/dev/dri`. Group requirements vary by distribution. |
| A download or model load fails | Open **Home → What happened**, check disk space and review the engine log. |
| A client gets HTTP 401 | Verify the module key and the address on its tab. |
| A client gets HTTP 429 | Reduce concurrent requests and retry after the indicated delay. |

### Local engine connection checks

Before sending model requests over a new connection to a managed engine, Saya checks the Linux account that owns the connected loopback socket. The check needs access to the TCP socket information under `/proc/self/net`. If that information is unavailable, Saya declines the request. This check cannot distinguish processes running under the same account. Configured external servers use a separate connection pool.

### Files and removal

| Default location | Contents |
| --- | --- |
| `~/.local/bin/saya` | Installed executable |
| `~/.local/share/applications/saya.desktop` | Applications-menu entry |
| `~/.local/share/icons/hicolor/scalable/apps/saya.svg` | Icon |
| `~/.local/share/saya/` | Settings, backups, downloaded models, engines, logs and TLS files |
| `~/.local/share/saya/logs/saya.log` | Application log |

An absolute `XDG_DATA_HOME` replaces `~/.local/share` for user data, menu entries and icons. `SAYA_HOME` takes precedence for the Saya data directory only. To uninstall, stop the service if enabled, quit Saya and remove the executable, menu entry, icon and any user service file. **Keep the data directory if you want to retain your models and settings.**

## Developer references

The live tuning path is [tune.go](internal/saya/tune.go) with [private evaluation](internal/saya/eval.go) and [successive halving](internal/saya/halving.go). The certification helpers in `quality.go`, standalone benchmark utilities and Python lab are separate from automatic tuning.

For a local development check, run `go vet ./...` and `go test ./...`. Allow several minutes for the engine suite. Adversarial checks use `go test -tags adversarial ./...`. The chat stream regressions use `node --test tools/chat-stream.test.mjs` with Node.js 20 or newer. The optional Python suite runs from `tools/saya_lab` with `python3 -m unittest`.

- [Application entry point](cmd/saya) and [runtime and browser interface](internal/saya)
- [Engine adapters](internal/adapter), [Basalt and Caldera](internal/basalt), [llama.cpp](internal/llama) and [model catalog](internal/library/catalog.json)
- [Hardware detection](internal/machine), [monitoring](internal/monitor), [benchmarks](internal/benchmark) and [answer evaluation](internal/eval)
- [Performance lab](tools/saya_lab), [review findings](ADVERSARIAL-FINDINGS.md) and [fix history](FIXES.md)

The Go module retains the original name `dollhouse/engine`. Use [cmd/saya](cmd/saya) for current development. The [earlier engine](docs/old-engine.md) remains in `cmd/engine`.
