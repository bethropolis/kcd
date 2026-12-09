//go:build darwin

package bluetooth

import (
	"bufio"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/protocol"
)

// TestHardwareProtocolExchange is an opt-in native test that sends a valid
// KDE Connect identity packet over the real mux, then reads the peer identity.
func TestHardwareProtocolExchange(t *testing.T) {
	requireHardwareOptIn(t)
	address := hardwareAddress(t)
	t.Log(hardwareReminder())

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	session := openHardwareLifecycle(t)
	conn, err := session.dial(t, ctx, address)
	if err != nil {
		t.Fatalf("Dial %s: %v", address, err)
	}
	defer session.closeConnAndWait(t, conn, address)
	mux := NewMux(conn)
	defer mux.Close()
	stream := mux.DefaultChannel()
	if stream == nil {
		t.Fatal("mux default channel unavailable")
	}

	stream.SetWriteDeadline(time.Now().Add(10 * time.Second))
	identity, err := protocol.NewIdentityPacket(
		"0123456789abcdef0123456789abcdef", "kcd bt test", "desktop", 0, nil, nil)
	if err != nil {
		t.Fatalf("build identity: %v", err)
	}
	defer protocol.ReleasePacket(identity)
	if err := protocol.WritePacket(stream, identity); err != nil {
		t.Fatalf("write identity: %v", err)
	}
	t.Log("identity write completed")

	stream.SetReadDeadline(time.Now().Add(20 * time.Second))
	peer, err := protocol.ReadPacketBounded(bufio.NewReader(stream), protocol.MaxIdentityPacketSize)
	if err != nil {
		t.Fatalf("read peer packet: %v (mux handshake produced no data)", err)
	}
	defer protocol.ReleasePacket(peer)
	t.Logf("peer packet type=%s", peer.Type)
	var body protocol.IdentityBody
	if err := json.Unmarshal(peer.Body, &body); err == nil {
		t.Logf("peer device id=%s name=%q protocol=%d",
			body.DeviceID, body.DeviceName, body.ProtocolVersion)
	}
}
