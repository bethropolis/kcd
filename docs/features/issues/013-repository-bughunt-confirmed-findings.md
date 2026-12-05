# Issue 013: Repository bug hunt confirmed findings

Status: code-fixed, native checks pending  
Priority: mixed  
Area: SFTP, IPC/watch, device lifecycle, contacts/notification text, audio,
macOS input, KCDBar scroll/notification attachment

This report records the disposition of the 22 static-review leads in
[`docs/feature/kcd-repository-bughunt.md`](../../feature/kcd-repository-bughunt.md).
Each item was checked against current source before editing.

## Fixed

1. **SFTP root-only peers.** `selectedVolumePath` and SSHFS remote-root
   selection now use `path`/`body.Path` when no multi-path list exists, including
   `/`, instead of rejecting the peer's sole volume. Tests cover root and
   multi-volume selection.
2. **SFTP server stopped/incomplete credentials.** A pending credential request
   now receives a prompt error for `serverRunning:false` or an incomplete body;
   unsolicited status packets still do not replace cached credentials.
4. **`sftp browse` read-only flags.** The browse subcommand now registers the
   shared `--ro`/`--no-ro` flags before calling `readOnlyOverride`.
6. **Dead NetFS option.** Removed the unused `MountFlags` key creation; the
   empty mount-options dictionary remains intentional.
7. **Watch handles-only filters.** `handles:["notifications"]` no longer turns
   an empty event filter into a notification-only allowlist. A regression test
   verifies battery/default events and notifications both arrive.
8. **Restart resume cursor.** `EventsSince` reports a gap when the client cursor
   is newer than the current bus sequence, and the watch clears the stale sent
   sequence so live events are not suppressed. A test covers the reset cursor.
9. **IPC line allocation/deadline.** Server reads now use bounded `ReadSlice`
   accumulation, reject oversized lines before unbounded allocation, return a
   clear error, and refresh the keep-alive read deadline before each request. A
   test covers the oversized line.
10. **Watch structured errors.** `WatchSince` preserves daemon error codes as
    `*client.Error`, matching `Call`.
11. **Certificate relative filename panic.** `LoadOrGenerate` uses
    `filepath.Dir` instead of unsafe suffix slicing; tests cover bare relative
    `cert.pem`/`key.pem`.
12. **Broadcaster generation race.** An old broadcast goroutine can no longer
    clear `running`/`cancel`/`ownedCtx` for a newer run; a generation check
    guards cleanup.
13. **Pairing failed-send cleanup.** Failed PairAccept and outgoing PairRequest
    sends now clear the pairing timestamp instead of leaving stale state.
    Immediate-response ordering and rejection-event deduplication are preserved;
    deeper live ordering needs native/concurrency verification.
14. **Device lifecycle.** `Connect` snapshots the connect callback under the
    lock before invoking it; any non-timeout writer error now tears down the
    affected connection instead of leaving a zombie session. Packet ownership
    remains unchanged.
15. **macOS scroll ABI.** The variadic `CGEventCreateScrollWheelEvent` binding
    was replaced with non-variadic `CGEventCreateScrollWheelEvent2`.
16. **macOS keyboard ABI.** `CGEventKeyboardSetUnicodeString` now uses the
    pointer signature and `UniCharCount` width (`uint64`), with an explicit
    empty-buffer guard and `runtime.KeepAlive`.
17. **UTF-8 truncation.** Notification bodies and contact display fields
    truncate at valid rune boundaries.
18. **Contacts index atomicity.** `saveIndex` writes a temp file, syncs, closes,
    and renames, preserving mode 0600 and errors.
19. **Audio percentage rounding.** wpctl volume uses `math.Round`; a regression
    covers `0.29` → `29`.
21. **Scroll-offset state mutation.** The Swift offset probe coalesces updates
    and publishes on the next run-loop turn, avoiding SwiftUI state mutation
    during `updateNSView`, with stale-callback guards.
22. **Notification attachment ownership.** The native attachment path copies the
    validated daemon image into an app-owned temp PNG before
    `UNNotificationAttachment` creation; the card still reads the original
    cache.

## Not reproducible / no code change

3. **macOS loopback mismatch.** Native WebDAV uses `127.0.0.1` with a
   `*.localhost` URL; name resolution and NetFS behavior need native macOS
   verification. No unverified bind change was made.
5. **Already-mounted request.** Current mount code still requests credentials
   before lower-level idempotent mount handling. Early reuse could conflict with
   a requested volume or read-only mode; left as a product decision rather than
   silently changing behavior.
20. **Empty MPRIS art request.** Incoming art URLs are filtered to
   `kdeconnect:/`, and `requestAlbumArt` already returns for empty player/URL.
   No packet or work occurs.

## Native verification required

- Apple Silicon scroll/keyboard ABI behavior for findings 15/16.
- macOS NetFS loopback resolution for finding 3.
- Pairing ordering under immediate peer responses for finding 13.
- KCDBar scrollbar and native notification attachment behavior for 21/22,
  already tracked by issues 011/012.

## Checks actually run

`gofmt`, `go vet ./...`, `go build ./...`, focused tests for SFTP, notification,
contacts, audio, IPC, events, device, cert, pairing, and discovery, full
`CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build, and Darwin test
compilation for SFTP, IPC, and macinput passed. `git diff --check` passed.
`-race` could not run because the container has no C compiler.

Native Apple Silicon scroll/keyboard ABI, macOS NetFS/name resolution, pairing
timing, and live KCDBar scroll/attachment presentation remain unverified.
