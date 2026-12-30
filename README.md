# Saya

Saya is a Linux program that runs AI models as fast as the computer allows, tunes itself, and shares the computer's memory between your modules. It has a window with a tab for each module. The first tab is Saya itself.

> **Not yet proven on a graphics card.** Saya was tested with stand-in engines, and with the real llama.cpp on a processor. It has not yet run Qwen 4 35B or Muse Glimmer on a real card. See [What is tested](#what-is-tested).
>
> **This branch also holds fixes that are not fully tested yet.** [FIXES.md](FIXES.md) says which ones, and what was left open.

## Start

1. Download `Saya.tar.gz`. Double click it, then double click `Saya` inside.
2. Press **Set everything up**.

If nothing happens when you double click `Saya`, right click it, open **Properties** and turn on **Allow executing file as program** (the words differ a little between desktops). Then double click it again. If your desktop asks whether you trust it, say yes.

The first start puts Saya in the applications menu, so the download can be deleted. If the setup is interrupted, it carries on when Saya is opened again. Opening a newer download updates Saya. Opening an older one only opens the Saya you have.

Saya never changes your drivers. An AMD card needs access to `/dev/kfd` and `/dev/dri`, which usually means that your user is in the `render` and `video` groups: run `sudo usermod -aG render,video $USER`, then log out and in again.

### Building it

```sh
CGO_ENABLED=0 go build -o saya ./cmd/saya   # needs Go 1.24 or newer, and nothing else
./saya serve      # without a window and without adding it to the menu
./saya check      # shows what Saya sees on this computer, and changes nothing
./saya version    # shows which Saya this is
```

A plain `./saya` installs Saya: it copies itself to `~/.local/bin/saya` and adds a menu entry and an icon (see [Files Saya keeps](#files-saya-keeps)). To try a build without installing it, run `SAYA_STAY=1 ./saya`. A build that differs from the installed copy but is not newer runs from where it is and says so; it does not replace the installed one.

`scripts/package.sh CALDERA_FOLDER "gfx1030 gfx1100" dist` makes `Saya.tar.gz`, the one file for users. It adds a ready Caldera for the chips named, so nothing is compiled on their computers; the header of the script says what each argument is.

### On a computer without a screen

`saya serve` runs Saya without a window. To make module keys you still need the window once: run `saya` on that computer and it prints a one-time address when no browser opens. From another computer, forward the port first, for example `ssh -L 8411:127.0.0.1:8411 that-computer`, then open the printed address there within 30 seconds.

To keep Saya running as a service of your own user, save this as `~/.config/systemd/user/saya.service` and run `systemctl --user enable --now saya`:

```ini
[Unit]
Description=Saya

[Service]
ExecStart=%h/.local/bin/saya serve
Restart=on-failure

[Install]
WantedBy=default.target
```

Add `Environment=SAYA_HOME=/some/folder` under `[Service]` to keep its files elsewhere. Saya's own log is `logs/saya.log` in its folder.

## Which engine runs what

Saya takes the first engine that can run the model on the card in the computer. If it fails to start or gives wrong answers, Saya takes the next one and says so.

| Card | Qwen 4 35B | Muse Glimmer 1.5 | Last resort |
| --- | --- | --- | --- |
| NVIDIA RTX 50 series | Basalt | Basalt | llama.cpp |
| Radeon RX 7900 XTX | Caldera | Caldera | llama.cpp |
| Radeon RX 6900 XT | Strata | Caldera | llama.cpp |
| Other Radeon RX 7000 and 9000 cards | Caldera | Caldera | llama.cpp |
| Everything else, or no card | llama.cpp | llama.cpp | |

- **What fits:** before downloading, Saya reads the graphics memory and the system memory and picks an engine and a file size that fit both. A model that would be slow, or too big, says so in the window, together with the one that runs well. The needs come from the engines' makers. How fast system memory is, is an estimate (`internal/library/fit.go`).
- **Files:** Basalt and Caldera use `.basalt` packs. llama.cpp uses GGUF files. Strata downloads its own files.
- **Caldera** comes ready inside the download for the RX 7900 XTX and RX 6900 XT (chips gfx1100 and gfx1030). For other Radeon cards it is built on the computer from fixed source code, which needs git and a C++ compiler and takes up to an hour.
- **Strata on the RX 6900 XT** is expected to work, not proven. Its makers say they built their RX 6000 package but did not test it on a real card. One person measured 104 tokens per second on this card, with a changed build and the larger Q6_K file. Saya uses the normal release, so it may be slower, and llama.cpp may turn out faster.
- **Wrong answers:** prompts of 255 to 1,023 tokens were reported to give broken numbers with some Qwen 4 packs on AMD cards. No setting avoids it. Saya therefore asks each pack two test questions of that length once on each computer, and stops using a pack that fails.

## How it tunes itself

When nothing else is running, Saya measures the model with its starting settings, then changes one thing at a time and keeps what is at least 3% faster without worse answers. At the end it measures the starting settings again, so a busy moment does not count as a gain. Any request stops tuning at once. Strata picks its own settings.

## Connecting a module

A module uses the address `http://127.0.0.1:8411/v1`, which works like OpenAI's, and the key from its tab. The model name `auto` means the default model.

| Request | What it does |
| --- | --- |
| `POST /v1/chat/completions` | Chat, also streamed |
| `GET /v1/models` | Lists the models |
| `GET /saya/v1/status` | Models, modules and memory |
| `POST /saya/v1/hello` with `{"url": "…"}` | Says that the module is there, and where it listens. A module on this computer gives an address such as `http://127.0.0.1:8188`; one on another computer can only give its own address. The address set on the module's tab comes first |
| `POST /saya/v1/lease` with `{"vram_mib": 12000, "seconds": 600}` | Asks for memory for the module's own work. A module holds one such promise at a time, and no more than the memory set on its tab |
| `POST /saya/v1/lease/ID/renew`, `DELETE /saya/v1/lease/ID` | Keeps the memory longer, or gives it back. Memory is lent for 15 minutes at most, so renew it to keep it. A module that goes quiet gives it back |

If port 8411 is taken by another program, Saya uses 8421 (then 8431 and so on) and says so when it starts; the address on the module's tab is always the right one. Promises of memory and module links end when Saya stops, so a module asks again after Saya restarts. Each module may have 8 requests in flight; more get `429 Too Many Requests`.

Modules cannot start, stop or call each other through Saya. The open relay for that was removed because it let a module reach Saya's own controls. A message bus with rights that only the window can grant will take its place.

**Balance.** When several modules ask at once, they take turns by how much each has used. When a module asks for memory, Saya loads its model again with less, or unloads it, and restores it afterwards.

## Good to know

- Only this computer can connect. `saya --network` opens the next port (8412 by default) with encryption for modules on other computers. They either trust `tls/authority.pem`, which can only vouch for this computer's names and local network addresses, or check the server key's fingerprint that Saya prints, for example with curl's `--pinnedpubkey`. Two computers do not share one model yet.
- Closing the window does not stop Saya, so modules can keep using it. A model stops after 20 minutes without use, which **Settings → Advanced** changes. **Quit Saya** stops everything.
- Everything is in `~/.local/share/saya`. `SAYA_HOME` changes that.
- `saya --from FOLDER` takes llama.cpp's download files from a folder instead of the internet. Put the files in it as they are named on the download page, side by side; they are checked against the same fingerprints.
- Programs Saya starts get proxy settings (`HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`, `ALL_PROXY`) and `SSL_CERT_FILE`/`SSL_CERT_DIR` from Saya's own environment.
- Versions and fingerprints of the engines are fixed in the code. A changed download is refused.

## What is tested

| Tested | Not tested |
| --- | --- |
| Choice of engine and model on made-up computers, including the RX 7900 XTX and RX 6900 XT | Any real graphics card |
| Setup, falling back, wrong answers, memory sharing, turns, keys and tuning, with stand-in engines | The real Qwen 4 35B and Muse Glimmer files |
| A double click on the download, up to the window: KDE's Dolphin, and with the archive GNOME's Files, Nemo and Thunar, all on Ubuntu 26.04 | CachyOS itself |
| Installing, loading, chatting and tuning with the real llama.cpp, with a tiny model on a processor | Speed on your cards |
| Installing the real Basalt, and building the real Caldera for the RX 7900 XTX and RX 6900 XT. Both servers start and answer in their practice mode | Basalt or Caldera computing on a card, Strata with a model |

## Files Saya keeps

| Where | What |
| --- | --- |
| `~/.local/bin/saya` | The program |
| `~/.local/share/applications/saya.desktop` | The menu entry |
| `~/.local/share/icons/hicolor/scalable/apps/saya.svg` | The icon |
| `~/.local/share/saya` (or `SAYA_HOME`) | Settings (`saya.json` and a backup `saya.json.bak`), models, engines, logs (`logs/saya.log` and one per engine and module) |

To remove Saya, quit it and delete those. `~/.local/bin` may not be on your `PATH`; if `saya` is not found, use the full path.

## Where things are

| Folder | What is in it |
| --- | --- |
| `cmd/saya` | The program |
| `internal/saya` | Setup, loading, sharing, tuning, modules and the window (`ui`) |
| `internal/basalt`, `internal/llama` | Basalt and Caldera, and llama.cpp |
| `internal/library` | Finding model files, and the list of known models (`catalog.json`) |
| `internal/gguf`, `internal/pack` | Reading model files |
| `internal/eval`, `internal/benchmark` | The answer checks and the speed comparisons used while tuning |
| `internal/machine`, `internal/monitor` | Reading the computer, its cards and their use |
| `internal/gateway`, `internal/fault`, `internal/adapter`, `internal/choose` | Encryption for `--network`, error kinds, engine adapters (Strata), engine choice |
| `internal/cli`, `internal/state` | The earlier program's commands and records (`state` is also used by `gateway`) |
| `tools/saya_lab` | Measurement scripts |

The Go module is named `dollhouse/engine`, an older name of the project.

The earlier program is still in `cmd/engine`, and [its page](docs/old-engine.md) describes it. Saya uses its card check, encryption and Strata part.
