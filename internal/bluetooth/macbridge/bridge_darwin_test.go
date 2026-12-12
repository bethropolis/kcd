//go:build darwin

package macbridge

import (
	"errors"
	"testing"
)

// TestBridgeHandleBadDataForgetsChannel exercises the fatal-data cleanup without
// touching IOBluetooth: channel id zero keeps the cache release calls no-ops.
func TestBridgeHandleBadDataForgetsChannel(t *testing.T) {
	const address = "AA:BB:CC:DD:EE:FF"
	ch := newFakeChannel(990)
	conn, err := NewRFCOMMConn(ch, 990, address)
	if err != nil {
		t.Fatal(err)
	}
	bridge := &Bridge{
		api:       &runtimeAPI{},
		callbacks: newCallbackTable(),
		claims:    NewAddressClaims(),
		conns:     map[uintptr]*RFCOMMConn{0: conn},
		channels:  map[uintptr]string{0: address},
		devices:   map[uintptr]uintptr{0: 0},
	}
	if got := bridge.claims.Claim(address, 0); got != ClaimAccepted {
		t.Fatalf("claim = %v, want ClaimAccepted", got)
	}

	bridge.handleBadData(0)

	if _, ok := bridge.conns[0]; ok {
		t.Fatal("handleBadData retained the connection")
	}
	if _, ok := bridge.channels[0]; ok {
		t.Fatal("handleBadData retained the channel entry")
	}
	if _, live := bridge.claims.Live(address); live {
		t.Fatal("handleBadData retained the address claim")
	}
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, ErrQueueOverflow) {
		t.Fatalf("connection read = %v, want ErrQueueOverflow", err)
	}
}
