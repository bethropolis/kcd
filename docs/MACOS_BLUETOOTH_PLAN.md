# kcd on macOS: Bug Hunt + Bluetooth Implementation Plan

Scope: the new codebase export (Linux Bluetooth added, macOS Wi-Fi support in place).
Method: static read of `internal/bluetooth`, `internal/daemon`, `internal/config`, `internal/doctor`, `cmd/kcd`, plus the macOS files.
**Not done:** nothing was compiled or run (no Go toolchain/network in my sandbox). Every macOS API name below is a *candidate* to confirm in Phase 0.

---

# PART 1: Bug hunt

## Re-checked from the last review
| Item | Status |
|---|---|
| Scroll event used a variadic C call | Fixed (`CGEventCreateScrollWheelEvent2`) |
| Darwin golden config snapshots | Present (`*.darwin.json`) |
| No network-change watcher on macOS | **Still open**: `discovery/network_other.go` is a `!linux` stub |

## New findings

| ID | Sev | Where | Problem | Fix |
|---|---|---|---|---|
| B1 | **P1** | `bluetooth/profile.go` `Release`, `bluez.go` | After `bluetoothd` restarts, `Release()` sets `available=false` and **nothing re-registers the profile**. Bluetooth stays dead until the daemon restarts. A test (`TestProfileReleaseMarksUnavailable`) locks this in. | Watch `NameOwnerChanged` for `org.bluez`; re-run `Register` with backoff; keep the "unavailable meanwhile" behaviour. |
| B2 | **P1** (macOS) | whole `internal/bluetooth` | The package has **no build tags**. On macOS it compiles the BlueZ/D-Bus code. With `bluetooth.enabled = true` you get a D-Bus "system bus" warning, `kcd doctor` fails with a D-Bus error, and `kcd connect <MAC>` says "not enabled". All misleading. | Build-tag split (Phase 1); until the backend lands, return a clear "Bluetooth is not supported on macOS yet". |
| B3 | P2 | `daemon/transport_handshake.go` `finishConnection` (shared by LAN + BT) | `SetName`, `SetPeerProtocolVersion`, `SetLastSeen` run on an existing (even paired) device **before** the certificate pin check. A peer reusing a paired device's ID with a different cert is rejected, but only after it renamed the device and refreshed `LastSeen` (which also resets the sighting-driven stale window). | Move those three mutations below the fingerprint checks. |
| B4 | P2 | `bluez.go` `Close()` | `UnregisterProfile` uses `obj.Call` with no timeout. A hung `bluetoothd` can stall daemon shutdown. | `CallWithContext` with ~2 s. |
| B5 | P2 | `HandleBluetoothConnection` comment | Authentication relies on BlueZ `RequireAuthentication`. There is **no TLS** on this transport. The macOS backend must enforce the equivalent itself (see design rule S1). | Design requirement, not a Linux bug. |
| B6 | P3 | `AGENTS.md` | Mentions "scan/pair agents" in `internal/bluetooth`; no such files exist. | Fix doc. |
| B7 | P2 (macOS) | `packaging/` | Only systemd units exist; no launchd plist. This matters for Bluetooth because macOS ties Bluetooth permission to the launching app (see risk R1). | Add launchd plist in Phase 6. |

Not audited in depth: `mux.go` internals (I only checked how it uses the raw connection; see below).

## Key finding that makes the port cheap
`Mux` touches the raw connection with **only `Read`, `Write`, `Close`** (no deadlines). So macOS needs one small `net.Conn` adapter; `Mux`, `StreamConn`, `PayloadLink`, the handshake and all daemon logic stay unchanged.

---

# PART 2: Implementation plan

## 1. Goal
KDE Connect over Bluetooth between a Mac and an **Android** phone (outgoing + incoming), same behaviour as Linux:
`prefer = lan|bluetooth|last`, auto-reconnect, `kcd connect <MAC>`, `kcd pair --bluetooth <MAC>`, doctor, KCDBar.
Note: KDE Connect on iOS has no Bluetooth backend, so this is Android-only.

## 2. Architecture

```
Android phone ──RFCOMM (UUID 185f3df4-…)── macOS IOBluetooth
                                              │  delegate callbacks
                                    rfcommConn (net.Conn: Read/Write/Close)
                                              │
                         Mux → StreamConn → transport.Conn → daemon (unchanged)
```

Reuse as-is: `mux.go`, `conn.go`, `payload.go`, `internal/daemon/bluetooth.go`, handshake, config, IPC.
Replace only the **platform backend** (what BlueZ `Profile1` does today).

### The seam (Phase 1 refactor)
Split `Manager` into shared logic + a small platform interface:

```go
// platform.go (no tags)
type platform interface {
    Register(ctx context.Context) error                 // publish service + start listening
    Dial(ctx context.Context, address string) error     // open outgoing RFCOMM; result arrives via m.deliverConn
    Close() error
}
// Manager keeps: links, pending, abandoned, connectLocks, routeLink, newLink, Connect, Available
// Platforms call: m.deliverConn(address string, raw net.Conn)
```

| File | Tag | Content |
|---|---|---|
| `manager.go` | none | `Manager`, `Link`, `routeLink`, `newLink`, connect locks, `NormalizeAddress` |
| `bluez_linux.go` | linux | today's D-Bus code (`Probe`, `profile`, `Register`, `Dial`=ConnectProfile) |
| `fdconn_linux.go` | linux | `FDConn` |
| `iobluetooth_darwin.go` | darwin | the new backend |
| `objc_darwin.go` | darwin | tiny Objective-C runtime wrapper via purego |
| `rfcommconn_darwin.go` | darwin | `net.Conn` adapter (testable with a fake channel) |
| `platform_other.go` | `!linux && !darwin` | returns `ErrUnsupported` |

Keep existing function names used by `bluez_test.go` (`routeLink`, `acquireConnectLock`, …) so those tests keep passing.

## 3. Design rules (do not skip)

| # | Rule |
|---|---|
| S1 | **Authentication:** the transport has no TLS. Only accept/dial **paired** devices (`isPaired`), reject inbound links from unpaired addresses before reading a byte, and require authentication on outgoing opens. Phase 0 must prove an unpaired device cannot open the channel. |
| S2 | Certificate pin checks stay in the shared handshake (also apply fix B3). |
| S3 | `CGO_ENABLED=0` stays. Frameworks are loaded with purego, like `macinput` and the SFTP NetFS code. |
| S4 | No periodic scanning or keepalive timers (`AGENTS.md` rule). Use IOBluetooth **connect/disconnect notifications** and `dev.ReconnectWake()` instead. |
| S5 | Plugins never import plugins; config changes additive. This plan needs **no new config keys** (golden JSON unchanged). `adapter` is ignored on macOS (single controller); warn once if set. |
| S6 | Every failure degrades to "log + LAN continues". |

## 4. macOS backend details (candidates to confirm in Phase 0)

**Frameworks:** `IOBluetooth.framework`, `libobjc`, `CoreFoundation`.

**Address format:** macOS uses `aa-bb-cc-dd-ee-ff`. Keep `AA:BB:…` everywhere else; convert only inside the backend.

**Outgoing dial (`Dial`)**
1. `[IOBluetoothDevice deviceWithAddressString:]`, require `isPaired`.
2. SDP query for the KDE Connect UUID → read the RFCOMM channel ID from the service record.
3. `openRFCOMMChannelAsync:withChannelID:delegate:`; wait for `rfcommChannelOpenComplete:status:`.
4. Wrap the channel in `rfcommConn`, call `m.deliverConn`.

**Incoming**
1. Publish an SDP service record whose ServiceClassIDList contains the 128-bit UUID `185f3df4-3268-4e3f-9fca-d4d5059915bd` and an RFCOMM channel (Android finds the service by UUID).
2. Register for incoming RFCOMM channel-open notifications on that channel.
3. In the callback: check `isPaired` (S1), wrap, `m.deliverConn`.

**Delegate in pure Go:** create an Objective-C class at runtime (`objc_allocateClassPair`, `class_addMethod` with `purego.NewCallback`). Methods needed: `rfcommChannelOpenComplete:status:`, `rfcommChannelData:data:length:`, `rfcommChannelClosed:`, and the SDP-query-complete callback.

**Thread model:** IOBluetooth delivers callbacks on a CFRunLoop. Run one dedicated locked OS thread (`runtime.LockOSThread` + `CFRunLoopRun`). Post every IOBluetooth call to it through a run-loop source; never call IOBluetooth from arbitrary goroutines.

**`rfcommConn`**
- `Read`: bounded queue filled by the data callback (cap ~1 MiB; the mux window already limits in-flight data, so overflow = close link).
- `Write`: chunk to the channel MTU, `writeSync:length:`. Do not assume the 4 KiB mux frame fits one write.
- `Close`: close the channel; close the baseband connection only if we opened it.
- Deadlines: not needed by `Mux`; implement as no-op with a clear comment, or simple timers.

**Lifecycle**
- Bluetooth off/on and sleep/wake: observe host controller power state; `Available()=false` while off; re-publish SDP + re-register on power-on/wake (same logic should also fix B1 on Linux).
- Device connected notification → `ReconnectWake()` so reconnect is instant without polling.

**Probe/doctor (macOS):** controller powered?, permission result of the first call, number of paired devices.

## 5. Phases

Stop and report after each phase. Each phase must leave `go build ./...` green for linux **and** `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...`.

### Phase 0: Spike (throwaway, not committed)
A standalone Go program (own directory) answering:

| # | Question | Pass |
|---|---|---|
| 1 | Can purego create the delegate class and receive callbacks on the run-loop thread? | callbacks fire, no crash |
| 2 | List paired devices with name + address | matches System Settings |
| 3 | **Permission:** run from Terminal, from launchd, and from inside an `.app` bundle. Which one prompts / crashes / silently fails? | pick the supported launch method |
| 4 | Outgoing: open RFCOMM to the phone's KDE Connect service, exchange bytes | echo works |
| 5 | Incoming: phone connects to the Mac | callback fires |
| 6 | **S1:** an unpaired device cannot open our channel | refused, or we can detect and drop |
| 7 | MTU + sustained throughput (large write) | numbers recorded |
| 8 | Sleep/wake and Bluetooth off/on | service recovers or we know the trigger |

**Go/no-go:** if #1 or #3 fails, switch to Fallback B (below).

### Phase 1: Refactor, no behaviour change
- Build-tag split from section 2; `platform_other.go` and a darwin stub return `ErrUnsupported`.
- Fixes: **B2**, **B3**, **B4**.
- Acceptance: all existing Linux Bluetooth + daemon tests pass; doctor on macOS says "not supported yet".

### Phase 2: Objective-C bridge
`objc_darwin.go`: class/selector lookup, typed `objc_msgSend` wrappers, delegate creation, run-loop thread + job queue. Unit-test what is pure Go (queueing, address conversion).

### Phase 3: Outgoing link
`rfcommconn_darwin.go` + `Dial`. Acceptance: `kcd connect AA:BB:…` and `kcd pair --bluetooth AA:BB:…` work against a real Android phone; ping and notifications flow over Bluetooth.

### Phase 4: Incoming link
SDP publish + incoming notification + S1 check. Acceptance: phone-initiated connection pairs and reconnects; unpaired attempts are dropped (log line).

### Phase 5: Resilience
Power/wake handling, connect-notification wake, re-registration. Apply the same re-register logic to BlueZ (**B1**). Acceptance: toggle Bluetooth, sleep the Mac, walk the phone out of range and back; session returns without restarting kcd.

### Phase 6: Product integration
- `doctor`: rename check to "Bluetooth", macOS probe.
- `kcd bluetooth list`: paired devices (name, address, connected). Handy because users otherwise need the MAC from System Settings. IPC route is additive; Linux can return BlueZ devices.
- KCDBar: show transport (Wi-Fi/Bluetooth) per device; a "Bluetooth" toggle only if it maps to `bluetooth.enabled`.
- Docs: `README.md` (macOS pairing steps, permission), `AGENTS.md`, `kcd.example.toml` comments ("requires BlueZ" → "BlueZ on Linux, IOBluetooth on macOS").
- `packaging/launchd/` plist, shaped by the Phase 0 permission result.

### Phase 7: Tests
- Fake `platform` for daemon tests (the existing `bluetoothReady` hook already helps).
- `rfcommConn` tests with a fake channel: partial writes, MTU chunking, close during read, queue overflow.
- `go test -race ./internal/bluetooth/...` on both OSes.
- Extend `bench_test.go` coverage if throughput numbers from Phase 0 matter.

## 6. Manual test matrix

| Case | Expect |
|---|---|
| Fresh pair via System Settings, then `kcd pair --bluetooth` | pairs, identity cert pinned |
| Phone dials Mac | link comes up, no duplicate session |
| Both dial at once | one session (existing simultaneous-dial handling) |
| Wi-Fi off, `prefer=lan` | falls back after `lan_fallback_after` |
| Wi-Fi back | LAN probe replaces Bluetooth |
| Mac sleep/wake, Bluetooth toggle | recovers |
| Phone unpaired on one side only | clear error, no crash |
| Large file over Bluetooth | works; SFTP stays unsupported (as on Linux) |
| Unpaired third device | rejected (S1) |

## 7. Risks

| ID | Risk | Mitigation |
|---|---|---|
| R1 | **Permission:** macOS ties Bluetooth access to the launching app and its `Info.plist` (usage string). A bare launchd daemon may be denied or killed. | Phase 0 #3. Likely answer: run the daemon from inside `KCDBar.app` (it already has an `Info.plist`), keep headless use as best effort. |
| R2 | purego callbacks from foreign threads / runtime class creation | Phase 0 #1; Fallback B |
| R3 | Throughput/MTU much lower than Linux | measure early; document; LAN stays preferred |
| R4 | IOBluetooth API deprecations on newer macOS | pin tested OS versions in README; keep the backend small and isolated |
| R5 | S1 cannot be enforced | do not ship incoming; keep outgoing-only |

## 8. Fallback B: helper process
If purego cannot do it: a small Swift/Objective-C helper (`kcd-btd`, built in CI, ad-hoc signed, bundled in `KCDBar.app`) owns IOBluetooth and exposes a Unix socket carrying the raw RFCOMM bytes. The Go side becomes a platform that dials that socket; `rfcommConn` becomes a plain socket. Everything above Phase 3 is unchanged. Cost: second binary to sign and ship.

## 9. Codex prompt (paste per phase)

```text
Read internal/bluetooth, internal/daemon/bluetooth.go, internal/daemon/transport_handshake.go
and AGENTS.md first. Work on ONE phase of MACOS_BLUETOOTH_PLAN.md at a time and stop after it.

Rules:
- CGO_ENABLED=0 only; load macOS frameworks with purego like internal/macinput.
- Keep Mux, StreamConn, PayloadLink, handshake and daemon logic unchanged unless the phase says so.
- Keep existing test names/functions working (routeLink, acquireConnectLock, ...).
- Additive config/IPC changes only; no new config keys in this plan.
- No periodic scans or keepalive timers.
- Never accept or dial an unpaired device (rule S1).
- Every phase must pass: go build ./... and GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
  and go vet for both, plus go test -race ./internal/bluetooth/... where it can run.

Start with Phase <N>. At the end report: files changed, tests run, what you could not
verify on real hardware, and any macOS API name that turned out different from the plan.
```

## 10. Suggested order of work
`Phase 0 → 1 → 2 → 3` gives a usable outgoing-only Bluetooth early. Do 4–7 after real-phone results from 3.
