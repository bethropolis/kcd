package bluetooth

import (
	"net"
	"sync"
	"time"
)

// Addr is a synthetic net.Addr for a Bluetooth peer.
type Addr struct{ Address string }

// Network reports the transport name.
func (a Addr) Network() string { return "bluetooth" }

// String returns the peer address.
func (a Addr) String() string { return a.Address }

// StreamConn adapts a mux channel to net.Conn.
type StreamConn struct {
	ch     *Channel
	local  net.Addr
	remote net.Addr
	once   sync.Once
}

// NewStreamConn wraps a channel as a net.Conn.
func NewStreamConn(ch *Channel, local, remote net.Addr) *StreamConn {
	return &StreamConn{ch: ch, local: local, remote: remote}
}

// Read reads from the channel.
func (c *StreamConn) Read(p []byte) (int, error) { return c.ch.Read(p) }

// Write writes to the channel.
func (c *StreamConn) Write(p []byte) (int, error) { return c.ch.Write(p) }

// Close closes the channel and underlying multiplexer when it is the default.
func (c *StreamConn) Close() error {
	var err error
	c.once.Do(func() { err = c.ch.Close() })
	return err
}

// LocalAddr returns the local synthetic address.
func (c *StreamConn) LocalAddr() net.Addr { return c.local }

// RemoteAddr returns the peer synthetic address.
func (c *StreamConn) RemoteAddr() net.Addr { return c.remote }

// SetDeadline sets both channel deadlines.
func (c *StreamConn) SetDeadline(t time.Time) error {
	c.ch.SetReadDeadline(t)
	c.ch.SetWriteDeadline(t)
	return nil
}

// SetReadDeadline sets the channel read deadline.
func (c *StreamConn) SetReadDeadline(t time.Time) error {
	c.ch.SetReadDeadline(t)
	return nil
}

// SetWriteDeadline sets the channel write deadline.
func (c *StreamConn) SetWriteDeadline(t time.Time) error {
	c.ch.SetWriteDeadline(t)
	return nil
}
