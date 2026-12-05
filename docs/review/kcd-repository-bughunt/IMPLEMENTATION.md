# Repository bug hunt — implementation report

Request: [`docs/feature/kcd-repository-bughunt.md`](../../feature/kcd-repository-bughunt.md)

Audit record: [`docs/features/issues/013-repository-bughunt-confirmed-findings.md`](../../features/issues/013-repository-bughunt-confirmed-findings.md)

Status: confirmed Linux-capable findings fixed and tested. Native Apple Silicon
ABI, NetFS, and live KCDBar behavior remain unverified.

## Dispositions

### Confirmed and fixed

1. **SFTP root selection** — `selectedVolumePath` and SSHFS path selection now
   accept `/` when no `multiPaths` list exists. Tests cover the root-only peer.
2. **Incomplete/server-stopped SFTP reply** — `Handle` wakes a pending request
   with a prompt error for `serverRunning:false` or incomplete credentials.
   Cached credentials are not replaced by a status packet.
4. **`sftp browse --ro/--no-ro`** — the command now registers `readOnlyFlags()`.
6. **Dead NetFS key** — removed the unused `MountFlags` CFString from
   `mountNetFS`; read-only semantics remain enforced by the WebDAV handler.
7. **Handles-only watch filter** — appending notification types to an empty
   filter no longer turns a broad watch into an allowlist. Test covers default
   battery plus notification events.
8. **Restart cursor** — `EventsSince` reports a gap when the client cursor is
   newer than the current bus sequence; watch clears its stale sent sequence
   after the gap. Test covers the restart cursor.
9. **IPC line allocation and keep-alive** — bounded `ReadSlice` accumulation
   with a clear oversized-request error; read deadline refreshed before each
   keep-alive request. Test covers oversized input.
10. **`WatchSince` structured errors** — preserves daemon error code in
    `*client.Error`, matching `Client.Call`.
11. **Short relative cert filename panic** — uses `filepath.Dir`; test covers
    bare `cert.pem`/`key.pem`.
12. **Broadcaster generation race** — a run only clears controller state if its
    generation still owns the loop.
13. **Pair send failures** — failed request/accept sends clear the stored
    pairing timestamp. Ordering/event elaboration remains unchanged until a
    pairing concurrency failure is proven.
14. **Device lifecycle** — `Connect` copies its callback under the lock before
    invoking it; any writer failure now disconnects the affected session and
    releases the pooled packet.
17. **UTF-8 truncation** — notification bodies and contact display values truncate
    at rune boundaries, with multibyte tests.
18. **Contacts index atomicity** — `saveIndex` writes/fsyncs a 0600 temp file and
    renames it over `index.json`.
19. **Audio rounding** — `wpctl` percentages use `math.Round`; test covers
    `0.29 → 29`.
22. **Attachment ownership** — KCDBar copies the daemon image into an app-owned
    temp PNG before `UNNotificationAttachment` creation.

### Not reproducible / unchanged

- **5 Already-mounted request:** current mount code reuses the existing mount
  and reports mode mismatch. Early credential bypass is an optimization/product
  decision, not a proven correctness bug.
- **20 Empty MPRIS album art:** the caller filters to `kdeconnect:/` URIs and the
  callee returns on empty player/URL; no work occurs.

### Native-only

- **3 NetFS loopback/name resolution**
- **15 CoreGraphics scroll variadic ABI** (switched to non-variadic
  `CGEventCreateScrollWheelEvent2`)
- **16 Unicode keyboard pointer/count ABI** (`uint64` count and kept-alive
  `*uint16` pointer)
- **21 SwiftUI offset mutation** (offset publication is now async/coalesced)
- **22 attachment staging/presentation** (also tracked by issues 011/012)

## Files changed

- `internal/plugins/sftp/native_mount_naming.go`, `mount.go`, `handle.go`,
  `native_mount_darwin.go`, `sftp_test.go`
- `internal/ipc/server.go`, `server_watch.go`, `server_watch_sms_test.go`,
  `server_line_test.go`
- `internal/events/bus.go`, `bus_test.go`
- `pkg/client/client_watch.go`
- `internal/cert/cert.go`, `cert_test.go`
- `internal/discovery/broadcaster_controller.go`
- `internal/plugins/pair/actions.go`
- `internal/device/device_session.go`, `io.go`
- `internal/macinput/input_darwin.go`
- `internal/plugins/notification/handle.go`, `notification_test.go`
- `internal/plugins/contacts/vcard.go`, `store.go`, `contacts_test.go`
- `internal/desktop/audio/backend.go`, `backend_test.go`
- `macos/KCDBar/Sources/KCDBar/Views/PanelView.swift`
- `macos/KCDBar/Sources/KCDBar/Services/NotificationController.swift`
- `cmd/kcd/cli_sftp.go`

## Checks actually run

| Check | Result |
|---|---|
| `gofmt -l ./cmd ./internal ./pkg` | no output |
| `go vet ./...` | pass |
| `go build ./...` | pass |
| focused packages: sftp, notification, contacts, audio, ipc, events, device, cert, pair, discovery | pass |
| `CGO_ENABLED=0 go test -count=1 ./...` | pass |
| `GOOS=darwin GOARCH=arm64 go build ./...` | pass |
| Darwin `go test -c` for sftp, ipc, macinput | pass |
| `git diff --check` | pass |
| `CGO_ENABLED=1 go test -race` | not run: no C compiler |

## Remaining native checks

1. Apple Silicon: scroll wheel/keyboard input through the Mac input path; verify
   no ABI crash and correct deltas/Unicode.
2. macOS: native SFTP mount/name resolution, read-only behavior, host
   validation, and attachment/popup presentation.
3. KCDBar: scrollbar hidden while scrolling, no SwiftUI state-update warnings,
   notification attachment/card behavior, and no duplicate banners.
4. Physical phone: paired SFTP with a root-only peer, incomplete credential
   reply, and notification icon flows.

No native result is claimed as passed here.
