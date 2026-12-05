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
