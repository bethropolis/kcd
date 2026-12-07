# macOS Bluetooth transport — Phase 5 incoming RFCOMM and OS bond gate

Status: implementation plan only. **Not authorized to implement until Phase 0
question 6 has native macOS evidence** (see [Hard gate](#2-hard-gate-read-this-first)).
Phase 5 also requires Phase 3 (Objective-C/run-loop bridge) and Phase 4
(outgoing RFCOMM and `rfcommConn`) to be present.

Date: 2026-12-07
Owner: OpenCode (`faw7an/kcd`)
Brief: [`docs/feature/macos-bluetooth-transport.md`](../../feature/macos-bluetooth-transport.md) — Phase 5, security requirements 1 and 2
Parent plan: [`docs/MACOS_BLUETOOTH_PLAN.md`](../../MACOS_BLUETOOTH_PLAN.md) — design rule S1, risk R5
Prior report: [`IMPLEMENTATION.md`](IMPLEMENTATION.md)

This file is a planning artifact. No production file, test, config, or packaging
file was changed to produce it. Every macOS API named here is an **unverified
candidate**; none was called, compiled against a macOS SDK, or tested on Apple
hardware. The analysis below was performed in a Linux container against the
current checkout.

---

## 1. Scope and acceptance criteria

Phase 5 adds the macOS inbound path for the KDE Connect RFCOMM transport and the
OS-bond trust gate that must run before the shared handshake sees any bytes.

In scope:

- Publish the KDE Connect SDP service record and register for incoming RFCOMM
  channel-open notifications.
- Resolve the remote device/address from the opened channel, check the OS bond,
  and close/drop unbonded senders before constructing a link.
- Map the address to a stored KCD device and enforce the existing certificate CN
  and pinned-fingerprint policy in the shared handshake.
- Keep unknown KCD devices on the explicit pairing path only.
- Clean up channels, notifications, SDP records, delegates, and goroutines
  without duplicate links or leaked callbacks.
- Test the policy and daemon binding on Linux with fakes; leave only genuinely
  macOS/phone-dependent checks for the user.

Out of scope for Phase 5:

- Outgoing dialing (Phase 4), power/sleep/wake recovery (Phase 6), product docs
  and launchd packaging (Phase 7).
- Any new config key, IPC command, capability, or advertised feature. This phase
  must not add dead config or a toggle that pretends to control incoming support.
- TLS on Bluetooth. Bluetooth remains certificate-in-identity over an OS-bonded
  RFCOMM link; SFTP remains unsupported over RFCOMM.

Acceptance for the phase:

1. A bonded, paired Android phone can initiate the connection; the link reaches
   the shared `Mux`/handshake only after the bond check, and certificate pinning
   still authenticates the KCD device.
2. An OS-unbonded sender is closed before any Go read of the channel; no KCD
   device is created or mutated.
3. A bonded sender whose KCD identity is wrong (wrong address binding, wrong
   device ID, or wrong certificate) is rejected with no state mutation.
4. Simultaneous dials and duplicate channel deliveries produce exactly one live
   session.
5. Shutdown and callback cancellation leave no registered notification, SDP
   record, channel, blocked reader, or post-release callback.
6. The evidence required by the hard gate exists. If it does not, the phase
   ships outgoing-only and says so.

---

## 2. Hard gate (read this first)

### 2.1 Decision rule

The gate is not "does `isPaired` exist". It is:

> **Can the macOS incoming path establish the remote address and a positive OS
> bond state, and close the channel on failure, before any byte is read into the
> shared `Mux` or handshake?**

The brief is stricter than "drop it later": Phase 0 question 6 says incoming
support is a hard go/no-go. If the answer is no, or if the answer is not proven
on hardware, incoming support does not ship. Do not infer the answer from API
documentation, and do not ship inbound support "behind" a runtime check that
might run after data.

Note that the gate must be in the platform backend, not in
`internal/daemon/bluetooth.go`. `Manager.deliverConn` → `Manager.newLink` calls
`NewMux`, whose constructor starts a reader goroutine and reads frames before
`HandleBluetoothConnection` ever runs (`internal/bluetooth/manager.go:417-456`,
`internal/bluetooth/mux.go:145-173`). A check in `handleBluetoothLink` is
therefore too late: the mux has already consumed bytes.

Queued bytes that macOS accepted into its own RFCOMM buffers before the
notification are not a gate failure by themselves, provided Go never reads them
and the channel is closed. The failure condition is that Go reads a byte before
the bond decision.

### 2.2 Evidence required

Record all of the following in `IMPLEMENTATION.md` and `bridge.md` before
starting production implementation:

| # | Evidence | Pass condition |
|---|---|---|
| E1 | Callback order for a bonded phone: incoming notification, bond check, delegate attach, first data | Bond check runs before the first data callback reaches Go |
| E2 | Pointer/object exposed by the incoming notification | It yields an `IOBluetoothRFCOMMChannel` whose device and address are available synchronously |
| E3 | `isPaired` result at notification time for a bonded device | Consistently true, or a deterministic fallback (paired-device list membership) exists |
| E4 | Unbonded Android attempt against the published service | macOS refuses before the callback, **or** the callback fires and kcd closes before reading; no identity byte reaches Go |
| E5 | Removal of the OS bond in System Settings, then a phone-initiated attempt | Refused or dropped with the same rules as E4 |
| E6 | Does an outgoing open also cause an incoming notification for the same address? | Recorded, so duplicate suppression can be designed from fact |

If E1, E2, or E3 fails, stop and take the outgoing-only fallback. If E4/E5 is
inconclusive, stop: "probably refused" is not evidence.

### 2.3 Outgoing-only fallback

If the gate fails, Phase 5 does not publish SDP and does not register incoming
channel-open notifications. The macOS backend remains exactly as Phase 4 left
it:

- `Register` succeeds without advertising the KDE Connect service.
- `IOBluetoothRegisterForChannelOpenNotifications` is never called.
- All links are macOS-initiated (`Dial`), which already checks `isPaired`
  before opening (Phase 4, design rule S1).
- `kcd connect --bluetooth`, manual pairing by dialing, auto-reconnect, and
  `StartBluetoothReconnects` continue to work.
- Android-initiated reconnects are not accepted; a Mac restart or phone-side
  reconnect must be triggered by the Mac dialing. Document that limitation in
  `docs/MACOS_SUPPORT.md` and the `[bluetooth]` comment in
  `packaging/kcd.example.toml`.
- Do not add a config key for "incoming enabled". The capability is a
  code-level outcome, and a toggle that silently does nothing would violate
  `AGENTS.md` rule 17.

The outgoing-only outcome is a legitimate delivery of the phase; claiming
incoming support without E1–E5 is not.

---

## 3. Verified checkout facts that shape the design

These were re-read in this checkout. They are facts, not plan assumptions.

| Fact | Evidence | Consequence for Phase 5 |
|---|---|---|
| The platform seam is `Export` / `Register` / `Unregister` / `Unexport` / `WatchOwner` / `Dial` / `Close`; raw links arrive through `deliverConn(address, raw, incoming)` | `internal/bluetooth/platform.go:20-39` | SDP publication belongs in `Register`, notification cancellation in `Unregister`/`Unexport`; the gate must run before calling `deliverConn`. |
| macOS is still a typed unsupported stub | `internal/bluetooth/platform_darwin.go:17-44` | Phase 5 replaces the stub only after Phase 3/4 exist. |
| `handleBluetoothLink` ignores `link.Incoming` and calls the handshake with `expectedPeerID == ""` | `internal/daemon/bluetooth.go:122-131` | Phase 5 must derive the expected device from the address and pass it; otherwise an address cannot be bound to an identity before pinning. |
| `finishConnection` validates the live certificate and pin **before** mutating the device | `internal/daemon/transport_handshake.go:189-235` | Phase 1's no-pre-auth-mutation guarantee is the base to extend. |
| There is no Bluetooth address-binding check anywhere | `internal/daemon/transport_handshake.go:176-235`; only `Device.Connect` learns the address at `internal/device/device_session.go:66-68` | A paired device with stored address A can currently be rebound to address B by a valid cert/pin. Phase 5 must reject that before mutation. |
| `Manager.deliverConn` demotes a delivery to "outbound" when a pending dial owns the address, and `routeLink` replaces an existing link | `internal/bluetooth/manager.go:320-415` | The existing simultaneous-dial logic helps, but a second channel delivered after pending is gone can replace a healthy link. Selection/duplication belongs in the Darwin backend, because `TestRouteLinkReplacesStaleInbound` explicitly preserves replacement semantics. |
| `NewMux` reads and writes the mux preamble immediately | `internal/bluetooth/mux.go:145-173` | Reinforces that the gate must precede `newLink`. |
| Unpaired devices may only send/receive `kdeconnect.pair` | `internal/device/io.go:86-99` and `:154-156` | The "explicit pairing path only" requirement is already enforced for payload traffic; Phase 5 must not open a bypass. |
| Inbound address is learned only when a session installs: `d.bluetoothAddress = bluetoothAddress` | `internal/device/device_session.go:64-68` | A first valid inbound link learns the address after authentication; later links must match it. |
| No macOS SDP/notification/backend code exists | `internal/bluetooth/` file list | All candidate API names below are unverified. |

Checkout state when this plan was written: Phase 1 is committed (`1e8d621`);
Phase 2 files, including the platform split and the Darwin stub, are present in
the working tree. Phase 3 and Phase 4 are not present. Do not build Phase 5 on
top of an unmerged Phase 3/4 branch without rebasing first.

---

## 4. Inbound path design

### 4.1 End-to-end order

```text
macOS RFCOMM incoming channel
  → IOBluetooth channel-open notification (run-loop thread)
  → resolve [channel getDevice] → [device addressString]
  → normalize to AA:BB:CC:DD:EE:FF
  → check closed flag
  → check OS bond ([device isPaired], fallback paired-device membership)
      ├─ not bonded / nil device / invalid address → close channel, log, return
      └─ bonded
  → claim address in the backend's single-live-channel registry
      ├─ a different live channel already owns it → close the new channel, return
      └─ claimed
  → attach delegate, wrap channel in rfcommConn
  → Manager.deliverConn(address, raw, incoming=true)
  → settle delay → NewMux/NewStreamConn
  → daemon handleBluetoothLink
  → map address → stored KCD device (ambiguity is fatal)
  → HandleBluetoothConnection(expectedPeerID, manual=false)
  → identity + certificate + pin checks
  → finishConnection: Bluetooth address-binding check, then existing auth policy
  → device.Connect / plugins / normal packet flow
```

The `incoming` flag should come from `[channel isIncoming]` when available, not
be hard-coded. The manager still treats a delivery as outbound when a pending
dial owns the address; that existing rule remains authoritative for
simultaneous dials.

### 4.2 Publish and register

Suggested startup sequence inside the Darwin `platform.Register`:

1. Check the controller is powered. If it is off, fail `Register` with a clear
   diagnostic so LAN continues; do not publish a dead service.
2. Build the KDE Connect RFCOMM SDP dictionary (service class UUID, RFCOMM
   protocol descriptor, browse group, service name).
3. Add the service and obtain both the assigned RFCOMM channel ID and the SDP
   record handle.
4. Register the incoming channel-open notification for that channel ID, incoming
   direction only.
5. Mark the backend registered and return nil.

This mapping fits the existing seam:

- `Export(*profile)` on macOS is a no-op: the shared `profile` type exists for
  the BlueZ D-Bus object, not for IOBluetooth. Do not teach shared code about
  SDP.
- `Register(ctx)` performs steps 1–5.
- `Unregister(ctx)` cancels the notification exactly once.
- `Unexport()` removes the SDP record exactly once.
- `Close()` stops accepting work, releases the delegate/run-loop objects, and
  joins the backend's goroutines. `Manager.Close` already calls `Unregister`,
  then `Unexport`, then `Close` (`internal/bluetooth/manager.go:192-208`), so
  the order is compatible.

Rollback: if step 3 succeeds and step 4 fails, remove the SDP record before
returning the error. If any step is retried, remove the previous record and
notification first; never leak a second advertised service or a second
notification.

Availability: set `registered` only after both publication and notification
registration succeed. `Manager.registerProfile` only marks the transport
available when `platform.Register` returns nil, so a partial registration must
report failure.

### 4.3 Accept path

After the bond check succeeds and the single-channel claim is taken:

1. Set the channel delegate on the run-loop thread.
2. Mark the gate evaluated **before** any read/async-read call.
3. Wrap the channel in the Phase 4 `rfcommConn` (bounded queue, close on
   overflow, MTU-sized writes).
4. Deliver to the shared manager with the normalized address and `incoming`.
5. Release the channel claim when the `rfcommConn` closes or
   `rfcommChannelClosed:` fires for the winning channel.

Do not call any shared mux/handshake code from the notification callback. The
callback must return quickly; delivery may be handed to a bounded job or a
goroutine with an owner and exit, as Phase 3 established for the run loop.

### 4.4 Reject path

For an unbonded sender, a nil device, an invalid address, a closed backend, or a
lost claim:

- close the `IOBluetoothRFCOMMChannel` immediately;
- never attach a delegate, never start a read, never create a `rfcommConn`, and
  never call `deliverConn`;
- do not create, rename, or touch a registry device;
- log at `Debug`/`Info` with the address and a reason. Rate-limit by address if
  a sender can retry rapidly; the log must not include certificate material.

Proposed distinct error values/strings for policy tests (these are literal
strings worth matching in tests):

- `bluetooth: incoming channel from unbonded device <addr>`
- `bluetooth: incoming channel has no device/address`
- `bluetooth: incoming address <addr> already has a live channel`
- `bluetooth: incoming address <addr> is ambiguous for device lookup`

### 4.5 Threading and callback ownership

Phase 3 owns the dedicated locked OS thread and CFRunLoop. Phase 5 must keep
that contract:

- Every IOBluetooth object is created, queried, delegated, and released on that
  thread. Do not call `isPaired`, `getDevice`, `setDelegate:`, or `closeChannel`
  from an arbitrary goroutine.
- The incoming notification callback is an Objective-C callback with a Go
  function pointer created by the Phase 3 bridge. It may run on the run-loop
  thread only. Do not allocate a new run loop or dispatch queue per channel.
- Keep the delegate and the `IOBluetoothUserNotification` strongly referenced by
  the Go backend for as long as the notification/channel is live. Releasing them
  early is a use-after-free risk.
- No callback may touch the backend after `Close` has marked it closed. The
  first action in every incoming/data/closed callback is the closed check.

---

## 5. Candidate macOS API surface (all unverified)

Every name in this section is a **candidate** to confirm in Phase 0/Phase 5
native runs. Record the exact selector, signature, return type, and return code
that worked. If a name differs, update this document before writing production
code.

### 5.1 SDP publication

| Purpose | Candidate API | Unverified notes |
|---|---|---|
| Add an RFCOMM service | `IOBluetoothAddServiceDict(NSDictionary *dict, IOBluetoothSDPServiceRecord **record)` | Returns an `IOReturn`; the record is an out parameter. |
| Remove the service | `IOBluetoothRemoveServiceWithRecordHandle(BluetoothSDPServiceRecordHandle handle)` | Handle obtained from the record, not the record pointer. |
| Read the assigned RFCOMM channel | `-[IOBluetoothSDPServiceRecord getRFCOMMChannelID:]` | Channel is assigned by macOS when the record is added; do not hard-code one. |
| Read the record handle | `-[IOBluetoothSDPServiceRecord getServiceRecordHandle:]` | Keep both the handle and the record for teardown. |
| Service class UUID | `kBluetoothSDPAttributeIdentifierServiceClassIDList` with `IOBluetoothSDPUUID` / `BluetoothSDPDataElementTypeUUID` | Exact nesting and helper names need confirmation. |
| RFCOMM protocol descriptor | `kBluetoothSDPAttributeIdentifierProtocolDescriptorList`, `kBluetoothSDPProtocolDescriptorRFCOMM` | Must include the channel ID element. |
| Browse group | `kBluetoothSDPAttributeIdentifierBrowseGroupList`, `kBluetoothSDPBrowseGroupDescriptorPublicBrowseRoot` | Name may differ. |
| Service name | `kBluetoothSDPAttributeIdentifierServiceName` | Optional, but useful for System Settings/debugging. |

The service must contain the existing `ServiceUUID`
(`185f3df4-3268-4e3f-9fca-d4d5059915bd`, `internal/bluetooth/platform.go:18`).
Android discovers the peer by that UUID; do not introduce a second UUID.

### 5.2 Incoming channel notifications

| Purpose | Candidate API | Unverified notes |
|---|---|---|
| Register for incoming channel opens | `IOBluetoothRegisterForChannelOpenNotifications(id target, SEL selector, BluetoothRFCOMMChannelID channelID, IOBluetoothUserNotificationChannelDirection direction)` | C function using target/selector, not a block. Direction should be incoming-only. |
| Alternative registration | `+[IOBluetoothRFCOMMChannel registerForChannelOpenNotifications:selector:withChannelID:direction:]` | Class-method variant; choose whichever the bridge can encode. |
| Notification lifetime | `-[IOBluetoothUserNotification unregister]` | Must be idempotent from the backend's perspective; call exactly once on teardown. |
| Callback argument | likely `(IOBluetoothRFCOMMChannel *channel)` | Confirm arity and whether a `refcon` is supplied. |

There is no evidence in this checkout that the callback can be registered as a
plain C function without an Objective-C target. Phase 3's delegate class
machinery is the likely route.

### 5.3 Channel and device inspection

| Purpose | Candidate API | Unverified notes |
|---|---|---|
| Get the peer device from the channel | `-[IOBluetoothRFCOMMChannel getDevice]` | This is the required source of the remote address; if it returns nil for inbound, the gate cannot be implemented as designed. |
| Get the peer address | `-[IOBluetoothDevice addressString]` | Record the exact format (colon vs dash) and case. Normalize only in the Darwin backend. |
| OS bond check | `-[IOBluetoothDevice isPaired]` | Record behavior at notification time for a bonded but idle device. |
| Bond fallback | `+[IOBluetoothDevice pairedDevices]` membership | Use only if `isPaired` is demonstrably unreliable at callback time; still fail closed on uncertainty. |
| Direction | `-[IOBluetoothRFCOMMChannel isIncoming]` | Use for the `incoming` metadata; do not assume. |
| Open state | `-[IOBluetoothRFCOMMChannel isOpen]` | Useful because an inbound channel may arrive already open, before `rfcommChannelOpenComplete:status:`. |
| Close | `-[IOBluetoothRFCOMMChannel closeChannel]` | Must be safe to call on an unbonded/rejected channel before any read. |

### 5.4 Delegate and data path (reused from Phase 3/4)

| Purpose | Candidate API | Unverified notes |
|---|---|---|
| Delegate assignment | `-[IOBluetoothRFCOMMChannel setDelegate:]` | The delegate class is created at runtime by Phase 3. |
| Open completion | `rfcommChannelOpenComplete:status:` | For inbound, this may never fire because the channel is already open; handle both. |
| Data delivery | `rfcommChannelData:data:length:` | Must be impossible before the bond decision; the gate-evaluated flag enforces this defensively. |
| Remote close | `rfcommChannelClosed:` | Release the claim and fail the `rfcommConn` so the mux unblocks. |
| Write completion | `rfcommChannelWriteComplete:refcon:status:` | Phase 4 concern; do not add a second write path. |
| Controller power | `IOBluetoothPreferenceGetControllerPowerState()` | Startup check only. Power-change notifications are Phase 6. |

### 5.5 WatchOwner mapping

`Manager.startOwnerWatch` calls `platform.WatchOwner` and logs a warning if it
returns an error (`internal/bluetooth/manager.go:512-539`). For Phase 5, return
a channel carrying the current controller/registration state once, then leave
it open until cancellation; do not return `ErrUnsupported`, because that turns
a normal macOS condition into a startup warning. Full controller power/sleep
notifications and re-publication after power-on are Phase 6. Document that
Phase 5 supports startup registration only.

---

## 6. The callback-ordering question

**Can data arrive before the bond check?**

Within the Go design, no, provided the delegate is not attached and no read is
started until after the decision. `rfcommChannelData:data:length:` can only run
for a channel whose delegate we installed. The gate is therefore:

1. notification callback resolves the device and address;
2. bond state is evaluated synchronously;
3. on rejection, close the channel without ever attaching the data delegate;
4. on acceptance, attach the delegate and set `gateEvaluated = true` before any
   read or async-read.

There are three ways this can still go wrong, and each needs explicit handling:

- **Leaked registration.** A previous notification registration was not
  unregistered (for example, a failed re-register or a power-cycle retry), so an
  old delegate receives data for a channel the current backend never gated.
  Prevent exactly-one registration; unregister before re-registering; test
  cancellation.
- **Notification after close / during close.** A callback queued before
  shutdown runs after the backend has closed. The first instruction in the
  callback checks `closed` and closes the channel without touching state.
- **API forces a delegate before the notification.** If IOBluetooth requires a
  delegate to be set at registration time, the delegate receives the
  notification but must not receive data first. If a data callback arrives while
  `gateEvaluated` is false, close the channel immediately and increment a
  diagnostic counter; this is a fail-closed runtime guard, not a substitute for
  E1. If this happens repeatedly on hardware, the gate has failed and incoming
  support must not ship.

Also record what macOS does at the baseband for an unbonded peer. If macOS
refuses the connection before the callback, that is stronger evidence (E4); if
it delivers the channel, our early close is the gate. Either way, verify that no
identity byte is read by Go.

Do not claim "data cannot arrive first" from documentation. E1 is the evidence.

---

## 7. Address → stored KCD device binding

### 7.1 Lookup

Add a small daemon helper (testable on Linux) that scans `devices.List()` for a
non-empty `BluetoothAddress` matching the normalized inbound address:

```go
func deviceByBluetoothAddress(devices []*device.Device, address string) (*device.Device, error)
```

Rules:

- Normalize the inbound address with `bluetooth.NormalizeAddress` before the
  lookup. The manager already normalizes, so this is a defensive re-check.
- Normalize each stored address before comparing. The state file is
  user-editable; skip unparseable stored values with a debug log, do not panic.
- If two devices claim the same address, return an error and reject the
  inbound link. Ambiguity is a fail-closed condition, not a first-match.
- Return `(nil, nil)` when no device owns the address; that is the
  unknown/first-pair case, not an error.

`handleBluetoothLink` then passes `expectedPeerID = dev.ID()` when a mapping
exists, and `""` otherwise. This runs **before** constructing the
`transport.Conn` and long before the handshake. The existing
`validateBluetoothPeerIdentity` already rejects an identity whose device ID
differs from `expectedPeerID` (`internal/daemon/transport_handshake.go:127-158`).

### 7.2 Address binding in the shared handshake

Passing `expectedPeerID` covers the common case, but not this one:

- address B is not stored on any device;
- the peer presents device ID A, which is paired and stored at address A;
- the certificate and pin for A are valid.

The correct outcome is rejection: a device's stored address must not be
silently rebound to a different physical address. Add a Bluetooth-only check in
`finishConnection`, after the device is resolved and before any mutation. Apply
it to `Paired`, `PairRequested`, and `PairRequestedByPeer` states; an `Unpaired`
device may learn a new address because it has no plugin access:

| Existing device | Stored Bluetooth address | Incoming address | Result |
|---|---|---|---|
| none | — | any | Continue; create the unpaired device after auth, then explicit pairing path |
| unpaired | empty | any | Continue under the existing pin policy; learn the address on success |
| paired or pending | empty | any | Continue; require the pin, then bind the address on success |
| paired or pending | X | X (normalized equal) | Continue |
| paired or pending | X | Y ≠ X | Reject before mutation |
| any | X | X but two devices claim X | Reject as ambiguous |

The check must run before `SetName`, `SetPeerProtocolVersion`, `SetLastSeen`,
`SetCertFingerprint`, capability replacement, or `devices.Add`. It is an
additional authentication condition, not a replacement for the pin check.

Use a distinct error string, for example:

```text
bluetooth: address <incoming> does not match stored address <stored> for device <id>
```

This is the literal string the "wrong address" regression test asserts.

### 7.3 Unpaired devices stay on the pairing path

No new bypass is introduced:

- An unknown KCD device is created unpaired only after a structurally valid
  identity and certificate (existing behavior).
- `device.readLoop` drops inbound packet types other than `kdeconnect.pair`
  while the device is not `StatePaired` (`internal/device/io.go:86-99`).
- `Device.Send` and `writerLoop` drop outbound non-pair packets for unpaired
  devices (`internal/device/io.go:36-40`, `:119-123`).
- `notifyPluginsConnected` only calls `plugins.OnConnect` for paired devices
  (`internal/daemon/transport_handshake.go:354-358`).

Add a Phase 5 regression test that sends a ping over an unpaired inbound
Bluetooth link and proves it is dropped, and that a `kdeconnect.pair` packet is
still accepted. Do not weaken `packetAllowed`.

### 7.4 No pre-auth mutation

Extend the Phase 1 test pattern
(`internal/daemon/transport_handshake_no_mutation_test.go`) with the Bluetooth
address case: snapshot name, protocol version, `LastSeen`, transport/address,
certificate pin, capabilities, and the saved `devices.json` bytes; present a
paired device's identity from the wrong address; prove the handshake fails and
every snapshot is byte-identical.

---

## 8. Duplicate links and simultaneous dials

### 8.1 Why the existing manager is not enough

`Manager.deliverConn` captures the pending/abandoned attempt before its settle
delay, demotes an inbound delivery to outbound when a dial owns the address, and
`routeLink` installs the link or drops a superseded attempt
(`internal/bluetooth/manager.go:320-415`). This handles the common BlueZ case.

The macOS risk is two distinct RFCOMM channels for the same address:

1. Our outgoing `openRFCOMMChannelAsync` completes.
2. The peer simultaneously dialed us, producing an incoming notification.
3. One channel satisfies the pending `Connect`; the other arrives after
   `pending` is gone and is treated as a fresh inbound link, replacing the
   healthy link (`TestRouteLinkReplacesStaleInbound` deliberately preserves
   replacement).
4. The daemon may be handshaking on the replaced link when it is closed.

Do not change `routeLink`'s stale-replacement contract in Phase 5. Suppress
duplicates in the Darwin backend, which owns both channel completions.

### 8.2 Recommended suppression

Keep an address → winning-channel identity map in the Darwin backend (a small
pure-Go helper so it is testable on Linux):

- `claim(address, channel)` returns `accepted`, `same-channel` (ignore the
  duplicate notification without closing the live channel), or `superseded`
  (close the new channel).
- Release the claim when the winning `rfcommConn` closes or
  `rfcommChannelClosed:` fires. Release only if the closing channel is still the
  recorded winner; a late close from a losing channel must not evict the winner.
- Deliver a channel only after the bond check and a successful claim.
- When an incoming channel arrives while a dial is pending, deliver it; the
  manager demotes it to the pending `Connect`. The later outgoing completion
  loses the claim and is closed. This avoids a `Connect` timeout and gives a
  deterministic single winner.
- When an outgoing channel completes, it claims normally. A later incoming
  notification loses and is closed.

This is platform-level coalescing, not a second connection state machine. The
manager remains the owner of pending dials, links, and daemon delivery.

### 8.3 Simultaneous dial from both sides

The Bluetooth handshake already writes and reads the identity concurrently to
avoid a mutual read deadlock (`internal/daemon/transport_handshake.go:77-123`).
With one channel per address chosen by the backend, the handshake runs once per
side over one channel, and the second channel is closed. Assert that
`plugins.OnConnect` runs exactly once and that closing the losing channel does
not close the winning `Mux`.

Add a manager/backend test with two fake deliveries for one address and assert:

- exactly one `handler` invocation;
- the losing raw connection is closed;
- the installed `Link` is still open;
- the `connectLocks`/pending maps are empty afterwards;
- no goroutine remains blocked in the fake reader.

---

## 9. Lifecycle and cleanup

### 9.1 Registration state machine

```text
idle
  → Register: powered? → add SDP record → register notification → registered
      ├─ failure at any step → roll back record/notification → idle + error
  → Unregister: cancel notification → unregistered
  → Unexport: remove SDP record → idle
  → Close: mark closed, close live channels, release delegate, join run loop
```

Requirements:

- `Register` is idempotent: a second call while registered returns nil without
  creating a second record or notification.
- `Unregister` and `Unexport` are idempotent and never call back into shared
  `Manager` code.
- `WatchOwner` emits the current state once; Phase 6 adds power transitions.
- If the controller is off at startup, fail `Register` with a clear diagnostic
  and let LAN continue. Document the "restart after enabling Bluetooth"
  limitation for Phase 5.

### 9.2 Channel cleanup

- Maintain the backend's live-channel map keyed by normalized address with the
  channel identity as the value; remove entries on `rfcommChannelClosed:` and on
  `rfcommConn.Close`.
- `rfcommConn.Close` is idempotent and unblocks a pending `Read` with a closed
  error so the mux and daemon read loop exit.
- On data-queue overflow, close the link (Phase 4 behavior); do not grow an
  unbounded buffer.
- `rfcommChannelClosed:` must fail the conn even if the daemon never called
  `Close` (peer-initiated close).
- A channel rejected by the gate is closed without a `rfcommConn`, without a
  claim, and without a registry entry.

### 9.3 Shutdown ordering

Use the `Manager.Close` order and make it safe:

1. `Manager` closes live `Link`s (which close muxes and `rfcommConn`s).
2. `platform.Unregister` marks the backend closing, unregisters the incoming
   notification, and drops queued notification jobs.
3. `platform.Unexport` removes the SDP record.
4. `platform.Close` releases the delegate/notification/record references and
   joins the run-loop thread per the Phase 3 contract.

No callback after step 4 may call into Go state. The closed flag is checked
before any map, delegate, or manager access.

### 9.4 No leaks

Test and inspect:

- exactly one SDP record and one notification after `Register`;
- zero of each after `Close`;
- no duplicate `Register` after a simulated owner-return (Phase 6 will exercise
  this more);
- no goroutine blocked in `rfcommConn.Read` after close;
- no retained Objective-C delegate after shutdown;
- no data callback delivered after close in the fake harness.

---

## 10. Test matrix

### 10.1 Runnable in the Linux container

These tests must not require IOBluetooth. They exercise the policy, the daemon
binding, and the pure-Go channel registry.

| # | Case | Layer / setup | Expected |
|---|---|---|---|
| T1 | Unbonded drop (policy) | A pure `admitIncoming(addr, bonded, closed)` gate table test | Returns the unbonded error for `bonded=false`; no conn/delivery callback invoked |
| T2 | Closed backend drop | Same helper with `closed=true` | Returns the closed error; no delivery |
| T3 | Invalid / empty address | Gate helper and lookup helper | Rejected; malformed stored addresses are skipped, inbound malformed address is fatal |
| T4 | Same-channel duplicate notification | Channel-claim helper: claim same identity twice | Second claim is `same-channel`; the live channel is not closed |
| T5 | Different-channel duplicate | Claim A then claim B for one address | B is `superseded` and must be closed; A remains winner |
| T6 | Release ordering | Release the loser after the winner | Winner claim survives; release of the winner clears it |
| T7 | Wrong address | Daemon handshake test: paired device stored at A, inbound `transport.NewBluetoothConn` address B, valid identity/cert/pin | Handshake fails with the address-binding error; device snapshot and saved `devices.json` unchanged |
| T8 | Wrong device ID | Address A maps to device A; peer identity is a valid device B | `expectedPeerID` mismatch; no mutation |
| T9 | Wrong pin | Address A maps to paired device A; peer presents a different certificate with the same device ID | Fingerprint mismatch; no mutation |
| T10 | Valid paired inbound | Address A maps to paired device A; identity, cert, and pin match; `net.Pipe` handshake | Handshake succeeds, device is paired, transport is Bluetooth, address A retained |
| T11 | First inbound for a paired device with no stored address | Paired device has empty address; valid identity | Accepted, pin enforced, address learned after connect |
| T12 | Unpaired traffic gate | Unpaired device; send `kdeconnect.ping` and `kdeconnect.pair` | Ping dropped, pair accepted; no `OnConnect` for the unpaired device |
| T13 | Simultaneous dials (manager) | Two fake deliveries for one address, one with pending `Connect` | One handler/one `Connect` result, loser closed, one live link |
| T14 | Duplicate inbound while connected | Fake delivery while a link is already installed | New channel is closed; existing link remains |
| T15 | Cancellation / close | Fake `rfcommConn` close during read, plus gate helper closed race | Read unblocks, no panic, no delivery after close, claim released |
| T16 | Address ambiguity | Two stored devices with the same address | Lookup returns an error; inbound rejected |
| T17 | Regression: Phase 1 no mutation | Existing snapshot test extended for Bluetooth | Byte-identical state on rejection |

The gate helper and channel-claim helper should live in untagged files (for
example `internal/bluetooth/incoming_gate.go` and
`internal/bluetooth/channel_claim.go`) so Linux tests compile them. The Darwin
backend calls them but does not reimplement the policy.

### 10.2 Darwin build/static checks (Linux container)

```sh
gofmt -l .
go test -count=1 ./...
go test -race -count=1 ./internal/bluetooth ./internal/daemon   # if a C compiler is available
go vet ./...
CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 go vet ./...
GOOS=darwin GOARCH=amd64 go vet ./...
GOOS=darwin go list -deps ./internal/bluetooth   # must not list godbus/godbus
```

Also run `golangci-lint run` if the pinned binary is available. Report which
commands actually ran; the planning container has not run any Phase 5 check
because no Phase 5 code exists.

### 10.3 Native macOS checks (user)

| # | Case | Steps | Expected |
|---|---|---|---|
| N1 | Bonded phone initiates | Phone reconnects while kcd is running; watch kcd logs | Notification accepted, handshake, `transport=bluetooth`, ping/notification flow |
| N2 | Unbonded Android attempts the UUID | Second Android device without an OS bond; try to connect | macOS refuses, or kcd drops before reading; no new device, no cert parsed |
| N3 | Bond removed on the Mac | Remove the phone in System Settings → Bluetooth; phone reconnects | Dropped by the gate; re-bond restores N1 |
| N4 | Callback order | Instrumented debug build; phone initiates | Bond check precedes first data; no `data before gate` counter |
| N5 | Both sides dial at once | Trigger Mac reconnect while the phone reconnects | One session; no duplicate `device connected`; loser closed |
| N6 | Shutdown during connect | Quit kcd while the phone is mid-connect | Clean exit, no crash, notification unregistered, SDP gone |
| N7 | Controller off at startup | Disable Bluetooth, start kcd, enable Bluetooth | Startup reports unavailable, LAN works; restart behavior documented |
| N8 | Bond removed while connected | Remove the bond during a live session | Record whether macOS drops the channel; do not claim behavior until observed |

Do not mark N1–N8 complete from a simulator, API documentation, or a Linux
cross-build.

---

## 11. Files expected to change (implementation phase)

Proposed only; adjust to the actual Phase 3/4 layout when it lands.

| File | Change |
|---|---|
| `internal/bluetooth/platform_darwin.go` | Replace the unsupported stub; wire `newPlatform` to the IOBluetooth backend; keep `Backend()`/`Probe` accurate |
| `internal/bluetooth/iobluetooth_darwin.go` (name TBD) | SDP publication, notification registration, bond gate, channel delivery, cleanup |
| `internal/bluetooth/objc_darwin.go` | Phase 3 bridge only; Phase 5 adds delegate methods, not a second bridge |
| `internal/bluetooth/rfcommconn_darwin.go` | Phase 4 conn adapter reused for inbound; no second read path |
| `internal/bluetooth/incoming_gate.go` | Untagged pure gate policy + tests |
| `internal/bluetooth/channel_claim.go` | Untagged duplicate/claim helper + tests |
| `internal/daemon/bluetooth.go` | Address → device lookup; pass `expectedPeerID`; use `link.Incoming`; close on lookup failure |
| `internal/daemon/transport_handshake.go` | Bluetooth address-binding check before mutation |
| `internal/daemon/*_test.go` | Wrong address/ID/pin, valid inbound, unpaired traffic, regression snapshot |
| `internal/bluetooth/*_test.go` | Gate policy, claim helper, cancellation, simultaneous deliveries |

No config, IPC, schema, CLI, or capability changes.

---

## 12. Documentation and reporting after implementation

Do not update support docs before the native gate passes. Once it does:

- Append a Phase 5 section to `IMPLEMENTATION.md` with E1–E6 evidence, checks
  actually run, and native/phone results.
- Update `docs/MACOS_SUPPORT.md` (currently says Bluetooth is not implemented on
  macOS), `docs/MACOS_TESTING.md` (currently expects unsupported), the
  `[bluetooth]` comments in `packaging/kcd.example.toml`, `README.md` support
  matrix, and the `AGENTS.md` Known Gaps row.
- Append a dated entry to `bridge.md` and update `handoff.md`.
- If the fallback is taken, document outgoing-only explicitly in the same
  places; do not leave "not implemented" or "incoming works" claims that do not
  match the build.

---

## 13. Reference: gate pseudocode

Illustrative only; the bridge types and selector names come from Phase 3.

```go
// Runs on the dedicated run-loop thread, inside the incoming notification.
func (b *backend) incomingChannel(ch channelRef) {
    if b.closed.Load() {
        b.closeRawChannel(ch)
        return
    }

    dev := b.channelDevice(ch)          // [ch getDevice]
    if dev == 0 {
        b.logIncomingRejected("no device", "")
        b.closeRawChannel(ch)
        return
    }
    addr, err := NormalizeAddress(b.deviceAddress(dev)) // [dev addressString]
    if err != nil {
        b.logIncomingRejected("invalid address", "")
        b.closeRawChannel(ch)
        return
    }
    if !b.deviceBonded(dev) {           // [dev isPaired] (+ pairedDevices fallback)
        b.logIncomingRejected("unbonded", addr)
        b.closeRawChannel(ch)
        return
    }
    if !b.claims.claim(addr, ch) {      // duplicate / simultaneous dial
        b.closeRawChannel(ch)
        return
    }

    // Gate is now evaluated. Only now attach the data delegate.
    conn, err := b.newRFCOMMConn(ch, addr, true)
    if err != nil {
        b.claims.release(addr, ch)
        b.closeRawChannel(ch)
        return
    }
    b.deliver(addr, conn, true)
}
```

The `gateEvaluated` flag is set before `newRFCOMMConn` starts any read. A data
callback that finds it false closes the channel and counts a fatal ordering
violation.

## 14. Reference: proposed error strings

```text
bluetooth: incoming channel from unbonded device %s
bluetooth: incoming channel has no device/address
bluetooth: incoming channel address %s already has a live channel
bluetooth: address %s does not match stored address %s for device %s
bluetooth: bluetooth address %s is ambiguous
```

Keep messages lowercase, wrapped with `%w` where an underlying error exists,
and free of certificate or key material, per `AGENTS.md` conventions.

---

## 15. Ordered checklist

1. Confirm Phase 0 E1–E6 evidence is recorded. If not, stop; do not write
   incoming code and do not claim the phase.
2. Confirm Phase 3 and Phase 4 are merged or rebased under the current branch.
3. Re-read `platform.go`, `manager.go`, `platform_darwin.go`, `bluetooth.go`,
   and `transport_handshake.go`; verify the facts in §3 still hold.
4. Add the untagged `incoming_gate` policy and tests (T1–T3).
5. Add the untagged channel-claim helper and tests (T4–T6).
6. Add the daemon address lookup and tests (T7–T9, T16).
7. Add the `finishConnection` Bluetooth address-binding check before mutation
   and extend the no-mutation regression (T7, T17).
8. Implement Darwin SDP publication with rollback and exact teardown.
9. Implement incoming notification registration, cancellation, and
   exactly-one lifecycle.
10. Implement the notification callback: closed check → device/address →
    normalize → bond check → claim → delegate → `deliverConn`.
11. Implement the gate-evaluated flag and the fail-closed data-before-gate
    guard.
12. Wire duplicate suppression for simultaneous dials and duplicate
    notifications (T13–T14).
13. Wire `rfcommConn` close / `rfcommChannelClosed:` to claim release and mux
    unblocking (T15).
14. Wire `Unregister`/`Unexport`/`Close` and verify no leaks and no callback
    after release.
15. Add the unpaired-traffic regression (T12).
16. Run the Linux and Darwin checks in §10.2; record exact output.
17. Hand the native N1–N8 checklist to the user; do not claim the results.
18. Only after native evidence passes, update the support docs and review
    records (§12).

---

## 16. Open questions

1. Does the incoming notification expose a non-nil `IOBluetoothRFCOMMChannel`
   with a non-nil `getDevice` **before** any data callback?
2. Is `isPaired` accurate at notification time for a bonded but idle device, or
   does it lag until the baseband connection completes? If it lags, is
   `pairedDevices` membership a deterministic, non-polling fallback?
3. Does `IOBluetoothRegisterForChannelOpenNotifications` require a delegate to
   be set at registration, and can data be delivered before the notification
   selector runs?
4. Does an outgoing open also produce an incoming notification for the same
   address? If yes, what is the exact order relative to
   `rfcommChannelOpenComplete:status:`?
5. What is the exact SDP dictionary shape macOS accepts for the KDE Connect
   UUID, and which helper types (`IOBluetoothSDPUUID`,
   `IOBluetoothSDPDataElement`, `NSData`/`NSNumber`) are required?
6. Is the RFCOMM channel ID stable across re-publication, power cycles, and
   sleep/wake? Does the SDP record survive a controller power cycle?
7. What does `IOBluetoothAddServiceDict` return when Bluetooth is off, and is
   the record handle still valid after the controller returns?
8. Does `closeChannel` on a channel that was never delegated/read reliably
   discard buffered peer bytes, or must the channel be drained first? (Do not
   drain: the gate requires not reading.)
9. If the OS bond is removed during a live session, does macOS close the
   channel? Should Phase 5 subscribe to unpair events, or is that Phase 6?
10. What is the correct memory-management contract for the runtime-created
    delegate and the notification object under purego (retain/release,
    autorelease pool per callback)? Phase 3 owns this, but Phase 5 must not
    violate it.
11. Should `WatchOwner` return a single initial state in Phase 5, or should
    Phase 5 leave power recovery to Phase 6 entirely and document the
    "restart after enabling Bluetooth" limitation?
12. Is a paired KCD device whose stored Bluetooth address is empty allowed to
    bind a *new* address on first inbound, or should the user be required to
    re-pair? This plan allows it because the certificate pin is the identity
    anchor and the OS bond is the transport gate; confirm that product decision
    before release.
13. Should the daemon reject an inbound address that maps to a device currently
    connected over LAN, or let `prefer` replace the LAN session? The existing
    `prefer` logic suggests replacement is expected; document it.
14. What is the exact log level and rate limit for unbonded attempts so a
    hostile nearby device cannot flood the log?


