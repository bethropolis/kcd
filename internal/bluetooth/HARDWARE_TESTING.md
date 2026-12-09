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
