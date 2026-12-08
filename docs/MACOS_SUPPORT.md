# macOS Support for kcd

**Status:** Core macOS support and native SFTP mounting are implemented. A
read-only mount was browsed on an iTel RS4 without macFUSE or SSHFS. Native
WebDAV write operations are implemented but remain opt-in pending broader
device testing. The menu bar client is maintained separately in the private
[`faw7an/kcdbar`](https://github.com/faw7an/kcdbar) repository; this document
covers the daemon only. Bluetooth on macOS is implemented but not yet validated
on native hardware or a real Android phone. See [MACOS_TESTING.md](MACOS_TESTING.md)
for daemon results.

## Rules

- Keep `CGO_ENABLED=0`.
- Linux behaviour must not change.
- Existing `kcd.toml`, `devices.json`, IPC and CLI flags must keep working.
- Never put phone-supplied text inside a script or shell string. Pass it as an argument or stdin.
- Follow `AGENTS.md` (plugins don't import each other, `Handle()` returns immediately).

## How to split code

Use `x_linux.go` and `x_darwin.go` for OS-specific functions. Go picks the file from the suffix.
For one-line differences, use `runtime.GOOS == "darwin"`.
If a Linux file loses its suffix-free name, rename its tests to match.

---

## Phase 1: Boot, pair, share

- [x] **Runtime dir** (`internal/config/config_store.go`, `DefaultRuntimeDir`)
  On macOS, if `XDG_RUNTIME_DIR` is empty, use `~/Library/Caches/kcd`. `/run/user/<uid>` does not exist there. Keep `instanceDir()`. Keep the socket path short (macOS limit is about 104 bytes).
- [x] **Opener**: use `open` instead of `xdg-open` in:
  - `internal/config/plugins.go` (two defaults)
  - `internal/plugins/share/handle.go` (including the hardcoded URL call; keep the `isOpenableURL` check)
  - `internal/plugins/sftp/mount.go` (`autoOpen` fallback)
- [x] **Doctor** (`internal/doctor/doctor.go`): per-OS tools; the default native SFTP backend has no extra macOS dependency, and SSHFS is checked only when explicitly selected.

**Done when:** `kcd daemon` starts, `kcd doctor` runs, and discovery, pairing, ping and file transfer work both ways. Allow "Local Network" access if macOS asks.

## Phase 2: Desktop features

- [x] **Clipboard set** (`internal/desktop/clipboard/set.go`): pipe text into `pbcopy`.
- [x] **Clipboard read/receive** (`internal/plugins/clipboard`): `pbpaste` reads and `pbcopy` writes text; binary clipboard file packets are skipped.
- [x] **Clipboard watch** (`cmd/kcd/cli_clipboard.go`): macOS polls `pbpaste` every 1s and pushes changes.
- [x] **Notifications** (`internal/plugins/notification/desktop.go`):
  ```
  osascript -e 'on run argv' -e 'display notification (item 2 of argv) with title (item 1 of argv)' -e 'end run' -- TITLE TEXT
  ```
  Closing and replacing popups is not supported this way; make it a no-op. Test a title starting with `-`.
- [x] **Volume** (`internal/desktop/audio/backend.go`): add an `osascript` backend.
  - Read: `output volume of (get volume settings)`, `output muted of (get volume settings)`
  - Set: `set volume output volume 50`, `set volume output muted true`
  - Handle `missing value` (some output devices have no volume control).
- [x] **Battery** (`internal/plugins/battery`): split by OS and parse `pmset -g batt`; no battery returns `errNoBattery`.
- [x] **Ring this computer** (`internal/plugins/findthisdevice`): play `/System/Library/Sounds/Ping.aiff` with `afplay` for about 10 seconds.

**Done when:** each feature works with a real phone.

## Phase 3: Harder features

- [x] **SFTP** (`internal/plugins/sftp`): on macOS, the Go SSH/SFTP client
  serves a loopback WebDAV share mounted by the built-in NetFS framework. It
  uses a random per-mount credential, host validation, and a read-only default.
  `[sftp] backend = "auto"` selects this path; `backend = "sshfs"` retains the
  optional legacy SSHFS path for installations that need it.
  Uploads stage to a sibling file; overwrite requires atomic POSIX rename so a
  failed transfer preserves the original. macFUSE and SSHFS are not required.
  A real read-only mount and browse succeeded on an iTel RS4. Writable phone
  operations still need manual device testing before changing the default.
  The phone SSH host key is pinned per paired device in
  `$XDG_STATE_HOME/kcd/sftp_host_keys.json`; later mounts and reconnects reject
  a different key, and an explicit unpair removes the pin. Native mounts do not
  resume after a daemon restart: startup cleanup releases kcd-owned WebDAV
  mounts and reports any that remain. Disconnect and unpair release the mount
  and its WebDAV/SSH resources. Large transfers, restart recovery, disconnect
  cleanup, and writable mode still need live device verification.
- [x] **Mouse and keyboard code** (`internal/plugins/mousepad`): the native Core Graphics backend handles movement, clicks, scrolling, dragging, typing, modifiers, and supported special keys without an installed input tool. The user confirmed pointer movement, clicks, and Presenter movement; scroll, keyboard, and Retina alignment still need live checks.
- Later idea: map three- and four-finger horizontal swipes to Space switching. KDE Connect's Android client currently reports multi-finger movement as scrolling without finger count, so this would require an Android app change and custom build; keep the current touch behavior simple for users.
- [x] **Presenter code** (`internal/plugins/presenter`): screen bounds come from Finder via `osascript`; absolute movement uses native Core Graphics events. The user confirmed pointer movement; Retina alignment still needs live verification.
- [x] **Lock** (`internal/plugins/lockdevice`): `pmset displaysleepnow` sleeps the display and locks only when macOS is configured to require a password immediately. Remote unlock is unsupported; state reports `false` because macOS state is not queried. The command has not been run during implementation. The stock Android app has no Lock plugin, so testing requires a paired desktop peer that sends a lock request.

## Partial support and unsupported features

| Feature | Action on macOS |
|---|---|
| Controlling Mac media from the phone | A running Apple Music.app is exposed through JavaScript for Automation. macOS Automation permission is required; live permission and phone-control checks remain pending. Other players are not supported. |
| Pause media on call | Apple Music.app pause/resume is implemented for telephony events when `[plugins].pausemusic = true`; live event handling and Automation permission remain unverified. |
| Digitizer | Unsupported. The plugin requires a virtual tablet device; the native pointer backend does not create one. |
| Run commands, hooks | Supported by the existing command and hook backends. Commands configured for Linux-only tools will not work on macOS. |

### Bluetooth on macOS

The macOS IOBluetooth backend is implemented, but it has **not** been validated
on native hardware or against a real Android phone. Enabling the transport does
not make it a verified feature: run the
[macOS Bluetooth test matrix](../review/macos-bluetooth-transport/MACOS_TEST_MATRIX.md)
and record the results before relying on it. Until that evidence exists, keep
LAN enabled as the fallback. LAN discovery, pairing, and notifications are
unaffected by a missing, denied, or unsupported Bluetooth backend.

The supported Bluetooth peer scope is **Android only**. Do not assume other KDE
Connect clients work over RFCOMM.

**Enabling.** On a fresh install the daemon creates `kcd.toml` with defaults on
first start; `kcd config init` does the same explicitly and never rewrites an
existing file. Use `kcd bluetooth enable` (or `kcd bluetooth disable`) instead
of editing TOML. The command writes `bluetooth.enabled` through the running
daemon, or directly to `kcd.toml.d/90-bluetooth.toml` when the daemon is
stopped, then prints a restart reminder. Restart the LaunchAgent to apply the
change. The manual equivalent is `[bluetooth] enabled = true`.

**OS bond vs KCD pairing.** These are separate trust steps, and Bluetooth needs
both. The OS bond is the Bluetooth-level pairing managed by macOS (System
Settings → Bluetooth) or Linux (`bluetoothctl`); it encrypts the link and lets
RFCOMM open, and kcd never creates or removes it. KCD pairing is the
application-level step: the peers exchange identities, pin each other's
certificate fingerprints, and store the result in `devices.json`. Removing the
OS bond breaks the transport even when kcd still lists the phone as paired;
unpairing in kcd does not remove the OS bond.

**Permission and launch context.** macOS grants Bluetooth access (TCC) to the
process that calls IOBluetooth, and a launchd plist cannot carry the
`NSBluetoothAlwaysUsageDescription` usage string. The daemon's user-level
launcher is the existing LaunchAgent at
`~/Library/LaunchAgents/io.github.bethropolis.kcd.plist` (label
`io.github.bethropolis.kcd`, installed by `scripts/install-macos.sh`; it runs
the installed `kcd daemon`). Whether that LaunchAgent can hold a Bluetooth
grant is **unverified**. If macOS prompts, allow kcd under System Settings →
Privacy & Security → Bluetooth; a denial must leave LAN working. A bare
`kcd daemon` started from Terminal is a different TCC identity, so a result
from one launch context does not prove the other.

No app bundle is shipped and none is required today. If a bundle becomes
necessary, it would need `NSBluetoothAlwaysUsageDescription` (and
`NSBluetoothPeripheralUsageDescription` on older macOS releases) in its
`Info.plist` and a stable signing identity, because rebuilding or ad-hoc
signing can change the TCC identity and invalidate a grant. Do not add a second
plist, lower security settings, or bundle the daemon into KCDBar as a
workaround.

**Incoming connections.** Phone-initiated RFCOMM is **not implemented** on
macOS; the backend is outgoing-only. It stays disabled until native evidence
proves the sender is OS-bonded before any identity byte is read and the
unbonded rejection is recorded. Outgoing `kcd connect --bluetooth` is the
documented manual path; do not wait for an Android-initiated reconnect.

**Recovery.** The daemon keeps the Bluetooth manager and its platform owner
watcher when profile registration fails, so a later service/owner return can
re-register and resume paired reconnects without a daemon restart. macOS power
transitions (Bluetooth off/on, sleep/wake) may still require a daemon restart
until Phase 6 recovery is verified; no verified power/lifecycle notification
source is wired, and a live link is not closed on power loss.

**Doctor and status.** `kcd doctor` names the active backend (`Bluetooth
(BlueZ)` or `Bluetooth (IOBluetooth)`). It reports `disabled in config` when
Bluetooth is off, a passing check when the platform probe succeeds, an optional
non-failure for a typed unsupported state (never a green check), and a failure
for a real probe error. On macOS the probe only loads IOBluetooth and reads the
controller power state: a TCC permission denial or a missing OS bond can still
show a passing backend check, so verify those by an actual dial. Doctor still
probes in the CLI process and does not report TCC permission state,
bonded-device counts, or KCD-paired Bluetooth counts.

`kcd bluetooth list` (alias `kcd bluetooth status`) asks the daemon for the
on-demand `bluetooth_status` snapshot: enabled/available, backend, measured
controller power, and OS-bonded devices with address, name, bond, and link
state. It is read-only and never scans. Use it to copy an address for
`kcd connect --bluetooth` or `kcd pair --bluetooth`; it does not expose KCD
certificates or pairing secrets.

## Phase 4: Ship

- [x] Add a LaunchAgent plist with Homebrew paths.
- [x] `scripts/install.sh` and `uninstall.sh`: add a macOS path using `launchctl`.
- [x] `flake.nix`: add darwin to `platforms`.
- [x] Add darwin builds to release and CI configs.
- [x] Update `README.md`, `docs/CLI.md` and `kcd.example.toml`.

## Checks before each merge

```sh
CGO_ENABLED=0 go test -p 1 ./...
CGO_ENABLED=0 GOOS=linux  go build ./...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go vet ./...
```
