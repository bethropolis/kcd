package daemon

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/cert"
	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/ipc"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/plugins/digitizer"
	"github.com/bethropolis/kcd/internal/plugins/pair"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

func TestConfiguredPairListenTimeout(t *testing.T) {
	logger := log.Nop()
	bus := events.NewBus(logger)
	devices := device.NewRegistry(bus)
	plugins := plugin.NewRegistry(logger)
	cfg := config.Defaults()
	cfg.Pairing.ListenTimeout = "1ms"
	pl := pair.NewPairPlugin(devices, nil, cfg.Pairing, nil, bus, logger)
	plugins.Register(pl)

	h := ipc.NewHandler(devices, plugins, bus)
	registerPairRoutes(h, cfg, devices, plugins, bus, nil, 0, nil)

	done := make(chan ipc.Response, 1)
	go func() {
		done <- h.HandleRequest(ipc.Request{Command: ipc.CmdPairListen})
	}()

	select {
	case resp := <-done:
		if resp.OK || !strings.Contains(resp.Error, "(1ms)") {
			t.Fatalf("unexpected response: %+v", resp)
		}
	case <-time.After(time.Second):
		t.Fatal("configured timeout not applied")
	}
}

func TestPairRejectDeclinesPeerRequest(t *testing.T) {
	logger := log.Nop()
	bus := events.NewBus(logger)
	devices := device.NewRegistry(bus)
	plugins := plugin.NewRegistry(logger)
	cfg := config.Defaults()
	pl := pair.NewPairPlugin(devices, nil, cfg.Pairing, nil, bus, logger)
	plugins.Register(pl)

	h := ipc.NewHandler(devices, plugins, bus)
	registerPairRoutes(h, cfg, devices, plugins, bus, nil, 0, nil)

	dev := device.NewDevice("phone1", "Phone", "phone", logger)
	dev.SetState(device.StatePairRequestedByPeer)
	devices.Add(dev)

	payload, _ := json.Marshal(ipc.PairPayload{DeviceID: "phone1", Reject: true})
	resp := h.HandleRequest(ipc.Request{Command: ipc.CmdPair, Payload: payload})
	if !resp.OK {
		t.Fatalf("reject failed: %+v", resp)
	}
	if got := dev.State(); got == device.StatePaired {
		t.Fatalf("reject paired the device (state %v)", got)
	}
}

func TestPairListenReportsExistingRequestKey(t *testing.T) {
	logger := log.Nop()
	bus := events.NewBus(logger)
	devices := device.NewRegistry(bus)
	plugins := plugin.NewRegistry(logger)
	cfg := config.Defaults()

	localTLS, err := cert.GenerateSelfSigned("local-dev")
	if err != nil {
		t.Fatal(err)
	}
	localLeaf, err := x509.ParseCertificate(localTLS.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	peerTLS, err := cert.GenerateSelfSigned("phone1")
	if err != nil {
		t.Fatal(err)
	}
	pl := pair.NewPairPlugin(devices, localLeaf, cfg.Pairing, nil, bus, logger)
	plugins.Register(pl)

	dev := device.NewDevice("phone1", "Phone", "phone", logger)
	devices.Add(dev)

	// Give the device a live session carrying the peer certificate so
	// PeerCert() (and therefore the verification code) resolves.
	peerLeaf, err := x509.ParseCertificate(peerTLS.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	left, right := net.Pipe()
	defer right.Close()
	conn := transport.NewBluetoothConn(left, "AA:BB:CC:DD:EE:FF", nil)
	conn.SetPeerCert(peerLeaf)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dev.Connect(ctx, conn, nil, nil, nil)
	defer dev.Disconnect()

	pkt, err := protocol.NewPacket(protocol.TypePair, protocol.PairBody{Pair: true, Timestamp: time.Now().Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if err := pl.Handle(ctx, dev, pkt); err != nil {
		t.Fatal(err)
	}
	if dev.State() != device.StatePairRequestedByPeer {
		t.Fatalf("state = %v, want PairRequestedByPeer", dev.State())
	}
	wantKey := pl.PairingVerificationKey("phone1")
	if wantKey == "" {
		t.Fatal("setup produced empty verification key")
	}

	h := ipc.NewHandler(devices, plugins, bus)
	registerPairRoutes(h, cfg, devices, plugins, bus, nil, 0, nil)
	resp := h.HandleRequest(ipc.Request{Command: ipc.CmdPairListen})
	if !resp.OK {
		t.Fatalf("pair-listen = %+v, want ok", resp)
	}
	var result ipc.PairListenResult
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.VerificationKey != wantKey {
		t.Fatalf("verificationKey = %q, want %q", result.VerificationKey, wantKey)
	}
}

func TestPairDisconnectedHookResultReported(t *testing.T) {
	logger := log.Nop()
	bus := events.NewBus(logger)
	devices := device.NewRegistry(bus)
	plugins := plugin.NewRegistry(logger)
	cfg := config.Defaults()
	devices.Add(device.NewDevice("phone1", "Phone", "phone", logger))

	payload, _ := json.Marshal(ipc.PairPayload{DeviceID: "phone1"})

	h := ipc.NewHandler(devices, plugins, bus)
	registerPairRoutes(h, cfg, devices, plugins, bus, nil, 0, func(string) (string, error) {
		return "", context.DeadlineExceeded
	})
	resp := h.HandleRequest(ipc.Request{Command: ipc.CmdPair, Payload: payload})
	if resp.OK {
		t.Fatalf("failed dial reported ok: %+v", resp)
	}

	h2 := ipc.NewHandler(devices, plugins, bus)
	registerPairRoutes(h2, cfg, devices, plugins, bus, nil, 0, func(string) (string, error) {
		return "424242", nil
	})
	resp = h2.HandleRequest(ipc.Request{Command: ipc.CmdPair, Payload: payload})
	if !resp.OK {
		t.Fatalf("pair with hook key = %+v, want ok", resp)
	}
	var result ipc.PairResult
	if err := json.Unmarshal(resp.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.VerificationKey != "424242" {
		t.Fatalf("verificationKey = %q, want 424242", result.VerificationKey)
	}
}

func TestRemoteUnpairWipesCachedContacts(t *testing.T) {
	logger := log.Nop()
	bus := events.NewBus(logger)
	devices := device.NewRegistry(bus)
	plugins := plugin.NewRegistry(logger)
	cfg := config.Defaults()
	cfg.Cache.ContactsDir = t.TempDir()
	pl := setupPlugins(cfg, bus, &tls.Config{}, logger, devices, nil, func() {}, plugins)
	if pl == nil {
		t.Fatal("setupPlugins returned no pair plugin")
	}

	dev := device.NewDevice("phone1", "Phone", "phone", logger)
	dev.SetState(device.StatePaired)
	devices.Add(dev)

	contactsDir := filepath.Join(cfg.Cache.ContactsDir, "phone1")
	if err := os.MkdirAll(contactsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(contactsDir, "index.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	pkt, err := protocol.NewPacket(protocol.TypePair, protocol.PairBody{Pair: false})
	if err != nil {
		t.Fatal(err)
	}
	if err := pl.Handle(context.Background(), dev, pkt); err != nil {
		t.Fatal(err)
	}
	if dev.State() != device.StateUnpaired {
		t.Fatalf("state = %v, want Unpaired", dev.State())
	}
	if _, err := os.Stat(contactsDir); !os.IsNotExist(err) {
		t.Fatalf("contacts cache still present after remote unpair (stat err = %v)", err)
	}
}

func TestHelloDigitizerReflectsRegistration(t *testing.T) {
	logger := log.Nop()
	bus := events.NewBus(logger)
	cfg := config.Defaults()
	if !cfg.Plugins.Digitizer {
		t.Fatal("test precondition: digitizer enabled by default")
	}

	helloDigitizer := func(plugs *plugin.Registry) bool {
		t.Helper()
		env := &transportEnv{cfg: cfg, devices: device.NewRegistry(bus), plugins: plugs, logger: logger}
		h := ipc.NewHandler(env.devices, plugs, bus)
		registerIPCRoutes(h, env, nil, context.Background(), time.Now())
		resp := h.HandleRequest(ipc.Request{Command: ipc.CmdHello})
		if !resp.OK {
			t.Fatalf("hello = %+v, want ok", resp)
		}
		var hello ipc.HelloResponse
		if err := json.Unmarshal(resp.Data, &hello); err != nil {
			t.Fatal(err)
		}
		return hello.Plugins["Digitizer"]
	}

	if helloDigitizer(plugin.NewRegistry(logger)) {
		t.Fatal("hello advertises Digitizer with no plugin registered")
	}
	withDigitizer := plugin.NewRegistry(logger)
	withDigitizer.Register(digitizer.NewDigitizerPlugin(bus, logger))
	if !helloDigitizer(withDigitizer) {
		t.Fatal("hello does not advertise a registered Digitizer plugin")
	}
}
