# Issue 010: KCDBar reports offline while the phone is connected

Status: code-fixed, native verification pending  
Priority: high  
Area: Daemon IPC watch subscription ordering and KCDBar connection state

## User-observed behavior

The phone reports connected and can ring the Mac, but KCDBar's menu-bar glyph
shows the offline phone-with-slash icon and the opened panel says the phone is
offline. Commands still work, proving the daemon has a live device connection.
The user is running the daemon manually as `/bin/kcd daemon`.

## Investigation

KCDBar's command connection and watch connection are separate. Ring works
through the command connection even when the watch-derived `DeviceStore` state
is stale.

`internal/ipc/server_watch.go` previously sent the state snapshot and initial
device events **before** subscribing to the event bus. A device connection
published between the snapshot build and `bus.Subscribe` was lost. The client
then retained the snapshot's offline state indefinitely.

This is the same window the existing test helper documents:
`handleWatch` subscribes after the initial writes, so publishing straight after
the request races it.

## Fix

- Subscribe to the event bus before writing the state snapshot and initial
  device events.
- Replay/queued events are de-duplicated by sequence number so an event that is
  both in the ring replay and the subscriber channel is delivered once. This
  avoids duplicate notification banners while closing the gap.
- The initial snapshot remains the first state payload; events published during
  setup are queued and delivered afterward.

## Acceptance and verification

- Connect a phone while KCDBar is starting or its watch is reconnecting; the
  menu-bar icon and panel must become connected without restarting KCDBar.
- Disconnect/reconnect repeatedly; the final state must match `kcd devices`.
- Notification events must not duplicate native banners because of replay/live
  overlap.
- Linux checks cover the daemon change; native macOS retest remains and the
  issue stays open until the user confirms the bar updates.

### Checks run

`gofmt`, `go vet ./...`, `go build ./...`, `go test -count=1 ./internal/ipc`,
full `CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build, IPC Darwin test
compilation, and `git diff --check` passed. `-race` was unavailable (no C
compiler). KCDBar was not compiled here; the native connect/reconnect retest
remains.

## Native Mac investigation — 2026-12-05

The user reported that the phone showed the Mac as connected and could trigger
ring behavior, while KCDBar showed offline. Codex rebuilt/restarted KCDBar and
compared the IPC state with live daemon processes.

Before cleanup, two manual `./bin/kcd daemon --log-level=debug` processes were
running:

- PID 23173 owned the TCP/UDP listeners on port 1716 and had established device
  TCP sessions.
- PID 24850 owned the path KCDBar uses for its IPC socket, reported zero
  connected devices, and advertised TCP port 1717 because port 1716 was already
  taken.
- KCDBar therefore read state from a different daemon than the one receiving
  device connections. This duplicate-instance split explains the reported
  connected-phone/offline-bar mismatch and is separate from the watch snapshot
  race fixed in source.

The `bin/kcd` executable had been built before commit `1c1854e`, which contains
that watch race fix. Codex ran `just build`, stopped both duplicate daemon
processes, and started one daemon from the rebuilt binary. It now owns the IPC
socket and port 1716. KCDBar was terminated and relaunched from
`~/Applications/KCDBar.app` after its successful install build.

At the final check, `./bin/kcd devices --connected --json` returned an empty
array: no paired device had connected to this fresh daemon yet. Two unpaired
desktop peers were connected, so the general `kcd status` connected count is
not proof that a paired phone is online. Native acceptance is pending: reconnect
or trigger the phone's ring action, verify its paired device reports
`"connected": true` via `./bin/kcd devices --connected --json`, and confirm the
bar icon/panel immediately shows it connected. Keep this issue open until that
Mac/phone check passes.
