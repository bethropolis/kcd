# SFTP macOS lifecycle and host-key continuity — implementation

Feature brief: [`docs/feature/sftp-macos-lifecycle.md`](../../feature/sftp-macos-lifecycle.md)

Implementation status: complete. Review status: changes requested for two
code-level findings listed under `Independent review follow-up`. Runnable Linux
unit tests and Darwin cross-build checks pass; live macOS/phone verification
remains with the user as listed at the end.

## Implemented behavior

### Persisted SSH host-key pinning

- Pins live in a separate versioned file,
  `$XDG_STATE_HOME/kcd/sftp_host_keys.json`, keyed by paired KDE Connect device
  ID. Each entry stores the base64 wire-format public key, its key type, and the
  SHA-256 fingerprint.
- Writes use the repository's state-file convention: create the state directory
  with `0700`, write a `0600` temp file, `fsync`, rename, then `fsync` the
  directory.
- The native SSH callback verifies every dial, including session reconnects. The
  first key is enrolled only after a native mount request has passed the
  paired-device check and the credentials came from that device's SFTP response.
  Later keys must match the saved bytes using `subtle.ConstantTimeCompare`.
- A mismatch returns an error naming the pinned and offered fingerprints and
  leaves the saved pin untouched. A missing file is first use; corrupt JSON, an
  unknown file version, an unreadable file, a corrupt saved key, or a write
  failure all fail the handshake closed.
- Explicit unpair removes only that device's pin. Both the local `unpair` IPC
  route and the phone-initiated unpair lifecycle path reset it. A pairing
  re-request from an already paired phone (`Paired -> PairRequestedByPeer`) does
  not, ordinary disconnects do not, and mount failures do not.
- If the pin cannot be reset, `kcd unpair` reports failure and leaves the device
  paired rather than claiming trust was revoked. The CLI docs document repairing
  the file or removing it as the manual recovery from corrupt state.

### Native mount lifecycle

- Native WebDAV mounts are no longer adopted from the kernel mount table after a
  daemon restart. `MountedPath` returns `""` when the kernel reports a native
  mount but this process has no live `nativeMounts` session. SSHFS kernel
  adoption is unchanged, including legacy mount locations.
- Startup cleanup releases only kcd-owned WebDAV mounts: filesystem type
  `webdav`, directly under `/Volumes`, and names matching
  `^[A-Za-z0-9-]+-kcd-[a-f0-9]{16}\.localhost$`. It tries a normal unmount, then
  a forced unmount, re-checking the kernel mount table between attempts. It
  returns released mounts and failures separately; the daemon logs a count plus
  per-mount failures. Cleanup is idempotent and no-ops for mounts already gone.
- On reconnect, a surviving stale native mount is logged as not live and the
  user is told to request fresh credentials. Before a fresh NetFS mount, kcd
  releases a stale mount at the expected `/Volumes/<name>-kcd-<hash>.localhost`
  name so NetFS cannot reuse a dead WebDAV endpoint.
- Disconnect and unpair release the mount through the existing bounded unmount
  path. `finishUnmount` closes the WebDAV server, listener, and SSH/SFTP
  session. A stale mount left by an earlier daemon session is findable by the
  device-ID hash suffix even when the display name is no longer known.

### Paired-device gating

- `kdeconnect.sftp` handling, credential requests, `RequestAndMount`,
  `RequestAndMountVolume`, and the internal mount entry point reject devices
  that are not in `StatePaired`. This is defense in depth: the transport already
  drops non-pair packets from unpaired devices.

### Compatibility

- Linux keeps the SSHFS backend and its writable default; macOS keeps native
  WebDAV with its read-only default.
- No config keys, IPC commands/events, or CLI flags were changed. Existing
  `devices.json` is untouched; the pin file is separate.
- Payload transfers remain streamed, and the native backend remains CGO-free.

## Important decisions

- **Separate state file.** `devices.json` is rewritten by device-state changes;
  a separate file avoids a schema migration and keeps pin data out of the
  device list. The file is versioned so an unknown future shape fails closed.
- **Raw key bytes, constant time.** Comparing marshalled public-key bytes keeps
  the decision independent of fingerprint formatting; the fingerprint is stored
  only for clear mismatch diagnostics.
- **Unpair guard.** The pair plugin fires its unpair callback for any transition
  out of `Paired`. The daemon closure checks for the terminal `StateUnpaired`
  before resetting SFTP trust, so a re-pair request does not silently revoke it.
- **No native adoption.** A kernel WebDAV entry without this process's session
  is unusable. Reporting it as mounted would mislead callers into keeping and
  retrying it instead of cleaning it up or mounting again.
- **Device-ID suffix.** The mount-name tail is derived from the device ID, which
  lets startup/disconnect/unpair cleanup identify a kcd mount even when
  `devices.json` no longer supplies the display name.

## Files changed

New:

- `internal/plugins/sftp/hostkey.go`
- `internal/plugins/sftp/hostkey_test.go`
- `internal/plugins/sftp/native_mount_cleanup.go`
- `internal/plugins/sftp/native_mount_cleanup_test.go`
- `internal/plugins/sftp/native_mount_naming.go`
- `internal/plugins/sftp/request_test.go`
- `docs/review/sftp-macos-lifecycle/IMPLEMENTATION.md`

Modified:

- `internal/plugins/sftp/native_mount_darwin.go` — pin callback, paired gating,
  stale-mount release, cleanup summary, device-suffix candidate lookup.
- `internal/plugins/sftp/native_mount_darwin_test.go` — stale native mounts are
  not adopted; candidate lookup works without a remembered device name.
- `internal/plugins/sftp/native_mount_other.go` — non-Darwin cleanup/candidate
  stubs and updated signature.
- `internal/plugins/sftp/{handle.go,mount.go,request.go,sftp.go,types.go,unmount.go}`
  — paired gating, pin wiring, non-adoption, stale cleanup, `ForgetDevice`
  reset/error.
- `internal/plugins/sftp/sftp_test.go` — platform-aware read-only default check
  (the prior test asserted the macOS default on Linux too).
- `internal/daemon/{daemon.go,plugins.go,ipc_routes_pair.go}` — cleanup logging,
  unpair state guard and pin reset, reset-error reporting.
- `docs/{ARCHITECTURE.md,CLI.md,MACOS_SUPPORT.md,MACOS_TESTING.md}`, `handoff.md`,
  `packaging/kcd.example.toml`.

## Checks run

All commands used the downloaded Go 1.26.10 toolchain with `CGO_ENABLED=0`
unless noted.

| Check | Result |
|---|---|
| `gofmt -l ./cmd ./internal ./pkg` | no output |
| `go build ./...` (Linux) | pass |
| `go vet ./...` (Linux) | pass |
| `go test -count=1 ./internal/plugins/sftp ./internal/daemon ./internal/config ./internal/plugins/pair` | pass |
| `CGO_ENABLED=0 go test -count=1 ./...` | pass |
| `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` | pass |
| `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go test -c ./internal/plugins/sftp` | pass (Darwin test sources compile, including new tests) |
| `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./internal/plugins/sftp ./internal/daemon` | pass |
| `CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o .tmp-go/kcd ./cmd/kcd` + `ldd` | `not a dynamic executable` |
| `go mod tidy` | `go.mod`/`go.sum` unchanged |
| `git diff --check` | clean |

Not run:

- `CGO_ENABLED=1 go test -race ./...`: this container has no C compiler
  (`gcc`/`cc`/`clang` absent), so the race build cannot be produced.
- Live macOS/phone checks: macOS frameworks, NetFS, and a paired phone are not
  available here. Darwin-only code was compiled, not executed.

## Pending manual verification (macOS + paired phone)

Run these with the daemon built from this tree and a paired phone reachable on
the LAN. No extra macOS permission is expected for SFTP; writes need
`[sftp] read_only = false`. After each step, check `kcd status` /
`kcd sftp status` and the daemon log.

1. **Read-only mount and large read.** With the default read-only setting, run
   `kcd sftp mount <device-id>`; browse directories and open a large file.
   Expected: a `/Volumes/<name>-kcd-<16hex>.localhost` mount, readable contents,
   no CGO/macFUSE requirement.
2. **Disconnect cleanup.** While mounted, disconnect the phone. Expected: the
   mount and its WebDAV/SSH resources are released; `kcd sftp status` no longer
   reports a live mount.
3. **Reconnect with the same key.** Reconnect and mount again. Expected: the
   mount succeeds and the log confirms the saved pin matched.
4. **Changed host key.** Change the phone's SSH host key (reinstall the SSH
   server or substitute a test server on the same address) and mount. Expected:
   the mount fails with the pinned and offered fingerprints, and the original
   pin remains. Restoring the original key must mount again.
5. **Restart recovery.** Leave a mount active, restart the daemon, and inspect
   the log. Expected: startup cleanup reports the kcd-owned mount as released
   (or as still present after both attempts), and the old volume is not reported
   as live. After the phone reconnects, `kcd sftp mount` requests fresh
   credentials and mounts again.
6. **Unpair/re-pair reset.** Unpair the phone, pair it again, and mount.
   Expected: the first mount after re-pairing enrolls the then-current key; an
   ordinary disconnect or failed mount before that must not have reset it.
7. **Writable mode.** Set `read_only = false`, mount, create/overwrite/delete a
   file from Finder. Expected: writes succeed and an interrupted upload leaves
   the original file intact. Record results before changing the default.

## Independent review follow-up

Review status: **changes requested**. The Linux unit suite, vet, Darwin SFTP
test compilation, Darwin vet, cross-build, and `git diff --check` were rerun and
passed. The integration suite did not pass in this environment because the
existing `./bin/kcd daemon` process owns UDP port 1716; pairing-based integration
tests then report `device not found`. The running daemon was left untouched.

Two code-level issues need fixes and regression tests before this feature is
considered reviewed:

- [Issue 001: reject incomplete host-key state](../../features/issues/001-sftp-hostkey-state-structure.md)
  — missing/null `devices` currently becomes an empty trust map, allowing
  enrollment instead of failing closed.
- [Issue 002: clean stale mounts after a device rename](../../features/issues/002-sftp-stale-mount-name-change.md)
  — pre-mount cleanup checks only the current display-name path, although stale
  mount discovery is keyed by the stable device-ID suffix.

Resolve both reports and update their status with test evidence. The native
macOS/phone checklist above remains for the user after the code issues are
fixed.

## Independent review follow-up

Review status: **changes requested**. The Linux unit suite, vet, Darwin SFTP
test compilation, Darwin vet, cross-build, and `git diff --check` were rerun and
passed. The integration suite did not pass in this environment because the
existing `./bin/kcd daemon` process owns UDP port 1716; pairing-based integration
tests then report `device not found`. The running daemon was left untouched.

Two code-level issues need fixes and regression tests before this feature is
considered reviewed:

- [Issue 001: reject incomplete host-key state](../../features/issues/001-sftp-hostkey-state-structure.md)
  — missing/null `devices` currently becomes an empty trust map, allowing
  enrollment instead of failing closed.
- [Issue 002: clean stale mounts after a device rename](../../features/issues/002-sftp-stale-mount-name-change.md)
  — pre-mount cleanup checks only the current display-name path, although stale
  mount discovery is keyed by the stable device-ID suffix.

Resolve both reports and update their status with test evidence. The native
macOS/phone checklist above remains for the user after the code issues are
fixed.

## Reconnect/action follow-up (issue 006)

The first disconnect-state fix cleared `device.sftp` in KCDBar, but the user
still saw **Unmount** after reconnect and a frozen action until relaunch. The
remaining path was in the daemon, not the label:

- `Device.Disconnect` calls `SftpPlugin.OnDisconnect` synchronously before it
  publishes `device.disconnected`. The old callback ran `Unmount`, and a
  wedged NetFS/WebDAV `umount` could block that event indefinitely. The bar
  therefore kept its previous mounted state.
- `sftp_unmount` ran the release on the IPC worker without a response budget.
  A blocked release left KCDBar's `isPerformingAction` true, which disables
  every quick action until the app restarts.

Implemented:

- Disconnect cleanup now evicts credentials synchronously and starts a single
  background release with a 15 s observation budget; the disconnect event is
  published immediately.
- Releases are coalesced per device. `UnmountContext` bounds caller wait while
  the release continues, and `sftp_unmount` returns a clear timeout instead of
  hanging. A reconnect mount waits for an in-flight release.
- Snapshots omit `sftp` for a disconnected device. An idempotent unmount of an
  already-unmounted device publishes `sftp.unmounted` so a stale client card
  can clear.
- KCDBar's IPC client has bounded command timeouts (30 s default, 60 s mount,
  20 s unmount), preventing any future stuck daemon handler from freezing the
  action state.

Regression coverage: shared in-flight release timeout and `waitForUnmount`
context behavior, disconnect credential eviction, and snapshot omission for an
offline device with a mount supplier.

## Reconnect auto-remount follow-up

The user reported the volume reappearing after reconnect while the bar said
**Mount**, and does not want automatic remount. No daemon path requests a mount
on connect; the retained native session and stale-state adoption explained it.

- Disconnect cleanup stops the native WebDAV/SSH session before releasing the
  kernel mount, so the session's reconnect loop cannot revive the volume.
- `MountedPath` no longer falls through to adopt a native kernel entry without a
  live session, and no longer returns a cached native path whose session is
  gone. If the kernel already dropped it, the cache is cleared and
  `sftp.unmounted` is published.
- Reconnect alone remains mount-free; explicit Mount still requests credentials
  and mounts.
- Added Darwin coverage for the cached/no-live and kernel-dropped native cases,
  plus a cross-platform test for the kcd-native path predicate.

Checks for this follow-up: `gofmt`, `go vet ./...`, `go build ./...`, focused
SFTP/IPC/daemon tests, full `CGO_ENABLED=0 go test ./...`, Darwin arm64
cross-build, SFTP/IPC Darwin test compilation, and `git diff --check` passed.
`-race` was unavailable because the container has no C compiler. Native
Finder/NetFS reconnect behavior remains for the user.
