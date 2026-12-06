// Package daemonstart provides helpers for starting kcd in tests.
package daemonstart

import (
	"context"
	"fmt"
	"net"
	"os"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/daemon"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/pkg/client"
)

// FreeTCPPort returns an unused port from the KDE Connect range. Tests must
// not rely on the default port: a running production daemon owns it, and the
// daemon's bind fallback would leave the mock peer dialling production.
// Skipping the default also keeps the daemon off the fallback path, which
// writes cfg.TCPPort while tests read it through TCPAddr.
func FreeTCPPort(t *testing.T) int {
	t.Helper()
	var lc net.ListenConfig
	for port := protocol.TCPPortMin; port <= protocol.TCPPortMax; port++ {
		if port == protocol.DefaultTCPPort {
			continue
		}
		l, err := lc.Listen(context.Background(), "tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			continue
		}
		_ = l.Close()
		return port
	}
	t.Fatal("no free TCP port in the KDE Connect range")
	return 0
}

// TCPAddr is the loopback address of the test daemon's isolated TCP port.
func TCPAddr(cfg *config.Config) string {
	return net.JoinHostPort("127.0.0.1", fmt.Sprint(cfg.TCPPort))
}

// StartTestDaemon runs a kcd daemon with a cancellable context, waiting for
// its IPC socket; returns a cancel func and a pre-connected client.
func StartTestDaemon(t *testing.T, cfg *config.Config) (context.CancelFunc, *client.Client) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		defer close(done)
		errCh <- daemon.Run(ctx, cfg)
	}()
	deadline := time.Now().Add(3 * time.Second)
	var d net.Dialer
	connected := false
	for time.Now().Before(deadline) {
		select {
		case err := <-errCh:
			cancel()
			<-done
			t.Fatalf("daemon exited before its IPC socket was ready: %v", err)
		default:
		}
		checkCtx, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
		if conn, err := d.DialContext(checkCtx, "unix", cfg.SocketPath); err == nil {
			stop()
			_ = conn.Close()
			connected = true
			break
		}
		stop()
		time.Sleep(50 * time.Millisecond)
	}
	if !connected {
		cancel()
		<-done
		t.Fatalf("daemon did not expose its IPC socket at %s within 3s", cfg.SocketPath)
	}
	cl := &client.Client{SocketPath: cfg.SocketPath, Timeout: 5 * time.Second}
	t.Cleanup(func() {
		cancel()
		<-done
		_ = os.Remove(cfg.SocketPath)
	})
	return cancel, cl
}
