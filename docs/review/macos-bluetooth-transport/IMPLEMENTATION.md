# macOS Bluetooth transport — Phase 0 feasibility report

Status: Phase 0 partially executed on the user's Mac; Android/RFCOMM evidence outstanding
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

The Phase 0 preparation and Phase 1/2 work were initially performed in a Linux
container. Codex has since run the available checks on the user's Mac. The Mac
baseline, native spike build, paired-device listing, and three launch contexts
were exercised, but there was no paired Android KDE Connect endpoint. Therefore
the transport checks and **go/no-go remain pending**. The current evidence is
recorded in “Phase 0 Mac execution — incomplete” below.

Do not start Phase 3 (Objective-C bridge) until questions 1, 3, 4, and 6 have
real evidence. Phase 1 and Phase 2 are independent of the spike.

## Initial OpenCode host and baseline (Linux container)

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
| 1 | Can purego create an Objective-C delegate class and receive callbacks on a dedicated run-loop thread? | callbacks fire, no crash | not run for RFCOMM; SDP callback did not fire within 30 s although query returned 0 and cached records populated |
| 2 | Can it list paired devices with name + address? | matches System Settings | partial pass — now 8 devices; new `itel RS4` appears in both spike and System Information |
| 3 | Which launch context gets Bluetooth permission: Terminal, launchd, `.app` bundle? | one context prompts and succeeds; denial/crash recorded | partial — list succeeded in all three contexts; no prompt observed; installed KCD LaunchAgent absent |
| 4 | Can it open outgoing RFCOMM to the phone's KDE Connect service and exchange bytes? | channel opens; echo works against an echo service; KDE Connect accepts the link | not achieved — SDP query returns 0 but completion times out; 16 services cached, KDE Connect UUID absent |
| 5 | Does an incoming phone connection fire the registered callback? | callback fires with the remote device | not run — no Android endpoint; incoming listener not in throwaway source |
| 6 | Can the incoming path enforce the OS bond gate before reading a byte? | unbonded sender is dropped before identity | not run — hard gate; no Android endpoint or incoming listener |
| 7 | What are the MTU and sustained throughput? | numbers recorded for 1 B … 1 MiB writes | not run — no RFCOMM link |
| 8 | Does the service recover from Bluetooth off/on and sleep/wake? | service re-registers or a reliable event source is identified | partial — controller power query reports on; off/on and sleep/wake not run |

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

After the phone is paired, the corrected SDP/run-loop probe is:

```sh
./spike -mode=sdp -addr AA:BB:CC:DD:EE:FF -timeout=60s
```

It runs `performSDPQuery:` inside the locked run-loop setup, retains the device
and delegate, logs `sdpQueryComplete:status:`, and prints every cached service
record. If the one-argument selector is unavailable it falls back to
`performSDPQuery:uuids:` with the KDE Connect UUID. The source is Appendix A.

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
| 1 | Not run | Spike builds, but no RFCOMM peer triggered a delegate callback. |
| 2 | Partial pass | `./spike -mode=list`: 7 paired devices; names match System Information. |
| 3 | Partial pass | Terminal, ad-hoc `.app`, temporary LaunchAgent each listed 7; no prompt/crash observed. Actual packaged LaunchAgent absent. |
| 4 | Not run | No paired Android KDE Connect endpoint. |
| 5 | Not run | No Android endpoint; incoming listener is not in Appendix A. |
| 6 | Not run — hard gate | No Android endpoint or incoming listener; no trust conclusion. |
| 7 | Not run | No RFCOMM link. |
| 8 | Partial | `./spike -mode=power` reported state `1` (on); toggle/sleep/wake not run. |

## Go/no-go logic

The current evidence is incomplete, so no go/no-go is issued. Apply this logic
after the missing Android checks are run:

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

	// Keep asynchronous targets alive for the process lifetime and let the
	// SDP completion stop the run loop.
	retainedDevice   objc.ID
	retainedDelegate objc.ID
	retainedUUIDs    objc.ID
	runLoopRef       uintptr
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

// nsString builds an NSString for selectors such as
// deviceWithAddressString:, which does not accept a C string.
func nsString(s string) objc.ID {
	return objc.Send[objc.ID](objc.ID(objc.GetClass("NSString")),
		objc.RegisterName("stringWithUTF8String:"), cstr(s))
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

func sdpQueryComplete(_ objc.ID, _ objc.SEL, device objc.ID, status int32) {
	fmt.Printf("callback sdpQueryComplete status=%d device=%#x\n", status, uintptr(device))
	fmt.Printf("  connected=%v\n", objc.Send[int8](device, objc.RegisterName("isConnected")) != 0)
	// getServiceRecords is not an IOBluetoothDevice selector; use the
	// documented per-UUID lookup first, then services for a full dump.
	standard := [16]byte{0x18, 0x5f, 0x3d, 0xf4, 0x32, 0x68, 0x4e, 0x3f,
		0x9f, 0xca, 0xd4, 0xd5, 0x05, 0x99, 0x15, 0xbd}
	reversed := [16]byte{0xbd, 0x15, 0x99, 0x05, 0xd5, 0xd4, 0xca, 0x9f,
		0x3f, 0x4e, 0x68, 0x32, 0xf4, 0x3d, 0x5f, 0x18}
	for _, bytes := range [][16]byte{standard, reversed} {
		uuid := sdpUUID(bytes)
		record := objc.Send[objc.ID](device, objc.RegisterName("getServiceRecordForUUID:"), uuid)
		fmt.Printf("  uuid=%x record=%#x\n", bytes, uintptr(record))
		if record != 0 {
			var channel uint8
			chStatus := objc.Send[int32](record, objc.RegisterName("getRFCOMMChannelID:"),
				unsafe.Pointer(&channel))
			fmt.Printf("    getRFCOMMChannelID status=%d channel=%d\n", chStatus, channel)
		}
	}
	if objc.Send[int8](device, objc.RegisterName("respondsToSelector:"),
		objc.RegisterName("services")) != 0 {
		services := objc.Send[objc.ID](device, objc.RegisterName("services"))
		n := objc.Send[uint](services, objc.RegisterName("count"))
		fmt.Printf("  services=%d\n", n)
		for i := uint(0); i < n; i++ {
			rec := objc.Send[objc.ID](services, objc.RegisterName("objectAtIndex:"), i)
			fmt.Printf("    %s\n",
				cstrings.NSStringToString(objc.Send[objc.ID](rec, objc.RegisterName("description"))))
		}
	}
	if runLoopRef != 0 {
		cfRunLoopStop(runLoopRef)
	}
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
				{Cmd: objc.RegisterName("sdpQueryComplete:status:"), Fn: sdpQueryComplete},
			},
		)
		if err != nil {
			fatal(err)
		}
		delegateClass = cls
	}
	return objc.ID(delegateClass).Send(objc.RegisterName("new"))
}

func sdpUUID(uuid [16]byte) objc.ID {
	cls := objc.GetClass("IOBluetoothSDPUUID")
	if cls == 0 {
		fatal("IOBluetoothSDPUUID class not found")
	}
	return objc.Send[objc.ID](objc.ID(cls), objc.RegisterName("uuidWithBytes:length:"),
		unsafe.Pointer(&uuid[0]), uint(len(uuid)))
}

// sdp queries all services, or the KDE Connect UUID if the one-argument
// selector is unavailable. It must run on the locked run-loop thread.
func sdp(addr string) {
	dev := objc.Send[objc.ID](objc.ID(objc.GetClass("IOBluetoothDevice")),
		objc.RegisterName("deviceWithAddressString:"), nsString(addr))
	if dev == 0 {
		fatal("deviceWithAddressString: returned nil")
	}
	// performSDPQuery: does not retain its target; keep both alive.
	retainedDevice = dev
	_ = objc.Send[objc.ID](dev, objc.RegisterName("retain"))
	retainedDelegate = newDelegate()
	_ = objc.Send[objc.ID](retainedDelegate, objc.RegisterName("retain"))
	fmt.Printf("device paired=%v connected=%v\n",
		objc.Send[int8](dev, objc.RegisterName("isPaired")) != 0,
		objc.Send[int8](dev, objc.RegisterName("isConnected")) != 0)

	const allSelector = "performSDPQuery:"
	var ret int32
	if objc.Send[int8](dev, objc.RegisterName("respondsToSelector:"),
		objc.RegisterName(allSelector)) != 0 {
		fmt.Println("querying all services")
		ret = objc.Send[int32](dev, objc.RegisterName(allSelector), retainedDelegate)
	} else {
		// KDE Connect's RFCOMM UUID and Android's byte-reversed variant,
		// both in big-endian wire order.
		standard := [16]byte{0x18, 0x5f, 0x3d, 0xf4, 0x32, 0x68, 0x4e, 0x3f,
			0x9f, 0xca, 0xd4, 0xd5, 0x05, 0x99, 0x15, 0xbd}
		reversed := [16]byte{0xbd, 0x15, 0x99, 0x05, 0xd5, 0xd4, 0xca, 0x9f,
			0x3f, 0x4e, 0x68, 0x32, 0xf4, 0x3d, 0x5f, 0x18}
		ids := []uintptr{uintptr(sdpUUID(standard)), uintptr(sdpUUID(reversed))}
		retainedUUIDs = objc.Send[objc.ID](
			objc.ID(objc.GetClass("NSArray")),
			objc.RegisterName("arrayWithObjects:count:"),
			unsafe.Pointer(&ids[0]), uint(len(ids)))
		fmt.Println("querying standard and byte-reversed KDE Connect UUIDs")
		ret = objc.Send[int32](dev, objc.RegisterName("performSDPQuery:uuids:"),
			retainedDelegate, retainedUUIDs)
	}
	fmt.Printf("performSDPQuery ret=%#x\n", ret)
}

func open(addr string, channelID int) {
	dev := objc.Send[objc.ID](objc.ID(objc.GetClass("IOBluetoothDevice")),
		objc.RegisterName("deviceWithAddressString:"), nsString(addr))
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
		runLoopRef = rl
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
	mode := flag.String("mode", "list", "list|power|open|sdp")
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
	case "sdp":
		if *addr == "" {
			fatal("sdp requires -addr")
		}
		runLoop(*timeout, func() { sdp(*addr) })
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

## Phase 0 Mac execution — incomplete (2026-12-07)

Executed by Codex on the user's Mac, following the bridge request. No production
source, package, config, or CLI files were changed. The throwaway harness and
temporary launch-context artifacts are under `/tmp/kcd-bt-spike`,
`/tmp/KCDBTProbe.app`, and `/tmp/io.github.bethropolis.kcd.btprobe.plist`.

### Environment

```text
$ sw_vers
ProductName: macOS
ProductVersion: 27.2.1
BuildVersion: 26B131
$ system_profiler SPHardwareDataType SPBluetoothDataType (identifiers redacted)
Model Name: MacBook Air
Model Identifier: Mac14,2
Chip: Apple M2
Bluetooth Controller State: On
$ xcode-select -p
/Applications/Xcode.app/Contents/Developer
$ go version
go version go1.27.4 darwin/arm64
$ golangci-lint version
golangci-lint has version 2.15.0 built with go1.27.2
```

System Information lists seven paired devices. The only phone shown is an
iPhone; no Android device, Android version, or KDE Connect Android endpoint was
available. Therefore the required Android transport checks cannot be inferred
from the paired-device listing.

### Baseline and throwaway build

From the daemon checkout, all passed:

```text
go test ./...                         PASS (all packages)
go vet ./...                          PASS (no output)
golangci-lint run                     PASS (0 issues)
CGO_ENABLED=0 go build ./...          PASS
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...  PASS
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./...  PASS
```

The Appendix A source was extracted unchanged to `/tmp/kcd-bt-spike/main.go`;
`go mod init kcdbtspike`, `go get github.com/ebitengine/purego@v0.11.3`, and
`go build -o spike .` passed. Darwin arm64 and amd64 spike builds and `go vet
./...` in the temporary module passed. This proves compilation only, not native
delegate callback delivery.

### Evidence collected

`./spike -mode=list` succeeded in Terminal and reported `paired devices: 7`;
the listed names match System Information (Bluetooth addresses omitted here).
The same listing succeeded when launched from the signed ad-hoc
`io.github.bethropolis.kcd.btprobe` app bundle and from a temporary one-shot
LaunchAgent. Both processes exited without a reported crash. No permission
prompt was observed, and the specified Bluetooth/process log query returned no
matching entries. The installed KCD LaunchAgent at
`~/Library/LaunchAgents/io.github.bethropolis.kcd.plist` is absent, so the
actual packaged daemon LaunchAgent context was not tested; only the temporary
probe LaunchAgent was tested. Since listing succeeded in these contexts, the
observed result is that paired-device enumeration worked; it does not establish
that RFCOMM operations are permitted in those contexts.

```text
$ ./spike -mode=power
controller power state: 1
```

This reports the controller powered on. It is not evidence of power-toggle or
sleep/wake recovery.

### Remaining gate

No callback was triggered, no RFCOMM channel was opened, no incoming callback
or bond gate was exercised, and no MTU/throughput or sleep/wake evidence was
collected. The Phase 0 decision is **pending / stop**. Do not start Phase 3, 4,
or 5. Resume only when a paired Android phone running KDE Connect is available
for the callback, RFCOMM, incoming bond-gate, and recovery checks. In
particular, incoming remains unapproved until check #6 proves that an unbonded
peer cannot deliver identity bytes before rejection.

### Device recheck after user paired a device (2026-12-07)

After the user reported pairing a device, Codex reran `/tmp/kcd-bt-spike/spike
-mode=list` and `system_profiler SPBluetoothDataType`. Both still list the same
seven devices recorded above; no Android/KDE Connect phone appears. The iPhone
is not an Android RFCOMM target. No connection was attempted against an
unidentified accessory. Phase 0 remains pending; resume after the user identifies
the exact device name in System Settings and confirms it is the Android phone
running KDE Connect.

### Recheck with newly paired itel RS4 (2026-12-07)

The user paired the Android phone after the prior report. The spike and
`system_profiler` now both show eight paired devices, including **itel RS4**
(reported as Mobile Phone). The Bluetooth address is intentionally omitted from
this report. Android OS and KDE Connect app versions were not available from the
Mac.

The first SDP attempt exposed an issue in Appendix A: it passed the address as a
C string to `deviceWithAddressString:`, which expects an `NSString`. That
throwaway run crashed before making a Bluetooth request. The `/tmp` spike was
corrected to build an `NSString` with `stringWithUTF8String:`; the corrected
spike built and reported `device paired=true`.

Apple's current IOBluetooth SDK header confirms the selectors and callback
signature used here: `performSDPQuery:uuids:`,
`sdpQueryComplete:status:(IOBluetoothDevice *, IOReturn)`,
`getServiceRecordForUUID:`, and `getRFCOMMChannelID:`. Apple documents the query
as asynchronous and says the target receives `sdpQueryComplete:status:` when it
completes ([`IOBluetoothDevice.performSDPQuery(_:uuids:)`](https://developer.apple.com/documentation/iobluetooth/iobluetoothdevice/performsdpquery%28_%3Auuids%3A%29), [`IOBluetoothSDPServiceRecord.getRFCOMMChannelID(_:)`](https://developer.apple.com/documentation/iobluetooth/iobluetoothsdpservicerecord/getrfcommchannelid%28_%3A%29)).

Observed output from the corrected throwaway query:

```text
performSDPQuery ret=0x0 device paired=true
SDP query timeout; stopping run loop
after SDP: paired=true connected=false cached_service_records=16
KDE Connect UUID service record: not found in cached services
```

The 16 cached records included Android system services (SIM Access, OBEX,
Android Network User/Access Point, SMS/MMS, Handsfree, Headset, and media
services); none matched KDE Connect's UUID `185f3df4-3268-4e3f-9fca-d4d5059915bd`.
The asynchronous completion callback did not fire within 30 seconds, even though
the query returned `0` and service records were populated. This leaves the
purego callback/selector behavior unresolved. No RFCOMM channel was opened.

Do not treat the missing UUID as proof that KDE Connect is absent or that
Android RFCOMM is impossible: the phone's KDE Connect installation/state and
its Bluetooth service availability have not been confirmed, and the SDP callback
itself timed out. Before retrying, verify KDE Connect is installed and running
on the itel, then investigate the callback delivery/selector encoding. The hard
incoming bond gate remains completely untested.

### SDP retry after KDE Connect Bluetooth was enabled (2026-12-07)

The user confirmed KDE Connect Android v1.37.6 is installed on itel RS4 and
Bluetooth was enabled in the app. Codex repeated the SDP probe against the
paired device. Output was unchanged:

```text
performSDPQuery ret=0x0 device paired=true
SDP query timeout; stopping run loop
after SDP: paired=true connected=false cached_service_records=16
KDE Connect UUID service record: not found in cached services
```

The same Android system services appeared in the cache. No KDE Connect UUID
record or RFCOMM channel was found, and `sdpQueryComplete:status:` again did not
fire within 30 seconds. Therefore no RFCOMM open was attempted; connecting to a
generic OBEX/Android service would not verify KCD transport. The user-facing
setting change alone did not make the SDP service discoverable. Retry with KDE
Connect foregrounded and Bluetooth enabled, or after obtaining Android-side
evidence that its Bluetooth service is active. Keep the purego callback issue
and all outgoing/incoming hardware checks unresolved pending that result.

### Retry at user's request (2026-12-07)

Codex refreshed the paired-device list and reran SDP against itel RS4 after the
user's “retry” instruction. The phone remains paired; the list now says
`paired=true` for itel RS4 and reports eight devices (the BT5.2 Mouse entry was
listed as unpaired on this run). Query output:

```text
paired devices: 8
  itel RS4  paired=true
performSDPQuery ret=0x0 device paired=true
SDP query timeout; stopping run loop
after SDP: paired=true connected=true cached_service_records=16
KDE Connect UUID service record: not found in cached services
```

The 16 cached entries were Android system profiles; none was KDE Connect's
UUID. Unlike the prior retry, the device reported `connected=true` after the
SDP query, so the phone is reachable over Bluetooth at the baseband level. The
SDP completion callback still did not fire within 30 seconds. There is no
KDE Connect channel to pass to `openRFCOMMChannelAsync:withChannelID:delegate:`,
so no RFCOMM open was attempted and no arbitrary channel/payload was sent.

Phase 0 remains pending: Bluetooth baseband reachability is demonstrated, but
KDE Connect service discovery and purego async callback behavior are not. No
production code changed. Incoming/bond-gate, MTU, and power/sleep recovery
remain untested.

### Android-side Bluetooth source evidence (2026-12-07)

Inspected `KDE/kdeconnect-android` (current master)
`src/main/java/org/kde/kdeconnect/backends/bluetooth/BluetoothLinkProvider.kt`:

- `onStart()` starts `ServerRunnable` only when the app preference
  `KEY_BLUETOOTH_ENABLED` is true and the adapter is enabled.
- The server calls
  `listenUsingRfcommWithServiceRecord("KDE Connect", SERVICE_UUID)` with
  `185f3df4-3268-4e3f-9fca-d4d5059915bd`.
- The client accepts both the standard UUID and a byte-reversed variant
  (`bd159905-d5d4-ca9f-3f4e-6832f43d5f18`).
- A `SecurityException` from the listen call disables
  `KEY_BLUETOOTH_ENABLED`, so the UI can look enabled while no server is
  listening.
- `onNetworkChange()` restarts the provider.

This is source evidence, not a native test. It means the absent macOS SDP record
must be localized to either the Android server state or the macOS SDP callback
before any RFCOMM work continues. The next Codex request asks for Android logcat
proof plus the macOS run-loop/delegate fixes and both UUID queries.

## Phase 7 — non-backend product integration (2026-12-07)

This pass covers the documentation, doctor clarification, and test-matrix parts
of Phase 7. The user explicitly overrode the Phase 0 gate for documentation and
product work; no native macOS or phone verification is claimed.

### What changed

- **Doctor**: backend naming and behavior are unchanged. The Bluetooth check
  still reports `Bluetooth (BlueZ)` / `Bluetooth (IOBluetooth)`, still skips the
  probe when the transport is disabled, still renders a typed unsupported
  backend as an optional non-failure, and still fails on a real probe error.
  The only code change is a contract comment plus a regression test,
  `TestCheckBluetoothDarwinUnsupportedStaysUnvalidated`, proving the macOS
  unsupported result is never green, keeps the backend name, forwards the
  configured adapter to the probe, and carries a reason.
- **No new controller, permission, or bonded-device facts** are reported.
  Doctor cannot show controller power, TCC permission, bonded counts, or
  KCD-paired counts because the platform status API does not exist yet.
- **No `bluetooth_status` IPC command and no `kcd bluetooth list`.** Both would
  require a backend status/bond-enumeration API that is not present. Adding
  them now would be dead CLI/IPC surface and could leak OS-bonded device names
  or addresses. The gap is documented instead of implemented.
- **Packaging**: the existing per-user LaunchAgent
  (`packaging/io.github.bethropolis.kcd.plist`, installed by
  `scripts/install-macos.sh`) remains the standalone-daemon test context. No
  second plist and no `packaging/launchd/` tree was added. The docs state that
  a launchd plist cannot carry `NSBluetoothAlwaysUsageDescription`, that the
  grant's behavior for this LaunchAgent is unverified, and that an app bundle
  would need usage strings plus a stable signing identity. KCDBar is not made
  required and does not proxy permission.
- **Docs updated**: `README.md`, `AGENTS.md`, `docs/MACOS_SUPPORT.md`,
  `docs/MACOS_TESTING.md`, `docs/CLI.md`, `docs/ARCHITECTURE.md`,
  `docs/PROTOCOL_COMPAT.md`, and `packaging/kcd.example.toml`. They now cover
  the OS bond versus KCD pairing distinction, the Android-only tested scope,
  the existing LaunchAgent path, the app-bundle permission question, and the
  "implemented but unverified" macOS status. No config keys, defaults, schema,
  IPC version, or events changed.
- **New test matrix**: [`MACOS_TEST_MATRIX.md`](MACOS_TEST_MATRIX.md) is a
  concrete, unexecuted checklist covering Phase 0 #1–#8, outgoing RFCOMM,
  incoming callback and the OS-bond gate, MTU/throughput, power/sleep/wake,
  doctor/CLI, and the Terminal / LaunchAgent / `.app` launch contexts. Every row
  starts as `NOT RUN`; it records expected results and the evidence to capture.

### Current-tree note

The docs use the directed "macOS backend implemented, native verification
pending" wording. A tree that still builds the Phase 2 macOS stub will report
the typed `ErrUnsupported` state in `kcd doctor` and daemon startup; that is the
expected honest fallback, not a verification pass. Do not flip a row to pass
from a cross-build, a probe binary, or a paired-device listing.

### Checks actually run in this container

Toolchain: `/tmp/kcd-go/go` (`go1.26.10 linux/arm64`); golangci-lint 2.11.0.

```text
gofmt -w internal/doctor && gofmt -l internal/doctor cmd/kcd internal/ipc pkg/client
  -> no output
go test -count=1 ./internal/doctor ./cmd/kcd ./internal/ipc ./pkg/client
  -> ok internal/doctor, cmd/kcd, internal/ipc, pkg/client
go vet ./...
  -> pass (no output)
golangci-lint run
  -> 0 issues
CGO_ENABLED=0 go build ./...
  -> pass
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./...
  -> pass
git diff --check
  -> pass
```

Not run: `-race` (no C compiler in this container), any native macOS framework
call, permission prompt, launchd/app-bundle run, RFCOMM connection, Android
test, MTU measurement, or sleep/wake check. Those are the matrix rows left for
the user; this report does not claim them.

## Phase 3–6 — macOS IOBluetooth backend (implemented, unverified)

Status: implemented and compile/test verified on Linux; **not natively
verified**. The user explicitly overrode the Phase 0 gate so this backend could
be written while the Mac/Android evidence is still outstanding. Every native
row remains `NOT RUN` in [`MACOS_TEST_MATRIX.md`](MACOS_TEST_MATRIX.md).

### Implemented

- New `internal/bluetooth/macbridge` package:
  - pure-Go policy/lifecycle layer for address conversion, bounded queues,
    callback tables, lifecycle state, incoming admission/address claims, and
    an `RFCOMMConn` `net.Conn` adapter;
  - CGO-free `purego/objc` bridge with framework/class/selector loading, a
    dedicated locked `CFRunLoop` thread, a sticky run-loop source, delegate
    class registration, callback dispatch, and autorelease-pool draining;
  - IOBluetooth device lookup/listing, paired/bond check, SDP query for the
    standard and byte-reversed KDE Connect UUIDs, RFCOMM open/read/write/close,
    MTU, channel address verification, and candidate power/notification hooks.
- `platform_darwin.go` now implements the shared `platform` seam:
  `Export`/`Register`/`Unregister`/`Unexport`/`WatchOwner`/`Dial`/`Close`.
  `newPlatform` returns a real backend when IOBluetooth loads; LAN continues on
  failure. `Bridge.Done` feeds owner loss so the shared manager clears
  `Available` if the run loop stops.
- Outgoing dial:
  - context-aware serialization, cancellation, and exactly-once result
    transfer; late results and shutdown races close the conn/channel;
  - `isPaired` OS-bond gate before SDP/RFCOMM;
  - cached-record fast path, then async SDP with one in-flight owner;
  - opened-channel address verification, MTU validation, and one delivery to
    the shared manager.
- `rfcommConn`: 1 MiB bounded ring, close-on-overflow, partial reads/writes,
  MTU/`0xffff` chunking, read/write deadlines, close during I/O, EOF-after-drain,
  and bounded write timeout/cleanup for a wedged radio.
- Review fixes: dial result/cancel/close leaks, context-aware dial gate, stale
  SDP attribution, write registry cleanup, `handleBadData` channel cleanup,
  ObjC device/channel retention, and `ErrUnsupported` classification (only
  framework-load failures map to unsupported).

### Deliberately not implemented / fail-closed

- **Incoming RFCOMM is disabled.** `IncomingSupportVerified = false`;
  `Register` does not publish an SDP record or channel-open notification.
  `EnableIncoming` returns a typed `ErrIncomingUnverified`. The trust helpers
  (`AdmitIncoming`, address claims) are tested, but the native callback order
  and SDP dictionary shape remain unproven. Treat macOS as **outgoing-only**.
- **Power/sleep/wake recovery is not armed.** `WatchPower` is a stub and
  `WatchOwner` only emits the measured initial controller state. Bluetooth off
  at startup, power-off, sleep/wake, and live-link loss require a daemon restart;
  a live link is not closed on power loss. No polling was added.
- **No `kcd bluetooth list`/daemon status API.** There is no OS-bond
  enumeration or structured controller/permission status command yet; docs
  record the gap instead of adding dead surface.
- **No synchronous RFCOMM write fallback.** Only the candidate
  `writeAsync:length:refcon:` path is implemented; if its completion is
  unreliable on hardware, writes fail via deadline/close rather than silently
  truncating.

### Unverified macOS APIs / assumptions

Framework paths (Foundation, CoreFoundation, IOBluetooth), `CFRunLoop*` and
`CFRunLoopSourceContext` layout, `IOBluetoothPreferenceGetControllerPowerState`,
`IOBluetoothAddServiceDict`/`RemoveServiceWithRecordHandle`/
`RegisterForChannelOpenNotifications`, `IOBluetoothDevice` paired/list/address/
pair/connect selectors, `performSDPQuery:uuids:`/`performSDPQuery:`/
`getServiceRecordForUUID:`/`getRFCOMMChannelID:`,
`IOBluetoothSDPUUID uuidWithBytes:length:`, RFCOMM open/read/write/close/MTU
selectors, delegate type encodings and callback signatures, address string
format, and channel/device retain-release lifetime. All are marked as candidate
in the source.

### Checks actually run

```text
gofmt -l internal/bluetooth internal/doctor        -> no output
go test -count=1 ./...                             -> all packages pass
go vet ./...                                       -> pass
golangci-lint run (v2.11.0)                        -> 0 issues
CGO_ENABLED=0 go build ./...                       -> pass
GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build ./... -> pass
GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build ./... -> pass
GOOS=darwin GOARCH=arm64 go vet ./internal/bluetooth/... -> pass
GOOS=darwin GOARCH=amd64 go vet ./internal/bluetooth/... -> pass
GOOS=darwin go list -deps ./internal/bluetooth/... | grep -Ei 'godbus|runtime/cgo' -> none
GOOS=darwin ... go test -c (bluetooth, macbridge)  -> compiled
```

Not run: `-race` (no C compiler in the container), the opt-in `KCD_BT_HW=1`
hardware test, and every native macOS/phone row in the matrix. Native ObjC
retain/release and async-write buffer ownership remain candidate behavior.

## Native preflight — Codex (2026-12-07)

Environment: macOS 27.2.1 (26B131), MacBook Air Mac14,2 (Apple M2), Go
1.27.4 darwin/arm64. HEAD was `43bc994`; during this run an uncommitted
Bluetooth status API change appeared in the shared working tree. Results below
describe the current tree, not earlier cached test results.

| Check | Result | Evidence |
|---|---|---|
| `adb version` | Pass | Android Debug Bridge 1.0.41, version 37.0.3-16887417 at `/opt/homebrew/bin/adb`. |
| `adb devices -l` / required `adb logcat` | Blocked | ADB server cannot bind its local TCP listener: `could not install *smartsocket* listener: Operation not permitted`; `logcat` then reports it cannot connect to the daemon. No Android logs were collected. |
| Throwaway IOBluetooth paired-device list | Blocked | `/tmp/kcd-bt-spike/spike -mode=list` reported `paired devices: 0` in this execution context. No target was supplied to SDP. |
| IOBluetooth power query / `KCD_BT_HW=1` probe | Fail in this context | `-mode=power` returned `controller power state: 0`; `TestHardwareBridge` stopped at `Probe: macbridge: Bluetooth controller is powered off`. System Settings state could not be independently checked here. |
| `go test ./internal/bluetooth/...` | Fail on current working tree | `darwinPlatform` does not implement the newly added `platform.Status` method. |
| `go test -count=1 ./internal/bluetooth/macbridge` | Fail on current working tree | `IncomingSupportVerified` is redeclared in `incoming.go` and `bridge_darwin.go`. |
| Targeted daemon Bluetooth tests | Fail on current working tree | Build stops on the missing Darwin `Status` implementation. |
| `go vet ./...` | Fail on current working tree | Same missing Darwin `Status` implementation. |
| Darwin arm64 build | Fail on current working tree | Same missing Darwin `Status` implementation. |
| Darwin amd64 build | Fail on current working tree | Duplicate `IncomingSupportVerified`. |

Before the working-tree status API changes appeared, the focused Bluetooth and
daemon tests and targeted vet completed successfully. Do not treat those cached
passes as verification of the later tree. No SDP query, RFCOMM dial, MTU test,
daemon connect/pair, or Android log inspection ran. The current failures and
ADB sandbox limitation are also recorded in `bridge.md`. No incoming or
recovery row is passed.

## Current-commit test rerun — Codex (2026-12-08)

Environment: macOS 27.2.1 (26B131), MacBook Air Mac14,2 (Apple M2), Go
1.27.4 darwin/arm64. Commit under test: `b415445`.

| Check | Result | Notes |
|---|---|---|
| `go test -count=1 ./...` | Fail in managed sandbox | `internal/bluetooth` and `internal/bluetooth/macbridge` pass. CLI/daemon/IPC/transport/SFTP/share/client tests that need Unix or TCP sockets fail with `operation not permitted`; advertise-only tests time out when broadcast sockets cannot start. The paused-player CLI stub cases also fail after their Unix IPC stub cannot bind. |
| `go vet ./...` | Pass | No diagnostics. |
| `golangci-lint run` | Pass | `0 issues`; cache persistence warnings because the home cache is not writable here. |
| `CGO_ENABLED=0 go build ./...` | Pass | Go emitted a non-fatal module stat-cache write warning. |
| Darwin arm64/amd64 `CGO_ENABLED=0 go build ./...` | Pass | Both exit 0 with the same non-fatal module stat-cache warning. |
| `KCD_BT_HW=1 go test -count=1 -v ./internal/bluetooth/macbridge -run '^TestHardwareBridge$'` | Blocked at probe | `Probe: macbridge: Bluetooth controller is powered off`; no paired-device or RFCOMM step ran. |
| `/tmp/kcd-bt-spike/spike -mode=list` / `-mode=power` | Blocked | `paired devices: 0`, `controller power state: 0`; `system_profiler` returned `controllerInfo == nil`. |
| `adb devices -l` / KDE Connect logcat | Blocked | ADB 37.0.3 is installed, but its local server cannot bind port 5037 (`Operation not permitted`). No phone logs were collected. |
| `kcd bluetooth list` | Blocked | The command exists, but no daemon is running and the sandbox denies IPC socket connection. Help confirms `status` is an alias for `list`. |
| `kcd doctor --config /tmp/kcd-bt-enabled.toml` and `KCD_CONFIG=/tmp/kcd-bt-enabled.toml kcd doctor` | Finding | Both runs report the default config missing and show `✓ Bluetooth (IOBluetooth)` from default disabled settings. `doctor.Run()`/`checkBluetooth()` reload `config.DefaultConfigPath()` instead of the selected CLI config, so the enabled-controller error could not be tested and the custom config is ignored by doctor. |

No native SDP query, RFCOMM dial, connect/pair, MTU, incoming, sleep/wake, or
LaunchAgent/.app permission check ran. Do not mark those rows passed. The
current automated full-suite failures are environmental socket denials; the
doctor config-selection behavior is a separate actionable issue for review.

### Final-tree reconciliation — OpenCode

The compile failures in the Mac preflight above were from a mid-write tree: the
`Status` API and incoming constants were still being added while Codex ran.
After the final commits, the Linux suite, vet, lint, Linux build, and Darwin
arm64/amd64 builds all pass, and `darwinPlatform` implements `Status`. Codex
should re-sync the final commit and rerun the preflight before recording any
native result.

The ADB failure was a sandbox limitation (`smartsocket` listener denied), not an
adb install problem; run `adb` from a normal Terminal. The zero paired devices /
controller power 0 reading means the radio or phone was not visible in that
execution context. No native Bluetooth row has passed.

### Doctor config-path fix (2026-12-08)

Codex found that `kcd doctor --config <path>` and `KCD_CONFIG` were ignored:
the doctor helpers reloaded `config.DefaultConfigPath()`. Fixed in `7cfb9ae`;
`doctor.Run` now accepts the selected path, the CLI passes `configPathFor(cmd)`,
and the config/cert/TCP/SFTP/Bluetooth checks use it. Added a selected-path
regression test. Rerun the controller-off check with an enabled temporary
config to exercise the real probe failure.

### Doctor config-path retest — Codex (2026-12-08)

Retested on HEAD `ce12341`, macOS 27.2.1 (26B131), Go 1.27.4 darwin/arm64.
`go test -count=1 ./internal/doctor` passes, `go vet ./...` passes, and
`CGO_ENABLED=0 go build -o /tmp/kcd-native-current ./cmd/kcd` produced a Mach-O
arm64 executable.

Both `/tmp/kcd-native-current --config /tmp/kcd-bt-enabled.toml doctor` and
`KCD_CONFIG=/tmp/kcd-bt-enabled.toml /tmp/kcd-native-current doctor` now honor
the temporary config: `config file readable` passes, the TCP probe uses port
1740, and `Bluetooth (IOBluetooth)` fails with the actionable reason
`Bluetooth controller is powered off`. The doctor command exits 1 overall
because daemon IPC and TCP/UDP socket probes are denied by this shell; the
Bluetooth controller-off result itself is correctly reported.

ADB was retried: the server still cannot bind port 5037 (`Operation not
permitted`), so logcat remains unavailable. IOBluetooth still reports zero
paired devices and power state 0. No SDP/RFCOMM query ran and no native
Bluetooth row passed.

## Corrected SDP probe rerun — Codex (2026-12-08)

Synced the single-file Appendix A source from the current tree and attempted
the prescribed probe. The first run crashed before a Bluetooth request because
that source passed a C string to `deviceWithAddressString:`. Fixed the sample
to create an `NSString`, rebuilt it, and retried. The rebuilt device list still
shows `paired devices: 0`. The SDP run reports:

```text
device paired=false connected=false
querying all services
performSDPQuery ret=0x0
run-loop timeout; stopping
```

No completion callback or service-record output arrived. Because this process
does not see the target as OS-paired, this run does not establish whether KDE
Connect advertises either UUID; do not infer Android service state from it.
No RFCOMM channel was opened. The user-reported Terminal run that received
`sdpQueryComplete status=0` is a separate successful callback observation; the
current sandboxed run could not reproduce it. See `bridge.md` for the exact
context and next blocker.

### SDP service and RFCOMM channel confirmed (2026-12-08)

The corrected Appendix A probe on the user's Terminal (HEAD `a4c1ca8`) found the
KDE Connect service:

```text
uuid=185f3df432684e3f9fcad4d5059915bd record=0x7cfb0349c0
  getRFCOMMChannelID status=0 channel=4
services=17 (includes ServiceName: KDE Connect, RFCOMM ChannelID: 4)
```

The SDP completion callback fired with status 0, and the standard UUID record
resolved to channel 4. The daemon's remaining connect timeout is therefore in
`openRFCOMMChannelAsync` or the 15 s budget, not service discovery. The next
checks are a direct probe open on channel 4 and daemon debug-stage logs; no
native transport row is passed yet.

## Connect-first baseband step implemented (2026-12-10)

Implements the proposal in
[`CONNECT_FIRST_PROPOSAL.md`](CONNECT_FIRST_PROPOSAL.md) inside the production
dial path.

- `runtimeAPI.openBasebandConnection` wraps the SDK-verified synchronous
  overload `openConnection:withPageTimeout:authenticationRequired:` (nil
  target, 16,000 HCI slots = 10 s, authentication disabled because the OS bond
  already authenticated the link).
- `Bridge.ensureBaseband` runs between the OS-pair check and SDP in
  `startDial`. It skips the selector when `isConnected` is already true, checks
  cancellation before and after the synchronous call, and fails with
  `ErrConnectFirst` on a nonzero `IOReturn` or when `isConnected` is still
  false. Status 0 alone is not treated as a link.
- `Bridge` holds the two IOBluetooth calls as seams bound in `Open`, so the
  decision logic is testable without a radio.
- `TestHardwareConnectFirst` now exercises `ensureBaseband` instead of its own
  inline copy of the selector call.

Checks actually run (macOS arm64, Go 1.27.4):

- `gofmt -l .` clean; `go vet ./...` pass; `CGO_ENABLED=0 go build ./...` pass.
- `CGO_ENABLED=0 go test ./internal/bluetooth/...` pass.
- `CGO_ENABLED=1 go test -p 1 -race -count=1 ./...` pass.
- `golangci-lint run ./internal/bluetooth/...` has no new issues (two
  pre-existing ones remain: a `staticcheck` S1039 in
  `hardware_lifecycle_darwin_test.go` and `unparam` on the unused `delegate`
  parameter of `logDelegateDiagnostics`).

Not run: native hardware checks. The paired phone was not visible in this
session (`blueutil --paired` empty, `adb devices` empty), so the
connect-first-from-disconnected and already-connected repetitions with mux
version/credit exchange remain for the user's Mac.

## Close-completion tracking (2026-12-11)

Implemented the close-ordering fix suggested by the 2026-12-09 native review:

- `CloseChannel` now keeps the retained IOBluetooth channel/device alive while
  issuing the native close, waits (3 s bound) for `rfcommChannelClosed`, and
  falls back to forgetting the channel on the loop thread only on timeout.
- A pending close is registered in `Bridge.closing`; `Dial` waits for a prior
  close to the same address before starting SDP, so opens cannot overlap a
  closing channel.
- Unit coverage in `close_wait_darwin_test.go`.

Checks: gofmt, vet, build, full `-race` suite and Bluetooth lint pass (two
pre-existing lint findings remain). Hardware repetitions still show the
intermittent phone-side mux failure: of the latest three back-to-back runs, one
passed and two failed after RFCOMM open; earlier disconnected-start runs passed
twice with `ensureBaseband` establishing the link. Details in `bridge.md`.

## SDP-cache workstreams: E1 and WS-F (2026-12-11)

Per the decision in `bridge.md` and
[`docs/plans/macos-bluetooth-sdp-cache.md`](../../plans/macos-bluetooth-sdp-cache.md):

### E1 / WS-E: SDP-completion diagnostics

`handleSDPComplete` now logs one sanitized line per completion:

```text
macbridge: sdp complete status=<IOReturn> elapsed_ms=<n> kde_uuid_present=<bool> rfcomm_channel=<n>
```

`elapsed_ms` is measured from the dial start; the line contains no addresses,
names or descriptions. `resolveService` now distinguishes "no KDE Connect
service record" from "record present but no RFCOMM channel" so `kde_uuid_present`
is meaningful. Native run against the paired itel RS4 (KDE Connect restarted
immediately before, channel possibly rotated):

```text
macbridge: sdp complete status=0 elapsed_ms=0 kde_uuid_present=true rfcomm_channel=4
```

`elapsed_ms=0` cannot be a live over-air SDP query, so this is macOS serving its
cached database; the dial then failed waiting for the phone version frame. The
phone's accept-time channel line was not retained in logcat, so the
resolved-vs-actual channel comparison remains for the user's next run. Earlier
runs showed the same dial passing immediately after a Mac radio cycle with the
phone untouched.

### WS-F: IOBluetooth SDK header review

[`SDP_API_REVIEW.md`](SDP_API_REVIEW.md) records the header facts: there is no
documented public API to invalidate cached SDP records, `performSDPQuery:` is
the only documented refresh, `closeConnection` is documented only as
synchronous baseband teardown, and
`openL2CAPChannelAsync:withPSM:delegate:` plus the optional
`IOBluetoothL2CAPChannelDelegate` selectors are documented for an own-SDP
client over PSM 1.

Checks after the E1 change: `gofmt -l .` clean, `go vet ./...`,
`CGO_ENABLED=0 go build ./...`, and
`CGO_ENABLED=1 go test -p 1 -race -count=1 ./internal/bluetooth/...` all pass.

## WS-G: own SDP client (2026-12-11)

Implemented per `docs/plans/macos-bluetooth-sdp-cache.md`.

### Pure-Go package `internal/bluetooth/sdp`

- Encodes ServiceSearchAttributeRequest for one 128-bit service UUID and the
  ProtocolDescriptorList attribute, including continuation state.
- Decodes ServiceSearchAttributeResponse (one attribute-list byte count, list,
  continuation state), follows continuations with a cap, and extracts the
  RFCOMM channel from the protocol descriptor list.
- Bounded data-element parser (response size, element count, nesting depth,
  continuation bytes/count); malformed input returns typed errors
  (`ErrMalformed`, `ErrPDU`, `ErrTransaction`, `ErrContinuation`,
  `ErrPeerError`).
- Table tests with hand-built fixtures plus a fuzz target. The decoder was
  corrected after a real server response showed the response carries a single
  attribute-list length field (matching AOSP `sdp_server.cc`), not the two
  fields in the first fixture design.

### Darwin half in `macbridge`

- Own SDP over L2CAP PSM 1 replaces `performSDPQuery:` in `startDial` (single
  path, no fallback): synchronous `openL2CAPChannelSync:withPSM:delegate:`,
  `setDelegate:` (the SDK documents the open cannot complete without a data
  listener), bounded request/continuation exchange, and close tracked through
  the existing close-wait set so a same-address dial cannot overlap it.
- Delegate methods `l2capChannelOpenComplete:status:`,
  `l2capChannelData:data:length:`, `l2capChannelClosed:` and
  `l2capChannelWriteComplete:refcon:status:` are registered and their
  encodings logged (`v@:@i`, `v@:@^vQ`, `v@:@`, `v@:@^vi`).
- `SplitSDPPDU` reassembles a PDU that arrives in fragments; every length is
  capped at `sdp.MaxResponseBytes`.

### Hardware evidence and open blocker

On the paired itel RS4 after a Mac Bluetooth power cycle, the L2CAP channel,
delegate, write and data callbacks all work and a wildcard reference request is
answered normally. The KDE Connect UUID request, however, receives an SDP
ErrorResponse with code 0x0003 (invalid syntax) from the phone, while
equivalent 16-bit-UUID requests succeed on the same connection. The itel's SDP
server is therefore rejecting the 128-bit UUID search pattern specifically; the
cause is not established and is not claimed. The TECNO and Realme were
unreachable at Bluetooth baseband during this run, so the cross-stack check is
still pending.

Because the own-SDP path is now the only dial path, `connect --bluetooth` to
the itel currently fails at this SDP request until the phone-side rejection is
understood. LAN is unaffected. Do not claim Bluetooth verified.

Checks: `gofmt -l .` clean, `go vet ./...`, CGO-disabled Linux and Darwin
arm64/amd64 builds, full `CGO_ENABLED=1 go test -p 1 -race -count=1 ./...`, and
`golangci-lint run ./internal/bluetooth/...` with 0 issues.

## Browse-and-filter own SDP (2026-12-11)

Implemented `docs/plans/macos-bluetooth-sdp-cache.md` §8 (H1-H4).

- `internal/bluetooth/sdp`: generalized request encoder
  (`BrowseServicesRequest` for PublicBrowseRoot 0x1002 with attribute range
  0x0000-0xFFFF), incremental `RecordDecoder` across continuation PDUs,
  `FindRFCOMMService` with `ErrNoService`/`ErrAmbiguousService`, and correct SDP
  data-element type descriptors plus data-element attribute IDs. The two type
  bugs explained the earlier phone ErrorResponse 0x0003.
- `macbridge`: browse request wired into `startDial`; RFCOMM open runs only
  after the SDP L2CAP close callback; L2CAP close tracking on every exit;
  bounded close wait in `Bridge.Close`; symbolic IOReturn names; `ErrDialTimeout`
  with the documented radio-reset recovery.
- Hardware on the itel RS4: a real 208 ms SDP query resolved the KDE UUID and
  channel 4, the full mux exchange passed, and `TestHardwareProtocolExchange`
  received the peer identity (first time). Repeatability still fails after the
  first session: L2CAP open and close callbacks stop arriving until a Mac
  Bluetooth power cycle. That is the open session-state blocker, not request
  encoding.

## Repeat-session experiment (2026-12-11)

Implemented X0-X4 from `docs/plans/macos-bluetooth-sdp-cache.md` §9:

- X0: PacketLogger/HCI-snoop capture recipe in `internal/bluetooth/HARDWARE_TESTING.md`.
- X1: opt-in `TestHardwareRepeatSessions` (single bridge / new bridge per
  iteration / proactive teardown) and `run_recovery_ladder.sh`.
- X2: `TeardownAddress` baseband teardown test hook using the documented
  disconnect notification.
- X3: `ErrAmbiguousService` kept; the error lists channel and record handle.
- X4: audit only; daemon shutdown already awaits Bluetooth close callbacks.

Hardware result: s single 4.8 s exchange passed, then iteration 2 failed at the
identity write in the single-bridge variant; the new-bridge variant failed at
Dial; the proactive-teardown variant, run alone, also passed once and failed on
iteration 2. No variant recovers a second session. Per the plan's decision
tree: keep the Bluetooth link long-lived, keep LAN primary, document the
limit, and use the X0 captures for an Apple Feedback. The §6 acceptance is not
met.

## M1-M4: Bridge teardown diff, lifecycle experiments, daemon check (2026-12-12)

Implemented plan §10 tasks M1-M4 on the itel RS4 (hardware rules: KDE Connect
restarted on the phone, ~45 s wait, one experiment per Mac radio cycle).

- **M1 (diff + fix):** `Bridge.Close`'s pending-dial cleanup sent native
  channel closes from the caller's goroutine; they now run inside Close's
  run-loop job (inline only if the loop is already dead, matching
  `cancelDial`). The incoming-notification unregister path was already
  correct per the SDK header (the object is invalid after `unregister`, so
  no release follows). A second defect found while running M2: cancelling a
  never-opened SDP L2CAP channel registered a closing wait whose callback
  never arrives, blocking every later dial to that address on the Bridge
  forever. `closeSDPChannel`/`cancelPendingDials` now track whether the SDP
  open completed (`sdpOpened`) and register the wait only then. Fake tests
  cover Close with a pending SDP dial and the opened-state hygiene.
- **M2 (experiments):** new opt-in tests (`hardware_bridge_lifecycle_darwin_test.go`)
  and `run_bridge_lifecycle.sh`. Results in `HARDWARE_TESTING.md`: clean exit,
  SIGKILL, and never-dialed clean close all leave the next client's first SDP
  open hanging; a 15 s pause after a clean close avoids it, but a cancelled
  hung dial re-poisons the same Bridge even after a 20 s wait. Variant (c)
  was not run (see the table note there).
- **M3 (daemon):** real daemon (temp XDG sandbox, copied config/state):
  first start auto-connected over Bluetooth; phone Bluetooth drop/restore
  reconnected in-process with no dial timeouts; after a daemon restart the
  connect attempt timed out with `ErrDialTimeout`.
- **M4 (handshake safety):** `HandleBluetoothConnection` already sent our
  identity before validating the peer's. Added a 3 s settle
  (`bluetoothHandshakeFailureSettle`) before returning post-exchange
  handshake errors, so the caller's close cannot abort Android's identity
  parse the way the early-close test bug did.

Automated checks: gofmt clean, vet clean, Linux/Darwin/arm64 builds,
`CGO_ENABLED=1 go test -p 1 -race -count=1 ./...` exit 0 (45 packages),
Bluetooth+daemon lint 0 issues.

Open decision for review: a restarted daemon's first Bluetooth dial can hang
until a Mac Bluetooth toggle, and same-Bridge retries do not heal it (M2e).
Options: document the toggle (done in `docs/MACOS_TESTING.md`) or reopen the
Bridge after an `ErrDialTimeout` in the platform layer. The §6 acceptance
(5 consecutive across daemon restarts without a radio cycle) is not met.

## Final wiring (A-E, 2026-12-12)

Per `docs/plans/macos-bluetooth-wiring.md`, after the link-refresh fix
(Claude) made daemon restarts pass 5/5 on the itel RS4. Decisions D1-D5
applied: refresh is default behaviour (no config key), no silent retries
inside macbridge, outgoing-only, no polling/private APIs, LAN primary.

- **A. Shutdown settle:** the handshake failure settle now survives ctx
  cancellation (`WithoutCancel` + own timeout) and also covers the
  read-error-after-write and post-exchange-cancel paths; successful
  handshakes skip it. Timing tests added. (Manager.Close also settles 3 s
  before closing established links.)
- **B. Reconnect policy:** `bluetooth.ClassifyDialError` maps typed errors
  to actions. Link-refresh/inherited failures retry quietly at debug;
  ambiguous-service warns once per cause naming both channels; not-paired/
  not-powered exits the loop until the availability handler fires (backoff
  not consumed). Defaults unchanged; the 2 s initial backoff vs ~30 s phone
  wedge tradeoff is recorded in `docs/PERFORMANCE.md`.
- **C. Power recovery:** `IOBluetoothHostControllerPoweredOn/OffNotification`
  verified empirically on the default `NSNotificationCenter` (retained
  default controller required; dedicated non-main loops do not receive it).
  Power-off fails pending dials with `ErrNotPowerOn` and clears link
  ownership; power-on resumes via the existing availability path. A daemon
  smoke (radio cycle with daemon running) showed pause/resume working,
  but end-to-end BT reconnect after the cycle did not complete within
  ~2.5 min of retries (refresh vs. the phone re-raising the ACL) — plan §3
  row 4 stays user acceptance. Sleep/wake is not wired or claimed.
  **Correction (later same day):** with LAN physically off (Mac Wi-Fi
  power off, restored after) and the device persisted as a Bluetooth
  target, the daemon reconnected over Bluetooth after **4/4** Mac
  controller power cycles with no daemon restart, zero dial timeouts or
  refresh errors, and no crashes (the earlier power-off SIGSEGV is fixed
  by Claude's `channelKnown` gate). The earlier smoke failures were LAN
  preemption (at power-off the disconnect path chooses the LAN loop
  because BT is unavailable at that instant; LAN then wins and excludes
  BT) plus a persisted `transport=tcp` device never being a BT startup
  target — not the power watcher. Refresh is also now bounded to one
  teardown per availability generation (power-on bumps the generation);
  after a power cycle no refresh runs at all (`powerCycled`).
- **D. Surface:** doctor names `Bluetooth (IOBluetooth)` with measured
  power/paired-count and permission remedy text; `bluetooth.status` gained
  additive `lastDialError` (class label only, sanitized) and per-device
  `linkOwned` (darwin-filled, omitted when false; absent on Linux); CLI
  prints them only when present; IPC docs/schema updated. KCDBar compat:
  both fields are optional — absence means unknown/none, not an error.
- **E. Cleanup/docs:** stale-open experiment test removed; `TeardownAddress`
  documented as the product mechanism behind link refresh; README,
  AGENTS Known Gaps, ARCHITECTURE, example config comments, and
  MACOS_TESTING updated (validated on one Android phone; refresh
  profile-drop caveat; ~40 s rule after failed/killed attempts).

Verification: gofmt clean, vet (host + linux) clean, full golangci-lint
0 issues, `CGO_ENABLED=1 go test -p 1 -race -count=1 ./...` exit 0
(45 packages), integration tests pass, Linux arm + darwin arm64 builds
pass, `go mod tidy` clean. Hardware in this round: protocol exchange ×5
sequential new processes passed attempt 1 each; daemon restarts ×3
(sandbox) connected attempt 1 with zero timeouts; radio-cycle smoke
showed C pause/resume but no completed BT reconnect (above). Plan §3
acceptance rows remain for the user; nothing here claims them.
