//go:build darwin

package macbridge

import (
	"encoding/hex"
	"fmt"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego/objc"
)

// ServiceUUID must match bluetooth.ServiceUUID. It is duplicated here so the
// bridge does not import the platform package.
const ServiceUUID = "185f3df4-3268-4e3f-9fca-d4d5059915bd"

// PairedDevice is a read-only view of an OS-bonded device.
type PairedDevice struct {
	Address   string
	Name      string
	Paired    bool
	Connected bool
}

// Candidate IOBluetoothUserNotificationChannelDirection value. It is not
// verified on macOS and incoming publication stays disabled until it is.
const channelDirectionIncoming uint32 = 1

func (a *runtimeAPI) deviceWithAddress(canonical string) (objc.ID, error) {
	macAddress, err := CanonicalToDarwin(canonical, FormatColon)
	if err != nil {
		return 0, err
	}
	class, err := a.cache.class("IOBluetoothDevice")
	if err != nil {
		return 0, err
	}
	address, err := a.cache.nsString(macAddress)
	if err != nil {
		return 0, err
	}
	device := a.cache.sendID(objc.ID(class), "deviceWithAddressString:", address)
	if device == 0 {
		return 0, fmt.Errorf("macbridge: device %s is not known to macOS; pair it in System Settings first", canonical)
	}
	return device, nil
}

func (a *runtimeAPI) deviceAddress(device objc.ID) (string, error) {
	address := a.cache.sendID(device, "addressString")
	if address == 0 {
		return "", fmt.Errorf("%w: device has no address", ErrCallbackUnavailable)
	}
	value, err := a.cache.goString(address)
	if err != nil {
		return "", err
	}
	return DarwinToCanonical(value)
}

func (a *runtimeAPI) deviceName(device objc.ID) string {
	name := a.cache.sendID(device, "name")
	value, err := a.cache.goString(name)
	if err != nil {
		return ""
	}
	return value
}

func (a *runtimeAPI) devicePaired(device objc.ID) bool {
	return a.cache.sendInt8(device, "isPaired") != 0
}

func (a *runtimeAPI) deviceConnected(device objc.ID) bool {
	return a.cache.sendInt8(device, "isConnected") != 0
}

func (a *runtimeAPI) pairedDevices() ([]PairedDevice, error) {
	class, err := a.cache.class("IOBluetoothDevice")
	if err != nil {
		return nil, err
	}
	array := a.cache.sendID(objc.ID(class), "pairedDevices")
	if array == 0 {
		return nil, fmt.Errorf("%w: pairedDevices returned nil", ErrCallbackUnavailable)
	}
	count := a.cache.sendUint(array, "count")
	devices := make([]PairedDevice, 0, count)
	for i := uint(0); i < count; i++ {
		device := a.cache.sendID(array, "objectAtIndex:", i)
		if device == 0 {
			continue
		}
		address, err := a.deviceAddress(device)
		if err != nil {
			continue
		}
		devices = append(devices, PairedDevice{
			Address:   address,
			Name:      a.deviceName(device),
			Paired:    a.devicePaired(device),
			Connected: a.deviceConnected(device),
		})
	}
	return devices, nil
}

func (a *runtimeAPI) sdpUUID(bytes [16]byte) (objc.ID, error) {
	class, err := a.cache.class("IOBluetoothSDPUUID")
	if err != nil {
		return 0, err
	}
	selector, err := a.cache.sel("uuidWithBytes:length:")
	if err != nil {
		return 0, err
	}
	uuid := objc.Send[objc.ID](objc.ID(class), selector, unsafe.Pointer(&bytes[0]), uint(len(bytes)))
	if uuid == 0 {
		return 0, fmt.Errorf("%w: create SDP UUID", ErrCallbackUnavailable)
	}
	return uuid, nil
}

func serviceUUIDBytes() (standard [16]byte, reversed [16]byte, err error) {
	raw, err := hex.DecodeString(strings.ReplaceAll(ServiceUUID, "-", ""))
	if err != nil || len(raw) != 16 {
		return standard, reversed, fmt.Errorf("macbridge: invalid service UUID %q", ServiceUUID)
	}
	copy(standard[:], raw)
	for i := range raw {
		reversed[i] = raw[len(raw)-1-i]
	}
	return standard, reversed, nil
}

func (a *runtimeAPI) serviceUUIDs() ([]objc.ID, error) {
	standard, reversed, err := serviceUUIDBytes()
	if err != nil {
		return nil, err
	}
	first, err := a.sdpUUID(standard)
	if err != nil {
		return nil, err
	}
	second, err := a.sdpUUID(reversed)
	if err != nil {
		return nil, err
	}
	return []objc.ID{first, second}, nil
}

func (a *runtimeAPI) startSDPQuery(device, delegate objc.ID, uuids []objc.ID) error {
	switch {
	case a.cache.respond(device, "performSDPQuery:uuids:"):
		array, err := a.cache.nsArray(uuids)
		if err != nil {
			return err
		}
		if status := a.cache.sendInt32(device, "performSDPQuery:uuids:", delegate, array); status != 0 {
			return fmt.Errorf("macbridge: perform SDP query: IOReturn %d", status)
		}
		return nil
	case a.cache.respond(device, "performSDPQuery:"):
		if status := a.cache.sendInt32(device, "performSDPQuery:", delegate); status != 0 {
			return fmt.Errorf("macbridge: perform SDP query: IOReturn %d", status)
		}
		return nil
	default:
		return fmt.Errorf("%w: performSDPQuery selectors", ErrCallbackUnavailable)
	}
}

func (a *runtimeAPI) serviceRecord(device objc.ID, uuid objc.ID) objc.ID {
	if uuid == 0 || !a.cache.respond(device, "getServiceRecordForUUID:") {
		return 0
	}
	return a.cache.sendID(device, "getServiceRecordForUUID:", uuid)
}

func (a *runtimeAPI) rfcommChannelID(record objc.ID) (uint8, error) {
	if record == 0 {
		return 0, ErrNoService
	}
	var channel uint8
	status := a.cache.sendInt32(record, "getRFCOMMChannelID:", unsafe.Pointer(&channel))
	if status != 0 {
		return 0, fmt.Errorf("macbridge: get RFCOMM channel ID: IOReturn %d", status)
	}
	if channel == 0 {
		return 0, ErrNoService
	}
	return channel, nil
}

func (a *runtimeAPI) openRFCOMMChannel(device objc.ID, channelID uint8, delegate objc.ID) (objc.ID, error) {
	var channel objc.ID
	status := a.cache.sendInt32(device, "openRFCOMMChannelAsync:withChannelID:delegate:",
		unsafe.Pointer(&channel), channelID, delegate)
	if status != 0 {
		return 0, fmt.Errorf("macbridge: open RFCOMM channel: IOReturn %d", status)
	}
	return channel, nil
}

func (a *runtimeAPI) channelDevice(channel objc.ID) objc.ID {
	return a.cache.sendID(channel, "getDevice")
}

func (a *runtimeAPI) channelMTU(channel objc.ID) (int, error) {
	if channel == 0 {
		return 0, fmt.Errorf("macbridge: channel is nil")
	}
	mtu := a.cache.sendUint16(channel, "getMTU")
	if mtu == 0 {
		return 0, fmt.Errorf("macbridge: channel reported MTU 0")
	}
	return int(mtu), nil
}

func (a *runtimeAPI) closeChannel(channel objc.ID) {
	if channel == 0 {
		return
	}
	a.cache.sendVoid(channel, "closeChannel")
}

func (a *runtimeAPI) registerChannelNotifications(target objc.ID, selector objc.SEL, channelID uint8) (uintptr, error) {
	if a.registerNotifications == nil {
		return 0, fmt.Errorf("%w: IOBluetoothRegisterForChannelOpenNotifications", ErrCallbackUnavailable)
	}
	notification := a.registerNotifications(uintptr(target), uintptr(selector), channelID, channelDirectionIncoming)
	if notification == 0 {
		return 0, fmt.Errorf("%w: register incoming channel notifications", ErrCallbackUnavailable)
	}
	return notification, nil
}
