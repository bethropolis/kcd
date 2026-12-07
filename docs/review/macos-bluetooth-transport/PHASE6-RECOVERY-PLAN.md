# macOS Bluetooth transport — Phase 6 recovery plan

Status: plan only; no implementation started, no native test claimed
Date: 2026-12-07
Owner: OpenCode
Brief: [`docs/feature/macos-bluetooth-transport.md`](../../feature/macos-bluetooth-transport.md)
Parent plan: [`docs/MACOS_BLUETOOTH_PLAN.md`](../../MACOS_BLUETOOTH_PLAN.md)
Baseline report: [`IMPLEMENTATION.md`](IMPLEMENTATION.md)

This document plans Phase 6 (recovery and platform behavior) only. It is based
on a static read of the current checkout. No code was changed, no test was run
for this plan, and no macOS framework, Bluetooth controller, or Android phone
was exercised. The current `internal/bluetooth/platform_darwin.go` is still the
Phase 2 unsupported stub; Phase 6 lands only after Phase 3–5 exist.

## 1. Scope and non-goals

Phase 6 must make an existing, stable macOS RFCOMM transport survive:

- Bluetooth controller power off and on;
- system sleep and wake;
- loss of the platform service owner (BlueZ on Linux, the equivalent macOS
  service/power state);
- a paired phone going out of range and returning;
- daemon stop/start while Bluetooth is on or off.

The recovery must be notification-driven. No periodic power probe, SDP rescan,
device scan, keepalive, or idle ticker is allowed.

In scope:

- a platform lifecycle event source for controller power and system sleep/wake;
- `Available()` accuracy while the radio cannot carry a link;
- closing live links, cancelling pending dials, and dropping late deliveries on
  loss;
- re-publishing the SDP service/profile exactly once on return, with bounded
  retry and cancellation;
- waking per-device reconnect loops through `ReconnectWake` after the profile is
  usable again;
- Linux BlueZ-restart parity verification and the tests/seams needed to prove
  both backends behave the same way;
- preserving `prefer = "lan" | "bluetooth" | "last"`, with LAN as the default
  and fallback.

Out of scope:

- new config keys, changed defaults, changed golden configs;
- implementing outgoing/incoming RFCOMM or the Objective-C bridge (Phases 3–5);
- `kcd doctor`, CLI, launchd packaging, KCDBar UI (Phase 7);
- macOS permission or security changes;
- changing the mux, stream, payload, handshake, certificate, or plugin layers;
- LAN recovery work beyond proving that Phase 6 does not disturb it.

## 2. Gate: what must be true before Phase 6 code is written

Phase 6 is blocked until all of the following are true. A missing item is a stop
condition, not a reason to invent a fallback.

| Gate | Required evidence | Where it must be recorded | If missing |
|---|---|---|---|
| Phase 0 #8 | A real macOS run showing Bluetooth off/on and sleep/wake, with the notification source named, callback order, whether the run loop survives, and whether an RFCOMM channel closes. No polling source accepted. | Phase 0 decision table in `IMPLEMENTATION.md` | Stop Phase 6. Do not add a power poll. Document that recovery requires a daemon restart, keep Bluetooth experimental, and propose a Phase 0 follow-up (IOKit vs NSWorkspace vs controller notification). |
| Phase 0 #1 | purego-created delegate callbacks fire on the dedicated run-loop thread without crashes across repeated runs. | Phase 0 table | Stop; the event watcher cannot be built safely. |
| Phase 0 #3 | A supported launch context exists (Terminal, `.app`, or launchd) and its prompt/denial behavior is recorded. | Phase 0 table | Stop; a watcher that cannot get Bluetooth permission has no product value. Do not silently require KCDBar. |
| Phase 0 #4 | Outgoing RFCOMM opens against a real Android KDE Connect device and bytes flow. | Phase 0 table | Stop; no transport to recover. |
| Phase 0 #6 | Incoming sender address is available before identity bytes, and an unbonded sender can be dropped. Or Phase 5 explicitly ships outgoing-only. | Phase 0 table and Phase 5 report | If outgoing-only, Phase 6 recovery still applies to dials; skip SDP re-publish and say so. |
| Phase 3 | Darwin bridge, locked run-loop thread, queued calls, callback close races, and pure-Go lifecycle tests are stable over repeated runs; Darwin `CGO_ENABLED=0` builds pass. | `IMPLEMENTATION.md` Phase 3 | Stop; fix the bridge first. |
| Phase 4 | Physical Android outgoing link, reconnect after link loss, MTU/partial-write handling, no goroutine leaks. | `IMPLEMENTATION.md` Phase 4 | Stop; recovery would mask an unstable base. |
| Phase 5 | Physical incoming link and bond-gate rejection, SDP publish, no duplicate sessions; or an explicit outgoing-only scope decision. | `IMPLEMENTATION.md` Phase 5 | Stop and re-scope; do not claim incoming recovery. |
| Phase 1/2 | BlueZ owner-loss/return tests, bounded close, platform split, Linux/Darwin static builds, no open P1/P2 Bluetooth issues. | `IMPLEMENTATION.md` Phases 1–2 and `docs/features/issues/` | Fix before Phase 6. |
| Baseline | Linux-runnable tests and builds are green on the working tree before the change. | Phase 6 report | Treat as a baseline failure, not a Phase 6 result. |

Phase 6 may land its Linux-runnable tests and internal seam changes only after
the gate is satisfied. It must not ship a partial macOS recovery path that the
user cannot verify.

## 3. Current behavior Phase 6 builds on

Verified statically in this checkout:

| Fact | Evidence |
|---|---|
| Owner loss already marks the transport unavailable, fails the waiters for pending dials, and closes live links without touching LAN. | `internal/bluetooth/manager.go:571-601` (`handleOwnerLoss`) |
| Re-registration is single-flight and bounded to five attempts with a 200 ms doubling backoff, then stops. | `internal/bluetooth/manager.go:603-648` (`scheduleReregister`) |
| Re-registration only runs when `!m.available`; a wake while still marked available does not re-publish. | `internal/bluetooth/manager.go:603-607` |
| `registerProfile` records availability only if the owner generation still matches. | `internal/bluetooth/manager.go:471-510` |
| `Close` does not serialize with an in-flight `registerProfile`; it cancels the lifecycle context and calls the platform unregister. | `internal/bluetooth/manager.go:152-210`, `:471-510` |
| Pending dials use the caller's context, not a platform-generation context, so a power-off does not directly cancel a platform `Dial`. | `internal/bluetooth/manager.go:214-265` |
| `handleOwnerLoss` clears `links` and `pending` but not `abandoned`; a late `deliverConn` with no pending/abandoned owner can still be installed as an inbound link. | `internal/bluetooth/manager.go:320-415`, `:571-601` |
| The daemon discards the manager on any `Register` failure, so Bluetooth off at boot cannot recover later without a restart. | `internal/daemon/bluetooth.go:109-118` |
| Startup reconnects are launched once after the transport starts; there is no availability-driven resume hook. | `internal/daemon/daemon.go:262-265`, `internal/daemon/bluetooth.go:184-194` |
| The Bluetooth reconnect loop checks availability only at entry and when choosing a path; a loop already running keeps retrying while the profile is unavailable. | `internal/daemon/bluetooth.go:202-298`, `internal/daemon/transport_reconnect.go:20-166` |
| The reconnect loop already selects on `dev.ReconnectWake()` and backs off with a one-shot timer. | `internal/daemon/bluetooth.go:250-262`, `internal/device/device_core.go:222-235` |
| `prefer` behavior is centralized in `bluetoothTakesPrecedence`, `bluetoothFallbackReady`, `shouldTryBluetoothFirst`, and the one-shot post-Bluetooth LAN probe. | `internal/daemon/transport.go:173-227`, `:353-375`, `internal/daemon/transport_reconnect.go:168-180`, `internal/daemon/bluetooth.go:28-56` |
| BlueZ owner watching already uses a non-polling `NameOwnerChanged` match and reports the initial owner. | `internal/bluetooth/bluez_linux.go:129-199` |
| The macOS backend is currently an unsupported stub with no lifecycle watcher. | `internal/bluetooth/platform_darwin.go` |
| Linux has a precedent for a blocking, non-polling event source. | `internal/discovery/network_linux.go:11-35` |

The important gaps for Phase 6 are therefore:

1. no merged controller/power/sleep lifecycle event model;
2. no re-publish path for “wake while still available”;
3. no cancellation of in-flight platform dials on power loss;
4. no epoch guard against late deliveries after loss;
5. no daemon resume hook for parked reconnect loops;
6. the daemon throws the manager away when Bluetooth is off at startup.

## 4. Recovery state model

`Manager.Available()` must mean “the transport can carry a new RFCOMM link”, not
merely “the profile object was exported”. Phase 6 adds two pieces of state:

```go
platformUp   bool   // platform service and controller are usable
registeredGen uint64 // generation whose registration succeeded
```

`ownerGen` remains the invalidation counter. Every real loss, return, or resume
bumps it. A registration is advertised only when it completes for the current
generation.

| Current state | Event | Action |
|---|---|---|
| up, available | `Down` (owner lost, controller off, will-sleep) | `platformUp=false`, bump `gen`, `available=false`, clear `registeredGen`, cancel the platform generation context, fail pending dials, close links, notify daemon `available=false`. LAN untouched. |
| down, unavailable | `Up` (owner returned, controller on) | `platformUp=true`, bump `gen`, schedule one registration. |
| up, available | `Up` (duplicate) | No-op. Do not register again. |
| down/up | `Resume` (did-wake) | Treat as a forced loss+return: close stale links, cancel in-flight dials, set `available=false` (notify `false` if it was true), bump `gen` once, and schedule exactly one re-publish. Coalesce duplicate `Resume` events until the next `Down`/`Up`. |
| any | registration succeeds for current `gen` | `available=true`, `registeredGen=gen`, log once; if `hadOutage`, notify daemon `available=true`. |
| any | registration fails all bounded attempts | `available=false`; log once; no idle retry. The next lifecycle event retries. |
| closed | any event | Ignore; no registration, no links, no callbacks. |

`Down` is idempotent: a second `Down` while already down does not bump the
generation, close links twice, or notify the daemon twice. `Resume` is
idempotent until a `Down`/`Up` cycle: duplicate wake callbacks from IOKit or
NSWorkspace must not cause a second SDP record.

## 5. macOS notification sources — candidates, all unverified

No API below is confirmed in this checkout. Phase 0 #8 must pick one source per
job and record the exact selector/symbol, callback order, thread, and behavior.
Do not build both a primary and a fallback watcher that can fire twice.

| Need | Candidate | Status | Notes / what to prove |
|---|---|---|---|
| Controller power off/on | `IOBluetoothHostController` delegate or controller-power notification | unverified | Exact selector/notification name must be captured. Prove it fires from the supported launch context and on which thread. |
| Controller power off/on | IOKit matching/interest notification on the Bluetooth HCI controller | unverified | Lower-level; prove it reports power state changes without a poll and does not require root. |
| Controller power read | `IOBluetoothPreferenceGetControllerPowerState` | read-only, not an event | Acceptable for `doctor`/one-shot diagnostics only. Using it repeatedly would be polling; rejected for recovery. |
| System sleep/wake | `IORegisterForSystemPower` + `IONotificationPortGetRunLoopSource`, attached to the Phase 3 CFRunLoop | unverified | Candidate for a bare daemon. Prove `kIOMessageSystemWillSleep`/`kIOMessageSystemHasPoweredOn` delivery, that `IOAllowPowerChange` is required, and that cancellation removes the run-loop source. |
| System sleep/wake | `NSWorkspace` `NSWorkspaceWillSleepNotification` / `NSWorkspaceDidWakeNotification` | unverified | May require an app/main run loop or bundle context. Prove it works in the launch context chosen in Phase 0 #3, or do not use it. |
| Device connect (reconnect wake) | `IOBluetoothDevice registerForConnectNotifications:selector:` | unverified | Connection notification only; it does not prove the KDE Connect service is ready. Use as a wake hint, not as a substitute for the handshake. |
| Incoming service | `IOBluetoothAddServiceDict`, `IOBluetoothRegisterForChannelOpenNotifications` | unverified (Phase 5) | Phase 6 needs an idempotent remove/re-add; see §6.3. |

Rules for whichever source is chosen:

- Attach it to the dedicated run-loop thread owned by Phase 3, or post to that
  thread through the existing job queue. Never call IOBluetooth/CoreFoundation
  from an arbitrary goroutine.
- The native callback must not block. It records the event and returns; the
  watcher goroutine does the channel send.
- Acknowledge system sleep promptly; do not wait for link teardown before
  allowing sleep.
- Coalesce duplicate identical states in the Darwin watcher before they reach
  the manager.
- Cancellation must invalidate the run-loop source, deregister the power
  connection, destroy the notification port, and wake the run loop so it can
  process the cancellation.
- If no reliable source exists, stop and document a restart-required limitation.
  Do not substitute a timer.

## 6. Design

### 6.1 Platform interface

Replace the owner-only watch with one lifecycle channel so the manager has a
single subscription and no duplicate watchers:

```go
type LifecycleKind uint8

const (
    LifecycleDown LifecycleKind = iota // owner lost, controller off, will-sleep
    LifecycleUp                        // owner returned, controller on
    LifecycleResume                    // did-wake: force one re-publish
)

type LifecycleEvent struct {
    Kind   LifecycleKind
    Reason string // "owner", "power", "sleep", "wake"; logs/tests only
}

type profileRegistrar interface {
    Export(*profile) error
    Register(context.Context) error
    Unregister(context.Context) error
    Unexport() error
    WatchLifecycle(context.Context) (<-chan LifecycleEvent, func(), error)
}

type platform interface {
    profileRegistrar
    Dial(ctx context.Context, address string) error
    Close() error
}
```

This changes the internal Phase 2 interface. The Phase 4 and Phase 5 plans name
the watcher `WatchOwner` and expect it to emit the current state once. Phase 6
keeps that initial-state behavior but renames the method to `WatchLifecycle` so
it can carry power and sleep/wake as well as owner changes. The Phase 4/5
implementations, their fakes, and their seam tables must be updated in the same
change; this plan supersedes the `WatchOwner` wording, not its behavior. The
initial event must reflect the actual state: `Down` when the controller is off
or the owner is absent, `Up` when the transport is usable. Update all
implementations and fakes in one change:

- Linux `dbusRegistrar.WatchOwner` becomes `WatchLifecycle`; owner loss/return
  maps to `Down`/`Up` with `Reason: "owner"`.
- macOS implements `WatchLifecycle` by merging controller power and sleep/wake
  into the same channel. `Resume` is used only when sleep was not observed or
  the source can only report wake.
- `platform_other.go` returns `ErrUnsupported` as today.
- The fake registrar in `lifecycle_test.go` gets explicit event injection and
  call counters.

`Register` gains a contract, not a new method: it must ensure exactly one
publication for the current generation. If a stale SDP record or channel
notification exists, it removes it before adding the new one. If it cannot
guarantee that, it fails closed instead of publishing a duplicate.

Add an exported sentinel for a temporarily unusable transport:

```go
var ErrUnavailable = errors.New("bluetooth: transport unavailable")
```

`Connect` returns a wrapped `ErrUnavailable` while `platformUp`/`available` is
false, so reconnect logs and future doctor code can distinguish “radio off”
from “wrong address” or “not paired”.

### 6.2 Manager changes

In `internal/bluetooth/manager.go`:

1. Rename `startOwnerWatch`/`watchOwner` to `startLifecycleWatch`/
   `watchLifecycle`; keep one watcher goroutine per manager.
2. Replace `handleOwnerLoss` with `handlePlatformDown(reason)` and add
   `handlePlatformUp(reason)` and `handlePlatformResume(reason)`.
3. Add a platform-generation context:

   ```go
   platformCtx    context.Context
   platformCancel context.CancelFunc
   ```

   `Down` cancels it, which cancels in-flight `platform.Dial` calls and any
   platform call that accepts the context. `Up`/`Resume` creates a fresh one
   under the manager lock. `Close` cancels the lifecycle context, which cancels
   the platform context.

4. In `Connect`, combine the caller context with the platform generation:

   ```go
   m.mu.Lock()
   if !m.available { m.mu.Unlock(); return nil, fmt.Errorf("%w: %s", ErrUnavailable, address) }
   platformCtx := m.platformCtx
   m.mu.Unlock()

   connectCtx, cancel := context.WithCancel(ctx)
   defer cancel()
   stop := context.AfterFunc(platformCtx, cancel)
   defer stop()
   ```

   Use `connectCtx` for `platform.Dial` and the wait select. If the platform
   context ends, return `ErrUnavailable` without creating an `abandoned` drain:
   the epoch guard below drops a late delivery.

5. In `handlePlatformDown`:
   - mark `platformUp=false`, bump `ownerGen`, `available=false`,
     `registeredGen=0`;
   - collect and clear `links`, `pending`, and `abandoned`;
   - cancel `platformCancel` outside the lock;
   - signal every pending waiter with `nil`;
   - close every link;
   - invoke the availability handler with `false` outside the lock;
   - never touch LAN state, the device registry, or `devices.json`.

6. In `deliverConn`/`routeLink`, capture `platformUp` and `ownerGen` before the
   settle delay and verify both before installing the link. If the platform went
   down or the generation changed, close the raw connection and return. This is
   the late-delivery guard.

7. In `registerProfile`, record `registeredGen = gen` on success. Keep the
   existing “owner generation still matches” check.

8. Replace the `!available` early return in `scheduleReregister` with:

   ```go
   if !force && m.available && m.registeredGen == m.ownerGen { return }
   ```

   `Resume` passes `force=true`; `Down`/`Up` pass `false`. The single-flight
   `reregistering` guard and the `registerMu` lock remain. Keep five attempts,
   200 ms doubling, and 5 s per attempt. Derive each attempt from the current
   platform generation context, not only `lifecycleCtx`, so `Down` aborts an
   in-flight publish instead of letting it add an SDP record after power-off.
   Read the current platform context at the start of each attempt; do not reuse
   a canceled generation context after an `Up`. Stop the retry series when that
   platform context ends; the next `Up` starts a fresh series. `Close` cancels
   `lifecycleCtx`, which cancels the platform context.

   If a new event arrives while an attempt is running, record the newest
   generation and run one follow-up attempt after the current one returns. Do
   not drop the event: a `registerProfile` that started for an older generation
   will not advertise availability, and without the follow-up the manager could
   stay unavailable until the next power cycle. Coalesce all events during one
   attempt into a single follow-up.

   `Register` also starts one bounded retry series after a failed initial
   attempt. Without that, a transient SDP publication failure at startup would
   leave the manager dead until the user toggled power. After the series ends,
   only lifecycle events retry.

9. Make `Close` serialize with registration:

   - set `closed`, mark unavailable, cancel `lifecycleCtx` (and therefore the
     platform context) first;
   - acquire `registerMu` so an in-flight registration cannot complete after
     unregistration;
   - then run the bounded `Unregister`/`Unexport`/`Close` sequence.

   The platform `Register` must honor its context, so this wait is bounded by
   the same cancellation. `Export`/`Unexport` stay synchronous and must not
   block on the radio; any I/O belongs in `Register`/`Unregister`, which take a
   context. Add a regression test for concurrent `Close` and `registerProfile`.

10. Add a single availability handler:

    ```go
    func (m *Manager) SetAvailabilityHandler(fn func(available bool))
    ```

    Invoke it outside locks:
    - `false` after a completed `Down`;
    - `true` after a successful registration that follows an outage or a
      failed initial registration;
    - not on the first successful startup registration, because the daemon
      already calls `StartBluetoothReconnects` once after `runTransport`.

    Track `hadOutage` so a `Down` → `Up` → success calls `true` exactly once.
    A duplicate `Up` while available does not call it again.

11. Keep `Available()` cheap and unchanged in shape. Optionally log a reason on
    each transition (`power`, `owner`, `sleep`, `wake`, `retry`) with
    `device_id`-free, non-sensitive fields. Do not add a new IPC event or a
    config key in this phase.

### 6.3 Re-publishing the macOS SDP service exactly once

Phase 6 does not choose the RFCOMM channel or the SDP record; Phase 5 owns that.
Use the Phase 5 removal path (`Unexport`, or a private unpublish helper that
does the same cleanup) so record removal stays in one place. Phase 6 requires
`Register` to be idempotent for a generation:

1. If a record/notification from the previous generation is still present,
   remove it through that path and wait for the removal callback (bounded by the
   attempt context).
2. Add the SDP record with the KDE Connect UUID and the selected RFCOMM channel,
   then register the incoming channel notification.
3. If any step fails, remove any partial record/notification before returning an
   error. Do not leave a half-published service.
4. Return only after the publication is complete. The manager marks the
   transport available after that return and only then calls the daemon
   availability handler, so a reconnect dial cannot race an unpublished
   service.

Exactly-once evidence:

- a `Register` call counter per generation in tests;
- one `bluetooth: profile registered` log line per recovery;
- one SDP record/UUID in a second-device service browse (if available);
- one incoming channel notification after a rapid off/on/off/on sequence;
- Android discovers the service after each re-publish without a daemon restart.

If macOS cannot remove an old record reliably, do not add a second one. Fail the
attempt, stay unavailable, and open a scope question (see §12). A duplicate SDP
record is worse than a visible unavailable state because Android may select the
stale channel.

### 6.4 Daemon: keep the manager and wake reconnect loops

Change `internal/daemon/bluetooth.go` and `transport_env.go`:

1. Introduce a narrow manager interface for testability:

   ```go
   type bluetoothManager interface {
       Register(context.Context) error
       Available() bool
       Close() error
       SetHandler(func(*bluetooth.Link))
       SetAvailabilityHandler(func(bool))
       Connect(context.Context, string) (*bluetooth.Link, error)
   }
   ```

   `transportEnv.bluetooth` becomes this interface. Add an optional
   `newBluetooth` factory field; nil means `bluetooth.NewManager`. This is a
   test seam, not a config or runtime option.

2. `startBluetooth` behavior:

   - `NewManager` returns `ErrUnsupported`: log once at info, leave
     `env.bluetooth` nil, return nil. LAN continues. This is the current
     expected macOS path until Phase 3–5 land.
   - `NewManager` returns another error (framework load, permission denied):
     log a clear, non-sensitive warning, leave the manager nil, return the
     error to the caller. Permission denial needs a process restart; do not
     spin.
   - Build the identity, set `env.bluetooth = mgr`, set the link handler and
     the availability handler, then call `Register`.
   - If `Register` returns `ErrUnsupported`, close and clear the manager.
   - If `Register` returns a transient error (controller off, SDP publish
     failed, owner absent), **keep** `env.bluetooth`, log one warning, and
     return nil. The lifecycle watcher and the bounded retry scheduler own
     recovery. `bluetoothAvailable()` stays false, so LAN remains preferred
     and reconnect loops do not dial.
   - Do not call `mgr.Close()` on a transient registration failure. This is the
     Phase 6 answer to the Phase 4 controller-off question: `Register` may still
     report an error, but the daemon keeps the manager and lets the lifecycle
     watcher recover.

3. Availability handler:

   ```go
   mgr.SetAvailabilityHandler(func(available bool) {
       if available {
           env.resumeBluetoothReconnects(ctx)
       } else {
           env.parkBluetoothReconnects()
       }
   })
   ```

   `parkBluetoothReconnects` calls `dev.PokeReconnect()` only for paired,
   offline, Bluetooth-address devices that are actually `Reconnecting()`. A
   parked loop wakes, sees `bluetoothAvailable() == false`, and exits; no new
   dials and no idle timers while the radio is off. Do not leave a wake token on
   a device with no loop, because it would bypass the next loop's first backoff.

   `resumeBluetoothReconnects` mirrors `StartBluetoothReconnects`:

   ```go
   for _, dev := range env.devices.List() {
       if dev.State() != device.StatePaired || dev.IsConnected() ||
           !dev.UsesBluetooth() || dev.BluetoothAddress() == "" {
           continue
       }
       if dev.Reconnecting() {
           dev.PokeReconnect()
           continue
       }
       if !dev.TryReconnect() {
           continue
       }
       go env.ReconnectBluetoothWithBackoff(ctx, dev)
   }
   ```

   The `Reconnecting` branch is what turns “power returned” into an immediate
   `ReconnectWake` for an already parked loop. The `TryReconnect` branch starts
   a loop when the previous one exited during the outage.

4. Add availability checks inside `ReconnectBluetoothWithBackoff`:

   - at the top of every loop iteration, return if
     `!env.bluetoothAvailable()`;
   - after `<-dev.ReconnectWake()`, return if unavailable instead of dialling;
   - keep the existing `Reconnecting`/`TryReconnect` ownership so two callers
     cannot run the same loop.

   This prevents a power-off from leaving a timer/retry loop paging an absent
   radio. It does not add a timer.

   Close the park/resume handoff race: when a loop exits because availability
   dropped, its deferred cleanup checks once more. If availability has already
   returned and the device is still paired, offline, and Bluetooth-addressed, it
   starts exactly one replacement loop. Without that check, a resume that
   arrives while the old loop is finishing can see `Reconnecting()==true`, poke
   a loop that is already returning, and leave the device offline until the next
   external event.

5. Startup ordering:

   - Keep `env.StartBluetoothReconnects(ctx)` after `runTransport`.
   - Because the first successful registration does not invoke the handler,
     startup dials happen exactly once.
   - If startup registration failed and later recovers, the handler starts the
     loops; `StartBluetoothReconnects` already ran and did nothing because
     `bluetoothAvailable()` was false.
   - If both paths race, `dev.TryReconnect()` makes only one win.

6. `DialBluetooth` already checks `env.bluetooth == nil` and
   `!env.bluetooth.Available()`. Keep both, and let the manager return
   `ErrUnavailable` for the direct/manual path.

7. Do not change:
   - `bluetoothLANProbeDelay` or `probeLANAfterBluetooth`;
   - `bluetoothTakesPrecedence`, `bluetoothFallbackReady`,
     `shouldTryBluetoothFirst`;
   - `onDisconnect` transport selection;
   - broadcast ownership or mDNS behavior.

### 6.5 Preserving `prefer` semantics and LAN preference

Recovery must not turn Bluetooth into the owner of the connection. The current
contract is preserved:

| Prefer | Healthy Bluetooth link | Bluetooth off | Bluetooth returns while LAN is healthy |
|---|---|---|---|
| `lan` (default) | A LAN sighting may replace it after the flap threshold; the one-shot LAN probe runs for non-manual links. | Link closes; LAN remains; BT loops park. | Do not preempt LAN. Only offline BT devices resume. A later BT session is again subject to the LAN probe. |
| `bluetooth` | Keep the link; discovery does not replace it inside the flap threshold. | Link closes; LAN remains reachable; BT loops park. | Do not preempt a healthy LAN session in Phase 6. If the device is offline, resume BT. Whether a returning radio should preempt healthy LAN is an open product question (§12). |
| `last` | Keep the last winning transport. | If Bluetooth dropped, the normal reconnect path applies; LAN remains available. | Do not preempt a healthy LAN session. Resume only when the device is offline and its last transport/address calls for Bluetooth. |

Additional rules:

- `probeLANAfterBluetooth` remains a single 5 s one-shot per non-manual BT
  session. It is not a ticker and must not be restarted by recovery events.
- A phone returning to Wi-Fi is still handled by the existing UDP/mDNS
  sighting path and the LAN reconnect loop.
- Recovery does not publish a new IPC event, does not change `devices.json`,
  and does not change device state (`Paired`/`Unpaired`).
- If LAN is connected, a power-off must leave it connected. No Phase 6 code
  touches TCP listeners, discovery ownership, or LAN device sessions.

### 6.6 Timers and cancellation

Allowed:

- the existing bounded reconnect backoff timer, while a reconnect operation is
  active;
- the existing handshake/connect timeouts;
- the bounded re-registration backoff (five attempts);
- a short, bounded post-wake coalescing window only if the macOS source cannot
  deduplicate duplicate wake callbacks itself. Prefer source-level dedupe.

Not allowed:

- a ticker that reads controller power;
- a periodic SDP/device scan;
- a keepalive added to “notice” sleep;
- a retry loop that runs forever after re-registration failures;
- a timer that survives `Close`.

Every new retry loop exits on `lifecycleCtx.Done()`, and every platform call
gets a context with a deadline. `Close` waits for the registration single-flight
via `registerMu` after canceling the context.

## 7. File-by-file change plan

| File | Change | Risk / note |
|---|---|---|
| `internal/bluetooth/platform.go` | Add `LifecycleKind`, `LifecycleEvent`, `ErrUnavailable`; replace `WatchOwner` with `WatchLifecycle`; document the `Register` exactly-once contract. | Internal interface change; update every fake in the same commit. |
| `internal/bluetooth/manager.go` | Lifecycle state machine, platform context, epoch guard, `registeredGen`, forced re-publish, availability handler, `Close` serialization, `ErrUnavailable`. | Core change; race tests required. |
| `internal/bluetooth/bluez_linux.go` | Rename the watcher; map owner events. Optional adapter `Powered` watch only if separately approved. | No behavior change for owner restart. |
| `internal/bluetooth/profile.go` | `Release` continues to call the shared down path. | No duplicate unregister. |
| `internal/bluetooth/platform_darwin.go` | After Phase 3–5: implement `WatchLifecycle`, idempotent SDP publish/unpublish, `ErrUnavailable` on dial while off. | All API names unverified until Phase 0 #8. |
| `internal/bluetooth/platform_other.go` | Update the interface signature only. | Remains unsupported. |
| `internal/bluetooth/lifecycle_test.go` | Fake lifecycle events, registration counts, down/up/resume, close races, late delivery, leaks. | Primary Linux-runnable evidence. |
| `internal/daemon/transport_env.go` | Add the manager interface and optional factory. | Test seam only. |
| `internal/daemon/bluetooth.go` | Keep the manager on transient registration failure; availability handler; park/resume; availability checks in the reconnect loop. | Must not alter prefer/fallback. |
| `internal/daemon/daemon.go` | No ordering change expected; verify deferred `Close` covers a retained manager. | If the wiring moves, keep startup order. |
| `internal/daemon/bluetooth_reconnect_test.go` | Resume/park tests, no duplicate startup, no dial while unavailable. | Use fake manager/registry. |
| `internal/daemon/transport_test.go` | Confirm `prefer` tables still pass; add recovery interaction cases. | No semantic change. |
| `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md` | New Phase 6 section with actual commands/results. | Only after real runs. |
| `docs/MACOS_TESTING.md` | Add the native recovery matrix and evidence fields. | After implementation. |
| `docs/PERFORMANCE.md` | Idle/timer/thread/RSS evidence if measured. | Do not invent numbers. |

No config, golden config, IPC schema, plugin, or packaging changes are planned.

## 8. Test plan

### 8.1 Linux-runnable fake tests

These must pass without a live BlueZ, macOS framework, or radio. They are the
regression gate for the state machine.

| Test | Setup | Assertion |
|---|---|---|
| `TestPlatformDownClosesLinksAndPending` | Fake platform; one live link and one pending dial. Emit `Down`. | `Available()==false`; link closed; pending receives `nil`; no handler call. |
| `TestPlatformDownCancelsInFlightDial` | Fake `Dial` blocks until its context ends. Emit `Down`. | `Dial` returns; `Connect` returns `ErrUnavailable`; no abandoned drain is created. |
| `TestLateDeliveryAfterDownIsDropped` | Capture a raw conn, emit `Down`, then deliver it. | Raw conn closed; inbound handler not called; no link installed. |
| `TestUpRegistersOnce` | Down, then two `Up` events. | Exactly one `Register` for that generation; second `Up` is a no-op. |
| `TestResumeForcesOneRepublish` | Available, then duplicate `Resume` events. | Exactly one additional `Register`; no duplicate after the first. |
| `TestResumeAfterDownRegistersOnce` | Down, then `Resume`. | One `Register`, not two. |
| `TestRegisterRetryIsBounded` | Fake `Register` fails five times. | Five attempts at the expected backoff; exits; no further calls; `Available()==false`. |
| `TestInitialRegisterFailureSchedulesBoundedRetry` | First `Register` fails, then succeeds. | One bounded retry series starts without an external lifecycle event; success marks available. |
| `TestRegisterAfterRetryEvent` | Failure series, then `Up`. | A new bounded series starts; no infinite retry. |
| `TestEventDuringRegistrationSchedulesOneFollowUp` | `Register` blocks; emit `Resume` while it runs; release it. | The older attempt does not advertise; exactly one follow-up runs for the newest generation. |
| `TestDownCancelsInFlightRegister` | `Register` blocks until its context ends; emit `Down`. | The attempt is canceled; no SDP publication is advertised; `Available()==false`. |
| `TestCloseStopsRegistration` | Registration in flight; call `Close`. | Context canceled; `registerMu` serializes; no registration after close; no unregister of a profile that was never exported. |
| `TestConcurrentCloseAndPowerCycle` | Race `Close` with `Down`/`Up` bursts under `-race`. | No panic, no double close, no send on closed channel, no link leak. |
| `TestWatchCancelIsIdempotent` | Call the watcher cancel twice. | No panic; channel closes; goroutine exits. |
| `TestConnectWhileUnavailable` | `available=false`. | `ErrUnavailable`; fake `Dial` not called. |
| `TestAvailabilityHandlerOncePerOutage` | Set handler; down/up/recover; duplicate up. | `false` once, `true` once; no startup `true`. |
| `TestNoStartupRecoveryNotification` | Initial registration succeeds. | Handler is not called; daemon startup reconnect remains the only dial path. |

Use channels and bounded `select` waits, not `time.Sleep`. Do not add a new
dependency for leak checking. Use the existing deterministic style; a bounded
`runtime.NumGoroutine` comparison after repeated cycles may be used as a
secondary signal, but it must not be flaky.

### 8.2 Daemon tests

| Test | Assertion |
|---|---|
| `TestStartBluetoothKeepsManagerOnTransientRegisterFailure` | Fake factory returns a manager whose `Register` fails; `env.bluetooth` is retained; `Close` is not called; `bluetoothAvailable()` is false. |
| `TestStartBluetoothClosesOnUnsupported` | `ErrUnsupported` leaves `env.bluetooth == nil` and does not fail daemon startup. |
| `TestResumePokesParkedLoop` | A paired offline BT device with an active loop receives a `ReconnectWake`; no second loop starts. |
| `TestResumeStartsLoopWhenNotRunning` | A paired offline BT device with no loop starts exactly one loop after availability returns. |
| `TestParkPokesLoopsOnPowerOff` | A parked loop wakes, sees unavailable, and exits without dialling. |
| `TestResumeDuringParkExitStartsOneLoop` | Availability returns while the old loop is returning; emit the availability transition. | Exactly one replacement loop starts; no lost wake, no duplicate loop. |
| `TestNoDialWhileUnavailable` | `DialBluetooth`/reconnect returns `ErrUnavailable`; no fake `Connect` call. |
| `TestRecoveryDoesNotPreemptLAN` | A connected LAN device is not disconnected or redialled by a Bluetooth availability transition under each `prefer` value. |
| `TestNoDuplicateStartupReconnect` | Initial registration success plus `StartBluetoothReconnects` produces one dial attempt per target, not two. |

Existing `TestBluetoothTakesPrecedence`, `TestBluetoothFallbackReady`,
`TestSyncReconnectBroadcastFallsBackWhenBluetoothUnavailable`, and
`TestStartBluetoothReconnectsWithoutManagerIsNoop` must remain green.

### 8.3 Native macOS / Android matrix

All rows below are **not run** by this plan. They require a Mac with a paired
Android phone and the launch context chosen in Phase 0 #3. Record `sw_vers`,
Mac model, macOS build, phone model, Android version, KDE Connect version, and
the exact commands/log lines.

| # | Scenario | Expected | Evidence to capture | Failure handling |
|---|---|---|---|---|
| R1 | Start daemon with Bluetooth off | Daemon and LAN work; BT unavailable; no dials, no crash, no retry storm. | Startup log; `kcd status`/LAN peer still visible. | Keep manager retained; if not, startup code is wrong. |
| R2 | Turn Bluetooth on after R1 | SDP published once; paired phone reconnects without daemon restart; one reconnect attempt. | Log registration count; phone connection; SDP browse. | If no recovery, check watcher source and retained manager. |
| R3 | Turn Bluetooth off while connected | Link closes; pending dials cancel; LAN unaffected; BT loop parks. | Link-close log; no further BT dial logs; LAN ping works. | If loop keeps retrying, fix availability checks. |
| R4 | Turn Bluetooth on after R3 | One re-publish; one wake per device; reconnect. | Registration count; `ReconnectWake`/dial log; SDP count. | If duplicates, fix generation/coalescing. |
| R5 | Sleep while connected, then wake | Sleep ack; link closed; no timer during sleep; wake re-publishes once and reconnects. | `pmset` timestamps; `log stream`; registration count; no duplicate SDP. | If wake-only, ensure `Resume` path; if no event, stop and document. |
| R6 | Phone out of range, then return | Link drops; backoff is bounded and sighting-driven; return wakes/reconnects; no manual restart. | Link lifetime/cause logs; phone return; reconnect time. | If no wake, verify connect notification or sighting path. |
| R7 | Restart daemon with Bluetooth on | Profile registers once; startup dial once; no duplicate session. | Registration/dial counts before/after restart. | If duplicate, fix startup ordering/`TryReconnect`. |
| R8 | Restart daemon with Bluetooth off | Manager retained; no dial; BT starts on power-on. | Startup log; later power-on recovery. | If manager discarded, startup code is wrong. |
| R9 | `prefer="lan"` with BT session | One-shot LAN probe replaces BT when LAN is available; no polling. | Probe log once; LAN session; no periodic dials. | If polling, remove it; check timer ownership. |
| R10 | `prefer="bluetooth"` with BT session | BT stays; LAN sighting does not replace inside flap threshold; recovery does not preempt healthy LAN. | Transport selection logs. | If preemption appears, restore `bluetoothTakesPrecedence`. |
| R11 | `prefer="last"` after each drop | Last transport reconnects; BT power loss does not disturb healthy LAN. | Transport selection logs. | If wrong, fix only the reconnect branch, not the shared semantics. |
| R12 | Rapid off/on/off/on and sleep/wake bursts | One SDP publication per real transition; no duplicate registrations or subscriptions; no leaks. | Counters; SDP browse; goroutine/thread/FD count. | If duplicates, fix source coalescing and generation guard. |
| R13 | Idle with BT on | No CPU tick, no timer, no periodic HCI traffic; thread/RSS stable. | `top`/`ps`/`sample` or Activity Monitor; log count over 10 minutes. | If a timer appears, find its owner and remove it. |
| R14 | Linux BlueZ restart | Owner loss marks unavailable, closes links/pending, LAN alive; owner return registers once and wakes loops. | `systemctl restart bluetooth`; daemon logs; `busctl`/profile count. | If regression, fix before claiming parity. |
| R15 | Linux adapter power off/on (conditional) | If implemented: same as R3/R4 for `Adapter1.Powered`. | BlueZ `PropertiesChanged`; daemon logs. | If not approved, mark out of scope; do not claim it. |
| R16 | 20 off/on and sleep/wake cycles | Goroutine, thread, FD, and callback counts return to baseline; no callback after close; no duplicate SDP record/subscription. | `ps -M`/`lsof` before and after; repeated `-race -count=20` fake tests; daemon logs. | If a leak exists, fix ownership/cancellation before claiming Phase 6. |

### 8.4 Verification commands

Run what the environment supports; report actual output and separate
Linux-runnable checks from native macOS/Android checks.

```sh
gofmt -l .
go test -count=1 ./...
go test -race -count=1 ./internal/bluetooth/... ./internal/daemon/...
go test -tags integration -race -count=1 ./internal/integration/...
go vet ./...
golangci-lint run
CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...
```

Native evidence collection (macOS, only when actually run):

```sh
sw_vers
system_profiler SPHardwareDataType SPBluetoothDataType
log stream --level debug --predicate 'subsystem == "com.apple.Bluetooth" OR process == "kcd"'
pmset sleepnow
# after wake: capture kcd log, registration count, and SDP visibility
```

Linux parity (only when a BlueZ system bus is available):

```sh
systemctl status bluetooth
systemctl restart bluetooth
journalctl -u bluetooth -n 50
busctl monitor org.bluez
```

Do not claim a check passed because it is listed here. The Phase 6 report must
state which commands ran, on which host, and which rows remain unrun.

## 9. Failure handling

| Condition | Required behavior | Observable result | Regression test |
|---|---|---|---|
| Controller off / owner lost | `Down`: unavailable, pending dials canceled, links closed, late deliveries dropped. LAN untouched. | One warning; BT unavailable in logs; LAN still connected. | Fake down tests; R3/R14. |
| Sleep will occur | Acknowledge promptly, mark down asynchronously, close links before or during sleep. | Sleep is not delayed by link teardown. | R5; IOKit callback test if possible. |
| Wake without observed sleep | `Resume`: force one re-publish and close stale links; coalesce duplicates. | One SDP publication, one reconnect wave. | `TestResumeForcesOneRepublish`; R5/R12. |
| Re-publish fails | Bounded attempts; leave unavailable; clean partial SDP/notification; no idle retry. | Actionable warning; no duplicate service; next event retries. | `TestRegisterRetryIsBounded`; R2/R4. |
| Registration succeeds after outage | Mark available, notify daemon once, wake parked loops. | One registration; immediate reconnect; no duplicate dials. | `TestAvailabilityHandlerOncePerOutage`; R2/R4/R7. |
| `Register` fails at startup | Keep the manager; do not nil it; rely on watcher + bounded retry. | BT unavailable at boot; later power-on recovers. | `TestStartBluetoothKeepsManagerOnTransientRegisterFailure`; R1/R8. |
| `ErrUnsupported` | Close/clear manager; LAN continues. | Info log, no failure. | `TestStartBluetoothClosesOnUnsupported`. |
| Permission/framework failure | Manager nil; clear warning; LAN continues; no retry storm. | Doctor/log explains; restart may be required. | Manual; R1 variant. |
| Late RFCOMM fd after down | Close before identity read; no handler call. | No inbound link, no state mutation. | `TestLateDeliveryAfterDownIsDropped`. |
| `Close` during recovery | Cancel, serialize with `registerMu`, bounded unregister, no new registration. | Clean shutdown; no duplicate profile. | `TestCloseStopsRegistration`; `TestConcurrentCloseAndPowerCycle`. |
| Duplicate lifecycle events | Coalesce at source and generation level; exactly one registration/wake. | Stable counters; no SDP duplicates. | `TestUpRegistersOnce`; R12. |
| No reliable macOS source | Stop; do not poll; document restart-required limitation. | Phase 6 not claimed. | Phase 0 #8 gate failure. |

## 10. Explicit non-claims

- No macOS framework was loaded, no IOBluetooth selector was called, and no
  controller, sleep/wake, or RFCOMM behavior was observed while writing this
  plan.
- No Android phone, BlueZ daemon, or system bus was used.
- No test suite or build was run for this plan.
- All macOS API names, selectors, notification names, and callback orders above
  are candidates and remain unverified until Phase 0 #8 / Phase 3–5 evidence
  exists.
- Phase 6 is not complete, not approved, and must not be reported as working
  until the native matrix in §8.3 is filled with real evidence.

## 11. Ordered checklist

1. **Gate audit.** Read Phase 0 #8, Phase 3, Phase 4, and Phase 5 evidence in
   `IMPLEMENTATION.md`; confirm the launch context, event source, incoming
   scope, and physical-device results. Stop if any prerequisite is missing.
2. **Record the baseline.** Run the Linux-runnable commands in §8.4 that apply;
   record failures before changing code.
3. **Add lifecycle types and the platform contract.** `LifecycleKind`,
   `LifecycleEvent`, `ErrUnavailable`, `WatchLifecycle`, and the exactly-once
   `Register` contract in `platform.go`.
4. **Update Linux and unsupported backends.** Rename the BlueZ watcher; map
   owner events; update the other-platform stub. Keep Linux behavior identical.
5. **Update manager state and cancellation.** Add `platformCtx`, `registeredGen`,
   down/up/resume handlers, forced re-publish, `Close` serialization, and the
   late-delivery epoch guard.
6. **Add the availability handler and daemon parking/resume.** Introduce the
   manager interface/factory seam, retain the manager on transient startup
   failure, wire the handler, and add availability checks to the reconnect loop.
7. **Implement the macOS watcher.** After Phase 3–5, attach the verified
   controller-power and sleep/wake sources to the Phase 3 run loop; coalesce
   events; implement cancellation; record every unverified selector in the
   implementation report, not in a code comment that will outlive the review.
8. **Implement idempotent SDP publish/unpublish.** Remove stale records before
   adding; fail closed on duplicate risk; bound every step with the attempt
   context.
9. **Add fake lifecycle and daemon tests.** Cover every row in §8.1 and §8.2,
   including `-race` and repeated runs.
10. **Run Linux checks.** `go test`, `go test -race` for bluetooth/daemon,
    integration where available, `go vet`, lint, gofmt, Linux and Darwin
    `CGO_ENABLED=0` builds.
11. **Run Linux BlueZ parity.** If a system bus is available, restart
    `bluetooth` and verify one re-registration, link cleanup, and LAN survival;
    otherwise mark R14 unrun.
12. **Hand the native matrix to the user.** Run R1–R13 and R16 on the supported
    macOS launch context with the paired Android phone; run R14–R15 where a
    BlueZ system bus is available. Record commands, logs, `sw_vers`, hardware,
    registration counts, and SDP evidence.
13. **Write the Phase 6 report.** Append the actual outcomes to
    `IMPLEMENTATION.md`; update `docs/MACOS_TESTING.md` and, if measured,
    `docs/PERFORMANCE.md`. Mark every unrun row explicitly.
14. **Stop for review.** Do not claim Phase 6 complete until the native matrix
    and the gate evidence are reviewed. Do not commit or push without the
    user's direction.

## 12. Open questions

1. Which exact macOS API reliably reports controller power changes from the
   supported launch context? `IOBluetoothHostController`, an IOKit HCI interest
   notification, or another source? Phase 0 #8 must name it.
2. Does `IORegisterForSystemPower` work in the chosen launch context without
   entitlements, and does `IOAllowPowerChange` delay sleep? If it requires an
   app bundle, does that change the supported launch model?
3. Can `NSWorkspace` sleep/wake notifications be observed from a bare launchd
   daemon, or do they require `NSApplication`/a main run loop? Do not subscribe
   both IOKit and NSWorkspace unless duplicates are proven harmless.
4. Does wake always follow an observed will-sleep? If not, is a forced
   re-publish on every `HasPoweredOn` acceptable, and how are duplicate wake
   callbacks coalesced?
5. Can macOS remove an SDP record reliably enough to re-add it without a
   duplicate? If not, should Phase 5 use a fixed RFCOMM channel and a single
   record, or should incoming support remain outgoing-only?
6. Under `prefer="bluetooth"`, should a returning radio preempt an already
   healthy LAN session? Current code does not preempt. Phase 6 preserves that
   unless the product decision changes.
7. Should Linux `Adapter1.Powered` off/on be part of Phase 6 or Phase 7? Owner
   restart is already covered by Phase 1; adapter power is a separate behavior
   change and needs its own BlueZ evidence.
8. On power-off, should IPC expose a distinct “transport unavailable” reason
   rather than only offline? Phase 6 only logs; Phase 7 doctor/UI may need an
   additive status field.
9. If Phase 5 ships outgoing-only because the incoming bond gate failed, does
   Phase 6 still need SDP re-publish, or only wake dials? The plan assumes SDP
   only when incoming is shipped.
10. Does the supported launch context survive a TCC permission change without a
    restart? If not, document “restart required after granting permission” and
    do not retry in a loop.
11. Is a second Mac or an SDP browser available to prove “exactly one record”
    after repeated recovery? If not, the evidence must rely on daemon counters
    plus Android service discovery.
12. Should `Available()` expose a reason/state for diagnostics, or is the
    transition log sufficient until Phase 7? Adding an unused accessor would
    violate the no-dead-code rule.
