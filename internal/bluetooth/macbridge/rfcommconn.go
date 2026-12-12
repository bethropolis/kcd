package macbridge

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"time"
)

const (
	// inboundCap bounds queued bytes per link. The mux grants at most 4 KiB per
	// channel with 64 channels, so 1 MiB leaves room for a descheduled reader
	// without making idle links unbounded.
	inboundCap = 1 << 20
	// maxCallbackChunk is the RFCOMM UInt16 bound with headroom. A larger
	// callback length is a protocol violation, not a buffer hint.
	maxCallbackChunk = 64 << 10
	// maxWriteChunk is the largest length the RFCOMM write API accepts.
	maxWriteChunk = 0xffff
)

// Channel is the platform RFCOMM channel used by RFCOMMConn. WriteChunk must
// return when the chunk completes, done closes, or the deadline expires.
type Channel interface {
	WriteChunk(p []byte, done <-chan struct{}, deadline time.Time) (int, error)
	CloseChannel() error
	MTU() int
}

// Addr is the synthetic net.Addr for a Bluetooth peer.
type Addr struct{ Address string }

// Network reports the transport name.
func (a Addr) Network() string { return "bluetooth" }

// String returns the peer address.
func (a Addr) String() string { return a.Address }

// RFCOMMConn adapts an RFCOMM channel to net.Conn. It starts no goroutines and
// limits every read and write to the configured MTU.
type RFCOMMConn struct {
	address string
	ch      Channel
	mtu     int

	mu           sync.Mutex
	buf          []byte
	head         int
	size         int
	closed       bool
	cause        error
	notify       chan struct{}
	readDeadline time.Time

	writeMu       sync.Mutex
	writeDeadline time.Time

	doneOnce    sync.Once
	closeOnce   sync.Once
	osCloseOnce sync.Once
	done        chan struct{}
}

// NewRFCOMMConn wraps a channel. A non-positive MTU is rejected because a
// guessed value can silently truncate writes.
func NewRFCOMMConn(ch Channel, mtu int, canonicalAddress string) (*RFCOMMConn, error) {
	if ch == nil {
		return nil, fmt.Errorf("macbridge: nil RFCOMM channel")
	}
	if mtu <= 0 {
		return nil, fmt.Errorf("macbridge: invalid RFCOMM MTU %d", mtu)
	}
	if mtu > maxWriteChunk {
		mtu = maxWriteChunk
	}
	return &RFCOMMConn{
		address: canonicalAddress,
		ch:      ch,
		mtu:     mtu,
		buf:     make([]byte, inboundCap),
		notify:  make(chan struct{}, 1),
		done:    make(chan struct{}),
	}, nil
}

// Address returns the canonical peer address.
func (c *RFCOMMConn) Address() string { return c.address }

// Network reports the transport name.
func (c *RFCOMMConn) Network() string { return "bluetooth" }

// LocalAddr returns a non-nil synthetic local address.
func (c *RFCOMMConn) LocalAddr() net.Addr { return Addr{} }

// RemoteAddr returns the canonical peer address.
func (c *RFCOMMConn) RemoteAddr() net.Addr { return Addr{Address: c.address} }

// Push copies one data callback into the inbound queue. The caller's buffer is
// never retained. A full queue or oversized callback fails the link closed.
func (c *RFCOMMConn) Push(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if len(data) > maxCallbackChunk {
		return c.overflow()
	}

	c.mu.Lock()
	if c.closed {
		cause := c.cause
		c.mu.Unlock()
		return cause
	}
	if len(data) > len(c.buf)-c.size {
		c.mu.Unlock()
		return c.overflow()
	}
	tail := (c.head + c.size) % len(c.buf)
	n := copy(c.buf[tail:], data)
	if n < len(data) {
		copy(c.buf, data[n:])
	}
	c.size += len(data)
	c.mu.Unlock()
	c.signal()
	return nil
}

func (c *RFCOMMConn) overflow() error {
	c.fail(ErrQueueOverflow)
	c.requestClose()
	return ErrQueueOverflow
}

// Fail records a terminal remote error. Buffered bytes are still returned by
// Read before the error so a final frame is not lost.
func (c *RFCOMMConn) Fail(err error) {
	c.fail(err)
}

func (c *RFCOMMConn) fail(err error) {
	if err == nil {
		err = io.EOF
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.cause = err
	if errors.Is(err, ErrQueueOverflow) {
		c.size = 0
	}
	c.mu.Unlock()
	c.closeDone()
	c.signal()
}

// Read implements net.Conn. Buffered bytes are returned before a terminal
// error; a local Close discards the queue so blocked readers wake promptly.
func (c *RFCOMMConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		c.mu.Lock()
		if c.size > 0 {
			n := c.copyOut(p)
			c.mu.Unlock()
			return n, nil
		}
		if c.closed {
			cause := c.cause
			c.mu.Unlock()
			if cause == nil {
				return 0, net.ErrClosed
			}
			return 0, cause
		}
		deadline := c.readDeadline
		notify := c.notify
		done := c.done
		c.mu.Unlock()

		if !deadline.IsZero() {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return 0, os.ErrDeadlineExceeded
			}
			timer := time.NewTimer(remaining)
			select {
			case <-notify:
				timer.Stop()
			case <-done:
				timer.Stop()
			case <-timer.C:
				return 0, os.ErrDeadlineExceeded
			}
			continue
		}

		select {
		case <-notify:
		case <-done:
		}
	}
}

func (c *RFCOMMConn) copyOut(p []byte) int {
	n := len(p)
	if n > c.size {
		n = c.size
	}
	head := c.head
	first := len(c.buf) - head
	if first > n {
		first = n
	}
	copied := copy(p[:first], c.buf[head:head+first])
	if copied < n {
		copied += copy(p[copied:n], c.buf[:n-copied])
	}
	c.head = (head + copied) % len(c.buf)
	c.size -= copied
	if c.size == 0 {
		c.head = 0
	}
	return copied
}

// Write implements net.Conn. Chunks never exceed the MTU or the API's UInt16
// length; a partial chunk advances the byte order instead of truncating.
func (c *RFCOMMConn) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	written := 0
	for len(p) > 0 {
		select {
		case <-c.done:
			return written, c.terminalError()
		default:
		}

		c.mu.Lock()
		deadline := c.writeDeadline
		c.mu.Unlock()
		mtu := c.mtu
		if mtu <= 0 {
			return written, fmt.Errorf("macbridge: channel MTU %d", mtu)
		}
		if mtu > maxWriteChunk {
			mtu = maxWriteChunk
		}
		if !deadline.IsZero() && !time.Now().Before(deadline) {
			return written, os.ErrDeadlineExceeded
		}

		chunk := p
		if len(chunk) > mtu {
			chunk = chunk[:mtu]
		}
		n, err := c.ch.WriteChunk(chunk, c.done, deadline)
		switch {
		case n < 0 || n > len(chunk):
			c.fail(ErrBadWriteCount)
			return written, ErrBadWriteCount
		case err != nil:
			wrapped := fmt.Errorf("macbridge: rfcomm write: %w", err)
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				c.fail(wrapped)
			}
			return written + n, wrapped
		case n == 0:
			c.fail(io.ErrShortWrite)
			return written, io.ErrShortWrite
		}
		written += n
		p = p[n:]
	}
	return written, nil
}

// Close marks the connection closed, discards queued input, and asks the
// platform to close the OS channel once. It does not wait for the OS close.
func (c *RFCOMMConn) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		if c.cause == nil {
			c.cause = net.ErrClosed
		}
		c.size = 0
		c.head = 0
		c.mu.Unlock()
		c.closeDone()
		c.signal()
		c.requestClose()
	})
	return nil
}

// SetDeadline sets both read and write deadlines.
func (c *RFCOMMConn) SetDeadline(t time.Time) error {
	_ = c.SetReadDeadline(t)
	return c.SetWriteDeadline(t)
}

// SetReadDeadline sets the next read deadline; the zero value clears it.
func (c *RFCOMMConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.readDeadline = t
	c.mu.Unlock()
	c.signal()
	return nil
}

// SetWriteDeadline sets the next write deadline; the zero value clears it.
func (c *RFCOMMConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	c.writeDeadline = t
	c.mu.Unlock()
	return nil
}

// MTU returns the channel's reported maximum transmission unit.
func (c *RFCOMMConn) MTU() int { return c.mtu }

func (c *RFCOMMConn) terminalError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cause != nil {
		return c.cause
	}
	return net.ErrClosed
}

func (c *RFCOMMConn) signal() {
	select {
	case c.notify <- struct{}{}:
	default:
	}
}

func (c *RFCOMMConn) closeDone() {
	c.doneOnce.Do(func() { close(c.done) })
}

func (c *RFCOMMConn) requestClose() {
	c.osCloseOnce.Do(func() {
		go func() { _ = c.ch.CloseChannel() }()
	})
}
