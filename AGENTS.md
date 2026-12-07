# kcd — Agent Instructions

Instructions for AI coding agents, and a fast orientation for human
contributors. Human contribution process: [CONTRIBUTING.md](CONTRIBUTING.md).
Threat model and reporting: [SECURITY.md](SECURITY.md).

---

## Project Identity

**`kcd`** is a headless Go daemon implementing the KDE Connect protocol v8.
One static binary is both the daemon (`kcd daemon`) and the CLI client (every
other subcommand), built on `urfave/cli/v3`.

- The daemon serves a Unix socket (newline-delimited JSON). The CLI, `pkg/client` and third-party tools are all clients of it.
- There's no GUI. The daemon links D-Bus (`godbus`) in `internal/plugins/mpris` (session bus), `internal/bluetooth` (BlueZ system bus on Linux), and `cmd/kcd/cli_dbus.go` (`kcd dbus` adapter). Other desktop integration goes through external tools (`notify-send`, `gdbus`, `pactl`/`wpctl`, `loginctl`…). Every desktop dependency must degrade gracefully (log and continue) when it's missing.
- **Language:** Go 1.26 (pinned in `mise.toml`, with golangci-lint and hk).
- **Module:** `github.com/bethropolis/kcd`. **License:** MIT.
- **Core constraints:** a static binary (`CGO_ENABLED=0`), memory efficiency (stream, never buffer payloads), and zero idle cost (no timers or polling when nothing is happening).

---

## Absolute Rules

Never violate these. If a change would break one, stop and reconsider the approach.

1. **`CGO_ENABLED=0` for every shipped binary.** `file bin/kcd` must report a statically linked executable. (Race-detector *tests* need `CGO_ENABLED=1`; that's for tests only.)
2. **Never buffer file payloads.** Stream with `io.Copy(dst, io.LimitReader(conn, size))`.
3. **Cap every size a peer declares.** `payloadSize` and packet lengths are untrusted. Enforce a hard maximum, and treat a short read as failure.
4. **Never write to a `net.Conn` of a device directly.** Send with `dev.Send(pkt)`. The device's writer goroutine is the only write path.
5. **One `bufio.Reader` per connection**, allocated at accept or dial time, never inside the read loop.
6. **Use the packet pool and respect single ownership.** `protocol.AcquirePacket()` / `protocol.ReleasePacket(pkt)`. Inbound packets are released after the plugin's `Handle` returns, so goroutines must copy `pkt.Body` before using it. Outbound `dev.Send(pkt)` takes ownership and releases `pkt` after writing or dropping it, so never pass the same `*protocol.Packet` to two devices — allocate or clone one per device.
7. **Protocol version is 8** (`protocol.ProtocolVersion`). Never send another value.
8. **The device ID is permanent.** It's generated once and bound to the certificate's CN. Never regenerate or rewrite it, or every pairing breaks.
9. **Peer authentication is certificate CN plus a pinned SHA-256 fingerprint.** LAN uses self-signed certs with `InsecureSkipVerify: true`; Bluetooth carries the PEM certificate in the identity packet over an OS-bonded RFCOMM link (BlueZ on Linux, IOBluetooth on macOS). Verify `cert.MatchesDeviceID(peerCert, deviceID)` and the pinned fingerprint, and fail closed when a paired device's pin is missing or different.
10. **`Plugin.Handle()` returns immediately.** D-Bus calls, subprocesses, disk and network I/O run in a goroutine. **That goroutine must not use `Handle`'s `ctx`**: the dispatcher cancels it when `Handle` returns. Use the plugin's lifetime context, or `context.WithoutCancel(ctx)` plus its own timeout.
11. **No deprecated or forbidden packages.** No `io/ioutil`, no stdlib `log`, no direct `go.uber.org/zap` (use `internal/log`; depguard enforces the zap rule), no `cobra` (use `urfave/cli/v3`).
12. **The router never decodes bodies.** `Packet.Body` is `json.RawMessage`; each plugin decodes its own types.
13. **One reader goroutine per connection; handlers run on bounded per-(device, plugin) workers.** Packets for the same plugin and device stay ordered, while a slow plugin cannot stall the read loop or a different plugin. The read loop only enqueues; a full queue drops the packet with a warning instead of blocking the transport.
14. **TLS handshake order:**
    1. exchange the plaintext identity;
    2. upgrade to TLS with **inverted roles** (the TCP dialer is the TLS *server*, the acceptor is the TLS *client*);
    3. send the full identity again over TLS.
15. **Only pairing packets go to and from unpaired devices.** Android unpairs a device that sends it anything else.
16. **Compatibility is a feature.** Existing `kcd.toml` files, `devices.json`, IPC clients and CLI flags must keep working:
    - New config keys are optional and default to current behaviour; old keys become aliases, never removed.
    - IPC changes are additive.
    - The daemon never rewrites the user's config file.
17. **No dead config or unimplemented stubs.** Never add a config key, CLI flag, or advertised `hello` feature unless the same change wires it end to end (config → daemon → runtime behaviour → test). Never document or advertise a setting that does nothing.

---

## Architecture Invariants

| Invariant | Why |
|---|---|
| `internal/protocol` imports the stdlib only | Wire types are used everywhere; dependencies there create cycles |
| `internal/config` imports only `github.com/BurntSushi/toml` and `internal/protocol` | Config must stay lean and cycle-free |
| `internal/plugin` (interface and registry) imports only `internal/protocol`, `internal/device`, `internal/log`, and the neutral payload descriptors in `internal/transport` | Plugins depend on the interface, not on each other or on daemon wiring |
| **A plugin never imports another plugin.** Shared code goes in a neutral package (`internal/transport`, or a new `internal/<name>`) | Keeps plugins independently removable |
| Plugins are registered in `internal/daemon/plugins.go` (`setupPlugins`), pair first, never in `init()` | Explicit, ordered, conditional on config |
| `pkg/client` imports from `internal/` only `device`, `events`, and `ipc` | The public API must not drag in daemon internals. Shrink this list over time; never grow it |
| All shipped binaries are built with `CGO_ENABLED=0` | Static distribution |

---

## Local companion repository

In the current workspace, the standalone KCDBar repository is the sibling
directory `../kcdbar`; this daemon repository is `../kcd`. OpenCode may inspect
both checkouts for cross-repository work. Keep daemon/protocol/IPC-server
changes in this repository and app/UI/installer changes in `../kcdbar`. For a
task crossing the IPC boundary, read both repositories' `AGENTS.md`,
`handoff.md`, and newest `bridge.md` entries, and coordinate through their
feature briefs and review records. On machines without the sibling checkout,
use private `faw7an/kcdbar` and follow its own instructions.

## Repository Map

| Path | What lives there |
|---|---|
| `cmd/kcd/` | CLI entry point: `main.go` (app, global flags, `daemon`, `doctor`, `status`) and `cli_<area>.go` per command group; `format_event.go` renders `watch` output |
| `internal/daemon/` | `daemon.Run` wiring, `plugins.go` (registration), `ipc_routes_<area>.go` (IPC handlers), `transport*.go` (listen, dial, handshake, reconnect) |
| `internal/protocol/` | Packet framing, pool, identity, `FlexBool`, constants |
| `internal/transport/` | TLS connection wrapper, side-channel dial, idle-timeout conn, plaintext identity, transport-neutral payload link |
| `internal/bluetooth/` | Shared Manager/mux/link logic plus platform backends: BlueZ/D-Bus on Linux and IOBluetooth on macOS (outgoing-only; native verification pending). Other platforms return a typed unsupported error |
| `internal/discovery/` | UDP broadcast and listener, mDNS advertise and browse, broadcaster ownership controller |
| `internal/device/` | `Device` (state, send channel, read and write loops), `Registry`, `devices.json` load and save |
| `internal/cert/` | Cert generation and loading, TLS config, fingerprints, pairing verification key |
| `internal/plugin/` | `Plugin` interface, registry, and dispatch (timeouts, panic recovery) |
| `internal/sysexec/` | Injectable subprocess runner and cached executable lookup |
| `internal/fsutil/` | Filename sanitisation and `O_EXCL` unique file creation |
| `internal/hooks/` | Event-driven local command hook runner |
| `internal/netutil/` | Bounded exponential backoff for accept/read loops |
| `internal/desktop/` | Shared clipboard and audio backends used by independent plugins |
| `internal/plugins/<name>/` | One package per KDE Connect plugin |
| `internal/ipc/` | IPC wire types (`proto.go`), server, watch streaming, built-in handlers |
| `internal/events/` | Event bus and event type constants |
| `internal/config/` | Config struct, defaults, load, validation, XDG paths |
| `internal/log/` | Logging facade over zap (the only package that may import zap) |
| `internal/doctor/` | `kcd doctor` environment checks |
| `internal/testutil/` | `MockPeer` (fake KDE Connect peer), `StartTestDaemon` |
| `internal/integration/` | End-to-end tests (build tag `integration`) |
| `pkg/client/` | Public Go client for the IPC socket |
| `docs/` | `ARCHITECTURE.md`, `IPC_PROTOCOL.md`, `CLIENT_GUIDE.md`, `CLI.md`, `CONTAINER.md`, `PROTOCOL_COMPAT.md`, `PERFORMANCE.md`, `DBUS.md`, and `schema/{ipc,events}.schema.json` |
| `packaging/` | systemd units (user, system, socket-activated), completions, `kcd.example.toml`, firewall rules, Nautilus extension |
| `desktop-integration/` | Waybar and other desktop integrations |

---

## Daemon Startup Order

`daemon.Run()` (`internal/daemon/daemon.go`) wires things in this order (detailed in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md#9-daemon-lifecycle-internaldaemon)). Keep
the order when modifying startup:

1. Default `GOMEMLIMIT` to 64 MiB when unset, build the logger (`log.New(cfg.LogLevel)`), and validate the config (`cfg.Validate`; an invalid config is fatal).
2. Load or generate the TLS certificate (`cert.LoadOrGenerate`), and build `cert.TLSConfig`.
3. Create the event bus (`events.NewBus`) and the device registry (`device.NewRegistry`).
4. Load state (`initStateManager`): acquire the state lock for the load, read `devices.json` with migrations, prune stale unpaired devices, then start the save loop.
5. Create the plugin registry (`plugin.NewRegistry`), register plugins (`setupPlugins`: **pair first**, then each one enabled in `cfg.Plugins`), and start event hooks (`hooks.New(...).Start(ctx)`).
6. Bind the TCP listener (`bindTCPListener`, which may fall back inside `1716–1764` and update `cfg.TCPPort`), then build the identity packet from `plugins.Capabilities()`.
7. Start the optional Bluetooth transport (BlueZ Profile1 on Linux, IOBluetooth on macOS, typed unsupported elsewhere) with a certificate-bearing identity. A missing adapter, missing BlueZ, unsupported platform, or denied macOS permission is logged and LAN continues.
8. Create the broadcaster controller, watch network changes (netlink on Linux), start the mDNS advertisement (always on), and start the reconnect-broadcast sync on connect/disconnect events.
9. Create the IPC handler (`ipc.NewHandler`), register pairing and plugin routes, set the pair-dial hook, and start the primary IPC server plus the optional `ipc.readonly_socket` server.
10. Start the transport (`runTransport`: UDP listener, discovery, TCP accept loop), then start Bluetooth reconnects for paired devices left offline by a restart.
11. Send `READY=1` to `$NOTIFY_SOCKET` if set (systemd `Type=notify`), and install the SIGHUP reload handler. Today it reloads commands, notification filters and the log level only.
12. Block on `<-ctx.Done()`, wait for the state saver (`sm.wait`), then unmount SFTP mounts within `shutdownUnmountBudget`, close plugins through the registry's `io.Closer` hook, and log pool statistics.

---

## Plugin System

### Interface (`internal/plugin/plugin.go`)

```go
type Plugin interface {
    Name() string
    IncomingTypes() []string   // packet types handled inbound
    OutgoingTypes() []string   // packet types sent
    Timeout() time.Duration    // dispatch budget for Handle
    Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error
    OnConnect(dev device.Peer)
    OnDisconnect(dev device.Peer)
}
```

`plugins.Capabilities()` returns the union of all registered plugins'
incoming and outgoing types. Those go in the identity packet, so the peer knows
what kcd supports.

### Constructors

Every plugin has a `New<Name>Plugin(...)` constructor. **Always use it**, never
a struct literal. Signatures differ (most take some of `cfg`, `bus *events.Bus`,
`tlsConfig *tls.Config`, `logger log.Logger`, plus variadic options). The
source of truth is the code:

```bash
grep -rn "^func New[A-Za-z]*Plugin(" internal/plugins/
```

### Writing a plugin handler

- `switch pkt.Type` first. A status packet must never be treated as a command.
- Decode into plugin-owned types. **Inbound optional fields are pointers**, so absent and zero stay distinct.
- **Outbound: no `omitempty` on a zero value that means something** (`false`, `0`, `""` that the receiver acts on).
- Validate every peer field (type, range, length). Peer-controlled strings never become paths, commands or event names without sanitising or allowlisting.
- Android sends some numbers and bools as strings. Use `protocol.FlexBool` (and a flexible int alongside it) to accept both. Always *send* the type the spec says.
- Check units and field names against the spec schemas for every field you touch.
- Publish an event (`bus.Publish(events.TypeX, dev.ID(), payload)`) for anything clients should be able to observe.

### Adding a new plugin: checklist

1. `internal/plugins/<name>/` with `<name>.go` (constructor, Name, types, Timeout, OnConnect/OnDisconnect), `handle.go`, `types.go`.
2. Config toggle in `PluginConfig` (`internal/config/plugins.go`), defaulting to `true` in `Defaults()`, plus a case in `globalPluginEnabled` (`internal/config/config.go`), and a settings struct if needed.
3. Register it in `internal/daemon/plugins.go`.
4. IPC: a constant in `internal/ipc/proto.go`, and a handler in `internal/daemon/ipc_routes_<area>.go` using the `deviceRoute` / `pluginRoute` helpers (`ipc_route_helpers.go`) and `ipc.Err(...)` error codes. Add the plugin name to the advertised list in `CmdHello` (`internal/daemon/ipc_routes.go`) and `kcd version --json` (`cmd/kcd/main.go`).
5. A client method in `pkg/client/`, and a CLI command in `cmd/kcd/cli_<area>.go` with shell completions in `packaging/`.
6. Event types in `internal/events/bus.go` (add them to `All()`; opt-in types to `OptInOnly()`).
7. Docs: `packaging/kcd.example.toml`, `docs/IPC_PROTOCOL.md` (commands §3, events §5, packets §6/§7), `docs/PROTOCOL_COMPAT.md` (the capability matrix test checks it), `docs/schema/{ipc,events}.schema.json`, `docs/CLIENT_GUIDE.md`, `docs/CLI.md`. Cover the error cases: device disconnected, plugin disabled, malformed payload.
8. Tests (see Testing), including refreshed golden configs (`internal/config/testdata/golden/`; `UPDATE_CONFIG_GOLDEN=1` only for an intentional change).

---

## IPC Protocol (summary; full spec in `docs/IPC_PROTOCOL.md`)

- Socket: `$XDG_RUNTIME_DIR/kcd/kcd.sock`, mode 0600, plus an optional read-only socket (`ipc.readonly_socket`) for untrusted readers. NDJSON. One request per connection by default; `hello` with `"keepAlive": true` opens a persistent session.
- Request: `{"cmd":"pair","payload":{"deviceId":"..."}}` (keep-alive requests may carry an `id` for correlation).
- Response: `{"ok":true}` · `{"ok":true,"data":...}` · `{"ok":false,"code":"...","error":"...","details":...}`. Return typed errors with `ipc.Err(ipc.Code..., msg, details)` so `pkg/client`'s `errors.Is` helpers work.
- Reject any IPC line over `maxIPCLine` (`readIPCLine`), and refresh the per-request read deadline on keep-alive connections.
- `watch` keeps the connection open and streams `events.Event` as NDJSON. Filters go in the payload: `{"cmd":"watch","payload":{"events":["battery.update"],"since":123}}`. The first event is always `state.snapshot`; `since` resumes from the replay ring while it is still retained. The `kcd watch` CLI reconnects with backoff (1 s → 30 s).
- **IPC changes are additive only:** new commands, new optional fields, new event types. Never change the meaning of an existing command or field. Every command and event must be documented in `docs/IPC_PROTOCOL.md`, and `docs/schema/{ipc,events}.schema.json` must stay in sync.

## Event Bus

- `events.Bus` is a non-blocking fan-out with a 256-event replay ring (`EventsSince`). Plugins publish; IPC watchers and internal subscribers receive.
- `bus.Subscribe(capacity, filters...)`: capacity comes **first** (`0` means the default of 64; `events.WatchSubscriberCap` (256) is for watch streams). Always `defer sub.Close()`.
- A full subscriber channel **drops** events (with a warning). Publishing never blocks.
- An empty filter means every event *except* the opt-in types (`events.OptInOnly()`: `sms.incoming`, `sms.attachment`, `prompt`). Those must be named explicitly: SMS subscriptions make the phone push every message, and prompts are a consent decision.
- `bus.HasSubscribers(type)`, `bus.HasExplicitSubscribers(type)` and `OnSubscriberChange` let plugins run work only while someone is actually listening. Use them to keep idle cost at zero.
- **Never publish secrets** (SFTP passwords, clipboard text, message bodies) on the bus: payloads stay in the replay ring, and non-opt-in events reach `ipc.readonly_socket` clients.

## Discovery & Connection

| Path | Behaviour |
|---|---|
| mDNS advertise (`_kdeconnect._udp`) | Always on; responder only, no timers |
| UDP listener (port 1716) | Always on; feeds sightings to the dial logic |
| UDP broadcast and mDNS browse | **On demand**, reference-counted by owner: `pairing` (`kcd pair` listen mode) and `reconnect` (a paired device is offline) |
| Reconnect | Per-device loop with exponential backoff. Sightings wake it immediately; it gives up after `reconnect.stale_after` until the next sighting |

Dial targets (`LastIP`/`LastPort`) persist in `devices.json`. Paired sightings
dial the sighted address, authenticated after connecting by CN and pinned
fingerprint.

## Device State Machine

```
Unpaired ── local requests ──► PairRequested ── peer accepts ──► Paired
   │                               └─ peer rejects ─────────────► Unpaired
   └──── peer requests ──► PairRequestedByPeer ── user accepts ──► Paired
                                   └─ user rejects ─────────────► Unpaired
Paired ── peer requests pairing again ──► PairRequestedByPeer
```

Pending states expire after `pairing.timeout_secs`, capped at Android's
30-second requester and 25-second receiver windows. A restart restores
pending states as `Unpaired`. Use `dev.State()`, `dev.SetState()`, and
`dev.TransitionState()` for mutex-guarded state access. State changes are
persisted to `devices.json` (`ID`, `Name`, `Type`, `State`, `CertFP`,
`LastSeen`, `LastIP`, `LastPort`, `Transport`, `BluetoothAddress`).

---

## Comment Policy

**Explain why, never what.** A comment whose deletion loses no information should be deleted.

**Required:**
- Security rationale: what an attacker gains without a validation, and why an input is rejected.
- Protocol facts the code can't show: a wire quirk, an Android-only behaviour, units, a literal error string worth matching on.
- Invariants a plausible future edit would break.
- The reason behind every timeout, retry count or magic number.

**Not wanted:**
- Restating the next line of code.
- Change narration (`used to`, `is now`, `no longer`, `fixed`). Git history owns that.
- Dev-process references: phases, planning documents, issue or spec numbers, review IDs. Those go in commit messages.
- `TODO` / `FIXME` / `XXX` (the `godox` linter rejects them). Track open work outside the code.
- Prose that duplicates this file or `docs/`.

**Godoc stays** on exported identifiers: one line, starting with the identifier (`// Name does X.`). Comments end with a period (`godot` linter).

**A comment block over 8 lines is usually two comments**, a contract and a history. Keep the contract and drop the history. When trimming a block that touches validation, TLS, key handling, timeouts or the wire format, keep its *reason*.

---

## Code Conventions

- **Errors:** `fmt.Errorf("<pkg>: <verb> <object>: %w", err)`. Lowercase, wrapped with `%w`, checked with `errors.Is/As`. Never discard persistence errors. Never panic on peer input, files or config.
- **Logging** (`internal/log`): lowercase messages prefixed with the subsystem (`"mpris: seek failed"`), snake_case keys that reuse existing names (`device_id`, `plugin`, `path`, `port`, `remote_addr`). Never log secrets or private content (SFTP passwords, clipboard text, SMS and notification bodies). Rate-limit anything that can loop.
- **Concurrency:** every goroutine has an owner and an exit. Hold locks only around memory, never across `Send`, I/O or callbacks. No exported mutexes.
- **Timers:** no ticker that runs at idle. Arm on demand and stop when done. Every retry loop backs off and exits on `ctx.Done()`.
- **Type assertions:** use comma-ok (`v, ok := x.(T)`) on `dbus.Variant` values and untrusted `any` payloads; background watchers run without `recover()`.
- **Portability:** CI builds `linux/{amd64,arm64,arm(v7)}` and `darwin/{amd64,arm64}`. Put Linux-only syscalls (`ioctl`, netlink, `uinput`) behind `//go:build linux` with `!linux` stubs, and never hardcode 64-bit kernel struct layouts (for example `struct input_event`).
- **Lifecycle:** locks, temp directories, file descriptors, timers and goroutines must be released on shutdown or cancellation. An init helper must not `defer` a resource it is meant to keep; return the closer and release it at daemon shutdown.
- **Processes:** pass an argv slice to `exec.Command`. Never `sh -c` with peer data (only user-configured commands go through a shell). No subprocess per high-frequency event.
- **Files:** write important state to a temp file, then rename. Create new files with `O_EXCL`. Sanitise and confine any path derived from peer data.
- **Config:** new keys go in `internal/config` with defaults in `Defaults()` and validation in `Validate()`, and are documented in `packaging/kcd.example.toml`. Add any user-facing path key to `expandPaths` so a leading `~` or `~/` works.
- **Dependencies:** must build with `CGO_ENABLED=0`. Prefer the stdlib for anything under ~50 lines.

## Testing

- Unit tests sit next to the code. Integration tests live in `internal/integration` (`//go:build integration`).
- Helpers:
  - `log.NewTest(t)` gives a test logger; `log.Observe()` captures logs for assertions.
  - `testutil.NewMockPeer` / `DialPipe` / `SendPacket` / `ReadPacket` give a fake KDE Connect peer.
  - `testutil.FakeSender` records plugin packets; `testutil.ExpectEvent` waits for a typed event.
  - `testutil/daemonstart.StartTestDaemon(t, cfg)` gives a daemon plus an IPC client.
- Tests are deterministic: no `time.Sleep` to wait for goroutines; use channels or bounded `select` waits. Helpers call `t.Helper()`. Prefer table tests.
- Code that runs external commands takes an injectable runner, so tests never spawn real `loginctl`, `xdotool` and so on.
- A bug fix comes with a test that fails without the fix.

## Performance Contract

Performance work is part of the Bluetooth transport contract, not an optional
optimisation. Keep these invariants when changing packet or mux code:

- `just bench` runs the P0 benchmarks. `scripts/bench-check.sh` reports the
  reference numbers; they were measured on the author's host and are advisory
  by default. Compare before/after on the same host and use
  `BENCH_STRICT=1` only for a local gate; do not gate a change on absolute
  throughput from another machine.
- Keep the mux credit window and frames at 4 KiB. Android and the KDE desktop
  use a fixed 4 KiB channel buffer; a larger credit window can overflow their
  write buffer. Do not remove read/write deadlines to improve a benchmark; a
  stuck peer must still time out.
- Do not add an idle ticker, periodic Bluetooth scan, or keepalive without a
  captured HCI/Android trace and a recorded decision in `docs/PERFORMANCE.md`.
- Bluetooth remains opt-in and experimental until the reliability gates in
  `docs/PERFORMANCE.md` pass. Do not turn it on by default in a performance
  change.
- Record before/after numbers, host, kernel, Go version and build provenance
  when changing a hot path. Keep raw captures outside the repository.

## Verification (what CI runs)

```bash
gofmt -l .                                              # prints nothing
go vet ./...
golangci-lint run                                       # govet, staticcheck, unused, depguard, godot, godox, misspell...
CGO_ENABLED=1 go test -p 1 -race -count=1 ./...
CGO_ENABLED=1 go test -tags integration -race -count=1 ./internal/integration/...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/kcd ./cmd/kcd && file bin/kcd
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags="-s -w" -o /dev/null ./cmd/kcd
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o /dev/null ./cmd/kcd
go mod tidy && git diff --exit-code go.mod go.sum
```

CI also runs `go mod verify` and validates `.goreleaser.yaml`.
`just build`, `just test` and `just integration` wrap the common cases.
`just bench` and `scripts/bench-check.sh` run the P0 bluetooth/protocol
benchmarks manually; they are not a CI gate.
`hk check` runs the pre-commit set. If `go` is missing, `mise install`
provides the pinned toolchain. Report failures with their output; never claim
a check passed without running it.

## OpenCode feature workflow

### KCDBar repository boundary

- The optional native menu bar client lives in private `faw7an/kcdbar`. This
  repository owns the daemon, IPC server/protocol, KDE Connect plugins,
  daemon-side macOS support, CLI, and their Go tests. It must not regain a
  duplicate KCDBar package or KCDBar app release workflow.
- KCDBar is a client of the separately installed daemon over IPC. Do not move
  daemon implementation into KCDBar or couple its build to Go. Keep the full
  IPC specification authoritative here; maintain the app-facing compatibility
  summary and app tests in `faw7an/kcdbar`.
- For app work, check the standalone repository's latest `handoff.md` and
  `bridge.md` as well as relevant cross-repo issues/reports. If an IPC change is
  required, implement/document the additive daemon change here and link the
  corresponding KCDBar work across repositories.

### User handoff and code authorization

- The user has directed Codex not to make code changes unless they explicitly
  ask for code changes. For new implementation requests, Codex writes or updates
  a feature brief under `docs/feature/` and updates `bridge.md`; do not implement
  the feature in source code. Keep the brief specific enough for OpenCode to
  inspect, implement, and report back for review.
- At the start of every OpenCode task, read `bridge.md` after this file and
  `handoff.md`. Treat it as the latest conversation handoff; check its update
  date and active instructions before coding. Codex updates `bridge.md`
  whenever a new request, correction, or implementation finding needs to be
  passed to OpenCode. OpenCode should preserve prior entries and append a dated
  update when useful.
- Before implementation and before closing a review, inspect open bug reports
  in `docs/features/issues/` and implementation reports in `docs/review/`. Fix
  applicable reported issues, add regression coverage, and record actual
  outcomes in the issue/review artifacts.

### Execution environment

Assume coding and automated checks run inside a Linux isolated container. The
user will perform native macOS and physical-device verification. Do not claim
to have run the macOS app, exercised macOS-only APIs, inspected live macOS UI,
or tested with a KDE Connect phone unless that actually happened in an available
environment. Run every relevant test suite and check that can execute in Linux,
including platform-independent tests; do not skip runnable tests just because
native Mac verification remains. Use Darwin cross-builds/static checks where
available. Separate genuine failures from tests unavailable because they need
macOS frameworks, native UI, permissions, or a physical phone. In the feature
review report and handoff, list only those unavailable native Mac/device checks
for the user, with setup, permissions, and expected results.

For a task prepared for OpenCode, read `AGENTS.md`, then `handoff.md`, then
`bridge.md`, then the matching brief under `docs/feature/<feature>.md`. The
feature brief is the task scope; consult the existing implementation and the
linked architecture, CLI, IPC, and testing docs before editing. When a brief
conflicts with code, verify the current behavior and update the brief or
handoff with the discrepancy.

`bridge.md` is the durable conversation bridge across Codex sessions and
machines. Read its newest dated entry first; preserve earlier entries and
append new user instructions, concrete findings, and cross-repository links.
Update `handoff.md` when the active task or next steps change.

Implement only the requested feature and preserve unrelated working-tree
changes. Add or update tests for the behavior being changed, run the relevant
checks from the brief and this file, and report only checks that actually ran.
Update durable user documentation and `docs/MACOS_TESTING.md` when applicable.

### Fallback behavior

- Do not add a fallback, retry, recovery path, inferred default, or silent
  substitution merely to make a failure appear successful or keep the UI
  populated. Such behavior can hide the real state and produce unpredictable
  results.
- Add fallback behavior only when the user explicitly requests it or an
  existing protocol/product contract requires it. Keep it narrow, deterministic,
  and covered by tests; document the triggering condition and observable result.
- When required data or an operation is unavailable, preserve the actual
  failure/state and show a clear error or empty state. Do not fabricate data,
  identity, success, or state. If a safe behavior cannot be determined from the
  request and existing contract, report the gap before choosing a new fallback.
- Do not remove existing fallback behavior outside the requested scope without
  documenting the impact and getting direction where it changes user-visible
  behavior.

Before handing the implementation back for review, create
`docs/review/<feature>/IMPLEMENTATION.md`, using the feature name from
`docs/feature/<feature>.md`. The report must summarize implemented behavior,
important design/security/compatibility choices, files changed, checks and
their actual results, and remaining manual verification. Keep the original
feature brief as the request and acceptance criteria; the review report records
what was actually delivered. Do not mark unverified behavior as complete, and
do not push or merge unless the user asks.

### Review issue queue

Before implementing a feature or marking its review complete, read applicable
open reports under `docs/features/issues/`. Each report records an actionable
finding, evidence, expected behavior, and regression coverage. Resolve applicable
issues in code, add tests, and run all checks available in Linux; then update
the report with its resolution and actual check results. Keep issue reports as
an audit trail instead of deleting them. Leave only checks that genuinely need
native macOS or a physical device pending for the user.

KCDBar UI implementation and native retest reports now live in private
`faw7an/kcdbar`; read its `AGENTS.md`, `handoff.md`, `bridge.md`, and issue
queue before app work. Cross-cutting SFTP lifecycle issue 006 remains tracked
in this daemon repository because mount behavior is owned here; coordinate its
bar-facing state with the standalone app repo.

---

## Key File Locations (runtime)

| Purpose | Path |
|---|---|
| Config | `$XDG_CONFIG_HOME/kcd/kcd.toml` (`~/.config/kcd/kcd.toml`), overridable with `--config` / `KCD_CONFIG` |
| TLS cert / key | `~/.config/kcd/cert.pem`, `~/.config/kcd/key.pem` |
| Paired devices | `$XDG_STATE_HOME/kcd/devices.json` (`~/.local/state/kcd/devices.json`) |
| IPC socket | `$XDG_RUNTIME_DIR/kcd/kcd.sock`, in a `kcd/` subdirectory, not directly in the runtime dir |
| Downloads | `~/Downloads/kcd/` (`download_dir`) |
| Album art cache | `$XDG_CACHE_HOME/kcd/art/` |
| SFTP mount points | `$XDG_RUNTIME_DIR/kcd/mnt/` (`$XDG_STATE_HOME/kcd/mnt` without a user session). Never under a bulk-deletable user folder, because `rm -rf` descends into a live mount |
| systemd user unit | `~/.config/systemd/user/kcd.service` (sources in `packaging/`) |

## Known Gaps (don't report these as "done")

| Area | Status |
|---|---|
| **Un-arming the phone** | Not possible. Android's `haveMessagesBeenRequested` is set by any `sms.request*` packet and nothing clears it, so the phone pushes every new message for the life of the connection. kcd's only lever is consent: unfiltered subscribers never receive the opt-in SMS types, so an incidental `kcd watch` doesn't arm the phone. Once armed, ending it requires disabling the plugin on the phone. |
| **macOS device verification** | Pairing and broad plugin interoperability with a KDE Connect phone are not fully verified. See `docs/MACOS_TESTING.md`; do not report the macOS milestone as fully validated until those checks pass. |
| **macOS desktop features** | Apple Music.app control and call pause/resume need live Automation permission and phone verification; other Mac players and digitizer remain unsupported. Native SFTP mounting has been verified read-only on an iTel RS4; macOS writes remain opt-in pending device tests. Remote input and Presenter have partial live confirmation; scroll, keyboard, Retina alignment, and conditional screen lock still need device-level checks. |
| **Bluetooth transport** | Opt-in and experimental (`[bluetooth] enabled = true`). Linux uses the OS-level BlueZ bond; macOS uses the IOBluetooth backend (outgoing-only; power/sleep recovery needs a daemon restart) but has not been validated on native hardware or a real phone. Both rely on the OS bond (not KCD pairing), have no TLS, and do not support SFTP over RFCOMM. Tested with Android peers only; keep LAN as the fallback. |

## References

- Protocol spec (official): https://invent.kde.org/network/kdeconnect-meta/-/blob/master/protocol.md (schemas in `schemas/`)
- Android app (reference behaviour): https://invent.kde.org/network/kdeconnect-android
- KDE desktop implementation: https://invent.kde.org/network/kdeconnect-kde
- `godbus`: https://pkg.go.dev/github.com/godbus/dbus/v5 · MPRIS2: https://specifications.freedesktop.org/mpris-spec/latest/
- `libp2p/zeroconf/v2`: https://github.com/libp2p/zeroconf · `urfave/cli/v3`: https://cli.urfave.org/
