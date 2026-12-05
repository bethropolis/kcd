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
