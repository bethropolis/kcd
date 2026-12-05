# macOS Testing Log

## Baseline

Environment: macOS arm64, Go 1.26.11. The repository pins Go 1.26.10; the
available 1.26.11 toolchain is patch-compatible. Tests have not yet been run
against a KDE Connect phone.

- `gofmt -l .`: no files reported.
- `CGO_ENABLED=0 go test -p 1 ./...`: failed on existing Darwin assumptions.
  - CLI IPC tests and `internal/ipc` watch tests create socket paths under
    macOS's long `/var/folders/...` temporary directory; `listen`/`dial`
    returns `invalid argument`, or the socket never appears.
  - `TestReconnectFollowsSightedAddress` cannot bind `127.0.0.2` on this host.
  - `TestBindTCPListenerExplicitFails` assumes a second bind to the selected
    port must fail; the macOS result did not meet that assumption.
  - `TestAdvertiseOnlyJSONReportsBothTransitions` timed out waiting for
    `broadcast_start`.
- After the Darwin fixes:
  - `gofmt -l .`: no files reported.
  - `CGO_ENABLED=0 go test -p 1 ./...`: passed on macOS arm64.
  - `CGO_ENABLED=0 go test -tags integration -p 1 -count=1 ./internal/integration/...`: passed on macOS arm64.
  - `CGO_ENABLED=0 go vet ./...`: passed on macOS arm64 and cross-targeted Linux amd64.
  - `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./...`: passed.
  - `GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/kcd`: passed.
  - `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./cmd/kcd`: passed.
  - `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/kcd`: passed; `file` reports a statically linked ELF executable.
  - Installer shell syntax, plist lint, `git diff --check`: passed.
  - `golangci-lint run` (2.15.0): passed.
  - `goreleaser check` (2.20.3): passed.
  - `nix flake check` was not run. Homebrew has no Nix formula; the documented macOS setup is a multi-user installation requiring administrator authentication.

The macOS host reports `osascript`, `pbcopy`, `pbpaste`, `afplay`, and `pmset`
at their expected system paths. AppleScript argument passing with a leading
hyphen, quotes, and emoji was checked without displaying a notification; volume
and mute queries returned values on this Mac.

The native SFTP implementation uses the Go SSH/SFTP client, a loopback WebDAV
server, and macOS NetFS mounting; it has no macFUSE/SSHFS dependency. A
read-only mount and browse succeeded with an iTel RS4 at
`/Volumes/itel-rs4-kcd-f2ec3cda2043d0af.localhost`. Disconnect/unpair cleanup
and daemon-restart cleanup are now implemented and covered by package tests;
live device verification of those paths, 100 MB and 3 GB transfers, and write
operations is still pending. SFTP package tests cover streaming reads,
directory metadata, staging, successful create/overwrite, and preservation of
an original file when an upload fails. Writes default to disabled until broader
device testing is complete.

The SFTP backend setting now defaults to `auto` (native on macOS, SSHFS on
Linux); selecting `sshfs` on macOS remains available. `kcd doctor` no longer
requires SSHFS for the default macOS backend. The latest daemon restart detached
the mounted volume; an attempt to request fresh credentials from the phone
timed out, so the mount was not restored in this session.

## Native SFTP lifecycle and host-key pinning

The implementation now persists one SSH host-key pin per paired device in
`$XDG_STATE_HOME/kcd/sftp_host_keys.json` (versioned, mode 0600, atomic
temp-file/rename with directory fsync). The first key is enrolled only for a
paired device whose SFTP credentials arrived from that device; later mounts and
reconnects reject a different key with a clear error and never replace the saved
pin. Missing, corrupt or unwritable pin state fails the handshake closed.
Explicit unpair removes the pin; ordinary disconnects and failed mounts do not.
A phone reinstall/key rotation therefore requires an explicit unpair and pair
again.

Native mounts are not adopted after a daemon restart because the SSH session,
loopback WebDAV server and random mount credentials are process-local.
`MountedPath` reports an empty path for a kernel entry without a live session.
Startup cleanup releases only kcd-owned
`/Volumes/<name>-kcd-<16hex>.localhost` WebDAV mounts, tries normal then forced
unmount, re-checks the kernel table, and logs released versus still-mounted
mounts. Disconnect and unpair release the mount and close the WebDAV server,
listener and SSH session; a stale mount at the same name is released before a
fresh NetFS mount.

Automated package tests cover pin enrollment, matching reconnect, mismatch
rejection, corrupt/missing/unwritable state, explicit reset, cleanup scoping and
idempotency, normal/forced unmount reporting, and the pairing gate. These are
unit tests, not live Mac/phone checks. No extra macOS permission is expected
for SFTP. Writable checks require `[sftp] read_only = false`. The following
remain to be verified on a paired phone:

1. Mount read-only, browse directories, and read small and large files.
2. Disconnect while mounted. Confirm the volume and resources are released,
   status reports not mounted, and KCDBar changes from **Unmount** to **Mount**.
3. Reconnect without mounting; the bar must still show **Mount**, and no volume
   or mount may reappear in Finder/`kcd sftp status` by itself. This is the
   user's no-auto-remount requirement. Click Mount and confirm fresh credentials
   are requested, the volume appears, and the bar changes to **Unmount** only
   after the mount succeeds. If a stale **Unmount** is shown, clicking it must
   return promptly with a clear message and must not freeze the panel.
   Disconnect cleanup now runs off the disconnect event path and releases the
   native session before the kernel mount; confirm it on the real app. See
   [issue 006](features/issues/006-sftp-bar-stale-mounted-action-after-reconnect.md).
4. Manually unmount and remount twice; confirm the volume disappears/reappears
   and action state follows each completed operation.
5. Attempt a mount while the phone/SFTP server is unavailable. Confirm a clear
   error, no false **Unmount** state, and no leaked mount; restore connectivity
   and retry.
6. Reconnect/remount with the same host key. Then use a spare/test phone or
   controlled test server with a changed key; confirm rejection and preservation
   of the original pin. Restore the original key and confirm it works.
7. Restart kcd with a mount active; confirm stale-mount cleanup, then reconnect
   and mount with fresh credentials.
8. Unpair/re-pair to exercise the documented pin reset.
9. With two paired phones, confirm each row's mount action is independent.
10. Enable writable mode explicitly, create/overwrite/rename/delete a test
    file, and interrupt an upload; confirm an existing destination remains
    intact. Record results before any default change.

The MPRIS plugin now exposes a running Music.app as a local player alongside
any D-Bus players. Its state and actions use JavaScript for Automation, and
player discovery uses `pgrep` so it does not launch Music. Fake-runner tests
cover state parsing, action routing, and call pause/resume; this Mac's Music
Apple Events path has not been exercised, so the Automation permission prompt
and actual phone control remain to be checked.

An earlier mouse and keyboard implementation mapped input to the optional
`cliclick` tool. `CGO_ENABLED=0 go test -p 1 ./internal/plugins/mousepad ./internal/config`,
`go vet` for those packages, and `golangci-lint run` pass. Static builds pass for
macOS arm64/amd64 and Linux amd64. Homebrew `cliclick` 5.1 was installed, and
its `-m test` mode accepted the mapped commands without performing input. Live
pointer/keyboard input is not verified because Accessibility permission is not
enabled. The backend does not currently support middle-click or scrolling.

The earlier Presenter implementation used Finder desktop bounds from
`osascript` and sent absolute positions to `cliclick`. The bounds query on this Mac returned `0, 0, 3390,
1080`; `system_profiler` reports a Retina built-in display plus an external
display. Finder bounds are passed through without a Retina multiplier, and the
fake-runner tests cover parsing, negative display origins, cursor arguments,
clamping, malformed input, and update coalescing. Real cursor movement was not
performed, so coordinate alignment across Retina and multiple displays remains
unverified. `CGO_ENABLED=0 go test -p 1 -count=1 ./...`, `go vet ./...`,
`golangci-lint run`, and static Darwin arm64/amd64 plus Linux amd64 builds
passed after this change. The integration suite was attempted separately but
could not complete: a running kcd daemon already owns port 1716, and pairing
tests failed with `device not found`. The active daemon was left running.

The active implementation uses native Core Graphics events through a CGO-free Go
binding and does not require an external pointer utility. Darwin arm64 and amd64,
plus Linux amd64, builds compile. The user confirmed pointer movement, clicks,
and Presenter movement. Scroll, keyboard input, drag, and Retina/multi-display
alignment still need live checks. The previous working `cliclick` implementation
is preserved in commit `9bb953d` as a rollback checkpoint.

The macOS LockDevice path uses `pmset displaysleepnow`. It was not run during
implementation because it sleeps the active display. Verify it manually with
the immediate-password-after-sleep setting enabled; unlock and state reporting
remain unsupported. The Android app does not send LockDevice requests; use a
paired desktop peer that supports the plugin to exercise the local Mac path.

## Native SFTP backend selection

On 2026-12-04, `[sftp] backend = "auto"` was added and verified to resolve to
native WebDAV on Darwin and SSHFS on Linux. Explicit `native` is rejected on
non-Darwin systems; explicit `sshfs` remains available on macOS. The example
and golden configs include the additive key. `CGO_ENABLED=0 go test -p 1
./...`, `go vet ./...` for Linux amd64 and Darwin amd64/arm64, and static builds
for all three targets passed. The Linux binary reports statically linked;
`bash -n scripts/install-macos.sh` and `git diff --check` passed. Nix is not
installed in this environment, so `nix flake check` was not run; `flake.nix`
vendorHash was recalculated from `go mod vendor` using NAR serialization.

## Device verification

Pending: pairing, reconnect, ping, file sharing, clipboard, notifications,
volume changes, battery exchange, and ring with a KDE Connect phone on macOS.

## KCDBar media, notifications, and volume UI

The media card pages across eligible connected players, with hover arrows plus
horizontal gesture navigation. The media-only watch hydrates each device's
media from its initial snapshot. Notification cards support inline reply with
sending/sent/failed state and retained drafts. Volume feedback uses the original
horizontal lines beside artwork; the floating pill was rolled back at the user's
request. KCDKit tests cover media eligibility, two-device snapshot hydration,
pending-seek reconciliation, reply-state transitions, timestamp parsing, and
snapshot/event behavior; the daemon has a paused-update metadata regression
test. Verify on macOS:

- one/two/three players, always-visible arrows, horizontal paging, Shift+vertical
  paging, plain vertical volume, per-device transport/seek routing, and
  disconnect fallback;
- pausing a controllable session keeps the card and metadata visible even when
  the phone omits `playbackStatus`; Play resumes it. Closing/resetting,
  disconnecting, or unpairing removes it;
- forward/backward seeks move the bar timeline without flickering back to the
  pre-seek position; a phone-originated seek also updates the selected player
  without changing another device;
- notifications with and without reply support, actions, failure retention,
  keyboard send, cancellation, and native Notification Center reply (requires
  notification permission);
- volume up/down, 0/100, horizontal line indicator, rapid scrolling, unsupported
  volume, device switching, and auto-dismissal;
- Reduce Motion/Transparency and the untouched panel areas.

See `docs/review/kcdbar-premium-media-notifications-volume/IMPLEMENTATION.md`
for exact setup and expected results.

## Follow-up implementation verification

The MPRIS remote-state deduplicator now publishes position-only updates when a
phone reports a seek that exceeds normal playback extrapolation drift. This
allows the KCDBar timeline to redraw after seeking without streaming every
ordinary position sample. `CGO_ENABLED=0 go test -p 1 ./...`, Linux amd64 and
Darwin amd64/arm64 `go vet ./...`, and static builds for Linux amd64 and Darwin
amd64/arm64 passed after the change. `git diff --check` passed.
`golangci-lint run` passed with no issues, and
`CGO_ENABLED=0 go test -tags integration -p 1 -count=1 ./internal/integration/...`
passed after stopping the foreground daemon that owns the protocol port. The
KCDBar Swift package tests passed (20 tests); the app and daemon were rebuilt
and relaunched afterward. A fake-backend regression test now covers Music.app
being started after connection: the call event refreshes native player discovery
before deciding which players to pause. Linux behavior remains on the existing
D-Bus/player watcher path.

The SFTP read-only default is platform-specific: macOS defaults to read-only
until writes pass phone testing, while Linux keeps its previous writable
default. Config golden snapshots are split by target OS. The platform-default
table test, full Darwin test suite, Linux/Darwin vet, and static builds passed;
the Linux test binary itself was not run because the local Docker/OrbStack
daemon is unavailable.

At this verification, the daemon reports three connected but unpaired desktop
or phone peers; the previously paired iTel RS4 is offline. The mounted volume
was detached by the prior daemon restart, and a fresh SFTP credential request
timed out. Writable mount behavior, Music.app Automation, and phone-level seek
refresh therefore remain unverified on a live paired device. The SFTP lifecycle
and host-key pinning work above is covered by package tests; live macOS/phone
verification of disconnect cleanup, restart recovery, key rotation, large
transfers, and writes is still pending.

## KCDBar notification center redesign

The notification card now uses real app icons when the daemon has a bounded icon
cache entry, a monogram/system fallback otherwise, a de-duplicated
sender/title/body hierarchy, More/Less for long messages, up to two inline source
actions plus an overflow menu, and an in-flight dismiss state. The daemon
publishes an additive `iconPath`/`iconUpdate` follow-up event so the first card
is not delayed by icon transfer; native Notification Center delivery ignores the
icon-only follow-up.

Pending on macOS with real phone notifications (notification permission
required):

1. Receive notifications from several apps with icon payloads; confirm the icon
   matches the source. Test no-icon/unknown-app fallback, cached re-posts, and a
   changed payload hash refreshing the icon.
2. Test sender/title/body variants, long/multiline text, More/Less, and compact
   truncation.
3. Test reply-capable and non-reply notifications: focus, Return/Escape, empty
   and duplicate prevention, sending, IPC success, failure with retained draft.
4. Test source actions including “Mark as read”; confirm exact action strings
   reach the phone and no read state is invented.
5. Dismiss and remote cancellation; confirm the progress/final states and no
   duplicate native banner or sound from an icon update.
6. Reduce Motion/Transparency, VoiceOver, keyboard order, and unchanged
   non-notification panel areas.

See `docs/review/kcdbar-notification-center-redesign/IMPLEMENTATION.md`.

## KCDBar connection icon (issue 007)

On the rebuilt app, start with the phone disconnected/offline and confirm the
menu-bar glyph, then connect the paired phone. The icon must change to the
connected phone presentation (and battery text when enabled) without opening the
panel first. Disconnect and reconnect again; repeat with a pending incoming or
outgoing pair request present to confirm it no longer masks a connected paired
device. Pair-wise status and the in-panel request controls must both remain
accurate. See
[issue 007](features/issues/007-kcdbar-connection-icon-stays-in-discovery-state.md).

## KCDBar incoming pairing request notifications

Use the rebuilt app, notification permission, and a phone that is not yet paired.

1. Send an incoming pairing request. Confirm one notification titled **Pairing
   request** shows the device name and the phone's verification code exactly,
   with **Accept** and **Deny** actions.
2. Compare the code with the phone and choose Accept from Notification Center.
   Confirm real pairing and that the notification disappears.
3. Send another request and choose Deny. Confirm the phone remains unpaired and
   no success is shown.
4. Tap the notification body. Confirm KCDBar opens the existing in-panel pairing
   controls with the same code.
5. Accept/deny/let a request expire or replace its code, then tap the old
   notification. Confirm the old action cannot accept/reject a newer request.
6. Send requests from two devices. Confirm separate notifications with the
   correct per-device name, code, and actions.
7. Deny notification permission and confirm in-panel pairing still works with no
   repeated permission prompt.
8. Confirm the connected/discovery menu-bar icon updates after pairing and that
   unrelated panel areas are unchanged.

See `docs/review/kcdbar-pairing-request-notifications/IMPLEMENTATION.md`.

### Notification dismiss-button retest (issue 008)

Click a card's X repeatedly: the control must not flicker, change into a
spinner, or reappear before the card exits. The card should dim smoothly once
and leave after the cancellation/removal result; a failed dismiss must leave it
visible and usable with feedback. Recheck hover, keyboard access, VoiceOver, and
the other notification actions. See
[issue 008](features/issues/008-kcdbar-notification-dismiss-button-flickers.md).

## KCDBar authentic notification icons (issue 009)

With the installed app and a paired Android phone:

1. Receive a Snapchat notification that carries an icon. Confirm the actual
   Snapchat icon appears, not the **S** monogram.
2. Let Snapchat update the same notification. Confirm the icon remains, and a
   changed payload/hash refreshes it.
3. Test a notification with no usable icon; confirm the monogram/system fallback
   without any invented logo.
4. Repeat with another icon-capable app; confirm cached reuse on re-posts and no
   duplicate native banner or card age/order reset.
5. If the icon is still missing, capture the Android KDE Connect version,
   Snapchat's per-app image permission, sanitized daemon debug lines
   (`has_payload_hash`, `payload_size`, fetch error), and the KCDBar icon
   path/decode log. Never include message text.

See `docs/review/kcdbar-authentic-notification-icons/IMPLEMENTATION.md` and
[issue 009](features/issues/009-kcdbar-app-notification-icon-falls-back-to-monogram.md).

## KCDBar stale connected state (issue 010)

Start KCDBar while the paired phone is connecting, and repeat with a phone
disconnect/reconnect while KCDBar's watch reconnects. The menu-bar icon and the
panel must both show connected without restarting KCDBar. Ring the Mac from the
phone as an independent proof of the daemon connection, then compare with
`kcd devices`. Confirm notification banners are not duplicated by watch replay.
See [issue 010](features/issues/010-kcdbar-connected-state-stale-watch-race.md).

## Native banner source image (issue 011)

Rebuild KCDBar and capture:

```bash
log stream --level debug --predicate 'process == "KCDBar" AND eventMessage CONTAINS "native notification attachment"'
```

Trigger a notification whose card shows the source icon. Confirm:

1. `native notification attachment created` appears;
2. `delivered native notification attachments 1` appears;
3. the expanded Notification Center entry shows the source image;
4. the transient banner shows the image where macOS supports attachments;
5. the leading app icon remains KCDBar's icon — macOS owns it and it cannot be
   replaced per notification.

If creation fails, report the logged reason. If delivery reports one attachment
but neither banner nor expanded entry shows it, record that as the macOS
presentation limitation. Do not replace KCDBar's global app icon or fabricate a
source logo. See
[issue 011](features/issues/011-kcdbar-native-banner-source-icon-not-visible.md).

## KCDBar hidden panel scrollbar (issue 012)

With short content and with enough notifications to overflow:

1. Confirm no vertical or horizontal scrollbar/indicator is visible.
2. Scroll through the whole panel with mouse wheel and trackpad; content must
   move normally and the indicator must not flash into view.
3. Test with macOS System Settings → Appearance → “Show scroll bars” set to
   both **Automatically** and **Always**.
4. Confirm media paging, buttons, and VoiceOver scrolling still work and no
   unrelated layout changed.

See [issue 012](features/issues/012-kcdbar-scrollbar-visible-on-overflow.md).

## Repository bug hunt native checks (issue 013)

1. Apple Silicon: use the Mac input path to scroll in multiple steps and type
   non-Latin/Unicode text. Confirm no crash, correct direction/step scaling, and
   correct characters. These exercise the non-variadic scroll binding and the
   `CGEventKeyboardSetUnicodeString` pointer/count ABI.
2. macOS SFTP: mount a peer that exposes only `/`, verify name resolution for
   the `*.localhost` WebDAV URL, and confirm read-only remote writes remain
   rejected.
3. Validate the watch restart behavior: restart the daemon while a watcher is
   connected; confirm a gap/resync and then live events rather than a silent
   stream.
4. Confirm SwiftUI has no state-update warnings while scrolling the panel and
   that media collapse tracking still works.
5. Recheck issues 011/012 notification-image and scrollbar behavior on the
   current build.

See `docs/review/kcd-repository-bughunt/IMPLEMENTATION.md`.

## KCDBar notification app-identity icon (issue 011)

The leading icon in a native notification is the posting app identity, resolved
from the KCDBar bundle; the phone image can only be an attachment. The source
bundle currently has no icon asset, so the slot is expected to be blank.

After an approved icon is added, rebuild and install, then:

1. Launch KCDBar and read the startup log:

   ```bash
   log stream --level debug --predicate 'process == "KCDBar" AND eventMessage CONTAINS "bundle identity"'
   ```

   Confirm `path` is the installed bundle you are testing, `id` is
   `io.github.bethropolis.kcd.KCDBar`, and `iconFile`/`iconResource` are not
   `nil`.
2. Inspect the installed bundle:

   ```bash
   plutil -p ~/Applications/KCDBar.app/Contents/Info.plist
   ls -l ~/Applications/KCDBar.app/Contents/Resources
   codesign --verify --deep --strict ~/Applications/KCDBar.app
   ```

3. Confirm Finder and the Dock show the same KCDBar icon.
4. Trigger a WhatsApp Business and a Snapchat notification. The native popup's
   leading square must show KCDBar's icon, not a blank placeholder and not the
   remote app logo.
5. Expand Notification Center and confirm the source-image attachment is
   visible there or in the banner where macOS supports it. Compare with the
   in-panel card; the card logo is not proof of the native identity icon.
6. Repeat with a notification whose source image is missing/unusable and
   confirm the logged fallback and no blank attachment tile.

See
[`docs/review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md`](review/kcdbar-native-notification-app-icon/IMPLEMENTATION.md).
