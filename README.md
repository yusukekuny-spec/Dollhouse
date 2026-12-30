<p align="center"><img src="docs/saya-banner.svg" width="100%" alt="Saya · Local AI for Linux"></p>

<p align="center"><b>Run a model on your PC. Chat in Saya’s GTK desktop window or connect your apps to the same model.</b></p>

<p align="center">0.4.4 preview · Linux x86-64 · CachyOS and AppImage</p>

<p align="center">
  <a href="https://github.com/yusukekuny-spec/Saya/releases">Downloads</a> ·
  <a href="#get-started">Get started</a> ·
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

Choose **one** [release package](https://github.com/yusukekuny-spec/Saya/releases). Quit any running copy of Saya first. From your download folder, verify your package with `sha256sum --ignore-missing -c SHA256SUMS` after downloading [SHA256SUMS](https://github.com/yusukekuny-spec/Saya/releases/download/v0.4.4-rc.1/SHA256SUMS).

### CachyOS

[Download the CachyOS package](https://github.com/yusukekuny-spec/Saya/releases/download/v0.4.4-rc.1/saya-cachyos-0.4.4-1-x86_64.pkg.tar.zst)

For a desktop menu entry and optional background service, install with pacman.

```bash
sudo pacman -U ./saya-cachyos-0.4.4-1-x86_64.pkg.tar.zst
/usr/bin/saya
```

To run at login, quit Saya and run `systemctl --user enable --now saya.service`. To remove the package, stop and disable the service if enabled, then run `sudo pacman -R saya-cachyos`.

### AppImage

Saya uses GTK 4 and an embedded WebKitGTK view. It never launches Chromium. The AppImage requires system Python 3, PyGObject, GTK 4 and WebKitGTK 6.0. On CachyOS install them with `sudo pacman -S --needed python-gobject gtk4 webkitgtk-6.0`. The native package handles these dependencies automatically.

[Download the AppImage](https://github.com/yusukekuny-spec/Saya/releases/download/v0.4.4-rc.1/Saya-0.4.4-x86_64.AppImage)

```bash
chmod +x Saya-0.4.4-x86_64.AppImage
./Saya-0.4.4-x86_64.AppImage
```

If FUSE is unavailable, run `./Saya-0.4.4-x86_64.AppImage --appimage-extract-and-run`.

### Your first chat

1. Review the suggested model, engine and download size. Both packages fetch engines and weights during setup. Caldera builds locally and needs Git and a C++ compiler.
2. Choose **Set everything up**. If interrupted, reopen Saya to resume. Already have weights? Go to **Settings → More folders with models** and add one folder per line.
3. Open **Chat** and ask a question. Closing the window keeps Saya running for your apps. Choose **Quit Saya** to stop it.

> **Preview status** · These packages have not been runtime-tested. The [Radeon engine recommendations](docs/TECHNICAL.md#models-and-hardware) are defaults awaiting hardware verification.

## Connect an application

Saya calls connected apps **modules**. Open the app’s module tab, choose **Make a key**, and save it immediately. Saya shows it once.

| App setting | Enter |
| --- | --- |
| Base URL | The **Address** on the module tab, usually `http://127.0.0.1:8411/v1` |
| API key | The key you just created |
| Model | `auto` to follow Saya’s selection |

[Try a chat request](docs/TECHNICAL.md#connect-an-application) · [Run without a desktop](docs/TECHNICAL.md#run-without-a-desktop) · [Troubleshooting](docs/TECHNICAL.md#troubleshooting) · [Build from source](docs/TECHNICAL.md#build-from-source)
