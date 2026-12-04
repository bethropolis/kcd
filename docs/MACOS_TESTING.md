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
`/Volumes/itel-rs4-kcd-f2ec3cda2043d0af.localhost`. Device disconnect,
unpair, daemon restart cleanup, 100 MB and 3 GB transfers, and write operations
still need manual verification. SFTP package tests cover streaming reads,
directory metadata, staging, successful create/overwrite, and preservation of
an original file when an upload fails. Writes default to disabled until broader
device testing is complete.

The SFTP backend setting now defaults to `auto` (native on macOS, SSHFS on
Linux); selecting `sshfs` on macOS remains available. `kcd doctor` no longer
requires SSHFS for the default macOS backend. The latest daemon restart detached
the mounted volume; an attempt to request fresh credentials from the phone
timed out, so the mount was not restored in this session.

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

## Follow-up implementation verification

The MPRIS remote-state deduplicator now publishes position-only updates when a
phone reports a seek that exceeds normal playback extrapolation drift. This
allows the KCDBar timeline to redraw after seeking without streaming every
ordinary position sample. `CGO_ENABLED=0 go test -p 1 ./...`, Linux amd64 and
Darwin amd64/arm64 `go vet ./...`, and static builds for Linux amd64 and Darwin
amd64/arm64 passed after the change. `git diff --check` passed.
`golangci-lint run` passed with no issues, and
`CGO_ENABLED=0 go test -tags integration -p 1 -count=1 ./internal/integration/...`
passed after stopping the foreground daemon that owns the protocol port. The
KCDBar Swift package tests passed (20 tests); the app and daemon were rebuilt
and relaunched afterward. A fake-backend regression test now covers Music.app
being started after connection: the call event refreshes native player discovery
before deciding which players to pause. Linux behavior remains on the existing
D-Bus/player watcher path.

The SFTP read-only default is platform-specific: macOS defaults to read-only
until writes pass phone testing, while Linux keeps its previous writable
default. Config golden snapshots are split by target OS. The platform-default
table test, full Darwin test suite, Linux/Darwin vet, and static builds passed;
the Linux test binary itself was not run because the local Docker/OrbStack
daemon is unavailable.

At this verification, the daemon reports three connected but unpaired desktop
or phone peers; the previously paired iTel RS4 is offline. The mounted volume
was detached by the prior daemon restart, and a fresh SFTP credential request
timed out. Writable mount behavior, Music.app Automation, and phone-level seek
refresh therefore remain unverified on a live paired device.
The SFTP host-key fingerprint is logged and checked across reconnects for a
single mount, but stability across phone restarts is unknown and the key is not
persistently pinned per device.
