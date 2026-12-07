package daemon

import (
	"bytes"
	"context"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// A rejected peer certificate must not rename the device, advance LastSeen,
// change its protocol version, replace its capabilities, or touch its pinned
// certificate or persisted dial target.
func TestFinishConnectionRejectedIdentityDoesNotMutateDevice(t *testing.T) {
	pinnedCert, err := cert.GenerateSelfSigned(testPeerID)
	if err != nil {
		t.Fatal(err)
	}
	wrongCert, err := cert.GenerateSelfSigned(testPeerID)
	if err != nil {
		t.Fatal(err)
	}
	pinnedParsed, err := x509.ParseCertificate(pinnedCert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	wrongParsed, err := x509.ParseCertificate(wrongCert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}

	lastSeen := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	statePath := filepath.Join(t.TempDir(), "devices.json")
	info := device.DeviceInfo{
		ID:               testPeerID,
		Name:             "Original name",
		Type:             "phone",
		State:            device.StatePaired,
		CertFP:           cert.Fingerprint(pinnedParsed),
		LastSeen:         lastSeen,
		LastIP:           "192.0.2.4",
		LastPort:         1740,
		Transport:        string(transport.KindBluetooth),
		BluetoothAddress: "AA:BB:CC:DD:EE:FF",
	}
	if err := device.SaveDevices(statePath, []device.DeviceInfo{info}); err != nil {
		t.Fatal(err)
	}
	devices := device.NewRegistry(nil)
	if err := devices.Load(statePath, log.Nop()); err != nil {
		t.Fatal(err)
	}
	dev, ok := devices.Get(testPeerID)
	if !ok {
		t.Fatal("loaded device is missing from the registry")
	}
	dev.SetPeerProtocolVersion(7)
	dev.IncomingCaps = []string{"old.incoming"}
	dev.OutgoingCaps = []string{"old.outgoing"}

	before := dev.Info()
	beforeProtocol := dev.PeerProtocolVersion()
	beforeIncoming := append([]string(nil), dev.IncomingCaps...)
	beforeOutgoing := append([]string(nil), dev.OutgoingCaps...)
	beforeStatePath := filepath.Join(t.TempDir(), "before.json")
	if err := devices.Save(beforeStatePath); err != nil {
		t.Fatal(err)
	}
	beforeState, err := os.ReadFile(beforeStatePath)
	if err != nil {
		t.Fatal(err)
	}

	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	conn := transport.NewBluetoothConn(left, "AA:BB:CC:DD:EE:FF", wrongParsed)
	env := &transportEnv{
		devices: devices,
		plugins: plugin.NewRegistry(log.Nop()),
		localID: testLocalID,
		cfg:     config.Defaults(),
		logger:  log.Nop(),
	}
	body := protocol.IdentityBody{
		DeviceID:             testPeerID,
		DeviceName:           "Attacker name",
		DeviceType:           "desktop",
		ProtocolVersion:      99,
		TCPPort:              9999,
		IncomingCapabilities: []string{"evil.incoming"},
		OutgoingCapabilities: []string{"evil.outgoing"},
	}
	err = env.finishConnection(context.Background(), conn, body, wrongParsed, false)
	if err == nil || !strings.Contains(err.Error(), "fingerprint") {
		t.Fatalf("finishConnection error = %v, want fingerprint mismatch", err)
	}

	after := dev.Info()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("device info changed after rejected identity:\nbefore=%+v\nafter=%+v", before, after)
	}
	if got := dev.PeerProtocolVersion(); got != beforeProtocol {
		t.Fatalf("peer protocol version = %d, want %d", got, beforeProtocol)
	}
	if !reflect.DeepEqual(dev.IncomingCaps, beforeIncoming) {
		t.Fatalf("incoming capabilities changed: %v -> %v", beforeIncoming, dev.IncomingCaps)
	}
	if !reflect.DeepEqual(dev.OutgoingCaps, beforeOutgoing) {
		t.Fatalf("outgoing capabilities changed: %v -> %v", beforeOutgoing, dev.OutgoingCaps)
	}
	if got, ok := devices.Get(testPeerID); !ok || got != dev {
		t.Fatal("rejected identity replaced or removed the registered device")
	}
	afterStatePath := filepath.Join(t.TempDir(), "after.json")
	if err := devices.Save(afterStatePath); err != nil {
		t.Fatal(err)
	}
	afterState, err := os.ReadFile(afterStatePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeState, afterState) {
		t.Fatalf("persisted device state changed after rejected identity:\nbefore=%s\nafter=%s", beforeState, afterState)
	}
}
