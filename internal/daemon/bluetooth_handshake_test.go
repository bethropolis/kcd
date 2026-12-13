package daemon

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/bluetooth"
	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

func bluetoothIdentityFor(t *testing.T, id string) *protocol.Packet {
	t.Helper()
	generated, err := cert.GenerateSelfSigned(id)
	if err != nil {
		t.Fatal(err)
	}
	encoded := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: generated.Certificate[0]})
	pkt, err := protocol.NewIdentityPacketWithCertificate(id, "phone", "phone", 0, nil, nil, string(encoded))
	if err != nil {
		t.Fatal(err)
	}
	return pkt
}

func TestHandleBluetoothConnectionAuthenticatesPeers(t *testing.T) {
	serverID := strings.Repeat("a", 32)
	clientID := strings.Repeat("b", 32)
	serverIdentity := bluetoothIdentityFor(t, serverID)
	clientIdentity := bluetoothIdentityFor(t, clientID)

	newEnv := func(id string, identity *protocol.Packet) (*transportEnv, *device.Registry) {
		devices := device.NewRegistry(nil)
		cfg := config.Defaults()
		return &transportEnv{
			bluetoothIdentity: identity,
			devices:           devices,
			plugins:           plugin.NewRegistry(log.Nop()),
			localID:           id,
			cfg:               cfg,
			logger:            log.Nop(),
		}, devices
	}
	serverEnv, serverDevices := newEnv(serverID, serverIdentity)
	clientEnv, clientDevices := newEnv(clientID, clientIdentity)

	serverRaw, clientRaw := net.Pipe()
	serverConn := transport.NewBluetoothConn(serverRaw, "AA:BB:CC:DD:EE:FF", nil)
	clientConn := transport.NewBluetoothConn(clientRaw, "11:22:33:44:55:66", nil)
	defer serverConn.Close()
	defer clientConn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	errs := make(chan error, 2)
	go func() { errs <- serverEnv.HandleBluetoothConnection(ctx, serverConn, "", false) }()
	go func() { errs <- clientEnv.HandleBluetoothConnection(ctx, clientConn, "", false) }()
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("handshake: %v", err)
		}
	}

	serverDev, ok := serverDevices.Get(clientID)
	if !ok {
		t.Fatal("server did not register client")
	}
	clientDev, ok := clientDevices.Get(serverID)
	if !ok {
		t.Fatal("client did not register server")
	}
	if serverDev.PeerCert() == nil || serverDev.PeerCert().Subject.CommonName != clientID {
		t.Fatalf("server peer cert = %+v", serverDev.PeerCert())
	}
	if clientDev.PeerCert() == nil || clientDev.PeerCert().Subject.CommonName != serverID {
		t.Fatalf("client peer cert = %+v", clientDev.PeerCert())
	}
	if serverDev.TransportKind() != transport.KindBluetooth || clientDev.TransportKind() != transport.KindBluetooth {
		t.Fatalf("transport = %q/%q", serverDev.TransportKind(), clientDev.TransportKind())
	}
	if serverDev.BluetoothAddress() != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("server bluetooth address = %q", serverDev.BluetoothAddress())
	}
}

func TestHandleBluetoothConnectionFailsWithoutReadCredit(t *testing.T) {
	rawLocal, rawPeer := net.Pipe()
	defer rawPeer.Close()

	mux := bluetooth.NewMux(rawLocal)
	defer mux.Close()

	// Drain the mux's own version and initial default-channel credit, then
	// send only a version frame. With no READ credit the identity write must
	// hit its deadline instead of holding the link open.
	preamble := make([]byte, 23+21)
	if _, err := io.ReadFull(rawPeer, preamble); err != nil {
		t.Fatalf("drain mux preamble: %v", err)
	}
	version := make([]byte, 23)
	binary.BigEndian.PutUint16(version[1:3], 4)
	binary.BigEndian.PutUint16(version[19:21], 1)
	binary.BigEndian.PutUint16(version[21:23], 1)
	if _, err := rawPeer.Write(version); err != nil {
		t.Fatalf("write version: %v", err)
	}

	id := strings.Repeat("a", 32)
	cfg := config.Defaults()
	cfg.Network.HandshakeTimeout = "200ms"
	env := &transportEnv{
		bluetoothIdentity: bluetoothIdentityFor(t, id),
		devices:           device.NewRegistry(nil),
		plugins:           plugin.NewRegistry(log.Nop()),
		localID:           id,
		cfg:               cfg,
		logger:            log.Nop(),
	}
	conn := transport.NewBluetoothConn(
		bluetooth.NewStreamConn(mux.DefaultChannel(), bluetooth.Addr{}, bluetooth.Addr{Address: "AA:BB:CC:DD:EE:FF"}),
		"AA:BB:CC:DD:EE:FF", nil,
	)
	start := time.Now()
	err := env.HandleBluetoothConnection(context.Background(), conn, "", false)
	if err == nil {
		t.Fatal("handshake succeeded without read credit")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("handshake took %v, want it bounded by the handshake timeout", elapsed)
	}
}

// blockingWriteConn returns a non-identity packet immediately and blocks the
// identity write until the deadline expires, reproducing the early-read path.
type blockingWriteConn struct {
	r            *bytes.Reader
	deadlineHit  chan struct{}
	deadlineOnce sync.Once
	release      chan struct{}
	writeDone    chan struct{}
	writeOnce    sync.Once
}

func (c *blockingWriteConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *blockingWriteConn) Write(p []byte) (int, error) {
	defer c.writeOnce.Do(func() { close(c.writeDone) })
	select {
	case <-c.deadlineHit:
		return 0, os.ErrDeadlineExceeded
	case <-c.release:
		return 0, net.ErrClosed
	}
}

func (c *blockingWriteConn) Close() error                { return nil }
func (c *blockingWriteConn) LocalAddr() net.Addr         { return testAddr("local") }
func (c *blockingWriteConn) RemoteAddr() net.Addr        { return testAddr("remote") }
func (c *blockingWriteConn) SetDeadline(time.Time) error { return nil }
func (c *blockingWriteConn) SetReadDeadline(time.Time) error {
	return nil
}

func (c *blockingWriteConn) SetWriteDeadline(t time.Time) error {
	if t.IsZero() || t.After(time.Now()) {
		return nil
	}
	c.deadlineOnce.Do(func() { close(c.deadlineHit) })
	return nil
}

type testAddr string

func (a testAddr) Network() string { return "test" }
func (a testAddr) String() string  { return string(a) }

func TestHandleBluetoothConnectionJoinsWriterOnReadError(t *testing.T) {
	id := strings.Repeat("a", 32)
	raw := &blockingWriteConn{
		r:           bytes.NewReader([]byte(`{"id":0,"type":"kdeconnect.ping","body":{}}` + "\n")),
		deadlineHit: make(chan struct{}),
		release:     make(chan struct{}),
		writeDone:   make(chan struct{}),
	}
	defer close(raw.release)

	env := &transportEnv{
		bluetoothIdentity: bluetoothIdentityFor(t, id),
		devices:           device.NewRegistry(nil),
		plugins:           plugin.NewRegistry(log.Nop()),
		localID:           id,
		cfg:               config.Defaults(),
		logger:            log.Nop(),
	}
	conn := transport.NewBluetoothConn(raw, "", nil)
	done := make(chan error, 1)
	go func() { done <- env.HandleBluetoothConnection(context.Background(), conn, "", false) }()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected a read error from the non-identity packet")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handshake did not return after the early read error")
	}

	select {
	case <-raw.writeDone:
	case <-time.After(time.Second):
		t.Fatal("identity writer still running after handler returned")
	}
}

func TestReadPeerIdentityRejectsOversizedPacket(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	conn := transport.NewBluetoothConn(left, "", nil)

	writeDone := make(chan struct{})
	go func() {
		defer close(writeDone)
		_, _ = io.WriteString(right, strings.Repeat("x", protocol.MaxIdentityPacketSize+1)+"\n")
	}()
	_, err := readPeerIdentity(conn)
	if !errors.Is(err, protocol.ErrPacketTooLarge) {
		t.Fatalf("readPeerIdentity error = %v, want ErrPacketTooLarge", err)
	}
	<-writeDone
}

func TestHandleBluetoothConnectionRejectsMissingCertificate(t *testing.T) {
	id := strings.Repeat("a", 32)
	peerID := strings.Repeat("b", 32)
	identity, err := protocol.NewIdentityPacket(id, "phone", "phone", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	peerIdentity, err := protocol.NewIdentityPacket(peerID, "phone", "phone", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	env := &transportEnv{
		bluetoothIdentity: identity,
		devices:           device.NewRegistry(nil),
		plugins:           plugin.NewRegistry(log.Nop()),
		localID:           id,
		cfg:               config.Defaults(),
		logger:            log.Nop(),
	}
	serverRaw, clientRaw := net.Pipe()
	defer serverRaw.Close()
	defer clientRaw.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	errs := make(chan error, 1)
	go func() {
		errs <- env.HandleBluetoothConnection(ctx, transport.NewBluetoothConn(serverRaw, "", nil), "", false)
	}()
	clientConn := transport.NewBluetoothConn(clientRaw, "", nil)
	if _, err := clientConn.ReadPacket(); err != nil {
		t.Fatal(err)
	}
	if err := clientConn.WritePacket(peerIdentity); err != nil {
		t.Fatal(err)
	}
	if err := <-errs; err == nil || !strings.Contains(err.Error(), "no certificate") {
		t.Fatalf("handshake error = %v, want missing certificate", err)
	}
}

// useBluetoothHandshakeSettle shortens the production settle for one test.
// Tests using it must not run in parallel with other handshake tests.
func useBluetoothHandshakeSettle(t *testing.T, d time.Duration) {
	t.Helper()
	orig := bluetoothHandshakeFailureSettleDuration
	bluetoothHandshakeFailureSettleDuration = d
	t.Cleanup(func() { bluetoothHandshakeFailureSettleDuration = orig })
}

func newBluetoothHandshakeEnv(t *testing.T, id string) *transportEnv {
	t.Helper()
	return &transportEnv{
		bluetoothIdentity: bluetoothIdentityFor(t, id),
		devices:           device.NewRegistry(nil),
		plugins:           plugin.NewRegistry(log.Nop()),
		localID:           id,
		cfg:               config.Defaults(),
		logger:            log.Nop(),
	}
}

// readOurIdentity consumes the server's identity packet, which proves its
// write completed over the synchronous pipe.
func readOurIdentity(t *testing.T, conn *transport.Conn) {
	t.Helper()
	pkt, err := conn.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	protocol.ReleasePacket(pkt)
}

func TestHandleBluetoothConnectionCancelledCtxAfterWriteSettles(t *testing.T) {
	settle := 300 * time.Millisecond
	useBluetoothHandshakeSettle(t, settle)

	serverID := strings.Repeat("a", 32)
	peerID := strings.Repeat("b", 32)
	env := newBluetoothHandshakeEnv(t, serverID)

	serverRaw, clientRaw := net.Pipe()
	defer serverRaw.Close()
	defer clientRaw.Close()
	serverConn := transport.NewBluetoothConn(serverRaw, "", nil)
	clientConn := transport.NewBluetoothConn(clientRaw, "", nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- env.HandleBluetoothConnection(ctx, serverConn, "", false) }()

	readOurIdentity(t, clientConn)
	cancelAt := time.Now()
	cancel()

	// The peer's (valid) identity is delayed until after cancellation.
	if err := clientConn.WritePacket(bluetoothIdentityFor(t, peerID)); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("handshake error = %v, want context.Canceled", err)
		}
		elapsed := time.Since(cancelAt)
		if elapsed < settle {
			t.Fatalf("returned after %v, want at least the %s settle", elapsed, settle)
		}
		if elapsed > settle+2*time.Second {
			t.Fatalf("returned after %v, want within settle (%s) plus slack", elapsed, settle)
		}
	case <-time.After(settle + 5*time.Second):
		t.Fatal("handshake did not return after cancellation")
	}
}

func TestHandleBluetoothConnectionReadErrorAfterWriteSettles(t *testing.T) {
	settle := 300 * time.Millisecond
	useBluetoothHandshakeSettle(t, settle)

	id := strings.Repeat("a", 32)
	env := newBluetoothHandshakeEnv(t, id)

	serverRaw, clientRaw := net.Pipe()
	defer serverRaw.Close()
	serverConn := transport.NewBluetoothConn(serverRaw, "", nil)
	clientConn := transport.NewBluetoothConn(clientRaw, "", nil)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- env.HandleBluetoothConnection(ctx, serverConn, "", false) }()

	readOurIdentity(t, clientConn)
	closedAt := time.Now()
	if err := clientRaw.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("handshake succeeded after peer closed during read")
		}
		elapsed := time.Since(closedAt)
		if elapsed < settle {
			t.Fatalf("returned after %v, want at least the %s settle", elapsed, settle)
		}
		if elapsed > settle+2*time.Second {
			t.Fatalf("returned after %v, want within settle (%s) plus slack", elapsed, settle)
		}
	case <-time.After(settle + 5*time.Second):
		t.Fatal("handshake did not return after peer closed")
	}
}

func TestHandleBluetoothConnectionSuccessSkipsSettle(t *testing.T) {
	settle := 1500 * time.Millisecond
	useBluetoothHandshakeSettle(t, settle)

	serverID := strings.Repeat("a", 32)
	clientID := strings.Repeat("b", 32)
	serverEnv := newBluetoothHandshakeEnv(t, serverID)
	clientEnv := newBluetoothHandshakeEnv(t, clientID)

	serverRaw, clientRaw := net.Pipe()
	serverConn := transport.NewBluetoothConn(serverRaw, "AA:BB:CC:DD:EE:FF", nil)
	clientConn := transport.NewBluetoothConn(clientRaw, "11:22:33:44:55:66", nil)
	defer serverConn.Close()
	defer clientConn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	errs := make(chan error, 2)
	start := time.Now()
	go func() { errs <- serverEnv.HandleBluetoothConnection(ctx, serverConn, "", false) }()
	go func() { errs <- clientEnv.HandleBluetoothConnection(ctx, clientConn, "", false) }()
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("handshake: %v", err)
		}
	}
	if elapsed := time.Since(start); elapsed >= settle {
		t.Fatalf("successful handshake took %v, want it to skip the %s settle", elapsed, settle)
	}
}
