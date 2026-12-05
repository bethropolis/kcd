# KCDBar native notification application icon — implementation report

Feature brief:
[`docs/feature/kcdbar-native-notification-app-icon.md`](../../feature/kcdbar-native-notification-app-icon.md)

Issue:
[`011-kcdbar-native-banner-source-icon-not-visible.md`](../../features/issues/011-kcdbar-native-banner-source-icon-not-visible.md)

Status: investigation complete, root cause identified, build/asset blocker
documented. No app artwork exists in the repository, so no icon was added and
the blank application-identity slot is **not fixed yet**. Native verification
remains.

## Root cause

The native notification popup is posted by `NotificationController` through
`UNUserNotificationCenter`; there is no custom KCDBar popup window. The leading
square in that popup is the posting application's identity icon owned by macOS,
and macOS resolves it from the KCDBar bundle. The checked-in bundle has no app
icon at all:

- `macos/KCDBar/Resources/Info.plist` has no `CFBundleIconFile` and no
  `CFBundleIconName`.
- `macos/KCDBar/Resources/` contains only `Info.plist`; there is no `.icns`,
  `.xcassets`, or `AppIcon.appiconset`.
- `macos/KCDBar/scripts/build-app.sh` copies only the executable and
  `Info.plist` into the bundle; it never creates `Contents/Resources` or copies
  icon data.
- The generated `dist/KCDBar.app/Contents/` in this checkout contains only
  `MacOS/KCDBar`, `Info.plist`, and `_CodeSignature` — no `Resources`.
- A case-insensitive search of the working tree, and of every path ever recorded
  in git history, found no `.icns`, `.png`, `.svg`, `.jpg`, or `.jpeg` file.

With no icon metadata or resource, macOS has nothing to draw in the leading
identity slot, which is consistent with the reported blank placeholder. The
bundle identifier (`io.github.bethropolis.kcd.KCDBar`) is present and stable, so
this is not a bundle-identity mismatch.

The remote source image is a separate surface: `NotificationController` still
validates the phone-provided image, copies it to an app-owned temporary PNG, and
attaches it with `UNNotificationAttachment`. macOS may render that attachment in
the transient banner or only in the expanded Notification Center entry; it does
not and cannot replace the leading app-identity icon. The blank leading square
is therefore the missing KCDBar identity icon, not a failure of the source-image
attachment path.

## Blocker: no approved artwork

The brief forbids inventing, scraping, or substituting brand artwork. No KCDBar
icon asset exists in source, packaging, docs, or history, so there is nothing
legitimate to wire in. The required asset is:

- a project-owned, appropriately licensed `1024×1024` PNG master (recommended),
  converted to `AppIcon.icns` with the standard 16–1024 px slots, or a compiled
  `AppIcon` asset catalog;
- installed at `macos/KCDBar/Resources/AppIcon.icns` (or an equivalent asset
  catalog), copied by `build-app.sh` into `Contents/Resources/`, with
  `CFBundleIconFile` set to `AppIcon` in `Info.plist`, then re-signed.

Until that artwork is supplied or explicitly approved, adding a metadata key
that points at a nonexistent file would not improve the result, and generating a
placeholder logo would violate the brief.

## Source change made

`KCDBarApp.swift` now logs sanitized bundle identity at launch:

```
KCDBar: bundle identity path=… id=… iconFile=… iconName=… iconResource=…
```

This confirms which installed bundle/process is actually posting notifications
and whether its icon metadata/resource resolves. It never logs notification
content.

## Checks run

- Static inspection of `NotificationController`, `Info.plist`, `build-app.sh`,
  `install-app.sh`, `dist/KCDBar.app`, the working tree, and git history.
- No Swift toolchain, macOS runtime, `plutil`, `mdls`, or `codesign` is
  available in this Linux container, so KCDBar was not compiled or run and the
  bundle metadata was compared as text only.
- The Xcode/Swift test suite and `scripts/build-app.sh` were not executed.

## Native verification pending

1. Run the installed bundle and read the new `bundle identity` log; confirm the
   path, identifier, and icon fields of the process actually posting.
2. After an approved icon is wired in: verify Finder/Dock icon, `plutil -p` and
   `ls Contents/Resources`, and that native notifications show KCDBar's identity
   icon instead of a blank square.
3. Trigger WhatsApp Business and Snapchat notifications; check the transient
   banner and expanded Notification Center for the source-image attachment, and
   compare with the in-panel card.
4. Confirm the leading icon is KCDBar's identity, not the remote app logo; the
   remote logo remains attachment-only.
5. Test a notification with a missing/unusable source image and confirm the
   logged fallback, no blank attachment tile, and no duplicate banner/sound.

## User direction: use the notification's own image

The user asked to use the image delivered with the notification. That is
already the attachment path: the phone-provided icon is validated, staged to an
app-owned file, and attached to the native notification. It cannot fill the
leading application-identity square. macOS resolves that square from the
posting bundle and provides no per-notification override; putting the source
image there would require a custom popup, which the brief excludes and which
would no longer be a native notification.

So the blank leading square cannot be fixed with the notification image. It is
fixed only by giving the KCDBar bundle an identity icon, which does not exist in
the project. The attachment remains the supported way to show the source image,
typically in the expanded Notification Center entry when macOS chooses not to
show it in the banner.

Added decode diagnostics for the attachment source:

```
KCDBar: native source image pixels WxH
KCDBar: native source image failed to decode
```

These distinguish an invalid phone image from a valid attachment that macOS
does not render on a particular surface. They log dimensions only, never the
path or notification text.
