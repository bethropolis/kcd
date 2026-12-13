package daemon

import (
	"net"
	"testing"
)

func TestDialTargetAddrIPv6Bracketed(t *testing.T) {
	cases := []struct {
		ip   string
		port int
		want string
	}{
		{"192.168.1.136", 1716, "192.168.1.136:1716"},
		{"::1", 1716, "[::1]:1716"},
		{"fe80::1ff:fe23:4567", 1716, "[fe80::1ff:fe23:4567]:1716"},
		{"2001:db8::1", 1716, "[2001:db8::1]:1716"},
	}
	for _, tc := range cases {
		if got := dialTargetAddr(net.ParseIP(tc.ip), tc.port); got != tc.want {
			t.Errorf("dialTargetAddr(%s, %d) = %q, want %q", tc.ip, tc.port, got, tc.want)
		}
	}
}
