//go:build darwin

package macbridge

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	foundationFramework     = "/System/Library/Frameworks/Foundation.framework/Foundation"
	coreFoundationFramework = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
	ioBluetoothFramework    = "/System/Library/Frameworks/IOBluetooth.framework/IOBluetooth"
)

// runtimeAPI holds the candidate C and Objective-C entry points. Every symbol
// is resolved at runtime; a missing symbol is an error, never an init panic.
type runtimeAPI struct {
	cache objcCache

	cfRunLoopGetCurrent   func() uintptr
	cfRunLoopGetMain      func() uintptr
	cfRunLoopCopyAllModes func(uintptr) uintptr
	cfRunLoopRun          func()
	cfRunLoopStop         func(uintptr)
	cfRunLoopWakeUp       func(uintptr)
	cfRunLoopSourceCreate func(uintptr, int, unsafe.Pointer) uintptr
	cfRunLoopAddSource    func(uintptr, uintptr, uintptr)
	cfRunLoopRemoveSource func(uintptr, uintptr, uintptr)
	cfRunLoopSourceSignal func(uintptr)
	cfRelease             func(uintptr)
	commonModes           uintptr

	powerState            func() int32
	addService            func(uintptr, *uintptr) int32
	removeService         func(uint32) int32
	registerNotifications func(uintptr, uintptr, uint8, uint32) uintptr

	autoreleasePush func() unsafe.Pointer
	autoreleasePop  func(unsafe.Pointer)
}

var (
	runtimeOnce sync.Once
	runtimeAPIv *runtimeAPI
	runtimeErr  error
)

func loadRuntime() (*runtimeAPI, error) {
	runtimeOnce.Do(func() {
		runtimeAPIv, runtimeErr = initRuntime()
		if runtimeErr != nil {
			// Every failure here means a required macOS framework or symbol is
			// missing, which is an unsupported-platform condition rather than a
			// transient dial/run-loop error.
			runtimeErr = fmt.Errorf("%w: %w", ErrFrameworkUnavailable, runtimeErr)
		}
	})
	return runtimeAPIv, runtimeErr
}

func initRuntime() (api *runtimeAPI, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			api = nil
			err = fmt.Errorf("macbridge: load Objective-C runtime: %v", recovered)
		}
	}()

	foundation, err := purego.Dlopen(foundationFramework, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, fmt.Errorf("macbridge: load Foundation: %w", err)
	}
	_ = foundation
	coreFoundation, err := purego.Dlopen(coreFoundationFramework, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, fmt.Errorf("macbridge: load CoreFoundation: %w", err)
	}
	ioBluetooth, err := purego.Dlopen(ioBluetoothFramework, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, fmt.Errorf("macbridge: load IOBluetooth: %w", err)
	}

	api = &runtimeAPI{}
	bindings := []struct {
		handle uintptr
		name   string
		target any
	}{
		{coreFoundation, "CFRunLoopGetCurrent", &api.cfRunLoopGetCurrent},
		{coreFoundation, "CFRunLoopGetMain", &api.cfRunLoopGetMain},
		{coreFoundation, "CFRunLoopCopyAllModes", &api.cfRunLoopCopyAllModes},
		{coreFoundation, "CFRunLoopRun", &api.cfRunLoopRun},
		{coreFoundation, "CFRunLoopStop", &api.cfRunLoopStop},
		{coreFoundation, "CFRunLoopWakeUp", &api.cfRunLoopWakeUp},
		{coreFoundation, "CFRunLoopSourceCreate", &api.cfRunLoopSourceCreate},
		{coreFoundation, "CFRunLoopAddSource", &api.cfRunLoopAddSource},
		{coreFoundation, "CFRunLoopRemoveSource", &api.cfRunLoopRemoveSource},
		{coreFoundation, "CFRunLoopSourceSignal", &api.cfRunLoopSourceSignal},
		{coreFoundation, "CFRelease", &api.cfRelease},
		{ioBluetooth, "IOBluetoothPreferenceGetControllerPowerState", &api.powerState},
	}
	for _, binding := range bindings {
		if err := bindSymbol(binding.handle, binding.name, binding.target); err != nil {
			return nil, err
		}
	}
	// Incoming-only symbols are optional so a missing/deprecated SDP API cannot
	// disable the outgoing transport.
	bindOptionalSymbol(ioBluetooth, "IOBluetoothAddServiceDict", &api.addService)
	bindOptionalSymbol(ioBluetooth, "IOBluetoothRemoveServiceWithRecordHandle", &api.removeService)
	bindOptionalSymbol(ioBluetooth, "IOBluetoothRegisterForChannelOpenNotifications", &api.registerNotifications)
	bindOptionalSymbol(purego.RTLD_DEFAULT, "objc_autoreleasePoolPush", &api.autoreleasePush)
	bindOptionalSymbol(purego.RTLD_DEFAULT, "objc_autoreleasePoolPop", &api.autoreleasePop)

	modes, err := purego.Dlsym(coreFoundation, "kCFRunLoopCommonModes")
	if err != nil {
		return nil, fmt.Errorf("macbridge: resolve kCFRunLoopCommonModes: %w", err)
	}
	api.commonModes = readSymbolPointer(modes)
	if api.commonModes == 0 {
		return nil, fmt.Errorf("macbridge: kCFRunLoopCommonModes is null")
	}
	return api, nil
}

func bindSymbol(handle uintptr, name string, target any) error {
	symbol, err := purego.Dlsym(handle, name)
	if err != nil {
		return fmt.Errorf("macbridge: resolve %s: %w", name, err)
	}
	if symbol == 0 {
		return fmt.Errorf("macbridge: resolve %s: symbol not found", name)
	}
	purego.RegisterFunc(target, symbol)
	return nil
}

func bindOptionalSymbol(handle uintptr, name string, target any) {
	symbol, err := purego.Dlsym(handle, name)
	if err != nil || symbol == 0 {
		return
	}
	purego.RegisterFunc(target, symbol)
}

// readSymbolPointer reads a CFStringRef global. The symbol address is not a Go
// pointer, so checkptr instrumentation is disabled only for this dereference.
//
//go:nocheckptr
func readSymbolPointer(symbol uintptr) uintptr {
	return *(*uintptr)(unsafe.Add(unsafe.Pointer(nil), symbol))
}

type objcCache struct {
	mu      sync.Mutex
	classes map[string]objc.Class
	sels    map[string]objc.SEL
}

func (c *objcCache) class(name string) (objc.Class, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.classes == nil {
		c.classes = make(map[string]objc.Class)
	}
	if class, ok := c.classes[name]; ok {
		return class, nil
	}
	class := objc.GetClass(name)
	if class == 0 {
		return 0, fmt.Errorf("%w: class %s", ErrCallbackUnavailable, name)
	}
	c.classes[name] = class
	return class, nil
}

func (c *objcCache) sel(name string) (objc.SEL, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sels == nil {
		c.sels = make(map[string]objc.SEL)
	}
	if selector, ok := c.sels[name]; ok {
		return selector, nil
	}
	selector := objc.RegisterName(name)
	if selector == 0 {
		return 0, fmt.Errorf("%w: selector %s", ErrCallbackUnavailable, name)
	}
	c.sels[name] = selector
	return selector, nil
}

func (c *objcCache) sendID(id objc.ID, selector string, args ...any) objc.ID {
	sel, err := c.sel(selector)
	if err != nil {
		return 0
	}
	return objc.Send[objc.ID](id, sel, args...)
}

func (c *objcCache) sendInt8(id objc.ID, selector string) int8 {
	sel, err := c.sel(selector)
	if err != nil {
		return 0
	}
	return objc.Send[int8](id, sel)
}

func (c *objcCache) sendInt32(id objc.ID, selector string, args ...any) int32 {
	sel, err := c.sel(selector)
	if err != nil {
		return -1
	}
	return objc.Send[int32](id, sel, args...)
}

func (c *objcCache) sendUint16(id objc.ID, selector string, args ...any) uint16 {
	sel, err := c.sel(selector)
	if err != nil {
		return 0
	}
	return objc.Send[uint16](id, sel, args...)
}

func (c *objcCache) sendUint(id objc.ID, selector string, args ...any) uint {
	sel, err := c.sel(selector)
	if err != nil {
		return 0
	}
	return objc.Send[uint](id, sel, args...)
}

func (c *objcCache) sendVoid(id objc.ID, selector string, args ...any) {
	sel, err := c.sel(selector)
	if err != nil {
		return
	}
	_ = objc.Send[objc.ID](id, sel, args...)
}

func (c *objcCache) respond(id objc.ID, selector string) bool {
	if id == 0 {
		return false
	}
	responds, err := c.sel("respondsToSelector:")
	if err != nil {
		return false
	}
	name, err := c.sel(selector)
	if err != nil {
		return false
	}
	return objc.Send[int8](id, responds, name) != 0
}

func (c *objcCache) nsString(value string) (objc.ID, error) {
	class, err := c.class("NSString")
	if err != nil {
		return 0, err
	}
	selector, err := c.sel("stringWithUTF8String:")
	if err != nil {
		return 0, err
	}
	ptr, err := syscall.BytePtrFromString(value)
	if err != nil {
		return 0, fmt.Errorf("macbridge: encode string: %w", err)
	}
	id := objc.Send[objc.ID](objc.ID(class), selector, unsafe.Pointer(ptr))
	runtime.KeepAlive(ptr)
	if id == 0 {
		return 0, fmt.Errorf("macbridge: create NSString")
	}
	return id, nil
}

func (c *objcCache) goString(id objc.ID) (string, error) {
	if id == 0 {
		return "", nil
	}
	selector, err := c.sel("UTF8String")
	if err != nil {
		return "", err
	}
	ptr := objc.Send[unsafe.Pointer](id, selector)
	return readCString(ptr), nil
}

func readCString(ptr unsafe.Pointer) string {
	if ptr == nil {
		return ""
	}
	length := 0
	for length < 1<<20 {
		if *(*byte)(unsafe.Add(ptr, length)) == 0 {
			break
		}
		length++
	}
	return string(unsafe.Slice((*byte)(ptr), length))
}

func (c *objcCache) retain(id objc.ID) {
	if id == 0 {
		return
	}
	c.sendVoid(id, "retain")
}

func (c *objcCache) release(id objc.ID) {
	if id == 0 {
		return
	}
	c.sendVoid(id, "release")
}

func (c *objcCache) nsArray(ids []objc.ID) (objc.ID, error) {
	if len(ids) == 0 {
		return 0, fmt.Errorf("macbridge: empty NSArray")
	}
	class, err := c.class("NSArray")
	if err != nil {
		return 0, err
	}
	selector, err := c.sel("arrayWithObjects:count:")
	if err != nil {
		return 0, err
	}
	array := objc.Send[objc.ID](objc.ID(class), selector, unsafe.Pointer(&ids[0]), uint(len(ids)))
	runtime.KeepAlive(ids)
	if array == 0 {
		return 0, fmt.Errorf("macbridge: create NSArray")
	}
	return array, nil
}

// nsNumber creates the candidate NSNumber attribute key and RFCOMM channel
// value used by the SDP dictionary. The exact selector is unverified.
func (c *objcCache) nsNumber(value uint32) (objc.ID, error) {
	class, err := c.class("NSNumber")
	if err != nil {
		return 0, err
	}
	number := c.sendID(objc.ID(class), "numberWithUnsignedInt:", value)
	if number == 0 {
		return 0, fmt.Errorf("macbridge: create NSNumber")
	}
	return number, nil
}

// nsMutableDictionary creates the candidate SDP service dictionary. The class
// method and key/value types are unverified on macOS.
func (c *objcCache) nsMutableDictionary() (objc.ID, error) {
	class, err := c.class("NSMutableDictionary")
	if err != nil {
		return 0, err
	}
	dictionary := c.sendID(objc.ID(class), "dictionary")
	if dictionary == 0 {
		return 0, fmt.Errorf("macbridge: create NSMutableDictionary")
	}
	return dictionary, nil
}

// setObjectForKey is the candidate dictionary mutation used to assemble the SDP
// record; the selector is unverified on macOS.
func (c *objcCache) setObjectForKey(dictionary, object, key objc.ID) error {
	if dictionary == 0 || object == 0 || key == 0 {
		return fmt.Errorf("macbridge: invalid SDP dictionary entry")
	}
	selector, err := c.sel("setObject:forKey:")
	if err != nil {
		return err
	}
	_ = objc.Send[objc.ID](dictionary, selector, object, key)
	return nil
}
