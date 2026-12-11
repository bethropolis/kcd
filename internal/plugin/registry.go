package plugin

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
	"github.com/bethropolis/kcd/internal/transport"
)

// defaultDispatchTimeout bounds Handle calls with no plugin Timeout; every
// bundled plugin sets one, so this fires for third-party plugins only.
const defaultDispatchTimeout = 15 * time.Second

// Registry manages the set of active plugins and routes packets to them.
type Registry struct {
	plugins             map[string]Plugin // keyed by packet type string
	byName              map[string]Plugin // keyed by plugin.Name()
	list                []Plugin          // ordered list for iteration
	mu                  sync.RWMutex
	logger              log.Logger
	devicePluginEnabled func(deviceID, pluginName string) bool

	// dispatch runs inbound handlers off the device read loop. One worker
	// per (device, plugin) preserves packet order without letting one slow
	// plugin stall unrelated traffic.
	dispatchMu  sync.Mutex
	workers     map[dispatchKey]*dispatchWorker
	closed      map[string]bool
	generations map[string]uint64
}

type policySender struct {
	device.Peer
	allowed    func(string, string) bool
	pluginName string
	logger     log.Logger
}

func (s *policySender) Send(pkt *protocol.Packet) error {
	if s.allowed != nil && !s.allowed(s.ID(), s.pluginName) {
		s.logger.Debug("dropping outbound packet for disabled plugin",
			log.String("plugin", s.pluginName),
			log.String("device_id", s.ID()),
			log.String("type", pkt.Type),
		)
		protocol.ReleasePacket(pkt)
		return fmt.Errorf("%w: outbound packet for disabled plugin %s", device.ErrDropped, s.pluginName)
	}
	return s.Peer.Send(pkt)
}

func (s *policySender) UpdateBattery(charge int, charging bool) {
	if updater, ok := s.Peer.(interface{ UpdateBattery(int, bool) }); ok {
		updater.UpdateBattery(charge, charging)
	}
}

func (s *policySender) GetBattery() (int, bool) {
	if getter, ok := s.Peer.(interface{ GetBattery() (int, bool) }); ok {
		return getter.GetBattery()
	}
	return 0, false
}

// PayloadPeer exposes the underlying payload transport through the policy
// wrapper. Optional capability helpers use this provider so a transport that
// lacks payload channels still falls back instead of appearing capable.
func (s *policySender) PayloadPeer() (device.PayloadPeer, bool) {
	pp, ok := device.AsPayloadPeer(s.Peer)
	if !ok {
		return nil, false
	}
	return &policyPayloadPeer{
		PayloadPeer: pp,
		allowed:     s.allowed,
		pluginName:  s.pluginName,
		deviceID:    s.ID(),
	}, true
}

// TransportKind forwards the concrete transport so Bluetooth-aware plugins
// (including the SFTP guard) see the real link rather than an empty wrapper.
func (s *policySender) TransportKind() transport.Kind {
	if aware, ok := s.Peer.(device.TransportAware); ok {
		return aware.TransportKind()
	}
	return ""
}

// BluetoothAddress forwards the peer address through the policy wrapper.
func (s *policySender) BluetoothAddress() string {
	if aware, ok := s.Peer.(device.TransportAware); ok {
		return aware.BluetoothAddress()
	}
	return ""
}

// policyPayloadPeer applies outbound and inbound plugin policy to payload
// channels, which are opened outside Packet.Send and would otherwise bypass
// the per-device disable switch.
type policyPayloadPeer struct {
	device.PayloadPeer
	allowed    func(string, string) bool
	pluginName string
	deviceID   string
}

func (p *policyPayloadPeer) check() error {
	if p.allowed != nil && !p.allowed(p.deviceID, p.pluginName) {
		return fmt.Errorf("plugin %s is disabled for device %s", p.pluginName, p.deviceID)
	}
	return nil
}

func (p *policyPayloadPeer) PreparePayloadSend(ctx context.Context, path string, size int64) (transport.PayloadSender, error) {
	if err := p.check(); err != nil {
		return nil, err
	}
	return p.PayloadPeer.PreparePayloadSend(ctx, path, size)
}

func (p *policyPayloadPeer) ReceivePayload(ctx context.Context, info *protocol.TransferInfo, size int64, dest string, opts transport.ReceiveOptions) (int64, error) {
	if err := p.check(); err != nil {
		return 0, err
	}
	return p.PayloadPeer.ReceivePayload(ctx, info, size, dest, opts)
}

// SetDevicePluginPolicy installs per-device inbound plugin gating.
func (r *Registry) SetDevicePluginPolicy(policy func(string, string) bool) {
	r.mu.Lock()
	r.devicePluginEnabled = policy
	r.mu.Unlock()
}

// DevicePluginEnabled reports whether a plugin is enabled for a device
// under the installed policy (nil policy allows everything).
func (r *Registry) DevicePluginEnabled(deviceID, pluginName string) bool {
	r.mu.RLock()
	policy := r.devicePluginEnabled
	r.mu.RUnlock()
	return policy == nil || policy(deviceID, pluginName)
}

// NewRegistry creates a new plugin registry.
func NewRegistry(logger log.Logger) *Registry {
	return &Registry{
		plugins:     make(map[string]Plugin),
		byName:      make(map[string]Plugin),
		workers:     make(map[dispatchKey]*dispatchWorker),
		closed:      make(map[string]bool),
		generations: make(map[string]uint64),
		logger:      logger.With(log.String("component", "plugin_registry")),
	}
}

// Register adds a plugin to the registry and indexes it by its incoming types.
func (r *Registry) Register(p Plugin) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.list = append(r.list, p)
	r.byName[p.Name()] = p

	for _, typ := range p.IncomingTypes() {
		if existing, ok := r.plugins[typ]; ok {
			r.logger.Warn("plugin packet type collision, overwriting",
				log.String("type", typ),
				log.String("old_plugin", existing.Name()),
				log.String("new_plugin", p.Name()),
			)
		}
		r.plugins[typ] = p
	}

	r.logger.Debug("registered plugin", log.String("plugin", p.Name()))
}

// Capabilities returns the aggregated incoming and outgoing capabilities
// of all registered plugins, suitable for sending in an Identity packet.
func (r *Registry) Capabilities() (incoming []string, outgoing []string) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, p := range r.list {
		incoming = append(incoming, p.IncomingTypes()...)
		outgoing = append(outgoing, p.OutgoingTypes()...)
	}
	return
}

// All returns a slice of all registered plugins.
func (r *Registry) All() []Plugin {
	r.mu.RLock()
	defer r.mu.RUnlock()

	cpy := make([]Plugin, len(r.list))
	copy(cpy, r.list)
	return cpy
}

// OnConnect is called when a device connects. It calls OnConnect on all registered plugins.
func (r *Registry) OnConnect(dev device.Peer) {
	for _, p := range r.All() {
		p.OnConnect(r.senderFor(p, dev))
	}
}

// OnDisconnect is called when a device disconnects. It calls OnDisconnect on all registered plugins.
func (r *Registry) OnDisconnect(dev device.Peer) {
	for _, p := range r.All() {
		p.OnDisconnect(r.senderFor(p, dev))
	}
}

func (r *Registry) senderFor(p Plugin, dev device.Peer) device.Peer {
	r.mu.RLock()
	policy := r.devicePluginEnabled
	r.mu.RUnlock()
	return &policySender{
		Peer:       dev,
		allowed:    policy,
		pluginName: p.Name(),
		logger:     r.logger,
	}
}

// Close releases resources held by plugins that implement io.Closer. It is a
// shutdown hook, not a deregistration: the registry stays usable for direct
// lookups but no plugin watcher or timer should fire after it returns.
func (r *Registry) Close() {
	for _, pl := range r.All() {
		closer, ok := pl.(io.Closer)
		if !ok {
			continue
		}
		if err := closer.Close(); err != nil {
			r.logger.Warn("plugin close failed",
				log.String("plugin", pl.Name()),
				log.Error(err))
		}
	}
}

// GetByName returns a registered plugin by its Name().
func (r *Registry) GetByName(name string) (Plugin, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.byName[name]
	return p, ok
}

// Lookup finds the registered plugin implementing type T.
func Lookup[T Plugin](r *Registry) (T, bool) {
	if r == nil {
		var zero T
		return zero, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, p := range r.list {
		if typed, ok := p.(T); ok {
			return typed, true
		}
	}
	var zero T
	return zero, false
}
