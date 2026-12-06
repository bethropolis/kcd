package daemon

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"strings"
	"testing"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

const testLocalID = "0123456789abcdef0123456789abcdef"
const testPeerID = "fedcba9876543210fedcba9876543210"

func runHandleNewConnection(t *testing.T, peerCertID, peerName string) error {
	t.Helper()
	localCert, err := cert.GenerateSelfSigned(testLocalID)
	if err != nil {
		t.Fatal(err)
	}
	peerCert, err := cert.GenerateSelfSigned(peerCertID)
	if err != nil {
		t.Fatal(err)
	}
	serverRaw, clientRaw := net.Pipe()
	t.Cleanup(func() {
		_ = serverRaw.Close()
		_ = clientRaw.Close()
	})
	serverTLS := tls.Server(serverRaw, &tls.Config{
		Certificates: []tls.Certificate{*localCert},
		ClientAuth:   tls.RequireAnyClientCert,
	})
	clientTLS := tls.Client(clientRaw, &tls.Config{
		Certificates:       []tls.Certificate{*peerCert},
		InsecureSkipVerify: true,
	})
	localIdentity, err := protocol.NewIdentityPacket(testLocalID, "Local", "desktop", 1716, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer protocol.ReleasePacket(localIdentity)
	peerIdentity, err := protocol.NewIdentityPacket(testPeerID, peerName, "phone", 1716, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer protocol.ReleasePacket(peerIdentity)

	result := make(chan error, 1)
	go func() {
		result <- handleNewConnection(
			context.Background(),
			transport.NewConn(serverTLS),
			localIdentity,
			&protocol.IdentityBody{DeviceID: testPeerID, ProtocolVersion: protocol.ProtocolVersion},
			"",
			device.NewRegistry(nil),
			plugin.NewRegistry(log.Nop()),
			testLocalID,
			nil,
			log.Nop(),
			config.Defaults(),
		)
	}()

	clientConn := transport.NewConn(clientTLS)
	pkt, err := clientConn.ReadPacket()
	if err != nil {
		t.Fatal(err)
	}
	protocol.ReleasePacket(pkt)
	if err := clientConn.WritePacket(peerIdentity); err != nil {
		t.Fatal(err)
	}
	return <-result
}

func TestHandleNewConnectionRejectsCertificateCNMismatch(t *testing.T) {
	err := runHandleNewConnection(t, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "Peer")
	if err == nil || !strings.Contains(err.Error(), "certificate CN") {
		t.Fatalf("handshake error = %v, want certificate CN mismatch", err)
	}
}

func TestHandleNewConnectionRejectsEmptyDeviceName(t *testing.T) {
	err := runHandleNewConnection(t, testPeerID, "!!!")
	if err == nil || !strings.Contains(err.Error(), "device name") {
		t.Fatalf("handshake error = %v, want empty device name", err)
	}
}

func TestFinishConnectionRejectsEmptyPairedFingerprint(t *testing.T) {
	peerCert, err := cert.GenerateSelfSigned(testPeerID)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(peerCert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	devices := device.NewRegistry(nil)
	dev := device.NewDevice(testPeerID, "Peer", "phone", log.Nop())
	dev.SetState(device.StatePaired)
	devices.Add(dev)

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	conn := transport.NewBluetoothConn(left, "AA:BB:CC:DD:EE:FF", parsed)
	env := &transportEnv{
		devices: devices,
		plugins: plugin.NewRegistry(log.Nop()),
		localID: testLocalID,
		cfg:     config.Defaults(),
		logger:  log.Nop(),
	}
	body := protocol.IdentityBody{
		DeviceID:        testPeerID,
		DeviceName:      "Peer",
		DeviceType:      "phone",
		ProtocolVersion: protocol.ProtocolVersion,
	}
	err = env.finishConnection(context.Background(), conn, body, parsed, false)
	if err == nil || !strings.Contains(err.Error(), "fingerprint") {
		t.Fatalf("finishConnection error = %v, want fingerprint mismatch", err)
	}
}
