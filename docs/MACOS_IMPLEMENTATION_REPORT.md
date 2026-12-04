# macOS Support Implementation Report

This report summarizes the macOS support added to kcd, how Linux desktop
commands map to macOS tools, the system dependencies involved, and the current
feature limits. The implementation keeps `CGO_ENABLED=0`. The native SFTP
backend uses the Go SSH/SFTP and WebDAV modules approved for that implementation.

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
| SFTP mounts | Native WebDAV backend plus selectable SSHFS backend | A read-only mount and browse succeeded with an iTel RS4 without macFUSE or SSHFS. Writes remain opt-in pending device testing. |
| Remote mouse and keyboard | Native Core Graphics backend implemented | Native input is CGO-free and does not require an external pointer utility. The user confirmed pointer movement and clicks; scroll, keyboard, and Retina alignment still need live checks. |
| Presenter | Native Core Graphics pointer backend implemented | Finder bounds query remains via osascript. The user confirmed pointer movement; Retina alignment still needs live verification. |
| Lock | macOS sleep-and-lock request implemented | `pmset displaysleepnow` has not been run during implementation. Locking depends on the user's immediate-password-after-sleep setting; unlock and lock-state queries are unsupported. |
| Apple Music.app control and call pause/resume | Native JavaScript for Automation backend implemented | Fake-runner tests cover state parsing, action routing, and call pause/resume; live automation permission and phone control have not been verified. Other Mac players remain unsupported. |
| Digitizer | Unsupported | The current plugin relies on Linux `uinput`; a virtual tablet device is not provided by the macOS pointer backend. |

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
| Lock the Mac | `loginctl lock-session` | `pmset displaysleepnow` | Only locks when macOS requires a password immediately after sleep; state queries return the unknown fallback `false`, and remote unlock is unsupported. |
| Detect and release SFTP mounts | `/proc/mounts`, `/proc/<pid>/cmdline`, `fusermount` | Native WebDAV through NetFS, `unix.Getfsstat`, `umount`, then guarded `diskutil unmount force` | Default `auto` backend needs no driver; optional SSHFS still requires macFUSE. Linux continues to use `/proc` and `fusermount`. |
| Remote mouse and keyboard | `uinput`, `xdotool`, or `ydotool` | Native Core Graphics events on macOS | Requires Device Control and Data Access permission for the process running kcd. Native input avoids per-event subprocess launches and supports scroll and middle-click. |
| Presenter cursor | `xdpyinfo`/`wlr-randr` and `ydotool`/`xdotool` | `osascript` reads Finder desktop bounds; Core Graphics posts the cursor event | Uses the desktop bounds directly, including the desktop origin; no Retina multiplier is applied. Visual coordinate alignment still needs live testing. |
| Runtime socket directory | `/run/user/<uid>` or `XDG_RUNTIME_DIR` | `~/Library/Caches/kcd-run` when XDG is unset | `XDG_RUNTIME_DIR` still takes precedence. Socket paths are checked against the Darwin limit before bind. |
| Daemon startup | systemd user service/socket | per-user LaunchAgent via `launchctl` | Installer places the plist in `~/Library/LaunchAgents`; logs go under `~/Library/Logs/kcd`. |

## Tools and drivers

Milestone A uses macOS-provided command-line tools: `open`, `osascript`,
`pbcopy`, `pbpaste`, `pmset`, and `afplay`. The doctor checks the required
tools `osascript`, `pbcopy`, `pbpaste`, and `afplay`; it checks for `sshfs`
only when the optional SSHFS backend is selected.

No third-party driver or kernel extension is installed on this Mac. Native
SFTP mounting and browsing were exercised with a live phone. Writable transfers
and large-file behavior remain unverified on-device. Remote mouse and keyboard
input uses native Core Graphics events and requires Device Control and Data
Access permission. These permissions are managed by the Mac user; kcd does not
install drivers or grant permissions itself.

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
- MPRIS remains registered so kcd can control phone media. The phone can also
  control Apple Music.app via AppleScript after macOS grants Automation
  permission. Music call pause/resume uses the telephony events; other players
  remain unsupported, and the live Apple Music path remains unverified.
- SFTP uses native WebDAV by default on macOS; writable mode and large-file transfers still need live verification.
- The earlier cliclick backend handled movement, left/right clicks, drag,
  typing, modifiers, and mapped special keys. The current candidate uses native
  Core Graphics. Native live input and Retina alignment need verification. The
  last working cliclick implementation is preserved in commit `9bb953d`.
  See [MACOS_SUPPORT.md](MACOS_SUPPORT.md).

