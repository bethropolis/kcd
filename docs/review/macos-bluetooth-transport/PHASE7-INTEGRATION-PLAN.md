# macOS Bluetooth transport — Phase 7 product integration plan

Status: planning only. Phase 7 is blocked on Phase 0 #3 evidence and transport
stability; nothing here authorises production changes yet.
Date: 2026-12-07
Owner: OpenCode in `faw7an/kcd` (daemon repository)
Feature brief: [`docs/feature/macos-bluetooth-transport.md`](../../feature/macos-bluetooth-transport.md) (§ Phase 7)
Parent plan: [`docs/MACOS_BLUETOOTH_PLAN.md`](../../MACOS_BLUETOOTH_PLAN.md)
Review record: [`IMPLEMENTATION.md`](IMPLEMENTATION.md)

Scope: product integration only — `kcd doctor`, an optional
`kcd bluetooth list`, launchd/permission documentation, and the full docs/support
matrix. No daemon UI, no KCDBar UI, no new plist, and no production code in this
task.

This plan was written from static inspection in a Linux container. No Go tests,
Darwin builds, native macOS checks, permission prompts, or Android tests were
run for this document. Items marked **[Mac]** or **[Phone]** require native
verification.

> Phase numbering differs between documents. The feature brief makes Phase 7
> product integration (the scope here). The older parent plan calls product
> integration Phase 6 and tests Phase 7. Use the feature brief numbering.

---

## 1. Current state verified in this checkout

| Fact | Evidence / consequence |
|---|---|
| Phase 2 is committed as `6746e1b` | `internal/bluetooth/platform.go`, `manager.go`, `bluez_linux.go`, `platform_darwin.go`, `platform_other.go`; `IMPLEMENTATION.md` records Phases 0–2 only. Phases 3–6 are not implemented. |
| macOS currently returns a typed unsupported error | `internal/bluetooth/platform_darwin.go`: `Backend() == "IOBluetooth"`, `Probe`/`newPlatform` wrap `ErrUnsupported`. `kcd doctor` correctly reports an optional non-failure with that reason. |
| `kcd doctor` has no structured Bluetooth status | `internal/doctor/doctor.go:checkBluetooth` probes directly and returns one `Check`; it cannot show controller power, permission, or paired counts. |
| The doctor CLI would probe as its own process | `cmd/kcd/cli_doctor.go` calls `doctor.Run()`. If doctor probed IOBluetooth directly for controller/permission facts, it would test the CLI process's TCC identity, not the daemon's. That is the wrong process for a permission answer. |
| There is no `kcd bluetooth` command | `cmd/kcd/main.go` command list has `connect`, `devices`, `status`, `doctor`, but no `bluetooth` group. |
| `kcd devices` only knows KCD devices | A newly OS-bonded phone with no KCD record has no address the user can copy for `kcd connect --bluetooth`. |
| IPC has no Bluetooth status/list commands | `internal/ipc/proto.go` has `ConnectPayload{Bluetooth}` and `StatusDevice.BluetoothAddress`, but no transport status or bonded-device list. |
| The read-only socket is an allowlist | `internal/ipc/server.go:readOnlyCommand` permits `hello`, `devices`, `status`, `battery`, `connectivity`, `mpris_status`. New read commands must be added deliberately. |
| **A launchd plist already exists** | `packaging/io.github.bethropolis.kcd.plist` is a LaunchAgent (label `io.github.bethropolis.kcd`) and `scripts/install-macos.sh` renders/installs it. This contradicts the feature brief's “There is no `packaging/launchd/`” line. The brief predates this file; do **not** add a second plist or a `packaging/launchd/` tree. |
| Docs still describe macOS Bluetooth as unsupported | `README.md`, `packaging/kcd.example.toml`, `docs/MACOS_SUPPORT.md`, `docs/CLI.md`, `docs/ARCHITECTURE.md`, `docs/PROTOCOL_COMPAT.md` all need a coordinated update once the backend lands. |
| No config keys are needed for Phase 7 | `BluetoothConfig` already has `enabled`, `adapter`, `settle_delay`, `connect_timeout`, `prefer`, `lan_fallback_after`. Preserve them; `adapter` is ignored on macOS. |
| No Bluetooth event type is needed | Status and list are on-demand reads. Do not add a polling event or idle ticker; keep the zero-idle-cost contract. |

---

## 2. Entry gate: do not start Phase 7 without these

Phase 7 is convenience/product work after transport stability. Starting it
early would force false support claims into doctor/docs and produce config or
CLI surface with no working backend. All of the following must be recorded in
`IMPLEMENTATION.md` before implementation starts.

### 2.1 Transport gate

| Gate | Required evidence | Where recorded |
|---|---|---|
| Phase 3 bridge | Darwin static build, queue/thread/lifecycle tests, no callback-after-release race | `IMPLEMENTATION.md` Phase 3 |
| Phase 4 outgoing | Real Android phone: `kcd connect --bluetooth <MAC>` opens RFCOMM, cert pin verified, ping and notification flow, MTU/partial-write notes, phone model and macOS version | `IMPLEMENTATION.md` Phase 4 + `bridge.md` |
| Phase 5 incoming | Written go/outgoing-only decision. If incoming: callback order proves the OS bond check happens before any identity byte; unbonded sender rejected; paired sender accepted. If not: outgoing-only is explicitly scoped in all docs. | `IMPLEMENTATION.md` Phase 5 |
| Phase 6 recovery | Bluetooth off/on, sleep/wake, phone out-of-range/return, daemon restart without a restart requirement; no polling added; Linux BlueZ restart regression remains green | `IMPLEMENTATION.md` Phase 6 |
| Stability | 20 consecutive connect/disconnect/reconnect cycles with no daemon restart and no goroutine/fd leak; at least 2 hours idle with no unexpected wakeups or CPU. **[Mac]** for the native measurements; Linux race/leak tests in CI. | `IMPLEMENTATION.md` Phase 7 |
| Open issues | No open P1/P2 Bluetooth issue in `docs/features/issues/` | issue report |

If Phase 5 fails, Phase 7 still proceeds **outgoing-only**, but every doc and
doctor line must say so. Do not describe incoming as supported.

### 2.2 Phase 0 #3 evidence — the launch-context decision

The Phase 0 report currently has no results. Phase 7 needs the filled
decision-table row #3 plus a re-test with the **actual daemon binary**, because
a probe binary's TCC identity may not match the installed daemon.

Required matrix, with prompt text, allow/deny, list result, and relevant
`log stream --predicate 'subsystem == "com.apple.Bluetooth"'` lines:

| Context | How it is launched | What must be recorded |
|---|---|---|
| Terminal | `kcd daemon` with `[bluetooth] enabled = true` | Prompt name, allow/deny, `kcd doctor` output, daemon log |
| Existing LaunchAgent | `scripts/install-macos.sh` rendered plist, `launchctl bootstrap gui/$UID ...` | Same. This is the standalone-daemon path that must not silently break. |
| Minimal `.app` bundle | Binary inside `Contents/MacOS`, `Info.plist` with `NSBluetoothAlwaysUsageDescription` (and `NSBluetoothPeripheralUsageDescription` for older macOS) | Bundle identifier, signing identity, prompt name, allow/deny, whether the daemon's child process inherits the grant |
| Sandboxed bundle | Only if a sandbox is proposed | `com.apple.security.device.bluetooth` entitlement; otherwise not applicable — the daemon is not sandboxed today |

The result must name:

1. the supported launch context(s);
2. whether a bare launchd job can hold Bluetooth permission;
3. whether an app bundle is required;
4. what `Info.plist` usage strings and signing identity are required;
5. whether rebuilding/ad-hoc signing invalidates the grant.

If no background context works, Phase 7 packaging work stops at documentation
and a product decision. Do not lower security settings or request elevated
privileges to force permission (brief rule 7).

### 2.3 What remains out of scope

- KCDBar UI or app implementation (separate repository and brief).
- Bundling or managing the daemon from KCDBar.
- A second launchd plist or a `packaging/launchd/` tree.
- New `[bluetooth]` config keys, new defaults, or config-file rewriting.
- New event types, polling, periodic scans, or keepalives.
- iOS/iPadOS Bluetooth support. The plan's Android-only claim must be verified,
  not assumed; see §6.5.

---

## 3. Workstream A — `kcd doctor`

### 3.1 Rule: doctor must not probe IOBluetooth itself

On macOS, Bluetooth permission belongs to the process that calls IOBluetooth.
`kcd doctor` is a separate CLI process from `kcd daemon`; probing from doctor
would answer the wrong question and could trigger a prompt under the CLI's TCC
identity.

Therefore:

- The daemon owns all Bluetooth facts (controller power, permission result,
  bonded count, registration state).
- `kcd doctor` reads them over IPC with a short deadline.
- If the daemon is not running, doctor says the transport state is unknown. It
  must not infer “unsupported” from a failed local probe.

This also keeps `kcd doctor` useful when the daemon has a different launch
context from the terminal.

### 3.2 Additive IPC command: `bluetooth_status`

Add to `internal/ipc/proto.go`:

```go
const (
    CmdBluetoothStatus = "bluetooth_status"
    CmdBluetoothList   = "bluetooth_list"
)

// BluetoothStatus is the transport snapshot used by doctor and status clients.
// It intentionally contains no addresses, device IDs, certificates or pins.
type BluetoothStatus struct {
    Enabled          bool   `json:"enabled"`
    Platform         string `json:"platform"`         // linux, darwin
    Backend          string `json:"backend"`          // BlueZ, IOBluetooth, unsupported
    Supported        bool   `json:"supported"`
    Registered       bool   `json:"registered"`
    ControllerPower  string `json:"controllerPower"`  // on, off, unknown
    Permission       string `json:"permission"`       // not_applicable, granted, denied, unknown
    BondedDevices    *int   `json:"bondedDevices,omitempty"`
    KCDPairedDevices *int   `json:"kcdPairedDevices,omitempty"`
    Detail           string `json:"detail,omitempty"`
}
```

Semantics:

- `supported` means the backend code path exists and compiles, **not** that it
  was verified on this machine. A macOS stub returns `false`.
- `registered` means the profile/controller is registered with the OS.
- `controllerPower` is `unknown` when the daemon has not observed it. Do not
  guess `on` from config.
- `permission` is `not_applicable` on Linux, `unknown` until the daemon has
  actually exercised the macOS permission-sensitive API, and `denied` only
  when a denial was observed. Never probe solely to fill this field.
- Pointer counts distinguish “unknown” from zero.
- `KCDPairedDevices` counts KCD-paired devices with a stored Bluetooth address,
  not all paired devices. The label in doctor must say “KCD-paired”.
- `Detail` is short, actionable, and non-sensitive: for example
  `adapter hci0 not found`, `transport not implemented on macOS yet`, or
  `Bluetooth permission was denied for the daemon`.

Handler: `internal/daemon/ipc_routes_bluetooth.go` (new file), registered
unconditionally like `connect` so a disabled/unsupported transport returns a
typed error rather than `unknown_command`.

- `bluetooth_status` when disabled: return `ok:true` with `enabled:false` and a
  short detail. This lets doctor distinguish “configured off” from “backend
  missing” without treating an expected state as an IPC failure.
- `bluetooth_list` when disabled: return
  `ipc.Err(ipc.CodeNotSupported, "Bluetooth is disabled in config", {"enabled": false})`.
  An empty list would falsely imply that no devices are bonded.
- Unsupported backend: `supported:false`, `detail` from `bluetooth.ErrUnsupported`.
- Permission denied: `CodePermissionDenied`, with no TCC database detail.
- BlueZ/system bus error: `CodeNotSupported` or `CodeInternal` with the cleaned
  error; never include a D-Bus object path containing a peer address.

Read-only socket: add `CmdBluetoothStatus` to `readOnlyCommand`. The payload has
counts and states only, no addresses or device identities.

### 3.3 Platform status implementation

Add a neutral `bluetooth.Status(ctx, adapter)` (per-OS file) returning:

```go
type Status struct {
    Supported       bool
    Registered      bool // filled by the daemon from Manager.Available()
    ControllerPower string
    Permission      string
    BondedDevices   *int
    Detail          string
}
```

- **Linux (`bluez_linux.go`)**: query `org.bluez` `GetManagedObjects`; find the
  configured adapter or the first powered adapter; read `Adapter1.Powered` and
  count `Device1` objects with `Paired=true`. Permission is `not_applicable`;
  a policy/DBus denial maps to `denied` with a “check D-Bus policy” detail.
  Bound the call with the doctor probe timeout (2 s).
- **macOS (`platform_darwin.go` / IOBluetooth bridge)**: once Phase 3 exists,
  read controller power with `IOBluetoothPreferenceGetControllerPowerState` and
  count `IOBluetoothDevice pairedDevices`. Only report `granted`/`denied` after
  an IOBluetooth call has actually succeeded/failed; otherwise `unknown`.
  Do not trigger a prompt from `bluetooth_status`.
- **Unsupported platforms (`platform_other.go` / macOS stub)**: return
  `Supported:false`, empty counts, and the existing `ErrUnsupported` detail.

The daemon composes `platform`, `Backend()`, `cfg.Bluetooth.Enabled`, and the
registry-derived KCD count. A `Manager` may be nil when Bluetooth is disabled or
unsupported, so the status path must not dereference it.

### 3.4 Doctor output contract

Keep `Check` additive: add `Notes []string` rendered indented for every state.
`Pass`/`Optional` keep their current meaning; `Detail` stays the failure reason.
Do not turn an unsupported transport green.

Proposed output:

```text
✓ Bluetooth (BlueZ)
    platform linux · adapter hci0 · controller on · permission not applicable · 1 bonded · 1 KCD-paired
```

```text
• Bluetooth (IOBluetooth) (optional) — IOBluetooth transport is not implemented on macOS yet
    platform darwin · LAN remains available; controller, permission and bonded devices are unavailable
```

```text
✗ Bluetooth (BlueZ) — controller is powered off
    Enable the adapter or keep LAN as the transport. Check `bluetoothctl show`.
```

```text
✗ Bluetooth (IOBluetooth) — permission denied for the daemon process
    Grant Bluetooth access in System Settings → Privacy & Security → Bluetooth,
    then restart the daemon. See the macOS Bluetooth setup section in
    docs/MACOS_SUPPORT.md.
```

```text
• Bluetooth (IOBluetooth) (optional) — daemon not running; transport state unknown
    Start the daemon to read controller, permission and bonded-device state.
```

Rules:

- `enabled=false`: one passing line `Bluetooth (<Backend>) — disabled in config`.
  Do not probe, connect D-Bus, or load IOBluetooth.
- `supported=false` and enabled: optional bullet, never a green check.
- `supported=true`, `registered=false`: failure with the registration error.
- `controllerPower=off`: failure (when enabled); Bluetooth cannot work.
- `permission=denied`: failure with the System Settings fix.
- `permission=unknown`: note, not a failure; explain that the daemon has not
  exercised the API yet.
- `bondedDevices=0`: pass with a note to bond the phone in System Settings
  (Linux: `bluetoothctl`). No failure — the transport itself is healthy.
- Never print MAC addresses, KCD device IDs, certificate fingerprints, pairing
  verification keys, or phone names in doctor. Counts and adapter names only.

Doctor must keep working when the daemon is down or the config is invalid. Add an
injectable lookup:

```go
type Options struct {
    BluetoothStatus func(context.Context) (*ipc.BluetoothStatus, error)
}
func Run() []Check { return RunWith(Options{}) }
```

`cmd/kcd/cli_doctor.go` supplies the lookup from `client.BluetoothStatus()`. If
building the client fails, pass `nil`; doctor reports “daemon status unavailable”
and continues with the other checks. Do not make doctor exit early because the
IPC status lookup failed.

### 3.5 Files and tests

| File | Change |
|---|---|
| `internal/ipc/proto.go` | `CmdBluetoothStatus`, `BluetoothStatus` |
| `internal/daemon/ipc_routes_bluetooth.go` (new) | status handler and conversion from `bluetooth.Status` |
| `internal/bluetooth/platform.go`, `bluez_linux.go`, `platform_darwin.go`, `platform_other.go` | `Status` contract and per-OS implementation |
| `internal/ipc/server.go` | allow `bluetooth_status` on the read-only socket |
| `internal/doctor/doctor.go` | `Check.Notes`, `Options`, status-driven Bluetooth check |
| `internal/doctor/doctor_test.go` | table tests: disabled, unsupported, daemon down, controller off, permission denied/unknown, zero bonded, counts |
| `cmd/kcd/cli_doctor.go` | supply status lookup; render notes |
| `pkg/client/client_bluetooth.go` (new) | `BluetoothStatus()` |
| `docs/CLI.md`, `docs/IPC_PROTOCOL.md`, `docs/CLIENT_GUIDE.md` | document output and fields |

Tests must assert that a fingerprint, certificate PEM, or MAC address never
appears in doctor output.

---

## 4. Workstream B — `kcd bluetooth list`

### 4.1 Decision: yes, but only after a working backend

`kcd devices` lists KCD-known devices and shows `bluetooth_address` after a
successful Bluetooth session. It cannot show a phone that is bonded in the OS
but has no KCD record yet. That is exactly the discovery gap: a new user needs
the MAC address to run `kcd connect --bluetooth` or `kcd pair --bluetooth`.

So add `kcd bluetooth list`, but only in the same release as a working backend.
Do not add the command as a stub while macOS still returns `ErrUnsupported`;
AGENTS.md rule 17 forbids a CLI surface that does nothing.

Linux gets the same command from BlueZ, so the contract is not macOS-only.

### 4.2 Sources and merge rule

Results come from **both** sources, clearly labelled:

1. **OS bond list** (authoritative for usable dial targets):
   - Linux: BlueZ `Device1` objects with `Paired=true`, with `Connected`,
     `Name`, `Address` from `GetManagedObjects`.
   - macOS: `IOBluetoothDevice pairedDevices`; `isPaired` must be true;
     `isConnected` gives link state.
2. **KCD registry** (`devices.json` / live registry): match by normalized
   Bluetooth address (`AA:BB:CC:DD:EE:FF`, case-insensitive; macOS hyphen form
   normalizes at the backend boundary).

Merge by address:

- Rows in both: show OS bond + KCD state.
- OS-only: show the address; KCD says `not paired`. The user can pair.
- KCD-only (bond removed): show the stored address with `bonded: false` and a
  hint to re-bond in the OS. Never claim it is dialable.

This makes the OS-bond versus KCD-pairing distinction visible.

### 4.3 IPC contract: `bluetooth_list`

```go
type BluetoothDevice struct {
    Address      string `json:"address"`      // normalized colon form
    Name         string `json:"name,omitempty"`
    Bonded       bool   `json:"bonded"`
    Connected    bool   `json:"connected"`    // OS link, not KCD session
    KCDDeviceID  string `json:"kcdDeviceId,omitempty"`
    KCDPaired    bool   `json:"kcdPaired"`
    KCDConnected bool   `json:"kcdConnected"`
}

type BluetoothListResponse struct {
    Devices []BluetoothDevice `json:"devices"`
}
```

Handler: same `ipc_routes_bluetooth.go`, no payload. Error cases:

| State | Response |
|---|---|
| `[bluetooth] enabled = false` | `CodeNotSupported`, message “Bluetooth is disabled in config”, details `{"enabled": false}` |
| Backend unsupported | `CodeNotSupported`, detail from `ErrUnsupported`; does not return an empty list |
| Permission denied | `CodePermissionDenied`, actionable message; does not return an empty list |
| OS has no bonded devices | `ok:true`, `devices: []`; CLI prints “No bonded Bluetooth devices found.” plus a bond hint |
| Platform query fails | `CodeInternal` with cleaned error; no partial fabricated list |

Read-only socket: **do not** add `bluetooth_list` to `readOnlyCommand`. It
exposes names and addresses of every OS-bonded device, including devices not
paired with KCD. `bluetooth_status` gives read-only clients counts without that
enumeration. Document this difference.

### 4.4 CLI: `kcd bluetooth list [--json]`

New `cmd/kcd/cli_bluetooth.go`, parent `bluetooth` group with a `list`
subcommand; register in `cmd/kcd/main.go`.

Human output:

```text
ADDRESS            NAME        BONDED  OS LINK  KCD
AA:BB:CC:DD:EE:FF  Pixel 9     yes     yes      connected (a1b2c3d4)
BB:CC:DD:EE:FF:00  Tablet      yes     no       not paired
CC:DD:EE:FF:00:11  Old phone   no      no       paired (offline)

Bonded means the OS Bluetooth pairing. KCD pairing is a separate
certificate-pinned step; pair with `kcd pair --bluetooth <address>`.
```

JSON follows the IPC fields (`kcd bluetooth list --json`). Omit addresses from
logs; the command writes only to stdout.

Logging and privacy rules for the handler and CLI:

- Do not log the result set, device names, addresses, or KCD device IDs.
- Never log certificate PEM, SHA-256 fingerprints, pairing verification keys,
  TCC database details, or any message/notification content.
- Error paths may log the operation and a cleaned error. Do not include a
  peer address in a list-command error; existing reconnect logs that already
  carry an address are outside this command.
- The command is user-initiated and on-demand; it must not publish an event or
  write to the event replay ring.

Do not add flags that change state (`--pair`, `--connect`, `--scan`). Those
already exist as `kcd pair`/`kcd connect`, and a scan would add polling. The
command is read-only and on-demand.

### 4.5 Files and checks

| File | Change |
|---|---|
| `cmd/kcd/cli_bluetooth.go` (new) | command group, table/JSON rendering |
| `cmd/kcd/main.go` | register the group |
| `pkg/client/client_bluetooth.go` | `BluetoothList()` |
| `packaging/kcd.fish-completion` | add `bluetooth` + `list`; bash/zsh are generated |
| `docs/CLI.md` | new `bluetooth` section, output and OS-bond explanation |
| `docs/IPC_PROTOCOL.md` | command, payload, response, error cases, read-only note |
| `docs/CLIENT_GUIDE.md` | client snippet |
| `docs/schema/ipc.schema.json` | verify: the current schema is a generic envelope with no command enum, so no change is expected. Record that finding in the implementation report instead of inventing a schema edit. |

Tests: table-driven handler tests for each error state; merge tests for
OS-only, KCD-only, both; address normalization (colon, hyphen, lowercase);
ordering stable (address ascending); JSON contains no certificate/pin fields;
CLI format test for empty list and hint text. No test may depend on a live
BlueZ/IOBluetooth stack; use the fake platform status/list seam.

---

## 5. Workstream C — launchd, permission, and the bundle question

### 5.1 Correct the brief's premise

The brief says there is no launchd packaging. In this checkout there is:
`packaging/io.github.bethropolis.kcd.plist`, installed by
`scripts/install-macos.sh` as a per-user LaunchAgent. It launches
`@KCD_BINARY@ daemon` directly, with `RunAtLoad`, `KeepAlive` on failure, and
log paths.

Phase 7 therefore does **not** add a plist. It decides whether that existing
LaunchAgent can hold Bluetooth permission, and documents the answer. If a
different launch shape is required, that is a separately approved change.

### 5.2 The permission / `Info.plist` / bundle question

A launchd plist cannot carry Bluetooth usage strings. `NSBluetoothAlwaysUsageDescription`
(and `NSBluetoothPeripheralUsageDescription` for older macOS) belong in an app
bundle's `Info.plist`. A bare binary launched by launchd may be attributed to
launchd or have no bundle identity, in which case macOS can deny access,
silently return no devices, or terminate the process. This is a TCC behavior,
not an IOBluetooth API contract; it must be measured (Phase 0 #3, re-tested with
the real daemon).

Signing matters too: ad-hoc signatures and rebuilds can change the TCC identity,
so a grant may not survive `go build` or `scripts/install-macos.sh`. Record this
if observed; do not promise a permanent grant.

### 5.3 Decision tree

| Phase 0 #3 / real-daemon result | Phase 7 action |
|---|---|
| LaunchAgent works | Keep the existing plist. Document that Bluetooth requires enabling it in config and granting permission on first run. No packaging code change beyond docs and tests. |
| Only Terminal works | Keep the LaunchAgent as the LAN-only service. Document that Bluetooth requires starting `kcd daemon` from Terminal, and that the LaunchAgent will report permission unavailable on macOS. `kcd doctor` must say why. Do not make KCDBar required. |
| Only an app bundle works | Stop and write a separate decision/brief for a minimal daemon launcher bundle (bundle ID, usage strings, signing, install/uninstall). Do not put the daemon inside KCDBar; KCDBar's own instructions forbid bundling/managing the daemon. Until that bundle is approved, standalone daemon users get LAN only. |
| No background context works and Terminal is also denied | Do not ship macOS Bluetooth as a supported product feature. Keep the code experimental/outgoing-only behind config, document LAN-only, and revisit with the user. Do not weaken security settings. |

The “standalone-daemon fallback” is therefore one of: launchd works; manual
Terminal daemon with LAN LaunchAgent; or a future dedicated daemon bundle. In
all cases, `kcd doctor` and docs must state the actual launch context and not
imply that an arbitrary `kcd daemon` invocation has permission.

### 5.4 What not to do

- Do not add `packaging/launchd/` or a second plist now.
- Do not add Bluetooth usage strings to a launchd plist; they do nothing there.
- Do not add entitlements to a bundle that does not exist.
- Do not change the installer to launch KCDBar or to copy the daemon into an
  app bundle without a written decision.
- Do not request root, disable SIP, or change TCC databases.
- Do not claim that a permission prompt was seen; only record observed output.

### 5.5 When packaging changes are eventually needed

Only after the decision:

- If the existing LaunchAgent is sufficient: update
  `scripts/install-macos.sh` output and `docs/MACOS_SUPPORT.md`; no plist edit.
- If a bundle is required: a separate brief must cover `Info.plist`, bundle
  identifier, signing/notarization, `launchctl` interaction, upgrade behavior,
  and uninstall. That work is not part of this daemon Phase 7 plan.

---

## 6. Workstream D — documentation and support matrix

Documentation must be updated in one pass, after the gate, so no page claims a
capability another page denies. Use “implemented” versus “verified on macOS
<version> with <phone>” precisely; “compiles” is not “works”.

### 6.1 File-by-file

| File | Required change |
|---|---|
| `README.md` | Support table row: Linux BlueZ and macOS IOBluetooth status. “Manual Connection” Bluetooth block: OS-specific bond instructions (Linux `bluetoothctl`, macOS System Settings), permission note for macOS, `kcd bluetooth list`, and the OS-bond/KCD-pairing paragraph. Troubleshooting: split “no OS bond / adapter absent / permission denied / backend unsupported” causes. |
| `AGENTS.md` | Repository map: `internal/bluetooth` describes BlueZ on Linux and IOBluetooth on macOS (only after Phase 3+ lands; keep “stub” until then). Known Gaps Bluetooth row: OS bond (BlueZ/IOBluetooth), no TLS, SFTP unsupported, macOS permission depends on launch context. Do not repeat the old “scan/pair agents” claim. |
| `packaging/kcd.example.toml` | Update the Bluetooth comment block: Linux BlueZ, macOS IOBluetooth; `adapter` ignored on macOS; OS bond is separate from KCD pairing; permission depends on the process that runs the daemon; `kcd bluetooth list` can show bonded addresses. **No new keys**; no default changes. |
| `docs/MACOS_SUPPORT.md` | Replace “Bluetooth on macOS is not implemented” with the verified state. Include launch-context matrix, permission grant/revoke steps, `Info.plist` requirement if applicable, and outgoing/incoming scope. Keep LAN fallback explicit. |
| `docs/MACOS_TESTING.md` | Replace the “expected unsupported” paragraph with the test matrix in §9.3. Record macOS version, Mac model, phone/Android/KDE Connect versions. |
| `docs/CLI.md` | Doctor section: Bluetooth status lines and states. New `bluetooth` section: `list`, table/JSON, OS-bond versus KCD pairing, error cases. `status` section only if `status` changes (it does not in this plan). |
| `docs/IPC_PROTOCOL.md` | Add `bluetooth_status` and `bluetooth_list` under plugin/transport commands; document payloads, responses, error codes, and the read-only-socket rule. Add the status fields to the command reference. |
| `docs/CLIENT_GUIDE.md` | Add `BluetoothStatus()`/`BluetoothList()` examples; note that status is daemon-owned and that clients must not probe IOBluetooth themselves. |
| `docs/PROTOCOL_COMPAT.md` | Add a transport support matrix (§6.4) and a gap entry for macOS launch-context permission. Keep the existing SFTP-over-Bluetooth rejection. |
| `docs/ARCHITECTURE.md` | Bluetooth section and startup order item 7: platform backend (BlueZ Profile1 on Linux, IOBluetooth on macOS), certificate-bearing identity, LAN fallback. Mention `bluetooth_status` as a daemon-owned snapshot. |
| `docs/PERFORMANCE.md` | No change unless Phase 0 throughput numbers are added as recorded decisions. Do not change thresholds or add polling. |
| `packaging/kcd.fish-completion` | Add `bluetooth` and `list` completions. Bash/zsh completion files are generated; no manual edit unless the generator changes. |
| `docs/schema/ipc.schema.json` | Current file is a generic request/response envelope with no command enum. Verify before editing; likely no change. Record the verification in the implementation report. |
| `docs/schema/events.schema.json` | No new events. No change. |

### 6.2 Canonical OS bond vs KCD pairing paragraph

Use this text (adapt per page, keep the meaning):

> **OS bond and KCD pairing are different.** The OS bond is the Bluetooth-level
> pairing/trust managed by Linux (`bluetoothctl`) or macOS (System Settings →
> Bluetooth). It encrypts the link and lets RFCOMM open; kcd never creates or
> removes it. KCD pairing is the application-level trust step: the peers
> exchange identities and pin each other's certificate fingerprints, and the
> result is stored in `devices.json`. Bluetooth needs both: an OS bond for the
> radio link and KCD pairing before plugin traffic is accepted. Unbonding the
> phone in the OS breaks the transport even if KCD still lists it as paired;
> unpairing in KCD does not remove the OS bond. `kcd bluetooth list` shows both
> states separately.

This paragraph must appear in at least `README.md`, `docs/CLI.md`, and
`docs/MACOS_SUPPORT.md`; shorter versions may link to it.

### 6.3 `kcd doctor` documentation

Add a table of states and fixes to `docs/CLI.md`:

| Doctor state | Meaning | User action |
|---|---|---|
| `disabled in config` | `[bluetooth] enabled = false` | Enable it and restart |
| `transport not implemented` | Platform backend absent | Use LAN; do not expect Bluetooth |
| `controller is powered off` | Adapter/controller off | Turn Bluetooth on |
| `permission denied` | macOS TCC denial for the daemon process | Grant in System Settings → Privacy & Security → Bluetooth, restart the daemon |
| `daemon not running` | Status unknown | Start the daemon |
| `0 bonded` | Transport healthy, no OS bond | Bond the phone in the OS |
| `N bonded · M KCD-paired` | Healthy | Use `kcd connect --bluetooth` / `kcd pair --bluetooth` |

### 6.4 Transport support matrix

Add to `docs/PROTOCOL_COMPAT.md` (fill statuses from actual evidence, not this
plan):

| Capability | Linux (BlueZ) | macOS (IOBluetooth) | Notes |
|---|---|---|---|
| LAN discovery/pairing | ✓ | ✓ | Always available; Bluetooth is additive |
| Bluetooth RFCOMM outgoing | ✓ | Phase 4 evidence required | OS bond required; cert pin in identity |
| Bluetooth RFCOMM incoming | ✓ | Phase 5 evidence required | If the bond gate fails: outgoing-only |
| Bluetooth TLS | ✗ | ✗ | Identity carries the certificate PEM |
| SFTP over Bluetooth | ✗ | ✗ | Use LAN |
| `kcd bluetooth list` | ✓ | ✓ only when backend works | Read-only, trusted socket |
| Android peer | ✓ | ✓ when verified | Tested scope |
| iOS peer | ✗ | ✗ | Verify current KDE Connect iOS before stating this publicly |

### 6.5 Android-only wording

The parent plan says KDE Connect on iOS has no Bluetooth backend. That is a
claim about a current third-party app and must be checked against the current
KDE Connect iOS release before being written as a permanent support statement.
Until checked, write: “Bluetooth is tested with Android; other peer platforms
are unsupported for the Bluetooth transport.” Do not say “all phones work”.

---

## 7. Workstream E — KCDBar boundary

Do not add menu bar UI, Swift code, or app resources to `faw7an/kcd`. If the bar
needs transport status or a Bluetooth indicator, create a **separate** brief in
`faw7an/kcdbar`, for example
`docs/feature/macos-bluetooth-status.md`, after reading that repository's
`AGENTS.md`, `handoff.md`, and newest `bridge.md`.

The brief must state:

- KCDBar remains a client of the separately installed daemon; it does not
  bundle, install, start, or permission-proxy the daemon.
- The app must not call IOBluetooth or request Bluetooth permission itself.
  All transport facts come from IPC (`bluetooth_status`, or the existing
  `devices` transport fields).
- The daemon's permission identity and the app's bundle identity are different;
  a working KCDBar does not prove the daemon has Bluetooth permission.
- Per-device transport display can use existing `devices` fields (`transport`,
  `bluetoothAddress`) plus `bluetooth_status` for global state.
- Do not add a Bluetooth toggle unless it maps to a real daemon capability. The
  current config is startup-only; a toggle would need a config/reload contract
  and a separate additive design.
- Add app-side tests and native verification; record results in the bar repo's
  `docs/review/`.

Cross-repo coordination: link the daemon IPC command revision in both
`bridge.md` files. If the bar only displays existing device fields, no daemon
change is needed beyond what this plan adds for doctor/list.

---

## 8. Implementation order

1. **Gate review**: fill Phase 0 #3 and stability evidence; record go/outgoing
   only/stop. Do not write product code before this.
2. **Neutral status contract** in `internal/bluetooth` + Linux BlueZ status +
   macOS status once the bridge exists; unsupported stub stays honest.
3. **IPC** `bluetooth_status` + daemon handler + read-only allowlist + client
   method.
4. **Doctor**: `Check.Notes`, `Options`, status-driven rendering, tests.
5. **IPC/CLI** `bluetooth_list` + merge logic + client + command + fish
   completion + tests.
6. **Packaging decision**: validate the existing LaunchAgent; document the
   result. Add no plist.
7. **Docs sweep** in the order README → CLI → IPC/CLIENT_GUIDE → macOS docs →
   AGENTS/ARCHITECTURE/PROTOCOL_COMPAT/example config.
8. **KCDBar brief** in the other repository (only if the bar needs UI).
9. **Phase 7 report** appended to `IMPLEMENTATION.md`, then stop for review.

Dependency notes:

- Doctor must not ship before `bluetooth_status`; otherwise it re-introduces a
  CLI-side IOBluetooth probe.
- `bluetooth list` must not ship before a working backend; never a stub.
- Docs must not be updated before the transport gate, or they will claim
  untested behavior.
- The KCDBar brief must not be created before the daemon IPC contract is fixed.

---

## 9. Verification

### 9.1 Linux/CI checks (runnable here)

```sh
gofmt -l .
go vet ./...
golangci-lint run
CGO_ENABLED=1 go test -p 1 -race -count=1 ./...
CGO_ENABLED=1 go test -tags integration -race -count=1 ./internal/integration/...
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/kcd ./cmd/kcd
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -o /dev/null ./cmd/kcd
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/kcd
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -o /dev/null ./cmd/kcd
go mod tidy && git diff --exit-code go.mod go.sum
```

Plus focused tests:

```sh
go test -count=1 ./internal/bluetooth ./internal/doctor ./internal/daemon ./cmd/kcd ./pkg/client
CGO_ENABLED=1 go test -race -count=1 ./internal/bluetooth ./internal/daemon
```

Only report checks that actually ran. The race tests need `CGO_ENABLED=1`; do
not present them as static-binary evidence.

### 9.2 Darwin static checks

```sh
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 go vet ./...
```

### 9.3 Native macOS / phone checks — **[Mac] [Phone]**

| Check | Expected | Evidence |
|---|---|---|
| Permission prompt in the supported launch context | Prompt names the daemon/app; allow succeeds; deny leaves LAN working | Screen/log transcript, `kcd doctor` output |
| LaunchAgent with `[bluetooth] enabled=true` | Either works or reports permission denied clearly; no crash loop | `launchctl print`, daemon logs, doctor |
| Minimal app bundle (if used) | Usage strings present; grant survives restart; rebuild behavior recorded | `Info.plist`, codesign output, TCC log |
| Deny then re-grant | Doctor changes from denied to granted after restart; no false “unsupported” | Before/after doctor output |
| Controller off/on | Doctor reports off then on; SDP/profile recovers; no daemon restart | Screenshots/logs |
| `kcd bluetooth list` | Shows OS-bonded phone, address format matches, KCD state correct | Command output vs System Settings |
| `kcd connect --bluetooth` | Opens RFCOMM, cert pin, ping/notification | Phone + daemon logs |
| `kcd pair --bluetooth` | Fresh pair succeeds; verification key matches; re-pair works | Phone UI + `kcd devices` |
| Phone-initiated incoming (if supported) | Paired accepted; unbonded rejected before identity | Logs, callback order |
| Unbond in OS, KCD still paired | List shows `bonded: no`; clear error on connect; no crash | Command output |
| Sleep/wake, out-of-range/return, daemon restart | Session recovers per Phase 6; no manual restart | Phase 6 report |
| Idle cost | No periodic Bluetooth scans/wakeups after settling | Activity Monitor / power logs |

Native results belong in `IMPLEMENTATION.md` under a Phase 7 section and in
`bridge.md`; do not mark a row passed from a simulator or from cross-builds.

---

## 10. Risks and non-goals

| Risk | Mitigation |
|---|---|
| Doctor probes as the wrong process and gives a misleading permission answer | Daemon-owned `bluetooth_status`; CLI never probes IOBluetooth |
| A green doctor check for an unsupported/stub backend | `supported:false` always renders optional/non-green; tests assert it |
| LaunchAgent cannot hold TCC permission | Phase 0 #3 + real-daemon re-test; document fallback; no security changes |
| Docs claim macOS support before Phase 4–6 evidence | Gate §2; use “implemented” vs “verified” wording; update docs last |
| `bluetooth list` leaks OS-bonded device names/addresses to read-only clients | Keep `bluetooth_list` off the read-only allowlist; status exposes counts only |
| A “list” command becomes a de facto scan | On-demand only; no polling, no timers, no `--scan` |
| Permission/controller query triggers a prompt from doctor | Query only after the daemon has exercised the API; otherwise `unknown` |
| Outgoing-only outcome is hidden | Phase 5 decision recorded; docs and doctor say outgoing-only |

Non-goals: changing transport security, adding config keys, changing defaults,
adding events, adding UI to this repository, adding a plist, or making KCDBar
mandatory.

---

## 11. Ordered checklist

1. [ ] Record Phase 0 #3 results for Terminal, the existing LaunchAgent, and a
       minimal app bundle; re-test with the real daemon; decide the supported
       launch context. **[Mac]**
2. [ ] Record Phase 4 outgoing evidence and Phase 5 incoming/outgoing-only
       decision. **[Phone]**
3. [ ] Record Phase 6 recovery evidence and the stability run (20 cycles, 2 h
       idle, no leaks). **[Mac]**
4. [ ] Add `bluetooth.Status` + Linux BlueZ status; Darwin status only after the
       bridge exists; keep the unsupported stub honest.
5. [ ] Add `CmdBluetoothStatus` and the daemon handler; expose it on the
       read-only socket; add `pkg/client.BluetoothStatus`.
6. [ ] Extend `doctor.Check` with `Notes`, add `doctor.Options`, and make the
       Bluetooth check use the daemon status. Cover disabled, unsupported,
       daemon-down, controller-off, permission-denied/unknown, zero-bonded.
7. [ ] Add `CmdBluetoothList` + merge of OS bonds and KCD devices; keep it off
       the read-only socket; add `kcd bluetooth list [--json]`, client, fish
       completion, and tests.
8. [ ] Validate the existing `packaging/io.github.bethropolis.kcd.plist`
       against Phase 0 #3. Add no plist. If an app bundle is required, stop and
       write a separate decision/brief.
9. [ ] Update README, AGENTS.md, `packaging/kcd.example.toml`,
       `docs/MACOS_SUPPORT.md`, `docs/MACOS_TESTING.md`, `docs/CLI.md`,
       `docs/IPC_PROTOCOL.md`, `docs/CLIENT_GUIDE.md`,
       `docs/PROTOCOL_COMPAT.md`, `docs/ARCHITECTURE.md`, and the fish
       completion. Verify whether `docs/schema/ipc.schema.json` needs any change
       and record the answer.
10. [ ] Add the OS-bond-vs-KCD-pairing paragraph and the Android-only wording
        (verified, not assumed).
11. [ ] Create the separate KCDBar brief in `faw7an/kcdbar` only if status/UI is
        needed; no app code here.
12. [ ] Run the Linux/CI and Darwin static checks; run the native matrix;
        append Phase 7 results to `IMPLEMENTATION.md`; stop for review.

---

## 12. Open questions

1. **Launch context:** can the existing LaunchAgent hold Bluetooth permission,
   or is an app bundle required? This is the single largest product decision.
2. **Bundle ownership:** if a bundle is required, does the daemon ship a minimal
   `kcd-daemon.app`, or is manual Terminal launch the supported path? KCDBar
   must not bundle the daemon.
3. **TCC durability:** does an ad-hoc/rebuild grant survive `go build` and
   `scripts/install-macos.sh`? **[Mac]**
4. **Permission reporting:** is `unknown` acceptable when the daemon has not
   exercised IOBluetooth yet, or should there be an explicit one-time user
   action? Prompting from `doctor` is undesirable.
5. **`bluetooth list` privacy:** is it acceptable to show all OS-bonded device
   names/addresses (trusted socket only), or should it be limited to
   KCD-paired devices? The plan recommends all OS bonds because address
   discovery is the point.
6. **Read-only socket:** should `bluetooth_list` ever be allowed there? The plan
   says no; confirm with any KCDBar or third-party consumer.
7. **Stability threshold:** are 20 cycles and 2 hours idle the right Phase 7
   gate, or does the user want a longer soak?
8. **Incoming-only failure:** if Phase 5 fails, is outgoing-only acceptable for
   the first release, and which docs/doctor lines change?
9. **Android-only scope:** confirm the current KDE Connect iOS Bluetooth
   statement before publishing “Android-only”; otherwise publish “tested with
   Android”.
10. **`kcd status`:** should the human/JSON status output include the Bluetooth
    snapshot, or stay unchanged with only `bluetooth_status`? The plan keeps
    `status` unchanged to avoid extra platform queries on every status poll.
