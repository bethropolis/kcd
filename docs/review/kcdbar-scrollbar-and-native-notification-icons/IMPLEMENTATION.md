# KCDBar scrollbar and native notification icons — implementation

Feature brief: [`docs/feature/kcdbar-scrollbar-and-native-notification-icons.md`](../../feature/kcdbar-scrollbar-and-native-notification-icons.md)

Issues: [`011`](../../features/issues/011-kcdbar-native-banner-source-icon-not-visible.md), [`012`](../../features/issues/012-kcdbar-scrollbar-visible-on-overflow.md)

Status: code implemented. KCDBar/Swift was not compiled in this Linux
container; native macOS presentation remains unverified.

## Issue A — invisible scrollbar, functional scrolling

### Findings

- The main `ScrollView` previously used `.scrollIndicators(.hidden)`. On macOS,
  `.hidden` can still show indicators when a mouse is connected or the system
  preference is “Always”; `.never` is the visibility value that suppresses
  them regardless of pointing device.
- The backing `NSScrollView` can re-enable its scroller after a one-shot
  configurator layout pass.

### Changes

- `PanelView` uses `.scrollIndicators(.never)`.
- `PanelScrollConfiguratorView` now:
  - locates the enclosing `NSScrollView` after the SwiftUI hierarchy exists;
  - observes `hasVerticalScroller`, `hasHorizontalScroller`, and
    `autohidesScrollers` with KVO;
  - forces scrollers off if SwiftUI re-enables them;
  - retries hierarchy attachment at most three run-loop turns, without polling.

Scrolling remains native; no scroll container or gesture is removed. No global
macOS scrollbar preference is touched.

## Issue B — native notification source image

### Findings

- The daemon delivers a valid `iconPath`; the card already renders it.
- The native leading banner icon is macOS-owned and is the posting app identity
  (KCDBar). `UNNotificationContent` has no per-notification API to replace it.
- `UNNotificationAttachment` is the supported source-image surface; macOS may
  render it in the banner or only in the expanded Notification Center entry.
- Daemon cache files are process-owned and temporary; attachment input should be
  copied to an app-owned file before the OS consumes it.

### Changes

- Validated source images are copied to an app-owned temporary PNG before
  `UNNotificationAttachment` creation.
- Attachments use an explicit `public.png` type hint.
- A deterministic 96×96 monogram fallback is generated and attached only when
  the source is genuinely absent/unreadable or the source attachment cannot be
  prepared. It is logged as `fallback=true` and is not treated as authentic
  source delivery.
- Sanitized diagnostics now report:
  - attachment created, with fallback flag;
  - source-image copy/preparation failure;
  - attachment creation failure;
  - delivered notification attachment count.
- The native banner still waits up to 2 s only when an icon was declared by the
  daemon; the card remains immediate.
- Icon-only follow-ups remain banner-free.

## Files changed

- `macos/KCDBar/Sources/KCDBar/Views/PanelView.swift` — `.never` indicators and
  KVO scroller lock.
- `macos/KCDBar/Sources/KCDBar/Services/NotificationController.swift` — copied
  attachment input, deterministic fallback, attachment/delivery diagnostics.
- `macos/KCDBar/Sources/KCDKit/NotificationAttachmentPolicy.swift` — shared
  source-image validation.
- `macos/KCDBar/Tests/KCDKitTests/NotificationAttachmentPolicyTests.swift` —
  valid/missing/empty/oversized coverage.
- `docs/features/issues/011-kcdbar-native-banner-source-icon-not-visible.md`
- `docs/features/issues/012-kcdbar-scrollbar-visible-on-overflow.md`
- `docs/review/kcdbar-scrollbar-and-native-notification-icons/IMPLEMENTATION.md`
- `handoff.md`, `bridge.md`, `docs/MACOS_TESTING.md`

## Checks run

| Check | Result |
|---|---|
| Swift brace/syntax heuristic on changed Swift files | pass |
| `git diff --check` | pass |
| KCDKit `NotificationAttachmentPolicy` tests | written; not executed (no Swift toolchain) |
| KCDBar build / `swift test` | not run: no Swift toolchain in this container |
| Native macOS scrollbar/UI checks | not run: requires macOS |
| Native Notification Center checks | not run: requires macOS |

The Linux container cannot compile SwiftUI/AppKit or inspect the live native
scroll hierarchy. No Go code changed in this follow-up.

## Remaining native macOS checks

### Scrollbar

1. Short content and overflowing notifications: no track/thumb while idle.
2. Hover, mouse-wheel scroll, trackpad scroll, and touch where available; no
   indicator flash and all content remains reachable.
3. Content updates while the panel is open; no indicator appears.
4. Repeat with macOS Appearance → “Show scroll bars” set to **Automatically**
   and **Always**.
5. Confirm nested notification/media content and VoiceOver scrolling still work.

### Native notification image

1. Trigger WhatsApp Business, Snapchat, and another icon-capable app.
2. Compare the card image with the native popup and expanded Notification Center
   entry; record which surface displays the attachment.
3. Capture the sanitized logs:
   - `native source-image attachment could not be prepared`
   - `native notification has no usable source image`
   - `native notification attachment created (fallback=…)`
   - `delivered native notification attachments …`
4. Trigger a notification with no usable source image; confirm the monogram
   fallback appears and is not described as authentic.
5. Confirm repeat/update notifications do not duplicate banners or sound.
6. The leading banner app-icon slot will remain KCDBar's identity; macOS does
   not expose a per-notification replacement API for it.

Keep issues 011 and 012 open until these native checks are recorded.

## Bug-hunt overlap

- The scroll-offset probe now coalesces updates and publishes them on the next
  run-loop turn, avoiding SwiftUI state mutation while `updateNSView` is
  executing (bug-hunt finding 21).
- Native attachment input is copied to an app-owned temporary PNG before
  `UNNotificationAttachment` creation, so daemon cache ownership/lifetime
  cannot invalidate the OS input (bug-hunt finding 22).
