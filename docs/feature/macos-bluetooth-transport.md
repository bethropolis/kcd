# macOS Bluetooth transport: OpenCode implementation brief

Status: ready for phased implementation, starting with the feasibility spike.
Owner: OpenCode in `faw7an/kcd` (daemon repository). Codex prepared this plan and must not implement daemon code unless the user explicitly asks.
Source review: `docs/MACOS_BLUETOOTH_PLAN.md`, current checkout `main` at `6b5bdc3`.

## Goal

Add KDE Connect Bluetooth RFCOMM transport on macOS for Android phones while retaining Linux BlueZ support and all existing LAN behavior. Reuse the existing KDE Connect RFCOMM multiplexing, payload, identity, registry, and reconnect layers. macOS support must remain usable with `CGO_ENABLED=0`; do not add mandatory config keys. Never accept or dial a device that is not bonded in macOS Bluetooth settings, and continue to authenticate KDE Connect peers by device ID and pinned certificate fingerprint.

The design is high risk because IOBluetooth is an Objective-C API and macOS may constrain Bluetooth permission by process/bundle identity. Do not start the production backend until Phase 0 proves the API, permission, and inbound trust assumptions.

## Current checkout facts to use

The parent plan was a static audit; verify each item against the current code before changing it. In this checkout:

- `internal/bluetooth/bluez.go`, `profile.go`, and `fdconn.go` have no OS build constraints. The package directly opens the BlueZ system bus on every OS.
- `internal/doctor/doctor.go:checkBluetooth` always calls `bluetooth.Probe` when Bluetooth is enabled and labels the result `Bluetooth (BlueZ)`, including on macOS.
- `internal/bluetooth/profile.go:Release` marks `Manager.available=false` and clears connections. There is no BlueZ owner-change watcher/re-registration path in `bluez.go`.
- `internal/bluetooth/bluez.go:Manager.Close` uses `obj.Call(...UnregisterProfile...)` with no deadline.
- `internal/daemon/transport_handshake.go:finishConnection` mutates/creates the registry device and updates name, protocol version, and `LastSeen` before checking an existing pinned certificate fingerprint. A rejected certificate can therefore still alter persisted peer metadata.
- `internal/discovery/network_other.go` is a no-op for macOS. Network-change-driven immediate reconnect is not implemented there.
- `AGENTS.md`'s package map claims there are “scan/pair agents”; no such files exist in `internal/bluetooth`.
- There is no `packaging/launchd/` service definition. Do not add one until Phase 0 has established a supported launch context for Bluetooth permission.
- Existing Bluetooth config defaults to disabled and `prefer = "lan"`; preserve those defaults and the existing config schema unless an unavoidable, separately approved change is demonstrated.

Keep these known findings explicit in the implementation report; do not repeat the old plan's statement that B3 is merely a future concern after it has been fixed.

## Architecture boundary

Keep shared protocol and transport logic in Go. Keep the platform code behind an internal platform interface. Linux owns the BlueZ implementation; macOS owns the IOBluetooth implementation; other platforms return a typed unsupported error. The shared manager owns link lifecycle, address normalization, pending connects, mux/link creation, and callback delivery.

Do not move the mux, stream connection, payload link, pairing state machine, or certificate validation into Objective-C. Do not make plugins import one another. Keep the public constructors and the functions used by existing tests source-compatible where practical (`NewManager`, `Probe`, `Register`, `Connect`, `Available`, address normalization, `routeLink`, and connect-lock behavior). If a platform interface changes these APIs, document the compatibility reason and update all callers in the same phase.

## Security and behavior requirements

1. **OS bond gate:** outgoing opens require the local OS to report the remote Bluetooth device bonded. Incoming connection callbacks must expose the remote address and allow the backend to confirm it is bonded before a byte is passed to the shared handshake. If the API cannot enforce this, do not ship incoming connections; keep the implementation outgoing-only and report why.
2. **KDE Connect identity:** Bluetooth has no TLS. Carry the existing public certificate in the identity packet. Validate protocol version, device ID, expected target, certificate validity, certificate CN, and the pinned fingerprint for already-paired KCD devices. Never trust an address or identity field just because macOS reports an OS bond.
3. **No pre-auth mutation:** for a known peer, validate the pinned fingerprint before changing name, protocol version, `LastSeen`, transport/address fields, capabilities, or saved state. A bad peer certificate must leave the registry and persistence state unchanged. Preserve valid first-pair behavior after the pairing state machine explicitly authorizes it.
4. **No polling:** use BlueZ D-Bus owner signals and macOS controller/device notifications plus `ReconnectWake`; do not add recurring scans, keepalive loops, or polling timers.
5. **LAN fallback:** any missing framework, permission denial, controller-off state, or backend failure must leave LAN operational and produce a clear, platform-appropriate diagnostic.
6. **Payload safety:** retain existing mux payload size caps, stream behavior, single device writer, packet ownership, and SFTP-over-Bluetooth rejection.
7. **No system security changes:** do not lower macOS security settings or request elevated privileges to make Bluetooth work.

## Phased execution and stop gates

OpenCode works one phase at a time. At each gate, write the result in `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md`, update unresolved findings in the existing issue report if appropriate, and stop for review. Never claim hardware, permission-prompt, sleep/wake, or Android testing unless it actually ran.

### Phase 0 — feasibility spike (start here; throwaway only)

Use the spike in the parent plan as a checklist, but deliver an evidence-backed decision table. No production source changes and no new runtime dependencies in this phase.

- Establish local baseline: `go test ./...`, `go vet ./...`, `golangci-lint run`, and both Linux and Darwin `CGO_ENABLED=0` builds. Record toolchain/OS and failures.
- Test loading `IOBluetooth.framework`, `CoreFoundation`, and Objective-C runtime symbols through the project's intended purego approach. Prove delegate callbacks execute safely on a dedicated run-loop thread; include callback lifetime/threading notes and a minimal repeatable spike source or exact commands/results.
- List paired devices and confirm address/name against System Settings.
- Test permission from Terminal, a launchd-launched process, and a minimal app-bundle process. Record prompts, denial behavior, crash behavior, and required bundle usage strings/entitlements. Do not infer permission behavior from API documentation alone.
- Open outgoing RFCOMM to a real Android KDE Connect device and exchange bytes. Record service UUID/channel discovery, MTU, partial writes, and sustained throughput.
- Determine whether incoming callbacks identify the remote address early enough to enforce the OS bond gate before accepting bytes. This is a hard go/no-go for incoming support.
- Test Bluetooth power toggle and sleep/wake notifications; identify a reliable event source without polling.

**Gate:** if purego callback safety, usable permission context, outgoing RFCOMM, or incoming bond enforcement cannot be demonstrated, stop and recommend a specific alternative. For an incoming-only failure, propose outgoing-only support with a clear scope adjustment. If purego fails, evaluate the helper-process fallback in the parent plan; do not build it without a written comparison and user review.

### Phase 1 — security and Linux lifecycle defects

Implement independently of macOS so the security fix is not delayed by the IOBluetooth spike.

- Reorder `finishConnection` so peer certificate/fingerprint and state policy are checked before any existing device mutation. Avoid adding a new device to the registry until its certificate and identity are structurally valid. Preserve initial pairing semantics and ensure pending pairing records behave as before.
- Add a regression test that snapshots a known device's name, protocol version, `LastSeen`, transport/address, certificate pin, and persisted representation, presents an identity with a wrong certificate, and proves none changed.
- Bound `UnregisterProfile` in `Manager.Close` with a short context/deadline; shutdown must proceed if BlueZ is hung or gone.
- Add BlueZ owner-change monitoring. On `org.bluez` loss, mark transport unavailable, close or invalidate links/pending connects, and keep LAN alive. On owner return, re-export/re-register exactly once with bounded backoff and cancellation. Avoid duplicate exported objects, leaked signal subscriptions, and retries after `Close`.
- Add fakeable/unit-testable lifecycle seams for owner loss/return, registration failure/retry, concurrent close/release, and profile availability. Avoid requiring a live system bus in unit tests.
- Correct the false `scan/pair agents` package-map claim in `AGENTS.md`.

**Gate:** Linux full tests, race tests for `internal/bluetooth` and `internal/daemon`, `go vet`, lint, and Linux/Darwin static builds pass. Rejected peer identity leaves state byte-for-byte unchanged. Shutdown/re-register tests pass without a real BlueZ daemon.

### Phase 2 — platform split with macOS unsupported stub

Before the IOBluetooth implementation, make every OS compile against a stable seam.

- Split BlueZ-only code into Linux-constrained files. Keep mux, links, shared manager behavior, address helpers, and payload code platform-neutral where they do not import Linux/DBus APIs.
- Define a narrow platform interface for registering/listening, dialing, and closing; platform callbacks deliver a raw `net.Conn` plus normalized address and inbound/outbound metadata to shared code.
- Provide a macOS stub that returns a typed `ErrUnsupported` until the backend is implemented, and an unsupported-platform stub for other OSes.
- Keep `Probe` available cross-platform: on macOS report “Bluetooth transport is not implemented yet” rather than a misleading system-bus/BlueZ error. `kcd doctor` must name the active backend and make the disabled/unsupported state clear without breaking LAN startup.
- Keep existing public call sites working or update them coherently across `internal/doctor`, daemon startup, CLI, tests, and config. No dead config or advertised capability.
- Do not change config defaults or add macOS-only config keys. `adapter` must be handled explicitly on macOS (warn once if ignored, or demonstrate a meaningful mapping).

**Gate:** `go test ./...`, `go vet ./...`, lint, and `CGO_ENABLED=0 go build ./...` on Linux and `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` pass. On macOS, doctor reports unsupported clearly and normal LAN operation is unchanged.

### Phase 3 — Objective-C / CoreFoundation bridge

Only proceed after Phase 0 is a go.

- Implement the smallest typed purego wrapper needed for class/selector lookup, Objective-C calls, callback creation, and a dedicated locked OS thread running a CFRunLoop.
- Marshal all IOBluetooth calls onto that thread using a run-loop source/job queue. Define shutdown ordering and callback ownership so no Go callback fires after release.
- Keep raw Objective-C pointers private to the Darwin files; do not expose them through the shared platform interface.
- Unit-test address conversion, queued-call cancellation, callback close races, and lifecycle with fakes. Build with `CGO_ENABLED=0`.

**Gate:** Darwin static build and race-enabled pure-Go tests pass; spike callback/thread tests remain stable over repeated runs. OpenCode documents every API that differs from the candidate names in the parent plan.

### Phase 4 — outgoing RFCOMM

- Enumerate/resolve the paired device, validate canonical colon-separated address, check bond status, query KDE Connect's service UUID, and discover its RFCOMM channel from SDP.
- Open RFCOMM asynchronously; wait with context cancellation and a bounded timeout. Convert macOS address format only inside the Darwin backend.
- Implement `rfcommConn` with a bounded inbound queue, close-on-overflow, correct EOF/error behavior, MTU-sized writes, partial-write handling, and close semantics. Deadlines must either be honored or explicitly documented as safely unsupported; the mux must not hang forever on a wedged radio.
- Deliver the raw connection to shared `Manager` code and reuse `Mux`, `StreamConn`, `PayloadLink`, and `HandleBluetoothConnection`.
- Confirm `kcd connect --bluetooth <MAC>` and `kcd pair --bluetooth <MAC>` against a real Android device; verify cert pin and ping/notification flow. Do not claim the physical test from a simulator.

**Gate:** fake-channel tests for partial reads/writes, MTU chunking, close during read/write, queue overflow, context timeout, and no goroutine leaks; Darwin CGO-disabled build; physical Android outgoing test. LAN and Linux tests remain green.

### Phase 5 — incoming RFCOMM and trust gate

Only implement incoming support if Phase 0 proved the address/bond gate.

- Publish the KDE Connect SDP record and register incoming channel notifications.
- Before delivering a connection, obtain the sender address, verify macOS reports the device bonded, and reject/drop an unbonded sender without reading identity bytes.
- For already paired KCD devices, ensure the incoming Bluetooth address corresponds to the stored device and then enforce the certificate fingerprint in shared handshake. Unknown KCD devices may only proceed through the existing explicit pairing state machine; they must not receive plugin traffic before pairing.
- Add tests for unbonded drop, wrong address, wrong device ID, wrong cert pin, valid paired inbound, simultaneous dials, and cleanup after callback cancellation.

**Gate:** physical Android phone-initiated connection and explicit unbonded-device rejection evidence. If the gate cannot be met, ship outgoing-only and document the limitation.

### Phase 6 — recovery and platform behavior

- Observe Bluetooth power/controller and system sleep/wake events; mark `Available` accurately, re-publish the SDP service after power-on/wake, and wake per-device reconnect loops with `ReconnectWake`.
- Verify LAN remains preferred by default, a working Bluetooth link is preserved/replaced according to `prefer`, and Wi-Fi return probes do not introduce polling.
- Verify no timer runs while idle. Timer-based connect/shutdown timeouts are allowed only when bounded to an active operation.
- Complete actual macOS recovery checks: Bluetooth off/on, sleep/wake, phone out-of-range/return, daemon stop/restart. Record macOS version and hardware.

**Gate:** no daemon restart required for supported recovery scenarios; Linux BlueZ restart recovery also passes; no regressions in reconnect or broadcast ownership tests.

### Phase 7 — product integration and packaging

Keep optional UI and convenience work after transport stability.

- Improve `kcd doctor` to show platform, backend, controller/power, permission, and paired-device facts with actionable but non-sensitive text.
- Consider `kcd bluetooth list` only if users cannot discover a usable address otherwise. Specify whether results come from OS pairing, KCD pairing, or both. If it needs IPC, add an additive command/response, update schema/docs/client/CLI together, and never expose certificate or message secrets.
- Add launchd packaging only after Phase 0 proves the supported launch context. If Bluetooth permission needs an app bundle, make clear how standalone daemon users launch it; do not silently make KCDBar required or bundle/manage the daemon.
- If KCDBar needs transport status or a Bluetooth toggle, create a separate implementation brief in `faw7an/kcdbar`, read its `AGENTS.md`, `handoff.md`, and `bridge.md`, and coordinate the IPC contract. Keep bar UI changes out of this daemon repository.
- Update README, `AGENTS.md`, `packaging/kcd.example.toml`, macOS support/testing docs, troubleshooting, and protocol/support matrices. Say Android-only if that remains the supported peer scope. Explain OS bonding versus KDE Connect pairing.

**Gate:** both repositories' tests/builds pass if KCDBar changes; install/run verification through the supported macOS launcher; docs match actual permission and pairing behavior.

## Required validation and reporting

For every committed phase run the relevant subset of:

- `go test ./...`
- `go test -race ./internal/bluetooth/... ./internal/daemon/...`
- `go test -tags integration -race ./internal/integration/...`
- `go vet ./...`
- `golangci-lint run`
- `CGO_ENABLED=0 go build ./...`
- `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...`
- `GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...`

Run checks that apply to the phase and report exactly which ran. Before changing golden files, prove there is an intentional config-shape change; this design currently promises no new config keys. Record native macOS/Android tests separately from Linux checks. Do not stage the user's unrelated logo deletion or untracked screenshots/artwork.

## OpenCode first task

Read `AGENTS.md`, `handoff.md`, the newest entry in `bridge.md`, this brief, and `docs/MACOS_BLUETOOTH_PLAN.md`. Start **Phase 0 only**. The current daemon repo is `faw7an/kcd`; KCDBar is a separate repo. Return the evidence and go/no-go recommendation in the review report and bridge. Do not modify production Go code during the spike. After the go/no-go report, stop for review before Phase 1.
