# kcd Architecture

`kcd` is a headless, concurrent, event-driven implementation of the KDE Connect v8 protocol written in Go. This document describes every major subsystem, how they fit together, and the design decisions behind them.

---

## High-Level Overview

```mermaid
flowchart TD
    Phone["📱 Android / iOS App<br/>(KDE Connect)"]

    subgraph Daemon["kcd Daemon"]
        direction TB
        Discovery["🔍 Discovery<br/>(UDP + mDNS)"]
        Transport["🔒 Transport<br/>(TCP/TLS)"]
        Registry[("💾 Device Registry")]
        Router{"🔀 Plugin Router"}

        subgraph Plugins["Plugins"]
            direction LR
            P_Bat["🔋 Battery"]
            P_Clip["📋 Clipboard"]
            P_Share["📁 Share"]
            P_Other["... others"]
        end

        EventBus[["📢 Event Bus<br/>(Pub/Sub)"]]
        IPC["⚙️ IPC Server<br/>(Unix Socket)"]
    end

    CLI["💻 kcd CLI<br/>(kcdctl / watch)"]

    Phone <-->|"UDP 1716"| Discovery
    Phone <-->|"TCP 1716"| Transport
    Discovery -.->|"Triggers dial"| Transport
    Transport <-->|"JSON Packets"| Registry
    Registry <--> Router
    Router <--> Plugins
    Plugins -->|"Publish"| EventBus
    EventBus -->|"Stream"| IPC
    IPC <--> CLI

    style Daemon fill:#1e1e2e,stroke:#89b4fa,stroke-width:2px,color:#cdd6f4
    style Phone fill:#cba6f7,stroke:#11111b,color:#11111b
    style CLI fill:#a6e3a1,stroke:#11111b,color:#11111b
```

## 1. Discovery (`internal/discovery`)

Devices are found via two parallel mechanisms that run concurrently:

### UDP Broadcast

`Broadcaster` sends the local identity packet to `255.255.255.255:1716` on a timer. For multi-homed machines it additionally sends directed broadcasts to each interface's subnet broadcast address, improving reliability on complex network setups.

`Listener` binds to `0.0.0.0:1716` and parses every incoming UDP packet. Packets whose `type` is not `kdeconnect.identity` or whose `deviceId` matches the local device are silently dropped.

The broadcast interval is adaptive: when `shouldReduce()` returns true (all known devices already connected) the interval steps up to 60 seconds. Broadcast is controlled by a `BroadcasterController` which is off by default — it runs only while an owner holds it (`kcd pair` listen mode, or the reconnect watcher while any paired device is offline) and stops fully when the last owner withdraws, so connected steady state keeps zero timers. The UDP **listener** is always active. See [Idle behavior](#idle-behavior-gated-timers) for the full zero-timer inventory.

### Ephemeral discovery dials

Hearing a device is not enough for the phone to list the PC — the TCP
identity exchange is what makes both sides visible. So an unpaired
stranger gets exactly **one ephemeral dial per unpaired era**: the socket
is closed again on the next sighting while it is still unpaired, and the
marker (`Device.ephemeralDialed`) suppresses further re-dials, so there is
no connect/disconnect churn and no timers involved. Bypassed (dial and
stay) by: paired state, pairing mode, and explicit `kcd pair <id>` intent.
Explicit unpair/reject clears the marker, making the device eligible again.
When broadcast stops (`kcd pair` exits), still-connected unpaired devices
with no pair in flight are disconnected immediately.

### mDNS / Zeroconf (`_kdeconnect._udp`)

At startup the `Broadcaster` registers the local device as a Zeroconf service with the `libp2p/zeroconf/v2` library. TXT records carry `id`, `name`, `type`, and `protocol` fields per the KDE Connect spec.

`Listener.RunMdnsDiscovery` browses `_kdeconnect._udp.local.` and synthesises a `protocol.Packet` for every discovered peer — feeding it through the same `onDeviceFound` callback used by UDP. This makes mDNS transparent to the rest of the stack. Browsing shares the broadcast ownership lifetime (pairing/reconnect only): the library re-queries periodically, so lifetime-on browsing would cost standing timers at connected steady state, where the always-on UDP listener and advertisement cover inbound discovery.

**Why both?** UDP broadcast covers the common case instantly. mDNS handles restricted networks (Docker bridges, enterprise Wi-Fi, newer Android versions) where broadcast is filtered.

---

## Idle behavior (gated timers)

Connected steady state (all pairs connected, nothing playing, no transfers, no pairing) keeps **zero application timers**. Every periodic source is gated on actual activity instead of running free:

| Source | Gating |
|---|---|
| UDP broadcast | Owned: pairing + reconnect owners only; zero owners = zero timers |
| mDNS browse | Same owned lifetime as broadcast (probes are periodic by library design) |
| mDNS advertise | Lifetime-on, responder-only (no timers) |
| UDP/TCP/IPC listeners, D-Bus signals, bus subscriptions | Blocking waits, zero CPU until an event arrives |
| Local position poller | Exists only while ≥1 local player `IsPlaying` (`[mpris] poll_while_playing`, `position_interval`); armed by D-Bus signals, ticks re-broadcast only on metadata change or position drift >3s off the anchor extrapolation |
| Remote state poller | Ticker itself exists only while a client subscribes to `mpris.update` (bus subscriber-change hook starts/stops it) |
| Reconnect redial | Parked on discovery sightings; fallback escalates to `fallback_max`, then gives up past `stale_after` until the next sighting |
| TCP keepalive | Kernel probes, first delay `[network] keepalive_idle` (default 30s, minimum 10s) |

There are no standing timers. The position poller is armed by D-Bus signals and self-stops on a confirmed pause, so a tracked-but-paused player costs zero wakeups — exactly like an untracked one.

Measured 2026-09-25 (phone connected, Firefox playing): 7.5 CPU ticks/min, 0 voluntary context switches. Idle with no MPRIS player tracked: 0.00 CPU ticks/min, 0 `GetAll`/min. Methodology note: Go timers are runtime-managed (no timerfds to count) and `ptrace` is restricted by Yama, so `/proc` CPU deltas + `dbus-monitor` call rates are the working proxies.

### The signal path is load-bearing

The poller has no self-healing timer, so every arm and disarm rides on D-Bus signal delivery. Two details are easy to get wrong and both have already caused a total outage:

- **godbus reports `Signal.Name` as `<interface>.<member>`, not the bare member.** Dispatch compares the fully qualified name (`org.mpris.MediaPlayer2.Player.Seeked`); match rules passed to `AddMatchSignal` use the bare member (`Seeked`). The two spellings are not interchangeable, and matching the wrong one silently drops every signal with no error anywhere.
- **Match rules use `WithMatchInterface` + `WithMatchMember`, never the unfiltered rule.** The fully qualified name is not a legal value for `WithMatchMember`, and the daemon closes with an invalid-argument error, which surfaces as a crash-looping watcher rather than a dropped signal.

`classifySignal` in `internal/plugins/mpris/signals.go` is the single place that maps a signal name to a handler, and it is table-tested against both the qualified and the bare spellings. Keep it that way; a `switch` inline in the watcher loop cannot be unit-tested and that is precisely how the bare-name bug survived so long.

**Contributor invariant: new periodic work must be owner-gated or activity-gated, never standing.** A ticker that fires while nothing is happening is a bug — gate it on owners (discovery), playback state (MPRIS), subscribers (remote refresh), or sightings (reconnect). Do not add a slow self-healing timer to paper over unreliable event delivery: fix the event path instead. An earlier build carried a 10s watchdog that re-armed the poller on missed signals, which cost ~6 D-Bus reads/min on every desktop with a paused media player. It was removed once signal routing was fixed and measured to never fire.

### Known optimization: the position poller's 2s tick

Accepted for now, not because it is required, but because it is cheap and correct. While a player plays, the poller issues one `GetAll` every 2s — measured 2026-09-27 at **28.5 `GetAll`/min, 6 CPU ticks/min (~0.1% of one core)**. Paused and untracked both cost zero.

Seeking is **not** polled. `Seeked` is handled as a free D-Bus signal that updates `pos` directly, so scrubbing costs nothing regardless of this interval. The 2s ticker exists for one reason only: the phone extrapolates from `posAnchorMs`, and that extrapolation needs periodic correction against real metadata and position.

That makes the poll pure drift correction, which is why it is the right next target. Three options, cheapest first:

1. **Owner-gate it on subscribers.** The remote poller already does this — a bus subscriber-change hook starts and stops its ticker. The local poller runs unconditionally even when no client is watching local now-playing. Gating it the same way costs nothing when nobody is looking and changes nothing when someone is. Preferred, because it reuses a pattern already in the codebase rather than introducing a new policy.
2. **Stretch `position_interval`.** Drift tolerance is already 3s, so extrapolation can cover a wider gap; 2s → 10s drops the rate to ~6/min at the cost of scrubber latency on the phone.
3. **Stop trusting `GetAll` for `Position`.** Worth verifying what Firefox actually returns there. If it is stale or zero, the code already issues a second `Get` in `queryPositionAndCanSeek` (`state.go`), meaning each tick performs two round-trips to obtain one number. Fixing that halves the rate with no behavioural change.

Any of these should be measured with the same method before and after: `dbus-monitor` call rate for round-trips, `/proc/<pid>/stat` deltas for CPU, and `voluntary_ctxt_switches` to confirm the ticker actually stopped rather than merely slowing down.

### SMS push: arming is a one-way door

The phone suppresses every SMS push until the desktop sends `request_conversations` or `request_conversation` once, which sets the plugin's `haveMessagesBeenRequested` flag. **There is no packet that clears it.** A phone that has been armed keeps pushing for the rest of its app's lifetime, whether or not anyone still wants to hear it.

That asymmetry drives the whole design, and it is the part that is easy to get wrong:

- **Arming is gated, not the notifications alone.** `armed()` is true when `[sms] always_arm` is set or a client subscribes to `sms.incoming`. `always_arm` is **off by default**, because an armed phone keeps streaming for the rest of its app's lifetime and opting in should be deliberate. So the bus subscriber-change hook is the default opt-in, and the phone is only asked while somebody is watching.
- **The arm time is a second, independent gate.** The reply to `request_conversations` is one `kdeconnect.sms.messages` packet *per thread* carrying that thread's head message, so an ungated notify would fire one desktop popup per existing conversation on every connect. `shouldNotify` drops anything older than the arm time.
- **Notifications stop when clients do, even though packets do not.** Because the ratchet cannot be undone, a single transient `kcd watch` would otherwise silently become a permanent notifier. The armed check in `shouldNotify` is what makes the residual stream a no-op.
- **Arming is idempotent per connection.** `watch` reconnects with backoff and re-subscribes each time; without the `armedAt` guard every reconnect would re-trigger a full conversation-head burst.
- **The arming goroutine must stay off the hook.** `bus.Subscribe` invokes hooks inline, and `dev.Send` can block for up to `writeTimeout` (10s) when a peer's send channel is full, so `syncArming` collects targets under the lock and sends in a goroutine.
- **A reconnect re-arms**, because that is the only recovery available after the phone's own app restarts and resets the flag. A phone-side restart mid-session is therefore the one case that silently stops push until the connection drops.
- **The phone emits empty batches.** Its content observer fires on any SMS database change with no empty guard of its own, so `handleMessages` returns early on a zero-length batch.
- **Message bodies never reach the logger**, only the event bus and the notification text. Journals are routinely collected and shipped off-box, and a message is the most sensitive thing this daemon handles. `TestMessageBodyNeverLogged` guards it.

Known gap, accepted: the phone applies its blocked-numbers list only on the deprecated `kdeconnect.telephony` push, not on the content-observer path, so blocked senders can still arrive over `kdeconnect.sms.messages`.

---

## 2. Transport (`internal/transport`)

The KDE Connect TLS handshake is non-standard: **the TCP initiator acts as TLS server, and the acceptor acts as TLS client**. This is the opposite of conventional TLS and must be handled correctly.

### Listener

`Listener` accepts inbound TCP connections on port 1716. Each accepted connection is handed off to a goroutine that reads the initial plaintext identity packet, upgrades the connection to TLS (as client), and calls the registered `OnConnect` callback.

### Outbound connections

When a device is discovered via UDP/mDNS, the daemon dials out to the device's TCP port. The dialling side acts as TLS server (providing the local certificate) and the accepting side acts as TLS client — the reverse of conventional roles.

### Conn

`transport.Conn` wraps a `net.Conn` with buffered JSON framing. Packets are newline-delimited JSON. The `ReadPacket` / `WritePacket` methods acquire from the `protocol.PacketPool` to minimise allocations on the hot path.

### Bluetooth transport (`internal/bluetooth`)

Bluetooth is an experimental, opt-in second transport (`[bluetooth] enabled =
true`). Linux uses BlueZ's `org.bluez.Profile1` D-Bus API; macOS uses
IOBluetooth. The macOS backend is validated outgoing against one Android
phone — own SDP over L2CAP, mux handshake, in-process reconnect,
daemon restart via inherited-link refresh — so keep treating it as
experimental pending broader device coverage.
Linux is also not release-grade: some adapter/phone combinations drop RFCOMM
links, and the reconnect path can race BlueZ's "already connected" profile
state. Keep LAN enabled as the fallback: when Bluetooth is disabled or
unavailable, a device whose last transport was Bluetooth falls back to its last
LAN address and to the UDP reconnect broadcast. Linux BlueZ registers the KDE
Connect RFCOMM service UUID (`185f3df4-3268-4e3f-9fca-d4d5059915bd`) for both
incoming and outgoing connections; the macOS backend is outgoing-only until the
incoming bond-before-data ordering is proven. macOS controller power on/off
is handled in-process via `IOBluetoothHostControllerPoweredOn/OffNotification`
on the default notification centre (pending dials fail with `ErrNotPowerOn`
and the manager's availability handler resumes reconnects on power-on);
sleep/wake has no verified source wired yet. A fresh macOS client's first
dial refreshes an inherited ACL link (closing it so the dial opens its own),
which drops the phone's other profiles once. The phone must be
paired at the OS level: use
`bluetoothctl` on Linux or System Settings → Bluetooth on macOS. The OS bond is
separate from KCD pairing. The bond encrypts the link and lets RFCOMM open; KCD
pairing exchanges identities and certificate pins and is stored in
`devices.json`. Bluetooth needs both. Use `kcd connect <mac>` or
`kcd pair --bluetooth <mac>` for the transport and KDE Connect pairing. The
daemon owns the profile connection, and kcd's certificate pinning is an
additional application-level check.

Platform code is selected at build time (`bluez_linux.go`, `platform_darwin.go`,
`platform_other.go`); the manager, mux, links, address helpers, and payload
channel are shared. On macOS, Bluetooth permission (TCC) belongs to the process
that calls IOBluetooth, not to the CLI or to KCDBar. The daemon's existing
LaunchAgent (`packaging/io.github.bethropolis.kcd.plist`) is a bare launchd job
and cannot carry `Info.plist` usage strings; whether it can hold the grant is
unverified, and a `kcd daemon` started from Terminal is a different identity.
A denial or unsupported backend must be logged without breaking LAN startup.
See [Bluetooth on macOS](MACOS_BLUETOOTH.md) for the permission model and
hardware-test procedure.

The RFCOMM stream is multiplexed using KDE Connect's protocol v1: a 19-byte
header (type, big-endian length, 16-byte UUID), a version frame, and
open/close/read-credit/write frames. The default channel UUID is
`a0d0aaf4-1072-4d81-aa35-902a954b1266` and carries the same NDJSON packets as
TCP. Payload channels use random UUIDs and advertise them in the packet's
`payloadTransferInfo.uuid` instead of `port`.

There is no TLS on this transport. Each identity packet includes the local
certificate PEM in a `certificate` field. Both sides require the certificate CN
to equal the identity's `deviceId`, pin the fingerprint for paired devices, and
use trust-on-first-use for unpaired devices. The accepting side sends its
identity first after a short settle delay; the dialing side reads it first.
The link's confidentiality depends on the Bluetooth pairing/encryption, so
treat an unpaired or untrusted adapter as an untrusted network.

Outgoing profile connects are serialized per address. On Linux, if BlueZ
reports `br-connection-already-connected`, kcd calls `DisconnectProfile`, waits
briefly for the stale profile to clear, and retries once. Link teardown logs
the address, direction, lifetime and multiplexer close cause; on Linux run with
`--log-level debug` and capture `btmon` when diagnosing drops. Reconnect is
immediate on the first attempt and backs off after failures.

SFTP is not supported over the native Bluetooth transport: the phone's SFTP
server address is not reachable from the RFCOMM link. Payload plugins (share,
clipboard files, notification icons, MPRIS art and SMS attachments) use
multiplexed channels instead of the TCP side-channel.

### Certificate management (`internal/cert`)

On first run, `cert.go` generates a 2048-bit RSA self-signed certificate stored at the paths given in config (`cert_file`, `key_file`). On subsequent runs the certificate is loaded from disk. The SHA-256 fingerprint of the peer's certificate is compared during pairing to establish trust.

---

## 3. Protocol (`internal/protocol`)

All on-wire data is JSON. The top-level envelope is:

```json
{
  "id": 1234567890,
  "type": "kdeconnect.battery",
  "body": { ... }
}
```

`protocol.Packet` models this envelope. The `Body` field is kept as `json.RawMessage` to defer parsing until the routing plugin claims it, avoiding unnecessary allocations.

A `sync.Pool` (`PacketPool`) is used for `Packet` objects; callers must call `ReleasePacket` after use.

`protocol.IdentityBody` models the identity exchange that every device sends on first contact. It advertises the device's ID, name, type, protocol version, TCP port, and the list of incoming/outgoing plugin types it supports. Bluetooth identities also carry the local certificate PEM so the peer can pin it without TLS.

---

## 4. Device (`internal/device`)

### Device struct

A `Device` wraps an active TCP connection with:

- Identity fields (ID, Name, Type, CertFP)
- A `state` field (Unpaired, PairRequested, PairRequestedByPeer, Paired) protected by `sync.RWMutex`
- A `sender.go` — a goroutine-safe write queue that serialises all outbound packets, preventing concurrent writes to the underlying TCP connection
- `IsConnected()` — true when the underlying connection is alive

### Registry (`device.Registry`)

`Registry` holds all known devices (both connected and remembered-from-disk). It is safe for concurrent reads and writes. On disk, device state is persisted to `$XDG_STATE_HOME/kcd/devices.json` so that paired devices survive daemon restarts.

`Registry.Load` restores device records and resets interrupted pairing requests to Unpaired. `Registry.Save` serializes a single `DeviceInfo` snapshot per device, including `LastSeen`, and atomically replaces the state file. Pair-state callbacks enqueue coalesced saves so packet handling never waits for disk; save failures are logged, and shutdown writes a final snapshot.

### State machine

```mermaid
stateDiagram-v2
    direction TB

    [*] --> Unpaired

    Unpaired --> PairRequested : Local initiates
    PairRequested --> Paired : Peer accepts
    PairRequested --> Unpaired : Peer rejects / timeout

    Unpaired --> PairRequestedByPeer : Peer initiates
    PairRequestedByPeer --> Paired : Local accepts
    PairRequestedByPeer --> Unpaired : Local rejects
    PairRequestedByPeer --> Unpaired : Timeout

    Paired --> Unpaired : Unpair
    Paired --> PairRequestedByPeer : Peer requests pairing again
```

Pending requests expire after `[pairing].timeout_secs`, capped at Android's
30-second requester and 25-second receiver windows. Pending states loaded from
disk are reset to Unpaired because the peer's request expired while kcd was down.

Auto-reconnect: on Disconnect, if State == Paired and LastIP != nil,
reconnectWithBackoff is spawned. It dials LastIP with exponential backoff
(1s → 5min), stopping when the device reconnects, is unpaired, or the
daemon shuts down.

---

## 5. Plugin System (`internal/plugin`)

### Interface

Every feature implements `Plugin`:

```go
type Plugin interface {
    Name()          string
    IncomingTypes() []string          // packet types this plugin handles
    OutgoingTypes() []string          // packet types it sends
    Handle(ctx context.Context, dev device.Sender, pkt *protocol.Packet) error
    OnConnect(dev device.Sender)
    OnDisconnect(dev device.Sender)
    Timeout()       time.Duration
}
```

### Routing

`plugin.Registry.Enqueue` receives every inbound packet after the connection read loop has decoded it. Packets are queued per `(device, plugin)` worker: one slow plugin cannot stall the read loop or another packet type, while packets for the same plugin and device stay ordered. The queue is bounded; a full queue drops the packet with a warning rather than blocking the transport.

Any plugin that performs slow I/O should still return quickly: blocking its own worker delays later packets of the same type for that device. Plugin execution is wrapped in a context with the declared `Timeout()` deadline; a handler that outlives it keeps ownership of its packet until it returns.

### Subprocess policy

Shared process calls go through `internal/sysexec`, whose `Runner` interface
allows tests to replace process execution and whose executable lookup cache
avoids repeating `LookPath` probes:

| Helper | Use when |
|---|---|
| `RunAsync(logger, name, args...)` | Fire-and-forget, bounded to 10s; the helper owns the goroutine. |
| `Run(ctx, name, args...)` | Caller needs the exit status and combined output. |
| `Output(ctx, name, args...)` | Caller parses stdout; stderr stays separate. |

Hand-rolled `exec.CommandContext` stays only where the seam is
inexpressive — do not "migrate" these without replacing the missing
capability:

- **stdin piping**: share clipboard `wl-copy`/`xclip`/`pbcopy`, sftp `sshfs` (password on stdin).
- **`Start()`-without-`Wait` detach**: sftp auto-open of the mount (waiting would block on the file manager).
- **custom `Env` / `WaitDelay`**: clipboard runners (Wayland and macOS UTF-8 environment injection, anti-`wl-copy`-fork hang, `/dev/null` fds so `Wait()` isn't pinned).
- **injectable constructor**: notification `newExec` field (tests stub `notify-send`).
- **stdout purity + stored IDs**: notification send/close (`--print-id` output becomes the next `-r` replace ID).
- **long-lived streaming child**: `wl-paste --watch` supervisor loop in the CLI.

Every `exec.CommandContext` outside `internal/sysexec` must carry
an explicit timeout — `context.Background()` with no deadline is a
goroutine leak when the child wedges.

Clipboard text sharing uses `internal/desktop/clipboard`; `systemvolume` and
`findthisdevice` share the platform audio backend in `internal/desktop/audio`.
Plugins depend on these neutral packages, never on each other.

### Implemented plugins

| Package | Types handled | Notes |
|---|---|---|
| `battery` | `kdeconnect.battery` | Requests battery on connect; handles `thresholdEvent` (low/full) with `notify-send` + `battery.threshold` event; requires `bus` and `logger` in constructor |
| `clipboard` | `kdeconnect.clipboard`, `kdeconnect.clipboard.connect` | Requests phone clipboard on connect via `kdeconnect.clipboard.connect`; echo-back prevention via separate `lastPushedContent` field; `lastTimestamp` and `lastContent` protected by same mutex |
| `findmyphone` | `kdeconnect.findmyphone.request` | Runs `paplay` or `aplay` |
| `lockdevice` | `kdeconnect.lock.request` | Linux uses `loginctl`; macOS uses `pmset displaysleepnow`. Unqueryable lock state (macOS, `loginctl` failure) sends no state packet rather than a false "unlocked" |
| `mousepad` | `kdeconnect.mousepad.request` | `ydotool` (Wayland) / `xdotool` (X11) on Linux; native Core Graphics events on macOS |
| `mpris` | `kdeconnect.mpris.request`, `kdeconnect.mpris` | D-Bus MPRIS2 discovery/control on Linux and other session-bus desktops; macOS exposes a running Music.app through JavaScript for Automation. Native D-Bus via `godbus`; controls any MPRIS2 player. Discovers players via D-Bus `NameOwnerChanged` signals. Receives phone NowPlaying via `kdeconnect.mpris` (requires Android notification access). Requests use `kdeconnect.mpris.request`; the phone answers with `kdeconnect.mpris`. Connect-time discovery retries a bounded three times until a player list or state arrives, because Android drops an early request with no reply. Android omits `playbackStatus`, so the plugin derives `Playing`/`Paused` from `isPlaying` and metadata. On disconnect the last remote state is retained for a 30-second grace period with `stale:true`, then cleared; a fresh update clears the flag. `CanonicalAction` maps the documented lowercase names to the phone's casing. A relative `Seek` is resolved against the tracked position and sent as `SetPosition`, which is what phones implement — and which errors when there is no tracked position, rather than silently seeking by a field the phone ignores. |
| `notification` | `kdeconnect.notification` | Downloads icon payload over TLS side-channel; per-app filter via `SetFilters()`; `notify-send --help` probe for `--print-id` support; `tlsConfig` + `logger` required in constructor |
| `pair` | `kdeconnect.pair` | Manages the pairing handshake and certificate fingerprint verification |
| `ping` | `kdeconnect.ping` | Fires `ping.received`; can be sent outbound |
| `runcommand` | `kdeconnect.runcommand`, `kdeconnect.runcommand.output` | Executes commands from the `[commands]` config table; results stream to the phone's output card via `runcommand.output` (`commandStarted` → batched `commandOutput` → `commandFinished`, all sharing one 32-bit id). A capped notification is still sent as a fallback. A 15s bound per execution; `{"stop":true}` from the phone cancels it, as does disconnect. Execution output is also published as `runcommand.output` bus events so `kcd watch` can follow it: lifecycle events are unconditional, but per-batch output is gated on `HasSubscribers`, so a chatty command does not flood the bus when nobody is listening. |
| `sms` | `kdeconnect.sms.messages`, `kdeconnect.sms.attachment_file` | Sends `kdeconnect.sms.request`, `kdeconnect.sms.request_conversations`, `kdeconnect.sms.request_conversation`, `kdeconnect.sms.request_attachment` |
| `sftp` | `kdeconnect.sftp` | Remote filesystem browsing via SSH/SFTP with SSHFS mounting on Linux or native WebDAV mounting on macOS, kernel mount tracking, and safe unmount cleanup. See [SFTP mounts](#sftp-mounts). |
| `share` | `kdeconnect.share.request` | Streaming file receive + URL/text handling; fires progress events; bounded by `share.max_file_size` |
| `systemvolume` | `kdeconnect.systemvolume` | Accepts `bus`; publishes `volume.update` on volume/mute changes |
| `telephony` | `kdeconnect.telephony` | Fires `telephony.ringing`, `.missed`, `.canceled` |
| `connectivity` | `kdeconnect.connectivity_report` | Fires `connectivity.update` |
| `contacts` | `kdeconnect.contacts.response_uids_timestamps`, `kdeconnect.contacts.response_vcards` | Synchronizes contact list and vCard details on demand |
| `findthisdevice` | `kdeconnect.findthisdevice.request` | Plays alarm sound on the local machine when requested by the phone |
| `presenter` | `kdeconnect.presenter` | Slide navigation and pointer control (Wayland `ydotool` / X11 `xdotool` on Linux; native Core Graphics on macOS) |
| `remotesystemvolume` | `kdeconnect.systemvolume.request` | Controls audio sink volumes and mute state on remote peer via IPC or CLI |
| `digitizer` | `kdeconnect.digitizer`, `kdeconnect.digitizer.session` | Emulates a virtual drawing tablet via Linux uinput; not registered on macOS |

### SFTP mounts

The `sftp` plugin coordinates remote filesystem access using SSH/SFTP. Linux
mounts with `sshfs`; macOS serves a loopback WebDAV bridge through NetFS:
- **Mount root:** Mounts at the remote server root to avoid chroot double-path issues; parses `multiPaths`, `pathNames`, and error messages.
- **Idempotency & tracking:** Mounting is idempotent and reuses existing active mounts. Linux cleanup verifies `fusermount`/`fusermount3` releases the mount and retries unresponsive mounts with lazy unmount (`-u -z`); macOS uses bounded `umount` with a guarded `diskutil unmount force` fallback.
- **Source of truth:** the kernel mount table is the source of truth for SSHFS. Linux uses `/proc/mounts`; Darwin uses `unix.Getfsstat`. `MountedPath` adopts an SSHFS mount left by an earlier daemon session. A native WebDAV mount is different: it is only usable while this process's loopback server and SSH session are alive, so `MountedPath` does not adopt a kernel entry without a live `nativeMounts` session.
- **Host-key trust:** the native backend pins the phone's SSH host key per paired device ID in `$XDG_STATE_HOME/kcd/sftp_host_keys.json` (versioned, mode 0600, atomic temp-file/rename with directory fsync). The first key is enrolled only for a paired device whose SFTP credentials arrived from that device. Later dials, reconnects and mounts reject a different key with a clear error and never overwrite the saved pin. Missing, corrupt or unwritable state fails the handshake closed. Explicit unpair (local or phone-initiated) removes the pin; a failed mount or ordinary disconnect does not. A phone reinstall/key rotation therefore requires an explicit unpair and pair again.
- **Native restart cleanup:** native WebDAV credentials and the SSH session are process-local, so a daemon restart cannot resume a mount. Startup `CleanupStaleNativeMounts` releases only this instance's kcd-owned `/Volumes/<name>-kcdinst-<instance>-kcd-<16hex>.localhost` WebDAV mounts (legacy names without a token belong to the default instance), with a normal unmount only, re-checks the kernel table, and reports released versus still-mounted mounts; it runs off the startup path so readiness never waits on a wedged mount. It is idempotent. On reconnect, a mount that survived cleanup is logged as not live, and mounting requests fresh credentials after releasing every kcd-owned mount for that device (normal, then forced), including one left under an older display name.
- **Mount directory:** Defaults to `$XDG_RUNTIME_DIR/kcd/mnt` (a tmpfs user runtime dir) to prevent recursive file operations (backups, disk cleaners) from descending into remote phone storage. Configured paths under bulk-deletable directories emit a warning. Native macOS mounts live under `/Volumes`, not this directory.
- **Read-only protection:** Linux retains its prior writable default; macOS defaults to read-only pending phone write tests. SSHFS passes `-o ro` when configured read-only; the macOS WebDAV filesystem rejects remote mutations while keeping Finder metadata in memory. When writes are enabled, WebDAV uploads stage to temporary files and atomically replace destinations only after successful transfer.
- **Shutdown:** On daemon shutdown, `daemon.Run` calls `UnmountAll` with a bounded budget to prevent orphaned mounts on exit. Native disconnect and unpair paths release the mount and close the WebDAV server, listener and SSH session.

---

## 6. Event Bus (`internal/events`)

`Bus` is a non-blocking, fan-out pub/sub system. Plugins publish typed events; IPC streams and external watchers subscribe.

```go
bus.Publish(events.TypeBatteryUpdate, deviceID, map[string]any{
    "charge":   85,
    "charging": true,
})
```

Each `Subscriber` holds a buffered channel (capacity 64). If a subscriber falls behind, events are dropped (with a warning) rather than blocking the publisher. Subscribers can filter by event type; an empty filter receives all events.

### Event types

| Event | Trigger |
|---|---|
| `device.added` | New device seen for the first time |
| `device.removed` | Device unpaired and removed from registry |
| `device.connected` | TCP connection established |
| `device.disconnected` | TCP connection closed |
| `pair.requested` | Incoming pair request from peer |
| `pair.accepted` | Pairing completed |
| `pair.rejected` | Pairing denied or cancelled |
| `battery.update` | New battery reading received |
| `battery.threshold` | Low (event=1) or full (event=2) battery threshold reached |
| `notification` | Notification forwarded from phone |
| `notification.canceled` | Phone dismissed a notification |
| `share.progress` | File transfer progress update |
| `share.complete` | File transfer finished |
| `share.text` | Plain text received via Share plugin |
| `share.url` | URL received via Share plugin |
| `ping.received` | Ping packet arrived |
| `telephony.ringing` | Incoming call |
| `telephony.missed` | Missed call |
| `telephony.canceled` | Call ended |
| `connectivity.update` | Signal strength report |
| `volume.update` | Desktop volume changed from phone |
| `sftp.mount` | SFTP credentials received (carries the live password — subscribers must not surface it) |
| `sftp.mounted` | A device's storage finished mounting (`{mountPoint, volume?}`) |
| `sftp.unmounted` | A device's storage was released (`{mountPoint}`) |
| `sms.incoming` | SMS message received from phone (batch, one event per message) |
| `sms.attachment` | MMS attachment file downloaded to cache directory |

---

## 7. IPC (`internal/ipc`)

The daemon opens a Unix domain socket at `$XDG_RUNTIME_DIR/kcd/kcd.sock` (typically `/run/user/1000/kcd/kcd.sock`). The CLI (`cmd/kcd`) connects to this socket as a client.

The socket is owned for the process lifetime through a non-blocking `flock` on
`<socket>.lock`. Startup probes an existing path and only removes it when the
socket is stale/refused; a live listener makes startup fail instead of silently
running without IPC. Shutdown removes the path only when its inode still matches
the one this daemon created, so an older process cannot unlink a replacement
daemon's socket. Systemd socket activation adopts the passed listener and never
unlinks it.

### Request / Response

Commands are single JSON objects followed by a newline:

```json
{"cmd": "pair", "payload": {"deviceId": "a1b2..."}}
```

Responses are also JSON:

```json
{"ok": true}
{"ok": false, "error": "device not found"}
{"ok": true, "data": [...]}
```

### Event streaming (`watch`)

The `CmdWatch` command keeps the connection open and streams NDJSON events as they arrive on the event bus. The CLI's `watch` command applies optional filters sent in the `WatchPayload` and pipes the stream to stdout — making it composable with `jq`, `grep`, Waybar, etc.

### Handler routing

`Handler.HandleRequest` dispatches built-in commands (`devices`, `pair`, `unpair`, `ping`). Additional commands are registered at startup via `Handler.Register`, keeping IPC extensible without modifying the core handler.

---

## 8. CLI (`cmd/kcd`)

The `kcd` binary is both daemon and client. Sub-commands that don't require the daemon (just `kcd daemon`) connect to the Unix socket via `pkg/client.Client`.

```
kcd daemon        — start the background daemon
kcd devices       — list known/connected devices
kcd connect <ip>  — manually connect by IP
kcd pair [<id>]   — pair: with an ID sends a request; without one, listen mode (auto-accepts + Ctrl+C)
kcd unpair <id>   — revoke trust
kcd ping <id>     — send a ping
kcd battery <id>  — fetch battery status
kcd connectivity [id] — show cellular signal/network type
kcd share <id> <file>              — send a file
kcd clipboard [id]                 — push local clipboard to phone
kcd sftp request <id>              — request SFTP credentials
kcd sftp info <id>                 — show cached credentials and volumes
kcd sftp volumes <id>              — list storage roots (multiPaths)
kcd sftp mount <id>                — mount via the configured backend (SSHFS on Linux; native WebDAV on macOS by default)
kcd sftp unmount <id>              — unmount a previous mount
kcd run list <id>                  — list remote commands
kcd run exec <id> <key>            — execute a remote command
kcd reply <id> <reply-id> <msg>   — reply to a notification
kcd call mute <id>                 — mute an incoming call
kcd findmyphone <id>               — ring the phone
kcd lock <id>                      — lock the desktop
kcd unlock <id>                    — unlock the desktop
kcd sms send <id> <number> <msg>    — send an SMS
kcd sms conversations <id>          — request all conversations (results via `kcd watch`)
kcd sms conversation <id> <thread>  — request a specific conversation thread
kcd sms attachment <id> <part> <uid> — request an MMS attachment file
kcd watch [--events=...] [--json]  — stream live events
```

---

## 9. Daemon Lifecycle (`internal/daemon`)

`daemon.Run` wires subsystems in this exact sequence:

1. Default `GOMEMLIMIT` to 64 MiB when unset, build the logger (`log.New(cfg.LogLevel)`), and validate the config (an invalid config is fatal).
2. Load or generate the TLS certificate (`cert.LoadOrGenerate`), and build `cert.TLSConfig`.
3. Create the event bus (`events.NewBus`) and the device registry (`device.NewRegistry`).
4. Load state (`initStateManager`): acquire the state lock for the load, read `devices.json` with migrations, prune stale unpaired devices, then start the save loop.
5. Create the plugin registry (`plugin.NewRegistry`), register plugins (`setupPlugins`: **pair first**, then each one enabled in `cfg.Plugins`), and start event hooks (`hooks.New(...).Start(ctx)`).
6. Bind the TCP listener (`bindTCPListener`, which may fall back inside `1716–1764` and update `cfg.TCPPort`), then build the identity packet from `plugins.Capabilities()`.
7. Start the optional Bluetooth transport (BlueZ Profile1 on Linux, IOBluetooth on macOS, typed unsupported elsewhere) with a certificate-bearing identity. A missing adapter, missing BlueZ, unsupported platform, or denied macOS permission is logged and LAN continues.
8. Create the broadcaster controller, watch network changes (netlink on Linux), start the mDNS advertisement (always on), and start the reconnect-broadcast sync on connect/disconnect events.
9. Create the IPC handler (`ipc.NewHandler`), register pairing and plugin routes, set the pair-dial hook, and start the primary IPC server plus the optional `ipc.readonly_socket` server.
10. Start the transport (`runTransport`: UDP listener, discovery, TCP accept loop), then start Bluetooth reconnects for paired devices left offline by a restart.
11. Send `READY=1` to `$NOTIFY_SOCKET` if set (systemd `Type=notify`), and install the SIGHUP reload handler for commands, notification filters, and log levels.
12. Block on `<-ctx.Done()`, wait for the state saver (`sm.wait`), then call `SftpPlugin.UnmountAll` (bounded by `shutdownUnmountBudget`), close plugins, and log pool statistics.

---

## 10. File Layout

```
kcd/
├── cmd/kcd/main.go               — CLI entry point (daemon + client sub-commands)
├── pkg/client/client.go          — Public client library (wraps Unix socket calls)
├── internal/
│   ├── cert/                     — TLS certificate generation and loading
│   ├── config/                   — TOML config loading, defaults, validation
│   ├── daemon/                   — Startup orchestration; transport wiring

│   ├── device/                   — Device struct, Registry, state machine, sender
│   ├── discovery/                — UDP broadcaster + listener; mDNS register + browse
│   ├── events/                   — Non-blocking fan-out event bus
│   ├── ipc/                      — Unix socket server, request handler, protocol types
│   ├── plugin/                   — Plugin interface, registry, dispatcher
│   ├── plugins/                  — One package per KDE Connect plugin
│   │   ├── battery/
│   │   ├── clipboard/
│   │   ├── connectivity/
│   │   ├── findmyphone/
│   │   ├── lockdevice/
│   │   ├── mousepad/
│   │   ├── mpris/
│   │   ├── notification/
│   │   ├── pair/
│   │   ├── ping/
│   │   ├── runcommand/
    │   │   ├── sftp/
│   │   ├── share/
│   │   ├── sms/
│   │   ├── systemvolume/
│   │   └── telephony/
│   ├── protocol/                 — Packet pool, identity, pair packet helpers
│   └── transport/                — TLS conn wrapper, TCP listener, plaintext bootstrap
├── packaging/                    — systemd units, firewall rules, example config
├── desktop-integration/          — Waybar script, config, stylesheet + integration guide
├── scripts/                      — install / uninstall / post-install hooks
└── Dockerfile
```

---

## Design Decisions

**No CGo.** The entire daemon is pure Go. This keeps cross-compilation trivial and the binary fully static-linkable.

**No GUI / optional D-Bus dependency.** D-Bus is used optionally by the MPRIS plugin and the `kcd dbus` compatibility adapter (both fail gracefully if the session bus is unavailable), and by the Bluetooth transport for the BlueZ system bus. The MPRIS plugin uses native Go D-Bus bindings (`godbus`) — not the `playerctl` CLI — for full media player discovery and control. Other plugins use subprocess calls (`wpctl`, `notify-send`, `wl-copy`, `ydotool`, etc.) so the daemon can run in a headless session or inside a container.

**Pool-based packet allocation.** `protocol.PacketPool` eliminates per-packet heap allocation on the TCP read loop — important when receiving high-frequency events like mousepad movement.

**Ordered per-plugin dispatch, concurrent across plugins.** Each `(device, plugin)` pair has a bounded worker, so packets for one plugin keep wire order while a slow handler cannot stall other packet types. The device read loop only enqueues. Heavy operations (disk I/O, subprocesses) still run in plugin-spawned goroutines.

**Separate inbound/outbound clipboard dedup fields.** `ClipboardPlugin` maintains `lastContent` (set by inbound packets from the phone) and `lastPushedContent` (set by outbound Push calls) as separate fields. Using one field would cause an inbound packet to reset the outbound dedup state, creating an echo-back bug where the phone's content gets sent straight back to it.

**Progress event throttling.** Share plugin progress events are rate-limited to one per 500ms via `progressThrottle`. Without this, a 1 GB transfer over a fast LAN fires ~32,000 events (one per 32 KB io.Copy buffer), flooding kcd watch consumers and consuming measurable CPU on the bus mutex.

**Adaptive broadcast interval.** Once all known devices are connected the broadcast cadence drops to 60 seconds. UDP broadcast runs only while pairing or while a paired device is offline; it stops once every paired device is connected, so the daemon sits at 0.0% idle CPU in normal operation. mDNS advertisement is responder-only and always on.

**NDJSON event stream.** The `kcd watch` event stream is newline-delimited JSON, making it directly composable with standard Unix tools (`jq`, `grep`, `while read`) and Waybar's `exec` module without any custom parsing.
