# KCD Handoff

Updated: 2026-12-03

## Current request and priority

The user asked to continue the macOS menu-bar plan. W10 Settings and W11 accessibility/install documentation are implemented. The rebuilt app is running; next useful work is live UI and launch-at-login verification, plus W9 SFTP/screenshot checks that depend on macFUSE/SSHFS and a paired phone.

## Current state

- The previous `NSPopover` presentation was replaced with a borderless, non-activating `NSPanel` to remove its pointer.
- The status item now uses `NSStatusItem.button` with a variable width. Its single click path invokes the panel toggle; the file drop target remains layered over the button.
- Panel placement clamps to the display's visible frame and uses the status button only for horizontal alignment.
- The app starts through AppKit directly, with a custom Settings window opened from the panel footer or by reopening the app.
- The previous build's logs showed `viewDidLayout`/`setFrame` recursion and a panel at WindowServer y=960 on a 1470×956 display. The resize callback and forced layout call are removed.
- The latest release bundle builds and passes strict codesign verification. PID 6767 is running the current bundle; the user confirmed the panel opens.
- `./bin/kcd status` currently reports a running daemon at `~/Library/Caches/kcd-run/kcd/kcd.sock`, with four known devices and two connected (one paired phone).
- macFUSE/SSHFS are not installed, so the SFTP mount toggle cannot be verified live in this environment.

## Recent implementation

KCDBar is a SwiftUI/AppKit app in `macos/KCDBar/`. AppKit owns the lifecycle and custom `NSStatusItem`; SwiftUI hosts the status presentation and panel content.

The current panel code in `macos/KCDBar/Sources/KCDBar/KCDBarApp.swift`:

- Creates a borderless, non-activating `NSPanel` with no pointer.
- Positions it inside the status button's screen visible frame.
- Dismisses it with local/global mouse monitors and Escape; `hidesOnDeactivate` is false.
- Measures it once with `NSHostingController.sizeThatFits`; the scroll view handles later content changes without a layout feedback loop.

`macos/KCDBar/Sources/KCDBar/Views/PanelView.swift` uses native SwiftUI Liquid Glass on macOS 26+, with a restrained light-mode tint; older supported systems use tinted `.ultraThinMaterial`. It contains the redesigned device disclosure, four quick actions, recent transfers, collapsed Other Devices, service control, notifications, media, and footer. Preserve these existing handlers while debugging presentation.

The UI changes also added LaunchAgent start/stop support to `DaemonControl`. The toggle is based on LaunchAgent loaded state and is disabled when kcd is running manually outside the agent. KCDBar and the kcd daemon are separate processes.

## Verification

- Previously passed: `go test ./...`.
- `swift test -j 1` passes (18 tests).
- W9 is implemented: the Files control follows SFTP snapshot/mounted/unmounted state; Screenshot runs `screencapture -i`, sends the resulting PNG, and deletes it after successful share completion.
- W10 Settings includes `SMAppService` launch-at-login registration, menu-bar and battery toggles, preferred paired device, and socket path override.
- W11 adds VoiceOver descriptions to the status item and media controls, retains macOS 26 Liquid Glass with a pre-26 material fallback, adds `macos/KCDBar/scripts/install-app.sh`, and documents KCDBar installation in README.
- `swift build -j 1`, shell syntax checks, and `git diff --check` pass after W11.
- `macos/KCDBar/scripts/build-app.sh` and `codesign --verify --deep --strict dist/KCDBar.app` pass after the lifecycle, layout, and W9 changes.
- The user confirmed the panel opens; live checks of dismissal and the new W9 actions remain outstanding.

## Latest fix attempt

- Removed the duplicate mouse and gesture click handlers and migrated away from deprecated `NSStatusItem.view`.
- Removed the synthetic `NSStatusBarButton.performClick` path after it appeared to activate the Settings scene; the drop view now calls the panel toggle directly.
- Temporarily removed the Settings footer entry and the SwiftUI Settings scene while diagnosing panel activation.
- Fixed the missing-socket `.waiting` hang, media-watch connection state leak, notification default-action behavior, failed-hello cleanup, stream-gap resync, connected-device selection, and stale installation detection.
- `swift test -j 1` passes (17 tests); `bash -n` and `git diff --check` pass. The release app bundle rebuilt and passes `codesign --verify --deep --strict`.
- After the last restart, verify click-to-open, second-click/Escape/outside dismissal, file drop, Send File, and pairing confirmation before moving to W9.

## Next steps

1. Verify the Settings controls, launch-at-login approval, and reopening the app when “Show in menu bar” is disabled.
2. Verify panel dismissal, file drop, Send File, pairing confirmation, VoiceOver navigation, and light/dark appearance.
3. When macFUSE/SSHFS are available, verify SFTP mount/unmount and screenshot share completion/deletion with the paired phone.
4. Test the install script with a chosen destination; it defaults to `~/Applications/KCDBar.app` and opens the installed app.

## Repository and working-tree cautions

- There was no existing `handoff.md`; this file is new.
- The worktree already contains many unrelated modified tracked files and untracked project files, including `macos/`, `docs/MACOS_MENUBAR_PLAN.md`, `docs/MACOS_REVIEW.md`, `TODO.md`, and others. Preserve them. Do not reset, clean, or revert the worktree.
- Current AGENTS.md supplied by the user replaces earlier AGENTS.md instructions. Follow its source-first and compatibility requirements.
- The menu-bar plan describes `MenuBarExtra`, but current source uses custom `NSStatusItem`/AppKit window presentation. The custom status item is also needed for icon drop. Source is authoritative.
- W0–W11 have code support. W9 and W10 still need the live checks listed above; the install script has not yet been exercised against a non-default destination.
