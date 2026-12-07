package macbridge

import "testing"

func TestDropChannelClearsAllLinkState(t *testing.T) {
	conn := &RFCOMMConn{}
	conns := map[uintptr]*RFCOMMConn{7: conn}
	addresses := map[uintptr]string{7: "AA:BB:CC:DD:EE:FF"}
	devices := map[uintptr]uintptr{7: 42}

	address, device, known := dropChannel(conns, addresses, devices, 7)
	if !known {
		t.Fatal("dropChannel did not find the channel")
	}
	if address != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("address = %q", address)
	}
	if device != 42 {
		t.Fatalf("device = %d, want 42", device)
	}
	if _, ok := conns[7]; ok {
		t.Fatal("connection entry was retained")
	}
	if _, ok := addresses[7]; ok {
		t.Fatal("address entry was retained")
	}
	if _, ok := devices[7]; ok {
		t.Fatal("device entry was retained")
	}
}

func TestDropChannelMissingIsNoOp(t *testing.T) {
	address, device, known := dropChannel(make(map[uintptr]*RFCOMMConn), make(map[uintptr]string), make(map[uintptr]uintptr), 9)
	if known || address != "" || device != 0 {
		t.Fatalf("dropChannel missing = %q, %d, %v", address, device, known)
	}
}
