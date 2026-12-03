# KCD Handoff

Updated: 2026-12-04

## Active work

The current focus is KCDBar's scroll-collapsing media player and restoring the
volume gesture on album artwork. The user asked for vertical scrolling over the
cover to raise/lower the phone's media volume, with a temporary level indicator
beside the artwork. Preserve the current IPC client, store, playback controls,
and the unrelated device, quick-action, settings, and footer UI.

## Current working tree

- `macos/KCDBar/Sources/KCDBar/Views/MediaCardView.swift` is modified for the
  single-view scroll-driven media player. It interpolates the cover, track text,
  progress bar, and transport controls from expanded to compact. The file also
  has the volume scroll catcher and line-style volume indicator, but volume
  scrolling is currently gated until the player is almost fully collapsed
  (`collapse >= 0.8`). The latest user request is to restore cover-hover volume
  control; this gating/hover behavior needs to be reviewed and fixed.
- `macos/KCDBar/Sources/KCDBar/Views/PanelView.swift` is modified to use the
  actual `NSScrollView` clip-view offset for one collapse progress value. The
  header overlays the scrolling content and the content has a fixed spacer for
  its expanded height. It snaps to the top on compact-header activation and
  retains the fixed panel/container layout.
- `git status` last showed only these two modified files. No changes have been
  committed since milestone `0cb288b` (`feat(macos): checkpoint working
  support milestone`); branch `feat/macos-support` was tracking
  `origin/feat/macos-support` at that point.

## Sticky-player diagnosis and verification

The former offset reader used a zero-height SwiftUI `GeometryReader` preference
and did not reliably observe scrolling. The current `ScrollOffsetProbe` is an
`NSViewRepresentable` attached inside the real scroll content; it finds the
enclosing `NSScrollView` and observes `NSClipView` bounds changes. One shared
progress value drives the whole header, rather than toggling between a second
compact player.

The prior session exercised actual scrolling by injecting mouse-wheel events
into the running debug app. Instrumentation observed progress from 0 through
0.5 to 1 and back, with the artwork moving from centered 112pt to a 48pt left
thumbnail and the panel remaining 320×520. Temporary instrumentation was
removed from source. `swift build -j 1` and `swift test -j 1` passed after that
sticky-player change (20 tests). These checks predate the current uncommitted
volume-control work and should be rerun after changing it.

Screenshot capture was blocked by macOS Screen Recording permission:
`SCStreamErrorDomain Code=-3801` (user declined TCC for capture), and
`screencapture` could not create an image. Visual confirmation therefore used
live scroll geometry/logging rather than a saved screenshot. Do not claim a
screenshot was captured.

## Next action

1. Inspect `VolumeScrollCatcher` and artwork hover handling in
   `MediaCardView.swift`. Restore vertical volume adjustment while the pointer
   is over the cover, without breaking panel scrolling elsewhere or horizontal
   media-device paging.
2. Confirm the scroll direction matches the requested behavior (scroll up
   raises volume) and that the temporary line indicator appears beside the
   cover, then fades away after the adjustment.
3. Keep the existing media-volume IPC call (`actions.setMediaVolume`) and avoid
   changing daemon or unrelated panel sections.
4. Run `swift build -j 1` and `swift test -j 1`, then restart the installed app
   only if needed for live verification. A fresh screenshot still requires
   Screen Recording permission.

## Repository guidance

- Follow the root `AGENTS.md`, especially additive IPC compatibility, Go
  architecture constraints, and the requirement to add regression tests for
  Go bug fixes.
- The macOS app is under `macos/KCDBar`; its Swift build and tests are run from
  that directory.
- Preserve pre-existing user changes. Do not reset/clean the worktree.
- The milestone commit `0cb288b` predates the current sticky-player work and is
  the known rollback point.

## Remaining macOS validation gaps

- Device pairing and plugin interoperability have not been fully verified with
  a KDE Connect phone; see `docs/MACOS_TESTING.md`.
- SFTP needs macFUSE/SSHFS and live device verification.
- Launch-at-login, VoiceOver, appearance/accessibility settings, pairing
  confirmation, file drop, and other end-to-end panel actions need device-level
  or manual checks where not already recorded in project history.
