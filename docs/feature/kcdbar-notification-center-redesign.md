# KCDBar Notification Center Redesign

## Status and sequence

This is a focused follow-up feature for the existing KCDBar notification cards.
Read `AGENTS.md`, `handoff.md`, and `bridge.md` first. Check all reports in
`docs/review/` and open entries in `docs/features/issues/` before starting.
Complete/review the active KCDBar fixes and their required native checks before
starting this queued visual redesign. Do not combine this work with the media
carousel, seek timeline, SFTP, or unrelated panel changes.

After implementation, write
`docs/review/kcdbar-notification-center-redesign/IMPLEMENTATION.md` with the
actual design and behavior, files changed, Linux checks run, unavailable Mac
checks, and any source/protocol constraints that remain.

## Goal and strict scope

Redesign only the notification cards and their directly required notification
state/icon support in KCDBar. Retain the existing dark frosted-glass visual
language, ambient colors, panel background, dimensions, positioning, typography
system, and compact density. The notification area should gain clearer
hierarchy, authentic app icons where actual icon data is available, and
discoverable source-provided actions.

Do not change the media player, devices section, Quick Actions, top navigation,
Settings, Quit control, panel geometry, or other application surfaces. Preserve
existing notification delivery, dismiss, reply, action, and accessibility
behavior.

Before editing, inspect `NotificationCardView`, the notification section in
`PanelView`, `KCDRemoteNotification` and its event payload, `DeviceStore`,
`NotificationController`, KCD IPC routes/client, and the daemon notification
plugin's icon-transfer/cache flow. Confirm what is supported by the actual
phone and daemon. Update this brief if the live architecture differs.

## Existing notification data and capability boundary

The current notification event/model contains:

- notification ID, app display name, title, text, optional ticker and group;
- source-provided action strings;
- optional conversation entries (`sender`, `content`);
- optional `requestReplyId`, silent state, optional time and payload hash;
- device ID and a locally interpreted receive timestamp.

The event does **not** currently carry a stable application bundle/package ID,
explicit read state, normalized action types, or a KCDBar-ready icon URL/path.
The Android notification protocol can provide icon bytes through the packet
side channel. The daemon has a bounded icon fetch/cache path for desktop
notifications, but it currently publishes the KCDBar event without a usable
icon reference. Inspect the exact current code and configuration before
choosing reuse or an additive IPC field.

Available real commands are:

- reply using the notification's `requestReplyId`;
- dismiss using the notification ID;
- activate a source-provided action using its actual notification ID/action
  string.

There is no general notification `mark read` command or read-state event in the
current KCD IPC contract. If the phone sends a source action labelled “Mark as
read”, render and invoke that exact action through the existing action route.
Do not add a fabricated read button/state or claim a notification was read when
the phone did not provide a supported action/acknowledgement. If genuine
read-state support is proven necessary and available, propose the smallest
backward-compatible API extension and document why before implementing it.

## Design requirements

### Card structure

Use a compact three-part card with consistent baseline alignment and spacing:

1. **Header:** real app icon, app display name, relative/local receive time,
   and a clear dismiss control. Keep header text single-line and truncate long
   app names gracefully.
2. **Message:** sender when available (prefer the latest actual conversation
   sender), message preview, and secondary title/context when it is distinct
   from the app name. Preserve multiline content with a sensible collapsed
   line limit and a compact way to reveal more when needed. Do not duplicate the
   same text in sender/title/body slots.
3. **Actions:** a prominent Reply affordance only when `requestReplyId` exists,
   followed by source-provided actions. Keep the most useful actions visible;
   place overflow actions in a compact menu only when there are more actions
   than fit. Every menu item must call the existing action API with the exact
   source-provided action string and notification identifier.

Use subtle glass surface, thin border, soft shadow, rounded corners, refined
type scale, and modest hover elevation/brightness. Keep cards compact and avoid
large padding or distracting glow. If there is no message, sender, reply, or
source action, omit that empty row rather than fabricating content.

### Authentic application icons

- Prefer the actual icon bytes attached to the incoming Android notification
  when available. Reuse the existing bounded side-channel receive and cache
  mechanisms where feasible; inspect ownership/configuration so opening the
  KCDBar UI does not unexpectedly duplicate transfers or leak daemon-only file
  paths.
- If using an IPC-provided icon reference or bytes, make it additive and
  backward compatible. Validate size, file type, and cache/path ownership.
  Do not expose an arbitrary phone-controlled path or allow path traversal.
- If the source supplies a trustworthy stable app identity, macOS bundle icon
  lookup may be a fallback only when it resolves that actual application. Do
  not assume Android app display names map to installed Mac apps.
- Cache icon resolution by a stable source identity or validated content hash;
  avoid repeated disk/network lookup during card redraws. Invalidate when the
  content hash changes and bound cache growth consistently with existing cache
  policy.
- Never choose an icon by card position, scrape images from the internet, or
  hardcode a guessed icon mapping based only on a mutable display name.
- For absent/unusable icon data, show a polished fallback: app monogram derived
  from the real app name or a neutral system app symbol. Make fallback state
  accessible and visually consistent.

If the attached screenshot is unavailable in the implementation session, say so
in the implementation report and follow the existing KCDBar styling.

### Reply and source actions

- Keep Reply visible and labelled, with a recognizable reply symbol, only when
  the event has a non-empty `requestReplyId`.
- Expanding Reply shows an inline composer with clear placeholder, focus ring,
  send affordance, Return-to-send, and Escape/collapse behavior where it does
  not conflict with existing panel shortcuts. Focus the input on expansion.
- Disable empty and duplicate submissions. Retain the draft on failure; clear it
  only after the existing IPC call succeeds or the notification is dismissed.
- Show actual in-flight, IPC-accepted, and failed states. “Sent” means the daemon
  accepted the request; do not imply recipient delivery without a protocol
  acknowledgement. Preserve useful error text without leaking private message
  content to logs.
- Render source actions exactly as supplied. Prefer a primary visible action
  when available, with remaining actions in a compact overflow menu. Do not
  guess an action's semantic type from its position. Use a meaningful symbol
  only when a known action label maps unambiguously; otherwise use a neutral
  action symbol.
- Dismiss keeps calling the real `notify_dismiss` route. Show an elegant
  dismissal transition, but do not permanently remove the card or indicate
  successful remote dismissal before IPC acceptance or a cancellation event.
- Treat “Mark as read” as an ordinary source-provided action unless a real
  read-state API is discovered. If invoked, report only the actual IPC result;
  do not maintain a fake read state.
- Preserve native Notification Center delivery and its existing text-input
  reply path. Do not create duplicate replies from an inline send and a native
  action race.

### Visual states and animation

Support visually distinct but compact states:

- newly received/default;
- read only if a real read signal/action result can be represented (otherwise
  omit this state rather than inventing one);
- hovered/focused;
- reply expanded/input focused;
- sending, IPC-accepted, and failed reply;
- no reply capability;
- no extra actions;
- icon loading, unavailable, and fallback;
- dismissing and source cancellation.

Use restrained spring/eased transitions for insertion, hover, reply expansion,
action overflow, read feedback when supported, and dismissal. Keep card geometry
stable; avoid overlap or panel jumps. Respect Reduce Motion and Reduce
Transparency. Ensure VoiceOver labels/order and keyboard navigation cover icon
meaning, app/sender/message, reply, each action, overflow, dismiss, and status
feedback.

## State and implementation guidance

- Reuse `KCDRemoteNotification`, `NotificationController`, and the reply state
  model where they represent real data. Add only the minimum supporting state
  needed for icon loading/cache, overflow, expansion, and reply feedback.
- Keep per-notification reply drafts/phases keyed by the stable existing
  notification identity (`deviceID + notificationID`). Prune state after a
  remote cancellation or dismissal.
- Keep notification event timestamp semantics truthful: use actual source time
  only when valid; otherwise keep local receive time. Do not fabricate a sender,
  app identity, or read state.
- Avoid repeating icon disk access on SwiftUI body evaluation. Use a cache or
  observable loader with bounded lifetime and cleanup. Cancel tasks when cards
  disappear and avoid retaining an unbounded notification/icon history.
- Preserve existing event handling for `notification.canceled`, silent
  notifications, multiple paired devices, and selection/display rules unless
  a narrowly required fix is demonstrated.
- Keep daemon or IPC changes additive. If forwarding the actual notification
  icon requires a daemon change, document the current limitation, size cap,
  cache policy, and backwards compatibility. Do not add a dependency for this
  feature.

## Acceptance and testing

### Automated / Linux-capable

- Add/update model tests for missing icon identity, content-hash changes,
  fallback selection, absent reply ID, action preservation/order/overflow,
  draft retention, duplicate prevention, IPC success/failure, and cancellation
  state cleanup where these can be tested without AppKit.
- Test that actions are passed through unchanged and that no “mark read” state
  is claimed unless a real source action/state supports it.
- Run every package test/build/check that can run in Linux, including
  platform-independent Swift tests/build if the toolchain and target support
  them. Do not skip runnable tests just because AppKit/native UI checks remain.
- If daemon/IPC code changes, run relevant Go unit tests, `go vet`, and the
  applicable build checks. Report actual commands/results, not assumptions.

### Native macOS / phone checks for the review report

1. Receive notifications from multiple real apps (e.g. WhatsApp Business,
   Snapchat, Telegram, Discord where available); confirm the icon matches the
   source when actual icon payload is present.
2. Send a notification with no icon payload and an unknown app name; confirm the
   graceful monogram/system fallback and no crash. Confirm repeated notifications
   reuse cached icons and a changed content hash refreshes the icon.
3. Test sender/title/body, multiline and long messages, and compact truncation.
4. Test a reply-capable notification and one without `requestReplyId`; verify
   visible Reply only for the former, keyboard/focus behavior, loading state,
   successful IPC acceptance, failed IPC with draft retained, and duplicate
   submission prevention.
5. Test source actions including a source-provided “Mark as read” action. Confirm
   action labels and exact selected action reach the phone; confirm there is no
   invented mark-read behavior when no such source action exists.
6. Dismiss and remotely cancel notifications; confirm animation and final card
   state follow actual IPC/event outcomes.
7. Verify Reduce Motion, Reduce Transparency, VoiceOver, keyboard navigation,
   and that all non-notification UI/layout remains unchanged.

## Review report

Create `docs/review/kcdbar-notification-center-redesign/IMPLEMENTATION.md` after
implementation. Record actual source fields/actions discovered, icon resolution
source and fallback, any additive IPC/daemon changes and compatibility rationale,
files changed, tests actually run, screenshot availability, and precise native
Mac/phone checks remaining. Do not mark unavailable icon identity, read state,
or delivery acknowledgement as implemented.
