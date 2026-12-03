# kcd bug hunt: handoff for Codex

Scope: `macos/KCDBar/` (macOS menu-bar app) and `desktop-integration/waybar/`.
Not reviewed: the Go daemon under `internal/` and `cmd/`.

All findings come from static reading. Nothing was compiled or run. Where a
cause is inferred rather than proven, it is marked **(inferred)**. Verify before
and after each fix. Keep changes minimal and add or adjust tests in
`macos/KCDBar/Tests/KCDKitTests/` where the logic lives in `KCDKit`.

---

## 0. Top issue: the menu bar item / panel does not open on macOS

Symptom: clicking the KCDBar status item does nothing (or the panel flashes and
vanishes).

### Step 1: reproduce and gather facts first

1. Build the real bundle: `macos/KCDBar/scripts/build-app.sh`, then
   `open dist/KCDBar.app`. Do NOT test with `swift run` (see cause C).
2. Check whether the icon appears at all in the menu bar.
   - Icon missing: cause C (crash on launch) or cause B (status item view not shown).
   - Icon present but click does nothing or flashes: cause A or B.
3. Add temporary logging (`os_log` / `NSLog`) in `togglePanel()`, `showPanel()`,
   `closePanel()` and at the `guard let view = statusItem.view` line. Look at
   the order of calls on one physical click. Two calls (`show` then `close`)
   confirms cause A.
4. Check Console.app for crash reports on launch (cause C).

### Cause A (most likely, inferred): one click triggers `togglePanel()` twice

File: `macos/KCDBar/Sources/KCDBar/KCDBarApp.swift`,
`KCDBarAppDelegate.applicationDidFinishLaunching`.

Two click paths exist on the same status item:

- `KCDStatusDropView.mouseDown` calls `onClick`.
- An `NSClickGestureRecognizer` is attached to `iconHost` (an `NSHostingView`
  covering the whole status view) and calls `KCDStatusDropView.handleClickGesture`,
  which also calls `onClick`.

Both end in `togglePanel()`. If both fire for one click, the panel opens and
then closes immediately.

Fix:

- Make the hosting view transparent to hit-testing and remove the gesture
  recognizer, so only `mouseDown` on `KCDStatusDropView` handles clicks:
  ```swift
  final class PassthroughHostingView<Content: View>: NSHostingView<Content> {
      override func hitTest(_ point: NSPoint) -> NSView? { nil }
  }
  ```
  Use `PassthroughHostingView(rootView: KCDStatusIcon(model: model))`.
- Delete the `addGestureRecognizer(NSClickGestureRecognizer ...)` line and the
  `handleClickGesture` method.
- Confirm drag-and-drop onto the status item still works (the drop view stays
  registered for `.fileURL`).

### Cause B (inferred): `NSStatusItem.view` is deprecated and `showPanel()` exits silently

Same file. `showPanel()`, `resizePanel(to:)` and `panelFrame` all rely on
`statusItem.view` and `statusItem.view?.window`. In `showPanel()`:

```swift
guard let view = statusItem.view else { return }
```

returns with no log and no panel if the view is nil. Custom status item views
have been deprecated since macOS 10.14 and are fragile on recent macOS.

Fix (preferred): move to `statusItem.button`.

- `statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)`
- Set `button.image` / `button.title` (battery text) from `deviceStore.presentation`
  and update it when the state changes (use `withObservationTracking` or a
  Combine sink; the current SwiftUI-in-NSHostingView icon will not be needed).
- `button.target = self; button.action = #selector(togglePanel)`;
  `button.sendAction(on: [.leftMouseUp])`.
- For file drops, add a transparent `KCDStatusDropView` as a subview of the
  button, filling its bounds, with `hitTest` returning nil. Test that drops still
  reach it; if not, register the button's window-level drag types another way.
- Compute the anchor rect from `button.window?.convertToScreen(button.convert(button.bounds, to: nil))`.
- Replace every `guard let view = statusItem.view else { return }` with a guard
  that logs why it returned.

If cause A is confirmed and the app works after that fix alone, still do B as a
robustness change, but treat it as a separate commit.

### Cause C: crash or no icon when launched without an app bundle

File: `macos/KCDBar/Sources/KCDBar/Services/NotificationController.swift`.

`private let center = UNUserNotificationCenter.current()` runs during
`KCDBarModel.init()`, which is called at the top of
`applicationDidFinishLaunching`, before the status item is created.
`UNUserNotificationCenter.current()` throws when the process has no bundle
(for example `swift run` or running the raw binary). Result: crash on launch,
so the menu bar item never appears. `LSUIElement` in `Info.plist` also only
applies to the bundle.

Fix:

- Create the status item and panel BEFORE constructing anything that touches
  `UNUserNotificationCenter`.
- Make `NotificationController` resolve `center` lazily and skip notification
  setup when `Bundle.main.bundleIdentifier == nil`.
- Document in `macos/KCDBar/` (a short README or comment in `build-app.sh`)
  that the app must be run from the built `.app`.

### Cause D (side effect once the panel opens): panel state flickers to "kcd is stopped"

See bug 2 below. It does not stop the panel opening, but it makes the panel
look broken right after it opens.

### Acceptance criteria for section 0

- From the built `.app`, clicking the icon opens the panel; clicking again or
  clicking elsewhere or pressing Esc closes it. Verified on a single click, no flash.
- Dropping a file on the icon with a connected phone still sends it.
- Launching the raw binary does not crash before the icon appears.

---

## 1. IPC client hangs forever when the socket is missing

File: `macos/KCDBar/Sources/KCDKit/IPCClient.swift`, `NWConnectionIO.start`.

`stateUpdateHandler` handles `.ready`, `.failed` and `.cancelled` but not
`.waiting`. A Unix socket that does not exist puts `NWConnection` into
`.waiting` (it does not fail), so `openConnection()` never returns, `hello()`
never returns, and the cached `commandSetup` task stays stuck. Starting the
daemon from the panel does not recover the UI until the app is restarted.

Fix:

```swift
case .waiting(let error):
    connection.stateUpdateHandler = nil
    connection.cancel()
    continuation.resume(throwing: error)
```

Make sure the continuation can never be resumed twice (the `.cancelled` case
fires after `cancel()`; the handler is nil by then, but verify). Add a test
using a socket path that does not exist and assert `hello()` throws promptly
instead of hanging (use a timeout).

## 2. Media watch overwrites the global daemon-connection state

Files: `macos/KCDBar/Sources/KCDKit/DeviceStore.swift` (`startMediaWatch`,
`apply`), `IPCClient.swift` (`runWatch`).

`runWatch` always yields `.connection(.reconnecting)` first, then
`.capabilities`, then `.connection(.connected)`. `startMediaWatch` runs a second
`runWatch` and feeds every item into the same `apply`, so each time the panel
opens (with a connected phone) `daemonConnected` flips to false until the second
connection acks. The panel and icon briefly show "stopped". If the media watch
fails and retries, the same thing happens while the main watch is healthy.

Fix: in the `startMediaWatch` loop, only forward `.event` items. Skip
`.connection` and `.capabilities`. Add a `DeviceStoreTests` case that feeds a
media-watch-style sequence and asserts `daemonConnected` does not change.

## 3. Clicking a macOS notification runs the phone's first action

File: `macos/KCDBar/Sources/KCDBar/Services/NotificationController.swift`,
`userNotificationCenter(_:didReceive:)`.

For `UNNotificationDefaultActionIdentifier` it sends
`notificationAction(... action: item.actions.first)`. A plain click on the
banner can therefore trigger "Delete", "Archive" or "Mark as read" on the phone.

Fix: for the default action, do nothing destructive. Either just open/focus the
panel, or do nothing. Only run `notificationAction` for explicitly chosen
actions. Also guard against the notification no longer being in the store.

## 4. Send File and the pairing confirm dialog are likely broken in the panel

Files: `PanelView.swift` (`.fileImporter`, `.confirmationDialog`),
`KCDBarApp.swift` (`installClickMonitors`).

- Both are sheet-style presentations hosted in a borderless, non-activating
  `NSPanel`. They may not present reliably.
- The local click monitor closes the panel on any left/right mouse-down that is
  outside the panel frame and not in the status view's window. Clicks inside the
  open file chooser or dialog window match that and call `closePanel()`, which
  hides the host window out from under the presentation.

Fix: suppress outside-click dismissal while a modal presentation is active
(expose an `isModalPresented` flag from the view to the app delegate), or present
the file chooser with `NSOpenPanel` directly and activate the app first
(`NSApp.activate(ignoringOtherApps: true)`). Test Send File end to end.

## 5. Multi-device inconsistency (icon vs panel vs drop target)

- `DeviceStoreReducer.presentation(for:)` and `KCDPanelStateResolver.resolve`
  use the first PAIRED device by name, connected or not.
- `PanelView.primaryDevice` and `KCDBarModel.dropTargetDevice` prefer a
  connected device.

With two paired phones where the alphabetically first is offline, the icon and
resolved state say offline while the panel and drop target use the other phone.

Fix: one shared selector in `KCDKit` (prefer a connected paired device, then
fall back by name/id). Use it in `presentation`, `resolve`, `PanelView` and
`dropTargetDevice`. Add tests in `DeviceStoreTests.swift`.

## 6. `DaemonControl.installation` never refreshes

File: `macos/KCDBar/Sources/KCDBar/Services/DaemonControl.swift`.

`installation` is computed once in `init`. If the user installs kcd or its
LaunchAgent while the app is running, the panel stays on "not installed" until
restart. Add a `refreshInstallation()` called when the panel opens (in
`panelDidShow`) and before `start()`.

## 7. Resource leak on failed hello

File: `IPCClient.swift`, `establishCommandSession`.

`commandConnection` and `commandReader` are set before the hello succeeds. If
the hello response is not ok or fails to decode, the connection and reader task
stay alive and are overwritten on the next attempt. On failure: cancel the
connection and reader, and clear `commandConnection`.

## 8. `stream.gap` is ignored

Files: `DeviceStore.swift` (reducer `default: break`), `IPCClient.swift`.

After a gap in the event stream the local state can be stale. On `.streamGap`,
force a resync (reconnect the watch with `since: 0`, or request a snapshot).
Confirm with the daemon docs (`docs/IPC_PROTOCOL.md`) what the correct recovery
is before implementing.

## 9. Minor

- `PanelView` has a default argument
  `QuickActionsController(client: IPCClient(), deviceStore: DeviceStore())`.
  Remove the default and pass it explicitly (it constructs a real client).
- `KCDBarAppDelegate.isPanelOpen` duplicates `KCDBarModel.isPanelOpen`. Pick one
  source of truth.
- The status item has a fixed width of 44, which clips icon plus "100%". Use
  variable length after moving to `button`.
- `NSApp.sendAction(Selector(("showSettingsWindow:")), ...)` from an accessory
  app usually needs `NSApp.activate(ignoringOtherApps: true)` first, and the
  panel should close.
- `NotificationController.handle` and `DeviceStore` both process notification
  events. Confirm there is no double-posting when the same notification updates.

---

## 10. Waybar integration (`desktop-integration/waybar/`)

Only relevant if you use Waybar on Linux.

1. **No initial state.** `scripts/kcd-waybar.sh` only learns connected state from
   events, so an already-connected phone shows the disconnected icon until a
   battery event arrives. Check whether the daemon sends `state.snapshot` on
   `watch` (see `docs/IPC_PROTOCOL.md` and `internal/ipc/server_watch.go`) and
   handle it, or query `kcd devices --json` once at startup.
2. **State is global, not per device.** Any device's `device.disconnected` marks
   the module disconnected, and battery events from different devices overwrite
   each other. Track state per `deviceId` and show the connected device.
3. **`nc` half-close.** `nc -U "$SOCKET" <<< "$PAYLOAD"` sends EOF on stdin at
   once. OpenBSD `nc` keeps reading, but ncat or traditional `nc` may close the
   stream. Use:
   `{ printf '%s\n' "$PAYLOAD"; sleep infinity; } | nc -U "$SOCKET"`
   (or `socat` with `ignoreeof`), and make sure the child is killed on exit.
4. **Wrong comment and setting.** `config-kcd-snippet.jsonc` says
   `restart-interval` must be 0 or Waybar kills the connection. It only controls
   restart after the script exits. Remove that setting and fix the comment.
5. **CSS.** `style-kcd.css` uses `animation: kcd-pulse` and `kcd-blink` but never
   defines `@keyframes`. `step-start` and `alpha(currentColor, ...)` may not parse
   in GTK3. A CSS parse error can break the whole Waybar style. Define keyframes
   using GTK3-supported properties (`animation-name`, `animation-duration`, etc.),
   and replace `alpha(currentColor, ...)` with an explicit color or `opacity`.
   The `.kcd-error` class is defined but never emitted by the script.
6. **Redundant output.** While the daemon is down the script re-renders the same
   JSON every second. Only print when the output changes.
7. Verify the `on-click` command's JSON field name against real
   `kcd devices --json` output (the snippet assumes `.id`).

---

## 11. Repo hygiene

`codegrab-output.md` is committed and includes itself recursively (about 166k
lines, three copies of the project). Remove it from the repo and add it to
`.gitignore`. Exclude it from any code-export tool.

---

## Suggested order

1. Section 0 (cause A, then C, then B). Re-test after each.
2. Bug 1 (IPC `.waiting`) and bug 2 (media watch state). Both are small and
   high impact.
3. Bugs 3 and 4 (notification click, dialogs).
4. Bugs 5 to 8.
5. Waybar items and hygiene.

## Definition of done

- `swift build` and `swift test` pass in `macos/KCDBar/`.
- New or updated tests cover bugs 1, 2 and 5.
- Manual check from the built `.app`: panel opens and closes on click, Esc and
  outside-click; Start button reconnects after the daemon starts; media
  controls do not flash "kcd is stopped"; Send File works.
