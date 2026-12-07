# Phase 4 — outgoing RFCOMM: implementation plan

Status: planning only. No production code, tests, packaging, config, or commits
were changed for this document.
Date: 2026-12-07
Owner: OpenCode (plan), Codex (Phase 0 evidence), user (physical Mac/Android
verification)
Scope: Phase 4 of [`docs/feature/macos-bluetooth-transport.md`](../../feature/macos-bluetooth-transport.md)
only. Outgoing RFCOMM from macOS to an already OS-bonded Android KDE Connect
device. Incoming RFCOMM is Phase 5; power/sleep recovery is Phase 6.

## 1. Status, evidence basis, and what is not claimed

This plan was written by reading the current Linux checkout and the Phase 0–2
review record. It is **not** evidence that the macOS backend works.

What actually ran while preparing this plan (Linux container, `go1.26.10
linux/arm64`):

```text
$ go test -count=1 ./internal/bluetooth
ok  	github.com/bethropolis/kcd/internal/bluetooth	7.607s
$ GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./internal/bluetooth
# exit 0
```

Not run: any macOS framework call, Bluetooth adapter operation, permission
prompt, RFCOMM open, Android connection, `-race` (no C compiler in this
container), or native macOS test. Every macOS API below is a **candidate name**
to verify against the SDK headers and the Phase 0/3 spike. Do not treat a name
in this document as confirmed.

The current tree already contains the Phase 1 security fix and the Phase 2
platform split as uncommitted work; this plan is written against that tree.

## 2. Outcome and non-goals

After Phase 4, with `[bluetooth] enabled = true` and the phone paired in macOS
System Settings → Bluetooth:

- `kcd connect --bluetooth AA:BB:CC:DD:EE:FF` opens the phone's KDE Connect
  RFCOMM service, completes the certificate-in-identity handshake, and installs
  a normal device session.
- `kcd pair --bluetooth AA:BB:CC:DD:EE:FF` can reach a phone that is OS-bonded
  but not yet KDE Connect–paired, then run the existing pairing state machine.
- Paired devices left offline by a daemon restart are redialled by
  `StartBluetoothReconnects` / `ReconnectBluetoothWithBackoff`.
- LAN remains untouched, preferred by default, and continues to work when any
  macOS prerequisite is missing.

Not in Phase 4:

- Publishing an SDP record or accepting phone-initiated channels (Phase 5).
- Bluetooth power-off/on, sleep/wake, or controller-event recovery (Phase 6).
- New config keys, new IPC commands, new events, launchd packaging, or
  `kcd bluetooth list` (Phase 7).
- Any change to `Mux`, `StreamConn`, `PayloadLink`, the packet pool, plugin
  dispatch, or certificate policy.

## 3. Gate and prerequisites

Phase 4 may not begin until all of these are true:

1. **Phase 0 #4 is a recorded pass.** The evidence must show an outgoing RFCOMM
   channel to a real Android KDE Connect device, the exact SDP resolution and
   channel ID, the MTU, partial-write behaviour, sustained throughput, and that
   KDE Connect kept the link. A channel opened to an echo service alone is not
   sufficient for the KDE Connect acceptance part. Section 11 defines the exact
   evidence and failure handling.
2. **Phase 0 #1 and #3 are passes.** Phase 4 consumes the Phase 3 Objective-C
   bridge; callbacks and a usable permission context are prerequisites, even
   though #4 is the named Phase 4 gate.
3. **Phase 3 is merged and stable.** The bridge must provide the run-loop
   thread, typed `objc` calls, delegate-class creation, and shutdown ordering
   described in the brief. If Phase 3 is not in the tree, Phase 4 stops.
4. Phase 2 remains green on Linux and Darwin, with the macOS stub still
   producing `ErrUnsupported` only on platforms without a backend.

If any item is missing, stop and report the gap. Do not implement a partial
outgoing link behind a guessed API.

## 4. Baseline: the code path Phase 4 plugs into

The shared path already exists and should be reused without redesign:

| Piece | Current behaviour | Phase 4 use |
|---|---|---|
| `platform` (`internal/bluetooth/platform.go:35-39`) | `Dial(ctx, address) error`; the raw stream arrives through the `newPlatform` callback | Darwin `Dial` opens the channel and calls the stored `deliver` callback |
| `Manager.Connect` (`manager.go:214-265`) | Normalizes the address, serializes per-address dials, installs a `pending[address]` channel, calls `platform.Dial`, waits for a `*Link` or `ctx.Done` | Unchanged. Darwin must deliver before returning nil, or let `ctx` bound the wait |
| `Manager.abandonPending` (`manager.go:271-285`) | Drains and closes a link that arrives after `Connect` gave up | Unchanged; it is the safety net for a delivery/ctx race |
| `Manager.deliverConn` (`manager.go:320-383`) | Captures pending/abandoned, applies `settle`, builds the mux/link, routes it | Unchanged. Darwin delivers the raw `net.Conn` plus the **same canonical address** used as the pending key |
| `Manager.routeLink` (`manager.go:389-415`) | Replaces stale links, drops late attempts | Unchanged |
| `Manager.newLink` (`manager.go:417-456`) | `NewMux` → `DefaultChannel` → `StreamConn` → `PayloadLink` | Unchanged |
| `transport.NewBluetoothConn` (`internal/transport/conn.go:59-71`) | Wraps the default-channel stream and stores the address | Unchanged |
| `HandleBluetoothConnection` (`internal/daemon/transport_handshake.go:82-123`) | Concurrent identity write/read, certificate validation, `finishConnection` | Unchanged |
| SFTP rejection (`internal/plugins/sftp/handle.go:16-30`) | Ignores `kdeconnect.sftp` when `PeerUsesBluetooth` | Unchanged; add a physical check |

Key consequences:

- **No shared routing change is needed.** The Phase 2 seam was designed for an
  asynchronous platform dial. The only invariant Darwin must not break is that
  `deliverConn` receives the canonical uppercase colon-separated address that
  `Manager.Connect` put in `pending`.
- `NewMux` (`mux.go:147-172`) queues the protocol version and initial credit
  through the writer loop; it does not perform a synchronous I/O write.
  The mux writer loop uses `writeFull` (`mux.go:666-678`) and the reader loop
  uses `io.ReadFull` (`mux.go:516-544`), so `rfcommConn.Read`/`Write` must obey
  normal `net.Conn` partial-progress rules.
- The raw connection is touched by `Mux` only through `Read`, `Write`, and
  `Close` (`mux.go:356`, `:480`, `:522-536`). Deadlines seen by the handshake
  are set on the mux `Channel`, not on the raw connection
  (`transport/conn.go:102-111`, `conn.go:50-66`). This is why the raw adapter
  can defer to the mux for idle behavior, but it must still unblock on `Close`.

## 5. Target file layout

| File | Build tag | Content |
|---|---|---|
| `internal/bluetooth/rfcommconn.go` | none | `rfcommChannel` interface and `rfcommConn` `net.Conn` adapter. **Neutral so its fake-channel tests run on Linux**, unlike the parent plan's `rfcommconn_darwin.go` |
| `internal/bluetooth/rfcommconn_test.go` | none | Fake-channel tests: partial reads/writes, MTU chunking, overflow, close races, deadlines |
| `internal/bluetooth/address.go` | none | `macOSAddressString(canonical) (hyphenated, error)`, pure conversion, testable everywhere |
| `internal/bluetooth/address_test.go` | none | Address conversion table |
| `internal/bluetooth/rfcommconn_darwin.go` | `darwin` | `darwinRFCOMMChannel`: implements `rfcommChannel` by posting to the Phase 3 run loop; data/closed callbacks push into `rfcommConn` |
| `internal/bluetooth/iobluetooth_darwin.go` | `darwin` | Framework binding, device lookup, `isPaired`, SDP query, service-record/channel resolution, channel open, MTU |
| `internal/bluetooth/outgoing_darwin.go` | `darwin` | Per-dial state machine, delegate class/instance, timeout/cancel/late-callback handling |
| `internal/bluetooth/platform_darwin.go` | `darwin` | Replace `unsupportedPlatform` with `darwinPlatform`: `Backend`, `Probe`, `newPlatform`, registrar no-ops, `WatchOwner`, `Dial`, `Close` |
| `internal/bluetooth/platform.go` | none | Package comment only: macOS is now IOBluetooth-backed; other platforms stay `ErrUnsupported` |
| `internal/bluetooth/manager.go` | none | No functional change. Optionally add the `macOSAddressString` helper here instead of `address.go`; do not otherwise churn the pending/abandoned path |
| `internal/daemon/bluetooth.go` | none | Wording only: “profile is not registered” → “backend is not available”; comments no longer say BlueZ-only |
| `internal/daemon/transport_handshake.go` | none | Comment only: the bond gate is BlueZ `RequireAuthentication` on Linux and `isPaired` in the Darwin backend |
| `internal/doctor/doctor.go` | none | No logic change; Darwin `Probe` no longer returns `ErrUnsupported` |
| docs | n/a | `AGENTS.md` package map/Known Gaps, `docs/MACOS_SUPPORT.md`, `docs/MACOS_TESTING.md`, `packaging/kcd.example.toml` comment, `docs/PERFORMANCE.md` MTU/throughput note |

The neutral `rfcommConn` is a deliberate departure from the parent plan's
file split. If it lives under `//go:build darwin`, none of its tests can run in
Linux CI; the brief requires fake-channel tests to run, not merely cross-build.

## 6. `rfcommConn` contract

### 6.1 Shape

```go
// Exact names may change; the semantics are the contract.
type rfcommChannel interface {
    // writeChunk attempts to write one chunk, at most the channel MTU.
    // It must return when the chunk completes, the channel fails, done is
    // closed, or deadline expires. Partial progress is reported as (n, nil).
    writeChunk(p []byte, done <-chan struct{}, deadline time.Time) (int, error)
    // close asks the platform to close the OS channel. It must be safe to
    // call from the data callback and from an arbitrary goroutine.
    closeChannel() error
}

type rfcommConn struct {
    ch      rfcommChannel
    mtu     int
    address string

    mu     sync.Mutex
    buf    []byte // fixed-capacity ring
    head   int
    size   int
    closed bool
    cause  error
    notify chan struct{} // cap 1
    done   chan struct{} // closed exactly once

    writeMu sync.Mutex
    readDeadline, writeDeadline time.Time
}
```

Construction: `newRFCOMMConn(ch rfcommChannel, mtu int, canonicalAddress string)
(*rfcommConn, error)`. `mtu <= 0` is a construction error, not a default. A
guessed MTU can silently truncate writes; Phase 0 #7 must supply the value and
the API that reported it.

`rfcommConn` starts **no goroutines**. `notify` is a wake-up signal; `done` is
closed on the first terminal event. Deadlines use `time.NewTimer` with an
explicit `Stop`, never `time.After`.

### 6.2 Inbound queue and overflow

- Fixed ring buffer, `cap = 1 MiB` (`rfcommInboundCap`). Rationale: the mux
  grants at most 4 KiB per channel and has at most 64 channels, so its
  theoretical in-flight backlog is 256 KiB; 1 MiB gives the reader room to be
  descheduled without making a link's idle cost unbounded.
- `push(data []byte)` copies immediately. The Objective-C callback's pointer is
  valid only for the duration of the callback; nothing may retain it.
- If `len(data) > cap-size`, the link is terminal: set
  `errRFCOMMOverflow`, discard the queued bytes, close `done`, and ask the
  platform to close the channel. Do not block the callback and do not grow the
  buffer. A blocked run-loop callback would stall every Bluetooth device.
- Zero-length data is ignored.
- A callback length above 64 KiB (`maxRFCOMMCallbackChunk`, the RFCOMM UInt16
  bound with headroom) is treated as a protocol violation and closes the link
  rather than slicing an untrusted length.

Overflow is an abnormal close: buffered bytes are discarded, because a
truncated mux frame cannot be recovered and the link is dead anyway.

### 6.3 Read semantics

`Read(p)` loop:

1. Under `mu`, if `size > 0`, copy `min(len(p), size)` from the ring, advance
   `head`, return `(n, nil)`. A short read is normal.
2. If `closed`, return `(0, cause)` where a clean remote close is `io.EOF` and
   a local close is `net.ErrClosed`.
3. Snapshot `notify`, `done`, and the read deadline; unlock.
4. `select` on `notify`, `done`, and a timer for the deadline. On timer,
   return `(0, os.ErrDeadlineExceeded)` and leave the connection open; a later
   Read can succeed.

Normal-close rule: bytes already queued are returned **before** the terminal
error. A data callback can run immediately before `rfcommChannelClosed`; losing
that final frame would turn a clean mux close into a truncated-frame failure.
Local `Close` is different: it discards the queue so a blocked reader returns
promptly (the mux is shutting down and does not need the bytes).

`SetReadDeadline(t)` stores `t` and signals `notify`; `t.IsZero()` clears it.
`SetDeadline(t)` sets both directions and returns nil.

### 6.4 Write semantics

Writes are serialized by `writeMu`. For each call:

1. If `done` is closed, return `(written, net.ErrClosed)`.
2. Check the write deadline before each chunk; expiry returns
   `(written, os.ErrDeadlineExceeded)`.
3. Chunk length is `min(mtu, len(remaining), 0xffff)`; the UInt16 write length
   must never be truncated by the API.
4. Call `ch.writeChunk(chunk, done, deadline)`.
   - `n == len(chunk)`, `err == nil`: continue.
   - `0 < n < len(chunk)`, `err == nil`: advance by `n` and continue with the
     rest. This is the partial-write path the fake must exercise.
   - `n == 0`, `err == nil`: return `(written, io.ErrShortWrite)`; a zero-
     progress writer would otherwise spin.
   - `n > len(chunk)`: return `(written, errRFCOMMBadWriteCount)` defensively;
     never trust a foreign callback's count.
   - `err != nil`: return `(written, fmt.Errorf("bluetooth: rfcomm write:
     %w", err))`. The mux fails and closes the link; the adapter does not
     retry a failed chunk.
5. Return `(total, nil)` only after the whole slice is written. `writeFull` in
   the mux then sees a complete frame.

`SetWriteDeadline` is honored for the Go-side wait and queue admission. It
**cannot cancel an OS call already executing on the run-loop thread**; that
residual limitation is documented and is a reason to prefer asynchronous
writes in the Darwin adapter (section 7.6). The mux must still not hang: `Close`
closes `done`, so `writeChunk` and `Write` return to the mux even if the radio
never completes the OS write.

### 6.5 Close, EOF, and error map

| Event | Read result | Write result | Queue/channel |
|---|---|---|---|
| Remote clean close | drain, then `io.EOF` | `net.ErrClosed` | OS channel is already closed; do not double-close |
| Remote close with status | drain, then wrapped status error | `net.ErrClosed` | same |
| Local `Close` | `net.ErrClosed` (queue discarded) | `net.ErrClosed` | ask platform to close once |
| Overflow | `errRFCOMMOverflow` (queue discarded) | `errRFCOMMOverflow` | ask platform to close once |
| Read deadline | `os.ErrDeadlineExceeded` | unaffected | connection stays usable |
| Write deadline | unaffected | `os.ErrDeadlineExceeded` with partial count | connection stays usable |

`Close` is idempotent via `sync.Once`: set `closed`, store `net.ErrClosed` if
no cause exists, close `done`, wake readers, then call `closeChannel` exactly
once. `Close` must not wait for the OS close; it returns after the Go state is
terminal. The platform close job is fire-and-forget so a `Close` initiated from
the data callback cannot deadlock on the run-loop thread.

### 6.6 Addresses

`LocalAddr()` returns `Addr{}`. `RemoteAddr()` returns
`Addr{Address: canonicalAddress}`. `transport.NewBluetoothConn` calls
`RemoteAddr()` during construction, so it must never be nil or panic.

## 7. Darwin outgoing backend

### 7.1 Platform registration semantics for an outgoing-only phase

`darwinPlatform` implements the Phase 2 `platform` interface, but there is no
SDP record to publish yet:

- `Export`, `Unexport`, `Unregister`: no-ops returning nil, with a comment that
  the incoming SDP record is Phase 5.
- `Register`: load the framework symbols (idempotent), verify the controller is
  powered, and return nil. This is what makes `Manager.Available()` true and
  lets `startBluetooth` keep the manager instead of closing it.
- `WatchOwner`: emit the current controller state once (`true`) and then wait
  for context cancellation. Do **not** add a polling ticker. Power-off/on
  notifications and `ReconnectWake` are Phase 6; until then a power-off is
  discovered by a failing dial, not by a fabricated event.
- `Close`: cancel all in-flight dials, stop the run-loop thread with a bounded
  wait (2 s, same budget as `Manager.unregisterTimeout`), close any channels
  still owned by the platform, release retained Objective-C objects, and return.
  Idempotent; logging a timeout is better than hanging daemon shutdown.
- `newPlatform(adapter, logger, deliver)`: load `IOBluetooth.framework`,
  `libobjc`, and `CoreFoundation`; start the Phase 3 run loop; store `deliver`.
  If `adapter` is non-empty, log one warning that macOS has a single controller
  and the setting is ignored. Do not fail because of `adapter`.

If the controller is off at startup, `Register` returns a clear error and the
daemon logs “bluetooth transport unavailable” while LAN continues
(`daemon.go:170-172`). There is no automatic recovery until Phase 6; record
that limitation rather than pretending `Available()` is true.

### 7.2 `Probe` and doctor

Darwin `Probe(ctx, adapter)` must stop returning `ErrUnsupported`:

1. Load the framework symbols; a load failure is a real error, not
   “unsupported”.
2. Read the controller power state. Off → “Bluetooth is powered off”.
3. Return nil when powered. Do not call `+pairedDevices` merely to prove
   permission; that call may trigger the TCC prompt and should stay in the dial
   path where the user can see it happen.

`kcd doctor` already names the backend from `Bluetooth (IOBluetooth)`
(`internal/doctor/doctor.go:176-196`). A powered controller is a pass; an off
controller is a normal failure, not the optional “unsupported” path. Other
platforms keep the optional `ErrUnsupported` behavior.

### 7.3 Address normalization and conversion

Shared `NormalizeAddress` (`manager.go:458-469`) already accepts colon,
hyphen, and dotted MAC forms through `net.ParseMAC`, rejects non-6-byte
addresses, and returns uppercase colon form. Phase 4 keeps that as the only
public canonical form.

`macOSAddressString(canonical)`:

- accepts only the canonical `AA:BB:CC:DD:EE:FF` produced by
  `NormalizeAddress` (defensive; do not silently accept arbitrary input);
- converts to lowercase hyphen form `aa-bb-cc-dd-ee-ff` for
  `deviceWithAddressString:` only;
- returns an error for anything else.

Conversion stays inside the Darwin backend, but the pure string function lives
in a neutral file so it is unit-tested on Linux. The address passed to
`deliver` is the **canonical colon form received by `Dial`**, never the macOS
form and never a re-parsed `addressString`.

### 7.4 `Dial` state machine

`Dial(ctx, address)` is called by `Manager.Connect` while the per-address
connect lock is held. It must return an error for actionable failures rather
than making `kcd connect` wait for a generic timeout. The OS open is
asynchronous; the Go caller waits for it with `ctx`.

```text
Dial(ctx, canonical):
  macAddr, err := macOSAddressString(canonical)
  d := newOutgoingDial(canonical, macAddr, ctx)
  platform.dials[token] = d
  loop.post(func() { d.start() })        // must not block the loop
  select {
  case r := <-d.result:
      if r.err != nil { return r.err }
      deliver(canonical, r.conn, false)  // Manager.deliverConn
      return nil
  case <-ctx.Done():
      d.cancel()                         // post cleanup, close late channel
      return fmt.Errorf("bluetooth: connect %s: %w", canonical, ctx.Err())
  case <-platform.done:
      return fmt.Errorf("bluetooth: backend closed")
  }
```

`d.start()` on the run-loop thread:

1. `device := [IOBluetoothDevice deviceWithAddressString: macAddr]`; nil →
   “device is not known to macOS; pair it in System Settings → Bluetooth”.
2. `[device isPaired]` must be true → otherwise “device is not paired/bonded in
   macOS Bluetooth settings”. This is the outgoing OS-bond gate. Optionally
   cross-check membership in `+pairedDevices` if Phase 0 shows `isPaired` is
   unreliable; do not infer a bond from `isConnected`.
3. `[device performSDPQuery: delegate]`; wait for
   `sdpQueryComplete:status:`. If Phase 0 proves the service record is already
   cached and the query is unnecessary, still bound the lookup with `ctx`.
4. Resolve the KDE Connect UUID
   (`ServiceUUID` = `185f3df4-3268-4e3f-9fca-d4d5059915bd`) through
   `getServiceRecordForUUID:` (candidate). Nil → “KDE Connect RFCOMM service
   not found; enable Bluetooth in KDE Connect on the phone”. Do not fall back
   to channel 1 or a guessed ID.
5. `getRFCOMMChannelID:` (candidate) with an out `uint8`. Non-zero status →
   fail. The resolved channel ID is logged once at debug level.
6. `openRFCOMMChannelAsync:withChannelID:delegate:` (candidate). Non-zero
   `IOReturn` → fail. Otherwise wait for
   `rfcommChannelOpenComplete:status:`.
7. On open complete: status must be zero. Verify the channel's device address
   (`getDevice` + `addressString`, candidates) matches `macAddr`
   case-insensitively; a mismatch is a hard failure, because an OS-bonded
   channel to a different device is still an unauthenticated transport.
8. Read the MTU (`getMTU`, candidate). `0` → fail with a specific error; do
   not guess.
9. Construct `darwinRFCOMMChannel` and `rfcommConn`; set the channel's data
   sink; send the conn to `d.result`; remove the dial from the map.

The delegate instance is created per dial and keyed by its Objective-C `self`
pointer, because every callback receives `self` as its first argument. The
data callback looks up the `rfcommConn` through that key; it must not use a
package-global “current conn”.

### 7.5 Late callbacks, cancellation, and races

The hard cases are the same ones `Manager.abandonPending` handles, one layer
down:

- **Context expires during SDP/open.** `Dial` calls `d.cancel()`, which posts a
  loop job: mark `cancelled`, close any channel already opened, remove the dial
  from the map, release retained objects. A later `openComplete` sees
  `cancelled`, closes the channel, and never calls `deliver`.
- **Open completes just as `Dial` times out.** `finish` and `cancel` both run
  on the loop thread; use a `sync.Once`/state check so exactly one wins. If
  cancel wins, the channel is closed in the callback; if finish wins, the
  result is buffered and `Dial` may already have returned. In that case the
  conn is closed by the cancel path or by `Manager`'s abandoned drain. No raw
  connection may be left open and undelivered.
- **`deliver` races with `Manager.Close`.** `deliverConn` already closes the
  raw conn when the manager is closed (`manager.go:327-335`). The Darwin side
  must not retain a second owner after delivering.
- **`platform.Close` while a dial is waiting.** Close `platform.done`; every
  waiting `Dial` selects it and returns. The loop job then sweeps channels.
- **Data before open complete.** The KDE Connect peer may write immediately
  when the RFCOMM channel opens, but the callback order should be
  open-complete → data. If Phase 0 shows data can precede open-complete, buffer
  it in the dial state (bounded by the same 1 MiB rule) or close the link; do
  not drop it silently. This is an open question until measured.
- **Double close.** The remote `rfcommChannelClosed` and the local
  `closeChannel` can both happen. The adapter must count closes and call the
  OS close at most once; the conn's `sync.Once` does the Go-side part.

### 7.6 Write path: prefer asynchronous channel writes

Candidate APIs:

- `writeSync:length:` returns `IOReturn` and reports partial progress only by
  return code, not by a byte count. It may block the run-loop thread under
  baseband flow control, stalling every other Bluetooth operation.
- `writeAsync:length:refcon:` plus
  `rfcommChannelWriteComplete:refcon:status:` returns immediately and completes
  on the run-loop. It needs the buffer to stay alive until the completion
  callback, and it does not report a partial byte count.

Plan: implement the Darwin `writeChunk` with the asynchronous API as the
primary path, with one outstanding write per `rfcommConn` (already serialized
by `writeMu`). The adapter copies the chunk into a platform-owned buffer,
submits it with a unique `refcon`, and completes the waiting goroutine from
`rfcommChannelWriteComplete`. This keeps the run loop responsive and lets
`Close` schedule the OS channel close even if a write is outstanding. If
Phase 0 shows the async completion is unreliable, fall back to `writeSync`
only if the evidence also shows it returns under flow control; otherwise stop
and report. Do not ship a transport whose run loop can be permanently wedged by
one radio.

The async completion reports `status`, not `n`. `writeChunk` therefore returns
either `(len(chunk), nil)` or `(0, err)` from the OS path; the `0 < n < len`
partial-progress contract exists for the fake channel and for any future
sync path, and `rfcommConn` must handle it correctly.

### 7.7 MTU and payload continuity

- `rfcommConn.Write` chunks to `mtu`; the mux frame (4 KiB + 19-byte header)
  will typically require several RFCOMM writes. Never pass more than the
  reported MTU to the OS API, and never pass more than `0xffff` (the API's
  UInt16 length).
- A 4 KiB mux frame is not a single RFCOMM packet. Partial progress across
  chunks is normal and must preserve byte order.
- `getMTU` may return a value that includes protocol overhead rather than the
  usable payload. Phase 0 #7 must record the largest write that the phone
  accepts without truncation; use that measured value if it differs from
  `getMTU`. Do not infer it from the RFCOMM specification.

## 8. Shared-code integration and exact changes

### 8.1 `platform_darwin.go`

Delete the `unsupportedPlatform` implementation and the “not implemented”
messages. Add the real `darwinPlatform` implementation described above. Keep
`Backend() string { return "IOBluetooth" }`.

`newPlatform` must no longer return `ErrUnsupported` on a supported Mac; it can
still return a wrapped framework-load or run-loop error. `Probe` must no longer
wrap `ErrUnsupported`.

### 8.2 Other shared code

- `internal/bluetooth/platform.go`: update the package comment. No interface
  change; `Export`/`Register`/`WatchOwner` semantics differ per platform, which
  is already the design.
- `internal/bluetooth/manager.go`: no change to `Connect`, `deliverConn`,
  `routeLink`, `abandonPending`, `newLink`, or `NormalizeAddress`. A Darwin-
  specific comment near `deliverConn` may state the canonical-address
  invariant.
- `internal/daemon/bluetooth.go`: replace “bluetooth profile is not registered”
  with “bluetooth backend is not available”; update the BlueZ-specific comment
  on `bluetoothAvailable`. Do not change the dial/handshake logic.
- `internal/daemon/transport_handshake.go`: update the comment that says the
  identity is safe because “BlueZ RequireAuthentication already binds” the
  link. On macOS the equivalent gate is the backend's `isPaired` check before
  the open; the certificate pin remains the real authentication.
- `internal/doctor/doctor.go`: no logic change. Confirm that a Darwin `Probe`
  failure is non-optional and names the power/permission reason.
- `internal/transport/*`: no change.
- `internal/plugins/sftp/*`: no change.

### 8.3 Things that must not change

- `Mux` framing, credit window, 4 KiB channel buffer, pool ownership.
- `StreamConn`, `PayloadLink`, or payload size caps.
- The identity/TLS/certificate policy and `finishConnection` ordering.
- The packet pool or the single device writer.
- The `[bluetooth]` config schema, defaults, or `prefer = "lan"`.
- Any incoming SDP registration or channel-open notification (Phase 5).

### 8.4 Documentation

Phase 4 makes the “macOS stub / not implemented” statements false. Update them,
without claiming more than the phase delivers:

- `AGENTS.md`: `internal/bluetooth` map entry and the Bluetooth Known Gap
  (“BlueZ-bonded” → “OS-bonded: BlueZ on Linux, IOBluetooth on macOS”; still
  experimental/opt-in; incoming and recovery not complete).
- `docs/MACOS_SUPPORT.md` and `docs/MACOS_TESTING.md`: outgoing-only status,
  the System Settings bond requirement, the permission/launch caveat, and the
  manual checklist.
- `packaging/kcd.example.toml`: the Bluetooth comment no longer says BlueZ
  only.
- `docs/PERFORMANCE.md`: record the Phase 0 MTU and throughput figures and how
  they were measured, if they meaningfully differ from Linux.

Do not add a launchd plist or change defaults in this phase.

## 9. Timeouts, cancellation, and shutdown

| Operation | Bound | Owner | On expiry |
|---|---|---|---|
| Overall manual/reconnect dial | `bluetooth.connect_timeout` (default 15 s) via `DialBluetooth` | `daemon/bluetooth.go:146-152` | `Dial` returns wrapped `ctx.Err`; pending attempt is removed |
| Hard open ceiling | `rfcommOpenTimeout` (20 s) only when the caller supplied no deadline | Darwin backend | fail the dial; do not deliver |
| `Manager` wait for delivery | caller `ctx` | `Manager.Connect` | move pending → abandoned; `abandonPending` closes a late link |
| Settle delay | `bluetooth.settle_delay` (default 500 ms) | `Manager.deliverConn` | `m.done` closes the raw conn |
| Handshake | `network.handshake_timeout` | `HandleBluetoothConnection` | close the conn; mux fails; reconnect loop backs off |
| Platform shutdown | 2 s | `darwinPlatform.Close` | log and continue; LAN shutdown must not hang |
| Abandoned drain | 5 s | `Manager.abandonPending` | close the late link if it arrives |

No idle ticker, scan, or keepalive is added. The only timers are bounded to an
active operation (SDP/open/ctx/handshake).

Shutdown ordering:

1. `daemon.Run` cancels the daemon context.
2. `Manager.Close` sets `closed`, cancels `lifecycleCtx`, fails pending waits,
   closes every `Link` (which closes the mux and therefore `rfcommConn`).
3. `Manager.Close` calls bounded `Unregister` (no-op on Darwin), `Unexport`
   (no-op), then `platform.Close`.
4. `darwinPlatform.Close` closes `done`, cancels dials, closes any remaining
   channels, stops the run loop, releases delegates, and returns within 2 s.
5. No callback may fire after the delegate is released. Phase 3 owns this
   ordering; Phase 4 must not release a delegate while its channel is open.

## 10. Test matrix

### A. `rfcommConn` fake-channel tests (neutral, run on Linux)

Fake channel records every chunk, can block, can return partial progress, and
counts closes. Tests must use channels/`select` with bounded waits, not
`time.Sleep` for synchronization. Suggested names:

| Test | Assertion |
|---|---|
| `TestRFCOMMConnReadPartial` | Small `Read` buffers return `n < chunk` with nil error; `io.ReadFull` reconstructs the stream |
| `TestRFCOMMConnReadQueuedThenRemoteEOF` | A final chunk queued before a clean remote close is returned, then `io.EOF` |
| `TestRFCOMMConnRemoteCloseError` | A status close returns the wrapped status after draining |
| `TestRFCOMMConnLocalCloseDiscardsQueue` | A blocked/short read returns `net.ErrClosed` promptly |
| `TestRFCOMMConnOverflowCloses` | Feeding more than `rfcommInboundCap` closes exactly once and returns `errRFCOMMOverflow`; no unbounded growth |
| `TestRFCOMMConnZeroLengthDataIgnored` | A zero-length callback does not wake a reader with a bogus result |
| `TestRFCOMMConnPartialWrite` | Fake returns `n < len` repeatedly; `Write` returns full length and the byte order is exact |
| `TestRFCOMMConnZeroProgressWrite` | `(0, nil)` returns `io.ErrShortWrite`; no spin |
| `TestRFCOMMConnWriteErrorMidStream` | Returns the bytes written before the error plus the error; later calls fail closed |
| `TestRFCOMMConnMTUChunking` | `mtu=990`, write 4096 → chunks `990,990,990,990,136`; no chunk exceeds MTU or `0xffff` |
| `TestRFCOMMConnBadMTU` | `mtu <= 0` is rejected at construction; a huge MTU is clamped to `0xffff` |
| `TestRFCOMMConnCloseDuringRead` | A blocked read returns immediately on `Close` |
| `TestRFCOMMConnCloseDuringWrite` | A blocked write returns immediately on `Close`; releasing the fake afterwards does not deliver late data |
| `TestRFCOMMConnReadDeadline` | No data + `SetReadDeadline` → `errors.Is(err, os.ErrDeadlineExceeded)`; a later read works after clearing |
| `TestRFCOMMConnWriteDeadline` | Blocked fake + deadline → partial count plus `os.ErrDeadlineExceeded` |
| `TestRFCOMMConnDoubleClose` | `Close` twice calls the fake close once; remote close followed by local close does not double-close |
| `TestRFCOMMConnAddresses` | `Network() == "bluetooth"`, `RemoteAddr` is the canonical address, `LocalAddr` is non-nil |
| `TestRFCOMMConnNoPerConnGoroutines` | Structural: the adapter starts no goroutines; blocked operations still exit on `Close` |

Deadline tests are inherently time-based; use a 20–50 ms deadline and assert
the error type, not a wall-clock duration.

### B. Manager/fake-platform tests (Linux)

The existing `fakeRegistrar` (`lifecycle_test.go:14-104`) already implements
`Dial`. Extend it with a `dialFn` or a new `fakePlatform` that calls the stored
`deliver` callback. Cover:

| Test | Assertion |
|---|---|
| `TestManagerConnectDeliversBeforeDialReturns` | `Dial` receives the canonical address, calls `deliver` with a `net.Pipe`/fake conn, `Connect` returns the link |
| `TestManagerConnectAsyncDelivery` | `Dial` returns nil, delivery arrives later, `Connect` still returns the link |
| `TestManagerConnectTimeoutClosesLateLink` | `Connect` ctx expires; a late link is closed by `abandonPending` and never installed |
| `TestManagerConnectDialErrorClearsPending` | `Dial` returns an error; a subsequent `Connect` is allowed (no stuck pending entry) |
| `TestManagerConnectAddressInvariant` | `Dial` is called once per canonical address, including hyphen/whitespace input |
| `TestManagerConnectRejectsDuplicate` | A second `Connect` while pending/linked fails with the existing messages |
| `TestManagerCloseFailsPending` | `Manager.Close` wakes a waiting `Connect` with nil and does not leak the conn |

The existing `routeLink` tests already cover stale/abandoned routing; do not
duplicate them. Add one case that the Darwin-style late delivery (after a
timeout, while a new attempt is pending) follows `TestRouteLinkDropsLateAttempt`
semantics.

### C. Address conversion tests (Linux)

Table tests for `macOSAddressString`: uppercase canonical, lowercase canonical,
already hyphenated input (rejected or normalized explicitly—choose one and
document), whitespace, too short/long, EUI-64, multicast/broadcast. The shared
`NormalizeAddress` already accepts hyphen input, so the Darwin converter should
accept only the canonical output to avoid two normalization layers.

### D. Darwin static checks (Linux, cross-compile)

```sh
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go test -c -o /dev/null ./internal/bluetooth
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go test -c -o /dev/null ./internal/bluetooth
GOOS=darwin GOARCH=arm64 go vet ./internal/bluetooth ./internal/daemon
GOOS=darwin GOARCH=amd64 go vet ./internal/bluetooth ./internal/daemon
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go list -deps ./internal/bluetooth | grep -E 'godbus|runtime/cgo'
# must print nothing
```

These prove compilation and type correctness only. They do not run the Darwin
tests. State that explicitly in the implementation report.

### E. Full Linux checks

```sh
gofmt -l .
go test -count=1 ./...
go test -race -count=1 ./internal/bluetooth ./internal/daemon   # CI; needs a C compiler
go vet ./...
golangci-lint run
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build ./cmd/kcd
```

If this container still has no C compiler, record `-race` as not run, not as
passed.

### F. Physical Android checks (user, not claimed by the agent)

Preconditions: phone paired in **System Settings → Bluetooth**, KDE Connect
Bluetooth enabled on the phone, daemon started with `[bluetooth] enabled =
true`, `prefer` left at its default. Run the daemon in the foreground for logs.

| ID | Case | Expected |
|---|---|---|
| P1 | `kcd doctor` | `Bluetooth (IOBluetooth)` passes with the controller on |
| P2 | Fresh KDE Connect pairing: `kcd pair --bluetooth AA:BB:...` | Pair request reaches the phone; accepting pairs; `kcd devices` shows `bt:AA:BB:...` |
| P3 | `kcd connect --bluetooth AA:BB:...` on a paired device | Link opens; handshake succeeds; `kcd devices --connected` includes the device |
| P4 | Ping / battery / notification | Round-trip packets flow; no mux read/write errors in the log |
| P5 | `devices.json` | `Transport: "bluetooth"`, canonical `BluetoothAddress`, pinned `CertFP` unchanged |
| P6 | Restart the daemon, phone still bonded | `StartBluetoothReconnects` redials and reconnects without manual `kcd connect` |
| P7 | Phone Bluetooth off → on | Session drops; the per-device reconnect loop redials successfully when the radio returns |
| P8 | Phone out of range → back | Reconnect attempts back off; a later attempt succeeds; no daemon restart |
| P9 | Phone not OS-bonded | `kcd connect` fails with “not paired/bonded in macOS Bluetooth settings”; no crash |
| P10 | KDE Connect Bluetooth setting off | Clear “service not found” error; no guessed channel |
| P11 | SFTP packet over Bluetooth | `ignoring SFTP negotiation over Bluetooth` once; no mount attempt |
| P12 | 1 MiB payload / large clipboard | Transfer completes or fails with a precise size/short-write error; MTU chunking never truncates |

Capture for the report: `sw_vers`, Mac model, `system_profiler
SPBluetoothDataType`, phone model/Android/KDE Connect version, exact commands,
relevant `kcd` log lines (redact addresses if desired), and whether the phone
stayed connected for at least 30 seconds after P3.

Do not mark P1–P12 complete from a simulator, a Linux host, or source
inspection.

## 11. Gate: Phase 0 #4 evidence and failure handling

Phase 4 requires the Phase 0 #4 row to be filled with real Mac/Android evidence
in `IMPLEMENTATION.md`. Minimum acceptable evidence:

| Evidence | What must be recorded |
|---|---|
| E1 Environment | macOS version/build, Mac model, phone model, Android version, KDE Connect version, whether the phone is paired in System Settings |
| E2 SDP | The KDE Connect UUID used, `performSDPQuery:` return/status, whether a service record was found, and the resolved RFCOMM channel ID |
| E3 Open | `openRFCOMMChannelAsync:withChannelID:delegate:` return code and `rfcommChannelOpenComplete:status:` for the real KDE Connect service |
| E4 MTU | The MTU value, the API that reported it, and the largest write accepted without truncation |
| E5 Writes/throughput | Results for 1 B, 128 B, 990 B, 4096 B and 1 MiB writes; partial-write behaviour; sustained bytes/second (median of three) |
| E6 KDE Connect acceptance | The phone accepted the link and kept it for at least 30 s; identity/version bytes were exchanged; no immediate drop |
| E7 Bond/address | `isPaired` result for the phone, the exact `addressString` format, and whether the opened channel's device matched the requested address |

If E2–E7 are absent, or if E6 only proves an echo service rather than KDE
Connect, Phase 4 is blocked.

Failure handling:

| Failure | Action |
|---|---|
| Phase 0 #1 (purego callbacks) fails | Phase 3 cannot exist; stop Phase 4. Evaluate the helper-process fallback only with a written comparison and user review |
| Phase 0 #3 (permission/launch context) fails | Stop; report which launch contexts prompt/deny/crash. Do not make KCDBar or an app bundle silently mandatory |
| Phase 0 #4 open fails (nonzero status/IOReturn) | Stop; report the status and the exact calls. No transport code |
| SDP finds no KDE Connect service | Confirm the phone setting and UUID; if Android does not advertise it, outgoing is impossible; stop |
| MTU is unavailable or 0 | Do not guess. If Phase 0 measured a safe payload size on the real phone, use that measured value with a comment; otherwise stop |
| Partial writes truncate or `writeAsync` never completes | Stop and report; never ship silent truncation or a wedged run loop |
| KDE Connect drops the link after open | Capture phone logs; if the protocol or direction is incompatible, stop and report. Do not “fix” it by guessing a channel or framing |
| Phase 4 physical P2/P3 fails although #4 passed | Keep `[bluetooth] enabled = false` as the default, leave LAN untouched, record the exact failure, and do not mark Phase 4 complete |

A pass on #4 is necessary but not sufficient: P2–P5 and P9–P11 must also pass
before the implementation report can say Phase 4 is delivered.

## 12. Risks

| Risk | Impact | Mitigation |
|---|---|---|
| macOS permission is tied to the launch context | Outgoing fails or is silently denied under launchd | Phase 0 #3; report the supported launcher; keep LAN alive; do not add launchd in this phase |
| `isPaired` is not a reliable bond indicator | An unbonded or wrong device could be dialled | Phase 0 E7; cross-check `+pairedDevices` if needed; the certificate pin remains the authentication |
| SDP cache/API differences | No channel ID, or a stale record | Query with a bound; fail closed; no guessed channel |
| `writeSync` blocks the run loop | One wedged radio stalls all Bluetooth | Prefer `writeAsync` with one outstanding write; `Close` releases Go callers; document the residual OS-call limitation |
| MTU/overhead mismatch | Truncated or rejected writes | Use the measured safe size from Phase 0; test chunk boundaries; never exceed `0xffff` |
| Callback after cancellation | Delivers a link the manager no longer wants, or uses freed objects | Per-dial `sync.Once` state, map removal, close-on-late-open, Phase 3 release ordering |
| 1 MiB queue per link | Memory growth with many links | Bounded per link; overflow closes; the mux already caps in-flight data |
| Android-only peer scope | Users expect iOS | Document Android-only; do not advertise otherwise |

## 13. Ordered implementation checklist

1. Confirm the Phase 0 decision table has #1, #3, and #4 passes with the E1–E7
   evidence above; paste the evidence into `IMPLEMENTATION.md`. Stop if not.
2. Confirm the Phase 3 bridge provides the run-loop thread, typed `objc`
   calls, delegate-class creation, `post`/`invoke`, retain/release, and bounded
   shutdown. Stop if it is not merged.
3. Add `rfcommChannel` and `rfcommConn` in `rfcommconn.go` (no build tag) with
   the semantics in section 6.
4. Add `rfcommconn_test.go` fake-channel tests from matrix A; run them on
   Linux first.
5. Add `macOSAddressString` and its table test; keep `NormalizeAddress` as the
   only public canonical form.
6. Add the Darwin channel adapter (`rfcommconn_darwin.go`) with data/close
   callbacks, per-channel close-once, and `writeAsync`-or-`writeSync` per
   section 7.6.
7. Add `iobluetooth_darwin.go`: framework load, `deviceWithAddressString:`,
   `isPaired`, SDP query, service UUID/channel resolution, open, address
   verification, MTU.
8. Add `outgoing_darwin.go`: the per-dial state machine, delegate instance and
   `self` registry, timeout/cancel/late-callback handling, `deliver` call.
9. Replace `platform_darwin.go`'s `unsupportedPlatform` with `darwinPlatform`;
   implement `Register`, registrar no-ops, `WatchOwner`, `Dial`, `Close`, and
   the one-time `adapter` warning.
10. Update Darwin `Probe` and remove `ErrUnsupported` from the supported-Mac
    path; keep it for other platforms.
11. Update the comments/wording in `platform.go`, `daemon/bluetooth.go`, and
    `transport_handshake.go`; do not change their logic.
12. Add the Manager/fake-platform tests from matrix B.
13. Run `gofmt`, the focused Linux tests, `go test ./...`, `go vet ./...`,
    `golangci-lint run`, and the Linux static build.
14. Run the Darwin cross-builds, `go test -c`, `go vet`, and the dependency
    check from matrix D; record the actual output.
15. Update `AGENTS.md`, `docs/MACOS_SUPPORT.md`, `docs/MACOS_TESTING.md`,
    `packaging/kcd.example.toml`, and `docs/PERFORMANCE.md` only to the extent
    Phase 4 actually delivers.
16. Run the physical P1–P12 checklist; record results separately. Do not claim
    them from the Linux container.
17. Append the Phase 4 section to
    `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md` with files,
    behaviour, checks that ran, and the still-unverified items.
18. Update `bridge.md`/`handoff.md` for the next phase. Do not commit, push, or
    stage unrelated artwork unless the user asks.

## 14. Open questions

1. **`isPaired` vs `+pairedDevices`:** Which call reliably reflects the System
   Settings bond for a phone that is paired but currently disconnected? Does it
   ever return true for a temporary pairing that is not a real bond?
2. **SDP API shape:** Does `performSDPQuery:` need a delegate method exactly
   named `sdpQueryComplete:status:`? Does `getServiceRecordForUUID:` require
   the query first, and does it return nil for a cached but stale record?
3. **MTU:** Does `getMTU` return the usable payload size or a value that
   includes RFCOMM overhead? Is it valid immediately after open-complete? What
   does a real Android phone accept without truncation?
4. **Async vs sync writes:** Does `writeAsync` complete reliably for every
   chunk, preserve ordering, and report failures? If not, does `writeSync`
   return under baseband flow control, or can it pin the shared run loop?
5. **Callback order:** Can `rfcommChannelData:data:length:` fire before
   `rfcommChannelOpenComplete:status:` for an outgoing channel? If yes, should
   Phase 4 buffer a bounded prefix or close the link?
6. **`rfcommChannelClosed:` on local close:** Does it fire when we call
   `closeChannel`? The adapter must not double-close or log a remote failure for
   a local shutdown.
7. **Permission trigger:** Which call triggers the TCC prompt, what does denial
   look like (empty list, error, crash), and does the daemon's real launch
   context get the same answer as the Phase 0 spike?
8. **Controller-off behavior:** Should `Register` fail when Bluetooth is off
   (accurate `Available`, no recovery until Phase 6), or should the daemon stay
   “available” and fail each dial? This plan chooses fail-fast; confirm that
   this is the desired user-visible behavior.
9. **Phone state:** Does Android accept an outgoing RFCOMM connection while the
   phone is locked or KDE Connect is backgrounded, and does the KDE Connect
   Bluetooth setting need to be on for the SDP record to exist?
10. **Stream identity:** Does `getDevice` + `addressString` on the opened
    channel always return the requested phone, or should the backend retain the
    `IOBluetoothDevice` object and compare object identity?

Do not resolve these by guessing. Record the observed answer from the Phase 0/3
spike or the physical test in `IMPLEMENTATION.md`.
