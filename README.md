<p align="center"><img src="docs/saya-banner.svg" width="100%" alt="Saya · Local AI for Linux"></p>

<p align="center"><b>Run a model on your PC. Chat in Saya’s GTK desktop window or connect your apps to the same model.</b></p>

<p align="center">0.6.0 preview · Linux x86-64 · CachyOS and AppImage</p>

<p align="center">
  <a href="https://github.com/yusukekuny-spec/Saya/releases">Downloads</a> ·
  <a href="#get-started">Get started</a> ·
  <a href="#develop-a-game">Manager</a> ·
  <a href="#connect-an-application">Connect an app</a> ·
  <a href="docs/TECHNICAL.md">Technical guide</a>
</p>

## Why Saya?

| What you want to do | How Saya helps |
| --- | --- |
| Pick a model that fits | Saya checks your GPU, driver, free graphics memory and RAM before recommending a model and engine. |
| Use a model you already have | Point Saya to your GGUF or Basalt files and keep them where they are. |
| Share one model across apps | Give each app its own key for the OpenAI-compatible chat API. |
| Leave room for other work | Connected apps can request a temporary share of GPU or system memory. |

## Get started

Quit any running copy of Saya before installing. Choose one format. Both use the same data folder.

### CachyOS

[**Download Saya for CachyOS**](https://github.com/yusukekuny-spec/Saya/releases/download/v0.6.0-rc.1/saya-cachyos-0.6.0-1-x86_64.pkg.tar.zst) · Recommended

Save it to Downloads, then run this command and open **Saya** from the applications menu.

```bash
sudo pacman -U ~/Downloads/saya-cachyos-0.6.0-1-x86_64.pkg.tar.zst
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
  pkg=saya-cachyos-0.6.0-1-x86_64.pkg.tar.zst
  curl -fL -o "$pkg" "https://github.com/yusukekuny-spec/Saya/releases/download/v0.6.0-rc.1/saya-cachyos-0.6.0-1-x86_64.pkg.tar.zst"
  curl -fL -o SHA256SUMS https://github.com/yusukekuny-spec/Saya/releases/download/v0.6.0-rc.1/SHA256SUMS
  sha256sum --ignore-missing -c SHA256SUMS
  sudo pacman -U "./$pkg"
) && /usr/bin/saya
```

</details>

<details>
<summary>Older shortcuts, automatic startup and removal</summary>

**Upgrading from a Chromium shortcut?** Choose **Quit Saya**, then unpin the old shortcut. After installation, launch `/usr/bin/saya` and pin the new window. If two menu entries appear, open the packaged one with `gtk-launch io.github.yusukekuny_spec.Saya`.

To run at login, quit Saya and run `systemctl --user enable --now saya.service`. To remove the package, stop and disable the service if enabled, then run `sudo pacman -R saya-cachyos`.

</details>

### AppImage

[Download the AppImage](https://github.com/yusukekuny-spec/Saya/releases/download/v0.6.0-rc.1/Saya-0.6.0-x86_64.AppImage)

In your file manager, open **Properties → Permissions**, allow execution, then double-click Saya.

Requires Python 3, PyGObject, GTK 4 and WebKitGTK 6.0.

<details>
<summary>Verify and run from a terminal, or troubleshoot startup</summary>

From the download folder, run the following in Bash.

```bash
curl -fL https://github.com/yusukekuny-spec/Saya/releases/download/v0.6.0-rc.1/SHA256SUMS | sha256sum --ignore-missing -c - &&
chmod +x Saya-0.6.0-x86_64.AppImage &&
./Saya-0.6.0-x86_64.AppImage
```

If FUSE is unavailable, run `./Saya-0.6.0-x86_64.AppImage --appimage-extract-and-run`.



On CachyOS install them with `sudo pacman -S --needed python-gobject gtk4 webkitgtk-6.0`. The native package handles these dependencies automatically.

</details>

### Your first chat

1. Review the suggested model, engine and download size. Both packages fetch engines and weights during setup. Caldera builds locally and needs Git and a C++ compiler.
2. Choose **Set everything up**. If interrupted, reopen Saya to resume. Already have weights? Go to **Settings → More folders with models** and add one folder per line.
3. Open **Chat** and ask a question.

### KDE Plasma system tray

- **Close (×)** hides the desktop window once the tray icon registers. Your model stays loaded.
- **Click the Saya icon** to hide or restore the window. You can also launch Saya again to bring the window back.
- **Right-click** for **Show Saya**, **Hide to tray** or **Quit Saya**. Quitting stops running models and modules started by Saya. From a terminal, use `/usr/bin/saya quit` on CachyOS.
- If the icon is in the tray overflow, open Plasma’s system tray settings and set Saya to **Always shown**.

Without a registered tray, closing a desktop session requests shutdown. A separately started `saya serve` session stays headless until you explicitly quit.

> **Preview status** · These packages have not been runtime-tested. The [Radeon engine recommendations](docs/TECHNICAL.md#models-and-hardware) are defaults awaiting hardware verification.

## Develop a game

Open **Manager → Develop a game**. Start with a title, describe the player’s goal and choose what belongs in the first playable build. Save your work before leaving. Manager can resume the most recently saved active project, archive a project or restore it.

Use **Copy brief** for a Markdown handoff. **Review** sends the draft to a local model you select. Review suggestions remain separate from your decisions. Milestone owners are labels. Automated interviews and game production are planned for later releases.

## Diagnose a problem

**Report a problem → Save report** writes a ZIP on your computer. Inspect it before sharing. **Startup checks** shows recent final replies locally. To change a model’s engine, stop it and open **Models → Engine**. Select Automatic to allow fallback.

## Connect an application

Saya calls connected apps **modules**. Open the app’s module tab, choose **Make a key**, and save it immediately. Saya shows it once.

| App setting | Enter |
| --- | --- |
| Base URL | The **Address** on the module tab, usually `http://127.0.0.1:8411/v1` |
| API key | The key you just created |
| Model | `auto` to follow Saya’s selection |

[Try a chat request](docs/TECHNICAL.md#connect-an-application) · [Run without a desktop](docs/TECHNICAL.md#run-without-a-desktop) · [Troubleshooting](docs/TECHNICAL.md#troubleshooting) · [Build from source](docs/TECHNICAL.md#build-from-source)
