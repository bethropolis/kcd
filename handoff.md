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

The latest user retest (issue 006 and new issue 007) is implemented and awaiting
native verification:

- Issue 006: the disconnect path no longer waits for SFTP `umount`. The plugin
  evicts credentials, starts one coalesced background release, and returns so
  `device.disconnected` is published immediately. `sftp_unmount` has a bounded
  IPC reply (15 s), KCDBar commands have client timeouts, and snapshots omit
  `sftp` for disconnected devices. The bar should show **Mount** after a drop,
  and a stale **Unmount** click must return with an error instead of freezing.
- Issue 007: `DeviceStore` now notifies the menu-bar/panel on every state
  commit, replacing the one-shot Observation refresh. Presentation prefers a
  connected paired device over a pending pair request, so reconnect requests do
  not leave the discovery glyph stuck.
- Regression tests cover shared-release timeout/wait, credential eviction,
  snapshot omission, presentation precedence, and the state callback.
- Both issues remain open until the user's Mac/phone retest.

The KCDBar notification-center redesign (icons, card hierarchy, Reply/actions,
in-flight dismiss) and media 003/004/005 fixes also still await native checks.
Records live under [`docs/review/`](docs/review/) and
[`docs/features/issues/`](docs/features/issues/). Issues 001/002 remain fixed.

## Queued feature

Incoming pairing-request notifications are queued after the current KCDBar
SFTP reconnect/action and connection-icon issues are retested and recorded.
The brief is
[`docs/feature/kcdbar-pairing-request-notifications.md`](docs/feature/kcdbar-pairing-request-notifications.md).
It specifies native Accept/Deny actions using the existing pairing controller,
the actual verification key, stale-request protection, and preservation of the
in-panel controls. The user has authorized planning and handoff, not source-code
implementation by Codex.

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

### Latest user results for SFTP issue 006

- Mount and Finder reads passed.
- Manual unmount/remount twice passed.
- Daemon restart cleanup and Mount state passed.
- Disconnect/reconnect failed on the tested build: stale Unmount remained;
  clicking it froze the bar until relaunch. Root cause and code changes are
  recorded in issue 006 (disconnect cleanup blocked the event; the IPC reply
  could wait forever).
- Two-device test is blocked because only an Unmount action was available;
  retry after the rebuild.
- The menu-bar discovery icon did not visibly update after connection; tracked
  separately in issue 007, with a state-commit callback and presentation
  precedence fix.

On the rebuilt app and daemon, retest disconnect -> **Mount**, reconnect without
mounting -> **Mount**, fresh mount -> **Unmount**, and a stale Unmount click
returning promptly without freezing. Items 4, 6, and 7 above remain pending, as
does two-device isolation.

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
