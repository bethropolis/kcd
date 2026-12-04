# KCD Handoff

Updated: 2026-12-05

## Latest conversation bridge

Read [`bridge.md`](bridge.md) for the user's latest instructions before taking
action. The user has explicitly directed Codex to make no code changes unless
they ask for implementation. New implementation requests should be written as
feature briefs for OpenCode, with relevant conversation notes added to
`bridge.md`.

## Test environment

Coding and automated checks run in a Linux isolated container. Codex should run
all relevant tests and checks that can execute successfully there, including
platform-independent suites, and use Darwin cross-builds where available. Do
not skip runnable tests because native Mac verification remains. The user will
perform only checks that genuinely require macOS frameworks/UI/permissions or a
physical phone; list those separately with exact setup and expected results.
Never report native macOS verification Codex did not perform.

## Active feature

The KCDBar notification-center redesign is implemented at
[`docs/review/kcdbar-notification-center-redesign/IMPLEMENTATION.md`](docs/review/kcdbar-notification-center-redesign/IMPLEMENTATION.md).
It adds bounded icon follow-ups, authentic/fallback app icons, the three-part
card, Reply/actions/overflow, and dismiss feedback. Native Mac/phone checks
remain.

Media regressions 004 (horizontal switching) and 005 (paused session) are code
resolved with tests but remain open pending the user's Mac retest. Issue 003's
seek-timeline fix also still needs native visual verification.

SFTP issue 006 (stale Unmount after reconnect) is code resolved: KCDBar clears
the device's SFTP state on `device.disconnected`, and the next snapshot is the
authority. Issues 001/002 remain fixed. All native NetFS/phone checks are listed
in `bridge.md` and `docs/MACOS_TESTING.md`.

## Queued feature

None. Do not start unrelated work until the KCDBar/SFTP native retest lists have
been completed or explicitly deferred.

## Read first

1. [`AGENTS.md`](AGENTS.md) for repository invariants and the OpenCode workflow.
2. This handoff for current task and repository state.
3. [`bridge.md`](bridge.md) for latest user-to-OpenCode conversation updates.
4. [`docs/feature/kcdbar-notification-center-redesign.md`](docs/feature/kcdbar-notification-center-redesign.md)
   and the notification implementation record for scope/behavior/checks.
5. The media implementation record and the SFTP records for remaining manual
   Mac/phone verification.
6. KCDBar sources under `macos/KCDBar/Sources/`, and SFTP sources under
   `internal/plugins/sftp/` if reviewing the preceding change.

If instructions disagree with implementation details, inspect the code and
preserve the invariants in `AGENTS.md`. Update this handoff when the active
feature changes; do not keep stale task-specific instructions here.

## SFTP state at handoff

- `backend = "auto"` selects native WebDAV over NetFS on macOS and SSHFS on
  Linux. Explicit SSHFS remains available on macOS.
- Read-only mounting and browsing succeeded with an iTel RS4. macOS writes are
  opt-in pending real-device verification; Linux retains its writable default.
- Native mounts own an in-memory SSH/SFTP session, loopback HTTP/WebDAV server,
  listener, and random WebDAV credentials. These cannot resume after daemon
  restart. Startup cleanup now releases kcd-owned stale mounts, reports released
  versus still-present mounts, and `MountedPath` no longer reports a native
  kernel entry without a live session.
- SSH host keys are pinned per paired device in
  `$XDG_STATE_HOME/kcd/sftp_host_keys.json`. Later mounts and reconnects reject a
  different key; an explicit unpair resets the pin. Missing, corrupt, or
  unwritable state fails closed.
- Package tests cover pin lifecycle, cleanup scoping/idempotency, renamed-mount
  cleanup, and the pairing gate. Review issues 001 and 002 are fixed. Disconnect/
  unpair cleanup, restart recovery, large transfers, and writable operations
  still need manual device verification. See `docs/MACOS_TESTING.md` and the full
  checklist in the implementation record.

## Pending native verification

These need macOS, NetFS, and a paired phone; none ran in the Linux container.
No extra macOS permission is expected for SFTP. For writes, set
`[sftp] read_only = false`.

1. Mount read-only, browse directories, and read a large file; expect a
   `/Volumes/<name>-kcd-<16hex>.localhost` mount.
2. Disconnect the phone while mounted; expect the mount and WebDAV/SSH
   resources to be released.
3. Reconnect and mount again; expect success against the saved host-key pin.
4. Change the phone's SFTP host key and mount; expect rejection with both
   fingerprints while the original pin survives. Restoring the key must work.
5. Restart the daemon with a mount active; expect startup cleanup to report
   released versus still-present mounts and no false "live" mount. Reconnect,
   request fresh credentials, and mount again.
6. Unpair and pair again; expect the next mount to enroll the then-current key.
7. With writes enabled, create/overwrite/delete from Finder and interrupt an
   upload; expect success and preservation of the original file.

## Pending KCDBar verification

These need macOS/SwiftUI/AppKit and one or more paired phones; no Swift
toolchain exists in the Linux container. Notification permission is needed for
native banners; media and volume checks need a phone with a controllable player.

1. One, two, and three active players: page with horizontal scroll/swipe/drag,
   always-visible arrows, and Shift+vertical scroll; confirm the `1 / N` badge,
   one page per gesture, plain-vertical volume, and transport/seek routing to
   the selected device only.
2. Mixed playing, paused, empty, and disconnected sessions: confirm paused cards
   stay visible and fallback after disconnect. Seek forward/backward and confirm
   no pre-seek flicker; seek from the phone and confirm it is reflected.
3. Notifications with/without reply support, actions, sending, success, failure,
   keyboard submit, cancellation, and native Notification Center reply.
4. Volume up/down/0/100/rapid scroll/unsupported volume/device change/dismissal.
5. Reduce Motion/Transparency, VoiceOver, and confirm untouched panel areas.

Full setup and expected results are in the KCDBar implementation record.

## Working tree and branch

`feat/macos-support` includes commit `b69ae80` with the native media and SFTP
work. The KCDBar feature implementation, the preceding SFTP lifecycle work, and
the two SFTP review fixes are currently uncommitted in the working tree. Check
`git status` and recent commits before editing; preserve any new user changes.
Do not assume a clean tree or reset it.

## Completion and review

Implement only the scoped feature. Run every available Linux/Darwin cross-check
and report actual results; do not claim native Mac/device checks that did not
run. Keep issue reports under `docs/features/issues/` as an audit trail, updating
them with resolutions and actual check results. Stop for user review; do not
push or merge unless separately asked.
