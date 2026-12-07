# macOS Bluetooth transport — native test matrix

Status: **unexecuted**. Every row below is `NOT RUN` until a native macOS run
records evidence. No pass in this document is implied by a Linux test, a
Darwin cross-build, or a previous paired-device listing.

Date created: 2026-12-07
Owner: user (native Mac + Android phone); OpenCode records results
Feature brief: [`docs/feature/macos-bluetooth-transport.md`](../../feature/macos-bluetooth-transport.md)
Phase 7 plan: [`PHASE7-INTEGRATION-PLAN.md`](PHASE7-INTEGRATION-PLAN.md)
Baseline report: [`IMPLEMENTATION.md`](IMPLEMENTATION.md)

This matrix is the acceptance checklist for the macOS IOBluetooth backend. It
covers Phase 0 questions #1–#8 plus the product checks that the daemon needs
before any page may call macOS Bluetooth "verified".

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
| ENV-1 | `kcd doctor` runs on the Mac | Completes without a panic; prints all checks | Full output | NOT RUN |
| ENV-2 | `CGO_ENABLED=0 go test ./...` on the Mac | Passes, or only documented native-only failures | Command + tail of output | NOT RUN |
| ENV-3 | `go vet ./...`, `golangci-lint run` | Pass | Command + summary | NOT RUN |
| ENV-4 | `CGO_ENABLED=0 go build ./...` and Darwin arm64/amd64 builds | Pass | Command + exit status | NOT RUN |
| ENV-5 | `file bin/kcd` | Statically linked executable | `file` output | NOT RUN |
| ENV-6 | `[bluetooth] enabled = false` daemon start | LAN starts; Bluetooth is not probed or loaded | Daemon log | NOT RUN |

## 3. Phase 0 #1 — purego delegate callbacks on a run-loop thread

Use the throwaway spike from
[`IMPLEMENTATION.md` Appendix A](IMPLEMENTATION.md#appendix-a--throwaway-spike-source)
or the production bridge once it exists. Keep it outside the repository.

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-1a | Create an Objective-C delegate class and register RFCOMM/SDP methods | Class registers; no type-encoding error | Spike stderr/stdout | NOT RUN |
| P0-1b | Run callbacks on one locked OS thread with a `CFRunLoop` | Callback fires on that thread; no crash | Callback log with thread id | NOT RUN |
| P0-1c | Trigger `rfcommChannelOpenComplete:status:` | Callback fires exactly once per open | Timestamped callback log | NOT RUN |
| P0-1d | Trigger `rfcommChannelData:data:length:` | Callback receives bytes without a Go pointer/GC crash | Length + payload log | NOT RUN |
| P0-1e | Close while a callback is pending | No callback after release; clean shutdown | Shutdown log, no crash | NOT RUN |
| P0-1f | Repeat the callback run at least 20 times | Stable; no flaky crash | Run count + failures | NOT RUN |

If P0-1 fails, stop: do not continue to outgoing/incoming. Record the exact
selector, type encoding, and error.

## 4. Phase 0 #2 — paired-device listing

| ID | Check | Expected | Evidence | Result |
|---|---|---|---|---|
| P0-2a | List paired devices through IOBluetooth | Names and addresses match System Settings → Bluetooth | Redacted list + screenshot | NOT RUN |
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
| P0-4a | SDP query for KDE Connect UUID `185f3df4-3268-4e3f-9fca-d4d5059915bd` | Completion callback fires; service record and RFCOMM channel ID found | Selector, status, channel ID, cached records | NOT RUN |
| P0-4b | Query the byte-reversed UUID `bd159905-d5d4-ca9f-3f4e-6832f43d5f18` if the standard one is absent | Record whether Android advertises only the reversed form | Both query results | NOT RUN |
| P0-4c | Open `openRFCOMMChannelAsync:withChannelID:delegate:` | Open callback reports success; channel stays open | Return code + callback log | NOT RUN |
| P0-4d | Exchange a small payload with the phone's KDE Connect service | Link accepts the bytes; no crash/timeout | Write/read log | NOT RUN |
| P0-4e | `kcd connect --bluetooth <address>` | Handshake completes; device ID returned; `transport=bluetooth` | Command output + daemon log | NOT RUN |
| P0-4f | Ping/notification flow after connect | Ping arrives on the phone and a phone notification reaches the Mac | Phone screenshot + `kcd watch` output | NOT RUN |
| P0-4g | `kcd pair --bluetooth <address>` on an OS-bonded but KCD-unpaired phone | Pair request reaches the phone; verification key matches; state becomes Paired | Phone UI + `kcd devices` | NOT RUN |
| P0-4h | Present a wrong certificate for a paired device | Handshake fails; name/`LastSeen`/pin/`devices.json` unchanged | Before/after `devices.json`, daemon log | NOT RUN |
| P0-4i | Unbond the phone in System Settings, then `kcd connect --bluetooth` | Clear OS-bond error; no crash; no fabricated session | Command output | NOT RUN |
| P0-4j | Re-bond and retry | Connect succeeds again without daemon restart | Command output | NOT RUN |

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
| P0-8a | Controller power query while Bluetooth is on | Reports on, not an inferred value | Query output | NOT RUN |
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
| CLI-4 | Enabled + real probe error (adapter off, permission denied, bond missing) | Required failure with an actionable reason; LAN still starts | Full output + daemon log | NOT RUN |
| CLI-5 | Daemon not running, then `kcd doctor` | Does not claim the transport is verified or unsupported from a failed local probe; other checks still run | Full output | NOT RUN |
| CLI-6 | `kcd doctor` output privacy | No MAC address, KCD device ID, fingerprint, certificate PEM, or phone name | Output search | NOT RUN |
| CLI-7 | `kcd devices` after a Bluetooth session | Shows `transport: bluetooth` and the `bt:` address; no OS-only devices | Output | NOT RUN |
| CLI-8 | `kcd devices --bluetooth` | Filters as documented | Output | NOT RUN |
| CLI-9 | `kcd status` | Unchanged by this phase; no extra Bluetooth query | Output | NOT RUN |
| CLI-10 | `kcd bluetooth list` | Command does not exist; record whether the discovery gap remains | Command output | NOT RUN |

Doctor currently has no daemon-owned Bluetooth status API. If CLI-3/CLI-4
cannot distinguish permission from controller power or bond count, record that
as a known gap instead of adding a CLI-side IOBluetooth probe: doctor would
then answer for the wrong process/TCC identity.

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

## 14. Result recording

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
