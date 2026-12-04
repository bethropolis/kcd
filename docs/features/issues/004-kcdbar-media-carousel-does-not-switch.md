# Issue 004: media carousel does not switch to another active device

Status: open (code change awaiting native retest)  
Priority: high  
Area: KCDBar carousel eligibility and horizontal scroll handling

## User-observed behavior

While media was playing on another connected device, the user hovered over the
album artwork and tried scrolling, but the other device's media player did not
appear. Codex has not independently reproduced this behavior. The gesture
direction and whether the hover arrows were visible were not specified.

## Latest user retest

The user now explicitly reports horizontal scrolling still does not switch
between two playing devices. This supersedes the earlier assumption that adding
Shift+vertical scrolling and visible arrows resolved the issue. The code
changes remain in place, but the behavior is unverified and the issue is
reopened.

## Current behavior to account for

- `PanelView.mediaChoices` is derived from connected paired devices with an
  eligible media state. The selected player changes through `pageMedia`.
- `MediaSwipeScrollMonitor` only pages when horizontal scroll delta is larger
  than vertical delta. A vertical gesture over the artwork is reserved for
  volume adjustment by `VolumeScrollView`.
- Hover navigation arrows are also available when there is more than one
  eligible media session.

Do not remove vertical volume scrolling or silently change the gesture contract
without verifying the user's intended gesture and preserving the volume action.

## Required investigation and fix plan

1. Confirm the running KCDBar app is built from the current source and includes
   the latest carousel changes. Compare installed app path/build timestamp with
   the checkout and record what was tested; do not assume the running app has
   the new code.
2. Reproduce with two paired, connected devices that each have a real playing
   session. First inspect the visible `current / total` indicator and arrows.
   Then inspect `DeviceStore`/`mediaChoices` and confirm both devices have
   non-empty player/title data. If the UI count is one or the second session is
   missing, trace its player-list and `mpris.update` events through snapshot
   hydration and the reducer; fix the missing/stale state path rather than
   guessing at gesture handling.
3. If both sessions are eligible, click each visible arrow. If arrows fail,
   trace `pageMedia`, selection resolution, and view identity/transition first.
   Then test trackpad horizontal scroll, mouse horizontal wheel, and vertical
   wheel separately. Confirm event coordinates, window identity, hit testing,
   delta direction, phase/momentum handling, and one-page-per-gesture behavior
   in `MediaSwipeScrollMonitorView`. Check whether the background representable
   spans the visible artwork/card and remains installed after view transitions.
4. Make horizontal paging discoverable and reliable for the existing supported
   gesture types. Keep vertical wheel volume behavior intact. If an ordinary
   vertical-only mouse wheel is the user's intended switch gesture, document and
   implement an unambiguous modifier/gesture mapping that does not collide with
   volume; retain visible arrow controls as a reliable fallback.
5. Ensure `mediaChoices` and `selectedMediaDeviceID` update deterministically
   when a second session appears, and after a selected device disconnects or
   closes its session. Avoid selection changes that target or stop the player
   being left.
6. Add platform-independent tests for multiple eligible devices, ordering,
   selection wrapping/fallback, and new media-state event arrival. Exercise
   native NSEvent/SwiftUI gestures on macOS and record the exact tested gesture
   and expected result.

## Acceptance checks

- With two devices actively playing, both are represented in the carousel and
  the `1 / 2` indicator (or current equivalent) is shown.
- Both hover arrows switch between devices and update artwork, metadata,
  progress, and selected-device control routing.
- Horizontal trackpad and horizontal wheel gestures switch exactly one page per
  gesture. Vertical wheel retains volume behavior. If a distinct vertical-wheel
  switch mapping is adopted, its modifier and behavior are explicit.
- The other device remains independently playing, and disconnect/close during
  selection chooses a valid fallback without stale action targets.
- Run Linux-capable automated checks. Native mouse/trackpad interaction and the
  physical two-device scenario remain Mac/device checks unless actually run.

## Verification boundary

The user observed this on the running bar. Reproduction with real simultaneous
media sessions and native scroll events requires macOS and two connected media
devices. Do not report it as fixed based only on state tests.

## Resolution

The following code changes were attempted, but they did not resolve the user's
latest retest and therefore are not considered a verified resolution:

The gesture contract was ambiguous: plain vertical scrolling over artwork is
reserved for volume, so a vertical-only attempt could never page. The fix keeps
that contract and adds an explicit vertical-wheel mapping:

- horizontal scroll/swipe and click-drag still page exactly one page per
  gesture;
- **Shift + vertical scroll** now pages (scroll down/next, up/previous); it
  cannot collide with plain vertical volume scrolling because the modifier is
  required;
- hover navigation arrows are now visible whenever more than one eligible
  session exists (dimmed until hover), not only on hover;
- help text documents horizontal swipe, Shift-scroll, and arrows.

Selection logic was extracted into `KCDMediaSelection` and covered by tests for
two/three-device ordering, wraparound, nil selection, direction zero, a new
session appearing without stealing selection, disconnect fallback, and the
single-player case. The media-only snapshot hydration already present in
`DeviceStore` was verified and retained. `MediaCardView` continues to pass only
the selected device/player to actions.

Checks run:

- `gofmt -l ./cmd ./internal ./pkg` — no output.
- `go test -count=1 ./internal/plugins/mpris ./internal/plugins/sftp` — pass.
- `CGO_ENABLED=0 go test -count=1 ./...` — pass.
- `go vet ./...`, `go build ./...` — pass.
- Darwin arm64 `go build ./...` and `go test -c` for mpris — pass.

Native NSEvent/SwiftUI gesture behavior and the two-device scenario could not be
run in the Linux container. Follow the updated bridge plan: verify the running
app build and whether two sessions appear in the page indicator/arrows before
debugging event delivery. Keep this issue open until the user's horizontal
gesture works on the bar.

## Retest 2 investigation (2026-12-05)

The user retested and horizontal scrolling still did not switch sessions. The
installed app's build identity was not verifiable from this Linux container, so
the source-level investigation continued:

- Eligibility now uses protocol-backed state and the same helper in
  `mediaChoices`, `topMedia`, and `updateStatusButton` (see issue 005).
- `MediaSwipeScrollMonitorView` now installs from both `viewDidMoveToSuperview`
  and `viewDidMoveToWindow`, and no longer requires the event point to be inside
  the background representable's `bounds`. SwiftUI can leave that representable
  zero-sized or behind artwork during transitions, which made horizontal events
  unreachable even though the card was visible. The monitor still requires the
  event to belong to the panel window.
- Horizontal precedence and one-page-per-gesture logic are unchanged; Shift+
  vertical paging and plain vertical volume are unchanged.
- `KCDMediaSelection` tests cover two/three-device ordering, wrapping, new
  session arrival, disconnect fallback, and single-player selection.

This remains **open** until the user retests on the actual built app. If the
`1 / 2` badge/arrows are absent, the remaining problem is state/session
population rather than the NSEvent monitor.
