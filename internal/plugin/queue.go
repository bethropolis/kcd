package plugin

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

// dispatchQueueSize bounds one plugin/device queue by packet count. The read
// loop must never block on a plugin; when the queue fills, dropping the
// packet is preferable to stalling every other packet type on the
// connection.
const dispatchQueueSize = 256

// dispatchQueueMaxBytes bounds queued bodies per worker: 256 packets of up
// to 32 MiB would otherwise retain gigabytes behind one slow handler,
// unreclaimable under GOMEMLIMIT because the queue references them.
const dispatchQueueMaxBytes = 8 << 20

// maxClosedDevices bounds the disconnect-gate map; distinct LAN visitors
// otherwise leak one entry each for the daemon's lifetime.
const maxClosedDevices = 1024

type dispatchKey struct {
	deviceID string
	plugin   string
}

type queuedPacket struct {
	ctx  context.Context
	dev  device.Peer
	pkt  *protocol.Packet
	size int64
}

type dispatchWorker struct {
	ch          chan queuedPacket
	stop        chan struct{}
	once        sync.Once
	queuedBytes atomic.Int64
}

func newDispatchWorker() *dispatchWorker {
	return &dispatchWorker{
		ch:   make(chan queuedPacket, dispatchQueueSize),
		stop: make(chan struct{}),
	}
}

func (w *dispatchWorker) halted() bool {
	select {
	case <-w.stop:
		return true
	default:
		return false
	}
}

func (w *dispatchWorker) close() {
	w.once.Do(func() { close(w.stop) })
}

// Enqueue hands pkt to a bounded per-(device, plugin) worker and returns
// whether the caller still owns it. A true result means no worker accepted
// the packet (unknown type, disabled plugin, closed device); a false result
// means the worker or the drop path took ownership.
func (r *Registry) Enqueue(ctx context.Context, dev device.Peer, pkt *protocol.Packet) bool {
	r.mu.RLock()
	p, ok := r.plugins[pkt.Type]
	allowed := r.devicePluginEnabled == nil
	if ok && !allowed {
		allowed = r.devicePluginEnabled(dev.ID(), p.Name())
	}
	r.mu.RUnlock()

	if !ok {
		r.logger.Debug("unhandled packet type", log.String("type", pkt.Type))
		return true
	}
	if !allowed {
		r.logger.Debug("plugin disabled for device",
			log.String("plugin", p.Name()),
			log.String("device_id", dev.ID()))
		return true
	}

	item := queuedPacket{ctx: ctx, dev: dev, pkt: pkt, size: int64(len(pkt.Body))}
	key := dispatchKey{deviceID: dev.ID(), plugin: p.Name()}
	// Keep dispatchMu through the non-blocking send: CloseDevice takes the
	// same lock to stop and drain a worker. Releasing it first lets a packet
	// land in a channel nobody will read, leaking a pooled packet.
	r.dispatchMu.Lock()
	if r.closed[dev.ID()] {
		r.dispatchMu.Unlock()
		protocol.ReleasePacket(pkt)
		return false
	}
	w := r.workers[key]
	if w == nil || w.halted() {
		w = newDispatchWorker()
		r.workers[key] = w
		go r.runDispatchWorker(p, w)
	}
	if w.queuedBytes.Load()+item.size > dispatchQueueMaxBytes {
		r.dispatchMu.Unlock()
		r.logger.Warn("plugin dispatch queue byte budget exceeded, dropping packet",
			log.String("plugin", p.Name()),
			log.String("device_id", dev.ID()),
			log.String("type", pkt.Type),
			log.Int64("bytes", item.size))
		protocol.ReleasePacket(pkt)
		return false
	}
	select {
	case w.ch <- item:
		w.queuedBytes.Add(item.size)
		r.dispatchMu.Unlock()
		return false
	case <-w.stop:
		r.dispatchMu.Unlock()
		protocol.ReleasePacket(pkt)
		return false
	case <-ctx.Done():
		r.dispatchMu.Unlock()
		protocol.ReleasePacket(pkt)
		return false
	default:
		r.dispatchMu.Unlock()
		r.logger.Warn("plugin dispatch queue full, dropping packet",
			log.String("plugin", p.Name()),
			log.String("device_id", dev.ID()),
			log.String("type", pkt.Type))
		protocol.ReleasePacket(pkt)
		return false
	}
}

// OpenDevice clears the disconnect gate and records the session generation
// that now owns it.
func (r *Registry) OpenDevice(deviceID string, generation uint64) {
	r.dispatchMu.Lock()
	delete(r.closed, deviceID)
	r.generations[deviceID] = generation
	r.dispatchMu.Unlock()
}

// CloseDevice stops workers for a disconnected device and releases anything
// still queued. It returns false without touching the gate when generation is
// stale, so a late OnDisconnect cannot tear down a newer session.
func (r *Registry) CloseDevice(deviceID string, generation uint64) bool {
	r.dispatchMu.Lock()
	if current, ok := r.generations[deviceID]; ok && current != generation {
		r.dispatchMu.Unlock()
		return false
	}
	r.closed[deviceID] = true
	for key, w := range r.workers {
		if key.deviceID != deviceID {
			continue
		}
		delete(r.workers, key)
		w.close()
	}
	// The gate above is the stale-close protection; the generation record
	// itself is only needed while the session is live. The closed map is
	// bounded so one-off LAN visitors cannot grow it without limit; the
	// just-closed device is never pruned (its gate must survive).
	delete(r.generations, deviceID)
	if len(r.closed) > maxClosedDevices {
		for id := range r.closed {
			if len(r.closed) <= maxClosedDevices {
				break
			}
			if id != deviceID {
				delete(r.closed, id)
			}
		}
	}
	r.dispatchMu.Unlock()
	return true
}

func (r *Registry) runDispatchWorker(p Plugin, w *dispatchWorker) {
	for {
		select {
		case <-w.stop:
			drainDispatchQueue(w)
			return
		default:
		}
		select {
		case item := <-w.ch:
			w.queuedBytes.Add(-item.size)
			r.handleQueued(p, item)
		case <-w.stop:
			drainDispatchQueue(w)
			return
		}
	}
}

func (r *Registry) handleQueued(p Plugin, item queuedPacket) {
	timeout := p.Timeout()
	if timeout == 0 {
		timeout = defaultDispatchTimeout
	}
	// The handler releases the packet before signalling done, so these fields
	// must be captured now; reading item.pkt here afterwards can observe a
	// recycled packet with an empty type.
	pluginName := p.Name()
	packetType := item.pkt.Type
	deviceID := item.dev.ID()
	ctx, cancel := context.WithTimeout(item.ctx, timeout)
	defer cancel()

	done := make(chan error, 1)
	// The handler owns the packet until it returns, including after a timeout:
	// recycling on timeout would race a handler that ignores ctx cancellation.
	go func() {
		defer protocol.ReleasePacket(item.pkt)
		defer func() {
			if err := recover(); err != nil {
				r.logger.Error("plugin panic recovered",
					log.String("plugin", pluginName),
					log.String("device_id", deviceID),
					log.String("packet_type", packetType),
					log.Any("error", err),
				)
				done <- nil
			}
		}()
		done <- p.Handle(ctx, r.senderFor(p, item.dev), item.pkt)
	}()

	select {
	case err := <-done:
		if err != nil {
			r.logger.Error("plugin handle error",
				log.String("plugin", pluginName),
				log.String("device_id", deviceID),
				log.String("packet_type", packetType),
				log.Error(err),
			)
		}
	case <-ctx.Done():
		r.logger.Warn("plugin handle timeout",
			log.String("plugin", pluginName),
			log.String("device_id", deviceID),
			log.String("packet_type", packetType),
			log.Duration("timeout", timeout),
		)
	}
}

func drainDispatchQueue(w *dispatchWorker) {
	for {
		select {
		case item := <-w.ch:
			w.queuedBytes.Add(-item.size)
			protocol.ReleasePacket(item.pkt)
		default:
			return
		}
	}
}
