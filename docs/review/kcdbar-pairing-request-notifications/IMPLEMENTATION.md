# KCDBar incoming pairing request notifications — implementation

Feature brief: [`docs/feature/kcdbar-pairing-request-notifications.md`](../../feature/kcdbar-pairing-request-notifications.md)

Status: implemented in source. The Linux container has no Swift toolchain, so
KCDBar and its tests could not be compiled or executed here. No native macOS
Notification Center or phone test was run.

## Implemented behavior

### Incoming requests only

`KCDPairingNotificationPolicy.pending(in:)` selects devices that are connected
and in `PAIR_REQUESTED_BY_PEER`. It does not notify for the Mac's outgoing
`PAIR_REQUESTED` state, accepted/rejected devices, or offline pending devices.

The controller reconciles after every `DeviceStore` state commit. That covers:

- the initial `state.snapshot` (a request that arrived before the app opened);
- duplicate `pair.requested` events for the same device/request;
- a changed verification code or device name;
- accept/reject/timeout/cancel, disconnect, and device removal.

### Notification content and actions

Each request uses the stable identifier `kcd.pairing.<deviceId>`, so duplicate
updates replace rather than stack. The native notification contains:

- title **Pairing request**;
- subtitle with the actual device name;
- body with the verification code exactly as supplied, or a fallback telling
  the user to open KCDBar when no code was supplied (no digits are invented);
- native **Accept** and **Deny** actions in a dedicated category;
- a default tap that opens the existing KCDBar panel.

The verification code and device ID are stored in the notification's
`userInfo`; no other pairing data or credentials are added.

### Real pairing path and stale-action protection

Accept and Deny call the existing `PairingController.accept` / `refuse` paths,
which use the real `IPCClient.pair` route. The store is updated only after IPC
success; the notification never claims pairing success.

Before acting, the controller verifies that the device is still connected in
`PAIR_REQUESTED_BY_PEER` and that the current verification code matches the one
in the notification. A stale action is discarded and the delivered notification
is removed. `PairingController`'s existing `busyDeviceID` guard prevents a
duplicate notification action and in-panel control from issuing competing
requests.

A notification action can launch the app cold. The controller waits up to 3 s
for the initial snapshot (`DeviceStore.hasReceivedSnapshot`) before deciding
that the request is stale; acting on an empty store would otherwise reject a
valid request.

### Permissions and accessibility

The existing notification authorization path is reused. `ensureAuthorized`
requests permission only when the status is undecided; once denied, later
attempts see the denied status and do not prompt again. Native notification
text and actions provide the device name, exact digits, and Accept/Deny labels
to VoiceOver and system text-size settings. The in-panel controls are unchanged.

## Files changed

KCDKit:

- `macos/KCDBar/Sources/KCDKit/PairingNotificationPresentation.swift` (new) —
  pure pending-request selection, stable identifier, content, exact-code body,
  current/stale action validation, and action identifiers.
- `macos/KCDBar/Sources/KCDKit/DeviceStore.swift` — exposes
  `hasReceivedSnapshot` for cold-start action handling.
- `macos/KCDBar/Tests/KCDKitTests/PairingNotificationPresentationTests.swift`
  (new) — incoming/outgoing, offline, multi-device, changed-code, terminal
  states, and missing-code fallback.

KCDBar:

- `macos/KCDBar/Sources/KCDBar/Services/NotificationController.swift` — pairing
  category/actions, reconcile/post/remove, stale-action checks, default-tap
  panel opening, cold-start snapshot wait, and shared authorization helper.
- `macos/KCDBar/Sources/KCDBar/Services/PairingController.swift` — optional
  completion on accept/refuse so notification actions can report completion
  without marking a failed request successful; busy guard remains.
- `macos/KCDBar/Sources/KCDBar/KCDBarApp.swift` — passes the pairing controller
  to the notification controller, reconciles on state commits, and connects the
  default-tap action to the existing panel.
- `macos/KCDBar/Sources/KCDBar/Views/PanelView.swift` — preview construction
  updated for the shared pairing controller; panel UI itself is unchanged.

Docs:

- `docs/review/kcdbar-pairing-request-notifications/IMPLEMENTATION.md`
- `docs/MACOS_TESTING.md`
- `handoff.md`, `bridge.md`

## Checks

Go is untouched by this feature, but the SFTP clarification in the same working
tree changed Go code. Results are recorded in the companion SFTP sections and
below.

| Check | Result |
|---|---|
| `gofmt -l ./cmd ./internal ./pkg` | no output |
| `go vet ./...` | pass |
| `go build ./...` | pass |
| `go test -count=1 ./internal/plugins/sftp ./internal/ipc ./internal/daemon` | pass |
| `CGO_ENABLED=0 go test -count=1 ./...` | pass |
| Darwin arm64 cross-build, SFTP/IPC test compilation | pass |
| `git diff --check` | pass |
| `CGO_ENABLED=1 go test -race` | not run: no C compiler in the container |
| Swift/KCDBar build and `swift test` | not run: no Swift toolchain in the Linux container |
| Native Notification Center/phone checks | not run: requires macOS permission and a phone |

The pure KCDKit pairing tests and the Swift card wiring are written but
unexecuted here. The action handoff itself is deliberately thin: the delegate
validates the current store state and calls the existing `PairingController`
methods, which the panel already uses.

## Remaining native macOS / phone checks

1. Grant notification permission, send an incoming request, and confirm one
   notification with the correct device name, exact code, Accept, and Deny.
2. Compare the notification code with the phone, accept from Notification
   Center, and confirm real pairing plus notification removal.
3. Send another request and deny from Notification Center; the phone must remain
   unpaired and no success may be shown.
4. Tap the notification body; confirm KCDBar opens on the existing in-panel
   pairing controls with the same code.
5. Accept/deny/expire/replace the code before tapping an old notification;
   confirm the old action cannot affect the newer request.
6. Request pairing from two devices; confirm separate notifications and
   per-device codes/actions.
7. Deny notification permission; confirm in-panel pairing still works and the
   permission prompt does not repeat.
8. Confirm the connected/discovery menu-bar icon updates after accept/deny and
   unrelated panel areas are unchanged.

No extra macOS permission is expected beyond Notification Center authorization.
