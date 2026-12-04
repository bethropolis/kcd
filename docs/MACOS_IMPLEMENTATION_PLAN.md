# kcd: macOS Implementation Plan (for Codex)

This file replaces the shorter `MACOS_SUPPORT.md` checklist where they differ.

## 0. Instructions for the agent

1. Read `AGENTS.md` first. Its Absolute Rules override this plan.
2. Do tasks in order. One task = one commit. Branch: `feat/macos-support`.
3. Read each file before editing. If the code differs from this plan, trust the code and note the difference.
4. Run the **verify block** after every task. Do not continue while it fails.
5. Never claim a macOS behaviour works unless it ran on a Mac. Record untested items in `docs/MACOS_TESTING.md`.
6. Items marked **VERIFY** are assumptions about macOS tools. Check them with `man` or `--help` on a Mac. If you have no Mac, list them in the testing doc.
7. Stop and ask if a task would break Linux behaviour, need CGO, or need a dependency that is not listed here.

### Constraints

- `CGO_ENABLED=0` always.
- Linux behaviour unchanged. Existing Linux tests pass without weakening assertions.
- Config and IPC changes are additive. Never rewrite the user's `kcd.toml`.
- SFTP uses the approved `golang.org/x/crypto/ssh`, `github.com/pkg/sftp`, and
  `golang.org/x/net/webdav` modules. Shipped binaries remain CGO-free.
- Phone-supplied text goes to subprocesses only as separate argv items or stdin. Never into `sh -c` or an AppleScript source string.
- `Handle()` returns immediately. Every subprocess has a timeout.
- Plugins never import plugins. Shared code goes in `internal/desktop/...`.
- `internal/config` may import only the stdlib, `BurntSushi/toml` and `internal/protocol`.

### Code pattern

- **Command-based differences:** choose at runtime from an OS string that tests can set (a `goos` field or parameter, defaulting to `runtime.GOOS`). This lets macOS paths be tested on Linux.
- **Syscall differences:** use `_linux.go` / `_darwin.go` files.
- Use the injectable `*sysexec.Exec` for new subprocess calls where the code allows it.

### Verify block

```sh
gofmt -l .                                              # must print nothing
CGO_ENABLED=0 go test -p 1 ./...
CGO_ENABLED=0 GOOS=linux  GOARCH=amd64 go vet ./...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go vet ./...
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build ./...
```

Run `golangci-lint run` too if installed.

### Baseline

Both darwin architectures cross-compiled and darwin/arm64 passed `go vet` before any change (Go 1.24.7, scratch copy with a lowered `go` directive; the project targets 1.26.10). Tests have not been run on macOS.

---

## Task 1: Baseline

- Run the verify block unchanged and record results in `docs/MACOS_TESTING.md`.
- On a Mac, also run the tests and list every failure with its cause. Fix each in the task that owns that area.

**Commit:** `docs: add macOS testing log`

## Task 2: Paths

**File:** `internal/config/config_store.go`

- `DefaultRuntimeDir()`: keep `XDG_RUNTIME_DIR` first. If empty on darwin, use `$HOME/Library/Caches/kcd-run`; otherwise keep `/run/user/<uid>`. The existing `instanceDir(filepath.Join(runtimeDir, "kcd"))` shape may be simplified on darwin to avoid `kcd-run/kcd`, but must still go through `instanceDir`.
- Extract a pure helper (for example `runtimeBase(goos, xdg, home string, uid int) string`) and table-test it.
- Do not use `$TMPDIR`: it can differ between a shell and launchd, so the CLI would miss the daemon's socket.
- Unix socket paths on macOS are limited to about 104 bytes. If the result is too long, return a clear error where the socket is bound (`internal/ipc/server.go`).
- Leave config, state and cache paths as they are.

**Done when:** on a Mac, `kcd daemon` creates the socket and `kcd status` connects.

## Task 3: File and URL opener

- `internal/config/plugins.go`: add `defaultOpener()` returning `open` on darwin, else `xdg-open`. Use it in `ShareConfig.Defaults` and `SFTPConfig.Defaults`.
- `internal/plugins/share/handle.go`: replace the hardcoded `xdg-open` for URLs and the empty-`OpenCommand` fallback. Keep `isOpenableURL` and `autoOpenBlocked`.
- `internal/plugins/share/sanitize.go`: extend `autoOpenBlocked` for macOS executable types (`.app`, `.command`, `.tool`, `.pkg`, `.dmg`, `.scpt`, `.workflow`, `.terminal`, `.webloc`, `.inetloc`, `.fileloc`). Add tests. This is a security requirement because `open` launches these.
- `internal/plugins/sftp/mount.go`: same fallback change in `autoOpen`.
- `internal/config/golden_test.go`: the snapshots contain `xdg-open`. Make the test pass on both OSes without editing the Linux snapshots.

**Commit:** `feat(macos): use open as default opener`

## Task 4: Shared notifications

Five places call `notify-send`: `plugins/notification/desktop.go`, `plugins/ping/ping.go`, `plugins/telephony/telephony.go`, `plugins/sms/handle.go`, `plugins/battery/handle.go`.

- New package `internal/desktop/notify` with a message type (app name, title, body, urgency, icon) and a function that builds the command for a given OS.
- Linux: produce exactly the same argv each caller produces today.
- darwin:
  ```
  osascript -e "on run argv" -e "display notification (item 2 of argv) with title (item 1 of argv)" -e "end run" -- <title> <body>
  ```
  Urgency and icon are ignored.
- **VERIFY:** titles or bodies starting with `-`, containing quotes, newlines or emoji arrive literally.
- Move the four simple callers to the package.
- `plugins/notification`: on darwin, `auto` means `osascript`; do not probe `notify-send --help`; `canCloseNotifs` stays false; `closeNotification` is a no-op.
- `internal/config/config_validate.go`: accept `osascript` for `backends.notify` and `popups.backend`.
- `internal/daemon/ipc_routes.go`: add `osascript` to the `popups.backend` enum. Check `docs/schema/` for matching enums.
- Respect `backend = "none"` exactly as each caller does today.

**Tests:** argv for both OSes, including hostile titles.

**Commit:** `feat(macos): desktop notifications via osascript`

## Task 5: Clipboard

- `internal/desktop/clipboard/set.go`: darwin uses `pbcopy` with text on stdin. Set `LC_CTYPE=UTF-8` (use `RunInputEnv`), otherwise non-ASCII text may be corrupted under launchd.
- `internal/plugins/clipboard/types.go`: add `backendDarwin`.
- `backend.go`: leave `probeBackend` for Linux. Add a darwin probe (requires `pbcopy` and `pbpaste`) and select it in `clipboard.go` where `probe:` is set. Add the UTF-8 env in `clipboardCmd` for darwin.
- `push.go`: handle `backendDarwin` in both `Push` and `readClipboard` with `pbpaste`.
- `handle.go`: text uses `pbcopy`. For `kdeconnect.clipboard.file` on darwin, log at debug and drop (binary clipboard is out of scope). Do not download the payload first if avoidable.
- `cmd/kcd/cli_clipboard.go`: on darwin, `--watch` skips the `WAYLAND_DISPLAY` check and polls `pbpaste` every 1s. Take the first read as the baseline. On change, run the same push action as `kcd clipboard`, keeping the `--socket` and other global flags. Exit cleanly on context cancel.

**Tests:** probe selection, command choice, echo suppression, watch loop with a fake reader.

**Done when:** text syncs both ways on a Mac without echo loops, including emoji.

## Task 6: Volume, battery, ring

**Volume** (`internal/desktop/audio/backend.go`)
- Add backend name `osascript`, selected on darwin.
- Read: `output volume of (get volume settings)` and `output muted of (get volume settings)`.
- Set: `set volume output volume <0-100>` and `set volume output muted <true|false>`. Values come only from validated ints and bools.
- Return an error on `missing value`.
- `config_validate.go`: accept `osascript` for `backends.volume`. Check how `backends.volume` is consumed and keep that behaviour.
- Check `plugins/systemvolume/backend.go`: the sink name stays `@DEFAULT_SINK@` unless the phone requires otherwise.

**Battery** (`internal/plugins/battery`)
- Move sysfs code to `local_linux.go`; keep `errNoBattery` in a shared file. Move sysfs-dependent tests to a `_linux_test.go` file.
- `local_darwin.go`: run `pmset -g batt` with a timeout. Put the parser in a shared file so Linux can test it.
- Parse the `InternalBattery` line: percent, and state (`charging`, `discharging`, `charged`, ...). Only `charging` means charging, matching Linux.
- No battery line returns `errNoBattery`.

**Ring** (`internal/plugins/findthisdevice`)
- darwin: sound `/System/Library/Sounds/Ping.aiff`, player `afplay`. Repeat for about 10s within the existing 30s context.

**Tests:** fake runner for volume, fixture strings for `pmset` (charging, discharging, charged, desktop Mac).

**Commit:** one per feature.

## Task 7: Doctor and unsupported plugins

- `internal/doctor/doctor.go`: build the dependency list per OS. darwin: `osascript`, `pbcopy`, `pbpaste`, `afplay` required; the native SFTP default needs no SSHFS dependency, and SSHFS is checked only when explicitly selected. Remote input uses native Core Graphics. Drop `notify-send`, `wtype`, `ydotool`.
- `internal/daemon/plugins.go`: on darwin, do not register `digitizer` (Linux `uinput`). Log once that it is unsupported. Do not change the config.
- Keep `mpris` registered. Control the running Music.app through native JavaScript for Automation while retaining D-Bus players if a session bus is present. Phone media control continues through the existing remote MPRIS path. Pause-on-call subscribes to the telephony event bus and controls Music.app through the native backend. Keep every `p.dbus` path nil-safe.

**Done when:** milestone A below passes.

### Milestone A (human check on a Mac)

Daemon starts; discovery and pairing work; ping, file share both ways, clipboard, notifications, volume, battery, ring. Allow Local Network and notification permissions if asked. Stop here for review.

## Task 8: SFTP (native backend delivered)

The macOS backend uses the Go SSH/SFTP client, a loopback WebDAV server, and
NetFS mounting; `auto` selects it on macOS and keeps SSHFS on Linux. It streams
payloads, confines paths to the selected phone volume, overlays Finder metadata
in memory, requires a random password and checked Host header, and defaults to
read-only. Writable WebDAV operations stage replacement files before atomic
rename and remain opt-in until real-device write testing passes. Device
disconnect, unpair, daemon shutdown, and stale startup mounts are handled. The
read-only path has been browsed on an iTel RS4; large-file and writable behavior
still need device verification. The old FUSE-specific implementation checklist
does not apply to this backend.

## Task 9: Remote input

Uses native Core Graphics events through a CGO-free Go binding. Needs macOS Device Control and Data Access permission; no external pointer utility is required.

- Config: `auto` on darwin selects the native backend. Keep accepting legacy `cliclick` config values as aliases to native input. Do not try `uinput` there.
- Use the shared native Core Graphics backend for mouse and keyboard events; do not launch an external command per input event.

| Action | Native Core Graphics event |
|---|---|
| Relative move | Core Graphics mouse move event |
| Click / double / right | Core Graphics mouse button events |
| Hold / release | Core Graphics button down/up; preserve drag state during movement |
| Text | Core Graphics Unicode keyboard events |
| Special keys | Core Graphics keyboard events with KDE key-code mapping |
| Modifiers | Core Graphics keyboard modifier flags |

- Release synthesized keys and buttons after each input action.
- Scroll, middle click and mapped keys use native Core Graphics events.
- Keep the existing queue and move coalescing.
- `plugins/presenter`: darwin screen size via `osascript` (Finder desktop bounds, **VERIFY** permissions and Retina scaling), movement via native Core Graphics absolute cursor events.

**Tests:** cover input validation and event mapping without posting real desktop input.

## Task 10: Lock (implemented)

`internal/plugins/lockdevice`
- Darwin lock uses `pmset displaysleepnow`; it locks only if macOS requires a password immediately.
- Unlock is unsupported on Darwin; the plugin logs a warning and runs no command.
- State reports `false` on Darwin as an unknown fallback. The plugin never calls `loginctl` there.

## Task 11: Packaging

- `packaging/io.github.bethropolis.kcd.plist`: LaunchAgent, `ProgramArguments` = binary + `daemon`, `RunAtLoad`, `KeepAlive` with `SuccessfulExit` false, log paths under `~/Library/Logs`, `EnvironmentVariables` with `PATH` (include `/opt/homebrew/bin`, `/usr/local/bin`) and `LC_CTYPE=UTF-8`. Use placeholders; the installer fills absolute paths.
- `scripts/install.sh` / `uninstall.sh`: darwin branch using `launchctl bootstrap` / `bootout gui/$UID`; skip systemd, firewall and Nautilus steps. Must work with the bash shipped by macOS.
- `flake.nix`: add darwin platforms.
- Release and CI configs were not in the code export. Find them; add `darwin/amd64` and `darwin/arm64` builds and a macOS test job.

## Task 12: Docs

- `README.md`: macOS install, Homebrew dependencies, permissions, support table.
- `docs/CLI.md`, `docs/ARCHITECTURE.md`, `packaging/kcd.example.toml`, `AGENTS.md` (Known Gaps).
- Reload on macOS: `launchctl kill SIGHUP gui/$UID/io.github.bethropolis.kcd`.
- Run config tests: the example config is checked by a test.

---

## Support target

| Feature | macOS result |
|---|---|
| Pairing, ping, share, run commands, SMS, contacts | Supported (test) |
| Clipboard | Text only |
| Notifications | Show only; no close or replace |
| Volume, battery, ring | Supported |
| SFTP | Native WebDAV read-only mount and browse verified on an iTel RS4; writable mode remains opt-in pending device checks |
| Remote input, presenter | Native Core Graphics; requires macOS Device Control and Data Access permission |
| Lock | Lock only, conditional |
| Control phone media | Expected to work (test) |
| Control Mac media | Apple Music.app via AppleScript; Automation permission and live phone control need verification |
| Pause on call | Apple Music.app pauses/resumes for telephony events; Automation permission and live phone events need verification |
| Digitizer | Not supported |

## Final report from the agent

List: tasks done, verify block results, every VERIFY item still open, behaviour not tested on a Mac, and deviations from this plan.
