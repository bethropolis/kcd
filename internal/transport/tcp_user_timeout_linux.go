//go:build linux

package transport

import (
	"net"
	"time"

	"golang.org/x/sys/unix"
)

// setTCPUserTimeout bounds how long transmitted data may remain unacknowledged
// before the kernel closes the connection. Keepalive alone is not enough: a
// writer that keeps sending small packets never lets the socket go idle, so a
// half-open Wi-Fi link survives until TCP retransmission finally gives up.
func setTCPUserTimeout(conn *net.TCPConn, timeout time.Duration) {
	if conn == nil || timeout <= 0 {
		return
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return
	}
	millis := int(timeout / time.Millisecond)
	_ = raw.Control(func(fd uintptr) {
		_ = unix.SetsockoptInt(int(fd), unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, millis)
	})
}
