# Phase 3 — Objective-C / CoreFoundation bridge implementation plan

Status: **plan only — not started, not authorized.**
Date: 2026-12-07
Owner: OpenCode
Brief: [`docs/feature/macos-bluetooth-transport.md`](../../feature/macos-bluetooth-transport.md)
Parent plan: [`docs/MACOS_BLUETOOTH_PLAN.md`](../../MACOS_BLUETOOTH_PLAN.md)
Phase 0/1/2 report: [`IMPLEMENTATION.md`](IMPLEMENTATION.md)
Read-only scope: this document adds no production code, changes no existing file,
and stages or commits nothing.

> **Evidence status.** This plan was written from source inspection only. No
> macOS framework was loaded, no Darwin binary was executed, no native test was
> run, and no Android phone was involved. Every macOS / IOBluetooth / Objective-C
> API name below is a **candidate**, marked `[u]` (unverified), until Phase 0
> records the exact selector, signature, and type encoding on the target Mac.
> The Linux-side checks listed in §7 are checks to run during Phase 3, not
> results.

## 1. Gate: do not start Phase 3 until Phase 0 #1 and #3 pass

Phase 3 is the first phase that depends on native callback and permission
behavior. **No bridge code may be merged, and no `platform_darwin.go` change may
be made, until the evidence below is recorded in
[`IMPLEMENTATION.md`](IMPLEMENTATION.md) and reviewed.**

### 1.1 Required evidence

| Gate | What must be proved | Exact evidence to attach |
|---|---|---|
| **Phase 0 #1** — purego callback safety | A Go-created Objective-C delegate class receives IOBluetooth callbacks on the dedicated locked run-loop thread, repeatedly, without crashing or dropping callbacks. | Mac model + macOS build; `go version`; spike source revision; command line; callback log showing the selector, channel pointer, and executing thread (e.g. `pthread_main_np()` `[u]` false); `method_getTypeEncoding` `[u]` output for every implemented selector; 100/100 repeated runs; a close test showing **no callback after close/release**; notes on `CFRunLoopPerformBlock` `[u]` or `CFRunLoopSourceCreate` `[u]`, whichever the spike proves. |
| **Phase 0 #3** — usable permission context | At least one launch context can make the first IOBluetooth call, receive the Bluetooth permission prompt, and list paired devices. The daemon's intended launch context is one of the proven contexts. | Permission matrix for Terminal, `.app` bundle, and launchd: exact prompt text, allow/deny, whether the list succeeded, crash/kill behavior, relevant `log stream` lines, bundle ID and `Info.plist` usage strings for the `.app` case, and the chosen supported launch context. A launchd denial is a fail, not an inference. |

`IMPLEMENTATION.md` currently says Phase 3 needs #1, #3, #4, and #6. This task
explicitly gates Phase 3 on **#1 and #3**. The stricter wording must be
reconciled before implementation starts: #4 (outgoing RFCOMM) is a hard gate for
Phase 4, and #6 (incoming bond gate) is a hard gate for Phase 5. Phase 3 itself
may produce no link.

### 1.2 Decision rules

- **#1 fails** (callbacks do not fire, fire on the wrong thread, crash, or lose
  callbacks under repetition): stop. Evaluate the helper-process fallback in
  §1.3 with a written comparison and user review. Do not hand-roll a different
  ABI in production.
- **#3 fails** (no context gets permission): stop. Report which contexts prompt,
  deny, or crash. If only an app bundle works, the product decision is whether
  the daemon must run from an app bundle. Do not silently make KCDBar required,
  do not add a launchd plist that is known to be denied, and do not weaken TCC
  or SIP.
- **#1 passes but `CFRunLoopPerformBlock` `[u]` is unusable**: try the
  `CFRunLoopSourceCreate` `[u]` design (§4.7) inside the spike before falling
  back to the helper.
- **#1 and #3 pass, #4/#6 fail later**: Phase 3 can still land; Phase 4 becomes
  outgoing-only or stops, and Phase 5 does not ship incoming.
- Every gate result goes into the decision table in `IMPLEMENTATION.md` and the
  newest `bridge.md` entry. "Not run" is a valid entry; "assumed" is not.

### 1.3 Fallback if purego fails: helper process (`kcd-btd`)

If purego cannot safely create/receive delegate callbacks, or the callback ABI
cannot be expressed without cgo:

- A small Swift/Objective-C helper (`kcd-btd`) owns IOBluetooth, the run loop,
  delegates, SDP, and RFCOMM.
- It exposes a Unix-domain socket carrying framed raw RFCOMM bytes plus a
  minimal control protocol (open/close/status). The Go side implements the
  existing `platform` seam by dialing that socket; `rfcommConn` becomes a plain
  socket wrapper. `Mux`, `StreamConn`, `PayloadLink`, the handshake, registry,
  and all daemon logic stay unchanged.
- Costs: a second binary to build, sign, ship, launch, supervise, and version;
  a second process boundary and its failure modes; permission is now tied to
  the helper's launch context; packaging must decide whether it lives in
  KCDBar.app or beside the daemon.
- Do **not** build it in Phase 3. Produce a written comparison (binary size,
  signing/notarization, launch context, update path, crash containment, socket
  framing/security) and get user approval first.

## 2. Current `platform` seam and the IOBluetooth mapping

The Phase 2 split is in the working tree. The shared side is already the right
shape: `Manager` owns links, pending dials, connect locks, address
normalization, mux creation, routing, and owner-loss cleanup. The macOS backend
only has to produce a raw `net.Conn` and call `deliverConn`.

### 2.1 Seam contract as it exists

| File / symbol | Current behavior | Phase 3 action | Phase 4/5 action |
|---|---|---|---|
| `internal/bluetooth/platform.go` — `platform` interface | `Export`, `Register`, `Unregister`, `Unexport`, `WatchOwner`, `Dial`, `Close`. | **No signature change.** | Implement in the Darwin backend. |
| `internal/bluetooth/platform.go` — `profileRegistrar` | BlueZ-oriented seam for export/registration and owner loss/return. | No change. | `Export` becomes a no-op or stores the shared `*profile`; `WatchOwner` becomes a controller-power/availability stream. |
| `internal/bluetooth/platform.go` — `profile` | Shared object handed to the platform. | No change. | The macOS backend may ignore it (incoming is Phase 5) or use it for a future callback shim. |
| `internal/bluetooth/manager.go` — `NewManager` | Calls `newPlatform(adapter, logger, m.deliverConn)`. | No change. | `newPlatform` returns the IOBluetooth backend instead of the unsupported stub. |
| `internal/bluetooth/manager.go` — `Connect` | Normalizes the address, takes the per-address lock, registers a pending channel, calls `platform.Dial`, waits for `deliverConn`. | No change. | `platform.Dial` performs device lookup, bond check, SDP, and RFCOMM open; it must honor `ctx` and must not deliver after cancellation. |
| `internal/bluetooth/manager.go` — `deliverConn` / `routeLink` / `newLink` | Shared: settle delay, stale-link replacement, pending/abandoned routing, mux creation. | No functional change. | No change; this is the reuse point. |
| `internal/bluetooth/manager.go` — `NormalizeAddress` | `net.ParseMAC`, six bytes, canonical `AA:BB:CC:DD:EE:FF`. It already accepts hyphen-separated MACs. | Add tests to lock the accepted input forms. | No change. The backend converts canonical → macOS format only. |
| `internal/bluetooth/manager.go` — `handleOwnerLoss` / `scheduleReregister` | Shared owner-loss cleanup and bounded re-registration. | No change. | Map macOS controller-off / sleep events to `handleOwnerLoss` in Phase 6; Phase 4 may emit only an initial power state. |
| `internal/bluetooth/platform_darwin.go` — `Backend` | Returns `"IOBluetooth"`. | No change. | No change. |
| `internal/bluetooth/platform_darwin.go` — `Probe` | Returns `ErrUnsupported` with "not implemented on macOS yet". | **Keep unchanged.** Do not advertise an incomplete transport. | Implement real power/permission probe in Phase 4. |
| `internal/bluetooth/platform_darwin.go` — `unsupportedPlatform` / `newPlatform` | Typed unsupported stub. | **Keep for Phase 3** so `kcd doctor` stays truthful and daemon startup keeps LAN alive. | Replace with `iobluetoothPlatform`; `newPlatform` opens the bridge. |
| `internal/bluetooth/platform_other.go` | `!linux && !darwin` unsupported stub. | No change. | No change. |
| `internal/daemon/bluetooth.go` — `startBluetooth` / `DialBluetooth` | Already platform-neutral. It logs `ErrUnsupported` at info and continues LAN; other errors are warnings. | No change. | No change; verify the macOS errors are clear and non-fatal. |
| `internal/doctor/doctor.go` — `checkBluetoothConfig` | Names the backend and treats `ErrUnsupported` as optional. | No change. | `Probe` becomes meaningful; doctor text must say outgoing-only until Phase 5. |

### 2.2 Method-by-method mapping

| `platform` method | Phase 3 | Phase 4/5 macOS implementation |
|---|---|---|
| `Export(*profile)` | Unsupported stub remains. | No D-Bus object to export; return nil or remember the shared profile for Phase 5. |
| `Register(ctx)` | Unsupported stub remains. | Phase 4: require bridge open + controller powered; set available only after success. Phase 5: publish the SDP record and register incoming notifications. No timer. |
| `Unregister(ctx)` | Unsupported stub remains. | Remove the SDP record/incoming notification (Phase 5), stop new dials, honor `ctx`, idempotent. |
| `Unexport()` | Unsupported stub remains. | Release any remembered profile; no-op otherwise. |
| `WatchOwner(ctx)` | Unsupported stub remains. | Phase 4: emit the initial controller-power fact once; Phase 6: controller power/sleep/wake notifications. Never poll. |
| `Dial(ctx, address)` | Unsupported stub remains. | Look up the device, require `isPaired` `[u]`, perform SDP, open RFCOMM, deliver the `net.Conn`; honor `ctx` and never deliver after cancellation. |
| `Close()` | Unsupported stub remains. | Close all channels, remove SDP/notifications, stop the run loop, release the delegate, bounded shutdown. |

### 2.3 Target Darwin backend shape (Phase 4; sketched here so Phase 3 lands the right primitives)

```go
// internal/bluetooth/platform_darwin.go (Phase 4 replacement, sketch)
type iobluetoothPlatform struct {
    bridge  *macbridge.Bridge
    deliver func(address string, raw net.Conn, incoming bool)
    logger  log.Logger
    adapter string
    // registration state is guarded by Manager.registerMu, not here.
}

func newPlatform(adapter string, logger log.Logger, deliver func(string, net.Conn, bool)) (platform, error) {
    bridge, err := macbridge.Open(logger)
    if err != nil {
        return nil, fmt.Errorf("bluetooth: open IOBluetooth: %w", err)
    }
    if strings.TrimSpace(adapter) != "" {
        logger.Warn("bluetooth: adapter is ignored on macOS; the single controller is used")
    }
    return &iobluetoothPlatform{bridge: bridge, deliver: deliver, logger: logger, adapter: adapter}, nil
}

func (p *iobluetoothPlatform) Export(*profile) error { return nil }
func (p *iobluetoothPlatform) Register(ctx context.Context) error {
    // Phase 4: require the controller to be powered and the bridge usable.
    // Phase 5: additionally publish the KDE Connect SDP record and register
    // incoming channel-open notifications.
    return nil
}
func (p *iobluetoothPlatform) Unregister(ctx context.Context) error {
    // Phase 4: stop accepting new dials. Phase 5: remove the SDP record and
    // incoming notification. Must be idempotent and honor ctx.
    return nil
}
func (p *iobluetoothPlatform) Unexport() error { return nil }
func (p *iobluetoothPlatform) WatchOwner(ctx context.Context) (<-chan bool, func(), error) {
    // Phase 4: emit the initial controller-power state once; no timer. Phase 6:
    // controller power / sleep / wake notifications.
    return nil, nil, ErrUnsupported
}
func (p *iobluetoothPlatform) Dial(ctx context.Context, address string) error {
    conn, err := p.bridge.Dial(ctx, address)
    if err != nil {
        return err
    }
    if ctx.Err() != nil {
        _ = conn.Close()
        return fmt.Errorf("bluetooth: dial %s: %w", address, ctx.Err())
    }
    p.deliver(address, conn, false)
    return nil
}
func (p *iobluetoothPlatform) Close() error { return p.bridge.Close() }
```

No raw Objective-C pointer appears in this file. The shared `platform`
interface continues to see only `net.Conn`, addresses, and errors.

## 3. Target file layout

Create one new internal package, `internal/bluetooth/macbridge`, rather than
putting the runtime bridge directly in `package bluetooth`. Reasons:

- The raw `objc.ID` / `objc.SEL` values stay inside the Darwin files of one
  package and never appear in the shared platform interface.
- Pure-Go pieces (address conversion, queue lifecycle, callback table, fake
  `rfcommConn`) live in untagged files, so `go test ./...` **on Linux** exercises
  them. A package containing only `//go:build darwin` files would make those
  tests invisible to the Linux CI container.
- Exported package identifiers avoid the `unused` linter firing on a bridge that
  Phase 4 has not wired yet.

If maintainers prefer the parent plan's in-package filenames, the same code can
live in `internal/bluetooth/{addr,jobqueue,objc_darwin,runloop_darwin,delegate_darwin,iobluetooth_darwin}.go`; the seam mapping and tests are unchanged. The subpackage
is recommended because of the test/lint split.

| File | Build | Contents |
|---|---|---|
| `internal/bluetooth/macbridge/doc.go` | none | Package doc; explains purego-only, no cgo, and that all names are Phase 0 candidates. |
| `internal/bluetooth/macbridge/errors.go` | none | `ErrBridgeClosed`, `ErrQueueOverflow`, `ErrNotPaired`, `ErrNoService`, `ErrNotPowerOn`, `ErrCallbackUnavailable`; all wrapped by callers. |
| `internal/bluetooth/macbridge/address.go` | none | `Format` (`FormatColon`, `FormatHyphen`), `CanonicalToDarwin`, `DarwinToCanonical`, strict six-byte parsing. |
| `internal/bluetooth/macbridge/queue.go` | none | `jobQueue`, `lifecycle`, `callbackTable`; cancellation, close, FIFO, no callback after close. |
| `internal/bluetooth/macbridge/rfcommconn.go` | none | `channel` interface, `rfcommConn` implementing `net.Conn`; bounded read queue, overflow close, write chunking, deadlines. |
| `internal/bluetooth/macbridge/runloop.go` | none | `loop` interface used by the bridge and by fakes; `loopState` lifecycle. |
| `internal/bluetooth/macbridge/objc_darwin.go` | darwin | Framework loading, class/selector cache, typed `send` helpers, `NSString` `[u]` conversion, retain/release, autorelease-pool helpers. |
| `internal/bluetooth/macbridge/runloop_darwin.go` | darwin | `runtime.LockOSThread`, `CFRunLoopRun` `[u]`, job posting, stop/join, shutdown ordering. |
| `internal/bluetooth/macbridge/delegate_darwin.go` | darwin | Phase 3: delegate class registration, package-level callback functions, dispatch into the callback table. |
| `internal/bluetooth/macbridge/iobluetooth_darwin.go` | darwin | Phase 4/5: device lookup, paired list, bond check, SDP query/channel discovery, RFCOMM open/close, MTU, writes. Phase 3 adds only a read-only paired-device helper if the Mac bridge test needs it. |
| `internal/bluetooth/macbridge/bridge_darwin.go` | darwin | Phase 3: `Bridge`, `Open`, `Close`; Phase 4: `Probe`, `PairedDevices`, `Dial`. The only API `platform_darwin.go` imports. |
| `internal/bluetooth/macbridge/*_test.go` | mixed | Untagged tests for address/queue/rfcommconn; Darwin-only, env-gated hardware test. |

Import direction: `internal/bluetooth` (platform) → `macbridge` → `purego`/`internal/log`. `macbridge` never imports `internal/bluetooth`, so there is no cycle
and no plugin coupling.

## 4. Objective-C runtime bridge

### 4.1 Loading

Load the frameworks once with `purego.Dlopen` `[u]` and `purego.Dlsym` `[u]`:

- `/System/Library/Frameworks/IOBluetooth.framework/IOBluetooth` `[u]`
- `/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation` `[u]`
- `/usr/lib/libobjc.A.dylib` `[u]` (the `purego/objc` package already opens this;
  bind only the extra symbols it does not expose)

Use `sync.Once` and store the load error. A missing framework is a normal
typed error; `newPlatform` returns it, `startBluetooth` logs it, LAN continues.
Do not panic at init. Do not `os.Exit`.

`purego/objc` `[u]` already provides `GetClass` `[u]`, `RegisterName` `[u]`,
`Send[T]` `[u]`, `RegisterClass` `[u]`, `MethodDef` `[u]`, `NewIMP` `[u]`,
`Class.AddMethod` `[u]`, and blocks. Use these instead of hand-writing a
variadic `objc_msgSend` `[u]` wrapper, except for the hot write path (§4.3).

### 4.2 Class and selector lookup

- Cache every class in a `sync.Once`/map: `IOBluetoothDevice` `[u]`,
  `IOBluetoothRFCOMMChannel` `[u]`, `IOBluetoothSDPUUID` `[u]`,
  `NSObject` `[u]`, `NSString` `[u]`, `NSMutableDictionary` `[u]`,
  `NSNumber` `[u]`, `NSArray` `[u]`, `NSData` `[u]`.
- Cache every selector with `objc.RegisterName` `[u]`; the call takes the global
  Objective-C lock, so never call it per packet or per callback.
- A zero `GetClass`/`RegisterName` result is a typed error naming the missing
  symbol. Never pass 0 to `objc_msgSend` `[u]`.
- `objc.GetClass("IOBluetoothDevice")` `[u]` returning 0 is a valid "framework
  not usable" result, not a reason to synthesize a device.

### 4.3 Typed sends

Define a small unexported API type with helpers:

```go
type objcAPI struct {
    msgSend       uintptr // objc_msgSend [u]
    msgSendStret  uintptr // objc_msgSend_stret on amd64 [u], optional
    // cached class/selector maps
}

func (a *objcAPI) sendID(obj objc.ID, sel objc.SEL, args ...any) objc.ID
func (a *objcAPI) sendInt32(obj objc.ID, sel objc.SEL, args ...any) int32
func (a *objcAPI) sendInt8(obj objc.ID, sel objc.SEL, args ...any) int8
func (a *objcAPI) sendVoid(obj objc.ID, sel objc.SEL, args ...any)
```

- Use `objc.Send[T]` `[u]` for control-path calls. It already selects the
  correct `objc_msgSend` `[u]` / `objc_msgSend_stret` `[u]` path on amd64.
- Use `purego.SyscallN` `[u]` directly only for the per-frame
  `writeAsync:length:refcon:` `[u]` call if profiling shows the reflective
  `Send` path is too expensive. The syscall form is:
  `SyscallN(msgSend, uintptr(channel), uintptr(writeSel), uintptr(dataPtr), uintptr(length), uintptr(refcon))`.
  Confirm the argument count and the `UInt16`/`size_t` length ABI in Phase 0
  before relying on it.
- `BOOL` `[u]` returns (`isPaired` `[u]`, `isConnected` `[u]`) are signed
  `char`; read them with `int8`, not Go `bool` (Go `bool` encodes as `B`).
- `IOReturn` `[u]` / `kern_return_t` `[u]` is `int32`; `BluetoothRFCOMMChannelID` `[u]`
  is `uint8`; `NSInteger` `[u]` / `NSUInteger` `[u]` map to `int`/`uint` on
  64-bit.
- `NSString` `[u]` conversion: create with
  `+[NSString stringWithUTF8String:]` `[u]` from a `syscall.BytePtrFromString`
  buffer kept alive through the call; read with `-[NSString UTF8String]` `[u]`
  (or `purego/cstrings.NSStringToString` `[u]`) and copy immediately.
- Never pass a Go pointer to an Objective-C API that may retain it past the
  call unless the owning Go object is held in a registry until the completion
  callback (see the write buffer rule in §5.5).

### 4.4 Delegate class creation

Use one class, registered once with `objc.RegisterClass` `[u]`:

```go
const delegateClassName = "KCDBluetoothDelegate" // candidate; no collision expected

// Every class and selector below is a Phase 0 candidate ([u]).
methods := []objc.MethodDef{
    {Cmd: sel("rfcommChannelOpenComplete:status:"), Fn: cbOpen},
    {Cmd: sel("rfcommChannelClosed:"), Fn: cbClosed},
    {Cmd: sel("rfcommChannelData:data:length:"), Fn: cbData},
    {Cmd: sel("sdpQueryComplete:status:"), Fn: cbSDP},
    // Optional if Phase 0 shows async writes need it:
    // {Cmd: sel("rfcommChannelWriteComplete:refcon:status:"), Fn: cbWrite},
}
class, err := objc.RegisterClass(delegateClassName, objc.GetClass("NSObject"), nil, nil, methods)
```

- Check `objc.GetClass(delegateClassName)` first; if a class with that name
  already exists from a previous registration in the same process, fail closed
  rather than re-register with different methods.
- `objc.RegisterClass` derives the type encoding from the Go function. If it
  rejects a signature, fall back to `class.AddMethod(sel, imp, types)` `[u]`
  with an explicit `types` string. Do not silently skip a delegate method.
- Instantiate one delegate object for the bridge:
  `objc.Send[objc.ID](objc.ID(class), sel("new"))` `[u]`. Retain it for the
  bridge lifetime. There is one run loop and one bridge; one delegate is enough.
- **Control-path serialization simplifies correlation:** `sdpQueryComplete:status:` `[u]`
  has no device argument in the candidate signature, and a failed
  `rfcommChannelOpenComplete:status:` `[u]` may pass a nil channel. Therefore
  the bridge serializes SDP + RFCOMM opens behind one `dialMu`. Established
  links and incoming channels are not serialized; only new outgoing opens are.
  This avoids per-open delegate objects and ambiguous failures.

### 4.5 Callback signatures and encodings

These are the candidate signatures. **Do not implement from this table without
Phase 0 `method_getTypeEncoding` `[u]` or SDK-header evidence.** The Go types
determine the encoding; a wrong `length` type reads garbage.

| Selector | Candidate Go signature | Expected encoding | Why it matters |
|---|---|---|---|
| `rfcommChannelOpenComplete:status:` `[u]` | `func(self objc.ID, _ objc.SEL, ch objc.ID, status int32)` | `v@:@i` | Success opens a channel; failure resolves the pending open. |
| `rfcommChannelClosed:` `[u]` | `func(self objc.ID, _ objc.SEL, ch objc.ID)` | `v@:@` | EOF/error to `rfcommConn.Read`; remove from callback table. |
| `rfcommChannelData:data:length:` `[u]` | `func(self objc.ID, _ objc.SEL, ch objc.ID, data unsafe.Pointer, length uint)` **or** `length uint16` | `v@:@^vQ` **or** `v@:@^vS` | `size_t` vs `UInt16` must be confirmed. Copy the bytes immediately. |
| `sdpQueryComplete:status:` `[u]` | `func(self objc.ID, _ objc.SEL, status int32)` | `v@:@i` | Resolves the single pending SDP query. Confirm whether a device argument exists. |
| `rfcommChannelWriteComplete:refcon:status:` `[u]` | `func(self objc.ID, _ objc.SEL, refcon unsafe.Pointer, status int32)` | `v@:@^vi` | Only if async writes need completion; confirm it exists and that `refcon` is `void*`. |

Rules:

- All delegate methods return `void`; `objc.RegisterClass` supports one return
  value only, and a non-void callback would change the ABI.
- The first two parameters are always `objc.ID` (self) and `objc.SEL` (_cmd).
- `data` is `void*` and is only valid during the callback. `unsafe.Slice` may
  be used to view it; copy into a Go-owned buffer before returning.
- If the SDK uses `NSUInteger` for `length`, use `uint`; on both Darwin 64-bit
  architectures that encodes as `Q`. If it uses `UInt16`, use `uint16` (`S`).
  Phase 0 must state which; do not "try both" in production.
- If a method is optional in the SDK and the bridge does not implement it,
  `respondsToSelector:` `[u]` is false. Do not implement unused delegate methods
  just to look complete.

### 4.6 Callback lifetime and "no callback after release"

The invariant: **after `Bridge.Close` returns, no Go callback may touch bridge
state, and no released Objective-C object may be used.**

Design:

1. The delegate object is retained for the bridge lifetime. It is released only
   after the run loop has stopped and joined. The Objective-C class itself is
   process-global and is never unregistered.
2. `callbackTable` (Go, mutex-guarded) maps `uintptr(channel)` `[u]` to
   `*rfcommConn`. Callbacks look up the channel; if absent, they return without
   touching the connection. `Close` removes the entry **before** enqueuing the
   Objective-C close.
3. All IOBluetooth calls and all delegate callbacks execute on the dedicated
   run-loop thread. A `Close` job and a callback therefore cannot run
   concurrently. `Close` may be called from any goroutine, but it only mutates
   Go state and enqueues the Objective-C close; it does not block the run loop.
4. `rfcommConn` has an atomic `closed` flag and a `done` channel. The data
   callback checks both before pushing. A racing push after `Close` returns an
   error to the callback, which then requests an asynchronous channel close.
5. During bridge shutdown: reject new jobs, enqueue channel closes, run a
   barrier job, stop the run loop, join the thread, then release the delegate
   and any retained channel objects. If the barrier times out, log and proceed;
   shutdown must not hang.
6. Never release the delegate from inside a callback. Never call
   `CFRunLoopStop` `[u]` before the queued close jobs have had a chance to run.

### 4.7 Dedicated thread and run loop

One goroutine owns the thread:

```go
go func() {
    runtime.LockOSThread()
    // create/obtain the run loop on this thread
    rl := cfRunLoopGetCurrent() // [u]
    // install the job mechanism
    // signal ready to the caller with the run loop pointer or an error
    cfRunLoopRun() // [u]
    // remove source/block, drain autorelease pool, close done
}()
```

- `runtime.LockOSThread` is required: IOBluetooth callbacks are delivered to the
  run loop of the thread that initiated the operation. Do not use the process
  main thread; the Go scheduler and daemon startup do not drive a main run loop.
- Use `CFRunLoopGetCurrent` `[u]` on that thread; never `CFRunLoopGetMain` `[u]`
  for the daemon.
- Job posting, primary design: `CFRunLoopPerformBlock` `[u]` with a block created
  by `objc.NewBlock` `[u]`, then `CFRunLoopWakeUp` `[u]`. The Go function passed
  to `NewBlock` has signature `func(objc.Block)`; that is the zero-argument
  `void(^)(void)` block shape `[u]`. The block drains a mutex-guarded FIFO
  queue. This avoids a `CFRunLoopSourceContext` `[u]` struct layout and its ABI
  risk. Phase 0 must prove:
  - the block is retained by `CFRunLoopPerformBlock` `[u]` until execution, or
    the bridge holds a reference until the drain completes;
  - a block posted before `CFRunLoopRun` `[u]` starts still executes;
  - a block posted from another thread wakes the loop without polling.
- Fallback design if blocks are not usable: `CFRunLoopSourceCreate` `[u]` with a
  `CFRunLoopSourceContext` `[u]`, a `purego.NewCallback` `[u]` `perform` function,
  `CFRunLoopSourceSignal` `[u]`, and `CFRunLoopAddSource` `[u]`. The source is
  sticky, so a signal before the loop starts is not lost. The context struct is
  10 pointer-sized fields on 64-bit; verify the layout against the SDK before
  use. Prefer the block design unless Phase 0 disproves it.
- Do not use `CFRunLoopRunInMode` `[u]` with a short timeout as a polling loop.
  That violates the no-polling rule.
- If `CFRunLoopRun` `[u]` returns unexpectedly, mark the bridge failed, wake all
  pending operations with an error, close links, and let the manager fall back
  to LAN.

### 4.8 Job queue

`internal/bluetooth/macbridge/queue.go` provides a testable queue:

```go
type job struct {
    fn   func()
    done chan struct{}
}

type jobQueue struct {
    mu        sync.Mutex
    jobs      []job
    scheduled bool
    closed    bool
    // signaled whenever the drain block needs to be posted
}

func (q *jobQueue) post(fn func()) error
func (q *jobQueue) postWait(ctx context.Context, fn func()) error
func (q *jobQueue) drain() // runs on the run-loop thread
func (q *jobQueue) close()
```

Semantics:

- FIFO within the queue; one scheduled block drains all currently queued jobs.
  If jobs arrive during the drain, schedule another block.
- `post` after close returns `ErrBridgeClosed`; it never panics and never
  blocks.
- `postWait` selects between `done` and `ctx.Done()`. A cancelled wait does not
  cancel the job; the job function must be idempotent and check the owning
  connection's closed flag. This matches the manager's existing
  pending/abandoned model.
- Bounded queue (e.g. 64 control jobs). A full queue returns a typed error
  rather than growing without bound. Writes are not queued one per frame if the
  write path uses a completion handshake; if they are, the mux writer provides
  backpressure by waiting.
- No background ticker. The only timers are active-operation deadlines and
  context waits.
- `drain` wraps each job or the whole drain in an autorelease pool
  (`objc_autoreleasePoolPush`/`Pop` `[u]`, or `NSAutoreleasePool` `[u]` if the
  runtime functions are unavailable). A secondary thread has no automatic pool.

### 4.9 Shutdown ordering

Exact order for `Bridge.Close`:

1. Set lifecycle to `closing`; reject new `post`/`postWait` calls.
2. Under the callback-table lock, mark closed and detach every `rfcommConn`.
   Close each read queue with `ErrBridgeClosed` so blocked `Read` calls return.
3. Enqueue one close job per channel and one barrier job. Each close job calls
   `-[IOBluetoothRFCOMMChannel closeChannel]` `[u]`; if the bridge opened the
   baseband connection, it calls `-[IOBluetoothDevice closeConnection]` `[u]`
   as well. Do not call the device close for channels the phone initiated.
4. Wait for the barrier with a bounded timeout (2 s default). Log and proceed on
   timeout; never let shutdown hang.
5. Enqueue a final job that stops the run loop (`CFRunLoopStop` `[u]`), after
   removing any run-loop source/notification and releasing retained channel
   objects. Then join the thread with a bounded timeout.
6. Release the delegate object. Mark lifecycle `closed`; close the bridge
   `done` channel.
7. No callback can fire after step 5 because the run loop is stopped and the
   callback table is closed. If a late callback is somehow delivered, it sees
   no table entry and returns without dereferencing released state.

If `Close` is called from the run-loop thread (for example a callback detects
queue overflow), it must not wait for the barrier; it sets closing, detaches the
connection, enqueues the close, and returns. Add an `onLoop` flag for this;
never infer it from a goroutine ID.

### 4.10 Error model and no panics

- Loading, class lookup, selector lookup, class registration, and IMP creation
  return errors. They are not `init()` panics.
- A callback never panics. It validates the lookup, copies data, and on an
  invalid state logs at debug/warn and returns. A panic in a purego callback
  would unwind through the Objective-C frame; treat that as a release blocker.
- Callback errors are reported through `rfcommConn.fail(err)` and bridge logs;
  they never fabricate a successful read/write.
- Rate-limit callback-error logs; a wedged channel must not flood the log.

## 5. IOBluetooth operations

All names in this section are candidates (`[u]`) until Phase 0 confirms them.

### 5.1 Address conversion

- Internal/shared canonical form stays `AA:BB:CC:DD:EE:FF`.
- `CanonicalToDarwin(canonical, format)` converts only inside the backend.
  `FormatHyphen` produces `aa-bb-cc-dd-ee-ff`; `FormatColon` produces
  `AA:BB:CC:DD:EE:FF`. Phase 0 #2 records what
  `-[IOBluetoothDevice addressString]` `[u]` actually returns and what
  `+[IOBluetoothDevice deviceWithAddressString:]` `[u]` accepts; the platform
  picks one constant, not a runtime guess.
- `DarwinToCanonical` accepts either separator, requires exactly six bytes, and
  returns uppercase colon form. Reject 8-byte EUI-64, whitespace inside the
  value, and any non-hex input.
- Tests cover both separators, mixed case, leading/trailing spaces, short/long
  values, EUI-64, and round-trips. `NormalizeAddress` remains the single shared
  validator; the backend must not accept an address it would reject.

### 5.2 Device lookup and bond check

- `+[IOBluetoothDevice pairedDevices]` `[u]` for the list; `-[IOBluetoothDevice addressString]` `[u]`,
  `-[IOBluetoothDevice name]` `[u]`, `-[IOBluetoothDevice isPaired]` `[u]`,
  `-[IOBluetoothDevice isConnected]` `[u]`.
- `+[IOBluetoothDevice deviceWithAddressString:]` `[u]` for lookup by address.
  Use the Phase 0 format; if it returns nil, report "device is not known to
  macOS; pair it in System Settings first". Do not fall back to a scan.
- **Outgoing bond gate:** before opening RFCOMM, require `isPaired` `[u]` to be
  true. A paired KCD record with an unpaired OS device is an error. Do not open
  the channel "to see if it works".
- **Incoming bond gate (Phase 5):** in the channel-open notification, obtain
  the `IOBluetoothDevice` `[u]`, require `isPaired` `[u]`, and close before
  reading identity if false. If Phase 0 #6 shows data can arrive before this
  check, do not ship incoming.
- Do not invent a `isBonded` `[u]` selector unless Phase 0 confirms one. The OS
  pairing state (`isPaired` `[u]`) is the gate; KDE Connect pairing is separate
  and is still enforced by the shared certificate/fingerprint handshake.

### 5.3 SDP query and channel discovery

- Build the 128-bit KDE Connect UUID from `ServiceUUID` (existing constant):
  strip hyphens, hex-decode 16 bytes.
- `+[IOBluetoothSDPUUID uuidWithBytes:length:]` `[u]` (or the confirmed
  equivalent) creates the UUID object.
- `-[IOBluetoothDevice performSDPQuery:]` `[u]` starts the query; the delegate
  receives `sdpQueryComplete:status:` `[u]`. If the device is already connected,
  the SDP cache may answer without a query; Phase 0 #4 records this.
- `-[IOBluetoothDevice getServiceRecordForUUID:]` `[u]` returns an
  `IOBluetoothSDPServiceRecord` `[u]`.
- `-[IOBluetoothSDPServiceRecord getRFCOMMChannelID:]` `[u]` fills a
  `BluetoothRFCOMMChannelID` `[u]` out-parameter and returns an `IOReturn` `[u]`.
  Alternative if that selector differs: read the RFCOMM channel attribute from
  the service record (`getAttributeDataForID:` `[u]`) and parse it in Go.
- A nil record, a non-success status, or a channel ID of 0 is an error
  (`ErrNoService`). **Never guess a channel number.** If Android does not
  publish the KDE Connect UUID, the backend cannot dial; report that and keep
  LAN.
- SDP is serialized with the outgoing open behind `dialMu` because the callback
  may not identify the device. A query is bounded by the caller's `ctx`
  (`bluetooth.connect_timeout`, default 15 s) plus a short internal guard. A
  timed-out query is marked abandoned; a late callback is ignored by generation
  token, not delivered as a link.

### 5.4 RFCOMM open

- `-[IOBluetoothDevice openRFCOMMChannelAsync:withChannelID:delegate:]` `[u]`
  with an out-parameter for the `IOBluetoothRFCOMMChannel` `[u]` and the
  retained delegate.
- The delegate receives `rfcommChannelOpenComplete:status:` `[u]`; status 0
  (`kIOReturnSuccess` `[u]`) is success. Any other status is an error with the
  numeric status and a clear message; do not retry inside the bridge (the
  manager/reconnect loop owns retries).
- If Phase 0 shows `openRFCOMMChannelAsync` `[u]` does not retain the delegate,
  the bridge's retain is mandatory. If it also returns a channel object that is
  autoreleased, retain it before storing and release it on close.
- On success: convert the device address to canonical, create `rfcommConn`,
  register it in the callback table, and deliver it exactly once.
- On `ctx` cancellation before success: mark the open abandoned; when the
  callback arrives, close the channel immediately and do not deliver. The
  manager's pending/abandoned drain is the second line of defense.
- Never deliver an inbound link for an outgoing open; `Manager.deliverConn`
  already demotes it when a pending dial owns the address, but the backend
  should still pass `incoming=false`.

### 5.5 `rfcommConn`: read, write, close, deadlines

`rfcommConn` is platform-neutral and fake-testable:

```go
type channel interface {
    Write(p []byte) (int, error) // posts to the run loop; waits for completion
    Close() error                // asynchronous on the run loop
    MTU() int                    // confirmed MTU; 0 means unknown
}

type rfcommConn struct {
    address string
    ch      channel
    in      chan []byte
    // left buffer, error, deadlines, closed/done
}
```

- **Read:** the data callback copies the C bytes into a Go slice and pushes it
  into a bounded queue (`cap` 64 chunks or 1 MiB, whichever is smaller). `Read`
  copies out of the queued chunk, retaining a partial remainder. A full queue is
  a fatal link error: mark `ErrQueueOverflow`, close the read queue, request an
  asynchronous channel close. The callback never blocks.
- **Write:** chunk to `min(len(p), mtu)`; if the MTU is unknown or 0, use the mux
  frame size (4 KiB) and treat a short/async result per Phase 0. Do not assume a
  4 KiB frame fits one RFCOMM write. Handle partial writes by looping in
  `Write` (the mux's `writeFull` also loops, but `rfcommConn.Write` should return
  a truthful `n`).
- **Write buffer lifetime:** hold the exact Go slice in the write request until
  the completion callback (or until the synchronous call returns). If Phase 0
  shows the API retains the pointer beyond the call, copy to a `malloc` `[u]`
  buffer and free in the completion; otherwise the retained Go slice is enough.
  Do not pass a stack or temporary buffer.
- **Close:** idempotent. Mark closed, close the queue with `ErrClosed`, detach
  from the callback table, and enqueue `-[IOBluetoothRFCOMMChannel closeChannel]` `[u]`.
  Return promptly; the Objective-C close is asynchronous. Close the baseband
  connection only if this connection opened it.
- **Deadlines:** `SetDeadline`/`SetReadDeadline`/`SetWriteDeadline` use a timer
  only while a deadline is set. On expiry, return `os.ErrDeadlineExceeded`; the
  mux treats it as a failed link and closes. A zero deadline clears the timer.
  No idle timer exists. If Phase 0 shows a reliable OS-level disconnect event,
  that event is the primary failure signal; deadlines are the safety net.
- **EOF/error:** `rfcommChannelClosed:` `[u]` closes the queue with `io.EOF` if
  no prior error; an overflow/write error wins. A `Read` after close returns the
  stored error, not a zero-byte success.

### 5.6 Incoming service (Phase 5 mapping only)

Phase 3 does not implement incoming. Phase 5 will need:

- `IOBluetoothAddServiceDict` `[u]` with an `NSMutableDictionary` `[u]`
  describing the KDE Connect service class UUID and an RFCOMM channel.
- `IOBluetoothRegisterForChannelOpenNotifications` `[u]` with a callback
  target/selector, or the confirmed newer equivalent.
- `IOBluetoothRemoveServiceWithRecordHandle` `[u]` / the matching unregister
  call during `Unregister`/`Close`.
- A bond check in the notification before any byte reaches the shared
  handshake. If the callback can deliver data before the check, incoming is
  out of scope and the product ships outgoing-only.
- The service dictionary keys and value types are unverified; Phase 5 records
  the exact dictionary and channel handshake.

### 5.7 Probe / doctor

- `Probe` must report only measured facts:
  - `IOBluetoothPreferenceGetControllerPowerState` `[u]` (C function) for power;
  - optionally the paired-device count, but only if Phase 0 #3 shows that an
    empty list cannot mean "permission denied". If it can, do not use the count
    as a pass criterion; report "controller powered; permission is checked on
    first transport use" instead of claiming ready.
- `ErrUnsupported` is reserved for "no backend"; a denied permission or powered-
  off controller is a normal error that `startBluetooth` logs while LAN
  continues. `doctor` shows the actual error; it must not turn a denial into a
  green check.
- `bluetooth.adapter` is ignored on macOS. Warn once at info when it is set; do
  not add a config key.

## 6. Phase boundaries

| Phase | Deliverable | What must not be claimed |
|---|---|---|
| Phase 3 (this plan) | `macbridge` package: address conversion, job queue/lifecycle, run loop, ObjC wrappers, delegate class/callback table, fakeable `rfcommConn`; untagged tests + Darwin compile/vet. `platform_darwin.go` stays unsupported. | No working macOS Bluetooth link. No doctor pass. No native callback test unless the Mac test was actually run. |
| Phase 4 (next) | `iobluetoothPlatform`: real `Dial`, device/paired/SDP/RFCOMM open, `rfcommConn` wiring, `Probe`; outgoing-only. | Incoming connections. Recovery after power/sleep. |
| Phase 5 | SDP publish + incoming notification + bond gate. | Incoming if Phase 0 #6 failed. |
| Phase 6 | Power/sleep notifications, SDP re-publish, `ReconnectWake`. | Recovery without real Mac testing. |
| Phase 7 | Doctor UX, optional `kcd bluetooth list`, packaging. | A launch context that Phase 0 did not prove. |

The Phase 3 review report must say "bridge implemented; no transport wired"
unless Phase 4 is also in the same change. This avoids the `AGENTS.md` rule
against advertising an unimplemented transport.

## 7. Test plan

### 7.1 Pure-Go, fakeable (runs on Linux)

| Area | Cases |
|---|---|
| Address conversion | Canonical ↔ hyphen/colon; uppercase/lowercase; mixed separators rejected; 8-byte EUI-64 rejected; short/long rejected; whitespace trim only at the edges; round-trip; `NormalizeAddress` agreement. |
| Queue cancellation | `post` FIFO; `postWait` returns on `ctx.Done` without running the job; cancelled job that runs later sees the closed/abandoned flag; `post`/`postWait` after `close` return `ErrBridgeClosed`; concurrent post/close with `-race`; no panic. |
| Callback close races | Register a fake channel/conn; invoke `onData`; close concurrently; callback after close returns without pushing; `Close` before callback; double close; callback while a reader is blocked; overflow sets `ErrQueueOverflow` and closes the queue; no goroutine leak (done channels observed). |
| Lifecycle | Start/stop idempotence; stop before start; start failure leaves no goroutine; repeated start/stop cycles; `Close` during pending `postWait`; `onLoop` close does not deadlock. |
| `rfcommConn` | Partial reads; multiple queued chunks; `Read` after close; write chunking at MTU; MTU 0 fallback; partial write loops; write error; close during write; deadline expiry and clearing; queue overflow closes; no goroutine leak. |

Use deterministic helpers (`t.Helper()`, channels, bounded `select`), not
`time.Sleep` to wait for goroutines. A fake `loop` executes jobs synchronously
or through an explicit test channel so ordering is controlled.

### 7.2 Darwin compile/vet (Linux host, `CGO_ENABLED=0`)

```sh
gofmt -l internal/bluetooth internal/bluetooth/macbridge
go test -count=1 ./internal/bluetooth/...
go vet ./...
golangci-lint run
CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go test -c -o /dev/null ./internal/bluetooth/macbridge
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go test -c -o /dev/null ./internal/bluetooth/macbridge
GOOS=darwin GOARCH=arm64 go vet ./internal/bluetooth/macbridge
```

Also run `go list -deps` for the Darwin package and confirm it does not pull in
`runtime/cgo` or `godbus`. `GOOS=darwin golangci-lint run` if the installed
linter supports cross-GOOS analysis; otherwise record that limitation.

Race tests (`CGO_ENABLED=1 go test -race ./internal/bluetooth/...`) require a C
compiler. Run them where available; if the container lacks one, report that
exactly as Phase 1/2 did. Do not claim a race pass without running it.

### 7.3 Mac-only bridge checks (no phone required)

Add a Darwin test file guarded by an environment variable so CI never runs it:

```sh
KCD_BT_HW=1 go test -count=1 -run 'TestBridge' ./internal/bluetooth/macbridge
```

Coverage:

- Load IOBluetooth/CoreFoundation/libobjc `[u]`; class and selector lookup.
- Register the delegate class once; second registration fails closed.
- Start the run loop; post 1,000 jobs; verify FIFO and that all ran on the
  locked thread; start/stop 100 times; no hang or crash.
- `Probe` power state; `PairedDevices` output compared with System Settings.
- No callback after close: after `Close`, post a callback-shaped dispatch and
  prove it is rejected; for a real channel, close and observe no late data.
- Record the exact signatures/encodings that worked and any name that differed
  from this plan.

Repeat the suite at least 100 times (or a looped test) because the Phase 3 gate
is callback/thread stability, not a single successful run.

### 7.4 Mac + Android phone checks (Phase 4/5, listed for completeness)

- Outgoing: pair in System Settings, run `kcd connect --bluetooth <MAC>` and
  `kcd pair --bluetooth <MAC>`; confirm SDP channel, echo/identity bytes,
  ping/notification flow, certificate pin, MTU, throughput, partial writes.
- Incoming: phone initiates; paired accepted; unbonded dropped before identity;
  callback order recorded; simultaneous dials produce one session.
- Recovery: Bluetooth off/on, sleep/wake, phone out of range/return; no daemon
  restart; LAN remains preferred by default.
- These are **not** Phase 3 checks and must not be claimed from a simulator.

### 7.5 What this plan cannot claim

No native macOS framework was loaded, no Darwin process was run, and no phone
was used. The only checks that executed for this document were file reads and
`git status`/source inspection. All results in §7 are future work.

## 8. Security and invariants

| Rule | How this design enforces it |
|---|---|
| **No security weakening** | Never change SIP, add broad entitlements, request root, install a privileged helper, or reset TCC for the daemon/globally. (The Phase 0 spike may reset only its own throwaway probe bundle ID, as its report documents.) Permission is whatever the chosen launch context grants; denial is reported. The app-bundle question is a product decision, not a silent requirement. |
| **No polling** | The run loop blocks; jobs wake it with `CFRunLoopPerformBlock` `[u]`/`CFRunLoopWakeUp` `[u]`. No scan loop, no idle ticker, no keepalive. Timers exist only for active operation deadlines. Phase 6 uses OS notifications, not polling. |
| **No fabricated state** | Every getter returns `(value, error)`/`ok`; an empty paired-device list is not proof of permission; `Available` becomes true only after `Register` succeeds; `Probe` reports only measured facts; a missing SDP record/channel is an error, never a guessed channel; no synthesized links or identities. |
| **No CGO** | All new Darwin code uses `purego`/`purego/objc`; no `import "C"`. CI builds `CGO_ENABLED=0` for Darwin and Linux. `go list -deps` checks for `runtime/cgo`. |
| **OS bond gate** | Outgoing requires `isPaired` `[u]` before opening. Incoming (Phase 5) requires `isPaired` `[u]` before reading a byte; if Phase 0 #6 cannot prove ordering, incoming is not shipped. |
| **KDE Connect identity** | The shared handshake still validates protocol version, device ID, expected peer, certificate validity/CN, and pinned fingerprint. The bridge never bypasses `finishConnection`; Bluetooth still has no TLS. |
| **Bounded resources** | Bounded job queue, bounded read queue, close-on-overflow, bounded connect/SDP/open/shutdown waits, one delegate, one run-loop thread, no per-packet delegate/class allocation. |
| **No peer-controlled strings to C** | Addresses are canonicalized and hex-validated before formatting; no peer text becomes a selector, framework path, or format string. Service UUID is the fixed `ServiceUUID` constant. |
| **Logging** | Log addresses and status codes, not phone names, message content, or certificates. Rate-limit callback errors. |
| **Fail closed** | Any bridge/load/permission/power/SDP/open error leaves LAN operational and reports a clear error; it never marks the transport available or retries with weaker checks. |

## 9. Unverified API ledger

`[u]` = candidate; confirm the exact name, signature, ownership, and thread
rules on the target macOS SDK in Phase 0. A "confirmed" status is only valid
after `IMPLEMENTATION.md` records the evidence.

| Kind | Candidate name | Used for | Status |
|---|---|---|---|
| Framework | `/System/Library/Frameworks/IOBluetooth.framework/IOBluetooth` `[u]` | IOBluetooth classes/C functions | unverified |
| Framework | `/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation` `[u]` | run loop | unverified |
| Runtime | `/usr/lib/libobjc.A.dylib` `[u]` | Objective-C runtime | unverified |
| Runtime | `objc.GetClass` / `GetClass` `[u]` | class lookup | unverified |
| Runtime | `objc.RegisterName` / `sel_registerName` `[u]` | selector cache | unverified |
| Runtime | `objc.Send[T]` / `objc_msgSend` `[u]` | message sends | unverified |
| Runtime | `objc_msgSend_stret` `[u]` | struct returns (amd64) | unverified |
| Runtime | `objc.RegisterClass` `[u]` | delegate class | unverified |
| Runtime | `objc.MethodDef` `[u]` | method definitions | unverified |
| Runtime | `objc.NewIMP` `[u]` | IMP creation | unverified |
| Runtime | `Class.AddMethod` / `class_addMethod` `[u]` | explicit encoding fallback | unverified |
| Runtime | `method_getTypeEncoding` `[u]` | prove encodings | unverified |
| Runtime | `purego.NewCallback` `[u]` | callback thunk | unverified |
| Runtime | `purego.SyscallN` `[u]` | hot write path | unverified |
| Runtime | `objc_autoreleasePoolPush` / `Pop` `[u]` | per-job pool | unverified |
| Runtime | `NSAutoreleasePool` `[u]` | pool fallback | unverified |
| CoreFoundation | `CFRunLoopGetCurrent` `[u]` | loop thread | unverified |
| CoreFoundation | `CFRunLoopRun` `[u]` | run loop | unverified |
| CoreFoundation | `CFRunLoopStop` `[u]` | shutdown | unverified |
| CoreFoundation | `CFRunLoopWakeUp` `[u]` | wake | unverified |
| CoreFoundation | `CFRunLoopPerformBlock` `[u]` | job posting primary | unverified |
| CoreFoundation | `CFRunLoopSourceCreate` `[u]` | job posting fallback | unverified |
| CoreFoundation | `CFRunLoopSourceContext` `[u]` | source fallback layout | unverified |
| CoreFoundation | `CFRunLoopSourceSignal` `[u]` | source signal | unverified |
| CoreFoundation | `CFRunLoopAddSource` `[u]` / `CFRunLoopRemoveSource` `[u]` | source lifecycle | unverified |
| CoreFoundation | `kCFRunLoopCommonModes` `[u]` / `kCFRunLoopDefaultMode` `[u]` | run-loop mode | unverified |
| CoreFoundation | `CFRelease` `[u]` | release CF objects | unverified |
| CoreFoundation | `CFStringCreateWithCString` `[u]` | strings if needed | unverified |
| IOBluetooth C | `IOBluetoothPreferenceGetControllerPowerState` `[u]` | Probe | unverified |
| IOBluetooth C | `IOBluetoothAddServiceDict` `[u]` | Phase 5 SDP publish | unverified |
| IOBluetooth C | `IOBluetoothRemoveServiceWithRecordHandle` `[u]` | Phase 5 teardown | unverified |
| IOBluetooth C | `IOBluetoothRegisterForChannelOpenNotifications` `[u]` | Phase 5 incoming | unverified |
| Class | `IOBluetoothDevice` `[u]` | device object | unverified |
| Selector | `+[IOBluetoothDevice pairedDevices]` `[u]` | list | unverified |
| Selector | `+[IOBluetoothDevice deviceWithAddressString:]` `[u]` | lookup | unverified |
| Selector | `-[IOBluetoothDevice addressString]` `[u]` | address | unverified |
| Selector | `-[IOBluetoothDevice name]` `[u]` | name | unverified |
| Selector | `-[IOBluetoothDevice isPaired]` `[u]` | bond gate | unverified |
| Selector | `-[IOBluetoothDevice isConnected]` `[u]` | status | unverified |
| Selector | `-[IOBluetoothDevice performSDPQuery:]` `[u]` | SDP | unverified |
| Selector | `-[IOBluetoothDevice getServiceRecordForUUID:]` `[u]` | service record | unverified |
| Selector | `-[IOBluetoothDevice openRFCOMMChannelAsync:withChannelID:delegate:]` `[u]` | outgoing open | unverified |
| Selector | `-[IOBluetoothDevice openRFCOMMChannelSync:withChannelID:delegate:]` `[u]` | fallback open | unverified |
| Selector | `-[IOBluetoothDevice closeConnection]` `[u]` | baseband close | unverified |
| Class | `IOBluetoothRFCOMMChannel` `[u]` | channel object | unverified |
| Selector | `-[IOBluetoothRFCOMMChannel writeAsync:length:refcon:]` `[u]` | write | unverified |
| Selector | `-[IOBluetoothRFCOMMChannel writeSync:length:]` `[u]` | write fallback | unverified |
| Selector | `-[IOBluetoothRFCOMMChannel closeChannel]` `[u]` | close | unverified |
| Selector | `-[IOBluetoothRFCOMMChannel getMTU]` `[u]` | MTU | unverified |
| Selector | `-[IOBluetoothRFCOMMChannel getDevice]` `[u]` | incoming bond check | unverified |
| Selector | `-[IOBluetoothRFCOMMChannel isOpen]` `[u]` | status | unverified |
| Delegate | `rfcommChannelOpenComplete:status:` `[u]` | open completion | unverified |
| Delegate | `rfcommChannelClosed:` `[u]` | close/EOF | unverified |
| Delegate | `rfcommChannelData:data:length:` `[u]` | read data | unverified |
| Delegate | `rfcommChannelWriteComplete:refcon:status:` `[u]` | async write completion | unverified |
| Delegate | `rfcommChannelControlSignalsChanged:` `[u]` | optional | unverified |
| Delegate | `rfcommChannelFlowControlChanged:` `[u]` | optional | unverified |
| Delegate | `sdpQueryComplete:status:` `[u]` | SDP completion | unverified |
| Class | `IOBluetoothSDPServiceRecord` `[u]` | service record | unverified |
| Selector | `-[IOBluetoothSDPServiceRecord getRFCOMMChannelID:]` `[u]` | channel ID | unverified |
| Selector | `-[IOBluetoothSDPServiceRecord getAttributeDataForID:]` `[u]` | channel fallback | unverified |
| Class | `IOBluetoothSDPUUID` `[u]` | UUID object | unverified |
| Selector | `+[IOBluetoothSDPUUID uuidWithBytes:length:]` `[u]` | UUID creation | unverified |
| Selector | `+[IOBluetoothSDPUUID uuidWithString:]` `[u]` | UUID fallback | unverified |
| Class | `NSObject` `[u]` | root class | unverified |
| Selector | `+[NSObject new]` `[u]` | delegate instance | unverified |
| Selector | `-[NSObject retain]` `[u]` / `-[NSObject release]` `[u]` | ownership | unverified |
| Class | `NSString` `[u]` | strings | unverified |
| Selector | `+[NSString stringWithUTF8String:]` `[u]` | strings | unverified |
| Selector | `-[NSString UTF8String]` `[u]` | strings | unverified |
| Class | `NSMutableDictionary` `[u]` / `NSNumber` `[u]` / `NSArray` `[u]` / `NSData` `[u]` | Phase 5 SDP dict | unverified |
| Constant | `kIOReturnSuccess` `[u]` | status | unverified |
| Constant | `kCFRunLoopCommonModes` `[u]` | mode | unverified |
| Type | `BluetoothRFCOMMChannelID` `[u]` | channel ID (`uint8`) | unverified |
| Type | `IOReturn` / `kern_return_t` `[u]` | status (`int32`) | unverified |
| Type | `BOOL` `[u]` | paired/connected (`int8`) | unverified |

Add every API that differs from this list to `IMPLEMENTATION.md` during Phase 3.
Do not silently substitute a different selector.

## 10. Ordered checklist

1. **Stop.** Confirm Phase 0 #1 and #3 evidence is in `IMPLEMENTATION.md`,
   reviewed, and the chosen launch context is documented. If not, do not write
   bridge code.
2. Resolve the `IMPLEMENTATION.md` #1/#3/#4/#6 wording: #4 gates Phase 4, #6
   gates Phase 5, #1/#3 gate Phase 3.
3. Create the `macbridge` package skeleton and `doc.go`; add `errors.go`,
   `address.go`, and table tests. Run Linux tests.
4. Add `queue.go` (job queue, lifecycle, callback table) with cancellation,
   close-race, and no-callback-after-close tests.
5. Add `rfcommconn.go` with a fake `channel`; test partial reads, overflow,
   MTU chunking, close during read/write, deadlines, and no goroutine leaks.
6. Add `runloop.go` interfaces and fake-loop lifecycle tests.
7. Add `objc_darwin.go`: framework loading, class/selector cache, typed sends,
   `NSString`, retain/release, autorelease pool. Fail closed on every missing
   symbol.
8. Add `runloop_darwin.go`: `runtime.LockOSThread`, `CFRunLoopRun` `[u]`, block
   job posting, stop/join. Prove no polling.
9. Add `delegate_darwin.go`: register the class once, implement the confirmed
   callback signatures, wire the callback table, and enforce no callback after
   release.
10. Add `iobluetooth_darwin.go` **in Phase 4**: device lookup, paired list, SDP,
    open, and bond check behind exported `Bridge` methods; keep raw pointers
    unexported. In Phase 3, add only a read-only paired-device helper if the Mac
    bridge test needs one.
11. Add `bridge_darwin.go` with `Open` and `Close` in Phase 3; add `Probe`,
    `PairedDevices`, and `Dial` in Phase 4.
12. Add the env-gated Darwin hardware test; run the Mac bridge suite 100 times
    and record thread/encoding evidence.
13. Leave `platform_darwin.go` on the unsupported stub for Phase 3. Do not let
    `doctor` claim macOS Bluetooth works.
14. Run §7.2 checks; run `-race` where a C compiler exists; record exactly what
    ran and what did not.
15. Update `IMPLEMENTATION.md` with the Phase 3 section, API-name deltas, and
    actual check results; update `bridge.md`; stop for review. Do not commit or
    push unless the user asks.

## 11. Open questions

1. What is the exact `rfcommChannelData:data:length:` `[u]` length type on the
   target SDK: `size_t` (`Q`) or `UInt16` (`S`)?
2. Does `-[IOBluetoothDevice addressString]` `[u]` return colon or hyphen form,
   and which form does `deviceWithAddressString:` `[u]` accept?
3. Does `openRFCOMMChannelAsync:withChannelID:delegate:` `[u]` retain its
   delegate, and who owns/releases the out-parameter channel?
4. Does `writeAsync:length:refcon:` `[u]` copy the buffer immediately, retain it
   until completion, or require the caller to keep it alive? Is there a
   completion delegate method, and does it report bytes written?
5. Does `sdpQueryComplete:status:` `[u]` carry a device argument? If not, is
   serializing all SDP queries acceptable for connect latency?
6. Does Android KDE Connect publish the `185f3df4-…` UUID over SDP, or does the
   channel have to be obtained another way? If SDP cannot find it, outgoing
   Bluetooth is not possible on macOS; report, do not guess a channel.
7. Is `isPaired` `[u]` sufficient for the OS bond gate, or does macOS expose a
   separate bonded/trusted state? Does an unbonded device reach the incoming
   callback before data?
8. Which launch context actually works (Terminal, `.app`, launchd), and what is
   the exact prompt/denial behavior? If only an app bundle works, is the daemon
   expected to run from KCDBar.app?
9. Does `CFRunLoopPerformBlock` `[u]` retain the block until execution, and is
   it safe to release our reference immediately? If not, does the
   `CFRunLoopSourceCreate` `[u]` fallback have a stable 64-bit context layout?
10. Is `IOBluetoothPreferenceGetControllerPowerState` `[u]` usable without a
    permission prompt, and can an empty `pairedDevices` `[u]` list be
    distinguished from a permission denial?
11. Does `closeChannel` `[u]` always invoke `rfcommChannelClosed:` `[u]`, and can
    a late data callback arrive after close?
12. Is IOBluetooth still present and usable on the target macOS version (record
    deprecation/removal status; do not rely on older-OS behavior)?
13. Does `-[IOBluetoothDevice closeConnection]` `[u]` disconnect other services
    or the phone's own link, and should it be called only when this bridge
    opened the baseband connection?
14. What does Phase 0 #7 measure for MTU and sustained throughput, and does it
    justify the `rfcommConn` queue size and write strategy?
