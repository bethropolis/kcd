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
