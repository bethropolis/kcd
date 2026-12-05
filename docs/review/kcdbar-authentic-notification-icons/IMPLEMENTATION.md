# KCDBar authentic notification icons — implementation

Feature brief: [`docs/feature/kcdbar-authentic-notification-icons.md`](../../feature/kcdbar-authentic-notification-icons.md)

Issue: [`docs/features/issues/009-kcdbar-app-notification-icon-falls-back-to-monogram.md`](../../features/issues/009-kcdbar-app-notification-icon-falls-back-to-monogram.md)

Status: code changes implemented and Linux-capable Go checks run. Native
Android/macOS verification remains; the Linux container has no phone and no
Swift toolchain, so KCDBar was not compiled or run here.

## Source capability

The KDE Connect Android notification plugin selects the notification's large
icon, falling back to its small/legacy icon, compresses it as PNG, sends the
bytes over the side channel, and sets `payloadHash` to the MD5 of those bytes.
A notification update does not necessarily repeat the icon payload; Android
expects the receiving side to reuse the icon already associated with the
notification. The KCD daemon already had the bounded fetch and cache path; the
follow-up below fixes where that association and the resolved KCDBar card were
lost.

## Findings and changes

### 1. Daemon forgot the icon between payload-less updates

`fetchIcon` only derived a cache filename from the current `payloadHash`, or
from `appName + notificationID` when the hash was absent. If the first post
cached by hash and a later update omitted both the payload and hash (older
Android builds), the daemon could not find the previous file and emitted no
`iconUpdate`.

- Added a per-device/notification remembered path map
  (`deviceID|notificationID` -> last validated cache path).
- A payload-less update now reuses that exact path when the file is still a
  regular, bounded, non-empty file.
- Cancellation forgets the association while keeping the cached file for a
  legitimate re-post.
- Added sanitized debug logs for absent payload/hash, out-of-range sizes, and
  failed downloads. They contain device ID, size, and hash-presence only, never
  notification text.

### 2. KCDBar dropped a resolved icon on a normal notification update

`DeviceStoreReducer` replaced a same-ID notification with the new event. That
event may omit `iconPath`/`payloadHash`, which cleared the already-loaded icon
and showed the monogram. The store now preserves the icon fields from the
existing same-ID card when the new event does not supply them. An explicit new
path/hash still wins.

### 3. Diagnostics for the remaining native boundary

The card now logs when a daemon-supplied icon path is invalid/unreadable or the
file cannot be decoded as an image. These logs omit notification text and make
the installed-app path/decoding boundary visible during the native retest.

No app-name icon mapping, download/scraping, or synthetic logo was added. The
monogram remains only for absent or unusable source icon data.

## Files changed

- `internal/plugins/notification/icon.go` — remembered per-device icon path,
  bounded file reuse, diagnostics.
- `internal/plugins/notification/handle.go` — pass device ID to the fetch and
  forget the association on cancel.
- `internal/plugins/notification/types.go` / `notification.go` — map storage.
- `internal/plugins/notification/notification_test.go` — payload-less update
  reuse, per-device isolation, cancel cleanup.
- `macos/KCDBar/Sources/KCDKit/DeviceStore.swift` — preserve icon fields on
  same-ID updates.
- `macos/KCDBar/Tests/KCDKitTests/DeviceStoreTests.swift` — update-preservation
  regression.
- `macos/KCDBar/Sources/KCDBar/Views/NotificationCardView.swift` — invalid-path
  and decode diagnostics.
- `docs/review/kcdbar-authentic-notification-icons/IMPLEMENTATION.md`,
  `docs/MACOS_TESTING.md`, `handoff.md`, `bridge.md`.

## Checks

Go:

| Check | Result |
|---|---|
| `gofmt -l ./cmd ./internal ./pkg` | no output |
| `go vet ./...` | pass |
| `go build ./...` | pass |
| focused notification tests (remembered path, cancel, hash) | pass |
| `CGO_ENABLED=0 go test ./...` | pass |
| Darwin arm64 cross-build and notification test compilation | pass |
| `git diff --check` | pass |
| `CGO_ENABLED=1 go test -race` | not run: no C compiler |

KCDBar: not compiled here (no Swift toolchain). The new `DeviceStore` test is
written but unexecuted.

## Remaining native checks

1. On macOS with the installed app and paired Android phone, receive a Snapchat
   notification with icon data. Confirm the actual Snapchat icon appears.
2. Receive a notification whose source omits/unblocks no image. Confirm the
   monogram remains, with no fake logo.
3. Let Snapchat update the same notification (e.g. a message change) and confirm
   the icon stays; confirm a changed payload/hash refreshes it.
4. Repeat with another app that sends icon data; confirm reuse across re-posts.
5. Confirm icon follow-ups do not duplicate native banners or reset card
   age/order.
6. If the icon still falls back, collect sanitized daemon debug logs
   (`has_payload_hash`, `payload_size`, fetch errors) and KCDBar icon-path/decode
   logs, plus the Android KDE Connect version and per-app image/notification
   privacy setting. Do not include message text.

Keep issue 009 open until the Snapchat icon is visible in the installed app.

## Live evidence and source limitation

A real `kcd watch --events notification --json` with KDE Connect Android 1.37.5
showed Snapchat notifications carrying `payloadHash` plus an immediate
`iconUpdate` with a valid daemon `iconPath`. The daemon cache/F fetch and IPC
delivery therefore work.

The cached Snapchat image is a valid 96×96 RGBA PNG containing the
notification's white upload/transfer status glyph, not the Snapchat launcher
logo. Android's `NotificationsPlugin.kt` selects `largeIcon`, then `smallIcon`,
then the legacy notification drawable; it never reads the launcher icon. A
transient “Updating messages…” notification supplies only that status glyph.

This means the current protocol source cannot always provide the launcher logo
the user expects. KCDBar should display the supplied glyph when it arrives and
fall back only for absent/invalid data. Additional unified-log diagnostics were
added to determine whether the card receives/merges/applies the follow-up before
concluding that the remaining issue is purely a source limitation.

## Native banner attachment

The user confirmed the KCDBar panel card shows the source image but the native
macOS banner has no logo. `UNNotificationContent` cannot replace the posting
app's leading banner icon, so the supported path is an image attachment.

- `NotificationController` waits up to 2 s only when the initial notification
  declared an icon (`payloadHash`) but the asynchronous `iconPath` follow-up has
  not arrived yet.
- It validates the cached file (regular, 1–1 MiB) and attaches it with
  `UNNotificationAttachment` when posting the native banner.
- If no icon arrives, the banner posts after the bounded wait without an
  attachment. The panel card never waits.
- Icon follow-ups remain banner-free, preventing duplicate banners/sounds.

The leading banner icon stays KCDBar's app icon; the attachment carries the
phone-provided image. Native macOS verification must confirm that Notification
Center displays the attachment and that no duplicate banner appears.

## Native attachment verification additions (issue 011)

The card shows the source image while the native banner still showed a generic
leading icon. The leading icon is owned by macOS and is the posting app's icon;
it cannot be replaced per notification through `UNNotificationContent`.

Added diagnostics around `UNNotificationAttachment` creation and delivery:

- attachment created / failed with a reason / no usable source image;
- delivered notification attachment count.

The attachment now uses an explicit `public.png` type hint, and the source file
validation is shared through `KCDNotificationAttachmentPolicy` with tests for
valid, missing, empty, and oversized files. This verifies whether macOS accepted
the attachment separately from whether its banner layout displays it.

Native inspection must check both the transient banner and expanded Notification
Center. If macOS reports the attachment but does not render it in the banner,
that is a platform presentation limitation; the card remains the reliable
source-image surface.
