package systemvolume

import (
	"context"
	"encoding/json"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

func (p *SystemVolumePlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	if !p.audio.Available() {
		return nil // No audio backend, silently ignore.
	}

	var body VolumeBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return err
	}

	if body.RequestSinks {
		go p.sendSinkList(dev)
		return nil
	}

	if body.Volume == nil && body.Muted == nil {
		if body.Enabled != nil && *body.Enabled {
			go p.sendSinkList(dev)
		}
		return nil
	}

	go func() {
		if body.Name == "" {
			body.Name = "@DEFAULT_AUDIO_SINK@"
		}
		// Only the default sink is addressable through this backend.
		// Silently applying a named-sink request to the default sink
		// would change the wrong output; refuse honestly instead.
		switch body.Name {
		case "", "default", "@DEFAULT_SINK@", "@DEFAULT_AUDIO_SINK@":
		default:
			p.logger.Warn("systemvolume: unsupported sink name, only the default sink is available",
				log.String("sink", body.Name))
			return
		}
		if body.Volume != nil {
			clamped := min(max(*body.Volume, 0), 100)
			body.Volume = &clamped
		}
		var err error
		switch {
		case body.Volume != nil && body.Muted != nil:
			err = p.setVolume(body.Name, *body.Volume, *body.Muted)
		case body.Volume != nil:
			err = p.setVolumeOnly(*body.Volume)
		case body.Muted != nil:
			err = p.setMutedOnly(*body.Muted)
		}
		if err != nil {
			p.logger.Warn("systemvolume: failed to set volume", log.Error(err))
			return
		}
		sinks, err := p.getSinks()
		if err != nil {
			p.logger.Warn("systemvolume: failed to read sinks after set", log.Error(err))
			return
		}
		if p.bus != nil && len(sinks) > 0 {
			p.bus.Publish(events.TypeVolumeUpdate, dev.ID(), map[string]any{"name": sinks[0].Name, "volume": sinks[0].Volume, "muted": sinks[0].Muted})
		}
		p.sendSinks(dev, sinks)
	}()

	return nil
}

func (p *SystemVolumePlugin) sendSinkList(dev device.Peer) {
	sinks, err := p.getSinks()
	if err != nil {
		p.logger.Warn("systemvolume: failed to read sinks", log.Error(err))
		return
	}
	p.sendSinks(dev, sinks)
}

func (p *SystemVolumePlugin) sendSinks(dev device.Peer, sinks []SinkInfo) {
	pkt, err := protocol.NewPacket("kdeconnect.systemvolume", sinkListBody{SinkList: sinks})
	if err != nil {
		p.logger.Error("systemvolume: failed to create sink list packet", log.Error(err))
		return
	}
	if err := dev.Send(pkt); err != nil {
		p.logger.Error("systemvolume: failed to send sink list", log.Error(err))
	}
}
