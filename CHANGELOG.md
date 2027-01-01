# Changelog

## v1.7.3

**Downloading and using the latest version is strongly recommended.** Newer releases include bug fixes and safety changes.

- Fixed: a silent installation with `/PROGRAMFILES` installed to the Desktop instead, and was not listed in Settings > Apps.
- Fixed: a silent installation to Program Files now stops with a message when it lacks administrator permission, instead of failing partway.
- Added: the README describes the silent installation options.

## v1.7.1

**Downloading and using the latest version is strongly recommended.** Newer releases include bug fixes and safety changes.

- Changed: opening Lumistar while it is already running now shows its panel. Before, nothing happened.
- Added: version information in the file properties of `Lumistar-Setup.exe`.
- Added: Settings > Apps shows the size of Lumistar and a link to the project.
- Added: the release build checks and tests the code before it publishes.
- Fixed: the README credits named an older Claude model, and the v1.7.0 notes had a punctuation error.

## v1.7.0

**Downloading and using the latest version is strongly recommended.** Newer releases include bug fixes and safety changes.

- Changed: the uninstaller removes everything: the program folder, the data folder, shortcuts and registry entries. The installer accepts only an empty folder, so no other files are lost.
- Changed: every installation includes `Uninstall.exe`.
- Changed: a muted microphone is set to level 0. On exit or shutdown the microphone is left unmuted at level 0. The communications microphone is included.
- Fixed: an empty outline appeared before the panel.
- Fixed: fast clicks on the tray icon were ignored.
- Changed: the credits line names Claude Sonnet 5.6.
- Updated: built with NSIS 3.13; the release build upgrades NSIS and MinGW to their latest versions.
- Fixed: a copy in Program Files could not be uninstalled, because the uninstaller did not ask for administrator permission.
- Security: the installer no longer gives the user write access to the program folder in Program Files.
- The installer no longer puts `README.txt` or `SHA256SUMS.txt` in the install folder.
- Fixed: the speaker mute button and Ctrl+Alt+M now switch the real device state.
- Fixed: a microphone plugged in after startup is muted.
- Fixed: quitting while Night is on restores the brightness.
- Fixed: a close request left the process running without a window.
- Fixed: a slider drag could stay active after the panel closed.
- Fixed: the display selection is reset when the selected display is unplugged.
- Fixed: a small icon handle leak on each theme change, and repeated audio errors in the log when there is no microphone.
- Fixed: the English help texts for the mute and microphone buttons described old behavior.
- Fixed: monitors could stop responding after sleep.
- Fixed: the laptop screen slider stayed broken until restart after one failed call.
- Fixed: Night brightness was not restored when Windows shut down.
- Fixed: a background refresh could undo the "Launch at startup" check box.
- Fixed: the tray menu did not always close when clicking elsewhere.
- Fixed: a long "Launch at startup" translation was cut off, and clicking near the Help button could switch the check box.
- Fixed: hard-to-read text and invisible icons in the two fading themes.
- Fixed: stray quotation marks around a help sentence in many languages.
- Fixed: a quick double press of the microphone button could leave the two microphone devices out of step.
- Fixed: "Launch at startup" kept starting an old copy after Lumistar was moved or installed elsewhere.
- Removed: unused and duplicated code.
- Updated: Go 1.27.
- Removed: the settings migration from versions 1.1.3 and earlier, and the empty `go.sum` file.

## v1.6.3

Changes since v1.5.10. Earlier releases v1.5.4 to v1.6.2 were removed from GitHub, so their changes are listed here.

- Icons: the outline strokes are thinner again (pen width 1.0 instead of 1.5 times the scale), closer to the v1.4.5 look. Check the icons on Windows.
- Fixed: the GDI+ pen call passed its float width in the wrong register. Strokes are now filled outlines (`internal/geom`), with float coordinates in memory.
- Fixed: a hotkey registration failure reports the error of that call.
- Fixed: writes to `settings.txt` are serialized.
- Files: the program writes only inside `%USERPROFILE%\AppData\LocalLow\fuwifur\Lumistar`; every writer does nothing when that folder is unknown.
- Build: the CI step that locates `makensis` and `windres` no longer uses parenthesised cmd blocks.
- Build: program code is Go. `installer.nsi` is the only NSIS file. Resource source files (`app.rc`, `app.manifest`) and GitHub Actions YAML stay.

## v1.6.2

Changes since v1.5.10. v1.6.0 and v1.6.1 were tagged but never released (the first was built from the wrong commit, the second failed in CI), so their changes are listed here.

- Fixed: the GDI+ pen call passed its float width in the wrong register, so line widths could be wrong. Strokes are now filled outlines (`internal/geom`), with float coordinates in memory, so their widths are exact.
- Fixed: a hotkey registration failure reports the error of that call, instead of reading the Windows error later.
- Fixed: writes to `settings.txt` are serialized, so two saves cannot interleave.
- Fixed: the version shown in the program and in the resources is v1.6.2.
- Files: the program writes only inside `%USERPROFILE%\AppData\LocalLow\fuwifur\Lumistar`. The temp-folder fallback is removed, and every writer does nothing when that folder is unknown.
- Internal: outline geometry has unit tests (`go test ./internal/geom`).
- Removed the unused GDI+ pen, outline and error-code bindings.
- Build: fixed the CI step that locates `makensis` and `windres`; it failed on parenthesised cmd blocks.
- Build: program code is Go. `installer.nsi` is the only NSIS file and produces `Lumistar-Setup.exe`. Resource source files (`app.rc`, `app.manifest`) and GitHub Actions YAML stay, because they use their own formats.

- Fixed: the GDI+ pen call passed its float width in the wrong register, so line widths could be wrong. Strokes are now filled outlines (`internal/geom`), with float coordinates in memory, so their widths are exact.
- Fixed: a hotkey registration failure reports the error of that call, instead of reading the Windows error later, when it may already have changed.
- Fixed: writes to `settings.txt` are serialized, so two saves cannot interleave.
- Internal: the outline geometry has unit tests (`go test ./internal/geom`), which run on Linux and Windows.
- Removed the unused GDI+ pen, outline and error-code bindings.
- Build: the program code is Go. The installer script (`installer.nsi`) is the only NSIS file and produces `Lumistar-Setup.exe`. The resource source files (`app.rc`, `app.manifest`) and the GitHub Actions YAML files stay, because Windows resources and GitHub workflows use their own formats.

## v1.5.10

Changes since v1.5.9.

- The microphone is muted at startup, whatever its state was, and the microphone button shows muted from then on.
- The program never changes the microphone level, except to set it to 100 after the user unmutes it. The old lock that set the level to 0 is removed.
- Clicking the muted microphone button unmutes it and sets its level to 100. Clicking an open one mutes it.
- Muting the speakers mutes the microphone too, without changing its level.
- The microphone lock is no longer saved in `settings.txt`, because the microphone is always muted at startup.
- CI: the step that locates `makensis.exe` and `windres.exe` checks the usual install folders and PATH. It no longer searches all of Program Files, which took several minutes.

## v1.5.9

Changes since v1.5.4. v1.5.7 and v1.5.8 were tagged for CI fixes but never released, so their changes are listed here.

- Fixed: the Windows build could not find `makensis` on GitHub Actions, because Chocolatey does not add NSIS to PATH. The build tool now checks the environment variable, PATH, then the usual install folders.
- Removed the build step that printed the NSIS and MinGW versions, since it failed before the build started.
- CI: a step now locates `makensis.exe` and `windres.exe` after installation and passes their full paths to the build tool through the `MAKENSIS` and `WINDRES` environment variables. This no longer depends on PATH or on a guessed install folder.
- `*.zip` is ignored, so source archives are not committed by mistake.

- Build: `build.ps1`, `build.sh`, `pp.sh` and the Python icon generator were replaced by one Go build tool, `go run ./tools/build`. It compiles the resources, the program and the installer, and writes `SHA256SUMS.txt`.
- The Windows build no longer needs PowerShell, a shell or Python. Go is the main language; NSIS (installer script), GitHub Actions YAML and resource files remain because they have no Go equivalent.
- CodeQL analyzes Go and GitHub Actions only.
- Removed the stale `.gitignore` entry for Python cache files.
- The `windres` preprocessor wrapper was removed because `app.rc` has no `#include` lines.
- Fixed: the speaker volume is set with the device volume steps (integer COM calls only). The old call passed a float as an integer argument, which can set the wrong level on x64 Windows.
- Fixed: the theme and language values are guarded by a lock, because the settings writer runs on other threads.

## v1.5.4

Changes since v1.4.5.

- Microphone privacy lock: the microphone button mutes the microphone and sets its level to 0 at once. Pressing it again unmutes it and sets the level to 100.
- While Lumistar runs, the microphone is checked every second. If something else unmutes it or raises its level, Lumistar mutes it and sets it to 0 again.
- The microphone lock is saved in `settings.txt` and applied again after a restart. It works only while Lumistar runs.
- Muting the speakers also locks the microphone. Unmuting the speakers does not unmute the microphone; press the microphone button to unmute it.
- The speaker mute button otherwise works as in v1.4.5 and does not change the speaker volume.
- Fixed: the panel now shows the real microphone state after every mute change. Before, it could show the old state until the next refresh, which made the microphone button need two clicks.
- Diagnostics: `events.log` records starts, button presses, shortcuts, lock changes and audio errors, with time and error codes. Repeated messages are written at most once a minute.
- Diagnostics: `diagnostics.txt` is rewritten at each start with the Windows version, the Go version and the folders.
- Diagnostics: `crash.log` includes the last 80 events before the error.
- A keyboard shortcut that another program already uses is logged instead of failing silently.
- Removed unused code: an unused parameter of the settings writer.
- Hardening: settings and data-file write errors are logged instead of ignored.
- Hardening: the data folder comes from the user's home folder, with a fallback if it is unavailable.
- Hardening: a missing Windows function is logged instead of silently treated as success.
- Hardening: the microphone state in the panel is kept when a read fails.

## v1.4.5

Changes since v1.4.2. This release also contains the unpublished v1.4.3 and v1.4.4 changes.

- The microphone button only mutes the default microphone. It no longer sets the microphone level to 0, so there is no level to restore when you unmute.
- The microphone lock is unchanged: while Lumistar holds the microphone muted, a 1.5-second guard mutes it again if Windows or another program unmutes it. Only the microphone button unlocks it.
- The `miclevel` setting is no longer written. Existing `miclevel` lines are ignored.
- Corrected the English in the changelog, the README, the other documents and the interface help text.
- The README now describes keyboard navigation, global hotkeys, the display selector and the microphone lock.
- Removed unused code: one unused constant, one unused function pointer and two unused interface texts.

## v1.4.2

Changes since v1.4.1.

- The display selector (`All`, `1`, `2`, and so on) moved to the left, under the brightness sliders, and is smaller. It is shown for one display too.

## v1.4.1

Changes since v1.3.2.

- Keyboard navigation in the panel: Tab and Shift+Tab (or Up and Down) move between controls, Left and Right move a slider by 5, and Enter or Space presses a button, checkbox or link. A focus ring appears only while you use the keyboard.
- Global hotkeys: Ctrl+Alt+Up and Ctrl+Alt+Down change the brightness by 10, and Ctrl+Alt+M mutes or unmutes the speakers. A key combination that another program already uses is skipped.
- Display selector: when there is more than one display, the brightness card shows All, 1, 2, and so on. The 10 to 100 presets and the hotkeys change the selected display.
- Microphone button: pressing it mutes the default microphone and sets its level to 0. The microphone stays muted until you press the button again. While it is locked, Lumistar mutes it again within 1.5 seconds if Windows or another program unmutes it or raises the level. The level before the lock is saved in `settings.txt` (`miclevel`).
- Mouse clicks and keyboard presses use one shared function for buttons, checkboxes and links.
- Security review: link targets are fixed constants, the startup entry path is quoted, and no network or process calls were added.

## v1.3.2

Changes since v1.2.4.

- Built-in brightness: the WMI check runs once per start on every PC. The failure lines in `brightness.log` are written only on a PC with a battery, so desktops never get that file.
- Uninstall keeps the data folder `%USERPROFILE%\AppData\LocalLow\fuwifur\Lumistar`. The installed README and the data folder README say so.
- Minority languages of Russia and the Caucasus without a reliable translation show Russian instead of English.
- `SECURITY.md` documents that the program reads its own `Lumistar.exe` to write `SHA256SUMS.txt`.
- `HANDOFF.md` corrected: Windows 10 and 11 only, a single Build section, the open laptop brightness issue, and the current data folder list.
- The data folder README now describes `settings.txt` correctly.
- `.gitignore` keeps `__pycache__/` out of the repository.

## v1.2.4

Final consistency pass before the release. Checked: version numbers in every source file and document, the installer script and manifest, the data folder description in the handoff, the Go and NSIS static checks, and the package contents.

- Version numbers aligned everywhere (program, resources, manifest, installer, README and handoff).
- `HANDOFF.md`: the data folder list matches what the program writes. The tag note no longer names one fixed version.
- The package no longer includes Python cache files.

## v1.2.1

Changes since v1.1.9.

- Every start writes these files to the data folder: `settings.txt` (only when missing), `SHA256SUMS.txt` (checksum of the running `Lumistar.exe`), `README.txt` (what each file is), `version.txt`, `install-path.txt`, `last-start.txt`, and one line in `lumistar.log` per start.
- `lumistar.log` moves its older part to `lumistar.log.old` when it passes about 1 MB.
- The installed folder and the data folder both contain `README.txt` and `SHA256SUMS.txt`.
- Built-in panel check on desktops without a battery: no WMI query and no `brightness.log` entry (from the unpublished 1.1.6 build).
- The installer ships `SHA256SUMS.txt` (from the unpublished 1.1.7 build). The build scripts write it before the installer is built.
- The installer texts show the current data folder, and the obsolete `settings.txt` delete is removed (from the unpublished 1.1.8 build).
- `.gitattributes` uses `eol=lf`. `pp.sh` was restored because `build.sh` uses it.

## v1.1.9

First published release since v1.1.5. It contains all changes from the unpublished v1.1.6 to v1.1.8 builds.

- Desktop PCs without a battery skip the built-in panel check: no WMI query and no `brightness.log` entry. Laptops keep the diagnostic log.
- The installer places `SHA256SUMS.txt` (the SHA-256 value of `Lumistar.exe`) in the program folder, next to `Lumistar.exe`. The release file lists both downloads.
- The build scripts write `SHA256SUMS.txt` before the installer is built. A failing NSIS build stops the script.
- The installer texts show the current data folder (`%USERPROFILE%\AppData\LocalLow\fuwifur\Lumistar`). The obsolete `settings.txt` delete is removed, and uninstall removes `SHA256SUMS.txt`.
- `.gitattributes` uses `eol=lf`, so Windows Git no longer reports unchanged files as modified.
- The unused helper `pp.sh` was removed, and comments were updated for the current data folder.

## v1.1.5

- Built-in panel check: a PC without a built-in panel (most desktops) is checked once per run. There are no repeated WMI queries and no repeated `brightness.log` lines.
- Removed unused code.

## v1.1.4

Hardening and compatibility release. No new features.

- Supported systems: Windows 10 and Windows 11 only. The manifest declares only this family.
- Built with the newest stable Go on the release runner (`go-version: stable`). The `go.mod` language level is 1.22.
- Every Windows DLL is loaded from its full path in `%SystemRoot%\System32`. This blocks DLL search-order hijacking.
- A Win32 function that is missing on the running Windows returns 0 instead of crashing the program.
- Release files include `SHA256SUMS.txt`. The build logs the Go, NSIS and MinGW versions it used.
- Removed unused code.

## v1.1.3 (not published)

- Themes: Default, Light, Black Fading to White, White Fading to Black and Black Light. Each theme has its own tray icon and its own logo color in the panel.
- Fixed: White Fading to Black now fades from white at the top to black at the bottom.
- Black Fading to White and White Fading to Black are exact opposites (purple becomes white, and white becomes black).
- Default and Light keep the original purple star. The other themes use a star in their accent color.
- The release line is slightly smaller, still bright purple, and never changes with the theme.
- The version is shown under the title in a fixed bright purple.
- Languages: 96 in six pages, with English counted once. Page 2 holds the 16 most spoken Turkic languages (not Turkish or Azerbaijani). Pages 3 and 4 hold Persian, Kurdish, Greek and Caucasian languages. Pages 5 and 6 hold the remaining most spoken languages.
- Help: the microphone text describes the red button, the theme row is updated, and the language count reads 96.
- Built-in laptop brightness: diagnostics are written to `brightness.log` in the data folder.
- Data location: settings and logs moved to `%USERPROFILE%\AppData\LocalLow\fuwifur\Lumistar`. Existing settings are copied on the first start.
- The version information and manifest show 1.1.3.
- Compatibility: supported on Windows 10 and Windows 11 only. Built with the newest stable Go on the release runner.
- A missing Win32 function returns 0 instead of crashing the program.
- Security: every Windows DLL is loaded by its full path in `%SystemRoot%\System32`, so a DLL placed next to the program is never loaded.
- Removed unused code (the old header icon path).
- Release files now include `SHA256SUMS.txt`.

## v1.0.0

First public release: tray flyout, brightness (DDC/CI), volume and mute, microphone mute, Night, Stay awake, Screen off, Lock, Help, 64 languages, light and dark themes, startup entry, and an installer with a choice of location.
