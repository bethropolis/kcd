# macOS Bluetooth transport — Phase 0 feasibility report

Status: Phase 0 prepared; hardware evidence outstanding
Date: 2026-12-07
Owner: OpenCode
Brief: [`docs/feature/macos-bluetooth-transport.md`](../../feature/macos-bluetooth-transport.md)
Parent plan: [`docs/MACOS_BLUETOOTH_PLAN.md`](../../MACOS_BLUETOOTH_PLAN.md)
Scope: Phase 0 only. No production source or packaging changes.

## Summary

Phase 0 asks whether IOBluetooth can be driven from a `CGO_ENABLED=0` Go binary
through purego, whether macOS grants Bluetooth permission to the launch context
the daemon will actually use, and whether incoming RFCOMM can be bond-gated
before any identity bytes are read.

This checkout can answer the source questions and compile the Darwin spike, but
it cannot run the macOS hardware tests: the host is a Linux container with no
macOS frameworks, Bluetooth adapter, or Android phone. A Go 1.26.10 toolchain
was installed in the container for the daemon tests and Darwin cross-builds.
Therefore **no go/no-go is issued here**. The decision table below is the
evidence template; the user must run the harness on macOS with a paired Android
phone and paste the results back.

Do not start Phase 3 (Objective-C bridge) until questions 1, 3, 4, and 6 have
real evidence. Phase 1 and Phase 2 are independent of the spike.

## Host and baseline

| Item | Value |
|---|---|
| Host OS | Linux `7.2.12-orbstack-00394-gbecdd6130068` aarch64 (container) |
| Go toolchain | `go1.26.10 linux/arm64` installed at `/tmp/kcd-go/go` for checks |
| Swift/Xcode | absent |
| IOBluetooth / CoreFoundation | unavailable |
| Bluetooth adapter | unavailable |
| Android phone | unavailable |
| Checkout | `faw7an/kcd` `main` at `6b5bdc3` plus local planning docs |

Checks actually run in this container:

```text
$ go version
go version go1.26.10 linux/arm64
$ go test -count=1 ./...
# every package ok (see the Phase 1 section)
$ go vet ./...
# no output
$ CGO_ENABLED=0 go build ./...
# no output
$ GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
# no output
$ GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...
# no output
$ GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o spike-arm64 .
# no output (Appendix A spike)
$ GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -o spike-amd64 .
# no output (Appendix A spike)
$ GOOS=darwin GOARCH=arm64 go vet ./...
# no output (Appendix A spike)
```

Not run here: `-race` (no C compiler in the container) and every macOS/phone
item in the decision table.

Consequences:

- The Linux baseline (`go test ./...`, `go vet ./...`, `golangci-lint run`,
  static builds, and Darwin cross-builds) ran and passed; see Phase 1.
- Every hardware, permission, RFCOMM, MTU, sleep/wake, and bond-gate result is
  **not run**.

## Current-checkout facts verified statically

These were re-read in this checkout; they correct or confirm the parent plan.

| Finding | Evidence |
|---|---|
| `internal/bluetooth` has no build tags; BlueZ/D-Bus compiles on every OS | `bluez.go`, `profile.go`, `fdconn.go` start with `package bluetooth` and import `godbus` |
| `Manager.Close` unregisters the profile with an unbounded call | `internal/bluetooth/bluez.go:241` uses `obj.Call(...)` |
| Profile release marks the manager unavailable and never re-registers | `internal/bluetooth/profile.go:47-59` |
| `finishConnection` mutates an existing device before the cert pin check | `internal/daemon/transport_handshake.go:191-194` vs fingerprint checks at `:215` |
| `doctor` always probes BlueZ and labels it “Bluetooth (BlueZ)” | `internal/doctor/doctor.go:176-189` |
| macOS network-change watching is a no-op | `internal/discovery/network_other.go` |
| `AGENTS.md` still claims “scan/pair agents” exist | no such files under `internal/bluetooth` |
| No launchd packaging exists | only systemd units under `packaging/` |
| purego is already a dependency | `go.mod:8` `github.com/ebitengine/purego v0.11.3` |
| The project already loads Apple frameworks through purego | `internal/macinput/input_darwin.go:40-75`, `internal/plugins/sftp/native_mount_darwin.go:64-93` |
| KDE Connect RFCOMM UUID | `internal/bluetooth/bluez.go:21-22` `185f3df4-3268-4e3f-9fca-d4d5059915bd` |

## Phase 0 questions and pass criteria

| # | Question | Pass | Status here |
|---|---|---|---|
| 1 | Can purego create an Objective-C delegate class and receive callbacks on a dedicated run-loop thread? | callbacks fire, no crash | not run |
| 2 | Can it list paired devices with name + address? | matches System Settings | not run |
| 3 | Which launch context gets Bluetooth permission: Terminal, launchd, `.app` bundle? | one context prompts and succeeds; denial/crash recorded | not run |
| 4 | Can it open outgoing RFCOMM to the phone's KDE Connect service and exchange bytes? | channel opens; echo works against an echo service; KDE Connect accepts the link | not run |
| 5 | Does an incoming phone connection fire the registered callback? | callback fires with the remote device | not run |
| 6 | Can the incoming path enforce the OS bond gate before reading a byte? | unbonded sender is dropped before identity | not run — hard gate |
| 7 | What are the MTU and sustained throughput? | numbers recorded for 1 B … 1 MiB writes | not run |
| 8 | Does the service recover from Bluetooth off/on and sleep/wake? | service re-registers or a reliable event source is identified | not run |

## Execution procedure on macOS

### 0. Record the environment

```sh
sw_vers
system_profiler SPHardwareDataType SPBluetoothDataType
xcode-select -p
go version
golangci-lint version
```

Note the Mac model, macOS build, whether the phone is paired in **System
Settings → Bluetooth**, and the phone model / Android version / KDE Connect
version.

### 1. Baseline build and tests

From the `kcd` checkout:

```sh
go test ./...
go vet ./...
golangci-lint run
CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...
```

Record any failure before touching the spike. A baseline failure is not a
Phase 0 result.

### 2. Build the throwaway spike

Create `/tmp/kcd-bt-spike` (outside the repository; do not commit it):

```sh
mkdir -p /tmp/kcd-bt-spike
cd /tmp/kcd-bt-spike
go mod init kcdbtspike
go get github.com/ebitengine/purego@v0.11.3
```

Save the source from [Appendix A](#appendix-a--throwaway-spike-source) as
`main.go`, then:

```sh
go build -o spike .
./spike -mode=list
```

A syntax/type check that does not need a phone (and can run on a Linux host
with a Darwin target) is:

```sh
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -o /tmp/kcd-bt-spike/spike .
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -o /tmp/kcd-bt-spike/spike-amd64 .
```

The first paired-device read triggers the permission prompt (or is denied).
`./spike -mode=power` only prints the controller power state and is useful as a
smoke test after permission is granted.

### 3. Permission matrix

Run the same `./spike -mode=list` from three contexts. For each, record whether
a prompt appeared, what it named, whether the list succeeded, whether the
process crashed, and the TCC/Bluetooth log lines.

| Context | Command | Record |
|---|---|---|
| Terminal | `./spike -mode=list` | prompt text, allow/deny, list output |
| `.app` bundle | `open -n /tmp/KCDBTProbe.app --args -mode=list -out /tmp/kcd-bt-spike/app.out` | same; note the bundle ID and `Info.plist` usage strings |
| launchd | `launchctl bootstrap gui/$UID /tmp/io.github.bethropolis.kcd.btprobe.plist` | same; note whether the job is killed or silently denied |

The `-out` flag is in the Appendix A source so the `.app` and launchd contexts
can capture output; `open` does not attach a terminal.

Minimal bundle `Info.plist` keys:

```xml
<key>CFBundleIdentifier</key><string>io.github.bethropolis.kcd.btprobe</string>
<key>CFBundleExecutable</key><string>spike</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>NSBluetoothAlwaysUsageDescription</key>
<string>Probe Bluetooth transport feasibility for kcd.</string>
<key>NSBluetoothPeripheralUsageDescription</key>
<string>Probe Bluetooth transport feasibility for kcd.</string>
```

`NSBluetoothAlwaysUsageDescription` is the modern key (macOS 11+);
`NSBluetoothPeripheralUsageDescription` covers older systems. If the bundle is
sandboxed, it also needs `com.apple.security.device.bluetooth`; the daemon is
not sandboxed today, so test the unsandboxed case first.

Minimal bundle assembly:

```sh
mkdir -p /tmp/KCDBTProbe.app/Contents/MacOS
cp /tmp/kcd-bt-spike/spike /tmp/KCDBTProbe.app/Contents/MacOS/spike
# save the Info.plist keys above as /tmp/KCDBTProbe.app/Contents/Info.plist
codesign --force --deep --sign - /tmp/KCDBTProbe.app
open -n /tmp/KCDBTProbe.app --args -mode=list -out /tmp/kcd-bt-spike/app.out
sleep 3
cat /tmp/kcd-bt-spike/app.out
```

Do **not** run a global `tccutil reset`. If a reset is required, reset only the
spike bundle ID:

```sh
tccutil reset Bluetooth io.github.bethropolis.kcd.btprobe
```

Useful log stream while testing:

```sh
log stream --level debug --predicate 'subsystem == "com.apple.Bluetooth" OR process == "spike"'
```

### 4. Paired-device listing

```sh
./spike -mode=list
```

Compare the address/name pairs with **System Settings → Bluetooth**. Record the
address format (macOS reports `xx:xx:xx:xx:xx:xx`) and whether the phone is
listed when disconnected but still paired.

### 5. Outgoing RFCOMM

The spike needs the RFCOMM channel for the KDE Connect service. Two ways to get
it:

1. **SDP query from the same process.** `IOBluetoothDevice` exposes
   `performSDPQuery:`, the delegate gets `sdpQueryComplete:status:`, then
   `getServiceRecordForUUID:` and `getRFCOMMChannelID:` resolve the channel.
   These are candidate calls; add them to the spike and record the exact
   selectors that worked.
2. **Any RFCOMM echo service.** For the byte-exchange check, pair a second
   device (or run an Android “Bluetooth terminal/echo” app) and open its
   channel. KDE Connect itself does not echo arbitrary bytes; use it to prove
   the channel opens, and the echo service to prove read/write.

```sh
./spike -mode=open -addr AA:BB:CC:DD:EE:FF -channel 3 -timeout=20s
```

Record:

- return code of `openRFCOMMChannelAsync:withChannelID:delegate:`;
- `rfcommChannelOpenComplete:status:` status;
- whether `writeAsync:length:refcon:` accepts 1, 128, 990, 4096-byte writes and
  how many bytes it reports;
- partial-read behavior in `rfcommChannelData:data:length:`;
- sustained throughput for a 1 MiB write (bytes/second);
- whether the KDE Connect phone stays connected or drops the link.

### 6. Incoming connection and the OS bond gate

This is the hard gate for incoming support. The candidate flow:

1. Publish an SDP record with the KDE Connect UUID and an RFCOMM channel
   (`IOBluetoothAddServiceDict`).
2. Register for channel-open notifications
   (`IOBluetoothRegisterForChannelOpenNotifications`).
3. In the notification, get the `IOBluetoothRFCOMMChannel`, call `getDevice`,
   and check `isPaired`.
4. If not paired, close the channel before reading anything.
5. Instrument whether `rfcommChannelOpenComplete:status:` or
   `rfcommChannelData:data:length:` runs first. If data can arrive before the
   bond check, the gate fails as designed and incoming support must not ship.

Test with:

- a paired Android phone initiating the connection;
- an unbonded Android device attempting the same UUID/channel;
- a paired phone after removing the OS bond in System Settings.

Record the callback order, whether the unbonded attempt is refused by macOS
before the callback, and whether any identity byte reached the Go side. Do not
claim the gate from API documentation alone.

### 7. MTU and throughput

The spike should report the largest write that succeeds without truncation and
the sustained rate for a 1 MiB transfer. Repeat three times; record the median.
Do not infer MTU from the RFCOMM specification.

### 8. Power and sleep/wake

Record the controller power state, then:

```sh
# toggle Bluetooth in Control Center / System Settings
./spike -mode=power
pmset sleepnow   # then wake
```

Observe whether the run loop survives, whether the channel closes, and which
notification (if any) fires. Identify a non-polling event source for Phase 6
(IOBluetooth controller notifications, IOKit power notifications, or
`NSWorkspace` sleep/wake). If no reliable source exists, say so.

## Decision table

Fill this in on the Mac. Do not guess a result.

| # | Result | Evidence (command/output/log line) |
|---|---|---|
| 1 | | |
| 2 | | |
| 3 | | |
| 4 | | |
| 5 | | |
| 6 | | |
| 7 | | |
| 8 | | |

## Go/no-go logic

No decision can be made from this host. Apply this logic once the table is
filled:

- **#1 fails** (purego cannot create/receive delegate callbacks safely) →
  stop; evaluate the helper-process fallback (a small Swift/Objective-C
  `kcd-btd` owning IOBluetooth and exposing a Unix socket) with a written
  comparison before building it.
- **#3 fails** (no usable launch context) → stop and report which contexts
  prompt, deny, or crash. If only an app bundle works, the product decision is
  whether the daemon must run from an app bundle; do not silently make KCDBar
  required.
- **#4 fails** (cannot open outgoing RFCOMM) → stop; no transport.
- **#6 fails** (cannot bond-gate before bytes) → ship outgoing-only, document
  the limitation, and keep incoming out of scope.
- **#5/#7/#8 incomplete** → not a hard stop for outgoing, but record the gap;
  Phase 6 cannot be planned without #8.

Even on a full pass, Phase 3 still needs the user's review before implementation.

## What is deliberately not done

- No production Go, Swift, Objective-C, packaging, config, or CLI changes.
- No new runtime dependency; the spike uses the existing purego version.
- No launchd plist, no `Info.plist` change in the repository, no permission
  reset.
- No claim about prompts, crashes, RFCOMM, throughput, or sleep/wake.

## Appendix A — throwaway spike source

Candidate API names; compile and report errors. This is not production code and
must stay outside the repository.

```go
//go:build darwin

// Phase 0 throwaway spike for the kcd macOS Bluetooth transport.
// Build outside the repository:
//
//	go mod init kcdbtspike
//	go get github.com/ebitengine/purego@v0.11.3
//	go build -o spike .
package main

import (
	"flag"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/cstrings"
	"github.com/ebitengine/purego/objc"
)

var (
	cfRunLoopGetCurrent func() uintptr
	cfRunLoopRun        func()
	cfRunLoopStop       func(uintptr)
	ioBTPowerState      func() int32

	delegateClass objc.Class
	cstringKeep   []*byte
)

func fatal(v any) {
	fmt.Fprintln(os.Stderr, "spike:", v)
	os.Exit(1)
}

// cstr keeps the byte slice alive for the process lifetime. The Objective-C
// calls receive a pointer, so the Go GC must not collect the backing array.
func cstr(s string) unsafe.Pointer {
	p, err := syscall.BytePtrFromString(s)
	if err != nil {
		fatal(err)
	}
	cstringKeep = append(cstringKeep, p)
	return unsafe.Pointer(p)
}

func load() {
	ioBT, err := purego.Dlopen("/System/Library/Frameworks/IOBluetooth.framework/IOBluetooth",
		purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		fatal(err)
	}
	cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation",
		purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		fatal(err)
	}
	purego.RegisterLibFunc(&cfRunLoopGetCurrent, cf, "CFRunLoopGetCurrent")
	purego.RegisterLibFunc(&cfRunLoopRun, cf, "CFRunLoopRun")
	purego.RegisterLibFunc(&cfRunLoopStop, cf, "CFRunLoopStop")
	purego.RegisterLibFunc(&ioBTPowerState, ioBT, "IOBluetoothPreferenceGetControllerPowerState")
}

func list() {
	cls := objc.GetClass("IOBluetoothDevice")
	if cls == 0 {
		fatal("IOBluetoothDevice class not found")
	}
	arr := objc.Send[objc.ID](objc.ID(cls), objc.RegisterName("pairedDevices"))
	n := objc.Send[uint](arr, objc.RegisterName("count"))
	fmt.Printf("paired devices: %d\n", n)
	for i := uint(0); i < n; i++ {
		dev := objc.Send[objc.ID](arr, objc.RegisterName("objectAtIndex:"), i)
		fmt.Printf("  %s  %s  paired=%v\n",
			cstrings.NSStringToString(objc.Send[objc.ID](dev, objc.RegisterName("addressString"))),
			cstrings.NSStringToString(objc.Send[objc.ID](dev, objc.RegisterName("name"))),
			objc.Send[int8](dev, objc.RegisterName("isPaired")) != 0)
	}
}

func openComplete(_ objc.ID, _ objc.SEL, channel objc.ID, status int32) {
	fmt.Printf("callback openComplete status=%d channel=%#x\n", status, uintptr(channel))
	if status != 0 {
		return
	}
	payload := []byte("KCD-BT-PROBE\n")
	ret := objc.Send[int32](channel, objc.RegisterName("writeAsync:length:refcon:"),
		unsafe.Pointer(&payload[0]), uint16(len(payload)), uintptr(0))
	fmt.Printf("writeAsync ret=%#x len=%d\n", ret, len(payload))
	runtime.KeepAlive(payload)
}

func channelData(_ objc.ID, _ objc.SEL, channel objc.ID, data unsafe.Pointer, length uint) {
	b := unsafe.Slice((*byte)(data), int(length))
	fmt.Printf("callback data channel=%#x len=%d %q\n", uintptr(channel), len(b), string(b))
}

func channelClosed(_ objc.ID, _ objc.SEL, channel objc.ID) {
	fmt.Printf("callback closed channel=%#x\n", uintptr(channel))
}

func newDelegate() objc.ID {
	if delegateClass == 0 {
		cls, err := objc.RegisterClass(
			"KCDBTDelegate",
			objc.GetClass("NSObject"),
			nil,
			nil,
			[]objc.MethodDef{
				{Cmd: objc.RegisterName("rfcommChannelOpenComplete:status:"), Fn: openComplete},
				{Cmd: objc.RegisterName("rfcommChannelData:data:length:"), Fn: channelData},
				{Cmd: objc.RegisterName("rfcommChannelClosed:"), Fn: channelClosed},
			},
		)
		if err != nil {
			fatal(err)
		}
		delegateClass = cls
	}
	return objc.ID(delegateClass).Send(objc.RegisterName("new"))
}

func open(addr string, channelID int) {
	dev := objc.Send[objc.ID](objc.ID(objc.GetClass("IOBluetoothDevice")),
		objc.RegisterName("deviceWithAddressString:"), cstr(addr))
	if dev == 0 {
		fatal("deviceWithAddressString: returned nil")
	}
	fmt.Printf("device paired=%v\n", objc.Send[int8](dev, objc.RegisterName("isPaired")) != 0)

	var channel objc.ID
	delegate := newDelegate()
	ret := objc.Send[int32](dev, objc.RegisterName("openRFCOMMChannelAsync:withChannelID:delegate:"),
		unsafe.Pointer(&channel), uint8(channelID), delegate)
	fmt.Printf("openRFCOMMChannelAsync ret=%#x channel=%#x\n", ret, uintptr(channel))
}

func runLoop(timeout time.Duration, setup func()) {
	ready := make(chan uintptr, 1)
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		rl := cfRunLoopGetCurrent()
		ready <- rl
		setup()
		cfRunLoopRun()
		close(done)
	}()
	rl := <-ready
	select {
	case <-done:
	case <-time.After(timeout):
		fmt.Println("run-loop timeout; stopping")
		cfRunLoopStop(rl)
		<-done
	}
}

func main() {
	mode := flag.String("mode", "list", "list|power|open")
	addr := flag.String("addr", "", "device address, e.g. AA:BB:CC:DD:EE:FF")
	channel := flag.Int("channel", 0, "RFCOMM channel ID")
	timeout := flag.Duration("timeout", 20*time.Second, "run-loop timeout")
	out := flag.String("out", "", "append stdout/stderr to this file (for .app/launchd)")
	flag.Parse()

	if *out != "" {
		f, err := os.OpenFile(*out, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			fatal(err)
		}
		defer f.Close()
		os.Stdout = f
		os.Stderr = f
	}

	load()

	switch *mode {
	case "list":
		list()
	case "power":
		fmt.Printf("controller power state: %d\n", ioBTPowerState())
	case "open":
		if *addr == "" || *channel == 0 {
			fatal("open requires -addr and -channel")
		}
		runLoop(*timeout, func() { open(*addr, *channel) })
	default:
		fatal("unknown mode")
	}
}
```

Notes and likely adjustments:

- The spike uses purego's typed `objc` subpackage (`RegisterClass`, `Send`)
  instead of hand-written `objc_msgSend` signatures. It is still the same
  CGO-free purego module; no new dependency. If `objc.RegisterClass` cannot
  encode a method, report the exact error and fall back to raw
  `purego.SyscallN` for that method.
- All IOBluetooth/Objective-C calls must run on the locked run-loop thread that
  owns the objects. The `open` path does this; `list`/`power` do not need a run
  loop.
- The method signatures are inferred by `objc.RegisterClass` from the Go
  functions. If a callback does not fire, compare the generated type encoding
  with the SDK header before changing the design.
- `writeAsync:length:refcon:` takes a `UInt16` length. The spike passes
  `uint16`; if the SDK differs, report the header and adjust the cast.
- Incoming (`IOBluetoothAddServiceDict` /
  `IOBluetoothRegisterForChannelOpenNotifications`) is intentionally not in the
  source; add it only for question 6 and keep the callback-order instrumentation.

## Appendix B — launchd probe

`/tmp/io.github.bethropolis.kcd.btprobe.plist`:

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN"
  "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>io.github.bethropolis.kcd.btprobe</string>
  <key>ProgramArguments</key>
  <array><string>/tmp/kcd-bt-spike/spike</string><string>-mode=list</string></array>
  <key>StandardOutPath</key><string>/tmp/kcd-bt-spike/launchd.out</string>
  <key>StandardErrorPath</key><string>/tmp/kcd-bt-spike/launchd.err</string>
  <key>RunAtLoad</key><true/>
</dict>
</plist>
```

```sh
launchctl bootstrap gui/$UID /tmp/io.github.bethropolis.kcd.btprobe.plist
launchctl kickstart -k gui/$UID/io.github.bethropolis.kcd.btprobe
cat /tmp/kcd-bt-spike/launchd.out /tmp/kcd-bt-spike/launchd.err
launchctl bootout gui/$UID/io.github.bethropolis.kcd.btprobe
```

Record whether launchd reports a TCC denial, the job exits, or the list is
empty. Do not assume the Terminal result applies to launchd.

## Appendix C — evidence to return

```text
macOS:            (sw_vers)
Mac model:        (system_profiler SPHardwareDataType)
Go:               (go version)
Phone / Android / KDE Connect:

#1 purego callbacks:        pass/fail + callback log
#2 paired devices:          pass/fail + output
#3 permission:
   Terminal:                prompt? allow/deny? result
   .app bundle:             prompt? allow/deny? result
   launchd:                 prompt? allow/deny? result
#4 outgoing RFCOMM:         open status, channel, echo result
#5 incoming callback:       fired? remote address?
#6 bond gate:               paired/unbonded behavior, callback order
#7 MTU / throughput:        largest write, 1 MiB rate
#8 power/sleep/wake:        behavior + event source

Baseline: go test/vet/lint/build results
```

## Next step

Codex should run the harness on the Mac and fill the decision table. Phase 0
evidence is required before Phase 3 (Objective-C bridge), Phase 4 (outgoing
RFCOMM), or Phase 5 (incoming bond gate). Phase 1 and Phase 2 are independent
and are being implemented while that evidence is pending.

## Phase 1 — security and Linux lifecycle (2026-12-07)

Phase 1 is implemented independently of the macOS spike.

### Certificate validation before state mutation

`internal/daemon/transport_handshake.go:finishConnection` now validates the
peer certificate and pinned fingerprint before changing an existing device or
adding a new one. The order is:

1. resolve the existing device, if any;
2. check the live connection certificate and the paired/pairing pin policy;
3. only then set the name, protocol version, `LastSeen`, and certificate pin;
4. add a new device only after the authenticated identity is populated.

A rejected peer therefore cannot rename a device, advance `LastSeen`, change
its protocol version, replace capabilities, change its dial target, or alter
its persisted representation. New devices are not published until their
authenticated fields are complete.

Regression test:
`internal/daemon/transport_handshake_no_mutation_test.go` loads a paired device
from a real `devices.json`, snapshots `DeviceInfo`, protocol version, and both
capability lists, writes the registry to disk, presents a different certificate
with the same device ID, and asserts the handshake fails, every snapshot field is
unchanged, and the re-saved `devices.json` bytes are identical.

### Bounded BlueZ shutdown

`Manager.Close` now calls `UnregisterProfile` with a bounded context
(`unregisterTimeout`, 2 s by default) and continues shutdown if BlueZ is gone
or wedged. `Unexport` still runs afterwards. The unbounded `obj.Call` is gone.

### BlueZ owner loss and return

`internal/bluetooth/lifecycle.go` adds a `profileRegistrar` seam and the real
`dbusRegistrar`:

- one export of the `Profile1` object, reused across re-registrations;
- `NameOwnerChanged` matching for `org.bluez` plus an initial
  `NameHasOwner` probe;
- owner loss marks the transport unavailable, fails pending dials, closes live
  links, and keeps LAN untouched;
- owner return re-registers exactly one attempt at a time with a 200 ms
  doubling backoff, capped at five attempts and canceled by `Close`;
- an owner generation counter prevents a `RegisterProfile` that completes after
  a loss/return from advertising a stale transport;
- `Profile1.Release` uses the same owner-loss cleanup and never calls
  `UnregisterProfile`;
- the match-rule removal is best-effort and asynchronous so a wedged system bus
  cannot hold up shutdown.

`Manager.Register` starts the watcher even when the initial registration fails,
so a later BlueZ start recovers without a daemon restart.

### Tests and checks

Fake lifecycle tests in `internal/bluetooth/lifecycle_test.go` cover owner loss
(links, pending dials, availability), owner return (single re-registration),
registration failure/backoff, no re-registration after `Close`, bounded
`Unregister` during `Close`, and concurrent `Close`/`Release`.

Actually run in this container:

- `gofmt -l` on all changed files — no output.
- `go test -count=1 ./internal/bluetooth ./internal/daemon` — pass.
- `go test -count=1 ./...` — all packages pass.
- `go vet ./...` — pass.
- `golangci-lint run` (v2.11.0) — pass, 0 issues.
- `CGO_ENABLED=0 go build ./...` — pass.
- `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` — pass.
- `GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...` — pass.
- Appendix A spike: `GOOS=darwin` arm64 and amd64 builds and `go vet` — pass.

Not run: `-race` (the container has no C compiler) and all native macOS/phone
checks.

## Phase 2 — platform split and macOS unsupported stub (2026-12-07)

Phase 2 separates the shared Bluetooth transport from the platform backend so
every OS builds with `CGO_ENABLED=0` and macOS reports a clear unsupported
state instead of attempting BlueZ/D-Bus.

### Layout

- `internal/bluetooth/platform.go` — `ErrUnsupported`, `ServiceUUID`, the
  `profileRegistrar` and `platform` interfaces, and the shared `profile` type.
- `internal/bluetooth/manager.go` — `Link`, `Manager`, `NewManager`,
  `SetHandler`, `Register`, `Available`, `Close`, `Connect`, `deliverConn`,
  `routeLink`, `newLink`, `acquireConnectLock`, `NormalizeAddress`, and the
  Phase 1 lifecycle methods. `NewManager` builds the platform and passes
  `Manager.deliverConn` as the callback for raw streams.
- `internal/bluetooth/bluez_linux.go` (`//go:build linux`) — `Backend() ==
  "BlueZ"`, `Probe`, `dbusRegistrar`, `bluezPlatform`, `newPlatform`, `Dial`
  (device path + `ConnectProfile` + already-connected retry),
  `addressForDevice`, `devicePath`, `alreadyConnectedError`, `closeUnixFD`.
- `internal/bluetooth/profile.go` (`//go:build linux`) — `Profile1`
  callbacks; `NewConnection` resolves the device address, wraps the fd, and
  calls `deliverConn`; `Release` uses the shared owner-loss cleanup.
- `internal/bluetooth/platform_darwin.go` (`//go:build darwin`) — `Backend()
  == "IOBluetooth"`; `Probe` and `newPlatform` wrap `ErrUnsupported` with a
  clear “not implemented on macOS yet” message and note that a configured
  adapter is ignored; an `unsupportedPlatform` keeps the seam executable.
- `internal/bluetooth/platform_other.go` (`!linux && !darwin`) — same shape
  with a generic unsupported message.
- `fdconn.go` / `fdconn_test.go` — Linux-only, matching their sole BlueZ use.

Public API preserved: `NewManager`, `SetHandler`, `Register`, `Available`,
`Close`, `Connect`, `Probe` (Linux), `NormalizeAddress`, `ServiceUUID`,
`Link`, `NewMux`, `NewStreamConn`, `Addr`. Added: `ErrUnsupported` and
`Backend()`.

### Behavior

- Linux keeps the Phase 1 behavior: bounded `UnregisterProfile`, owner
  loss/return recovery, one re-registration at a time, no retries after
  `Close`, and the same pending/abandoned/link routing.
- macOS `NewManager` and `Probe` return a wrapped `ErrUnsupported` without
  touching D-Bus. The daemon logs the unsupported state once at info level, or
  warns once when a configured adapter is ignored, and continues with LAN.
- `kcd doctor` names the backend (`Bluetooth (BlueZ)` / `Bluetooth
  (IOBluetooth)`). Unsupported is reported as an optional non-failure so the
  reason is visible without failing the doctor run; real probe errors still
  fail.
- `bluetooth.adapter` is documented as ignored on macOS; no config keys or
  defaults changed.

### Review follow-ups

A read-only review of the split found no Linux functional regression but flagged
a `Close`/re-register race and several cleanups; all were addressed:

- `Manager.Close` now takes `registerMu` after canceling the lifecycle context,
  so an in-flight retry cannot re-export the profile after `Unexport`.
- Added `internal/bluetooth/manager_test.go`: outbound demotion when a dial owns
  the address, abandoned-drain delivery without installing a live link, raw
  close on a closed manager, and raw close during the settle delay.
- `profile.dispatch` delivers through `bluezPlatform.deliver` instead of
  downcasting to the manager, so the platform callback is actually used.
- The macOS `Probe` and daemon startup name an ignored adapter, and startup logs
  a warning once when one is configured.
- Removed the unused `unsupportedPlatform` types; `newPlatform` and `Probe` are
  the typed unsupported stubs.
- Updated stale BlueZ-only comments in `AGENTS.md` and the daemon Bluetooth
  helpers.

### Checks actually run

- `gofmt -l internal/bluetooth internal/doctor internal/daemon` — clean.
- `go test -count=1 ./...` — all packages pass.
- `go vet ./...` — pass.
- `golangci-lint run` v2.11.0 — 0 issues.
- `CGO_ENABLED=0 go build ./...` — pass.
- `GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...` — pass.
- `GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...` — pass.
- `GOOS=darwin GOARCH=arm64 go vet ./internal/bluetooth` — pass.
- `GOOS=darwin go list -deps ./internal/bluetooth` — no godbus/godbus import;
  Linux still lists it.

Not run: `-race` (container has no C compiler) and the native macOS doctor
check. Phase 3+ remains gated on the Phase 0 Mac/Android evidence.
