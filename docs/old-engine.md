# The earlier Engine program

A Linux program that looks at the computer, picks the AI engine and settings that suit it, and gives every engine the same few commands and one address.

This is the first part of the [design](https://claude.ai/artifact/GiPkxvXfey46cgApYp93iG). It contains the computer check, the shared commands and the shared address, with [Strata](https://github.com/Niko1221/Strata) 0.2.37 as the only engine and Qwen 4 35B as the model.

> **Not yet proven.** Nothing here has run on a real graphics card, and the real Strata has never been installed or started by it. See [What is tested](#what-is-tested).

## Commands

| Command | What it does |
| --- | --- |
| `engine check` | Looks at the computer and says which engine fits and why. Changes nothing |
| `engine setup` | Checks, installs the best match, starts it and tests it. `--plan` only shows the plan |
| `engine status` | Shows how it is doing. `--test` also sends a message |
| `engine use --goal fast` | Changes a setting. `engine use auto` returns to the automatic choice |
| `engine undo` | Returns to the setup before the last change |
| `engine connect NAME` | Makes a key for an app or person and shows the address |
| `engine start`, `engine stop` | Starts it, or stops it and frees the card |
| `engine tune`, `engine update` | Not built yet. They say so and change nothing |

The settings have the same names for every engine: `--goal` (balanced, fast, long, many), `--context`, `--users`, `--cards`, `--model` and `--engine`. What you do not set is chosen for you.

A change is kept only if the engine then answers a test message. Otherwise the setup that was running is started again.

## Build and try

It needs Go 1.24 or newer and nothing else. The result is one file that runs on any Linux.

```sh
CGO_ENABLED=0 go build -o engine ./cmd/engine
./engine check
go test ./...
```

`engine check --save pc.json` saves a description of a computer, and `engine check --from pc.json` reads it on another one.

## Good to know

- **Other computers:** by default only this computer can connect. `engine setup --network` opens port 8411 with encryption, and each other computer must first trust the `authority.pem` file that `engine connect` names.
- **The engine's port:** before the shared address or `engine` sends the engine key or a prompt, it checks that the engine's port on 127.0.0.1 belongs to this Linux account, so another account that takes Strata's port first gets nothing. The check reads `/proc/self/net`.
- **Keys:** only a fingerprint of each key is stored. A key can chat but cannot change or stop anything. The log records who used it and when, never what was written.
- **Without internet:** `engine setup --from FOLDER` takes the engine's files from a drive. The model files must already be in the folder given with `--models`.
- **Versions:** Strata's version and the fingerprint of its program are fixed in the code. A changed download is refused.
- **Files:** everything is in `/var/lib/dollhouse-engine` for root and in `~/.local/share/dollhouse-engine` otherwise. `ENGINE_HOME` changes that.

## What is tested

The tests use made-up computers and a stand-in for Strata. The computers are written from the documented formats, not captured from real machines.

| Tested here | Not tested |
| --- | --- |
| The check and choice on 28 made-up computers, from a small laptop to servers with several cards | The check on any computer with a graphics card |
| Setup, change, failed change, undo, start, stop, keys and the address, with the stand-in | Installing and running the real Strata, on any card |
| Refusing a changed or unsafe download | Download sizes, speed, and whether a model really fits |
| Encryption, from the same computer | Connecting from another computer, and Fyia |
| | `--from` a drive, splitting a model across cards, DGX Spark, AMD and Intel cards |

## Not built yet

- Starting with Linux, and running engines under a limited account. For now, run it as a normal user rather than root.
- Tuning, updating, the other four engines, one copy per card, limits per user, and the web page.

## Where things are

| Folder | What is in it |
| --- | --- |
| `internal/machine` | Reads the cards, driver, processor, memory and disk |
| `internal/choose` | Kinds of cards, the order of engines for each, and the choice |
| `internal/adapter` | The one shape every engine is given, and Strata's adapter |
| `internal/gateway` | The shared address, keys and encryption |
| `internal/state` | What is remembered between commands |
| `internal/cli` | The commands |

To add an engine, write an adapter in `internal/adapter` and add it to the list in `internal/cli/cli.go`. Its place in the order is already in `internal/choose/families.go`.
