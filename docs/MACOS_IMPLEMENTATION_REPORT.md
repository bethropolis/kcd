# macOS Support Implementation Report

This report summarizes the macOS support added to kcd, how Linux desktop
commands map to macOS tools, the system dependencies involved, and the current
feature limits. The implementation keeps `CGO_ENABLED=0` and adds no Go module
dependencies.

## Platform and verification

- Built and run on macOS arm64 with Go 1.26.11. The project targets Go 1.26.
- Darwin arm64 and amd64 binaries cross-build; Linux amd64 still builds as a
  statically linked binary.
- Darwin unit tests, integration tests, vet, golangci-lint, and GoReleaser
  configuration validation passed. Detailed command results are in
  [MACOS_TESTING.md](MACOS_TESTING.md).
- The user has tested phone notification delivery successfully at least once.
  A later WhatsApp-specific test produced no `notification` watch event; that
  app-specific path is still being diagnosed.

## Current feature status

| Feature | Code status | What has been verified on this Mac |
|---|---|---|
| Pairing, discovery, ping, file sharing | Implemented | Daemon and phone testing are tracked separately in `MACOS_TESTING.md`; file sharing has not been confirmed in the latest user test. |
| Clipboard, notifications, volume, battery, ring | Implemented | Platform tests and local tool checks pass. The user confirmed a phone notification reached kcd at least once. |
| SFTP mounts | Darwin code implemented | Package tests and cross-compiles pass. A live mount is unverified because SSHFS and macFUSE are not installed. |
| Remote mouse and keyboard | Native Core Graphics backend implemented; cliclick fallback retained | Native input is CGO-free and requires Device Control and Data Access permission. Live verification is pending. |
| Presenter | Native Core Graphics pointer backend implemented; cliclick fallback retained | Finder bounds query remains via osascript. Real pointer movement and Retina alignment need live verification. |
| Lock | Not implemented for macOS | The current plugin uses Linux session-lock commands. |
| Digitizer and Mac media control | Unsupported | Digitizer relies on Linux `uinput`; Mac media control relies on a D-Bus media service. |

This status separates code and automated checks from device-level checks. A
passing build does not mean that a feature has been exercised with a phone or
with a required third-party driver.

## Linux-to-macOS command mapping

| Feature | Linux mechanism | macOS mechanism | macOS notes |
|---|---|---|---|
| Open received files and URLs | `xdg-open` | `open` | URL handling remains restricted to HTTP and HTTPS. Executable and installer file types remain blocked from automatic opening. |
| Show desktop notifications | `notify-send` or D-Bus | `osascript` with AppleScript `display notification` | Title and body are passed as separate argv values, not interpolated into AppleScript source. Notification close/replace is a no-op on macOS. |
| Read and write clipboard text | `wl-paste`/`wl-copy` or `xclip` | `pbpaste`/`pbcopy` | Clipboard writes set `LC_CTYPE=UTF-8`; clipboard watch polls once per second. Binary clipboard file packets are skipped. |
| Read/set system volume | `pactl` or `wpctl` | `osascript` volume settings | Handles devices that return AppleScript `missing value`. |
| Read local battery | Linux power-supply sysfs | `pmset -g batt` | A shared parser handles percentage and charging state. Desktops without an internal battery report no battery. |
| Ring the Mac | `paplay`, `play`, or `aplay` with a discovered sound file | `afplay /System/Library/Sounds/Ping.aiff` | Repeats within a bounded background context. |
| Detect and release SFTP mounts | `/proc/mounts`, `/proc/<pid>/cmdline`, `fusermount` | `unix.Getfsstat`, `ps -axo pid=,command= -ww`, `umount`, then guarded `diskutil unmount force` | Requires a compatible SSHFS package and macFUSE driver; no live mount has been tested yet. Linux continues to use `/proc` and `fusermount`. |
| Remote mouse and keyboard | `uinput`, `xdotool`, or `ydotool` | Native Core Graphics events by default; optional `cliclick` fallback | Requires Device Control and Data Access permission for the process running kcd. Native input avoids per-event subprocess launches and supports scroll and middle-click. |
| Presenter cursor | `xdpyinfo`/`wlr-randr` and `ydotool`/`xdotool` | `osascript` reads Finder desktop bounds; Core Graphics posts the cursor event; optional `cliclick` fallback | Uses the desktop bounds directly, including the desktop origin; no Retina multiplier is applied. Visual coordinate alignment still needs live testing. |
| Runtime socket directory | `/run/user/<uid>` or `XDG_RUNTIME_DIR` | `~/Library/Caches/kcd-run` when XDG is unset | `XDG_RUNTIME_DIR` still takes precedence. Socket paths are checked against the Darwin limit before bind. |
| Daemon startup | systemd user service/socket | per-user LaunchAgent via `launchctl` | Installer places the plist in `~/Library/LaunchAgents`; logs go under `~/Library/Logs/kcd`. |

## Tools and drivers

Milestone A uses macOS-provided command-line tools: `open`, `osascript`,
`pbcopy`, `pbpaste`, `pmset`, and `afplay`. The doctor checks the required
tools `osascript`, `pbcopy`, `pbpaste`, and `afplay`; it reports `sshfs` and
`cliclick` as optional because it is only needed when the fallback backend is selected.

No third-party driver or kernel extension is installed on this Mac. SFTP now
has Darwin-specific mount detection, SSHFS process lookup, and unmount handling
in code, but has not been exercised with a live mount. Testing that path
requires a compatible `sshfs` package and macFUSE. Remote mouse and keyboard
input uses native Core Graphics events and requires Device Control and Data
Access permission. `cliclick` remains available as a fallback. These
dependencies and permissions are managed by the Mac user; kcd does not install
drivers or grant permissions itself.

## Paths and install options

- Config: `~/.config/kcd/kcd.toml` unless XDG config is set.
- Certificate: `~/.config/kcd/cert.pem` and `key.pem`.
- Paired devices: `~/.local/state/kcd/devices.json` unless XDG state is set.
- Default downloads: `~/Downloads/kcd`; `download_dir` overrides it.
- IPC socket: `~/Library/Caches/kcd-run/kcd/kcd.sock` by default.
- Run from source: `CGO_ENABLED=0 go build -o bin/kcd ./cmd/kcd`, then
  `./bin/kcd daemon`.
- Optional LaunchAgent install: `scripts/install.sh`; remove it with
  `scripts/uninstall.sh`. The Homebrew cask installs the CLI without loading a
  LaunchAgent.

The installer copies `packaging/kcd.example.toml` only when the user's config
does not already exist. It does not overwrite existing settings.

## Implemented support and limits

- Pairing, discovery, reconnect, ping, and file sharing use the existing
  protocol and transport. Local Network permission may be needed.
- Clipboard support on macOS is text-only.
- Notifications show but cannot be closed or replaced through `osascript`.
- Volume, battery status, and ringing use the built-in macOS tools above.
- The digitizer plugin is not registered on macOS because it depends on Linux
  `uinput`.
- MPRIS remains registered so kcd can control phone media; controlling Mac
  media still requires a D-Bus media service and is unsupported here.
- SFTP has Darwin code but still needs live macFUSE/SSHFS verification.
- The earlier cliclick backend handled movement, left/right clicks, drag,
  typing, modifiers, and mapped special keys. The current candidate uses native
  Core Graphics by default and retains cliclick as a fallback. Native live
  input and Retina alignment need verification. See [MACOS_SUPPORT.md](MACOS_SUPPORT.md).

