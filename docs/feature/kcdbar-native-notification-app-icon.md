# Fix KCDBar native notification application icon

Status: OpenCode investigation and implementation task  
Scope: Fix only the missing/blank icon shown by the desktop notification popup.

## Confirmed presentation architecture

The current remote notification popup is delivered through
`UNUserNotificationCenter` by `NotificationController`; it is not a custom
SwiftUI notification window or KCDBar `NSPanel`. KCDBar's in-panel
`NotificationCardView` is a separate SwiftUI rendering path and already reads
the phone-provided `appIconPath`.

Native macOS owns the leading notification application identity icon. It
represents the app that posted the notification (KCDBar), not WhatsApp,
Snapchat, or another remote source app. `UNNotificationAttachment` is the
supported content attachment path for source artwork; it does not override the
system-owned app identity icon.

Current checkout evidence to verify while implementing:

- `NotificationController.post(_:)` creates a `UNMutableNotificationContent`
  and attaches an image made from the notification's source `appIconPath`.
- Attachment input is staged by `copiedAttachmentURL(from:)`; the code logs
  attachment creation/delivery and creates a monogram attachment only if the
  real source image is missing/unusable.
- `macos/KCDBar/Resources/Info.plist` has bundle identifier
  `io.github.bethropolis.kcd.KCDBar` but no `CFBundleIconFile` or
  `CFBundleIconName` entry.
- `macos/KCDBar/Resources` currently contains only `Info.plist`; there is no
  visible `.icns` file or `.xcassets` AppIcon catalog in the checkout.
- `scripts/build-app.sh` copies the executable and this Info.plist into the app
  bundle, then signs it. Verify whether any generated or installed bundle adds
  an icon through another path; do not assume the source plist matches the
  currently running app.

The user reports the in-app card has its source app image, but the desktop popup
shows a blank placeholder. Identify whether the blank square is the native
KCDBar application identity icon or the source-image attachment area. Do not
assume these are the same surface.

## Concrete Snapchat event supplied by the user

The user supplied a notification event with `appName: "Snapchat"`,
`iconUpdate: true`, and `payloadHash:
eab7b4abdf74e9fa316635954f65657a`. The notification ID contains the Android
package `com.snapchat.android`. Its resolved path on the user's Mac was
`/var/folders/wr/11z9rgx12cb1nc486bpmqwmw0000gn/T/kcd-notif-icons-2297955330/eab7b4abdf74e9fa316635954f65657a.png`.
Codex inspected that file: it is a valid 76×76 RGBA PNG showing a generic green
person silhouette, not the Snapchat launcher/application logo. The path is in
the user's Mac temp directory and is not expected to be accessible in OpenCode's
Linux container; use the recorded observation rather than assuming the file is
present there.

Trace how this image was selected on the phone and fetched/cached by the daemon.
Determine whether the existing KDE Connect notification protocol provides the
source application's launcher icon separately from the notification image.
The visible in-panel icon and native attachment can be faithfully displaying
the provided bytes and still not be the app logo the user requested. Do not
label this case successful source-app icon delivery. The package name is
available in this sample's notification ID but is Android identity, not a
macOS bundle identifier; do not pass it to `NSWorkspace` as if it identified a
Mac application. If the phone protocol does not provide the launcher icon,
report the exact sender/protocol change needed rather than mapping app names to
invented logos or claiming the existing generic silhouette is correct.

## Read first

Read `AGENTS.md`, `handoff.md`, `bridge.md`, issue
[`011-kcdbar-native-banner-source-icon-not-visible.md`](../features/issues/011-kcdbar-native-banner-source-icon-not-visible.md),
and the icon implementation report
[`kcdbar-authentic-notification-icons/IMPLEMENTATION.md`](../review/kcdbar-authentic-notification-icons/IMPLEMENTATION.md).
The prior combined scrollbar/icon task is superseded for this work: scrollbar
behavior is explicitly out of scope here and remains tracked separately as
issue 012.

## Investigation

1. Reconfirm the popup source in the running build: trace remote notification
   events through `NotificationController.handle`, `postWhenIconReady`,
   `notificationAttachment`, and `post`; identify whether any other code path
   posts these popups. Do not implement a custom popup.
2. Inspect the built and installed `.app` bundle, not just source files:
   `Info.plist`, icon resource/catalog, code signature, bundle identifier,
   executable path, and the process currently delivering notifications.
   Confirm that the opened app bundle is the one being tested and that stale
   KCDBar processes or duplicate app copies are not responsible.
3. Determine what the screenshot's blank square represents. Record separately:
   - the system-owned KCDBar application identity icon;
   - the remote source application's attached image shown in notification
     content, when macOS chooses to render it.
4. Trace actual source data from card to native notification. Log only
   sanitized diagnostics: source app name, source bundle identifier if the
   event actually provides one, resolved application URL if lookup is used,
   source image path validity, image dimensions, attachment copy/creation
   result, delivered attachment count, and which actual image surface the OS
   displays. Never log notification title/body, sender, or reply content.
5. Inspect existing app identity artwork before adding configuration. Do not
   invent, scrape, or silently substitute a brand icon. If no approved KCDBar
   icon asset exists, record this as a missing project asset and request/propose
   a concrete asset requirement instead of fabricating one.

## Implementation requirements

- Do not build a custom popup and do not use `NSWorkspace`/running-app icon
  lookup for the native leading icon. The system chooses that icon from the
  posting app bundle; use the remote source image only as supported notification
  content attachment.
- If the actual built bundle lacks valid app icon metadata/resources, wire the
  existing approved KCDBar app icon into the asset catalog/bundle and build
  configuration. Ensure install/build scripts copy/compile it into the final
  `.app`, and verify the installed bundle's icon metadata/resource and code
  signature. If no approved artwork exists, do not create a placeholder logo;
  document the blocker clearly.
- Keep source app image attachment using the actual notification-provided image
  already used by the in-panel card. Do not map app names to hardcoded logos or
  scrape the network. Preserve staging/copy ownership so posting cannot move or
  delete the daemon's cache image.
- Keep any requested fallback limited to genuinely missing/unusable remote
  image data. Identify it as a fallback in diagnostics; never count it as
  authentic source icon delivery. Do not claim that fallback changes the
  system-owned KCDBar identity icon.
- Do not change notification card styling, reply controls, mark-as-read,
  actions, scrollbar behavior, media, volume, Quick Actions, devices, Settings,
  or any other application layout.

## Acceptance and verification

Linux container work: inspect and update build resources/scripts, run all
relevant Linux-capable checks, and report actual results. Native notification
appearance and app bundle icon resolution must be verified on macOS; do not
claim those passed in Linux.

On macOS, with the exact installed bundle/process under test:

1. Inspect the app's effective icon in Finder/Dock and the bundle's
   `Info.plist`/resource contents. Confirm native notifications identify KCDBar
   with its configured app icon rather than a blank placeholder.
2. Trigger WhatsApp Business and Snapchat notifications. Confirm the native
   popup identifies KCDBar as the posting app and inspect both transient banner
   and expanded Notification Center for the source-image attachment. Compare
   with the matching in-panel card.
3. Verify source icon path, decode dimensions, staged-copy success, and delivered
   attachment count using sanitized logs; never include message text.
4. Repeat notifications and test missing/unusable source image. Confirm no
   blank attachment tile where fallback is explicitly used, no duplicate
   banner/sound, and no loss of cached icon for the in-panel card.
5. If macOS does not expose attachments in the transient banner, record the
   actual system boundary and whether expanded Notification Center exposes it.
   Do not call the OS-owned leading icon a remote-source icon.

Before review, update issue 011 and create
`docs/review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md` with the
actual root cause, bundle inspection evidence, files changed, checks run, and
native verification still pending. Keep issue 011 open until the user confirms
the installed app and popup behavior. Do not push or merge.
