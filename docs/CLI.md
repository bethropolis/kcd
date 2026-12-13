# kcd CLI Reference

`kcd` is both the daemon and the command-line client. Sub-commands that interact with a running daemon communicate over a Unix socket (`/run/user/$UID/kcd/kcd.sock` on Linux; `~/Library/Caches/kcd-run/kcd/kcd.sock` by default on macOS). The daemon itself is started with `kcd daemon`.

---

## Global Flags

These flags apply to every command:

| Flag | Default | Description |
|---|---|---|
| `--instance <name>` | — | Named isolated daemon instance (`$XDG_RUNTIME_DIR/kcd/<name>/kcd.sock`) |
| `--config <path>` | `~/.config/kcd/kcd.toml` | Path to config file |
| `--log-level <level>` | `info` | Log verbosity: `debug`, `info`, `warn`, `error`, `quiet` |
| `--color <mode>` | `auto` | Colored output: `auto`, `always`, `never` |
| `--help`, `-h` | — | Show help |
| `--version`, `-v` | — | Show version, commit, and build date |

`--instance`, `--config`, and `--log-level` can also be set via environment variables `KCD_INSTANCE`, `KCD_CONFIG`, and `KCD_LOG_LEVEL`.

Color is decided per stream (stdout and stderr independently): `--color=always` forces it, `--color=never` disables it, and `auto` enables it only for a terminal when `TERM` is set and not `dumb`. `NO_COLOR` (any non-empty value) disables color and wins over everything except `--color=always`; `CLICOLOR_FORCE` (non-empty, not `0`) forces it on; `CLICOLOR=0` disables it. Piped or redirected output is never colored unless forced. Color applies only to a few status tokens (state words, check marks, `warning:`/`error:` prefixes) — never to JSON output, device IDs, addresses, or verification codes. `--color` is CLI-only; there is no config-file key.

In `--help` output the style map is: section headers (`COMMANDS:`, `GLOBAL OPTIONS:`, …) bold yellow; the command path in `NAME:`/`USAGE:` lines bold; command, subcommand, and flag names cyan; `<placeholder>` and `[optional]` tokens yellow; `[$ENV_VAR]`, `(default: …)`, and example comments dim; descriptions plain. Every command's help ends with an `EXAMPLES:` block of copy-pasteable commands (placeholders like `<device-id>`, never real IDs or a `$` prompt).

Flags must come before positional arguments (`kcd battery --json <device-id>`, not `kcd battery <device-id> --json`). Anything after the first positional is treated as an argument, so a trailing flag is silently ignored rather than rejected.

Commands supporting `--json` emit two-space indented JSON for readability and easy piping into tools like `jq`. Streaming commands (`kcd watch --json` and `kcd pair --advertise-only --json`) emit newline-delimited JSON (NDJSON) where each event is a single line.

---

## Configuration

Edit `$XDG_CONFIG_HOME/kcd/kcd.toml` (default `~/.config/kcd/kcd.toml`).
All settings are optional; see the annotated example in the packaging directory.

Configuration changes take effect on reload only for the three settings
listed here. Other settings require a restart.

| What changed | Linux service | macOS LaunchAgent / manual daemon |
|---|---|---|
| `[commands]` / `[commands_per_device]`, `[notifications]` filters, `log_level` | `systemctl --user reload kcd` | Send `SIGHUP` |
| Everything else — network timing, storage paths, plugin toggles, branding | `systemctl --user restart kcd` | Restart the daemon |

A reload re-reads the file and applies only those three; the rest of the
configuration is captured at startup. For a manually started daemon use
`kill -HUP <pid>`; on macOS, reload the LaunchAgent with
`launchctl kill SIGHUP gui/$(id -u)/io.github.bethropolis.kcd`. Notification branding
(`[notifications].app_name`) is not reloaded; only per-app filters are.

| Section | Settings and defaults |
|---|---|
| `[network]` | `dial_timeout = "5s"`, `handshake_timeout = "10s"`, `sidechannel_timeout = "15s"`, `transfer_idle_timeout = "60s"`, `keepalive_idle = "30s"` (minimum `"10s"`) |
| `[reconnect]` | `initial_backoff = "2s"`, `max_backoff = "5m"`, `flap_threshold = "15s"`, `sighting_driven = true`, `fallback_max = "1h"`, `stale_after = "24h"` |
| `[discovery]` | `broadcast_interval = "30s"`, `broadcast_idle_interval = "60s"` |
| `[mpris]` | `poll_while_playing = true`, `position_interval = "2s"` |
| `[pairing]` | `intent_ttl = "5m"`, `listen_timeout = "60s"`, `timeout_secs = 30` controls pending pairing, capped at Android's 30-second requester and 25-second receiver windows |
| `[cache]` | `sms_attachments_dir = ""`, `album_art_dir = ""`, `contacts_dir = ""` |
| `[notifications]` | `app_name = "KDE Connect"`; per-app `"show"`/`"silent"` filters and `"*"` fallback remain supported |
| `[ping]` | `app_name = ""` inherits the notification application name; a non-empty value overrides it |

Durations use Go syntax such as `"750ms"`, `"10s"`, or `"1m30s"` and must be
strictly positive. Maximum reconnect backoff must be at least the initial
backoff; idle broadcast interval must be at least the normal interval. Invalid
values are rejected when loading configuration, including in the CLI. Discovery
intervals only apply while on-demand broadcast is active, not during connected
steady state; mDNS advertisement is unchanged.

Empty cache overrides preserve existing paths: SMS attachments use the system
temporary directory's `kcd/sms-attachments`, album art uses
`$XDG_CACHE_HOME/kcd/art` (normally `~/.cache/kcd/art`), and contacts use
`$XDG_DATA_HOME/kcd/contacts` (normally `~/.local/share/kcd/contacts`). Use absolute
paths for overrides. Changing directories does not migrate existing files.

`notifications.app_name` is reserved branding metadata, never a per-app filter.
An explicit `ping.app_name = "KDE Connect"` in an older configuration remains an
override even after changing the global name; remove it or set it to `""` to
inherit. Protocol version, payload limits, packet buffers and queues
remain fixed implementation settings, not configuration knobs. TCP
keepalive is tunable via `[network] keepalive_idle` (minimum `"10s"`).

---

## config

Inspect and validate configuration.

    kcd config check
    kcd config show [--json] [--origin]
    kcd config defaults
    kcd config path

**Subcommands**

- `check`: Parse and validate the effective configuration from the main file and any `.d` drop-ins, reporting unknown-key warnings and validation errors.
- `show`: Print the merged effective configuration in TOML format. Flags:
  - `--json`: Output indented JSON.
  - `--origin`: Print the primary configuration file path to stderr.
- `defaults`: Output the built-in default configuration in TOML format.
- `path`: Print the configuration lookup paths (primary config file and `.d` drop-in directory).

---

## daemon

Start the `kcd` background daemon. This is the only command that does not connect to a running daemon — it *is* the daemon.

```
kcd daemon [--config <path>] [--log-level <level>]
```

The daemon:
- Listens for device announcements via UDP and mDNS (always on).
  Unpaired strangers get one ephemeral TCP handshake so both sides list
  each other, closed again on the next sighting — no lingering, no
  re-dial churn. Persistent connections are for paired devices, active
  `kcd pair` listen mode, or explicit `kcd pair <id>` / `kcd connect`.
- Broadcasts its own identity only during `kcd pair` (listen mode)
- Accepts inbound TCP connections on port 1716
- Runs all enabled plugins
- Opens the IPC Unix socket for CLI clients
- Sends SIGINT or SIGTERM to stop cleanly

**Running as a systemd user service (Linux)**

```bash
cp packaging/kcd-user.service ~/.config/systemd/user/kcd.service
cp packaging/kcd-user.socket ~/.config/systemd/user/kcd.socket
systemctl --user daemon-reload
systemctl --user enable --now kcd.socket
```

The socket unit listens on the IPC socket and starts the daemon on the
first client connection — no manual start needed, cold commands just work.
(`install.sh` sets this up automatically.) Only the default socket path
activates this way; a custom `socket_path` in `kcd.toml` self-binds.

Check status:
```bash
systemctl --user status kcd
journalctl --user -u kcd -f
```

On macOS, `scripts/install.sh` installs and loads a per-user LaunchAgent.
`scripts/uninstall.sh` removes it; pass `--no-service` to install only the
binary. The Homebrew cask installs the CLI without a LaunchAgent.

---

## doctor

Check runtime dependencies and print a coloured pass/fail table.
Exits with code 1 if any check fails. Works even when the daemon
is not running (the daemon-running check will show as failed).

    kcd doctor

Checks include daemon reachability, discovery ports, config and certificate
files, plus the exact desktop tools the enabled plugins invoke. Linux checks
include `notify-send`, `wl-copy`/`wl-paste` or `xclip`, `sshfs` when the SFTP
backend needs it, mouse input tools, audio tools, and `loginctl`. On macOS
they include `osascript`, `pbcopy`, `pbpaste`, and `afplay`, plus a probe
that the download directory is writable (TCC can deny a LaunchAgent access
to `~/Downloads` — grant Full Disk Access or set `download_dir` elsewhere).
Synthetic input on macOS additionally requires Accessibility permission for
the context the daemon runs in. `sshfs` is checked only for an explicit
SSHFS SFTP backend; the default native backend needs no extra mount tool.
Bluetooth is reported as `Bluetooth (BlueZ)` or `Bluetooth (IOBluetooth)`; see
[`kcd devices --os-bonds`](#devices) for the daemon-owned snapshot.

---

## status

Show daemon runtime information.

    kcd status [--json]

**Flags**

| Flag | Description |
|---|---|
| `--json` | Output raw JSON |

**OS Bluetooth bonds**

`kcd devices --os-bonds [--json]` prints the OS bond list from the daemon. Each
row shows the normalized address, OS device name, whether the OS bond exists
(`PAIRED`), and whether the OS link is currently connected (`CONNECTED`).
`PAIRED` is the OS bond, not KCD pairing, so a phone with no KCD record yet still
appears and its address can be used with `kcd connect`. The listing is
on-demand and read-only: it does not scan, pair, or connect.

```text
ADDRESS            NAME      PAIRED  CONNECTED
AA:BB:CC:DD:EE:FF  Pixel 9   yes     yes
11:22:33:44:55:66  Tablet    yes     no
```

A disabled transport prints an explicit message instead of an empty table. When
the daemon has no manager or the profile is not registered, the response carries
a `note` and the command prints it; LAN remains active. `--json` returns
`enabled`, `available`, `backend`, `powerOn`, `devices`, and an optional `note`,
`error`, `lastDialError` or per-device `linkOwned`. It reads the daemon's
hardware snapshot, so a running daemon is required, and `bluetooth_status` is not
permitted on the read-only IPC socket because it includes OS-bonded names and
addresses.

**Example output**

    kcd v1.19.0 (up 2h 14m)

    Socket:   /run/user/1000/kcd/kcd.sock
    Config:   /home/user/.config/kcd/kcd.toml
    Listen:   tcp :1716

    Devices:  2 known, 1 connected
    NAME         ID        TYPE    STATE     ADDR                BATTERY  LAST SEEN
    Pixel 8 Pro  a1b2c3d4  phone   PAIRED    192.0.2.10:1716     78%+     3s ago
    Old Laptop   deadbeef  laptop  UNPAIRED  —                   —        never

    Plugins (20): Pair, Battery, Clipboard, Notification, Share, ...

---

## dbus

Run the optional KDE Connect D-Bus compatibility adapter.

    kcd dbus

Launches a headless D-Bus bridge that claims `org.kde.kdeconnect` on the session bus and exports `/modules/kdeconnect` for desktop applets (such as KDE Plasma widgets). Queries the local `kcd` daemon via IPC to report daemon status and known device IDs. See [docs/DBUS.md](DBUS.md).

---

## version

Show daemon and IPC capability information.

    kcd version [--json]

Without flags, prints the CLI version, git commit hash, and build date.

**Flags**

| Flag | Description |
|---|---|
| `--json` | Output machine-readable JSON discovery payload |

With `--json`, outputs an `ipc.HelloResponse` payload including the IPC API version (`2.0`), daemon version, supported commands, event types, opt-in events, plugin enable states, and supported feature flags (`errorCodes`, `keepAlive`, `watchResume`, `config`, `schemas`, `watchHandles`).

---

## devices

List all known devices — both currently connected and remembered from previous sessions.

```
kcd devices [--json]
```

**Flags**

| Flag | Description |
|---|---|
| `--json` | Output as a JSON array |
| `--watch`, `-w` | Stream device changes live (clears screen on each change) |
| `--connected` | Only show paired devices that are currently connected |
| `--paired` | Only show paired devices, including offline ones (unpaired strangers are hidden; check the `CONNECTED` column for liveness) |
| `--bluetooth` | Only show devices whose last successful transport was Bluetooth |
| `--os-bonds` | List the OS Bluetooth bonds and transport state instead of KCD devices (see below); cannot be combined with `--watch` |

**Example output**

```
DEVICE ID                            NAME              TYPE     STATE      CONNECTED  TRANSPORT  ADDRESS
------------------------------------------------------------------------------------------------------------------------------
a1b2c3d4_e5f6_7890_abcd_ef1234567890 Pixel 8 Pro       phone    Paired     true       bluetooth  bt:AA:BB:CC:DD:EE:FF
b9e1f234_0000_1111_2222_333344445555 Galaxy Tab S9     tablet   Unpaired   false      —          —
```

`TRANSPORT` is the last successful transport (`tcp` or `bluetooth`).
Bluetooth addresses are prefixed with `bt:` so they cannot be mistaken for
IPv6 literals. Offline devices retain the transport and address from their
last successful connection.

**JSON output** (enriched with cached battery/media/signal; sections omitted
when the device never reported them):

```bash
kcd devices --json | jq '.[0] | {name, transport, bluetooth_address, battery: .battery.charge}'
```

```json
[
  {
    "id": "a1b2c3d4_e5f6_7890_abcd_ef1234567890",
    "name": "Pixel 8 Pro",
    "type": "phone",
    "state": "PAIRED",
    "connected": true,
    "transport": "bluetooth",
    "bluetooth_address": "AA:BB:CC:DD:EE:FF"
  }
]
```

**Example — live mode**

    kcd devices --watch

---

---

## Targeting a device

Commands that act on a device take it as an optional positional argument:

```bash
kcd battery [device-id]
kcd ping [device-id]
```

Omit the argument and the single paired, connected device is selected, so
the usual one-phone setup needs no ID. With **several** paired devices
connected, `kcd` refuses to guess and lists the candidates:

```text
multiple devices connected (a1b2c3d4_..., f6e5d4c3_...) — pass a device ID
```

Commands with extra positional arguments after the device (`kcd volume set
<device-id> <sink> <0-100>`, `kcd volume mute`) keep the device ID
mandatory, so the remaining arguments stay unambiguous.

---

## Bluetooth

> **Experimental and only partly verified:** native Bluetooth is opt-in and can
> drop or reconnect on some adapter/phone combinations. Linux uses BlueZ; the
> macOS IOBluetooth path is implemented but has not been validated on native
> hardware or a real Android phone. Keep LAN available as a fallback. For Linux
> diagnostics, run the daemon with `--log-level debug` and capture `btmon` on
> the host. The supported peer scope is Android only.

**OS bond and KCD pairing are different.** The OS bond is the Bluetooth-level
trust managed by Linux (`bluetoothctl`) or macOS (System Settings → Bluetooth).
It encrypts the link and lets RFCOMM open; kcd never creates or removes it. KCD
pairing is the application-level step: the peers exchange identities and pin
each other's certificate fingerprints, and the result is stored in
`devices.json`. Bluetooth needs both. Unbonding the phone in the OS breaks the
transport even when kcd still lists it as paired; unpairing in kcd leaves the
OS bond in place. `kcd devices` shows the transport and last Bluetooth address
of a KCD device; `kcd devices --os-bonds` enumerates the OS bonds themselves,
including a phone that has no KCD record yet.

### Linux (BlueZ)

Pair and trust the phone with your desktop's Bluetooth settings or
`bluetoothctl`, then enable the Bluetooth backend in the KDE Connect app:

```text
bluetoothctl power on
bluetoothctl agent on
bluetoothctl default-agent
bluetoothctl scan on
bluetoothctl pair AA:BB:CC:DD:EE:FF
bluetoothctl trust AA:BB:CC:DD:EE:FF
```

### macOS (IOBluetooth)

Bond the phone in **System Settings → Bluetooth**, then enable the transport.
If macOS asks for Bluetooth access, allow the daemon process under **System
Settings → Privacy & Security → Bluetooth**. Permission is granted to the
process that calls IOBluetooth, so the existing LaunchAgent
(`~/Library/LaunchAgents/io.github.bethropolis.kcd.plist`, installed by
`scripts/install-macos.sh`) and a manually started `kcd daemon` are different
launch contexts; whether the LaunchAgent can hold the grant is unverified. A
denial must leave LAN working. Do not add a second plist or an app bundle to
work around this without a recorded decision. See
[macOS support](MACOS_SUPPORT.md#bluetooth-on-macos).

The macOS backend itself is implemented but unverified; no native Mac/Android
pass has been recorded. Treat the transport as experimental until the
[macOS Bluetooth test matrix](review/macos-bluetooth-transport/MACOS_TEST_MATRIX.md)
is filled in. It is **outgoing-only**: phone-initiated RFCOMM is not accepted
until the bond-before-data ordering is proven. The daemon now retains the
Bluetooth manager and its platform owner watcher when profile registration
fails, so a later service/owner return can resume paired reconnects without a
daemon restart. macOS power transitions (Bluetooth off/on, sleep/wake) may still
require a restart until Phase 6 recovery is verified.

### Connect and pair

The daemon must run with `[bluetooth] enabled = true`. Connect and pair with
the normal commands:

```bash
kcd connect AA:BB:CC:DD:EE:FF           # a MAC address selects Bluetooth
kcd connect --bluetooth AA:BB:CC:DD:EE:FF
kcd pair --bluetooth AA:BB:CC:DD:EE:FF  # connect, then pair the peer
```

`kcd connect` reports the device ID returned by the handshake; `kcd devices`
shows `transport: "bluetooth"` and the `bt:` address. `kcd pair --bluetooth`
performs the same connect and then sends the KDE Connect pair request, so you
do not need to copy the ID.

LAN is preferred by default: once the phone is visible on the LAN, kcd switches
to it and keeps Bluetooth as the fallback (see `bluetooth.prefer`). After a
Bluetooth session connects, kcd makes one LAN attempt once the link settles, so
a reconnect that arrives after Android's Wi-Fi join broadcast can still switch.
An explicit `kcd connect --bluetooth` skips that probe for the session. Set
`bluetooth.prefer = "bluetooth"` to keep a working Bluetooth link, or `"last"`
to reconnect whichever transport dropped.

---

## connect

Manually connect to a device by IP address or Bluetooth MAC address. Use the
IP form when UDP broadcast and mDNS are blocked (corporate Wi-Fi, Docker,
university networks).

```
kcd connect <ip-or-bluetooth-address>
kcd connect --bluetooth <address>
```

A positional argument that parses as a MAC address selects Bluetooth; an IP
selects LAN. Use `--bluetooth` when a value could be read either way.

**Examples**

```bash
kcd connect 192.168.1.50
kcd connect AA:BB:CC:DD:EE:FF
kcd connect --bluetooth AA:BB:CC:DD:EE:FF
```

> On the Android side, open KDE Connect → ⋮ → "Add device by IP address" and enter your PC's IP if the phone isn't finding the PC either.

> **Bluetooth:** bond the phone in the OS first (Linux `bluetoothctl`, macOS
> System Settings → Bluetooth), then use the MAC form. On macOS, grant the
> daemon Bluetooth permission if prompted. The daemon must run with
> `[bluetooth] enabled = true`. See [`kcd devices --os-bonds`](#devices).

> **Auto-reconnect:** paired devices reconnect automatically after a
> connection drop. The daemon dials the last known IP with exponential
> backoff up to 5 minutes, and falls back to the remembered Bluetooth address
> when the LAN dial fails. A LAN sighting replaces a Bluetooth session once it
> is older than `reconnect.flap_threshold` (default 15s); set
> `bluetooth.prefer = "bluetooth"` to keep the working Bluetooth link instead.
> On Linux, if the BlueZ backend reports a stale already-connected profile, kcd
> resets it and retries once. When Bluetooth is disabled or unavailable, it
> falls back to the last
> LAN address and the UDP reconnect broadcast. For unexplained drops, run
> `kcd --log-level debug daemon` and capture `btmon` on Linux; link-close logs
> include the multiplexer cause. To stop reconnection, unpair the device.

---

## pair

Pair with a device. Two modes depending on whether you provide a device ID.

### Pair to a specific device

```bash
kcd pair <device-id>
```

If the device has already sent a pair request to `kcd` (state `PairRequestedByPeer`), this accepts it. Otherwise, it connects to the device on demand (using its last-seen discovery address) and sends a new pair request — accept on your phone.

If a paired device starts a new pairing request, `kcd` asks for confirmation
again. This covers a phone that lost its saved pairing after reinstall or data
reset.

When `kcd` sends the request, it prints a **verification code**. Compare it with the code on the phone's prompt: they must match. A mismatch means something is intercepting the connection — cancel and `kcd unpair` the device. No code is printed when the phone initiated the request (use [listen mode](#listen-mode-headless--server) for that direction) or when the device is already paired.

### Listen mode (headless / server)

```bash
kcd pair
```

No arguments = listen mode. Broadcast is started automatically so the phone can discover the PC. The CLI shows the incoming request with its verification code and asks for confirmation:

```
Listening for pair requests… (Ctrl+C to cancel)

Incoming pair request from:
  Device: Pixel 8 Pro (a1b2c3d4...)
  Verification code: 3a8f12bc

Accept pairing? [y/N]:
```

Answer `y` to pair, anything else (default) to reject. For headless systems and scripts, pass `-y` / `--yes` to accept without prompting:

```bash
kcd pair --yes
```

Broadcast stops when pairing completes or you press Ctrl+C.

> **Constraining auto-accept:** bare `--yes` accepts the first device that
> asks, which is risky on shared networks (a warning is printed). Pin the
> expected peer instead:
>
> ```bash
> kcd pair --yes --expected-fingerprint "aa:bb:cc:..."   # exact cert match (colons optional)
> kcd pair --yes --known-only                            # only devices already in the known-devices file
> ```
>
> Non-matching candidates are rejected and listening continues. Both flags
> also apply to the interactive confirmation prompt.

### Advertise-only mode (GUI and panel clients)

```bash
kcd pair --advertise-only
kcd pair --advertise-only --json
```

Starts pairing advertisement, then waits. It **never accepts anything** — not
with `--yes`, not with a device ID. It exists for clients that cannot drive the
confirmation prompt: panels, bars, launchers, notification daemons.

The problem it solves: `--yes` trusts the *first device that asks on the local
network*, and `--expected-fingerprint` / `--known-only` only help if you already
know the peer — which is exactly what a first-time pairing does not give you. A
widget was therefore pushed toward `--yes` by the headless framing, which is the
right default for a server and the wrong one for a desktop panel.

With this mode, ownership of the decision stays with the owner:

1. Run `kcd pair --advertise-only` (detached, or as a supervised child).
2. Candidates arrive on your **existing** event stream as `pair.requested`,
   carrying `deviceId` and `payload.verificationKey`. No second listener needed.
3. Show the code; the owner compares it against the phone's prompt.
4. Accept that one device with `kcd pair <device-id>`, or refuse with
   `kcd unpair <device-id>`.

```bash
kcd watch --events pair.requested --json
{"type":"pair.requested","deviceId":"a1b2c3d4...","payload":{"name":"Pixel 8 Pro","type":"phone","verificationKey":"3a8f12bc"}}
```

`--json` prints one NDJSON object when advertising starts and another when it
stops, so a supervising client knows when the daemon is genuinely discoverable
rather than merely that a process launched:

```json
{"advertising":true}
```

Press Ctrl+C (or send SIGTERM) to stop. Broadcast stops on every exit path,
including an interrupt, and stopping also drops the discovery connections that
never led to pairing.

`--advertise-only` is refused in combination with `--yes` or a device ID, rather
than silently ignoring one of them.

---

## unpair

Revoke trust and remove a device from the paired list.

```
kcd unpair <device-id>
```

This sends a rejection packet to the device and removes it from the local device registry.

---

## ping

Send a ping notification to a device. The phone displays a "Ping!" notification.

```
kcd ping [device-id]
```

---

## battery

Fetch the current battery level and charging state of a device.

```
kcd battery [device-id] [--json]
```

**Example output**

```
Battery: 74% (charging)
Battery: 31% (discharging)
```

`--json` prints `{"deviceId":"...","charge":74,"charging":true}` for scripting.

> For continuous monitoring, use `kcd watch --events=battery.update` instead.

---

## connectivity

Show the phone's cellular signal strength and network type (5G/LTE/…).

```
kcd connectivity [device-id] [--json]
```

If `device-id` is omitted, `kcd` automatically targets the first paired and connected device.

**Example output**

```
SIM 0: LTE      ●●●○
```

Dual-SIM phones print one line per SIM (`SIM 0: …`, `SIM 1: …`), primary first.
The network label is padded to eight columns so the dot bars line up. A SIM
that is registered but has no usable signal reads `No service` rather than
showing an empty bar, and an `unknown` or absent network type reads `Cellular`.

`--json` prints the raw report (same shape as `connectivity.update` event
payloads) for scripting. Exits non-zero with `no connectivity data` when
the device is offline or has not reported yet. The phone pushes a report
whenever its signal state changes; the daemon does not ask, because Android's
plugin cannot receive a request.

> For continuous monitoring, use `kcd watch --events=connectivity.update` instead.

---

## clipboard

Push the local clipboard content to a device. On success it prints the
recipient's name: `Clipboard sent to <device-name>` for text, or
`Clipboard image sent to <device-name> (clipboard-….png)` when the
clipboard holds an image instead of text; the temp file is deleted after
the transfer. An empty clipboard prints `Clipboard is empty; nothing sent`
and sends nothing. `--watch` remains text-only. A file copied
in Finder/a file manager sends its name as text, not the file itself.

```
kcd clipboard [device]
```

The device may be given as a device ID, a unique ID prefix, or its name
(quote names with spaces, e.g. `kcd clipboard "itel RS4"`). If it is
omitted, `kcd` targets the only paired and connected device, or offers a
numbered picker on an interactive terminal when several are connected
(non-terminal use errors instead).

**Clipboard backend detection**

- Wayland (`$WAYLAND_DISPLAY` set): reads via `wl-paste`, writes via `wl-copy`
- X11: reads/writes via `xclip`

**Example — Sway keybinding**

```bash
bindsym Super+c exec kcd clipboard
```

---

## mpris

Control media playback on remote devices (phones) and show their now-playing state.

All action subcommands (`play`, `pause`, `toggle`, `next`, `prev`, `stop`, `volume`, `seek`) support **auto-device** and **auto-player** — omit `--device` and `--player` and they automatically target the first connected phone with cached MPRIS state.

The first query after a connect may wait up to 1.5 seconds for a fresh reply.
During a short disconnect the last state is retained for up to 30 seconds and
marked `(stale)` in human output / `"stale": true` in JSON; a fresh update
clears it.

### mpris list

List active media players on remote devices. Refreshes state by sending `requestPlayerList` to all connected phones.

```
kcd mpris list [--json]
```

**Flags**

| Flag | Description |
|---|---|
| `--json` | Output as a JSON array |

**Examples**

```bash
# Human-readable
kcd mpris list

# JSON for scripting
kcd mpris list --json | jq -r '.[] | "\(.player): \(.title)"'
```

### mpris status

Show currently playing media on remote devices, with position, volume, and artist info.

```
kcd mpris status [--device <id>] [--json]
```

**Flags**

| Flag | Description |
|---|---|
| `--device` | Target device ID (omit for auto-detect; the positional `[device-id]` is equivalent and takes precedence) |
| `--json` | Output as a JSON array |

**Examples**

```bash
kcd mpris status
kcd mpris status --json | jq -r '.[].title'
```

### mpris play / pause / toggle

Control playback on the phone.

```
kcd mpris play    [device-id] [--device <id>] [--player <name>]
kcd mpris pause   [device-id] [--device <id>] [--player <name>]
kcd mpris toggle  [device-id] [--device <id>] [--player <name>]
```

**Flags**

| Flag | Description |
|---|---|
| `--device` | Target device ID (omit for auto-detect; the positional `[device-id]` is equivalent and takes precedence) |
| `--player`, `-p` | Player name (omit for auto-fill from cached state) |

### mpris next / prev

Skip to the next or previous track. If the player was playing, a `Play` action follows the skip to handle phone-side MPRIS implementations that stop after a track change. A paused player is left paused — skipping never starts audio on its own.

```
kcd mpris next       [device-id] [--device <id>] [--player <name>]
kcd mpris previous   [device-id] [--device <id>] [--player <name>]
kcd mpris prev       [device-id] [--device <id>] [--player <name>]  (alias)
```

### mpris stop

Stop playback on the phone.

```
kcd mpris stop [device-id] [--device <id>] [--player <name>]
```

### mpris volume

Set the phone's media volume (0–100).

```
kcd mpris volume [--device <id>] [--player <name>] <0-100>
```

**Example**

```bash
kcd mpris volume 50
```

### mpris seek

Seek to a position or by an offset on the phone.

```
kcd mpris seek [--device <id>] [--player <name>] <offset>
```

Offset formats:
- `+30s` — forward 30 seconds
- `-10s` — back 10 seconds
- `1m30s` — absolute 1 minute 30 seconds
- `45` — absolute 45 seconds (bare number)

**Examples**

```bash
kcd mpris seek +30s
kcd mpris seek -10s
kcd mpris seek 1m30s
```

A signed offset is sent to the phone as an absolute position computed from the
last reported one, because KDE Connect Android implements `SetPosition` but
ignores `Seek`. That needs a known position: if the phone has never reported
one (or it was cleared by a disconnect), the command fails with an error rather
than silently doing nothing. An absolute offset or a bare number goes straight
through and needs no cached state.

### mpris raw

Dump raw MPRIS debug state for all local media players as JSON. Shows player
names, their running status, and device-to-player mappings. Useful for
diagnosing "no player found" issues.

```
kcd mpris raw
```

Returns the same data as the `mpris_status` IPC command.

```json
{
  "watcherRunning": true,
  "deviceCount": 2,
  "players": ["spotify", "firefox"],
  "playerMappings": {
    "a1b2c3d4e5f6_...": "spotify"
  }
}
```

### Scripting examples

```bash
# Get current track title (exit 0 on success)
kcd mpris status --json | jq -r '.[].title'

# Toggle playback and check result
kcd mpris toggle
kcd mpris status --json | jq -r '.[] | "playing=\(.isPlaying)"'

# Next track, wait for state update, print new title
kcd mpris next && sleep 2 && kcd mpris list --json | jq -r '.[] | "\(.title) - \(.artist)"'

# Watch live track changes
kcd watch --events=mpris.update

# Sway keybinding: next track on the phone
# bindsym XF86AudioNext exec kcd mpris next
```

> **Note:** The `mpris.update` event fires whenever the phone sends a now-playing state change (track change, play/pause toggle). Subscribe with `kcd watch --events=mpris.update`. While subscribed, the daemon runs a 5-second ticker that re-requests now-playing from devices with an **actively-playing** player, so state stays fresh for pure-push clients without polling — but events are deduplicated, so `mpris.update` only fires on real changes. The ticker stops with the last unsubscriber, so nothing ticks unobserved. Stopped/paused players are not polled (a stopped-but-alive track stays listed so it can be resumed), and when the phone removes a player from its `playerList` (session destroyed) the cached state is dropped and an empty `mpris.update` is emitted so the widget falls back to "no media playing".
>
> **Note:** Phone album art URIs (`kdeconnect:/artUri?...`) are resolved by the
> daemon: it fetches the art bytes from the phone, caches them to
> `$XDG_CACHE_HOME/kcd/art/<kdeArtHash>.<ext>`, and emits a loadable
> `file://` URL in `albumArtUrl` (both in `kcd mpris status --json` and in
> `mpris.update` events). A second `mpris.update` is published when the art
> arrives.

---

## share

Send a local file to a device.

```
kcd share <device-id> <file-path>
```

The file is transferred over a dedicated payload channel (a TCP side-channel on
LAN, a multiplexed RFCOMM channel on Bluetooth) and saved to the phone's
Downloads folder.

**Example**

```bash
kcd share a1b2c3d4_e5f6_7890_abcd_ef1234567890 ~/Documents/report.pdf
```

Watch transfer progress:

```bash
kcd watch --events=share.progress,share.complete
```

---

## reply

Send a text reply to a notification that supports it (e.g. a messaging app notification).

```
kcd reply <device-id> <reply-id> <message>
```

The `reply-id` is included in the `notification` event payload. Capture it with `kcd watch --json`:

```bash
kcd watch --json | jq 'select(.type=="notification") | {id: .payload.id, app: .payload.appName}'
```

**Example**

```bash
kcd reply a1b2... abc-123 "On my way!"
```

---

## dismiss

Clear a notification on the phone and close its desktop popup.

```
kcd dismiss <device-id> <notification-id>
```

The `notification-id` is the `id` field of a `notification` event:

```bash
kcd dismiss a1b2... notif-456
```

---

## notify

Interact with notifications on a remote device.

### notify action

Trigger a remote notification action (e.g. "Mark as read", "Archive", "Open").

```
kcd notify action <device-id> <notification-id> <action>
```

The `action` parameter must match one of the entries in the notification's `actions` array:

```bash
kcd notify action a1b2... notif-456 "Mark as read"
```

Subcommands `notify reply` and `notify dismiss` are also supported as aliases for `reply` and `dismiss`.

---

## call

Manage phone calls.

### call mute

Silence the ringtone for an incoming call without answering.

```
kcd call mute <device-id>
```

---

## findmyphone

Make the phone play a loud ringtone to help locate it.

```
kcd findmyphone <device-id>
```

---

## lock / unlock

Ask a remote device to lock or unlock its own screen.

```
kcd lock   [device-id]
kcd unlock [device-id]
```

These send the KDE Connect lock packet to the **remote** device — they do not lock this PC. The reverse direction is separate: when a paired device sends a lock request, Linux runs `loginctl`; macOS runs `pmset displaysleepnow`.

Incoming remote lock requests can lock the desktop by default. Remote unlock is disabled unless `[lockdevice].allow_remote_unlock = true` is set in `kcd.toml`.

On macOS, remote unlock is unsupported regardless of that setting. Locking sleeps the display and only requires authentication if macOS is configured to require a password immediately after sleep. macOS lock state cannot be queried, so state requests go unanswered there (and whenever `loginctl` fails) instead of reporting a false "unlocked".

> Peer support varies: Plasma desktops and other `kcd` instances honour
> the request, but the Android app ships no lock plugin and ignores it.

The Android app also does not send incoming LockDevice requests. To test the
macOS desktop-lock path, use a paired desktop peer that supports this plugin.

---

## sftp

Manage SFTP access to the phone's filesystem.

The phone's SFTP server may expose multiple storage volumes (e.g. "Internal shared storage" and "SD card"). These are reported via `multiPaths` and `pathNames` in the KDE Connect protocol.

### sftp request

Ask the device for SFTP credentials (host, port, user, password). The result is emitted as an `sftp.mount` event.

```
kcd sftp request <device-id>
```

Capture the credentials:

```bash
kcd watch --json --events=sftp.mount | jq -r 'select(.type=="sftp.mount") | .payload.uri'
```

### sftp info

Show cached SFTP connection details for a paired device, including available storage volumes:

```
kcd sftp info <device-id> [--json] [--show-password]
```

The password is a working credential for the phone's SFTP server, so it is
masked by default in both the human and `--json` output. Pass `--show-password`
to include it, and note that the `sftp.mount` event always carries it — a
client that needs to mount can take the credentials from the event stream
instead of asking for them.

**Example output**

```
IP:       192.168.1.50
Port:     8022
User:     sftp-user
Password: ********
Path:     /storage/emulated/0
Mounted:  yes (/run/user/1000/kcd/mnt/kcd-sftp-a1b2c3d4)

Storage volumes:
  Internal shared storage  /storage/emulated/0
  SD card  /storage/ABCD-1234
```

`Mounted:` reports the current mount state, so a client or script can check it
without touching `/proc`. Subscribe to the `sftp.mounted` and `sftp.unmounted`
events to be told when it changes.

A failed request is not shown here: when the phone returns an error (e.g.
storage permission not granted) the credentials are never cached, so `info`
reports no cached credentials. The error itself arrives on the `sftp.mount`
event as `{"error": "..."}`.

### sftp volumes

List available storage volumes without the full info output:

```
kcd sftp volumes <device-id> [--json]
```

**Example output**

```
Internal shared storage  →  /storage/emulated/0
SD card                  →  /storage/ABCD-1234
```

> The phone must have an active SFTP session (run `kcd sftp request` first if
> the volumes list is empty).

### sftp mount

Request credentials and immediately mount the phone's filesystem. Linux uses
`sshfs`; macOS uses the built-in WebDAV client and needs no filesystem driver.

```
kcd sftp mount <device-id> [--ro] [--no-ro]
```

Mounts under `$XDG_RUNTIME_DIR/kcd/mnt` (`/run/user/1000/kcd/mnt`) unless
`[sftp] mount_dir` is set.

Waits up to `[sftp] credentials_timeout_secs` for the phone to start its SFTP
server. If it does not answer, the phone is either not running KDE Connect or
has not granted kcd file access (on Android, enable file access for KDE
Connect) — the CLI's own deadline is derived from that same setting, so you get
that message rather than a socket timeout.

The mount point is printed to stdout. Mounting is idempotent: if the device
is already mounted, the existing mount point is returned without mounting
again, so repeating the command is a cheap way to re-open the file manager.

`--ro` mounts read-only, so writes and deletions fail locally instead of
reaching the phone. Linux keeps the previous writable default for
`[sftp] read_only`; on macOS it defaults to `true` until real-device writes
are verified.
`--no-ro` or `read_only = false` enables writes on macOS. Uploads stream to a
temporary sibling and replace the destination only after a successful transfer. Replacing
an existing file requires atomic rename support from the phone's SFTP server;
otherwise the upload fails and preserves the original. A mode cannot be changed
on an existing mount, so unmount first to switch. Writable mode has not yet
completed broad real-device testing.

`[sftp] backend` accepts `auto`, `native`, or `sshfs`. `auto` selects SSHFS
on Linux and native WebDAV mounting on macOS. `native` is macOS-only; `sshfs`
selects the legacy SSHFS mount path explicitly.

The native backend pins the phone's SSH host key per paired device in
`$XDG_STATE_HOME/kcd/sftp_host_keys.json` (mode 0600). The first mount enrolls
the key; every later mount or reconnect must present the same key. A changed
key fails the mount with a message naming the pinned and offered fingerprints.
If the phone was reinstalled or its key rotated deliberately, run
`kcd unpair <device-id>` and pair again: an explicit unpair removes the pin,
while a failed mount or ordinary disconnect keeps it. A corrupt or unwritable
pin file also fails the mount rather than silently trusting a new key, and
`kcd unpair` refuses to report success while the pin cannot be reset. To recover
from an unreadable or corrupt pin file, repair its permissions, or remove
`$XDG_STATE_HOME/kcd/sftp_host_keys.json` if you accept discarding the pins for
every device and re-enrolling each key on its next mount.

### sftp unmount

Cleanly unmount a previously mounted phone filesystem.

```
kcd sftp unmount <device-id>
```

Unmounts the filesystem and removes the mount point directory. Linux calls
`fusermount3` (or `fusermount` on older systems); macOS uses `umount` with a
guarded `diskutil` fallback. Failures are distinguishable so a client can react
to each:

| Error contains | Meaning |
|---|---|
| `not mounted` | Nothing is mounted for this device. Any leftover mount directory was removed as part of this |
| `stale SFTP mount at <path> could not be released` | The mount remains in the kernel after platform unmount attempts; retry, or unmount by path |
| _(none)_ | Unmounted cleanly |

Unmount is idempotent. A mount that has already gone — its FUSE connection
died, or it was released by hand — is reported as unmounted and the daemon
forgets it, rather than retrying forever against a mount that no longer
exists. A mount that is still present but unresponsive is retried with the
platform's force or lazy-unmount mechanism.

SSHFS mounts survive a daemon restart. The daemon treats the kernel's mount
table as the source of truth and its own record as a cache, so an SSHFS mount
made before a restart is still reported as mounted, is adopted for cleanup, and
can be unmounted by device id as usual.

Native macOS WebDAV mounts do not resume after a restart: their SSH session,
loopback WebDAV server, and random mount credentials belong to the old daemon
process. At startup kcd releases this instance's kcd-owned
`/Volumes/<name>-kcdinst-<instance>-kcd-<16hex>.localhost` WebDAV mounts it
finds with a normal unmount and logs whether each mount was released or
still present; a mount that needs a forced release is taken over the next
time you mount that device. `MountedPath` never reports a kernel entry without a live
WebDAV session as mounted. If the phone is offline when you next need the
share, reconnect it and run `kcd sftp mount` again to request fresh
credentials; do not expect the old volume to become usable.

### sftp browse

Request fresh SFTP credentials and list available storage volumes or mount
a specific one immediately.

```
kcd sftp browse <device-id> [volume-index|volume-name|volume-path]
```

**Without a volume argument** — requests fresh credentials and lists volumes:

```
$ kcd sftp browse a1b2c3d4
Requesting SFTP credentials from phone (waiting up to 20s)…
Available volumes:
  0. Internal shared storage         /storage/emulated/0
  1. SD card                         /storage/ABCD-1234

Mount a volume: kcd sftp browse <device-id> <index|name|path>
```

**With a volume argument** — requests fresh credentials and mounts the
specified volume through the platform mount backend, opening it in the default file manager:

```
$ kcd sftp browse a1b2c3d4 "SD card"
Requesting SFTP credentials from phone (waiting up to 20s)…
Mounted at: /run/user/1000/kcd/mnt/kcd-sftp-a1b2c3d4
```

The volume argument is resolved in this order:

1. **Index** (0-based) — `0`, `1`, etc.
2. **Name** (case-insensitive) — `"SD card"`, `"internal shared storage"`
3. **Path** (exact then case-insensitive) — `/storage/ABCD-1234`

This is the recommended way to mount a specific phone volume without having
to `request` + `mount` separately. It always fetches fresh credentials,
so the credentials are guaranteed valid.

---

## run

Execute and manage remote commands configured on the phone's KDE Connect app, or expose local shell commands to the phone via the `[commands]` config table.

### run list

Request the list of commands available on the remote device.

```
kcd run list <device-id>
```

The phone holds the list, so the command blocks until it replies (10s
timeout) and then prints `name<TAB>command` per entry:

```text
Take photo	camera
Toggle flashlight	light --toggle
```

**Error cases:** the device is disconnected (`device not found`); the
`runcommand` plugin is disabled in `kcd.toml`; or the phone's KDE Connect
app is closed and does not answer within 10s. The KDE Connect app must be
open on the device for this to return anything.

### run exec

Execute one of the local commands registered in `[commands]` config, triggered from the phone, or send a command execution request to the phone.

```
kcd run exec <device-id> <command-key>
```

**Example config (`kcd.toml`)**

```toml
[commands]
uptime  = "uptime"
lock    = "loginctl lock-session"
suspend  = "systemctl suspend"
```

```bash
kcd run exec a1b2... uptime
```

---

## sms

Send and receive SMS via a connected phone.

### sms send

Send an SMS message.

```
kcd sms send <device-id> <phone-number> <message>
```

**Example**

```bash
kcd sms send a1b2... +1555000111 "Heading home in 10"
```

### sms conversations

Request a list of SMS conversation threads. Results arrive as `sms.incoming` events.

```
kcd sms conversations <device-id>
```

### sms conversation

Request messages from a specific conversation thread. With no flags the phone
returns the whole thread.

```
kcd sms conversation <device-id> <thread-id>
kcd sms conversation --before <ms-epoch> --limit <n> <device-id> <thread-id>
```

`--before` maps to `rangeStartTimestamp` (only messages at or before it),
`--limit` to `numberToRequest` (cap, newest first). Either may be used on its
own. An omitted field stays out of the request; an explicit `0` does not mean
"no bound" — the phone reads it as "older than the epoch" or "zero messages"
and returns nothing.

> **Both commands arm the phone, permanently.** The phone latches on its first
> request and cannot be un-armed — after either of these it pushes *every* new
> message, and kcd cannot stop it. The only way to end that is to stop the SMS
> plugin on the device.
>
> No client is listening for SMS at that point, so nothing is delivered and
> nothing is stored. The packets still cross the wire.

### sms attachment

Request an MMS attachment file from a device. The file is saved locally and an
`sms.attachment` event is emitted with the path.

```
kcd sms attachment <device-id> <part-id> <unique-identifier>
```

---

## contacts

Sync and browse the phone address book. The phone gates this on
`READ_CONTACTS` plus per-device opt-in — unanswered syncs simply produce
no events. Unpairing wipes the cached address book.

### contacts sync

Request a sync round (UID/timestamp list, then vCards for new or changed
contacts). Progress arrives as `contacts.updated` events (counts only).

```
kcd contacts sync [device-id]
```

### contacts list

List cached contact summaries (empty when never synced — absent means
unknown).

```
kcd contacts list [device-id] [--json]
```

### contacts clear

Delete a device's cached contacts. Works offline (the cache is local
state); re-sync restores everything from the phone.

```
kcd contacts clear [device-id]
```

---

## volume

Control the remote device's audio volume (requires `remotesystemvolume` plugin).

### volume list

List audio sinks on a remote device and their current volume/mute state.

```
kcd volume list [device-id] [--json]
```

**Example output**

```
media  75%
alarm  100%
```

### volume set

Set a sink's volume (0–100) on a remote device.

```
kcd volume set <device-id> <sink-name> <0-100>
```

**Examples**

```bash
kcd volume set a1b2... media 50
kcd volume set a1b2... alarm 80
```

### volume mute

Mute or unmute a sink on a remote device.

```
kcd volume mute <device-id> <sink-name> <true|false>
```

**Examples**

```bash
kcd volume mute a1b2... media true    # Mute
kcd volume mute a1b2... media false   # Unmute
```

> Sink names and current volume can be discovered with `kcd volume list`.
> Volume changes made on the phone are also published as `volume.update` events.

---

## watch

Monitor real-time events from the daemon as an NDJSON stream. This is the primary way to observe what is happening across all devices.

For the full list of event types and their payload fields, see
[README.md § Events](README.md#events).

```
kcd watch [--events <type,...>] [--json]
```

**Flags**

| Flag | Description |
|---|---|
| `--events`, `-e` | Comma-separated list of event types to filter (default: all) |
| `--json` | Output raw NDJSON instead of human-readable text |

`kcd watch` reconnects automatically if the daemon restarts, with exponential backoff up to 30 seconds.

### Available event types

| Event type | Description |
|---|---|
| `device.added` | A new device was seen for the first time. Payload is the full device record (`id`, `name`, `type`, `state`, `connected`, `last_seen`), not just the name |
| `device.removed` | A device was unpaired and removed |
| `device.connected` | A device established a TCP connection |
| `device.disconnected` | A device's connection dropped |
| `pair.requested` | The phone sent a pairing request |
| `pair.accepted` | Pairing was accepted on both sides |
| `pair.rejected` | Pairing was denied or cancelled |
| `battery.update` | New battery reading: `{charge, charging}` |
| `notification` | Notification from the phone: `{appName, title, text, id, ...}` |
| `notification.canceled` | The phone dismissed a notification: `{id}` |
| `share.progress` | File transfer progress: `{file, current, total}` |
| `share.complete` | File transfer finished: `{file, success, error?}` |
| `share.text` | Plain text received: `{text}` |
| `share.url` | URL received: `{url}` |
| `ping.received` | A ping arrived |
| `telephony.ringing` | Incoming call: `{contactName, phoneNumber}` |
| `telephony.missed` | Missed call: `{contactName, phoneNumber}` |
| `telephony.canceled` | Call ended |
| `connectivity.update` | Signal strength: `{signal, networkType}` |
| `volume.update` | Device volume or mute changed: `{name, volume?, muted?}` |
| `mpris.update` | Now playing: `{player, title, artist, album, isPlaying, pos, length, volume}` |
| `sftp.mount` | SFTP credentials: `{uri, ip, port, user, password, path, multiPaths, pathNames, errorMessage}` |
| `sftp.mounted` | Mount finished: `{mountPoint, volume?}` |
| `sftp.unmounted` | Mount released: `{mountPoint}` |
| `runcommand.output` | Local command execution: `{id, key, status, stdout?, stderr?, output?, success?, truncated?}`, where `status` is `started`, `output` or `finished`. Output batches arrive only while a client is subscribed |
| `battery.threshold` | Battery low/full alert: `{charge, charging, event}` |
| `telephony.talking` | Call in progress: `{contactName, phoneNumber}` |
| `sms.incoming` | SMS/MMS received: `{body, sender, date, thread_id, read}` |
| `sms.attachment` | MMS attachment downloaded: `{filename, path, thread_id}` |
| `ring.received` | Phone wants this PC to ring |

Text mode is written for people, not for parsing. Use `--json` if you need the
raw payload; `kcd watch` lines are not a stable interface.

| Event | Rendered as |
|---|---|
| `battery.update` | `battery: 62% (charging: false)` |
| `battery.threshold` | `battery low: 15%` (` (charging)` only while charging) |
| `notification` | `notification: WhatsApp - Alice` |
| `share.progress` | `transfer: a.png... 10/20 bytes` (rewritten in place) |
| `share.complete` | `transfer complete: a.png` |
| `mpris.update` | `▶ Firefox - Song (Band)` |
| `sms.incoming` | `sms from +1555: hello` |
| `sms.attachment` | `sms attachment saved: photo.jpg` |
| `ping.received` | `ping: pong` |
| `connectivity.update` | `connectivity: SIM 0: LTE      ●●●○` |
| `telephony.ringing` | `incoming call: Bob (+15550001234)` |
| `telephony.talking` | `call answered: Bob (+15550001234)` |
| `telephony.missed` | `missed call: Bob (+15550001234)` |
| `telephony.canceled` | `call ended: Bob (+15550001234)` |
| `volume.update` | `volume: Speaker 42%` or `volume: Speaker (muted)` |
| `contacts.updated` | `contacts: 2 added, 1 updated, 5 pending` |
| `device.added` | `device.added: Pixel 8` |
| `device.connected` | `device.connected: Pixel 8 (phone)` |

Four types intentionally stay on the bare `[<device-id>] <event-type>` line.
`ring.received`, `device.removed` and `device.disconnected` carry no payload to
show, and `state.snapshot` carries a full device and plugin dump that would
flood the terminal.

Long values (message bodies, contact names, file names) are truncated with an
ellipsis and collapsed onto one line, so a multi-line SMS cannot break the
one-event-per-line shape.

### Examples

**Watch everything, human-readable**

```bash
kcd watch
```

```
[a1b2...] battery: 62% (charging: false)
[a1b2...] connectivity: SIM 0: LTE      ●●●○
[a1b2...] volume: Speaker 42%
[a1b2...] contacts: 2 added, 1 updated, 5 pending
```

Content-bearing events are opt-in (see `hello`'s `optInEvents`): name them
with `-e` to include them, e.g. `--events=notification,telephony.ringing`.

**Filter to battery and calls only**

```bash
kcd watch --events=battery.update,telephony.ringing
```

**Receive SMS as they arrive**

```bash
kcd watch --events=sms.incoming
```

```
[a1b2...] sms from +15550001234: Running about 10 minutes late, order without me
[a1b2...] sms from +15550009999: Your code is 481920. Do not share it.
```

The phone pushes messages as they arrive, so this needs no polling and no
request command. Naming the event is the whole opt-in: it is also what arms the
phone, so `[sms] always_arm` is not needed here.

SMS is never delivered to an unfiltered `kcd watch`. Naming it with `-e` is what
arms the phone, which is why an incidental `kcd watch` cannot start the push.

**Raw NDJSON for scripting**

```bash
kcd watch --json
```

```json
{"type":"battery.update","timestamp":"2025-04-21T10:22:01Z","deviceId":"a1b2...","payload":{"charge":62,"charging":false}}
{"type":"notification","timestamp":"2025-04-21T10:22:45Z","deviceId":"a1b2...","payload":{"appName":"WhatsApp","title":"Alice","text":"Hey, are you free?","id":"notif-abc"}}
```

**Waybar phone battery integration**

```bash
kcd watch --json | jq -r '
  select(.type=="battery.update") |
  "\(.payload.charge)%" + (if .payload.charging then " " else "" end)
'
```

**Desktop notification on incoming call**

```bash
kcd watch --json --events=telephony.ringing | \
  jq -r '.payload | "Call from \(.contactName // .phoneNumber)"' | \
  xargs -I{} notify-send "📞 Incoming Call" "{}"
```

**Auto-mute calls when screen is locked**

```bash
kcd watch --json --events=telephony.ringing | while read -r ev; do
    id=$(echo "$ev" | jq -r '.deviceId')
    if loginctl show-session self -p LockedHint | grep -q yes; then
        kcd call mute "$id"
    fi
done
```

---

## Tips

Fire-and-forget commands (`ping`, `lock`, `share`, `reply`, …) print a
human ack and exit 0 — only commands that return data offer `--json`.
Errors are always structured (`daemon error: …` on stderr/exit code).

**Get the first paired device ID (works offline too)**

```bash
kcd devices --json | jq -r '[.[] | select(.State=="PAIRED")] | .[0].ID'
```

**Get the first online (connected) paired device ID**

```bash
kcd devices --json | jq -r '[.[] | select(.Connected and .State=="PAIRED")] | .[0].ID'
```

**Send a file from a Nautilus script**

Install [`packaging/nautilus-kcd.py`](../packaging/nautilus-kcd.py) for right-click → "Send to phone" in GNOME Files.

**Debug connection issues**

```bash
kcd daemon --log-level=debug 2>&1 | grep -E "discovery|transport|pair"
```

> Broadcast is off by default (only active during `kcd pair` listen mode).
> The daemon sits at 0.0% idle CPU — no config change needed.
