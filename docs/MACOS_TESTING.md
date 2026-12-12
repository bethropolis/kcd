# macOS Testing Log

## Baseline

Environment: macOS arm64, Go 1.26.11. The repository pins Go 1.26.10; the
available 1.26.11 toolchain is patch-compatible. Tests have not yet been run
against a KDE Connect phone.

- `gofmt -l .`: no files reported.
- `CGO_ENABLED=0 go test -p 1 ./...`: failed on existing Darwin assumptions.
  - CLI IPC tests and `internal/ipc` watch tests create socket paths under
    macOS's long `/var/folders/...` temporary directory; `listen`/`dial`
    returns `invalid argument`, or the socket never appears.
  - `TestReconnectFollowsSightedAddress` cannot bind `127.0.0.2` on this host.
  - `TestBindTCPListenerExplicitFails` assumes a second bind to the selected
    port must fail; the macOS result did not meet that assumption.
  - `TestAdvertiseOnlyJSONReportsBothTransitions` timed out waiting for
    `broadcast_start`.
- After the Darwin fixes:
  - `gofmt -l .`: no files reported.
  - `CGO_ENABLED=0 go test -p 1 ./...`: passed on macOS arm64.
  - `CGO_ENABLED=0 go test -tags integration -p 1 -count=1 ./internal/integration/...`: passed on macOS arm64.
  - `CGO_ENABLED=0 go vet ./...`: passed on macOS arm64 and cross-targeted Linux amd64.
  - `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./...`: passed.
  - `GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/kcd`: passed.
  - `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./cmd/kcd`: passed.
  - `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/kcd`: passed; `file` reports a statically linked ELF executable.
  - Installer shell syntax, plist lint, `git diff --check`: passed.
  - `golangci-lint run` (2.15.0): passed.
  - `goreleaser check` (2.20.3): passed.
  - `nix flake check` was not run. Homebrew has no Nix formula; the documented macOS setup is a multi-user installation requiring administrator authentication.

The macOS host reports `osascript`, `pbcopy`, `pbpaste`, `afplay`, and `pmset`
at their expected system paths. AppleScript argument passing with a leading
hyphen, quotes, and emoji was checked without displaying a notification; volume
and mute queries returned values on this Mac.

The native SFTP implementation uses the Go SSH/SFTP client, a loopback WebDAV
server, and macOS NetFS mounting; it has no macFUSE/SSHFS dependency. A
read-only mount and browse succeeded with an iTel RS4 at
`/Volumes/itel-rs4-kcd-f2ec3cda2043d0af.localhost`. Disconnect/unpair cleanup
and daemon-restart cleanup are now implemented and covered by package tests;
live device verification of those paths, 100 MB and 3 GB transfers, and write
operations is still pending. SFTP package tests cover streaming reads,
directory metadata, staging, successful create/overwrite, and preservation of
an original file when an upload fails. Writes default to disabled until broader
device testing is complete.

The SFTP backend setting now defaults to `auto` (native on macOS, SSHFS on
Linux); selecting `sshfs` on macOS remains available. `kcd doctor` no longer
requires SSHFS for the default macOS backend. The latest daemon restart detached
the mounted volume; an attempt to request fresh credentials from the phone
timed out, so the mount was not restored in this session.

## Native SFTP lifecycle and host-key pinning

The implementation now persists one SSH host-key pin per paired device in
`$XDG_STATE_HOME/kcd/sftp_host_keys.json` (versioned, mode 0600, atomic
temp-file/rename with directory fsync). The first key is enrolled only for a
paired device whose SFTP credentials arrived from that device; later mounts and
reconnects reject a different key with a clear error and never replace the saved
pin. Missing, corrupt or unwritable pin state fails the handshake closed.
Explicit unpair removes the pin; ordinary disconnects and failed mounts do not.
A phone reinstall/key rotation therefore requires an explicit unpair and pair
again.

Native mounts are not adopted after a daemon restart because the SSH session,
loopback WebDAV server and random mount credentials are process-local.
`MountedPath` reports an empty path for a kernel entry without a live session.
Startup cleanup releases only kcd-owned
`/Volumes/<name>-kcd-<16hex>.localhost` WebDAV mounts, tries normal then forced
unmount, re-checks the kernel table, and logs released versus still-mounted
mounts. Disconnect and unpair release the mount and close the WebDAV server,
listener and SSH session; a stale mount at the same name is released before a
fresh NetFS mount.

Automated package tests cover pin enrollment, matching reconnect, mismatch
rejection, corrupt/missing/unwritable state, explicit reset, cleanup scoping and
idempotency, normal/forced unmount reporting, and the pairing gate. These are
unit tests, not live Mac/phone checks. No extra macOS permission is expected
for SFTP. Writable checks require `[sftp] read_only = false`. The following
remain to be verified on a paired phone:

1. Mount read-only, browse directories, and read small and large files.
2. Disconnect while mounted. Confirm the volume and resources are released,
   status reports not mounted, and KCDBar changes from **Unmount** to **Mount**.
3. Reconnect without mounting; the bar must still show **Mount**, and no volume
   or mount may reappear in Finder/`kcd sftp status` by itself. This is the
   user's no-auto-remount requirement. Click Mount and confirm fresh credentials
   are requested, the volume appears, and the bar changes to **Unmount** only
   after the mount succeeds. If a stale **Unmount** is shown, clicking it must
   return promptly with a clear message and must not freeze the panel.
   Disconnect cleanup now runs off the disconnect event path and releases the
   native session before the kernel mount; confirm it on the real app. See
   [issue 006](features/issues/006-sftp-bar-stale-mounted-action-after-reconnect.md).
4. Manually unmount and remount twice; confirm the volume disappears/reappears
   and action state follows each completed operation.
5. Attempt a mount while the phone/SFTP server is unavailable. Confirm a clear
   error, no false **Unmount** state, and no leaked mount; restore connectivity
   and retry.
6. Reconnect/remount with the same host key. Then use a spare/test phone or
   controlled test server with a changed key; confirm rejection and preservation
   of the original pin. Restore the original key and confirm it works.
7. Restart kcd with a mount active; confirm stale-mount cleanup, then reconnect
   and mount with fresh credentials.
8. Unpair/re-pair to exercise the documented pin reset.
9. With two paired phones, confirm each row's mount action is independent.
10. Enable writable mode explicitly, create/overwrite/rename/delete a test
    file, and interrupt an upload; confirm an existing destination remains
    intact. Record results before any default change.

The MPRIS plugin now exposes a running Music.app as a local player alongside
any D-Bus players. Its state and actions use JavaScript for Automation, and
player discovery uses `pgrep` so it does not launch Music. Fake-runner tests
cover state parsing, action routing, and call pause/resume; this Mac's Music
Apple Events path has not been exercised, so the Automation permission prompt
and actual phone control remain to be checked.

An earlier mouse and keyboard implementation mapped input to the optional
`cliclick` tool. `CGO_ENABLED=0 go test -p 1 ./internal/plugins/mousepad ./internal/config`,
`go vet` for those packages, and `golangci-lint run` pass. Static builds pass for
macOS arm64/amd64 and Linux amd64. Homebrew `cliclick` 5.1 was installed, and
its `-m test` mode accepted the mapped commands without performing input. Live
pointer/keyboard input is not verified because Accessibility permission is not
enabled. The backend does not currently support middle-click or scrolling.

The earlier Presenter implementation used Finder desktop bounds from
`osascript` and sent absolute positions to `cliclick`. The bounds query on this Mac returned `0, 0, 3390,
1080`; `system_profiler` reports a Retina built-in display plus an external
display. Finder bounds are passed through without a Retina multiplier, and the
fake-runner tests cover parsing, negative display origins, cursor arguments,
clamping, malformed input, and update coalescing. Real cursor movement was not
performed, so coordinate alignment across Retina and multiple displays remains
unverified. `CGO_ENABLED=0 go test -p 1 -count=1 ./...`, `go vet ./...`,
`golangci-lint run`, and static Darwin arm64/amd64 plus Linux amd64 builds
passed after this change. The integration suite was attempted separately but
could not complete: a running kcd daemon already owns port 1716, and pairing
tests failed with `device not found`. The active daemon was left running.

The active implementation uses native Core Graphics events through a CGO-free Go
binding and does not require an external pointer utility. Darwin arm64 and amd64,
plus Linux amd64, builds compile. The user confirmed pointer movement, clicks,
and Presenter movement. Scroll, keyboard input, drag, and Retina/multi-display
alignment still need live checks. The previous working `cliclick` implementation
is preserved in commit `9bb953d` as a rollback checkpoint.

The macOS LockDevice path uses `pmset displaysleepnow`. It was not run during
implementation because it sleeps the active display. Verify it manually with
the immediate-password-after-sleep setting enabled; unlock and state reporting
remain unsupported. The Android app does not send LockDevice requests; use a
paired desktop peer that supports the plugin to exercise the local Mac path.

## Native SFTP backend selection

On 2026-12-04, `[sftp] backend = "auto"` was added and verified to resolve to
native WebDAV on Darwin and SSHFS on Linux. Explicit `native` is rejected on
non-Darwin systems; explicit `sshfs` remains available on macOS. The example
and golden configs include the additive key. `CGO_ENABLED=0 go test -p 1
./...`, `go vet ./...` for Linux amd64 and Darwin amd64/arm64, and static builds
for all three targets passed. The Linux binary reports statically linked;
`bash -n scripts/install-macos.sh` and `git diff --check` passed. Nix is not
installed in this environment, so `nix flake check` was not run; `flake.nix`
vendorHash was recalculated from `go mod vendor` using NAR serialization.

## Device verification

Pending: pairing, reconnect, ping, file sharing, clipboard, notifications,
volume changes, battery exchange, and ring with a KDE Connect phone on macOS.

**Bluetooth (implemented, unverified):** the macOS IOBluetooth backend is
implemented, but no native Mac/Android evidence has been recorded yet. With
`[bluetooth] enabled = true`, `kcd doctor` must name `Bluetooth (IOBluetooth)`
(not BlueZ or D-Bus) and must not render the transport green while it is
unsupported. A controller-off probe should fail with a clear reason. Permission
denial and a missing OS bond may still show a passing backend check because the
probe only loads IOBluetooth and reads controller power; verify those with an
actual outgoing dial. LAN must stay usable in every case.

Incoming RFCOMM is **not implemented** on macOS; the backend is outgoing-only.
The daemon retains the Bluetooth manager and platform owner watcher when profile
registration fails, so a later service/owner return can resume paired reconnects
without a restart. macOS power transitions (Bluetooth off/on, sleep/wake) may
still require a daemon restart until Phase 6 recovery is verified. Do not wait
for an Android-initiated reconnect.

Do not mark Bluetooth verified from a cross-build, a cross-compile, or a
paired-device listing alone. Run the
[macOS Bluetooth test matrix](review/macos-bluetooth-transport/MACOS_TEST_MATRIX.md)
and record macOS version, Mac model, phone model, Android version, and KDE
Connect version. Earlier Phase 0 results are in
[IMPLEMENTATION.md](review/macos-bluetooth-transport/IMPLEMENTATION.md); they do
not include RFCOMM, incoming, MTU, or sleep/wake passes.

**SDP cache recovery:** KDE Connect assigns a new RFCOMM channel when it
restarts, but macOS `bluetoothd` can keep serving its earlier SDP records. A
dial then fails at once with `KDE Connect RFCOMM service not found`, or hangs
opening a channel the phone no longer listens on. The IOBluetooth headers
document no public way to invalidate that cache
([SDP_API_REVIEW.md](review/macos-bluetooth-transport/SDP_API_REVIEW.md)). Until
an own-SDP client ships, recover by toggling Mac Bluetooth off/on (System
Settings, or `blueutil --power 0` then `blueutil --power 1`) and retrying. Do
not unpair and re-pair as a workaround: that discards the OS bond. `kcd` logs
one `macbridge: sdp complete` line per query (status, elapsed ms, whether the
KDE Connect UUID was present, resolved channel) so the Mac's view can be
compared with the channel the phone logs when it starts listening.

**Daemon restart:** a long-lived daemon reconnects over Bluetooth in-process
(drop and restore the phone's Bluetooth and it reconnects with no radio
cycle). A restarted daemon's first dial can hang at the SDP L2CAP open:
`bluetoothd` hands over the previous client's ACL link in a state where the
open is accepted but L2CAP configuration never completes. To clear that,
the bridge refreshes an inherited link before the first dial of each
daemon start to that device: if the link is up and this bridge did not open
it, the bridge closes it once (at most one teardown per availability
generation; if another client keeps the link up anyway, the dial fails
fast with a typed error instead of hanging) so the dial opens its own
link. After a controller power cycle no refresh runs, because no previous
client's link can survive one. Note the refresh closes the device's link
for **every** profile (e.g. audio) on that phone. If a restarted daemon
still logs repeated `Bluetooth dial timed out` errors, toggle Mac
Bluetooth off/on once and retry. Shutdown settles briefly before closing
links so a handshake in flight is not aborted on the phone.

**Phone side:** after toggling the phone's Bluetooth off/on, restart KDE
Connect on the phone before expecting a reconnect: toggling phone Bluetooth
does not re-register its Bluetooth server, so dials fail with
`KDE Connect RFCOMM service not found` until the app restarts. This is
independent of the Mac-side restart hang above.

**Power and failed-attempt timing:** controller power off/on is handled
in-process (pending dials fail with `ErrNotPowerOn`; reconnects resume when
the controller powers back on) — sleep/wake recovery is not yet verified.
After a failed attempt or a daemon killed mid-handshake, wait ~40 s before
judging a restart: the phone's accept loop needs ~30 s to recover. One
exception: unpairing and re-pairing at the OS level while the Bluetooth
profile stays registered does not fire the availability transition that
respawns a paused reconnect loop; restart the daemon in that case.

### Bluetooth native preflight — 2026-12-07

ADB 37.0.3 is installed, but its local server cannot bind under the managed
execution sandbox, so `adb devices` and Android logcat could not run. Run `adb`
from a normal Terminal outside that sandbox if Android logs are required. The
IOBluetooth probe reported zero paired devices and controller power state 0 in
that context; the opt-in hardware probe stopped with “Bluetooth controller is
powered off.” No phone state could be independently checked, and no SDP/RFCOMM
attempt was made.

The Go failures in the first preflight were from a mid-write tree (the status
API was still being added). The final tree passes the Linux tests/vet/lint and
Linux/Darwin static builds; re-sync the final commit and rerun before recording
any result. No native Bluetooth row has passed. Full command results are in
[the Bluetooth implementation report](review/macos-bluetooth-transport/IMPLEMENTATION.md).

### Current-commit rerun — 2026-12-08

On commit `b415445`, `go vet ./...`, `golangci-lint run` (0 issues), and
CGO-disabled Linux and Darwin arm64/amd64 builds pass. `go test -count=1 ./...`
still fails in this managed shell where Unix/TCP sockets are denied; the
Bluetooth and macbridge packages pass. The opt-in native probe reports the
controller off and zero paired devices in this context. ADB is installed but
its local server cannot bind, so there are no Android log lines. No SDP or
RFCOMM test ran.

The daemon-owned `kcd bluetooth list/status` command exists but cannot reach a
daemon in this shell. `kcd doctor --config ...` also ignores the selected config
and reloads the default path; it showed the default-config Bluetooth check as
green, so an enabled-config probe error was not verified. See the report for
commands and exact outcomes.

The doctor config-path fix in `7cfb9ae` was retested on `ce12341`: the focused
doctor tests pass, and both `--config` and `KCD_CONFIG` select the temporary
enabled config. Doctor now reports `Bluetooth (IOBluetooth)` as failed because
the probe reads the controller as powered off. Overall doctor exit 1 also
includes sandbox-denied socket checks. ADB still cannot start its local server,
the paired-device list remains empty, and no SDP/RFCOMM test ran.

## Repository bug hunt native daemon checks (issue 013)

1. Apple Silicon: use the Mac input path to scroll in multiple steps and type
   non-Latin/Unicode text. Confirm no crash, correct direction/step scaling, and
   correct characters. These exercise the non-variadic scroll binding and the
   `CGEventKeyboardSetUnicodeString` pointer/count ABI.
2. macOS SFTP: mount a peer that exposes only `/`, verify name resolution for
   the `*.localhost` WebDAV URL, and confirm read-only remote writes remain
   rejected.
3. Validate the watch restart behavior: restart the daemon while a watcher is
   connected; confirm a gap/resync and then live events rather than a silent
   stream.
See `review/kcd-repository-bughunt/IMPLEMENTATION.md`.
# Latest native Bluetooth run

The 2026-12-08 native run verified SDP and RFCOMM open callbacks on the daemon's
main run loop. The KCD identity read still timed out after open, so full
Bluetooth connectivity is not yet verified. See
[`docs/review/macos-bluetooth-transport/NATIVE_FINDINGS.md`](review/macos-bluetooth-transport/NATIVE_FINDINGS.md)
and the per-row statuses in
[`MACOS_TEST_MATRIX.md`](review/macos-bluetooth-transport/MACOS_TEST_MATRIX.md).
