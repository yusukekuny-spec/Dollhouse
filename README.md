<p align="center"><img src="docs/saya-banner.svg" width="100%" alt="Saya · Local AI for Linux"></p>

<p align="center"><b>Plan a game, run local AI and share approved work with your own tools.</b></p>

<p align="center">0.11.2 preview · Linux x86-64 · CachyOS and AppImage</p>

<p align="center">
  <a href="https://github.com/yusukekuny-spec/Saya/releases">Downloads</a> ·
  <a href="#get-started">Get started</a> ·
  <a href="#develop-a-game">Manager</a> ·
  <a href="docs/MODULES.md">Add a module</a> ·
  <a href="docs/TECHNICAL.md">Technical guide</a>
</p>

## Why Saya?

| Plan a project | Start with a game idea and turn it into a brief, tasks and review decisions. |
| --- | --- |
| **Manager** | Keep milestones, exclusions and decisions together. |
| **Piya** | Answer the essentials with buttons, add pictures, leave details for later, or export a developer prompt. |
| **Developer** | Draft tasks and dependencies, approve dispatch and check evidence. |
| **Module Workshop** | Register a worker or export a starter kit without installing executable code. |

### Local inference

| What you want to do | How Saya helps |
| --- | --- |
| Pick a model that fits | Saya checks your GPU, driver, free graphics memory and RAM before recommending a model and engine. |
| Use a model you already have | Point Saya to your GGUF or Basalt files and keep them where they are. |
| Share one model across apps | Give each app its own key for the OpenAI-compatible chat API. |
| Leave room for other work | Connected apps can request a temporary share of GPU or system memory. |

## Get started

Quit any running copy of Saya before installing. If an older Saya still runs when you open the new one, the older one opens and Saya says so. Choose one format. Both use the same data folder.

### CachyOS

[**Download Saya for CachyOS**](https://github.com/yusukekuny-spec/Saya/releases/download/v0.11.2/saya-cachyos-0.11.2-1-x86_64.pkg.tar.zst) · Recommended

Save it to Downloads, then run this command and open **Saya** from the applications menu.

```bash
sudo pacman -U ~/Downloads/saya-cachyos-0.11.2-1-x86_64.pkg.tar.zst
```

<details>
<summary>Install directly from Bash with SHA-256 verification</summary>

Paste this block into Bash to download the package, verify its checksum, install desktop dependencies and open Saya. Next time, launch **Saya** from the applications menu.

```bash
(
  set -e
  work=$(mktemp -d)
  trap 'rm -rf "$work"' EXIT
  cd "$work"
  pkg=saya-cachyos-0.11.2-1-x86_64.pkg.tar.zst
  from=https://github.com/yusukekuny-spec/Saya/releases/download/v0.11.2
  curl -fLO "$from/$pkg" -O "$from/SHA256SUMS"
  sha256sum -c --ignore-missing SHA256SUMS
  sudo pacman -U "./$pkg"
) && /usr/bin/saya
```

</details>

<details>
<summary>Older shortcuts, automatic startup and removal</summary>

**Upgrading from a Chromium shortcut?** Choose **Quit Saya**, then unpin the old shortcut. After installation, launch `/usr/bin/saya` and pin the new window. If the menu shows Saya twice, or still opens an older Saya that you once downloaded, open `/usr/bin/saya` and choose **Remove it** on **Home**. Saya 0.11.0 and older do not offer that: quit Saya and remove the copy yourself with `rm -f ~/.local/bin/saya ~/.local/share/applications/io.github.yusukekuny_spec.Saya.desktop ~/.local/share/applications/saya.desktop`. Your models and settings stay either way. The packaged menu entry then opens `/usr/bin/saya`.

To run at login, quit Saya and run `systemctl --user enable --now saya.service`. To remove the package, stop and disable the service if enabled, then run `sudo pacman -R saya-cachyos`.

</details>

### AppImage

[Download the AppImage](https://github.com/yusukekuny-spec/Saya/releases/download/v0.11.2/Saya-0.11.2-x86_64.AppImage)

In your file manager, open **Properties → Permissions**, allow execution, then double-click Saya.

Requires Python 3, PyGObject, GTK 4 and WebKitGTK 6.0 for its own window. Without them, Saya opens in your web browser instead.

<details>
<summary>Verify and run from a terminal, or troubleshoot startup</summary>

From the download folder, run the following in Bash.

```bash
curl -fLO https://github.com/yusukekuny-spec/Saya/releases/download/v0.11.2/SHA256SUMS &&
sha256sum -c --ignore-missing SHA256SUMS &&
chmod +x Saya-0.11.2-x86_64.AppImage &&
./Saya-0.11.2-x86_64.AppImage
```

If FUSE is unavailable, run `./Saya-0.11.2-x86_64.AppImage --appimage-extract-and-run`.



On CachyOS install them with `sudo pacman -S --needed python-gobject gtk4 webkitgtk-6.0`. The native package handles these dependencies automatically.

</details>

### Your first chat

1. Review the suggested model, engine and download size. Engines and weights are downloaded during setup. Caldera comes ready-made for the Radeon RX 7900 and RX 6800/6900 families (gfx1100 and gfx1030). For other Radeon cards Saya builds it on your computer, which needs Git and a C++ compiler and can take up to an hour.
2. Choose **Set everything up**. If interrupted, reopen Saya to resume. Already have weights? Go to **Settings → Advanced → More folders with models** and add one folder per line.
3. Open **Chat** and ask a question.

### Newer engines

When a newer Caldera, Basalt, Strata or llama.cpp is known, Saya offers it on **Home**. **Test and update** installs it beside the one you have, asks both the same questions with your own model and measures both. Saya switches only when the answers are as good and a typical job takes at most 15% longer. **Settings → Advanced → Engines** shows the versions and has **Go back**. There you can also let Saya do this by itself, or stop it from looking. To find newer versions it reads a [public list](internal/pin/engines.json) once a day and sends nothing about you.

### KDE Plasma system tray

- **Close (×)** hides the desktop window once the tray icon registers. Your model stays loaded.
- **Click the Saya icon** to hide or restore the window. You can also launch Saya again to bring the window back.
- **Right-click** for **Show Saya**, **Hide to tray** or **Quit Saya**. Quitting stops running models and modules started by Saya. From a terminal, use `/usr/bin/saya quit` on CachyOS.
- If the icon is in the tray overflow, open Plasma’s system tray settings and set Saya to **Always shown**.

Without a registered tray, closing a desktop session requests shutdown. A separately started `saya serve` session stays headless until you explicitly quit.

> **Preview status** · Verify GPU, desktop and specialist behavior on your machine before production use. The [Radeon engine recommendations](docs/TECHNICAL.md#models-and-hardware) are defaults awaiting hardware verification.

## Develop a game

1. Open **Manager** and choose **New game**. It opens as a full page, and Saya saves while you work.
2. Answer the **Essentials**: 14 short questions in five steps, most with buttons to pick from. Add **Pictures and sources** to show what you mean. That is enough for a brief.
3. **More questions** holds 90 details for later, sorted by when they matter. Leave out topics your game does not have. [Why these questions?](docs/INTERVIEW.md)
4. In **Tasks**, draft tasks from milestones or preview a plan from a local model. Check the proposed target and exactly what you want to share. Each task remembers its milestone, so drafting from milestones again drafts only the milestones that have no open or accepted tasks yet.
5. Open **Module Workshop** to add a worker. Return to the task, choose **Approve and send**, then refresh for evidence. Accept it, request changes or draft a separate QA review.

[Follow the first worker walkthrough](docs/MODULES.md) · [Read the readiness review](docs/READINESS.md)

**What runs today?** The bundled Python client supports Fyia scene inspection and scene editing in the open Godot editor, Misa image input and Sadi clip input when those tools are installed. Caro uses manual handoffs. You control execution and review.

## Diagnose a problem

**Report a problem → Save report** writes a ZIP on your computer. Inspect it before sharing. **Startup checks** shows recent final replies locally. To change a model’s engine, stop it and open **Models → Engine**. Select Automatic to allow fallback.

## Connect an application

Saya calls connected apps **modules**. Open the app’s module tab, choose **Make a key**, and save it immediately. Saya shows it once.

| App setting | Enter |
| --- | --- |
| Base URL | The **Address** on the module tab, usually `http://127.0.0.1:8411/v1` |
| API key | The key you just created |
| Model | `auto` to follow Saya’s selection. A name that Saya does not have means the same. |

[Try a chat request](docs/TECHNICAL.md#connect-an-application) · [Run without a desktop](docs/TECHNICAL.md#run-without-a-desktop) · [Troubleshooting](docs/TECHNICAL.md#troubleshooting) · [Build from source](docs/TECHNICAL.md#build-from-source)

## Licence

Copyright © 2026-2027 yusukekuny-spec

Saya is free software under the [GNU Affero General Public License, version 3](LICENSE) only (`AGPL-3.0-only`). You may use, change and share it. If you share it, or let others use a changed version over a network, you must offer them the source code under the same licence. It comes without any warranty.

The engines, the font and the AI models are made by others and keep [their own licences](THIRD-PARTY.md).
