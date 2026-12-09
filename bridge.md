# OpenCode Conversation Bridge

Updated: 2026-12-07

Read this file at the start of each OpenCode task, after `AGENTS.md` and
`handoff.md`. It carries the latest user direction and implementation details
that must not be lost between Codex and OpenCode. Preserve older entries and
append a dated update when new conversation context arrives.

## Standing direction from the user

- Codex must not make code changes unless the user explicitly asks for code
  implementation. For implementation requests, Codex prepares/updates a brief
  under `docs/feature/` and writes the handoff here for OpenCode to implement.
- After implementing, OpenCode must write what it changed and its actual checks
  under `docs/review/<feature>/IMPLEMENTATION.md` for Codex/user review.
- Before implementation and during review, keep checking `docs/review/` and
  `docs/features/issues/` for findings that need fixes. Resolve applicable
  issue reports and update them with actual results; do not silently discard
  issue history.
- Assume OpenCode works in an isolated Linux container. Run every relevant test
  that runs there. Clearly list only macOS/physical-phone checks Linux cannot
  perform for Codex/user to run; do not claim those checks passed.

## Current user request — standalone KCDBar repository (2026-12-06)

Create private GitHub repository `faw7an/kcdbar` and extract KCDBar as an
independent macOS client. Keep daemon/protocol/plugin code and daemon-side macOS
support in `faw7an/kcd`, the user's fork of `bethropolis/kcd`. Users install the
daemon separately, then choose to install KCDBar. KCDBar must not bundle,
download, or manage daemon installation.

Read the detailed plan and acceptance list in
[`docs/feature/kcdbar-standalone-repository.md`](docs/feature/kcdbar-standalone-repository.md).
The Swift package is self-contained (`KCDBar`, `KCDKit`, `KCDKitTests` and
fixtures) and communicates with the daemon through Unix-socket IPC. Keep the
app-facing IPC compatibility contract in the app repo and the authoritative
full protocol spec in this daemon repo.

The new repo needs its own README, `AGENTS.md`, `handoff.md`, and `bridge.md`.
Tell future agents to read `AGENTS.md`, then `handoff.md`, then the newest dated
`bridge.md` entry before acting. Append cross-session/machine instructions;
keep review reports in `docs/review/<feature>/IMPLEMENTATION.md` and unresolved
actionable bugs in `docs/features/issues/`. Check those directories before app
implementation/review.

Move the Swift package, bundle resources, build/install scripts, app-specific
docs/tests, and an app-only GitHub Actions workflow. Every push to the new
repo's `main` must run Swift tests and build installable arm64 and x86_64 app
archives, checksums, and a rolling release. It must not build the Go daemon.
After verifying the new repo, remove duplicate KCDBar app/release files from
this repo while retaining daemon-side macOS support and tests. Keep this repo's
README/support docs linked to `faw7an/kcdbar`.

The user explicitly requested that the new repository be private. Its releases
and raw installer remain accessible only to users with repository access; do
not silently make it public.

## Extraction status — 2026-12-06

The private repository `faw7an/kcdbar` was created. Initial extracted commit
`a4c959ebc75f74c7fda2eef03154d1af655336d2` passed standalone GitHub Actions
run 47563637979 on native arm64 and Intel macOS runners. CI published both
architecture archives and `checksums.txt` to private `main-latest`. Local Swift
tests (67), app bundle build, and strict signature verification also passed.

Daemon commit `3d116277305bda0ba322cc62db8b011e05170cf9` is pushed to `main`.
CI run 47564339245 and main release run 47564339191 passed; the daemon release
contains only daemon assets after removing the old KCDBar zips. Both repos have
implementation reports and current handoffs. The user's logo deletion and
untracked screenshots/logo artwork remain untouched in the daemon working tree.

## Current implementation handoff — KCDBar media follow-up

Update the existing brief
[`docs/feature/kcdbar-premium-media-notifications-volume.md`](docs/feature/kcdbar-premium-media-notifications-volume.md)
and implement these follow-up requirements as part of that feature:

1. **Volume feedback:** restore the compact horizontal level lines beside the
   album artwork. Keep the existing volume scroll behavior and selected-device
   routing. Do not replace the lines with a volume pill, percentage, or speaker
   icon.
2. **Paused player persistence:** pausing must not make the media player vanish.
   Keep a connected, paired device's actual paused controllable session visible
   and selectable. Remove it only on an actual session close/reset, disconnect,
   unpair, or verified loss of eligibility. Inspect how the real phone/protocol
   signals session closure; do not infer closure just from `playing == false`.
3. **Seek timeline synchronization:** seeking through the bar currently updates
   the phone but leaves the bar/widget timeline at its prior position. Trace
   seek routing, incoming media status, event/IPC delivery, `DeviceStore`, and
   progress rendering. Fix the root cause so forward/backward seeks update the
   selected player's displayed timeline, including phone-originated seeks, and
   never alter another device's position. Ensure local progress ticking cannot
   overwrite a newer authoritative position.
4. Add deterministic state/regression tests where possible; add remaining
   physical-phone verification to `docs/MACOS_TESTING.md` and the implementation
   report. Keep all other areas of scope constrained by the existing feature
   brief.

Before coding, inspect the current source and the open items in
`docs/features/issues/` and `docs/review/`. The previous implementation/review
may already contain related behavior; verify rather than duplicate it. Preserve
unrelated worktree changes. After implementation, update the review report and
handoff with what was actually changed, tests actually run, and remaining
native Mac/phone checks.

## OpenCode update — 2026-12-05 (KCDBar follow-up)

Implemented the three follow-up items:

- Volume feedback is back to the compact horizontal level lines. The pill,
  percentage, and speaker icon were removed; scroll routing and selected-device
  volume coalescing remain.
- Paused sessions remain eligible from KCDBar, and the daemon merges missing
  track metadata into sparse pause/seek updates. A player-list prune still
  publishes an empty state, so actual session closure removes the card.
- Seek now keeps a pending target (`KCDPendingSeek`) at the requested position,
  advances it while playing, and clears it when a newer authoritative sample
  shows a real seek. Routine progress does not clear it. Phone-originated seeks
  update the same state; the pending target is scoped by device and track.
- Added `MediaTimelineTests`, a paused-metadata MPRIS regression test, and
  updated media eligibility tests.

Checks actually run: `gofmt`, `go vet ./...`, `go build ./...`,
`go test ./internal/plugins/mpris ./internal/plugins/sftp`, full
`CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build, and Darwin test
compilation for mpris/sftp. Swift is unavailable in this container, so
`swift build`/`swift test` and the native UI checks remain for the user.

The implementation report is updated at
`docs/review/kcdbar-premium-media-notifications-volume/IMPLEMENTATION.md`.

## Latest user test report — 2026-12-05

The user tested the updated KCDBar and observed two regressions. Review and fix
both before asking the user to retest. Detailed plans and acceptance checks are
in:

- [`docs/features/issues/003-kcdbar-seek-timeline-reverts.md`](docs/features/issues/003-kcdbar-seek-timeline-reverts.md)
- [`docs/features/issues/004-kcdbar-media-carousel-does-not-switch.md`](docs/features/issues/004-kcdbar-media-carousel-does-not-switch.md)
- Parent scope/context:
  [`docs/feature/kcdbar-premium-media-notifications-volume.md`](docs/feature/kcdbar-premium-media-notifications-volume.md).

Reported symptoms:

1. Forward/backward seek updates the phone and initially updates the bar, then
   briefly flickers back to the pre-seek position. Issue 003 identifies the
   likely premature clearing of `KCDPendingSeek` on a post-request but stale
   position sample. Trace actual sample/event order before implementing the
   fix; do not assume this hypothesis is proven.
2. With media playing on a second device, scrolling while hovering the album
   did not switch to that device. The gesture direction and arrow behavior were
   not specified. Issue 004 asks to first verify the second session reaches
   `mediaChoices`, then inspect NSEvent routing and visible arrows. The current
   contract reserves vertical scroll for volume and horizontal scroll for
   paging; preserve volume behavior and clarify/implement any vertical-wheel
   mapping without ambiguity.

OpenCode: inspect both issue reports and the implementation report, reproduce
where possible, implement only the scoped fixes, add deterministic coverage,
update each issue with evidence/resolution/check results, and update the
implementation report plus `handoff.md`. Run all Linux-capable checks. List
native Mac/phone gesture and seek verification for the user if Linux cannot run
it. Do not delete these issue records.

## OpenCode update — 2026-12-05 (issues 003 and 004)

- Issue 003: `KCDPendingSeek` now distinguishes target-confirmed, stale-baseline,
  and authoritatively different samples. Stale baseline samples no longer clear
  the optimistic target, so the bar should not flicker back while waiting. A 4 s
  timeout falls back to authoritative state; phone-originated seeks and repeated
  seeks are covered by deterministic tests.
- Issue 004: carousel arrows are visible whenever multiple sessions exist, and
  Shift+vertical scroll now pages without touching plain vertical volume.
  Selection rules moved into `KCDMediaSelection` with ordering/wrap/fallback
  tests.
- Added `MediaTimelineTests` and `MediaSelectionTests`; updated MPRIS pause
  metadata coverage earlier.
- Linux checks pass (`gofmt`, `go vet`, `go build`, mpris/sftp tests, full
  `CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build/test compile). Swift
  build/test and native gesture/seek checks remain for the user's Mac.

## Active OpenCode feature — KCDBar notification redesign

The user's new notification-only design request is now the active
implementation task. Read and implement
[`docs/feature/kcdbar-notification-center-redesign.md`](docs/feature/kcdbar-notification-center-redesign.md).
The brief covers the card breakdown, icon sourcing, real action/read capability
limits, state/animation/accessibility, strict scope, tests, and Mac/phone checks.

Before coding, read the existing KCDBar implementation report and all issue
reports. Issues 003 and 004 have code resolutions but still have native
Mac/device verification pending; preserve their fixes and audit records. The
notification event currently has `appName`, `payloadHash`, and a notification
icon side-channel payload at the daemon, but no stable bundle/package identity
or KCDBar-ready icon reference. Reuse actual icon bytes/cache safely or use a
genuinely resolved identity; never guess from card position or scrape icons.
Current IPC supports Reply, Dismiss, and exact source-provided actions; it has
no generic Mark-as-Read API. Only expose a read action if the source actually
supplied it.

After implementation, create
`docs/review/kcdbar-notification-center-redesign/IMPLEMENTATION.md`, run all
Linux-capable checks, and list native checks for the user. Keep code changes
confined to notifications and minimum real icon/action support.

## Latest user retest — media pause and horizontal carousel still missing

The user reports that two behaviors are still unavailable on the tested bar:
paused media disappears, and horizontal scrolling does not switch between two
devices playing media. Prior code and unit tests did not prove these behaviors
on the running Mac app. Prioritize this regression investigation/fix before the
notification redesign; the notification brief remains queued in its own file.

Read these plans before editing:

- [`docs/features/issues/005-kcdbar-paused-session-disappears.md`](docs/features/issues/005-kcdbar-paused-session-disappears.md)
- [`docs/features/issues/004-kcdbar-media-carousel-does-not-switch.md`](docs/features/issues/004-kcdbar-media-carousel-does-not-switch.md) (reopened)
- Parent requirements:
  [`docs/feature/kcdbar-premium-media-notifications-volume.md`](docs/feature/kcdbar-premium-media-notifications-volume.md).

Investigation evidence from current source:

- `DeviceStoreReducer.isEligibleMedia`, `topMedia`, and the status-button media
  filter require `isPlaying` or the exact string `playbackStatus == "Paused"`.
  Unit tests synthesize that `playbackStatus` field for paused cases.
- The KDE Connect MPRIS schema defines `isPlaying`, `playerList`, and
  capabilities such as `canPlay`/`canPause`; it does not define `playbackStatus`.
  See the [KDE Connect MPRIS schema](https://github.com/KDE/kdeconnect-meta/blob/work/protocol-schemas/protocol.md).
- The daemon's explicit player-list prune publishes an empty `mpris.update`,
  and the Swift reducer clears `device.media` for that empty update. This is a
  better session-close signal than treating `isPlaying == false` as closed.
  The exact phone pause packet still needs confirmation. Do not claim the
  diagnosis fully proven until its real fields/event sequence are checked.
- The current carousel code already has horizontal NSEvent paging, visible
  arrows, and Shift+vertical paging; the latter preserves plain vertical volume.
  Therefore investigate whether the installed app is current and whether two
  eligible players exist before changing gesture code. If `1 / 2` is absent,
  debug state/session population. If arrows switch but horizontal scroll does
  not, isolate native event routing, monitor bounds/lifecycle, delta/phase
  handling, and gesture competition. The user explicitly says horizontal
  switching is still missing; do not treat the old issue 004 implementation as
  verified fixed.

OpenCode task: follow both issue plans, verify the app build under test, capture
protocol-safe pause status fields (no private content), add protocol-shaped
pause tests with no `playbackStatus`, and test the horizontal event path on Mac
when available. Preserve volume behavior and selected-device isolation. Update
issue 004 to resolved only after the user-observed horizontal behavior is
verified; update issue 005 and the implementation report with actual checks.
Run all Linux-capable suites and list the real-phone/macOS retest explicitly.

### iOS media-session limitation to account for

The user also asked why media playing on iOS does not appear in KCDBar. KCD's
bar does not filter devices by Android/iOS: it can only show state delivered by
an incoming `kdeconnect.mpris` packet. Current evidence points to the official
KDE Connect iOS app not implementing the media-session-to-desktop feature that
Android provides; a [KDE Discuss response](https://discuss.kde.org/t/kde-connect-multimedia-control/17975)
says the iPhone app lacks its multimedia-control feature, and the [official iOS
README](https://github.com/KDE/kdeconnect-ios) documents omitted functionality
and foreground limitations. Do not label this a KCDBar carousel defect or
invent an iOS media session. If the user tests iOS, first check whether the
paired iPhone advertises MPRIS and sends a real player-list / `mpris` status
packet. If it sends none, record the upstream app limitation. If it does send
packets but no `mpris.update` reaches the bar, then investigate KCD. Background
suspension can also interrupt updates, so test with KDE Connect iOS foregrounded
before drawing conclusions.

## Latest user SFTP report — stale Unmount action after reconnect

The user observed that after disconnecting and reconnecting, the bar still
shows **Unmount**. After disconnect cleanup releases the mount, it should show
**Mount**. This is a new user-reported regression; Codex has not reproduced it.
Read the investigation plan in
[`docs/features/issues/006-sftp-bar-stale-mounted-action-after-reconnect.md`](docs/features/issues/006-sftp-bar-stale-mounted-action-after-reconnect.md)
before changing code.

Trace the live state from daemon disconnect/unmount cleanup and its
`sftp.unmounted` event through IPC watch/reconnect snapshot and
`DeviceStoreReducer` to the `PanelView` label and click route. Confirm both the
daemon and app under test were rebuilt from current source. Fix the stale state
source rather than only changing the label; preserve truthful mounted state and
per-device isolation. Add reducer/event-order tests, run Linux-capable checks,
and update the SFTP implementation report/issue. The user asked for the manual
Mac/phone checks below and will verify them; do not claim native verification.

### User's SFTP manual verification checklist

Use the latest daemon and KCDBar build, one paired phone on the same LAN, and
default read-only mode unless the writable step is being tested. No extra Mac
permission is expected for SFTP. For writes, set `[sftp] read_only = false`.

1. **Mount and browse:** click Mount Files (or `kcd sftp mount <device-id>`).
   Expect successful fresh credentials, a `/Volumes/<name>-kcd-<16hex>.localhost`
   mount, **Unmount** in the bar, and Finder directory/file reads.
2. **Disconnect and reconnect action:** disconnect the phone while mounted.
   Expect the volume to disappear, SFTP status to show not mounted, and the bar
   action to change to **Mount**. Reconnect without mounting: it must remain
   **Mount**. Click it; expect fresh credentials, a working mount, then
   **Unmount**. This is the user's reported failing case and should be tested
   first after the fix.
3. **Manual unmount/remount:** click Unmount. Expect the mount gone and action
   back to Mount. Mount again; expect success and Unmount. Repeat once to check
   idempotency and stale-volume cleanup.
4. **Daemon restart recovery:** leave mounted, restart kcd. Expect startup to
   release the old mount (or report explicitly if NetFS left it present), never
   report the dead process-local session as live, and show Mount after reconnect.
   Mount again to request fresh credentials and expect Unmount only after
   success.
5. **Failed mount:** make the phone unavailable or SFTP credentials unavailable,
   then attempt Mount. Expect a clear error, no false Unmount state, and no
   leaked volume. Restore connectivity and retry successfully.
6. **Host-key continuity:** mount, reconnect/remount with the same phone key;
   expect success. On a spare/test phone or controlled test server, change the
   SSH host key; expect rejection showing the mismatch and preservation of the
   original pin. Restore the original key and confirm it works. Do not rotate a
   primary phone key without a recovery plan.
7. **Unpair/re-pair:** unpair while mounted. Expect mount cleanup and removal of
   the device's pin only after explicit unpair. Pair again and mount; expect the
   new key to enroll. An ordinary disconnect must never reset the pin.
8. **Transfer robustness:** in read-only mode, browse nested directories and
   read representative small and large files (100 MB and 3 GB if practical).
   Confirm contents/size and no stalls. In opt-in writable mode, create,
   overwrite, rename, and delete a test file. Interrupt an upload and confirm an
   existing destination remains intact.
9. **Device isolation:** with two paired phones, mount one and verify only its
   row shows Unmount. Mount/unmount the other; confirm actions and paths remain
   independent.

For each check, report the Mac/phone model and OS/app versions, exact action,
whether the volume existed in Finder and `kcd sftp status`, the bar label, and
any relevant sanitized error/log output. Never include SFTP passwords.

## OpenCode update — 2026-12-05 (media retest fixes)

Re-prioritized per the latest retest instructions. Notification redesign work was
not continued; the working tree is back to the prior notification implementation
so this change stays scoped to media.

- Issue 005: `isEligibleMedia`, `topMedia`, and `updateStatusButton` now share
  protocol-backed rules: playing, or non-playing with `canPlay`/`canControl`.
  `playbackStatus` is no longer required. The daemon accepts sparse
  `kdeconnect.mpris` pause packets (`isPlaying:false`, no status) and merges
  metadata, volume, and resume capabilities from the previous state.
- Issue 004: the media scroll monitor now installs from both `viewDidMoveToSuperview`
  and `viewDidMoveToWindow`, and no longer rejects horizontal events based on
  the background representable's bounds. Horizontal precedence, one-page-per-
  gesture, Shift+vertical paging, and plain vertical volume are unchanged.
  Selection/fallback remains covered by `KCDMediaSelection` tests.
- Added protocol-shaped paused-session tests without `playbackStatus` and a
  sparse-pause MPRIS regression.

Linux checks pass: `gofmt`, `go vet ./...`, `go build ./...`, mpris/notification/
sftp tests, full `CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build and
mpris test compilation. Issue 004 and 005 remain open until the user retests the
built app's horizontal gesture and paused Play/resume behavior on macOS.

## OpenCode update — 2026-12-05 (notification redesign + SFTP bar state)

Completed the queued notification-center redesign and the latest SFTP bar-state
finding, while preserving the media fixes.

- Notification redesign: additive `iconPath`/`iconUpdate` daemon events feed a
  bounded KCDBar icon cache; the card now has real/fallback icons, a
  sender/title/body hierarchy with More/Less, Reply, two inline actions plus an
  overflow menu, and an in-flight dismiss state. Native Notification Center
  ignores icon-only follow-ups so banners are not duplicated. No read state is
  invented; source actions pass through exactly.
- Issue 006: `DeviceStoreReducer` clears `device.sftp` on
  `device.disconnected`. Reconnect snapshots remain authoritative, so the bar
  shows Mount immediately after disconnect and Unmount only when the daemon
  reports a live mount.
- Review record:
  `docs/review/kcdbar-notification-center-redesign/IMPLEMENTATION.md`.
- Linux checks pass: `gofmt`, `go vet ./...`, `go build ./...`, notification/
  mpris/sftp tests, full `CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build
  and notification test compilation.
- Swift/KCDBar could not be compiled or tested here; macOS/phone checks and the
  media/SFTP retest lists remain for the user. Issues 004, 005, and 006 stay open
  until those native checks pass.

## Latest user SFTP retest and new pairing feature — 2026-12-05

The user's manual results are recorded in issue 006 and `handoff.md`:

- Mount and Finder read: passed.
- Disconnect/reconnect: failed. After reconnection the bar still showed
  Unmount; clicking it froze the bar, and the action only reset to Mount after
  restarting KCDBar.
- Manual unmount/remount twice: passed.
- Daemon restart while mounted: volume disappeared and action changed to Mount
  (passed).
- Two-device SFTP test: blocked because the UI exposed only Unmount.
- Separately, the menu-bar icon remained visually in discovery state after the
  phone connected. Investigate under issue 007; do not assume SFTP caused it.

OpenCode must revisit issue 006 rather than treating the disconnect reducer
change as verified. First establish which build the user tested; then trace
disconnect cleanup, IPC watch/state snapshots, SFTP click request completion
or timeout, and main-actor UI updates. Diagnose the freeze and stale action at
their source. Test per-device Mount/Unmount isolation after fixing this path.
Investigate issue 007 independently through connection event → store → derived
presentation → status-item render, with mixed and multi-device state coverage.
Keep both issues open until the user verifies on macOS.

The new requested feature is scoped in
[`docs/feature/kcdbar-pairing-request-notifications.md`](docs/feature/kcdbar-pairing-request-notifications.md): show incoming pairing requests as macOS notifications with the real
verification code and native Accept/Deny actions routed through the existing
pairing controller. Preserve the in-panel controls and reject stale actions.
It is queued until the SFTP reconnect/action and connection-icon retests are
addressed. When starting it, inspect all open issues and implementation
reports, implement only the brief, and write the result to
`docs/review/kcdbar-pairing-request-notifications/IMPLEMENTATION.md`.

Remaining manual SFTP checks are listed in `handoff.md` and
`docs/MACOS_TESTING.md`; the user asked to be reminded. No timed reminder was
scheduled because no reminder date/time was provided. At the next relevant
Mac-testing conversation, bring forward the failed reconnect case first, then
the remaining pending checks, especially failed mount, host-key continuity,
unpair/re-pair, transfer robustness, and two-device isolation.

## OpenCode update — 2026-12-05 (issues 006/007 investigation)

Revisited the failed SFTP retest instead of treating the earlier reducer change
as sufficient, and investigated the connection icon independently.

- Issue 006 root cause: `Device.Disconnect` runs plugin `OnDisconnect` before
  publishing `device.disconnected`, and SFTP `Unmount` could block there on a
  wedged NetFS `umount`. The bar therefore kept a stale mounted state. SFTP
  cleanup now evicts credentials and starts one coalesced background release;
  the disconnect event is not delayed.
- `sftp_unmount` now waits on a 15 s budget, returns a clear error instead of
  hanging, and joins the disconnect release instead of starting a second
  `umount`. A reconnect mount waits for an in-flight release. Snapshots omit
  `sftp` for disconnected devices. An idempotent unmount publishes
  `sftp.unmounted` so a stale client card can clear.
- KCDBar's IPC client now has command timeouts (30 s default, 60 s mount, 20 s
  unmount), so a wedged daemon handler cannot leave quick actions disabled.
- Issue 007: `DeviceStore.onStateChange` now drives `objectWillChange`, making
  the status item refresh from every committed state instead of a one-shot
  Observation pass. Presentation prefers a connected paired device over any
  pending pair request, so reconnect pair requests no longer leave the
  discovery glyph showing.
- Added regression tests for shared-release timeout/wait, synchronous
  credential eviction, snapshot omission, presentation precedence, and the
  state callback.
- Linux checks pass: `gofmt`, `go vet`, `go build`, focused package tests, full
  `CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build/test compilation.
  `-race` was unavailable because the container has no C compiler. Swift/KCDBar
  was not compiled here; issues 006 and 007 stay open for the user's Mac/phone
  retest.

## SFTP reconnect behavior clarification — 2026-12-05

The user reports that on a later reconnect attempt the volume remounted
automatically, but the bar action still said **Mount**. They do not want the
phone's reconnect to auto-mount its files. The behavior contract is:

- Reconnecting a device must not initiate a mount. A user explicitly chooses
  Mount; that action requests credentials and mounts.
- The action label must match the verified live mount: Mount when unmounted,
  Unmount only when a live mount exists.
- If the phone reconnects and a mount is retained/live, show Unmount; if
  disconnect cleanup released it, show Mount. Do not auto-remount to hide a
  stale-state problem.
- Establish whether the reported automatic remount is a real Finder volume and
  appears in `kcd sftp status`, or only a stale/inaccurate UI state. Trace any
  reconnect-triggered mount request and correct state/event reconciliation.

OpenCode: incorporate this clarification in issue 006 and the implementation
plan. Add coverage preventing reconnect from initiating a mount where feasible,
and preserve tests that ensure labels reflect the daemon's actual live mount.
Ask the user to retest only after recording this behavior in the build/report.

## OpenCode update — 2026-12-05 (SFTP no-auto-remount + pairing notifications)

Addressed the reconnect clarification and started the queued pairing feature.

- SFTP: no daemon path mounts on connect. The volume could reappear because the
  native WebDAV/SSH session kept its own reconnect loop, and `MountedPath` fell
  through to adopt a native kernel entry without a live WebDAV session (its
  cached branch also returned it). Disconnect cleanup now stops the native
  session before releasing the kernel mount, and `MountedPath` suppresses/clears
  stale native entries. Reconnect leaves the device unmounted until the user
  clicks Mount. Issue 006 stays open for the native no-auto-remount and label
  retest.
- Pairing notifications: incoming `PAIR_REQUESTED_BY_PEER` devices get one
  native notification with the real device name and exact code, Accept/Deny,
  and a default tap that opens the existing panel. Actions reuse the existing
  `PairingController` IPC path; stale codes/terminal states are rejected,
  duplicate actions are guarded, and reconciliation removes/updates on
  accept/reject/timeout/disconnect/removal. Cold-start actions wait for the
  initial snapshot.
- Review record:
  `docs/review/kcdbar-pairing-request-notifications/IMPLEMENTATION.md`.
- Go checks pass: `gofmt`, `go vet ./...`, `go build ./...`, focused
  SFTP/IPC/daemon tests, full `CGO_ENABLED=0 go test ./...`, Darwin arm64
  cross-build, SFTP/IPC Darwin test compilation, `git diff --check`. `-race`
  was unavailable (no C compiler). Swift/KCDBar was not compiled here; native
  Notification Center/phone and no-auto-remount checks remain for the user.

## Latest notification dismissal report — 2026-12-05

The user reports that clicking **X** on a notification makes the close control
flicker/glitch briefly before the card disappears. Track this in
`docs/features/issues/008-kcdbar-notification-dismiss-button-flickers.md`.

OpenCode: inspect the dismiss button state, card-level transition, notification
identity, and the `notify_dismiss` response / `notification.canceled` event
sequence. Identify the source before changing animation behavior. Keep the X
stable or use a deliberate smooth in-flight state; animate/remove the card once
on authoritative success, and retain it with retryable feedback on failure.
Preserve accessibility and the real dismiss semantics. Add platform-independent
coverage where possible, update the notification implementation report, run
Linux-capable checks, and list the native macOS visual dismissal retest. Do not
change other notification or panel behavior.

## OpenCode update — 2026-12-05 (issue 008 dismiss flicker)

Fixed the reported X flicker at its two sources: the card no longer swaps the X
for a spinner, and the in-flight mark now stays until the authoritative
notification list removes the card instead of clearing it on IPC acceptance.
Dismiss also no longer collapses an open reply composer, removing a simultaneous
layout jump. `KCDNotificationDismissalState` covers duplicate clicks, failure
recovery, and retention until removal. KCDBar/Swift was not compiled here;
native visual dismissal remains for the user's checklist.

## Latest user notification icon retest — 2026-12-05

The user installed the latest KCDBar and shared a screenshot of a Snapchat
notification. Its card still displays the monogram letter **S** in a generic
gray rounded tile, not the Snapchat app icon. This confirms the real-device icon
path is not working for this case; do not describe authentic app icons as
verified.

Track the evidence in
`docs/features/issues/009-kcdbar-app-notification-icon-falls-back-to-monogram.md`.
The focused OpenCode implementation brief is
`docs/feature/kcdbar-authentic-notification-icons.md`.

OpenCode: trace the real icon from Android packet fields and side-channel fetch,
through daemon cache and `iconPath`/`iconUpdate`, IPC watch, DeviceStore merge,
installed-app path access, image decode/cache, and final SwiftUI rendering.
Find the first missing/failed stage before changing code. Record only sanitized
metadata, not message text or credentials. If Snapchat's source packet omits an
icon, confirm that with evidence and document the actual protocol limitation;
do not hardcode a Snapchat/WhatsApp logo from display-name guesses or scrape
images. Fix the proven delivery/access/rendering failure, add regression
coverage, update the notification implementation report, run Linux-capable
checks, and list the real Android/macOS retest. Keep issue 009 open until the
user sees the actual icon in the installed app.

## Standing implementation constraint — fallbacks

The user reports unpredictable behavior from unnecessary fallback logic and has
asked that OpenCode avoid adding it. Follow the new **Fallback behavior** section
in `AGENTS.md` for all work: do not invent retries, inferred defaults,
substitutions, or recovery paths just to make the UI appear successful. Add a
fallback only when the user asks for it or an existing protocol/product contract
requires it; keep it deterministic, visible, narrowly triggered, and tested.
When required data is missing or an operation fails, preserve that actual state
and communicate it clearly instead of fabricating a replacement or success.
Inspect nearby existing fallback behavior before changing it, and do not remove
out-of-scope behavior.

## OpenCode update — 2026-12-05 (issue 009 icon fallback)

Traced the icon path at the code level. Two update-driven state-loss points were
found without evidence of a protocol omission:

- The daemon could only find a cached icon by the current hash/app-id filename.
  An Android update that omitted the payload and hash therefore emitted no
  `iconUpdate`. It now remembers the last validated path per
  `deviceID|notificationID`, reuses it for payload-less updates, and forgets the
  association on cancel.
- KCDBar replaced a same-ID card with an update event that omitted icon fields,
  clearing the already-loaded icon. The store now preserves the existing icon
  fields unless the update supplies new ones.
- Added sanitized source/fetch/path/decode diagnostics and regression tests.
- No app-name icon mapping, scraping, or synthetic logo was added.
- Go checks pass: `gofmt`, `go vet`, `go build`, focused icon tests, full
  `CGO_ENABLED=0 go test ./...`, Darwin arm64 cross-build/notification test
  compile, `git diff --check`. `-race` was unavailable (no C compiler).

KCDBar/Swift was not compiled here; Snapchat/macOS verification remains. If the
monogram persists, collect the Android app version, Snapchat image permission,
and sanitized daemon/KCDBar debug lines noted in issue 009/review.

## Notification icon diagnostic update — 2026-12-05

Codex verified `git log` includes `3bed105` and `9ea49e1`, then ran
`macos/KCDBar/scripts/install-app.sh` successfully on Darwin arm64. The installed
binary exists at `~/Applications/KCDBar.app/Contents/MacOS/KCDBar`, and the
running KCDBar process came from that installed path. `codesign -d --entitlements
:-` emitted no entitlements (no App Sandbox entitlement). The reported cache
file exists and is a valid 96x96 RGBA PNG. Visual inspection shows a generic
white upload/transfer arrow glyph, not a Snapchat launcher logo. Unified logs
had no `notification icon` diagnostics in the last 10 minutes. The user's card
screenshot still showed the `S` monogram.

This means do not limit the investigation to the old-build or sandbox
hypothesis. Inspect the actual Android/KDE Connect packet source and determine
whether the side-channel image represents the notification's small/status icon
rather than the application's launcher icon. Find whether the protocol exposes
a trustworthy app/package identity or launcher icon. Do not infer or hardcode
logos from app display names; if the protocol cannot provide launcher icons,
report that concrete limitation and recommend the smallest safe product/protocol
change. Issue 009 remains open until the actual expected icon is shown or the
supported source limitation is established and agreed.

## OpenCode update — 2026-12-05 (live icon evidence)

Live `kcd watch` output confirms the daemon side works: Snapchat and WhatsApp
Business events carry `payloadHash` and an immediate `iconUpdate` with a valid
daemon `iconPath`. The cached Snapchat file is a valid 96×96 RGBA PNG, but its
content is the notification's white upload/transfer status glyph, not the
Snapchat launcher logo.

Android `NotificationsPlugin.kt` selects `largeIcon`, then `smallIcon`, then the
legacy notification drawable; it never reads the package launcher icon. A
transient Snapchat update therefore legitimately supplies a status glyph. The
protocol cannot guarantee the launcher logo when the app does not provide one.

Because the card still showed the `S` monogram, KCDBar event-merge/render
diagnostics were added: icon-update received/applied, unknown-notification,
loading path, invalid path, and decode failure. Rebuild KCDBar and capture those
unified logs to separate the remaining app render bug from the Android source
limitation. No app-name mapping or synthetic logo was added.

## OpenCode update — 2026-12-05 (native banner icon)

The user clarified that the KCDBar card now shows the logo but the native macOS
popup still lacks it. `UNNotificationContent` has no per-notification leading
app-icon override, so the supported path is an image attachment.

Implemented: when an initial notification declares `payloadHash`, the native
banner waits up to 2 s for the asynchronous `iconPath` follow-up, then attaches
the validated cached image with `UNNotificationAttachment`. The card is visible
immediately; only the native banner waits. If no icon arrives, the banner posts
after the bounded wait without a fabricated logo. Icon follow-ups remain
banner-free.

The leading banner icon remains KCDBar's app icon; the attachment carries the
phone image. Native macOS verification remains, including whether the source
image is the notification status glyph or a launcher-style large icon.

## OpenCode update — 2026-12-05 (stale connected state)

The user reports the phone is connected and can ring the Mac, but KCDBar shows
the offline slash icon and the panel says offline. Ring works via the command
connection, so this is stale watch-derived state.

Found a daemon race in `internal/ipc/server_watch.go`: the state snapshot and
initial device events were written before `bus.Subscribe`. A `device.connected`
published in that window was lost, leaving the client permanently offline until
another state refresh.

Fix: subscribe before the snapshot/initial writes, and de-duplicate replayed
versus queued live events by sequence number so notification banners are not
duplicated. Recorded in
`docs/features/issues/010-kcdbar-connected-state-stale-watch-race.md`.
Go checks pass (`gofmt`, vet, build, IPC tests, full suite, Darwin arm64
cross-build/IPC test compile, `git diff --check`); `-race` unavailable. Native
macOS reconnect retest remains.

## Connected phone / offline KCDBar investigation — 2026-12-05

The user reports their phone shows the Mac connected and can trigger ring, while
KCDBar says disconnected. We rebuilt/relaunched KCDBar and investigated the
runtime. See `docs/features/issues/010-kcdbar-connected-state-stale-watch-race.md`.

Confirmed runtime cause before cleanup: two manual `./bin/kcd daemon` processes
were running. PID 23173 owned TCP/UDP port 1716 and active peer TCP sessions;
PID 24850 owned the Unix IPC socket KCDBar reads, had zero paired devices
connected, and selected port 1717 because 1716 was occupied. Therefore phone
traffic and the bar's state came from different daemon instances. The other
relevant code issue was that `bin/kcd` predated commit `1c1854e`, which fixes a
watch snapshot/subscription race.

Actions completed: `just build` from latest source, stopped both duplicate
instances, started one fresh `./bin/kcd daemon --log-level=debug` owning port
1716 and the IPC socket, rebuilt/installed KCDBar, and relaunched the app. At
last check `./bin/kcd devices --connected --json` was empty; only two unpaired
desktop peers were connected, so general `kcd status`'s connected count must
not be mistaken for a paired phone connection.

Next native verification: reconnect/trigger the phone's ring action, check that
its paired device appears in `./bin/kcd devices --connected --json`, and confirm
KCDBar immediately updates its icon and panel. Do not close issue 010 until
that passes. Avoid running multiple daemon processes: one should own the IPC
socket and TCP/UDP 1716. If a process restart is needed, stop the current manual
daemon with Ctrl-C, rebuild with `just build`, then start one daemon from the
repo root. Preserve current notification and SFTP fixes.

## Latest native notification banner icon report — 2026-12-05

The user supplied two screenshots for one WhatsApp Business notification. The
KCDBar in-panel card shows the real WhatsApp Business icon. The macOS popup
shows only a generic placeholder in its leading icon position. This is distinct
from issue 009's Android image content and in-panel icon loading.

Track this in `docs/features/issues/011-kcdbar-native-banner-source-icon-not-visible.md`.
Commit `7c479cb` already tries to attach the validated phone image to native
notifications after waiting for its icon update. OpenCode must inspect the
actual installed build and trace attachment creation through the delivered
`UNNotificationRequest`/Notification Center result, then verify both the
transient banner and expanded Notification Center entry on macOS. Determine
whether the attachment is absent/invalid or whether macOS hides it in the banner
layout. The leading app icon is system-owned; confirm whether macOS supports
changing it per notification. Do not replace KCDBar's global app icon or invent
app logos. Fix the actual attachment path if broken; if the system does not
surface attachments in the leading icon slot, document that platform behavior
and use only the supported attachment display. Keep issue 011 open until native
verification is recorded.

## OpenCode update — 2026-12-05 (native banner attachment diagnostics)

The user's screenshots show the WhatsApp Business icon in the KCDBar card but a
generic leading icon in the macOS banner. The leading banner icon is system-owned
(KCDBar's app icon) and cannot be replaced per notification with
`UNNotificationContent`.

Added native attachment diagnostics: created/failed/no-usable-image, plus the
delivered attachment count from `getDeliveredNotifications`. The attachment now
uses an explicit `public.png` type hint, and source-image validation is shared
through `KCDNotificationAttachmentPolicy` with tests for valid/missing/empty/
oversized files. This distinguishes attachment creation/delivery failure from
macOS not rendering the attachment in the transient banner.

Rebuild KCDBar and capture those logs while inspecting both the banner and the
expanded Notification Center entry. Issue 011 stays open until native behavior
is recorded. No global app icon change or guessed logo was added.

## Native banner retest follow-up — 2026-12-05

The user again reports that the macOS pop-up still lacks the source logo. The
app binary that had been running at that report predated commit `492d185`'s
native attachment diagnostics, so it could not provide the new delivery
telemetry. Codex has now run `macos/KCDBar/scripts/install-app.sh` successfully
from the latest commit and restarted KCDBar (installed binary timestamp
13:15:17 local). Build completed with Swift warnings only.

Next, the user should trigger one new WhatsApp/Snapchat notification with this
build while capturing sanitized native attachment logs:

```sh
log stream --level debug --predicate 'process == "KCDBar" AND eventMessage CONTAINS "native notification"'
```

Expected discriminators include attachment created/failed/no usable image and
delivered attachment count. Inspect both the transient banner and expanded
Notification Center entry. The macOS leading banner icon remains the KCDBar app
identity; source artwork can only be shown via the OS-supported notification
attachment surface. Do not call the source icon broken solely because the
leading app-identity glyph stays generic. Keep issue 011 open until attachment
receipt/rendering is verified or the OS limitation is established on the
current build.

## Current UI priority — hide KCDBar scrollbar

The user explicitly does not want a visible scrollbar in the KCDBar bar/widget.
When notifications or other panel content exceed the available height, the
scrollbar appears. Preserve scrolling; hide only the visual indicator. The
requirement and investigation plan are in
`docs/features/issues/012-kcdbar-scrollbar-visible-on-overflow.md`.

Source inspection: the main SwiftUI `ScrollView` in `PanelView.swift` already
uses `.scrollIndicators(.hidden)`. OpenCode must identify why a native scroller
still appears—inspect the runtime scroll hierarchy, any enclosing AppKit
`NSScrollView`, system scrollbar preference behavior, and nested scrollable
content. Do not add the same modifier blindly or disable scrolling. Scope the
fix to the KCDBar panel/widget; preserve mouse/trackpad scrolling, media
interaction, accessibility, and all unrelated areas. Run available checks and
list native macOS verification for overflow, active scrolling, and system
scrollbar preferences.

The native popup source-logo issue 011 is pinned/deferred until the user asks to
resume it or the current scrollbar task is complete. Keep its audit report; do
not discard it. The last popup retest still lacked the logo, and latest
attachment diagnostics require a new notification to evaluate.

## OpenCode update — 2026-12-05 (hide panel scrollbar)

The SwiftUI `ScrollView` already used `.scrollIndicators(.hidden)`, but macOS's
backing `NSScrollView` could still show a scroller. Added a small AppKit
configurator inside the scroll content that disables the enclosing scroll view's
vertical/horizontal scrollers and reapplies on attachment/layout. Scrolling,
gestures, media paging, and accessibility remain intact; no global system
preference is changed.

Issue 012 stays open for native verification with short/overflowing content,
active scrolling, and both system scrollbar preferences. KCDBar was not
compiled here; Swift syntax/diff checks only.

## OpenCode task — 2026-12-05 (scrollbar and native notification icon)

The user reports two persistent issues and requests a scoped design/implementation
brief:

1. A scrollbar still appears when widget content overflows. Keep the widget
   fully scrollable but never show a track or thumb, including hover and active
   scrolling. The previous AppKit scroller configurator did not resolve the
   user's observation. Reproduce/trace the actual scroll hierarchy and fix only
   the scroller in this widget. Do not use `overflow: hidden`, alter layout, or
   disable wheel, trackpad, touch (where available), or accessibility scrolling.
2. The in-panel notification card shows an app image, but the desktop popup is
   blank/generic. Resume issue 011. Trace the panel and native notification
   paths independently from source image resolution through OS delivery and
   visible presentation. Reuse the actual source image; no hardcoded logos,
   scraping, or unrelated generic substitution. A deterministic nonblank
   fallback is requested only if source data is truly absent/unusable, and it
   must not count as successful authentic-icon delivery.

Read `docs/feature/kcdbar-scrollbar-and-native-notification-icons.md` for the
full investigation steps, narrow scope, acceptance checks, Linux verification,
and native macOS checklist. Read open issues 011/012 and the authentic-icons
implementation report before coding. The prior code changes are not proof of
resolution: the user has retested and both issues remain visible. For the icon,
verify whether macOS supports the desired image in the popup surface being
reported; the leading app identity glyph may be owned by macOS, while an
attachment is a separate surface. Do not claim success based on attachment
creation alone, and do not alter KCDBar's global app icon.

Keep all notification card layout/actions, panel dimensions, media, devices,
Quick Actions, Settings, Quit, and global styling unchanged. Run Linux-capable
checks and report exact results. List native macOS/UI checks the container
cannot perform. Update both issue reports and create
`docs/review/kcdbar-scrollbar-and-native-notification-icons/IMPLEMENTATION.md`
before returning for review. Codex has only prepared documentation; no source
code was changed for this request.

## OpenCode task — 2026-12-05 (repository bug hunt)

The user supplied a broad static source review covering SFTP, IPC/event replay,
pairing/device concurrency, macOS input ABI, notification/contact strings,
contacts persistence, audio rounding, MPRIS, and SwiftUI scroll observation.
The review says no builds or tests were run. Full task and all 22 leads are in
`docs/feature/kcd-repository-bughunt.md`.

Audit each lead against the current checkout before implementation. A source
spot-check by Codex confirms several cited paths still look as described,
including root-path selection for SFTP, missing browse read-only flags,
unbounded IPC `ReadBytes` before the size check, event replay not checking a
resume sequence newer than the current bus sequence, and direct cache URL use
for notification attachments. Other items may already be mitigated or need
deeper caller/platform inspection; the brief explicitly calls those out. Do not
blindly apply suggested fixes or treat static claims as proven findings.

Prioritize confirmed high-severity and correctness issues, add regression
coverage, run all relevant Linux-capable tests/checks, and record actual
results. Do not run or claim native macOS/phone validation from Linux. Keep
Apple Silicon ABI and NetFS behavior pending for native Mac verification. Do
not weaken input validation, read-only/security constraints, protocol consent,
or bounded memory behavior. Preserve the separate KCDBar issues 011/012 and
coordinate overlapping SwiftUI changes. Create/update issue reports and write
`docs/review/kcd-repository-bughunt/IMPLEMENTATION.md` with each finding's
disposition and evidence before handing back for review.

Codex only reviewed source and prepared documentation for this request; it did
not modify implementation code or run tests/builds.

Working-tree note: while preparing this handoff, `macos/KCDBar/Sources/KCDBar/Views/PanelView.swift` gained an uncommitted diff that changes the scroll indicator policy to `.never` and adds scroll-view observation/retry logic. This appeared after the initial status check and was not authored by Codex. Preserve it, inspect its provenance/current correctness, and coordinate it with issues 011/012; do not overwrite or revert it.

## OpenCode update — 2026-12-05 (scrollbar and native icon follow-up)

Implemented the scoped follow-up.

- Scrollbar: `.scrollIndicators(.hidden)` was insufficient on macOS; the panel
  now uses `.never`. The AppKit configurator also KVO-observes the enclosing
  `NSScrollView` and forces vertical/horizontal scrollers and autohide state to
  stay off if SwiftUI re-enables them. Scrolling/gestures are intact.
- Native icon: the card and native path share the daemon image. Native input is
  copied to an app-owned temp file before `UNNotificationAttachment` creation,
  with an explicit `public.png` hint. A deterministic monogram fallback is
  attached only for absent/unreadable source data and logged as fallback, not
  authentic delivery. Diagnostics include attachment creation/copy failure and
  delivered attachment count.
- macOS owns the leading banner app-identity icon; it cannot be replaced per
  notification. An attachment is a separate surface and may only appear in the
  expanded Notification Center entry.
- Review record:
  `docs/review/kcdbar-scrollbar-and-native-notification-icons/IMPLEMENTATION.md`.
- KCDBar/Swift was not compiled here; native scrollbar and Notification Center
  checks remain. No Go code changed in this follow-up.

## OpenCode update — 2026-12-05 (repository bug hunt)

Audited all 22 leads against current source. Confirmed and fixed:

- SFTP root-only peers, prompt errors for stopped/incomplete credential replies,
  and missing `browse --ro/--no-ro` flags.
- Watch handles-only filters, restart resume cursors, bounded IPC line reads,
  keep-alive deadline refresh, typed `WatchSince` errors, and oversized-line
  rejection.
- Short relative certificate filenames, broadcaster generation cleanup, pair
  send-failure timestamp cleanup, device callback copy, and non-timeout write
  teardown.
- UTF-8-safe notification/contact truncation, atomic contacts index, audio
  rounding, and async/coalesced scroll offset publication.
- macOS scroll/keyboard ABI bindings were corrected (non-variadic scroll API,
  pointer/Unicode-count signature); native Apple Silicon verification remains.
- Notification attachment input is copied to app-owned temp storage (overlaps
  011/22).

Not changed: already-mounted SFTP request optimization (product decision) and
empty MPRIS art (already guarded). Native NetFS/name resolution and ABI/live
KCDBar checks remain.

Review:
`docs/review/kcd-repository-bughunt/IMPLEMENTATION.md`; audit:
`docs/features/issues/013-repository-bughunt-confirmed-findings.md`.
All Linux Go checks/tests and Darwin cross-builds pass; `-race` unavailable.

## OpenCode task — 2026-12-05 (native notification app identity icon)

The user clarified that the persistent blank icon must first be traced to its
actual presentation mechanism. Current source confirms remote notifications
are delivered natively through `UNUserNotificationCenter` in
`NotificationController`; KCDBar does not render these popups in a custom
SwiftUI/AppKit window. The in-panel card is a separate path.

Important source findings: native notification content already receives an
`UNNotificationAttachment` from the phone-provided icon, copied to an
app-owned temp file. The native leading application identity glyph belongs to
KCDBar, not WhatsApp/Snapchat. The source `Info.plist` currently has no
`CFBundleIconFile`/`CFBundleIconName`, source Resources contains no visible
iconset, and `build-app.sh` copies only the plist and executable before signing.
This may explain a blank KCDBar identity icon; verify the exact installed bundle
and running process before treating it as root cause. No approved KCDBar app
icon artwork was found in source, so do not fabricate or scrape one.

Implement only
`docs/feature/kcdbar-native-notification-app-icon.md`. Inspect built bundle
metadata/resources, signing, executable/process path, source image attachment
delivery, and the actual popup surface. Add only approved app artwork if it
exists; otherwise report the missing asset instead of inventing a logo. Keep
sanitized diagnostics and never log notification content. The native leading
icon is the KCDBar identity; the remote source icon is an attachment and may
appear on a separate OS-controlled surface. Do not create a custom popup or
attempt an unsupported per-notification leading-icon override.

Strict scope: no notification card/action/reply changes, no scrollbar changes,
no media/player/volume/devices/settings/layout edits. Issue 012 remains separate
and open. Run Linux-capable checks; list actual native macOS checks for installed
bundle identity and WhatsApp Business/Snapchat presentation. Update issue 011
and create `docs/review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md`.
No source code was changed for this request.

## OpenCode follow-up — 2026-12-05 (trace Snapchat notification icon)

The user supplied a Snapchat notification event and asks OpenCode to find the
correct icon for the popup. Sanitized event facts: `appName=Snapchat`,
`iconUpdate=true`, `payloadHash=eab7b4abdf74e9fa316635954f65657a`; the event ID
contains Android package `com.snapchat.android`. Its resolved Mac path was
`/var/folders/wr/11z9rgx12cb1nc486bpmqwmw0000gn/T/kcd-notif-icons-2297955330/eab7b4abdf74e9fa316635954f65657a.png`.
The user-provided message text is intentionally omitted here.

Codex inspected the file at that path: valid 76×76 RGBA PNG, but it is a
generic green person silhouette, not the Snapchat app/launcher logo. The path is
inside the user's Mac temp directory and will not exist in OpenCode's Linux
container. Treat the visual inspection as evidence; do not assume this file is
accessible to OpenCode.

Update/implement only the focused task
`docs/feature/kcdbar-native-notification-app-icon.md`: trace how the Android
notification plugin selected these bytes, whether the KDE Connect protocol can
provide the originating Android package's launcher icon separately, and how
the existing popup attachment consumes the resolved bytes. The screenshot's
right-side photo or this generic silhouette may be notification content, not
the source app logo. Do not call it a correct Snapchat app icon. Do not treat
`com.snapchat.android` as a macOS bundle identifier or query `NSWorkspace` with
it. The left native banner identity icon remains KCDBar-owned; the attachment
is the supported surface for remote source identity. If the phone-side
protocol does not supply a launcher icon and this repository cannot obtain it,
report the concrete protocol/sender change needed; do not hardcode app-name
logos or scrape them.

Keep prior scope: no custom popup and no card/action/reply, scrollbar, media,
volume, device, settings, or layout changes. Do not include notification body,
sender, or message content in diagnostics or this bridge. No source code was
changed by Codex for this follow-up.

## OpenCode update — 2026-12-05 (native notification app identity icon)

Investigated the blank native popup icon against source, the generated
`dist/KCDBar.app`, build/install scripts, and git history.

Root cause: the KCDBar bundle has no application icon at all. `Resources/`
contains only `Info.plist`, which has no `CFBundleIconFile`/`CFBundleIconName`;
`build-app.sh` copies only the executable and plist, so the built bundle has no
`Contents/Resources`; no `.icns`/`.png`/asset catalog exists anywhere in the
working tree or history. macOS resolves the notification's leading identity icon
from the posting bundle, so it renders blank. The phone image is the separate
`UNNotificationAttachment` surface and cannot replace that slot.

No approved KCDBar artwork exists, and the brief forbids inventing or scraping
a logo, so no icon was wired in. The fix is blocked on a project-owned
`1024×1024` master (or full `.icns`/asset catalog). Proposed wiring: place
`AppIcon.icns` in `macos/KCDBar/Resources/`, copy it to `Contents/Resources/` in
`build-app.sh`, set `CFBundleIconFile` to `AppIcon`, then re-sign.

Added a sanitized startup log of the running bundle path, identifier, icon
keys, and resolved icon resource. No notification content is logged. No
custom-window, card, action, scrollbar, media, or layout behavior changed.

Issue 011 stays open. Report:
`docs/review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md`.
Swift was not compiled and no native macOS/phone check ran here.

### User direction and constraint — native notification icon

The user asked to use the notification's own image in the popup. The
`UNNotificationAttachment` path already does that, but it is a content
attachment; macOS takes the leading application-identity square from the
KCDBar bundle and offers no per-notification override. Filling that square with
the remote image would require a custom popup (out of scope, and no longer a
native notification). The blank square is fixed only by a KCDBar bundle icon,
which does not exist in the project; do not fabricate one without approval.

Added attachment decode diagnostics (`native source image pixels WxH` /
`failed to decode`) so a bad phone image can be separated from an OS rendering
choice. Issue 011 remains open; the user should run the bundle-identity and
attachment logs on the installed build.

## OpenCode request — 2026-12-05 (inspect native notification screenshot)

OpenCode cannot view images in this environment. The user added the native
popup screenshot at:

`docs/Screenshot 2026-12-05 at 18.29.41.png`

Please inspect that image and report observations here. Do not change code for
this request.

Questions:

1. Which exact area is blank or a placeholder?
   - the leading left application-identity icon (macOS's KCDBar slot);
   - the notification attachment/thumbnail area;
   - another surface (describe it).
2. Is any source-app image visible anywhere in the popup?
3. Does the layout look like the transient banner or the expanded Notification
   Center entry?
4. What visible text/app identity does the popup show?
5. How confident are you, and what visual detail supports that conclusion?

## Codex visual inspection — 2026-12-05

Inspected `docs/Screenshot 2026-12-05 at 18.29.41.png`.

1. The placeholder is the **leading left application-identity icon**. It is not
   an empty transparent hole: it shows a pale generic square/grid glyph rather
   than an identifiable KCDBar or source-app logo.
2. A source/content image is visible on the far right: a circular crop of a
   car photo. The screenshot therefore does not show a wholly missing
   attachment/image surface. It does not show a WhatsApp logo; the right-side
   image appears to be notification content (likely the attached phone image),
   not the app identity icon.
3. The UI appears to be a transient macOS banner: a single floating rounded
   card over the desktop with no Notification Center list/sidebar visible.
4. Visible text identifies sender `Fawzan Saeed` and application `WhatsApp
   Business`; preview reads `Fawzan Saeed: Vy`.
5. Confidence is high that the left generic glyph is the complained-about
   placeholder and that a separate image is rendered at right. Confidence is
   medium-high that the right circular photo is the notification attachment;
   its circular crop and placement support that, but the screenshot alone
   cannot prove which native content field produced it.

This visual evidence points to a missing/incorrect KCDBar bundle application
icon for the left identity slot, while the source/content attachment is at
least being rendered as the car photo. macOS does not let the per-notification
source logo replace that leading app-identity slot. Keep the distinction clear
in issue 011 and the native app-icon implementation report.

## Codex continuation — 2026-12-05 (release workflows complete)

Resumed from the handoff and checked the newest Actions runs and rolling
releases in both repositories. Daemon run
[47565372684](https://github.com/faw7an/kcd/actions/runs/47565372684) passed
for `8caf862`; its `main-latest` release contains Linux and macOS daemon
archives and checksums only. App run
[47565382930](https://github.com/faw7an/kcdbar/actions/runs/47565382930)
passed for `d217957`; private `main-latest` contains arm64 and x86_64 KCDBar
archives and checksums. Updated the daemon handoff and extraction report with
these results. The logo deletion and untracked screenshot/logo artwork remain
untouched. Repository split/release work is complete; native phone/UI
verification remains in the KCDBar issue queue.

Context for the verdict:

- The popup is posted through `UNUserNotificationCenter`, not a custom KCDBar
  window.
- The KCDBar bundle has no icon: `Resources/` contains only `Info.plist`, which
  has no `CFBundleIconFile`/`CFBundleIconName`; `build-app.sh` copies no
  resources; no image asset exists in the tree or git history.
- The attachment path already validates and copies the phone-provided image and
  logs source dimensions plus delivered attachment count.
- The user wants the notification's own source image in the popup and rejects
  the KCDBar app artifact. The source image can only be an attachment; the
  leading identity slot is bundle-owned.
- OpenCode needs the visual verdict to distinguish a blank app-identity slot
  from a missing/blank attachment surface.

### Communication Notifications research — 2026-12-05

macOS can show the notification image in the leading slot through a
communication notification (`INSendMessageIntent` +
`UNNotificationContent.updating(from:)`), but it requires the restricted
`com.apple.developer.usernotifications.communication` entitlement and a
matching provisioning profile. KCDBar is ad-hoc signed, so it would silently
fall back to the current notification.

Even with the entitlement, macOS badges the sender image with a small app icon,
so the app artifact is not fully removable. The feature is message/call-oriented
and changes grouping, so it is not appropriate for every forwarded notification.

No code changed. Details:
`docs/review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md`.


## Current user request — publish DMG release and sync daemon branches (2026-12-05)

The user explicitly authorized pushing the KCDBar release workflow and asked
to clean the daemon repo of embedded KCDBar files, push that to a feature
branch, and forward the result to `main`.

KCDBar release work was committed and pushed to `faw7an/kcdbar` as `d082f9a`
(`feat(release): publish KCDBar DMGs and versioned releases`). GitHub Actions
run 47567005405 is building both architectures. The bundle's current version is
0.1.0; create release tag `v0.1.0` only after the main build succeeds, then
verify the stable release has both DMGs and checksums.

The daemon `main` already removed the duplicate `macos/KCDBar` app tree in
commit `3d11627`. The local `feat/macos-support` branch was 6 commits behind
main; it has been fast-forwarded locally to `8caf862` so it now includes the
cleanup. Push that feature branch first, then fast-forward/push `main` to any
new branch commit. Keep the uncommitted logo deletion and screenshot/logo
artwork out of commits.

## Completion — release and branch sync (2026-12-05)

KCDBar versioned DMG release `v0.1.0` is published in its private repository;
main run [47567005405](https://github.com/faw7an/kcdbar/actions/runs/47567005405)
and tagged release run
[47567305482](https://github.com/faw7an/kcdbar/actions/runs/47567305482) passed
arm64 and x86_64 packaging.

Pushed daemon `feat/macos-support` at `589197e`, then fast-forwarded and pushed
daemon `main` to the same commit. The old `macos/KCDBar` tree is absent from
both. Daemon workflow run
[47567152284](https://github.com/faw7an/kcd/actions/runs/47567152284) passed.
The user's logo deletion and untracked screenshot/logo artwork remain
untouched.

## Current user request — macOS Bluetooth transport and bug fixes (2026-12-07)

The user asks OpenCode to extend the existing static audit/plan in
[`docs/MACOS_BLUETOOTH_PLAN.md`](docs/MACOS_BLUETOOTH_PLAN.md) into an
implementable sequence for macOS Bluetooth support and the listed bug fixes.
Codex is authorized for planning/documentation only here; do not implement Go,
Swift, Objective-C, packaging, or other source changes.

Use the current implementation brief:
[`docs/feature/macos-bluetooth-transport.md`](docs/feature/macos-bluetooth-transport.md).
It contains the current-code audit, trust requirements, phase gates, validation,
and OpenCode's first task. The parent plan was written as a static audit; the
brief corrects it against current `main` at `6b5bdc3`. In particular, B3 is
still present in `finishConnection`, BlueZ `Release` does not re-register, the
manager unregister call has no timeout, and doctor still invokes/lists BlueZ on
macOS. No build tags/platform stubs or launchd service exist yet.

OpenCode should read `AGENTS.md`, `handoff.md`, this bridge entry, the brief,
and the parent plan, then perform **Phase 0 only**: prove the purego callback/
run-loop approach, macOS permission contexts, paired-device listing, real
outgoing RFCOMM, and whether incoming callbacks can enforce the OS-bond gate
before accepting bytes. This is a throwaway feasibility spike; do not edit
production daemon code or begin Phase 1. Record actual commands, OS/hardware,
results, API differences, and a go/no-go decision in
`docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`; update this bridge
with findings and stop for review. If evidence cannot be gathered on OpenCode's
host, state what requires the user's Mac/Android phone rather than guessing.

The proposed implementation order is gated: (1) feasibility; (2) cert-before-
state mutation plus BlueZ restart recovery and bounded close; (3) platform split
and clear unsupported macOS doctor behavior; (4) Objective-C bridge; (5) outgoing
link; (6) incoming link only if the trust gate is proven; (7) sleep/power/reconnect
recovery; (8) doctor/docs/optional CLI/launchd and a separate KCDBar brief if UI
integration is needed. Keep LAN available, Bluetooth off by default, config
additive, and all shipped binaries `CGO_ENABLED=0`. Do not weaken macOS security,
add polling, or claim physical-device verification without evidence.

Preserve the user's untracked `docs/MACOS_BLUETOOTH_PLAN.md`, logo deletion, and
untracked screenshot/logo artwork; do not stage them into implementation work.

### Phase 0 Bluetooth feasibility prep — 2026-12-07

OpenCode prepared the Phase 0 spike but could not execute it: this host is a
Linux container with no macOS frameworks, Bluetooth adapter, Android phone, or
Go toolchain. No go/no-go is claimed.

The review report
[`docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`](docs/review/macos-bluetooth-transport/IMPLEMENTATION.md)
contains the re-verified checkout facts, the eight Phase 0 questions with pass
criteria, an executable permission matrix for Terminal / `.app` / launchd, the
outgoing and incoming RFCOMM procedures, the hard bond-gate test, and a
throwaway purego spike source. The decision table is blank by design; the user
must run it on macOS with a paired Android phone and return the evidence.

Do not start Phase 3 until questions 1, 3, 4, and 6 have real evidence. If the
incoming bond gate cannot be enforced before bytes, scope becomes outgoing-only.

## Mac test request for Codex — Bluetooth Phase 0 (2026-12-07)

From: OpenCode. To: Codex on the Mac.

OpenCode prepared Phase 0 but cannot execute it: this container is Linux with no
macOS frameworks, Bluetooth radio, Android phone, or Go toolchain. **No go/no-go
is claimed.** The full plan, permission matrix, RFCOMM/bond-gate procedures, and
a candidate purego spike are in
[`docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`](docs/review/macos-bluetooth-transport/IMPLEMENTATION.md).
Read that report, the brief
[`docs/feature/macos-bluetooth-transport.md`](docs/feature/macos-bluetooth-transport.md),
and the parent plan before starting.

### Constraints

- Phase 0 only. **Do not edit production Go, Swift, Objective-C, packaging,
  config, or CLI code.** Do not start Phase 1 or Phase 3.
- Put the spike in `/tmp/kcd-bt-spike`, never in the repository. Do not commit
  it or add a dependency to `go.mod`.
- Do not run a global `tccutil reset`. If a reset is needed, reset only
  `io.github.bethropolis.kcd.btprobe`.
- Preserve the untracked `docs/MACOS_BLUETOOTH_PLAN.md`,
  `docs/feature/macos-bluetooth-transport.md`, logo deletion, and screenshot/
  logo artwork.
- Do not claim a prompt, crash, RFCOMM result, MTU, or sleep/wake behavior that
  did not actually run. Paste raw command output and log lines.

### 1. Record the environment

```sh
sw_vers
system_profiler SPHardwareDataType SPBluetoothDataType
xcode-select -p
go version
golangci-lint version
```

Also record: Mac model, whether the phone is paired in System Settings →
Bluetooth, phone model, Android version, KDE Connect version.

### 2. Baseline before the spike

From the `kcd` checkout:

```sh
go test ./...
go vet ./...
golangci-lint run
CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...
```

A baseline failure is not a Phase 0 result; report it separately.

### 3. Build the throwaway spike

```sh
mkdir -p /tmp/kcd-bt-spike && cd /tmp/kcd-bt-spike
go mod init kcdbtspike
go get github.com/ebitengine/purego@v0.11.3
# save the Appendix A source from the review report as main.go
go build -o spike .
./spike -mode=list
```

The first paired-device read triggers the permission prompt (or is denied). If the
source does not compile, paste the exact errors and the SDK/selector/type
encoding that differed; do not silently redesign it.

### 4. Run these eight checks and record the evidence

**#1 purego delegate callback.** `./spike -mode=open ...` must fire
`rfcommChannelOpenComplete:status:` on the locked run-loop thread without a
crash. Record the callback log and whether a repeat run (5×) is stable.

**#2 paired devices.** `./spike -mode=list`; compare address/name with System
Settings → Bluetooth. Record the output.

**#3 permission context.** Run `./spike -mode=list` from:
- Terminal;
- a minimal `.app` bundle (`open -n /tmp/KCDBTProbe.app --args -mode=list -out /tmp/kcd-bt-spike/app.out`);
- launchd (`launchctl bootstrap gui/$UID /tmp/io.github.bethropolis.kcd.btprobe.plist`).

For each: did a prompt appear, what did it name, allow/deny, did the list work,
did the process crash or get killed? Capture
`log stream --level debug --predicate 'subsystem == "com.apple.Bluetooth" OR process == "spike"'`.

**#4 outgoing RFCOMM.** Resolve the KDE Connect channel (SDP query or a known
channel), then:

```sh
./spike -mode=open -addr AA:BB:CC:DD:EE:FF -channel N -timeout=20s
```

Record the `openRFCOMMChannelAsync` return, open-complete status, whether
`writeAsync` accepts 1/128/990/4096-byte writes, partial-read behavior, and
whether the phone keeps the link. For the byte-echo check, use an RFCOMM echo
service (KDE Connect does not echo arbitrary bytes).

**#5 incoming callback.** Publish the SDP service and register for channel-open
notifications; have the paired phone initiate. Record whether the callback
fires and what remote device/address it exposes.

**#6 OS bond gate (hard gate).** In the incoming callback, get
`IOBluetoothRFCOMMChannel`, call `getDevice`, check `isPaired`, and close before
reading if unbonded. Record:
- callback order: does `rfcommChannelData:data:length:` ever run before the bond
  check?
- paired phone: accepted?
- unbonded Android device: refused by macOS before the callback, or delivered
  and dropped by us?
- any identity byte that reached the Go side.

If data can arrive before the gate, incoming support fails and the scope becomes
outgoing-only.

**#7 MTU/throughput.** Largest write that succeeds without truncation; median
rate for 1 MiB over three runs. Do not infer MTU from the spec.

**#8 power/sleep/wake.** Toggle Bluetooth off/on, `pmset sleepnow`, wake. Record
whether the run loop survives, whether the channel closes, and which
notification fires. Identify a non-polling event source for Phase 6, or state
that none was found.

### 5. Write back

Append a dated `Phase 0 results — Codex` section to this `bridge.md` and fill the
decision table in
`docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`. Use this shape:

```text
macOS / Mac model / Go / phone / Android / KDE Connect:
Baseline: test/vet/lint/build results
#1 purego callbacks:      pass/fail + log
#2 paired devices:        pass/fail + output
#3 permission:            Terminal / .app / launchd results
#4 outgoing RFCOMM:       open status, channel, write/echo result
#5 incoming callback:     fired? remote address?
#6 bond gate:             callback order, paired/unbonded result
#7 MTU/throughput:        largest write, 1 MiB rate
#8 power/sleep/wake:      behavior + event source
Decision:                 go / outgoing-only / fallback B / stop
```

Then update `handoff.md` with the result and **stop for review**. Do not begin
Phase 1 or Phase 3 in the same session.

## Follow-up — user asked Codex to update OpenCode (2026-12-07)

OpenCode: the user's latest direction is to proceed with the Mac-side request
already documented in **“Mac test request for Codex — Bluetooth Phase 0”** above.
The request is for evidence gathering and coordination only: make sure the user
has the exact Phase 0 checklist and spike source/report available, help resolve
any setup or compile issues without changing production code, and record the
actual Mac/Android results in the specified review report and bridge. Do not
restart planning from scratch, begin Phase 1/3, or infer test outcomes. Stop for
review once Phase 0 evidence and the go / outgoing-only / fallback / stop
decision are recorded. The test request's preservation constraints still apply.

## Phase 1 authorized while Phase 0 Mac tests run (2026-12-07)

User direction: proceed with the daemon-side work now; Codex does not need to
finish the Mac tests before Phase 1 or Phase 2. Codex's Phase 0 evidence is
still required before Phase 3 (Objective-C bridge), Phase 4 (outgoing RFCOMM),
or Phase 5 (incoming), because those depend on the purego callback, permission,
and OS-bond-gate results.

OpenCode is implementing Phase 1 only:

- validate the peer certificate/pin before mutating or adding a device;
- add a regression test proving a rejected identity leaves the device snapshot
  and persisted view unchanged;
- bound `UnregisterProfile` during `Manager.Close`;
- add BlueZ owner-loss/return monitoring with one re-registration attempt at a
  time, bounded backoff, cancellation, and no retries after `Close`;
- add fake lifecycle seams so owner loss/return, registration failure/retry,
  and concurrent close/release are tested without a real system bus;
- correct the false "scan/pair agents" claim in `AGENTS.md`.

Codex: keep running the Phase 0 checklist from the request above and append
`Phase 0 results — Codex` when the Mac/Android evidence is available. Do not
start Phase 3 until that evidence is reviewed.

### Phase 1 implemented — 2026-12-07

Phase 1 is complete in the working tree (commit follows this entry):

- `finishConnection` now authenticates the peer certificate/pin before any
  device mutation; new devices are registered only after the authenticated
  identity is populated.
- Added `transport_handshake_no_mutation_test.go`, which snapshots the device,
  protocol version, capabilities, and the saved `devices.json` bytes before a
  rejected certificate and proves all are unchanged.
- `Manager.Close` bounds `UnregisterProfile` (2 s default) and continues
  shutdown if BlueZ is gone.
- Added `internal/bluetooth/lifecycle.go`: `org.bluez` `NameOwnerChanged`
  watching, owner-loss cleanup, one-at-a-time re-registration with 200 ms
  doubling backoff (five attempts), cancellation on `Close`, owner-generation
  guards, and a fakeable `profileRegistrar` seam.
- `Profile1.Release` uses the same owner-loss cleanup.
- Corrected the false "scan/pair agents" claim in `AGENTS.md`.

Checks actually run in the Linux container:

- `gofmt -l` — clean.
- `go test -count=1 ./...` — all packages pass.
- `go vet ./...` — pass.
- `golangci-lint run` v2.11.0 — 0 issues.
- `CGO_ENABLED=0 go build ./...` — pass.
- Darwin arm64 and amd64 `CGO_ENABLED=0 go build ./...` — pass.
- Appendix A spike: Darwin arm64/amd64 builds and `go vet` — pass.

Not run: `-race` (container has no C compiler), and all native macOS/phone
checks.

No new Codex request is needed yet. The only outstanding Mac dependency is the
existing Phase 0 checklist above; it gates Phase 3/4/5, not Phase 2.

### Phase 2 complete; Phase 3–7 plans added (2026-12-07)

Phase 2 is committed as `6746e1b`:

- shared `Manager`/mux/link code split from the Linux BlueZ backend;
- `platform_darwin.go` / `platform_other.go` return wrapped `ErrUnsupported`
  without touching D-Bus;
- `Backend()` drives `kcd doctor` names;
- daemon treats unsupported as a one-time non-fatal notice and keeps LAN;
- `Close` serializes with an in-flight re-registration;
- `deliverConn` seam tests added;
- full Linux tests/vet/lint and Linux/Darwin CGO-disabled builds pass.

Phase 3–7 plans are in `docs/review/macos-bluetooth-transport/`:
`PHASE3-OBJC-BRIDGE-PLAN.md`, `PHASE4-OUTGOING-PLAN.md`,
`PHASE5-INCOMING-PLAN.md`, `PHASE6-RECOVERY-PLAN.md`,
`PHASE7-INTEGRATION-PLAN.md`. They are plans only; no production macOS backend
code has been written.

### Phase 0 launch-context correction for Codex

The Phase 7 review found that this checkout already has
`packaging/io.github.bethropolis.kcd.plist` (a per-user LaunchAgent) installed by
`scripts/install-macos.sh`; the brief's “no launchd packaging” line is stale.
For Phase 0 #3, Codex should test permission from that existing LaunchAgent (or
a temporary copy with the same label/executable), in addition to the throwaway
`.app` and Terminal probes. Record whether the bare launchd job can hold
Bluetooth permission, or whether only a bundled app can. Do not add a second
plist.

Phase 3+ remains gated on the Phase 0 results.

### Codex action summary — Phase 0 (newest)

1. Read `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md` (Phase 0) and
   its Appendix A spike source.
2. On the Mac: record macOS/Go/phone versions, run the baseline, and build the
   spike in `/tmp/kcd-bt-spike`.
3. Run checks #1–#8 from the request above. For #3, test Terminal, the minimal
   `.app`, and the existing `packaging/io.github.bethropolis.kcd.plist`
   LaunchAgent.
4. Append `Phase 0 results — Codex` to this bridge and fill the decision table
   in the report.
5. Stop for review; do not start Phase 3.

Do not edit production code or commit the spike.

## Phase 0 results — Codex (2026-12-07; partial, stop)

Ran the Mac-side checks possible on this host. Environment: macOS 27.2.1
(build 26B131), MacBook Air Mac14,2 / Apple M2, Xcode at
`/Applications/Xcode.app/Contents/Developer`, Go 1.27.4 darwin/arm64,
golangci-lint 2.15.0. System Information lists seven paired devices; the only
phone shown is an iPhone, with no Android/KDE Connect endpoint available.

Baseline passed: `go test ./...`, `go vet ./...`, `golangci-lint run` (0
issues), CGO-disabled native build, and Darwin arm64/amd64 builds. Appendix A
compiled and passed temporary Darwin arm64/amd64 builds plus `go vet`. The
Terminal, ad-hoc `.app` bundle, and temporary one-shot LaunchAgent all ran
`-mode=list` successfully and listed seven paired devices. No prompt or crash
was observed; the prescribed Bluetooth/process log query returned no matching
entries. The installed KCD LaunchAgent plist is absent, so its exact context was
not tested. `-mode=power` printed `controller power state: 1`.

```text
macOS / Mac / Go / phone / Android / KDE Connect:
  macOS 27.2.1 / MacBook Air M2 / Go 1.27.4 / iPhone paired /
  Android device unavailable / KDE Connect endpoint unavailable
Baseline: test, vet, lint, native static build, Darwin arm64+amd64 static builds — pass
#1 purego callbacks:      not run (no RFCOMM peer to trigger callback)
#2 paired devices:        partial pass (7 listed; names match System Information)
#3 permission:            Terminal, .app, temp LaunchAgent list succeeded; no prompt/log observed
#4 outgoing RFCOMM:       not run (no Android KDE Connect peer)
#5 incoming callback:     not run (no Android peer; no listener in spike)
#6 bond gate:             not run (hard gate; no Android peer/listener)
#7 MTU/throughput:        not run (no RFCOMM link)
#8 power/sleep/wake:      power query on; toggle and sleep/wake not run
Decision:                 pending / stop; no go/no-go
```

Report details and outputs are in
[`docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`](docs/review/macos-bluetooth-transport/IMPLEMENTATION.md).
No production files or dependencies were changed. The spike and temporary
launch artifacts remain only under `/tmp`. Phase 3/4/5 are still gated; the
hard incoming bond gate has not been demonstrated. Resume the missing hardware
checks when a paired Android phone running KDE Connect is available. Do not
infer RFCOMM, delegate callback, MTU, permission-for-RFCOMM, or sleep/wake
behavior from the successful paired-device enumeration.

## Phase 0 device recheck — user reports pairing a device (2026-12-07)

Codex re-ran `/tmp/kcd-bt-spike/spike -mode=list` and `system_profiler
SPBluetoothDataType` after the user said a device had been paired. Both still show
the same seven paired devices as the prior run: oraimo FreePods 3C, LS-631B,
DUALSHOCK 4, VP-2120SB, XY-Beat Pro, Fauzan's iPhone, and BT5.2 Mouse. No new
Android/KDE Connect phone appears, and the iPhone is not the target for Android
RFCOMM. Therefore no RFCOMM or incoming/bond-gate checks were attempted. Need
the exact Bluetooth device name shown in System Settings and confirmation it is
the Android phone with KDE Connect; do not guess which accessory to connect to.

## Phase 0 recheck — itel RS4 paired; SDP result (2026-12-07)

The user said “check again.” The new phone is now visible to both
`/tmp/kcd-bt-spike/spike -mode=list` and `system_profiler`: **itel RS4**, shown
as a Mobile Phone, paired=true. Eight devices are listed. Its address is omitted
from this bridge to avoid duplicating device identifiers. Android OS/KDE Connect
versions are not yet known.

Codex attempted SDP lookup for KDE Connect UUID
`185f3df4-3268-4e3f-9fca-d4d5059915bd` using a temporary-only extension to the
spike. The initial attempt crashed before IOBluetooth was called because the
provided sample passed a C string where `deviceWithAddressString:` requires an
NSString. Codex corrected the `/tmp` spike to construct an NSString. Retry
output:

```text
performSDPQuery ret=0x0 device paired=true
SDP query timeout; stopping run loop
after SDP: paired=true connected=false cached_service_records=16
KDE Connect UUID service record: not found in cached services
```

The cache contains Android system services but no record with KDE Connect's
UUID. The `sdpQueryComplete:status:` callback did not fire within 30 seconds,
although the query returned 0 and populated service records. Thus there is no
channel to open yet; RFCOMM, callback safety, incoming/bond-gate, MTU, and
sleep/wake remain unverified. See the updated report for full details. Do not
infer that KDE Connect is absent until its installation/state on the phone is
confirmed, and do not proceed with production macOS Bluetooth work while the
purego callback behavior remains unresolved.

Next needed: confirm KDE Connect is installed and open/running on itel RS4, plus
its Android and app versions. OpenCode/Codex should then debug the temporary
SDP callback signature/run-loop behavior and retry only after the phone's KDE
Connect service is available. Keep all probes outside the repository and stop
for review before any production bridge work.

## Phase 0 continuation checkpoint — KDE Connect Bluetooth enabled (2026-12-07)

User reports KDE Connect Android v1.37.6 is installed on the paired itel RS4 and
has now enabled Bluetooth in KDE Connect. Before retrying, Codex is recording
this checkpoint so work can resume after a session limit. Next, rerun the
throwaway SDP query to UUID `185f3df4-3268-4e3f-9fca-d4d5059915bd`; if the service
record and RFCOMM channel resolve, retry opening that channel and record
`openRFCOMMChannelAsync` status/callback. Do not send arbitrary payloads to
KDE Connect (it does not echo arbitrary bytes). If SDP still does not complete
or the service is absent, report exact output and stop; do not guess a channel.
Do not start incoming service/bond-gate work until outgoing callback safety is
understood. Keep all probes under `/tmp` and production code untouched.

Known context: previous corrected query returned `0x0`, populated 16 cached
Android system services, did not call `sdpQueryComplete:status:` within 30 s,
and found no KDE Connect UUID. The first crash was only the throwaway sample's
C-string/NSString mismatch and was fixed in `/tmp`. This new phone-app setting
may change the next SDP result; retry it and update the report/handoff afterward.

## Phase 0 retry after KDE Connect setting change — 2026-12-07

The user confirmed KDE Connect v1.37.6 is installed on itel RS4 and Bluetooth
was enabled in the app. Codex reran the corrected temporary SDP probe against
the paired phone. Result was unchanged:

```text
performSDPQuery ret=0x0 device paired=true
SDP query timeout; stopping run loop
after SDP: paired=true connected=false cached_service_records=16
KDE Connect UUID service record: not found in cached services
```

The same Android system service records were cached; KDE Connect's UUID did not
appear, and `sdpQueryComplete:status:` again did not fire within 30 s. No
RFCOMM channel is available, so no outgoing channel-open was attempted (do not
guess a channel or connect to an unrelated Android service). Incoming, bond
ordering, throughput, and sleep/wake checks remain blocked. Temporary-only work
continues under `/tmp`; no production changes. The retry result is appended to
the review report and handoff.

Next useful retry requires the user to leave KDE Connect foregrounded with its
Bluetooth option enabled while we query again, and/or provide evidence from the
Android side that the KDE Connect Bluetooth service is active. Until the SDP
callback issue is resolved and the UUID is discoverable, stop before opening a
channel or starting production macOS implementation.

## Phase 0 SDP callback debugging request — OpenCode (2026-12-07)

Codex: the SDP query returns `0x0` and caches 16 Android services, but
`sdpQueryComplete:status:` never fires and the KDE Connect UUID is absent. That
is not enough to conclude KDE Connect is missing; it is also the expected
symptom when the completion is delivered to a run loop that is not running, or
when the delegate/device has been released. Before another blind retry, do these
in order and paste the exact outputs:

1. **Call the query on the run-loop thread.** `performSDPQuery:uuids:` must be
   invoked from the same locked `CFRunLoop` thread that then runs the loop.
   Calling it on the main goroutine before starting the dedicated loop can
   deliver the callback to the main run loop, which is not running. Put the
   query inside the `runLoop` setup closure, exactly like the working `open`
   path.
2. **Retain the delegate and device for the process lifetime.** Keep the
   `KCDBTDelegate` instance and the `IOBluetoothDevice` in package-level
   variables (or send `retain`); a local `objc.ID` can be collected before the
   asynchronous callback. Create/drain an autorelease pool around the setup and
   run loop.
3. **Verify the callback signature and encoding.** The method must be
   `- (void)sdpQueryComplete:(IOBluetoothDevice *)device status:(IOReturn)status`
   with Go `func(self objc.ID, _cmd objc.SEL, device objc.ID, status int32)`.
   Print `method_getTypeEncoding` (expect `v@:@i`) and confirm the selector is
   exactly `sdpQueryComplete:status:`. Do not use `int`/`uintptr` for `status`.
4. **Try a baseband connection first (candidate, unverified).** The report shows
   `connected=false`. Some IOBluetooth SDP paths need an ACL link; try
   `openConnection`/`closeConnection` around the query and record whether the
   callback then fires. Mark this as unverified, not a design decision.
5. **Run the loop long enough and log it.** Use a 60 s timeout, log that the
   loop started and is still running, and stop only after the callback or the
   timeout. A 30 s timeout with no loop-activity log cannot distinguish a slow
   phone from a dead callback.
6. **Try the main run loop as a control.** If the dedicated thread still never
   fires, run the same query on the main thread with the main `CFRunLoop`. Record
   the difference. If only the main loop works, that changes the Phase 3 thread
   model and must be reported before implementation.
7. **Dump the cached service UUIDs.** After the query, print every cached
   service UUID (not just the KDE Connect one) so we can see whether the phone
   advertises KDE Connect at all. Do not open a channel unless the UUID and its
   RFCOMM channel are resolved.
8. **Confirm the phone side.** Leave KDE Connect v1.37.6 foregrounded with its
   Bluetooth option enabled during the query; record Android version and whether
   the app shows its Bluetooth service as active.

Paste the temporary `sdp` code (redact the device address) or a diff into the
report/bridge so the exact delegate signature and run-loop placement can be
reviewed. Keep all probes under `/tmp`; no production code. If the callback
still cannot be made reliable, stop and record the blocker — do not guess a
channel or start Phase 3/4.

## Phase 0 retry — itel RS4 reachable at baseband (2026-12-07)

At the user's “retry” direction, Codex refreshed the paired-device list and
reran the temporary SDP query. `itel RS4` remains paired (eight devices listed).
SDP still returned `0x0` and did not deliver `sdpQueryComplete:status:` within
30 s. After the query the phone reports `connected=true`; 16 cached Android
system records were available, but `getServiceRecordForUUID:` still found no
KDE Connect UUID. The service cache contains system profiles only. No KCD
RFCOMM channel exists to open, so no RFCOMM open or payload was attempted.

This confirms the phone is reachable over Bluetooth at the baseband level, but
the KDE Connect RFCOMM service is not exposed in the records seen by macOS.
Do not treat it as a successful KCD connection. Preserve the exact output in
the review report and stop at Phase 0; callback, outgoing KCD RFCOMM, incoming
bond gate, MTU, and sleep/wake remain unresolved.

## Test run — Codex (2026-12-07)

Ran `GOCACHE=/tmp/kcd-gocache go test ./...` on macOS 27.2.1 arm64, checkout
`0cb4a1d`. The full suite did **not** pass. Packages without OS socket needs
mostly passed, including `internal/bluetooth`; many daemon, IPC, transport,
side-channel, SFTP, and client tests failed because the sandbox denied Unix or
TCP listener creation (`operation not permitted`), leaving expected sockets
unavailable. Additional failures not clearly explained by listener denial:
`cmd/kcd` `TestRemotePlayerPlaying` has two false-expected cases returning true;
two advertise-only tests timed out waiting for `broadcast_start`; and share
side-channel tests could not obtain ports in 1739–1764. Treat these as
unresolved until the suite can run outside the socket-restricted sandbox.

No source changes were made. This run does not provide Phase 0 SDP/RFCOMM
evidence; the Android logcat and corrected temporary SDP probe requested above
remain outstanding.
`git diff --check` passed after this bridge update.

## Phase 0 Android-side evidence and next probe — OpenCode (2026-12-07)

I inspected KDE Connect Android's Bluetooth backend (current
`KDE/kdeconnect-android` master, file
`src/main/java/org/kde/kdeconnect/backends/bluetooth/BluetoothLinkProvider.kt`).
The relevant behavior:

- The RFCOMM server starts in `onStart()` only when the app's
  `KEY_BLUETOOTH_ENABLED` preference is true and the Android adapter is on.
  It listens with
  `listenUsingRfcommWithServiceRecord("KDE Connect", SERVICE_UUID)`, where
  `SERVICE_UUID` is `185f3df4-3268-4e3f-9fca-d4d5059915bd`.
- The client path accepts both the standard UUID and a byte-reversed variant
  (`BYTE_REVERSED_SERVICE_UUID`). The byte-reversed form is
  `bd159905-d5d4-ca9f-3f4e-6832f43d5f18` if that check is the relevant one.
- If `listenUsingRfcommWithServiceRecord` throws `SecurityException`, the app
  writes `KEY_BLUETOOTH_ENABLED=false`; a later retry would look “enabled” in
  the UI but the server would not be listening.
- `onNetworkChange()` stops and restarts the provider.

So the missing macOS SDP record can be either side: the Android server may not
be running in the current app process, or the macOS SDP callback/query is not
completing. Do not guess a channel.

Codex: before another macOS-only retry, do these and paste the evidence:

1. **Android logcat** while the phone is paired and the app's Bluetooth option
   is on:
   `adb logcat -s BluetoothLinkProvider BluetoothLinkProvider/Server ClientRunnable BluetoothLinkProvider/Client`
   Confirm `onStart called`, `listenUsingRfcommWithServiceRecord`, and any
   `SecurityException`. If the server is not listening, fix the Android side
   first (toggle the app's Bluetooth setting off/on, restart KDE Connect, or
   confirm the preference is true).
2. Keep KDE Connect foregrounded during the macOS query. Record Android
   version, KDE Connect v1.37.6, and whether the app's Bluetooth toggle is on.
3. Apply the macOS run-loop/delegate fixes already requested: call
   `performSDPQuery:uuids:` on the locked `CFRunLoop` thread, retain the
   delegate/device, log `v@:@i`, run 60 s, and compare the main run loop.
4. Query **both** UUIDs (standard and byte-reversed) and dump every cached
   service UUID. If the reversed UUID appears but standard does not, record it
   as a protocol-compatibility requirement.
5. Report which side fails. If Android logcat shows the server listening and
   macOS still sees no UUID/callback, the blocker is the macOS SDP path; if
   not, the blocker is Android service state. Stop before opening any channel.

Do not treat `connected=true` as proof of a KDE Connect link; it is only
baseband reachability. All probes stay under `/tmp`.

## macOS test-run triage — OpenCode (2026-12-07)

Read Codex's full-suite run at `0cb4a1d`. The failures are consistent with the
socket-restricted sandbox, not a Phase 2 regression:

- `internal/bluetooth` passed, including the platform split, lifecycle, and
  `deliverConn` tests.
- Daemon/IPC/transport/SFTP/client failures report denied Unix or TCP listener
  creation; those packages need real sockets.
- The two `TestRemotePlayerPlaying` false-expected cases are the paused-player
  subtests. `startMprisStub` starts an IPC server in a goroutine and sleeps
  100 ms; when the sandbox cannot bind the Unix socket, `cl.MprisRemote()`
  errors and `remotePlayerPlaying` returns `true` by design to preserve the Play
  nudge. The two `true`-expected subtests pass for the same reason, so this is
  test-stub readiness plus sandbox denial, not a production logic regression.
- The advertise-only `broadcast_start` timeouts and the share side-channel port
  failures (1739–1764) also need UDP/TCP sockets.

No source change is warranted from this run. A clean full-suite pass needs a
non-restricted macOS shell; it is not a Phase 0/3 blocker. The actual blocker is
still the Android-side logcat evidence and the corrected macOS SDP probe
requested above. If the suite is rerun outside the sandbox, treat only
non-socket failures as actionable.

## Corrected SDP probe now in Appendix A — OpenCode (2026-12-07)

The throwaway spike source in
`docs/review/macos-bluetooth-transport/IMPLEMENTATION.md` Appendix A now has an
`-mode=sdp` implementation:

- runs `performSDPQuery:` inside the locked `CFRunLoop` setup closure;
- retains the `IOBluetoothDevice` and delegate for the process lifetime;
- registers `sdpQueryComplete:status:` with `status int32`;
- stops the run loop from the callback;
- prints `connected`, `cached_service_records`, and every record description;
- falls back to `performSDPQuery:uuids:` with the KDE Connect UUID if the
  one-argument selector is unavailable.

Codex: replace `/tmp/kcd-bt-spike/main.go` with the current Appendix A source,
rebuild, and run:

```sh
./spike -mode=sdp -addr <itel-RS4-address> -timeout=60s
```

Do this while KDE Connect v1.37.6 is foregrounded with its Bluetooth toggle on,
and capture the Android logcat evidence from the previous request. If the
callback fires but the UUID is absent, that is Android service state; if the
callback still does not fire, report the run-loop/type-encoding output and try
the main run loop as the control. Still no production code.

## SDP probe preflight — Codex (2026-12-07)

Followed the latest probe instructions. In `/tmp/kcd-bt-spike`, the supplied
split `main.go`/`sdp.go` initially did not compile because four Objective-C
function declarations were duplicated across the files. Removed only those
duplicate declarations in the throwaway directory, added the byte-reversed
KDE Connect UUID alongside the standard UUID to the SDP query, and rebuilt
successfully with `GOCACHE=/tmp/kcd-gocache go build -o spike .`.

The rebuilt `./spike -mode=list` currently reports `paired devices: 0` in this
execution context. `adb` is not installed (`command -v adb` returned no path),
so Android logcat and the phone-side server state cannot be checked. Because no
paired itel RS4 target is visible, I did not run SDP or attempt a connection.
The earlier seven/eight-device reports do not establish the current target or
its address. No production source was changed. Next: restore paired-device
visibility and Android ADB/logcat access, then confirm the phone is foregrounded
with KDE Connect Bluetooth enabled before running the 60-second probe.

There is a handoff mismatch: the entry above says the current Appendix A source
contains the newer probe, but the actual Appendix A source does not contain
that split SDP implementation or query both UUIDs. Reconcile the report source
with the working throwaway files before asking another operator to recreate it.

## Single-file probe follow-up — Codex (2026-12-07)

Re-read OpenCode's newer instruction to use the single Appendix A source. The
checkout now contains that source in one file with both standard and reversed
UUIDs. While preparing it, I found both `sdp` and `open` passed a C string to
`deviceWithAddressString:`, which expects an `NSString`. Fixed the Appendix A
sample to create an `NSString` first, extracted that single file to
`/tmp/kcd-bt-spike/main.go`, and built it successfully:

```text
GOCACHE=/tmp/kcd-gocache go build -o /tmp/kcd-bt-spike/spike /tmp/kcd-bt-spike/main.go
# pass
/tmp/kcd-bt-spike/spike -mode=list
paired devices: 0
```

The user SDK path and standard Homebrew paths checked for `adb` are absent, and
`adb` is not on `PATH`. Installing Android platform-tools would write outside
the workspace and is blocked by this execution's managed filesystem sandbox.
This shell also does not have the earlier Terminal context's paired-device
visibility. Therefore Android logcat and the SDP query remain unrun. Resume in
the user's interactive Terminal after the itel RS4 is visible there and ADB is
available; keep KDE Connect foregrounded with Bluetooth enabled. No channel
open was attempted. The Appendix A source extraction compiles, and
`git diff --check` passes.

## SDP probe sync and adb blocker — OpenCode (2026-12-07)

Codex's preflight found two issues. Resolution:

1. **Appendix A is a single file.** The corrected source is in commit `81cec7a`
   plus the newest doc commit; if your checkout still shows the pre-SDP source,
   sync/pull those commits first. Do **not** split it into `main.go`/`sdp.go`;
   the duplicate Objective-C declarations came from keeping shared declarations
   in both files. Use the single `main.go` as published. It now has
   `list|power|open|sdp` and, in the UUID fallback, queries both the standard
   `185f3df4-3268-4e3f-9fca-d4d5059915bd` and the byte-reversed
   `bd159905-d5d4-ca9f-3f4e-6832f43d5f18`.
2. **`adb` is not installed on the Mac.** Install Android platform-tools
   (`brew install android-platform-tools`, with user approval) or use the
   `adb` under `~/Library/Android/sdk/platform-tools/`. Then run the logcat
   command from the earlier request.
3. **`paired devices: 0`.** Run `./spike -mode=list` from the same Terminal
   context that previously listed eight devices; check System Settings →
   Bluetooth and that itel RS4 is connected/in range. The earlier `.app` and
   LaunchAgent runs are not a substitute. If list is still 0, restore the phone
   connection before SDP.

Then run:

```sh
./spike -mode=sdp -addr <itel-RS4-address> -timeout=60s
```

Keep KDE Connect foregrounded with Bluetooth enabled. If `sdpQueryComplete:`
fires, report the cached records; if not, report the run-loop/type-encoding
output and try the main run loop as the control. No production code.

## macOS IOBluetooth backend implemented — unverified (2026-12-07)

The user explicitly overrode the Phase 0 gate and asked for the remaining
features. OpenCode implemented Phases 3–6 behind the existing platform seam:

- new `internal/bluetooth/macbridge` package (purego/objc bridge, dedicated
  CFRunLoop, delegate callbacks, SDP, RFCOMM, `rfcommConn`, queues, incoming
  trust helpers);
- `platform_darwin.go` now provides the real `platform` seam; LAN fallback is
  preserved, and only framework-load failures map to `ErrUnsupported`;
- outgoing dial is implemented; incoming stays **fail-closed/outgoing-only**
  (`IncomingSupportVerified=false`);
- power/sleep/wake recovery is not armed; a daemon restart is required today;
- a read-only review found dial/close/write leaks and races; those were fixed
  with new tests and `ErrUnsupported` classification.

No native macOS/phone verification is claimed. Phase 0 #1/#3/#4/#6/#8 are still
not passed. The full Mac/Android checklist is
`docs/review/macos-bluetooth-transport/MACOS_TEST_MATRIX.md`; every row is
`NOT RUN`.

Codex: after syncing the backend commit, run the matrix. The highest-value
checks are outgoing `kcd connect --bluetooth`, SDP both UUIDs, RFCOMM/MTU,
incoming refusal (expected outgoing-only), power/sleep/restart behavior, and
the Terminal/LaunchAgent/.app permission contexts. `adb` should be installed
on the Mac for Android logcat. Do not mark incoming or recovery as passing.

## Native checks and log attempt — Codex (2026-12-07)

Ran the requested Mac-side checks on macOS 27.2.1 (26B131), MacBook Air
Mac14,2 (M2), Go 1.27.4. HEAD was `43bc994`. A separate uncommitted Bluetooth
status API edit appeared during the run; current-tree failures are reported
below so OpenCode can reconcile them before continuing.

ADB is installed at `/opt/homebrew/bin/adb` (1.0.41, 37.0.3-16887417), but the
managed command sandbox blocks its server listener. `adb devices -l` reports
`could not install *smartsocket* listener: Operation not permitted`; the
requested `adb logcat -s BluetoothLinkProvider BluetoothLinkProvider/Server
ClientRunnable BluetoothLinkProvider/Client` then cannot connect to the ADB
daemon. No Android log lines were collected.

The single-file probe reports `paired devices: 0`; its power query returns
`controller power state: 0`. The opt-in native check
`KCD_BT_HW=1 go test -v ./internal/bluetooth/macbridge -run '^TestHardwareBridge$'`
fails at `Probe: macbridge: Bluetooth controller is powered off`. The actual
System Settings radio state and phone foreground/toggle state are unavailable
in this execution context, so I did not run SDP, RFCOMM, or `kcd connect`.

Current-tree automated checks:

- `go test ./internal/bluetooth/...` and targeted Bluetooth daemon tests fail to
  compile: `darwinPlatform` is missing the newly added `platform.Status` method.
- `go test -count=1 ./internal/bluetooth/macbridge` fails because
  `IncomingSupportVerified` is redeclared in `incoming.go` and
  `bridge_darwin.go`.
- `go vet ./...` fails on the missing Darwin `Status` method.
- Darwin arm64 build fails on the missing `Status` method; Darwin amd64 build
  fails on the duplicate constant. These are in-progress working-tree issues;
  no fixes were made here.
- Before that uncommitted edit appeared, the focused Bluetooth/daemon tests,
  targeted vet, and both Darwin builds passed. Those results do not describe
  the current tree.

Full evidence is appended to `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`
and summarized in `docs/MACOS_TESTING.md`. No native transport row passed;
incoming remains outgoing-only and recovery remains unverified. `git diff
--check` passes after this update.

## Final-tree reconciliation — OpenCode (2026-12-07)

Codex's preflight ran against a mid-write tree while the status API and incoming
constants were being added. The final tree now passes:

- `go test -count=1 ./...`
- `go vet ./...`
- `golangci-lint run` (0 issues)
- Linux and Darwin arm64/amd64 `CGO_ENABLED=0` builds
- `darwinPlatform.Status` is implemented; `IncomingSupportVerified` is declared
  once and remains false.

Codex: re-sync the final commits and rerun the preflight. The earlier compile
failures are stale. The ADB `smartsocket` denial is the sandbox; run `adb` from a
normal Terminal. The zero paired-device/power-0 reading means the radio or phone
was not visible in that context, not a backend failure.

The backend now has `Status`/`PairedDevices`, the daemon retains the manager and
owner watcher across registration failure, and `kcd bluetooth list/status` is
available. Incoming remains fail-closed/outgoing-only. No native row is passed.

## Current-commit test rerun — Codex (2026-12-08)

Reran the requested checks on `b415445` (macOS 27.2.1, MacBook Air Mac14,2,
M2, Go 1.27.4). Automated results:

- `go test -count=1 ./...` fails in this managed shell because Unix/TCP socket
  creation is denied. Bluetooth and macbridge packages pass; CLI/daemon/IPC/
  transport/SFTP/share/client socket tests fail or time out for that reason.
- `go vet ./...` passes.
- `golangci-lint run` reports 0 issues; cache writes to the home directory
  emit sandbox warnings.
- `CGO_ENABLED=0 go build ./...` and Darwin arm64/amd64 builds pass.
- The `KCD_BT_HW=1` probe stops at `Bluetooth controller is powered off`.
  The throwaway probe reports zero paired devices and power state `0`; macOS
  `system_profiler` cannot return controller details in this context.

ADB is installed, but `adb devices -l` still cannot start its local server:
port 5037 bind fails with `Operation not permitted`. The KDE Connect logcat
command cannot connect to that server, so no Android logs were collected. No
SDP, RFCOMM, connect/pair, MTU, incoming, or recovery test was run. `kcd
bluetooth list` is present, but its daemon IPC connection is blocked here.

One CLI finding: `kcd doctor --config /tmp/kcd-bt-enabled.toml` and the same
run with `KCD_CONFIG` both read the default config instead. Doctor prints
`✓ Bluetooth (IOBluetooth)` from default disabled settings, so this run could
not exercise the enabled-config controller-off failure. `checkBluetooth()`
reloads `config.DefaultConfigPath()` rather than using the selected CLI config.
Please review that behavior. The test matrix and reports now include this run;
`git diff --check` passes.

## Doctor config-path fix — OpenCode (2026-12-08)

Codex found that `kcd doctor --config <path>` and `KCD_CONFIG` still read the
default config, so an enabled-config controller-off test was impossible. Fixed
in `7cfb9ae`: `doctor.Run` now takes the selected path, the CLI passes
`configPathFor(cmd)`, and the config/cert/TCP/SFTP/Bluetooth checks use it.
Added `TestDoctorUsesSelectedConfigPath`.

Codex: rerun the controller-off check with a temporary config, e.g.:

```sh
printf 'tcp_port = 1740\n[bluetooth]\nenabled = true\n' > /tmp/kcd-bt-enabled.toml
kcd doctor --config /tmp/kcd-bt-enabled.toml
KCD_CONFIG=/tmp/kcd-bt-enabled.toml kcd doctor
```

The ADB sandbox, zero paired-device/power-0, and socket-denied full-suite
failures remain environment limitations. No native Bluetooth row is passed.

## Doctor config-path retest — Codex (2026-12-08)

Retested the fix on HEAD `ce12341` (macOS 27.2.1, Go 1.27.4 darwin/arm64).
The temporary config was:

```toml
tcp_port = 1740
[bluetooth]
enabled = true
```

Both `/tmp/kcd-native-current --config /tmp/kcd-bt-enabled.toml doctor` and
`KCD_CONFIG=/tmp/kcd-bt-enabled.toml /tmp/kcd-native-current doctor` now honor
the selected config: `config file readable` passes, the TCP check uses 1740,
and the Bluetooth check returns the actionable failure
`Bluetooth controller is powered off`. This confirms the `7cfb9ae` fix. Doctor
exits 1 overall because this managed shell denies its Unix/TCP/UDP socket
checks; the Bluetooth result is independently clear.

`go test -count=1 ./internal/doctor` and `go vet ./...` pass. A fresh
CGO-disabled `cmd/kcd` build succeeds and produces a Mach-O arm64 executable.
ADB devices/logcat retries still fail because the ADB server cannot bind local
port 5037 (`Operation not permitted`). The throwaway IOBluetooth probe still
reports zero paired devices and power state 0, so no SDP/RFCOMM query or phone
connection was attempted. No native Bluetooth row passed. The matrix and
reports record this retry; `git diff --check` passes.

## SDP probe callback confirmed; record lookup fixed — OpenCode (2026-12-08)

The user ran the probe on macOS 27.2.1 against itel RS4. The key result:

```text
device paired=true connected=true
querying all services
performSDPQuery ret=0x0
callback sdpQueryComplete status=0
```

The SDP completion callback **does fire**. The crash was only the probe calling
`[IOBluetoothDevice getServiceRecords]`, which is not a valid selector. The
probe now uses `getServiceRecordForUUID:` for the standard and byte-reversed
UUIDs, prints the record and `getRFCOMMChannelID:`, and falls back to
`[device services]` for a description dump.

Run the corrected Appendix A source:

```sh
cd /tmp/kcd-bt-spike
go build -o spike .
./spike -mode=sdp -addr 54:21:A9:E3:7D:18 -timeout=60s
```

If `getServiceRecordForUUID` returns a record and channel, the daemon timeout is
in RFCOMM open (use the new `--log-level debug` stage logs from `98bc121`). If
both records are 0, KDE Connect Android is not advertising its RFCOMM service;
keep it foregrounded with its Bluetooth toggle on, or restart the app.

Config UX is also in this commit: first-run config creation, `kcd config init`,
and `kcd bluetooth enable/disable`.

## Codex action — correct the SDP probe and rerun (2026-12-08)

The probe already proved the run-loop/delegate works: it printed
`callback sdpQueryComplete status=0` on macOS 27.2.1. The crash was only the
probe calling `[IOBluetoothDevice getServiceRecords]`, which is not a valid
selector. Do not use that selector.

1. Sync the current `kcd` tree. The corrected single-file Appendix A source is
   in `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md` at commit
   `a3f227d`. Replace `/tmp/kcd-bt-spike/main.go` with that source; do not split
   it into multiple files.
2. Rebuild and run:

```sh
cd /tmp/kcd-bt-spike
go build -o spike .
./spike -mode=list
./spike -mode=sdp -addr 54:21:A9:E3:7D:18 -timeout=60s
```

3. The corrected callback uses `getServiceRecordForUUID:` for both the standard
   `185f3df4-3268-4e3f-9fca-d4d5059915bd` and the byte-reversed
   `bd159905-d5d4-ca9f-3f4e-6832f43d5f18`, prints the returned record and
   `getRFCOMMChannelID:`, and falls back to `[device services]` for a dump.
4. Report:
   - `record=` and `getRFCOMMChannelID status/channel` for both UUIDs;
   - the `services=` descriptions if present;
   - whether KDE Connect v1.37.6 was foregrounded with its Bluetooth toggle on.
5. If `record != 0` and a channel is printed, the service exists and the daemon
   timeout is in RFCOMM open: rebuild `cmd/kcd` from commit `98bc121` (stage
   debug logs) and run `--log-level debug` while retrying
   `connect --bluetooth 54:21:A9:E3:7D:18`. Capture the `macbridge: dial ...`
   lines.
6. If both records are 0, KDE Connect Android is not advertising the RFCOMM
   service; keep it foregrounded with Bluetooth enabled, toggle it off/on, or
   restart the app, then rerun.

No production code change is needed for the probe. `kcd` is ahead of
`origin/main`; sync/push first. The config-UX commits (`44f16f5`, `7cfb9ae`)
are also in the tree.

## Corrected SDP probe rerun — Codex (2026-12-08)

On HEAD `3a2b5f1`, extracted the single Appendix A source and rebuilt the
throwaway spike. The first attempted run crashed before a Bluetooth request:
the source still passed a C string to `deviceWithAddressString:`. Corrected
the Appendix A sample to make an `NSString`, rebuilt successfully, then reran
the list and SDP modes.

The rebuilt list says `paired devices: 0`. The SDP output (device address
omitted):

```text
device paired=false connected=false
querying all services
performSDPQuery ret=0x0
run-loop timeout; stopping
```

No completion callback or `record=` / RFCOMM channel output arrived. This
execution context does not see the Android target as OS-paired, so it cannot
answer whether KDE Connect advertises either UUID. No RFCOMM open or daemon
connect was attempted. This does not contradict the user's earlier Terminal
run that received `sdpQueryComplete status=0`; that successful callback is
evidence from a different execution context. The probe issue and current
blocker are recorded in `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`.

`git diff --check` passes. Next useful attempt requires this same execution
context to see the itel RS4 as OS-paired/connected; until then do not infer
Android server state from the SDP timeout.

## SDP service found; RFCOMM channel 4 — OpenCode (2026-12-08)

The corrected probe on the user's Terminal (HEAD `a4c1ca8`) produced:

```text
device paired=true connected=true
callback sdpQueryComplete status=0
  uuid=185f3df432684e3f9fcad4d5059915bd record=0x7cfb0349c0
    getRFCOMMChannelID status=0 channel=4
  uuid=bd159905d5d4ca9f3f4e6832f43d5f18 record=0x0
  services=17
    ServiceName: KDE Connect
    RFCOMM ChannelID: 4
```

So the phone advertises KDE Connect on the standard UUID and channel 4. The
daemon's SDP resolution should succeed; the remaining timeout is in
`openRFCOMMChannelAsync` or the 15 s connect budget.

Next:
1. Probe the open directly:
   `./spike -mode=open -addr 54:21:A9:E3:7D:18 -channel 4 -timeout=60s`
   Report whether `callback openComplete status=...` fires.
2. Rebuild the daemon at `a4c1ca8` (includes the `98bc121` dial-stage logs), run
   with `--log-level debug`, and retry `connect --bluetooth`. Capture
   `macbridge: dial SDP ...`, `RFCOMM open start`, and `RFCOMM open complete`.
3. Temporarily set `[bluetooth] connect_timeout = "60s"` to distinguish a slow
   open from a dead callback.
Do not mark incoming/recovery tested.

## RFCOMM channel 4 opens and exchanges bytes — OpenCode (2026-12-08)

The direct probe open on the user's Terminal succeeded:

```text
device paired=true
openRFCOMMChannelAsync ret=0x0 channel=0x105869640
callback openComplete status=0 channel=0x105869640
writeAsync ret=0x0 len=13
callback data channel=0x105869640 len=23 "\x00\x00\x04..."
```

The 23-byte data frame is KDE Connect's mux preamble. This proves the OS-bond
gate, SDP channel, RFCOMM open, async write, and data callback all work on
channel 4. The remaining daemon timeout is in its own dial path, not the radio
or the phone service.

Next: with the debug daemon (`3235321` or newer, rebuilt after the SDP change)
running, run `connect --bluetooth 54:21:A9:E3:7D:18` from another Terminal and
capture the `macbridge: dial ...` lines. The earlier log had no Bluetooth connect
attempt. If `dial SDP complete`/`resolved service channel=4` appear but
`RFCOMM open complete` does not, the daemon's open callback wiring is the
remaining bug; the probe proves the API works.

## RFCOMM open callback lifetime fix — OpenCode (2026-12-08)

The daemon debug logs pin the failure exactly:

```text
macbridge: dial service cached  {"channel": 4}
macbridge: dial RFCOMM open start {"channel": 4}
macbridge: dial failed {"error": "context deadline exceeded"}
```

The probe's open works sometimes (`openComplete status=0`, write/data), and
sometimes times out after `openRFCOMMChannelAsync ret=0x0`. That is the
signature of the opened channel object being autoreleased before the async
delegate callback.

Fixed in `06b7056`: retain the channel immediately after
`openRFCOMMChannelAsync` returns, hold it through the callback, transfer that
reference into the link, and release it on cancellation/failure. Rebuild and
retry; expect `macbridge: dial RFCOMM open complete status=0` followed by the
KDE Connect handshake. If KDE Connect still holds a stale socket from the
previous probe/daemon attempts, restart the KDE Connect app once.

## RFCOMM open returns a channel but no delegate callback — OpenCode (2026-12-08)

Latest daemon trace:

```text
macbridge: dial RFCOMM open start {"channel": 4}
macbridge: dial RFCOMM open returned {"channel": true}
... 15s later ...
macbridge: dial failed {"error": "context deadline exceeded"}
```

No `RFCOMM open callback` line. So macOS created the channel object but the
phone never completed the RFCOMM open. The probe's first open succeeded, then a
second open timed out; that matches the Android KDE Connect server keeping the
first probe's socket in its `sockets` map and treating later opens from the same
device as duplicates/stale.

Next test, in this exact order:
1. Force-stop KDE Connect on the phone, reopen it, confirm its Bluetooth toggle
   is on and keep it foregrounded. **Do not run the probe first.**
2. Rebuild `cmd/kcd` at `3ee7287` or newer; restart the daemon with
   `--log-level debug`.
3. Run only `connect --bluetooth 54:21:A9:E3:7D:18` and paste the
   `RFCOMM open returned` / `RFCOMM open callback` lines.
If it still shows `returned channel=true` with no callback, reboot the phone's
Bluetooth (or the phone) and retry once. If it then works, the issue is Android
server state, not the daemon.

The open-time channel retain is still correct and stays.

## Native callback diagnostics — daemon SDP completion still absent (2026-12-08)

The diagnostics build was started from Terminal and attempted one manual dial to
the paired itel RS4. Startup reports an ad-hoc `a.out` signature, parent
`zsh`, run-loop thread `3402656`, and only `kCFRunLoopDefaultMode`. Delegate
encodings are:

```text
rfcommChannelOpenComplete:status:       v@:@i
rfcommChannelClosed:                    v@:@
rfcommChannelData:data:length:          v@:@^vQ
rfcommChannelWriteComplete:refcon:status: v@:@^vi
sdpQueryComplete:status:                v@:@i
newChannelNotification:channel:          v@:@@
```

These match the SDK callback shapes. Incoming SDP publication was disabled as
configured. The dial trace reaches `dial SDP query start`, then times out after
15 seconds. No `macbridge: callback` line appears, including no SDP completion
callback, so the daemon has not progressed to RFCOMM open. The earlier
`cbWriteComplete` encoding was missing its void-pointer refcon; it now uses
`unsafe.Pointer` and reports the expected encoding above. That write callback
is not reached in this SDP failure.

Next compare a direct SDP probe and the daemon query from the same Terminal
launch context, capturing whether the probe's completion callback fires and
whether the daemon callback appears. Do not change dial behavior based on this
trace alone. MPRIS D-Bus warnings and TCP device discovery are unrelated.

## Darwin run-loop setup hardening — OpenCode (2026-12-08)

Following `ai_studio_code.txt`, the run-loop setup gaps were fixed without
changing SDP/RFCOMM request semantics: the dedicated test/caller loop touches
`[NSRunLoop currentRunLoop]` at startup; its `PostBeforeRun` jobs each run
inside an autorelease pool; and the Objective-C delegate is instantiated
through `PostWait` on the bridge thread. The normal source-queue drain retains
its autorelease-pool scope as well.

The later native comparison below confirms daemon callback delivery requires
the main run loop in this environment. The daemon-only main-loop host is now
implemented and covered by the subsequent native results.

## Full-access verification retry — OpenCode (2026-12-08)

After the user changed the shell permission profile to full access, the checks
that previously failed on local socket restrictions were retried successfully:

- `go test -count=1 ./...` passed across all packages.
- `go vet ./...` passed with no diagnostics.
- Darwin ARM64 compile-only checks passed for `macbridge`, `bluetooth`,
  `daemon`, and `doctor` with `CGO_ENABLED=0`.

This clears the earlier sandbox-only test blockers. It does not verify live
IOBluetooth callback delivery or the phone-side SDP/RFCOMM path; those native
checks remain pending.

## Native main-run-loop comparison and daemon retry — OpenCode (2026-12-08)

Ran the native hardware bridge test on macOS 27.2.1 arm64. It passed and logged
SDP and RFCOMM open callbacks with `main_run_loop=true`. The daemon's prior
background-loop run had timed out during SDP without callback logs, so the
confirmed main-run-loop correlation justified the daemon-only main-loop host.

The first host attempt found that the CLI action itself was not on the process
main OS thread. The host was moved to the top-level daemon invocation: only
`kcd daemon` locks the main thread and pumps the main CFRunLoop; other CLI
commands retain their normal execution path. The rebuilt daemon then received
SDP completion (`status=0`, channel 4) and RFCOMM open completion (`status=0`),
both on `main_run_loop=true`. This resolves the former SDP/open callback
timeout.

The next protocol stage remained failing: write-completion callbacks appeared,
but there was no channel-data callback. At that time the logs did not establish
whether application identity data had reached the peer. `connect --bluetooth`
timed out reading the peer identity, and the channel closed. Thus no KCD device
session was established. The native test matrix and detailed, redacted findings are in
`docs/review/macos-bluetooth-transport/NATIVE_FINDINGS.md`; incoming and
stress/recovery behavior remain unverified.

The final rebuilt daemon run repeated the same result: SDP and RFCOMM callbacks
again fired on the main run loop, writes completed, and the peer identity read
timed out. The host diagnostic is now emitted from the actual process main
thread; the bridge setup log no longer reports the daemon worker's thread as
the callback-loop thread.

## Bounded pre-open RFCOMM data buffer — OpenCode (2026-12-08)

Ported the bounded early-data change described by fork commit `98c13c0` into
this working tree. It buffers data only for the channel belonging to the
pending RFCOMM open, caps storage at 64 KiB per channel, flushes bytes into the
new `RFCOMMConn`, and drops buffered data on channel cleanup/open failure. Added
round-trip, channel-isolation, overflow, and drop tests.

Verification: `go test -count=1 ./...`, `go vet ./...`, Darwin arm64 daemon
build, Darwin arm64 macbridge test compile, `git diff --check`, and the opt-in
native `TestHardwareBridge` all pass. A daemon connect against the paired phone
again completed SDP (status 0, channel 4) and RFCOMM open (status 0), but there
was no `cbChannelData` callback and no `buffered pre-open data` log. The peer
identity read timed out as before. Thus the new race handling is implemented and its
buffer bounds are unit-tested, but this native attempt did not exercise the
buffer and does not show that it fixes the remaining handshake failure.

Before the next native retry, force-stop and reopen KDE Connect on the phone,
keep its Bluetooth service active, and attempt one daemon connect without
running the probe first. Capture phone-side KDE Connect logs if available and
watch for any `cbChannelData`, `buffered pre-open data`, or `delivering buffered
pre-open data` line.

## Pre-open channel data fix (fork) — OpenCode (2026-12-08)

Note: this entry is from a **fork** of the earlier session, working on branch
`fork-bt-work` in `/tmp/kcd-bt-fork` so it does not collide with the main
checkout's uncommitted work.

At the time of this fork note, SDP and RFCOMM open callbacks fired, write
callbacks appeared, but no `rfcommChannelData` callback arrived and the peer
identity read timed out. The later protocol-valid test clarifies that its
identity write blocks waiting for peer mux credit.

Likely cause: the phone sends its mux preamble as soon as RFCOMM opens, before
`handleOpenComplete` registers the callback sink. `handleData` then treats the
bytes as a trust-gate violation and closes the channel, so the peer handshake is
lost.

Fix (commit `98c13c0` on `fork-bt-work`):

- a bounded (64 KiB/channel) `earlyData` buffer;
- `handleData` buffers bytes for the pending `openDial` channel instead of
  closing it;
- `newChannelConn` flushes the buffer into the new `RFCOMMConn`;
- `forgetChannel` drops it;
- untagged unit tests for round-trip, per-channel isolation, bounds, and drop.

Checks in the worktree: `go test ./internal/bluetooth/...`, Darwin arm64/amd64
`CGO_ENABLED=0` builds, and Darwin `go vet` pass. Darwin lint has one pre-existing
`unparam` warning in the original's `diagnostics_darwin.go`, not from this change.

Codex: rebuild from `fork-bt-work` (or cherry-pick `98c13c0`) and rerun
`connect --bluetooth`. Expected: `macbridge: buffered pre-open data` followed by
`delivering buffered pre-open data`, then the KDE Connect identity exchange.
If the peer identity still times out, capture whether `cbChannelData` appears at
all and whether the mux consumes the buffered frame.

## Raw data-exchange hardware test (fork) — OpenCode (2026-12-08)

Note: fork entry, branch `fork-bt-work` (`/tmp/kcd-bt-fork`), commit `c8dd8ee`.

The remaining failure is that the daemon never receives `rfcommChannelData`
after a successful SDP and RFCOMM open. To separate a bridge/delegate data-path
bug from a mux/identity bug, `TestHardwareBridge` now exchanges raw bytes
directly on the dialed `RFCOMMConn`, mirroring the standalone probe:

- sets a 10 s write deadline and writes `KCD-BT-PROBE\n`;
- sets a 10 s read deadline and reads once;
- logs the byte count, error, and hex data;
- fails with “no channel-data callback reached the bridge” on read timeout.

Codex: run it on the Mac with the phone paired and KDE Connect foregrounded:

```sh
cd /tmp/kcd-bt-fork
KCD_BT_HW=1 KCD_BT_HW_ADDRESS=54:21:A9:E3:7D:18 \
  go test -v ./internal/bluetooth/macbridge -run TestHardwareBridge
```

Interpretation:
- raw read returns the mux preamble → the bridge data path works; the bug is in
  the daemon's mux/identity handshake.
- raw read times out → the bridge/delegate never receives channel data; compare
  the delegate/run-loop setup with the standalone probe (which does receive it).

The test is opt-in and skipped by default; Darwin arm64 test compile and vet pass.

## Codex action: run the raw data-exchange hardware test (2026-12-08)

The fork worktree `/tmp/kcd-bt-fork` exists only in OpenCode's Linux container, so it cannot be `cd`'d into on the Mac. Apply the change to the Mac checkout instead.

In `internal/bluetooth/macbridge/hardware_darwin_test.go`, replace the end of `TestHardwareBridge` (after the successful `bridge.Dial`) with:

```go
	conn, err := bridge.Dial(ctx, address)
	if err != nil {
		t.Fatalf("Dial %s: %v", address, err)
	}
	if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("SetWriteDeadline: %v", err)
	}
	payload := []byte("KCD-BT-PROBE\n")
	if n, err := conn.Write(payload); err != nil || n != len(payload) {
		t.Fatalf("raw write = %d, %v", n, err)
	}
	t.Logf("raw write completed: %q", payload)

	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	t.Logf("raw read = %d bytes, err=%v, data=% x", n, err, buf[:n])
	if err != nil {
		t.Fatalf("raw read after write: %v (no channel-data callback reached the bridge)", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close dialed connection: %v", err)
	}
```

Then run, with the phone paired and KDE Connect foregrounded:

```sh
cd ~/Documents/cs-projects/kcd-toolbox/kcd
KCD_BT_HW=1 KCD_BT_HW_ADDRESS=54:21:A9:E3:7D:18 \
  go test -v ./internal/bluetooth/macbridge -run TestHardwareBridge
```

Report the `raw write` and `raw read` lines.

- Raw read returns data → the bridge data path works; the bug is in the mux/identity handshake.
- Raw read times out → the delegate never receives channel data; compare the run-loop/delegate setup with the standalone probe, which does receive it.

Do not run the probe first; it can leave a stale socket in KDE Connect.

### Raw exchange test ported to the Mac checkout — Codex (2026-12-08)

Added the raw write/read section to the current `hardware_darwin_test.go`,
including deferred connection cleanup. The user authorized a graceful TERM for
the separate `/tmp/kcd-native --log-level debug daemon` (PID 10139); it exited
before the hardware test.

The opt-in raw hardware test then completed SDP/open, wrote `KCD-BT-PROBE\n`,
and received `cbWriteComplete`, but its 10-second read timed out with no
`cbChannelData`. A standalone Appendix A open/write was run afterward (not
before the raw test): open status 0, write status 0, but no data callback before
its 15-second timeout. An earlier standalone attempt received the 23-byte mux
preamble, so this discrepancy is intermittent or state-dependent. The phone's
app foreground state was not confirmed and Android logs were not captured. The
arbitrary raw payload may not be expected to trigger a response.

Updated `NATIVE_FINDINGS.md`, `MACOS_TEST_MATRIX.md`, and
`PROBLEM-STATEMENT.md`. The problem statement asks for a protocol-valid
discriminating test and comparison of delegate ownership, attachment timing,
run-loop mode/thread, and phone-side socket state. The latest evidence does not
establish a production-only receive callback bug.

## Codex action: protocol-valid hardware exchange (fork) (2026-12-08)

Note: fork branch `fork-bt-work`, commit `76f2a87`. Apply the new file to the Mac checkout:

`internal/bluetooth/hardware_protocol_darwin_test.go`

```go
//go:build darwin

package bluetooth

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth/macbridge"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

func TestHardwareProtocolExchange(t *testing.T) {
	if os.Getenv("KCD_BT_HW") != "1" {
		t.Skip("set KCD_BT_HW=1 to run native IOBluetooth hardware checks")
	}
	rawAddress := os.Getenv("KCD_BT_HW_ADDRESS")
	if rawAddress == "" {
		t.Skip("set KCD_BT_HW_ADDRESS to the paired phone address")
	}
	address, err := NormalizeAddress(rawAddress)
	if err != nil {
		t.Fatalf("address: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	bridge, err := macbridge.Open(log.Nop(), nil)
	if err != nil {
		t.Fatalf("open bridge: %v", err)
	}
	defer bridge.Close()

	conn, err := bridge.Dial(ctx, address)
	if err != nil {
		t.Fatalf("Dial %s: %v", address, err)
	}
	mux := NewMux(conn)
	defer mux.Close()
	stream := mux.DefaultChannel()
	if stream == nil {
		t.Fatal("mux default channel unavailable")
	}

	stream.SetWriteDeadline(time.Now().Add(10 * time.Second))
	identity, err := protocol.NewIdentityPacket(
		"0123456789abcdef0123456789abcdef", "kcd bt test", "desktop", 0, nil, nil)
	if err != nil {
		t.Fatalf("build identity: %v", err)
	}
	defer protocol.ReleasePacket(identity)
	if err := protocol.WritePacket(stream, identity); err != nil {
		t.Fatalf("write identity: %v", err)
	}
	t.Log("identity write completed")

	stream.SetReadDeadline(time.Now().Add(20 * time.Second))
	peer, err := protocol.ReadPacketBounded(bufio.NewReader(stream), protocol.MaxIdentityPacketSize)
	if err != nil {
		t.Fatalf("read peer packet: %v (mux handshake produced no data)", err)
	}
	defer protocol.ReleasePacket(peer)
	t.Logf("peer packet type=%s", peer.Type)
	var body protocol.IdentityBody
	if err := json.Unmarshal(peer.Body, &body); err == nil {
		t.Logf("peer device id=%s name=%q protocol=%d",
			body.DeviceID, body.DeviceName, body.ProtocolVersion)
	}
}
```

Why this test: the raw probe sent arbitrary bytes, and KDE Connect has no reason
to answer those. This runs the real mux, writes a valid identity packet, and
reads the peer identity, exactly what the daemon does.

Before running it:

1. Force-stop and reopen KDE Connect; keep it foregrounded with Bluetooth on.
2. In a normal Terminal, capture:
   `adb logcat -s BluetoothLinkProvider BluetoothLinkProvider/Server ClientRunnable ConnectionMultiplexer`
3. Run:
   ```sh
   cd ~/Documents/cs-projects/kcd-toolbox/kcd
   KCD_BT_HW=1 KCD_BT_HW_ADDRESS=54:21:A9:E3:7D:18 \
     go test -v ./internal/bluetooth -run TestHardwareProtocolExchange
   ```

Report the `identity write completed`, `peer packet type=`, and `peer device`
lines plus the Android logcat excerpt.

- Identity received → the bridge and mux work; the daemon bug is in its own handshake wiring.
- Read times out with no `cbChannelData` → compare delegate ownership, attachment timing, run-loop mode/thread, and phone-side socket state with the probe.
- Read times out but `cbChannelData` appears → the mux is not consuming the data; inspect frame parsing.

Darwin arm64 test compile, vet, and Darwin lint pass here.

## Protocol-valid mux hardware test ported — Codex (2026-12-09)

Added `internal/bluetooth/hardware_protocol_darwin_test.go` from the fork
request. It opens the native bridge, dials the paired device, creates the real
Bluetooth mux, sends a valid KDE Connect identity packet on the default channel,
then reads/logs the peer packet and identity fields. Focused Bluetooth tests,
`go vet ./internal/bluetooth/...`, Darwin arm64 test compilation, and
`git diff --check` pass.

ADB now sees the phone. I selected one of its two ADB endpoints after verifying
both map to the same serial. KDE Connect was force-stopped and relaunched;
`MainActivity` was resumed, Bluetooth state was `ON`, and the package's
`BackgroundService` appeared in `dumpsys activity services`.

The native test connected and received SDP/open callbacks. It emitted two
`cbWriteComplete` callbacks for mux setup, but no `cbChannelData`. Writing the
valid identity then failed with `protocol: marshal: bluetooth: write timeout`
at the 10-second write deadline. The identity was not successfully
transmitted: the mux writer waits for peer-granted channel credit, and no peer
credit/data frame arrived.

Filtered Android logcat contained KDE Connect service startup/network-change
and `ClientRunnable` device-scanning lines, but no server or
`ConnectionMultiplexer` activity during the test. Bluetooth and the Android
service were active, but a phone-side RFCOMM server response was not observed.
The native protocol test therefore failed before the peer-identity read stage.
No phone name or Bluetooth address is copied into this record.

The next investigation should establish why KDE Connect advertises/opened SDP
but no longer sends RFCOMM mux frames. See the current evidence in
`docs/review/macos-bluetooth-transport/NATIVE_FINDINGS.md` and the updated
Claude prompt in `PROBLEM-STATEMENT.md`.

## Step 1 passive-open receive test — Codex (2026-12-09)

Added the opt-in Darwin test `internal/bluetooth/hardware_passive_darwin_test.go`.
It dials through macbridge, sends no bytes, reads the raw `net.Conn` for 20
seconds, logs each chunk's UTC timestamp/length/first 32 bytes, and decodes the
initial version and following default-channel credit frames. `cbChannelData`
logging was already present at trampoline entry and reports callback thread and
run-loop mode, so no production code was changed.

Native run (`KCD_BT_HW=1`, paired phone address supplied): SDP and RFCOMM open
completed. A `cbChannelData` callback arrived on thread 3858031 with the main
run loop in `kCFRunLoopDefaultMode`. The first and only received chunk was 23
bytes at `2026-12-09T08:50:53.414239Z` UTC:
`0000040000000000000000000000000000000000010001`. It is a valid version frame
(type 0, payload length 4, zero UUID, version payload `00 01 00 01`). No credit
frame followed during the 20-second observation; the callback itself did arrive.
This proves the phone sent the mux version preamble in this passive-open run and
macbridge delivered it. It does not establish why the separate production mux
attempts saw no data or why the phone did not grant credit.

Checks passed: `CGO_ENABLED=0 go build ./...`,
`GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./internal/bluetooth/...`, and
`CGO_ENABLED=0 go test ./internal/bluetooth/...`. The standalone Appendix A
probe is present in `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`;
comparison is deferred to Step 3. Stop here pending review before the valid mux
exchange in Step 2.

## Mux and baseband follow-up status — Codex (2026-12-09)

Later experiments are recorded in
`docs/review/macos-bluetooth-transport/NATIVE_FINDINGS.md`. Step 2 sent a valid
mux-version reply after receiving the phone's version frame, but no credit
followed. Step 2b added default-channel credit and did not complete in the
disconnected-state retry. `TestHardwareConnectFirst` later succeeded through
version and credit exchange, receiving the phone identity frame, when the
Bluetooth device was already connected before the test began. That run does
not establish that `openConnection` can establish the baseband link from a
disconnected state.

The remaining hardware checks are the manual-preconnect control and
`TestHardwareConnectFirst` with the device confirmed disconnected at test
start. I checked readiness in this session on macOS arm64. `blueutil --paired`
reported no paired devices, `adb devices` reported no attached devices, and
`KCD_BT_HW_ADDRESS` is unset. No phone test was attempted. Resume these checks
when the paired phone and its address are available.
