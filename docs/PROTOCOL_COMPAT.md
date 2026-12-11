# KDE Connect Protocol v8 Compatibility Matrix & Deviations

This document tracks `kcd`'s support for the KDE Connect protocol v8 specification
(defined in `kdeconnect-meta`), compatibility with official Android and desktop clients,
and documented intentional protocol deviations.

---

## 1. Packet Types Support Matrix

| Packet Type | Inbound | Outbound | Plugin | Notes |
|---|:---:|:---:|---|---|
| `kdeconnect.identity` | ✓ | ✓ | Core | LAN: pre-TLS discovery and post-TLS capability exchange. Bluetooth: identity carries the certificate PEM because there is no TLS. |
| `kdeconnect.pair` | ✓ | ✓ | `pair` | SHA-256 certificate fingerprint verification and pairing requests. |
| `kdeconnect.ping` | ✓ | ✓ | `ping` | Ping connectivity check and notification display. |
| `kdeconnect.battery` | ✓ | ✓ | `battery` | Battery charge and charging status updates from phone; local state is reported back on request. |
| `kdeconnect.battery.request` | ✓ | ✗ | `battery` | Peer requests this machine's current battery status. |
| `kdeconnect.clipboard` | ✓ | ✓ | `clipboard` | Bi-directional clipboard synchronisation. |
| `kdeconnect.clipboard.connect` | ✓ | ✓ | `clipboard` | Requests remote clipboard state immediately upon connection. |
| `kdeconnect.clipboard.file` | ✓ | ✗ | `clipboard` | File-backed clipboard transfers over the transport payload channel (TLS side-channel on LAN, mux channel on Bluetooth). |
| `kdeconnect.connectivity_report` | ✓ | ✗ | `connectivity` | Cellular signal strength and network type reporting. |
| `kdeconnect.contacts.request_all_uids_timestamps` | ✗ | ✓ | `contacts` | Legacy full UID timestamp request format. |
| `kdeconnect.contacts.response_uids_timestamps` | ✓ | ✗ | `contacts` | Receives contact IDs and timestamps. |
| `kdeconnect.contacts.request_vcards_by_uid` | ✗ | ✓ | `contacts` | Requests vCards for specified contact IDs. |
| `kdeconnect.contacts.response_vcards` | ✓ | ✗ | `contacts` | Receives requested vCard contact details. |
| `kdeconnect.digitizer` | ✓ | ✗ | `digitizer` | Receives drawing tablet point and pressure events. |
| `kdeconnect.digitizer.session` | ✓ | ✗ | `digitizer` | Receives drawing tablet session start/end signals. |
| `kdeconnect.findmyphone.request` | ✓ | ✓ | `findmyphone`/`findthisdevice` | Outbound: ask the phone to ring. Inbound: phone asks this machine to play its alarm sound. |
| `kdeconnect.lock` | ✓ | ✓ | `lockdevice` | Reports desktop lock status (`isLocked`) in both directions. |
| `kdeconnect.lock.request` | ✓ | ✓ | `lockdevice` | Inbound and outbound session lock/unlock commands. |
| `kdeconnect.mousepad.request` | ✓ | ✗ | `mousepad` | Mouse movement, clicks, scrolling, and keyboard input emulation. |
| `kdeconnect.mousepad.keyboardstate` | ✗ | ✓ | `mousepad` | Reports current keyboard modifier and lock state. |
| `kdeconnect.mpris` | ✓ | ✓ | `mpris` | Media player metadata, playback state, and volume updates. |
| `kdeconnect.mpris.request` | ✓ | ✓ | `mpris` | Media control actions (play, pause, next, prev, seek, volume). |
| `kdeconnect.notification` | ✓ | ✓ | `notification`/`runcommand` | Inbound phone notifications; outbound only as runcommand's output-fallback notification. Reply/request/action variants are the rows below. |
| `kdeconnect.notification.request` | ✗ | ✓ | `notification` | Requests active notification list from phone. |
| `kdeconnect.notification.reply` | ✗ | ✓ | `notification` | Sends replies to remote notification action threads. |
| `kdeconnect.notification.action` | ✗ | ✓ | `notification` | Triggers predefined action on remote notification. |
| `kdeconnect.presenter` | ✓ | ✗ | `presenter` | Pointer movement and slide navigation for presentations. |
| `kdeconnect.runcommand` | ✓ | ✓ | `runcommand` | Advertises configured commands to phone; receives remote commands. |
| `kdeconnect.runcommand.request` | ✓ | ✗ | `runcommand` | Phone requests command list or execution of a remote command. |
| `kdeconnect.runcommand.output` | ✗ | ✓ | `runcommand` | Streams command stdout/stderr output batches and exit code to the phone. |
| `kdeconnect.sftp` | ✓ | ✗ | `sftp` | Receives SFTP mount credentials and multi-path storage roots. Rejected over Bluetooth because the phone-provided IP/port is not reachable on that transport. |
| `kdeconnect.sftp.request` | ✗ | ✓ | `sftp` | Requests phone to start SFTP server. |
| `kdeconnect.share.request` | ✓ | ✓ | `share` | Streams file transfers and shares plain text or URLs. |
| `kdeconnect.share.request.update` | ✓ | ✗ | `share` | Optional file transfer progress updates from the peer (currently a no-op). |
| `kdeconnect.sms.messages` | ✓ | ✗ | `sms` | Receives batches of SMS/MMS messages and conversation threads. |
| `kdeconnect.sms.request` | ✗ | ✓ | `sms` | Sends an outbound SMS message via the phone. |
| `kdeconnect.sms.request_conversations` | ✗ | ✓ | `sms` | Requests list of message conversation threads. |
| `kdeconnect.sms.request_conversation` | ✗ | ✓ | `sms` | Requests messages within a single conversation thread. |
| `kdeconnect.sms.request_attachment` | ✗ | ✓ | `sms` | Requests MMS attachment binary stream. |
| `kdeconnect.sms.attachment_file` | ✓ | ✗ | `sms` | Receives MMS attachment over the transport payload channel (TLS side-channel on LAN, mux channel on Bluetooth). |
| `kdeconnect.systemvolume` | ✓ | ✓ | `systemvolume` | Controls and observes system audio sink volumes and mute state. |
| `kdeconnect.systemvolume.request` | ✓ | ✓ | `systemvolume` | Adjusts volume or mute state on remote peer. |
| `kdeconnect.telephony` | ✓ | ✗ | `telephony` | Receives incoming call ringing, missed, or canceled events. |
| `kdeconnect.telephony.request_mute` | ✗ | ✓ | `telephony` | Requests phone to mute an incoming call ringtone. |

---

## 2. Intentional Deviations & Rationale

1. **Target Device ID Mismatch Handled Gracefully**
   - *Protocol Spec:* Section "Device Connection" dictates aborting if `targetDeviceId` doesn't match the local device ID.
   - *Deviation:* `kcd` logs a warning and drops mismatched pre-auth packets without tearing down valid connection attempts from peers caching old IDs or broadcast relays.

2. **RunCommand `command` Field Decoupled from Shell Execution**
   - *Protocol Spec / Reference:* Wire schemas declare `command` as the command string to run.
   - *Deviation:* For security against remote arbitrary code execution, `kcd` treats the `command` field strictly as an opaque label matching keys configured locally in `[commands]` in `kcd.toml`. Only allowlisted commands configured by the local user are ever executed.

3. **Share `open` Flag Ignored**
   - *Deviation:* When receiving files or URLs via `kdeconnect.share.request`, the `open: true` flag is ignored. Received files are saved to the designated download directory without auto-executing or opening default handlers.

4. **Contacts Empty UID Toleration**
   - *Deviation:* If an Android contact card lacks a unique ID (`uids`), `kcd` synthesizes a deterministic identifier rather than failing the entire batch, ensuring partial contact imports succeed.

5. **Device ID Format Flexibility**
   - *Deviation:* Standard KDE Connect uses UUIDs or hex hashes. `kcd` generates RFC 4122 v4 UUIDs prefixed with `_` or alphanumeric IDs, and accepts any peer ID matching `^[A-Za-z0-9_-]{32,38}$` to maintain strict path safety while supporting both Android (32 hex characters) and desktop UUID (36–38 characters) representations.

---

## 3. Known Protocol & Platform Gaps

- **Un-arming Phone SMS Streams:** Android's `haveMessagesBeenRequested` flag in `SMSHelper` is set upon receiving any conversation request and is never cleared until connection teardown. `kcd` mitigates this by requiring explicit opt-in subscriber filtering for SMS events (`events.OptInOnly()`).
- **Headless Desktop Dependencies:** Features requiring audio alerts (`paplay`/`aplay`), display notifications (`notify-send`), lock screen (`loginctl`), or input simulation (`uinput`, `ydotool`, `xdotool`) degrade gracefully with logged warnings when the corresponding desktop subsystem is unavailable.
