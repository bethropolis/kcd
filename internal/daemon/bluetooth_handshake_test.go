package daemon

import (
	"context"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"strings"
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
