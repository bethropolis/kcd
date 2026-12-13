# Bluetooth on macOS

Experimental, opt-in (`[bluetooth] enabled = true`), and **outgoing-only**:
the daemon dials the phone over IOBluetooth, but phone-initiated RFCOMM is
not accepted, because incoming SDP publication stays disabled until the
bond-before-data ordering is proven on native hardware. Android is the only
tested peer platform. The backend has been validated outgoing against one
Android phone (own SDP over L2CAP, mux handshake, in-process reconnect,
daemon restart); broader device coverage is still pending. Keep LAN enabled
as the fallback.

This page distils the hardware notes from PR #70 by Fauzan Said Awadh
(@faw7an), adapted during the `dev/cherry` migration. Dated per-run logs
from the original notes are deliberately not carried here.

## Two trust steps

Bluetooth needs both of these, and they are separate:

1. **OS bond** — pair and trust the phone in the host's Bluetooth settings
   (System Settings → Bluetooth on macOS, `bluetoothctl` on Linux). kcd
   never creates or removes this bond. It encrypts the link and lets RFCOMM
   open.
2. **KCD pairing** — `kcd pair --bluetooth <mac>` connects over the bond,
   then exchanges identities and pins certificate fingerprints in
   `devices.json`.

Removing the OS bond breaks the transport even when kcd still lists the
phone as paired; unpairing in kcd leaves the OS bond in place. List the OS
bonds (on demand; kcd never scans) with:

```bash
kcd devices --os-bonds            # needs [bluetooth] enabled = true + restart
kcd devices --os-bonds --json
```

## Permission belongs to the calling process

macOS grants Bluetooth permission (TCC) to the process that calls
IOBluetooth — the daemon, not the CLI or a client. The shipped LaunchAgent
(`packaging/io.github.bethropolis.kcd.plist`) is a bare launchd job and
cannot carry `Info.plist` usage strings; whether it can hold the grant is
unverified. A `kcd daemon` started from Terminal is a different process
identity and may need its own grant under **System Settings → Privacy &
Security → Bluetooth**. A denial is logged and LAN startup continues.

Because of this split, `kcd doctor` on macOS reports controller power only
and does not list bonded devices — it must not trigger a permission prompt
attributed to the short-lived doctor process. The daemon-owned
`bluetooth_status` snapshot behind `kcd devices --os-bonds` lists devices in
the daemon's own context.

## Behaviour notes

- **Inherited ACL link refresh.** Before the first dial of each daemon
  start to a device whose link another client left open, the bridge closes
  that link and opens its own (once per availability generation; skipped
  after a controller power cycle, when no inherited link can exist). This
  also drops that phone's other Bluetooth profiles once.
- **Power transitions.** Controller power off/on is handled in-process via
  host-controller notifications: pending dials fail with
  `ErrNotPowerOn` and reconnects resume on power-on. Sleep/wake recovery
  has no verified source wired yet.
- **Registration failure keeps the manager.** When profile registration
  fails, the manager and its owner watcher stay alive, so a later
  service/owner return can resume paired reconnects without a daemon
  restart.
- **No TLS, no SFTP.** Like the Linux transport, macOS Bluetooth relies on
  the OS bond encryption plus kcd's certificate pinning, has no TLS, and
  does not support SFTP over RFCOMM.

## Hardware tests

The real-hardware tests under `internal/bluetooth/` and
`internal/bluetooth/macbridge/` are env-gated and never run in CI:

```bash
KCD_BT_HW=1 KCD_BT_HW_ADDRESS=AA:BB:CC:DD:EE:FF \
  ./internal/bluetooth/run_hardware_test.sh TestHardwareProtocolExchange
```

They need a bonded Android peer running KDE Connect with Bluetooth enabled,
and long-running variants exist for repeat-session and lifecycle checks.
Set `KCD_BT_HW_DEBUG=1` in the test environment for extra diagnostics from
the test harness itself. Unit suites stay deterministic: on macOS CI the
hardware tests compile and skip, and everywhere else the fake-bridge and
policy tests cover behaviour without hardware.
