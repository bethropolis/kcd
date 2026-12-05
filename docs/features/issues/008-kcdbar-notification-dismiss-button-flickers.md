# Issue 008: Notification close button flickers before dismissal

Status: open  
Priority: low  
Area: KCDBar notification card dismissal feedback

## User-observed behavior

Clicking the notification card's **X** causes the X/control to visibly glitch
or flicker briefly, then the notification disappears. The user expects a smooth,
polished close interaction.

## Investigation and fix plan

1. Inspect the current `NotificationCardView` dismiss button, its pressed,
   hover, in-flight, and disabled states; inspect the parent card transition and
   `PanelView` removal/animation state.
2. Trace the sequence from click through `notify_dismiss` IPC response and
   `notification.canceled` event. Identify whether the flicker comes from
   changing the X into a spinner, overlapping button/card animations, duplicate
   removal, unstable SwiftUI identity, or an early optimistic state update.
3. Keep the X visually stable on click unless an intentional, smooth loading
   affordance is needed. Animate the card as one unit and remove it once from
   the authoritative successful dismiss/cancel result. On failure, retain the
   card and show a clear retryable error without flashing the whole card.
4. Preserve hover feedback, VoiceOver label, keyboard accessibility, and
   accurate IPC semantics. Do not claim remote dismissal before the existing
   route/event indicates success.
5. Add/update platform-independent state/transition tests where feasible and
   document the native macOS retest.

## Acceptance checks

- Repeatedly clicking X produces no jitter, double transition, or layout jump.
- The card exits once after actual dismiss success/cancellation.
- A failed dismiss leaves the card visible and usable with clear feedback.
- Hover, keyboard, VoiceOver, and other notification actions remain functional.
- No unrelated panel or application UI changes.

## Verification boundary

The visual interaction needs a native macOS retest. Keep this issue open until
the user confirms the X and card dismissal look smooth in the rebuilt app.

## Resolution (code change, native verification pending)

The flicker came from two state changes on either side of the IPC response:

1. `NotificationCardView` replaced the X button with a `ProgressView` while
   `isDismissing` was true, changing the control identity and layout.
2. `PanelView` cleared the in-flight mark as soon as `notify_dismiss` returned,
   so the X reappeared before the `notification.canceled` event removed the
   card. With the spinner swap, that produced the visible double transition.

Changes:

- The same X stays in the same 24×24 frame for the whole request; it only dims
  and becomes non-interactive. The card dim uses a short, Reduce Motion-aware
  animation.
- The in-flight mark now remains until the authoritative notification list
  removes the item (or a failure clears it). A successful IPC response alone no
  longer makes the X reappear.
- Dismiss no longer collapses an open reply composer, avoiding a simultaneous
  layout jump. The composer is cleaned up when the card is removed.
- `KCDNotificationDismissalState` is a small KCDKit state model with tests for
  duplicate clicks, failure recovery, and retention until list removal.
- VoiceOver keeps the existing dismiss label and gains a “Dismissing” value
  without changing the control.

Linux-capable checks pass (`gofmt`, `go vet`, `go build`, focused and full Go
tests, Darwin arm64 cross-build). KCDBar/Swift was not compiled here. The issue
stays open until the user confirms repeated X clicks, successful dismissal,
failure feedback, hover, keyboard, and VoiceOver are smooth on the rebuilt app.
