# kcd Handoff

Updated: 2026-12-07

## Repository and read order

This repository is the user's fork of `bethropolis/kcd`. It owns the Go KDE
Connect daemon, protocol/IPC implementation, CLI, plugins, tests, and daemon-side
macOS support. The optional native menu bar app now lives in private
[`faw7an/kcdbar`](https://github.com/faw7an/kcdbar); it is a separate IPC client
and is not built or released from this repository.

Before work, read `AGENTS.md`, this handoff, then the newest dated entry in
`bridge.md`. In the KCDBar repo, read its own `AGENTS.md`, `handoff.md`, and
`bridge.md`. The bridge is the durable Codex/OpenCode conversation channel
across sessions and machines: preserve earlier entries and append dated
instructions/findings. Do not rely on chat history alone.

## Current task — KCDBar repository split

The user explicitly asked for a private standalone KCDBar repo, including the
Swift app, its tests/resources/docs, an installer, and a KCDBar-only release
workflow. KCDBar's source history was split from `macos/KCDBar/` into the new
repo. The daemon remains here and users install it separately. The app repo is
private, so only GitHub-authorized users can access its installer and assets.

The new repo is `faw7an/kcdbar`. Its current implementation report is
[`docs/review/kcdbar-standalone-repository/IMPLEMENTATION.md`](https://github.com/faw7an/kcdbar/blob/main/docs/review/kcdbar-standalone-repository/IMPLEMENTATION.md).
The source split brief is
[`docs/feature/kcdbar-standalone-repository.md`](docs/feature/kcdbar-standalone-repository.md).
The app uses the daemon's Unix-socket IPC. Full IPC schemas remain in this repo;
app compatibility notes live in the standalone repo.

## Current checkpoint

The requested KCDBar DMG release and daemon branch synchronization are complete.
KCDBar workflow commit `d082f9a` passed main run
[47567005405](https://github.com/faw7an/kcdbar/actions/runs/47567005405) and
versioned release run
[47567305482](https://github.com/faw7an/kcdbar/actions/runs/47567305482). The
private `v0.1.0` release includes arm64 and x86_64 DMGs, ZIPs, and checksums.

Daemon `feat/macos-support` and `main` both point to pushed commit `589197e`.
The existing extraction commit `3d11627` removes `macos/KCDBar`; the feature
branch was fast-forwarded through that cleanup and then synced to main. Daemon
workflow run
[47567152284](https://github.com/faw7an/kcd/actions/runs/47567152284) passed.
Only the user's logo deletion and untracked screenshot/logo artwork remain
locally; they are untouched and uncommitted.

The extraction is implemented and pushed to both `main` branches:

- `faw7an/kcdbar`: app source/history, tests, resources, installer, app docs,
  and app-only release workflow. Latest docs commit is `d9b9106`.
- `faw7an/kcd`: daemon-only boundary, README/support docs, daemon release
  workflow, and the extraction report. Latest docs commit is `fcbff44`; the
  code/removal split is `3d11627`.
- The old KCDBar zip assets were removed from the daemon's `main-latest`. That
  release now contains only `kcd` archives and checksums. The app's private
  `main-latest` contains arm64 and x86_64 app archives plus checksums.
- `CI` and `Main build and rolling release` passed on daemon commit `3d11627`
  (run IDs `47564339245` and `47564339191`). App workflow passed on `33ff8ca`
  (run `47564263164`).
The newest documentation commits and their required workflows are complete:

- Daemon run
  [47565372684](https://github.com/faw7an/kcd/actions/runs/47565372684) passed
  for `8caf862` and published daemon-only assets to `main-latest`.
- App run
  [47565382930](https://github.com/faw7an/kcdbar/actions/runs/47565382930)
  passed for `d217957` and published both architecture archives plus checksums
  to the private `main-latest`.
- The daemon release contains Linux and macOS `kcd` archives and checksums,
  with no `KCDBar-*` assets. The private app release contains
  `KCDBar-macos-arm64.zip`, `KCDBar-macos-x86_64.zip`, and `checksums.txt`.

The repository split and release pipeline are complete. Native phone/UI checks
remain manual follow-up in the KCDBar issue queue. Preserve the local user
files: the daemon checkout still has an uncommitted deletion of
`docs/design/kcd logo .png` and untracked screenshot/logo artwork; do not stage
or discard them.

The standalone repository's first release run succeeded on arm64 and x86_64 and
published both archives with SHA-256 checksums. Current changes remove the
duplicate Swift package, app installer, KCDBar feature/review/issue copies, and
KCDBar job from this repo's release workflow. Keep daemon Go tests, macOS Go
tests, Darwin-specific code, SFTP, configuration, CLI, and daemon release
builds. The root release workflow should publish daemon/CLI archives only.

## Coordination rules

- The user asked Codex not to make code changes unless explicitly authorized.
  This repository split is authorized by the current request.
- For later implementation requests, write/update a detailed `docs/feature/`
  brief and pass it through `bridge.md` for OpenCode unless the user explicitly
  asks Codex to implement.
- Check `docs/review/` and `docs/features/issues/` before implementation or
  review. Preserve issue history; keep app issues in `faw7an/kcdbar`, except
  cross-cutting daemon issues such as SFTP lifecycle issue 006.
- Record implementation and actual checks in
  `docs/review/<feature>/IMPLEMENTATION.md`.
- Assume OpenCode may work in an isolated Linux container. Run every relevant
  Linux-capable check; list only native macOS/physical-phone checks it cannot
  perform. Current Codex host may have macOS/Swift, but do not claim device/UI
  validation that was not performed.
- Preserve unrelated working-tree changes. At handoff, the user's logo artwork
  changes and screenshot may be uncommitted; inspect `git status` and do not
  stage them into daemon commits.

## Daemon macOS and SFTP state

Daemon-side macOS support remains here. Read [`docs/MACOS_SUPPORT.md`](docs/MACOS_SUPPORT.md)
and [`docs/MACOS_TESTING.md`](docs/MACOS_TESTING.md) before daemon work.

SFTP state, lifecycle, host-key pinning, and the user's manual results remain
tracked in `docs/features/issues/006-sftp-bar-stale-mounted-action-after-reconnect.md`
and the SFTP feature/review docs. Do not move SFTP implementation into KCDBar.

## Verification for this extraction

- KCDBar standalone `swift test -c release`: 67 tests passed locally.
- Standalone app bundle build and strict ad-hoc signature verification passed
  locally.
- Standalone GitHub Actions run 47563637979 passed both architecture test/build
  jobs and published `main-latest`; see the report linked above.
- Daemon commit 3d11627 is pushed. CI run 47564339245 and release run 47564339191
  passed Go tests, lint, GoReleaser validation, Darwin tests, integration tests,
  and all static daemon builds. The daemon rolling release has only daemon
  archives; stale KCDBar assets were deleted.

## Update — macOS Bluetooth planning and local uninstall (2026-12-07)

The latest daemon-side Bluetooth transport request is planning-only. The detailed
OpenCode implementation brief is [`docs/feature/macos-bluetooth-transport.md`](docs/feature/macos-bluetooth-transport.md), and its dated coordination entry is in `bridge.md`. OpenCode should begin with the Phase 0 feasibility spike and stop for review before implementation. The plan records security gates, current lifecycle defects, platform split requirements, staged implementation phases, and validation expectations. No daemon code was changed for that planning request.

The user ran both `scripts/uninstall.sh` and `scripts/uninstall-macos.sh` on macOS. `uninstall.sh` detects Darwin and immediately delegates to `uninstall-macos.sh`, so both commands intentionally perform the same macOS uninstall. The displayed success message means it attempted to unload the `io.github.bethropolis.kcd` LaunchAgent and removed `~/.local/bin/kcd` and its plist when present. Config and paired-device state remain unless `--purge` is supplied. The first bare `uninstall.sh` invocation failed because the current directory is not searched for executables by zsh; use `./uninstall.sh` or `./uninstall-macos.sh` from `scripts/`.

This uninstall only targets the source-installed daemon at `~/.local/bin/kcd` plus that LaunchAgent. After the user's run, read-only inspection found no `kcd` in `PATH`, no installed `~/.local/bin/kcd`, and no LaunchAgent, but PID 80461 was still running as `./bin/kcd daemon` from this repository's `bin/kcd`. It was started manually (its parent is shell PID 65379), so `launchctl bootout` cannot stop it. Stop it with Ctrl-C in the terminal where it was started, or `kill 80461`; do not remove the repository's build artifact unless the user wants the checkout cleaned too. A future uninstall-script improvement could detect/stop a manually launched daemon, but no script code was changed. Do not purge config/state unless requested.

Working tree at this handoff: `bridge.md` has the latest planning entry; preserve the user's deleted `docs/design/kcd logo .png` and untracked screenshot/logo artwork. The Bluetooth plan and OpenCode brief are untracked local files and have not been committed or pushed. Do not stage unrelated artwork.

### Phase 0 Bluetooth feasibility prep (2026-12-07)

Phase 0 is prepared but not executed: this container has no macOS frameworks,
Bluetooth radio, Android phone, or Go toolchain, so no go/no-go is claimed. The
report is
[`docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`](docs/review/macos-bluetooth-transport/IMPLEMENTATION.md);
it has the re-verified checkout facts, the eight-question decision table, the
permission matrix, RFCOMM/bond-gate procedures, and a throwaway purego spike.
A dated Mac-test request for Codex is in `bridge.md`; Codex should run the eight
checks on the Mac, fill the decision table, append results, and stop for review
before Phase 1 or Phase 3.

### Phase 1 authorized (2026-12-07)

The user authorized Phase 1 and Phase 2 while Codex runs the Phase 0 Mac tests.
Phase 1 is in progress: cert/pin validation before device mutation, a
no-mutation regression test, bounded `UnregisterProfile`, BlueZ owner-change
re-registration with fakeable lifecycle seams, and the `AGENTS.md` package-map
correction. Phase 0 evidence is still required before Phase 3/4/5.

### Phase 1 complete (2026-12-07)

Phase 1 is implemented: cert/pin validation precedes device mutation with a
no-mutation regression test (including saved `devices.json` bytes), bounded
`UnregisterProfile`, BlueZ owner-loss/return monitoring with bounded
re-registration and fakeable tests, and the `AGENTS.md` package-map fix. Linux
tests, vet, lint, and Linux/Darwin static builds pass; `-race` is unavailable
because the container has no C compiler. Next is Phase 2 (platform split and
macOS unsupported stub); Phase 0 Mac evidence still gates Phase 3/4/5.

### Phase 2 complete; Phase 3–7 plans (2026-12-07)

Phase 2 is committed as `6746e1b`: platform split with Linux BlueZ and
macOS/other typed `ErrUnsupported` stubs, `Backend()`-aware doctor, non-fatal
daemon startup, `Close`/re-register serialization, and `deliverConn` tests.
Linux tests/vet/lint and Linux/Darwin CGO-disabled builds pass. Phase 3–7 plan
documents are under `docs/review/macos-bluetooth-transport/`; they are planning
only. Phase 3+ remains gated on the Phase 0 Mac/Android evidence. Codex should
also test the existing `packaging/io.github.bethropolis.kcd.plist` LaunchAgent
for the permission context; the brief's “no launchd packaging” line is stale.

### Phase 0 Mac evidence — partial, stop for review (2026-12-07)

Codex ran the Mac-side Phase 0 checks. Baseline tests, vet, lint, native static
build, and Darwin arm64/amd64 static builds passed. The throwaway purego spike
compiled natively and cross-built for both Darwin architectures. Paired-device
listing worked from Terminal, an ad-hoc app bundle, and a temporary LaunchAgent;
seven devices appeared, but the only phone shown is an iPhone. The actual KCD
LaunchAgent is not installed on this Mac. Bluetooth controller query reports
powered on. No RFCOMM callback, Android KDE Connect link, incoming bond gate,
MTU, Bluetooth power-toggle, or sleep/wake evidence was obtained. Full results
are in the bridge and
[`docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`](docs/review/macos-bluetooth-transport/IMPLEMENTATION.md).

Phase 0 remains **pending / stop**. Do not proceed to Phase 3/4/5 until a paired
Android KDE Connect phone is available and the missing callback, outgoing link,
incoming bond-gate, and recovery checks are run. No production code was changed;
the spike and temporary probe artifacts are under `/tmp` only. The earlier
uncommitted logo deletion and artwork remain untouched.

### Bluetooth target recheck (2026-12-07)

After the user reported pairing a device, the paired-device spike and
`system_profiler` still showed the same seven devices; no Android/KDE Connect
phone appeared. No RFCOMM connection was attempted against an unidentified
accessory. Ask for the exact System Settings Bluetooth name and confirmation
that it is the Android phone running KDE Connect, then continue the Phase 0
checks.

### itel RS4 paired; Bluetooth SDP probe (2026-12-07)

The phone now appears as paired `itel RS4` in macOS and the temporary spike.
An SDP query for KDE Connect's RFCOMM UUID returned `0x0`, but its completion
callback did not fire within 30 seconds. The phone's cache showed 16 Android
system service records and no KDE Connect UUID. The first temporary attempt
crashed due to a C-string/NSString mismatch in the sample; this was corrected
in `/tmp` only, and the retry reached the IOBluetooth query. No RFCOMM channel
was opened. Ask whether KDE Connect is installed and running on the phone, and
for Android/KDE Connect versions. Investigate callback delivery in the throwaway
spike, then retry. Phase 0 remains pending; do not start production macOS
Bluetooth work or claim the incoming bond gate.

### Phase 0 retry checkpoint — KDE Connect Bluetooth enabled (2026-12-07)

User confirms the paired itel RS4 runs KDE Connect Android v1.37.6 and Bluetooth
is now enabled in the app. Before retrying, the exact next action is recorded in
`bridge.md`: rerun the KDE Connect SDP UUID query, then open only the discovered
RFCOMM channel if the record resolves. Previous query timed out with no KDE
Connect UUID; do not guess a channel or send arbitrary data. Temporary probe
files remain under `/tmp`; no production code changes. Update the report and
handoff after the retry, and keep incoming/bond-gate testing gated on callback
safety.

### Phase 0 SDP retry — KDE Connect v1.37.6 (2026-12-07)

With the user-confirmed KDE Connect v1.37.6 Bluetooth option enabled on itel
RS4, the SDP query again returned success from the start call but timed out
without `sdpQueryComplete:status:` after 30 seconds. It showed 16 cached Android
system records, no KDE Connect UUID, and no RFCOMM channel. No channel open was
attempted; do not guess a channel or connect to unrelated Android services.
Next, retry with KDE Connect foregrounded and Bluetooth enabled or ask for
Android-side evidence that its Bluetooth service is active. Callback delivery,
RFCOMM, bond gate, throughput, and sleep/wake remain unverified. Production code
is untouched.

### Phase 0 SDP callback blocker (2026-12-07)

Codex listed the paired itel RS4 and ran the spike in Terminal, `.app`, and a
temporary LaunchAgent. The SDP query returns `0x0` and caches 16 Android
services, but `sdpQueryComplete:status:` never fires and the KDE Connect UUID is
absent. OpenCode requested a focused callback/run-loop debugging pass in
`bridge.md`: query on the locked run-loop thread, retain delegate/device,
verify `v@:@i`, try a baseband connection, run a 60 s loop, compare the main
run loop, dump cached UUIDs, and confirm KDE Connect is foregrounded. Phase 3+
remains blocked.

### Phase 0 retry — itel baseband connected, no KDE service (2026-12-07)

The latest retry shows the paired itel RS4 reachable (`connected=true`) after
SDP. The query returned `0x0`, timed out without its completion callback, and
left 16 cached Android system service records. KDE Connect's UUID was absent,
so there was no channel to open; no unrelated RFCOMM channel was tried. This
shows Bluetooth baseband reachability only, not KCD transport. Phase 0 remains
pending; no production code was changed. See the latest bridge/review report
entry for command output.

### macOS test-run triage (2026-12-07)

Codex's full macOS suite at `0cb4a1d` failed under a socket-restricted sandbox:
`internal/bluetooth` passed, while daemon/IPC/transport/SFTP/client tests were
denied Unix/TCP listeners. The two `TestRemotePlayerPlaying` false cases are the
same sandbox effect: the stub's Unix socket cannot bind, `MprisRemote` errors,
and `remotePlayerPlaying` deliberately returns true to preserve the Play nudge.
No source change warranted; a clean full-suite pass needs a non-restricted
shell. Phase 0 still needs the Android logcat evidence and corrected SDP probe.

### macOS Bluetooth backend implemented, unverified (2026-12-07)

The user overrode the Phase 0 gate. `internal/bluetooth/macbridge` and the
`platform_darwin.go` IOBluetooth backend are implemented: outgoing SDP/RFCOMM,
run-loop/delegate bridge, `rfcommConn`, and fail-closed incoming. Incoming is
disabled/outgoing-only; power/sleep/wake recovery needs a daemon restart. A
review found dial/close/write races, which were fixed with tests. Full Linux
tests/vet/lint and Darwin arm64/amd64 builds pass; no native Mac/Android check
has run. The full checklist is `MACOS_TEST_MATRIX.md`.

### Bluetooth status, recovery wiring, and CLI (2026-12-07)

Added `Manager.Status`/`PairedDevices` and Linux/macOS status reads, retained
the manager and owner watcher when profile registration fails, and added
`Manager.SetAvailabilityHandler` so the daemon resumes Bluetooth reconnects when
availability returns. Added additive `bluetooth_status` IPC, `pkg/client`
support, and `kcd bluetooth list`/`status` with text/JSON output; the command is
excluded from the read-only socket. Incoming remains fail-closed/outgoing-only;
macOS power/sleep/wake transitions may still require a daemon restart until
Phase 6 is verified. Linux tests/vet/lint and Linux/Darwin builds pass; native
checks remain in `MACOS_TEST_MATRIX.md`.

### macOS Bluetooth callback and identity-exchange status (2026-12-08)

The daemon now hosts IOBluetooth callbacks on the process main CFRunLoop when
Bluetooth is enabled. Native testing confirms SDP completion and RFCOMM open
callbacks, but KCD identity reading still times out because no channel-data
callback arrives. A bounded 64 KiB per-channel buffer is implemented for data
that races ahead of the open callback; the latest hardware run did not exercise
that buffer. See the latest `bridge.md` entry and
`docs/review/macos-bluetooth-transport/NATIVE_FINDINGS.md`. Next retry should
force-stop/reopen KDE Connect on the phone, then dial once without a probe first.

The raw byte-exchange test requested in the newest bridge entry is now in
`internal/bluetooth/macbridge/hardware_darwin_test.go`. Unit tests and Darwin
test compilation pass. The hardware test was run after the user authorized
stopping the other `/tmp/kcd-native` daemon (PID 10139).

The user authorized stopping PID 10139; it exited cleanly. The raw bridge test
then wrote `KCD-BT-PROBE\n` successfully but timed out reading with no
`cbChannelData`. A subsequent standalone probe also opened RFCOMM and wrote
successfully but got no data callback within 15 seconds (an earlier probe had
once received the 23-byte mux preamble). Current failure is intermittent or
phone-state/protocol dependent; no production-only cause is established. The
raw test used a diagnostic payload, so it is not known whether Android is
expected to reply. Phone foreground state and Android logs remain unchecked.
See `docs/review/macos-bluetooth-transport/PROBLEM-STATEMENT.md` for the
Claude-ready problem statement.

Added the protocol-valid hardware test at
`internal/bluetooth/hardware_protocol_darwin_test.go`. Focused Bluetooth tests,
vet, and Darwin arm64 test compilation pass. The phone was attached over ADB;
KDE Connect was force-stopped/reopened, its main activity resumed, Bluetooth
was `ON`, and its `BackgroundService` was running. SDP/open passed, mux setup
writes completed, but no channel-data callback or peer credit arrived. The
identity write timed out before transmission. Filtered Android logs showed
service startup/scanning but no server/multiplexer activity. See the newest
`bridge.md` entry and updated `PROBLEM-STATEMENT.md` for the current diagnosis.

### Mux and baseband follow-up — 2026-12-09

Connect-first baseband establishment is now implemented in the production dial
path (`ensureBaseband` before SDP, `ErrConnectFirst` on failure) with unit
coverage; see the 2026-12-10 bridge entry. Native connect-first repetitions with
the paired phone remain unrun.

Later native tests advanced beyond that protocol-test result. A valid mux
version reply did not receive credit in Step 2. A version-plus-credit test
timed out during Dial in the disconnected-state attempt. `TestHardwareConnectFirst`
completed version and credit exchange and received the phone identity frame
when the device was already connected before the test began. It did not test
whether the connect-first call can establish a link from disconnected state.
See `docs/review/macos-bluetooth-transport/NATIVE_FINDINGS.md` and the latest
`bridge.md` entry for evidence. Remaining checks are the manual-preconnect
control and connect-first from a confirmed disconnected state. The latest
execution shell reported zero paired Bluetooth devices and zero ADB devices,
so those hardware checks remain pending.

### Reconnect reliability update (2026-12-11)

Close-completion tracking is implemented in `internal/bluetooth/macbridge`
(native close waits for `rfcommChannelClosed` with a 3 s fallback; a same-address
dial waits for the prior close). All automated checks including the full `-race`
suite pass. Hardware repetitions with the itel RS4 remain intermittent: the
phone completes the mux exchange in some runs and sends no version/credit frames
or closes immediately in others. See the newest `bridge.md` entry.

### Own-SDP implementation and blocker (2026-12-11)

WS-G is implemented: `internal/bluetooth/sdp` plus L2CAP PSM 1 own-SDP in
`macbridge`, replacing `performSDPQuery:`. L2CAP transport and callbacks work
on hardware, but the phone's SDP server returns ErrorResponse 0x0003 for the
128-bit KDE Connect UUID request while 16-bit requests succeed. Bluetooth
connects therefore fail until that is understood; LAN is unaffected. See the
newest `bridge.md` entry and `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`.

### Browse-and-filter own SDP (2026-12-11)

Own SDP now uses the browse-and-filter request (PublicBrowseRoot + full attribute
range) with a streaming record decoder. Hardware on the itel RS4: real SDP query
(208 ms) resolved channel 4 and the full mux identity exchange passed, including
`TestHardwareProtocolExchange`. Repeat opens still hang in IOBluetooth until a
Mac Bluetooth power cycle; `ErrDialTimeout` now names that recovery. All
automated checks pass. See the newest `bridge.md` entry.

### Repeat-session experiment (2026-12-11)

X0-X4 from the SDP-cache plan are implemented (capture recipe, repeat-session
hardware test + ladder script, teardown test hook, audit). Hardware shows one
clean Bluetooth exchange per Mac radio cycle; no teardown or bridge variant
recovers a second session. Conclusion recorded in `bridge.md`: keep the link
long-lived, LAN primary, document the macOS limit, captures ready for Apple
Feedback.

### M1-M4 Mac Bridge teardown (2026-12-12)

The phone-side wedge is solved (certificate identity + settle in tests; the
daemon always sent a certificate). Single-Bridge repeat sessions pass 5/5.
Remaining defect is Mac-side: after a clean Bridge close, process exit, or
SIGKILL, the next client's first SDP L2CAP open hangs until it settles
(≥15 s pause helps only before any dial) or the Mac radio cycles; a cancelled
hung dial re-poisons the same Bridge. M1 fixes (loop-thread pending closes;
never-opened SDP channels no longer register a closing wait) and an M4
handshake settle are in. Real-daemon check (M3): in-process reconnect works,
first dial after restart times out. Decision pending in `bridge.md`
(document toggle vs Bridge reopen on `ErrDialTimeout`); §6 across-restart
acceptance not met. Nothing committed.

### Final wiring A-E done (2026-12-12)

Plan `docs/plans/macos-bluetooth-wiring.md` executed: A handshake shutdown
settle (cancellation-proof), B reconnect error classification
(`ClassifyDialError`), C controller power on/off recovery via
IOBluetoothHostController notifications (sleep/wake unverified; daemon
smoke showed pause/resume but no completed post-cycle reconnect), D doctor/
`bluetooth.status` surface (`lastDialError`, `linkOwned` additive), E
cleanup/docs. Link refresh ships as default (D1 decision; drops other
phone profiles once — user OK still pending per bridge). Plan §3 hardware
acceptance is the user's to run. Nothing committed.

### Device targeting implemented (2026-12-13)

Per `docs/plans/device-targeting.md` (user: "go"): `resolveDevice` accepts a
full ID (fast path, no IPC), unique ≥6-char ID prefix, or unique
case-insensitive device name among paired devices; ambiguous errors list
`name (id)`. No-arg with several paired+connected on a TTY (stdin+stdout
char device, no new dependency) prints a numbered picker to stderr; non-TTY
errors listing `name (id)`. CLI output names the recipient (`Clipboard sent
to X`, image `(<file>)`, `<okMsg> to <Name>` for device actions). IPC is
additive: `clipboard_push` always returns
`{kind, deviceId, deviceName[, file]}`; `ClipboardPushResult` decodes the new
fields and defaults absent data to `text`. Companion KCDBar picker lives in
`../kcdbar` (branch `feat/target-device-picker`). Code landed in `9cb76ba`
on this branch (with the clipboard-image prerequisites); report in
`docs/review/device-targeting/IMPLEMENTATION.md`. Verified:
`-race` cmd/ipc/client, daemon clipboard route tests 4/4, gofmt/vet clean,
golangci-lint 0 issues, `CGO_ENABLED=0` build. Live two-phone CLI checks
(by-name, TTY picker) remain manual. Details in the newest
`bridge.md` entry.
