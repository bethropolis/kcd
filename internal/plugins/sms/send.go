package sms

import (
	"time"

	"github.com/bethropolis/kcd/internal/device"
	"github.com/bethropolis/kcd/internal/events"
	"github.com/bethropolis/kcd/internal/log"
	"github.com/bethropolis/kcd/internal/protocol"
)

func (p *SMSPlugin) SendSMS(dev device.Peer, phoneNumber, message string, subID ...int64) error {
	// v2 schema: the phone reads only messageBody with addresses as recipients
	// (phoneNumber is legacy fallback); without them it sends a blank SMS.
	body := map[string]any{
		"version":     2,
		"addresses":   []map[string]string{{"address": phoneNumber}},
		"messageBody": message,
		"phoneNumber": phoneNumber,
	}
	if len(subID) > 0 && subID[0] >= 0 {
		body["subID"] = subID[0]
	}
	pkt, err := protocol.NewPacket(PacketTypeSMSRequest, body)
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

// RequestConversations asks the phone for a summary of all conversations;
// bodyless means {} (never null — see contacts.RequestSync for why).
func (p *SMSPlugin) RequestConversations(dev device.Peer) error {
	pkt, err := protocol.NewPacket(PacketTypeSMSRequestConvs, map[string]any{})
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

const defaultNumberToRequest = 500

// RequestConversation asks the phone for messages in a specific thread.
// Pass -1 for rangeStartTimestamp; if numberToRequest < 0 it defaults to 500.
func (p *SMSPlugin) RequestConversation(dev device.Peer, threadID int64, rangeStartTimestamp int64, numberToRequest int64) error {
	body := map[string]any{
		"threadID": threadID,
	}
	if rangeStartTimestamp >= 0 {
		body["rangeStartTimestamp"] = rangeStartTimestamp
	}
	if numberToRequest < 0 {
		numberToRequest = defaultNumberToRequest
	}
	body["numberToRequest"] = numberToRequest
	pkt, err := protocol.NewPacket(PacketTypeSMSRequestConv, body)
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

// RequestAttachment asks the phone to send an MMS attachment file.
// Optional threadID is tracked to enrich the subsequent sms.attachment event.
func (p *SMSPlugin) RequestAttachment(dev device.Peer, partID int64, uniqueIdentifier string, threadID ...int64) error {
	if len(threadID) > 0 && threadID[0] > 0 {
		now := time.Now()
		p.attachmentThreads.Range(func(key, value any) bool {
			if tracked, ok := value.(trackedAttachment); ok && now.Sub(tracked.requestedAt) > attachmentThreadTTL {
				p.attachmentThreads.Delete(key)
			}
			return true
		})
		p.attachmentThreads.Store(uniqueIdentifier, trackedAttachment{threadID: threadID[0], requestedAt: now})
	}
	body := map[string]any{
		"part_id":           partID,
		"unique_identifier": uniqueIdentifier,
	}
	pkt, err := protocol.NewPacket(PacketTypeSMSRequestAtt, body)
	if err != nil {
		return err
	}
	return dev.Send(pkt)
}

// armed reports whether the phone should be streaming SMS: it suppresses
// every push until asked once, so this gate defaults off and cannot unlatch.
func (p *SMSPlugin) armed() bool {
	if p.cfg.AlwaysArm {
		return true
	}
	return p.bus != nil && p.bus.HasSubscribers(events.TypeSMSIncoming)
}

// syncArming arms every connected device not yet armed, from the subscriber
// hook in a goroutine: dev.Send can block, and a slow hook stalls Subscribe.
func (p *SMSPlugin) syncArming() {
	if !p.armed() {
		return
	}

	p.mu.Lock()
	targets := make([]device.Peer, 0, len(p.devices))
	for id, dev := range p.devices {
		if _, ok := p.armedAt[id]; ok {
			continue
		}
		targets = append(targets, dev)
	}
	p.mu.Unlock()

	if len(targets) == 0 {
		return
	}

	go func() {
		for _, dev := range targets {
			if !dev.IsConnected() {
				continue
			}
			if !dev.HasCapability(PacketTypeSMSRequestConvs) {
				continue
			}
			if err := p.RequestConversations(dev); err != nil {
				// Not marked armed: the next syncArming pass retries
				// instead of never arming this connection again.
				p.logger.Warn("sms: failed to arm push", log.Error(err),
					log.String("device_id", dev.ID()))
				continue
			}
			p.mu.Lock()
			p.armedAt[dev.ID()] = time.Now()
			p.mu.Unlock()
			p.logger.Debug("sms: armed push", log.String("device_id", dev.ID()))
		}
	}()
}
