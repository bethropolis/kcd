# Client Developer Guide

This guide explains how to write a client (GUI, CLI, widget) that communicates
with the `kcd` daemon through its Unix socket IPC interface. The daemon is
headless — there is no built-in GUI. Everything a client can do goes through
the IPC protocol documented in [`IPC_PROTOCOL.md`](IPC_PROTOCOL.md).


---

## 1. Finding the Socket

The IPC socket path depends on the platform:

- **Linux (systemd user session):** `/run/user/<uid>/kcd/kcd.sock`
- **Linux (no systemd):** `$XDG_RUNTIME_DIR/kcd/kcd.sock`
- **Fallback:** Run `kcd doctor` which prints the socket path and whether the
  daemon is reachable.

The socket is a Unix stream socket with `S_IRUSR|S_IWUSR` permissions (the
owning user only). The directory `kcd/` is created inside the runtime dir.

**Python: Helper to find the socket:**

```python
import os

def socket_path():
    uid = os.getuid()
    runtime_dir = os.environ.get("XDG_RUNTIME_DIR", f"/run/user/{uid}")
    return os.path.join(runtime_dir, "kcd", "kcd.sock")
```

---

## 2. Connecting

All IPC communication uses newline-delimited JSON (NDJSON) over a Unix stream
socket. Send one JSON object per line, terminated by `\n`. Read one line per
response.

**Python: Basic request-response:**

```python
import json
import socket

def ipc_request(sock, cmd, payload=None):
    req = {"cmd": cmd}
    if payload is not None:
        req["payload"] = payload
    sock.sendall((json.dumps(req) + "\n").encode())
    # Read one line
    buf = b""
    while True:
        c = sock.recv(1)
        if c == b"\n" or not c:
            break
        buf += c
    return json.loads(buf.decode())

sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
sock.connect(socket_path())

resp = ipc_request(sock, "devices")
if resp["ok"]:
    for dev in resp["data"]:
        print(f'{dev["name"]} ({dev["id"]}) — {dev["state"]}')
```

Manual connections use the `connect` command with either a LAN address or a
Bluetooth address:

```python
ipc_request(sock, "connect", {"ip": "192.168.1.42"})
ipc_request(sock, "connect", {"bluetooth": "AA:BB:CC:DD:EE:FF"})
```

Bluetooth is opt-in (`[bluetooth] enabled = true`) and requires the phone to be
paired/bonded with BlueZ. The IP path is asynchronous; watch
`device.connected` or re-read `devices`. The Bluetooth path is synchronous and
returns `data.deviceId` after the identity handshake, so it can be paired
immediately. Device summaries include `transport` (`tcp` or `bluetooth`) and
`bluetoothAddress` when applicable.

---

## 3. Device Lifecycle

### Go client package

Go integrations can use `github.com/bethropolis/kcd/pkg/client`. The package
keeps the existing exported `Client` fields and also provides a constructor
and capability handshake:

```go
cl := client.New(socketPath)

// Capability negotiation
hello, err := cl.Hello()
if err != nil {
    return err
}
fmt.Println(hello.APIVersion, hello.Features)

// Persistent keepalive session for request pipelining
session, err := cl.OpenKeepAlive()
if err != nil {
    return err
}
defer session.Close()

res, err := session.Call("ping", map[string]string{"deviceId": "a1b2..."}, time.Second)

// Stream live events, optionally resuming from a previous sequence token
ch := make(chan events.Event, 64)
err = cl.WatchSince(ctx, []string{"battery.update", "device.connected"}, lastSeq, ch)
```

`client.APIVersion` is the IPC contract version. Additive capabilities are
listed by `Hello`; callers should check those feature names rather than parse
the daemon version string. Use `OpenKeepAlive()` for long-lived interactive
sessions to pipeline requests without per-call socket reconnects.

### 3.1 Listing Devices

The `devices` command returns all known devices (paired and unpaired).

```python
resp = ipc_request(sock, "devices")
for dev in resp["data"]:
    print(f'{dev["name"]} — {dev["state"]} — connected={dev["connected"]}')
```

States: `UNPAIRED`, `PAIR_REQUESTED`, `PAIR_REQUESTED_BY_PEER`, `PAIRED`.

> **Auto-device selection:** `connected: true` only means a raw transport
> socket is open — unpaired strangers on the LAN also appear connected. Never
> auto-select the first entry with `connected == true`. Always prefer a
> device with `connected and state == "PAIRED"`, falling back to any
> `state == "PAIRED"` device, and to nothing otherwise:
>
> ```python
> def pick_auto_device(devices):
>     for d in devices or []:
>         if d.get("connected") and d.get("state") == "PAIRED":
>             return d
>     for d in devices or []:
>         if d.get("state") == "PAIRED":
>             return d
>     return None  # don't bind to unpaired stranger devices
> ```

### 3.2 Pairing Flow

Pairing requires a persistent watch connection to receive the pairing request
event.

**Step 1: Start listening for a pair request (in a thread or second socket):**

```python
import threading, json, socket

def listen_for_pair():
    lsock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    lsock.connect(socket_path())
    lsock.sendall(b'{"cmd":"pair_listen"}\n')
    buf = b""
    while True:
        c = lsock.recv(1)
        if c == b"\n" or not c:
            break
        buf += c
    resp = json.loads(buf.decode())
    if resp["ok"]:
        data = resp["data"]
        print(f'Pair request from: {data["deviceName"]}')
        print(f'Verification key: {data["verificationKey"]}')
        # User verifies the key matches on both devices
        return data["deviceId"]
    return None

# Run in background:
pair_thread = threading.Thread(target=listen_for_pair, daemon=True)
pair_thread.start()
```

**Step 2: Have the user initiate pairing on the phone** (KDE Connect → kcd
device → Request Pair). The `pair_listen` handler will return the request.

**Step 3: Accept the pairing:**

```python
resp = ipc_request(sock, "pair", {"deviceId": device_id, "accept": True})
if resp["ok"]:
    print("Paired successfully!")
```

> `pair_listen` never accepts on its own — it only returns the candidate.
> Your client must ask the user and then call `pair` (accept) or `unpair`
> (reject), mirroring `kcd pair` / `kcd pair --yes`.

### Do not shell out to `kcd pair -y`

`kcd pair -y` accepts the first device that asks, from any device on the local
network. That is the right behaviour for a headless server and the wrong one for
a panel, bar or launcher — and it is what a client reaches for when it has no
TTY to prompt on.

Two better shapes, both of which keep the owner in the decision:

**Poll `pair_listen` in a thread** (above). It is report-only and has no prompt,
so it suits a client that does not already subscribe to the event stream.

**Observe `pair.requested` instead** if you already run a `watch` stream — the
pair plugin publishes it with the verification key, so no second listener is
needed. `kcd pair --advertise-only` exists to open the advertisement window
without any acceptance path; drive it as a supervised child and stop it on
shutdown.

### 3.3 Unpairing

```python
resp = ipc_request(sock, "unpair", {"deviceId": device_id})
```

---

## 4. Watching Events

The `watch` command creates a persistent connection that streams live events.

### 4.1 Basic Watch Loop

```python
import json
import socket
import threading

class KcdWatcher:
    def __init__(self, socket_path, event_types=None):
        self.socket_path = socket_path
        self.event_types = event_types
        self._running = False
        self._callbacks = {}

    def on(self, event_type, callback):
        self._callbacks.setdefault(event_type, []).append(callback)

    def _run(self):
        import time
        backoff = 1
        sock = None
        while self._running:
            try:
                sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
                sock.connect(self.socket_path)

                req = {"cmd": "watch"}
                if self.event_types:
                    req["payload"] = {"events": self.event_types}
                sock.sendall((json.dumps(req) + "\n").encode())

                # Consume the ack line. A rejection goes through the
                # backoff path like any other failure — a bare continue
                # here would reconnect in a hot loop.
                stream = sock.makefile("r")
                ack = stream.readline()
                if not json.loads(ack).get("ok"):
                    raise ConnectionError(f"watch rejected: {ack.strip()}")

                backoff = 1  # Reset on successful connect
                for line in stream:
                    if not self._running:
                        break
                    event = json.loads(line)
                    etype = event.get("type")
                    if etype in self._callbacks:
                        for cb in self._callbacks[etype]:
                            cb(event.get("deviceId"), event.get("payload"))

            except (socket.error, json.JSONDecodeError, ConnectionError) as e:
                print(f"Watch error: {e}")
            finally:
                try:
                    if sock is not None:
                        sock.close()
                except Exception:
                    pass
                sock = None

            # Exponential backoff 1s → 30s
            if self._running:
                time.sleep(backoff)
                backoff = min(backoff * 2, 30)
```

### 4.2 Using the Watcher

```python
w = KcdWatcher(socket_path(), ["battery.update", "notification", "mpris.update"])

@w.on("battery.update")
def on_battery(device_id, payload):
    print(f'Battery: {payload["charge"]}% ({"charging" if payload["charging"] else "discharging"})')

@w.on("notification")
def on_notification(device_id, payload):
    print(f'{payload["appName"]}: {payload["title"]} — {payload["text"]}')

@w.on("mpris.update")
def on_mpris(device_id, payload):
    if payload and payload.get("isPlaying"):
        print(f'Now playing: {payload["title"]} by {payload["artist"]}')
    else:
        print("Paused/stopped")
w.start()

# Keep main thread alive
import time
try:
    while True:
        time.sleep(1)
except KeyboardInterrupt:
    w.stop()
```

### 4.3 Event Types Quick Reference

| Filter string | When it fires |
|---|---|
| `state.snapshot` | Once per watch connection, right after the ack — full state for all known devices (online and offline); sent regardless of filters |
| `device.connected` | Transport connection established |
| `device.disconnected` | Transport connection lost |
| `battery.update` | Battery level or charging state changed |
| `notification` | Push notification from device |
| `share.progress` | File transfer progress update |
| `share.complete` | File transfer finished |
| `mpris.update` | Now-playing state changed (deduplicated — only on real changes) |
| `sms.incoming` | SMS/MMS received |
| `contacts.updated` | Contacts sync progress (counts only; call `contacts_list` for data) |
| `pair.requested` | Remote device wants to pair |
| `ping.received` | Ping from device |
| `connectivity.update` | Network type or signal strength changed |
| `volume.update` | Remote sink volume or mute changed |
| `sftp.mount` | SFTP credentials received — mount with them, never log them |

> **SMS freshness:** the phone only pushes new messages after the daemon
> has asked once, which by default happens only while a client subscribes to
> `sms.incoming` — so `kcd watch --events sms.incoming` is all it takes to
> receive messages live. Set `[sms] always_arm = true` to ask on every
> connect instead and notify with no client attached. The phone cannot be un-asked,
> so a client that subscribes leaves the phone pushing afterwards; the
> daemon keeps publishing events in that case but stays quiet on desktop
> notifications. Messages that predate the ask arrive as a one-off burst of
> per-thread history and are not notified.

> **Freshness:** while at least one client watches `mpris.update`, the
> daemon runs a 5-second ticker that re-requests now-playing from devices
> with an actively-playing player, so a pure-push client (a widget watching
> the event stream, with no polling) receives the current track within one
> poll interval of subscribing — including mid-track mount, thanks to the
> initial event dump. The ticker itself only runs while watched: with
> nobody watching, there is no timer and no refresh requests go out at all.
> Events are deduplicated: `mpris.update` only fires when the
> state actually changed, so the stream stays quiet between track changes.
> Stopped/paused players are not polled, and when the phone removes a player
> from its `playerList` (session destroyed) the cached state is dropped with
> an empty `mpris.update` — showing "no media playing".

> **Album art:** `mpris.update` payloads (and `kcd mpris status --json`)
> expose `albumArtUrl` as a loadable `file://` path once the daemon has
> fetched the art from the phone into `$XDG_CACHE_HOME/kcd/art/`. While the
> fetch is in flight the payload carries `"albumArtUrl": ""` with
> `"artPending": true` — render a placeholder whenever the URL is empty.

> **Position:** payloads stamp `posAnchorMs` (Unix millis when `pos` was
> sampled). Live position is `pos + (nowMs - posAnchorMs)` while playing,
> frozen otherwise — no client-side timers needed. Local (desktop-player)
> broadcasts carry the anchor too, stamped at send time.
>
> **Local idle behavior:** the D-Bus watcher is event-driven, but while a
> local player is playing the daemon re-reads its state every
> `position_interval` (default `"2s"`, `[mpris]` section). Steady playback
> stays silent — the phone extrapolates from `posAnchorMs` — and a tick
> re-broadcasts only on a metadata change or when the true position drifts
> more than 3s off the extrapolation (seek, missed signal, clock drift).
> A paused or absent player costs zero wakeups: D-Bus signals arm the poller
> on playback and it stops itself on a confirmed pause, so there is no
> background timer once nothing is playing. Set
> `poll_while_playing = false` for pure event-driven mode (position then
> extrapolates from `posAnchorMs` between D-Bus signals).

See [`IPC_PROTOCOL.md §5`](IPC_PROTOCOL.md#5-event-types) for the full list.

---

## 5. Sending Commands

### 5.1 Request Battery State

```python
resp = ipc_request(sock, "battery", {"deviceId": dev_id})
if resp["ok"]:
    data = resp["data"]
    print(f'Battery: {data["charge"]}% (charging: {data["charging"]})')
```

### 5.2 Send a Ping

```python
ipc_request(sock, "ping", {"deviceId": dev_id})
```

The phone should vibrate/show a notification.

### 5.3 Share a File

```python
ipc_request(sock, "share", {"deviceId": dev_id, "filePath": "/path/to/file.pdf"})
```

### 5.4 MPRIS Control

```python
# Play/Pause
ipc_request(sock, "mpris_action", {"deviceId": dev_id, "action": "playpause"})

# Next track
ipc_request(sock, "mpris_action", {"deviceId": dev_id, "action": "next"})

# Set volume. Volume is its own field, not an action — the payload has no
# "value" key, so {"action": "setVolume"} sends nothing and still returns ok.
ipc_request(sock, "mpris_action", {"deviceId": dev_id, "volume": 50})
```

### 5.5 Send SMS

```python
ipc_request(sock, "send_sms", {
    "deviceId": dev_id,
    "phoneNumber": "+1234567890",
    "message": "Hello from kcd!"
})
```

### 5.6 Ring the Phone

```python
ipc_request(sock, "findmyphone", {"deviceId": dev_id})
```

### 5.7 Sync Contacts

```python
ipc_request(sock, "contacts_sync", {"deviceId": dev_id})
# progress arrives as contacts.updated events (counts only)

resp = ipc_request(sock, "contacts_list", {"deviceId": dev_id})
if resp["ok"]:
    for c in resp["data"]:
        print(c["name"], c.get("phones", []))
# empty list = never synced (unknown, not zero contacts)

# delete the cached address book (offline-capable; re-sync restores it)
ipc_request(sock, "contacts_clear", {"deviceId": dev_id})
```

### 5.8 Lock/Unlock

```python
ipc_request(sock, "lock", {"deviceId": dev_id})
ipc_request(sock, "unlock", {"deviceId": dev_id})
```

### 5.9 Push Clipboard

```python
ipc_request(sock, "clipboard_push", {"deviceId": dev_id})
```

The daemon reads the local clipboard (`wl-paste`/`xclip`) and sends it.

### 5.10 Remote Volume Control

```python
# List audio sinks
resp = ipc_request(sock, "remote_volume_list", {"deviceId": dev_id})
if resp["ok"]:
    for sink in resp["data"]:
        print(f'{sink["name"]}: {sink["volume"]}% (muted: {sink["muted"]})')

# Set volume
ipc_request(sock, "remote_volume_set", {
    "deviceId": dev_id, "name": "media", "volume": 50
})

# Mute/unmute
ipc_request(sock, "remote_volume_mute", {
    "deviceId": dev_id, "name": "media", "muted": True
})
```

Volume changes from the phone arrive as `volume.update` events. The event payload
is either a per-sink object with `name` and any known `volume` / `muted` fields,
or `{"sinks": [...]}` for the full sink list. The phone can send volume and mute
as separate packets, so clients should preserve cached fields that are absent.

### 5.11 Get SFTP Connection Info

```python
# The password is omitted unless you ask for it: it is a live credential for
# the phone's SFTP server. The sftp.mount event always carries it if you need
# the credentials to mount.
resp = ipc_request(sock, "sftp_info", {"deviceId": dev_id, "showPassword": True})
if resp["ok"]:
    info = resp["data"]
    print(f'SSH: {info["user"]}@{info["ip"]} -p {info["port"]}')
```

### 5.12 Get Daemon Status

```python
resp = ipc_request(sock, "status")
if resp["ok"]:
    s = resp["data"]
    print(f'kcd v{s["version"]} — {s["uptimeHuman"]} uptime')
    print(f'Plugins: {", ".join(s["plugins"])}')
    print(f'{s["connectedCount"]}/{s["deviceCount"]} devices connected')
```

---

## 6. Handling Payloads

Each event type carries a different payload shape. Here are the common ones:

### Battery Update

```json
{"charge": 85, "charging": true}
```

### Notification

```json
{
  "appName": "Signal",
  "title": "Alice",
  "text": "See you later",
  "requestReplyId": "reply-123",
  "id": "notif-456"
}
```

- `requestReplyId` is present only for notifications that support inline
  replies. Use it with the `notify_reply` command.
- `id` identifies the notification for `notify_dismiss`, which clears it
  on the phone and closes the desktop popup.

### Share Progress

```json
{"file": "video.mp4", "current": 1048576, "total": 8388608}
```

### MPRIS Update

```json
{
  "player": "spotify",
  "title": "Song Title",
  "artist": "Artist",
  "album": "Album",
  "isPlaying": true,
  "pos": 45000,
  "posAnchorMs": 1712345678901,
  "length": 240000,
  "volume": 80,
  "albumArtUrl": "",
  "artPending": true,
  "canControl": true,
  "shuffle": false,
  "loopStatus": "None"
}
```

### SMS Incoming

```json
{
  "body": "Hello!",
  "sender": "+1234567890",
  "date": 1716800000000,
  "type": 1,
  "thread_id": 42,
  "read": false
}
```

### Device Connected

```json
{"id": "a1b2...", "name": "Pixel 9", "type": "phone"}
```

---

## 7. Building Features

### 7.1 File Transfer Tracker

Watch for `share.progress` and `share.complete` events to build a transfer
progress UI:

```python
transfers = {}

@w.on("share.progress")
def on_progress(dev_id, payload):
    fname = payload["file"]
    cur, total = payload["current"], payload["total"]
    pct = (cur / total) * 100 if total > 0 else 0
    transfers[fname] = pct
    print(f'{fname}: {pct:.0f}%')

@w.on("share.complete")
def on_complete(dev_id, payload):
    fname = payload["file"]
    if payload["success"]:
        print(f'{fname}: complete!')
    else:
        print(f'{fname}: FAILED — {payload.get("error", "unknown")}')
    transfers.pop(fname, None)
```

### 7.2 Notification Inbox

Subscribe to all `notification` events and build an inbox:

```python
import time

inbox = []

@w.on("notification")
def on_notification(dev_id, payload):
    inbox.append({
        "id": payload.get("id"),
        "app": payload["appName"],
        "title": payload["title"],
        "text": payload["text"],
        "time": time.time(),
        "request_reply_id": payload.get("requestReplyId"),
        "can_reply": "requestReplyId" in payload
    })
    # Keep last 50
    if len(inbox) > 50:
        inbox.pop(0)

def reply_to_notification(dev_id, notif_id, message):
    ipc_request(sock, "notify_reply", {
        "deviceId": dev_id,
        "replyId": notif_id,
        "message": message
    })

def dismiss_notification(dev_id, notif_id):
    ipc_request(sock, "notify_dismiss", {
        "deviceId": dev_id,
        "notificationId": notif_id
    })
```

### 7.3 SMS Viewer

```python
conversations = {}

@w.on("sms.incoming")
def on_sms(dev_id, payload):
    thread_id = payload["thread_id"]
    if thread_id not in conversations:
        conversations[thread_id] = []
    conversations[thread_id].append({
        "from": payload["sender"],
        "body": payload["body"],
        "date": payload["date"],
        "type": "received" if payload["type"] == 1 else "sent"
    })

def send_sms(dev_id, phone_number, message):
    ipc_request(sock, "send_sms", {
        "deviceId": dev_id,
        "phoneNumber": phone_number,
        "message": message
    })
```

### 7.4 Remote Media Controller

```python
class MediaController:
    def __init__(self, sock, dev_id):
        self.sock = sock
        self.dev_id = dev_id
        self.now_playing = None

    def play_pause(self):
        ipc_request(self.sock, "mpris_action", {
            "deviceId": self.dev_id, "action": "playpause"
        })

    def next(self):
        ipc_request(self.sock, "mpris_action", {
            "deviceId": self.dev_id, "action": "next"
        })

    def previous(self):
        ipc_request(self.sock, "mpris_action", {
            "deviceId": self.dev_id, "action": "previous"
        })

    def set_volume(self, vol):
        # Volume is a separate payload field. "setVolume" is not an action.
        ipc_request(self.sock, "mpris_action", {
            "deviceId": self.dev_id, "volume": vol
        })

    def seek_relative(self, delta_ms):
        # Needs a tracked position; errors otherwise. Phones ignore "seek".
        return ipc_request(self.sock, "mpris_action", {
            "deviceId": self.dev_id, "seek": delta_ms
        })

    def seek_absolute(self, pos_ms):
        # Always works: the phone already knows where it is.
        return ipc_request(self.sock, "mpris_action", {
            "deviceId": self.dev_id, "setPosition": pos_ms
        })
```

---

## 8. Error Recovery

### 8.1 Daemon Not Running

```python
def check_daemon(path):
    try:
        sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        sock.settimeout(2)
        sock.connect(path)
        sock.close()
        return True
    except (FileNotFoundError, ConnectionRefusedError, socket.error):
        return False
```

### 8.2 Watch Reconnection

The `KcdWatcher` class above implements exponential backoff (1s → 30s max).
The reconnection strategy should:

1. Close the old socket on any read error.
2. Wait with backoff (1s, 2s, 4s, 8s, 16s, 30s) before retrying.
3. Reset backoff to 1s on successful connection.
4. Re-send the `watch` request with the same event type filter.
5. After reconnecting, wait for the initial state dump to catch up on missed
   state (device.connected events will re-establish connectivity).

### 8.3 Device Disconnection

When a device disconnects:
- A `device.disconnected` event is emitted.
- The device remains in `PAIRED` state and will auto-reconnect when the phone
  re-enters the network (if LAN broadcast is enabled).
- Your UI should show the device as offline but keep its configuration.
- On reconnection, a `device.connected` event is emitted followed by the state
  dump for that device.

### 8.4 Pairing Loss

If the phone is reset or the app is reinstalled:
- The device ID changes (permanent identifier generated on first app launch).
- The old device entry will never reconnect.
- Remove the stale entry with `unpair` and initiate a fresh pairing.

---

## 9. Integration Examples

### 9.1 Desktop Widget (Waybar)

The `desktop-integration/` directory contains ready-to-use scripts. For a
simple waybar custom module:

```bash
#!/bin/bash
# ~/.config/waybar/scripts/kcd-custom.sh
while true; do
    # The sleep keeps stdin open: at end of input socat would close the stream.
    (echo '{"cmd":"watch","payload":{"events":["battery.update","mpris.update"]}}'; sleep infinity) \
        | socat - UNIX-CONNECT:/run/user/$(id -u)/kcd/kcd.sock | while read -r line; do
        [ "$line" = '{"ok":true}' ] && continue
        echo "$line" | jq -c 'select(.type=="battery.update") | {text: ("🔋 \(.payload.charge)%")}'
    done
    sleep 1
done
```

See `desktop-integration/README.md` for the maintained integration scripts.

### 9.2 Minimal Python Event Monitor

```python
#!/usr/bin/env python3
"""Simple kcd event monitor."""
import json, socket, sys, os

SOCK = os.path.join(
    os.environ.get("XDG_RUNTIME_DIR", f"/run/user/{os.getuid()}"),
    "kcd", "kcd.sock"
)

def main():
    sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    sock.connect(SOCK)
    sock.sendall(b'{"cmd":"watch","payload":{"events":' +
                 sys.argv[1].encode() + b'}}\n')
    # Discard ack
    ack = sock.makefile("r").readline()
    for line in sock.makefile("r"):
        event = json.loads(line)
        print(json.dumps(event, indent=2))

if __name__ == "__main__":
    main()
```

Usage: `python3 monitor.py '["battery.update","mpris.update"]'`

### 9.3 Shell Widgets (eww, ags, quickshell)

The plain-text output of `kcd watch` is formatted for people, not for parsing:
long values are truncated, zero counts are dropped, and the wording is prose
("incoming call", "battery low"). It is not a stable interface. Anything that
needs the full payload should use `--json`, whose event stream is the
documented contract in [`IPC_PROTOCOL.md §5`](IPC_PROTOCOL.md#5-event-types).

For desktop shell widgets (eww, ags, quickshell), run `kcd watch` in the
background and pipe the JSON output to a named pipe or parse it directly:

```bash
# In the shell widget's startup:
kcd watch --json --events battery.update --events mpris.update | while read -r line; do
    [ "$line" = '{"ok":true}' ] && continue
    # Parse and update widget state
done
```

To read events by eye instead:

```bash
kcd watch                     # everything, rendered for a terminal
kcd watch --events=sms.incoming
kcd watch --events=connectivity.update
```

---

## 10. Going Further

### Protocol-Level Implementation

If you are implementing a full KDE Connect network-level client (not just IPC),
refer to the upstream protocol spec at
<https://invent.kde.org/network/kdeconnect-meta/-/blob/master/protocol.md>.

### Getting Help
- **Ask questions or Issues**: feel free to ask questions in kcd discussion page  or file an issue that you may find, also if something can better be done upstream than in client do a feature request through issues
- **Protocol questions:** The IPC protocol reference in
  [`IPC_PROTOCOL.md`](IPC_PROTOCOL.md) is the source of truth.
- **API stability:** The IPC protocol is considered stable within a major
  version. Breaking changes will be documented in release notes.
