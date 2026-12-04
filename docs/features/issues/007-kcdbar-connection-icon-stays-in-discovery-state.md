# Issue 007: KCDBar connection icon stays in discovery state after connection

Status: open  
Priority: medium  
Area: KCDBar menu-bar connection presentation

## User-observed behavior

While the phone is disconnected and discovery is active, the menu-bar icon
shows the discovery state. After the phone connects, the icon did not visibly
update to the connected state. The user observed this during the SFTP
disconnect/reconnect test; there is no evidence yet that SFTP caused it.

## Investigation plan

1. Confirm KCDBar was rebuilt from the current source and identify the paired
   device/state used for the test.
2. Trace incoming device connection and disconnection events through the IPC
   watch, `DeviceStoreReducer`, derived menu-bar presentation, and status-item
   rendering. Record sanitized event type and device state only.
3. Check whether a pending pair-request indicator is taking precedence over a
   connected-device indicator, whether event ordering leaves stale state, and
   whether the status item updates when the derived presentation changes.
4. Fix the underlying state propagation/render update. Preserve the intended
   discovery and incoming-pair-request icons, and keep behavior correct with
   multiple devices (including one connected while another is discovering or
   awaiting pairing).
5. Add deterministic reducer/presentation tests for discovery → connected,
   connected → disconnected, and mixed multi-device states.

## Acceptance checks

- The icon changes from discovery to connected after a paired device connects.
- Disconnect returns to the appropriate discovery/disconnected presentation.
- A pending incoming pair request is represented correctly without masking a
  connected paired device unexpectedly.
- Multi-device state is deterministic and reflects actual connection/pairing
  state.
- Linux-capable model tests pass; native status-item appearance is verified on
  macOS and reported separately.

## Verification boundary

The reported symptom requires a native macOS retest. Keep this issue open until
the user confirms the connected icon changes on the rebuilt app.

## Resolution (code change, native verification pending)

Two propagation problems were found in the derivation path:

1. **One-shot Observation was the only status-item refresh path.**
   `KCDBarAppDelegate.observeDevicePresentation` armed a single
   `withObservationTracking` pass and re-armed inside a dispatch. SwiftUI's
   panel could still refresh on open, but the status item had no independent
   subscription to `DeviceStore.state`, so a missed or late re-arm left the
   menu-bar glyph at its previous (offline/discovery) appearance.
2. **A pending pair request masked a connected paired device.** Presentation
   returned `iphone.radiowaves.left.and.right` whenever any device was in
   `PAIR_REQUESTED` or `PAIR_REQUESTED_BY_PEER`, even if another device was
   paired and connected. Android can re-send a pair request during reconnect,
   which makes the discovery glyph look stuck after a successful connection.

### Code changes

- `DeviceStore` now publishes `onStateChange` after every state commit, and
  `KCDBarModel` forwards it to `objectWillChange`. The status item and panel
  refresh from actual committed state, not a single re-armed observation.
- `DeviceStoreReducer.presentation` now shows the connected paired presentation
  first, including battery and playback state. The discovery glyph is used only
  when no paired device is connected; pairing requests remain visible in the
  panel. A lone incoming request still shows the discovery glyph.
- Tests cover discovery -> connected presentation, a pending incoming/outgoing
  request alongside a connected paired device, and the new store callback.

Checks run are the same Linux/Darwin cross-build set as issue 006; KCDBar was
not compiled or run here (no Swift toolchain). The issue stays open until the
user confirms the menu-bar icon changes from discovery/offline to connected on
the rebuilt app and remains correct across disconnect/reconnect.
