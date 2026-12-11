//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/testutil"
	"github.com/bethropolis/kcd/internal/testutil/daemonstart"
)

func TestBatteryUpdateFlowIntegration(t *testing.T) {
	dir := testutil.ShortTempDir(t)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("XDG_CACHE_HOME", dir)

	cfg := config.Defaults()
	cfg.TCPPort = daemonstart.FreeTCPPort(t)
	cfg.SocketPath = dir + "/kcd.sock"
	cfg.CertFile = dir + "/cert.pem"
	cfg.KeyFile = dir + "/key.pem"
	cfg.DeviceID = "test-daemon-battery"
	cfg.LogLevel = "debug"
	cfg.Plugins.Battery = true
	cfg.Plugins.Notification = false
	cfg.Plugins.Clipboard = false
	cfg.Plugins.Share = false
	cfg.Plugins.RunCommand = false
	cfg.Plugins.MPRIS = false
	cfg.Plugins.Ping = false
	cfg.Plugins.Telephony = false
	cfg.Plugins.Connectivity = false
	cfg.Plugins.Mousepad = false
	cfg.Plugins.SFTP = false
	cfg.Plugins.FindMyPhone = false
	cfg.Plugins.LockDevice = false
	cfg.Plugins.SystemVolume = false
	cfg.Plugins.SMS = false

	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}

	_, cl := daemonstart.StartTestDaemon(t, cfg)

	evCh := make(chan events.Event, 4)
	go func() {
		_ = cl.Watch(context.Background(), []string{"battery.update"}, evCh)
	}()

	time.Sleep(100 * time.Millisecond)

	peerCertFile := dir + "/peer-cert.pem"
	peerKeyFile := dir + "/peer-key.pem"
	peerCertPair, err := cert.LoadOrGenerate(peerCertFile, peerKeyFile, testutil.DefaultMockPeerID)
	if err != nil {
		t.Fatalf("peer cert: %v", err)
	}
	peerTlsCfg := cert.TLSConfig(peerCertPair)

	peer := testutil.NewMockPeer(t, peerTlsCfg)
	conn := peer.Dial(daemonstart.TCPAddr(cfg))
	defer conn.Close()

	_, _ = peer.ReadPacket(conn)

	identPkt, _ := protocol.NewPacket(protocol.TypeIdentity, protocol.IdentityBody{
		DeviceID:        testutil.DefaultMockPeerID,
		DeviceName:      "Mock Peer",
		DeviceType:      "phone",
		ProtocolVersion: protocol.ProtocolVersion,
	})
	_ = peer.SendPacket(conn, identPkt)

	pairPkt, _ := protocol.NewPairPacket(protocol.PairAccept, time.Now().Unix())
	_ = peer.SendPacket(conn, pairPkt)

	time.Sleep(100 * time.Millisecond)

	if _, err := cl.Pair(testutil.DefaultMockPeerID); err != nil {
		t.Fatalf("accept pair: %v", err)
	}
	time.Sleep(100 * time.Millisecond)

	battPkt, err := protocol.NewPacket("kdeconnect.battery", map[string]interface{}{
		"currentCharge":  77,
		"isCharging":     true,
		"thresholdEvent": 0,
	})
	if err != nil {
		t.Fatalf("build battery pkt: %v", err)
	}
	if err := peer.SendPacket(conn, battPkt); err != nil {
		t.Fatalf("send battery: %v", err)
	}

	ev := nextDomainEvent(t, evCh, 3*time.Second)
	payload, _ := json.Marshal(ev.Payload)
	t.Logf("battery event: %s", payload)
	if ev.Type != events.TypeBatteryUpdate {
		t.Errorf("expected battery.update, got %s", ev.Type)
	}
}
