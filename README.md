# kcd - Headless KDE Connect Daemon

[![Go Version](https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=for-the-badge&logo=go&logoColor=white)](https://golang.org)
[![Protocol](https://img.shields.io/badge/KDE%20Connect-v8-4CAF50?style=for-the-badge&logoColor=white)](https://valent.andyholmes.ca/documentation/protocol.html)
[![License](https://img.shields.io/badge/License-MIT-F7DF1E?style=for-the-badge&logoColor=black)](LICENSE)
[![Release](https://img.shields.io/github/v/release/bethropolis/kcd?style=for-the-badge&logo=github&color=181717&logoColor=white)](https://github.com/bethropolis/kcd/releases/latest)
[![Build](https://img.shields.io/github/actions/workflow/status/bethropolis/kcd/ci.yml?style=for-the-badge&logo=githubactions&logoColor=white&label=build)](https://github.com/bethropolis/kcd/actions/workflows/ci.yml)
[![GHCR](https://img.shields.io/badge/container-ghcr.io-2496ED?style=for-the-badge&logo=docker&logoColor=white)](https://github.com/bethropolis/kcd/pkgs/container/kcd)
[![Platforms](https://img.shields.io/badge/Platform-Linux%20%7C%20macOS-6e40c9?style=for-the-badge&logoColor=white)](https://github.com/bethropolis/kcd)

`kcd` is a headless implementation of the [KDE Connect protocol v8](https://kdeconnect.kde.org/)
written in Go. It runs on Linux servers, containers and minimal desktops,
and has core desktop support on macOS without a GUI or full KDE installation.

It has no UI of its own. You drive it from the `kcd` CLI or over a Unix socket,
which is how the [projects in Community](#community) are built.

## Features

| Plugin / Feature | What it does |
|---|---|
| **Battery** | Monitor the phone's charge and charging state, and report this machine's battery to the phone |
| **Clipboard** | Bi-directional sync (Wayland via `wl-copy`, X11 via `xclip`, macOS via `pbcopy` / `pbpaste`) |
| **Notifications** | Forward phone notifications via `notify-send` on Linux or macOS notifications via `osascript`<br>> Desktop notification icons require `libnotify ≥ 0.8.0` (Ubuntu 22.04+, Fedora 36+). Older versions receive text-only notifications. |
| **Share** | Receive files and URLs from the phone; send local files to it |
| **RunCommand** | Execute pre-configured local shell commands triggered from your phone |
| **MPRIS** | Control desktop media players via D-Bus **and** control phone music (play/pause/next/prev/volume/seek) from the desktop CLI |
| **Mousepad** | Use the phone as a wireless trackpad and keyboard |
| **Find My Phone** | Ring the phone to locate it |
| **Telephony** | Report incoming, ongoing, missed and cancelled calls from the phone |
| **SMS** | Send and receive SMS/MMS, browse conversations and download attachments |
| **Contacts** | Sync and browse the phone address book |
| **SFTP** | Browse the phone's filesystem |
| **Lock / Unlock** | Lock the desktop session; remote unlock is refused unless explicitly enabled |
| **Ping** | Simple connectivity check |
| **Connectivity** | Phone signal strength and network type reporting |
| **System Volume** | Control desktop audio volume from the phone |
| **Remote Volume** | Control phone media and notification volume from desktop |
| **Find This Device** | Sound desktop alarm from the phone |
| **Presenter** | Navigate presentation slides and pointer from the phone |
| **Digitizer** | Virtual drawing tablet and stylus input emulation via uinput |
| **Event Hooks** | Run direct commands on daemon events without external watchers |
| **D-Bus Adapter** | Optional compatibility bridge (`kcd dbus`) for KDE Plasma widgets |
| **Bluetooth** | Experimental RFCOMM transport (opt-in). Linux uses BlueZ, macOS uses IOBluetooth; the macOS path is implemented but not yet validated on native hardware. Tested with Android peers only. |
| **Auto-reconnect** | Paired devices reconnect automatically after dropping |

Discovery is dual-mode: **UDP broadcast** (port 1716) and **mDNS/Zeroconf** (`_kdeconnect._udp`), so `kcd` works on both simple home networks and restricted environments (corporate Wi-Fi, Docker, university networks) where broadcast packets are dropped.

macOS supports pairing, ping, file sharing, text clipboard sync, notifications,
system volume, battery status, and ringing the Mac. SFTP mounts natively through
the built-in WebDAV client and requires no macFUSE or SSHFS installation. The
phone mount was verified on an iTel RS4; writable transfers remain opt-in and
need broader real-device testing. Remote mouse and keyboard input uses native
Core Graphics events and requires Device Control and Data Access permission.
Presenter pointer control uses the same native input path. Apple Music.app can
be controlled from a phone through JavaScript for Automation after granting Automation
permission; this path and Retina-coordinate alignment still need live testing.
Digitizer input and remote unlocking are not supported on macOS. Notifications
cannot be closed or replaced. Pairing and broad plugin interoperability still
need live KDE Connect device verification; see [macOS testing](docs/MACOS_TESTING.md).
Bluetooth is implemented on macOS but has not been validated against a native
Mac and a real Android phone; see the
[macOS Bluetooth test matrix](docs/review/macos-bluetooth-transport/MACOS_TEST_MATRIX.md)
before relying on it. LAN remains the fallback.

> [!NOTE]
> Broadcast is on demand: it runs during `kcd pair` (listen mode) and while a paired device is offline so it can find the host again, then stops. The UDP/mDNS **listener** and mDNS advertisement stay always-on, so paired devices reconnect automatically via remembered addresses at ~0% idle CPU.

---

## Installation

### Arch Linux

Install from the AUR using your preferred helper:

```bash
yay -S kcd-bin
systemctl --user enable --now kcd.socket
```

### From source
```bash
git clone https://github.com/bethropolis/kcd.git
cd kcd
./scripts/install.sh
```

On macOS, the source installer builds a static binary and loads a per-user
LaunchAgent. It does not overwrite an existing `kcd.toml`. The daemon may ask
macOS to allow local network access and notifications.

### macOS with Homebrew

```bash
brew install bethropolis/tap/kcd
kcd daemon
```

The Homebrew cask installs the CLI. Use the source installer above to install
and load the LaunchAgent automatically.

### KCDBar menu bar app

KCDBar is maintained separately at the private
[`faw7an/kcdbar`](https://github.com/faw7an/kcdbar) repository. It is an
optional native client for the daemon installed from this project; it uses
Unix-socket IPC and does not include or install `kcd`. Access to the app source
and rolling releases must be granted in GitHub. Its README contains the
authenticated install instructions.

### Binary releases

Every [GitHub Release](https://github.com/bethropolis/kcd/releases) ships Linux
artifacts (amd64, arm64, armv7) and macOS archives (Intel and Apple Silicon).
Linux releases include `.deb` and `.rpm` packages; the macOS binary is also
available through the Homebrew cask. See the release notes for install steps.


---

## Firewall

KDE Connect needs three port ranges open:

| Port | Protocol | Direction | Purpose |
|---|---|---|---|
| 1716 | UDP | bidirectional | Device discovery broadcast |
| 1716 | TCP | bidirectional | Encrypted control channel |
| 1739–1764 | TCP | inbound | File transfer side-channels |

> **Installed via .deb, .rpm, or AUR?** The firewall rules are already in place
> — nothing to do on your end. These steps are only needed for manual installs.

### UFW (Ubuntu / Debian)
```bash
sudo cp packaging/ufw-kcd /etc/ufw/applications.d/kcd
sudo ufw allow kcd
```

### firewalld (Fedora / RHEL)
```bash
sudo cp packaging/firewalld-kcd.xml /etc/firewalld/services/kcd.xml
sudo firewall-cmd --permanent --add-service=kcd
sudo firewall-cmd --reload
```

### Manual
```bash
sudo ufw allow 1716/udp
sudo ufw allow 1716/tcp
sudo ufw allow 1739:1764/tcp
```

---

## Quick Start

### 1. Start the daemon

If you installed via the script, `.deb`, `.rpm`, or AUR, the systemd user service
is already set up. Enable the socket so the daemon starts on first use:

```bash
systemctl --user enable --now kcd.socket
```

Run any `kcd` command once after login to wake the daemon; from then on
a paired phone reconnects by itself within seconds.

Check that it's running:

```bash
systemctl --user status kcd
```

To run in the foreground instead (for testing):

```bash
kcd daemon
```


### 2. Discover your phone

Open the KDE Connect app on your Android device and make sure it is on the same network. Then:

```bash
kcd devices
```

```
DEVICE ID                            NAME                 TYPE     STATE      CONNECTED  TRANSPORT  ADDRESS
------------------------------------------------------------------------------------------------------------------------------
a1b2c3d4_e5f6_7890_abcd_ef1234567890 Pixel 8 Pro          phone    UNPAIRED   false      —          —
```

### 3. Pair

Two ways to pair:

**A. Send pair request to a discovered device:**
```bash
kcd pair a1b2c3d4_e5f6_7890_abcd_ef1234567890
```

Then accept the pair request on your phone and verify the code matches on both screens.


**B. Listen mode — receive an incoming request (headless/server):**
```bash
kcd pair
```

Broadcast starts automatically so the phone can find the PC. Start pairing from the phone; kcd prints the verification code and asks `Accept pairing? [y/N]` on the PC. Use `--yes` to auto-accept without prompting (only on a trusted network). Broadcast stops after the attempt. Press Ctrl+C to cancel.


### 4. Use it

```bash
# Check daemon health and dependencies
kcd doctor

# Show daemon uptime, version, connected devices, and plugins
kcd status

# Push your clipboard to the first connected phone
kcd clipboard

# Send a file
kcd share <device-id> ~/Pictures/photo.jpg

# Ring the phone
kcd findmyphone <device-id>

# Watch live events
kcd watch

# Watch device connect/disconnect live
kcd devices --watch

# List MPRIS players on the phone and control playback
kcd mpris list
kcd mpris play
kcd mpris pause
kcd mpris next
kcd mpris previous
```

---

## Configuration

The daemon reads `$XDG_CONFIG_HOME/kcd/kcd.toml` (typically `~/.config/kcd/kcd.toml`). All settings are optional — sensible defaults are applied automatically. On first start the daemon creates the file with the defaults; it never rewrites a file that already exists. You can create it ahead of time with:

```bash
kcd config init    # create the default config file if it is missing
kcd config path    # show the config file and drop-in directory
```

To enable the experimental Bluetooth transport without editing TOML:

```bash
kcd bluetooth enable    # or: kcd bluetooth disable
```

That writes the change for the next daemon start; restart the daemon to apply it (`systemctl --user restart kcd` on Linux). Configuration is not hot-reloaded. The equivalent manual setting is:

```toml
[bluetooth]
enabled = true
```

```toml
device_name = "my-desktop"
device_type = "desktop"        # desktop | laptop | phone | tablet | tv
tcp_port    = 1716
log_level   = "info"           # debug | info | warn | error | quiet

# Directory where received files are saved.
# A leading ~ or ~/ is expanded to your home directory.
download_dir = "~/Downloads/kcd"

# Reload [commands], [notifications] filters and log_level without restarting:
# systemctl --user reload kcd

[plugins]
# battery      = true
# clipboard    = true
# ... (see example config for full list)

# ─── Detailed Plugin Configuration ────────────────────────────────────────────
# Each plugin has its own section for fine-tuning behavior.

[battery]
# notify_low   = true
# notify_full  = true
# low_urgency  = "critical"

[notification_plugin]
# fetch_icons  = true
# expire_ms    = -1

[share]
# auto_open    = false
# open_command = "xdg-open"

[sftp]
# auto_open    = true
# read_only    = true           # macOS defaults to read-only pending phone write tests; Linux keeps its prior default
# mount_dir    = "/run/user/1000/kcd/mnt"   # keep mounts out of folders you wipe in bulk

[commands]
uptime   = "uptime"
lock     = "loginctl lock-session"

[notifications]
# "*" = "show"

# See packaging/kcd.example.toml for the full annotated reference of all settings.
```

See [`packaging/kcd.example.toml`](packaging/kcd.example.toml) for the full annotated reference.

---

## Desktop Integrations

### Nautilus / GNOME Files

Most of the installation methods add the [kcd nautilus plugin](packaging/nautilus-kcd.py), which allows you to right-click any file in Nautilus to send it directly to a paired device.

### Waybar (phone battery widget)

Add to `~/.config/waybar/config`:
```json
"custom/phone-battery": {
    "exec": "kcd watch --json --events=battery.update | jq -r 'select(.type==\"battery.update\") | \"\\(.payload.charge)%\" + (if .payload.charging then \" \" else \"\" end)'",
    "restart-interval": 0,
    "format": "󰏚 {}",
    "return-type": ""
}
```

A ready-made config snippet, bash script and stylesheet are in [`desktop-integration/waybar/`](desktop-integration/waybar/). See [`desktop-integration/`](desktop-integration/) for the event stream reference and integration guides.


### Tiling Window Managers

kcd fits into WM setups without pulling in KDE Plasma — single binary,
systemd user unit alongside your compositor. `mpris` status commands
auto-discover your phone; actions take the device ID positionally or via
`--device` (find it with `kcd devices`).

**Hyprland** (`~/.config/hypr/hyprland.lua` personal overrides file):
```lua
hl.bind("SUPER + F9",  hl.dsp.exec_cmd("kcd mpris toggle a1b2..."),   { description = "MPRIS toggle" })
hl.bind("SUPER + F10", hl.dsp.exec_cmd("kcd mpris previous a1b2..."), { description = "MPRIS previous" })
hl.bind("SUPER + F11", hl.dsp.exec_cmd("kcd mpris next a1b2..."),     { description = "MPRIS next" })
```

**Sway / i3** (`~/.config/sway/config` or `~/.config/i3/config`):
```
bindsym $mod+F9  exec kcd mpris toggle
bindsym $mod+F10 exec kcd mpris previous
bindsym $mod+F11 exec kcd mpris next
```

You can also bind `kcd clipboard`, `kcd findmyphone`, or any other
subcommand — pick keys that don't conflict with your existing layout.

### Custom event scripts

```bash
kcd watch --json | while read -r event; do
    type=$(echo "$event" | jq -r '.type')
    case "$type" in
        battery.update)
            charge=$(echo "$event" | jq -r '.payload.charge')
            notify-send "Phone battery" "${charge}%"
            ;;
        telephony.ringing)
            echo "$event" | jq -r '.payload | "Call from \(.contactName // .phoneNumber)"'
            ;;
    esac
done
```

> [!TIP]
> For simple event triggers, you can also configure native `[hooks]` directly in `kcd.toml` (e.g. run a script when a device connects or battery drops below a threshold) without keeping a background watcher script running. See [`packaging/kcd.example.toml`](packaging/kcd.example.toml).

---

## Events

`kcd watch --json` streams newline-delimited JSON events. All events include `type`, `timestamp` (RFC3339), and `deviceId` fields.

Example events:
- `battery.update`: Device battery charge level and charging status (`{"charge": 85, "charging": true}`).
- `notification`: Incoming phone notifications forwarded to the desktop (`{"appName": "Signal", "title": "...", "text": "..."}`).
- `share.progress`: Progress updates during active side-channel file transfers (`{"file": "photo.jpg", "current": 1048576, "total": 4194304}`).

For the full catalog of event types, payload schemas, and watch filter options, see [docs/IPC_PROTOCOL.md](docs/IPC_PROTOCOL.md#5-events).

---

## Security

- **TLS on the LAN** — LAN traffic is encrypted. Plaintext is only used for the initial identity exchange before the TLS upgrade. The experimental Bluetooth transport relies on the OS Bluetooth bond encryption (BlueZ on Linux, IOBluetooth on macOS) instead, with certificate pinning on top.
- **Certificate fingerprinting** — trust is established by comparing the SHA-256 fingerprint of each peer's self-signed certificate during pairing. No CA required.
- **Path sanitisation** — filenames received via the Share plugin are strictly sanitised to prevent path traversal attacks.
- **Memory-safe transfers** — large file transfers stream directly to disk to prevent OOM conditions.

See [SECURITY.md](SECURITY.md) for the threat model, what a paired device can do, hardening tips, and how to report a vulnerability privately.

---

## Performance

`kcd` is optimised for extremely low resource usage. UDP broadcast runs only while pairing or while a paired device is offline, and stops once every paired device is connected; mDNS advertisement is responder-only. The daemon sits at **~0.0% idle CPU** in normal operation. Paired phones reconnect automatically via the last known address without permanent broadcast chatter.

---

## Manual Connection

On networks that block broadcast packets (corporate Wi-Fi, Docker bridges, university networks):

```bash
# Enter the PC's IP in the KDE Connect app: ⋮ → Add device by IP
# Then on the PC:
kcd connect 192.168.1.100
```

Bluetooth is opt-in and experimental, and tested only with Android peers. It
needs two separate trust steps:

1. **OS bond** — pair and trust the phone in the host's Bluetooth settings.
   Linux: `bluetoothctl`; macOS: System Settings → Bluetooth. kcd never
   creates or removes this bond.
2. **KCD pairing** — exchange identities and pin certificate fingerprints
   with `kcd pair --bluetooth`. The result is stored in `devices.json`.

Both are required. Removing the OS bond breaks the transport even when kcd
still lists the phone as paired; unpairing in kcd leaves the OS bond in place.
On macOS the daemon process also needs Bluetooth permission, and whether a
LaunchAgent can hold that grant is still unverified (see
[Bluetooth on macOS](docs/MACOS_SUPPORT.md#bluetooth-on-macos)).

List the OS bonds and copy an address with `kcd bluetooth list` (add `--json`
for scripting). The transport must be enabled first (`kcd bluetooth enable`,
then restart the daemon; or set `[bluetooth] enabled = true`). Then dial it or
pair over it:

```bash
kcd bluetooth list                     # OS-bonded devices and link state
kcd connect AA:BB:CC:DD:EE:FF          # converted to a Bluetooth dial
kcd pair --bluetooth AA:BB:CC:DD:EE:FF # connect, then pair
```

The macOS Bluetooth backend is implemented but not yet validated on native
hardware or a real phone. It is outgoing-only: phone-initiated RFCOMM is not
accepted until the bond-before-data ordering is proven. The daemon retains the
Bluetooth manager and platform owner watcher when profile registration fails,
so a later service/owner return can resume paired reconnects without a restart.
macOS power transitions (Bluetooth off/on, sleep/wake) may still require a
daemon restart until Phase 6 recovery is verified. LAN remains preferred by
default (`bluetooth.prefer = "lan"`), with Bluetooth as the fallback. See
`packaging/kcd.example.toml` for the full settings and the
[macOS Bluetooth test matrix](docs/review/macos-bluetooth-transport/MACOS_TEST_MATRIX.md)
for the checks that still need evidence.

For dial-only macOS testing, leave `bluetooth.publish_incoming = false` (the
default) to skip incoming SDP publication. Setting it to `true` does not bypass
the native verification gate; `kcd doctor` reports the backend as outgoing-only
while incoming support remains unverified.

---

## Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| Device not discovered | Firewall blocks UDP 1716 | `ufw allow 1716/udp`; check with `nc -ulvp 1716` |
| Discovered but can't connect | Firewall blocks TCP 1716 | `ufw allow 1716/tcp` |
| File transfer stalls | Firewall blocks side-channel ports | `ufw allow 1739:1764/tcp` |
| Plugin receives no packets | Plugin not registered or disabled | Check `kcd status` and the capabilities logged at `--log-level=debug` |
| `kcd devices` returns nothing | Daemon not running, or socket path mismatch | `systemctl --user status kcd`; compare `socket_path` |
| Binary dynamically linked | cgo leaked in | Build with `CGO_ENABLED=0`; check with `file` |
| Fingerprint mismatch loop | Phone reinstalled or cert regenerated | Unpair (`kcd unpair <id>`) and pair again |
| MPRIS silently disabled | No D-Bus session bus | Expected: MPRIS logs a warning and continues |
| Desktop notifications without icons | libnotify < 0.8 | Upgrade libnotify |
| Paired device never auto-reconnects | No cached address and no sighting | `kcd connect <ip>` once to prime the last address |
| Bluetooth device not found (Linux) | No BlueZ bond, or adapter off/absent | Bond in `bluetoothctl`/desktop settings; check `kcd doctor` |
| Bluetooth device not found (macOS) | Phone not bonded, Bluetooth off, or the daemon lacks permission | Bond in System Settings → Bluetooth, grant Bluetooth in Privacy & Security, then check `kcd doctor` and the [test matrix](docs/review/macos-bluetooth-transport/MACOS_TEST_MATRIX.md) |
| `kcd doctor` reports Bluetooth unsupported | The build or platform has no usable backend | Use LAN; see [Bluetooth on macOS](docs/MACOS_SUPPORT.md#bluetooth-on-macos) |

---

## Further Reading

| Document | Description |
|---|---|
| [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) | System architecture, plugin system, event bus |
| [`docs/CLI.md`](docs/CLI.md) | Full CLI reference and sub-commands |
| [`docs/IPC_PROTOCOL.md`](docs/IPC_PROTOCOL.md) | Daemon socket protocol: commands, events, packet reference |
| [`docs/CLIENT_GUIDE.md`](docs/CLIENT_GUIDE.md) | Building clients over the IPC socket (Python and Go examples) |
| [`docs/PROTOCOL_COMPAT.md`](docs/PROTOCOL_COMPAT.md) | KDE Connect v8 protocol matrix and intentional deviations |
| [`docs/DBUS.md`](docs/DBUS.md) | D-Bus compatibility adapter guide |
| [`docs/CONTAINER.md`](docs/CONTAINER.md) | Running kcd in Docker / Podman |
| [`packaging/kcd.example.toml`](packaging/kcd.example.toml) | Annotated configuration reference |
| [`CONTRIBUTING.md`](CONTRIBUTING.md) | Development setup, checks, commit and PR conventions |
| [`SECURITY.md`](SECURITY.md) | Threat model, hardening, private vulnerability reporting |

---

## Community

Projects built on kcd's [IPC socket](docs/IPC_PROTOCOL.md) and
`kcd watch --json` event stream. Third-party projects are maintained by their
authors, not by kcd.

| Project | What it does | Author |
|---|---|---|
| [kdeconnect-mcp](https://github.com/DaBlitzStein/kdeconnect-mcp) | MCP server for kcd written in python | @DaBlitzStein |
| [omaconnect](https://github.com/ekollof/omaconnect) | Omarchy bar widget: pairing, SMS, file share, phone storage mounting | @ekollof |
| [omarchy-kcd-plugin](https://github.com/bethropolis/omarchy-kcd-plugin) | Omarchy bar widget: battery, media controls, quick actions | @bethropolis |
| [kcd-indicator](https://github.com/Rishabh672003/kcd-indicator) | Tray indicator and GTK window: battery, file browsing, SMS, notifications with replies | @Rishabh672003 |
| [KCDBar](https://github.com/faw7an/kcdbar) | Native macOS menu bar app for kcd; [download the latest DMG](https://github.com/faw7an/kcdbar/releases/latest) | @faw7an |


**Built something?** Open a PR adding a row. It should work with a current
kcd release and have a README.

Writing your own client? Start with the [Client Guide](docs/CLIENT_GUIDE.md).

## License

[MIT](./LICENSE)
