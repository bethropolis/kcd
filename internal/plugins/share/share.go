package share

import (
	"context"
	"crypto/tls"
	"time"

	"github.com/bethropolis/kcd/internal/config"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/transport"
)

var _ plugin.Plugin = (*SharePlugin)(nil)

func NewSharePlugin(downloadDir string, cfg config.ShareConfig, tlsConfig *tls.Config, bus *events.Bus, logger log.Logger, options ...transport.SidechannelOptions) *SharePlugin {
	var sidechannel transport.SidechannelOptions
	if len(options) > 0 {
		sidechannel = options[0]
	}
	return &SharePlugin{
		sidechannel:    sidechannel,
		DownloadDir:    downloadDir,
		cfg:            cfg,
		TLSConfig:      tlsConfig,
		Logger:         logger.With(log.String("plugin", "share")),
		bus:            bus,
		receiveSem:     make(chan struct{}, maxConcurrentShareReceives),
		receiveCancels: make(map[string]map[uint64]context.CancelFunc),
	}
}

// trackReceive registers a receive context for disconnect cancellation and
// returns its ID. Lazily initializes maps for plugins built by struct
// literal in tests.
func (p *SharePlugin) trackReceive(deviceID string, cancel context.CancelFunc) uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.receiveSem == nil {
		p.receiveSem = make(chan struct{}, maxConcurrentShareReceives)
	}
	if p.receiveCancels == nil {
		p.receiveCancels = make(map[string]map[uint64]context.CancelFunc)
	}
	p.receiveSeq++
	id := p.receiveSeq
	if p.receiveCancels[deviceID] == nil {
		p.receiveCancels[deviceID] = make(map[uint64]context.CancelFunc)
	}
	p.receiveCancels[deviceID][id] = cancel
	return id
}

func (p *SharePlugin) untrackReceive(deviceID string, id uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if byID, ok := p.receiveCancels[deviceID]; ok {
		delete(byID, id)
		if len(byID) == 0 {
			delete(p.receiveCancels, deviceID)
		}
	}
}

func (p *SharePlugin) cancelReceives(deviceID string) {
	p.mu.Lock()
	byID := p.receiveCancels[deviceID]
	delete(p.receiveCancels, deviceID)
	p.mu.Unlock()
	for _, cancel := range byID {
		cancel()
	}
}

func (p *SharePlugin) Name() string { return "Share" }

func (p *SharePlugin) Timeout() time.Duration { return 0 }

func (p *SharePlugin) IncomingTypes() []string {
	return []string{"kdeconnect.share.request", "kdeconnect.share.request.update"}
}

func (p *SharePlugin) OutgoingTypes() []string {
	return []string{"kdeconnect.share.request"}
}

func (p *SharePlugin) OnConnect(dev device.Peer) {}

func (p *SharePlugin) OnDisconnect(dev device.Peer) {
	p.cancelReceives(dev.ID())
}
