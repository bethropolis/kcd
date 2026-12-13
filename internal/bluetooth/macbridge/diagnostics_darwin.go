//go:build darwin

package macbridge

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	"github.com/bethropolis/kcd/internal/log"
)

// stderrDiagnostics gates the stderr diagnostics in this file. Off by
// default: callback traces, the codesigning identity, and the parent
// process name must not reach production stderr. Opt in with
// KCD_BT_HW_DEBUG=1 or EnableStderrDiagnostics (the hardware harness).
var stderrDiagnostics atomic.Bool

func init() {
	if os.Getenv("KCD_BT_HW_DEBUG") == "1" {
		stderrDiagnostics.Store(true)
	}
}

// EnableStderrDiagnostics turns the opt-in stderr diagnostics on.
func EnableStderrDiagnostics() {
	stderrDiagnostics.Store(true)
}

var callbackDiag struct {
	sync.Once
	current      func() uintptr
	main         func() uintptr
	copyMode     func(uintptr) uintptr
	release      func(uintptr)
	stringToUTF8 func(uintptr, unsafe.Pointer, int, uint32) int8
	threadID     func(uintptr, *uint64) int32
}

func initCallbackDiagnostics() {
	callbackDiag.Do(func() {
		cf, err := purego.Dlopen(coreFoundationFramework, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		for _, binding := range []struct {
			name   string
			target any
		}{
			{"CFRunLoopGetCurrent", &callbackDiag.current},
			{"CFRunLoopGetMain", &callbackDiag.main},
			{"CFRunLoopCopyCurrentMode", &callbackDiag.copyMode},
			{"CFRelease", &callbackDiag.release},
			{"CFStringGetCString", &callbackDiag.stringToUTF8},
		} {
			symbol, e := purego.Dlsym(cf, binding.name)
			if e != nil {
				return
			}
			purego.RegisterFunc(binding.target, symbol)
		}
		lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err == nil {
			if sym, e := purego.Dlsym(lib, "pthread_threadid_np"); e == nil {
				purego.RegisterFunc(&callbackDiag.threadID, sym)
			}
		}
	})
}

// logCallback deliberately uses no Bridge state: callbacks call it before
// loading activeBridge, which is the race being diagnosed.
func logCallback(name string) {
	if !stderrDiagnostics.Load() {
		return
	}
	initCallbackDiagnostics()
	var tid uint64
	if callbackDiag.threadID != nil {
		_ = callbackDiag.threadID(0, &tid)
	}
	var current, main uintptr
	mode := "<unavailable>"
	if callbackDiag.current != nil && callbackDiag.main != nil {
		current, main = callbackDiag.current(), callbackDiag.main()
		mode = "<default>"
		if callbackDiag.copyMode != nil {
			if m := callbackDiag.copyMode(current); m != 0 {
				if callbackDiag.stringToUTF8 != nil {
					var buffer [512]byte
					if callbackDiag.stringToUTF8(m, unsafe.Pointer(&buffer[0]), len(buffer), 0x08000100) != 0 {
						mode = strings.TrimRight(string(buffer[:]), "\x00")
					}
				}
				if callbackDiag.release != nil {
					callbackDiag.release(m)
				}
			}
		}
	}
	fmt.Fprintf(os.Stderr, "macbridge: callback name=%s thread=%d main_run_loop=%t mode=%q\n", name, tid, current != 0 && current == main, mode)
}

func logRunLoopThreadID() {
	if !stderrDiagnostics.Load() {
		return
	}
	initCallbackDiagnostics()
	var tid uint64
	if callbackDiag.threadID != nil {
		_ = callbackDiag.threadID(0, &tid)
	}
	var current, main uintptr
	if callbackDiag.current != nil {
		current = callbackDiag.current()
	}
	if callbackDiag.main != nil {
		main = callbackDiag.main()
	}
	fmt.Fprintf(os.Stderr, "macbridge: runloop thread=%d main_run_loop=%t\n", tid, current != 0 && current == main)
}

func logProcessIdentity() {
	if !stderrDiagnostics.Load() {
		return
	}
	executable, _ := os.Executable()
	parent := os.Getppid()
	var processName [256]byte
	name := "<unavailable>"
	if proc, err := purego.Dlopen("/usr/lib/libproc.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
		if sym, e := purego.Dlsym(proc, "proc_name"); e == nil {
			var procName func(int32, unsafe.Pointer, uint32) int32
			purego.RegisterFunc(&procName, sym)
			if procName(int32(parent), unsafe.Pointer(&processName[0]), uint32(len(processName))) > 0 {
				name = string(processName[:])
				if end := strings.IndexByte(name, 0); end >= 0 {
					name = name[:end]
				}
			}
		}
	}
	identity := "<unavailable>"
	if executable != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/codesign", "-dv", "--verbose=2", executable)
		if output, err := cmd.CombinedOutput(); err == nil {
			identity = strings.TrimSpace(string(output))
		} else {
			identity = fmt.Sprintf("unavailable: %v", err)
		}
	}
	fmt.Fprintf(os.Stderr, "macbridge: startup codesign=%q parent_pid=%d parent_name=%q\n", identity, parent, name)
}

// iorReturnName maps the IOReturn values this transport produces to their SDK
// names so a log line explains itself without the numeric code.
func iorReturnName(status int32) string {
	switch uint32(status) {
	case 0:
		return "kIOReturnSuccess"
	case 0xE00002BC:
		return "kIOReturnError"
	case 0xE00002BE:
		return "kIOReturnNoResources"
	case 0xE00002D6:
		return "kIOReturnTimeout"
	case 0xE00002ED:
		return "kIOReturnNotResponding"
	default:
		return fmt.Sprintf("IOReturn 0x%08X", uint32(status))
	}
}

// logSDPCompletion records one SDP outcome in a form that can be compared with
// the phone's actual listening channel. It deliberately omits addresses, names
// and service descriptions: only the timing, status and resolved numbers.
func (b *Bridge) logSDPCompletion(status int32, elapsed time.Duration, found bool, channel uint8) {
	b.logger.Debug("macbridge: sdp complete",
		log.Int("status", int(status)),
		log.Int64("elapsed_ms", elapsed.Milliseconds()),
		log.Bool("kde_uuid_present", found),
		log.Int("rfcomm_channel", int(channel)))
}

func logDelegateDiagnostics(cache *objcCache, api *runtimeAPI, logger log.Logger) {
	if !stderrDiagnostics.Load() {
		return
	}
	var classGetMethod func(objc.Class, objc.SEL) uintptr
	var methodEncoding func(uintptr) *byte
	objcLib, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err == nil {
		if sym, e := purego.Dlsym(objcLib, "class_getInstanceMethod"); e == nil {
			purego.RegisterFunc(&classGetMethod, sym)
		}
		if sym, e := purego.Dlsym(objcLib, "method_getTypeEncoding"); e == nil {
			purego.RegisterFunc(&methodEncoding, sym)
		}
	}
	selectors := []string{"rfcommChannelOpenComplete:status:", "rfcommChannelClosed:", "rfcommChannelData:data:length:", "rfcommChannelWriteComplete:refcon:status:", "l2capChannelOpenComplete:status:", "l2capChannelClosed:", "l2capChannelData:data:length:", "l2capChannelWriteComplete:refcon:status:", basebandDisconnectSelector, incomingNotificationSelector}
	for _, name := range selectors {
		selector, err := cache.sel(name)
		encoding := "<unavailable>"
		if err == nil && classGetMethod != nil && methodEncoding != nil {
			if method := classGetMethod(delegateClass, selector); method != 0 {
				encoding = readCString(unsafe.Pointer(methodEncoding(method)))
			}
		}
		logger.Debug("macbridge: delegate selector", log.String("selector", name), log.String("encoding", encoding))
	}
	if api.cfRunLoopCopyAllModes != nil {
		modes := api.cfRunLoopCopyAllModes(api.cfRunLoopGetCurrent())
		if modes != 0 {
			selector, _ := cache.sel("description")
			text := "<unavailable>"
			if selector != 0 {
				if description := objc.Send[objc.ID](objc.ID(modes), selector); description != 0 {
					text, _ = cache.goString(description)
				}
			}
			logger.Debug("macbridge: runloop modes", log.String("modes", text))
			api.cfRelease(modes)
		}
	}
}
