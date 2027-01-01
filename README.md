<p align="center">
  <img src="docs/logo.png" width="128" alt="Lumistar logo">
</p>

<h1 align="center">Lumistar</h1>

<p align="center">
  <b>A mini tray control center for Windows.</b><br>
  Brightness, volume, microphone, themes, Night, Stay awake and Screen off in one small panel.
</p>

<p align="center">
  <a href="https://github.com/fuwifur/lumistar-tray/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/fuwifur/lumistar-tray"></a>
  <a href="https://github.com/fuwifur/lumistar-tray/releases"><img alt="Downloads" src="https://img.shields.io/github/downloads/fuwifur/lumistar-tray/total"></a>
  <img alt="License" src="https://img.shields.io/badge/license-MIT-blue">
  <img alt="Platform" src="https://img.shields.io/badge/platform-Windows%2010%20%7C%2011-0078D6">
  <img alt="Language" src="https://img.shields.io/badge/built%20with-Go-00ADD8">
</p>

**Current version: v1.7.3**

> **Downloading and using the latest version is strongly recommended.** Newer releases include bug fixes and safety changes; see [CHANGELOG.md](CHANGELOG.md).

Lumistar is a lightweight alternative to [Twinkle Tray](https://github.com/xanderfrangos/twinkle-tray). It lives in the system tray, opens a small panel with one click, and stays out of your taskbar. It is written in Go with the standard library only, so the program is a single small `.exe`.

## Features

- **Brightness** for every display: one slider per screen and 10 to 100 preset buttons. A display selector (`All`, `1`, `2`, and so on) chooses which display the presets change. External monitors use DDC/CI. Laptop built-in panels use WMI.
- **Volume** with a master slider, 10 to 100 presets, and mute.
- **Microphone:** starts muted at level 0. The button mutes it and sets its level to 0, or unmutes it and sets its level to 100. When Lumistar closes, the microphone is left unmuted at level 0. To use it again, raise its level in **Settings > System > Sound**, or start Lumistar and press the button.
- **Speaker mute:** mutes the speakers and also mutes the microphone. Unmuting the speakers leaves the microphone muted until you press its button.
- **Keyboard navigation:** Tab and Shift+Tab (or Up and Down) move between controls, Left and Right change a slider, and Enter or Space presses a button.
- **Global hotkeys:** Ctrl+Alt+Up and Ctrl+Alt+Down change the brightness by 10, and Ctrl+Alt+M mutes or unmutes the speakers.
- **Themes:** Default, Light, Black Fading to White, White Fading to Black and Black Light. Each theme has its own tray icon, and the panel logo matches the tray icon.
- **Night:** dims every display to 20% in one click and restores your levels.
- **Stay awake**, **Screen off**, **Lock** and **Launch at startup**.
- **Quick links:** Sound settings (gear) and the Windows screenshot tool.
- **96 languages** in six pages, English included. The panel and the help page are partly translated. Missing text falls back to Russian or English.
- **Help page** that explains every control.

## Supported systems

- Windows 10 (version 22H2) and Windows 11.
- Older Windows versions and Wine are not supported.

## Installation

Download `Lumistar-Setup.exe` from the [Releases](https://github.com/fuwifur/lumistar-tray/releases/latest) page and run it. Or download `Lumistar.exe` for a copy that needs no installation.

The installer asks where to install Lumistar: Desktop (portable, default), Documents (portable), Program Files, AppData Local Programs (`%LOCALAPPDATA%\Programs\Lumistar`), or a folder of your choice. Choose an empty folder, because uninstalling deletes the whole folder. Standard installations appear in Settings > Apps and can be removed there.

Opening Lumistar while it is already running shows its panel.

### Silent installation

- `Lumistar-Setup.exe /S` installs to the Desktop as a portable copy, without any windows.
- `Lumistar-Setup.exe /S /PROGRAMFILES` installs to Program Files and lists Lumistar in Settings > Apps. It needs administrator permission: run it from a Command Prompt or PowerShell opened as administrator. Without that permission it stops with a message.

The installed folder contains only the program and `Uninstall.exe`. To check a download, run `Get-FileHash .\Lumistar.exe -Algorithm SHA256` and compare the result with `SHA256SUMS.txt` on the release page.

## Where your data lives

Lumistar keeps all its data in one folder. Each start writes `settings.txt`, `SHA256SUMS.txt` (checksum of the running program), `README.txt`, `version.txt`, `install-path.txt`, `last-start.txt`, `diagnostics.txt` and `lumistar.log`, and adds time-stamped lines to `events.log`. `brightness.log` (laptops only), and `crash.log` (after an error) appear only when needed. Nothing is sent anywhere:

```
C:\Users\<your name>\AppData\LocalLow\fuwifur\Lumistar
```

The uninstaller deletes this folder, together with the program folder and Lumistar's registry entries.

## Build from source (Windows 10 or 11)

1. Install [Go](https://go.dev) 1.27 or later, then run `choco install nsis mingw -y`. NSIS builds the installer. MinGW's `windres` embeds the icons, the version information and the manifest.
2. In the project folder, run `go run ./tools/build`.

The release build uses the newest stable Go (`go version` should show the current release). You get `Lumistar.exe` and `Lumistar-Setup.exe`. Every push of a `v*` tag runs the same build on GitHub Actions and attaches both files and `SHA256SUMS.txt` to the release. To check a download, run `Get-FileHash Lumistar-Setup.exe -Algorithm SHA256`.

## Known limitations

- External monitors need **DDC/CI** switched on in their own on-screen menu. Some monitors and docks do not support it.
- Laptop built-in panels use WMI. If the built-in slider does nothing on your laptop, send `brightness.log` from the data folder above.
- Windows does not offer per-app volume here. Lumistar changes the master volume of the default playback device, and the microphone button controls the default microphone and the default communications microphone.
- A global hotkey is ignored when another program already uses the same key combination.
- The microphone guard works only while Lumistar runs. On some microphones level 0 is quiet rather than silent, so check the input meter in Windows if this matters to you. If Lumistar is ended from Task Manager, the microphone stays as it was.
- Some translations are missing. The panel then shows Russian or English text.

## Antivirus and SmartScreen

Lumistar is not code-signed yet, so Windows SmartScreen may warn before the first run ("Windows protected your PC": More info > Run anyway). Lumistar does not inject keystrokes, hide command windows, run PowerShell or open network connections. [SECURITY.md](SECURITY.md) lists exactly what it does and does not do.

## Credits

- Made by [fuwifur](https://guns.lol/fuwifur) using Claude Sonnet 5.6 and Haiku 5.5. [Claude](https://claude.ai) is a trademark of Anthropic and is used here only as a link.
- Inspired by [Twinkle Tray](https://github.com/xanderfrangos/twinkle-tray) (MIT). Lumistar is not affiliated with it.
- Country flags from [flag-icons](https://github.com/lipis/flag-icons) (MIT).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Changes are listed in [CHANGELOG.md](CHANGELOG.md).

## License

[MIT](LICENSE) © 2026 fuwifur
