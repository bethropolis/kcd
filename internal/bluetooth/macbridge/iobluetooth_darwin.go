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

// Candidate SDP attribute identifiers and 16-bit UUIDs. The dictionary shape
// built from them is unverified and only reachable after IncomingSupportVerified
// flips; keeping the values in one block makes the native evidence easy to
// reconcile.
const (
	sdpAttributeServiceClassIDList uint32 = 0x0001
	sdpAttributeProtocolDescriptor uint32 = 0x0004
	sdpAttributeBrowseGroupList    uint32 = 0x0005
	sdpAttributeServiceName        uint32 = 0x0100
	sdpUUID16RFCOMM                uint16 = 0x0003
	sdpUUID16PublicBrowseRoot      uint16 = 0x1002
	// sdpRFCOMMPlaceholderChannel asks macOS to assign the RFCOMM channel when
	// the service record is added; the assigned value is read back from the
	// record instead of hard-coding one.
	sdpRFCOMMPlaceholderChannel uint32 = 0
)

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

// openBasebandConnection establishes the ACL link with the synchronous
// overload verified in the macOS 27.2 SDK (IOBluetoothDevice.h): a nil target
// blocks until the page completes. pageTimeout uses HCI slots of 0.625 ms.
func (a *runtimeAPI) openBasebandConnection(device objc.ID, pageTimeout uint16, authenticate bool) int32 {
	var auth int8
	if authenticate {
		auth = 1
	}
	return a.cache.sendInt32(device,
		"openConnection:withPageTimeout:authenticationRequired:", objc.ID(0), pageTimeout, auth)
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

func (a *runtimeAPI) sdpUUID(raw []byte) (objc.ID, error) {
	if len(raw) == 0 {
		return 0, fmt.Errorf("%w: create SDP UUID from empty bytes", ErrCallbackUnavailable)
	}
	class, err := a.cache.class("IOBluetoothSDPUUID")
	if err != nil {
		return 0, err
	}
	selector, err := a.cache.sel("uuidWithBytes:length:")
	if err != nil {
		return 0, err
	}
	uuid := objc.Send[objc.ID](objc.ID(class), selector, unsafe.Pointer(&raw[0]), uint(len(raw)))
	if uuid == 0 {
		return 0, fmt.Errorf("%w: create SDP UUID", ErrCallbackUnavailable)
	}
	return uuid, nil
}

func (a *runtimeAPI) sdpUUID16(value uint16) (objc.ID, error) {
	return a.sdpUUID([]byte{byte(value >> 8), byte(value)})
}

func serviceUUIDBytes() ([16]byte, error) {
	var standard [16]byte
	raw, err := hex.DecodeString(strings.ReplaceAll(ServiceUUID, "-", ""))
	if err != nil || len(raw) != 16 {
		return standard, fmt.Errorf("macbridge: invalid service UUID %q", ServiceUUID)
	}
	copy(standard[:], raw)
	return standard, nil
}

// incomingServiceDictionary builds the candidate SDP record for the KDE
// Connect RFCOMM service. No key, nesting, or zero-channel placeholder here has
// been verified against a macOS SDK or hardware; the function stays unreachable
// until IncomingSupportVerified flips.
func (a *runtimeAPI) incomingServiceDictionary() (objc.ID, error) {
	standard, err := serviceUUIDBytes()
	if err != nil {
		return 0, err
	}
	serviceUUID, err := a.sdpUUID(standard[:])
	if err != nil {
		return 0, err
	}
	rfcommUUID, err := a.sdpUUID16(sdpUUID16RFCOMM)
	if err != nil {
		return 0, err
	}
	browseUUID, err := a.sdpUUID16(sdpUUID16PublicBrowseRoot)
	if err != nil {
		return 0, err
	}
	channel, err := a.cache.nsNumber(sdpRFCOMMPlaceholderChannel)
	if err != nil {
		return 0, err
	}
	serviceClasses, err := a.cache.nsArray([]objc.ID{serviceUUID})
	if err != nil {
		return 0, err
	}
	rfcommDescriptor, err := a.cache.nsArray([]objc.ID{rfcommUUID, channel})
	if err != nil {
		return 0, err
	}
	protocolDescriptors, err := a.cache.nsArray([]objc.ID{rfcommDescriptor})
	if err != nil {
		return 0, err
	}
	browseGroups, err := a.cache.nsArray([]objc.ID{browseUUID})
	if err != nil {
		return 0, err
	}
	name, err := a.cache.nsString("KDE Connect")
	if err != nil {
		return 0, err
	}
	dictionary, err := a.cache.nsMutableDictionary()
	if err != nil {
		return 0, err
	}
	attributes := []struct {
		id    uint32
		value objc.ID
	}{
		{sdpAttributeServiceClassIDList, serviceClasses},
		{sdpAttributeProtocolDescriptor, protocolDescriptors},
		{sdpAttributeBrowseGroupList, browseGroups},
		{sdpAttributeServiceName, name},
	}
	for _, attribute := range attributes {
		key, err := a.cache.nsNumber(attribute.id)
		if err != nil {
			return 0, err
		}
		if err := a.cache.setObjectForKey(dictionary, attribute.value, key); err != nil {
			return 0, err
		}
	}
	return dictionary, nil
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

// serviceRecordHandle reads the handle used to remove the published record.
// Candidate API: -[IOBluetoothSDPServiceRecord getServiceRecordHandle:].
func (a *runtimeAPI) serviceRecordHandle(record objc.ID) (uint32, error) {
	if record == 0 {
		return 0, ErrNoService
	}
	var handle uint32
	status := a.cache.sendInt32(record, "getServiceRecordHandle:", unsafe.Pointer(&handle))
	if status != 0 {
		return 0, fmt.Errorf("macbridge: get SDP record handle: IOReturn %d", status)
	}
	if handle == 0 {
		return 0, fmt.Errorf("%w: SDP record handle is zero", ErrCallbackUnavailable)
	}
	return handle, nil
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

// sdpPSM is the L2CAP protocol/service multiplexer of the SDP server.
const sdpPSM uint16 = 0x0001

// openL2CAPChannel opens an asynchronous L2CAP channel to psm. The completion is
// delivered to the delegate's l2capChannelOpenComplete:status: method. The
// channel can be non-nil even when status is an error, so the caller owns
// closing it in every case.
func (a *runtimeAPI) openL2CAPChannel(device objc.ID, psm uint16, delegate objc.ID) (objc.ID, int32) {
	var channel objc.ID
	status := a.cache.sendInt32(device, "openL2CAPChannelAsync:withPSM:delegate:",
		unsafe.Pointer(&channel), psm, delegate)
	return channel, status
}

func (a *runtimeAPI) writeL2CAP(channel objc.ID, data []byte, refcon uintptr) int32 {
	if len(data) == 0 {
		return -1
	}
	return a.cache.sendInt32(channel, "writeAsync:length:refcon:",
		unsafe.Pointer(&data[0]), uint16(len(data)), refcon)
}

func (a *runtimeAPI) closeL2CAPChannel(channel objc.ID) {
	if channel == 0 {
		return
	}
	a.cache.sendVoid(channel, "closeChannel")
}

// setL2CAPDelegate registers the data listener. The SDK documents that a newly
// opened L2CAP channel does not finish configuration until this is called.
func (a *runtimeAPI) setL2CAPDelegate(channel, delegate objc.ID) int32 {
	return a.cache.sendInt32(channel, "setDelegate:", delegate)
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
