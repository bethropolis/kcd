# Problem statement: intermittent RFCOMM receive callback on macOS

Date: 2026-12-09
Area: `internal/bluetooth/macbridge` and Android KDE Connect RFCOMM behavior

## Current problem

On macOS 27.2.1 arm64, the production daemon can complete SDP and open the
phone's KDE Connect RFCOMM channel, and outbound writes complete. However, the
latest production and standalone-probe attempts both received no RFCOMM data
callback, so the daemon cannot read the peer identity and `connect --bluetooth`
times out.

## Verified evidence

- The daemon now pumps IOBluetooth callbacks on the process main CFRunLoop.
- In repeated daemon attempts, `cbSDPComplete` returned status 0 and resolved
  channel 4; `cbOpenComplete` returned status 0. Both reported
  `main_run_loop=true`.
- Delegate type encodings match the native signatures, including data
  `v@:@^vQ` and write completion `v@:@^vi`.
- A 64 KiB per-channel early-data buffer is implemented for bytes that arrive
  before the open-complete handler registers its sink. Latest attempts did not
  trigger that buffer.
- The raw hardware test wrote `KCD-BT-PROBE\n`; `cbWriteComplete` fired, but its
  10-second read timed out with no `cbChannelData`.
- The standalone Appendix A probe then opened RFCOMM (`openComplete status=0`)
  and wrote the same 13-byte payload (`writeAsync ret=0x0`), but also got no
  data callback before a 15-second run-loop timeout.
- An earlier standalone probe did receive a 23-byte KDE Connect mux preamble
  after opening channel 4 and writing. That success has not been reproduced.
- The latest protocol-valid test force-stopped and reopened KDE Connect,
  confirmed its main activity was resumed, and confirmed Android Bluetooth was
  `ON` with its package `BackgroundService` running.
- The protocol-valid test opened the channel and sent two mux setup frames
  (write completions fired), but no `cbChannelData` arrived. The identity write
  timed out waiting for peer-granted mux channel credit, so the identity packet
  itself was not transmitted.
- Filtered Android logs showed service startup/network-change and
  `ClientRunnable` scanning, but no server or `ConnectionMultiplexer` activity
  during the dial. This suggests the Android side did not begin a mux response,
  but the available log filters may not cover the server's actual tags.
- An earlier standalone probe received a 23-byte mux preamble; the latest
  standalone run did not. The cause of that difference is still unknown.

## What needs investigation

Please review the current production bridge, the protocol-valid test at
`internal/bluetooth/hardware_protocol_darwin_test.go`, and the throwaway probe
in `docs/review/macos-bluetooth-transport/IMPLEMENTATION.md` Appendix A. Explain
why SDP/open succeeds but the current phone session sends no mux version/credit
frames, while an earlier standalone probe received a mux preamble.

In particular:

1. The protocol-valid mux test does not reach the identity send because the
   first app-channel write waits for peer credit. What exact mux frames should
   Android send on RFCOMM open, and what should happen before peer credit
   arrives?
2. Do the probe and production channel differ in delegate ownership, when or
   where the delegate is attached, channel lifetime, run-loop mode/thread, or
   timing of the first write?
3. Which Android log tags or service diagnostics would prove the Bluetooth
   RFCOMM listener accepted the connection and wrote mux frames? The current
   filtered logs showed service startup/scanning but no server/mux activity.
4. Could a stale server socket explain the difference from the earlier probe,
   and what minimal reset/retry sequence would distinguish that from a
   macOS-side receive callback issue?

Avoid assuming this is a production-only delegate bug: the latest standalone
probe also failed to receive data. Also note the identity packet was never
transmitted because the mux writer lacked peer credit. Do not propose broad
dial changes until the expected Android mux handshake and discrepancy with the
earlier successful probe are explained.

## Desired result

Identify the next discriminating experiment and any evidence-backed code fix so
`connect --bluetooth` receives the peer identity and completes the KDE Connect
handshake over RFCOMM. Do not claim success until the handshake completes.
