package connectivity

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
)

var _ plugin.Plugin = (*ConnectivityPlugin)(nil)

type ConnectivityPlugin struct {
	bus         *events.Bus
	mu          sync.Mutex
	lastReports map[string]ConnectivityBody
}

func NewConnectivityPlugin(bus *events.Bus) *ConnectivityPlugin {
	return &ConnectivityPlugin{
		bus:         bus,
		lastReports: make(map[string]ConnectivityBody),
	}
}

type SignalStrength struct {
	NetworkType         string `json:"networkType"`
	NetworkDetailedType string `json:"networkDetailedType,omitempty"`
	SignalStrength      int    `json:"signalStrength"`
}

type ConnectivityBody struct {
	SignalStrengths map[string]SignalStrength `json:"signalStrengths"`
}

func (p *ConnectivityPlugin) Name() string           { return "Connectivity" }
func (p *ConnectivityPlugin) Timeout() time.Duration { return 5 * time.Second }
func (p *ConnectivityPlugin) IncomingTypes() []string {
	return []string{"kdeconnect.connectivity_report"}
}
func (p *ConnectivityPlugin) OutgoingTypes() []string {
	// Android drops connectivity_report.request packets; advertising a
	// type we never send would misstate capabilities. Reports are pushed.
	return nil
}

const (
	maxConnectivitySignals  = 16
	maxConnectivityFieldLen = 64
)

func (p *ConnectivityPlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	var body ConnectivityBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return err
	}
	if len(body.SignalStrengths) > maxConnectivitySignals {
		return fmt.Errorf("connectivity: %d signal strengths exceeds cap %d", len(body.SignalStrengths), maxConnectivitySignals)
	}
	for key, strength := range body.SignalStrengths {
		if len(key) > maxConnectivityFieldLen || len(strength.NetworkType) > maxConnectivityFieldLen || len(strength.NetworkDetailedType) > maxConnectivityFieldLen {
			return fmt.Errorf("connectivity: oversized signal strength field")
		}
	}

	if p.shouldPublish(dev.ID(), body) && p.bus != nil {
		p.bus.Publish(events.TypeConnectivityUpdate, dev.ID(), body)
	}
	return nil
}

func (p *ConnectivityPlugin) shouldPublish(deviceID string, body ConnectivityBody) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	last, ok := p.lastReports[deviceID]
	if ok && connectivityEqual(last, body) {
		return false
	}
	if p.lastReports == nil {
		p.lastReports = make(map[string]ConnectivityBody)
	}
	p.lastReports[deviceID] = body
	return true
}

func connectivityEqual(a, b ConnectivityBody) bool {
	if len(a.SignalStrengths) != len(b.SignalStrengths) {
		return false
	}
	for key, av := range a.SignalStrengths {
		bv, ok := b.SignalStrengths[key]
		if !ok || av != bv {
			return false
		}
	}
	return true
}

// OnConnect intentionally sends nothing: Android's plugin declares empty
// supportedPacketTypes and drops every request, pushing reports on its own.
func (p *ConnectivityPlugin) OnConnect(_ device.Peer) {}

// Report returns the last connectivity report; false means never reported
// (or cleared on disconnect). Feeds watch dumps and on-demand queries.
func (p *ConnectivityPlugin) Report(deviceID string) (ConnectivityBody, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lastReports == nil {
		return ConnectivityBody{}, false
	}
	body, ok := p.lastReports[deviceID]
	return body, ok
}

// ConnectivitySummary implements plugin.ConnectivitySupplier.
func (p *ConnectivityPlugin) ConnectivitySummary(deviceID string) (any, bool) {
	body, ok := p.Report(deviceID)
	if !ok {
		return nil, false
	}
	return body, true
}

// Replay implements plugin.Replayer.
func (p *ConnectivityPlugin) Replay(deviceID string) []events.Event {
	body, ok := p.Report(deviceID)
	if !ok {
		return nil
	}
	return []events.Event{{
		Type:      events.TypeConnectivityUpdate,
		DeviceID:  deviceID,
		Timestamp: time.Now().UTC(),
		Payload:   body,
	}}
}

func (p *ConnectivityPlugin) OnDisconnect(dev device.Peer) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.lastReports, dev.ID())
}
