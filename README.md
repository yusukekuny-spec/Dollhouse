# Saya

Saya is a Linux program that runs AI models as fast as the computer allows, tunes itself, and shares the computer's memory between your modules. It has a window with a tab for each module. The first tab is Saya itself.

> **Not yet proven on a graphics card.** Saya was tested with stand-in engines, and with the real llama.cpp on a processor. It has not yet run Qwen 4 35B or Muse Glimmer on a real card. See [What is tested](#what-is-tested).

## Start

```sh
CGO_ENABLED=0 go build -o saya ./cmd/saya   # needs Go 1.24 or newer, and nothing else
./saya            # starts Saya and opens its window
./saya install    # adds Saya to the applications menu
./saya check      # shows what Saya sees on this computer
```

In the window, press **Set everything up**. Saya installs the engine for your card, downloads the model, starts it and checks its answers.

Saya never changes your drivers. An AMD card needs access to `/dev/kfd` and `/dev/dri`, which usually means that your user is in the `render` and `video` groups.

## Which engine runs what

Saya takes the first engine that can run the model on the card in the computer. If it fails to start or gives wrong answers, Saya takes the next one and says so.

| Card | Qwen 4 35B | Muse Glimmer 1.5 | Last resort |
| --- | --- | --- | --- |
| NVIDIA RTX 50 series | Basalt | Basalt | llama.cpp |
| Radeon RX 7900 XTX | Caldera | Caldera | llama.cpp |
| Radeon RX 6900 XT | Strata | Caldera | llama.cpp |
| Other Radeon RX 7000 and 9000 cards | Caldera | Caldera | llama.cpp |
| Everything else, or no card | llama.cpp | llama.cpp | |

- **Files:** Basalt and Caldera use `.basalt` packs. llama.cpp uses GGUF files. Strata downloads its own files.
- **Caldera** is built on your computer from fixed source code, so its first setup takes between a few minutes and an hour.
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
| `POST /saya/v1/hello` with `{"url": "…"}` | Says that the module is there, and where it listens |
| `POST /saya/v1/lease` with `{"vram_mib": 12000, "seconds": 600}` | Asks for memory for the module's own work |
| `POST /saya/v1/lease/ID/renew`, `DELETE /saya/v1/lease/ID` | Keeps the memory longer, or gives it back |
| `POST /saya/v1/modules/ID/connect`, `…/disconnect` | Starts or stops another module |
| `…/saya/v1/modules/ID/call/PATH` | Sends a request to another module |

Only a module that is allowed to direct others, such as the Manager, can use the last two.

**Balance.** When several modules ask at once, they take turns by how much each has used. When a module asks for memory, Saya loads its model again with less, or unloads it, and restores it afterwards.

## Good to know

- Only this computer can connect. `saya --network` opens port 8412 with encryption for modules on other computers. Two computers do not share one model yet.
- Everything is in `~/.local/share/saya`. `SAYA_HOME` changes that.
- Versions and fingerprints of the engines are fixed in the code. A changed download is refused.

## What is tested

| Tested | Not tested |
| --- | --- |
| Choice of engine and model on made-up computers, including the RX 7900 XTX and RX 6900 XT | Any real graphics card |
| Setup, falling back, wrong answers, memory sharing, turns, keys and tuning, with stand-in engines | The real Qwen 4 35B and Muse Glimmer files |
| Installing, loading, chatting and tuning with the real llama.cpp, with a tiny model on a processor | Speed on your cards |
| Installing the real Basalt, and building the real Caldera for the RX 7900 XTX and RX 6900 XT. Both servers start and answer in their practice mode | Basalt or Caldera computing on a card, Strata with a model |

## Where things are

| Folder | What is in it |
| --- | --- |
| `cmd/saya` | The program |
| `internal/saya` | Setup, loading, sharing, tuning, modules and the window (`ui`) |
| `internal/basalt`, `internal/llama` | Basalt and Caldera, and llama.cpp |
| `internal/library` | Finding model files, and the list of known models (`catalog.json`) |
| `internal/gguf`, `internal/pack` | Reading model files |

The earlier program is still in `cmd/engine`, and [its page](docs/old-engine.md) describes it. Saya uses its card check, encryption and Strata part.
