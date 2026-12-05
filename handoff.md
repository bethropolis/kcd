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

Incoming pairing-request notifications are implemented in source at
[`docs/review/kcdbar-pairing-request-notifications/IMPLEMENTATION.md`](docs/review/kcdbar-pairing-request-notifications/IMPLEMENTATION.md):

- Only connected `PAIR_REQUESTED_BY_PEER` devices notify. Outgoing, paired,
  offline, rejected, and expired requests do not.
- One stable notification per device with the real name and exact verification
  code, native Accept/Deny, and a default tap that opens the existing panel.
- Actions reuse `PairingController.accept/refuse`; the store changes only after
  IPC success. The current code and pending state are checked first, stale
  actions are discarded, and the busy guard prevents duplicate requests.
- Reconcile-on-state-commit removes cards on accept/reject/timeout/disconnect/
  removal and updates a changed code without stacking duplicates.
- Cold-start actions wait briefly for the initial snapshot instead of treating
  an empty store as stale.

The latest SFTP clarification is also implemented: reconnect never initiates a
mount, disconnect stops the native WebDAV/SSH session before releasing the
kernel entry, and `MountedPath` no longer adopts or reports a native kernel
mount without a live session. Issue 006 remains open for native verification of
no-auto-remount and truthful Mount/Unmount labels. Issue 007's state-commit
callback and presentation precedence also remain open for the Mac icon retest.

Issue 008's notification X flicker is code-fixed: the X keeps its frame and
only dims while dismissing, the in-flight mark stays until the authoritative
list removal, and an open reply composer is no longer collapsed during the
dismiss. `KCDNotificationDismissalState` has KCDKit tests; native visual
verification remains.

Issue 010 (KCDBar shows offline while the phone can ring the Mac) was traced at
runtime to two duplicate manual daemons: one owned phone TCP/UDP traffic, the
other the IPC socket KCDBar read. Codex cleaned this to one daemon and rebuilt
from current source; the watch snapshot/subscription race fix also landed.
Native reconnect verification remains.

Issue 012 (visible panel scrollbar) had an AppKit configurator added, but the
user reports the scrollbar still appears when content overflows. Treat the
attempt as unresolved; identify the actual visible scroller and why the
configurator did not suppress it.

Issue 011 (native notification source icon) remains unresolved. The in-panel
card shows the source image, but the user reports the desktop popup remains
blank/generic. Attachment diagnostics and validation exist; inspect the actual
delivered attachment and popup surface. macOS may own the leading app identity
icon, but determine what native attachment surface is supported and do not
claim the issue fixed while the user's popup remains without source identity.

Issue 009's authentic icon follow-up is code-fixed at the update path: the
daemon remembers the last validated icon per `deviceID|notificationID` and
reuses it when Android omits the payload/hash; KCDBar preserves icon fields on
same-ID updates. Sanitized diagnostics and tests were added. The panel card now
shows the source image; the native banner was extended to attach the validated
cached image after a bounded wait for the icon follow-up (the leading macOS app
icon itself cannot be overridden). Snapchat/macOS verification remains; if the
monogram/popup still lacks the image, collect the evidence listed in the
issue/review (Android version, per-app image permission, daemon/KCDBar debug
logs).

Repository bug hunt implemented and recorded at
[`docs/review/kcd-repository-bughunt/IMPLEMENTATION.md`](docs/review/kcd-repository-bughunt/IMPLEMENTATION.md)
and
[`docs/features/issues/013-repository-bughunt-confirmed-findings.md`](docs/features/issues/013-repository-bughunt-confirmed-findings.md).
Confirmed Linux-capable findings are fixed with tests; native Apple Silicon
ABI, NetFS/name resolution, and live KCDBar 011/012 visuals remain for Mac
verification.

Current task: fix the blank native notification application icon using
[`docs/feature/kcdbar-native-notification-app-icon.md`](docs/feature/kcdbar-native-notification-app-icon.md).
Source inspection confirms remote notifications use
`UNUserNotificationCenter`, not a custom popup. The source `Info.plist` has no
app icon key and `Resources` has no visible app icon asset; verify the built and
installed bundle/process before concluding this is the cause. Distinguish the
system-owned KCDBar app identity from the remote source image attachment. Do not
invent an icon asset. Scrollbar issue 012 remains open and is out of scope for
this task.

Prior KCDBar UI task: implement the focused brief
[`docs/feature/kcdbar-scrollbar-and-native-notification-icons.md`](docs/feature/kcdbar-scrollbar-and-native-notification-icons.md),
which reopens issue 012 (scrollbar still visible) and resumes issue 011 (native
popup still lacks source icon). Inspect both existing implementations before
editing. Preserve the widget layout and all unrelated UI. The scrollbar must
remain fully hidden while scrolling remains functional. The native popup must
use the authentic source image on the surface macOS supports; distinguish this
from macOS's app-owned leading identity icon and document any verified OS
boundary rather than counting a generic icon as success.

All KCDBar/Swift work still needs a macOS build and native checks; media
003/004/005, notifications, and the SFTP checklist remain pending there.

## Queued feature

None. Finish the native retest lists before starting unrelated work.

## Read first

1. [`AGENTS.md`](AGENTS.md) for repository invariants and the OpenCode workflow.
2. This handoff for current task and repository state.
3. [`bridge.md`](bridge.md) for latest user-to-OpenCode conversation updates.
4. [`docs/feature/kcdbar-notification-center-redesign.md`](docs/feature/kcdbar-notification-center-redesign.md),
   [`docs/feature/kcdbar-pairing-request-notifications.md`](docs/feature/kcdbar-pairing-request-notifications.md),
   and their implementation records.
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
3. Reconnect without mounting; expect **Mount** and no volume in Finder/
   `kcd sftp status`. Then mount explicitly; expect success against the saved
   host-key pin.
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
- On a later reconnect attempt, the user observed an automatic remount while
  the action said Mount. Automatic remount is not desired: reconnect must leave
  files unmounted until an explicit Mount action. The label must reflect the
  verified live mount state; check Finder and `kcd sftp status`.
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

`feat/macos-support` includes `34d8538` (SFTP reconnect/action and menu-bar
icon investigation) after `7234d20` (SFTP lifecycle, media, notifications). The
pairing-request notification implementation, the no-auto-remount SFTP fix, and
their documentation are in the working tree for review and are not yet
committed. Check `git status` and recent commits before editing; preserve any
new user changes. Do not assume a clean tree or reset it.

## Completion and review

Implement only the scoped feature. Run every available Linux/Darwin cross-check
and report actual results; do not claim native Mac/device checks that did not
run. Keep issue reports under `docs/features/issues/` as an audit trail, updating
them with resolutions and actual check results. Stop for user review; do not
push or merge unless separately asked.

## Native notification app identity icon (issue 011)

The blank leading icon in the native popup is the KCDBar application identity
slot, and the bundle has no icon: `Resources/` holds only `Info.plist` with no
`CFBundleIconFile`/`CFBundleIconName`, `build-app.sh` copies no resources, the
built `dist/KCDBar.app` has no `Contents/Resources`, and no image asset exists in
the tree or git history. The remote image remains attachment-only.

Blocked on approved artwork. Proposed fix: add a project-owned `1024×1024`
master as `macos/KCDBar/Resources/AppIcon.icns`, copy it into
`Contents/Resources/` from `build-app.sh`, set `CFBundleIconFile=AppIcon`, and
re-sign. Do not fabricate or scrape a logo.

A sanitized launch log now reports the running bundle path/identifier and icon
metadata. Report:
`docs/review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md`.
Issue 011 stays open for native verification.
