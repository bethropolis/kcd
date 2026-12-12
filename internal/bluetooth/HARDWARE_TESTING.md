# macOS Bluetooth hardware tests

These checks are Darwin-only and opt-in. Set `KCD_BT_HW=1` and
`KCD_BT_HW_ADDRESS` to the phone's paired Bluetooth address. Run one test per
invocation with:

```sh
KCD_BT_HW_ADDRESS=AA:BB:CC:DD:EE:FF ./internal/bluetooth/run_hardware_test.sh TestHardwareMuxVersionCredit
```

Before each run, reset phone Bluetooth off/on, force-stop and reopen KDE
Connect, and reset Mac Bluetooth off/on. Keep the phone nearby and avoid other
processes using its RFCOMM service.

## Manual baseband-connect control

To test whether an already established baseband link changes the result, first
connect the phone from Terminal:

```sh
blueutil --connect AA:BB:CC:DD:EE:FF
blueutil --is-connected AA:BB:CC:DD:EE:FF
```

System Settings → Bluetooth can be used instead. Verify the phone reports
connected, then run the credit test within five seconds:

```sh
KCD_BT_HW_ADDRESS=AA:BB:CC:DD:EE:FF ./internal/bluetooth/run_hardware_test.sh TestHardwareMuxVersionCredit
```

Record this as the **manual-preconnect control**, separately from
`TestHardwareConnectFirst`, which calls IOBluetooth `openConnection` itself.
The test helper logs connection state immediately before `Dial`, and again
immediately after a failed `Dial`, along with start/failure timestamps and
elapsed time.

## Failed-attempt captures

For every failed hardware attempt, start the Mac log capture before the test
and save its output with the attempt timestamp:

```sh
log stream --level debug --predicate 'subsystem == "com.apple.bluetooth" OR process == "bluetoothd"' > /tmp/kcd-bluetoothd-<attempt>.log 2>&1
```

The test output includes UTC attempt, dial, and failure times so they can be
matched to phone-side captures. On Android, enable Bluetooth HCI snoop logging
in Developer options and collect an `adb bugreport`. Also retain a narrowly
scoped logcat excerpt, for example:

```sh
adb logcat --pid="$(adb shell pidof -s org.kde.kdeconnect_tp)"
```

Record the Mac log filename and phone capture time beside each attempt result.

## Test names

- `TestHardwarePassiveOpen`: receive-only observation.
- `TestHardwareMuxVersion`: phone version then our version reply.
- `TestHardwareMuxVersionCredit`: phone version, our version, credit 4096.
- `TestHardwareConnectFirst`: IOBluetooth baseband open followed by the same
  version/credit exchange. It uses the SDK-declared
  `openConnection:withPageTimeout:authenticationRequired:` overload with a nil
  target (synchronous), 16,000 HCI page-timeout slots (10 seconds), and
  authentication disabled; the call runs on the bridge's Objective-C thread.
- `TestHardwareProtocolExchange`: real mux identity exchange.
- `TestHardwarePassiveRepeat`: five receive-only opens.

## Repeat sessions and the one-exchange-per-cycle limit

`TestHardwareRepeatSessions` runs the identity exchange several times and
records the stage that fails (opt in with `KCD_BT_HW_REPEAT=1`;
`KCD_BT_HW_REPEAT_COUNT` sets the count, `KCD_BT_HW_TEARDOWN=1` adds the
proactive baseband-teardown variant). `run_recovery_ladder.sh` cycles the Mac
radio first, because a stuck IOBluetooth session clears only that way:

```sh
KCD_BT_HW_ADDRESS=AA:BB:CC:DD:EE:FF KCD_BT_HW_REPEAT_COUNT=5 ./run_recovery_ladder.sh
```

## PacketLogger / HCI capture for one failing dial

To see which layer stops answering, capture both ends of a single failing dial.

Mac (PacketLogger, from Additional Tools for Xcode):
1. Open PacketLogger, choose File → New, and enable the Apple Bluetooth
   capture (a Bluetooth HCI capture may require the Bluetooth logging profile:
   `sudo defaults write /Library/Preferences/com.apple.bluetooth logging -bool YES`
   then restart Bluetooth; revert with `-bool NO`).
2. Save the session as `/tmp/kcd-packetlogger-<attempt>.pcap` before the dial.
3. Start the failing hardware test (for example `TestHardwareConnectFirst`)
   with its UTC attempt timestamp.
4. Stop the capture after the dial returns.

Phone (Android HCI snoop):
1. Enable Developer options → "Enable Bluetooth HCI snoop log".
2. Toggle Bluetooth once, reproduce the dial, then disable it again.
3. Collect the log with `adb bugreport /tmp/bugreport.zip` and extract the
   `btsnoop_hci.log` (usually under `FS/data/misc/bluetooth/logs/` in the
   bugreport).
4. Open it next to the Mac capture in Wireshark (Bluetooth HCI BTSnoop).

Questions the captures answer: does the Mac send the L2CAP Connection Request
to PSM 1, does the phone answer it, and what are the ACL disconnect reasons
between attempts. Keep device names and addresses out of committed text.

## Hardware test rules learned from phone logs (2026-12-12)

- Exchange tests must send an identity **with a certificate** (`hardwareIdentity`).
  A certificate-less identity makes Android's `parseCertificate` throw and its
  Bluetooth server stops accepting for ~30 s.
- Keep the link open for `hardwareSettle` (3 s) after the exchange. Closing right
  after reading the phone's identity aborts its handshake with the same effect.
- Capture the phone side with `adb logcat -b all -v threadtime` and grep
  `BTLinkProvider/Server`: `Received connection`, `Received identity packet`,
  `Link Added` mean healthy; `Bluetooth Server error` means the phone loop died.
- `KCD_BT_HW_DEBUG=1` enables bridge stage logs (SDP L2CAP open, RFCOMM open) in
  test output, which attributes a hung Dial.

## Bridge lifecycle experiments (M2, 2026-12-12)

`run_bridge_lifecycle.sh <a|b|c|d|dslow|dretry|e>` builds the hardware test
binary, cycles the Mac radio, and runs one experiment. Restart KDE Connect on
the phone and wait ~45 s before each invocation. Results on the itel RS4:

| Variant | Sequence | Result |
|---|---|---|
| (a) clean exit | process A exchanges and exits cleanly, process B dials | B hangs 60 s at Dial (`ErrDialTimeout`) |
| (b) SIGKILL | process A held a live session, killed with SIGKILL, process B dials | B hangs 60 s at Dial |
| (d) clean close, immediate | Bridge opened and closed without dialing, second Bridge dials | hangs 60 s at Dial |
| (d-slow) | same, with a 15 s pause after the close | passes (7.4 s) |
| (d-retry) | (d) then re-dial on the same second Bridge, 25 s per attempt ×3 | all hang at SDP open |
| (e) wait after cancel | (d), first dial cancelled, wait 20 s, re-dial same Bridge | still hangs 60 s |

Variant (c) (proactive `closeConnection` before the first dial) was not run:
(d) shows the hang exists with no channels open at all, and earlier teardown
trials already showed `closeConnection` does not clear the state. The defect
is therefore not ACL or session-channel teardown. Two separate facts matter
for reconnect design: a cancelled never-opened SDP channel must not register
a closing wait (no closed callback ever arrives for it; it blocked every
later dial on that Bridge), and clean Bridge/process teardown leaves
`bluetoothd` state that blocks the next client's SDP L2CAP open until it
settles or the radio cycles. The real daemon reproduced the restart case
(M3): in-process reconnect after a phone Bluetooth drop worked, the first
dial after a daemon restart timed out.

## Standalone L2CAP reproducer (R2, 2026-12-12)

`docs/review/macos-bluetooth-transport/repro/l2capopen.m` is a plain
Objective-C IOBluetooth client (no kcd code): open the ACL if needed, open
L2CAP PSM 1 via `openL2CAPChannelAsync:withPSM:delegate:`, `setDelegate:`,
wait for `l2capChannelOpenComplete` (exit 0), timeout (exit 3), or setup
error (exit 2). Build and run twice as separate processes:

```sh
clang -fno-objc-arc -framework IOBluetooth -framework Foundation \
  -framework CoreFoundation -o repro l2capopen.m
./repro AA:BB:CC:DD:EE:FF 15            # first process
./repro AA:BB:CC:DD:EE:FF 15            # second process, immediately
./repro AA:BB:CC:DD:EE:FF 15 --cycle-acl  # closeConnection, settle, reopen, open
```

Results (itel RS4, one radio cycle per row, phone app restarted before each):

| Cycle | Sequence | Outcomes |
|---|---|---|
| A | proc1 `--twice`, proc2 plain, proc3 plain after 20 s | pass/pass, **timeout**, **timeout** |
| B | proc1 plain, proc2 `--cycle-acl` | pass, pass |
| C | proc1 `--twice`, proc2 `--cycle-acl`, proc3 plain | pass/pass, pass, **timeout** |
| D | proc1 plain, proc2 `--cycle-acl --acl-sleep=0`, proc3 `--cycle-acl` | pass, **timeout** (close still async, ACL never cycled), pass |

Reading: within one client connection sequential opens pass. A new process
with the ACL left up by the previous client hangs (configuration never
completes, matching the `bluetoothd` capture). Actually tearing the ACL down
and re-establishing it in the new process clears it (needs the teardown to
complete: `--acl-sleep=0` leaves `isConnected` reading 1 and never reopens).
This proves the cold-start hang is IOBluetooth/`bluetoothd` state handed off
between clients, not bridge code (delegate, purego run loop, or SDP bytes).
Whether the bridge should cycle the ACL on a fresh client's first dial is a
product decision (§11 R1); do not add it as a silent retry.
