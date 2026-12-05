# KCDBar Notification Center redesign — implementation

Feature brief: [`docs/feature/kcdbar-notification-center-redesign.md`](../../feature/kcdbar-notification-center-redesign.md)

Status: implemented. Go checks and Darwin cross-builds pass. The Linux container
has no Swift toolchain, so KCDBar could not be built or tested here. The
referenced screenshot was not available; the existing KCDBar glass palette and
typography were used.

## Source fields and capability boundary

The daemon notification packet provides `id`, `appName`, `title`, `text`,
`ticker`, `groupName`, `actions`, `conversation`, `silent`, `requestReplyId`,
`time`, and `payloadHash`. It does not provide a stable Android package/bundle
ID, read state, normalized action semantics, or a KCDBar-ready icon URL.

The notification icon is transferred over the existing bounded side channel
(1 MiB cap) and cached in the daemon's per-process icon directory. There is no
generic mark-as-read IPC command. This implementation does not invent a read
state or read acknowledgement.

## Implemented behavior

### Authentic application icons

- Added additive notification event fields `iconPath` and `iconUpdate`. The
  first notification event is published immediately with `payloadHash`; when a
  notification watcher or desktop icon popup needs the icon, the daemon
  fetches/reuses the bounded cached file and publishes an `iconUpdate` event
  containing the daemon-owned path.
- The daemon reuses the existing `fetchIcon` cache and its 1 MiB transfer cap.
  The path is derived only from sanitized app/notification fields, never from a
  phone-supplied path, and remains confined to the daemon icon directory.
- KCDBar validates that the path is a regular file, non-empty, and at most 1 MiB
  before reading it. It never accepts arbitrary paths from the phone.
- Icons are cached in a 64-entry `NSCache` keyed by a validated 32-hex payload
  hash, falling back to the validated path. A changed content hash selects a new
  entry.
- Missing or unreadable icons use a deterministic app-name monogram; an empty
  name uses a neutral notification symbol. Icon updates preserve the original
  notification receive time and list position, and late icon events for canceled
  notifications are ignored.

### Card structure

`NotificationCardView` uses a compact three-part layout:

1. Header: app icon, app name, relative receive time, and dismiss control.
2. Message: latest conversation sender when distinct, secondary title/context
   when distinct, and the message body. Duplicate sender/title/body text is
   suppressed. Collapsed content uses three lines; longer or multiline content
   gets a compact More/Less control.
3. Actions: a labelled Reply control only when `requestReplyId` is non-empty,
   followed by up to two source-provided action buttons and a compact overflow
   menu for the rest. Menu items call the existing action API with the exact
   source-provided string and notification ID.

No fake read state or fabricated action is added. A source-provided “Mark as
read” action is rendered and invoked as an ordinary action.

### Reply, dismiss, and visual states

- Reply expansion keeps the existing draft/phase model: empty sends disabled,
  duplicate sends rejected, sending/sent/failed feedback, draft retained on
  failure, cleared only after IPC success or dismissal. Return submits and
  Escape collapses when not sending.
- Dismiss calls the real `notify_dismiss` route. The card shows a progress state
  while the request is in flight, remains present until IPC acceptance or a
  cancellation event, and does not claim remote removal before that.
- Hover elevation/brightness, restrained expansion, and insertion transitions
  respect Reduce Motion. Card backgrounds respect Reduce Transparency.
- VoiceOver labels cover the app icon, header, message, reply, actions, overflow,
  dismiss, and sending/sent/failed feedback.

### Native delivery

Native Notification Center delivery and its text-input reply path are preserved.
The controller ignores `iconUpdate` events so an icon follow-up does not
duplicate a banner or sound.

## Additive daemon/IPC compatibility

- The notification event gains only optional `iconPath` and `iconUpdate` fields.
  Existing clients ignore them; no command or field meaning changed.
- Icon fetching is bounded by the existing 1 MiB transfer limit and cache path
  confinement. No new dependency was added.
- This is not a delivery or read acknowledgement. The daemon reports only that
  the IPC/phone request was accepted.

## Files changed

Go:

- `internal/plugins/notification/handle.go` — immediate notification event,
  optional icon follow-up for watchers/desktop, no delay to the initial card.
- `internal/plugins/notification/icon.go` — shared validated cache-path helper.
- `internal/plugins/notification/notification_test.go` — icon-update event and
  cache-path regression coverage.

KCDBar:

- `macos/KCDBar/Sources/KCDBar/Views/NotificationCardView.swift` — redesigned
  card, icon loader/cache, message expansion, action overflow, dismiss state.
- `macos/KCDBar/Sources/KCDBar/Views/PanelView.swift` — dismissing state,
  cancellation cleanup, per-card wiring.
- `macos/KCDBar/Sources/KCDBar/Services/NotificationController.swift` — async
  dismiss result, icon-update suppression, icon/hash payload fields.
- `macos/KCDBar/Sources/KCDKit/IPCModels.swift` — optional icon/hash fields,
  notification payload decoding.
- `macos/KCDBar/Sources/KCDKit/DeviceStore.swift` — icon-update in-place update,
  original age/order preservation, canceled-event guard.
- `macos/KCDBar/Sources/KCDKit/NotificationPresentation.swift` (new) — pure
  icon-key, monogram, message de-duplication, and action-overflow rules.
- `macos/KCDBar/Tests/KCDKitTests/NotificationPresentationTests.swift` (new) —
  icon identity/hash changes, fallback, action order/overflow, text de-dup.
- `macos/KCDBar/Tests/KCDKitTests/DeviceStoreTests.swift` — icon-update age/order
  and late-update-after-cancel coverage.

Docs:

- `docs/review/kcdbar-notification-center-redesign/IMPLEMENTATION.md`
- `docs/MACOS_TESTING.md`, `handoff.md`, `bridge.md`

## Checks run

| Check | Result |
|---|---|
| `gofmt -l ./cmd ./internal ./pkg` | no output |
| `go vet ./...` | pass |
| `go build ./...` | pass |
| `go test -count=1 ./internal/plugins/notification ./internal/plugins/mpris ./internal/plugins/sftp` | pass |
| `CGO_ENABLED=0 go test -count=1 ./...` | pass |
| `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` | pass |

Swift checks:

- `swift`, `swiftc`, and `xcodebuild` are not available in the Linux container,
  so `swift build`, `swift test`, and the KCDBar app build could not run.
- `NotificationPresentationTests` and the KCDBar test additions are written but
  unexecuted.
- No screenshot was available, so none is included.

## Pending native macOS / phone verification

These require macOS, Notification Center permission, and real phone apps:

1. Receive notifications from multiple apps with real icon payloads (WhatsApp
   Business, Snapchat, Telegram, Discord where available). Confirm the icon
   matches the source.
2. Send a notification with no icon payload and an unknown app name. Confirm the
   monogram/system fallback, no crash, cached reuse on re-posts, and refresh when
   the content hash changes.
3. Test sender/title/body combinations, long/multiline text, More/Less, and
   compact truncation.
4. Test reply-capable and non-reply notifications: visible Reply only for the
   former, focus, Return/Escape, empty/duplicate prevention, sending, IPC
   success, failure with retained draft.
5. Test source actions, including a source-provided “Mark as read”. Confirm exact
   labels/action strings reach the phone and no read state is invented.
6. Dismiss and remotely cancel: confirm the progress state, cancellation event,
   and final card state. Confirm an icon update does not duplicate a native
   banner or sound.
7. Enable Reduce Motion, Reduce Transparency, and VoiceOver; confirm focus order,
   icon meaning, actions, overflow, and untouched non-notification UI.

## Dismiss-button flicker follow-up (issue 008)

The X was swapped for a `ProgressView` during the request, and the in-flight
mark was cleared as soon as the IPC call returned. That made the X reappear
before the `notification.canceled` event removed the card.

- `NotificationCardView` keeps the same X frame throughout; it dims and
  disables while dismissing instead of changing identity.
- The in-flight mark remains until the authoritative list removal; a failed
  request clears it and leaves the card usable.
- The reply composer is not collapsed during dismissal, avoiding a simultaneous
  layout jump.
- `KCDNotificationDismissalState` centralizes duplicate-request prevention,
  failure recovery, and removal retention, with KCDKit tests.

## Authentic icon follow-up (issue 009)

Real-device Snapchat testing showed the monogram despite the icon path. The
first code-level failure was state loss across notification updates:

- The daemon now remembers the last validated icon path per
  `deviceID|notificationID` and reuses it when an Android update omits the icon
  payload/hash. Cancellation clears the association.
- KCDBar preserves `appIconPath`/`payloadHash` when a same-ID notification update
  omits them, instead of replacing the card and falling back to a monogram.
- Sanitized diagnostics were added for missing payload/hash, invalid sizes,
  failed fetches, unreadable KCDBar paths, and undecodable image data.
- No display-name mapping, scraping, or synthetic icon was added.

Native Snapchat/macOS verification remains; see
`docs/review/kcdbar-authentic-notification-icons/IMPLEMENTATION.md`.
