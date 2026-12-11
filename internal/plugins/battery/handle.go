package battery

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bethropolis/kcd/internal/desktop/notify"
	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

// Handle processes incoming battery packets.
func (p *BatteryPlugin) Handle(ctx context.Context, dev device.Peer, pkt *protocol.Packet) error {
	switch pkt.Type {
	case "kdeconnect.battery":
		var body BatteryBody
		if err := json.Unmarshal(pkt.Body, &body); err != nil {
			return fmt.Errorf("battery: decode body: %w", err)
		}

		if body.Request {
			// Stock peers ask with request:true inside a regular packet: answer
			// it, since an empty body would clobber stored charge to bogus 0%.
			return p.sendLocalState(dev)
		}

		body.CurrentCharge = clampCharge(body.CurrentCharge)
		if updater, ok := dev.(interface{ UpdateBattery(int, bool) }); ok {
			updater.UpdateBattery(body.CurrentCharge, body.IsCharging)
		}

		if body.ThresholdEvent != thresholdNone {
			p.handleThreshold(dev, body)
		}

	case "kdeconnect.battery.request":
		// Legacy request type kept for older peers.
		return p.sendLocalState(dev)
	}

	return nil
}

// clampCharge bounds a charge percentage from any source (peer packet or
// local sysfs/pmset parsing) to the protocol's 0-100 range.
func clampCharge(charge int) int {
	if charge < 0 {
		return 0
	}
	if charge > 100 {
		return 100
	}
	return charge
}

// sendLocalState reports the local battery to the peer.
func (p *BatteryPlugin) sendLocalState(dev device.Peer) error {
	charge, charging, err := readLocalBattery()
	if err != nil {
		p.logger.Debug("local battery unavailable, skipping response", log.Error(err))
		return nil
	}
	charge = clampCharge(charge)
	pkt, err := protocol.NewPacket("kdeconnect.battery", BatteryBody{
		CurrentCharge: charge,
		IsCharging:    charging,
	})
	if err != nil {
		return fmt.Errorf("battery: create response packet: %w", err)
	}
	return dev.Send(pkt)
}

func (p *BatteryPlugin) handleThreshold(dev device.Peer, body BatteryBody) {
	var message, urgency string

	switch body.ThresholdEvent {
	case thresholdLow:
		if !p.cfg.NotifyLow {
			break
		}
		message = p.cfg.LowMessage
		urgency = p.cfg.LowUrgency
	case thresholdFull:
		if !p.cfg.NotifyFull {
			break
		}
		message = p.cfg.FullMessage
		urgency = p.cfg.FullUrgency
	default:
		return
	}

	if message != "" {
		notify.RunAsync(p.logger, p.exec, notify.Message{
			AppName:    p.notifications.AppName(),
			Urgency:    urgency,
			Icon:       "battery",
			UseUrgency: true,
			UseIcon:    true,
			Title:      dev.Name(),
			Body:       message,
		})
	}

	if p.bus != nil {
		p.bus.Publish(events.TypeBatteryThreshold, dev.ID(), map[string]any{
			"charge":   body.CurrentCharge,
			"charging": body.IsCharging,
			"event":    body.ThresholdEvent,
		})
	}
}
