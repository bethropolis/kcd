package digitizer

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

const (
	defaultWidth  = 1920
	defaultHeight = 1080
	// maxDimension caps peer-declared tablet bounds (uinput abs ranges are
	// int32, but unbounded declarations are never legitimate).
	maxDimension = 65535
)

func (p *DigitizerPlugin) Handle(_ context.Context, dev device.Peer, pkt *protocol.Packet) error {
	switch pkt.Type {
	case "kdeconnect.digitizer.session":
		var body SessionBody
		if err := json.Unmarshal(pkt.Body, &body); err != nil {
			return fmt.Errorf("digitizer: decode session body: %w", err)
		}
		p.handleSession(dev, body)

	case "kdeconnect.digitizer":
		p.mu.Lock()
		session := p.sessions[dev.ID()]
		dims := p.sessionDims[dev.ID()]
		p.mu.Unlock()

		if session == nil {
			// Spec: packets must not be processed without an active session
			return nil
		}

		var body DigitizerBody
		if err := json.Unmarshal(pkt.Body, &body); err != nil {
			return fmt.Errorf("digitizer: decode event body: %w", err)
		}
		if body.X != nil {
			*body.X = min(max(*body.X, 0), dims[0])
		}
		if body.Y != nil {
			*body.Y = min(max(*body.Y, 0), dims[1])
		}

		if err := session.SendEvent(body); err != nil {
			p.logger.Warn("digitizer: send event failed", log.String("device_id", dev.ID()), log.Error(err))
		}
	}
	return nil
}

func (p *DigitizerPlugin) handleSession(dev device.Peer, body SessionBody) {
	p.mu.Lock()
	gen := p.nextSessionGenLocked(dev.ID())
	existing := p.sessions[dev.ID()]
	if existing != nil {
		delete(p.sessions, dev.ID())
	}
	delete(p.sessionDims, dev.ID())
	p.mu.Unlock()

	if existing != nil {
		_ = existing.Close()
	}

	switch body.Action {
	case "start":
		width := body.Width
		height := body.Height
		if width <= 0 {
			width = defaultWidth
		}
		if height <= 0 {
			height = defaultHeight
		}
		width = min(width, maxDimension)
		height = min(height, maxDimension)

		tab, err := p.creator(width, height)
		if err != nil {
			p.logger.Warn("digitizer: failed to create tablet device",
				log.String("device_id", dev.ID()),
				log.Error(err),
			)
			return
		}

		p.mu.Lock()
		if p.sessionGen[dev.ID()] != gen {
			// Disconnect (or a newer start) won the race while the tablet
			// was being created: drop it instead of leaking a phantom
			// uinput device nobody will ever close.
			p.mu.Unlock()
			_ = tab.Close()
			p.logger.Debug("digitizer: session superseded during creation, dropping",
				log.String("device_id", dev.ID()))
			return
		}
		if p.sessionDims == nil {
			p.sessionDims = make(map[string][2]float64)
		}
		p.sessions[dev.ID()] = tab
		p.sessionDims[dev.ID()] = [2]float64{float64(width), float64(height)}
		p.mu.Unlock()

		p.logger.Info("digitizer: session started",
			log.String("device_id", dev.ID()),
			log.Int("width", int(width)),
			log.Int("height", int(height)),
		)

		if p.bus != nil {
			p.bus.Publish(events.TypeDigitizerSession, dev.ID(), map[string]any{
				"active": true,
				"width":  width,
				"height": height,
			})
		}

	case "end":
		p.logger.Info("digitizer: session ended by peer", log.String("device_id", dev.ID()))
		if p.bus != nil {
			p.bus.Publish(events.TypeDigitizerSession, dev.ID(), map[string]any{
				"active": false,
			})
		}
	}
}
