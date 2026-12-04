# KCDBar media, notifications, and volume UI — implementation

Feature brief: [`docs/feature/kcdbar-premium-media-notifications-volume.md`](../../feature/kcdbar-premium-media-notifications-volume.md)

Status: implemented in the working tree. Go checks and Darwin cross-builds pass.
The Linux container has no Swift toolchain, so the KCDBar package could not be
compiled or tested here. The visual screenshots referenced by the brief were not
available in this session; styling follows the existing KCDBar glass palette.

## Starting point reused

The work builds on the existing `DeviceStore`/`DeviceStoreReducer`, `KCDMediaState`,
`KCDRemoteNotification`, `NotificationController`, `QuickActionsController`,
`PanelView`, `MediaCardView`, and the existing `MediaSwipeScrollMonitorView`.
No IPC or protocol contract change was made. The only daemon change is an
internal metadata merge for sparse remote pause/seek updates.

## Feature 1 — multi-device media carousel

- Added `DeviceStoreReducer.isEligibleMedia` and
  `DeviceStoreReducer.mediaChoices(in:)`. A connected paired device qualifies
  when it has a player and non-empty title and either is playing or reports
  `canPlay`/`canControl` for resume. Eligibility does not use `playbackStatus`,
  which is not part of the KDE Connect MPRIS schema. Disconnected, unpaired,
  empty-title, empty-player, and non-resumable sessions are excluded.
- The daemon accepts protocol-shaped sparse pause packets (`isPlaying: false`,
  no `playbackStatus`) and merges missing metadata, volume, and resume
  capabilities from the previous state. A real session close still arrives as a
  player-list prune, which publishes an empty state.
- `PanelView` now sources its carousel from `mediaChoices`. Selection,
  wraparound, and fallback rules moved to `KCDMediaSelection`, so a disconnect
  resolves to the first surviving eligible player and a new session does not
  steal the current selection.
- `pageMedia` only changes selection; it never sends pause/stop commands to the
  player being left. Transport, previous/next, and seek continue to use the
  selected device ID and player.
- Seek now keeps a pending target (`KCDPendingSeek`) after the drag ends, so the
  bar advances from the requested position instead of snapping back to the old
  cached position. Post-request samples are classified as target-confirmed,
  stale-baseline, or authoritatively different. Only confirmation (within 1.5 s
  of the target timeline) or a sample matching neither timeline clears the
  pending target; a stale sample still on the pre-seek baseline is ignored, which
  removes the reported brief flicker. A 4 s safety hold falls back to the
  authoritative cached state if the phone never reports the seek.
  Phone-originated seeks match neither timeline and win immediately. The pending
  target is scoped to one device, player, and track and is cleared on
  device/track changes.
- Removed the 700 ms `isPagingMedia` lock. The existing scroll monitor already
  limits one page per physical gesture, and the drag gesture fires on end, so
  paging cannot get stuck after a task cancellation or view change.
- Added visible, accessible previous/next controls beside the album artwork
  whenever more than one eligible session exists (dimmed until hover), while
  retaining horizontal wheel/trackpad and drag navigation.
- Plain vertical scrolling over artwork remains volume-only. An explicit
  **Shift + vertical scroll** mapping now pages (down/next, up/previous), and
  the help text documents arrows, horizontal swipe, and Shift-scroll.
- The media-only watch now merges media fields from its initial state snapshot.
  Previously that reducer ignored snapshots, so a new watch could leave the
  carousel empty until a subsequent `mpris.update` event arrived.
- Added direction-aware carousel transitions: outgoing card leaves left/right
  and the incoming card enters from the opposite edge with opacity. The existing
  horizontal-scroll monitor, swipe threshold, and click-drag gesture are kept;
  vertical scrolling over artwork remains reserved for volume.
- Added a discreet `current / total` badge on the artwork only when more than one
  eligible player exists. The single-player layout is unchanged.
- Resetting a card on device change now clears any in-progress seek and syncs
  the volume preview, so a new session never starts with the previous track's
  scrubbed position.

## Feature 2 — interactive notification cards

- Added `KCDNotificationReplyModel` in KCDKit, with per-notification drafts and
  `.idle` / `.sending` / `.sent` / `.failed` phases. It trims only on send,
  rejects empty/unsupported/duplicate sends, clears the draft only after IPC
  success, and keeps it after failure.
- Replaced the plain notification row with `NotificationCardView`:
  - compact frosted-glass card, subtle border/shadow, hover feedback;
  - neutral `app.badge` symbol because the model has no real app bundle ID;
  - real event timestamp when present, otherwise local receive time, displayed
    as relative time;
  - app/sender, title, body, and up to three source-provided actions;
  - a visible Reply control only when `requestReplyId` exists;
  - inline reply field with focus, Return-to-send, disabled empty send, sending
    spinner, “Sent” confirmation, and a red per-notification error;
  - draft retained on failure; dismiss clears local reply state.
- `NotificationController.reply` is now `async throws`, so the panel can report
  the actual IPC result instead of showing an optimistic success. Native
  Notification Center delivery and its text-input reply path still use the same
  `notificationReply` IPC call.
- Notification insertion uses a restrained opacity/top transition, and expansion
  animates. Reduce Motion disables these animations.
- Card background respects Reduce Transparency by falling back to the window
  background color instead of a material.

## Feature 3 — volume feedback

- Restored the original eight horizontal level lines beside the album artwork,
  replacing the newer speaker/percentage glass pill at the user's request.
  `volume == -1` still disables adjustment and shows no indicator.
- Clamping remains 0–100. The existing 240 ms debounce still controls IPC sends;
  the preview updates immediately on each scroll.
- `QuickActionsController.setMediaVolume` now uses a small serial coalescing
  queue instead of the global `isPerformingAction` guard. Rapid changes keep the
  latest target, do not disable transport controls, and avoid redundant sends.
- The HUD starts from the peer's volume when hidden, syncs from real media
  updates while hidden, restarts its dismissal timeout on each adjustment, and
  cancels that task on device change or view disappear. Entrance/dismissal and
  level changes respect Reduce Motion.
- The indicator remains beside the artwork and does not cover transport
  controls. The existing volume scroll catcher still handles vertical input.

## Files changed

KCDBar sources:

- `macos/KCDBar/Sources/KCDKit/DeviceStore.swift`
- `macos/KCDBar/Sources/KCDKit/IPCModels.swift`
- `macos/KCDBar/Sources/KCDKit/NotificationReply.swift` (new)
- `macos/KCDBar/Sources/KCDKit/MediaTimeline.swift` (new)
- `macos/KCDBar/Sources/KCDKit/MediaSelection.swift` (new)
- `macos/KCDBar/Sources/KCDBar/Views/PanelView.swift`
- `macos/KCDBar/Sources/KCDBar/Views/MediaCardView.swift`
- `macos/KCDBar/Sources/KCDBar/Views/NotificationCardView.swift` (new)
- `macos/KCDBar/Sources/KCDBar/Services/NotificationController.swift`
- `macos/KCDBar/Sources/KCDBar/Services/QuickActionsController.swift`

Tests:

- `macos/KCDBar/Tests/KCDKitTests/DeviceStoreTests.swift` — media eligibility
  and exclusion cases, media-watch snapshot hydration for two devices, and a
  live second-device `mpris.update` arrival.
- `macos/KCDBar/Tests/KCDKitTests/NotificationReplyTests.swift` (new) — draft,
  send, duplicate, success/failure retention, prune, and timestamp parsing.
- `macos/KCDBar/Tests/KCDKitTests/MediaTimelineTests.swift` (new) — pending seek
  ticking, clamping, expiry, stale-baseline handling, target confirmation,
  phone-originated seeks, and paused seeks.
- `macos/KCDBar/Tests/KCDKitTests/MediaSelectionTests.swift` (new) — ordering,
  wraparound, fallback, new-session stability, and single-player selection.

Go sources:

- `internal/plugins/mpris/handle.go` — merge missing metadata into sparse
  pause/seek updates.
- `internal/plugins/mpris/mpris_test.go` — paused-update metadata regression.

Review/issue records:

- `docs/features/issues/001-sftp-hostkey-state-structure.md` (resolved)
- `docs/features/issues/002-sftp-stale-mount-name-change.md` (resolved)
- `docs/review/kcdbar-premium-media-notifications-volume/IMPLEMENTATION.md`

## Checks run

Go checks (the same working tree also contains the SFTP review fixes):

| Check | Result |
|---|---|
| `gofmt -l ./cmd ./internal ./pkg` | no output |
| `go vet ./...` | pass |
| `go build ./...` | pass |
| `go test -count=1 ./internal/plugins/mpris ./internal/plugins/sftp` | pass |
| `CGO_ENABLED=0 go test -count=1 ./...` | pass |
| `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` | pass |
| `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go test -c ./internal/plugins/mpris` | pass |
| `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go test -c ./internal/plugins/sftp` | pass |
| `git diff --check` | clean |

Swift checks:

- `swift`, `swiftc`, and `xcodebuild` are not present in the Linux container, so
  `swift build`, `swift test`, and the KCDBar app build could not run.
- A brace/paren balance sanity check was run over the changed Swift files; it is
  not a substitute for a compiler.
- No screenshots were available, so no screenshots are included.

## Pending native macOS verification

These require macOS, SwiftUI/AppKit, and one or more paired phones. They were not
run in this container.

### Media carousel

1. Connect one paired phone with a playing MPRIS session. Confirm the card has
   no page badge or navigation arrows.
2. Connect two and then three paired phones with real sessions. Confirm the
   `1 / N` badge and hover arrows appear and switch players in both directions.
3. Mix a playing session, a paused session (with and without control bits), an
   empty-title session, and a disconnected device. Confirm paused sessions stay
   visible and selectable, while only empty/disconnected/unpaired sessions are
   removed. Pause and resume one session and confirm its metadata does not
   blank; close/reset it and confirm the card goes away.
4. Use a horizontal trackpad scroll, swipe, click-drag, the always-visible
   arrows, and **Shift + vertical scroll**. Confirm one page per physical
   gesture, no diagonal/tiny paging, and that plain vertical scrolling over
   artwork still changes volume only.
5. On each page, use Previous/Play-Pause/Next and seek. Confirm only the selected
   device changes; the device being left keeps its position and playback state.
   Seek forward and backward and confirm the bar timeline jumps to the target,
   keeps advancing while playing, does not flicker back to the pre-seek position
   while waiting, and settles on the phone's reported position. Seek from the
   phone itself and confirm the bar follows without moving another device.
6. Disconnect the selected device while playing. Confirm a deterministic fallback
   to another eligible player or an empty card, with no stale action target.
7. Enable Reduce Motion. Confirm the slide transition is removed.

### Notifications

1. Send a notification with reply support (messaging app). Confirm Reply is
   visible, expands to a focused field, Return and Send both submit, empty input
   is disabled, and a second submission is ignored while sending.
2. Send a notification without reply support. Confirm no Reply control appears.
3. Send a notification with source actions, then use an action. Confirm the
   action reaches the phone.
4. Force an IPC failure (stop the daemon during send or disconnect the device).
   Confirm the draft is retained, the card shows the actual error, and no “Sent”
   state is claimed.
5. Cancel the notification while expanded and while sending. Confirm the card
   disappears without a stale reply target.
6. Confirm native Notification Center banners and their text-input Reply still
   reach the phone. Notification permission must be granted.
7. Enable Reduce Motion/Transparency. Confirm card animation and material
   fallback behave as expected, and VoiceOver can reach dismiss, Reply, Send, and
   actions.

### Volume HUD

1. Play media with a known remote volume. Scroll up/down over the artwork.
   Confirm the horizontal level lines appear beside the artwork and the phone
   volume changes only for the selected player.
2. Check 0 and 100. Confirm clamping and the indicator fills/empties with the
   remote volume.
3. Rapid-scroll and confirm the preview stays responsive, the HUD timeout
   restarts, and only the latest value is sent.
4. Use a player with `volume == -1`. Confirm adjustment is unavailable and no
   percentage is invented.
5. Change the selected device mid-adjustment, then confirm the task is cancelled
   and the new device's HUD starts from its own volume.
6. Confirm the HUD auto-dismisses, reappears immediately on the next adjustment,
   and does not intercept clicks.

### Unchanged areas

Confirm the menu bar item, panel dimensions, device list, Quick Actions,
Settings, background, and glass appearance are unchanged.
