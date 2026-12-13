package macbridge

// dropChannel removes one channel from the link maps and reports what the
// caller still has to release. Keeping it separate makes the handleBadData and
// channel-close cleanup path testable without IOBluetooth.
func dropChannel(conns map[uintptr]*RFCOMMConn, addresses map[uintptr]string, devices map[uintptr]uintptr, id uintptr) (address string, device uintptr, known bool) {
	address, known = addresses[id]
	device = devices[id]
	delete(addresses, id)
	delete(conns, id)
	delete(devices, id)
	return address, device, known
}
