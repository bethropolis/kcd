// Package transport handles transport connections and packet framing.
package transport

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"time"

	"github.com/bethropolis/kcd/internal/protocol"
)

// Kind identifies the physical transport carrying a connection.
type Kind string

const (
	// KindTCP is the TLS-over-TCP LAN transport.
	KindTCP Kind = "tcp"
	// KindBluetooth is the BlueZ RFCOMM multiplexed transport.
	KindBluetooth Kind = "bluetooth"
)

// Conn wraps a net.Conn to provide packet-level reads and writes.
// LAN connections keep the TLS connection for certificate access; Bluetooth
// connections store the certificate received in the identity packet.
type Conn struct {
	conn      net.Conn
	tlsConn   *tls.Conn
	peerCert  *x509.Certificate
	kind      Kind
	btAddress string
	payload   PayloadLink
	reader    *bufio.Reader
	addr      net.Addr
	writeBuf  bytes.Buffer
	encoder   *json.Encoder
}

// NewConn constructs a new Conn from a tls.Conn.
func NewConn(tc *tls.Conn) *Conn {
	c := &Conn{
		conn:    tc,
		tlsConn: tc,
		kind:    KindTCP,
		reader:  bufio.NewReader(tc),
		addr:    tc.RemoteAddr(),
	}
	c.encoder = json.NewEncoder(&c.writeBuf)
	c.encoder.SetEscapeHTML(false)
	return c
}

// NewBluetoothConn constructs a Conn over an RFCOMM default-channel stream.
// The peer certificate is supplied after the Bluetooth identity exchange.
func NewBluetoothConn(nc net.Conn, address string, peerCert *x509.Certificate) *Conn {
	c := &Conn{
		conn:      nc,
		peerCert:  peerCert,
		kind:      KindBluetooth,
		btAddress: address,
		reader:    bufio.NewReader(nc),
		addr:      nc.RemoteAddr(),
	}
	c.encoder = json.NewEncoder(&c.writeBuf)
	c.encoder.SetEscapeHTML(false)
	return c
}

// ReadPacket reads a single KDE Connect packet.
func (c *Conn) ReadPacket() (*protocol.Packet, error) {
	return protocol.ReadPacket(c.reader)
}

// ReadPacketBounded reads a packet with an explicit size cap. Identity
// packets are read before a Bluetooth peer is authenticated, so they must not
// be allowed to allocate the full 32 MiB packet limit.
func (c *Conn) ReadPacketBounded(max int) (*protocol.Packet, error) {
	return protocol.ReadPacketBounded(c.reader, max)
}

// WritePacket writes a single KDE Connect packet.
func (c *Conn) WritePacket(p *protocol.Packet) error {
	c.writeBuf.Reset()
	if err := c.encoder.Encode(p); err != nil {
		return fmt.Errorf("protocol: marshal: %w", err)
	}
	if _, err := c.conn.Write(c.writeBuf.Bytes()); err != nil {
		return fmt.Errorf("protocol: write: %w", err)
	}
	return nil
}

// Close closes the underlying connection.
func (c *Conn) Close() error {
	return c.conn.Close()
}

// SetWriteDeadline bounds the next WritePacket call: a stuck retransmit
// queue would block forever, and keepalive never probes a writing socket.
func (c *Conn) SetWriteDeadline(t time.Time) error {
	return c.conn.SetWriteDeadline(t)
}

// SetReadDeadline bounds the next packet read, including post-TLS identity.
func (c *Conn) SetReadDeadline(t time.Time) error {
	return c.conn.SetReadDeadline(t)
}

// PeerCert returns the peer certificate. LAN connections read it from TLS;
// Bluetooth connections receive it in the identity packet.
func (c *Conn) PeerCert() *x509.Certificate {
	if c.tlsConn != nil {
		state := c.tlsConn.ConnectionState()
		if len(state.PeerCertificates) > 0 {
			return state.PeerCertificates[0]
		}
		return nil
	}
	return c.peerCert
}

// SetPeerCert stores the peer certificate for transports without TLS.
func (c *Conn) SetPeerCert(cert *x509.Certificate) { c.peerCert = cert }

// Kind reports the physical transport.
func (c *Conn) Kind() Kind {
	if c.kind == "" {
		return KindTCP
	}
	return c.kind
}

// BluetoothAddress returns the peer Bluetooth address for Bluetooth links.
func (c *Conn) BluetoothAddress() string { return c.btAddress }

// SetPayloadLink installs the transport-specific payload channel factory.
func (c *Conn) SetPayloadLink(link PayloadLink) { c.payload = link }

// Payload returns the transport-specific payload channel factory.
func (c *Conn) Payload() PayloadLink { return c.payload }

// RemoteAddr returns the underlying network remote address.
func (c *Conn) RemoteAddr() net.Addr {
	return c.addr
}
