//go:build darwin

package macbridge

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

// delegateClassName is process-global because the Objective-C runtime does not
// support unregistering a class. Every candidate delegate method is marked
// here; the exact type encodings still need native confirmation.
const delegateClassName = "KCDBluetoothDelegate"

// incomingNotificationSelector is the candidate target/selector pair passed to
// IOBluetoothRegisterForChannelOpenNotifications.
const incomingNotificationSelector = "newChannelNotification:channel:"

var (
	delegateOnce  sync.Once
	delegateClass objc.Class
	delegateErr   error
)

func registerDelegateClass() (objc.Class, error) {
	delegateOnce.Do(func() {
		if existing := objc.GetClass(delegateClassName); existing != 0 {
			delegateErr = fmt.Errorf("%w: delegate class %s already exists", ErrCallbackUnavailable, delegateClassName)
			return
		}
		class, err := objc.RegisterClass(
			delegateClassName,
			objc.GetClass("NSObject"),
			nil,
			nil,
			[]objc.MethodDef{
				{Cmd: objc.RegisterName("rfcommChannelOpenComplete:status:"), Fn: cbOpenComplete},
				{Cmd: objc.RegisterName("rfcommChannelClosed:"), Fn: cbChannelClosed},
				{Cmd: objc.RegisterName("rfcommChannelData:data:length:"), Fn: cbChannelData},
				{Cmd: objc.RegisterName("rfcommChannelWriteComplete:refcon:status:"), Fn: cbWriteComplete},
				{Cmd: objc.RegisterName("sdpQueryComplete:status:"), Fn: cbSDPComplete},
				{Cmd: objc.RegisterName(incomingNotificationSelector), Fn: cbChannelNotification},
			},
		)
		if err != nil {
			delegateErr = fmt.Errorf("%w: register delegate class: %w", ErrCallbackUnavailable, err)
			return
		}
		delegateClass = class
	})
	return delegateClass, delegateErr
}

func newDelegateInstance(cache *objcCache) (objc.ID, error) {
	if _, err := registerDelegateClass(); err != nil {
		return 0, err
	}
	selector, err := cache.sel("new")
	if err != nil {
		return 0, err
	}
	instance := objc.Send[objc.ID](objc.ID(delegateClass), selector)
	if instance == 0 {
		return 0, fmt.Errorf("%w: instantiate delegate", ErrCallbackUnavailable)
	}
	cache.retain(instance)
	return instance, nil
}

func cbOpenComplete(_ objc.ID, _ objc.SEL, channel objc.ID, status int32) {
	logCallback("cbOpenComplete")
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.handleOpenComplete(channel, status)
	}
}

func cbChannelClosed(_ objc.ID, _ objc.SEL, channel objc.ID) {
	logCallback("cbChannelClosed")
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.handleChannelClosed(channel)
	}
}

func cbChannelData(_ objc.ID, _ objc.SEL, channel objc.ID, data unsafe.Pointer, length uint) {
	logCallback("cbChannelData")
	bridge := activeBridge.Load()
	if bridge == nil {
		return
	}
	if length == 0 || data == nil {
		return
	}
	if length > maxCallbackChunk {
		bridge.handleBadData(channel)
		return
	}
	bridge.handleData(channel, unsafe.Slice((*byte)(data), int(length)))
}

func cbWriteComplete(_ objc.ID, _ objc.SEL, channel objc.ID, refcon unsafe.Pointer, status int32) {
	logCallback("cbWriteComplete")
	_ = channel
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.handleWriteComplete(uintptr(refcon), status)
	}
}

// cbSDPComplete uses the SDK-confirmed four-argument shape
// (IOBluetoothDevice *, IOReturn) recorded during the feasibility work.
func cbSDPComplete(_ objc.ID, _ objc.SEL, device objc.ID, status int32) {
	logCallback("cbSDPComplete")
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.handleSDPComplete(device, status)
	}
}

func cbChannelNotification(_ objc.ID, _ objc.SEL, _ objc.ID, channel objc.ID) {
	logCallback("cbChannelNotification")
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.handleIncomingChannel(channel)
	}
}
