# macOS Bluetooth: stale SDP / session workaround plan

Date: 2026-12-11 · Branch: `feature/bluetooth` · Answers OpenCode's "Planning request" in `bridge.md`.
Builds on `docs/plans/macos-bluetooth-session-recovery.md` (its H-mac is now supported by evidence).

## 1. Assessment of the new findings

Strong new evidence: a **Mac Bluetooth power cycle alone** restores a clean exchange with the phone untouched. So the poisoned state is on the Mac (bluetoothd/IOBluetooth), not only the phone. That retires "phone-side defect" as the working conclusion.

"Stale SDP cache" is the best current explanation, but it is **not yet proven**, and one fact does not fit it:
- Fits: `KDE Connect RFCOMM service not found` in **1 ms** (too fast for an over-air query, so likely served from cache); a 60 s open hang (open to a channel number the phone no longer listens on); failures right after the phone app restarts (new dynamic channel).
- Doesn't fit: back-to-back failures with **no** phone restart (channel unchanged, so a stale cache would still point at a valid channel). Those may be a different mechanism (stale DLC/RFCOMM session on the Mac, or Android rotating its server socket on `onNetworkChange`). A power cycle clears both, so it can't separate them.

So: do not implement a retry or reconnect workaround yet. Run the cheap discriminator first, then choose.

## 2. Decision

| Option (from bridge) | Verdict |
|---|---|
| 2 Retry inside `Dial` | **Reject.** Retrying against a cache we cannot invalidate repeats the same answer, and AGENTS.md forbids retries that mask the real state. |
| 5 Unpair/re-pair | **Reject.** Destroys the OS bond. |
| 4 Docs-only | **Do** (always; one paragraph in `docs/MACOS_TESTING.md`), but not the fix. |
| 1 closeConnection + reopen | **Diagnostic only.** `blueutil --disconnect` already hangs; run it in a goroutine with a hard timeout, and only to learn whether it clears the state. Not production unless it proves to. |
| 3 IOBluetooth refresh API | **Header review now** (read-only, cheap). |
| **6 (new) Own SDP query over L2CAP PSM 1** | **Preferred fix if E1 confirms.** Bypasses bluetoothd's cache entirely; matches what BlueZ does (fresh query each time). Deterministic and unit-testable. |

## 3. Experiments and workstreams (parallel; disjoint files)

### E1 / WS-E: prove or kill the stale-cache theory (do first)
Files: `internal/bluetooth/macbridge/bridge_darwin.go` (SDP completion path only), `diagnostics_darwin.go`.
- On every SDP completion log: elapsed ms, status, whether the KDE UUID record was present, resolved RFCOMM channel number. No addresses or names.
- User records the phone's **actual** listening channel for the same moment (logcat line printed at `accept()`, as seen with channel 13). Compare per dial.
- Verdict: resolved channel ≠ actual channel, or SDP completes in ~1 ms → stale cache confirmed. Same channel yet open hangs → cache is **not** the cause; go to the session-state branch in §4.

### WS-F: IOBluetooth SDK header review (read-only)
Output: `docs/review/macos-bluetooth-transport/SDP_API_REVIEW.md`.
- Inspect `IOBluetoothDevice.h`, `IOBluetoothSDPServiceRecord.h`, `IOBluetoothL2CAPChannel.h` in `MacOSX27.2.sdk` for: any documented way to refresh/invalidate cached services (`performSDPQuery:`, `getServices`, `lastServicesUpdate`, `closeConnection` semantics); `openL2CAPChannelAsync:withPSM:delegate:` signature and delegate selectors/encodings (needed for option 6). Report only what the headers state; no private API use.

### WS-G: own SDP client (start the pure-Go half now; hardware half gated on E1)
New package `internal/bluetooth/sdp` (stdlib only, no cgo, platform-neutral so it tests on Linux):
- Encode a ServiceSearchAttributeRequest for the KDE Connect service UUID (use the constant already in `internal/bluetooth/profile.go`; do not duplicate it) requesting ProtocolDescriptorList; handle continuation state; decode the response and extract the RFCOMM channel number.
- Cap every size from the peer (response length, continuation count, element nesting depth); malformed input returns an error, never panics. Table tests with hand-built byte fixtures, truncated/oversized/looping-continuation cases, plus a fuzz test.
- Hardware half (after E1, in `macbridge`): L2CAP PSM 1 open via IOBluetooth, new delegate callbacks, bounded timeouts, close completion tracked like RFCOMM (reuse the close-wait machinery). `startDial` uses it **instead of** `performSDPQuery:` (single path, no silent fallback).

## 4. Decision tree after E1

- **Stale channel/cache confirmed** → finish WS-G hardware half; it is the fix. Acceptance below.
- **Same channel, open still hangs** → state is a stale RFCOMM session/DLC on the Mac. Next experiment: after a failure, from a goroutine with a 10 s hard timeout call `closeConnection`, then redial; if that clears it, add one bounded teardown after a failed open (documented, tested, not a retry loop). If it does not, only a radio reset clears it: document it and expose a clear status message.
- **Channel changes between runs with no phone restart** → phone rotates its server socket (`onNetworkChange`); the own-SDP path already handles this.

## 5. Constraints

- No retries/fallbacks; each failure keeps its typed error (`ErrNoService`, stage errors from WS-A in the recovery plan).
- Keep 4 KiB mux credit, deadlines, no idle timers, no polling. Incoming stays fail-closed.
- Never log certificates, payloads, names, addresses. IPC changes additive only.
- Do not use private IOBluetooth APIs.
- No commit/push; preserve unrelated working-tree files.

## 6. Acceptance

- Sequence test (user, hardware): phone app restart, then 5 consecutive full exchanges with 15 s gaps, then another phone app restart and 5 more, with **no Mac Bluetooth power cycle**. All pass for each of the Realme, itel and TECNO.
- No dial ends in an unexplained 60 s hang: every failure names its stage.
- Linux-runnable: SDP package tests (incl. fuzz seed corpus) and bridge fakes pass.

## 7. Verification

```bash
gofmt -l .
go vet ./...
CGO_ENABLED=1 go test -p 1 -race -count=1 ./internal/bluetooth/...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./internal/bluetooth/...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o /dev/null ./cmd/kcd
```
Append results to `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`.

## 8. Addendum (2026-12-11): 128-bit UUID search rejected by the phone

Evidence: E1 showed `elapsed_ms=0` (macOS serves its cache, so the stale-cache theory stands). Own SDP over L2CAP works end to end, but a ServiceSearchAttributeRequest whose pattern is the KDE Connect 128-bit UUID gets ErrorResponse 0x0003 (invalid syntax). 16-bit patterns and a Bluetooth-base 128-bit UUID get normal replies.

**Decision:** keep own SDP as the single path (do not restore `performSDPQuery:`; it is the proven-stale path). Stop trying to make the phone accept the 128-bit *search pattern*. Use a standard **browse-and-filter** instead; it relies only on request shapes the phone already answered:

1. Request pattern `[PublicBrowseRoot 0x1002]`, attribute range 0x0000-0xFFFF (the shape that returned a normal reply), with the existing continuation handling.
2. Decode every record; select the one whose ServiceClassIDList (attr 0x0001) contains the KDE Connect UUID (constant from `profile.go`) and whose ProtocolDescriptorList (0x0004) has an RFCOMM channel.
3. No match → `ErrNoService`. Two matching records with different channels → typed ambiguity error. Never guess.
Android's `listenUsingRfcommWithServiceRecord` registers its record in the public browse group, but verify by decoding a previously captured wildcard response offline before coding (cheap check).

Parallel tasks (disjoint files):
| ID | Task | Files |
|---|---|---|
| H1 | Browse-and-filter request/response in the SDP package: 128-bit UUID element decode in responses, record selection, ambiguity error, size/depth caps kept, table + fuzz tests with real captured reply as a fixture (strip device names/addresses first) | `internal/bluetooth/sdp/` |
| H2 | Wire H1 into `startDial` in place of the 128-bit search | `macbridge/` (SDP section) |
| H3 | L2CAP hygiene: close and wait for the close callback on **every** exit path, including after an ErrorResponse; log the symbolic name of `0xE00002BC`; one L2CAP open per dial; no retries | `macbridge/` (L2CAP close paths) |
| H4 | Understanding only (low priority): unit test pinning the exact request bytes against a hand-derived spec vector, to rule out an encoder bug (the UUID value cannot make syntax invalid, so an encoder bug is suspect) | `internal/bluetooth/sdp/` tests |
| H5 | User: cross-check TECNO and Realme when connected; optionally capture the phone HCI snoop of one failing request | n/a |

Acceptance is §6 (restart + 5 consecutive exchanges, no Mac power cycle). H2 and H3 both touch `macbridge`: H2 owns the SDP section, H3 the close paths.

## 9. Addendum (2026-12-11, later): SDP solved; repeat-open hang is the remaining defect

Result of §8: the phone's 0x0003 was **our encoder bug** (wrong data-element type constants), not the phone. Browse-and-filter now does a real SDP query (194-253 ms, correct channel) and a full identity exchange passes (`TestHardwareProtocolExchange`, `TestHardwareConnectFirst`). The SDP cache issue is closed.

Remaining defect: after one clean session, the next open hangs until a Mac radio power cycle ("one exchange per radio cycle"). Analysis:
- The hang is now at the **SDP L2CAP open (PSM 1)**, before RFCOMM. That L2CAP service is answered by the phone's Bluetooth stack, not the KDE Connect app. So the phone app is unlikely to be involved this time, and the earlier "restart the app" recoveries were a different failure.
- `isConnected` stays true, `closeConnection`+`openConnection` after the poisoning did not recover, and a power cycle does. That points at ACL/L2CAP state in bluetoothd or the controller, left behind by the previous session or by how the previous process ended.
- Never tested: repeated sessions inside **one** process, and a **proactive** `closeConnection` at the end of a healthy session (every `closeConnection` try so far came after the poison). Every cross-process test also ends with process exit, which bluetoothd treats as abrupt client death.
- Hardware time is scarce (one radio cycle = one clean exchange per test), so tests must extract many data points per cycle.

### Tasks (parallel where files are disjoint)
| ID | Task | Files |
|---|---|---|
| X0 | Observability: add a PacketLogger (Mac) + phone HCI snoop capture recipe for **one failing dial** to `HARDWARE_TESTING.md`. Questions the captures answer: does the Mac transmit the L2CAP Connection Request to PSM 1; does the phone answer; ACL/encryption/disconnect events and reason codes. | `internal/bluetooth/HARDWARE_TESTING.md` |
| X1 | `TestHardwareRepeatSessions`: after one radio cycle run (a) N=5 full exchanges in **one Bridge** with 10 s gaps, (b) N=5 with a **new Bridge per iteration in one process**, recording per-iteration SDP elapsed, stage reached, `isConnected` before/after. Redact payloads. Skip on a reported non-clean start. | `internal/bluetooth/macbridge/hardware_*_darwin_test.go`, `run_recovery_ladder.sh` (add automated `blueutil --power 0/1` + wait) |
| X2 | Experiment variant (c) of X1: proactive baseband teardown after the last channel's close callback, via `closeConnection` on the run-loop thread with a hard goroutine timeout, waiting on the device disconnect notification (no polling). Test-only hook first; promote to production only if (c) beats (a)/(b). | `macbridge/` (new `baseband_teardown_darwin.go`; touches `baseband_darwin.go`) |
| X3 | Duplicate SDP records (channels 4 and 5): keep `ErrAmbiguousService` (no guessing); record handles in the error; collect more instances before deciding any selection policy. | `internal/bluetooth/sdp/` (docs only unless evidence) |
| X4 | Clean-shutdown audit of the daemon: on SIGTERM/exit every Bluetooth link is closed and its close callback awaited before process exit (already waits 2 s in `Bridge.Close`; verify the daemon calls it before exit). | `internal/daemon/bluetooth.go`, `daemon.go` |

### Decision tree
- (b) passes but cross-process fails → process exit is the poison: X4 plus X2; document that kill -9/crash needs a radio cycle.
- (a)/(b) both fail on iteration 2 → ACL/L2CAP state after one session: X2 (c) decides; otherwise use X0 captures to find the layer that stops answering.
- (c) works → ship the teardown (bounded, tested, documented, not a retry loop).
- Nothing recovers → conclude honestly that macOS can do one Bluetooth open per radio cycle on this stack; keep the link long-lived (one connection held, no reopen churn), make LAN the primary path, document the limit, and file an Apple Feedback with the X0 captures.

Acceptance stays §6. Constraints stay §5 (no retries/fallbacks, no private APIs, no payload/name/address logs, no commit/push).

## 10. Addendum (2026-12-12): phone wedge solved; Mac Bridge-teardown defect remains

Findings (details in `NATIVE_FINDINGS.md`, last section): the phone-side failures were caused by our own hardware tests (certificate-less identity, then closing before the phone read our identity); either aborts Android's accept loop for ~30 s. With valid identity plus a settle time, a single Bridge passed 5/5 sessions without a radio cycle. The §6 acceptance is met for the single-Bridge (daemon-like) case on the itel RS4.

Remaining defect: the first SDP L2CAP open of a **new Bridge/process** hangs (no L2CAP request leaves the Mac) unless the radio was just cycled, or the previous attempt was a cancelled hung open. This only affects daemon restarts, not a long-lived daemon that reconnects through one Bridge, but it must be understood.

Tasks (OpenCode; disjoint files):
| ID | Task | Files |
|---|---|---|
| M1 | Diff what `Bridge.Close` releases versus the hung-open cancel path (`cancelDial`/`closeDialChannel`) in `bridge_darwin.go`. Candidates: IOBluetooth user notifications registered by `Open` (basebandDisconnected / newChannel) never `unregister`ed; retained device/channel not released; delegate object lifetime; `loop.Close` ordering. Fix whatever differs and test with fakes. | `macbridge/bridge_darwin.go`, `lifecycle.go`, `iobluetooth_darwin.go` |
| M2 | Experiments (use `KCD_BT_HW_DEBUG=1` stage logs, phone logcat running): (a) process A clean exit, process B dial; (b) process A killed with SIGKILL, then B; (c) B first calls `closeConnection` on the device before any open; (d) a Bridge opened but never dialed, closed, then another Bridge dials. Report which variants hang. | hardware tests + `HARDWARE_TESTING.md` |
| M3 | Daemon check: build `bin/kcd`, run the daemon, `kcd connect --bluetooth` several times with link drops (kill phone BT or app) and confirm in-process reconnects pass; confirm a daemon restart after a clean run hits or avoids the hang. | none (evidence only) |
| M4 | Production safety: when the daemon closes a Bluetooth link during handshake (identity validation failure), send our identity first and wait briefly before closing, so Android's accept loop is not aborted. Check `HandleBluetoothConnection` ordering (it already writes before validating). | `internal/daemon/transport_handshake.go` (verify first; change only if a path closes early) |

Acceptance: single Bridge 5/5 (met), then 5 consecutive across daemon restarts without a radio cycle. If M1/M2 show it is unfixable from our side, document "restart needs a Bluetooth toggle" in `docs/MACOS_TESTING.md` and the `ErrDialTimeout` text (already present).

## 11. Status after second pass (2026-12-12)

Done: phone-side wedge fixed in tests; SDP request narrowed to attributes 0x0001/0x0004 (byte-pinned test updated); real daemon reconnects over Bluetooth in-process. Not fixed: cold-start L2CAP hang (see `NATIVE_FINDINGS.md`, "Cold-start hang characterised"). It reproduces with the real daemon, so it is a product limitation until explained.

Remaining tasks:
| ID | Task |
|---|---|
| R1 | Product decision (user): accept "daemon restart may need a Mac Bluetooth toggle" and document it, or invest in an Apple Feedback with a minimal reproducer (two sequential processes opening L2CAP PSM 1 to the same paired device) plus the captures. |
| R2 | If investing: build a standalone Objective-C/Go reproducer outside kcd (open PSM 1, read, close; run twice as separate processes) to prove it is IOBluetooth/bluetoothd and not our bridge. If the reproducer passes, diff against the bridge (delegate setup, `setDelegate` timing, run-loop mode). |
| R3 | `ErrDialTimeout` text and `docs/MACOS_TESTING.md` already say to toggle Mac Bluetooth; add the cold-start/daemon-restart case and the phone-side rule "restart KDE Connect after toggling phone Bluetooth". |
| R4 | `devicePaired` returning false transiently: investigate whether the paired-device lookup races bluetoothd after a fast daemon restart; do not mask it with a retry unless a test proves it. |
