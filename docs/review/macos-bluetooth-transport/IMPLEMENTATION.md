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

This checkout can answer the source questions but cannot run the spike: the host
is a Linux container with no macOS frameworks, no Bluetooth adapter, no Android
phone, and no Go toolchain. Therefore **no go/no-go is issued here**. The
decision table below is the evidence template; the user must run the harness on
macOS with a paired Android phone and paste the results back.

Do not start Phase 3 (Objective-C bridge) until questions 1, 3, 4, and 6 have
real evidence. Phase 1 is independent of the spike and can be approved
separately.

## Host and baseline

| Item | Value |
|---|---|
| Host OS | Linux `7.2.12-orbstack-00394-gbecdd6130068` aarch64 (container) |
| Go toolchain | absent (`go: command not found`) |
| Swift/Xcode | absent |
| IOBluetooth / CoreFoundation | unavailable |
| Bluetooth adapter | unavailable |
| Android phone | unavailable |
| Checkout | `faw7an/kcd` `main` at `6b5bdc3` plus local planning docs |

Commands attempted:

```text
$ go version
bash: go: command not found
$ uname -a
Linux ... 7.2.12-orbstack-00394-gbecdd6130068 ... aarch64 GNU/Linux
```

Consequences:

- `go test ./...`, `go vet ./...`, `golangci-lint run`, and both static builds
  are **not run**. Run them on the Mac and record the exact versions.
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
./spike -mode=power
```

The first IOBluetooth call triggers the permission prompt (or is denied). That
is question 3's first data point.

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
//   go mod init kcdbtspike
//   go get github.com/ebitengine/purego@v0.11.3
//   go build -o spike .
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
)

var (
	objc     uintptr
	ioBT     uintptr
	cf       uintptr
	msgSend  uintptr

	objcGetClass          uintptr
	selRegisterName       uintptr
	objcAllocateClassPair uintptr
	classAddMethod        uintptr
	objcRegisterClassPair uintptr

	cfRunLoopGetCurrent uintptr
	cfRunLoopRun        uintptr
	cfRunLoopStop       uintptr

	ioBTPowerState uintptr

	delegateClass uintptr
	// Keep the Go callbacks reachable for the process lifetime.
	callbacks = []any{openComplete, channelData, channelClosed}
	// Keep every C string alive; cstr returns a uintptr, which the GC does not
	// treat as a reference.
	cstrings []*byte
)

func fatal(v any) {
	fmt.Fprintln(os.Stderr, "spike:", v)
	os.Exit(1)
}

func dlopen(path string) uintptr {
	h, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		fatal(err)
	}
	return h
}

func dlsym(h uintptr, name string) uintptr {
	p, err := purego.Dlsym(h, name)
	if err != nil {
		fatal(err)
	}
	return p
}

func call(fn uintptr, args ...uintptr) uintptr {
	r, _, _ := purego.SyscallN(fn, args...)
	return r
}

func cstr(s string) uintptr {
	p, err := syscall.BytePtrFromString(s)
	if err != nil {
		fatal(err)
	}
	cstrings = append(cstrings, p)
	return uintptr(unsafe.Pointer(p))
}

func sel(name string) uintptr {
	return call(selRegisterName, cstr(name))
}

func class(name string) uintptr {
	return call(objcGetClass, cstr(name))
}

func msg(recv, selector uintptr, args ...uintptr) uintptr {
	all := make([]uintptr, 0, 2+len(args))
	all = append(all, recv, selector)
	all = append(all, args...)
	return call(msgSend, all...)
}

func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	var b []byte
	for i := uintptr(0); ; i++ {
		c := *(*byte)(unsafe.Pointer(p + i))
		if c == 0 {
			break
		}
		b = append(b, c)
	}
	return string(b)
}

func load() {
	objc = dlopen("/usr/lib/libobjc.A.dylib")
	ioBT = dlopen("/System/Library/Frameworks/IOBluetooth.framework/IOBluetooth")
	cf = dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation")

	msgSend = dlsym(objc, "objc_msgSend")
	objcGetClass = dlsym(objc, "objc_getClass")
	selRegisterName = dlsym(objc, "sel_registerName")
	objcAllocateClassPair = dlsym(objc, "objc_allocateClassPair")
	classAddMethod = dlsym(objc, "class_addMethod")
	objcRegisterClassPair = dlsym(objc, "objc_registerClassPair")

	cfRunLoopGetCurrent = dlsym(cf, "CFRunLoopGetCurrent")
	cfRunLoopRun = dlsym(cf, "CFRunLoopRun")
	cfRunLoopStop = dlsym(cf, "CFRunLoopStop")

	ioBTPowerState = dlsym(ioBT, "IOBluetoothPreferenceGetControllerPowerState")
}

func list() {
	arr := msg(class("IOBluetoothDevice"), sel("pairedDevices"))
	n := int(msg(arr, sel("count")))
	fmt.Printf("paired devices: %d\n", n)
	for i := 0; i < n; i++ {
		dev := msg(arr, sel("objectAtIndex:"), uintptr(i))
		fmt.Printf("  %s  %s  paired=%v\n",
			goString(msg(dev, sel("addressString"))),
			goString(msg(dev, sel("name"))),
			msg(dev, sel("isPaired")) != 0)
	}
}

func newDelegate() uintptr {
	if delegateClass == 0 {
		delegateClass = call(objcAllocateClassPair, class("NSObject"), cstr("KCDBTDelegate"), 0)
		if delegateClass == 0 {
			fatal("objc_allocateClassPair returned nil")
		}
		add := func(name string, imp uintptr, types string) {
			call(classAddMethod, delegateClass, sel(name), imp, cstr(types))
		}
		add("rfcommChannelOpenComplete:status:", purego.NewCallback(openComplete), "v@:@i")
		add("rfcommChannelData:data:length:", purego.NewCallback(channelData), "v@:@^vQ")
		add("rfcommChannelClosed:", purego.NewCallback(channelClosed), "v@:@")
		call(objcRegisterClassPair, delegateClass)
	}
	return msg(msg(delegateClass, sel("alloc")), sel("init"))
}

func open(addr string, channel int) {
	dev := msg(class("IOBluetoothDevice"), sel("deviceWithAddressString:"), cstr(addr))
	if dev == 0 {
		fatal("deviceWithAddressString: returned nil")
	}
	fmt.Printf("device paired=%v\n", msg(dev, sel("isPaired")) != 0)

	var ch uintptr
	delegate := newDelegate()
	ret := msg(dev, sel("openRFCOMMChannelAsync:withChannelID:delegate:"),
		uintptr(unsafe.Pointer(&ch)), uintptr(channel), delegate)
	fmt.Printf("openRFCOMMChannelAsync ret=%#x channel=%#x\n", ret, ch)
}

func openComplete(self, cmd, channel, status uintptr) {
	fmt.Printf("callback openComplete status=%d channel=%#x\n", int32(status), channel)
	if int32(status) != 0 {
		return
	}
	payload := []byte("KCD-BT-PROBE\n")
	ret := msg(channel, sel("writeAsync:length:refcon:"),
		uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)), 0)
	fmt.Printf("writeAsync ret=%#x len=%d\n", ret, len(payload))
	runtime.KeepAlive(payload)
}

func channelData(self, cmd, channel, data, length uintptr) {
	b := unsafe.Slice((*byte)(unsafe.Pointer(data)), int(length))
	fmt.Printf("callback data len=%d %q\n", len(b), string(b))
}

func channelClosed(self, cmd, channel uintptr) {
	fmt.Printf("callback closed channel=%#x\n", channel)
}

func runLoop(timeout time.Duration, setup func()) {
	ready := make(chan uintptr, 1)
	done := make(chan struct{})
	go func() {
		runtime.LockOSThread()
		rl := call(cfRunLoopGetCurrent)
		ready <- rl
		setup()
		call(cfRunLoopRun)
		close(done)
	}()
	rl := <-ready
	select {
	case <-done:
	case <-time.After(timeout):
		fmt.Println("run-loop timeout; stopping")
		call(cfRunLoopStop, rl)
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
		fmt.Printf("controller power state: %d\n", call(ioBTPowerState))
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

- `purego.SyscallN` is used for every C call so variadic `objc_msgSend` does not
  need a generated signature. If the version in use does not export it, report
  the exact compile error rather than guessing.
- `objc_msgSend` must be called on the same locked run-loop thread as the
  IOBluetooth objects. The `open` path does this; `list`/`power` do not need a
  run loop.
- The delegate `types` strings are candidates (`v@:@i`, `v@:@^vQ`, `v@:@`).
  Confirm them with `class_getTypeEncoding`/`method_getTypeEncoding` if a
  callback does not fire.
- `writeAsync:length:refcon:` takes a `UInt16` length on some SDKs. The spike
  passes `uintptr`; if the call corrupts, cast explicitly and record the SDK
  behavior.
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

Run the harness on the Mac and fill the decision table. Then stop for review
before any Phase 1 or Phase 3 work.
