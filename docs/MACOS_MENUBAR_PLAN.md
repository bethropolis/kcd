# KCDBar: a macOS menu bar app for kcd

Design and implementation plan for Codex.

## 1. Goal

A phone icon in the menu bar. Click it and a panel drops down, like Wi-Fi or Control Centre, showing the phone's state and common actions.

```
Phone <-> kcd daemon (Go, unchanged role) <-> Unix socket <-> KCDBar (Swift)
```

**Rules**

- Lives in `macos/KCDBar/`. Swift and SwiftUI, no third-party packages.
- Talks **only** to the IPC socket. No KDE Connect protocol code in Swift.
- Event-driven. No status polling.
- The Go build stays `CGO_ENABLED=0` and independent of Swift.
- Daemon changes are additive.
- Minimum macOS 14. `MenuBarExtra` [window style](https://developer.apple.com/documentation/swiftui/menubarextrastyle/window.md) needs 13; 14 adds `@Observable`.

## 2. What to borrow from Omarchy

Main reference: [omarchy-kcd-plugin](https://github.com/bethropolis/omarchy-kcd-plugin), by kcd's author. Also useful: [omaconnect](https://github.com/ekollof/omaconnect).

| Omarchy idea | In KCDBar |
|---|---|
| Battery in the bar, dimmed when offline | Same |
| Header: name, link, battery, last seen | Same |
| Media card with transport and seek | Same, native controls |
| Quick actions: Ring, Screenshot, Clipboard/Share, Files | Same, plus Ping |
| One snapshot, then events | Same |
| Playback position computed only while open | Same |
| States for daemon down, unpaired, verification code | Same |
| Long-press name to unpair | Replace with a "…" menu and a confirm dialog (more Mac-like) |
| Notification reply and dismiss (omaconnect) | Same |

Copy the behaviour, not the look.

## 3. Design

### 3.1 Apple guidance

From the [HIG menu bar page](https://developer.apple.com/design/human-interface-guidelines/the-menu-bar):

- Use a symbol that works in black and clear, so the system can tint it.
- The HIG prefers a menu over a popover unless the content is too complex for a menu. Media, notifications and pairing justify a panel here.
- Let the user decide whether the icon is shown: add a Settings toggle.
- Do not rely on the icon being visible: opening the app again must show the Settings window.
- Disable unavailable actions; do not hide them.

Icon sizing: see [Bjango's guide](https://bjango.com/articles/designingmenubarextras/) (about 16 pt glyph, 22 pt maximum working height, template images).

### 3.2 Menu bar item

| State | Symbol (SF Symbols) | Text |
|---|---|---|
| Connected | `iphone` | optional `82%` |
| Charging | `iphone` | `82%` plus `bolt.fill` in panel |
| Offline | `iphone.slash` | none |
| Daemon stopped | `iphone.slash` at reduced opacity | none |
| Pair request or call | `iphone.radiowaves.left.and.right` | none |

Template rendering only. No custom colours in the bar. Check that each symbol name exists on macOS 14.

### 3.3 Panel (width 320 pt, height fits content, max about 560 pt)

```
┌──────────────────────────────────────┐
│ Pixel 8                     82% ▮▮▮  │
│ Connected · LTE ▂▄▆              ⋯   │
├──────────────────────────────────────┤
│ [art]  Song title                    │
│        Artist                        │
│  ───────●──────────      1:12 / 3:40 │
│            ⏮     ⏯     ⏭             │
├──────────────────────────────────────┤
│  (Ring) (Send) (Clip) (Files)        │
│  (Ping) (Shot)                       │
├──────────────────────────────────────┤
│ NOTIFICATIONS                  Clear │
│ WhatsApp · Amina             2m      │
│ See you at six          Reply   ✕    │
├──────────────────────────────────────┤
│ ↑ photo.jpg  ███████░░░  68%         │
├──────────────────────────────────────┤
│ Devices ▸     Settings…        Quit  │
└──────────────────────────────────────┘
```

- Media, notifications and transfer rows appear only when they have content. Actions are always visible.
- Show at most 3 notifications, then "Show all".
- Several devices: a picker in the header. Remember the last choice.

### 3.4 Visual style

- System font and text styles. Semantic colours (`.primary`, `.secondary`, `.accentColor`).
- Quick actions: round 36 pt toggles with a caption, like Control Centre.
- Spacing on a 4/8 pt grid, 12 pt outer padding, continuous corners.
- Let the system draw the panel background. Do not paint your own blur.
- Liquid Glass only on controls, behind `if #available(macOS 26.0, *)`, with a plain fallback.
- Animations short and subtle; honour Reduce Motion, Reduce Transparency, Increase Contrast.
- VoiceOver label on every icon button. Full keyboard navigation. Light and dark.
- Do not depend on hover for anything: there is a [report of `.onHover` failing](https://developer.apple.com/forums/thread/802313) in window-style panels on macOS 26.

### 3.5 States

| State | How detected | Panel shows |
|---|---|---|
| kcd not installed | binary and LaunchAgent missing | Install instructions |
| Daemon stopped | socket connect fails | "Start kcd" button (only on click) |
| Incompatible daemon | `hello.apiVersion` < 2 | "Update kcd" |
| No paired device | snapshot has none paired | "Pair a phone" |
| We asked to pair | `PAIR_REQUESTED` | Code, "Waiting for phone" |
| Phone asked to pair | `PAIR_REQUESTED_BY_PEER` | Name, ID, code, Accept / Refuse |
| Paired, offline | `connected: false` | Last seen, actions disabled |
| Plugin off | `hello.plugins` | That control disabled with reason |

Never auto-accept pairing. Default button in confirmations is Cancel.

## 4. IPC contract

Read `docs/IPC_PROTOCOL.md`, `internal/ipc/proto.go`, `internal/ipc/snapshot.go`, `internal/events/bus.go` before coding. Source code wins over this document.

**Socket:** `~/Library/Caches/kcd-run/kcd/kcd.sock`. Allow an override in Settings (for `KCD_INSTANCE` or `XDG_RUNTIME_DIR`).

**Framing:** one JSON object per line. Requests are `{"cmd":…,"id":…,"payload":…}`; responses are `{id, ok, error, code, data}`.

**Connections**

1. **Commands:** send `hello` with `{"keepAlive":true}`. Match responses by `id` (they can arrive out of order). The daemon drops it after 5 idle minutes: reconnect on demand.
2. **Main watch:** send `watch` with an explicit `events` list. First line is the ack, then `state.snapshot`, then events.
3. **Media watch:** a second `watch` for `["mpris.update"]`, opened when the panel opens and closed with it. The daemon polls the phone's player only while someone explicitly subscribes.

Main watch events: `device.added`, `device.removed`, `device.connected`, `device.disconnected`, `pair.requested`, `pair.accepted`, `pair.rejected`, `battery.update`, `connectivity.update`, `notification`, `notification.canceled`, `share.progress`, `share.complete`, `share.text`, `share.url`, `ping.received`, `telephony.ringing`, `telephony.missed`, `telephony.talking`, `telephony.canceled`, `sftp.mounted`, `sftp.unmounted`, `ring.received`.

Do not subscribe to `sms.incoming` or `prompt` in v1 (opt-in events).

**Recovery:** keep the last `seq` and pass it as `since`. On `stream.gap` or EOF, reconnect and rebuild from the snapshot. Backoff 1, 2, 5, 10 s.

**Actions**

| UI | Command | Payload |
|---|---|---|
| Ring | `findmyphone` | `{deviceId}` |
| Ping | `ping` | `{deviceId}` |
| Send clipboard | `clipboard_push` | `{deviceId}` |
| Send file | `share` | `{deviceId, filePath}` (absolute; one per file) |
| Files | `sftp_mount_local` / `sftp_unmount` | `{deviceId}` |
| Media | `mpris_action` | `{deviceId, player, action}`, `setPosition` in ms |
| Reply | `notify_reply` | `{deviceId, replyId, message}` (`replyId` = event's `requestReplyId`) |
| Dismiss | `notify_dismiss` | `{deviceId, notificationId}` |
| Notification button | `notify_action` | check `NotifyActionPayload` |
| Mute call | `call_mute` | `{deviceId}` |
| Pair / accept | `pair` | `{deviceId}` |
| Refuse / unpair | `pair` with `reject: true`, or `unpair` | `{deviceId}` |
| Discoverable | `broadcast_start` / `broadcast_stop` | check source |

`share` returning OK means started. Wait for `share.complete` (`file`, `success`, `error`) before showing success or deleting a temp file.

## 5. App structure

```
macos/KCDBar/
  Package.swift
  Sources/KCDKit/     IPC client, Codable models, reducer (no UI, testable)
  Sources/KCDBar/     App, Views/, Services/ (notifications, daemon control, login item)
  Tests/KCDKitTests/  fixtures/*.ndjson
  Resources/Info.plist   (LSUIElement = true)
  scripts/build-app.sh   builds and signs KCDBar.app
```

- `IPCClient`: an actor using `Network.framework` (`NWEndpoint.unix`). Buffer until newline. Ignore unknown fields and event types.
- `DeviceStore`: `@Observable`, main actor. Pure function `apply(event)` so it can be unit tested.
- `DaemonControl`: `launchctl bootstrap` / `kickstart` for label `io.github.bethropolis.kcd`.
- No App Sandbox in v1 (it needs the socket, `launchctl` and mount folders).

## 6. Daemon changes needed first

| # | Change | Why |
|---|---|---|
| D1 | Include the pending `verificationKey` in the snapshot, or replay it | An app that connects after the request never sees the code |
| D2 | Let a watch client declare it handles notifications (for example `handles: ["notifications"]` in the watch payload, advertised in `hello.features`). Suppress daemon popups only while that connection lives | Avoids double banners, and popups return if the app quits |
| D3 | Fix the notification and clipboard bugs in `MACOS_REVIEW.md` | The app depends on them |

Do not solve D2 by writing `popups.enabled=false`: it needs a restart and leaves no popups when the app is closed.

## 7. Tasks

Do them in order. Each ends with a working app.

| Task | Build | Done when |
|---|---|---|
| **W0** | D1, D2 with Go tests. Capture real `kcd watch --json` output as fixtures (remove personal data) | `go test ./...` passes; old clients unaffected |
| **W1** | Package, `.app` bundle script, empty `MenuBarExtra` | Icon shows, no Dock icon |
| **W2** | `IPCClient`, models, reconnect | Fixture tests pass, including split lines and unknown events |
| **W3** | `DeviceStore` and menu bar icon states | Battery updates live; stopping the daemon changes the icon |
| **W4** | Panel header and all states in 3.5, Start kcd | Every state has a SwiftUI preview |
| **W5** | Pairing flow | Both directions work; code matches the phone |
| **W6** | Quick actions, file picker, drag and drop onto the panel, transfer progress | Failures show a readable message from `code` / `error` |
| **W7** | Media card and media watch | No media watch connection while closed |
| **W8** | Notification list plus `UNUserNotificationCenter` with reply and dismiss | One banner per notification; cancel on phone removes it |
| **W9** | Files mount toggle, Screenshot (`screencapture -i`, send, delete after success) | Toggle follows `sftp.mounted` / `unmounted` |
| **W10** | Settings window: launch at login (`SMAppService`), show in menu bar, battery % toggle, device choice, socket path | Survives logout and login |
| **W11** | Accessibility pass, Liquid Glass fallback, install script, README | VoiceOver can run every action; runs on macOS 14 and 26 |

Notes:

- Dropping files straight onto the menu bar icon is not part of v1; it likely needs a custom `NSStatusItem`.
- Screenshot needs Screen Recording permission. Ask only on first use.
- Album art: use the URL only if it is a readable local file or a safe https URL; otherwise show a placeholder.
- Treat notification text as plain text. Do not log contents.

## 8. Performance targets

- Idle CPU about 0%.
- No timers while the panel is closed.
- Memory under about 60 MB.
- Panel opens instantly from cached state.

## 9. Test checklist (on a real Mac)

Light and dark · two displays · full-screen app · sleep and wake · daemon restart · phone Wi-Fi off and on · two phones · long names and emoji · large file send · notification permission denied.

## 10. Later

SMS and contacts, run-command buttons, remote volume, Shortcuts / App Intents, global hotkey, signed and notarized release with Homebrew cask.

## 11. Prompt to give Codex

> Read `AGENTS.md`, `docs/IPC_PROTOCOL.md`, `MACOS_REVIEW.md` and `MACOS_MENUBAR_PLAN.md`. First fix the P0 items in the review. Then implement the menu bar plan one task at a time, starting at W0. After each task, run `go test ./...` and `swift build`, report what you verified on this Mac and what you could not, and stop for my review. Follow source code over the documents when they disagree, and tell me where they differ.

*No Swift in this plan has been compiled or run.*
