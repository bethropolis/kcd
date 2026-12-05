# KCDBar scrollbar visibility and native notification source icons

Status: OpenCode implementation task  
Scope: Fix only the persistent scrollbar visibility and missing source icon in
desktop notification popups.

## User report

The KCDBar panel correctly shows application icons on notification cards, but
the matching macOS desktop popup shows a blank/generic square. Also, when
content overflows the widget, a visible scrollbar appears. The user wants the
widget to remain scrollable with no visible scrollbar and wants the originating
application's actual icon represented in both notification surfaces.

The user-provided request is the acceptance source. Preserve the existing
widget dimensions, layout, notification card design, and all unrelated UI.

## Read first

Read `AGENTS.md`, `handoff.md`, and `bridge.md`, then these audit records:

- `docs/features/issues/011-kcdbar-native-banner-source-icon-not-visible.md`
- `docs/features/issues/012-kcdbar-scrollbar-visible-on-overflow.md`
- `docs/review/kcdbar-authentic-notification-icons/IMPLEMENTATION.md`

The user says the scrollbar issue remains. Treat prior issue 012 resolution
notes as an attempted implementation awaiting successful native confirmation,
not proof that the visible scroller is gone. Issue 011 likewise remains open;
attachment diagnostics exist, but the user still reports a missing popup icon.

## Strict scope

Change only the KCDBar panel scroll indicator presentation and native desktop
notification source-image delivery/rendering. Do not change notification card
layout, typography, actions, reply behavior, panel geometry, media, devices,
Quick Actions, Settings, Quit, or the app's general glass/background styling.

Do not change the global KCDBar app icon to impersonate notification sources.
Do not hardcode application logos, scrape images, or substitute unrelated
icons. The popup must use actual source image data already associated with the
notification when available. A fallback is explicitly requested only for a
genuinely missing/unusable source icon; keep it deterministic and visually
non-blank, and do not treat a generic icon as successful source-icon delivery.

## Issue A: invisible scrollbar, functional scrolling

### Required behavior

- No track or thumb is visible when idle, hovered, actively scrolling, or after
  new content causes overflow.
- Vertical content remains scrollable through mouse wheel and trackpad; touch
  scrolling works where the platform supports it.
- Nested scroll containers are checked and hidden if they belong to this
  widget.
- Keep existing dimensions, layout, padding, content positions, and scrolling
  interaction. Avoid overflow-dependent layout shifts.
- Never use `overflow: hidden` or remove/disable the scroll container to hide
  its indicator.

### Investigation before editing

1. Inspect `PanelView.swift`, its nested scrollable views, and the AppKit
   configurator already added near the main `ScrollView`.
2. Identify at runtime which `NSScrollView`/scroller draws the reported bar and
   whether SwiftUI updates, view reparenting, nested content, or macOS scrollbar
   preferences restore it after the configurator runs.
3. Reproduce with overflowing notifications and observe the indicator during
   active scrolling and hover. Confirm whether the current configurator reaches
   the actual scroll view and remains applied after content/layout changes.
4. Apply the narrowest fix at the actual scroller. Do not modify global macOS
   scrollbar preferences. Keep accessibility navigation and all gestures.

### Acceptance

Short content and overflowing content have no visible scrollbar. Mouse wheel,
trackpad, and supported touch scrolling still reach all content. No indicator
flashes during scroll, hover, or content updates. Nested scrollable surfaces
inside this widget are checked. No layout shift or unrelated UI change.

## Issue B: actual source icon in desktop notification popup

### Required behavior

The same originating application's resolved icon must be used for the in-panel
card and desktop notification presentation wherever macOS supports displaying
that source image. Cover WhatsApp Business, Snapchat, Telegram, multiple apps,
repeated notifications, and missing/unusable source images. Preserve aspect
ratio and avoid pixelation/stretching.

### Investigation before editing

1. Trace the two rendering paths independently: daemon notification event and
   cached source image -> KCDBar card; notification event -> native
   `NotificationController` -> `UNNotificationContent`/attachment -> delivered
   request -> visible banner and Notification Center entry.
2. Verify the tested build contains the current `UNNotificationAttachment`
   path and diagnostics. Record whether `iconPath` is available, readable,
   decoded, accepted as an attachment, retained by the delivered notification,
   and shown by macOS. Do not log notification body or sender content.
3. Verify the source image supplied to the popup is the same validated image
   the card displays, including asynchronous icon updates and repeated
   notification identifiers. Check temporary-file lifetime/copying and
   supported attachment type/format.
4. Identify the precise visible surface in the screenshot. macOS owns the
   banner's leading application identity icon; `UNNotificationAttachment` may
   be rendered in a different attachment surface. Do not claim the source icon
   is displayed in the leading identity slot unless macOS provides a supported
   API for that. Determine what the user's popup layout exposes on the target
   macOS version.
5. If the current attachment is accepted but macOS does not show it in the
   transient banner, establish whether another documented native presentation
   API can show the source image there. Do not fabricate an app icon or change
   KCDBar's app identity. If the exact leading-slot behavior is an OS boundary,
   make the actual source image visible on the native surface macOS supports,
   state the limitation precisely, and leave that acceptance point pending
   rather than marking the whole fix complete.

### Implementation constraints

- Reuse the existing source-icon resolution/cache path; do not add app-name
  mappings or fetch/scrape icons from the network.
- Pass validated source image data safely to the OS notification API. Resolve
  asynchronous image readiness without indefinite waits, duplicate banners,
  duplicate sounds, or notification ordering regressions.
- Keep attachment/file ownership valid for the OS consumption lifetime.
- Use a non-blank, deterministic fallback only when the source image is
  genuinely absent or invalid. Clearly distinguish fallback from authentic
  source icon delivery in logs/review notes.
- Keep logs sanitized; never emit notification content.

### Acceptance

For each available source image, verify that the card and the native
notification's supported image surface show the same authentic source image.
Check WhatsApp Business and Snapchat, multiple apps, repeat/update delivery,
and missing-image behavior. Confirm no duplicate notification or sound and no
blank image when the explicitly requested missing-image fallback applies.
Document any macOS limitation that prevents the source image from occupying the
leading app-identity slot.

## Linux implementation and verification

OpenCode runs in the Linux isolated container. Inspect the SwiftUI/AppKit source
and available macOS SDK declarations, run all relevant Linux-capable tests and
static checks, and add/update regression tests for extracted platform-neutral
policies where feasible. Do not claim native presentation has been tested in
Linux. If Swift tooling is unavailable, record that exact limitation and still
run all other relevant checks.

## Required native macOS verification for the user

List exact steps and expected results in the implementation report:

1. With little content and then many notifications, verify no scrollbar while
   idle, hovering, scrolling, and immediately after content changes.
2. Scroll through all content with mouse wheel and trackpad; test touch if the
   configured hardware supports it. Check nested scrollable notification
   content.
3. Repeat with macOS scrollbar preference set to Automatically and Always;
   the widget indicator must remain hidden without changing the system setting.
4. Trigger WhatsApp Business, Snapchat, and another available app notification.
   Compare the in-panel image with the image visible in the native popup and
   expanded Notification Center entry; note which native surface displays it.
5. Trigger repeated/update notifications and an event with no valid source
   image. Confirm no duplicate banners/sounds and the requested deterministic
   fallback only for missing/unusable images.

## Completion artifacts

Before returning for Codex review, update both issue records with implementation
findings and actual verification. Keep them as audit history. Create
`docs/review/kcdbar-scrollbar-and-native-notification-icons/IMPLEMENTATION.md`
with behavior, files changed, design choices, every check actually run, and
native checks still pending. Do not claim completion for native behavior that
was not verified. Do not push or merge.
