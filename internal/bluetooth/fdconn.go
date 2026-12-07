//go:build linux

package bluetooth

import (
	"fmt"
	"net"
	"os"
	"syscall"
	"time"
)

// FDConn adapts a BlueZ RFCOMM Unix file descriptor to net.Conn.
type FDConn struct {
	file    *os.File
	remote  net.Addr
	address string
}

// NewFDConn takes ownership of fd until Close. It returns nil for an invalid
// descriptor; the caller must then close the original fd.
func NewFDConn(fd uintptr, address string) *FDConn {
	// BlueZ hands over a plain RFCOMM socket, which is normally blocking. Go
	// only registers a non-blocking descriptor with the runtime poller, so a
	// blocking fd would make SetDeadline return os.ErrNoDeadline and leave a
	// stuck Read unbroken by Close. Set O_NONBLOCK before wrapping it.
	if err := syscall.SetNonblock(int(fd), true); err != nil {
		return nil
	}
	file := os.NewFile(fd, "bluetooth-rfcomm")
	if file == nil {
		return nil
	}
	return &FDConn{
		file:    file,
		remote:  Addr{Address: address},
		address: address,
	}
}

// Read reads from the RFCOMM stream.
func (c *FDConn) Read(p []byte) (int, error) { return c.file.Read(p) }

// Write writes to the RFCOMM stream.
func (c *FDConn) Write(p []byte) (int, error) { return c.file.Write(p) }

// Close closes the file descriptor.
func (c *FDConn) Close() error { return c.file.Close() }

// LocalAddr has no meaningful BlueZ address; return an empty synthetic address.
func (c *FDConn) LocalAddr() net.Addr { return Addr{} }

// RemoteAddr returns the peer Bluetooth address.
func (c *FDConn) RemoteAddr() net.Addr { return c.remote }

// SetDeadline sets both read and write deadlines.
func (c *FDConn) SetDeadline(t time.Time) error { return c.file.SetDeadline(t) }

// SetReadDeadline sets the read deadline.
func (c *FDConn) SetReadDeadline(t time.Time) error { return c.file.SetReadDeadline(t) }

// SetWriteDeadline sets the write deadline.
func (c *FDConn) SetWriteDeadline(t time.Time) error { return c.file.SetWriteDeadline(t) }

// Address returns the peer address used for logging.
func (c *FDConn) Address() string {
	if c == nil {
		return ""
	}
	return fmt.Sprint(c.address)
}
