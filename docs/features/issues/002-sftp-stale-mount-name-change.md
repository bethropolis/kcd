# Issue 002: release stale native mounts after a device rename

Status: fixed  
Priority: medium  
Area: `internal/plugins/sftp/native_mount_darwin.go`

## Finding

Before a fresh native mount, `mountNativeDarwin` calls
`releaseStaleNativeMount` with only `/Volumes/<current-device-name>-kcd-<id>.localhost`.
The mount suffix is stable per device ID, but the display-name prefix can
change. If a mount survived the previous daemon session under the old name and
the phone is renamed before reconnecting, cleanup checks only the new path and
misses the old one. NetFS can then create a second mount while the stale volume
remains mounted and inaccessible. This weakens the restart/remount cleanup
guarantee.

Relevant code:

- `internal/plugins/sftp/native_mount_darwin.go`, `mountNativeDarwin` around
  `expectedMount` / `releaseStaleNativeMount`.
- `nativeMountCandidate` already scans for a kcd WebDAV mount by the stable
  device-ID suffix when the remembered display name is unavailable, but that
  discovery is not used by the pre-mount cleanup path.

## Reproduction

1. Leave a native mount active, then restart kcd so its WebDAV session is gone
   while the kernel mount remains.
2. Change the phone's KDE Connect device name before reconnecting.
3. Request a fresh mount.
4. Observe cleanup target only the new name; the old `/Volumes` entry can
   remain while NetFS mounts the new name.

Current Linux tests cover suffix lookup without a remembered name, but not
pre-mount cleanup when the name changes.

## Required fix

- Before creating the new native mount, find and release every kcd-owned WebDAV
  mount associated with the device ID, using the stable suffix and the existing
  strict filesystem/path/name ownership checks. Never touch unrelated WebDAV
  mounts.
- Keep normal-then-forced unmount semantics and report mounts that remain.
- Add deterministic tests for an old mount name and a new current name, plus
  multiple matching stale entries if the implementation permits them. Verify
  unrelated WebDAV entries remain untouched.
- Run Linux unit tests and Darwin cross-build/test-compilation. Native mount
  behavior still requires the user-run Mac checklist.

## Verification boundary

The ownership and path matching logic is testable on Linux with injected mount
tables. Actual NetFS reuse and stale-volume cleanup must be confirmed by the
user on macOS.

## Resolution

Pre-mount cleanup now releases every kcd-owned WebDAV mount whose name carries
the device's stable hash suffix, so an old display-name prefix no longer hides
a stale volume. The new `kcdNativeMountsForDevice` helper applies the existing
strict checks (filesystem `webdav`, directly under `/Volumes`, kcd name pattern)
before matching the suffix. `cleanupKcdNativeMountsForDevice` feeds those paths
through the existing normal-then-forced unmount flow, and
`releaseStaleNativeMounts(deviceID)` uses it before NetFS mounts. Unrelated
WebDAV mounts and other devices' mounts are never included.

Regression coverage was added in
`internal/plugins/sftp/native_mount_cleanup_test.go`:

- old and new names for one device are both found;
- another device's mount, an unrelated `/Volumes/Work` WebDAV mount, and a
  non-WebDAV entry are excluded;
- cleanup releases both old and new names and leaves unrelated mounts mounted.

Checks run:

- `go test -count=1 ./internal/plugins/sftp` — pass.
- `CGO_ENABLED=0 go test -count=1 ./...` — pass.
- `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` and
  `go test -c ./internal/plugins/sftp` — pass.
- `gofmt -l ./cmd ./internal ./pkg` — no output.

Actual NetFS reuse after a rename still needs the user-run macOS checklist.
