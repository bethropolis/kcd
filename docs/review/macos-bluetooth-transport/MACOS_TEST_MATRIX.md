# macOS Bluetooth transport — native test matrix

Status: **partially executed**. Only rows with dated native evidence are marked
below; all remaining rows retain their individual `NOT RUN` state. Cross-builds
and unit tests do not count as hardware evidence.

Date created: 2026-12-07
Owner: user (native Mac + Android phone); OpenCode records results
Feature brief: [`docs/feature/macos-bluetooth-transport.md`](../../feature/macos-bluetooth-transport.md)
Phase 7 plan: [`PHASE7-INTEGRATION-PLAN.md`](PHASE7-INTEGRATION-PLAN.md)
Baseline report: [`IMPLEMENTATION.md`](IMPLEMENTATION.md)

This matrix is the acceptance checklist for the macOS IOBluetooth backend. It
covers Phase 0 questions #1–#8 plus the product checks that the daemon needs
before any page may call macOS Bluetooth "verified".

Current-build expectation, so the rows below are read correctly: the backend is
**outgoing-only**. `IncomingSupportVerified = false`, `Register` publishes no SDP
service, and `EnableIncoming` returns `ErrIncomingUnverified`. Controller power,
sleep/wake, and live-link loss recovery are **not armed**: `WatchPower` returns a
typed error and `WatchOwner` emits one measured initial state plus run-loop loss.
A restart is expected to be required for those transitions until Phase 6 is
verified. Do not read "recovered" into a row unless the log shows it.

## Minimum acceptance run (do these first)

This is the shortest native run that can separate "the transport opens a link"
from "the product works". Do them in order, capture the listed evidence for
each, and stop at the first hard failure instead of continuing on a broken
build. Redact addresses and device names before committing anything.

1. Record the environment. Run `sw_vers`, `system_profiler SPHardwareDataType
   SPBluetoothDataType`, `git rev-parse HEAD`, `go version`, and `file bin/kcd`.
   Capture: a filled section 1 table and the `file` line showing a static
   binary.
2. Start `kcd daemon` from the launch context chosen in Phase 0 #3 with
   `[bluetooth] enabled = true`. Capture: TCC prompt text, allow/deny, and the
   first 40 daemon log lines naming `IOBluetooth`.
3. Run `kcd doctor`. Capture: full output; note whether `Bluetooth
   (IOBluetooth)` is disabled, optional/unsupported, permission-denied,
   controller-off, or a real failure. A green check alone is not evidence of
   RFCOMM.
4. Run `kcd devices`. Capture: output with no MAC addresses and no OS-only
   devices.
5. Run `kcd connect --bluetooth <redacted-address>` against the OS-bonded,
   KCD-unpaired phone. Capture: command output, `transport=bluetooth`, device
   ID returned, and the daemon handshake log.
6. Run `kcd pair --bluetooth <redacted-address>` if step 5 reports needs-pair.
   Capture: phone verification-key screenshot and the matching `kcd devices`
   state.
7. Run `kcd watch` and send a ping from the phone, then a phone notification.
   Capture: ping arrival, notification event, and phone screenshot.
8. While that session is live, turn Bluetooth off in Control Center. Capture:
   link-close log lines, `kcd doctor`, LAN ping still working, and **restart
   required: yes/no/unknown**.
9. Turn Bluetooth back on. Capture: registration/redial log lines or the
   absence of them, and whether a daemon restart was needed.
10. Run `pmset sleepnow` with the session active, then wake. Capture: `pmset`
    timestamps, `log stream` around sleep/wake, session state after wake, and
    restart requirement.
11. Move the phone out of range, then back. Capture: link-drop time, reconnect
    time, and whether the return was sighting-driven or needed a restart.
12. Restart the daemon with Bluetooth on and the phone in range. Capture:
    registration count, one startup dial, and no duplicate session.
13. Prove incoming is still off: from the phone or a second Mac, browse SDP for
    `185f3df4-3268-4e3f-9fca-d4d5059915bd` and try to connect to the published
    service. Capture: absent service / refused connection and the daemon log;
    record `outgoing-only confirmed`.
14. Leave it idle and connected for 10 minutes. Capture: Activity Monitor CPU,
    thread count, and absence of periodic Bluetooth log lines.
15. Archive raw logs outside the repository, then fill in the result block in
    section 18 with redacted evidence and no claimed passes.

## Do not mark a pass from

None of the following is evidence for any row in this matrix:

- A Linux test or a GNU/Linux BlueZ run.
- A `GOOS=darwin` cross-build, `go vet`, or `golangci-lint` pass.
- `system_profiler`, a paired-device listing, or the phone appearing in System
  Settings → Bluetooth.
- A green `kcd doctor` check, `Probe` returning nil, or the controller power
  query reporting on.
- An earlier run on another build, another launch context, or another phone.
- A simulator, API documentation, or an Objective-C selector resolving at load
  time.
- A retry that only passed after silently clearing state or resetting TCC.

Each row needs its own dated evidence from the build under test, in the launch
context being claimed.

## 0. Rules for running it

- Run on a **real Mac with a real Android phone**. Simulators, cross-builds,
  `system_profiler`, and a paired-device listing are not substitutes for RFCOMM
  or permission evidence.
- Use a build from the commit under test. Record `git rev-parse HEAD`, the
  daemon binary path, and how it was built.
- Record the exact launch context for every permission result: Terminal, the
  installed LaunchAgent, or a minimal `.app`. A result from one context does
  not transfer to another.
- Do not lower security settings, disable SIP, reset the whole TCC database,
  or run the daemon as root to make a row pass. If a row cannot pass safely,
  mark it `BLOCKED` and record why.
- Redact Bluetooth addresses, serial numbers, phone numbers, and personal
  device names from anything committed. Keep raw logs outside the repository.
- A failure is evidence. Do not retry silently until it passes; record the
  failed attempt, then the retry as a separate row.
- Stop and report if a row could corrupt state (for example a rejected
  certificate changing `devices.json`). Do not work around it by deleting state.

## 1. Environment to capture once

```sh
sw_vers
system_profiler SPHardwareDataType SPBluetoothDataType
xcode-select -p
go version
golangci-lint version
git rev-parse HEAD
```

Record:

| Item | Value |
|---|---|
| macOS product version / build | |
| Mac model / chip | |
| Go toolchain | |
| golangci-lint version | |
| kcd commit | |
| Daemon binary path and build command | |
| Phone model | |
| Android version | |
| KDE Connect app version | |
| Phone paired in System Settings → Bluetooth? | |
| KDE Connect Bluetooth toggle state | |
| Config: `[bluetooth] enabled`, `adapter`, `prefer` | |

## 2. Prerequisites and baseline

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| ENV-1 | `kcd doctor` runs on the Mac | Completes without a panic; prints all checks | Full output | PASS (completed; other checks failed under socket restrictions) |
| ENV-2 | `CGO_ENABLED=0 go test ./...` on the Mac | Passes, or only documented native-only failures | Command + tail of output | FAIL in this sandbox (Unix/TCP sockets denied) |
| ENV-3 | `go vet ./...`, `golangci-lint run` | Pass | Command + summary | PASS (vet clean; lint 0 issues, cache-write warnings) |
| ENV-4 | `CGO_ENABLED=0 go build ./...` and Darwin arm64/amd64 builds | Pass | Command + exit status | PASS |
| ENV-5 | `file bin/kcd` | Statically linked executable | `file` output | NOT RUN |
| ENV-6 | `[bluetooth] enabled = false` daemon start | LAN starts; Bluetooth is not probed or loaded | Daemon log | NOT RUN |

## 3. Phase 0 #1 — purego delegate callbacks on a run-loop thread

Use the throwaway spike from
[`IMPLEMENTATION.md` Appendix A](IMPLEMENTATION.md#appendix-a--throwaway-spike-source)
or the production bridge once it exists. Keep it outside the repository.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-1a | Create an Objective-C delegate class and register RFCOMM/SDP methods | Class registers; no type-encoding error | Native bridge test logged all six encodings, including `v@:@^vi` for write completion | PASS (2026-12-08) |
| P0-1b | Run callbacks on one locked OS thread with a `CFRunLoop` | Callback fires on that thread; no crash | Native bridge test: SDP/open callbacks share thread 3454513 and report `main_run_loop=true` | PASS (2026-12-08) |
| P0-1c | Trigger `rfcommChannelOpenComplete:status:` | Callback fires exactly once per open | Hardware bridge test and daemon dial each logged one successful open callback | PASS (2026-12-08) |
| P0-1d | Trigger `rfcommChannelData:data:length:` | Callback receives bytes without a Go pointer/GC crash | Passive-open and version-only tests each received the phone's valid 23-byte mux version frame; `cbChannelData` logged on the main run loop | PASS (data callback) (2026-12-09) |
| P0-1e | Close while a callback is pending | No callback after release; clean shutdown | Shutdown log, no crash | NOT RUN |
| P0-1f | Repeat the callback run at least 20 times | Stable; no flaky crash | Run count + failures | NOT RUN |

If P0-1 fails, stop: do not continue to outgoing/incoming. Record the exact
selector, type encoding, and error.

## 4. Phase 0 #2 — paired-device listing

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-2a | List paired devices through IOBluetooth | Names and addresses match System Settings → Bluetooth | Native bridge enumerated paired devices; System Settings comparison not captured | PARTIAL (2026-12-08) |
| P0-2b | Include a disconnected but still-paired phone | Phone appears with `paired=true` | Output row | NOT RUN |
| P0-2c | Compare address formats | macOS form is normalized for kcd; no duplicate/malformed address | Before/after normalization | NOT RUN |
| P0-2d | Remove the OS bond, then list again | Phone disappears or reports `paired=false` | Before/after output | NOT RUN |

## 5. Phase 0 #3 — permission and launch context

This is the product-critical row set. Run the same probe, then re-run with the
real daemon binary. The existing LaunchAgent is the standalone-daemon context;
do not add a second plist.

### 5.1 Terminal

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-3T-a | Start `kcd daemon` from Terminal with `[bluetooth] enabled = true` | Either a Bluetooth prompt appears or the transport is clearly reported unavailable | Prompt text, allow/deny, daemon log | NOT RUN |
| P0-3T-b | Allow the prompt, then run `kcd doctor` | Doctor names `Bluetooth (IOBluetooth)` and does not report BlueZ | Full doctor output | NOT RUN |
| P0-3T-c | Deny/revoke Bluetooth in System Settings → Privacy & Security → Bluetooth, restart the daemon | Clear denial in the daemon log/doctor; LAN still works | Before/after output | NOT RUN |
| P0-3T-d | Re-grant, restart the daemon | Transport becomes usable without a misleading "unsupported" | Before/after output | NOT RUN |
| P0-3T-e | Quit and relaunch from Terminal | Grant survives a normal relaunch | Output after relaunch | NOT RUN |
| P0-3T-f | Rebuild the binary or reinstall with `scripts/install-macos.sh`, then relaunch | Record whether the grant survives the new binary identity | TCC/log output before/after | NOT RUN |

### 5.2 Installed LaunchAgent (existing path)

Path: `~/Library/LaunchAgents/io.github.bethropolis.kcd.plist`
Label: `io.github.bethropolis.kcd`
Installer: `scripts/install-macos.sh`
Logs: `~/Library/Logs/kcd/daemon.log`, `~/Library/Logs/kcd/error.log`

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-3L-a | Install/load the LaunchAgent and confirm it is running | `launchctl print` shows the job; daemon socket responds | `launchctl print gui/$UID/io.github.bethropolis.kcd` | NOT RUN |
| P0-3L-b | Enable Bluetooth in config, restart the agent, watch startup | Either permission is obtained or a clear denial/unsupported state is logged; no crash loop | `launchctl print` state, logs | NOT RUN |
| P0-3L-c | Check whether Bluetooth access is attributed to the agent or to launchd | Record the TCC decision; do not infer from Terminal | System Settings list + log stream | NOT RUN |
| P0-3L-d | Leave it running for 10 minutes after a denial | `KeepAlive` does not produce a restart loop; LAN works | `launchctl print`, log tail | NOT RUN |
| P0-3L-e | Toggle Bluetooth off/on while the agent runs | Transport recovers or reports the state; no daemon restart needed | Logs + `kcd doctor` | NOT RUN |

Capturing the decision:

```sh
log stream --level debug --predicate 'subsystem == "com.apple.Bluetooth" OR process == "kcd"'
```

Do not run a global `tccutil reset`. If a reset is required for the probe
bundle, reset only that bundle ID.

### 5.3 Minimal `.app` bundle (only if launchd is denied)

No app bundle ships today. Build a throwaway bundle outside the repository to
answer whether one is required.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-3A-a | Bundle the daemon binary in `Contents/MacOS` with `Info.plist` containing `NSBluetoothAlwaysUsageDescription` (and `NSBluetoothPeripheralUsageDescription` where applicable) | Bundle launches; record bundle ID and signing identity | `Info.plist`, `codesign -dv` | NOT RUN |
| P0-3A-b | Launch with `open -n`, observe the prompt | Prompt names the bundle; allow/deny recorded | Screenshot/log | NOT RUN |
| P0-3A-c | Start the daemon (or a child of the bundle) from the bundle | Record whether the grant applies to the daemon process or only the launcher | TCC log + doctor | NOT RUN |
| P0-3A-d | Rebuild/ad-hoc sign and relaunch | Record whether the grant is invalidated | Before/after TCC log | NOT RUN |
| P0-3A-e | If a sandbox is proposed | Record `com.apple.security.device.bluetooth`; the daemon is not sandboxed today | Entitlements output | NOT RUN |

Decision to record after 5.1–5.3:

- supported launch context(s):
- can a bare LaunchAgent hold the grant? yes / no / unknown
- is an app bundle required? yes / no / unknown
- required `Info.plist` strings and signing identity:
- does rebuild/ad-hoc signing invalidate the grant? yes / no / unknown

## 6. Phase 0 #4 and outgoing RFCOMM

Prerequisite: the phone is OS-bonded, KDE Connect is installed and running,
its Bluetooth toggle is on, and the KDE Connect service UUID is visible to SDP.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-4a | SDP query for KDE Connect UUID `185f3df4-3268-4e3f-9fca-d4d5059915bd` | Completion callback fires; service record and RFCOMM channel ID found | Standalone probe and daemon callback returned status 0; channel 4 | PASS (2026-12-08) |
| P0-4b | Query the byte-reversed UUID `bd159905-d5d4-ca9f-3f4e-6832f43d5f18` if the standard one is absent | Record whether Android advertises only the reversed form | Standard UUID was present; reversed UUID follow-up not needed | N/A (2026-12-08) |
| P0-4c | Open `openRFCOMMChannelAsync:withChannelID:delegate:` | Open callback reports success; channel stays open | Native bridge opened successfully on 2026-12-08; later 2b/repeat attempts completed SDP but timed out before `cbOpenComplete` (see P0-4k) | PASS historically; intermittent open hang observed (2026-12-09) |
| P0-4d | Exchange mux data with the phone's KDE Connect service | Valid mux exchange proceeds without timeout | In TestHardwareConnectFirst, valid phone version arrived; after our version and 4096-credit writes, phone sent a type-4 identity frame (2456-byte payload) and a type-3 credit frame (4096). This was raw RFCOMM frame decoding, not the real Mux/daemon handshake | PARTIAL (valid raw mux exchange; real Mux identity parsing remains unverified) (2026-12-09) |
| P0-4e | `kcd connect --bluetooth <address>` | Handshake completes; device ID returned; `transport=bluetooth` | Native protocol test opened SDP/RFCOMM, but identity write timed out waiting for peer mux credit; no peer data/device ID | FAIL (2026-12-09) |
| P0-4f | Ping/notification flow after connect | Ping arrives on the phone and a phone notification reaches the Mac | Phone screenshot + `kcd watch` output | NOT RUN |
| P0-4g | `kcd pair --bluetooth <address>` on an OS-bonded but KCD-unpaired phone | Pair request reaches the phone; verification key matches; state becomes Paired | Phone UI + `kcd devices` | NOT RUN |
| P0-4h | Present a wrong certificate for a paired device | Handshake fails; name/`LastSeen`/pin/`devices.json` unchanged | Before/after `devices.json`, daemon log | NOT RUN |
| P0-4i | Unbond the phone in System Settings, then `kcd connect --bluetooth` | Clear OS-bond error; no crash; no fabricated session | Command output | NOT RUN |
| P0-4j | Re-bond and retry | Connect succeeds again without daemon restart | Command output | NOT RUN |
| P0-4k | Repeat RFCOMM open while recording baseband state, close callback, and `isConnected` | Open callback follows SDP; clean close callback arrives before bridge shutdown; connection state is logged immediately before/after dial | Earlier attempts 13:01–13:10Z and fresh-service experiments are detailed in `NATIVE_FINDINGS.md`. Timed series used a clean pass at 16:41:40.962Z, then retries at +60 s, +2 min, and +5 min from test start. All failed, with exact start-vs-completion offset documented. Protocol-first after restart at 16:48:15.963Z passed and reported peer identity fields. Deliberate abort and immediate retry both timed out during Dial before fault injection. At 18:24Z and 18:30Z later baseline attempts also timed out during Dial. ADB disappeared before the recovery-trigger checks, and the 18:24Z failure had no Bluetooth capture. Full per-attempt table and capture paths are in `NATIVE_FINDINGS.md` | H-conn baseband setup PASS once from disconnected; no timed recovery; protocol-first after restart PASS; H-wedge unverified; phone radio/Wi-Fi/foreground triggers BLOCKED by unavailable ADB (2026-12-09) |

## 7. Phase 0 #5 — incoming callback

Only run if the backend registers an incoming listener.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-5a | Phone initiates a connection to the published service | Callback fires and exposes the remote device | Callback log with address | NOT RUN |
| P0-5b | Record callback order relative to identity bytes | Address/bond check is available before any identity read | Ordered log with byte counters | NOT RUN |
| P0-5c | 20 phone-initiated connections | Each either completes or fails cleanly; no leaked callback | Run log | NOT RUN |

If the backend has no incoming listener, record `N/A — outgoing only` and
ensure the docs do not claim incoming support.

## 8. Phase 0 #6 — incoming OS-bond gate (hard gate)

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-6a | OS-bonded, KCD-paired phone connects inbound | Accepted; certificate pin verified; plugin traffic works | Logs + `kcd devices` | NOT RUN |
| P0-6b | OS-bonded, KCD-unpaired phone connects inbound | Only pairing traffic; no plugin traffic before pairing | Packet log | NOT RUN |
| P0-6c | Unbonded Android device connects to the same service | Dropped **before** any identity byte reaches Go; no registry change | Callback order + log | NOT RUN |
| P0-6d | Paired phone whose OS bond was removed connects inbound | Rejected before identity; no state change | Log + `devices.json` diff | NOT RUN |
| P0-6e | Simultaneous inbound and outbound opens to the same phone | One session, no duplicate link or double delivery | Link log | NOT RUN |

If P0-6c or P0-6d cannot be proven, the macOS transport must ship outgoing-only.
Record that decision and update the support docs before closing the phase.

## 9. Phase 0 #7 — MTU and throughput

Repeat each transfer three times and record the median. Do not infer MTU from
the specification.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-7a | Write 1 byte, 128 bytes, 990 bytes, 4096 bytes | Full length accepted, or partial-write behavior documented and handled | Reported lengths per size | NOT RUN |
| P0-7b | Write a 1 MiB payload | Completes without truncation or a stuck write | Bytes, elapsed time, bytes/second | NOT RUN |
| P0-7c | Read a large inbound payload | No truncation; queue does not overflow | Received length + log | NOT RUN |
| P0-7d | Close during a read and during a write | Returns promptly; no goroutine/file-descriptor leak | Timings + goroutine profile | NOT RUN |
| P0-7e | Wedged/out-of-range link | Bounded timeout; the mux does not hang forever | Timeout log | NOT RUN |

Record the numbers; do not set a pass threshold from this document. Add the
measured result to `IMPLEMENTATION.md` and, if it changes a decision, to
`docs/PERFORMANCE.md`.

## 10. Phase 0 #8 and Phase 6 — power, sleep, wake, recovery

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-8a | Controller power query while Bluetooth is on | Reports on, not an inferred value | Query output | BLOCKED (API returned off; could not verify System Settings state) |
| P0-8b | Turn Bluetooth off while a session is active | Transport becomes unavailable; live links close; LAN stays up | Log + `kcd doctor` | NOT RUN |
| P0-8c | Turn Bluetooth back on | Profile/service re-registers or outgoing redials without daemon restart | Log + successful connect | NOT RUN |
| P0-8d | Sleep with an active session (`pmset sleepnow`), then wake | Session recovers or fails cleanly; no daemon restart | `log stream`, connection log | NOT RUN |
| P0-8e | Phone out of range, then return | Reconnect per policy; no stampede; no manual restart | Timestamps + log | NOT RUN |
| P0-8f | Daemon stop/start while the phone is in range | Reconnect on startup | Log | NOT RUN |
| P0-8g | 2 hours idle after settling | No periodic scan/ticker, no unexpected wakeups or CPU | Activity Monitor / `powermetrics` sample | NOT RUN |
| P0-8h | 20 connect/disconnect/reconnect cycles | No leaked goroutines or file descriptors; no daemon restart | Goroutine/fd counts before/after | NOT RUN |
| P0-8i | Identify the non-polling event source used for power/sleep/wake | A concrete notification/source is recorded; no timer fallback | API name + log | NOT RUN |

## 11. Doctor and CLI

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| CLI-1 | `[bluetooth] enabled = false`, then `kcd doctor` | `Bluetooth (IOBluetooth)` shows `disabled in config` and passes; no probe/prompt | Full output | NOT RUN |
| CLI-2 | Enabled + backend unsupported (if applicable) | Optional (`•`) non-failure naming the backend and reason; never a green check | Full output | NOT RUN |
| CLI-3 | Enabled + working backend | Passing check; no invented controller/permission/count fields | Full output | NOT RUN |
| CLI-4 | Enabled + real probe error (adapter off, permission denied, bond missing) | Required failure with an actionable reason; LAN still starts | Full output + daemon log | PASS for controller-off probe (other doctor checks are sandbox-blocked) |
| CLI-5 | Daemon not running, then `kcd doctor` | Does not claim the transport is verified or unsupported from a failed local probe; other checks still run | Full output | NOT RUN |
| CLI-6 | `kcd doctor` output privacy | No MAC address, KCD device ID, fingerprint, certificate PEM, or phone name | Output search | NOT RUN |
| CLI-7 | `kcd devices` after a Bluetooth session | Shows `transport: bluetooth` and the `bt:` address; no OS-only devices | Output | NOT RUN |
| CLI-8 | `kcd devices --bluetooth` | Filters as documented | Output | NOT RUN |
| CLI-9 | `kcd status` | Unchanged by this phase; no extra Bluetooth query | Output | NOT RUN |
| CLI-10 | `kcd bluetooth list` / `status` alias | Uses daemon-owned status IPC and reports the current OS-bonded snapshot | Command output | BLOCKED (daemon unavailable; IPC connect denied by sandbox) |

The daemon-owned Bluetooth status IPC and `kcd bluetooth list` command now
exist. `kcd doctor` still calls the local platform probe and should not be
treated as the daemon's status snapshot. In this run, `doctor` did not honor
the supplied `--config`/`KCD_CONFIG` path and instead reported the default
config as missing; record this separately from the Bluetooth backend result.

## 12. OS bond versus KCD pairing

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| BOND-1 | OS-bonded + KCD-paired phone | Connect works; `devices.json` has the pin and address | `kcd devices` | NOT RUN |
| BOND-2 | OS bond removed, KCD pairing kept | Connect fails clearly; `kcd devices` may still list the device as paired; no crash | Command output + `kcd devices` | NOT RUN |
| BOND-3 | Re-bond the same phone | Connect works without re-pairing in kcd | Command output | NOT RUN |
| BOND-4 | KCD unpair, OS bond kept | Device leaves the KCD registry; OS bond remains in System Settings | `kcd devices` + System Settings | NOT RUN |
| BOND-5 | Re-pair in kcd after BOND-4 | Pair succeeds; verification key matches; pin replaced only by the explicit pair | Phone UI + `devices.json` | NOT RUN |

## 13. LAN fallback and non-Bluetooth regressions

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| LAN-1 | Bluetooth disabled, LAN pairing and ping | Work unchanged | Command output | NOT RUN |
| LAN-2 | Bluetooth enabled but permission denied | LAN discovery, pairing, notifications work | Command output | NOT RUN |
| LAN-3 | Bluetooth link active, then Wi-Fi/LAN becomes visible | `prefer = "lan"` switches per policy; no duplicate session | Log with timestamps | NOT RUN |
| LAN-4 | `prefer = "bluetooth"` | A working Bluetooth link is preserved | Log | NOT RUN |
| LAN-5 | `prefer = "last"` | The transport that dropped is reconnected | Log | NOT RUN |
| LAN-6 | Default config after upgrade | `bluetooth.enabled = false`, `prefer = "lan"`; no config rewrite | Config diff | NOT RUN |

## 14. Incoming — expected outgoing-only until evidence

Read this section as an observation record, not an incoming acceptance run.
The current build does not publish a service and refuses `EnableIncoming`, so
the "pass" outcome for most rows is that **nothing inbound happens and the
docs/doctor say outgoing-only**. A future incoming pass changes
`IncomingSupportVerified` only after the requirements after the table are met.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| IN-1 | Browse SDP from the phone or a second Mac for `185f3df4-3268-4e3f-9fca-d4d5059915bd` | No KDE Connect service is advertised by the current build; `Register` logged the incoming-disabled debug line | Redacted SDP browse result + daemon log | NOT RUN |
| IN-2 | Browse for the byte-reversed UUID `bd159905-d5d4-ca9f-3f4e-6832f43d5f18` | Also absent; record whether the phone advertises either form | Both browse results | NOT RUN |
| IN-3 | Phone (KDE Connect "reconnect") tries to initiate an RFCOMM connection | No inbound channel; kcd either never sees it or the OS refuses; no device registry mutation | Callback/daemon log, `kcd devices` before/after | NOT RUN |
| IN-4 | Unbonded Android phone attempts the service UUID | Refused by macOS or dropped before any identity byte reaches Go; no new device, no certificate parsed, no `devices.json` change | Byte-counter/ordered log + `devices.json` diff | NOT RUN |
| IN-5 | Remove the OS bond in System Settings while an **outgoing** session is live | Record whether macOS drops the channel, whether Go reads EOF/error, and whether the session tears down cleanly; no crash, no fabricated reconnect | Timestamped log + `kcd devices` after | NOT RUN |
| IN-6 | Remove the OS bond while an **incoming** session exists (only if a future build enables incoming) | Rejected before identity; no state change; record the callback order | Log + `devices.json` diff | NOT RUN |
| IN-7 | Both sides dial at the same time | One session; loser closed; no duplicate `device connected` and no double delivery | Link log with both attempts + event count | NOT RUN |
| IN-8 | Phone sends a duplicate inbound notification for the same address/channel | `AddressClaims` keeps the first winner; the duplicate is superseded/closed, never delivered twice | Claim/callback log | NOT RUN |
| IN-9 | Two simultaneous inbound channels from the same address | Exactly one live channel; the second is refused or closed; no leaked ObjC channel | Channel ids, close log, fd/goroutine counts | NOT RUN |
| IN-10 | Shutdown while an inbound connect is mid-handshake (future build) | Clean exit, notification unregistered, SDP record removed, no callback after close | Shutdown log, no crash | NOT RUN |
| IN-11 | 20 inbound connect attempts (bonded and unbonded mixed) | No leaked callbacks, channels, threads, or goroutines; no daemon restart | Run log + thread/fd counts before/after | NOT RUN |
| IN-12 | Confirm the shipped wording and doctor result | Docs and `kcd doctor` say outgoing-only; no page claims inbound support | Doctor output + doc grep | NOT RUN |

A future incoming pass requires, in this order:

1. Native evidence that the OS bond/paired check and address binding happen
   **before** the first `rfcommChannelData:` byte reaches Go, with an ordered
   callback log and a byte counter showing zero bytes read before the gate.
2. The verified SDP service-dictionary shape (keys, UUID encoding, channel
   assignment handshake) that Android accepts, captured from a working peer.
3. `RegisterForChannelOpenNotifications` proven to fire on the bridge run loop,
   with exactly one notification per accepted channel and none after close.
4. A proven address → stored KCD device binding before any state mutation, and
   proof that unpaired devices stay on the pairing-only path.
5. Proven duplicate suppression for simultaneous dials and duplicate
   notifications, with the loser closed.
6. Clean unregister/removal of the SDP record and notification on `Unregister`,
   `Close`, and shutdown.
7. All of IN-1 through IN-12 recorded on native hardware, then
   `IncomingSupportVerified` flipped in a reviewed change. Until then, do not
   advertise incoming and do not mark these rows passed.

## 15. Recovery — record whether a restart is required

The current build is expected to require a daemon restart for most of these
transitions because `WatchPower` is a stub. A row passes only if the observed
behaviour matches the stated expectation **and** the restart requirement is
recorded explicitly. "It came back eventually" is not a pass if it needed a
restart that the row did not call for.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| REC-1 | Start the daemon with Bluetooth off | LAN works; Bluetooth reports unavailable; no dials, no crash, no retry storm | Startup log + `kcd devices`/LAN ping + restart required | NOT RUN |
| REC-2 | Turn Bluetooth on after REC-1 | Current build: record that no live recovery occurs and a restart is required; no duplicate registration | Registration/dial log + restart required | NOT RUN |
| REC-3 | Turn Bluetooth off while connected | Live link closes or is left stale; pending dials cancel; LAN unaffected; record which | Link-close log, `kcd doctor`, LAN ping, restart required | NOT RUN |
| REC-4 | Turn Bluetooth on after REC-3 | Record whether the transport re-registers/redials or needs a restart; no registration storm | Registration count + dial log + restart required | NOT RUN |
| REC-5 | Sleep with an active session (`pmset sleepnow`), then wake | Sleep is not delayed; record link state after wake; current build likely needs a restart | `pmset` timestamps, `log stream`, session state, restart required | NOT RUN |
| REC-6 | Change the controller power state during sleep/wake | No timer/poll fires during sleep; record whether `WatchPower` error is surfaced honestly | Log stream + no periodic entries | NOT RUN |
| REC-7 | Phone out of range while connected | Link drops; reconnect backs off and is sighting/availability driven; no manual restart claimed unless observed | Link lifetime/cause + backoff log | NOT RUN |
| REC-8 | Phone returns after REC-7 | Reconnects per policy; no stampede; record whether a sighting or restart was needed | Return timestamp + reconnect time + restart required | NOT RUN |
| REC-9 | Live-link power loss (controller off or adapter lost mid-session) | Record whether the live link closes, whether `Available` clears, and whether a restart is required; no crash | Log + `kcd doctor` before/after | NOT RUN |
| REC-10 | Restart the daemon with Bluetooth on and phone in range | Registers once; one startup dial; no duplicate session | Registration/dial counts before/after | NOT RUN |
| REC-11 | Restart the daemon with Bluetooth off | No dial; Bluetooth unavailable; LAN works; later power-on behaviour recorded | Startup log + later power-on result | NOT RUN |
| REC-12 | 20 off/on and sleep/wake cycles | Goroutine, thread, fd, and callback counts return to baseline; no duplicate SDP/subscription; no callback after close | `ps -M`/`lsof` before/after + run log | NOT RUN |

Do not add a fallback timer, periodic scan, or keepalive to make a row pass.
If no non-polling source is proven, record the restart requirement and keep the
transport unavailable rather than inventing recovery.

## 16. Outgoing retest after the backend review fixes

These rows re-check the specific fixes called out in
[`IMPLEMENTATION.md`](IMPLEMENTATION.md#phase-36--macos-iobluetooth-backend-implemented-unverified).
Run them on the build under test; a unit test or cross-build is not native
evidence.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| OUT-1 | Cancel an outgoing dial in flight (Ctrl-C / context cancel during SDP or RFCOMM open) | Dial returns promptly; late channel/conn is closed; no delivery to the manager; no leaked goroutine | Timestamped cancel log + goroutine/fd counts | NOT RUN |
| OUT-2 | Call `Dial` after `Close` | Returns `ErrBridgeClosed`/closed error promptly; no panic; no new channel | Error text + log | NOT RUN |
| OUT-3 | Dial after `Unregister` but before `Close` | Fails as not registered, or re-registers per current contract; record which; no orphan channel | Command/log output | NOT RUN |
| OUT-4 | Wedged radio / write with no completion | Bounded write timeout fires, connection closes, write registry entry is removed; no hang or silent truncation | Timeout log + registry length + timings | NOT RUN |
| OUT-5 | Close during an in-flight write | Returns promptly; no panic; late completion is discarded | Timings + log | NOT RUN |
| OUT-6 | Kill/stop the bridge run loop while registered | `Bridge.Done` feeds owner loss; manager clears `Available`; LAN stays up; doctor reflects unavailable | `kcd doctor` before/after + log | NOT RUN |
| OUT-7 | Late SDP completion after the dial was cancelled or superseded | Stale result is attributed to no live owner and closed; the winning dial is unaffected | Ordered SDP log + channel ids | NOT RUN |
| OUT-8 | Late RFCOMM open completion after cancel | Channel is closed before any read; no second delivery; no duplicate `device connected` | Callback/channel log + event count | NOT RUN |
| OUT-9 | Concurrent dials to the same address | Serialized by the dial gate; one winner; waiters cancel cleanly; no double open | Log with both attempts | NOT RUN |
| OUT-10 | 20 cancel/dial/close cycles | Threads, fds, callbacks, and write-registry length return to baseline; no callback after close | `ps -M`/`lsof` and registry counts | NOT RUN |

## 17. Status and CLI contract

The daemon-owned Bluetooth status API and CLI now exist. `kcd bluetooth status`
is currently an alias for `kcd bluetooth list`; both request the on-demand
snapshot over IPC. Rows ST-7 onward test that shipped path plus any richer
state distinctions that remain unimplemented. Do not substitute a CLI-side
IOBluetooth probe, which would answer for the wrong daemon/TCC identity.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| ST-1 | `[bluetooth] enabled = false`, then `kcd doctor` | `Bluetooth (IOBluetooth)` shows `disabled in config`; no probe, no prompt | Full output | NOT RUN |
| ST-2 | Enabled + backend/framework unsupported | Optional (`•`) non-failure naming IOBluetooth and the reason; never a green check | Full output | NOT RUN |
| ST-3 | Enabled + working backend | Passing check; no invented controller/permission/bond-count fields | Full output | NOT RUN |
| ST-4 | Enabled + real probe error (controller off, permission denied, bond missing) | Required failure with an actionable reason; LAN still starts/stays up | Full output + daemon log | NOT RUN |
| ST-5 | Daemon not running, then `kcd doctor` | Does not claim the transport is verified or unsupported from a failed local probe; other checks still run | Full output | NOT RUN |
| ST-6 | Doctor privacy | No MAC address, KCD device ID, fingerprint, certificate PEM, or phone name | Output search | NOT RUN |
| ST-7 | `kcd bluetooth status` today | Alias for list; returns daemon-owned status over IPC | Command output | BLOCKED (daemon unavailable; IPC connect denied by sandbox) |
| ST-8 | `kcd bluetooth status --json` | Reports the shipped daemon snapshot fields; does not infer permission or incoming support | JSON output + daemon log | BLOCKED (daemon unavailable; IPC connect denied by sandbox) |
| ST-9 | Future `kcd bluetooth status` with controller off, permission denied, and daemon down | Distinguishes each state; never reports verified from one of the others | Three outputs | NOT RUN |
| ST-10 | `kcd bluetooth list [--json]` | On-demand OS-bonded-device snapshot from daemon; compare address format with System Settings; no scan or polling | Output vs System Settings | BLOCKED (daemon unavailable; no visible paired devices) |
| ST-11 | Future `kcd bluetooth list` unbonded-but-KCD-paired device | Shows `bonded: no` (or equivalent) without hiding the KCD pairing; connect still fails clearly | Output + `kcd connect` result | NOT RUN |
| ST-12 | Future `bluetooth_list`/status privacy boundary | `bluetooth_list` stays off the read-only socket; status exposes counts only, no raw addresses/names; `kcd devices --bluetooth` still filters as documented | Socket/schema check + output search | NOT RUN |
| ST-13 | `kcd devices` after a Bluetooth session | Shows `transport: bluetooth` and the `bt:` address; no OS-only devices | Output | NOT RUN |

Status requirements when the API lands: daemon-owned (never a CLI probe),
additive IPC only, unknown not inferred, and no secret/device identifiers on
the read-only socket. Any raw address or phone name in committed evidence must
be redacted first.

## 18. Result recording

For every row, record:

```text
ID:
Date/time:
Launch context: Terminal | LaunchAgent | .app
Result: PASS | FAIL | BLOCKED | N/A | NOT RUN
Command/step:
Expected:
Observed:
Evidence file/log lines (redacted):
Follow-up issue (if any):
```

Then:

1. Append a Phase 7/native-results section to
   [`IMPLEMENTATION.md`](IMPLEMENTATION.md) with the environment block, the
   filled rows, and every failure.
2. Update [`docs/MACOS_TESTING.md`](../../MACOS_TESTING.md) with the same
   summary and a link to the evidence location.
3. Only change the support wording in `README.md`, `docs/MACOS_SUPPORT.md`, or
   `docs/PROTOCOL_COMPAT.md` from "implemented, unverified" to "verified" for
   the specific rows that passed. Incoming stays unverified until P0-6c and
   P0-6d pass.
