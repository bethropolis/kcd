# macOS Bluetooth: final wiring plan

Date: 2026-12-12. Author: Claude. Executor: OpenCode (parallel workstreams).
Branch: `feature/bluetooth`. No commit/push unless the user asks.

## 0. Baseline (verified on itel RS4, 2026-12-12)

Works: own SDP over L2CAP, browse-and-filter, mux handshake with a certificate
identity, in-process reconnect, real-daemon restart 5/5 on attempt 1 (40 s gap)
after the link-refresh + `ErrLinkInherited` fail-fast change.

Not done (this plan): shutdown settle, product decision on link refresh, reconnect
policy for the new typed errors, power/sleep recovery, doctor/CLI/IPC surface on
macOS, docs, cleanup of experiment code, acceptance run. Incoming stays
fail-closed (outgoing-only) by decision; do not touch it.

## 1. Decisions (frozen unless the user changes them)

| # | Decision |
|---|---|
| D1 | Link refresh ships as default behaviour of the first dial per address. No config key (AGENTS rule 17). It drops that phone's other profiles once; document it. If the user later wants an opt-out, add `bluetooth.refresh_inherited_link` end to end. |
| D2 | No silent retries inside macbridge. Typed errors surface to the daemon, whose existing backoff owns retrying. |
| D3 | Outgoing-only. Incoming RFCOMM remains disabled (`publish_incoming=false`). |
| D4 | No private IOBluetooth APIs, no idle timers/polling. |
| D5 | LAN stays primary; Bluetooth opt-in and experimental. |

## 2. Workstreams (disjoint file ownership; run A-D in parallel, E last)

### A. Shutdown settle and phone-wedge safety (daemon)
Problem: SIGTERM mid-handshake closes the mux before the phone parses our identity;
Android logs `Bluetooth Server error` and stops accepting ~30 s, so the next start
fails. `docs/MACOS_TESTING.md` claims shutdown settles; verify it is true.
- [ ] `internal/daemon/transport_handshake.go`, `internal/daemon/bluetooth.go`:
  on ctx cancel, links whose handshake is in flight get up to
  `bluetoothHandshakeFailureSettle` (3 s) before `link.Close`; established sessions
  close immediately. Bound by the shutdown budget; no new goroutine without an owner.
- [ ] Test (`internal/daemon/bluetooth_handshake_test.go`): cancel ctx mid-handshake,
  assert close happens no earlier than the settle (fake clock/injected delay) and
  not at all past the shutdown budget.
- [ ] Manual: `kill -TERM` the daemon 1 s after start, wait 5 s, restart; phone
  `BTLinkProvider/Server` has no `Bluetooth Server error`.

### B. Reconnect policy for typed errors (daemon + macbridge)
- [ ] `internal/daemon/bluetooth.go` (`ReconnectBluetoothWithBackoff`): classify
  `macbridge.ErrLinkInherited`/`ErrLinkRefresh` as transient (normal backoff, log at
  debug, no WARN spam); `ErrNotPaired`, `ErrNotPowerOn` as non-retryable until the
  availability handler fires; `ErrAmbiguousService` transient with a log line that
  names both channels (no addresses beyond the existing `address` field).
  Route through typed predicates exported from `internal/bluetooth` (no macbridge
  import in `internal/daemon`; platform stubs for Linux).
- [ ] Rate-limit the "attempt failed" WARN (first failure WARN, rest DEBUG).
- [ ] Table test over every typed error -> action.
- [ ] Do not shorten backoff below the phone's wedge window without evidence; record
  the 4 s first-retry vs ~30 s wedge in `docs/PERFORMANCE.md` as a decision.

### C. Power / sleep / radio-toggle recovery (macbridge)
Known gap: after Mac Bluetooth off/on or sleep/wake the daemon needs a restart.
- [ ] `internal/bluetooth/macbridge/`: register for IOBluetooth power-state change
  (public API only; verify selector in the SDK headers first) and call the manager's
  availability handler on power-on; on power-off mark unavailable and fail pending
  dials with `ErrNotPowerOn`. Reset `linkOwned` on power-off so the next dial refreshes.
- [ ] Unit tests with the existing fakes; no timers.
- [ ] Manual: `blueutil --power 0; sleep 3; blueutil --power 1` with the daemon
  running reconnects without restart (needs phone KDE Connect running).

### D. Surface: doctor, CLI, IPC (additive only)
- [ ] `internal/doctor/doctor.go`: macOS check names `Bluetooth (IOBluetooth)`, reports
  controller power, paired-device count, Bluetooth permission failure text. Update
  `doctor_test.go` stale "not implemented on macOS" strings.
- [ ] `cmd/kcd/cli_bluetooth.go` + `internal/daemon/ipc_routes_bluetooth.go`: `kcd
  bluetooth status` shows transport state, last dial error class, and link ownership
  as optional additive fields; update `docs/IPC_PROTOCOL.md`,
  `docs/schema/ipc.schema.json`, `pkg/client`, shell completions.
- [ ] Tell kcdbar via `bridge.md` (compat note only; no app edits here).

### E. Cleanup, docs, acceptance (primary agent, after A-D)
- [ ] Remove experiment-only code: `hardware_stale_open_darwin_test.go`,
  `run_recovery_ladder.sh` if superseded, `ai_studio_code.txt` stays untracked (user's).
  Keep `TeardownAddress` (now product code): rename file `baseband_teardown_darwin.go`
  header comment, drop "experiment hook" wording.
- [ ] Keep `repro/l2capopen.m` and `HARDWARE_TESTING.md` tables.
- [ ] Docs: `docs/MACOS_TESTING.md` (replace "toggle Bluetooth after restart" with the
  refresh behaviour, profile-drop warning, 40 s wedge rule, KDE Connect restart rule),
  `README.md` Bluetooth rows, `AGENTS.md` Known Gaps (macOS Bluetooth: validated on
  one Android phone for outgoing; list what remains), `docs/ARCHITECTURE.md`,
  `packaging/kcd.example.toml` (no new keys).
- [ ] `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md` final report;
  `handoff.md` next steps.

## 3. Acceptance (hardware, user runs; Linux container cannot)

Itel RS4 with KDE Connect running, no radio cycle between rows:
1. Daemon restart x5 (40 s gap): connects on attempt 1 each time.
2. `kill -TERM` mid-handshake then restart after 5 s: connects, no phone server error.
3. Phone Bluetooth toggle: reconnects in-process after KDE Connect restart.
4. Mac `blueutil --power 0/1` with daemon running: reconnects without restart.
5. Sleep/wake: reconnects without restart.
6. Pair/unpair, one plugin round trip (ping/battery) over Bluetooth with LAN disabled.
7. Repeat 1 with the TECNO and Realme phones; record, do not block on them.

## 4. Verification (executor must run and pass)

```bash
gofmt -l .
go vet ./...
GOOS=linux CGO_ENABLED=0 go vet ./internal/bluetooth/... ./internal/daemon/...
golangci-lint run
CGO_ENABLED=1 go test -p 1 -race -count=1 ./...
CGO_ENABLED=1 go test -tags integration -race -count=1 ./internal/integration/...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/kcd ./cmd/kcd && file bin/kcd
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -o /dev/null ./cmd/kcd
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/kcd
go mod tidy && git diff --exit-code go.mod go.sum
```

## 5. Do not touch
Mux credit window/frame size (4 KiB), read/write deadlines, incoming RFCOMM, the
`BrowseServicesRequest` attributes (0x0001/0x0004), user files
(`ai_studio_code.txt`, screenshot, `kcd logo2.png`, deleted `kcd logo .png`).
Never log certificates or payloads.
