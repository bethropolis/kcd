package device

import (
	"context"
	"fmt"

	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// PayloadPeer is implemented by devices whose transport can carry payload
// channels. It is deliberately separate from Peer so test stubs and plugins
// that never transfer files do not need to implement it.
type PayloadPeer interface {
	PreparePayloadSend(ctx context.Context, path string, size int64) (transport.PayloadSender, error)
	ReceivePayload(ctx context.Context, info *protocol.TransferInfo, size int64, dest string, opts transport.ReceiveOptions) (int64, error)
}

// PayloadPeerProvider lets wrappers expose a payload capability without
// forcing every Peer implementation to advertise one. Registry policy
// wrappers use this so they do not erase the underlying transport.
type PayloadPeerProvider interface {
	PayloadPeer() (PayloadPeer, bool)
}

// AsPayloadPeer returns the payload capability of p, if present. Wrappers
// such as the plugin policy adapter implement PayloadPeerProvider rather
// than PayloadPeer directly, so a stub without payload support still falls
// back to the legacy transport path.
func AsPayloadPeer(p Peer) (PayloadPeer, bool) {
	if pp, ok := p.(PayloadPeer); ok {
		return pp, true
	}
	if provider, ok := p.(PayloadPeerProvider); ok {
		return provider.PayloadPeer()
	}
	return nil, false
}

// TransportAware exposes the current transport without widening Peer.
type TransportAware interface {
	TransportKind() transport.Kind
	BluetoothAddress() string
}

// PreparePayloadSend reserves a payload channel on the current connection.
func (d *Device) PreparePayloadSend(ctx context.Context, path string, size int64) (transport.PayloadSender, error) {
	d.mu.RLock()
	conn := d.conn
	d.mu.RUnlock()
	if conn == nil {
		return nil, fmt.Errorf("device: not connected")
	}
	link := conn.Payload()
	if link == nil {
		return nil, fmt.Errorf("device: transport has no payload channels")
	}
	return link.PrepareSend(ctx, path, size)
}

// ReceivePayload accepts a payload on the current connection.
func (d *Device) ReceivePayload(ctx context.Context, info *protocol.TransferInfo, size int64, dest string, opts transport.ReceiveOptions) (int64, error) {
	d.mu.RLock()
	conn := d.conn
	d.mu.RUnlock()
	if conn == nil {
		return 0, fmt.Errorf("device: not connected")
	}
	link := conn.Payload()
	if link == nil {
		return 0, fmt.Errorf("device: transport has no payload channels")
	}
	return link.Receive(ctx, info, size, dest, opts)
}

// TransportKind reports the last successful transport, or empty if unknown.
func (d *Device) TransportKind() transport.Kind {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.transportKind
}

// BluetoothAddress returns the peer Bluetooth address for a Bluetooth device.
func (d *Device) BluetoothAddress() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.bluetoothAddress
}

// UsesBluetooth reports whether the last successful transport was Bluetooth
// and a stable address is available for auto-reconnect.
func (d *Device) UsesBluetooth() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.transportKind == transport.KindBluetooth && d.bluetoothAddress != ""
}

// PeerUsesBluetooth reports whether p is currently using the Bluetooth
// transport. It is intentionally optional so test stubs need no new method.
func PeerUsesBluetooth(p Peer) bool {
	if aware, ok := p.(interface{ TransportKind() transport.Kind }); ok {
		return aware.TransportKind() == transport.KindBluetooth
	}
	return false
}
