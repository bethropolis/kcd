# macOS Bluetooth: session recovery plan

Date: 2026-12-11 · Branch: `feature/bluetooth` · Executors: Codex / OpenCode (parallel workstreams)
Evidence base: `docs/review/macos-bluetooth-transport/NATIVE_FINDINGS.md`, `CONNECT_FIRST_PROPOSAL.md`, `MACOS_TEST_MATRIX.md`.

## 1. Why we keep hitting dead ends (investigation result)

The Go/IOBluetooth plumbing is largely proven: SDP, RFCOMM open, data callbacks, writes, a full identity exchange (16:48:15Z, 1.54 s) and a baseband connect from disconnected all passed at least once. What fails is **repeatability** (a second session), and the project has not been able to learn why, for five process reasons:

1. **Confounded, order-dependent experiments.** Every hardware test is a new process. Once one attempt fails or times out (60 s Dial), the next starts in a poisoned state (pending DLC in bluetoothd, phone accept loop possibly wedged). Almost every later attempt then fails for reasons caused by the earlier one. The only reliable "reset" so far, force-stopping KDE Connect on the phone, changes phone state and (indirectly) the Mac's RFCOMM session at the same time, so it cannot tell us which side was stale.
2. **Pattern in the data nobody isolated.** All 5 clean passes were the first attempt after a phone-app restart. Every non-first attempt failed (version timeout or Dial hang), including after a *fully successful* protocol exchange (16:48:15 pass, then 16:48:34 Dial hang). One counterexample: a first attempt after a full reset (Android BT cycle + app restart + Mac BT cycle) hung in Dial. So "first after restart" is correlated, not sufficient.
3. **No phone-side visibility.** ADB dropped; earlier Android logs were filtered to tags that may not match. We cannot see whether the phone's RFCOMM server accepted, rejected (same-device `sockets` guard), or was blocked in `connect()` waiting for our identity (no timeout in that handler; it runs inline in the accept loop).
4. **No stage attribution on the Mac.** A 60 s `Dial` timeout does not say whether SDP completed, `openRFCOMMChannelAsync` was issued, or the DLC is half-open. Tests also don't record whether the *remote* closed the channel during the 10 s wait (that distinguishes "phone rejected/closed" from "phone silent").
5. **Known Go-side lifecycle gaps never exercised by fakes** (candidate Mac-side poisoning):
   - `darwinChannel.CloseChannel` (`macbridge/bridge_darwin.go` ~1140) posts `forgetChannel` (releases the retained channel+device) **before** `closeChannel`, fire-and-forget, errors ignored.
   - Nothing waits for `rfcommChannelClosed:`; `dialGate` releases when `Dial` returns, so a same-address redial can overlap a still-closing native channel.
   - `Bridge.Close` stops the run loop without waiting for close callbacks; test processes then exit with the DLC possibly still closing.
   - Version/credit-only tests intentionally never send an identity, leaving the phone's inline handler blocked reading one until the socket errors.

Conclusion: stop trying fixes against the intermittent symptom. First make failures **observable and attributable**, fix the provable Go lifecycle defects, then run a **recovery ladder** that tells us which side holds the stale state.

## 2. Hypotheses and the experiment that kills each

| ID | Hypothesis | Discriminating evidence |
|---|---|---|
| H-mac | bluetoothd/IOBluetooth keeps a stale ACL/RFCOMM-session/DLC after our close (leaked or half-closed channel) | After a failed attempt, a **Mac-only** reset (close baseband, then BT cycle) with the phone untouched restores a clean exchange |
| H-phone | Phone server accept loop wedged or `sockets` same-device entry stale | **Phone-only** recovery (BT toggle, or app force-stop) restores it while Mac state is untouched; unfiltered logcat shows reject/blocked `connect()` |
| H-close | Our async/early-release close (see §1.5) causes H-mac | Fix close ordering + wait for callback; failure rate on back-to-back sessions drops; fake test proves ordering |
| H-netchange | Phone `onNetworkChange()` stop/start of the BT server races our dial | Logcat timestamps show server restart near failed dials; Wi-Fi toggle on phone reproduces |
| H-power | Android battery/Doze kills or starves the BT server after idle | Failure rate vs time-since-restart; fails again with app exempt from battery optimisation |

## 3. Workstreams (parallel; disjoint files)

Gate: WS-A, WS-B, WS-C touch different files and can run simultaneously. WS-D waits for hardware results. Primary agent integrates and runs final checks.

### WS-A: stage-attributed Dial diagnostics (no behaviour change)
Files: `internal/bluetooth/macbridge/bridge_darwin.go`, `dial.go`, `diagnostics_darwin.go`, `internal/bluetooth/platform_darwin.go`, `internal/bluetooth/status.go`.
- Record per-dial stage timeline: `device_lookup`, `sdp_started`, `sdp_done(status, channelID)`, `open_issued`, `open_done(status)`, `first_data`, `remote_close`, with monotonic elapsed ms. No addresses, names or payloads.
- Replace the single 60 s timeout error with a typed error naming the stage reached (e.g. `ErrDialStage{Stage, Elapsed}`) so logs and `kcd bluetooth status` say "stuck at open_issued". Stage budgets: keep total timeout; add per-stage timeouts only for attribution, no retries or fallbacks (see AGENTS.md fallback rule).
- Expose last dial stage in the Bluetooth status output (additive IPC field only; update `docs/IPC_PROTOCOL.md` and schema if surfaced).
- Tests: fake-api table tests for each stage failing.

### WS-B: close lifecycle correctness
Files: `macbridge/bridge_darwin.go` (`darwinChannel.CloseChannel`, `Bridge.Close`, `handleChannelClosed`, `forgetChannel`), `macbridge/rfcommconn.go`, `macbridge/incoming.go` (claims), plus fake tests in `*_test.go`.
- Order: call native `closeChannel` first while retained; release channel/device/claim only in `handleChannelClosed` (or after a bounded timeout, e.g. 3 s, logged once).
- Make close completion observable (channel `Closed()` signal). `Dial` to an address with a closing channel waits for that signal (bounded) before issuing SDP/open; if the bound elapses, return a typed error rather than proceeding silently.
- `Bridge.Close`: wait (bounded) for outstanding close callbacks before stopping the loop; keep the existing do-not-release-if-loop-timed-out safety.
- Fake lifecycle tests: close request → callback → releases; timeout path; late callback after timeout is ignored; redial blocked until close complete.
- Do not change the 4 KiB credit window, deadlines, or add idle timers (AGENTS.md performance contract).

### WS-C: hardware recovery harness and honest tests
Files: `internal/bluetooth/run_hardware_test.sh`, new `internal/bluetooth/run_recovery_ladder.sh`, `internal/bluetooth/HARDWARE_TESTING.md`, `internal/bluetooth/hardware_*_darwin_test.go`, `macbridge/hardware_*_darwin_test.go`.
- Hardware tests log `remote_close` if a channel-closed callback arrives during the version wait. Abort test exits as **SETUP-FAILED** (distinct exit code/text) if Dial fails before injection.
- `run_recovery_ladder.sh`: one command that (1) records state vector (UTC, pre `isConnected`, time since last app restart, attempt index), (2) runs one session test with bluetoothd capture and, when ADB is present, an **unfiltered** `adb logcat -b all -v threadtime` capture, (3) on failure applies recovery steps **one at a time, in this order, re-testing after each**: Mac baseband disconnect (`blueutil --disconnect`, wait 5 s) → Mac BT cycle → phone BT toggle (adb) → phone KDE Connect force-stop/reopen. It prints which step restored service. Never batch steps.
- Add session-sequence test: N=5 full protocol exchanges (identity both ways, clean close) with 15 s gaps, recording pass/fail per index. Redact certificates and payloads.
- Uses only `blueutil`/`adb` already referenced; no new Go dependencies.

### WS-D: fix decision (blocked on hardware results)
Pick by result (do not pre-implement):
- Recovered by Mac-only reset → H-mac: implement Mac-side teardown fix (extend WS-B; consider explicit baseband `closeConnection` after last link, only if proven).
- Recovered only by phone action → H-phone: ensure kcd always completes or cleanly closes the identity exchange (never leaves the phone blocked), verify handshake order in `internal/daemon/transport_handshake.go` against Android's server path (phone writes identity first, then reads ours; we must grant credit immediately and read concurrently), then document the residual phone-side limitation in `docs/MACOS_TESTING.md`.
- Failures correlate with elapsed time → H-power/H-netchange: document phone settings; no code change.
- Connect-first (`CONNECT_FIRST_PROPOSAL.md`) stays unapplied unless disconnected-state dials fail in the ladder.

## 4. User-owned prerequisites (blockers for hardware steps)

1. Restore ADB (USB cable is more reliable than wireless debugging); confirm `adb devices -l` lists the phone.
2. Enable Developer options → Bluetooth HCI snoop log (full) on the phone.
3. Note whether KDE Connect is exempt from battery optimisation.
4. Run `run_recovery_ladder.sh` once WS-A/B/C land, and paste/commit the summary into `NATIVE_FINDINGS.md`.

## 5. Acceptance

- Every failed dial reports the stage reached; no unexplained 60 s hang.
- Close lifecycle tests pass in Linux-runnable fakes.
- Ladder output identifies which side's reset restores service, with ≥3 repeated observations.
- Final success criterion (user-run): ≥5 consecutive full protocol exchanges with no app restart between them.
- Do not claim the transport fixed before that criterion is met on hardware.

## 6. Verification (Linux-runnable unless noted)

```bash
gofmt -l .
go vet ./...
CGO_ENABLED=1 go test -p 1 -race -count=1 ./internal/bluetooth/...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./internal/bluetooth/...
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o /dev/null ./cmd/kcd
```
Native (user, macOS + phone): `internal/bluetooth/run_recovery_ladder.sh`.
