# KCDBar incoming pairing request notifications

## Status and sequence

Implement this focused feature after SFTP issue 006 (reconnect/action) and
issue 007 (menu-bar connection icon) have been investigated, fixed where needed,
and recorded for native retest. Read `AGENTS.md`,
`handoff.md`, and `bridge.md` first, then inspect current open reports in
`docs/features/issues/` and the KCDBar implementation reports. The current
in-panel pairing controls must remain available.

After implementation, create
`docs/review/kcdbar-pairing-request-notifications/IMPLEMENTATION.md` with actual
behavior, files changed, Linux-capable checks, permissions, and native Mac
checks still needed.

## Goal

When a phone sends an **incoming pairing request** to the Mac, show a native
macOS notification containing the device name and verification code, with
**Accept** and **Deny** actions. The user currently has to open KCDBar, navigate
to Other Devices, and accept the request there. The notification should make
the pending request actionable without requiring that navigation.

This feature is only for incoming `PAIR_REQUESTED_BY_PEER` requests. Do not show
Accept/Deny for the Mac's outgoing request (`PAIR_REQUESTED`), an already paired
device, or a stale/expired request.

## Existing architecture to reuse

- `DeviceStoreReducer` receives `pair.requested`, sets incoming devices to
  `PAIR_REQUESTED_BY_PEER`, and stores `verificationKey` and device name.
- `KCDPanelStateResolver` and `PanelView` already expose in-panel Refuse and
  Accept controls plus the verification code.
- `PairingController.accept(deviceID:)` calls the real `IPCClient.pair` method
  and updates the store on success. `refuse(deviceID:)` calls the real pair
  rejection route and updates state on success.
- `NotificationController` configures `UNUserNotificationCenter`, receives
  notification events, and handles native notification action responses.
- `pair.requested`, `pair.accepted`, and `pair.rejected` are already event types.

Inspect current source before editing. Reuse the real `PairingController` and
IPC route; do not create a second pairing implementation or auto-accept.

## Notification content and actions

- Show a concise title such as **Pairing request** and the actual phone/device
  name.
- Include the actual verification key exactly as supplied by the event. Use
  clear copy such as “Compare this code on both devices before accepting.” Do
  not fabricate or reformat the code in a way that changes its digits/grouping.
- Add native notification actions **Accept** and **Deny**. The default tap may
  open KCDBar so the user can inspect the full pairing state/code.
- Accept calls the existing real `PairingController.accept(deviceID:)` path;
  Deny calls `PairingController.refuse(deviceID:)`. Never mark the device paired
  locally before IPC succeeds. Display or retain a useful failure state if the
  request can no longer be completed.
- Keep the existing in-panel Accept/Refuse controls and their confirmation
  behavior working.
- Respect the user's macOS notification authorization and current notification
  center settings. Do not repeatedly prompt after permission is denied.
- Avoid putting credentials or unrelated device data into logs. The
  verification code is intentionally visible in the user-facing notification;
  do not expose more pairing data than needed.

## Stale and duplicate request handling

- Use a stable notification identifier scoped to the device and pairing request
  (at minimum the device ID). Repeated `pair.requested` events for the same
  pending request should update/replace one notification, not stack duplicates.
- Store enough action context to identify the device and request code safely.
  Before Accept/Deny, verify the current store still has that device in
  `PAIR_REQUESTED_BY_PEER` and that the notification belongs to the current
  request. If the state/code changed, do not apply an old action to a newer
  request; refresh/dismiss the stale notification and surface current state.
- Remove the delivered request notification when the device is accepted,
  rejected/denied, removed, or the pending request expires/is canceled. Inspect
  which events currently signal timeout and disconnect; do not invent an expiry
  event. If only state refresh indicates staleness, use that actual state.
- Prevent duplicate acceptance/rejection when the user acts in Notification
  Center while also using the in-panel controls. Reuse the pairing controller's
  busy-device guard or make the existing API reliably idempotent.
- Keep the request associated with the correct device when multiple devices
  request pairing at once.

## Visual and accessibility requirements

- Use native macOS notification style and compact text; do not redesign the
  KCDBar panel or its existing pairing section.
- Ensure the device name, verification digits, and Accept/Deny actions are
  accessible to VoiceOver and readable at the system's configured text size.
- Never use notification appearance as proof of pairing success; rely on the
  actual `pair.accepted` event/IPC result.

## Acceptance and tests

### Automated / Linux-capable

- Add/update state/model tests for incoming versus outgoing pairing events,
  multiple devices, duplicate request updates, code changes, accepted/rejected
  cleanup, and stale action rejection where testable without UserNotifications.
- Test that Accept and Deny route to the existing real IPC/pairing actions and
  that local paired state changes only after the operation succeeds.
- Ensure a duplicate notification action cannot issue two competing requests.
- Run every Swift test/build target supported in the Linux environment. If
  macOS frameworks prevent compilation, report that limitation accurately and
  still run platform-independent tests. If daemon/IPC code changes, run the
  applicable Go tests/checks too.

### Native macOS / phone checks

1. Grant KCDBar notification permission and send an incoming pair request from a
   phone. Confirm one notification appears with the correct device name and
   verification key, plus Accept and Deny.
2. Compare the notification code with the phone's code; accept from Notification
   Center. Confirm successful pairing and notification removal/update.
3. Send a second incoming request and deny from Notification Center. Confirm the
   phone remains unpaired and no false success is shown.
4. Try the default notification tap and confirm KCDBar opens to the existing
   in-panel pairing UI with the same code.
5. Exercise stale actions: let a request be accepted, denied, expire, or be
   replaced with a new code before tapping the old notification. Confirm the old
   action cannot accept/reject a different request.
6. Send simultaneous requests from two devices. Confirm separate notifications
   and correct per-device actions/codes.
7. Deny notification permission and confirm in-panel pairing still works with
   no repeated permission prompts.
8. Confirm the connected/discovery menu-bar icon updates after successful pair
   and deny, and no unrelated panel areas change.

## Scope restrictions

Do not redesign the whole notification center or unrelated KCDBar sections.
This feature adds only incoming pairing-request notifications and the minimum
state/action support. Preserve existing remote app notifications, reply,
dismiss, source actions, media, SFTP, and device-list behavior.
