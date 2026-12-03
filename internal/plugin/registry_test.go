package plugin

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// --- mocks ---

type mockPlugin struct {
	name          string
	incomingTypes []string
	outgoingTypes []string
	timeout       time.Duration
	handle        func(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error
	onConnect     func(dev device.Peer)
}

func (m *mockPlugin) Name() string            { return m.name }
func (m *mockPlugin) Timeout() time.Duration  { return m.timeout }
func (m *mockPlugin) IncomingTypes() []string { return m.incomingTypes }
func (m *mockPlugin) OutgoingTypes() []string { return m.outgoingTypes }
func (m *mockPlugin) OnConnect(dev device.Peer) {
	if m.onConnect != nil {
		m.onConnect(dev)
	}
}
func (m *mockPlugin) OnDisconnect(_ device.Peer) {}

func (m *mockPlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	if m.handle != nil {
		return m.handle(ctx, dev, pkt)
	}
	return nil
}

type mockSender struct {
	id   string
	sent int
}

func (m *mockSender) ID() string                 { return m.id }
func (m *mockSender) Name() string               { return "mock" }
func (m *mockSender) State() device.PairingState { return device.StatePaired }
func (m *mockSender) Send(_ *protocol.Packet) error {
	m.sent++
	return nil
}
func (m *mockSender) IsConnected() bool           { return true }
func (m *mockSender) RemoteIP() net.IP            { return nil }
func (m *mockSender) PeerCert() *x509.Certificate { return nil }
func (m *mockSender) HasCapability(_ string) bool { return false }

// --- tests ---

func TestDispatch_FastPlugin_ReturnsTrue(t *testing.T) {
	logger := log.NewDevelopment()
	r := NewRegistry(logger)

	r.Register(&mockPlugin{
		name:          "fast",
		incomingTypes: []string{"test.fast"},
		timeout:       5 * time.Second,
		handle: func(_ context.Context, _ device.Peer, _ *protocol.Packet) error {
			return nil
		},
	})

	pkt := protocol.AcquirePacket()
	pkt.Type = "test.fast"

	ok := r.Dispatch(context.Background(), &mockSender{id: "dev1"}, pkt)
	if !ok {
		t.Error("Dispatch returned false for a fast plugin, expected true")
	}
}

func TestDispatch_SlowPluginTimeout_ReturnsFalse(t *testing.T) {
	logger := log.NewDevelopment()
	r := NewRegistry(logger)

	slowDone := make(chan struct{})

	r.Register(&mockPlugin{
		name:          "slow",
		incomingTypes: []string{"test.slow"},
		timeout:       10 * time.Millisecond, // very short timeout
		handle: func(ctx context.Context, _ device.Peer, _ *protocol.Packet) error {
			defer close(slowDone)
			<-ctx.Done()
			return ctx.Err()
		},
	})

	pkt := protocol.AcquirePacket()
	pkt.Type = "test.slow"

	ok := r.Dispatch(context.Background(), &mockSender{id: "dev2"}, pkt)
	if ok {
		t.Error("Dispatch returned true for a timed-out plugin, expected false")
	}

	// Wait for the background goroutine to finish so we don't leak it.
	select {
	case <-slowDone:
	case <-time.After(time.Second):
		t.Fatal("background goroutine did not finish within 1s")
	}
}

func TestDispatch_UnregisteredType_ReturnsTrue(t *testing.T) {
	logger := log.NewDevelopment()
	r := NewRegistry(logger)

	pkt := protocol.AcquirePacket()
	pkt.Type = "no.such.type"

	ok := r.Dispatch(context.Background(), &mockSender{id: "dev3"}, pkt)
	if !ok {
		t.Error("Dispatch returned false for unregistered type, expected true")
	}
}

func TestEnqueueRunsSlowPluginOffReadLoop(t *testing.T) {
	r := NewRegistry(log.NewDevelopment())
	defer r.CloseDevice("dev")

	slowStarted := make(chan struct{})
	releaseSlow := make(chan struct{})
	slowDone := make(chan struct{})
	r.Register(&mockPlugin{
		name:          "slow",
		incomingTypes: []string{"test.slow.enqueue"},
		timeout:       5 * time.Second,
		handle: func(_ context.Context, _ device.Peer, _ *protocol.Packet) error {
			close(slowStarted)
			<-releaseSlow
			close(slowDone)
			return nil
		},
	})
	fastDone := make(chan struct{})
	r.Register(&mockPlugin{
		name:          "fast",
		incomingTypes: []string{"test.fast.enqueue"},
		timeout:       time.Second,
		handle: func(_ context.Context, _ device.Peer, _ *protocol.Packet) error {
			close(fastDone)
			return nil
		},
	})

	sender := &mockSender{id: "dev"}
	slowPkt := protocol.AcquirePacket()
	slowPkt.Type = "test.slow.enqueue"
	if r.Enqueue(context.Background(), sender, slowPkt) {
		t.Fatal("slow packet was not accepted by a worker")
	}
	select {
	case <-slowStarted:
	case <-time.After(time.Second):
		t.Fatal("slow handler did not start")
	}

	// The read loop must be able to hand a second packet to a different
	// plugin while the first handler is still blocked.
	fastPkt := protocol.AcquirePacket()
	fastPkt.Type = "test.fast.enqueue"
	if r.Enqueue(context.Background(), sender, fastPkt) {
		t.Fatal("fast packet was not accepted by a worker")
	}
	select {
	case <-fastDone:
	case <-time.After(time.Second):
		t.Fatal("fast plugin was blocked behind the slow plugin")
	}

	close(releaseSlow)
	select {
	case <-slowDone:
	case <-time.After(time.Second):
		t.Fatal("slow handler did not finish")
	}
}

// capabilitySender carries the optional transport capabilities that the
// policy wrapper used to erase. Plugins assert for these at runtime, so the
// wrapper must expose them without widening the base Peer interface.
type capabilitySender struct {
	mockSender
}

func (s *capabilitySender) PreparePayloadSend(context.Context, string, int64) (transport.PayloadSender, error) {
	return nil, nil
}

func (s *capabilitySender) ReceivePayload(context.Context, *protocol.TransferInfo, int64, string, transport.ReceiveOptions) (int64, error) {
	return 0, nil
}

func (s *capabilitySender) TransportKind() transport.Kind { return transport.KindBluetooth }
func (s *capabilitySender) BluetoothAddress() string      { return "AA:BB:CC:DD:EE:FF" }

func TestSenderForPreservesOptionalCapabilities(t *testing.T) {
	r := NewRegistry(log.NewDevelopment())
	var got device.Peer
	r.Register(&mockPlugin{
		name:          "mpris",
		incomingTypes: []string{"test.mpris"},
		timeout:       time.Second,
		onConnect:     func(dev device.Peer) { got = dev },
	})

	sender := &capabilitySender{mockSender: mockSender{id: "dev"}}
	r.OnConnect(sender)
	if got == nil {
		t.Fatal("OnConnect did not receive a device")
	}
	if _, ok := device.AsPayloadPeer(got); !ok {
		t.Fatal("policy wrapper erased payload capability")
	}
	if !device.PeerUsesBluetooth(got) {
		t.Fatal("policy wrapper erased Bluetooth transport")
	}
	if address := got.(device.TransportAware).BluetoothAddress(); address != "AA:BB:CC:DD:EE:FF" {
		t.Fatalf("Bluetooth address = %q", address)
	}
}

func TestPolicyPayloadPeerRejectsDisabledPlugin(t *testing.T) {
	r := NewRegistry(log.NewDevelopment())
	r.SetDevicePluginPolicy(func(deviceID, pluginName string) bool {
		return deviceID != "blocked" || pluginName != "restricted"
	})
	var got device.Peer
	r.Register(&mockPlugin{
		name:          "restricted",
		incomingTypes: []string{"test.restricted.cap"},
		timeout:       time.Second,
		onConnect:     func(dev device.Peer) { got = dev },
	})

	r.OnConnect(&capabilitySender{mockSender: mockSender{id: "blocked"}})
	pp, ok := device.AsPayloadPeer(got)
	if !ok {
		t.Fatal("payload capability missing through policy wrapper")
	}
	if _, err := pp.PreparePayloadSend(context.Background(), "/tmp/file", 1); err == nil {
		t.Fatal("disabled plugin was allowed to open a payload channel")
	}
}

func TestEnqueueAcceptsMPRISBurstBeyondLegacyLimit(t *testing.T) {
	r := NewRegistry(log.NewDevelopment())
	defer r.CloseDevice("burst")
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	r.Register(&mockPlugin{
		name:          "mpris",
		incomingTypes: []string{"test.burst"},
		timeout:       10 * time.Second,
		handle: func(context.Context, device.Peer, *protocol.Packet) error {
			once.Do(func() { close(started) })
			<-release
			return nil
		},
	})

	sender := &mockSender{id: "burst"}
	first := protocol.AcquirePacket()
	first.Type = "test.burst"
	if r.Enqueue(context.Background(), sender, first) {
		t.Fatal("first burst packet was not queued")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("burst handler did not start")
	}

	// All 32 packets must be accepted while the worker is busy, or
	// metadata/art bursts get silently truncated.
	for i := 0; i < 32; i++ {
		pkt := protocol.AcquirePacket()
		pkt.Type = "test.burst"
		if r.Enqueue(context.Background(), sender, pkt) {
			t.Fatalf("burst packet %d was rejected", i)
		}
	}
	close(release)
}

func TestQueuedErrorLogKeepsPacketType(t *testing.T) {
	logger, captured := log.Observe()
	r := NewRegistry(logger)
	defer r.CloseDevice("log-device")
	r.Register(&mockPlugin{
		name:          "logger",
		incomingTypes: []string{"test.log"},
		timeout:       time.Second,
		handle: func(context.Context, device.Peer, *protocol.Packet) error {
			return errors.New("boom")
		},
	})
	pkt := protocol.AcquirePacket()
	pkt.Type = "test.log"
	if r.Enqueue(context.Background(), &mockSender{id: "log-device"}, pkt) {
		t.Fatal("packet not queued")
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		for _, entry := range captured() {
			if strings.Contains(entry, "plugin handle error") &&
				strings.Contains(entry, "packet_type=test.log") {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("missing captured packet type; logs: %v", captured())
}

func TestDispatch_OutboundPolicyBlocksPluginSender(t *testing.T) {
	logger := log.NewDevelopment()
	r := NewRegistry(logger)
	r.SetDevicePluginPolicy(func(deviceID, pluginName string) bool {
		return deviceID != "blocked" || pluginName != "restricted"
	})
	sender := &mockSender{id: "blocked"}
	r.Register(&mockPlugin{
		name:          "restricted",
		incomingTypes: []string{"test.restricted"},
		handle: func(_ context.Context, dev device.Peer, _ *protocol.Packet) error {
			pkt := protocol.AcquirePacket()
			pkt.Type = "test.outbound"
			return dev.Send(pkt)
		},
	})

	pkt := protocol.AcquirePacket()
	pkt.Type = "test.restricted"
	if !r.Dispatch(context.Background(), sender, pkt) {
		t.Fatal("Dispatch returned false for a fast plugin")
	}
	if sender.sent != 0 {
		t.Fatalf("blocked plugin sent %d packets", sender.sent)
	}
}
