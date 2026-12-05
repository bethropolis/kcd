# Issue 011: Native macOS notification banner does not show the source app icon

Status: open  
Priority: medium  
Area: KCDBar native Notification Center delivery

## User-observed behavior

The in-app KCDBar notification card displays the WhatsApp Business icon, but
the macOS notification pop-up for the same notification displays a generic
placeholder icon. The screenshots show the source icon in the KCDBar panel and
no source icon in the native banner.

## Existing implementation to verify

Commit `7c479cb` added a validated `UNNotificationAttachment` using the cached
source image and waits briefly for the asynchronous `iconPath` update before
posting the native notification. The app's own bundle icon remains the native
banner's leading application icon. The screenshots show the user-visible
result is still missing the source identity; do not assume the attachment is
visible just because it is assigned in code.

## Investigation and fix plan

1. Confirm the tested KCDBar binary includes the attachment implementation and
   that the source image path read by the card is the same valid image used by
   `NotificationController.post`.
2. Trace a single notification through `postWhenIconReady`, `post`, attachment
   validation/creation, `UNNotificationRequest`, and the delivered notification
   returned by `UNUserNotificationCenter`. Record sanitized fields only; never
   log notification text.
3. On macOS, inspect both the transient banner and the expanded Notification
   Center entry. Determine whether the attachment was accepted and where the
   OS actually renders it. Check supported attachment content types and any
   staging/copy requirements for temporary daemon cache files.
4. Determine whether macOS permits per-notification replacement of the leading
   app icon. Do not assume `UNNotificationAttachment` changes that system-owned
   app icon. If the leading icon cannot be customized, explain the OS boundary
   and make the source image visible through the supported attachment surface
   where the system provides one. Do not alter KCDBar's global app icon to
   imitate each notification's source.
5. Fix a proven delivery/attachment issue if one exists. Keep notification
   content, reply/actions, and the in-app card unchanged. Do not add a guessed
   logo, display-name mapping, or other fallback.
6. Add model coverage for attachment readiness/validation where feasible, update
   the implementation report, and list native macOS checks and any platform
   limitation explicitly.

## Acceptance checks

- The native notification receives the same actual source image shown by the
  KCDBar card, when macOS exposes notification attachments.
- The implementation report distinguishes the system-owned banner app icon
  from the notification's source-image attachment.
- No fabricated logo or unrelated notification/card changes.
- Native banner and expanded Notification Center behavior are tested on macOS.

## Verification boundary

Attachment presentation is controlled by macOS and requires native testing.
Keep this issue open until the attachment behavior is verified and the expected
OS limitation, if any, is documented.

## Attachment diagnostics and shared validation — 2026-12-05

Code inspection confirms the in-panel card and native attachment use the same
daemon image path. Added explicit diagnostics around native attachment creation
and delivery:

- `KCDBar: native notification attachment created`;
- `KCDBar: native notification attachment failed: <reason>`;
- `KCDBar: native notification has no usable source image`;
- `KCDBar: delivered native notification attachments <count>`.

The attachment now specifies the `public.png` type hint so temporary daemon
cache files do not depend on extension/UTI inference. A shared
`KCDNotificationAttachmentPolicy.sourceImageURL` validates the regular file,
non-zero size, and 1 MiB cap for both the card and the native attachment; tests
cover valid, missing, empty, and oversized files.

macOS owns the leading banner icon and it remains KCDBar's app icon. A
per-notification leading-icon replacement is not part of `UNNotificationContent`.
The source image can only be presented through the supported attachment surface
(transient banner if the OS renders it there, otherwise the expanded
Notification Center entry).

Native verification must capture the new attachment logs and inspect both the
banner and the expanded entry. If delivery reports one attachment but the UI
does not show it in either place, that is the documented macOS presentation
boundary rather than a KCDBar fallback.

## User retest report — 2026-12-05

The user reports the desktop popup still does not show the source application's
logo. Keep this issue open and resume it alongside issue 012 under the focused
brief [`kcdbar-scrollbar-and-native-notification-icons.md`](../../feature/kcdbar-scrollbar-and-native-notification-icons.md).
The prior attachment diagnostics and successful in-panel icon are not proof
that the visible native popup surface displays the source icon. Trace the
current build through delivered attachment and the exact visible popup surface.
The user requests a nonblank fallback only when the authentic source image is
actually missing or unusable; a generic fallback does not satisfy authentic
icon delivery. Do not claim the OS-owned leading app identity slot can be
changed without confirming a supported API. Record any platform boundary and
leave that acceptance point pending if the native surface cannot expose the
source artwork there.

## Follow-up implementation — attachment ownership, fallback, OS boundary

The user still reports a blank/generic native popup while the card shows the
source image. The native attachment path was hardened:

- The validated source file is copied into an app-owned temporary PNG before
  attachment creation, so daemon cache cleanup cannot invalidate the OS
  attachment input.
- Attachment creation uses an explicit `public.png` type hint.
- If the source is genuinely absent/unreadable or the source attachment cannot
  be prepared, a deterministic 96×96 monogram tile is generated and attached.
  This fallback is logged with `fallback=true` and is not reported as authentic
  source-icon delivery.
- Sanitized diagnostics report attachment creation, failure, fallback use, and
  the delivered notification's attachment count.

macOS owns the notification banner's leading application-identity icon; that
slot remains KCDBar's app icon and cannot be replaced per notification. A
`UNNotificationAttachment` is a separate surface that macOS may show in the
banner or only in the expanded Notification Center entry. The issue stays open
until the current build's logs and both surfaces are tested on macOS.

## Presentation-path clarification — 2026-12-05

Current source inspection confirms remote notification popups are posted by
`NotificationController` through `UNUserNotificationCenter`; they are not a
custom KCDBar popup window. The in-panel card is a separate SwiftUI view. The
native leading icon is KCDBar's posting-app identity; remote app artwork can
only be attached as notification content where macOS renders it.

The source `Resources/Info.plist` declares bundle identifier
`io.github.bethropolis.kcd.KCDBar` but no `CFBundleIconFile` or
`CFBundleIconName`, and the source Resources directory has no visible `.icns`
or AppIcon asset catalog. `build-app.sh` copies that plist into the bundle.
Treat this as a likely reason for the blank native application identity icon,
but verify the exact built/installed app and running process before concluding.
No approved KCDBar icon asset was found in the source tree during this
inspection; do not fabricate one.

Focused implementation brief:
[`kcdbar-native-notification-app-icon.md`](../../feature/kcdbar-native-notification-app-icon.md).
Issue 012 scrollbar behavior is explicitly outside that brief and remains open.

## Snapchat source-image evidence — 2026-12-05

The user supplied a notification event for `appName=Snapchat`,
`iconUpdate=true`, `payloadHash=eab7b4abdf74e9fa316635954f65657a`; its
notification ID contains Android package `com.snapchat.android`. Codex
inspected the resolved 76×76 RGBA PNG on the user's Mac. It is a generic green
person silhouette, not the Snapchat launcher icon. The file lived in a Mac
temporary directory and is not accessible from OpenCode's Linux container.

This means attachment delivery alone does not establish that the source-app
logo was delivered. Trace the Android-side icon selection and determine whether
the current KDE Connect notification protocol sends the launcher icon
separately from the notification's large/small icon. The Android package name
is not a macOS bundle identifier. Do not use it with `NSWorkspace`, hardcode a
Snapchat logo, or claim this silhouette is the correct app icon. If no
phone-provided launcher icon is available in the current protocol, document the
required sender/protocol change. Detailed task is in
[`kcdbar-native-notification-app-icon.md`](../../feature/kcdbar-native-notification-app-icon.md).

## Bundle icon root cause — 2026-12-05

The blank native popup identity square is explained by the KCDBar bundle, not by
the source-image attachment:

- `Resources/Info.plist` has no `CFBundleIconFile` or `CFBundleIconName`.
- `Resources/` contains only `Info.plist`; there is no `.icns`, `.xcassets`, or
  `AppIcon.appiconset`.
- `scripts/build-app.sh` copies only the executable and plist, so the built
  `dist/KCDBar.app/Contents/` has no `Resources` directory.
- No icon image exists anywhere in the working tree or git history.

macOS owns the leading notification identity icon and resolves it from the
posting bundle, so an icon-less KCDBar shows a blank/generic square even when
the phone image attachment is delivered. The remote image remains an
attachment-only surface.

No approved KCDBar artwork exists, and the brief forbids fabricating or scraping
a logo. The fix is blocked on a project-owned `1024×1024` icon master (or full
`.icns`/asset catalog). Once supplied, it should live at
`macos/KCDBar/Resources/AppIcon.icns`, be copied into `Contents/Resources/` by
`build-app.sh`, and be referenced by `CFBundleIconFile`.

A sanitized launch log now reports the running bundle path, identifier, icon
keys, and resolved icon resource to confirm the installed bundle on macOS.
This issue stays open until an approved icon is wired in and the native popup
is verified.

Report:
[`docs/review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md`](../../review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md).

### User direction and OS constraint — 2026-12-05

The user asked for the notification's own image to be used in the popup. That is
already what `UNNotificationAttachment` does, but the attachment is a separate
content surface. macOS chooses the leading application-identity icon from the
posting bundle and exposes no per-notification override, so the source image
cannot occupy that square without replacing the native notification with a
custom window, which the brief forbids.

The leading blank square is therefore fixed only by supplying a KCDBar bundle
icon, not by the notification image. The source-image attachment remains the
supported surface for the remote app artwork. Native logs now also report the
decoded attachment pixel dimensions to distinguish a bad source image from an
OS presentation choice.

### Communication Notifications research — 2026-12-05

macOS supports a native sender-image treatment through an `INSendMessageIntent`
applied with `UNNotificationContent.updating(from:)`. The sender image replaces
the leading app icon and is badged with a small app icon.

It is gated by the restricted
`com.apple.developer.usernotifications.communication` entitlement and a
provisioning profile, plus `NSUserActivityTypes` for `INSendMessageIntent`.
KCDBar is currently ad-hoc signed (`codesign --sign -`) with no provisioning
profile, so this path would silently fall back to an ordinary notification.
Enabling it requires a Developer ID, an App ID with Communication Notifications
enabled, and a matching profile.

Even then the popup cannot be completely app-artifact-free: macOS badges the
sender image with a small app icon. The feature is also message/call-oriented
and changes conversation grouping, so it should not be applied to every
forwarded notification.

No code was changed for this research. See
[`docs/review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md`](../../review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md).
