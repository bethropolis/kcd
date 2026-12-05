# Issue 006: SFTP bar keeps showing Unmount after disconnect/reconnect

Status: open  
Priority: high  
Area: KCDBar SFTP mounted-state events and action label

## User-observed behavior

After disconnecting and reconnecting the phone, the KCDBar SFTP action still
shows **Unmount**. Once disconnect cleanup releases the mount, the action
should show **Mount** so the user can request fresh credentials and mount
again. Codex has not reproduced this on a live Mac/phone.

## Current state path to inspect

- `PanelView` renders Mount/Unmount from `device.sftp?.mounted` and passes the
  same value to `QuickActionsController.toggleSFTP`.
- `DeviceStoreReducer` sets SFTP state on `sftp.mounted` and clears it on
  `sftp.unmounted`. The device-disconnected reducer currently updates
  connection state separately.
- The daemon's SFTP disconnect cleanup should publish the unmounted event after
  it releases the native mount. The reconnect snapshot/event flow must not
  restore a stale mounted flag for a mount that no longer has a live session.

The exact missing edge is not yet proven. Trace a real disconnect through the
daemon event, IPC watch, `DeviceStore`, reconnect snapshot, and rendered action.
Do not fix the label alone while a stale mount/session remains, and do not claim
mounted state from a kernel entry that has no live native session.

## Required investigation and fix plan

1. Confirm the running daemon and KCDBar were rebuilt from the latest checkout.
   Record which process/build was tested.
2. While mounted, disconnect the phone. Observe daemon `sftp.unmounted` event
   and `kcd sftp status`; verify the mount path is gone and native SSH/WebDAV
   resources are closed. If cleanup fails, determine whether the backend still
   considers the mount live and preserve an accurate error/state.
3. Inspect the KCDBar watch reducer and `state.snapshot` contents on disconnect
   and reconnect. Confirm an unmounted state is cleared locally and cannot be
   replaced with a stale `mounted:true` snapshot. Verify event ordering/races
   around disconnect cleanup and immediate reconnect.
4. Fix the source of stale state so the bar action is **Mount** whenever no live
   mount exists, and **Unmount** only when a live mount exists. Ensure click
   routing uses the same truth. Avoid optimistically claiming a mount before the
   mount succeeds; handle failed mount/unmount visibly and consistently.
5. Add deterministic tests for mounted → disconnect/unmounted → reconnect
   snapshot → Mount label/action, plus daemon unmount failure and immediate
   reconnect ordering where practical. Keep per-device SFTP state isolated.
6. Update the implementation report and this issue with actual findings and
   test results. Keep the issue open until the user verifies on macOS.

## Acceptance checks

- Successful mount changes the action to **Unmount** and opens the current mount.
- Disconnect while mounted releases the mount/resources and changes the action
  to **Mount**.
- Reconnect alone does not claim a mount. Selecting **Mount** requests fresh
  credentials and returns to **Unmount** only after successful mounting.
- Manual unmount, remote disconnect, failed mount, daemon restart, and unpair
  each leave the correct action for that device; no stale mount point appears.
- Switching between two devices reflects each device's own mount state.
- Linux-capable automated checks pass; native UI/NetFS/phone checks are listed
  for the user and are not claimed complete without running them.

## Verification boundary

Reducer/event-order behavior can be covered by unit tests. NetFS cleanup and the
bar's live state across phone reconnect require macOS and a paired phone.

## User retest — 2026-12-05

The user tested the latest available bar build and reported:

- **Mount and browse: passed.** The volume appeared in Finder and files were
  readable; the bar changed to Unmount after mounting.
- **Disconnect/reconnect: failed.** After disconnecting and reconnecting, the
  action remained Unmount. Clicking it froze the bar, and the action did not
  return to Mount until the bar was restarted. The user also observed that the
  menu-bar icon showed its discovery state while disconnected/discovering but
  did not visibly change after connection.
- **Manual unmount/remount twice: passed.** The volume and action followed the
  manually initiated operations.
- **Daemon restart while mounted: passed.** The volume disappeared and the
  action changed to Mount.
- **Two devices: blocked.** The user could not start a second mount because
  the bar exposed only Unmount for the available device/action.

These results do not verify the reducer fix above; establish that the user was
running the rebuilt app and daemon before interpreting the result. Reproduce the
disconnect/reconnect path while observing the IPC watch, mount status, request
completion/timeout, and main-actor event processing. Determine whether the
stale Unmount click hangs in the app request path or whether the displayed
state/action is stale. Check the connection icon independently against the
device connection events and rendered presentation state. Do not couple the
icon symptom to SFTP without evidence.

Keep this issue open until a rebuilt KCDBar passes the disconnect/reconnect
case, the connected icon updates, and the two-device action isolation case is
possible and verified.

## Resolution (code change, native verification pending)

The stale label source was local reducer state surviving a disconnect. The daemon
may publish `sftp.unmounted` asynchronously during disconnect cleanup, and a
reconnect snapshot could arrive before the bar had processed the transition.
Clearing SFTP state on `device.disconnected` makes the bar show **Mount**
immediately, while the next snapshot remains the authority for whether a live
mount exists.

- `DeviceStoreReducer.deviceDisconnected` now clears the device's `sftp` state
  alongside `connected`/`connectedSince`.
- Reconnect snapshots still set `sftp` only when the daemon reports a live mount;
  the daemon's native `MountedPath` no longer reports a kernel entry without a
  live session.
- The existing `sftp.unmounted` event still clears state and is idempotent.
- Per-device isolation is unchanged.

Regression coverage added in `DeviceStoreTests`:
`mounted snapshot -> device.disconnected -> no sftp -> reconnect snapshot without
sftp remains nil`.

Checks run:

- `gofmt -l ./cmd ./internal ./pkg` — no output.
- `go vet ./...`, `go build ./...` — pass.
- `go test -count=1 ./internal/plugins/sftp` — pass.
- `CGO_ENABLED=0 go test -count=1 ./...` — pass.
- Darwin arm64 cross-build and SFTP test compilation — pass.

Real Mac/NetFS/phone disconnect and reconnect remain for the user's checklist;
the issue stays open until the bar shows Mount and a fresh mount succeeds.

## Second investigation — stale action and freeze root cause

The retest showed the first reducer fix was not sufficient on the tested build:
after reconnect the action stayed **Unmount**, and clicking it froze the bar
until relaunch. Tracing the real path found two independent sources:

1. **Disconnect cleanup blocked the disconnect event.** `Device.Disconnect`
   calls every plugin's `OnDisconnect` synchronously before publishing
   `device.disconnected`. `SftpPlugin.OnDisconnect` called `Unmount`, whose
   `umount` can block indefinitely on a wedged NetFS/WebDAV mount. While it
   blocked, the bar never learned the device was disconnected, so its local
   SFTP state stayed mounted.
2. **A stale click could wait forever.** `sftp_unmount` ran `Unmount` directly
   on the IPC worker. If the mount was already gone or the filesystem wedged,
   no response was sent; KCDBar keeps `isPerformingAction` true until the
   request resolves, disabling every quick action. That is the observed
   freeze; relaunching discarded the local busy/state.

### Code changes

- `SftpPlugin.OnDisconnect` now evicts credentials synchronously and starts a
  single background release with a 15 s observation budget. The disconnect
  event is no longer delayed by a blocked `umount`.
- Releases are coalesced per device (`unmounts` singleflight). A user retry and
  the disconnect cleanup share one `umount` instead of racing two processes.
- `UnmountContext` bounds how long a caller waits; the release itself continues.
  `sftp_unmount` uses a 15 s IPC budget and now returns a clear error instead of
  hanging. A reconnect mount waits for an in-flight release before mounting.
- `SummarizeDevice` omits `sftp` for a disconnected device, so a snapshot can
  never resurrect a mount whose session is gone.
- An idempotent unmount of an already-unmounted device publishes
  `sftp.unmounted` (while the CLI still gets its distinguishing error), allowing
  a stale client card to clear.
- KCDBar `IPCClient` now has a bounded command timeout (30 s default, 60 s for
  mount, 20 s for unmount and a `timeout` error), so one wedged daemon handler
  cannot leave the panel's action state stuck forever.
- `DeviceStore` exposes `onStateChange`; the status item and panel now refresh
  from an explicit state-commit callback instead of relying on one-shot
  Observation tracking (which is also the suspected status-item path in issue
  007).

### Checks run

- `gofmt -l ./cmd ./internal ./pkg` — no output.
- `go vet ./...`, `go build ./...` — pass.
- `go test -count=1 ./internal/plugins/sftp ./internal/ipc ./internal/daemon` — pass.
- `CGO_ENABLED=0 go test -count=1 ./...` — pass.
- Darwin arm64 cross-build plus SFTP and IPC test compilation — pass.
- `git diff --check` — pass.
- `CGO_ENABLED=1 go test -race` was not runnable: the container has no C
  compiler (`gcc`), so the race detector could not build.
- KCDBar Swift build/tests and the live NetFS/phone sequence remain unavailable
  in this Linux container. The issue stays open until the user confirms:
  disconnect -> **Mount**, reconnect without mounting -> **Mount**, fresh mount
  -> **Unmount**, and clicking a stale Unmount no longer freezes the panel.

## Latest user reconnect clarification — 2026-12-05

On a later reconnect attempt, the user observed the volume remounting
automatically, while the bar action still said **Mount**. The user does not
consider automatic remount on device reconnect practical. Verify whether the
volume is actually mounted in Finder and `kcd sftp status`; do not infer that
from the action label alone.

Expected behavior: reconnecting the phone must not automatically mount its
files. After reconnect, show **Mount** if no live mount exists. If a mount is
intentionally retained and is still live, show **Unmount**. Never show Mount
while a live mount exists, and never show Unmount for a released/stale mount.
Only an explicit user Mount action should establish a new mount and request
fresh credentials. Trace and remove any reconnect-triggered mount request, and
fix state/event reconciliation so the action reflects the verified live mount.
Update regression coverage and native retest steps for both no-auto-mount and
truthful label behavior.

## Reconnect auto-remount clarification — 2026-12-05

The user later observed the volume reappearing after reconnect while the bar
action said **Mount**, and does not want reconnect to remount files. The daemon
never calls a mount request on connect, so the remaining sources were the
retained process-owned native session and stale-state adoption:

- A native WebDAV mount's SSH session has its own reconnect loop. If it stayed
  alive through a device disconnect, the loopback mount could become usable
  again when the phone returned, even though no user mounted it.
- `MountedPath` logged a native kernel entry without a live WebDAV session but
  then fell through to `adoptIfMounted`, which could re-cache and report it.
  Its cached branch also returned a cached native path without checking the
  live session.

### Code changes

- Disconnect cleanup now stops the process-owned WebDAV/SSH session before
  releasing the kernel mount, so its reconnect loop cannot revive the volume.
  The stop and release run in the existing background cleanup, not on the
  disconnect event path.
- `MountedPath` now returns empty for a cached native path with no live session
  and clears the entry when the kernel already dropped it. The no-cache path
  no longer falls through to adoption for a stale kcd-owned native mount.
- SSHFS mounts and explicit mounts from the current process are unchanged.
- Added coverage for the cached-native/no-live case, kernel-dropped cached
  native cleanup, and the cross-platform kcd native path predicate.

### Expected behavior

- Reconnecting a phone never initiates a mount.
- If cleanup released the mount, the bar shows **Mount**.
- If a mount is intentionally still live, only then shows **Unmount**.
- A user click on **Mount** requests fresh credentials and mounts explicitly.

Native verification remains pending; the Linux/Darwin cross-checks are recorded
in the implementation report.

### Follow-up checks

`gofmt`, `go vet ./...`, `go build ./...`, focused SFTP/IPC/daemon tests, full
`CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build, SFTP/IPC Darwin test
compilation, and `git diff --check` passed. `-race` was unavailable because the
container has no C compiler. The issue remains open for the user's Mac/phone
no-auto-remount and label retest.
