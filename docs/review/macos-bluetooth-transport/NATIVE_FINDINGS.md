# Native macOS Bluetooth findings — 2026-12-08

## Environment and build

- macOS 27.2.1 (26B131), arm64; Go 1.27.4.
- Working tree based on `5b4422d109bd55cf99818214d02a5569f92660da`.
- Daemon built with `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64` as `/tmp/kcd-native`.
- The daemon was launched from a terminal. The binary was ad-hoc signed and had
  no embedded `Info.plist`.

## Results

1. The opt-in native `TestHardwareBridge` passed. It enumerated paired devices,
   resolved SDP, opened RFCOMM, and closed the connection. All delegate encodings
   were logged; write completion was `v@:@^vi`. SDP and open callbacks fired on
   the reported main run loop.
2. Before hosting the main run loop for the daemon, manual dial timed out at SDP
   without any callback trampoline log.
3. With the daemon main-loop host enabled, the same manual dial received
   `cbSDPComplete` on the main run loop (`status=0`), resolved RFCOMM channel 4,
   and received `cbOpenComplete` (`status=0`). This is direct native evidence
   that the daemon's former background run loop was the SDP/open callback
   blocker.
4. The KCD handshake still failed after RFCOMM opened. Write-completion
   callbacks fired, but at that time the log did not distinguish mux setup
   frames from the application identity write. The client ended with
   `failed to read peer identity: ... bluetooth: read timeout`; no device ID was
   returned and the channel closed.
5. Ctrl-C shut down the daemon cleanly after the failed connect.
6. A final rebuilt daemon run reproduced the same main-loop SDP/open success
   and post-open identity-read timeout. It also confirmed the callbacks remain
   on the main loop after the startup diagnostic was moved to the real host
   thread.
7. Implemented a bounded per-channel early-data buffer and reran the daemon.
   SDP and RFCOMM open still succeeded, but no channel-data callback arrived,
   and neither buffer log appeared. The peer identity read timed out. This
   attempt did not exercise the early-data path, so it does not establish that
   buffering fixes the handshake.
8. Added a raw write/read to the opt-in hardware test. The write of
   `KCD-BT-PROBE\n` completed and `cbWriteComplete` fired, but the 10-second read
   returned `i/o timeout`; no `cbChannelData` callback fired.
9. Repeated the same open/write with the standalone Appendix A probe after the
   raw bridge test. It got `openComplete status=0` and `writeAsync ret=0x0`, but
   no data callback arrived before its 15-second run-loop timeout. This makes
   the current failure less specific to the production callback sink. An
   earlier probe run did receive the 23-byte KDE Connect mux preamble, so the
   behavior appears intermittent or state-dependent.
10. Ran the protocol-valid mux test after force-stopping/reopening KDE Connect
    with its main activity foregrounded. Android Bluetooth state was `ON` and
    its package `BackgroundService` was running. SDP/open succeeded, but no
    `cbChannelData` arrived. Two mux setup writes completed; the identity write
    timed out at 10 seconds waiting for peer channel credit, so the identity
    itself was not successfully transmitted. Filtered Android logs showed
    service startup/network-change and `ClientRunnable` device scanning, but no
    server or `ConnectionMultiplexer` activity during the dial.

## What this proves and what remains

The Objective-C selectors/encodings, native SDP completion, RFCOMM open
completion, and daemon callback delivery on the main run loop are verified on
this Mac and phone. The run-loop correlation is strong: the old daemon path
timed out without callbacks, while the main-loop-hosted daemon received them.

The identity exchange, received RFCOMM data, pairing, plugin traffic, incoming
RFCOMM, TCC behavior outside this Terminal launch, sleep/wake recovery, and
repeat/stress behavior remain unverified. The protocol-valid test got as far as
opening RFCOMM but could not send its identity because no peer mux credit
arrived. The phone app was foregrounded and Bluetooth was on; the filtered logs
showed no server/multiplexer activity. The earlier standalone probe's
mux-preamble response remains unreproduced. No phone name or Bluetooth address
is recorded here.

At the time of these earlier runs, determine why the foregrounded KDE Connect
background service did not send mux version/credit frames on the accepted
RFCOMM link. The follow-up passive and version-exchange evidence is recorded
below.

## Step 2 valid mux-version exchange — 2026-12-09

Added the opt-in Darwin test `internal/bluetooth/hardware_mux_version_darwin_test.go`.
It waits up to 10 seconds for the phone's first 23-byte frame, validates the
version frame, writes exactly one matching version frame, then listens for 20
seconds and decodes any returned frames. It sends no credit or identity frame.

Native run results:

- SDP and RFCOMM open succeeded. `cbChannelData` ran on the main run loop in
  `kCFRunLoopDefaultMode`.
- The phone's valid version frame arrived 449 ms after the test began reading:
  `0000040000000000000000000000000000000000010001` (23 bytes).
- The single 23-byte version reply completed and `cbWriteComplete` fired.
- During the following 20 seconds, no response bytes arrived. No default-channel
  credit frame was observed, so there is no credit value to report.

This supports the existing outgoing data-exchange failure row P0-4d in
`MACOS_TEST_MATRIX.md`, while narrowing it: the Mac receive callback delivered
the phone's opening version frame, but the phone did not send a credit response
after the Mac's valid version reply in this run. This is evidence against a
general Mac receive-path failure and is consistent with phone/app state or a
phone-side protocol/listener issue; it does not distinguish those causes. The
At that point the valid mux exchange and peer identity remained incomplete;
the later TestHardwareConnectFirst run below received the raw mux identity
frame after sending credit, while the real Mux/daemon handshake remains
unverified.

Checks passed: `CGO_ENABLED=0 go build ./...`,
`GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./internal/bluetooth/...`,
`CGO_ENABLED=0 go test ./internal/bluetooth/...`, and `git diff --check`.
Not verified: Android-side RFCOMM/server logs during this run, whether the phone
responds under a different app lifecycle state, or peer identity. Steps 3 and 4
have not been run.

## Step 2b version plus credit experiment — 2026-12-09

Added the opt-in Darwin test `internal/bluetooth/hardware_mux_version_credit_darwin_test.go`.
The test waits up to 10 seconds for the phone's 23-byte version frame, then
writes one valid version frame and one type-3 credit frame for the default
channel with value 4096. It sends no identity payload and would decode/log all
response frames for 20 seconds.

Two native attempts both received `cbSDPComplete` on the main run loop, but
neither received `cbOpenComplete`; both `Dial` calls timed out after 60 seconds.
Therefore neither attempt reached the version read, wrote version or credit,
nor entered the 20-second response window. No response frame type or credit
value is available. This run supports the RFCOMM-open issue in row P0-4c of
`MACOS_TEST_MATRIX.md`; it gives no new receive-path decision evidence and does
not invalidate the successful open in Steps 1 and 2.

## Step 2c upstream multiplexer source review — 2026-12-09

Read current KDE upstream Android sources and desktop sources (links point to
the source files and line anchors):

- Android [`ConnectionMultiplexer.kt`](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/ConnectionMultiplexer.kt#L172-L186)
  creates the default channel and sends the version message in its constructor.
  It does **not** send a default-channel READ there. Android's `Channel.read`
  calls `readRequest` only when the app reads with an empty buffer;
  `readRequest` then requests the available space up to the 4096-byte channel
  buffer ([lines 84–108](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/ConnectionMultiplexer.kt#L84-L108),
  [222–245](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/ConnectionMultiplexer.kt#L222-L245)).
  Receiving the peer's version only sets the protocol-version gate; receiving a
  peer READ only increases `freeWriteAmount` ([lines 399–413](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/ConnectionMultiplexer.kt#L399-L413)).
- Desktop [`connectionmultiplexer.cpp`](https://github.com/KDE/kdeconnect-kde/blob/master/core/backends/bluetooth/connectionmultiplexer.cpp#L1094-L1142)
  sends its version and adds the implicit default channel in construction.
  `addChannel` immediately emits `readAvailable`, and `channelCanRead` sends a
  READ request to fill the 4096-byte buffer ([lines 1460–1527](https://github.com/KDE/kdeconnect-kde/blob/master/core/backends/bluetooth/connectionmultiplexer.cpp#L1460-L1527),
  [1604–1646](https://github.com/KDE/kdeconnect-kde/blob/master/core/backends/bluetooth/connectionmultiplexer.cpp#L1604-L1646)).
  That is a key Android/desktop startup difference: desktop sends credit during
  multiplexer construction, while Android waits for an application read.
- For the Android-server path used when the phone accepts the Mac's outgoing
  RFCOMM connection, `BluetoothLinkProvider.connect` constructs the multiplexer,
  writes the phone's identity first, then reads the peer identity ([lines
  1614–1646](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/BluetoothLinkProvider.kt#L1614-L1646)).
  That write waits until peer credit is received because Android's channel
  writer blocks while `freeWriteAmount` is zero ([ConnectionMultiplexer.kt,
  lines 139–159](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/ConnectionMultiplexer.kt#L139-L159)).
  In the complementary Android-client path, it reads the remote identity first
  and sends its own identity after validating the remote one ([BluetoothLinkProvider.kt,
  lines 2021–2033 and 2055–2116](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/BluetoothLinkProvider.kt#L2021-L2033)).
- There is no separate Android link-provider readiness/credit check before
  reading the default input stream: the client path calls `inputStream.read()`
  directly; the channel's `read` operation itself emits READ when needed.
  The server path writes its identity first and only then starts reading the
  response.
- Android rejects an incoming WRITE that exceeds outstanding requested-read
  credit with `IOException("No outstanding read requests of this length!")`
  ([ConnectionMultiplexer.kt, lines 415–428](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/ConnectionMultiplexer.kt#L415-L428)).
  Desktop checks `requestedReadAmount >= message_length` with `Q_ASSERT`, then
  subtracts the length and appends the payload ([connectionmultiplexer.cpp,
  lines 1341–1368](https://github.com/KDE/kdeconnect-kde/blob/master/core/backends/bluetooth/connectionmultiplexer.cpp#L1341-L1368));
  in builds where assertions are disabled, this is not a runtime rejection.

This source review supports the interpretation that, after Android accepts the
Mac connection, its first identity WRITE depends on the Mac granting credit.
The 2b experiment is therefore the relevant follow-up to Step 2. Upstream source
does not verify what the phone's installed build or runtime state did during
these failed dial attempts.

## Step 3 passive-open repeatability — 2026-12-09

Added `internal/bluetooth/hardware_passive_repeat_darwin_test.go`. The opt-in
test performs five no-write dial/read/close attempts, with a 5-second pause
between attempts. Each would listen for up to 20 seconds after open and report
bytes received, time to first byte, and version-frame validity.

All five attempts completed SDP but timed out during RFCOMM dial before open
completion. Each reported `bytes_received=false`, `first_byte_after=none`, and
`version_frame_valid=false`; the summary was 0/5 successful version frames.
Because none reached an open connection, the 20-second passive read did not
run in any attempt. This supports the current open failure in P0-4c of
`MACOS_TEST_MATRIX.md`; it cannot assess receive-path repeatability and is not
evidence that the phone sent no data on an established RFCOMM link. Steps 2b
and 2c were reported before starting these repeats, as requested.

## Close ordering review and hardware diagnostics — 2026-12-09

### Read-only close-path review

- `RFCOMMConn.Close()` marks the Go connection closed and calls
  `requestClose()`, which starts a goroutine and returns; it does not wait for
  the native channel close ([`rfcommconn.go:291-307,356-359`](../../internal/bluetooth/macbridge/rfcommconn.go)).
- `darwinChannel.CloseChannel()` posts `forgetChannel` plus native
  `closeChannel` through `loop.Post` and ignores the post error
  ([`bridge_darwin.go:1140-1147`](../../internal/bluetooth/macbridge/bridge_darwin.go));
  `runLoop.Post` is an asynchronous queue post
  ([`runloop_darwin.go:312-325`](../../internal/bluetooth/macbridge/runloop_darwin.go)).
  Therefore `conn.Close()` does not guarantee that the native close call has
  run when it returns, and does not guarantee `rfcommChannelClosed:` arrives.
  The posted closure currently calls `forgetChannel` before `api.closeChannel`,
  which releases the retained channel and device before sending the close
  message. Whether IOBluetooth itself still holds a sufficient retain at that
  point is not established; keep this as a lifetime risk to verify, not a
  confirmed use-after-free.
- `Bridge.Close()` independently snapshots open channels, closes each on the
  run-loop via `PostWait`, then immediately calls `loop.Close()` without
  waiting for the channel-closed callback
  ([`bridge_darwin.go:974-1015`](../../internal/bluetooth/macbridge/bridge_darwin.go)).
  That sequence guarantees a close request is issued if `PostWait` runs, but it
  does **not** guarantee the callback fires before the run loop stops. The
  callback handler is `handleChannelClosed`
  ([`bridge_darwin.go:674-683`](../../internal/bluetooth/macbridge/bridge_darwin.go)).
- The open channel and its device are retained when the connection is installed;
  `forgetChannel` releases both and removes the address claim
  ([`bridge_darwin.go:578-620`](../../internal/bluetooth/macbridge/bridge_darwin.go)).
  A normal close callback performs that cleanup. If it does not arrive,
  `Bridge.Close()` calls `forgetChannel` during its on-loop sweep before
  stopping. If loop shutdown times out, the code deliberately avoids releasing
  objects still potentially in use; that can leave retained objects behind
  ([`bridge_darwin.go:1014-1053`](../../internal/bluetooth/macbridge/bridge_darwin.go)).
  Pending-dial device retains are held until run-loop cleanup, including
  retired dials ([`bridge_darwin.go:689-739,1058-1082`](../../internal/bluetooth/macbridge/bridge_darwin.go)).
- A second `Dial` is not held off until the first channel's close callback:
  `dialGate` serializes active dial procedures but is released when `Dial`
  returns ([`bridge_darwin.go:200-223`](../../internal/bluetooth/macbridge/bridge_darwin.go)).
  The old address claim remains until `forgetChannel`; a second open is only
  rejected after its open callback reaches `claims.Claim`
  ([`bridge_darwin.go:531-536`](../../internal/bluetooth/macbridge/bridge_darwin.go),
  [`incoming.go:78-105`](../../internal/bluetooth/macbridge/incoming.go)).
  So a second same-address dial can overlap a still-closing native channel and
  can time out if IOBluetooth never completes the new open. Source inspection
  alone cannot establish that this is the cause of the current open hang.

Suggested production fix, not applied: make native close completion observable
and wait for the matching `rfcommChannelClosed:` (with a bounded timeout) before
considering a same-address reconnect or stopping the run loop. Issue
`api.closeChannel` while the retained object is still held; let the close
callback release the references, with an explicit timeout fallback after
confirming IOBluetooth's ownership contract. Add a fakeable close lifecycle test
for close request → callback → retained channel/device and address-claim
release; separately test timeout fallback and late callback handling.

### Test changes and current hardware status

Added a test-only callback capture/lifecycle helper that logs paired-device
`isConnected` before dial and after close, waits up to three seconds after
`conn.Close()`, and records whether `cbChannelClosed` was logged. Hardware test
invocations now print the clean-slate reminder. The helper script
`internal/bluetooth/run_hardware_test.sh` accepts exactly one test name and runs
one `go test -count=1 -run` invocation.

The requested full reset was performed on 2026-12-09: Android Bluetooth was
cycled, KDE Connect was force-stopped and reopened, and Mac Bluetooth was cycled
with temporary `blueutil`. `adb` reported Android Bluetooth enabled and
`STATE_DISCONNECTED`; the test logged the paired device as `isConnected=false`
before dial. The first post-reset `TestHardwareMuxVersionCredit` attempt was
run with `run_hardware_test.sh` and timed out in `Dial` after 60 seconds. No
connection was returned, so there was no `conn.Close()`, close-callback wait,
or after-close `isConnected` observation. The captured native callback output
did not contain `cbSDPComplete`, `cbOpenComplete`, or `cbChannelData` for this
attempt. This differs from the earlier seven attempts, which completed SDP but
timed out before `cbOpenComplete`.

The requested `bluetoothd` stream was captured at
`/tmp/kcd-bluetoothd-step2b.log` using the specified predicate. During the
attempt, bluetoothd logged SDP cache lookups and RFCOMM service enumeration,
then the `a.out-central` / `a.out-classic` sessions detached when the test
process exited. The log does not establish that the app received an SDP
callback or that an RFCOMM channel opened. Since this first Step 2b did not
succeed, the immediate second Step 2b attempt and conditional
`TestHardwareProtocolExchange` were not run. Close-callback behavior after a
successful open remains unverified.

The matrix records P0-1d as a data-callback pass, P0-4d as partial rather than
a data-delivery failure, and the open hang separately in P0-4k. P0-4k now
includes the first post-reset attempt, which timed out before any app-level SDP
callback was logged.

## Baseband-connect-first test preparation — 2026-12-09

The SDK header was checked at
`/Applications/Xcode.app/Contents/Developer/Platforms/MacOSX.platform/Developer/SDKs/MacOSX27.2.sdk/System/Library/Frameworks/IOBluetooth.framework/Headers/objc/IOBluetoothDevice.h`.
It declares `openConnection` (line 582) and
`openConnection:withPageTimeout:authenticationRequired:` (line 622). The new
opt-in `TestHardwareConnectFirst` uses the latter: a nil target selects its
synchronous form, and 16,000 HCI page-timeout slots provide a 10-second
baseband create-connection limit. It calls the selector through `bridge.loop`
on the Objective-C run-loop thread, logs IOReturn, elapsed time and connection
state, then runs the same valid version + 4096-credit exchange as Step 2b on
that bridge. No production source or dial/close behavior changed.

The shared hardware dial helper now logs `isConnected` immediately before
every Dial and immediately after every Dial failure, with UTC start/failure
timestamps and elapsed time. `internal/bluetooth/HARDWARE_TESTING.md` documents
the manual-preconnect control using `blueutil --connect` / `--is-connected` or
System Settings, to be run within five seconds before Step 2b and recorded
separately from TestHardwareConnectFirst. It also gives the per-attempt
bluetoothd stream command and phone HCI/logcat capture instructions.

### TestHardwareConnectFirst hardware result

The run started at `2026-12-09T10:22:16.828541Z`; its Mac bluetoothd capture is
`/tmp/kcd-bluetoothd-connect-first-2026-12-09.log`. Connection state was
`true` before `openConnection`, so this run did not exercise the disconnected
transition. The selected SDK overload returned IOReturn 0 in 1 ms and state
remained true. Dial began at `2026-12-09T10:22:17.015307Z`; SDP and RFCOMM open
callbacks followed, and a valid 23-byte phone version frame arrived at
`2026-12-09T10:22:18.948823Z`.

The test wrote the matching version frame and one default-channel credit frame
for 4096 bytes. The phone then sent an RFCOMM mux identity frame (type 4,
payload length 2456) and a credit frame (type 3, payload `1000`, 4096 bytes).
The test intentionally records only the identity payload prefix, not the phone
identity or certificate. `cbChannelClosed` arrived within the 3-second wait;
after the RFCOMM close the device still reported `isConnected=true`, consistent
with the baseband link remaining up. This supports successful exchange while
the device is already connected; it does not prove the explicit
`openConnection` call established that state.

The manual-preconnect control was not run separately. The earlier full-reset
Step 2b attempt began with `isConnected=false` and timed out before any
app-level SDP callback. The seven older post-Step-2 timeouts have no recorded
pre-dial state because the state logger was added afterward. Do the manual
preconnect control separately, and run TestHardwareConnectFirst after ensuring
the phone begins with `isConnected=false` to determine whether the open call
itself establishes the baseband link. For failed attempts, retain the Mac
bluetoothd stream and align the logged UTC start/failure time with phone logcat
and HCI snoop.

## Disconnected, repeat, abort, and recovery runs — 2026-12-09

All hardware tests below used `run_hardware_test.sh` as separate invocations.
The target was the already-paired itel RS4. Bluetooth system logs were captured
for every failed invocation. No production source was changed.

### 1. Connect-first from disconnected

At `2026-12-09T13:01:53Z`, pre-dial `isConnected=false`. The SDK
`openConnection:withPageTimeout:authenticationRequired:` call returned
`IOReturn=0` in 2.358 seconds and changed `isConnected` to true. SDP and RFCOMM
open callbacks completed. The phone sent no mux version within the test's
10-second read window, so the test failed overall and closed the channel
cleanly. This answers H-conn for baseband setup: the call did establish the
link from disconnected state in this attempt. It does not establish reliable
RFCOMM mux startup. Capture:
`/tmp/kcd-bluetoothd-connect-first-disconnected-2026-12-09.log`.

### 2. Manual-preconnect control

At `2026-12-09T13:02:29Z`, `blueutil --disconnect` showed false and
`blueutil --connect` showed true before Dial. Dial completed in 232 ms, but no
phone version frame arrived within 10.001 seconds. The test failed and the
close callback arrived. Capture:
`/tmp/kcd-bluetoothd-manual-preconnect-2026-12-09.log`.

### 3. Three back-to-back connect-first repetitions

No Bluetooth reset occurred between repetitions. Each began with
`isConnected=true`; `openConnection` returned `IOReturn=0` immediately, SDP and
RFCOMM open callbacks completed, and each phone-version read timed out after
about 10.4 seconds. None completed the mux exchange. The close callback fired
in each run and `isConnected` stayed true.

- Run 1 started `2026-12-09T13:02:53Z`; capture
  `/tmp/kcd-bluetoothd-connect-first-repeat-1-2026-12-09.log`.
- Run 2 started `2026-12-09T13:03:05Z`; capture
  `/tmp/kcd-bluetoothd-connect-first-repeat-2-2026-12-09.log`.
- Run 3 started `2026-12-09T13:03:17Z`; capture
  `/tmp/kcd-bluetoothd-connect-first-repeat-3-2026-12-09.log`.

### 4. Deliberate abort and recovery

The clearly labeled `TestHardwareAbortedExchange` started at
`2026-12-09T13:03:40Z` with `isConnected=true`. SDP/RFCOMM open completed, but
the phone version read timed out after 10 seconds. The test reported “fault not
injected,” so it did not send a version reply or deliberately close after an
incomplete mux handshake. H-wedge is therefore not established by this run.
The immediate `TestHardwareMuxVersionCredit` retry started at
`2026-12-09T13:03:51Z`, also with `isConnected=true`, and likewise timed out
waiting for the version frame. Shared capture:
`/tmp/kcd-bluetoothd-aborted-exchange-2026-12-09.log`.

KDE Connect was then force-stopped and reopened through ADB. The retry at
`2026-12-09T13:04:18Z` received a valid phone version frame, wrote the matching
version and 4096-byte credit frames, then received type-4 identity and type-3
credit frames. The test passed in 22.30 seconds and the RFCOMM close callback
arrived. This shows recovery after restarting KDE Connect, but the failed
deliberate-abort injection means it does not prove the abort caused the
unresponsive state. Capture:
`/tmp/kcd-bluetoothd-post-restart-retry-2026-12-09.log`.

### 5. Real protocol exchange

`TestHardwareProtocolExchange` started at `2026-12-09T13:05:04Z` with
`isConnected=true`; Dial took 935 ms and SDP/RFCOMM open completed. The identity
write timed out waiting for mux credit, so no peer identity fields were read.
Capture: `/tmp/kcd-bluetoothd-protocol-exchange-2026-12-09.log`.

The version-plus-credit test originally logged the raw type-4 identity payload,
which contains the certificate. That test-only log was changed to record frame
metadata and read-credit values only. No certificate or phone identity payload
is included in this findings entry.

### Requested code checks

`go build ./...`,
`GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet ./internal/bluetooth/...`, and
`go test ./internal/bluetooth/...` all passed. The test-only frame-log
redaction was applied after the hardware runs. H-wedge remains unverified
because the abort test could not inject the fault before the phone version
timeout.

### Fresh-service abort retry

To retry the deliberate fault from a freshly restarted service, KDE Connect was
force-stopped and reopened before `TestHardwareAbortedExchange`. The attempt
started at `2026-12-09T13:07:38Z` with `isConnected=true`, but Dial itself
timed out after 60.002 seconds. The test never reached SDP/open or the fault
injection. Immediate `TestHardwareMuxVersionCredit` at `13:08:41Z` also timed
out during Dial after 59.891 seconds. Capture for both failures:
`/tmp/kcd-bluetoothd-aborted-exchange-fresh-2026-12-09.log`.

KDE Connect was force-stopped and reopened again. The retry at
`2026-12-09T13:09:59Z` completed Dial in 783 ms, received the phone version,
sent version and 4096 credit, then received identity and credit frames. It
passed in 21.54 seconds and the close callback fired. Capture:
`/tmp/kcd-bluetoothd-post-second-restart-retry-2026-12-09.log`. This is another
service-restart recovery after a failed open, not evidence that the deliberate
version-only abort caused the failure. H-wedge remains unverified.

H-conn baseband setup passed once from `isConnected=false`, while repeated mux
startup remained inconsistent. The test-only frame logger now omits all
payload bytes for received frames, so certificate data is not written by this
hardware test.

## Android server and multiplexer source review — 2026-12-09

Reviewed the current KDE Connect Android `master` sources. The installed phone
build is reported as v1.37.6, and I did not verify that its source revision
matches current `master`.

- The RFCOMM server is a `while (continueProcessing)` loop. Each accepted
  socket's `connect()` handler is wrapped in its own catch, after which the
  loop proceeds to the next `accept()`. `onNetworkChange()` calls `onStop()`
  then `onStart()`, and `onStart()` creates the server runnable when Bluetooth
  is enabled and the adapter is on. No retry timer is present in this provider.
  Service/provider lifecycle can call `onStart()` as well, but that caller is
  outside these two files. Sources
  [`BluetoothLinkProvider.kt` lines 73–110, 140–183](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/BluetoothLinkProvider.kt#L73-L110).
- There is a same-remote-device guard. `ServerRunnable.connect()` rejects a
  socket if `sockets` already contains its `BluetoothDevice`. The entry is
  removed by `rejectConnection()` on handler errors and invalid identity, and
  by `disconnectedLink()` after a created link closes. If the handler remains
  blocked reading the peer identity, the socket stays in the map and later
  incoming sockets from that address are rejected. `addLink()` handles an
  existing link with the same KDE device ID by adding the new link and then
  disconnecting the old link.
  Sources
  [`BluetoothLinkProvider.kt` lines 50–65, 115–138, 185–195](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/BluetoothLinkProvider.kt#L50-L65).
- The server creates the multiplexer, sends its identity packet, then blocks
  reading a newline-terminated peer identity. A read error or parse/validation
  failure reaches the catch, which closes the connection and removes the
  socket entry. A clean early EOF makes the identity parse fail and follows the
  same cleanup path. There is no explicit identity-read timeout in this
  handler.
  Source
  [`BluetoothLinkProvider.kt` lines 204–257](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/BluetoothLinkProvider.kt#L204-L257).
- `ConnectionMultiplexer` sends its version during construction and starts a
  listener thread. Listener I/O errors mark the multiplexer closed, close all
  channels, and close the socket. Closing the socket unblocks the server's
  identity read. The server loop catches that handler failure and resumes
  accepting.
  Sources
  [`ConnectionMultiplexer.kt` lines 167–201, 463–478](https://github.com/KDE/kdeconnect-android/blob/master/src/main/java/org/kde/kdeconnect/backends/bluetooth/ConnectionMultiplexer.kt#L167-L201).

These paths show how a stale `sockets` entry could reject a reconnect if a
handler does not exit, but they do not establish that this is what happened in
the captured runs. On current `master`, ordinary handler exceptions are
cleaned up and the accept loop continues. The radio and foreground trigger
tests below remain necessary to distinguish provider restart from stale
per-device state.

## Timed recovery, protocol-first, and trigger attempts — 2026-12-09

### Attempt table

`isConnected` below is the macOS paired-device state logged immediately before
Dial. “First after restart” means the first hardware-test invocation after an
ADB force-stop/reopen of KDE Connect. Elapsed time is the test/Dial outcome
reported by the invocation.

| Time UTC | Pre-dial `isConnected` | First after restart | Test and outcome | Bluetooth capture |
|---|---:|---:|---|---|
| 13:01:53 | false before baseband call; true before Dial | no | Disconnected connect-first: `openConnection` IOReturn 0 in 2.358 s; SDP/open passed, version timed out | `/tmp/kcd-bluetoothd-connect-first-disconnected-2026-12-09.log` |
| 13:02:29 | true | no | Manual preconnect: Dial 232 ms, version timed out after 10.001 s | `/tmp/kcd-bluetoothd-manual-preconnect-2026-12-09.log` |
| 13:02:53 | true | no | Repeat 1: SDP/open passed, version timed out after ~10.4 s | `/tmp/kcd-bluetoothd-connect-first-repeat-1-2026-12-09.log` |
| 13:03:05 | true | no | Repeat 2: SDP/open passed, version timed out after ~10.4 s | `/tmp/kcd-bluetoothd-connect-first-repeat-2-2026-12-09.log` |
| 13:03:17 | true | no | Repeat 3: SDP/open passed, version timed out after ~10.4 s | `/tmp/kcd-bluetoothd-connect-first-repeat-3-2026-12-09.log` |
| 13:03:40 | true | no | Abort attempt: version timed out, fault not injected | `/tmp/kcd-bluetoothd-aborted-exchange-2026-12-09.log` |
| 13:03:51 | true | no | Immediate post-abort retry: version timed out after 10.001 s | Same abort capture |
| 13:04:18 | true | yes | After KDE Connect restart: version+credit passed in 22.30 s | `/tmp/kcd-bluetoothd-post-restart-retry-2026-12-09.log` |
| 13:05:04 | true | no | Protocol exchange: identity write timed out waiting for peer credit | `/tmp/kcd-bluetoothd-protocol-exchange-2026-12-09.log` |
| 13:07:38 | true | yes | Fresh-service abort attempt: Dial timed out after 60.002 s | `/tmp/kcd-bluetoothd-aborted-exchange-fresh-2026-12-09.log` |
| 13:08:41 | true | no | Immediate retry: Dial timed out after 59.891 s | Same fresh abort capture |
| 13:09:59 | true | yes | After another KDE Connect restart: version+credit passed in 21.54 s | `/tmp/kcd-bluetoothd-post-second-restart-retry-2026-12-09.log` |
| 16:41:40.962 | true | yes | Clean version+credit exchange passed in 23.405 s; phone version, identity and credit received | `/tmp/kcd-bluetoothd-timing-baseline-2026-12-09.log` |
| 16:42:47.483 | true | no | +60 s follow-up: Dial 821 ms, version read timed out at 10.001 s | `/tmp/kcd-bluetoothd-recovery-plus60-2026-12-09.log` |
| 16:43:50.593 | true | no | +2 min follow-up: Dial 1.088 s, version read timed out at 10.001 s | `/tmp/kcd-bluetoothd-recovery-plus2m-2026-12-09.log` |
| 16:46:51.615 | true | no | +5 min follow-up: Dial timed out after 59.889 s | `/tmp/kcd-bluetoothd-recovery-plus5m-2026-12-09.log` |
| 16:48:15.963 | true | yes | Protocol exchange passed in 1.54 s after force-stop/reopen and 10 s wait. Peer identity fields were device ID `2b865acec16640edbb0550885e184f62`, name `itel RS4`, protocol 8. No certificate recorded. | `/tmp/kcd-bluetoothd-protocol-first-after-restart-2026-12-09.log` |
| 16:48:34.474 | true | yes | Deliberate abort: Dial timed out after 60.002 s, before the test could read the phone version or inject the fault | `/tmp/kcd-bluetoothd-aborted-exchange-injected-2026-12-09.log` |
| 16:49:36.205 | true | no | Immediate post-abort retry: Dial timed out after 59.915 s | Same abort capture |
| 18:24:27.988 | true | no | Trigger-series baseline attempt did not follow an app restart because the ADB force-stop command failed; Dial timed out after 59.888 s | No capture was running for this attempt |
| 18:30:14.361 | true | no | Attempt to establish a new timing baseline without ADB: Dial timed out after 59.881 s; no clean pass to time from | `/tmp/kcd-bluetoothd-accurate-timing-baseline-2026-12-09.log` |

The recovery intervals were scheduled from the clean exchange's start time
`16:41:40.962Z`, rather than from its completion. Because that exchange took
23.405 seconds, the +60 s, +2 min, and +5 min dials actually began about 17
seconds, 14 seconds, and 13 seconds before those offsets measured from the
pass completion. These were approximate early checks, not exact post-completion
timings. All three showed no version response or a Dial timeout. No timed
recovery was observed.

### Recovery triggers not run

After the trigger-series baseline attempt, `adb devices -l` showed no devices
and `adb mdns services` found none. `adb connect` to the previously visible
wireless-debugging endpoint did not return and was interrupted. The phone
remained OS-paired and `isConnected=true`, but its ADB endpoint was unavailable.
Therefore phone-Bluetooth-only toggle, phone-Wi-Fi toggle, and KDE Connect
foreground trigger tests could not be run. These tests require a clean mux
exchange, a failed follow-up Dial, the individual trigger, and a final Dial for
each trigger. No trigger is claimed to restore the version frame.

### Abort test status

The abort test implementation already performs the requested sequence: read
and validate the 23-byte phone version, write the matching version frame, send
no credit, and close the RFCOMM channel before bridge shutdown. It could not
inject the fault in the attempts above because Dial hung before open. The
post-abort test therefore remains unverified.

The earlier version-plus-credit hardware logger was changed to omit all frame
payload data. Subsequent captures and findings contain only frame metadata,
credit values, and the explicitly requested peer identity fields.

The unapplied implementation proposal is in
[`CONNECT_FIRST_PROPOSAL.md`](CONNECT_FIRST_PROPOSAL.md). It specifies the
run-loop selector call, ten-second page timeout, error and cancellation
behavior, and required tests. No production code change was made.

Final requested checks after the test-only logger update passed:
`go build ./...`, `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go vet
./internal/bluetooth/...`, `go test ./internal/bluetooth/...`, and
`git diff --check`.

## Root cause of the phone-side failures: aborted identity handshake — 2026-12-12

Captured unfiltered phone logcat (`adb logcat -b all -v threadtime`) beside each
hardware run (itel RS4, KDE Connect pid-scoped tag `BTLinkProvider/Server`).

1. **Certificate-less identity.** The hardware tests built their identity with
   `NewIdentityPacket` (no `certificate` field). The phone logged
   `Received identity packet`, then `CertificateException ... inStream is empty`
   from `SslHelper.parseCertificate` (`ServerRunnable.connect`), then
   `Exception thrown, removing socket` and `Bluetooth Server error`.
2. **Closing too early.** After the certificate fix the tests still closed the
   channel immediately after reading the phone's identity. The phone's server
   thread then read EOF (`JSON input:` empty, `ConnectionMultiplexer: bt socket
   closed, read return: -1`) and logged the same `Bluetooth Server error`.
3. **Consequence.** After that error the phone's RFCOMM server stops accepting
   at the app level: the Bluetooth stack still completes the RFCOMM mux and DLC
   (`RFCOMM_CreateConnection ... is_server=1`) but no `Received connection`
   appears, so no mux version frame is ever sent and our identity write times
   out waiting for credit. The app accepted again roughly 30 s later (or after
   a restart), producing the success/fail/success alternation seen earlier.
   This explains the long-standing "one exchange per app restart" pattern and
   confirms the earlier abort-wedge hypothesis (H-wedge) with phone evidence.
4. **Fix and result.** Tests now send an identity with a certificate
   (`hardware_identity_darwin_test.go`) and stay open 3 s after the exchange.
   After one radio cycle and an app restart, `TestHardwareRepeatSessions/single
   bridge` passed **5 of 5** sessions in one process with no radio cycle between
   them; the phone logged `Received identity packet` / `Link Added` each time.
   The real daemon was never affected because it sends a certificate and keeps
   the link open.

### Remaining Mac-side defect (separate from the phone wedge)

With the phone healthy, a hang still occurs **in the Mac's SDP L2CAP open (PSM
1)**: debug logs end at `dial SDP L2CAP query start` and never show
`SDP L2CAP open complete`; the phone log shows no L2CAP connection request, so
the Mac does not transmit. Observed:

- single Bridge, 5 sessions: pass x5.
- new Bridge per iteration (one process): pass, FAIL, pass, FAIL (and in another
  run pass, pass, FAIL). A pass always followed a failed (cancelled) attempt.
- next process after a clean single-Bridge run: FAIL on the first dial, even
  after `closeConnection` teardown (ACL false, connect-first succeeded).
- a Mac radio cycle clears it for exactly the next Bridge.

So the leftover state is not the ACL link and not the phone; a Bridge teardown
or process exit that finishes cleanly leaves bluetoothd state that blocks the
next client's L2CAP open, while the cancel path of a hung open clears it.

## Cold-start hang characterised (2026-12-12, second pass)

Evidence from `log stream` (bluetoothd + test process), phone logcat, and the
real daemon:

- **Healthy session** (first dial after a radio cycle): client sends
  `CBClassicMsgIdOpenL2CAPChannel`; bluetoothd logs `handleOpenL2CAPChannel psm 1`
  then `OI_L2CAP_Connect PSM=1` and the exchange completes in ~100 ms.
- **Hung dial** (same code, later or in a new process): bluetoothd also receives
  the request, creates the endpoint and runs `OI_L2CAP_Connect PSM=1`, security
  enforcement completes (`state ENCRYPTED, key is sufficient`), and then nothing
  follows. The phone accepts the L2CAP connection at its stack (`l2c_csm
  send_config_req real_psm 0x1`) but never receives the request data; no
  `bt_sdp` response build appears. The L2CAP configuration/open does not
  complete, so our `l2capChannelOpenComplete` never fires.
- The hang is not the SDP request size: a request for only attributes
  0x0001/0x0004 (no oversized PBAP attribute, 0 phone-side `exceeds
  SDP_MAX_ATTR_LEN` errors) hangs identically.
- Cancelling the hung open and redialing in the same process does not clear it
  (3 of 3 runs). A phone Bluetooth toggle or a Mac radio cycle clears it.
- **Daemon:** a single daemon process reconnected over Bluetooth at startup
  (`auto-reconnect succeeded`, attempt 1). Restarting the daemon (new process)
  then failed the first dial with the 15 s timeout in 2 of 3 starts; the third
  start hit a transient `device is not paired in macOS Bluetooth settings` from
  the IOBluetooth paired-device list.
- After a phone Bluetooth toggle, KDE Connect on the phone does not re-register
  its Bluetooth server until the app restarts (`RFCOMM service not found` from
  SDP), independent of the Mac.
- A single Bridge completed 5 of 5 sessions earlier the same day; new Bridge or
  process per session fails intermittently. So in-process reconnects work and
  cold starts after another client used the link do not.

Not established: why bluetoothd's L2CAP connect for a new client stalls after a
previous client session ended. No private API is used and no in-code workaround
(retry, short timeout, teardown) cleared it.
