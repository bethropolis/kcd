//go:build !linux

package transport

import (
	"net"
	"time"
)

// setTCPUserTimeout is Linux-only; other platforms keep the keepalive bound.
func setTCPUserTimeout(*net.TCPConn, time.Duration) {}
