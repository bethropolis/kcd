# Capability Discovery

Clients may send `{"cmd":"hello"}` to receive the additive IPC capability
document. It includes `apiVersion`, daemon version, supported commands and
events, opt-in event names, enabled plugin states, and feature flags. The same
document is available locally through `kcd version --json`.

# IPC Protocol Reference

kcd exposes a Unix socket for inter-process communication. This document is the
authoritative reference for client authors who want to build tools against the
daemon without importing Go packages.

---

## 1. Transport

- **Socket path:** `$XDG_RUNTIME_DIR/kcd/kcd.sock` (typically
  `/run/user/<uid>/kcd/kcd.sock`)
- **Type:** Unix stream socket (`SOCK_STREAM`)
- **Framing:** Newline-delimited JSON (NDJSON). Every message is a single JSON
  object terminated by `\n`. The daemon reads one line per request from its
  `bufio.Scanner`.
- **Max request payload:** 1 MiB. Larger request lines are rejected. Use the
  side-channel TLS port for file transfers instead.

Sending `hello` with `{"keepAlive":true}` keeps the socket open. Each request
may include an `id` (string or number), which is echoed in its response.
Requests after the handshake may be processed concurrently and responses can
arrive out of order. Legacy requests remain one request per connection.

---

## 2. Request / Response Format

### Request

```json
{"cmd": "<command>", "payload": <optional JSON value>}
```

- `cmd` (`string`, required) — the command name.
- `payload` (`JSON`, optional) — per-command parameters. Parsed as
  `json.RawMessage` by the handler. If absent, the field must be omitted or
  `null`.

### Response (non-watch commands)

```json
{"ok": true, "data": <optional JSON>}
{"ok": false, "error": "human-readable message"}
```

- `ok` (`bool`) — success.
- `error` (`string`, present only when `ok` is `false`) — error description.
- `data` (`JSON`, present only when `ok` is `true` and the command has a
  payload) — response payload. Refer to the per-command reference for its shape.

### Error responses

All errors return the same shape. The `error` string is human-readable and may
change between releases. Do not parse it programmatically beyond logging.

```json
{"ok": false, "error": "device not found"}
```

Stable codes include `invalid_payload`, `unknown_command`,
`device_not_found`, `plugin_disabled`, `plugin_disabled_for_device`,
`timeout`, `not_supported`, `permission_denied`, and `internal`.

---

## 3. Command Reference

Every command, its request payload, and its response data shape.

`watch` accepts an optional `since` sequence number. The daemon replays
retained events after that sequence before continuing live delivery. If the
sequence is older than the replay window, it emits `stream.gap`; clients must
request a fresh snapshot. Events include a monotonic `seq` field.

The additive `config_get` and `config_schema` commands expose effective
settings and supported setting metadata to local clients. Configuration is
edited in `kcd.toml`; SIGHUP reloads commands, notification filters and log
level.

Machine-readable definitions are checked in at
`docs/schema/ipc.schema.json` and `docs/schema/events.schema.json`.

A read-only IPC socket, when configured by an embedding daemon, permits
only inspection commands and non-opt-in watch events.

### 3.1 Built-in Commands (handler.go)

#### `hello`

Negotiate protocol capabilities and keepalive on a new or persistent IPC connection.

**Request payload:** `HelloPayload` (optional)

```json
{
  "client": "my-client",
  "clientVersion": "1.0.0",
  "apiVersions": [2],
  "keepAlive": true
}
```

| Field | Type | Description |
|---|---|---|
| `client` | string (optional) | Client application identifier |
| `clientVersion` | string (optional) | Client version string |
| `apiVersions` | `[]int` (optional) | Array of IPC API versions supported by the client |
| `keepAlive` | bool (optional) | When `true`, enables persistent request/response pipelining on the connection |

**Response data:** `HelloResponse`

```json
{
  "ok": true,
  "data": {
    "apiVersion": 2,
    "daemonVersion": "2.0.0",
    "commands": ["battery", "config_get", "config_schema", "devices", "hello", "pair", "status", "watch"],
    "events": ["battery.threshold", "battery.update", "device.connected", "notification"],
    "optInEvents": ["sms.incoming", "sms.attachment", "notification", "telephony.ringing", "telephony.missed", "telephony.talking", "telephony.canceled", "runcommand.output", "share.text", "share.url", "pair.requested"],
    "plugins": {
      "Battery": true,
      "Clipboard": true,
      "Connectivity": true,
      "Digitizer": true,
      "FindMyPhone": true,
      "FindThisDevice": true,
      "LockDevice": true,
      "MPRIS": true,
      "Mousepad": true,
      "Notification": true,
      "Pair": true,
      "Ping": true,
      "Presenter": true,
      "RemoteSystemVolume": true,
      "RunCommand": true,
      "SFTP": true,
      "SMS": true,
      "Share": true,
      "SystemVolume": true,
      "Telephony": true
    },
    "features": ["errorCodes", "keepAlive", "watchResume", "config", "schemas", "watchHandles"]
  }
}
```

#### `devices`

List all known devices (paired + unpaired).

**Request payload:** none

**Response data:** `[]DeviceInfo`

```json
{
  "ok": true,
  "data": [
    {
      "id": "a1b2c3d4e5f6_...",
      "name": "Pixel 9",
      "type": "phone",
      "state": "PAIRED",
      "cert_fp": "",
      "last_seen": "0001-01-01T00:00:00Z",
      "connected": true
    }
  ]
}
```

Fields:

| Field | Type | Description |
|---|---|---|
| `id` | string | Permanent device identifier |
| `name` | string | Human-readable device name |
| `type` | string | `"phone"`, `"tablet"`, `"laptop"`, `"desktop"` |
| `state` | string | `"UNPAIRED"`, `"PAIR_REQUESTED"`, `"PAIR_REQUESTED_BY_PEER"`, `"PAIRED"` (`"UNKNOWN"` may appear in state files written by older versions and means unpaired) |
| `cert_fp` | string | Not populated in this response (empty) |
| `last_seen` | string (RFC3339) | Last time the device was seen (announcement or connection) |
| `connected` | bool | Whether the device currently has an active TCP connection. Note: `connected: true` alone does **not** mean usable — a stranger on the LAN can hold a raw connection while `state` is `UNPAIRED`. Clients must check `state == "PAIRED"` before sending commands or auto-selecting a device. |
| `connectedSince` | integer (optional) | Unix nanoseconds when the current uninterrupted connection began. Omitted while disconnected; clients can use it to order simultaneous connected devices consistently. |
| `battery` | object (optional) | `{"charge": 85, "charging": true, "batteryAgeMs": 1234}` — cached battery state; absent when the device never reported |
| `media` | object (optional) | Cached `NowPlaying` plus `mediaAgeMs` (ms since the phone reported); absent when the device never reported media |
| `signal` | object (optional) | Cached connectivity report (`{"signalStrengths": {...}}`); absent when never reported |
| `sftp` | object (optional) | `{"mounted": true, "mountPoint": "/path/to/mnt"}`; present only while the device's storage is mounted, so absence means not mounted |

#### `pair`

Initiate pairing with a device, or respond to an incoming pairing request.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

Optional fields:

```json
{"deviceId": "a1b2c3d4e5f6_...", "accept": true, "reject": false}
```

- Without `reject`, accepts the device's pending request (state
  `PAIR_REQUESTED_BY_PEER`), or otherwise sends a pair request to it.
  `accept: true` may be sent for clarity but is not required.
- If `reject: true`, declines a pending request or unpairs (same as `unpair`).
- If the device has no active connection, the daemon dials it on demand
  using its last-seen discovery address (background auto-dial no longer
  connects to unpaired devices), then sends the pair request.

**Response data:** `PairResult`

```json
{"ok": true, "data": {"verificationKey": "A1B2C3D4"}}
```

`verificationKey` is the out-of-band code the peer displays so the user
can confirm the connection is not intercepted; `kcd pair <device-id>`
prints it for comparison. It is omitted when no request was sent — the
device was already paired, the peer had requested first (so the peer owns
the code), or the peer presented no certificate to derive it from.

#### `pair_listen`

Wait for an incoming pairing request and return the verification key.

**Request payload:** none

**Response data:** `PairListenResult`

```json
{
  "ok": true,
  "data": {
    "deviceId": "a1b2c3d4e5f6_...",
    "deviceName": "Pixel 9",
    "verificationKey": "ABCD1234EFGH5678"
  }
}
```

The handler blocks until a pair request arrives or the context is cancelled.
The 16-character verification key should be displayed to the user to verify
identity match on both sides.

> The daemon only **reports** the candidate — it does not accept it.
> Accept explicitly with `pair`, reject with `unpair`. This keeps stale
> requests (e.g. leftovers from tests) from pairing silently.

#### `unpair`

Remove a paired device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none

#### `ping`

Send a ping packet to a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none

### 3.2 Plugin Commands (registered via `handler.Register`)

#### `bluetooth_status`

Return the daemon-owned Bluetooth transport snapshot. The daemon owns platform
state because on macOS Bluetooth permission belongs to the daemon process, not
to a CLI or client process. The command is an on-demand read: it never scans,
starts a timer, or publishes an event.

**Request payload:** none

**Response data:** `BluetoothStatusResponse`

```json
{
  "ok": true,
  "data": {
    "enabled": true,
    "available": true,
    "backend": "BlueZ",
    "powerOn": true,
    "devices": [
      {
        "address": "AA:BB:CC:DD:EE:FF",
        "name": "Pixel 9",
        "paired": true,
        "connected": true
      }
    ]
  }
}
```

| Field | Type | Description |
|---|---|---|
| `enabled` | bool | Mirrors `[bluetooth] enabled` |
| `available` | bool | Whether the platform profile is currently registered |
| `backend` | string | `"BlueZ"`, `"IOBluetooth"`, or `"unsupported"` |
| `powerOn` | bool | Measured controller power, never inferred from config |
| `devices` | array | OS-bonded devices, sorted by address |
| `note` | string (optional) | Why a disabled or unavailable transport has no devices |
| `error` | string (optional) | Transport error detail when one is available |
| `lastDialError` | string (optional, additive) | Class label of the most recent failed Bluetooth dial, e.g. `"timeout"`, `"not_paired"`, `"not_power_on"`, `"link_refresh"`, `"ambiguous_service"`, `"unsupported"`, `"closed"`, `"canceled"`, or `"failed"`. Omitted when no dial has failed since the last successful one. Never raw error text, so it contains no addresses or error messages |

Each `devices` entry has `address`, `name`, `paired`, and `connected`. `paired`
is the OS Bluetooth bond; it is separate from KDE Connect pairing and does not
mean the peer is trusted by kcd. `connected` is the OS link state, not a KCD
session. A device may also carry `linkOwned` (bool, optional, additive): when
present and true, the daemon opened the ACL link (or successfully dialled over
it) rather than inheriting a link opened by another client. It is omitted when
false, which is current behaviour on backends that do not track link ownership
(including Linux). Both optional fields are additive: older clients ignore
them, and their absence has the same meaning as before this revision.

A disabled transport, or an enabled transport with no manager, returns
`ok: true` with `enabled`/`available` set accordingly, an explanatory `note`,
and `devices: []`; it is not an IPC failure. A platform query failure returns
`not_supported` (unsupported backend) or `internal` with a cleaned message.
`bluetooth_status` is **not** available on the read-only socket because the
device list contains OS-bonded names and addresses; read-only clients should use
the existing `devices` transport fields for KCD devices.

#### `connect`

Connect to a device by IP address, or by Bluetooth address when the optional
Bluetooth transport is enabled. Used when LAN broadcast is unavailable or the
device is on a different subnet.

**Request payload (LAN):**

```json
{"ip": "192.168.1.42"}
```

**Request payload (Bluetooth):**

```json
{"bluetooth": "AA:BB:CC:DD:EE:FF"}
```

Exactly one of `ip` and `bluetooth` must be present. The Bluetooth address must
be a device already known to BlueZ (paired/bonded); kcd resolves it to the
`org.bluez.Device1` object and calls `ConnectProfile`. The Bluetooth path is
synchronous: the response arrives after the RFCOMM identity handshake and
carries the peer device ID.

**Response data (Bluetooth):**

```json
{"deviceId": "0123456789abcdef0123456789abcdef"}
```

The IP path only acknowledges the request; the dial and identity exchange
happen asynchronously, so watch `device.connected` or poll `devices`. Its
response data is empty.

#### `broadcast_start` / `broadcast_stop`

Disable/enable LAN UDP broadcasting at runtime.

**Request payload:** none

**Response data:** none

#### `status`

Return daemon status info.

**Request payload:** none

**Response data:** `StatusResponse`

```json
{
  "ok": true,
  "data": {
    "version": "2.0.0",
    "startedAt": "2026-11-07T10:00:00Z",
    "uptimeHuman": "2h34m",
    "socketPath": "/run/user/1000/kcd/kcd.sock",
    "configPath": "/home/user/.config/kcd/kcd.toml",
    "plugins": ["battery", "clipboard", "connectivity", "contacts", "digitizer", "findmyphone", "findthisdevice", "lockdevice", "mousepad", "mpris", "notification", "pair", "ping", "presenter", "remotesystemvolume", "runcommand", "sftp", "share", "sms", "systemvolume", "telephony"],
    "deviceCount": 3,
    "connectedCount": 1
  }
}
```

#### `config_get`

Query effective configuration settings.

**Request payload:** `ConfigGetPayload` (optional)

```json
{
  "keys": ["log_level", "share.accept"]
}
```

If `keys` is empty or omitted, returns all API-visible configuration settings.

**Response data:** Object mapping configuration keys to their current effective values.

#### `config_schema`

Return metadata describing the inspectable configuration settings returned
by `config_get` (key, type, whether it applies live on reload, enum values
where restricted).

**Request payload:** none

**Response data:** Array of per-key metadata objects as shown.

#### `battery`

Request battery state from a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** `{"charge": 85, "charging": true, "batteryAgeMs": 1234}` (the
last cached reading plus its age in ms; the daemon does not live-query the
device). Returns `{"ok": false, "error": "no battery reading yet"}` when no
`kdeconnect.battery` packet was ever received — the `battery` object is
likewise absent from summaries until the first real packet, so clients must
treat absent as unknown, not 0%.

| Field | Type | Description |
|---|---|---|
| `charge` | number | Battery percentage (0–100) |
| `charging` | bool | Whether the device is currently charging |
| `batteryAgeMs` | number | ms since the phone reported (mirrors `mediaAgeMs`) |

#### `connectivity`

Return the last cellular connectivity report cached for a device (same
shape as `connectivity.update` event payloads).

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:**

```json
{"signalStrengths": {"0": {"networkType": "LTE", "networkDetailedType": "LTE", "signalStrength": 4}}}
```

| Field | Type | Description |
|---|---|---|
| `signalStrengths` | object | Map of SIM subscription ID → signal info (dual-SIM aware) |
| `networkType` | string | Network generation (`5G`, `LTE`, `GSM`, …) |
| `networkDetailedType` | string | Finer-grained type when reported (may be absent) |
| `signalStrength` | number | Level 0 (no signal) – 4 (full) |

Errors: `device not found`, `connectivity plugin not enabled`,
`no connectivity data (device offline or never reported)`. The daemon
never requests a report: Android's connectivity plugin declares no incoming
packet types, so a request would be discarded. The phone pushes one whenever
its signal state changes and the daemon caches the last; `kcd watch` also
emits a cached `connectivity.update` on subscribe so clients never boot blind.

#### `clipboard_push`

Push the local clipboard content (text or image) to a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

The daemon detects the clipboard type first. Text is sent as before
(`kdeconnect.clipboard` packet). An image-only clipboard is written to a
private temp file (streamed, 64 MiB cap) and sent as a file transfer
(`kdeconnect.share.request`); the temp file is deleted when the transfer
finishes. If the share plugin is disabled, the push fails with code
`plugin_disabled` and no file is sent. An empty clipboard is not an
error: the push succeeds with `kind: "none"` and nothing is sent.
`--watch` remains text-only. Note: a file copied in a file
manager puts its name on the clipboard as text — the name is sent, not
the file.

**Response data:** always present on success, and includes the optional
additive `deviceId`/`deviceName` of the recipient so clients can name it
without a second devices lookup. For text:
`{"kind": "text", "deviceId": "...", "deviceName": "..."}`. For an image:
`{"kind": "image", "file": "clipboard-20261213-153045.png", "deviceId": "...", "deviceName": "..."}`
(`file` is a base name only). For an empty clipboard:
`{"kind": "none", "deviceId": "...", "deviceName": "..."}`. Older daemons
omit the data entirely for text pushes and omit `deviceId`/`deviceName`.

#### `share`

Send a file to a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "filePath": "/path/to/file.pdf"}
```

**Response data:** none

The daemon opens a side-channel TLS port for the actual file transfer.

#### `send_sms`

Send an SMS via a paired phone.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "phoneNumber": "+1234567890", "message": "Hello!"}
```

**Response data:** none

#### `sms_request_conversations`

Request a list of SMS conversations from a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none (results arrive as `sms.incoming` events if the phone
uses the deprecated event-based protocol) or via the conversation response
packet (handled internally). For client authors: subscribe to `notification`
or watch the event stream for the reply.

#### `sms_request_conversation`

Request messages from a specific conversation thread.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "threadID": 42}
```

Optional fields, each applied on its own: `rangeStartTimestamp` (int64, ms
epoch) returns only messages at or before it, and `numberToRequest` (int64) caps
how many, newest first. With both omitted the phone returns the whole thread.

**Response data:** none

#### `sms_request_attachment`

Request an MMS attachment file from a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "threadID": 42, "partID": 1, "uniqueIdentifier": "..."}
```

**Response data:** none (attachment arrives via side-channel transfer, emitted
as `sms.attachment` event).

#### `contacts_sync`

Request a contacts sync round from a device (UID/timestamp list, then
vCards for new or changed contacts).

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none (progress arrives as `contacts.updated` events;
requires a connected device).

#### `contacts_list`

List cached contact summaries for a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** array of `{"uid", "name", "phones"?, "emails"?, "timestamp"}`.
Empty when never synced — absent means unknown. Example:

```json
[{"uid": "1", "name": "Ada Lovelace", "phones": ["+1-555-0100"], "timestamp": 973486597}]
```

#### `contacts_clear`

Delete a device's cached contacts. Offline-capable (the cache is local
state); re-sync restores everything from the phone.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none.

#### `call_mute`

Mute an incoming phone call.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none

#### `notify_reply`

Reply to a notification that supports inline replies.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "replyId": "notification-id-here", "message": "OK, I'll be there"}
```

The `replyId` comes from the `requestReplyId` field of a `notification` event.

**Response data:** none

#### `notify_dismiss`

Clear a notification on the phone (sends `kdeconnect.notification.request`
with `{"cancel": "<id>"}`) and close the matching desktop popup.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "notificationId": "notif-456"}
```

The `notificationId` is the `id` field of a `notification` event.

**Response data:** none

#### `notify_action`

Trigger a notification action on the remote device (sends `kdeconnect.notification.action`
with `{"key": "<id>", "action": "<action>"}`).

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "notificationId": "notif-456", "action": "Reply"}
```

The `notificationId` (or `key`) is the notification ID, and `action` is one of the strings
from the `actions` array in the `notification` event.

**Response data:** none

#### `findmyphone` (also aliased as `ring`)

Make a paired phone ring loudly.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none

#### `lock`

Lock a paired device's screen.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none

#### `unlock`

Unlock a paired device's screen (if the device supports it).

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none

#### `run_list`

Request a device's list of configured run commands.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** `[]RemoteCommand`

```json
{"ok": true, "data": [{"name": "Take photo", "command": "camera"}]}
```

The list lives only on the device, so the daemon holds this request open
until the device replies or 10s elapses. Errors: `device not found`,
`runcommand plugin not enabled`, a timeout naming the app that must be
open, or `a command list request for <id> is already in flight` when two
clients race for the single reply.

#### `run_exec`

Execute a command on a device by its command key.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "key": "my_command_key"}
```

**Response data:** none

#### `sftp_info`

Get SFTP connection details for a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "showPassword": false}
```

`showPassword` is optional and defaults to `false`. The password is a working
credential for the phone's SFTP server, so the daemon omits the field entirely
unless the client asks for it. A client that needs the credentials to mount
can take them from the `sftp.mount` event instead, which always carries them.

**Response data:** `SftpInfo`

```json
{
  "ok": true,
  "data": {
    "ip": "192.168.1.42",
    "port": "31588",
    "user": "u0_a123",
    "password": "sftp-password-here",
    "path": "/storage/emulated/0",
    "volumes": [
      {"name": "Internal shared storage", "path": "/storage/emulated/0"}
    ]
  }
}
```

#### `sftp_volumes`

List storage volumes available on a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** `[]StorageVolume` (array of `{"name": "...", "path": "..."}`)

#### `sftp_mount`

Mount a device's storage via SFTP. The configured backend selects SSHFS on
Linux or native WebDAV on macOS by default; `sshfs` can also be selected
explicitly.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none

#### `sftp_mount_local`

Mount a device's storage at a local temporary path.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "readOnly": true}
```

`readOnly` is optional on every command that mounts. It is a **pointer** on the
wire: omitting it means "use the daemon's `[sftp] read_only` default", which is
distinct from an explicit `false`. The platform default keeps the existing
writable default on Linux and is read-only on macOS. A client that always sent
`false` would quietly override macOS's read-only default.

**Response data:** `{"path": "/run/user/1000/kcd/mnt/kcd-sftp-a1b2c3d4"}`

#### `sftp_unmount`

Unmount a previously mounted SFTP filesystem.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** none

#### `sftp_browse`

Request fresh SFTP credentials and either list available storage volumes or
mount a specific one.

`readOnly` behaves as on `sftp_mount_local`.

**Request payload:**

- Without volume (list mode): `{"deviceId": "a1b2c3d4e5f6_..."}`
- With volume (mount mode): `{"deviceId": "a1b2c3d4e5f6_...", "volume": "/storage/emulated/0"}`

The `volume` field accepts an index (0-based), volume name, or path. The
daemon resolves it against the device's reported volumes after receiving
fresh credentials.

**Response data:** `SftpBrowseResponse`

```json
{
  "ok": true,
  "data": {
    "path": "/run/user/1000/kcd/mnt/kcd-sftp-a1b2c3d4",
    "volumes": [
      {"name": "Internal shared storage", "path": "/storage/emulated/0"},
      {"name": "SD card", "path": "/storage/ABCD-1234"}
    ]
  }
}
```

In list mode (`volume` omitted or empty), `path` is empty and `volumes` is
populated. In mount mode, `path` contains the local mount point. With the
`auto` backend this is an SSHFS mount on Linux and a native WebDAV volume on
macOS. The selected backend is controlled by `[sftp].backend`.

**Error cases:**

- `"device not found"` — the device ID is unknown or was removed
- `"sftp plugin not enabled"` — SFTP is disabled in config
- `"timed out after 20s waiting for SFTP response"` — phone did not respond

#### `mpris_status`

Get MPRIS watcher status (which local players are tracked).

**Request payload:** none

**Response data:** `MprisDebugStatus`

```json
{
  "ok": true,
  "data": {
    "watcherRunning": true,
    "deviceCount": 2,
    "players": ["spotify", "firefox"],
    "playerMappings": {
      "a1b2c3d4e5f6_...": "spotify"
    }
  }
}
```

#### `mpris_action`

Send an MPRIS control action to a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "action": "play"}
```

Supported actions: `"Play"`, `"Pause"`, `"PlayPause"`, `"Next"`, `"Previous"`,
`"Stop"`, `"raise"`, `"quit"`. The first six are matched case-insensitively and
sent in the spelling the phone expects, so `"playpause"` works too. Set the
volume with a `"volume"` field (int, 0–100). Seek with `"setPosition"` (int64,
absolute position in ms) or `"seek"` (int64, relative offset in ms, converted
to an absolute position from the tracked playback state, since phones only
implement absolute positioning). A `"seek"` with no tracked position is
rejected with an error rather than sent as a no-op — use `"setPosition"` if you
already know the target. `action` may be omitted for any of these.

**Response data:** none

#### `remote_volume_list`

List the last known audio sinks for a device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_..."}
```

**Response data:** `[]SinkInfo`

```json
{
  "ok": true,
  "data": [
    {"name": "media", "description": "Media", "volume": 75, "muted": false, "maxVolume": 100}
  ]
}
```

Returns an empty array if the plugin has not yet received a sink list from the device (connect to the device first).

**Error cases:**
- `"device not found"` — the device ID is unknown or was removed
- `"remotesystemvolume plugin not enabled"` — plugin disabled in config

#### `remote_volume_set`

Set the volume of a specific audio sink on a remote device (0–100).

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "name": "media", "volume": 50}
```

**Response data:** none

#### `remote_volume_mute`

Mute or unmute a specific audio sink on a remote device.

**Request payload:**

```json
{"deviceId": "a1b2c3d4e5f6_...", "name": "media", "muted": true}
```

**Response data:** none

#### `mpris_remote`

List remote MPRIS players (players on paired devices).

**Request payload:** none

**Response data:** `MprisRemoteResponse`

```json
{
  "ok": true,
  "data": {
    "players": [
      {
        "deviceId": "a1b2c3d4e5f6_...",
        "player": "spotify",
        "title": "Track",
        "isPlaying": true,
        "playbackStatus": "Playing",
        "stale": false
      }
    ]
  }
}
```

---

## 4. Watch Protocol

The `watch` command establishes a persistent connection that streams live
events as NDJSON. Unlike all other commands, the connection stays open.

### Request

```json
{"cmd": "watch", "payload": {"events": ["battery.update"], "handles": ["notifications"]}}
```

The `payload.events` array is optional. If omitted, **all** event types are
streamed. If present, only events whose type string matches one of the entries
are delivered.

`payload.handles` is an optional list of client capabilities. A client that
includes `notifications` receives `notification` and `notification.canceled`
events even if they were omitted from `events`, and the daemon suppresses its
desktop notification popups while that watch connection remains open. Popups
resume when the connection closes. This capability is advertised by
`hello.features` as `watchHandles`, and is refused on the read-only socket:
suppressing popups is a mutation an untrusted reader must not be able to make.

### Initial Sequence

1. **Ack line:** The daemon sends one `{"ok": true}` immediately upon
   accepting the watch request. The client must read (and discard) this line
   before processing events.

2. **`state.snapshot`:** One event covering **all known devices** (online
   and offline) with cached battery/media/signal, so clients boot with full
   state from this single connection:
   ```json
   {"type":"state.snapshot","seq":123,"timestamp":"2026-05-27T10:00:00Z","payload":{"devices":[{...DeviceSummary...}]}}
   ```
   The snapshot carries the bus `seq` at subscribe time; resume with
   `since` set to it so no event published during the initial writes is
   lost or delivered twice.
   Pending pairing device summaries include `verificationKey` while the
   request is awaiting a decision. Media entries carry `mediaAgeMs` (ms since the phone last reported) with
   no freshness gate — clients apply their own staleness rules. This event
   is sent regardless of `events` filters.

3. **State dump:** For each **connected** device, in arbitrary order. Like
   live events, the dump is filtered: `device.connected`, `battery.update`
   and replayed plugin events are only sent when the client's `events`
   filter admits them (an empty filter admits all non-opt-in types).

   **2a. `device.connected`:**
   ```json
   {"type":"device.connected","deviceId":"...","timestamp":"2026-05-27T10:00:00Z","payload":{"id":"...","name":"Pixel 9","type":"phone","connectedSince":1780000000000000000}}
   ```

   **2b. `battery.update`** (only if the device already reported battery —
       no reading yet means no event, never a zero-value):
   ```json
   {"type":"battery.update","deviceId":"...","timestamp":"...","payload":{"charge":85,"charging":true,"batteryAgeMs":1234}}
   ```

   **2c. `mpris.update`** (only if MPRIS plugin is registered AND the cached
       state is less than 10 seconds old):
   ```json
   {"type":"mpris.update","deviceId":"...","timestamp":"...","payload":{...NowPlaying...}}
   ```

   The daemon keeps now-playing state fresh by re-requesting it every 5
   seconds from devices with an **actively-playing** player — but only
   while at least one client is subscribed to `mpris.update` (see the
   `mpris.update` section below), so this initial dump fires reliably for
   mid-track state — a pure-push client can mount and see the current track
   without polling. Stopped/paused players are deliberately not polled, so
   they age past the 10-second gate and no ghost track is shown after a
   reconnect.

3. **Live stream:** All matching events are streamed as they occur, one per
   line, until the client disconnects or the daemon shuts down.

### Event Wire Format

```json
{
  "type": "battery.update",
  "timestamp": "2026-05-27T10:00:00Z",
  "deviceId": "a1b2c3d4e5f6_...",
  "payload": { ... }
}
```

| Field | Type | Description |
|---|---|---|
| `type` | string | Event type identifier |
| `timestamp` | string (RFC3339) | UTC time when the event was published |
| `deviceId` | string | The device that triggered the event (empty for daemon-level events) |
| `payload` | JSON | Per-type payload, see section 4.2 |

### Event Filters

The `events` filter is applied on the server side. Only events whose type
string exactly matches one of the filters are delivered. Invalid/unknown
filter strings are silently ignored — they simply match nothing.

Omitting `events` does **not** mean everything: content-bearing types are
excluded until named explicitly (the `optInEvents` list in the `hello`
response — SMS bodies, notification text, telephony numbers/thumbnails,
command output, shared text/URLs, and pairing verification codes). Naming
`sms.incoming` is additionally the entire opt-in for SMS — it arms the phone
and receives the pushes, with no separate configuration. The read-only
socket receives only non-opt-in types, and pending-pairing
`verificationKey` values are stripped from its snapshots and `devices`
responses.

### Reconnection

The official `kcd watch` CLI client implements automatic reconnection with
exponential backoff (1 second initial, 30 second maximum, randomized jitter).
Client authors are encouraged to adopt a similar strategy.

---

## 5. Event Types

### 5.1 Device Events

#### `device.added`

A new device was discovered on the network.

**Payload:** `DeviceInfo` — the same shape as one entry of `devices`:

```json
{
  "id": "a1b2c3d4e5f6_...",
  "name": "Pixel 9",
  "type": "phone",
  "state": "UNPAIRED",
  "cert_fp": "",
  "last_seen": "2026-05-27T10:00:00Z",
  "connected": false
}
```

Clients should add the device directly from this payload rather than
synthesising an entry from the event envelope, which carries only the device
id. Cached sub-states (`battery`, `media`, `signal`, `sftp`) are absent here:
none have been reported at discovery time, and they arrive in their own events.

#### `device.removed`

A device disappeared from the network (or was manually removed).

**Payload:** none (`null`)

#### `device.connected`

A TCP connection was established with a device.

**Payload:**

```json
{"id": "...", "name": "Pixel 9", "type": "phone", "connectedSince": 1780000000000000000}
```

#### `device.disconnected`

A TCP connection was lost.

**Payload:** none (`null`)

#### `state.snapshot`

Full-state bootstrap sent once per `watch` connection, right after the
ack and regardless of `events` filters. Covers **all known devices**
(online and offline) with the same enriched shape as `devices`.

**Payload:**

```json
{"devices": [{...DeviceSummary (see `devices`)...}]}
```

Media inside a snapshot preserves the MPRIS `stale` marker during the
30-second reconnect grace, so a client that joins after a drop still sees the
retained track until the empty stale state arrives.

### 5.2 Pairing Events

#### `pair.requested`

A pairing request is pending. `direction` is `incoming` when the peer
requested pairing and `outgoing` when this daemon initiated it.

**Payload:**

```json
{"name": "Pixel 9", "type": "phone", "direction": "incoming", "verificationKey": "ABCD1234EFGH5678"}
```

The 16-character verification key should be displayed to the user to confirm
the same key is shown on the remote device.

The device ID is the event's `deviceId` field. Accept with `pair` for that ID,
or refuse with `unpair`; this event never implies consent. A client that needs
the advertisement window open without a listener of its own can use
`kcd pair --advertise-only`, which starts broadcast and accepts nothing.

#### `pair.accepted`

A pairing was accepted.

**Payload:**

```json
{"name": "Pixel 9", "type": "phone"}
```

#### `pair.rejected`

A pairing request was rejected, or a device was unpaired.

**Payload:**

```json
{"name": "Pixel 9", "type": "phone"}
```

When a pending request expires, the payload also includes
`"reason": "timeout"`.

### 5.3 Battery Events

#### `battery.update`

Battery state changed or was requested. Never emitted with zero values for
a device that never reported — absent reading means no event.

**Payload:**

```json
{"charge": 85, "charging": true, "batteryAgeMs": 1234}
```

| Field | Type | Description |
|---|---|---|
| `charge` | number | Battery percentage (0–100) |
| `charging` | bool | Whether the device is currently charging |
| `batteryAgeMs` | number | ms since the phone reported (cached/dump events only) |

#### `battery.threshold`

A battery threshold event was received from the device (e.g. low battery
warning).

**Payload:**

```json
{"charge": 15, "charging": false, "event": 1}
```

### 5.4 Notification Events

#### `notification`

A notification was received from a device.

**Payload:**

```json
{
  "appName": "WhatsApp",
  "title": "John Doe",
  "text": "See you at 5",
  "requestReplyId": "reply-123",
  "payloadHash": "d97f60d052bf11d1e88821e04fff0007",
  "id": "notif-456"
}
```

| Field | Type | Description |
|---|---|---|
| `appName` | string | Application name (Android `appName` field) |
| `title` | string | Notification title (Android `title` field) |
| `text` | string | Notification body text |
| `ticker` | string | Notification ticker text (if present) |
| `time` | string | Notification UNIX epoch timestamp (ms) as a string |
| `groupName` | string | Conversation group name (if from a group message) |
| `actions` | []string | Action titles available to trigger via `notify_action` |
| `conversation` | []object | Array of `{sender, content}` conversation messages |
| `silent` | bool | `true` if the notification was pre-existing (connect sync) |
| `requestReplyId` | string | Present if the notification supports inline replies |
| `id` | string | Notification identifier |
| `payloadHash` | string | Optional 32-character hexadecimal icon hash; icon bytes are sent only when this changes |

> **Desktop popups:** the daemon shows each phone notification via `notify-send`.
> Popups render **without an icon by default** (`show_icons = false`); set
> `show_icons = true` to display the phone's app icon (downloaded via
> `fetch_icons` and reused across re-posts). Because Android re-posts a
> notification on every update with a stable `id` (e.g. a scrobbler's
> now-playing notification), the daemon replaces the existing desktop popup
> in place (`--replace-id`) so repeated updates collapse to one popup instead
> of flooding the screen — mirroring the reference desktop's
> `Notification::update()`. Disable with `replace_notifications = false`.
>
> When the phone **cancels** a notification (e.g. a scrobbler's now-playing
> popup torn down on pause), the daemon defers closing the desktop popup by
> `cancel_grace_ms` (default `1500`). If the same notification id is re-posted
> within that window (rapid play/pause toggling), the popup is updated in
> place instead of flickering closed and open. A real dismissal — no re-post —
> closes the popup after the grace window. Set `cancel_grace_ms = 0` to close
> immediately on cancel. The `notification.canceled` event is always emitted
> immediately on the cancel packet, regardless of the grace window.

#### `notification.canceled`

A notification was dismissed by the device.

**Payload:**

```json
{"id": "notif-456"}
```

### 5.5 Share Events

#### `share.progress`

A file transfer is in progress.

**Payload:**

```json
{"file": "photo.jpg", "current": 524288, "total": 2097152}
```

| Field | Type | Description |
|---|---|---|
| `file` | string | Filename being transferred |
| `current` | number | Bytes received so far |
| `total` | number | Total file size in bytes |

#### `share.complete`

A file transfer completed (or failed).

**Payload (success):**

```json
{"file": "photo.jpg", "success": true}
```

**Payload (failure):**

```json
{"file": "photo.jpg", "success": false, "error": "permission denied"}
```

#### `share.text`

Text was shared from the device.

**Payload:**

```json
{"text": "Hello, check this out!"}
```

#### `share.url`

A URL was shared from the device.

**Payload:**

```json
{"url": "https://example.com"}
```

### 5.6 Ping Events

#### `ping.received`

A ping was received from a device.

**Payload:**

```json
{"message": "Ping!"}
```

### 5.7 Telephony Events

#### `telephony.ringing`

An incoming call is ringing.

**Payload:**

```json
{"event": "ringing", "contactName": "John Doe", "phoneNumber": "+1234567890", "isCancel": false}
```

#### `telephony.talking`

A call is in progress.

**Payload:** same shape as `telephony.ringing` with `"event": "talking"`.

#### `telephony.missed`

A call was missed.

**Payload:** same shape with `"event": "missed"`.

#### `telephony.canceled`

A call was cancelled.

**Payload:** full `TelephonyBody` struct (includes `event`, `contactName`,
`phoneNumber`).

### 5.8 Connectivity Events

#### `connectivity.update`

Cellular/Wi-Fi signal strength report from the device.

**Payload:**

```json
{
  "signalStrengths": {
    "wlan0": {
      "networkType": "Wi-Fi",
      "networkDetailedType": "Wi-Fi",
      "signalStrength": 4
    },
    "rmnet0": {
      "networkType": "mobile",
      "networkDetailedType": "LTE",
      "signalStrength": 3
    }
  }
}
```

### 5.9 SFTP Events

#### `sftp.mount`

SFTP credentials received (success) or error.

**Payload (success):**

```json
{
  "uri": "sftp://192.168.1.42:31588",
  "ip": "192.168.1.42",
  "port": "31588",
  "user": "u0_a123",
  "password": "sftp-password-here",
  "path": "/storage/emulated/0",
  "volumes": [{"name": "Internal shared storage", "path": "/storage/emulated/0"}]
}
```

**Payload (error):**

```json
{"error": "SFTP server rejected credentials"}
```

Note that the success payload carries the live SFTP password. Subscribers to
`sftp.mount` receive a working credential and must not surface it.

#### `sftp.mounted`

The device's filesystem finished mounting. Fired on the mount transition, not
when credentials arrive — a client can subscribe to this alone to track mount
state.

**Payload:**

```json
{"mountPoint": "/run/user/1000/kcd/mnt/kcd-sftp-a1b2c3d4", "volume": "/storage/ABCD-1234"}
```

`volume` is present only when a specific storage volume was mounted; when the
daemon auto-selected the phone's default volume the key is absent.

#### `sftp.unmounted`

The device's filesystem was released.

**Payload:**

```json
{"mountPoint": "/run/user/1000/kcd/mnt/kcd-sftp-a1b2c3d4"}
```

Mount state is also available without waiting for an event: `state.snapshot`
carries a `sftp` object per mounted device, and `sftp_info` returns `mounted`
and `mountPoint`.

### 5.10 Volume Events

#### `volume.update`

Device volume level or mute state changed (sent in two shapes). For a per-sink
update, `name` is present and `volume` / `muted` are included when supplied by
the peer or known from the cached sink state; a partial packet may omit either.

**Payload (per-sink update):**

```json
{"name": "media", "volume": 70, "muted": false}
```

| Field | Type | Description |
|---|---|---|
| `name` | string | Audio stream name |
| `volume` | number | Optional volume level (0–100) |
| `muted` | bool | Optional mute state |

**Payload (full sink list):**

```json
{
  "sinks": [
    {"name": "media", "description": "Media", "volume": 75, "muted": false, "maxVolume": 100}
  ]
}
```

### 5.11 SMS Events

Opt-in. Naming the type is what subscribes to it; an unfiltered watch stream
does not receive these.

#### `sms.incoming`

An SMS or MMS message was received.

**Payload:**

```json
{
  "body": "Hello!",
  "sender": "+1234567890",
  "date": 1716800000000,
  "type": 1,
  "thread_id": 42,
  "read": false,
  "event": 0,
  "u_id": 98765,
  "sub_id": 0,
  "addresses": [{"address": "+1234567890"}],
  "attachments": [{"part_id": 1, "mime_type": "image/jpeg", "unique_identifier": "..."}]
}
```

**Delivery:** the phone pushes these once the daemon has asked for messages,
which it does per connection when `[sms] always_arm` is set, or while a
client is subscribed to this event type. `always_arm` is off by default, so
subscribing is the opt-in — no request command is needed to receive
messages. The reply to that ask is a one-off burst of per-thread history
which is published but not notified; `type` 2 marks an outbound message the
phone echoes back.

Note: `attachments` carries only descriptors. Fetch the bytes with
`sms_request_attachment`, then read `sms.attachment`.

#### `sms.attachment`

An MMS attachment has been downloaded.

**Payload:**

```json
{"filename": "image.jpg", "path": "/tmp/kcd-sms-attachment-...", "thread_id": 42}
```

### 5.12 Contacts Events

#### `contacts.updated`

A contacts sync round made progress. Counts only — no contact content on
the event stream; call `contacts_list` for data.

**Payload** (uids round):

```json
{"phase": "uids", "added": 3, "updated": 1, "deleted": 0, "pending": 4}
```

**Payload** (vCards round):

```json
{"phase": "vcards", "stored": 4, "skipped": 0}
```

### 5.13 Ring Events

#### `ring.received`

A ring/find-my-phone request was received from a device (the phone is asking
this daemon to ring).

**Payload:** none (`null`)

### 5.14 RunCommand Events

#### `runcommand.output`

Output of a command the phone triggered locally, in three shapes distinguished
by `status`.

**Payload (`status: "started"`):**

```json
{"id": 7, "key": "uptime", "status": "started"}
```

**Payload (`status: "output"`)** — a batch of lines:

```json
{"id": 7, "key": "uptime", "status": "output", "stdout": ["up 3 days"], "stderr": [], "truncated": false}
```

**Payload (`status: "finished"`):**

```json
{"id": 7, "key": "uptime", "status": "finished", "success": true, "output": "up 3 days"}
```

`id` matches the execution id the phone sent, and `key` is the command label
from the `[commands]` config table.

> **Batches are subscriber-gated.** `started` and `finished` are always
> published. `output` batches are published **only while at least one client is
> subscribed to `runcommand.output`**, so a chatty command does not push four
> events a second to nobody. A client that wants the transcript without
> subscribing to every batch can rely on `finished`, which carries the whole
> (capped) transcript.

> **Caps:** output is bounded to 2000 lines and 1024 characters per line. A
> batch reports `"truncated": true` once the line cap was hit, and the
> `finished` transcript is capped separately at 4000 bytes since it is a
> summary rather than a log.

### 5.15 MPRIS Events

#### `mpris.update`

Now-playing state from a device's media player.

> **Album art:** when the phone advertises a `kdeconnect:/artUri?...` URI,
> the daemon requests the art bytes over a side channel and caches them to
> `$XDG_CACHE_HOME/kcd/art/<kdeArtHash>.<ext>`. While the fetch is in
> flight, events carry `"albumArtUrl": ""` with `"artPending": true` — never
> an unloadable URI, so clients can render a placeholder with no special
> casing. Once fetched, `albumArtUrl` is emitted as a loadable `file://`
> path in a second `mpris.update`. If the fetch fails, the pending flag
> clears on the next state change.

> **Freshness:** while at least one client subscribes to `mpris.update`,
> the daemon runs a 5-second ticker that re-requests now-playing from
> every connected device with an **actively-playing** player
> (`kdeconnect.mpris.request` with `requestNowPlaying: true`). The ticker
> itself only exists while subscribed — with nobody listening there is no
> timer and no refresh requests go out. Responses are
> deduplicated — an event is only emitted when the state actually changes.
> This keeps `pos`/state current for pure-push clients (widgets, Waybar)
> that never poll the CLI. Devices that haven't reported a player yet, or
> whose player is stopped/paused, are not polled — a stopped-but-alive
> player keeps its last pushed track (so it can be resumed), but stops being
> refreshed and ages out of the 10-second initial-dump gate.

> **Position:** every event stamps `posAnchorMs` (Unix millis when `pos`
> was sampled). Clients compute live position drift-free as
> `pos + (nowMs - posAnchorMs)` while `isPlaying` (rate 1), frozen
> otherwise — no local timers needed.

> **Reconnect grace:** on disconnect the last cached state is kept for up to
> 30 seconds and republished with `"stale": true`; a fresh state clears the
> flag. After the grace period the daemon publishes an empty state and drops
> the cache. Clients may keep showing the stale track but should not treat it
> as live.

> **Session teardown:** when the phone reports a `playerList` that no longer
> contains the device's currently-tracked player (the media session was
> destroyed, e.g. the app was swiped away), the daemon drops the cached
> state and publishes an empty `mpris.update` (`{...NowPlaying...}` with no
> title) so watchers fall back to "no media playing". An empty `playerList`
> (all sessions destroyed) has the same effect. A stopped-but-alive session
> is **not** cleared — only sessions removed from `playerList` are.

**Payload:**

```json
{
  "player": "spotify",
  "title": "Song Title",
  "artist": "Artist Name",
  "album": "Album Name",
  "albumArtUrl": "file:///home/user/.cache/kcd/art/1141556203.jpg",
  "url": "spotify:track:...",
  "length": 240000,
  "pos": 45000,
  "posAnchorMs": 1712345678901,
  "isPlaying": true,
  "volume": 80,
  "canControl": true,
  "canGoNext": true,
  "canGoPrevious": true,
  "canPause": true,
  "canPlay": true,
  "canSeek": true,
  "playbackStatus": "Playing",
  "shuffle": false,
  "loopStatus": "None"
}
```

`stale` is omitted while the device is connected. During the 30-second
reconnect grace it is `true` on both `mpris.update` and the `media` object in
`state.snapshot`, so a client that joins mid-outage still sees the retained
track. The empty state published at expiry also carries `"stale": true`; drop
the track when `title`, `artist`, `player` and `album` are all empty.

The extension is sniffed from the received bytes (JPEG/PNG/GIF/WebP),
defaulting to `.jpg`. The cache directory holds at most 500 files and is
cleared when it overflows.

### Lock Device Events

#### `lock.state`

The peer's reported lock state, or the desktop's state after a requested local
lock action. Payload is `{"isLocked": bool}`; the boolean is always present
when a state packet is sent. When the local state cannot be queried (macOS,
or `loginctl` failing), no state packet is sent at all: unknown is never
reported as unlocked.

### Digitizer Events

#### `digitizer.session`

A drawing tablet session started or ended.
Payload is `{"active": true, "width": 1920, "height": 1080}` or `{"active": false}`.

---

## 6. Outbound Packet Reference

Packets that the daemon sends to remote devices. These are relevant for
understanding protocol-level interactions but are generally abstracted by the
IPC interface. Included here for completeness and for advanced client authors
who may want to implement a full network-level implementation.

| Packet Type | Direction (Daemon → Device) | Trigger |
|---|---|---|
| `kdeconnect.identity` | Handshake | TLS identity exchange (sent twice: plaintext pre-TLS + full after TLS) |
| `kdeconnect.pair` | Pairing | Pair/unpair/reject actions |
| `kdeconnect.battery` | Battery | Reply to battery request + push on connect |
| `kdeconnect.battery.request` | Battery | Request phone battery state on connect |
| `kdeconnect.clipboard` | Clipboard | Push clipboard content to phone |
| `kdeconnect.clipboard.connect` | Clipboard | Push clipboard with timestamp on connect |
| `kdeconnect.mousepad.keyboardstate` | Mousepad | Advertise keyboard capability on connect |
| `kdeconnect.mpris` | MPRIS | Player list, NowPlaying state, seek positions, album art (broadcast + request-reply) |
| `kdeconnect.mpris.request` | MPRIS | Request player list, now-playing, volume, album art; send control actions |
| `kdeconnect.notification.reply` | Notification | Reply to a notification with inline reply support |
| `kdeconnect.notification.request` | Notification | Clear a notification on the phone (`{"cancel": "<id>"}`) |
| `kdeconnect.notification.action` | Notification | Trigger notification action on phone (`{"key": "<id>", "action": "<name>"}`) |
| `kdeconnect.notification` | RunCommand | Command output notification pushed to phone |
| `kdeconnect.runcommand` | RunCommand | Send command list to phone |
| `kdeconnect.runcommand.output` | RunCommand | Stream execution results to the phone's output card |
| `kdeconnect.runcommand.request` | RunCommand | Request phone's command list / execute command |
| `kdeconnect.share.request` | Share | File transfer invitation (side-channel) |
| `kdeconnect.sftp.request` | SFTP | Request the phone to start its SFTP server |
| `kdeconnect.sms.request` | SMS | Send an SMS |
| `kdeconnect.sms.request_conversations` | SMS | Request conversation list |
| `kdeconnect.sms.request_conversation` | SMS | Request a specific thread's messages |
| `kdeconnect.sms.request_attachment` | SMS | Request an MMS attachment file |
| `kdeconnect.contacts.request_all_uids_timestamps` | Contacts | Request all contact UIDs + timestamps (empty body) |
| `kdeconnect.contacts.request_vcards_by_uid` | Contacts | Request vCards (`{"uids": [...]}`) |
| `kdeconnect.telephony.request_mute` | Telephony | Mute incoming call ringer |
| `kdeconnect.systemvolume` | SystemVolume | Push local sink list to phone |
| `kdeconnect.systemvolume.request` | RemoteSystemVolume | Set phone volume/mute or request sink list |
| `kdeconnect.findmyphone.request` | FindMyPhone | Trigger phone ringer |
| `kdeconnect.connectivity_report.request` | Connectivity | Request signal strength report |
| `kdeconnect.ping` | Ping | Send a ping |

---

## 7. Inbound Packet Reference

Packets that the daemon handles from remote devices. Each entry shows which
plugin processes it and a link to the body struct definition.

| Packet Type | Plugin | Body Struct |
|---|---|---|
| `kdeconnect.pair` | Pair | `PairBody{Pair bool, Timestamp int64}` |
| `kdeconnect.battery` | Battery | `BatteryBody{CurrentCharge int, IsCharging bool, ThresholdEvent int, Request bool}` — `request:true` asks for state, never stored |
| `kdeconnect.battery.request` | Battery | (empty, triggers a battery reply) |
| `kdeconnect.notification` | Notification | `NotificationBody{ID, AppName, Title, Text, IsCancel, IsClearable, Silent, RequestReplyId string}` |
| `kdeconnect.share.request` | Share | `ShareBody{Filename, NumberOfFiles, TotalPayloadSize, LastModified, CreationTime, Text, Url}` |
| `kdeconnect.sftp` | SFTP | `SftpBody{IP, Port, User, Password, Path, MultiPaths, PathNames, ErrorMessage}` |
| `kdeconnect.ping` | Ping | `PingBody{Message string}` |
| `kdeconnect.mousepad.request` | Mousepad | `MousepadBody{Dx, Dy, X, Y, SingleClick, DoubleClick, MiddleClick, RightClick, SingleHold, SingleRel, Scroll, Key, SpecialKey, Shift, Ctrl, Alt, Super}` |
| `kdeconnect.systemvolume.request` | SystemVolume | `VolumeBody{RequestSinks, Name, Volume, Muted, MaxVolume}` |
| `kdeconnect.telephony` | Telephony | `TelephonyBody{Event, ContactName, PhoneNumber, IsCancel}` |
| `kdeconnect.sms.messages` | SMS | `SMSMessagesPacket{Version, Messages []SMSMessage}` |
| `kdeconnect.sms.attachment_file` | SMS | `AttachmentFileBody{Filename, ThreadID}` |
| `kdeconnect.contacts.response_uids_timestamps` | Contacts | `{"uids": [...], "<uid>": <timestamp string|int>}` |
| `kdeconnect.contacts.response_vcards` | Contacts | `{"uids": [...], "<uid>": "<vCard text>"}` |
| `kdeconnect.findmyphone.request` | FindMyPhone | (empty, triggers ring event) |
| `kdeconnect.connectivity_report` | Connectivity | `ConnectivityBody{SignalStrengths map[string]SignalStrength}` |
| `kdeconnect.clipboard` | Clipboard | `ClipboardBody{Content string, Timestamp int64}` |
| `kdeconnect.clipboard.connect` | Clipboard | `ClipboardBody{Content string, Timestamp int64}` |
| `kdeconnect.clipboard.file` | Clipboard | `ClipboardFileBody{Filename string}` |
| `kdeconnect.lock` | LockDevice | `{"isLocked": bool}` state report; `false` is sent explicitly, and nothing is sent when the state is unknown |
| `kdeconnect.lock.request` | LockDevice | `{"requestLocked": true}` queries state, or `{"setLocked": bool}` requests a local lock action |
| `kdeconnect.mpris` | MPRIS | `MPRISRequest{RequestPlayerList, RequestNowPlaying, RequestVolume, Player, Action, AlbumArtUrl, TransferringAlbumArt, ...}` — inbound packets with `transferringAlbumArt: true` + `payloadTransferInfo` carry album art bytes (side channel) that the daemon caches to `$XDG_CACHE_HOME/kcd/art/` |
| `kdeconnect.mpris.request` | MPRIS | `MPRISRequest{}` (same struct, different semantics) — an outbound `kdeconnect.mpris.request` with `player` + `albumArtUrl` asks the phone to stream art back |
| `kdeconnect.runcommand` | RunCommand | `{CommandList string}` — the phone's reply to a command-list request, holding a JSON object of label → `{name, command}` |
| `kdeconnect.runcommand.request` | RunCommand | `RequestBody{RequestCommandList bool, Key string, Stop bool, ID int32}` — `Stop`+`ID` cancels a running execution |
| `kdeconnect.runcommand.output` | RunCommand | Execution results. One packet type, three shapes distinguished by which key is present: `{"commandStarted":true,"id":N,"command":"label"}`, `{"commandOutput":true,"id":N,"stdout":[...],"stderr":[...]}`, `{"commandFinished":true,"id":N,"success":bool}`. Order is mandatory — the phone registers a display row on `commandStarted` and keys every later packet for that execution to the same `id`. `id` is read with `getInt`, so it must fit a 32-bit int. Both `stdout` and `stderr` must be present on every `commandOutput` batch; the phone iterates both lists without a null check. |
| `kdeconnect.presenter` | Presenter | `PresenterBody{Dx, Dy *float64, Stop *bool}` |
| `kdeconnect.systemvolume` | RemoteSystemVolume | `VolumeBody{SinkList, Name, Volume, Muted}` |
| `kdeconnect.digitizer.session` | Digitizer | `SessionBody{Action, Width, Height, ResolutionX, ResolutionY}` |
| `kdeconnect.digitizer` | Digitizer | `DigitizerBody{Active, Touching, Tool, X, Y, Pressure}` |

---

## 8. Complete Walkthroughs

### 8.1 List Devices (nc)

```bash
$ echo '{"cmd":"devices"}' | nc -U /run/user/1000/kcd/kcd.sock
{"ok":true,"data":[{"id":"a1b2c3d4e5f6_...","name":"Pixel 9","type":"phone","state":"PAIRED","cert_fp":"","last_seen":"0001-01-01T00:00:00Z","connected":true,"transport":"bluetooth","bluetooth_address":"AA:BB:CC:DD:EE:FF"}]}
```

### 8.2 Watch Events (socat)

```bash
$ socat - UNIX-CONNECT:/run/user/1000/kcd/kcd.sock
{"cmd":"watch","payload":{"events":["battery.update","notification"]}}
```

After sending the request, read the ack line, then process events:

```bash
# With jq for formatting:
$ echo '{"cmd":"watch","payload":{"events":["battery.update"]}}' | socat - UNIX-CONNECT:/run/user/1000/kcd/kcd.sock | while read -r line; do
    [ "$line" = '{"ok":true}' ] && continue
    echo "$line" | jq .
done
```

### 8.3 Pairing Flow

1. **Start listening on the daemon:**
   ```bash
   $ echo '{"cmd":"pair_listen"}' | nc -U /run/user/1000/kcd/kcd.sock
   ```

   This blocks until a pair request arrives. The output:
   ```json
   {"ok":true,"data":{"deviceId":"a1b2...","deviceName":"Pixel 9","verificationKey":"ABCD1234EFGH5678"}}
   ```

2. **In another terminal, accept the pairing:**
   ```bash
   $ echo '{"cmd":"pair","payload":{"deviceId":"a1b2...","accept":true}}' | nc -U /run/user/1000/kcd/kcd.sock
   {"ok":true}
   ```

3. **The phone shows the same verification key.** User confirms on both ends.

### 8.4 Ping a Device

```bash
$ echo '{"cmd":"ping","payload":{"deviceId":"a1b2..."}}' | nc -U /run/user/1000/kcd/kcd.sock
{"ok":true}
```

---

## 9. Error Handling

### Error Response

All commands return errors in the same format:

```json
{"ok": false, "error": "device not found"}
```

Common error strings:

| Error string | Meaning |
|---|---|
| `"device not found"` | The device ID is unknown or not paired |
| `"device not connected"` | The device is paired but not currently connected |
| `"plugin not enabled"` | The required plugin is disabled in config |
| `"invalid payload"` | The request payload could not be deserialized |
| `"command not found"` | The requested IPC command does not exist |

### Connection Loss

- If the daemon is not running, the socket connect will fail with `ENOENT` or
  `ECONNREFUSED`.
- The daemon creates the socket directory and socket file on startup, and
  removes the socket file on shutdown. The state directory (`$XDG_STATE_HOME`)
  is preserved.
- For the `watch` protocol, the daemon does not send explicit keepalive
  pings. A client can detect disconnection by a read returning 0 bytes or an
  error. Implement reconnection with exponential backoff.

### Concurrency

By default, legacy IPC requests operate as one request per connection. When a client initiates a session with `{"cmd":"hello","payload":{"keepAlive":true}}`, the connection enters persistent mode: requests may include an `id` field and can be pipelined concurrently across worker goroutines, with responses correlated by ID. Streaming commands (`watch`, `pair_listen`) dedicate the connection to the event stream; concurrent commands should use a separate connection or persistent session.
