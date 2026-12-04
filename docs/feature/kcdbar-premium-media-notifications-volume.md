# KCDBar media, notifications, and volume UI

## Sequence

This is the next feature after
[`sftp-macos-lifecycle.md`](sftp-macos-lifecycle.md) is implemented and reviewed.
Do not begin this work while the SFTP feature is still in progress or awaiting
review. Follow the OpenCode workflow in the root `AGENTS.md` and read the active
`handoff.md` before starting.

## Goal and strict scope

Polish three existing KCDBar interactions using the supplied screenshots as
the primary visual reference:

1. Switching among active media sessions from multiple connected devices.
2. Notification cards and their real inline reply/actions.
3. The volume HUD shown while adjusting remote media volume.

This is an upgrade to existing KCDBar behavior, not a new app or backend. Do not
redesign the menu bar item, panel layout, device list, Quick Actions, Settings,
background, or established glass appearance. Preserve current behavior outside
these three areas. Before changing anything, inspect the SwiftUI view tree,
`DeviceStore` state/reducers, IPC models and calls, notification controller,
event handlers, and current animations/styles. Use the screenshots from the
request if available in the implementation session; if they are unavailable,
follow existing KCDBar styling and record that limitation in the review report.

## Existing implementation to build on

- `PanelView.mediaChoices` selects connected paired devices whose media state
  has a non-empty title and is playing or paused. `selectedMediaDeviceID` tracks
  the current choice; `pageMedia(_:)` wraps selection. `MediaCardView` already
  receives `onMediaPage`, handles horizontal scrolling and drag gestures, and
  routes transport and volume actions with the selected device ID and player.
- Each `KCDDeviceSummary` stores its own `KCDMediaState`. `DeviceStore` consumes
  `mpris.update` events, and a separate media watch is enabled while the panel
  is open. The player view already animates selection changes with a short ease
  animation.
- Notifications arrive as actual `notification` / `notification.canceled`
  events. `KCDRemoteNotification` stores the source device, title/body, app
  name, actions, conversation, and optional `requestReplyId`. Inline
  notifications are currently shown for the selected media device (or first
  connected device) in `PanelView`; the system notification delegate also
  supports native text-input replies. `NotificationController` sends real
  dismiss, action, and reply IPC requests.
- `MediaCardView` captures vertical wheel input over the artwork, adjusts a
  local volume preview, debounces `QuickActionsController.setMediaVolume`, and
  shows a small equalizer-style level indicator. Volume is the selected remote
  player's `KCDMediaState.volume`; `-1` means unavailable. The current view has
  no explicit mute API or separate muted field.
- The app targets macOS 14 and uses SwiftUI/AppKit with no third-party UI
  dependencies. Existing glass styling adapts to Reduce Transparency, and
  animation should respect Reduce Motion.

These notes describe the current tree when this brief was written. Verify
current code before editing, especially because the preceding SFTP work may
change shared files or the worktree.

## Follow-up requirements from the user

These are active requirements for implementation and review. Inspect the live
SwiftUI and event code before changing behavior; do not assume the earlier
implementation report already covers them.

The user's latest bar-test regressions are tracked with investigation plans and
acceptance checks in
[`docs/features/issues/003-kcdbar-seek-timeline-reverts.md`](../features/issues/003-kcdbar-seek-timeline-reverts.md)
and
[`docs/features/issues/004-kcdbar-media-carousel-does-not-switch.md`](../features/issues/004-kcdbar-media-carousel-does-not-switch.md).
The user has since reported that paused-session persistence is still missing
(tracked in
[`docs/features/issues/005-kcdbar-paused-session-disappears.md`](../features/issues/005-kcdbar-paused-session-disappears.md))
and horizontal scrolling still does not switch devices (issue 004 is reopened).
Read and resolve these before requesting another user verification pass.

### Keep a paused media session visible

- If a connected, paired device still has an active controllable media session
  but playback is paused, keep its player in the carousel. Pausing must not make
  the media card disappear; the user must be able to press Play/Pause to resume.
- Remove that device from the eligible player set only when its media session is
  actually closed/cleared by the phone, the device disconnects or is unpaired,
  or the session no longer meets verified protocol control/identity rules.
- Determine from actual MPRIS/KDE Connect events and current state reducers how
  a closed session is represented. Do not equate `playing == false` with a
  closed session. Avoid retaining stale track information indefinitely after a
  real session-close/reset event.
- Add deterministic state tests for paused-session persistence, explicit
  session closure, disconnect, and fallback selection. Verify a paused player
  remains selectable among multiple devices.

### Keep the seek timeline synchronized

- The seek bar/widget can send a seek to the phone, but the displayed timeline
  remains at its old position after the phone seeks forward or backward. Trace
  the full path: seek action and target routing, MPRIS/KDE Connect status packet,
  event publication/IPC delivery, `DeviceStore` reducer, and SwiftUI progress
  rendering/timer.
- Fix the actual state synchronization defect so the selected player's elapsed
  position and progress bar reflect the phone's updated position after a seek,
  including external seeks initiated on the phone. Preserve selected
  device/player routing and do not update another device's timeline.
- Keep continuous progress ticking while playing, but do not let a local
  animation/timer overwrite a newer authoritative position update. Handle
  paused state, player switches, missing duration/position, and stale updates
  without timeline jumps or false progress.
- Add deterministic tests for forward/backward seek updates from the device,
  selected-device isolation, and paused/player-switch behavior where the state
  layer permits. Record any behavior requiring a real phone in the Mac checklist.

## Feature 1: multi-device media carousel

### Behavior

- Keep one media card and page its content among eligible connected paired
  devices. Do not add a second playback system or synthesize media state.
- Include devices with a real playing session or a real paused, controllable
  session. Confirm the exact meaning of `canControl`, `playbackStatus`, and
  stale media state in the protocol before refining eligibility. Exclude
  disconnected/unpaired devices and empty/stale track data.
- Support horizontal trackpad/mouse-wheel navigation, touchpad swipe, and
  click-drag only where it works with the existing panel scroll behavior. Keep
  vertical scrolling over artwork reserved for volume. Avoid paging from
  accidental diagonal or tiny gestures; one physical gesture should change at
  most one page.
- Animate outgoing artwork left/right and incoming artwork from the opposite
  edge. Transition title and artist with restrained movement and opacity;
  progress should follow the newly selected session without a visible jump.
  Keep transport controls aligned and usable during transitions. Respect Reduce
  Motion and avoid gesture-lock timers that leave paging disabled after task
  cancellation or view changes.
- Add a discreet `current / total` indicator only when there is more than one
  eligible player. A single eligible session must retain the existing single
  player appearance.
- Previous, Play/Pause, Next, and seek must always target the selected device
  and its current player. Selection must not send commands to, pause, or stop
  the player being left. Preserve each device's independent playback state and
  position. If selection disconnects, immediately select the next valid player
  or remove the card without targeting a stale device.

### Acceptance checks (automated where practical; native interaction on Mac)

- One playing session; multiple sessions on two and at least three devices.
- Mixed playing and paused controllable sessions; non-controllable, empty, and
  disconnected sessions are excluded as appropriate to the actual protocol.
- Wheel, trackpad, swipe and drag paging; vertical volume gesture remains
  vertical-only; panel scrolling and transport controls still work.
- Selected-device transport and seek routing; leaving another device never
  changes its playback.
- Selected device disconnects during playback; deterministic fallback or
  empty state with no stale action target.
- Reduced Motion and the one-player layout.

## Feature 2: polished interactive notifications

### Presentation and actions

- Refine only the notification section/cards in `PanelView` and related
  notification UI. Use compact frosted-glass cards consistent with the current
  palette and typography, with clear app/sender, message, and action hierarchy,
  subtle border/shadow, and restrained entrance/hover/expand feedback.
- Make Reply visibly discoverable on reply-capable notifications. Expansion
  should show an inline field with a clear placeholder, send affordance, focus
  treatment, and keyboard submit behavior. Preserve dismiss and source-provided
  actions. Do not show Reply when `requestReplyId` is absent.
- Provide explicit per-notification default, hover, expanded, focused,
  sending, sent, and failed feedback. Track in-flight replies and errors per
  notification rather than clearing the text and pretending success before the
  IPC request completes. Keep the draft recoverable on failure; clear it only
  after the request succeeds or the user dismisses it.
- Keep native macOS notification delivery and its text-input reply path
  functional. Avoid duplicate reply submission when a keyboard action and Send
  button race. Handle notification cancellation and device disconnection while
  a reply is in flight.
- Use the actual notification fields and source-provided actions. Inspect the
  daemon IPC response semantics: show “sent” only when the request is accepted
  by IPC, and do not claim the phone or recipient delivered the message unless
  the protocol provides that acknowledgement.
- The current model has no explicit app icon or notification timestamp. Use a
  local app icon only when a real identifier is available; otherwise use a
  neutral system symbol. For time, preserve a real event timestamp if one is
  present or record local receive time. Do not fabricate remote metadata or
  change the daemon protocol just to fill a visual slot without a demonstrated
  need.
- Keep cards compact and limit visible history as today unless the existing
  interaction needs a small expansion. Maintain VoiceOver labels, focus order,
  keyboard navigation, contrast, and Reduce Motion/Transparency preferences.

### Acceptance checks (automated where practical; native interaction on Mac)

- Notification with reply ID, notification without reply ID, source-provided
  actions, canceled notification, and silent notification behavior.
- Expand/collapse, focus and keyboard send; empty reply is disabled; repeated
  submission is prevented.
- Sending, IPC success, and IPC failure states; failure retains text and reports
  the actual error without claiming delivery.
- Device disconnect or notification cancellation while expanded/in flight.
- Native Notification Center delivery and its existing text-input reply still
  reach the same real IPC API.

## Feature 3: volume HUD

### Follow-up design direction

The user requested restoring the previous volume feedback after trying the
floating pill. Keep the existing scroll adjustment, debounce, clamping, and
selected-device routing, but render the original compact stack of eight
horizontal level lines beside the album artwork. Do not show the speaker icon,
percentage, or glass pill. This follow-up direction supersedes the pill styling
below.

- Keep the existing vertical scroll-over-artwork volume interaction. Scroll up
  raises and scroll down lowers the selected remote player's volume. Keep
  horizontal gestures for player switching and let unrelated panel scrolling
  propagate.
- Restore the original compact stack of horizontal level lines beside the album
  artwork. Animate the levels from the selected player's volume preview, keep
  the indicator clear of artwork controls, and do not replace it with a pill,
  percentage, or speaker icon.
- Use speaker/mute symbols for low, medium, and high levels. Treat zero as
  silent only if that matches the remote state; do not add a mute toggle unless
  the actual protocol/backend supports it. For `volume == -1`, keep adjustment
  unavailable and do not invent a percentage.
- Preserve clamping to 0–100, event debouncing, and the existing API route to
  the selected device/player. Coalesce rapid changes without delaying visible
  feedback. Reconcile the preview with the next real media-volume update and
  avoid sending redundant values.
- Animate entrance, level changes, and dismissal with a brief spring/ease that
  respects Reduce Motion. Restart the dismissal timeout on each adjustment;
  cancel it safely when the selected device changes or view disappears. A
  second adjustment must show the HUD immediately.
- Do not add a synthetic waveform unless based on real audio data (none is
  currently modeled). Keep the HUD small, translucent, and non-blocking.

### Acceptance checks (automated where practical; native interaction on Mac)

- Scroll up/down, zero and maximum, rapid scroll, unsupported volume, changing
  selected device mid-adjustment, hover exit, and auto-dismiss/reappear.
- Confirm actual actions target the selected remote player and no system-output
  or other device volume is accidentally changed.
- Verify horizontal paging and panel scrolling still behave as before.

## Global constraints

- Change only the three feature areas and the minimal shared state/tests needed
  for them. Do not change the top navigation, panel dimensions/layout,
  device-management section, Quick Actions, Settings, background, or existing
  glass theme. Do not refactor unrelated components.
- Reuse `DeviceStore`, `KCDMediaState`, notification event/state models,
  `NotificationController`, and `QuickActionsController` where they accurately
  represent real state. Do not invent backend capabilities, fake data,
  duplicate functionality, or new dependencies.
- Preserve the Go daemon and IPC contract unless investigation proves an
  additive backend change is necessary. If one is needed, document why and keep
  it compatible with existing clients.
- Avoid leaks from NSEvent monitors, tasks, timers, and animation loops. Follow
  AppKit teardown patterns already used by `MediaSwipeScrollMonitorView`.
- Add or update deterministic tests for state selection and asynchronous
  notification/reply state where practical. In Linux, run every relevant test
  target that can execute there, including platform-independent model/state
  tests; do not skip runnable tests because native UI verification remains.
  Run `swift test -j 1` / `swift build -j 1` if the toolchain and target support
  them. Report actual failures separately from tests blocked by AppKit/SwiftUI or
  other macOS-only frameworks. Run Go checks only if daemon or IPC code changes.
- In the implementation report, list only the native Mac checks the Linux
  environment cannot perform for the user: one/two/three+ active devices and
  disconnects; notification with and
  without reply support, send success/failure, keyboard and cancellation;
  volume up/down/zero/max/rapid input and dismissal; Reduce Motion/Transparency
  and accessibility; and confirm untouched areas of the panel remain unchanged.
  Give setup or permission requirements and expected results. Do not claim these
  manual checks passed unless they were actually run on a Mac.

## Review artifact

After implementation and validation, create
`docs/review/kcdbar-premium-media-notifications-volume/IMPLEMENTATION.md`.
Record the starting code that was reused, exact UI/state behavior implemented,
files changed, checks and outcomes, accessibility/animation considerations,
and any remaining device or visual checks. Include screenshots only when
actually captured. Keep this feature brief as the request and acceptance
criteria; the review report must describe what the implementation really did.
