# Repository bug hunt: source review and fixes

Status: OpenCode investigation and implementation task  
Source: User-provided static bug hunt; no builds or tests were run for that
review. This brief records the findings as leads to verify in the current
checkout before changing code.

## Instructions

Read `AGENTS.md`, `handoff.md`, and `bridge.md` first. Inspect applicable open
reports under `docs/features/issues/` and implementation reports under
`docs/review/`. Then review the exact source and current tests for every item
below. The user supplied a static source-dump review, so do not blindly apply
its proposed fixes: confirm current behavior, API semantics, and whether newer
code already changed the path. Mark each item confirmed, not reproducible,
already fixed, or needs platform verification, with source/test evidence.

Do not weaken security checks, filesystem path validation, read-only behavior,
event consent boundaries, compatibility, bounded allocation, or cancellation
in order to fix a symptom. Keep fixes small and add regression coverage for each
confirmed bug. Run the relevant Linux-capable tests and checks from `AGENTS.md`;
record the real output/results. macOS ABI, NetFS and KCDBar behaviors require
native macOS verification and must be listed separately.

## Scope and priority

The report covers SFTP mount and CLI behavior, IPC/watch/event replay, pairing
and device concurrency, macOS native input, notification/contact data handling,
contacts persistence, audio rounding, MPRIS, and SwiftUI scroll observation.
Fix only confirmed findings in this list. Do not do unrelated cleanup. The
current active scrollbar/native-notification task remains tracked separately;
coordinate overlapping KCDBar changes and avoid reverting them.

## Findings to audit

### 1. SFTP

1. **Root volume selection (`high`).** `selectedVolumePath` and SSHFS path
   selection may reject `path: "/"` when `multiPaths` is empty, blocking peers
   that expose a single root. Check Android's `/` plus `multiPaths` behavior;
   allow root only when it is the sole reported volume, while preserving
   traversal, absolute-path, and leading-option protections.
2. **Incomplete credentials/server stopped (`medium`).** `SftpBody` has
   `ServerRunning`, but inspect `Handle` and pending-request lifecycle for
   `serverRunning: false` or incomplete credential replies. Ensure a pending
   request receives a prompt, actionable error instead of waiting the full
   timeout. Do not turn malformed or unsolicited packets into success.
3. **macOS loopback address mismatch (`medium; native verification`).** Native
   WebDAV listens on `127.0.0.1` but mounts a `*.localhost` URL. Verify name
   resolution/NetFS behavior on macOS, including IPv6 resolution, before
   changing bind behavior. Preserve host validation and authentication.
4. **`sftp browse --ro/--no-ro` (`medium`).** Confirm whether the browse
   subcommand registers the shared read-only flags before calling
   `readOnlyOverride`; add the flags if missing and cover CLI parsing.
5. **Already-mounted request (`low`).** `RequestAndMount` may request fresh
   credentials before lower-level mount code reuses an existing mount. Decide
   intended behavior for a different requested volume or read-only mode; avoid
   silently reusing an incompatible mount. If an early check is safe, return
   the existing mount without unnecessary phone work.
6. **Dead NetFS key / Finder metadata writes (`low`).** Check whether
   `MountFlags` is created/released but never inserted into `mountOptions` and
   remove only if truly dead. Verify read-only WebDAV Finder metadata overlay
   writes are intentional and cannot mutate remote storage; preserve useful
   Finder compatibility without bypassing remote read-only guarantees.

### 2. IPC, watch stream, and event bus

7. **Notification handle-only watch filters (`high`).** A watch request with
   `handles: ["notifications"]` and no explicit `events` may have notification
   event types appended to an initially empty filter, thereby excluding other
   default events. Confirm filter contract and keep default non-opt-in events
   while adding notification delivery. Preserve opt-in consent rules. Audit
   icon fetch demand separately; do not copy a proposed `notificationsHandled`
   condition unless the subscriber lifecycle proves it is needed.
8. **Resume sequence after daemon restart (`high`).** Event sequence resets
   when a new bus is created. `EventsSince(since)` may not detect `since > b.seq`,
   and watch replay may retain the stale sent sequence and suppress live events.
   Define gap/reset behavior and ensure a reconnecting client receives new live
   events after restart, with a gap signal where appropriate.
9. **Keep-alive timeout and IPC line allocation (`medium`).** Refresh the
   keep-alive read deadline before each request. Bound line reads before
   allocation grows beyond `maxIPCLine`; checking length after `ReadBytes` is
   insufficient. Preserve NDJSON behavior and return a clear oversized-request
   error. Audit concurrent response ordering; public `Session.Call` is
   serialized today, so don't add unnecessary pipelining semantics.
10. **Structured errors in `WatchSince` (`low`).** Match `Client.Call` behavior
    by preserving daemon error codes in `*client.Error` if watch handshake
    responses carry a code. Maintain `errors.Is` compatibility.

### 3. Certificate, discovery, pairing, and device sessions

11. **Short relative certificate filename panic (`medium`).** Check
    `LoadOrGenerate` path handling. Replace unsafe suffix slicing with
    `filepath.Dir` if confirmed, including `cert.pem`, short relative paths,
    and paths without a directory.
12. **Broadcaster stop/start generation race (`medium`).** The old broadcaster
    goroutine may clear `running` after a newer run starts. Associate cleanup
    with its own context/generation and prove that an old run cannot change the
    new run's state or cancellation handle.
13. **Pairing request state/event ordering (`medium`).** Audit ordering of
    timestamp/state mutation and `dev.Send`, failed-send cleanup, and immediate
    peer responses. Ensure watch clients receive rejection events exactly once;
    inspect IPC route behavior before adding plugin events to avoid duplicates.
14. **Device Connect/writer lifecycle (`medium`).** Audit callback access under
    concurrent `Connect`, writer goroutine ownership of its channel/done/session,
    and non-timeout write failures. Ensure a superseded session cannot consume
    the new session's channel, callbacks cannot race, and unrecoverable write
    errors terminate the affected connection without leaking pooled packets.

### 4. macOS native input

15. **Scroll event variadic ABI (`high on Apple Silicon; native verification`).**
    Verify the bound CoreGraphics symbol's C signature and ARM64 calling
    convention. Prefer a supported non-variadic API if available. Check delta
    scaling separately; do not clamp meaningful multi-step input without a
    confirmed product reason.
16. **Unicode keyboard pointer ABI (`high; native verification`).** Verify the
    purego binding for `CGEventKeyboardSetUnicodeString` matches the C pointer
    signature. If changing to a pointer, keep the backing UTF-16 buffer alive,
    handle empty input, and verify on macOS rather than assuming cross-build
    proves runtime ABI correctness.

### 5. Plugins, contacts, audio, MPRIS, and KCDBar

17. **UTF-8-safe truncation (`low`).** Notification body and contact display
    truncation may slice bytes inside a rune. Truncate at valid UTF-8 boundaries
    and retain intended length units/ellipsis behavior.
18. **Atomic contacts index (`low`).** `saveIndex` may overwrite
    `index.json` non-atomically. If confirmed, use temp-file, sync, and rename
    semantics consistent with repository file-state rules, preserving mode and
    error reporting.
19. **Audio percentage rounding (`low`).** `int(value * 100)` can round a
    representable percentage down due to floating-point precision. Confirm
    expected clamping and rounding semantics, then use explicit rounding and
    boundary tests.
20. **Empty MPRIS album art request (`low; verify`).** `handle.go` may launch
    `requestAlbumArt` for empty URL; inspect callee guards and call sites. The
    current callee may already return for empty player/URL, so do not label this
    a bug if no packet or work occurs.
21. **SwiftUI state mutation during view update (`low/medium; macOS`).**
    `ScrollOffsetProbeView.attachToScrollView` may synchronously publish offset
    while `updateNSView` is executing, mutating SwiftUI state during view
    update. Verify runtime warnings and lifecycle. If dispatching asynchronously,
    coalesce/deduplicate values and avoid stale callbacks after detachment.
22. **Notification attachment source URL ownership (`low/medium; macOS`).**
    `UNNotificationAttachment` may move/copy its input URL. Current
    `KCDNotificationAttachmentPolicy.sourceImageURL` appears to return the
    daemon cache path directly. Verify framework ownership behavior and whether
    posting deletes or relocates a cache file the in-panel card still needs.
    If a staged copy is required, scope it to native notification delivery and
    clean it safely after OS consumption.

## Validation and report

- Add a regression test for every confirmed platform-independent bug.
- Run relevant Go package tests, then repository checks available in Linux; do
  not report tests that were not run.
- Use Darwin cross-build/static checks where available for build-tagged Go code.
- Keep Apple Silicon ABI, NetFS/mount resolution, and live KCDBar behavior in a
  clearly labeled native macOS checklist.
- Update affected issue reports rather than deleting them. For newly confirmed
  issues, create focused reports under `docs/features/issues/` and link them
  here.
- Create `docs/review/kcd-repository-bughunt/IMPLEMENTATION.md` with each
  finding's disposition, evidence, files changed, tests/checks and outcomes,
  and remaining Mac/device steps. Do not mark unverified findings as fixed.
