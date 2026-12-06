package daemonstart

import (
	"testing"

	"github.com/bethropolis/kcd/internal/protocol"
)

// TestFreeTCPPortSkipsDefaultPort guards the CI race: bindTCPListener treats
// the default port as "may fall back" and writes cfg.TCPPort, which races
// with TCPAddr's read when the test and daemon run concurrently.
func TestFreeTCPPortSkipsDefaultPort(t *testing.T) {
	port := FreeTCPPort(t)
	t.Logf("selected non-default test port %d", port)
	if port == protocol.DefaultTCPPort {
		t.Fatalf("FreeTCPPort returned default port %d", port)
	}
	if port < protocol.TCPPortMin || port > protocol.TCPPortMax {
		t.Fatalf("FreeTCPPort returned %d outside %d-%d", port, protocol.TCPPortMin, protocol.TCPPortMax)
	}
}
