package remotesystemvolume

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/plugin"
	"github.com/bethropolis/kcd/internal/protocol"
)

var _ plugin.Plugin = (*RemoteSystemVolumePlugin)(nil)

type VolumeBody struct {
	RequestSinks bool       `json:"requestSinks,omitempty"`
	Name         string     `json:"name,omitempty"`
	Volume       *int       `json:"volume,omitempty"`
	Muted        *bool      `json:"muted,omitempty"`
	MaxVolume    int        `json:"maxVolume,omitempty"`
	SinkList     []SinkInfo `json:"sinkList,omitempty"`
}

type SinkInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Volume      int    `json:"volume"`
	Muted       bool   `json:"muted"`
	MaxVolume   int    `json:"maxVolume"`
}

type RemoteSystemVolumePlugin struct {
	logger log.Logger
	bus    *events.Bus
	sinks  sync.Map // device ID -> []SinkInfo
}

func NewRemoteSystemVolumePlugin(bus *events.Bus, logger log.Logger) *RemoteSystemVolumePlugin {
	return &RemoteSystemVolumePlugin{
		logger: logger.With(log.String("plugin", "remotesystemvolume")),
		bus:    bus,
	}
}

func (p *RemoteSystemVolumePlugin) Name() string           { return "RemoteSystemVolume" }
func (p *RemoteSystemVolumePlugin) Timeout() time.Duration { return 5 * time.Second }
func (p *RemoteSystemVolumePlugin) IncomingTypes() []string {
	return []string{"kdeconnect.systemvolume"}
}
func (p *RemoteSystemVolumePlugin) OutgoingTypes() []string {
	return []string{"kdeconnect.systemvolume.request"}
}

func (p *RemoteSystemVolumePlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	var body VolumeBody
	if err := json.Unmarshal(pkt.Body, &body); err != nil {
		return err
	}

	if body.SinkList != nil {
		if len(body.SinkList) > maxRemoteSinks {
			return fmt.Errorf("remotesystemvolume: sink list exceeds cap %d", maxRemoteSinks)
		}
		for i := range body.SinkList {
			body.SinkList[i].Volume = clampVolume(body.SinkList[i].Volume)
			if body.SinkList[i].MaxVolume < 0 {
				body.SinkList[i].MaxVolume = 0
			}
		}
		p.sinks.Store(dev.ID(), body.SinkList)
		if p.bus != nil {
			p.bus.Publish(events.TypeVolumeUpdate, dev.ID(), map[string]any{
				"sinks": body.SinkList,
			})
		}
		return nil
	}

	if body.Name != "" {
		if body.Volume != nil {
			clamped := clampVolume(*body.Volume)
			body.Volume = &clamped
		}
		update := map[string]any{"name": body.Name}
		if val, ok := p.sinks.Load(dev.ID()); ok {
			sinks := append([]SinkInfo(nil), val.([]SinkInfo)...)
			found := false
			for i, s := range sinks {
				if s.Name == body.Name {
					found = true
					if body.Volume != nil {
						sinks[i].Volume = *body.Volume
					}
					if body.Muted != nil {
						sinks[i].Muted = *body.Muted
					}
					break
				}
			}
			p.sinks.Store(dev.ID(), sinks)
			if found {
				for _, sink := range sinks {
					if sink.Name == body.Name {
						update["volume"] = sink.Volume
						update["muted"] = sink.Muted
						break
					}
				}
			}
		}
		if p.bus != nil {
			if _, ok := update["volume"]; !ok && body.Volume != nil {
				update["volume"] = *body.Volume
			}
			if _, ok := update["muted"]; !ok && body.Muted != nil {
				update["muted"] = *body.Muted
			}
			p.bus.Publish(events.TypeVolumeUpdate, dev.ID(), update)
		}
	}

	return nil
}

func (p *RemoteSystemVolumePlugin) ListSinks(deviceID string) []SinkInfo {
	if val, ok := p.sinks.Load(deviceID); ok {
		return append([]SinkInfo(nil), val.([]SinkInfo)...)
	}
	return nil
}

const maxRemoteSinks = 32

func clampVolume(volume int) int {
	if volume < 0 {
		return 0
	}
	if volume > 100 {
		return 100
	}
	return volume
}

func (p *RemoteSystemVolumePlugin) SetVolume(dev device.Peer, sinkName string, volume int) error {
	volumeValue := clampVolume(volume)
	pkt, err := protocol.NewPacket("kdeconnect.systemvolume.request", VolumeBody{
		Name:   sinkName,
		Volume: &volumeValue,
	})
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

func (p *RemoteSystemVolumePlugin) SetMuted(dev device.Peer, sinkName string, muted bool) error {
	mutedValue := muted
	pkt, err := protocol.NewPacket("kdeconnect.systemvolume.request", VolumeBody{
		Name:  sinkName,
		Muted: &mutedValue,
	})
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

func (p *RemoteSystemVolumePlugin) RequestSinkList(dev device.Peer) error {
	pkt, err := protocol.NewPacket("kdeconnect.systemvolume.request", VolumeBody{
		RequestSinks: true,
	})
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

func (p *RemoteSystemVolumePlugin) OnConnect(dev device.Peer) {
	go func() {
		if err := p.RequestSinkList(dev); err != nil {
			p.logger.Warn("failed to request sink list",
				log.String("device", dev.ID()),
				log.Error(err),
			)
		}
	}()
}
func (p *RemoteSystemVolumePlugin) OnDisconnect(dev device.Peer) {
	p.sinks.Delete(dev.ID())
}
