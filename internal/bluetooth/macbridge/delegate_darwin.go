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
				{Cmd: objc.RegisterName("l2capChannelOpenComplete:status:"), Fn: cbL2CAPOpenComplete},
				{Cmd: objc.RegisterName("l2capChannelClosed:"), Fn: cbL2CAPClosed},
				{Cmd: objc.RegisterName("l2capChannelData:data:length:"), Fn: cbL2CAPData},
				{Cmd: objc.RegisterName("l2capChannelWriteComplete:refcon:status:"), Fn: cbL2CAPWriteComplete},
				{Cmd: objc.RegisterName(basebandDisconnectSelector), Fn: cbBasebandDisconnected},
				{Cmd: objc.RegisterName(incomingNotificationSelector), Fn: cbChannelNotification},
				{Cmd: objc.RegisterName(powerChangedSelector), Fn: cbPowerChanged},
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

// L2CAP delegate shapes follow the SDK declarations: open (channel, IOReturn),
// data (channel, void*, size_t), closed (channel), write (channel, refcon,
// IOReturn).
func cbL2CAPOpenComplete(_ objc.ID, _ objc.SEL, channel objc.ID, status int32) {
	logCallback("cbL2CAPOpenComplete")
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.handleL2CAPOpenComplete(channel, status)
	}
}

func cbL2CAPData(_ objc.ID, _ objc.SEL, channel objc.ID, data unsafe.Pointer, length uint) {
	logCallback("cbL2CAPData")
	bridge := activeBridge.Load()
	if bridge == nil || length == 0 || data == nil {
		return
	}
	if length > maxCallbackChunk {
		bridge.handleL2CAPClosed(channel)
		return
	}
	bridge.handleL2CAPData(channel, unsafe.Slice((*byte)(data), int(length)))
}

func cbL2CAPClosed(_ objc.ID, _ objc.SEL, channel objc.ID) {
	logCallback("cbL2CAPClosed")
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.handleL2CAPClosed(channel)
	}
}

func cbL2CAPWriteComplete(_ objc.ID, _ objc.SEL, channel objc.ID, refcon unsafe.Pointer, status int32) {
	logCallback("cbL2CAPWriteComplete")
	_ = channel
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.writes.complete(uint64(uintptr(refcon)), status)
	}
}

func cbChannelNotification(_ objc.ID, _ objc.SEL, _ objc.ID, channel objc.ID) {
	logCallback("cbChannelNotification")
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.handleIncomingChannel(channel)
	}
}

// cbPowerChanged receives IOBluetoothHostController powered-on/off
// notifications on the posting thread. It only identifies the transition and
// re-posts handling onto the bridge run loop; no bridge state changes here.
func cbPowerChanged(_ objc.ID, _ objc.SEL, notification objc.ID) {
	logCallback("cbPowerChanged")
	bridge := activeBridge.Load()
	if bridge == nil || notification == 0 {
		return
	}
	nameID := bridge.api.cache.sendID(notification, "name")
	name, err := bridge.api.cache.goString(nameID)
	if err != nil {
		return
	}
	switch name {
	case powerOnNotificationName:
		bridge.postPowerTransition(true)
	case powerOffNotificationName:
		bridge.postPowerTransition(false)
	}
}

// cbBasebandDisconnected receives the documented two-argument disconnect
// notification used by the baseband teardown experiment.
func cbBasebandDisconnected(_ objc.ID, _ objc.SEL, notification objc.ID, device objc.ID) {
	logCallback("cbBasebandDisconnected")
	if bridge := activeBridge.Load(); bridge != nil {
		bridge.handleBasebandDisconnected(notification, device)
	}
}
